package httpadapter

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/textproto"
	"slices"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	clientv3 "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
)

// HandlerFunc creates an HTTP handler that forwards requests to a
// RouteClient, such as the client returned by grpcplugin.NewClientV3. Use [WithRouteInfo] when the URL path alone does not
// contain the App Platform routing metadata. The HTTP Host is intentionally
// not forwarded; plugin route handlers must not rely on host-based routing.
// Credential headers, such as Authorization, Cookie and X-Grafana-Id, are not
// forwarded either: the caller's identity reaches the plugin only as the
// access token the client adds to each request.
//
// The plugin's response headers are handled as Grafana handles plugin resource
// responses: Set-Cookie, hop-by-hop headers and the headers named in Connection
// are dropped, Content-Security-Policy is "sandbox", and a response without a
// Content-Type, other than a 204, is application/json.
//
// Experimental: Plugin protocol v3 is a work in progress and may change or be
// removed without notice.
func HandlerFunc(client clientv3.RouteClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if client == nil {
			http.Error(w, "route service client is not configured", http.StatusInternalServerError)
			return
		}

		req, err := requestFromHTTP(r)
		if err != nil {
			http.Error(w, "build route request: "+err.Error(), http.StatusInternalServerError)
			return
		}

		stream, err := client.CallRoute(r.Context(), req)
		if err != nil {
			writeError(w, "call route: ", err)
			return
		}

		forwardResponse(w, stream)
	}
}

// credentialHeaders carry the caller's credentials to the host. Forwarding them
// would let a plugin act as the caller outside the delegated access token.
var credentialHeaders = []string{
	"Authorization",
	"Proxy-Authorization",
	"Cookie",
	"X-Grafana-Id",
	"X-Id-Token",
	"X-Access-Token",
}

// isCredentialHeader matches case-insensitively, as hosts may build header
// maps with non-canonical keys.
func isCredentialHeader(key string) bool {
	for _, name := range credentialHeaders {
		if strings.EqualFold(key, name) {
			return true
		}
	}
	return false
}

// maxBodyPrealloc bounds how much of a request body's declared length is
// allocated before it is read, so a request can't claim a large body to make
// the host allocate memory it never sends.
const maxBodyPrealloc = 1 << 20

// readBody uses the declared length as a bounded allocation hint. It still
// reads to EOF when the body is longer or shorter than declared.
func readBody(r *http.Request) ([]byte, error) {
	if r.Body == nil || r.Body == http.NoBody {
		return nil, nil
	}
	if r.ContentLength <= 0 {
		return io.ReadAll(r.Body)
	}
	// One byte more than the body, so reading it to EOF does not grow the
	// buffer.
	b := make([]byte, 0, min(r.ContentLength, maxBodyPrealloc)+1)
	for {
		n, err := r.Body.Read(b[len(b):cap(b)])
		b = b[:len(b)+n]
		if err != nil {
			// As io.ReadAll, which a wrapped EOF does not end either.
			if err == io.EOF { //nolint:errorlint // only a bare EOF ends the stream; a wrapped one is an error //nolint:errorlint // Read returns io.EOF itself.
				return b, nil
			}
			return b, err
		}
		if len(b) == cap(b) {
			// Double capacity to avoid repeatedly copying large bodies.
			b = slices.Grow(b, cap(b))
		}
	}
}

// requestStrings holds a request's string fields, which the generated
// messages keep as pointers, so they take one allocation instead of one
// each.
type requestStrings struct {
	method, path, url, group, version, namespace string
}

func requestFromHTTP(r *http.Request) (*pluginproto.CallRouteRequest, error) {
	body, err := readBody(r)
	if err != nil {
		return nil, err
	}

	headers := make(map[string]*pluginproto.StringList, len(r.Header))
	// Allocated together rather than one per header. The messages are never
	// copied, only referenced in place.
	lists := make([]pluginproto.StringList, len(r.Header))
	for key, values := range r.Header {
		if isCredentialHeader(key) {
			continue
		}
		list := &lists[len(headers)]
		list.SetValues(values)
		headers[key] = list
	}

	strs := &requestStrings{
		method: r.Method,
		// The URL path is a generic fallback. App Platform hosts set the path
		// relative to the registered route in the RouteInfo.
		path: r.URL.Path,
		url:  r.URL.String(),
	}
	build := pluginproto.CallRouteRequest_builder{
		Method:  &strs.method,
		Path:    &strs.path,
		Url:     &strs.url,
		Headers: headers,
	}
	if len(body) > 0 {
		build.Body = body
	}
	if info, ok := RouteInfoFromContext(r.Context()); ok {
		strs.group, strs.version, strs.namespace, strs.path = info.Group, info.Version, info.Namespace, info.Path
		build.Group, build.Version, build.Namespace = &strs.group, &strs.version, &strs.namespace
		build.Resource, err = resourceFromRouteInfo(info)
		if err != nil {
			return nil, err
		}
	}
	return build.Build(), nil
}

