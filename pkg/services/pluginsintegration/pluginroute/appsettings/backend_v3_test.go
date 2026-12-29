package appsettings

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/endpoints/request"

	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	v3grpcplugin "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
	"github.com/grafana/grafana-plugin-sdk-go/v3/routes"
	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
)

const v3ResourcesURL = "/apis/example-app/v0alpha1/namespaces/default/app/instance/resources/items?limit=1"

// recordingBackend stands in for v2.
type recordingBackend struct {
	health    int
	resources []string // bodies
}

func (b *recordingBackend) CheckHealth(context.Context, *apppluginV0.Settings, pluginsettings.DecryptedSecureJSONLoader) (*pluginproto.CheckHealthResponse, error) {
	b.health++
	return pluginproto.CheckHealthResponse_builder{Message: new("from v2")}.Build(), nil
}

func (b *recordingBackend) ServeResources(w http.ResponseWriter, req *http.Request, _ *apppluginV0.Settings, _ pluginsettings.DecryptedSecureJSONLoader) {
	body, _ := io.ReadAll(req.Body)
	b.resources = append(b.resources, string(body))
	w.Header().Set("X-Origin", req.Header.Get("Origin"))
	_, _ = w.Write([]byte("from v2"))
}

type healthServer struct {
	pluginproto.UnimplementedHealthServiceServer
	req *pluginproto.CheckHealthRequest
	err error
}

func (s *healthServer) CheckHealth(_ context.Context, req *pluginproto.CheckHealthRequest) (*pluginproto.CheckHealthResponse, error) {
	s.req = req
	return pluginproto.CheckHealthResponse_builder{Message: new("from v3")}.Build(), s.err
}

type routeServerFunc func(*pluginproto.CallRouteRequest, grpc.ServerStreamingServer[pluginproto.CallRouteResponse]) error

func (f routeServerFunc) CallRoute(req *pluginproto.CallRouteRequest, stream grpc.ServerStreamingServer[pluginproto.CallRouteResponse]) error {
	return f(req, stream)
}

// newV3TestBackend calls the services over gRPC. A nil service is not served.
func newV3TestBackend(t *testing.T, id string, health pluginproto.HealthServiceServer, route pluginproto.RouteServiceServer) (*v3Backend, *recordingBackend) {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	if health != nil {
		pluginproto.RegisterHealthServiceServer(server, health)
	}
	if route != nil {
		pluginproto.RegisterRouteServiceServer(server, route)
	}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///plugin",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	client, err := v3grpcplugin.NewClientV3FromConn(conn, v3grpcplugin.ClientV3Options{})
	require.NoError(t, err)
	v2 := &recordingBackend{}
	return &v3Backend{pluginID: id, client: client, v2: v2}, v2
}

func v3TestSettings() *apppluginV0.Settings {
	return &apppluginV0.Settings{
		ObjectMeta: metav1.ObjectMeta{Name: "instance", Namespace: "default", ResourceVersion: "7"},
		Spec:       common.Unstructured{Object: map[string]any{"endpoint": "https://example.com"}},
	}
}

func v3TestSecure(context.Context) (map[string]string, error) {
	return map[string]string{"token": "value"}, nil
}

func requireSettingsObject(t *testing.T, obj *pluginproto.ResourceObject) {
	t.Helper()
	require.Equal(t, "example-app", obj.GetGroup())
	require.Equal(t, "v0alpha1", obj.GetVersion())
	require.Equal(t, "Settings", obj.GetKind())
	require.Equal(t, "app", obj.GetResource())
	require.Equal(t, "default", obj.GetNamespace())
	require.Equal(t, "instance", obj.GetName())
	require.Equal(t, "7", obj.GetRv())
	require.Equal(t, map[string]string{"token": "value"}, obj.GetDecryptedSecureValues())
	var raw struct {
		APIVersion string         `json:"apiVersion"`
		Kind       string         `json:"kind"`
		Spec       map[string]any `json:"spec"`
	}
	require.NoError(t, json.Unmarshal(obj.GetRaw(), &raw))
	require.Equal(t, "example-app/v0alpha1", raw.APIVersion)
	require.Equal(t, "Settings", raw.Kind)
	require.Equal(t, map[string]any{"endpoint": "https://example.com"}, raw.Spec, "the settings are directly in spec")
}

