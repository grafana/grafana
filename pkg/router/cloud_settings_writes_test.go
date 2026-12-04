package router

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/grafana/authlib/types"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginroute/appsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/setting"
)

func TestCloudAppSettingsWritable(t *testing.T) {
	for _, tc := range []struct {
		writable string
		id       string
		want     bool
	}{
		{"", "example-app", false},
		{"example-app", "example-app", true},
		{"example-app", "other-app", false},
		{"example-*", "example-app", true},
		{"*", "other-app", true},
	} {
		cfg := cfgWithCloudRouterSection(t, map[string]string{"app_settings_writable_plugins": tc.writable})
		require.Equal(t, tc.want, cloudAppSettingsWritable(cfg)(tc.id), "writable=%q id=%q", tc.writable, tc.id)
	}
}

func TestCloudSettingsWritablePluginsRequireAWriter(t *testing.T) {
	cfg := cfgWithCloudRouterSection(t, map[string]string{
		"plugins_url":                   "https://plugins.invalid",
		"app_settings_plugins":          "example-app",
		"app_settings_writable_plugins": "example-app",
	})
	clients := RoutesLoaderClients{Access: newSettingsAccessClient(func(types.AuthInfo, types.CheckRequest) (bool, error) { return true, nil })}
	readOnly := CloudSettingsDependencies{LegacyStore: func(context.Context, string) (grafanarest.Storage, error) { return nil, nil }}

	_, err := ProvideCloudRoutesLoader(cfg, clients, readOnly, tracing.InitializeTracerForTest(), featuremgmt.WithFeatures(), prometheus.NewRegistry())
	require.ErrorContains(t, err, "app_settings_writable_plugins requires a writable settings provider")
}

// tenantFakes keeps one fake settings service per namespace and records the
// namespaces the store resolved.
type tenantFakes struct {
	mu       sync.Mutex
	services map[string]*pluginsettings.FakePluginSettings
	resolved []string
}

func (f *tenantFakes) tenant(ctx context.Context) (pluginsettings.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ns := request.NamespaceValue(ctx)
	f.resolved = append(f.resolved, ns)
	svc, ok := f.services[ns]
	if !ok {
		svc = &pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{}}
		f.services[ns] = svc
	}
	return svc, nil
}

