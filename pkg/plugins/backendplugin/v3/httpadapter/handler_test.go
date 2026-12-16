package httpadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
)

func TestHandlerFunc(t *testing.T) {
	parent := &pluginproto.ResourceObject{}
	parent.SetResource("widgets")
	parent.SetRaw([]byte(`{"apiVersion":"example.grafana.app/v1alpha1","kind":"Widget","metadata":{"name":"widget-1","namespace":"tenant-1","resourceVersion":"42"},"spec":{}}`))
	parent.SetDecryptedSecureValues(map[string]string{"token": "secret"})
	original := proto.CloneOf(parent)

	grpcClient := &testRouteServiceClient{
		stream: &testCallRouteResponseReceiver{responses: []*pluginproto.CallRouteResponse{
			callRouteResponse(http.StatusCreated, map[string][]string{
				"X-Response": {"one", "two"},
			}, []byte("hello ")),
			callRouteResponse(0, nil, []byte("world")),
		}},
	}
	handler := HandlerFunc(grpcClient)

	ctx := WithRouteInfo(t.Context(), RouteInfo{
		Group:     "example.grafana.app",
		Version:   "v1alpha1",
		Namespace: "tenant-1",
		Path:      "widgets/widget-1/render",
		Resource:  parent,
	})
	req := httptest.NewRequest(http.MethodPost, "/route?query=1", strings.NewReader("request body")).WithContext(ctx)
	req.Header.Add("X-Request", "one")
	req.Header.Add("X-Request", "two")
	// Credentials must not reach the plugin, whatever the header key's case.
	req.Header.Set("Authorization", "Bearer user-token")
	req.Header.Set("Cookie", "grafana_session=secret")
	req.Header.Set("X-Grafana-Id", "user-id-token")
	req.Header["x-access-token"] = []string{"access-token"}
	req.Header["proxy-authorization"] = []string{"Basic secret"}
	req.Header.Set("X-Id-Token", "user-id-token")
	recorder := httptest.NewRecorder()

	handler(recorder, req)

	require.Same(t, ctx, grpcClient.ctx)
	require.Equal(t, http.MethodPost, grpcClient.req.GetMethod())
	require.Equal(t, "example.grafana.app", grpcClient.req.GetGroup())
	require.Equal(t, "v1alpha1", grpcClient.req.GetVersion())
	require.Equal(t, "tenant-1", grpcClient.req.GetNamespace())
	require.Equal(t, "widgets/widget-1/render", grpcClient.req.GetPath())
	require.Equal(t, "/route?query=1", grpcClient.req.GetUrl())
	require.Equal(t, []string{"one", "two"}, grpcClient.req.GetHeaders()["X-Request"].GetValues())
	require.Len(t, grpcClient.req.GetHeaders(), 1, "only non-credential headers are forwarded: %v", grpcClient.req.GetHeaders())
	require.Equal(t, "request body", string(grpcClient.req.GetBody()))
	gotResource := grpcClient.req.GetResource()
	require.Equal(t, "example.grafana.app", gotResource.GetGroup())
	require.Equal(t, "v1alpha1", gotResource.GetVersion())
	require.Equal(t, "Widget", gotResource.GetKind())
	require.Equal(t, "widgets", gotResource.GetResource())
	require.Equal(t, "tenant-1", gotResource.GetNamespace())
	require.Equal(t, "widget-1", gotResource.GetName())
	require.Equal(t, "42", gotResource.GetRv())
	require.Equal(t, parent.GetRaw(), gotResource.GetRaw())
	require.Equal(t, parent.GetDecryptedSecureValues(), gotResource.GetDecryptedSecureValues())
	require.True(t, proto.Equal(original, parent), "the shared context resource must not be modified")

	result := recorder.Result()
	defer func() { _ = result.Body.Close() }()
	responseBody, err := io.ReadAll(result.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, result.StatusCode)
	require.Equal(t, []string{"one", "two"}, result.Header.Values("X-Response"))
	require.Equal(t, "sandbox", result.Header.Get("Content-Security-Policy"))
	require.Equal(t, "hello world", string(responseBody))
	require.True(t, recorder.Flushed)
}

