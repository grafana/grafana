package appsettings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	k8serrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/plugins/httpresponsesender"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/util/errhttp"
	"github.com/grafana/grafana/pkg/util/proxyutil"
)

// v2Backend translates the settings object to the plugin context of the v2
// protocol.
type v2Backend struct {
	pluginID        string
	client          PluginClient
	contextProvider PluginContextWrapper
}

var _ pluginBackend = (*v2Backend)(nil)

// pluginContext returns the plugin context with decrypted secure values.
func (b *v2Backend) pluginContext(ctx context.Context, settings *apppluginV0.Settings, secure pluginsettings.DecryptedSecureJSONLoader) (context.Context, backend.PluginContext, error) {
	var err error
	instance := &backend.AppInstanceSettings{APIVersion: apppluginV0.VERSION}
	instance.JSONData, err = json.Marshal(settings.Spec)
	if err != nil {
		return ctx, backend.PluginContext{}, fmt.Errorf("error marshalling JsonData: %w", err)
	}
	instance.DecryptedSecureJSONData, err = secure(ctx)
	if err != nil {
		return ctx, backend.PluginContext{}, fmt.Errorf("error decrypting secure values: %w", err)
	}
	instance.Updated = settingsUpdated(settings)
	return b.contextProvider.PluginContextForApp(ctx, b.pluginID, instance)
}

// settingsUpdated tells when the settings last changed. The SDK only replaces a
// cached app instance when Updated changes, so it must move on every update.
// Unified storage records updates in an annotation, while the legacy store puts
// the last update in the creation timestamp.
func settingsUpdated(settings *apppluginV0.Settings) time.Time {
	if obj, err := utils.MetaAccessor(settings); err == nil {
		if updated, err := obj.GetUpdatedTimestamp(); err == nil && updated != nil {
			return *updated
		}
	}
	return settings.CreationTimestamp.Time
}

func (b *v2Backend) CheckHealth(ctx context.Context, settings *apppluginV0.Settings, secure pluginsettings.DecryptedSecureJSONLoader) (*pluginproto.CheckHealthResponse, error) {
	ctx, pluginCtx, err := b.pluginContext(ctx, settings, secure)
	if err != nil {
		return nil, err
	}
	res, err := b.client.CheckHealth(ctx, &backend.CheckHealthRequest{PluginContext: pluginCtx})
	if err != nil {
		return nil, err
	}
	// The status numbers are the same in both protocols.
	return pluginproto.CheckHealthResponse_builder{
		Status:      new(pluginproto.CheckHealthResponse_HealthStatus(res.Status)),
		Message:     new(res.Message),
		JsonDetails: res.JSONDetails,
	}.Build(), nil
}

func (b *v2Backend) ServeResources(w http.ResponseWriter, req *http.Request, settings *apppluginV0.Settings, secure pluginsettings.DecryptedSecureJSONLoader) {
	ctx, pluginCtx, err := b.pluginContext(req.Context(), settings, secure)
	if err != nil {
		_ = errhttp.Write(req.Context(), err, w)
		return
	}
	m := newSubresourceMetric("resource", b.pluginID)
	defer m.Record()

	clonedReq, err := resourceRequest(req)
	if err != nil {
		backend.Logger.Error("failed to create resource request", "error", err)
		m.SetError()
		_ = errhttp.Write(req.Context(), err, w)
		return
	}

	proxyutil.PrepareProxyRequest(clonedReq)
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, maxResourceBodySize))
	if err != nil {
		m.SetError()
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			_ = errhttp.Write(req.Context(), k8serrors.NewRequestEntityTooLargeError(err.Error()), w)
			return
		}
		backend.Logger.Error("failed to read request body", "error", err)
		_ = errhttp.Write(req.Context(), err, w)
		return
	}

	err = b.client.CallResource(ctx, &backend.CallResourceRequest{
		PluginContext: pluginCtx,
		Path:          clonedReq.URL.Path,
		Method:        req.Method,
		URL:           clonedReq.URL.String(),
		Body:          body,
		Headers:       clonedReq.Header,
	}, httpresponsesender.New(w))

	if err != nil {
		backend.Logger.Error("plugin resource request failed", "error", err)
		m.SetError()
		_ = errhttp.Write(req.Context(), err, w)
		return
	}
}
