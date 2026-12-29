package appsettings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"k8s.io/apiserver/pkg/endpoints/request"

	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	v3grpcplugin "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
	sdkresource "github.com/grafana/grafana-plugin-sdk-go/v3/resource"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/util/errhttp"
	"github.com/grafana/grafana/pkg/util/proxyutil"
)

// ClientV3 is the part of the v3 plugin client that app settings call.
type ClientV3 interface {
	v3grpcplugin.HealthClient
	v3grpcplugin.RouteClient
}

// v3Backend sends the plugin the settings object itself. What the plugin does
// not serve in v3 is sent to v2.
type v3Backend struct {
	pluginID string
	client   ClientV3
	// available, when set, is checked before each call: a missing client must
	// not count as an unreachable plugin, or need a token exchange.
	available func(context.Context) bool
	v2        pluginBackend

	warnHealth, warnResources sync.Once
}

var _ pluginBackend = (*v3Backend)(nil)

func (b *v3Backend) isAvailable(ctx context.Context) bool {
	return b.available == nil || b.available(ctx)
}

// isUnimplemented is whether the plugin does not serve the call. It has then
// not handled the request, so it is safe to send it again. After any other
// error it may have.
func isUnimplemented(err error) bool {
	return status.Code(err) == codes.Unimplemented
}

func (b *v3Backend) recordFallback(ctx context.Context, endpoint string, warn *sync.Once) {
	appSubresourceV2Fallbacks.WithLabelValues(endpoint, b.pluginID).Inc()
	warn.Do(func() {
		logger.FromContext(ctx).Warn("Plugin has a plugin.api.json but does not serve this endpoint in v3, using v2",
			"pluginId", b.pluginID, "endpoint", endpoint)
	})
}

// resourceObject is the settings as the parent object of a v3 call.
func (b *v3Backend) resourceObject(ctx context.Context, settings *apppluginV0.Settings, secure pluginsettings.DecryptedSecureJSONLoader) (*pluginproto.ResourceObject, error) {
	kind := apppluginV0.SettingsResourceInfo.GroupVersionKind().Kind
	typed := *settings
	// Storage does not always set these, and a plugin decodes the object by them.
	typed.APIVersion, typed.Kind = b.pluginID+"/"+apppluginV0.VERSION, kind
	raw, err := json.Marshal(&typed)
	if err != nil {
		return nil, fmt.Errorf("error marshalling settings: %w", err)
	}
	values, err := secure(ctx)
	if err != nil {
		return nil, fmt.Errorf("error decrypting secure values: %w", err)
	}
	return pluginproto.ResourceObject_builder{
		Group:                 new(b.pluginID),
		Version:               new(apppluginV0.VERSION),
		Kind:                  new(kind),
		Resource:              new(apppluginV0.APP_RESOURCE_NAME),
		Namespace:             new(request.NamespaceValue(ctx)),
		Name:                  new(apppluginV0.INSTANCE_NAME),
		Rv:                    new(settings.ResourceVersion),
		Raw:                   raw,
		DecryptedSecureValues: values,
	}.Build(), nil
}

func (b *v3Backend) CheckHealth(ctx context.Context, settings *apppluginV0.Settings, secure pluginsettings.DecryptedSecureJSONLoader) (*pluginproto.CheckHealthResponse, error) {
	if b.isAvailable(ctx) {
		obj, err := b.resourceObject(ctx, settings, secure)
		if err != nil {
			return nil, err
		}
		res, err := b.client.CheckHealth(ctx, pluginproto.CheckHealthRequest_builder{Resource: obj}.Build())
		if err == nil {
			return res, nil
		}
		if !isUnimplemented(err) {
			// Keep the HTTP status that a gRPC status stands for.
			return nil, sdkresource.StatusError(sdkresource.StatusResult(err))
		}
	}
	b.recordFallback(ctx, "health", &b.warnHealth)
	return b.v2.CheckHealth(ctx, settings, secure)
}

func (b *v3Backend) ServeResources(w http.ResponseWriter, req *http.Request, settings *apppluginV0.Settings, secure pluginsettings.DecryptedSecureJSONLoader) {
	if b.isAvailable(req.Context()) {
		served, body := b.callRoute(w, req, settings, secure)
		if served {
			return
		}
		req = withBody(req, body)
	}
	b.recordFallback(req.Context(), "resource", &b.warnResources)
	b.v2.ServeResources(w, req, settings, secure)
}