func TestV3BackendCheckHealth(t *testing.T) {
	appSubresourceV2Fallbacks.Reset()
	ctx := request.WithNamespace(t.Context(), "default")

	t.Run("sends the settings object", func(t *testing.T) {
		server := &healthServer{}
		b, v2 := newV3TestBackend(t, "example-app", server, nil)
		settings := v3TestSettings()
		res, err := b.CheckHealth(ctx, settings, v3TestSecure)
		require.NoError(t, err)
		require.Equal(t, "from v3", res.GetMessage())
		requireSettingsObject(t, server.req.GetResource())
		require.Empty(t, settings.Kind, "the caller's object is not modified")
		require.Zero(t, v2.health)
	})

	t.Run("falls back when health is not served", func(t *testing.T) {
		b, v2 := newV3TestBackend(t, "v3-no-health-app", nil, nil)
		for range 2 {
			res, err := b.CheckHealth(ctx, v3TestSettings(), v3TestSecure)
			require.NoError(t, err)
			require.Equal(t, "from v2", res.GetMessage())
		}
		require.Equal(t, 2, v2.health)
		require.InDelta(t, 2, testutil.ToFloat64(appSubresourceV2Fallbacks.WithLabelValues("health", "v3-no-health-app")), 0)
	})

	t.Run("returns other errors with their HTTP status", func(t *testing.T) {
		for code, want := range map[codes.Code]int32{
			codes.PermissionDenied: http.StatusForbidden,
			codes.Unavailable:      http.StatusServiceUnavailable,
			codes.Internal:         http.StatusInternalServerError,
		} {
			b, v2 := newV3TestBackend(t, "example-app", &healthServer{err: status.Error(code, "failed")}, nil)
			_, err := b.CheckHealth(ctx, v3TestSettings(), v3TestSecure)
			var api interface{ Status() metav1.Status }
			require.ErrorAs(t, err, &api, code)
			require.Equal(t, want, api.Status().Code, code)
			require.Zero(t, v2.health, code)
		}
	})

	t.Run("does not fall back when decryption fails", func(t *testing.T) {
		b, v2 := newV3TestBackend(t, "example-app", &healthServer{}, nil)
		_, err := b.CheckHealth(ctx, v3TestSettings(), func(context.Context) (map[string]string, error) { return nil, errors.New("decrypt failed") })
		require.ErrorContains(t, err, "decrypt failed")
		require.Zero(t, v2.health)
	})
}

