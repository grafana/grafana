package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana-app-sdk/resource"
	"golang.org/x/sync/errgroup"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/registry/rest"

	pluginsv0alpha1 "github.com/grafana/grafana/apps/plugins/pkg/apis/plugins/v0alpha1"
	"github.com/grafana/grafana/apps/plugins/pkg/app/meta"
	"github.com/grafana/grafana/apps/plugins/pkg/app/metrics"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
)

var (
	_ rest.Scoper               = (*MetaStorage)(nil)
	_ rest.SingularNameProvider = (*MetaStorage)(nil)
	_ rest.Getter               = (*MetaStorage)(nil)
	_ rest.Lister               = (*MetaStorage)(nil)
	_ rest.Storage              = (*MetaStorage)(nil)
	_ rest.TableConvertor       = (*MetaStorage)(nil)
)

type MetaStorage struct {
	metaManager       *meta.ProviderManager
	localMetaProvider meta.InstalledProvider
	client            *pluginsv0alpha1.PluginClient
	clientFactory     func(context.Context) (*pluginsv0alpha1.PluginClient, error)
	clientErr         error
	clientOnce        sync.Once
	logger            logging.Logger

	gr             schema.GroupResource
	tableConverter rest.TableConvertor
}

func NewMetaStorage(
	logger logging.Logger,
	metaManager *meta.ProviderManager,
	clientFactory func(context.Context) (*pluginsv0alpha1.PluginClient, error),
) *MetaStorage {
	gr := schema.GroupResource{
		Group:    pluginsv0alpha1.APIGroup,
		Resource: strings.ToLower(pluginsv0alpha1.MetaKind().Plural()),
	}

	return &MetaStorage{
		metaManager:    metaManager,
		clientFactory:  clientFactory,
		logger:         logger,
		gr:             gr,
		tableConverter: rest.NewDefaultTableConvertor(gr),
	}
}

// wrapStorageError classifies err for the apiserver's HTTP response.
func wrapStorageError(err error, verb string, gr schema.GroupResource, name string) error {
	switch {
	case errors.Is(err, context.Canceled):
		message := err.Error()
		var details *metav1.StatusDetails
		if !gr.Empty() {
			details = &metav1.StatusDetails{Group: gr.Group, Kind: gr.Resource, Name: name}
			if name != "" {
				message = fmt.Sprintf("%s (%s %s %s)", message, strings.ToLower(verb), gr.String(), name)
			} else {
				message = fmt.Sprintf("%s (%s %s)", message, strings.ToLower(verb), gr.String())
			}
		}
		return &apierrors.StatusError{ErrStatus: metav1.Status{
			Status:  metav1.StatusFailure,
			Code:    499,
			Reason:  metav1.StatusReasonUnknown,
			Message: message,
			Details: details,
		}}
	case errors.Is(err, context.DeadlineExceeded):
		return apierrors.NewTimeoutError(err.Error(), 0)
	default:
		return apierrors.NewInternalError(err)
	}
}

func (s *MetaStorage) getClient(ctx context.Context) (*pluginsv0alpha1.PluginClient, error) {
	s.clientOnce.Do(func() {
		client, err := s.clientFactory(ctx)
		if err != nil {
			s.clientErr = err
			s.client = nil
			return
		}
		s.client = client
	})

	return s.client, s.clientErr
}

func (s *MetaStorage) New() runtime.Object {
	return pluginsv0alpha1.MetaKind().ZeroValue()
}

func (s *MetaStorage) Destroy() {}

func (s *MetaStorage) NamespaceScoped() bool {
	return true
}

func (s *MetaStorage) GetSingularName() string {
	return strings.ToLower(pluginsv0alpha1.MetaKind().Kind())
}

func (s *MetaStorage) NewList() runtime.Object {
	return pluginsv0alpha1.MetaKind().ZeroListValue()
}

func (s *MetaStorage) ConvertToTable(ctx context.Context, object runtime.Object, tableOptions runtime.Object) (*metav1.Table, error) {
	return s.tableConverter.ConvertToTable(ctx, object, tableOptions)
}

