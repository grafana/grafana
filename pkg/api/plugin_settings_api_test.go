package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	legacyplugins "github.com/grafana/grafana/pkg/legacyapi/plugins"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/services/accesscontrol/actest"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginaccesscontrol"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/web"
)

func TestAppSettingsAPIAvailability(t *testing.T) {
	for _, tc := range []struct {
		name                                    string
		register, middleware, standalone, noAPI bool
		rewriteDisabled                         bool
		want                                    bool
	}{
		{name: "router disabled"},
		{name: "middleware without settings", middleware: true},
		{name: "settings enables middleware", register: true, want: true},
		{name: "settings and middleware", register: true, middleware: true, want: true},
		{name: "standalone router", register: true, middleware: true, standalone: true},
		{name: "no API provider", register: true, noAPI: true},
		{name: "legacy rewriting disabled", register: true, want: true, rewriteDisabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			featuremgmt.WithFlagValues(t, map[string]any{
				featuremgmt.FlagApppluginsRegisterAPIServer:   tc.register,
				featuremgmt.FlagApppluginsRewriteLegacyAPIs:   !tc.rewriteDisabled,
				featuremgmt.FlagApppluginsHandleProxyRequests: true,
			})
			cfg := setting.NewCfg()
			if tc.standalone {
				cfg.Target = []string{"router"}
			}
			features := featuremgmt.WithFeatures()
			if tc.middleware {
				features = featuremgmt.WithFeatures(featuremgmt.FlagGrafanaUseRouterMiddleware)
			}
			provider := &mockDirectRestConfigProvider{}
			hs := &HTTPServer{Cfg: cfg, Features: features, clientConfigProvider: provider}
			if tc.noAPI {
				hs.clientConfigProvider = nil
			}
			require.Equal(t, tc.want, hs.appSettingsAPI() != nil)
			if tc.want && !tc.rewriteDisabled {
				return
			}

			// Disabled routing must leave the response untouched so the legacy chain runs.
			for _, sub := range []legacyplugins.Subresource{legacyplugins.Health, legacyplugins.Resources, legacyplugins.Proxy, legacyplugins.Settings} {
				rec := httptest.NewRecorder()
				c := &contextmodel.ReqContext{Context: &web.Context{
					Req:  httptest.NewRequest(http.MethodGet, "/", nil),
					Resp: web.NewResponseWriter(http.MethodGet, rec),
				}}
				hs.appSettingsAPIHandler(sub).(func(*contextmodel.ReqContext))(c)
				require.False(t, c.Resp.Written())
			}
			require.Empty(t, provider.lastServedPath)
		})
	}
}

func TestAppSettingsAPIHandlerInterceptsOnlyApps(t *testing.T) {
	featuremgmt.WithEnabledFlags(t, featuremgmt.FlagApppluginsRegisterAPIServer,
		featuremgmt.FlagApppluginsRewriteLegacyAPIs, featuremgmt.FlagApppluginsHandleProxyRequests)
	for _, pluginType := range []plugins.Type{plugins.TypeApp, plugins.TypeDataSource} {
		for _, sub := range []legacyplugins.Subresource{legacyplugins.Health, legacyplugins.Resources, legacyplugins.Proxy} {
			for _, path := range []string{"", "items/1"} {
				if sub == legacyplugins.Health && path != "" {
					continue
				}
				t.Run(string(pluginType)+"/"+string(sub)+"/"+path, func(t *testing.T) {
					provider := &mockDirectRestConfigProvider{}
					hs := &HTTPServer{
						Cfg: setting.NewCfg(), Features: featuremgmt.WithFeatures(),
						clientConfigProvider: provider,
						namespacer:           func(int64) string { return "default" },
						pluginStore:          pluginstore.NewFakePluginStore(pluginstore.Plugin{JSONData: plugins.JSONData{ID: "test-plugin", Type: pluginType}}),
					}
					c, _ := newTestContext(t, http.MethodGet, "/", map[string]string{":pluginId": "test-plugin", "*": path})
					hs.appSettingsAPIHandler(sub).(func(*contextmodel.ReqContext))(c)
					if pluginType != plugins.TypeApp {
						require.Empty(t, provider.lastServedPath)
						require.False(t, c.Resp.Written())
						return
					}
					expected := "/apis/test-plugin/v0alpha1/namespaces/default/app/instance/" + string(sub)
					if path != "" {
						expected += "/" + path
					}
					require.Equal(t, expected, provider.lastServedPath)
					require.True(t, c.Resp.Written())
				})
			}
		}
	}
}