func TestHandlerFuncResponseHeaders(t *testing.T) {
	serve := func(t *testing.T, code int, headers map[string][]string) http.Header {
		t.Helper()
		handler := HandlerFunc(&testRouteServiceClient{
			stream: &testCallRouteResponseReceiver{responses: []*pluginproto.CallRouteResponse{
				callRouteResponse(code, headers, nil),
			}},
		})
		recorder := httptest.NewRecorder()
		recorder.Header().Set("Vary", "Accept")
		handler(recorder, httptest.NewRequest(http.MethodGet, "/route", nil))
		return recorder.Result().Header
	}

	t.Run("handled as plugin resource responses are", func(t *testing.T) {
		h := serve(t, http.StatusOK, map[string][]string{
			"set-cookie":              {"grafana_session=plugin"},
			"Connection":              {"X-Hop, keep-alive"},
			"X-Hop":                   {"one"},
			"Keep-Alive":              {"timeout=5"},
			"Transfer-Encoding":       {"chunked"},
			"Upgrade":                 {"websocket"},
			"Content-Security-Policy": {"default-src *"},
			"Content-Type":            {"text/html"},
			"Vary":                    {"Origin"},
			"X-Plugin":                {"kept"},
		})
		for _, name := range []string{"Set-Cookie", "Connection", "X-Hop", "Keep-Alive", "Transfer-Encoding", "Upgrade"} {
			require.NotContains(t, h, name)
		}
		require.Equal(t, []string{"sandbox"}, h.Values("Content-Security-Policy"), "the header is the one Grafana sets")
		require.Equal(t, "text/html", h.Get("Content-Type"))
		require.Equal(t, []string{"Accept", "Origin"}, h.Values("Vary"), "host headers are kept")
		require.Equal(t, "kept", h.Get("X-Plugin"))
	})

	t.Run("default content type", func(t *testing.T) {
		require.Equal(t, "application/json", serve(t, http.StatusOK, nil).Get("Content-Type"))
		require.Empty(t, serve(t, http.StatusNoContent, nil).Values("Content-Type"))
		require.Equal(t, "sandbox", serve(t, http.StatusNoContent, nil).Get("Content-Security-Policy"))
	})
}

func TestHandlerFuncUsesURLPathWithoutRouteInfo(t *testing.T) {
	grpcClient := &testRouteServiceClient{
		stream: &testCallRouteResponseReceiver{},
	}
	recorder := httptest.NewRecorder()

	HandlerFunc(grpcClient)(recorder, httptest.NewRequest(http.MethodGet, "/route?query=1", nil))

	require.Equal(t, "/route", grpcClient.req.GetPath())
	require.Empty(t, grpcClient.req.GetGroup())
	require.Empty(t, grpcClient.req.GetVersion())
	require.Empty(t, grpcClient.req.GetNamespace())
	require.False(t, grpcClient.req.HasGroup())
	require.False(t, grpcClient.req.HasVersion())
	require.False(t, grpcClient.req.HasNamespace())
	require.False(t, grpcClient.req.HasBody(), "an empty body is not sent")
}

func TestRequestFromHTTPEmptyRouteInfo(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/fallback", nil)
	req = req.WithContext(WithRouteInfo(req.Context(), RouteInfo{}))
	got, err := requestFromHTTP(req)
	require.NoError(t, err)
	// Empty routing fields still have explicit protobuf presence and override
	// the URL path when RouteInfo is supplied.
	require.True(t, got.HasGroup())
	require.True(t, got.HasVersion())
	require.True(t, got.HasNamespace())
	require.True(t, got.HasPath())
	require.Empty(t, got.GetPath())
	require.False(t, got.HasBody())
	require.Nil(t, got.GetResource(), "a non-subresource route must not acquire a resource")
}

