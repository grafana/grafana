package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"k8s.io/apiserver/pkg/authorization/authorizer"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	clientv3 "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/plugins"
	v3 "github.com/grafana/grafana/pkg/plugins/backendplugin/v3"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginroute/appsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

type healthPluginV2 struct {
	plugins.Client
	calls int
}

func (p *healthPluginV2) CheckHealth(context.Context, *backend.CheckHealthRequest) (*backend.CheckHealthResult, error) {
	p.calls++
	return &backend.CheckHealthResult{Status: backend.HealthStatusOk, Message: "from v2"}, nil
}

type healthPluginV3 struct {
	clientv3.UnimplementedClient
	calls int
}

func (p *healthPluginV3) CheckHealth(context.Context, *pluginproto.CheckHealthRequest) (*pluginproto.CheckHealthResponse, error) {
	p.calls++
	return pluginproto.CheckHealthResponse_builder{Status: new(pluginproto.CheckHealthResponse_HEALTH_STATUS_OK), Message: new("from v3")}.Build(), nil
}

type clientV3Loader struct{ client clientv3.Client }

func (l clientV3Loader) ClientV3(context.Context, string) (clientv3.Client, bool) {
	return l.client, l.client != nil
}

// A plugin's plugin.api.json, not the clients it happens to have, selects v3.
func TestSettingsClientSelection(t *testing.T) {
	for _, tc := range []struct {
		name       string
		ships      bool
		hasBackend bool
		hasV3      bool
		want       string
		exchanges  int
	}{
		{name: "plugin.api.json with a v3 client", ships: true, hasBackend: true, hasV3: true, want: "from v3", exchanges: 1},
		{name: "plugin.api.json without a v3 client", ships: true, hasBackend: true, want: "from v2"},
		{name: "v3 client without plugin.api.json", hasBackend: true, hasV3: true, want: "from v2"},
		{name: "no backend", ships: true, hasV3: true, want: "from v2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v2Plugin, v3Plugin := &healthPluginV2{}, &healthPluginV3{}
			loader := clientV3Loader{}
			if tc.hasV3 {
				loader.client = v3Plugin
			}
			exchanger := &recordingExchanger{}
			store := &pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{
				"example-app": {PluginID: "example-app", OrgID: 1, Enabled: true},
			}}
			b, err := newPluginSettingsBackend(definition.PluginDefinition{
				JSONData:            plugins.JSONData{ID: "example-app", Type: plugins.TypeApp, Backend: tc.hasBackend},
				ShipsPluginManifest: tc.ships,
			}, func(_ context.Context, id string) (plugins.Client, clientv3.Client, error) {
				return v2Plugin, v3.NewLazyClient(loader, id), nil
			}, PluginDependencies{
				DualWrite:       dualwrite.ProvideServiceForTests(nil),
				ContextProvider: namespacePluginContext{},
				Unified:         &resource.MockResourceClient{},
				TokenExchanger:  exchanger,
				Settings: SettingsDependencies{
					AccessChecker: func(context.Context, identity.Requester, string) (authorizer.Decision, string, error) {
						return authorizer.DecisionAllow, "", nil
					},
					LegacyStore: func(_ context.Context, id string) (grafanarest.Storage, error) {
						return appsettings.NewLegacySettingsStore(id, id, store), nil
					},
				},
			})
			require.NoError(t, err)
			h, err := b.Load(t.Context())
			require.NoError(t, err)
			t.Cleanup(h.(interface{ Destroy() }).Destroy)

			breaker := newGroupBreaker("example-app")
			req := httptest.NewRequest(http.MethodGet, "/apis/example-app/v0alpha1/namespaces/default/app/instance/health", nil)
			ctx := identity.WithRequester(req.Context(), settingsRequester("default"))
			ctx = withClientBreaker(ctx, breaker)
			res := httptest.NewRecorder()
			h.ServeHTTP(res, req.WithContext(ctx))

			require.Equal(t, http.StatusOK, res.Code, res.Body.String())
			require.Contains(t, res.Body.String(), tc.want)
			require.Equal(t, 1, v2Plugin.calls+v3Plugin.calls)
			require.Len(t, exchanger.reqs, tc.exchanges)
			require.Zero(t, breaker.Counts().TotalFailures, "a missing v3 client is not an unreachable plugin")
		})
	}
}

func TestBreakerCountsV3HealthFailures(t *testing.T) {
	breaker := newGroupBreaker("example-app")
	ctx := withClientBreaker(t.Context(), breaker)
	for code, failures := range map[codes.Code]uint32{codes.Unimplemented: 0, codes.Unavailable: 1} {
		before := breaker.Counts().TotalFailures
		client := &breakerPluginClientV3{Client: clientv3.ClientFunc(func(context.Context) (clientv3.Client, error) {
			return nil, status.Error(code, "failed")
		})}
		_, err := client.CheckHealth(ctx, &pluginproto.CheckHealthRequest{})
		require.Error(t, err)
		require.Equal(t, before+failures, breaker.Counts().TotalFailures, code)
	}
}
