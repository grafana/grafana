package httpadapter

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"

	"google.golang.org/grpc"

	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
)

// NewServer creates a RouteServiceServer adapter that handles route calls using an
// http.Handler. Reconstructed requests have an empty Host because the plugin
// route protocol intentionally does not support host-based routing.
//
// Experimental: Plugin protocol v3 is a work in progress and may change or be
// removed without notice.
func NewServer(handler http.Handler) pluginproto.RouteServiceServer {
	return &httpRouteHandler{
		handler: handler,
	}
}

type httpRouteHandler struct {
	handler http.Handler
}

func (h *httpRouteHandler) CallRoute(req *pluginproto.CallRouteRequest, sender grpc.ServerStreamingServer[pluginproto.CallRouteResponse]) error {
	body := req.GetBody()
	var reqBodyReader io.Reader
	if len(body) > 0 {
		reqBodyReader = bytes.NewReader(body)
	}

	ctx := WithRouteInfo(sender.Context(), RouteInfo{
		Group:     req.GetGroup(),
		Version:   req.GetVersion(),
		Namespace: req.GetNamespace(),
		Path:      req.GetPath(),
		Resource:  req.GetResource(),
	})

	reqURL, err := url.Parse(req.GetUrl())
	if err != nil {
		return err
	}

	resourceURL := req.GetPath()
	if reqURL.RawQuery != "" {
		resourceURL += "?" + reqURL.RawQuery
	}

	if !strings.HasPrefix(resourceURL, "/") {
		resourceURL = "/" + resourceURL
	}

	httpReq, err := http.NewRequestWithContext(ctx, req.GetMethod(), resourceURL, reqBodyReader)
	if err != nil {
		return err
	}

	for key, values := range req.GetHeaders() {
		for _, value := range values.GetValues() {
			httpReq.Header.Add(key, value)
		}
	}

	writer := newResponseWriter(sender)
	h.handler.ServeHTTP(writer, httpReq)
	writer.Flush()

	return writer.sendErr
}

type routeInfoKey struct{}

// RouteInfo contains the App Platform routing metadata associated with an HTTP
// request. Path is relative to the route registered in the app manifest.
type RouteInfo struct {
	Group     string
	Version   string
	Namespace string
	Path      string
	// Resource is set for subresource routes. Hosts supply the plural resource
	// name, raw object, and any decrypted secure values. HandlerFunc fills absent
	// group, version, and namespace from this RouteInfo, and absent kind, name,
	// and resource version from the raw object's metadata when available.
	Resource *pluginproto.ResourceObject
}

// WithRouteInfo returns a context carrying info. Hosts should add route
// metadata before passing an HTTP request to [HandlerFunc].
func WithRouteInfo(ctx context.Context, info RouteInfo) context.Context {
	return context.WithValue(ctx, routeInfoKey{}, info)
}

// RouteInfoFromContext returns the App Platform routing metadata associated
// with ctx. It returns false when no route metadata has been attached.
func RouteInfoFromContext(ctx context.Context) (RouteInfo, bool) {
	info, ok := ctx.Value(routeInfoKey{}).(RouteInfo)
	return info, ok
}

// ResourceFromContext returns the resource associated with a subresource route.
// It returns nil when the route request has no parent resource.
func ResourceFromContext(ctx context.Context) *pluginproto.ResourceObject {
	info, ok := RouteInfoFromContext(ctx)
	if !ok {
		return nil
	}
	return info.Resource
}