func TestRequestFromHTTPResourceMetadata(t *testing.T) {
	for _, tc := range []struct {
		name     string
		resource *pluginproto.ResourceObject
		want     *pluginproto.ResourceObject
		wantErr  bool
	}{
		{
			name: "explicit metadata preserves empty core group and cluster namespace",
			resource: pluginproto.ResourceObject_builder{
				Group: new(""), Version: new("v1"), Namespace: new(""),
				Kind: new("Node"), Resource: new("nodes"), Name: new("node-1"), Rv: new("7"),
			}.Build(),
			want: pluginproto.ResourceObject_builder{
				Group: new(""), Version: new("v1"), Namespace: new(""),
				Kind: new("Node"), Resource: new("nodes"), Name: new("node-1"), Rv: new("7"),
			}.Build(),
		},
		{
			name:     "missing kind is not guessed from the plural",
			resource: pluginproto.ResourceObject_builder{Resource: new("people"), Name: new("someone")}.Build(),
			want: pluginproto.ResourceObject_builder{
				Group: new("example.grafana.app"), Version: new("v2"), Namespace: new("tenant-1"),
				Resource: new("people"), Name: new("someone"),
			}.Build(),
		},
		{
			name: "explicit fields survive metadata completion",
			resource: pluginproto.ResourceObject_builder{
				Resource: new("widgets"), Name: new("widget-1"), Rv: new("42"),
				Raw: []byte(`{"kind":"Widget","metadata":{"name":"ignored","resourceVersion":"ignored"}}`),
			}.Build(),
			want: pluginproto.ResourceObject_builder{
				Group: new("example.grafana.app"), Version: new("v2"), Namespace: new("tenant-1"),
				Kind: new("Widget"), Resource: new("widgets"), Name: new("widget-1"), Rv: new("42"),
				Raw: []byte(`{"kind":"Widget","metadata":{"name":"ignored","resourceVersion":"ignored"}}`),
			}.Build(),
		},
		{
			name:     "invalid raw metadata fails before forwarding",
			resource: pluginproto.ResourceObject_builder{Resource: new("widgets"), Raw: []byte(`{"kind":`)}.Build(),
			wantErr:  true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := proto.CloneOf(tc.resource)
			info := RouteInfo{Group: "example.grafana.app", Version: "v2", Namespace: "tenant-1", Resource: tc.resource}
			req := httptest.NewRequest(http.MethodGet, "/route", nil)
			req = req.WithContext(WithRouteInfo(req.Context(), info))
			got, err := requestFromHTTP(req)
			require.True(t, proto.Equal(original, tc.resource))
			if tc.wantErr {
				require.ErrorContains(t, err, "decode route resource metadata")
				require.Nil(t, got)
				return
			}
			require.NoError(t, err)
			require.True(t, proto.Equal(tc.want, got.GetResource()), "resource metadata must be preserved")
		})
	}
}

// readBody sizes its buffer from the declared length, but reads what the body
// holds, as io.ReadAll does, since a request built in process can declare a
// length its body does not have.
func TestReadBody(t *testing.T) {
	body := strings.Repeat("0123456789", 100)
	largeBody := strings.Repeat("x", maxBodyPrealloc+1)
	for _, tc := range []struct {
		name          string
		body          io.Reader
		contentLength int64
		want          string
	}{
		{"no body", http.NoBody, 0, ""},
		{"declared length", strings.NewReader(body), int64(len(body)), body},
		{"unknown length", strings.NewReader(body), -1, body},
		{"zero declared length", strings.NewReader(body), 0, body},
		{"empty with declared length", strings.NewReader(""), 100, ""},
		{"longer than declared", strings.NewReader(body), 10, body},
		{"shorter than declared", strings.NewReader(body), int64(len(body)) * 2, body},
		{"declared beyond the preallocation", strings.NewReader(body), maxBodyPrealloc * 4, body},
		{"body beyond the preallocation", strings.NewReader(largeBody), int64(len(largeBody)), largeBody},
		{"read one byte at a time", iotest.OneByteReader(strings.NewReader(body)), int64(len(body)), body},
		{"data and EOF together", iotest.DataErrReader(strings.NewReader(body)), int64(len(body)), body},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/route", nil)
			req.Body = io.NopCloser(tc.body)
			req.ContentLength = tc.contentLength
			got, err := readBody(req)
			require.NoError(t, err)
			require.Equal(t, tc.want, string(got))
		})
	}

	t.Run("nil body", func(t *testing.T) {
		got, err := readBody(&http.Request{})
		require.NoError(t, err)
		require.Nil(t, got)
	})

	t.Run("read error", func(t *testing.T) {
		readErr := errors.New("read failed")
		req := httptest.NewRequest(http.MethodPost, "/route", nil)
		req.Body = io.NopCloser(io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(readErr)))
		req.ContentLength = 100
		got, err := readBody(req)
		require.ErrorIs(t, err, readErr)
		require.Equal(t, "partial", string(got))
	})

	t.Run("wrapped EOF is an error", func(t *testing.T) {
		wrapped := fmt.Errorf("wrapped: %w", io.EOF)
		req := httptest.NewRequest(http.MethodPost, "/route", nil)
		req.Body = io.NopCloser(iotest.ErrReader(wrapped))
		req.ContentLength = 100
		_, err := readBody(req)
		require.ErrorIs(t, err, wrapped)
	})
}