type pluginIdentityConfigProvider struct {
	mockDirectRestConfigProvider
	serve http.Handler
}

func (p *pluginIdentityConfigProvider) DirectlyServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.serve.ServeHTTP(w, r)
}

func TestAppSettingsAPIMetadataIdentity(t *testing.T) {
	featuremgmt.WithEnabledFlags(t, featuremgmt.FlagApppluginsRegisterAPIServer)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		t.Run(method, func(t *testing.T) {
			caller := &identity.StaticRequester{OrgID: 2, Namespace: "stacks-2", UserUID: "reader"}
			var paths []string
			provider := &pluginIdentityConfigProvider{serve: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.Path)
				requester, err := identity.GetRequester(r.Context())
				require.NoError(t, err)
				if strings.Contains(r.URL.Path, "/metas/") {
					require.True(t, identity.IsServiceIdentity(r.Context()))
					require.Equal(t, int64(2), requester.GetOrgID())
					require.Equal(t, "stacks-2", requester.GetNamespace())
					require.Equal(t, http.MethodGet, r.Method)
					_, _ = w.Write([]byte(`{"spec":{"pluginJson":{"id":"test-app","type":"app"}}}`))
					return
				}
				require.Same(t, caller, requester, "configuration must still be accessed as the caller")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"message":"App access denied"}`))
			})}
			hs := &HTTPServer{Cfg: setting.NewCfg(), Features: featuremgmt.WithFeatures(), clientConfigProvider: provider, AccessControl: &actest.FakeAccessControl{ExpectedEvaluate: false},
				namespacer: func(orgID int64) string {
					require.Equal(t, int64(2), orgID)
					return "stacks-2"
				},
			}
			r := httptest.NewRequest(method, "/api/plugins/test-app/settings", strings.NewReader(`{"enabled":true}`))
			r = r.WithContext(identity.WithRequester(r.Context(), caller))
			w := httptest.NewRecorder()
			hs.appSettingsAPI().Serve(w, r, "stacks-2", legacyplugins.Call{PluginID: "test-app", Subresource: legacyplugins.Settings})
			require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
			expected := []string{"/apis/plugins.grafana.app/v0alpha1/namespaces/stacks-2/metas/test-app"}
			if method == http.MethodGet {
				expected = append(expected, "/apis/test-app/v0alpha1/namespaces/stacks-2/app/instance")
			}
			require.Equal(t, expected, paths)
			requester, err := identity.GetRequester(r.Context())
			require.NoError(t, err)
			require.Same(t, caller, requester)
		})
	}
}

func TestAppSettingsAPIWriteIdentity(t *testing.T) {
	featuremgmt.WithEnabledFlags(t, featuremgmt.FlagApppluginsRegisterAPIServer)
	caller := &identity.StaticRequester{OrgID: 2, Namespace: "stacks-2", UserUID: "writer"}
	provider := &pluginIdentityConfigProvider{serve: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		service, err := identity.GetRequester(r.Context())
		require.NoError(t, err)
		require.True(t, identity.IsServiceIdentity(r.Context()))
		require.Equal(t, int64(2), service.GetOrgID())
		require.Equal(t, "stacks-2", service.GetNamespace())
		require.Equal(t, []string{"plugins:id:test-app"}, service.GetPermissions()[pluginaccesscontrol.ActionWrite])
		require.ElementsMatch(t, []string{"test-app/app:get", "test-app/app:create", "test-app/app:update", "test-app/app:delete"}, service.GetTokenPermissions())
		uid, ok := identity.MetadataIdentityUIDFrom(r.Context())
		require.True(t, ok)
		require.Equal(t, caller.GetUID(), uid)
		w.WriteHeader(http.StatusOK)
	})}
	hs := &HTTPServer{Cfg: setting.NewCfg(), Features: featuremgmt.WithFeatures(), clientConfigProvider: provider, namespacer: func(int64) string { return "stacks-2" }}
	r := httptest.NewRequest(http.MethodPut, "/apis/test-app/v0alpha1/namespaces/stacks-2/app/instance", nil)
	r = r.WithContext(identity.WithRequester(r.Context(), caller))
	w := httptest.NewRecorder()
	hs.appSettingsAPI().SettingsWriteAPI.ServeHTTP(w, r)
	require.Equal(t, http.StatusOK, w.Code)
	original, err := identity.GetRequester(r.Context())
	require.NoError(t, err)
	require.Same(t, caller, original)
}
