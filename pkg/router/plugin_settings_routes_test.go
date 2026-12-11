package router

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"k8s.io/apiserver/pkg/authorization/authorizer"

	appclientv3 "github.com/grafana/grafana-app-sdk/plugin/client/v3"
	pluginv3 "github.com/grafana/grafana-app-sdk/plugin/genproto/grafana/plugin/v3"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginroute/appsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

// v3OnlyPlugin serves plugin protocol v3 only: its v2 resource service is not
// implemented, and its routes answer "from v3".
type v3OnlyPlugin struct {
	plugins.Client
	v2Calls int
	v3      v3OnlyRoutes
}

type v3OnlyRoutes struct {
	appclientv3.Client
	calls []*pluginv3.CallRouteRequest
}

func (p *v3OnlyPlugin) CallResource(context.Context, *backend.CallResourceRequest, backend.CallResourceResponseSender) error {
	p.v2Calls++
	return plugins.ErrMethodNotImplemented
}

func (p *v3OnlyRoutes) CallRoute(_ context.Context, in *pluginv3.CallRouteRequest) (grpc.ServerStreamingClient[pluginv3.CallRouteResponse], error) {
	p.calls = append(p.calls, in)
	res := &pluginv3.CallRouteResponse{}
	res.SetCode(http.StatusOK)
	res.SetBody([]byte("from v3"))
	return &v3OnlyRouteStream{responses: []*pluginv3.CallRouteResponse{res}}, nil
}

type v3OnlyRouteStream struct {
	grpc.ClientStream
	responses []*pluginv3.CallRouteResponse
}

func (s *v3OnlyRouteStream) Recv() (*pluginv3.CallRouteResponse, error) {
	if len(s.responses) == 0 {
		return nil, io.EOF
	}
	res := s.responses[0]
	s.responses = s.responses[1:]
	return res, nil
}

// flushingRecorder keeps Flush through the apiserver's writer wrappers, which
// keep it only for a writer that also has CloseNotify, as a server's has.
type flushingRecorder struct{ *httptest.ResponseRecorder }

func (flushingRecorder) CloseNotify() <-chan bool { return nil }

// The settings resources of a plugin that serves only v3 are its routes, called
// with the caller's exchanged token as manifest routes are.
func TestLocalSettingsResourcesFallBackToRoutes(t *testing.T) {
	for _, hasBackend := range []bool{true, false} {
		t.Run(map[bool]string{true: "backend plugin", false: "frontend-only plugin"}[hasBackend], func(t *testing.T) {
			plugin := &v3OnlyPlugin{}
			exchanger := &recordingExchanger{}
			allow := func(context.Context, identity.Requester, string) (authorizer.Decision, string, error) {
				return authorizer.DecisionAllow, "", nil
			}
			settings := &pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{
				"example-app": {PluginID: "example-app", OrgID: 1, Enabled: true},
			}}
			b, err := newPluginSettingsBackend(
				definition.PluginDefinition{JSONData: plugins.JSONData{ID: "example-app", Type: plugins.TypeApp, Backend: hasBackend}},
				func(context.Context, string) (plugins.Client, appclientv3.Client, error) {
					return plugin, &plugin.v3, nil
				},
				PluginDependencies{
					DualWrite:       dualwrite.ProvideServiceForTests(nil),
					ContextProvider: namespacePluginContext{},
					Unified:         &resource.MockResourceClient{},
					TokenExchanger:  exchanger,
					Settings: SettingsDependencies{
						AccessChecker: allow,
						LegacyStore: func(_ context.Context, id string) (grafanarest.Storage, error) {
							return appsettings.NewLegacySettingsStore(id, id, settings), nil
						},
					},
				})
			require.NoError(t, err)
			h, err := b.Load(t.Context())
			require.NoError(t, err)
			t.Cleanup(h.(interface{ Destroy() }).Destroy)

			const target = "/apis/example-app/v0alpha1/namespaces/default/app/instance/resources/clients?folder=x"
			r := httptest.NewRequest(http.MethodGet, target, nil)
			r = r.WithContext(identity.WithRequester(r.Context(), settingsRequester("default")))
			w := httptest.NewRecorder()
			h.ServeHTTP(flushingRecorder{w}, r)

			require.Equal(t, 1, plugin.v2Calls)
			if !hasBackend {
				require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
				require.Empty(t, plugin.v3.calls, "an app without a backend has no v3 services")
				return
			}
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			require.Equal(t, "from v3", w.Body.String())
			require.Len(t, plugin.v3.calls, 1)
			route := plugin.v3.calls[0]
			require.Equal(t, "example-app", route.GetGroup())
			require.Equal(t, "default", route.GetNamespace())
			require.Equal(t, "resources/clients", route.GetPath())
			require.Equal(t, target, route.GetUrl())
			require.Equal(t, "app", route.GetParent().GetResource())

			require.Len(t, exchanger.reqs, 1, "the route call carries the caller's exchanged token")
			require.Equal(t, []string{"example-app"}, exchanger.reqs[0].Audiences)
			require.Equal(t, "default", exchanger.reqs[0].Namespace)
		})
	}
}
