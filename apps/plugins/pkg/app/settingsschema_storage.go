package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/grafana/grafana-plugin-sdk-go/experimental/pluginschema"
	"golang.org/x/sync/errgroup"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/registry/rest"

	pluginsv0alpha1 "github.com/grafana/grafana/apps/plugins/pkg/apis/plugins/v0alpha1"
	"github.com/grafana/grafana/apps/plugins/pkg/app/meta"
	"github.com/grafana/grafana/apps/plugins/pkg/app/settingsschema"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
)

var (
	_ rest.Scoper               = (*SettingsSchemaStorage)(nil)
	_ rest.SingularNameProvider = (*SettingsSchemaStorage)(nil)
	_ rest.Getter               = (*SettingsSchemaStorage)(nil)
	_ rest.Lister               = (*SettingsSchemaStorage)(nil)
	_ rest.Storage              = (*SettingsSchemaStorage)(nil)
	_ rest.TableConvertor       = (*SettingsSchemaStorage)(nil)
)

// SettingsSchemaStorage serves the settings schema of every installed app
// plugin that ships one. Nothing is stored: the installed plugins are listed,
// their Meta tells which are apps and where their files are, and the schema
// providers read the file.
type SettingsSchemaStorage struct {
	metaManager   *meta.ProviderManager
	schemas       *settingsschema.ProviderManager
	access        authlib.AccessLister
	clientFactory func(context.Context) (*pluginsv0alpha1.PluginClient, error)
	client        *pluginsv0alpha1.PluginClient
	clientErr     error
	clientOnce    sync.Once
	logger        logging.Logger

	gr             schema.GroupResource
	tableConverter rest.TableConvertor
}

func NewSettingsSchemaStorage(
	logger logging.Logger,
	metaManager *meta.ProviderManager,
	schemas *settingsschema.ProviderManager,
	access authlib.AccessLister,
	clientFactory func(context.Context) (*pluginsv0alpha1.PluginClient, error),
) *SettingsSchemaStorage {
	gr := schema.GroupResource{
		Group:    pluginsv0alpha1.APIGroup,
		Resource: pluginsv0alpha1.SettingsSchemaKind().Plural(),
	}
	return &SettingsSchemaStorage{
		metaManager:    metaManager,
		schemas:        schemas,
		access:         access,
		clientFactory:  clientFactory,
		logger:         logger,
		gr:             gr,
		tableConverter: rest.NewDefaultTableConvertor(gr),
	}
}

func (s *SettingsSchemaStorage) getClient(ctx context.Context) (*pluginsv0alpha1.PluginClient, error) {
	s.clientOnce.Do(func() {
		s.client, s.clientErr = s.clientFactory(ctx)
	})
	return s.client, s.clientErr
}

func (s *SettingsSchemaStorage) New() runtime.Object {
	return pluginsv0alpha1.SettingsSchemaKind().ZeroValue()
}

func (s *SettingsSchemaStorage) Destroy() {}

func (s *SettingsSchemaStorage) NamespaceScoped() bool {
	return true
}

func (s *SettingsSchemaStorage) GetSingularName() string {
	return strings.ToLower(pluginsv0alpha1.SettingsSchemaKind().Kind())
}

func (s *SettingsSchemaStorage) NewList() runtime.Object {
	return pluginsv0alpha1.SettingsSchemaKind().ZeroListValue()
}

func (s *SettingsSchemaStorage) ConvertToTable(ctx context.Context, object runtime.Object, tableOptions runtime.Object) (*metav1.Table, error) {
	return s.tableConverter.ConvertToTable(ctx, object, tableOptions)
}