// resourceFromRouteInfo fills metadata omitted by hosts using the former
// RouteResource layout. Explicit fields are preserved, including an empty
// group or namespace for core or cluster-scoped resources. The context's
// resource may be shared by requests, so fill a copy rather than changing it.
func resourceFromRouteInfo(info RouteInfo) (*pluginproto.ResourceObject, error) {
	obj := info.Resource
	if obj == nil || (obj.HasGroup() && obj.HasVersion() && obj.HasNamespace() && obj.HasKind() && obj.HasName() && obj.HasRv()) {
		return obj, nil
	}
	obj = proto.CloneOf(obj)
	if !obj.HasGroup() {
		obj.SetGroup(info.Group)
	}
	if !obj.HasVersion() {
		obj.SetVersion(info.Version)
	}
	if !obj.HasNamespace() {
		obj.SetNamespace(info.Namespace)
	}
	if len(obj.GetRaw()) > 0 && (!obj.HasKind() || !obj.HasName() || !obj.HasRv()) {
		var metadata struct {
			Kind     string `json:"kind"`
			Metadata struct {
				Name            string `json:"name"`
				ResourceVersion string `json:"resourceVersion"`
			} `json:"metadata"`
		}
		if err := json.Unmarshal(obj.GetRaw(), &metadata); err != nil {
			return nil, fmt.Errorf("decode route resource metadata: %w", err)
		}
		if !obj.HasKind() && metadata.Kind != "" {
			obj.SetKind(metadata.Kind)
		}
		if !obj.HasName() && metadata.Metadata.Name != "" {
			obj.SetName(metadata.Metadata.Name)
		}
		if !obj.HasRv() && metadata.Metadata.ResourceVersion != "" {
			obj.SetRv(metadata.Metadata.ResourceVersion)
		}
	}
	return obj, nil
}

func forwardResponse(w http.ResponseWriter, stream pluginproto.RouteService_CallRouteClient) {
	wroteHeader := false
	// ResponseController also finds a Flusher behind wrappers that only
	// implement Unwrap, so flushes aren't dropped by middleware.
	controller := http.NewResponseController(w)
	for {
		resp, err := stream.Recv()
		if err == io.EOF { //nolint:errorlint // only a bare EOF ends the stream; a wrapped one is an error
			return
		}
		if err != nil {
			if !wroteHeader {
				writeError(w, "receive route response: ", err)
			}
			return
		}

		if !wroteHeader {
			if err := writeResponseHeader(w, resp); err != nil {
				http.Error(w, "receive route response: "+err.Error(), http.StatusInternalServerError)
				return
			}
			wroteHeader = true
		}

		// The plugin writes its own response, which the adapter forwards as is.
		if _, err := w.Write(resp.GetBody()); err != nil { //nolint:gosec // G705: see above
			return
		}
		// Flushing is best effort: a writer that can't flush still receives
		// the whole response, just not incrementally.
		_ = controller.Flush()
	}
}

// writeError keeps the status of Kubernetes API and gRPC errors, so that, for
// example, a plugin rejecting the caller's token is a 403 rather than a 500.
// Other errors are the host's or plugin's fault and report a 500.
func writeError(w http.ResponseWriter, prefix string, err error) {
	if k8s, ok := err.(apierrors.APIStatus); ok {
		writeStatus(w, k8s.Status())
		return
	}
	if st, ok := status.FromError(err); ok {
		if code, reason, ok := httpStatusFromGRPC(st.Code()); ok {
			writeStatus(w, metav1.Status{
				Status:  metav1.StatusFailure,
				Code:    code,
				Reason:  reason,
				Message: st.Message(),
			})
			return
		}
	}
	http.Error(w, prefix+err.Error(), http.StatusInternalServerError)
}

