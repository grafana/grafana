package router

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	appclientv3 "github.com/grafana/grafana-app-sdk/plugin/client/v3"
	"github.com/stretchr/testify/require"

	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginroute/appsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

// settingsPatterns compiles plugin ID patterns as SettingsDependencies.Plugins
// takes them.
func settingsPatterns(patterns ...string) []*regexp.Regexp {
	if len(patterns) == 0 {
		return nil
	}
	return CompileGroupPatterns(patterns)
}

type settingsDestroyStore struct {
	grafanarest.Storage
	destroyed int
}

func (s *settingsDestroyStore) Destroy() { s.destroyed++ }

// Only the plugins source serves app settings, and only for the app plugins
// that SettingsDependencies.Plugins and the group patterns both select.
func TestPluginManifestsSettingsSourceGateAndFilter(t *testing.T) {
	deployment := definition.PluginDeployments{Plugins: []definition.PluginDeployment{
		{Definition: definition.PluginDefinition{JSONData: plugins.JSONData{ID: "example-app", Type: plugins.TypeApp}}},
		{Definition: definition.PluginDefinition{JSONData: plugins.JSONData{ID: "other-app", Type: plugins.TypeApp}}},
		{Definition: definition.PluginDefinition{JSONData: plugins.JSONData{ID: "data-source", Type: plugins.TypeDataSource}}},
	}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewEncoder(w).Encode(deployment))
	}))
	defer srv.Close()
	for _, tc := range []struct {
		source  string
		plugins []string
		pattern string
		want    []string
	}{
		{SourcePlugins, nil, "", nil},
		{SourcePlugins, []string{"*"}, "", []string{"example-app", "other-app"}},
		{SourcePlugins, []string{"example-app"}, "", []string{"example-app"}},
		{SourcePlugins, []string{"example-app", "other-app"}, "", []string{"example-app", "other-app"}},
		{SourcePlugins, []string{"example-app", "example-app"}, "", []string{"example-app"}},
		{SourcePlugins, []string{"*-app"}, "other-app", []string{"other-app"}},
		{SourcePlugins, []string{"example-app"}, "other-app", nil},
		{SourcePlugins, []string{"example-.*"}, "", nil},
		{SourcePlugins, []string{"example"}, "", nil},
		{SourceCore, []string{"*"}, "", nil},
		{SourceBridge, []string{"*"}, "", nil},
	} {
		var patterns []string
		if tc.pattern != "" {
			patterns = []string{tc.pattern}
		}
		target, err := newPluginManifestsTarget(tc.source, srv.URL, CompileGroupPatterns(patterns), srv.Client(), defaultPluginGRPCConfig(), PluginDependencies{Settings: SettingsDependencies{Plugins: settingsPatterns(tc.plugins...)}})
		require.NoError(t, err)
		backends, skipped, err := target.Fetch(t.Context())
		require.NoError(t, err)
		require.Zero(t, skipped)
		var groups []string
		for _, b := range backends {
			groups = append(groups, b.Group().Name)
		}
		require.ElementsMatch(t, tc.want, groups, "source=%s plugins=%q pattern=%q", tc.source, tc.plugins, tc.pattern)
		target.close()
	}
}

// Serving a plugin's settings must not drop the routes its manifest declares.
func TestPluginManifestsSettingsKeepManifestRoutes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(pluginManifestsFixture))
	}))
	defer srv.Close()
	for _, tc := range []struct {
		plugins string
		want    []string
	}{
		{"", []string{"appsdktest.ext.grafana.app"}},
		{"no-manifest-plugin", []string{"appsdktest.ext.grafana.app", "no-manifest-plugin"}},
		{"grafana-appsdktest-app", []string{"appsdktest.ext.grafana.app", "grafana-appsdktest-app"}},
	} {
		t.Run(tc.plugins, func(t *testing.T) {
			var plugins []*regexp.Regexp
			if tc.plugins != "" {
				plugins = settingsPatterns(tc.plugins)
			}
			target, err := newPluginManifestsTarget(SourcePlugins, srv.URL, nil, srv.Client(), defaultPluginGRPCConfig(), PluginDependencies{Settings: SettingsDependencies{Plugins: plugins}})
			require.NoError(t, err)
			t.Cleanup(target.close)
			backends, skipped, err := target.Fetch(t.Context())
			require.NoError(t, err)
			require.Zero(t, skipped)
			var groups []string
			for _, b := range backends {
				groups = append(groups, b.Group().Name)
			}
			require.ElementsMatch(t, tc.want, groups)
		})
	}
}

