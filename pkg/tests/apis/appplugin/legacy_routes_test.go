package appplugin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginaccesscontrol"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/util/testutil"
)

var legacyRoutePaths = []string{"/health", "/resources", "/resources/", "/resources/items"}

func legacyRequest(helper *apis.K8sTestHelper, path string) apis.K8sResponse[map[string]any] {
	return apis.DoRequest(helper, apis.RequestParams{User: helper.Org1.Admin, Path: "/api/plugins/" + testAppID + path}, &map[string]any{})
}

// With appplugins.rewriteLegacyAPIs, the legacy health and resources endpoints
// of an app plugin load its settings from the API. In unified-only storage the
// legacy settings table stays empty, so only the API knows the app is enabled.
func TestIntegrationAppPluginLegacyRoutes(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := setupHelperWithPlugin(t, rest.Mode5, testAppSetup{noBackend: true}, featuremgmt.FlagApppluginsRewriteLegacyAPIs)

	for _, path := range legacyRoutePaths {
		rsp := legacyRequest(helper, path)
		require.Equal(t, http.StatusBadRequest, rsp.Response.StatusCode, path)
		require.Equal(t, "plugin is not enabled", (*rsp.Result)["message"], path)
	}

	enableTestApp(t, helper)

	// The settings the legacy table does not have get each call to the plugin.
	requireCallsReachTheApp(t, helper)
}

// An auto-enabled app serves the legacy endpoints before its settings are
// saved, as it does without appplugins.rewriteLegacyAPIs.
func TestIntegrationAppPluginLegacyRoutesAutoEnabled(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	for _, mode := range []rest.DualWriterMode{rest.Mode0, rest.Mode5} {
		t.Run(fmt.Sprintf("mode %d", mode), func(t *testing.T) {
			helper := setupHelperWithPlugin(t, mode, testAppSetup{noBackend: true, autoEnabled: true}, featuremgmt.FlagApppluginsRewriteLegacyAPIs)
			requireCallsReachTheApp(t, helper)
		})
	}
}

// requireCallsReachTheApp checks that each legacy call gets past the settings
// to the app, which is loaded without its backend and so fails each call.
func requireCallsReachTheApp(t *testing.T, helper *apis.K8sTestHelper) {
	t.Helper()
	rsp := legacyRequest(helper, "/health")
	require.Equal(t, http.StatusInternalServerError, rsp.Response.StatusCode, string(rsp.Body))
	require.Equal(t, map[string]any{"message": "Plugin unavailable"}, *rsp.Result)
	for _, path := range []string{"/resources", "/resources/items"} {
		rsp := legacyRequest(helper, path)
		require.Equal(t, http.StatusInternalServerError, rsp.Response.StatusCode, "%s: %s", path, rsp.Body)
		require.Equal(t, "An error occurred within the plugin", (*rsp.Result)["message"], path)
	}
}

// Without appplugins.rewriteLegacyAPIs, the legacy endpoints read the legacy
// settings table, which does not have the settings the API saved.
func TestIntegrationAppPluginLegacyRoutesFlagDisabled(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := setupHelperWithPlugin(t, rest.Mode5, testAppSetup{noBackend: true})
	enableTestApp(t, helper)

	for _, path := range legacyRoutePaths {
		rsp := legacyRequest(helper, path)
		require.Equal(t, http.StatusNotFound, rsp.Response.StatusCode, path)
		require.Equal(t, "Plugin setting not found", (*rsp.Result)["message"], path)
	}
}

func legacySettings(helper *apis.K8sTestHelper, user apis.User) apis.K8sResponse[map[string]any] {
	return apis.DoRequest(helper, apis.RequestParams{User: user, Path: "/api/plugins/" + testAppID + "/settings"}, &map[string]any{})
}

// saveTestAppSettings saves the settings of the test app through the API, with
// a secure value.
func saveTestAppSettings(t *testing.T, helper *apis.K8sTestHelper) {
	t.Helper()
	client := helper.GetResourceClient(apis.ResourceClientArgs{User: helper.Org1.Admin, GVR: gvrSettings})
	_, err := client.Resource.Create(t.Context(), &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": testAppID + "/v0alpha1",
		"kind":       "Settings",
		"metadata":   map[string]any{"name": instanceName},
		"spec":       map[string]any{"upstream": "from-settings"},
		"secure":     map[string]any{"apiKey": map[string]any{"create": "my-secret-value"}},
	}}, metav1.CreateOptions{})
	require.NoError(t, err)
}