// Each header the plugin returns is added as http.Header.Add would add it.
func TestAddHeaders(t *testing.T) {
	h := http.Header{"Vary": {"Accept"}}
	headers := callRouteResponse(0, map[string][]string{
		"vary":          {"Origin"},
		"x-plugin":      {"one"},
		"X-Plugin":      {"two"},
		"Cache-Control": {"no-store", "private"},
		"X-Empty":       {},
	}, nil).GetHeaders()
	addHeaders(h, headers)

	require.Equal(t, []string{"Accept", "Origin"}, h["Vary"])
	require.ElementsMatch(t, []string{"one", "two"}, h["X-Plugin"])
	require.Equal(t, []string{"no-store", "private"}, h["Cache-Control"])
	require.NotContains(t, h, "X-Empty")

	// Middleware may modify response headers without changing the source
	// protobuf message, which a client could retain or reuse.
	h["Cache-Control"][0] = "public"
	require.Equal(t, []string{"no-store", "private"}, headers["Cache-Control"].GetValues())

	// Adding to one key must not change another's values.
	before := map[string][]string{}
	for key, values := range h {
		before[key] = slices.Clone(values)
	}
	for key := range h {
		h.Add(key, "added")
		for other, values := range before {
			if other != key {
				require.Equal(t, values, h[other], "adding to %s changed %s", key, other)
			}
		}
		before[key] = slices.Clone(h[key])
	}
}

func TestHandlerFuncCallError(t *testing.T) {
	t.Run("Kubernetes API error", func(t *testing.T) {
		grpcClient := &testRouteServiceClient{err: apierrors.NewBadRequest("invalid route request")}
		recorder := httptest.NewRecorder()

		HandlerFunc(grpcClient)(recorder, httptest.NewRequest(http.MethodGet, "/route", nil))

		require.Equal(t, http.StatusBadRequest, recorder.Code)
		require.Equal(t, "application/json", recorder.Header().Get("Content-Type"))

		var status metav1.Status
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &status))
		require.Equal(t, metav1.StatusReasonBadRequest, status.Reason)
		require.Equal(t, "invalid route request", status.Message)
	})

	t.Run("gRPC error", func(t *testing.T) {
		grpcClient := &testRouteServiceClient{err: grpcstatus.Error(codes.Unauthenticated, "invalid access token")}
		recorder := httptest.NewRecorder()

		HandlerFunc(grpcClient)(recorder, httptest.NewRequest(http.MethodGet, "/route", nil))

		require.Equal(t, http.StatusUnauthorized, recorder.Code)
		var status metav1.Status
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &status))
		require.Equal(t, metav1.StatusReasonUnauthorized, status.Reason)
		require.Equal(t, "invalid access token", status.Message)
	})

	t.Run("generic error", func(t *testing.T) {
		grpcClient := &testRouteServiceClient{err: errors.New("call failed")}
		recorder := httptest.NewRecorder()

		HandlerFunc(grpcClient)(recorder, httptest.NewRequest(http.MethodGet, "/route", nil))

		require.Equal(t, http.StatusInternalServerError, recorder.Code)
		require.Contains(t, recorder.Body.String(), "call failed")
	})
}