// callRoute serves the request with the plugin's v3 routes. When the plugin has
// none, it writes nothing and returns the body it read.
func (b *v3Backend) callRoute(w http.ResponseWriter, req *http.Request, settings *apppluginV0.Settings, secure pluginsettings.DecryptedSecureJSONLoader) (served bool, body []byte) {
	ctx := req.Context()
	obj, err := b.resourceObject(ctx, settings, secure)
	if err != nil {
		_ = errhttp.Write(ctx, err, w)
		return true, nil
	}
	m := newSubresourceMetric("resource", b.pluginID)
	defer func() {
		// The v2 client records the requests it serves.
		if served {
			m.Record()
		}
	}()

	forwarded, err := resourceRequest(req)
	if err == nil {
		body, err = readResourceBody(w, req)
	}
	if err != nil {
		m.SetError()
		_ = errhttp.Write(ctx, err, w)
		return true, nil
	}
	path := "resources"
	if forwarded.URL.Path != "" {
		path += "/" + forwarded.URL.Path
	}
	proxyutil.PrepareProxyRequest(forwarded)
	// A v3 plugin gets the URL as requested, below /apis.
	forwarded.URL = &url.URL{Path: req.URL.Path, RawPath: req.URL.RawPath, RawQuery: req.URL.RawQuery}
	forwarded = withBody(forwarded, body)

	call := &routeCall{client: b.client}
	v3grpcplugin.NewRouteHTTPHandler(call).ServeHTTP(&routeCallWriter{ResponseWriter: w, call: call},
		forwarded.WithContext(v3grpcplugin.WithRouteInfo(ctx, v3grpcplugin.RouteInfo{
			Group:     b.pluginID,
			Version:   apppluginV0.VERSION,
			Namespace: request.NamespaceValue(ctx),
			Path:      path,
			Resource:  obj,
		})))
	if call.unimplemented {
		return false, body
	}
	if call.err != nil {
		logger.FromContext(ctx).Error("Plugin resource request failed", "pluginId", b.pluginID, "error", call.err)
		m.SetError()
	}
	return true, nil
}

func withBody(req *http.Request, body []byte) *http.Request {
	r := *req
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	return &r
}

// routeCall is one call to the plugin's routes. It waits for the first
// response, since gRPC reports an unimplemented service only then.
type routeCall struct {
	client        v3grpcplugin.RouteClient
	unimplemented bool
	err           error
}

func (c *routeCall) CallRoute(ctx context.Context, in *pluginproto.CallRouteRequest) (grpc.ServerStreamingClient[pluginproto.CallRouteResponse], error) {
	stream, err := c.client.CallRoute(ctx, in)
	if err != nil {
		return nil, c.failed(err)
	}
	first, err := stream.Recv()
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, c.failed(err)
	}
	return &routeCallStream{ServerStreamingClient: stream, call: c, first: first, firstErr: err}, nil
}

func (c *routeCall) failed(err error) error {
	c.unimplemented = isUnimplemented(err)
	c.err = err
	return err
}

type routeCallStream struct {
	grpc.ServerStreamingClient[pluginproto.CallRouteResponse]
	call     *routeCall
	first    *pluginproto.CallRouteResponse
	firstErr error
	started  bool
}

func (s *routeCallStream) Recv() (*pluginproto.CallRouteResponse, error) {
	if !s.started {
		s.started = true
		first := s.first
		s.first = nil
		return first, s.firstErr
	}
	res, err := s.ServerStreamingClient.Recv()
	if err != nil && !errors.Is(err, io.EOF) {
		// The response has started, so it is too late to use v2.
		s.call.err = err
	}
	return res, err
}

// routeCallWriter drops the error response of an unimplemented call, so that v2
// can answer the request.
type routeCallWriter struct {
	http.ResponseWriter
	call    *routeCall
	dropped http.Header
}

func (w *routeCallWriter) Header() http.Header {
	if !w.call.unimplemented {
		return w.ResponseWriter.Header()
	}
	if w.dropped == nil {
		w.dropped = http.Header{}
	}
	return w.dropped
}

func (w *routeCallWriter) WriteHeader(code int) {
	if !w.call.unimplemented {
		w.ResponseWriter.WriteHeader(code)
	}
}

func (w *routeCallWriter) Write(p []byte) (int, error) {
	if w.call.unimplemented {
		return len(p), nil
	}
	return w.ResponseWriter.Write(p)
}

// Unwrap lets http.ResponseController flush the underlying writer.
func (w *routeCallWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