func (s *MetaStorage) List(ctx context.Context, options *internalversion.ListOptions) (runtime.Object, error) {
	start := time.Now()
	ns, err := request.NamespaceInfoFrom(ctx, true)
	if err != nil {
		return nil, err
	}

	logger := s.logger.WithContext(ctx).With(append([]any{"requestNamespace", ns.Value}, meta.CallerLogArgs(ctx)...)...)

	listStart := time.Now()
	var plugins *pluginsv0alpha1.PluginList
	if s.localMetaProvider != nil {
		plugins = &pluginsv0alpha1.PluginList{}
		for _, ref := range s.localMetaProvider.PluginRefs(ctx) {
			plugins.Items = append(plugins.Items, pluginsv0alpha1.Plugin{
				ObjectMeta: metav1.ObjectMeta{Name: ref.ID, Namespace: ns.Value},
				Spec:       pluginsv0alpha1.PluginSpec{Id: ref.ID, Version: ref.Version},
			})
		}
	} else {
		pluginClient, clientErr := s.getClient(ctx)
		if clientErr != nil {
			return nil, apierrors.NewInternalError(fmt.Errorf("failed to get plugin client: %w", clientErr))
		}
		plugins, err = pluginClient.ListAll(ctx, ns.Value, resource.ListOptions{})
	}
	listDuration := time.Since(listStart)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			logger.Warn("List plugins request ended before completion", "error", err)
		} else {
			logger.Error("Failed to list plugins", "error", err)
		}
		return nil, wrapStorageError(fmt.Errorf("failed to list plugins: %w", err), "list", s.gr, "")
	}
	logger.Debug("Listed plugins", "count", len(plugins.Items), "duration", listDuration.Milliseconds())

	defer func() {
		duration := time.Since(start)
		logger.Debug("Completed metadata list", "count", len(plugins.Items), "duration", duration.Milliseconds())
	}()

	// Resolve metadata for all plugins concurrently.
	// Results are written into a fixed-size slice so ordering is preserved
	// and no mutex is needed on the output. Nil entries are plugins whose
	// metadata lookup failed.
	results := make([]*pluginsv0alpha1.Meta, len(plugins.Items))

	getMeta := s.metaManager.GetMeta
	if s.localMetaProvider != nil {
		getMeta = s.localMetaProvider.GetMeta
	}
	metaFetchStart := time.Now()
	g, gCtx := errgroup.WithContext(ctx)
	g.SetLimit(10)
	for i, plugin := range plugins.Items {
		g.Go(func() error {
			result, err := getMeta(gCtx, meta.PluginRef{
				ID:       plugin.Spec.Id,
				Version:  plugin.Spec.Version,
				ParentID: plugin.Spec.ParentId,
			})
			if err != nil {
				reason := "error"
				if errors.Is(err, meta.ErrMetaNotFound) {
					reason = "not_found"
				}
				metrics.MetaResolutionFailuresTotal.WithLabelValues(plugin.Spec.Id, reason).Inc()
				logger.Warn("Failed to fetch metadata for plugin", "pluginId", plugin.Spec.Id, "version", plugin.Spec.Version, "error", err)
				return nil
			}

			if isAlpha(result.Meta) {
				logger.Debug("Excluding alpha plugin from meta list response", "pluginId", plugin.Spec.Id, "version", plugin.Spec.Version)
				return nil
			}

			m := &pluginsv0alpha1.Meta{
				ObjectMeta: metav1.ObjectMeta{
					Name:      plugin.Name,
					Namespace: plugin.Namespace,
				},
				Spec: result.Meta,
			}
			m.SetGroupVersionKind(schema.GroupVersionKind{
				Group:   pluginsv0alpha1.APIGroup,
				Version: pluginsv0alpha1.APIVersion,
				Kind:    pluginsv0alpha1.MetaKind().Kind(),
			})
			results[i] = m
			return nil
		})
	}

	if err = g.Wait(); err != nil {
		return nil, err
	}
	metaFetchDuration := time.Since(metaFetchStart)

	metaItems := make([]pluginsv0alpha1.Meta, 0, len(results))
	successCount := 0
	for _, r := range results {
		if r != nil {
			metaItems = append(metaItems, *r)
			successCount++
		}
	}

	logger.Debug("Completed metadata list",
		"successCount", successCount,
		"failureCount", len(plugins.Items)-successCount,
		"duration", metaFetchDuration.Milliseconds())

	list := &pluginsv0alpha1.MetaList{
		TypeMeta: metav1.TypeMeta{
			APIVersion: pluginsv0alpha1.APIGroup + "/" + pluginsv0alpha1.APIVersion,
			Kind:       pluginsv0alpha1.MetaKind().Kind() + "List",
		},
		Items: metaItems,
	}

	return list, nil
}