func TestV3BackendServeResources(t *testing.T) {
	appSubresourceV2Fallbacks.Reset()
	serve := func(t *testing.T, b *v3Backend, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, v3ResourcesURL, strings.NewReader(body))
		req.Header.Set("Origin", "https://grafana.example")
		req.Header.Set("Cookie", "session=1")
		req = req.WithContext(request.WithNamespace(req.Context(), "default"))
		res := httptest.NewRecorder()
		b.ServeResources(res, req, v3TestSettings(), v3TestSecure)
		return res
	}

	t.Run("calls the plugin's HTTP handler", func(t *testing.T) {
		b, v2 := newV3TestBackend(t, "example-app", nil, routes.NewHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			w.Header().Set("X-Body", string(body))
			w.Header().Set("X-Url", r.URL.String())
			w.Header().Set("X-Credentials", r.Header.Get("Cookie")+r.Header.Get("Origin"))
			call := routes.RequestFromContext(r.Context())
			w.Header().Set("X-Path", call.GetPath())
			w.Header().Set("X-Token", call.GetResource().GetDecryptedSecureValues()["token"])
			w.WriteHeader(http.StatusTeapot)
			_, _ = w.Write([]byte("one,"))
			w.(http.Flusher).Flush()
			_, _ = w.Write([]byte("two"))
		})))
		res := serve(t, b, "hello")
		require.Equal(t, http.StatusTeapot, res.Code)
		require.Equal(t, "one,two", res.Body.String())
		require.Equal(t, "hello", res.Header().Get("X-Body"))
		require.Equal(t, v3ResourcesURL, res.Header().Get("X-Url"))
		require.Equal(t, "resources/items", res.Header().Get("X-Path"))
		require.Equal(t, "value", res.Header().Get("X-Token"))
		require.Empty(t, res.Header().Get("X-Credentials"))
		require.Empty(t, v2.resources)
	})

	t.Run("sends the settings object", func(t *testing.T) {
		var got *pluginproto.CallRouteRequest
		b, _ := newV3TestBackend(t, "example-app", nil, routeServerFunc(func(req *pluginproto.CallRouteRequest, _ grpc.ServerStreamingServer[pluginproto.CallRouteResponse]) error {
			got = req
			return nil
		}))
		require.Equal(t, http.StatusOK, serve(t, b, "").Code)
		requireSettingsObject(t, got.GetResource())
		require.Equal(t, "example-app", got.GetGroup())
		require.Equal(t, "default", got.GetNamespace())
	})

	t.Run("replays the request when routes are not served", func(t *testing.T) {
		b, v2 := newV3TestBackend(t, "v3-no-routes-app", nil, nil)
		res := serve(t, b, "hello")
		require.Equal(t, http.StatusOK, res.Code)
		require.Equal(t, "from v2", res.Body.String(), "nothing of the v3 error is written")
		require.NotContains(t, res.Header().Get("Content-Type"), "json", "nor its headers")
		require.Equal(t, "https://grafana.example", res.Header().Get("X-Origin"), "v2 gets the original headers")
		require.Equal(t, []string{"hello"}, v2.resources)
		require.InDelta(t, 1, testutil.ToFloat64(appSubresourceV2Fallbacks.WithLabelValues("resource", "v3-no-routes-app")), 0)
		require.InDelta(t, 0, testutil.ToFloat64(appSubresourceRequests.WithLabelValues("resource", "v3-no-routes-app", "success")), 0, "v2 records the request")
	})

	t.Run("does not repeat a request that failed", func(t *testing.T) {
		b, v2 := newV3TestBackend(t, "example-app", nil, routeServerFunc(func(*pluginproto.CallRouteRequest, grpc.ServerStreamingServer[pluginproto.CallRouteResponse]) error {
			return status.Error(codes.Unavailable, "offline")
		}))
		require.Equal(t, http.StatusServiceUnavailable, serve(t, b, "hello").Code)
		require.Empty(t, v2.resources)
	})

	t.Run("does not fall back once the response has started", func(t *testing.T) {
		b, v2 := newV3TestBackend(t, "example-app", nil, routeServerFunc(func(_ *pluginproto.CallRouteRequest, stream grpc.ServerStreamingServer[pluginproto.CallRouteResponse]) error {
			if err := stream.Send(pluginproto.CallRouteResponse_builder{Code: new(int32(http.StatusAccepted)), Body: []byte("partial")}.Build()); err != nil {
				return err
			}
			return status.Error(codes.Unimplemented, "too late")
		}))
		res := serve(t, b, "hello")
		require.Equal(t, http.StatusAccepted, res.Code)
		require.Equal(t, "partial", res.Body.String())
		require.Empty(t, v2.resources)
	})

	t.Run("replays an unknown-length body at the limit", func(t *testing.T) {
		limit := maxResourceBodySize
		maxResourceBodySize = 5
		t.Cleanup(func() { maxResourceBodySize = limit })
		b, v2 := newV3TestBackend(t, "example-app", nil, nil)
		req := httptest.NewRequest(http.MethodPost, v3ResourcesURL, iotest.OneByteReader(strings.NewReader("hello")))
		res := httptest.NewRecorder()
		b.ServeResources(res, req, v3TestSettings(), v3TestSecure)
		require.Equal(t, http.StatusOK, res.Code)
		require.Equal(t, []string{"hello"}, v2.resources)
	})

	t.Run("does not forward a partial request body", func(t *testing.T) {
		b, v2 := newV3TestBackend(t, "example-app", nil, nil)
		body := io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(errors.New("private read error")))
		req := httptest.NewRequest(http.MethodPost, v3ResourcesURL, body)
		res := httptest.NewRecorder()
		b.ServeResources(res, req, v3TestSettings(), v3TestSecure)
		require.Equal(t, http.StatusInternalServerError, res.Code)
		require.NotContains(t, res.Body.String(), "private read error")
		require.Empty(t, v2.resources)
	})

	t.Run("refuses bodies over the limit", func(t *testing.T) {
		limit := maxResourceBodySize
		maxResourceBodySize = 4
		t.Cleanup(func() { maxResourceBodySize = limit })
		b, v2 := newV3TestBackend(t, "example-app", nil, nil)
		require.Equal(t, http.StatusRequestEntityTooLarge, serve(t, b, "hello").Code)
		require.Empty(t, v2.resources)
	})
}

func TestV3BackendUnavailableClientIsNotCalled(t *testing.T) {
	v2 := &recordingBackend{}
	b := &v3Backend{pluginID: "example-app", v2: v2, available: func(context.Context) bool { return false }} // calling the nil client panics
	secure := func(context.Context) (map[string]string, error) {
		t.Error("v2 decrypts for itself")
		return nil, nil
	}
	_, err := b.CheckHealth(t.Context(), v3TestSettings(), secure)
	require.NoError(t, err)
	b.ServeResources(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, v3ResourcesURL, strings.NewReader("hello")), v3TestSettings(), secure)
	require.Equal(t, 1, v2.health)
	require.Equal(t, []string{"hello"}, v2.resources)
}
