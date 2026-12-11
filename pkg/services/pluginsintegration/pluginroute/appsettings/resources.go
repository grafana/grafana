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
	"strings"
	"sync/atomic"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apiserver/pkg/endpoints/request"

	appclientv3 "github.com/grafana/grafana-app-sdk/plugin/client/v3"
	pluginv3 "github.com/grafana/grafana-app-sdk/plugin/genproto/grafana/plugin/v3"
	"github.com/grafana/grafana-app-sdk/plugin/httpadapter"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/httpresponsesender"
	pluginsclient "github.com/grafana/grafana/pkg/plugins/manager/client"
	"github.com/grafana/grafana/pkg/util/errhttp"
	"github.com/grafana/grafana/pkg/util/proxyutil"
)

// maxResourceBodySize is the largest request body forwarded to the plugin, as
// for the legacy plugin resource endpoint. A variable so tests can lower it.
var maxResourceBodySize int64 = 128 * 1024 * 1024 // 128 MiB

// resourcesSubresource is the subresource, and the first segment of the v3
// route path, that resource requests are served under.
const resourcesSubresource = "resources"

type resourcesHandler struct {
	pluginID string
	// group is the settings API group, which is the plugin ID.
	group  string
	client backend.CallResourceHandler
	// routes, when set, serves the requests the plugin's v2 resource service
	// does not implement, as v3 routes. A plugin built only on plugin protocol
	// v3 serves no v2 services.
	routes appclientv3.RouteClient

	settings      func(ctx context.Context) (*apppluginV0.Settings, map[string]string, error)
	pluginContext func(ctx context.Context, settings *apppluginV0.Settings, secureValues map[string]string) (context.Context, backend.PluginContext, error)

	// routesOnly is set once the plugin has answered a v2 resource call as not
	// implemented and a v3 route call as implemented, so later requests are sent
	// to v3 alone. It is cleared when v3 answers as not implemented, so the next
	// request tries v2 again.
	routesOnly atomic.Bool
}

func (r *resourcesHandler) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	settings, secureValues, err := r.settings(req.Context())
	if err != nil {
		_ = errhttp.Write(req.Context(), err, w)
		return
	}
	m := newSubresourceMetric("resource", r.pluginID)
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

	if r.routes != nil && r.routesOnly.Load() {
		r.callRoute(w, req, clonedReq, body, settings, secureValues, plugins.ErrMethodNotImplemented, m)
		return
	}

	ctx, pluginCtx, err := r.pluginContext(req.Context(), settings, secureValues)
	if err != nil {
		m.SetError()
		_ = errhttp.Write(req.Context(), err, w)
		return
	}
	headers := clonedReq.Header
	if r.routes != nil {
		// The v2 client edits the headers in place, which a v3 call must not see.
		headers = headers.Clone()
	}
	err = r.client.CallResource(ctx, &backend.CallResourceRequest{
		PluginContext: pluginCtx,
		Path:          clonedReq.URL.Path,
		Method:        req.Method,
		URL:           clonedReq.URL.String(),
		Body:          body,
		Headers:       headers,
	}, httpresponsesender.New(w))

	// A not implemented error comes before any response is sent.
	if err != nil && r.routes != nil && isNotImplemented(err) {
		r.callRoute(w, req, clonedReq, body, settings, secureValues, err, m)
		return
	}
	if err != nil {
		backend.Logger.Error("plugin resource request failed", "error", err)
		m.SetError()
		_ = errhttp.Write(req.Context(), err, w)
		return
	}
}

// isNotImplemented is whether a v2 call failed because the plugin does not
// serve the service: the plugin client reports it as ErrMethodNotImplemented,
// and a client without that translation as the gRPC status.
func isNotImplemented(err error) bool {
	return errors.Is(err, plugins.ErrMethodNotImplemented) || status.Code(err) == codes.Unimplemented
}