// With appplugins.rewriteLegacyAPIs, the legacy settings endpoint of an app
// plugin reports the settings the API saved, which the legacy table does not
// have in unified-only storage.
func TestIntegrationAppPluginLegacySettings(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	t.Run("reads the settings from the API", func(t *testing.T) {
		helper := setupHelperWithPlugin(t, rest.Mode5, testAppSetup{noBackend: true}, featuremgmt.FlagApppluginsRewriteLegacyAPIs)
		for _, user := range []apis.User{helper.Org1.Admin, helper.Org1.Viewer} {
			rsp := legacySettings(helper, user)
			require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))
			require.Equal(t, testAppID, (*rsp.Result)["id"])
			require.Equal(t, false, (*rsp.Result)["enabled"], "settings that were never saved are not enabled")
			require.Empty(t, (*rsp.Result)["jsonData"])
			require.Empty(t, (*rsp.Result)["secureJsonFields"])
		}

		saveTestAppSettings(t, helper)

		for _, user := range []apis.User{helper.Org1.Admin, helper.Org1.Viewer} {
			rsp := legacySettings(helper, user)
			require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))
			require.Equal(t, true, (*rsp.Result)["enabled"])
			require.Equal(t, map[string]any{"upstream": "from-settings"}, (*rsp.Result)["jsonData"])
			require.Equal(t, map[string]any{"apiKey": true}, (*rsp.Result)["secureJsonFields"])
			require.NotContains(t, string(rsp.Body), "my-secret-value")
		}
	})

	t.Run("an auto-enabled app is enabled before its settings are saved", func(t *testing.T) {
		helper := setupHelperWithPlugin(t, rest.Mode5, testAppSetup{noBackend: true, autoEnabled: true}, featuremgmt.FlagApppluginsRewriteLegacyAPIs)
		rsp := legacySettings(helper, helper.Org1.Admin)
		require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))
		require.Equal(t, true, (*rsp.Result)["enabled"])
		require.Equal(t, true, (*rsp.Result)["autoEnabled"])
	})

	t.Run("without the flag reads the legacy table", func(t *testing.T) {
		helper := setupHelperWithPlugin(t, rest.Mode5, testAppSetup{noBackend: true})
		saveTestAppSettings(t, helper)

		rsp := legacySettings(helper, helper.Org1.Admin)
		require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))
		require.Equal(t, false, (*rsp.Result)["enabled"], "the legacy table does not have the saved settings")
		require.Empty(t, (*rsp.Result)["jsonData"])
	})
}

func legacyProxyRequest(helper *apis.K8sTestHelper, user apis.User, method, path string) int {
	rsp := apis.DoRequest(helper, apis.RequestParams{User: user, Method: method, Path: "/api/plugin-proxy/" + testAppID + path}, &map[string]any{})
	return rsp.Response.StatusCode
}

