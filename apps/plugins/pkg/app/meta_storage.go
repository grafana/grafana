package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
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
	metaManager   *meta.ProviderManager
	client        *pluginsv0alpha1.PluginClient
	clientFactory func(context.Context) (*pluginsv0alpha1.PluginClient, error)
	clientErr     error
	clientOnce    sync.Once
	logger        logging.Logger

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

	pluginClient, err := s.getClient(ctx)
	if err != nil {
		logger.Error("Failed to get plugin client", "error", err)
		return nil, apierrors.NewInternalError(fmt.Errorf("failed to get plugin client: %w", err))
	}

	listStart := time.Now()
	plugins, err := pluginClient.ListAll(ctx, ns.Value, resource.ListOptions{})
	listDuration := time.Since(listStart)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			logger.Warn("List plugins request ended before completion", "error", err)
		} else {
			logger.Error("Failed to list plugins", "error", err)
		}
		return nil, wrapStorageError(fmt.Errorf("failed to list plugins: %w", err), "list", s.gr, "")
	}
	logger.Debug("Listed plugins from storage", "count", len(plugins.Items), "duration", listDuration.Milliseconds())

	defer func() {
		duration := time.Since(start)
		logger.Debug("Completed metadata list", "count", len(plugins.Items), "duration", duration.Milliseconds())
	}()

	// Resolve metadata for all plugins concurrently.
	// Results are written into a fixed-size slice so ordering is preserved
	// and no mutex is needed on the output. Nil entries are plugins that are
	// deliberately excluded (alpha).
	results := make([]*pluginsv0alpha1.Meta, len(plugins.Items))

	metaFetchStart := time.Now()
	g, gCtx := errgroup.WithContext(ctx)
	g.SetLimit(10)
	for i, plugin := range plugins.Items {
		g.Go(func() error {
			res := s.metaManager.ResolveVisible(gCtx, meta.PluginRef{
				ID:       plugin.Spec.Id,
				Version:  plugin.Spec.Version,
				ParentID: plugin.Spec.ParentId,
			})
			switch res.Outcome {
			case meta.OutcomeFound:
				results[i] = newMeta(&plugin, res.Meta)
			case meta.OutcomeHidden:
				logger.Debug("Excluding alpha plugin from meta list response", "pluginId", plugin.Spec.Id, "version", plugin.Spec.Version)
			default:
				reason := "error"
				if res.Outcome == meta.OutcomeAbsent {
					reason = "not_found"
				}
				metrics.MetaResolutionFailuresTotal.WithLabelValues(plugin.Spec.Id, reason).Inc()
				logger.Warn("Failed to fetch metadata for plugin", "pluginId", plugin.Spec.Id, "version", plugin.Spec.Version, "reason", res.Reason, "error", resolutionErr(res))
				results[i] = newUnresolvedMeta(&plugin, res)
			}
			return nil
		})
	}

	if err = g.Wait(); err != nil {
		return nil, err
	}
	// A cancelled request fails every lookup, which says nothing about the plugins.
	if ctxErr := ctx.Err(); ctxErr != nil {
		logger.Warn("List plugin metadata request ended before completion", "error", ctxErr)
		return nil, wrapStorageError(fmt.Errorf("failed to resolve plugin metadata: %w", ctxErr), "list", s.gr, "")
	}
	metaFetchDuration := time.Since(metaFetchStart)

	metaItems := make([]pluginsv0alpha1.Meta, 0, len(results))
	failureCount := 0
	for _, r := range results {
		if r == nil {
			continue
		}
		if r.Status.Resolution != nil {
			failureCount++
		}
		metaItems = append(metaItems, *r)
	}

	logger.Debug("Completed metadata list",
		"successCount", len(metaItems)-failureCount,
		"failureCount", failureCount,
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

	pluginClient, err := s.getClient(ctx)
	if err != nil {
		logger.Error("Failed to get plugin client", "error", err)
		return nil, apierrors.NewInternalError(fmt.Errorf("failed to get plugin client: %w", err))
	}

	plugin, err := pluginClient.Get(ctx, resource.Identifier{
		Namespace: ns.Value,
		Name:      name,
	})
	if err != nil {
		// Only classify context errors; other errors (e.g. NotFound) already carry the right status.
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			logger.Warn("Get plugin request ended before completion", "name", name, "error", err)
			return nil, wrapStorageError(fmt.Errorf("failed to get plugin: %w", err), "get", s.gr, name)
		}
		return nil, err
	}

	res := s.metaManager.ResolveVisible(ctx, meta.PluginRef{
		ID:       plugin.Spec.Id,
		Version:  plugin.Spec.Version,
		ParentID: plugin.Spec.ParentId,
	})
	switch res.Outcome {
	case meta.OutcomeFound:
	case meta.OutcomeAbsent, meta.OutcomeHidden:
		if res.Outcome == meta.OutcomeHidden {
			logger.Debug("Excluding alpha plugin from meta fetch response", "pluginId", plugin.Spec.Id, "version", plugin.Spec.Version)
		}
		gr := schema.GroupResource{
			Group:    pluginsv0alpha1.APIGroup,
			Resource: name,
		}
		return nil, apierrors.NewNotFound(gr, plugin.Spec.Id)
	default:
		err = resolutionErr(res)
		// Check the request context, not the error chain: a grafana.com client timeout also unwraps to
		// context.DeadlineExceeded but is a provider failure that must stay a 503.
		if ctxErr := ctx.Err(); ctxErr != nil {
			logger.Warn("Fetch plugin metadata request ended before completion", "pluginId", plugin.Spec.Id, "version", plugin.Spec.Version, "error", ctxErr)
			return nil, wrapStorageError(fmt.Errorf("failed to fetch plugin metadata: %w", ctxErr), "get", s.gr, name)
		}
		logger.Error("Failed to fetch plugin metadata", "pluginId", plugin.Spec.Id, "version", plugin.Spec.Version, "reason", res.Reason, "error", err)
		return nil, newResolutionError(s.gr, name, res)
	}

	pluginMeta := newMeta(plugin, res.Meta)

	duration := time.Since(start)
	logger.Debug("Completed metadata fetch",
		"name", name,
		"pluginId", plugin.Spec.Id,
		"version", plugin.Spec.Version,
		"duration", duration.Milliseconds())

	return pluginMeta, nil
}

