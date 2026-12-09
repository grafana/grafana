package appsettings

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/endpoints/request"

	appclientv3 "github.com/grafana/grafana-app-sdk/plugin/client/v3"
	pluginv3 "github.com/grafana/grafana-app-sdk/plugin/genproto/grafana/plugin/v3"
	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	secretv1beta1 "github.com/grafana/grafana/apps/secret/pkg/apis/secret/v1beta1"
	"github.com/grafana/grafana/apps/secret/pkg/decrypt"
	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/plugins"
)

var _ appclientv3.RouteClient = (*fakeRouteClient)(nil)

// fakeResourceClient is a v2 client whose resource calls fail with err, or
// answer 200 when err is nil.
type fakeResourceClient struct {
	err   error
	calls int
	req   *backend.CallResourceRequest
}

func (c *fakeResourceClient) CheckHealth(context.Context, *backend.CheckHealthRequest) (*backend.CheckHealthResult, error) {
	return nil, plugins.ErrMethodNotImplemented
}

func (c *fakeResourceClient) CallResource(_ context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	c.calls++
	c.req = req
	// As the plugins client does, which must not reach a v3 call.
	req.Headers["X-V2-Only"] = []string{"set by the v2 client"}
	if c.err != nil {
		return c.err
	}
	return sender.Send(&backend.CallResourceResponse{Status: http.StatusOK, Body: []byte("from v2")})
}

// fakeRouteClient answers each route call with responses, or fails the first
// receive with recvErr.
type fakeRouteClient struct {
	mu        sync.Mutex
	responses []*pluginv3.CallRouteResponse
	recvErr   error
	calls     int
	req       *pluginv3.CallRouteRequest
}

func (c *fakeRouteClient) CallRoute(_ context.Context, in *pluginv3.CallRouteRequest) (grpc.ServerStreamingClient[pluginv3.CallRouteResponse], error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	c.req = in
	return &fakeRouteStream{responses: c.responses, err: c.recvErr}, nil
}

type fakeRouteStream struct {
	grpc.ClientStream
	responses []*pluginv3.CallRouteResponse
	err       error
}

func (s *fakeRouteStream) Recv() (*pluginv3.CallRouteResponse, error) {
	if s.err != nil {
		return nil, s.err
	}
	if len(s.responses) == 0 {
		return nil, io.EOF
	}
	res := s.responses[0]
	s.responses = s.responses[1:]
	return res, nil
}

func routeResponse(code int32, headers map[string][]string, body string) *pluginv3.CallRouteResponse {
	res := &pluginv3.CallRouteResponse{}
	if code != 0 {
		res.SetCode(code)
	}
	if headers != nil {
		h := map[string]*pluginv3.StringList{}
		for k, v := range headers {
			h[k] = pluginv3.StringList_builder{Values: v}.Build()
		}
		res.SetHeaders(h)
	}
	res.SetBody([]byte(body))
	return res
}

type resourceFixture struct {
	v2       *fakeResourceClient
	v3       *fakeRouteClient
	settings *apppluginV0.Settings
	handler  http.Handler
}

func newResourceFixture(t *testing.T, v2Err error, withRoutes bool) *resourceFixture {
	t.Helper()
	f := &resourceFixture{
		v2: &fakeResourceClient{err: v2Err},
		v3: &fakeRouteClient{responses: []*pluginv3.CallRouteResponse{
			routeResponse(http.StatusCreated, map[string][]string{"content-type": {"application/json"}, "X-Plugin": {"v3"}}, `{"items":`),
			routeResponse(0, nil, `[]}`),
		}},
		settings: &apppluginV0.Settings{
			ObjectMeta: metav1.ObjectMeta{Name: apppluginV0.INSTANCE_NAME, Namespace: "stacks-12", ResourceVersion: "42"},
			Spec:       apppluginV0.SettingsSpec{Enabled: true, JsonData: common.Unstructured{Object: map[string]any{"url": "https://example.com"}}},
			Secure:     resource.InlineSecureValues{"token": {Name: "secret-token"}},
		},
	}
	opts := Options{}
	if withRoutes {
		opts.RouteClient = f.v3
	}
	b, err := NewBuilder(definitionFor("example-app"), f.v2, settingsContextFunc(
		func(ctx context.Context, _ string, _ *backend.AppInstanceSettings) (context.Context, backend.PluginContext, error) {
			return ctx, backend.PluginContext{PluginID: "example-app"}, nil
		}), settingsDecrypter(func(context.Context, string, string, ...string) (map[string]decrypt.DecryptResult, error) {
		value := secretv1beta1.ExposedSecureValue("token-value")
		return map[string]decrypt.DecryptResult{"secret-token": decrypt.NewDecryptResultValue(&value)}, nil
	}), nil, opts, nil, nil)
	require.NoError(t, err)
	b.getter = func(context.Context, schema.GroupVersionResource, string) (runtime.Object, error) {
		return f.settings, nil
	}
	f.handler = b.SubresourceHandler(http.NotFoundHandler())
	return f
}