// A settings backend destroys its store once: when its handler is retired, or
// when its load fails.
func TestPluginSettingsStoreLifecycle(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "retirement", true: "failed load"}[fail], func(t *testing.T) {
			store := &settingsDestroyStore{Storage: appsettings.NewLegacySettingsStore("example-app", "example-app", &pluginsettings.FakePluginSettings{})}
			deps := PluginDependencies{DualWrite: dualwrite.ProvideServiceForTests(nil), ContextProvider: namespacePluginContext{}, Unified: &resource.MockResourceClient{}, Settings: SettingsDependencies{ReadOnly: true, LegacyStore: func(context.Context, string) (grafanarest.Storage, error) { return store, nil }}}
			if fail {
				deps.ContextProvider = nil
			}
			plugin := definition.PluginDefinition{JSONData: plugins.JSONData{ID: "example-app", Type: plugins.TypeApp}}
			loadSettingsManifest(t.Context(), &plugin)
			b, err := newPluginSettingsBackend(plugin, func(context.Context, string) (plugins.Client, appclientv3.Client, error) {
				return struct{ plugins.Client }{}, nil, nil
			}, deps)
			require.NoError(t, err)
			h, err := b.Load(t.Context())
			if fail {
				require.ErrorContains(t, err, "context provider")
			} else {
				require.NoError(t, err)
				require.Zero(t, store.destroyed)
				h.(interface{ Destroy() }).Destroy()
				h.(interface{ Destroy() }).Destroy()
			}
			require.Equal(t, 1, store.destroyed)
		})
	}
}

func TestPluginManifestsSettingsBackendStatus(t *testing.T) {
	target, err := newPluginManifestsTarget(SourcePlugins, "http://127.0.0.1:1/plugins", nil, http.DefaultClient, defaultPluginGRPCConfig(), PluginDependencies{})
	require.NoError(t, err)
	t.Cleanup(target.close)
	for _, tc := range []struct {
		host string
		want bool
	}{
		{host: "", want: false},
		{host: "example-app.plugins.svc:10000", want: true},
		// A BaaS HTTP host serves v3 only, and settings use v2.
		{host: "https://example-app.baas.example", want: false},
	} {
		t.Run(tc.host, func(t *testing.T) {
			b, err := target.newSettingsBackend(t.Context(), definition.PluginDeployment{
				Host:       tc.host,
				Definition: definition.PluginDefinition{JSONData: plugins.JSONData{ID: "example-app", Type: plugins.TypeApp}},
			})
			require.NoError(t, err)
			status, ok := b.PluginStatus()
			require.True(t, ok)
			require.Equal(t, tc.want, status.HasBackend)
			require.Equal(t, tc.want, b.acquire != nil)
		})
	}
}

// A plugin listed twice in the manifests is served by one settings backend,
// with the same deployment it had.
func TestPluginManifestsSettingsDuplicateEntries(t *testing.T) {
	deployment := definition.PluginDeployments{Plugins: []definition.PluginDeployment{
		{Definition: definition.PluginDefinition{JSONData: plugins.JSONData{ID: "example-app", Type: plugins.TypeApp}}},
	}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewEncoder(w).Encode(deployment))
	}))
	defer srv.Close()
	source, err := NewPluginManifestsSource(PluginManifestsSourceOptions{
		Source: SourcePlugins,
		URL:    srv.URL,
		Client: srv.Client(),
		GRPC:   defaultPluginGRPCConfig(),
	}, PluginDependencies{Settings: SettingsDependencies{Plugins: settingsPatterns("example-app")}})
	require.NoError(t, err)
	loader := newSourcesLoader(SourcesLoaderOptions{Sources: []*PolledSource{source}})
	t.Cleanup(func() { require.NoError(t, loader.stopping(nil)) })
	dirty := make(chan struct{}, 1)

	source.poll(t.Context(), dirty)
	backends, err := loader.Load(t.Context())
	require.NoError(t, err)
	require.Len(t, backends, 1)
	require.Equal(t, "example-app", backends[0].Group().Name)

	deployment.Plugins = append(deployment.Plugins, deployment.Plugins[0])
	source.poll(t.Context(), dirty)
	duplicates, err := loader.Load(t.Context())
	require.NoError(t, err)
	require.Len(t, duplicates, 1)
	require.Equal(t, backends[0].Key(), duplicates[0].Key(), "duplicate plugin entries must retain the same deployment")
}
