package httpadapter

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"

	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
)

func TestHTTPRouteHandler(t *testing.T) {
	t.Run("Given HTTP route handler and calling CallRoute", func(t *testing.T) {
		testSender := newTestCallRouteResponseSender()
		httpHandler := &testHTTPHandler{
			responseHeaders: map[string][]string{
				"X-Header-Out-1": {"A", "B"},
				"X-Header-Out-2": {"C"},
			},
			responseData: map[string]interface{}{
				"message": "hello client",
			},
			responseStatus: http.StatusCreated,
		}
		resourceHandler := NewServer(httpHandler)

		jsonMap := map[string]interface{}{
			"message": "hello server",
		}
		reqBody, err := json.Marshal(&jsonMap)
		require.NoError(t, err)

		parent := pluginproto.ResourceObject_builder{
			Group: new("my-plugin"), Version: new("v1alpha1"), Kind: new("Widget"), Namespace: new("tenant-1"),
			Resource:              new("widgets"),
			Name:                  new("widget-1"),
			Rv:                    new("42"),
			Raw:                   []byte(`{"spec":{"enabled":true}}`),
			DecryptedSecureValues: map[string]string{"token": "secret"},
		}.Build()
		req := pluginproto.CallRouteRequest_builder{
			Group:     new("my-plugin"),
			Version:   new("v1alpha1"),
			Namespace: new("tenant-1"),
			Resource:  parent,
			Method:    new(http.MethodPost),
			Path:      new("path"),
			Url:       new("/api/plugins/plugin-abc/resources/path?query=1"),
			Headers: map[string]*pluginproto.StringList{
				"X-Header-In-1": pluginproto.StringList_builder{Values: []string{"D", "E"}}.Build(),
				"X-Header-In-2": pluginproto.StringList_builder{Values: []string{"F"}}.Build(),
			},
			Body: reqBody,
		}.Build()
		err = resourceHandler.CallRoute(req, testSender)
		require.NoError(t, err)
		require.Equal(t, 1, httpHandler.callerCount)

		t.Run("Should provide expected request to http handler", func(t *testing.T) {
			require.NotNil(t, httpHandler.req)
			require.Equal(t, "/path?query=1", httpHandler.req.URL.String())
			require.Equal(t, req.GetMethod(), httpHandler.req.Method)
			require.Contains(t, httpHandler.req.Header, "X-Header-In-1")
			require.Equal(t, []string{"D", "E"}, httpHandler.req.Header["X-Header-In-1"])
			require.Contains(t, httpHandler.req.Header, "X-Header-In-2")
			require.Equal(t, []string{"F"}, httpHandler.req.Header["X-Header-In-2"])
			require.NotNil(t, httpHandler.req.Body)
			defer func() { _ = httpHandler.req.Body.Close() }()
			actualBodyBytes, err := io.ReadAll(httpHandler.req.Body)
			require.NoError(t, err)
			var actualJSONMap map[string]interface{}
			err = json.Unmarshal(actualBodyBytes, &actualJSONMap)
			require.NoError(t, err)
			require.Contains(t, actualJSONMap, "message")
			require.Equal(t, "hello server", actualJSONMap["message"])
		})

		t.Run("Should return expected response from http handler", func(t *testing.T) {
			require.Len(t, testSender.respMessages, 1)
			resp := testSender.respMessages[0]
			require.NotNil(t, resp)
			require.NoError(t, httpHandler.writeErr)
			require.NotNil(t, resp)
			require.Equal(t, int32(http.StatusCreated), resp.GetCode())
			require.Contains(t, resp.GetHeaders(), "X-Header-Out-1")
			require.Equal(t, []string{"A", "B"}, resp.GetHeaders()["X-Header-Out-1"].GetValues())
			require.Contains(t, resp.GetHeaders(), "X-Header-Out-2")
			require.Equal(t, []string{"C"}, resp.GetHeaders()["X-Header-Out-2"].GetValues())
			var actualJSONMap map[string]interface{}
			err = json.Unmarshal(resp.GetBody(), &actualJSONMap)
			require.NoError(t, err)
			require.Contains(t, actualJSONMap, "message")
			require.Equal(t, "hello client", actualJSONMap["message"])
		})

		t.Run("Should provide the parent resource in the request context", func(t *testing.T) {
			require.NotNil(t, httpHandler.req)
			require.Same(t, parent, ResourceFromContext(httpHandler.req.Context()))

			info, ok := RouteInfoFromContext(httpHandler.req.Context())
			require.True(t, ok)
			require.Equal(t, req.GetGroup(), info.Group)
			require.Equal(t, req.GetVersion(), info.Version)
			require.Equal(t, req.GetNamespace(), info.Namespace)
			require.Equal(t, req.GetPath(), info.Path)
			require.Same(t, parent, info.Resource)
		})
	})

	t.Run("Given streaming HTTP route handler and calling CallRoute", func(t *testing.T) {
		testSender := newTestCallRouteResponseSender()
		httpHandler := &testStreamingHTTPHandler{
			responseHeaders: map[string][]string{
				"X-Header-Out-1": {"A", "B"},
				"X-Header-Out-2": {"C"},
			},
			responseData: [][]byte{
				[]byte("hello"),
				[]byte("world"),
				[]byte("bye bye"),
			},
			responseStatus: http.StatusOK,
		}
		resourceHandler := NewServer(httpHandler)
		req := pluginproto.CallRouteRequest_builder{
			Group:  new("my-plugin"),
			Method: new(http.MethodPost),
			Path:   new("path"),
			Url:    new("/api/plugins/plugin-abc/resources/path?query=1"),
			Headers: map[string]*pluginproto.StringList{
				"X-Header-In-1": pluginproto.StringList_builder{Values: []string{"D", "E"}}.Build(),
				"X-Header-In-2": pluginproto.StringList_builder{Values: []string{"F"}}.Build(),
			},
		}.Build()
		err := resourceHandler.CallRoute(req, testSender)
		require.NoError(t, err)
		require.Equal(t, 1, httpHandler.callerCount)

		t.Run("Should return expected response from http handler", func(t *testing.T) {
			require.Len(t, testSender.respMessages, 3)
			resp1 := testSender.respMessages[0]
			require.NotNil(t, resp1)
			require.NoError(t, httpHandler.writeErr)
			require.NotNil(t, resp1)
			require.Equal(t, int32(http.StatusOK), resp1.GetCode())
			require.Contains(t, resp1.GetHeaders(), "X-Header-Out-1")
			require.Equal(t, []string{"A", "B"}, resp1.GetHeaders()["X-Header-Out-1"].GetValues())
			require.Contains(t, resp1.GetHeaders(), "X-Header-Out-2")
			require.Equal(t, []string{"C"}, resp1.GetHeaders()["X-Header-Out-2"].GetValues())
			require.Equal(t, "hello", string(resp1.GetBody()))

			resp2 := testSender.respMessages[1]
			require.NotNil(t, resp2)
			require.Equal(t, "world", string(resp2.GetBody()))

			resp3 := testSender.respMessages[2]
			require.NotNil(t, resp3)
			require.Equal(t, "bye bye", string(resp3.GetBody()))
		})
	})
}