// The legacy plugin-proxy endpoint forwards through the settings API's proxy
// routes, which read the settings the API saved, when both
// appplugins.rewriteLegacyAPIs and appplugins.handleProxyRequests are on.
func TestIntegrationAppPluginLegacyProxy(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	routes := func(upstream *proxyUpstream) []map[string]any {
		return []map[string]any{
			{"path": "api/admin", "method": http.MethodPost, "reqRole": "Admin", "url": upstream.URL + "/admin"},
			{"path": "api/*", "url": upstream.URL + "/api",
				"headers": []map[string]any{{"name": "X-Upstream", "content": "{{.JsonData.upstream}}"}}},
		}
	}

	t.Run("forwards with the settings from the API", func(t *testing.T) {
		upstream := newProxyUpstream(t)
		helper := setupHelperWithPlugin(t, rest.Mode5, testAppSetup{noBackend: true, routes: routes(upstream)},
			featuremgmt.FlagApppluginsRewriteLegacyAPIs, featuremgmt.FlagApppluginsHandleProxyRequests)
		viewer, admin := helper.Org1.Viewer, helper.Org1.Admin

		require.Equal(t, http.StatusBadRequest, legacyProxyRequest(helper, viewer, http.MethodGet, "/api/items"),
			"an app that is not enabled is refused by the API")
		require.Empty(t, upstream.take())

		saveTestAppSettings(t, helper)

		require.Equal(t, http.StatusOK, legacyProxyRequest(helper, viewer, http.MethodGet, "/api/items/1"))
		require.Equal(t, http.StatusOK, legacyProxyRequest(helper, admin, http.MethodPost, "/api/admin"))
		require.Equal(t, []string{"GET /api/items/1 from-settings", "POST /admin"}, upstream.take(),
			"the route's templates read the settings the API saved")

		require.Equal(t, http.StatusForbidden, legacyProxyRequest(helper, viewer, http.MethodPost, "/api/admin"),
			"the matched route's role is still required")
		require.Equal(t, http.StatusNotFound, legacyProxyRequest(helper, viewer, http.MethodGet, "/elsewhere"))
		require.Empty(t, upstream.take())
	})

	for name, flags := range map[string][]string{
		"without rewriteLegacyAPIs":   {featuremgmt.FlagApppluginsHandleProxyRequests},
		"without handleProxyRequests": {featuremgmt.FlagApppluginsRewriteLegacyAPIs},
	} {
		t.Run("reads the legacy table "+name, func(t *testing.T) {
			upstream := newProxyUpstream(t)
			helper := setupHelperWithPlugin(t, rest.Mode5, testAppSetup{noBackend: true, routes: routes(upstream)}, flags...)
			saveTestAppSettings(t, helper)

			require.Equal(t, http.StatusNotFound, legacyProxyRequest(helper, helper.Org1.Viewer, http.MethodGet, "/api/items/1"),
				"the legacy table does not have the saved settings")
			require.Empty(t, upstream.take())
		})
	}
}

func writeLegacySettings(t *testing.T, helper *apis.K8sTestHelper, enabled bool, data map[string]any, secrets map[string]string) apis.K8sResponse[map[string]any] {
	t.Helper()
	body, err := json.Marshal(map[string]any{"enabled": enabled, "jsonData": data, "secureJsonData": secrets})
	require.NoError(t, err)
	return apis.DoRequest(helper, apis.RequestParams{
		User: helper.Org1.Admin, Method: http.MethodPost, Path: "/api/plugins/" + testAppID + "/settings", Body: body,
	}, &map[string]any{})
}