func TestCloudSettingsWrites(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	server := grpc.NewServer()
	v2 := &cloudSettingsPluginServer{calls: make(chan *pluginv2.PluginContext, 10), headers: make(chan string, 10)}
	pluginv2.RegisterDiagnosticsServer(server, v2)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	deployment := definition.PluginDeployments{Plugins: []definition.PluginDeployment{{Host: listener.Addr().String(), Definition: definition.PluginDefinition{
		JSONData: plugins.JSONData{ID: "example-app", Type: plugins.TypeApp, Backend: true},
	}}}}
	manifest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode(deployment) }))
	defer manifest.Close()
	cfg := cfgWithCloudRouterSection(t, map[string]string{
		"plugins_url":                   manifest.URL,
		"app_settings_plugins":          "example-app",
		"app_settings_writable_plugins": "example-app",
	})

	tenants := &tenantFakes{services: map[string]*pluginsettings.FakePluginSettings{
		"stacks-1": {Plugins: map[string]*pluginsettings.DTO{"example-app": {Enabled: true, JSONData: map[string]any{"origin": "stored"}}}},
	}}
	var (
		checksMu    sync.Mutex
		checks      []types.CheckRequest
		allowWrites = true
	)
	access := newSettingsAccessClient(func(_ types.AuthInfo, req types.CheckRequest) (bool, error) {
		checksMu.Lock()
		defer checksMu.Unlock()
		checks = append(checks, req)
		if req.Verb == "get" {
			return true, nil
		}
		return allowWrites, nil
	})
	readOnlyReads := 0
	settings := CloudSettingsDependencies{
		LegacyStore: func(context.Context, string) (grafanarest.Storage, error) {
			readOnlyReads++
			return appsettings.NewReadOnlyLegacySettingsStore("example-app", &pluginsettings.FakePluginSettings{}), nil
		},
		WritableStore: func(_ context.Context, pluginID string) (grafanarest.Storage, error) {
			return appsettings.NewTenantSettingsStore(pluginID, tenants.tenant), nil
		},
	}
	// Legacy mode writes only the legacy store; this client fails any unified write.
	clients := RoutesLoaderClients{
		Resource:     &cloudSettingsResourceClient{},
		Access:       access,
		LegacyAccess: settingsLegacyCheckFunc(func(context.Context, legacyclient.LegacyCheckRequest) (bool, error) { return false, nil }),
	}
	loader, err := ProvideCloudRoutesLoader(cfg, clients, settings, tracing.InitializeTracerForTest(), featuremgmt.WithFeatures(), prometheus.NewRegistry())
	require.NoError(t, err)
	cloud := loader.(*cloudLoader)
	defer func() { require.NoError(t, cloud.stopping(nil)) }()
	for _, source := range cloud.sources {
		source.poll(t.Context(), cloud.dirty)
	}
	backends, err := cloud.Load(t.Context())
	require.NoError(t, err)
	require.Len(t, backends, 1)
	h, err := backends[0].Load(t.Context())
	require.NoError(t, err)
	defer h.(interface{ Destroy() }).Destroy()
	require.Zero(t, readOnlyReads, "writable plugins do not use the read-only store")

	serveAs := func(method, path, body string, user *identity.StaticRequester) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r = r.WithContext(identity.WithRequester(r.Context(), user))
		w := httptest.NewRecorder()
		h.ServeHTTP(newStatusRecorder(w).writer(), r)
		return w
	}
	root := "/apis/example-app/v0alpha1"
	item := root + "/namespaces/stacks-1/app/instance"
	user := settingsRequester("stacks-1")

	// withSpec returns the stored object with spec replaced, for a PUT.
	withSpec := func(t *testing.T, spec string) string {
		t.Helper()
		res := serveAs("GET", item, "", user)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var obj map[string]any
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &obj))
		var s map[string]any
		require.NoError(t, json.Unmarshal([]byte(spec), &s))
		obj["spec"] = s
		body, err := json.Marshal(obj)
		require.NoError(t, err)
		return string(body)
	}

	t.Run("discovery advertises writes", func(t *testing.T) {
		res := serveAs("GET", root, "", user)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var discovery metav1.APIResourceList
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &discovery))
		require.Len(t, discovery.APIResources, 1)
		require.Subset(t, discovery.APIResources[0].Verbs, []string{"get", "list", "create", "update", "patch"})
	})

	t.Run("an update is written to the request's tenant and authorized with Check", func(t *testing.T) {
		checksMu.Lock()
		checks = nil
		checksMu.Unlock()
		res := serveAs("PUT", item, withSpec(t, `{"enabled":true,"jsonData":{"origin":"written"}}`), user)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		require.Contains(t, res.Body.String(), `"origin":"written"`)
		require.Equal(t, map[string]any{"origin": "written"}, tenants.services["stacks-1"].Plugins["example-app"].JSONData)

		checksMu.Lock()
		var writeChecks []types.CheckRequest
		for _, c := range checks {
			if c.Verb != "get" {
				writeChecks = append(writeChecks, c)
			}
		}
		checksMu.Unlock()
		require.Equal(t, []types.CheckRequest{{Verb: "update", Group: "plugins.grafana.app", Resource: "app", Namespace: "stacks-1", Name: "example-app"}}, writeChecks)

		// Subresources read the written settings from the same tenant store.
		res = serveAs("GET", item+"/health", "", user)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		call := <-v2.calls
		require.JSONEq(t, `{"origin":"written"}`, string(call.AppInstanceSettings.JsonData))
	})

	t.Run("changing enabled is rejected", func(t *testing.T) {
		res := serveAs("PUT", item, withSpec(t, `{"enabled":false,"jsonData":{"origin":"written"}}`), user)
		require.Equal(t, http.StatusBadRequest, res.Code, res.Body.String())
		require.True(t, tenants.services["stacks-1"].Plugins["example-app"].Enabled)
	})

	t.Run("a denied write is forbidden", func(t *testing.T) {
		body := withSpec(t, `{"enabled":true,"jsonData":{"origin":"denied"}}`)
		checksMu.Lock()
		allowWrites = false
		checksMu.Unlock()
		defer func() {
			checksMu.Lock()
			allowWrites = true
			checksMu.Unlock()
		}()
		res := serveAs("PUT", item, body, user)
		require.Equal(t, http.StatusForbidden, res.Code, res.Body.String())
		require.Equal(t, map[string]any{"origin": "written"}, tenants.services["stacks-1"].Plugins["example-app"].JSONData)
	})

	t.Run("another stack's settings cannot be written", func(t *testing.T) {
		body := withSpec(t, `{"enabled":true,"jsonData":{"origin":"cross"}}`)
		res := serveAs("PUT", item, body, settingsRequester("stacks-2"))
		require.Equal(t, http.StatusForbidden, res.Code, res.Body.String())
		require.Equal(t, map[string]any{"origin": "written"}, tenants.services["stacks-1"].Plugins["example-app"].JSONData)
		require.NotContains(t, tenants.resolved, "stacks-2")
	})

	t.Run("delete is not supported", func(t *testing.T) {
		res := serveAs("DELETE", item, "", user)
		require.GreaterOrEqual(t, res.Code, 400)
		require.Less(t, res.Code, 500)
		require.Contains(t, tenants.services["stacks-1"].Plugins, "example-app")
	})

	require.Equal(t, map[string]setting.UnifiedStorageConfig(nil), cfg.UnifiedStorage, "discovered plugins must not mutate shared config")
}