func TestServeMuxHandler(t *testing.T) {
	t.Run("Given HTTP route ServeMux handler and calling CallRoute", func(t *testing.T) {
		testSender := newTestCallRouteResponseSender()
		mux := http.NewServeMux()
		handlerWasCalled := false
		mux.HandleFunc("/test", func(_ http.ResponseWriter, _ *http.Request) {
			handlerWasCalled = true
		})
		resourceHandler := NewServer(mux)

		req := pluginproto.CallRouteRequest_builder{
			Group:  new("my-plugin"),
			Method: new(http.MethodGet),
			Path:   new("test"),
			Url:    new("/test?query=1"),
		}.Build()
		err := resourceHandler.CallRoute(req, testSender)
		require.NoError(t, err)
		require.True(t, handlerWasCalled)
	})
}

func TestCallRouteErrors(t *testing.T) {
	tests := []struct {
		name string
		req  *pluginproto.CallRouteRequest
	}{
		{
			name: "invalid URL",
			req: pluginproto.CallRouteRequest_builder{
				Method: new(http.MethodGet),
				Url:    new("%"),
			}.Build(),
		},
		{
			name: "invalid HTTP method",
			req: pluginproto.CallRouteRequest_builder{
				Method: new("invalid\nmethod"),
				Url:    new("/valid"),
			}.Build(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			handler := NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				called = true
			}))

			err := handler.CallRoute(tt.req, newTestCallRouteResponseSender())

			require.Error(t, err)
			require.False(t, called)
		})
	}
}