func (s *MetaStorage) Get(ctx context.Context, name string, options *metav1.GetOptions) (runtime.Object, error) {
	start := time.Now()
	ns, err := request.NamespaceInfoFrom(ctx, true)
	if err != nil {
		return nil, err
	}

	logger := s.logger.WithContext(ctx).With(append([]any{"requestNamespace", ns.Value}, meta.CallerLogArgs(ctx)...)...)

	plugin := &pluginsv0alpha1.Plugin{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns.Value},
		Spec:       pluginsv0alpha1.PluginSpec{Id: name},
	}
	var result *meta.Result
	if s.localMetaProvider != nil {
		result, err = s.localMetaProvider.GetMeta(ctx, meta.PluginRef{ID: name})
	} else {
		pluginClient, clientErr := s.getClient(ctx)
		if clientErr != nil {
			return nil, apierrors.NewInternalError(fmt.Errorf("failed to get plugin client: %w", clientErr))
		}
		plugin, err = pluginClient.Get(ctx, resource.Identifier{Namespace: ns.Value, Name: name})
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, wrapStorageError(fmt.Errorf("failed to get plugin: %w", err), "get", s.gr, name)
			}
			return nil, err
		}
		result, err = s.metaManager.GetMeta(ctx, meta.PluginRef{
			ID: plugin.Spec.Id, Version: plugin.Spec.Version, ParentID: plugin.Spec.ParentId,
		})
	}
	if err != nil {
		if errors.Is(err, meta.ErrMetaNotFound) {
			gr := schema.GroupResource{
				Group:    pluginsv0alpha1.APIGroup,
				Resource: name,
			}
			return nil, apierrors.NewNotFound(gr, plugin.Spec.Id)
		}

		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			logger.Warn("Fetch plugin metadata request ended before completion", "pluginId", plugin.Spec.Id, "version", plugin.Spec.Version, "error", err)
		} else {
			logger.Error("Failed to fetch plugin metadata", "pluginId", plugin.Spec.Id, "version", plugin.Spec.Version, "error", err)
		}
		return nil, wrapStorageError(fmt.Errorf("failed to fetch plugin metadata: %w", err), "get", s.gr, name)
	}

	if isAlpha(result.Meta) {
		logger.Debug("Excluding alpha plugin from meta fetch response", "pluginId", plugin.Spec.Id, "version", plugin.Spec.Version)
		gr := schema.GroupResource{
			Group:    pluginsv0alpha1.APIGroup,
			Resource: name,
		}
		return nil, apierrors.NewNotFound(gr, plugin.Spec.Id)
	}

	pluginMeta := &pluginsv0alpha1.Meta{
		ObjectMeta: metav1.ObjectMeta{
			Name:      plugin.Name,
			Namespace: plugin.Namespace,
		},
		Spec: result.Meta,
	}
	pluginMeta.SetGroupVersionKind(schema.GroupVersionKind{
		Group:   pluginsv0alpha1.APIGroup,
		Version: pluginsv0alpha1.APIVersion,
		Kind:    pluginsv0alpha1.MetaKind().Kind(),
	})

	duration := time.Since(start)
	logger.Debug("Completed metadata fetch",
		"name", name,
		"pluginId", plugin.Spec.Id,
		"version", plugin.Spec.Version,
		"duration", duration.Milliseconds())

	return pluginMeta, nil
}

// isAlpha reports whether the given plugin metadata is in the alpha release state, mirroring the filtering the
// legacy /api/plugins endpoint applies.
func isAlpha(spec pluginsv0alpha1.MetaSpec) bool {
	return spec.PluginJson.State != nil && *spec.PluginJson.State == pluginsv0alpha1.MetaJSONDataStateAlpha
}
