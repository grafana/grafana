package router

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apiserver/pkg/authorization/authorizer"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/grafana/grafana/pkg/services/accesscontrol/actest"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginroute/appsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

func TestRemotePluginsRequiresAppAccessChecker(t *testing.T) {
	p, err := NewRemotePlugins("plugins", defaultPluginGRPCConfig(), PluginDependencies{}, nil)
	require.ErrorContains(t, err, "app access checker is required")
	require.Nil(t, p)
}

func TestRemotePluginsInjectedAppAccess(t *testing.T) {
	for _, tc := range []struct {
		name     string
		decision authorizer.Decision
		err      error
		status   int
	}{
		{name: "allow", decision: authorizer.DecisionAllow, status: http.StatusCreated},
		{name: "deny", decision: authorizer.DecisionDeny, status: http.StatusForbidden},
		{name: "no opinion", decision: authorizer.DecisionNoOpinion, status: http.StatusForbidden},
		{name: "error", decision: authorizer.DecisionDeny, err: errors.New("policy unavailable"), status: http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			storage := &manifestKindResourceClient{}
			requester := userIn1
			calls := 0
			check := func(_ context.Context, user identity.Requester, pluginID string) (authorizer.Decision, string, error) {
				calls++
				require.Same(t, requester, user)
				require.Equal(t, "grafana-appsdktest-app", pluginID)
				return tc.decision, "", tc.err
			}
			p, err := NewRemotePlugins("plugins", defaultPluginGRPCConfig(), PluginDependencies{
				Unified:       storage,
				AccessControl: &actest.FakeAccessControl{ExpectedEvaluate: tc.decision != authorizer.DecisionAllow},
			}, check)
			require.NoError(t, err)
			t.Cleanup(p.Close)
			entry := testDeployment("")
			folderScoped := false
			entry.Definition.Manifests[0].Versions[0].Kinds = []app.ManifestVersionKind{{
				Kind: "Thing", Plural: "things", Resource: "things", Scope: "Namespaced", FolderScoped: &folderScoped,
			}}
			handler, err := remoteBackend(t, p, entry, false).Load(t.Context())
			require.NoError(t, err)
			t.Cleanup(handler.(interface{ Destroy() }).Destroy)
			req := httptest.NewRequest(http.MethodPost, "/apis/appsdktest.ext.grafana.app/v1alpha1/namespaces/stacks-1/things",
				strings.NewReader(`{"apiVersion":"appsdktest.ext.grafana.app/v1alpha1","kind":"Thing","metadata":{"name":"example"}}`))
			req = req.WithContext(identity.WithRequester(req.Context(), requester))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
			require.Equal(t, 1, calls)
			require.Equal(t, tc.status == http.StatusCreated, storage.created != nil)
		})
	}
}

func TestRemotePluginsSettingsKeepTheirAccessChecker(t *testing.T) {
	for _, allowed := range []bool{true, false} {
		t.Run(map[bool]string{true: "allow", false: "deny"}[allowed], func(t *testing.T) {
			manifestCalls, settingsCalls := 0, 0
			deps := PluginDependencies{
				DualWrite:       dualwrite.ProvideServiceForTests(nil),
				ContextProvider: namespacePluginContext{},
				Unified:         &resource.MockResourceClient{},
				Settings: SettingsDependencies{
					ReadOnly: true,
					LegacyStore: func(context.Context, string) (grafanarest.Storage, error) {
						return appsettings.NewLegacySettingsStore("example-app", "Example", &pluginsettings.FakePluginSettings{}), nil
					},
					AccessChecker: func(_ context.Context, _ identity.Requester, pluginID string) (authorizer.Decision, string, error) {
						settingsCalls++
						require.Equal(t, "example-app", pluginID)
						if allowed {
							return authorizer.DecisionAllow, "", nil
						}
						return authorizer.DecisionDeny, "", nil
					},
				},
			}
			p, err := NewRemotePlugins("plugins", defaultPluginGRPCConfig(), deps,
				func(context.Context, identity.Requester, string) (authorizer.Decision, string, error) {
					manifestCalls++
					return authorizer.DecisionDeny, "", nil
				})
			require.NoError(t, err)
			t.Cleanup(p.Close)
			backend, err := p.SettingsBackend(t.Context(), definition.PluginDeployment{
				Definition: definition.PluginDefinition{JSONData: plugins.JSONData{ID: "example-app", Type: plugins.TypeApp}},
			})
			require.NoError(t, err)
			handler, err := backend.Load(t.Context())
			require.NoError(t, err)
			t.Cleanup(handler.(interface{ Destroy() }).Destroy)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, newAuthenticatedRequest(http.MethodGet, "/apis/example-app/v0alpha1", nil))
			want := http.StatusForbidden
			if allowed {
				want = http.StatusOK
			}
			require.Equal(t, want, rec.Code, rec.Body.String())
			require.Equal(t, 1, settingsCalls)
			require.Zero(t, manifestCalls)
		})
	}
}