const resourcesBase = "/apis/example-app/v0alpha1/namespaces/stacks-12/app/instance/resources"

func (f *resourceFixture) serve(method, target, body string, header http.Header) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	for k, v := range header {
		req.Header[k] = v
	}
	info := &request.RequestInfo{IsResourceRequest: true, APIGroup: "example-app", APIVersion: apppluginV0.VERSION,
		Namespace: "stacks-12", Resource: apppluginV0.APP_RESOURCE_NAME, Name: apppluginV0.INSTANCE_NAME, Subresource: "resources"}
	req = req.WithContext(request.WithRequestInfo(req.Context(), info))
	res := httptest.NewRecorder()
	f.handler.ServeHTTP(res, req)
	return res
}

func headerValues(headers map[string]*pluginv3.StringList, key string) []string {
	return headers[key].GetValues()
}

func TestResourcesFallBackToRoutes(t *testing.T) {
	for name, v2Err := range map[string]error{
		"plugins client error": plugins.ErrMethodNotImplemented,
		"gRPC status":          status.Error(codes.Unimplemented, "unknown service pluginv2.Resource"),
	} {
		t.Run("v2 not implemented as "+name, func(t *testing.T) {
			f := newResourceFixture(t, v2Err, true)
			res := f.serve(http.MethodPost, resourcesBase+"/clients?folder=x", `{"name":"a"}`, http.Header{
				"Referer":       {"https://grafana.example.com/a/example-app"},
				"Authorization": {"Bearer caller-token"},
				"Cookie":        {"grafana_session=abc"},
				"X-Custom":      {"one", "two"},
			})

			require.Equal(t, http.StatusCreated, res.Code, res.Body.String())
			require.Equal(t, `{"items":[]}`, res.Body.String(), "every response message is streamed")
			require.Equal(t, "application/json", res.Header().Get("Content-Type"))
			require.Equal(t, "v3", res.Header().Get("X-Plugin"))
			require.Equal(t, "sandbox", res.Header().Get("Content-Security-Policy"), "as for v2 resource responses")

			require.Equal(t, 1, f.v2.calls)
			require.Equal(t, 1, f.v3.calls)
			req := f.v3.req
			require.Equal(t, "example-app", req.GetGroup())
			require.Equal(t, apppluginV0.VERSION, req.GetVersion())
			require.Equal(t, "stacks-12", req.GetNamespace())
			require.Equal(t, "resources/clients", req.GetPath())
			require.Equal(t, resourcesBase+"/clients?folder=x", req.GetUrl())
			require.Equal(t, http.MethodPost, req.GetMethod())
			require.Equal(t, `{"name":"a"}`, string(req.GetBody()))

			headers := req.GetHeaders()
			require.Equal(t, []string{"one", "two"}, headerValues(headers, "X-Custom"))
			require.Equal(t, []string{"https://grafana.example.com/a/example-app"}, headerValues(headers, "X-Grafana-Referer"),
				"headers are prepared as for v2")
			require.NotContains(t, headers, "Referer")
			require.NotContains(t, headers, "Authorization", "the caller is authenticated by the v3 client's token")
			require.NotContains(t, headers, "Cookie")
			require.NotContains(t, headers, "X-V2-Only", "the v2 call's header changes do not reach v3")

			parent := req.GetParent()
			require.Equal(t, apppluginV0.APP_RESOURCE_NAME, parent.GetResource())
			require.Equal(t, apppluginV0.INSTANCE_NAME, parent.GetName())
			require.Equal(t, "42", parent.GetRv())
			require.Equal(t, map[string]string{"token": "token-value"}, parent.GetDecryptedSecureValues())
			var raw apppluginV0.Settings
			require.NoError(t, json.Unmarshal(parent.GetRaw(), &raw))
			require.Equal(t, "example-app/v0alpha1", raw.APIVersion)
			require.Equal(t, "Settings", raw.Kind)
			require.Equal(t, "stacks-12", raw.Namespace)
			require.True(t, raw.Spec.Enabled)
			require.Equal(t, "https://example.com", raw.Spec.JsonData.Object["url"])
			require.Empty(t, f.settings.APIVersion, "the stored settings are not modified")

			// The plugin serves v3 only, so the next request goes there directly.
			res = f.serve(http.MethodGet, resourcesBase, "", nil)
			require.Equal(t, http.StatusCreated, res.Code, res.Body.String())
			require.Equal(t, 1, f.v2.calls, "v2 is not called again")
			require.Equal(t, 2, f.v3.calls)
			require.Equal(t, "resources", f.v3.req.GetPath(), "the subresource itself is the resources route")
			require.Equal(t, resourcesBase, f.v3.req.GetUrl())
			require.Empty(t, f.v3.req.GetBody())
		})
	}

	t.Run("a v2 plugin is not sent to v3", func(t *testing.T) {
		f := newResourceFixture(t, nil, true)
		res := f.serve(http.MethodGet, resourcesBase+"/clients", "", nil)
		require.Equal(t, http.StatusOK, res.Code)
		require.Equal(t, "from v2", res.Body.String())
		require.Equal(t, "clients", f.v2.req.Path)
		require.Zero(t, f.v3.calls)
	})

	t.Run("other v2 errors are not sent to v3", func(t *testing.T) {
		f := newResourceFixture(t, plugins.ErrPluginUnavailable, true)
		res := f.serve(http.MethodGet, resourcesBase+"/clients", "", nil)
		require.Equal(t, http.StatusInternalServerError, res.Code)
		require.Zero(t, f.v3.calls)
	})

	t.Run("without a v3 client the v2 error is returned", func(t *testing.T) {
		f := newResourceFixture(t, plugins.ErrMethodNotImplemented, false)
		res := f.serve(http.MethodGet, resourcesBase+"/clients", "", nil)
		require.Equal(t, http.StatusNotFound, res.Code, res.Body.String())
		require.Zero(t, f.v3.calls)
	})

	t.Run("when v3 is not implemented either, the v2 error is returned", func(t *testing.T) {
		f := newResourceFixture(t, plugins.ErrMethodNotImplemented, true)
		f.v3.recvErr = status.Error(codes.Unimplemented, "unknown service grafana.plugin.v3.RouteService")
		for range 2 {
			res := f.serve(http.MethodGet, resourcesBase+"/clients", "", nil)
			require.Equal(t, http.StatusNotFound, res.Code, res.Body.String())
			var st metav1.Status
			require.NoError(t, json.Unmarshal(res.Body.Bytes(), &st))
			require.Equal(t, "plugin.notImplemented", string(st.Details.UID))
		}
		require.Equal(t, 2, f.v2.calls, "nothing is cached")
		require.Equal(t, 2, f.v3.calls)
	})

	t.Run("a plugin that stops serving v3 is tried on v2 again", func(t *testing.T) {
		f := newResourceFixture(t, plugins.ErrMethodNotImplemented, true)
		require.Equal(t, http.StatusCreated, f.serve(http.MethodGet, resourcesBase, "", nil).Code)
		require.Equal(t, 1, f.v2.calls)

		f.v3.recvErr = status.Error(codes.Unimplemented, "unknown service grafana.plugin.v3.RouteService")
		res := f.serve(http.MethodGet, resourcesBase, "", nil)
		require.Equal(t, http.StatusNotFound, res.Code, res.Body.String())
		require.Equal(t, 1, f.v2.calls, "the cached decision sends v3 first")

		f.v2.err = nil
		res = f.serve(http.MethodGet, resourcesBase, "", nil)
		require.Equal(t, http.StatusOK, res.Code)
		require.Equal(t, 2, f.v2.calls)
	})

	t.Run("v3 errors keep their status and are not cached", func(t *testing.T) {
		f := newResourceFixture(t, plugins.ErrMethodNotImplemented, true)
		f.v3.recvErr = status.Error(codes.PermissionDenied, "no")
		res := f.serve(http.MethodGet, resourcesBase, "", nil)
		require.Equal(t, http.StatusForbidden, res.Code, res.Body.String())
		f.v3.recvErr = nil
		require.Equal(t, http.StatusCreated, f.serve(http.MethodGet, resourcesBase, "", nil).Code)
		require.Equal(t, 2, f.v2.calls)
	})
}

func TestSettingsParentKeepsTypeMeta(t *testing.T) {
	settings := &apppluginV0.Settings{
		TypeMeta:   metav1.TypeMeta{APIVersion: "example-app/v0alpha1", Kind: "Settings"},
		ObjectMeta: metav1.ObjectMeta{Name: apppluginV0.INSTANCE_NAME, ResourceVersion: "7"},
	}
	parent, err := settingsParent("example-app", settings, nil)
	require.NoError(t, err)
	require.Equal(t, "7", parent.GetRv())
	raw, err := json.Marshal(settings)
	require.NoError(t, err)
	require.JSONEq(t, string(raw), string(parent.GetRaw()))
}
