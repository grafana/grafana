package appadapter

import (
	"bytes"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"

	"google.golang.org/grpc"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/resource"
	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
)

// Make sure RouteAdapter implements the service interface. This is important to
// do since otherwise we will only get a not implemented error response from
// the plugin at runtime.
var _ pluginproto.RouteServiceServer = (*deprecatedRouteAdapter)(nil)
var _ pluginproto.RouteServiceServer = (*routeAdapter)(nil)

// NewRouteAdapter returns a [pluginproto.RouteServiceServer] backed by a.
func NewRouteAdapter(a app.App) pluginproto.RouteServiceServer {
	// Check if a full handler gets returned
	if p, ok := a.(app.RouteHandlerProvider); ok {
		h, err := p.ProvideRouteHandler()
		if err != nil {
			panic(err)
		}
		if h != nil {
			return &routeAdapter{handler: h}
		}
	}

	return &deprecatedRouteAdapter{app: a}
}

// RouteAdapter implements the v3 route service in terms of an app-sdk App.
//
// Experimental: Plugin protocol v3 is a work in progress and may change or be
// removed without notice.
type deprecatedRouteAdapter struct {
	app app.App
}

// CallRoute implements [pluginproto.RouteServiceServer] by translating the
// request into an app.CustomRouteRequest and delegating to the app-sdk App's
// CallCustomRoute.
func (a *deprecatedRouteAdapter) CallRoute(req *pluginproto.CallRouteRequest, stream grpc.ServerStreamingServer[pluginproto.CallRouteResponse]) error {
	u, err := url.Parse(req.GetUrl())
	if err != nil {
		return sendError(stream, http.StatusBadRequest, err.Error())
	}

	rec := newResponseRecorder(stream)
	customReq := &app.CustomRouteRequest{
		ResourceIdentifier: routeResourceIdentifier(req),
		Path:               req.GetPath(),
		URL:                u,
		Method:             req.GetMethod(),
		Headers:            routeHeaders(req.GetHeaders()),
		Body:               io.NopCloser(bytes.NewReader(req.GetBody())),
	}

	info := &resource.RouteRequestInfo{
		FullIdentifier: customReq.ResourceIdentifier,
	}

	if parent := req.GetResource(); parent != nil {
		customReq.Parent = &app.RawObject{
			Raw: parent.GetRaw(),
		}

		sv := parent.GetDecryptedSecureValues()
		if len(sv) > 0 {
			customReq.DecryptedSecureValues = make(resource.DecryptedSecureValues, len(sv))
			for key, value := range sv {
				customReq.DecryptedSecureValues[key] = resource.RawSecureValue(value)
			}
		}

		info.Parent = parent.GetRaw()
		info.ResourceVersion = parent.GetRv()
		info.DecryptedSecureValues = customReq.DecryptedSecureValues
	}

	ctx := resource.WithRouteRequestInfo(stream.Context(), info)
	if err := a.app.CallCustomRoute(ctx, rec, customReq); err != nil {
		if errors.Is(err, app.ErrCustomRouteNotFound) && !rec.sentHeader {
			return sendError(stream, http.StatusNotFound, "not found")
		}
		return err
	}

	// Send whatever the handler has not flushed. For a handler that never
	// flushes, this is the whole response in a single message.
	rec.Flush()
	return rec.sendErr
}

// RouteAdapter implements the v3 route service in terms of an app-sdk App.
//
// Experimental: Plugin protocol v3 is a work in progress and may change or be
// removed without notice.
type routeAdapter struct {
	handler http.Handler
}

// CallRoute dispatches the original request URL, including its /apis/group/version
// prefix, through the handler and streams the HTTP response over gRPC.
func (a *routeAdapter) CallRoute(req *pluginproto.CallRouteRequest, stream grpc.ServerStreamingServer[pluginproto.CallRouteResponse]) error {
	u, err := url.Parse(req.GetUrl())
	if err != nil {
		return sendError(stream, int32(http.StatusBadRequest), err.Error())
	}
	info := &resource.RouteRequestInfo{FullIdentifier: routeResourceIdentifier(req)}
	if parent := req.GetResource(); parent != nil {
		info.ResourceVersion = parent.GetRv()
		info.Parent = parent.GetRaw()
		if values := parent.GetDecryptedSecureValues(); len(values) > 0 {
			info.DecryptedSecureValues = make(resource.DecryptedSecureValues, len(values))
			for key, value := range values {
				info.DecryptedSecureValues[key] = resource.RawSecureValue(value)
			}
		}
	}
	ctx := resource.WithRouteRequestInfo(stream.Context(), info)
	httpReq, err := http.NewRequestWithContext(ctx, req.GetMethod(), u.String(), bytes.NewReader(req.GetBody()))
	if err != nil {
		return sendError(stream, int32(http.StatusBadRequest), err.Error())
	}
	httpReq.Header = routeHeaders(req.GetHeaders())
	httpReq.RequestURI = u.RequestURI()

	rec := newResponseRecorder(stream)
	a.handler.ServeHTTP(rec, httpReq)
	rec.Flush()
	return rec.sendErr
}