func (s *SettingsSchemaStorage) Get(ctx context.Context, name string, _ *metav1.GetOptions) (runtime.Object, error) {
	ns, err := request.NamespaceInfoFrom(ctx, true)
	if err != nil {
		return nil, err
	}
	client, err := s.getClient(ctx)
	if err != nil {
		return nil, apierrors.NewInternalError(fmt.Errorf("failed to get plugin client: %w", err))
	}
	plugin, err := client.Get(ctx, resource.Identifier{Namespace: ns.Value, Name: name})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil, apierrors.NewNotFound(s.gr, name)
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, wrapStorageError(fmt.Errorf("failed to get plugin: %w", err), "get", s.gr, name)
		}
		return nil, err
	}

	obj, err := s.resolve(ctx, plugin)
	if err != nil {
		s.logger.WithContext(ctx).Warn("Failed to read plugin settings schema", "pluginId", plugin.Spec.Id, "version", plugin.Spec.Version, "error", err)
		return nil, wrapStorageError(fmt.Errorf("failed to read settings schema: %w", err), "get", s.gr, name)
	}
	if obj == nil {
		return nil, apierrors.NewNotFound(s.gr, name)
	}
	return obj, nil
}

func (s *SettingsSchemaStorage) List(ctx context.Context, _ *internalversion.ListOptions) (runtime.Object, error) {
	ns, err := request.NamespaceInfoFrom(ctx, true)
	if err != nil {
		return nil, err
	}
	logger := s.logger.WithContext(ctx).With("requestNamespace", ns.Value)

	client, err := s.getClient(ctx)
	if err != nil {
		return nil, apierrors.NewInternalError(fmt.Errorf("failed to get plugin client: %w", err))
	}
	plugins, err := client.ListAll(ctx, ns.Value, resource.ListOptions{})
	if err != nil {
		return nil, wrapStorageError(fmt.Errorf("failed to list plugins: %w", err), "list", s.gr, "")
	}

	// Child plugins are part of their parent app and have no settings of their own.
	candidates := make([]pluginsv0alpha1.Plugin, 0, len(plugins.Items))
	for _, p := range plugins.Items {
		if p.Spec.ParentId == nil || *p.Spec.ParentId == "" {
			candidates = append(candidates, p)
		}
	}
	candidates, err = s.filterAllowed(ctx, ns.Value, candidates)
	if err != nil {
		return nil, err
	}

	results := make([]*pluginsv0alpha1.SettingsSchema, len(candidates))
	g, gCtx := errgroup.WithContext(ctx)
	g.SetLimit(10)
	for i := range candidates {
		g.Go(func() error {
			obj, err := s.resolve(gCtx, &candidates[i])
			if err != nil {
				// One plugin's unusable schema must not hide the others.
				logger.Warn("Failed to read plugin settings schema", "pluginId", candidates[i].Spec.Id, "version", candidates[i].Spec.Version, "error", err)
				return nil
			}
			results[i] = obj
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}

	items := make([]pluginsv0alpha1.SettingsSchema, 0, len(results))
	for _, r := range results {
		if r != nil {
			items = append(items, *r)
		}
	}
	slices.SortFunc(items, func(a, b pluginsv0alpha1.SettingsSchema) int { return strings.Compare(a.Name, b.Name) })

	return &pluginsv0alpha1.SettingsSchemaList{
		TypeMeta: metav1.TypeMeta{
			APIVersion: pluginsv0alpha1.APIGroup + "/" + pluginsv0alpha1.APIVersion,
			Kind:       pluginsv0alpha1.SettingsSchemaKind().Kind() + "List",
		},
		Items: items,
	}, nil
}

// filterAllowed keeps the plugins whose schema the caller may get. The list
// verb only says the caller may read some schema; a schema describes a
// plugin's configuration, so each one needs the same permission as its Get.
func (s *SettingsSchemaStorage) filterAllowed(ctx context.Context, namespace string, plugins []pluginsv0alpha1.Plugin) ([]pluginsv0alpha1.Plugin, error) {
	if len(plugins) == 0 {
		return plugins, nil
	}
	if s.access == nil {
		return nil, apierrors.NewInternalError(errors.New("settings schema storage has no access client"))
	}
	authInfo, ok := authlib.AuthInfoFrom(ctx)
	if !ok {
		return nil, apierrors.NewUnauthorized("no identity found for request")
	}

	allowed := make([]bool, len(plugins))
	for start := 0; start < len(plugins); start += authlib.MaxBatchCheckItems {
		end := min(start+authlib.MaxBatchCheckItems, len(plugins))
		checks := make([]authlib.BatchCheckItem, 0, end-start)
		for i := start; i < end; i++ {
			checks = append(checks, authlib.BatchCheckItem{
				CorrelationID: strconv.Itoa(i),
				Verb:          "get",
				Group:         s.gr.Group,
				Resource:      s.gr.Resource,
				Name:          plugins[i].Name,
			})
		}
		res, err := s.access.BatchCheck(ctx, authInfo, authlib.BatchCheckRequest{Namespace: namespace, Checks: checks})
		if err != nil {
			return nil, apierrors.NewInternalError(fmt.Errorf("checking access to settings schemas: %w", err))
		}
		for id, r := range res.Results {
			if i, err := strconv.Atoi(id); err == nil && i >= start && i < end {
				allowed[i] = r.Allowed
			}
		}
	}

	out := plugins[:0]
	for i, p := range plugins {
		if allowed[i] {
			out = append(out, p)
		}
	}
	return out, nil
}

// resolve returns nil without an error when the plugin has no settings schema
// to serve: it is not an app, or ships none.
func (s *SettingsSchemaStorage) resolve(ctx context.Context, plugin *pluginsv0alpha1.Plugin) (*pluginsv0alpha1.SettingsSchema, error) {
	if plugin.Spec.ParentId != nil && *plugin.Spec.ParentId != "" {
		return nil, nil
	}
	result, err := s.metaManager.GetMeta(ctx, meta.PluginRef{ID: plugin.Spec.Id, Version: plugin.Spec.Version})
	if err != nil {
		if errors.Is(err, meta.ErrMetaNotFound) {
			return nil, nil
		}
		return nil, err
	}
	// Alpha plugins are left out of the Meta API as well.
	if result.Meta.PluginJson.Type != pluginsv0alpha1.MetaJSONDataTypeApp || isAlpha(result.Meta) {
		return nil, nil
	}

	version := plugin.Spec.Version
	if version == "" {
		version = result.Meta.PluginJson.Info.Version
	}
	settings, err := s.schemas.GetSettingsSchema(ctx, settingsschema.PluginRef{
		ID:      plugin.Spec.Id,
		Version: version,
		BaseURL: result.Meta.BaseURL,
	})
	if err != nil {
		if errors.Is(err, settingsschema.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if settings.IsZero() {
		return nil, nil
	}
	spec, err := settingsToSpec(settings)
	if err != nil {
		return nil, err
	}

	obj := &pluginsv0alpha1.SettingsSchema{
		ObjectMeta: metav1.ObjectMeta{Name: plugin.Name, Namespace: plugin.Namespace},
		Spec: pluginsv0alpha1.SettingsSchemaSpec{
			PluginId: plugin.Spec.Id,
			Version:  version,
			Settings: spec,
		},
	}
	obj.SetGroupVersionKind(pluginsv0alpha1.SettingsSchemaKind().GroupVersionKind())
	return obj, nil
}

// settingsToSpec copies the schema through JSON, so the published object is
// the file's `settings` as written, vendor extensions included.
func settingsToSpec(settings *pluginschema.Settings) (pluginsv0alpha1.SettingsSchemaSchemaSettings, error) {
	out := pluginsv0alpha1.SettingsSchemaSchemaSettings{Spec: map[string]any{}}
	if settings.Spec != nil {
		raw, err := json.Marshal(settings.Spec)
		if err != nil {
			return out, fmt.Errorf("encoding settings schema: %w", err)
		}
		if err := json.Unmarshal(raw, &out.Spec); err != nil {
			return out, fmt.Errorf("decoding settings schema: %w", err)
		}
	}
	for _, sv := range settings.SecureValues {
		v := pluginsv0alpha1.SettingsSchemaSecureValue{Key: sv.Key}
		if sv.Description != "" {
			v.Description = &sv.Description
		}
		if sv.Required {
			v.Required = &sv.Required
		}
		out.SecureValues = append(out.SecureValues, v)
	}
	return out, nil
}