// callRoute serves a resource request as a call to the plugin's v3 route
// service: the path below the subresource is the route path under "resources",
// and the settings are the parent object. When v3 is not implemented either,
// the response is notServed, the error the v2 call failed with.
func (r *resourcesHandler) callRoute(w http.ResponseWriter, req, clonedReq *http.Request, body []byte, settings *apppluginV0.Settings, secureValues map[string]string, notServed error, m *subresourceMetric) {
	ctx := req.Context()
	parent, err := settingsParent(r.group, settings, secureValues)
	if err != nil {
		m.SetError()
		_ = errhttp.Write(ctx, err, w)
		return
	}
	path := resourcesSubresource
	if clonedReq.URL.Path != "" {
		path += "/" + clonedReq.URL.Path
	}
	info := httpadapter.RouteInfo{
		Group:     r.group,
		Version:   apppluginV0.VERSION,
		Namespace: request.NamespaceValue(ctx),
		Path:      path,
		Parent:    parent,
	}

	routed := req.WithContext(httpadapter.WithRouteInfo(ctx, info))
	// The URL as it was requested, under /apis, without a scheme or host.
	routed.URL = &url.URL{Path: req.URL.Path, RawPath: req.URL.RawPath, RawQuery: req.URL.RawQuery}
	routed.Header = clonedReq.Header
	routed.Body = io.NopCloser(bytes.NewReader(body))
	routed.ContentLength = int64(len(body))

	// As the plugins client does for v2 resource responses, which are served
	// from Grafana's origin.
	pluginsclient.SetCSPHeader(w.Header())
	// The caller's identity reaches the plugin only as the access token the v3
	// client exchanges for it: httpadapter does not forward credential headers.
	httpadapter.HandlerFunc(&resourceRouteClient{handler: r, notServed: notServed, metric: m}).ServeHTTP(w, routed)
}

// settingsParent is the settings object as the parent of a resource route.
func settingsParent(group string, settings *apppluginV0.Settings, secureValues map[string]string) (*pluginv3.RouteResource, error) {
	obj := settings
	if obj.APIVersion == "" || obj.Kind == "" {
		obj = settings.DeepCopy()
		obj.APIVersion = group + "/" + apppluginV0.VERSION
		obj.Kind = apppluginV0.SettingsResourceInfo.GroupVersionKind().Kind
	}
	raw, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("error marshalling settings: %w", err)
	}
	parent := &pluginv3.RouteResource{}
	parent.SetResource(apppluginV0.APP_RESOURCE_NAME)
	parent.SetName(apppluginV0.INSTANCE_NAME)
	parent.SetRv(settings.ResourceVersion)
	parent.SetRaw(raw)
	parent.SetDecryptedSecureValues(secureValues)
	return parent, nil
}

// resourceRouteClient calls the handler's routes, and learns from the first
// response whether the plugin implements them.
type resourceRouteClient struct {
	handler   *resourcesHandler
	notServed error
	metric    *subresourceMetric
}

func (c *resourceRouteClient) CallRoute(ctx context.Context, in *pluginv3.CallRouteRequest) (grpc.ServerStreamingClient[pluginv3.CallRouteResponse], error) {
	stream, err := c.handler.routes.CallRoute(ctx, in)
	if err != nil {
		return nil, c.failed(err)
	}
	return &resourceRouteStream{ServerStreamingClient: stream, client: c}, nil
}

// failed records a failed route call. A route service that is not implemented
// answers as the v2 call did.
func (c *resourceRouteClient) failed(err error) error {
	c.metric.SetError()
	if status.Code(err) == codes.Unimplemented {
		c.handler.routesOnly.Store(false)
		return c.notServed
	}
	backend.Logger.Error("plugin resource route request failed", "error", err)
	return err
}

type resourceRouteStream struct {
	grpc.ServerStreamingClient[pluginv3.CallRouteResponse]
	client   *resourceRouteClient
	received bool
}

func (s *resourceRouteStream) Recv() (*pluginv3.CallRouteResponse, error) {
	res, err := s.ServerStreamingClient.Recv()
	first := !s.received
	s.received = true
	switch {
	case err == nil || errors.Is(err, io.EOF):
		if first {
			s.client.handler.routesOnly.Store(true)
		}
		return res, err
	case first:
		// A gRPC stream reports a service that is not implemented on its first
		// receive, before any response is written.
		return nil, s.client.failed(err)
	default:
		s.client.metric.SetError()
		return nil, err
	}
}

func resourceRequest(req *http.Request) (*http.Request, error) {
	const slug = "/app/instance/" + resourcesSubresource
	idx := strings.Index(req.URL.Path, slug)
	if idx < 0 {
		return nil, fmt.Errorf("expected resources path") // 400?
	}

	clonedReq := req.Clone(req.Context())
	rawURL := strings.TrimLeft(req.URL.Path[idx+len(slug):], "/")

	clonedReq.URL = &url.URL{
		Path:     rawURL,
		RawQuery: clonedReq.URL.RawQuery,
	}

	return clonedReq, nil
}
