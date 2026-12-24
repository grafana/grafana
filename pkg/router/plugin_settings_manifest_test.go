package router

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/app"
	appmanifestv1alpha2 "github.com/grafana/grafana-app-sdk/app/appmanifest/v1alpha2"
	"github.com/grafana/grafana-app-sdk/routes"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	clientv3 "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/stretchr/testify/require"
	"k8s.io/kube-openapi/pkg/spec3"
)

// The published settings manifest can replace the plugin.json routes it was
// converted from: a plugin that declares it, and no routes, serves the same
// proxy routes.
func TestPublishedSettingsManifestReplacesPluginJSONRoutes(t *testing.T) {
	client := func(context.Context, string) (plugins.Client, clientv3.Client, error) { return nil, nil, nil }
	legacy := definition.PluginDefinition{JSONData: plugins.JSONData{ID: "example-app", Type: plugins.TypeApp, Routes: []*plugins.Route{
		{Path: "/api/items", Method: http.MethodGet, URL: "https://{{.JsonData.host}}/items", ReqRole: authlib.RoleEditor},
		{Path: "/api/items/*", Method: http.MethodDelete, URL: "https://{{.JsonData.host}}/items", ReqAction: "example-app.items:write"},
		{
			Path:      "token",
			Method:    http.MethodPost,
			URL:       "https://login.example.com",
			Headers:   []routes.ProxyHeader{{Name: "Authorization", Content: "Bearer {{.SecureJsonData.token}}"}},
			URLParams: []routes.ProxyURLParam{{Name: "key", Content: "{{.SecureJsonData.key}}"}},
			TokenAuth: &routes.ProxyTokenAuth{URL: "https://login.example.com/{{.JsonData.tenant}}", Scopes: []string{"a"}},
			Body:      json.RawMessage(`{"grant_type": "client_credentials"}`),
		},
	}}}
	require.NoError(t, legacy.LoadSettings())
	legacy.Settings.AppDisplayName = "Example"

	backend, err := newPluginSettingsBackend(legacy, client, PluginDependencies{})
	require.NoError(t, err)
	served, ok := backend.GroupDefinition()
	require.True(t, ok, "the settings backend serves the settings group")
	require.Equal(t, "example-app", served.Group)
	published, ok := backendManifest(backend)
	require.True(t, ok)
	require.Equal(t, "example-app", published.AppName)
	require.Equal(t, "Example", published.AppDisplayName, "a plugin without a plugin manifest is named by its settings manifest")
	body, err := appManifestJSON(published)
	require.NoError(t, err)
	require.Contains(t, string(body), routes.ExtensionProxy, "the proxy routes are published with where they forward to")

	var decoded appmanifestv1alpha2.AppManifest
	require.NoError(t, json.Unmarshal(body, &decoded))
	data, err := decoded.Spec.ToManifestData()
	require.NoError(t, err)
	migrated := definition.PluginDefinition{JSONData: plugins.JSONData{ID: "example-app", Type: plugins.TypeApp}, Settings: &data}
	require.NoError(t, migrated.LoadSettings())

	require.Equal(t, proxyRoutesOf(t, legacy.Settings), proxyRoutesOf(t, migrated.Settings))
}

// proxyRoutesOf returns the plugin route each method of each proxy path
// forwards with.
func proxyRoutesOf(t *testing.T, settings *app.ManifestData) map[string]*plugins.Route {
	t.Helper()
	require.NotNil(t, settings)
	out := map[string]*plugins.Route{}
	for path, props := range settings.Versions[0].OpenAPI.Paths {
		specPath, ok := strings.CutPrefix(path, definition.SettingsProxyRoot)
		if !ok {
			continue
		}
		for method, op := range routes.Operations(&props) {
			route, ok, err := definition.ProxyRouteFromOperation(specPath, method, op)
			require.NoError(t, err)
			require.True(t, ok, "%s %s", method, path)
			if route.Body != nil {
				// Encoding the manifest compacts the body template.
				var v any
				require.NoError(t, json.Unmarshal(route.Body, &v))
				route.Body, _ = json.Marshal(v)
			}
			if route.TokenAuth != nil && len(route.TokenAuth.Params) == 0 {
				route.TokenAuth.Params = nil // decoded as an empty map, which is the same
			}
			out[method+" "+specPath] = route
		}
	}
	require.NotEmpty(t, out)
	return out
}

// The settings handler serves the settings group, so a change to it that the
// projected settings manifest does not show still rebuilds the handler.
func TestPluginSettingsKeyFollowsTheSettingsGroup(t *testing.T) {
	settings := manifest.GroupDefinition{Group: "example-app", Versions: []manifest.VersionDefinition{{Name: "v0alpha1", Served: true}}}
	plugin := definition.PluginDefinition{
		JSONData: plugins.JSONData{ID: "example-app", Type: plugins.TypeApp},
		Plugin:   &manifest.PluginManifest{ID: "example-app", APIs: []manifest.GroupDefinition{settings}},
		Settings: &app.ManifestData{Group: "example-app", Versions: []app.ManifestVersion{{Name: "v0alpha1", Served: true}}},
	}
	before, err := pluginManifestKeyData(plugin, nil, "")
	require.NoError(t, err)

	settings.Kinds = map[string]manifest.KindDefinition{"Settings": {Resource: "app", Plural: "Settings",
		Versions: map[string]manifest.VersionedKindDefinition{"v0alpha1": {
			Routes: map[string]spec3.PathProps{"/resources/ping": {Get: &spec3.Operation{}}},
		}}}}
	plugin.Plugin = &manifest.PluginManifest{ID: "example-app", APIs: []manifest.GroupDefinition{settings}}
	after, err := pluginManifestKeyData(plugin, nil, "")
	require.NoError(t, err)
	require.NotEqual(t, before, after)
}