// Compare the original routes with middleware enabled and with rewriting requested
// without an API. All three must retain the legacy statuses, bodies and writes.
func TestIntegrationAppPluginLegacyCompatibility(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	type result struct {
		Status int
		Body   any
	}
	var baseline map[string]result
	for _, tc := range []struct {
		name  string
		noAPI bool
		flags []string
	}{
		{name: "original routes", noAPI: true},
		{name: "router without legacy rewriting"},
		{name: "legacy rewriting without router", noAPI: true, flags: []string{featuremgmt.FlagApppluginsRewriteLegacyAPIs, featuremgmt.FlagApppluginsHandleProxyRequests}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := newProxyUpstream(t)
			helper := setupHelperWithPlugin(t, rest.Mode0, testAppSetup{
				noBackend: true, noSettingsAPI: tc.noAPI,
				routes: []map[string]any{
					{"path": "api/admin", "method": "POST", "reqRole": "Admin", "url": upstream.URL + "/admin"},
					{"path": "api/*", "url": upstream.URL + "/api", "headers": []map[string]any{{"name": "X-Upstream", "content": "{{.JsonData.upstream}}"}}},
				},
			}, tc.flags...)
			got := map[string]result{}
			capture := func(stage string) {
				for _, user := range []apis.User{helper.Org1.Admin, helper.Org1.Viewer} {
					role := user.Identity.GetLogin()
					paths := []string{
						"/api/plugins/" + testAppID + "/health",
						"/api/plugins/" + testAppID + "/resources",
						"/api/plugins/" + testAppID + "/resources/",
						"/api/plugins/" + testAppID + "/resources/items",
						"/api/plugin-proxy/" + testAppID,
						"/api/plugin-proxy/" + testAppID + "/",
						"/api/plugin-proxy/" + testAppID + "/api/items",
					}
					for _, path := range paths {
						rsp := apis.DoRequest(helper, apis.RequestParams{User: user, Path: path}, new(any))
						got[stage+role+path] = result{rsp.Response.StatusCode, *rsp.Result}
					}
					rsp := legacySettings(helper, user)
					require.Equal(t, http.StatusOK, rsp.Response.StatusCode)
					got[stage+role+"settings"] = result{rsp.Response.StatusCode, map[string]any{
						"enabled": (*rsp.Result)["enabled"], "jsonData": (*rsp.Result)["jsonData"], "secureJsonFields": (*rsp.Result)["secureJsonFields"],
					}}
					require.NotContains(t, string(rsp.Body), "secret-value")
				}
			}
			capture("unsaved")
			rsp := writeLegacySettings(t, helper, true, map[string]any{"upstream": "legacy"}, map[string]string{"token": "secret-value"})
			require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))
			require.Equal(t, "Plugin settings updated", (*rsp.Result)["message"])
			capture("enabled")
			require.Equal(t, []string{"GET /api/items legacy", "GET /api/items legacy"}, upstream.take())
			require.Equal(t, http.StatusForbidden, legacyProxyRequest(helper, helper.Org1.Viewer, http.MethodPost, "/api/admin"))
			require.Equal(t, http.StatusOK, legacyProxyRequest(helper, helper.Org1.Admin, http.MethodPost, "/api/admin"))
			require.Equal(t, []string{"POST /admin"}, upstream.take())
			rsp = writeLegacySettings(t, helper, false, map[string]any{"upstream": "disabled"}, nil)
			require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))
			capture("disabled")
			require.Empty(t, upstream.take())
			if baseline == nil {
				baseline = got
			} else {
				require.Equal(t, baseline, got)
			}
		})
	}
}

func TestIntegrationAppPluginLegacySettingsWrites(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	for _, mode := range []rest.DualWriterMode{rest.Mode0, rest.Mode5} {
		t.Run(fmt.Sprintf("mode %d", mode), func(t *testing.T) {
			upstream := newProxyUpstream(t)
			helper := setupHelperWithPlugin(t, mode, testAppSetup{noBackend: true, routes: []map[string]any{
				{"path": "api/*", "url": upstream.URL + "/api", "headers": []map[string]any{{"name": "X-Upstream", "content": "{{.JsonData.upstream}} {{.SecureJsonData.token}}"}}},
			}}, featuremgmt.FlagApppluginsRewriteLegacyAPIs, featuremgmt.FlagApppluginsHandleProxyRequests)
			denied := apis.DoRequest(helper, apis.RequestParams{
				User: helper.Org1.Viewer, Method: http.MethodPost, Path: "/api/plugins/" + testAppID + "/settings",
				Body: []byte(`{"enabled":true}`),
			}, new(any))
			require.Equal(t, http.StatusForbidden, denied.Response.StatusCode)
			for _, value := range []string{"created", "updated"} {
				var secrets map[string]string
				if value == "created" {
					secrets = map[string]string{"token": "secret-value"}
				}
				rsp := writeLegacySettings(t, helper, true, map[string]any{"upstream": value}, secrets)
				require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))
				require.Equal(t, "Plugin settings updated", (*rsp.Result)["message"])
				settings := legacySettings(helper, helper.Org1.Admin)
				require.Equal(t, true, (*settings.Result)["enabled"])
				require.Equal(t, map[string]any{"upstream": value}, (*settings.Result)["jsonData"])
				require.Equal(t, map[string]any{"token": true}, (*settings.Result)["secureJsonFields"])
				require.NotContains(t, string(settings.Body), "secret-value")
				require.Equal(t, http.StatusOK, legacyProxyRequest(helper, helper.Org1.Admin, http.MethodGet, "/api/items"))
				require.Equal(t, []string{"GET /api/items " + value + " secret-value"}, upstream.take())
			}
			rsp := writeLegacySettings(t, helper, true, map[string]any{}, map[string]string{"token": ""})
			require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))
			settings := legacySettings(helper, helper.Org1.Admin)
			require.Empty(t, (*settings.Result)["secureJsonFields"])
			for range 2 {
				rsp = writeLegacySettings(t, helper, false, nil, nil)
				require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))
			}
			settings = legacySettings(helper, helper.Org1.Admin)
			require.Equal(t, false, (*settings.Result)["enabled"])
		})
	}
}