func writeStatus(w http.ResponseWriter, s metav1.Status) {
	w.Header().Add("Content-Type", "application/json")
	w.WriteHeader(int(s.Code))
	_ = json.NewEncoder(w).Encode(s)
}

// httpStatusFromGRPC maps the codes that describe the caller's request.
// Codes such as FailedPrecondition and Internal describe a misconfigured or
// failing plugin, which the caller cannot fix, and are left as a 500.
func httpStatusFromGRPC(code codes.Code) (int32, metav1.StatusReason, bool) {
	switch code {
	case codes.InvalidArgument, codes.OutOfRange:
		return http.StatusBadRequest, metav1.StatusReasonBadRequest, true
	case codes.Unauthenticated:
		return http.StatusUnauthorized, metav1.StatusReasonUnauthorized, true
	case codes.PermissionDenied:
		return http.StatusForbidden, metav1.StatusReasonForbidden, true
	case codes.NotFound:
		return http.StatusNotFound, metav1.StatusReasonNotFound, true
	case codes.AlreadyExists:
		return http.StatusConflict, metav1.StatusReasonAlreadyExists, true
	case codes.Aborted:
		return http.StatusConflict, metav1.StatusReasonConflict, true
	case codes.ResourceExhausted:
		return http.StatusTooManyRequests, metav1.StatusReasonTooManyRequests, true
	case codes.Unimplemented:
		return http.StatusNotImplemented, metav1.StatusReasonMethodNotAllowed, true
	case codes.Unavailable:
		return http.StatusServiceUnavailable, metav1.StatusReasonServiceUnavailable, true
	case codes.DeadlineExceeded:
		return http.StatusGatewayTimeout, metav1.StatusReasonTimeout, true
	default:
		return 0, "", false
	}
}

func writeResponseHeader(w http.ResponseWriter, resp *pluginproto.CallRouteResponse) error {
	code := int(resp.GetCode())
	if code == 0 {
		code = http.StatusOK
	}
	if code < 100 || code > 999 {
		return errors.New("invalid HTTP status code")
	}

	headers := http.Header{}
	addHeaders(headers, resp.GetHeaders())
	removeResponseHeaders(headers)
	dst := w.Header()
	for key, values := range headers {
		dst[key] = append(dst[key], values...)
	}
	// As Grafana sets for plugin resource responses.
	dst.Set("Content-Security-Policy", "sandbox")
	if code != http.StatusNoContent && dst.Get("Content-Type") == "" {
		dst.Set("Content-Type", "application/json")
	}
	w.WriteHeader(code)
	return nil
}

// hopHeaders are the hop-by-hop headers, which describe one connection and are
// not forwarded. The list is the one Grafana uses for plugin resource
// responses, from net/http/httputil.ReverseProxy.
var hopHeaders = []string{
	"Connection",
	"Proxy-Connection",
	"Keep-Alive",
	"Proxy-Authenticate",
	"Proxy-Authorization",
	"Te",
	"Trailer",
	"Transfer-Encoding",
	"Upgrade",
	"User-Agent",
}

// removeResponseHeaders removes the plugin response headers that Grafana does
// not forward for plugin resources: the headers named in Connection, the
// hop-by-hop headers and Set-Cookie. The keys of h must be canonical.
func removeResponseHeaders(h http.Header) {
	for _, field := range h["Connection"] {
		for name := range strings.SplitSeq(field, ",") {
			if name = textproto.TrimString(name); name != "" {
				delete(h, textproto.CanonicalMIMEHeaderKey(name))
			}
		}
	}
	for _, name := range hopHeaders {
		delete(h, name)
	}
	delete(h, "Set-Cookie")
}

// addHeaders appends each header's values in one operation, preserving any
// values already set by the host without aliasing the plugin's slices.
func addHeaders(h http.Header, headers map[string]*pluginproto.StringList) {
	for key, list := range headers {
		values := list.GetValues()
		if len(values) == 0 {
			continue
		}
		key = textproto.CanonicalMIMEHeaderKey(key)
		h[key] = append(h[key], values...)
	}
}