// routeResourceIdentifier builds a resource.FullIdentifier from the parts of
// a CallRouteRequest the v3 protocol provides.
func routeResourceIdentifier(req *pluginproto.CallRouteRequest) resource.FullIdentifier {
	id := resource.FullIdentifier{
		Group:     req.GetGroup(),
		Version:   req.GetVersion(),
		Namespace: req.GetNamespace(),
	}
	if parent := req.GetResource(); parent != nil {
		id.Kind = parent.GetKind()
		id.Plural = parent.GetResource()
		id.Name = parent.GetName()
	}
	return id
}

// routeHeaders flattens the v3 StringList header representation into an http.Header.
func routeHeaders(headers map[string]*pluginproto.StringList) http.Header {
	h := make(http.Header, len(headers))
	for k, v := range headers {
		if v == nil {
			continue
		}
		for _, value := range v.GetValues() {
			h.Add(k, value)
		}
	}
	return h
}

// responseRecorder is an app.CustomRouteResponseWriter that translates the
// response into CallRouteResponse messages. It buffers the body until Flush is
// called, then sends it as one message. The status code and headers are sent
// only in the first message. They are fixed by the first WriteHeader, Write, or Flush.
type responseRecorder struct {
	stream          grpc.ServerStreamingServer[pluginproto.CallRouteResponse]
	header          http.Header
	committedHeader http.Header
	wroteHeader     bool
	body            bytes.Buffer
	statusCode      int
	sentHeader      bool
	sendErr         error
}

var _ http.Flusher = (*responseRecorder)(nil)

func newResponseRecorder(stream grpc.ServerStreamingServer[pluginproto.CallRouteResponse]) *responseRecorder {
	return &responseRecorder{
		stream:     stream,
		header:     make(http.Header),
		statusCode: http.StatusOK,
	}
}

func (r *responseRecorder) Header() http.Header {
	return r.header
}

// Write buffers b until the next Flush. It returns the error from a previous
// failed send, so a handler stops writing once the caller has gone away.
func (r *responseRecorder) Write(b []byte) (int, error) {
	if r.sendErr != nil {
		return 0, r.sendErr
	}
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	return r.body.Write(b)
}

func (r *responseRecorder) WriteHeader(statusCode int) {
	if r.wroteHeader {
		return
	}
	r.wroteHeader = true
	r.committedHeader = r.header.Clone()
	r.statusCode = statusCode
}

// Flush implements [http.Flusher] by sending the buffered body as one
// CallRouteResponse message.
func (r *responseRecorder) Flush() {
	if r.sendErr != nil || r.sentHeader && r.body.Len() == 0 {
		return
	}
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	r.sendErr = r.stream.Send(r.toCallRouteResponse())
	r.body.Reset()
}

func (r *responseRecorder) toCallRouteResponse() *pluginproto.CallRouteResponse {
	rsp := &pluginproto.CallRouteResponse{}
	if r.body.Len() > 0 {
		rsp.SetBody(bytes.Clone(r.body.Bytes()))
	}
	if r.sentHeader {
		return rsp
	}

	headers := make(map[string]*pluginproto.StringList, len(r.committedHeader))
	for k, v := range r.committedHeader {
		sl := &pluginproto.StringList{}
		sl.SetValues(v)
		headers[k] = sl
	}

	code := r.statusCode
	if code < 0 || code > math.MaxInt32 {
		code = http.StatusInternalServerError
	}

	rsp.SetCode(int32(code))
	rsp.SetHeaders(headers)
	r.sentHeader = true
	return rsp
}

func sendError(stream grpc.ServerStreamingServer[pluginproto.CallRouteResponse], code int32, msg string) error {
	rsp := &pluginproto.CallRouteResponse{}
	rsp.SetCode(code)
	if len(msg) > 0 {
		rsp.SetBody([]byte(msg))
	}
	return stream.Send(rsp)
}