func TestIntegrationAppPluginLegacyAutoEnabledSettingsWrites(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	for _, mode := range []rest.DualWriterMode{rest.Mode0, rest.Mode5} {
		t.Run(fmt.Sprintf("mode %d", mode), func(t *testing.T) {
			helper := setupHelperWithPlugin(t, mode, testAppSetup{noBackend: true, autoEnabled: true}, featuremgmt.FlagApppluginsRewriteLegacyAPIs)
			rsp := writeLegacySettings(t, helper, true, map[string]any{"saved": true}, nil)
			require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))
			rsp = writeLegacySettings(t, helper, false, nil, nil)
			require.Equal(t, http.StatusBadRequest, rsp.Response.StatusCode)
			require.Equal(t, "Cannot disable auto-enabled plugin", (*rsp.Result)["message"])
			settings := legacySettings(helper, helper.Org1.Admin)
			require.Equal(t, true, (*settings.Result)["enabled"])
			require.Equal(t, map[string]any{"saved": true}, (*settings.Result)["jsonData"])
		})
	}
}

func TestIntegrationAppPluginLegacySettingsWritePermission(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	for _, tc := range []struct {
		name    string
		mode    rest.DualWriterMode
		rewrite bool
	}{
		{name: "legacy", mode: rest.Mode0},
		{name: "API with legacy storage", mode: rest.Mode0, rewrite: true},
		{name: "API with unified storage", mode: rest.Mode5, rewrite: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var flags []string
			if tc.rewrite {
				flags = append(flags, featuremgmt.FlagApppluginsRewriteLegacyAPIs)
			}
			helper := setupHelperWithPlugin(t, tc.mode, testAppSetup{noBackend: true}, flags...)
			writer := helper.CreateUser("settings-writer", apis.Org1, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{{
				Actions: []string{pluginaccesscontrol.ActionWrite}, Resource: "plugins", ResourceID: testAppID, ResourceAttribute: "id",
			}})
			wrongPlugin := helper.CreateUser("other-plugin-writer", apis.Org1, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{{
				Actions: []string{pluginaccesscontrol.ActionWrite}, Resource: "plugins", ResourceID: "other-app", ResourceAttribute: "id",
			}})
			for _, enabled := range []bool{true, true, false, true} {
				body, err := json.Marshal(map[string]any{"enabled": enabled, "jsonData": map[string]any{"saved": true}})
				require.NoError(t, err)
				denied := apis.DoRequest(helper, apis.RequestParams{User: wrongPlugin, Method: http.MethodPost, Path: "/api/plugins/" + testAppID + "/settings", Body: body}, new(any))
				require.Equal(t, http.StatusForbidden, denied.Response.StatusCode, string(denied.Body))
				response := apis.DoRequest(helper, apis.RequestParams{User: writer, Method: http.MethodPost, Path: "/api/plugins/" + testAppID + "/settings", Body: body}, new(any))
				require.Equal(t, http.StatusOK, response.Response.StatusCode, string(response.Body))
				settings := legacySettings(helper, helper.Org1.Admin)
				require.Equal(t, http.StatusOK, settings.Response.StatusCode, string(settings.Body))
				require.Equal(t, enabled, (*settings.Result)["enabled"])
			}
			if tc.rewrite {
				client := helper.GetResourceClient(apis.ResourceClientArgs{User: writer, GVR: gvrSettings})
				err := client.Resource.Delete(t.Context(), instanceName, metav1.DeleteOptions{})
				require.True(t, apierrors.IsForbidden(err), "direct API deletes still need install permission: %v", err)
			}
		})
	}
}