func TestHandlerFuncErrors(t *testing.T) {
	t.Run("client is not configured", func(t *testing.T) {
		recorder := httptest.NewRecorder()

		HandlerFunc(nil)(recorder, httptest.NewRequest(http.MethodGet, "/route", nil))

		require.Equal(t, http.StatusInternalServerError, recorder.Code)
		require.Contains(t, recorder.Body.String(), "route service client is not configured")
	})

	t.Run("request body cannot be read", func(t *testing.T) {
		grpcClient := &testRouteServiceClient{}
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/route", nil)
		req.Body = io.NopCloser(&testErrorReader{err: errors.New("read failed")})

		HandlerFunc(grpcClient)(recorder, req)

		require.Equal(t, http.StatusInternalServerError, recorder.Code)
		require.Contains(t, recorder.Body.String(), "read failed")
		require.Nil(t, grpcClient.req)
	})

	t.Run("response cannot be received before headers", func(t *testing.T) {
		grpcClient := &testRouteServiceClient{
			stream: &testCallRouteResponseReceiver{err: errors.New("receive failed")},
		}
		recorder := httptest.NewRecorder()

		HandlerFunc(grpcClient)(recorder, httptest.NewRequest(http.MethodGet, "/route", nil))

		require.Equal(t, http.StatusInternalServerError, recorder.Code)
		require.Contains(t, recorder.Body.String(), "receive failed")
	})

	t.Run("response rejected with gRPC status before headers", func(t *testing.T) {
		for _, tt := range []struct {
			code   codes.Code
			want   int
			reason metav1.StatusReason
		}{
			{codes.PermissionDenied, http.StatusForbidden, metav1.StatusReasonForbidden},
			{codes.Unauthenticated, http.StatusUnauthorized, metav1.StatusReasonUnauthorized},
			{codes.InvalidArgument, http.StatusBadRequest, metav1.StatusReasonBadRequest},
			{codes.NotFound, http.StatusNotFound, metav1.StatusReasonNotFound},
		} {
			t.Run(tt.code.String(), func(t *testing.T) {
				grpcClient := &testRouteServiceClient{
					stream: &testCallRouteResponseReceiver{err: grpcstatus.Error(tt.code, "access token does not cover the requested namespace")},
				}
				recorder := httptest.NewRecorder()

				HandlerFunc(grpcClient)(recorder, httptest.NewRequest(http.MethodGet, "/route", nil))

				require.Equal(t, tt.want, recorder.Code)
				require.Equal(t, "application/json", recorder.Header().Get("Content-Type"))
				var status metav1.Status
				require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &status))
				require.Equal(t, tt.reason, status.Reason)
				require.Equal(t, int32(tt.want), status.Code)
				require.Equal(t, "access token does not cover the requested namespace", status.Message)
			})
		}
	})

	t.Run("plugin failure with gRPC status is a server error", func(t *testing.T) {
		for _, code := range []codes.Code{codes.Internal, codes.FailedPrecondition, codes.Unknown} {
			t.Run(code.String(), func(t *testing.T) {
				grpcClient := &testRouteServiceClient{
					stream: &testCallRouteResponseReceiver{err: grpcstatus.Error(code, "authentication failed")},
				}
				recorder := httptest.NewRecorder()

				HandlerFunc(grpcClient)(recorder, httptest.NewRequest(http.MethodGet, "/route", nil))

				require.Equal(t, http.StatusInternalServerError, recorder.Code)
				require.Contains(t, recorder.Body.String(), "receive route response: ")
			})
		}
	})

	t.Run("response cannot be received after headers", func(t *testing.T) {
		grpcClient := &testRouteServiceClient{
			stream: &testCallRouteResponseReceiver{
				responses: []*pluginproto.CallRouteResponse{callRouteResponse(http.StatusOK, nil, []byte("partial"))},
				err:       errors.New("receive failed"),
			},
		}
		recorder := httptest.NewRecorder()

		HandlerFunc(grpcClient)(recorder, httptest.NewRequest(http.MethodGet, "/route", nil))

		require.Equal(t, http.StatusOK, recorder.Code)
		require.Equal(t, "partial", recorder.Body.String())
	})

	t.Run("response has invalid status", func(t *testing.T) {
		grpcClient := &testRouteServiceClient{
			stream: &testCallRouteResponseReceiver{
				responses: []*pluginproto.CallRouteResponse{callRouteResponse(1000, nil, nil)},
			},
		}
		recorder := httptest.NewRecorder()

		HandlerFunc(grpcClient)(recorder, httptest.NewRequest(http.MethodGet, "/route", nil))

		require.Equal(t, http.StatusInternalServerError, recorder.Code)
		require.Contains(t, recorder.Body.String(), "invalid HTTP status code")
	})
}