func newMeta(plugin *pluginsv0alpha1.Plugin, spec pluginsv0alpha1.MetaSpec) *pluginsv0alpha1.Meta {
	m := &pluginsv0alpha1.Meta{
		ObjectMeta: metav1.ObjectMeta{
			Name:      plugin.Name,
			Namespace: plugin.Namespace,
		},
		Spec: spec,
	}
	m.SetGroupVersionKind(schema.GroupVersionKind{
		Group:   pluginsv0alpha1.APIGroup,
		Version: pluginsv0alpha1.APIVersion,
		Kind:    pluginsv0alpha1.MetaKind().Kind(),
	})
	return m
}

func newUnresolvedMeta(plugin *pluginsv0alpha1.Plugin, res meta.Resolution) *pluginsv0alpha1.Meta {
	// The spec stays empty so clients that look metas up by spec.pluginJson.id never match an unresolved plugin.
	reason := resolutionReason(res)
	m := newMeta(plugin, *pluginsv0alpha1.NewMetaSpec())
	m.Status.Resolution = &pluginsv0alpha1.MetaV0alpha1StatusResolution{
		Reason:    reason,
		Message:   resolutionMessage(res),
		Retryable: reason == pluginsv0alpha1.MetaV0alpha1StatusResolutionReasonUnavailable,
	}
	return m
}

func resolutionReason(res meta.Resolution) pluginsv0alpha1.MetaV0alpha1StatusResolutionReason {
	switch {
	case res.Outcome == meta.OutcomeAbsent:
		return pluginsv0alpha1.MetaV0alpha1StatusResolutionReasonNotFound
	case res.Failure != nil && res.Failure.Kind == meta.FailureInvalid:
		return pluginsv0alpha1.MetaV0alpha1StatusResolutionReasonInvalid
	default:
		return pluginsv0alpha1.MetaV0alpha1StatusResolutionReasonUnavailable
	}
}

func resolutionErr(res meta.Resolution) error {
	if res.Failure == nil {
		return nil
	}
	return res.Failure.Err
}

// resolutionMessage deliberately omits the underlying error, which can carry upstream URLs.
func resolutionMessage(res meta.Resolution) string {
	var detail string
	if res.Reason != "" {
		detail = " (" + res.Reason + ")"
	}

	switch resolutionReason(res) {
	case pluginsv0alpha1.MetaV0alpha1StatusResolutionReasonNotFound:
		return "plugin metadata was not found by any provider" + detail
	case pluginsv0alpha1.MetaV0alpha1StatusResolutionReasonInvalid:
		return "a provider returned plugin metadata that could not be used" + detail
	default:
		return "plugin metadata could not be retrieved from a provider" + detail
	}
}

func newResolutionError(gr schema.GroupResource, name string, res meta.Resolution) error {
	reason := resolutionReason(res)
	message := resolutionMessage(res)
	status := metav1.Status{
		Status:  metav1.StatusFailure,
		Message: message,
		Details: &metav1.StatusDetails{
			Group: gr.Group,
			Kind:  gr.Resource,
			Name:  name,
			Causes: []metav1.StatusCause{{
				Type:    metav1.CauseType(reason),
				Message: message,
			}},
		},
	}

	if reason == pluginsv0alpha1.MetaV0alpha1StatusResolutionReasonInvalid {
		status.Code = http.StatusUnprocessableEntity
		status.Reason = metav1.StatusReasonInvalid
	} else {
		status.Code = http.StatusServiceUnavailable
		status.Reason = metav1.StatusReasonServiceUnavailable
	}
	return &apierrors.StatusError{ErrStatus: status}
}