func TestCallRouteReturnsStreamSendError(t *testing.T) {
	sender := newTestCallRouteResponseSender()
	sender.sendErr = errors.New("send failed")
	handler := NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		_, err := rw.Write([]byte("response"))
		require.NoError(t, err)
	}))
	req := pluginproto.CallRouteRequest_builder{
		Method: new(http.MethodGet),
		Path:   new("test"),
		Url:    new("/test"),
	}.Build()

	err := handler.CallRoute(req, sender)

	require.ErrorIs(t, err, sender.sendErr)
}

func TestCallRouteWithoutOptionalRequestFields(t *testing.T) {
	type contextKey struct{}
	ctx := context.WithValue(t.Context(), contextKey{}, "context value")
	sender := newTestCallRouteResponseSender()
	sender.ctx = ctx

	handler := NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		require.Equal(t, "/already-absolute", req.URL.String())
		require.Equal(t, "context value", req.Context().Value(contextKey{}))
		require.Nil(t, ResourceFromContext(req.Context()))
		require.Empty(t, req.Header)
		rw.WriteHeader(http.StatusNoContent)
	}))
	req := pluginproto.CallRouteRequest_builder{
		Method: new(http.MethodGet),
		Path:   new("/already-absolute"),
		Url:    new("/already-absolute"),
	}.Build()

	err := handler.CallRoute(req, sender)

	require.NoError(t, err)
	require.Len(t, sender.respMessages, 1)
	require.Equal(t, int32(http.StatusNoContent), sender.respMessages[0].GetCode())
}

func TestResourceFromContextIgnoresUnexpectedValue(t *testing.T) {
	ctx := context.WithValue(t.Context(), routeInfoKey{}, "not route info")

	require.Nil(t, ResourceFromContext(ctx))
}

type testHTTPHandler struct {
	responseStatus  int
	responseHeaders map[string][]string
	responseData    map[string]interface{}
	callerCount     int
	req             *http.Request
	writeErr        error
}

func (h *testHTTPHandler) ServeHTTP(rw http.ResponseWriter, req *http.Request) {
	h.callerCount++
	h.req = req

	if h.responseHeaders != nil {
		for k, values := range h.responseHeaders {
			for _, v := range values {
				rw.Header().Add(k, v)
			}
		}
	}

	if h.responseStatus != 0 {
		rw.WriteHeader(h.responseStatus)
	} else {
		rw.WriteHeader(200)
	}

	if h.responseData != nil {
		body, _ := json.Marshal(&h.responseData)
		_, h.writeErr = rw.Write(body)
	}
}

type testStreamingHTTPHandler struct {
	responseStatus  int
	responseHeaders map[string][]string
	responseData    [][]byte
	callerCount     int
	req             *http.Request
	writeErr        error
}

func (h *testStreamingHTTPHandler) ServeHTTP(rw http.ResponseWriter, req *http.Request) {
	h.callerCount++
	h.req = req

	if h.responseHeaders != nil {
		for k, values := range h.responseHeaders {
			for _, v := range values {
				rw.Header().Add(k, v)
			}
		}
	}

	if h.responseStatus != 0 {
		rw.WriteHeader(h.responseStatus)
	} else {
		rw.WriteHeader(200)
	}

	for _, bytes := range h.responseData {
		_, h.writeErr = rw.Write(bytes)
		rw.(http.Flusher).Flush()
	}
}

type testCallRouteResponseSender struct {
	grpc.ServerStream
	respMessages []*pluginproto.CallRouteResponse
	ctx          context.Context
	sendErr      error
}

func newTestCallRouteResponseSender() *testCallRouteResponseSender {
	return &testCallRouteResponseSender{
		respMessages: []*pluginproto.CallRouteResponse{},
	}
}

func (s *testCallRouteResponseSender) Send(resp *pluginproto.CallRouteResponse) error {
	s.respMessages = append(s.respMessages, proto.Clone(resp).(*pluginproto.CallRouteResponse))
	return s.sendErr
}

func (s *testCallRouteResponseSender) Context() context.Context {
	if s.ctx != nil {
		return s.ctx
	}
	return context.Background()
}