func TestHandlerFuncResponseWriterVariants(t *testing.T) {
	t.Run("defaults status and supports a writer without flush", func(t *testing.T) {
		grpcClient := &testRouteServiceClient{
			stream: &testCallRouteResponseReceiver{
				responses: []*pluginproto.CallRouteResponse{callRouteResponse(0, nil, []byte("response"))},
			},
		}
		writer := newTestHTTPResponseWriter(nil)

		HandlerFunc(grpcClient)(writer, httptest.NewRequest(http.MethodGet, "/route", nil))

		require.Equal(t, http.StatusOK, writer.status)
		require.Equal(t, "response", writer.body.String())
	})

	t.Run("flushes through a wrapper that only implements Unwrap", func(t *testing.T) {
		grpcClient := &testRouteServiceClient{
			stream: &testCallRouteResponseReceiver{
				responses: []*pluginproto.CallRouteResponse{callRouteResponse(http.StatusOK, nil, []byte("response"))},
			},
		}
		recorder := httptest.NewRecorder()

		HandlerFunc(grpcClient)(&testUnwrappingResponseWriter{ResponseWriter: recorder}, httptest.NewRequest(http.MethodGet, "/route", nil))

		require.True(t, recorder.Flushed)
		require.Equal(t, "response", recorder.Body.String())
	})

	t.Run("stops when writing the response fails", func(t *testing.T) {
		writeErr := errors.New("write failed")
		grpcClient := &testRouteServiceClient{
			stream: &testCallRouteResponseReceiver{
				responses: []*pluginproto.CallRouteResponse{callRouteResponse(http.StatusOK, nil, []byte("response"))},
			},
		}
		writer := newTestHTTPResponseWriter(writeErr)

		HandlerFunc(grpcClient)(writer, httptest.NewRequest(http.MethodGet, "/route", nil))

		require.Equal(t, http.StatusOK, writer.status)
		require.True(t, writer.writeCalled)
	})
}

type testRouteServiceClient struct {
	ctx    context.Context
	req    *pluginproto.CallRouteRequest
	stream grpc.ServerStreamingClient[pluginproto.CallRouteResponse]
	err    error
}

func (c *testRouteServiceClient) CallRoute(ctx context.Context, req *pluginproto.CallRouteRequest) (grpc.ServerStreamingClient[pluginproto.CallRouteResponse], error) {
	c.ctx = ctx
	c.req = req
	return c.stream, c.err
}

type testCallRouteResponseReceiver struct {
	grpc.ClientStream
	responses []*pluginproto.CallRouteResponse
	err       error
}

func (r *testCallRouteResponseReceiver) Recv() (*pluginproto.CallRouteResponse, error) {
	if len(r.responses) == 0 {
		if r.err != nil {
			return nil, r.err
		}
		return nil, io.EOF
	}
	response := r.responses[0]
	r.responses = r.responses[1:]
	return response, nil
}

type testErrorReader struct {
	err error
}

func (r *testErrorReader) Read([]byte) (int, error) {
	return 0, r.err
}

type testHTTPResponseWriter struct {
	header      http.Header
	status      int
	body        strings.Builder
	writeErr    error
	writeCalled bool
}

func newTestHTTPResponseWriter(writeErr error) *testHTTPResponseWriter {
	return &testHTTPResponseWriter{
		header:   make(http.Header),
		writeErr: writeErr,
	}
}

func (w *testHTTPResponseWriter) Header() http.Header {
	return w.header
}

func (w *testHTTPResponseWriter) Write(body []byte) (int, error) {
	w.writeCalled = true
	if w.writeErr != nil {
		return 0, w.writeErr
	}
	return w.body.Write(body)
}

func (w *testHTTPResponseWriter) WriteHeader(status int) {
	w.status = status
}

// testUnwrappingResponseWriter hides the wrapped writer's optional interfaces,
// as middleware wrappers typically do, but exposes it through Unwrap.
type testUnwrappingResponseWriter struct {
	http.ResponseWriter
}

func (w *testUnwrappingResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func callRouteResponse(code int, headers map[string][]string, body []byte) *pluginproto.CallRouteResponse {
	response := &pluginproto.CallRouteResponse{}
	if code != 0 {
		response.SetCode(int32(code)) //nolint:gosec // Test status codes are constants in the valid HTTP range.
	}
	if headers != nil {
		protoHeaders := make(map[string]*pluginproto.StringList, len(headers))
		for key, values := range headers {
			protoHeaders[key] = pluginproto.StringList_builder{Values: values}.Build()
		}
		response.SetHeaders(protoHeaders)
	}
	if body != nil {
		response.SetBody(body)
	}
	return response
}
