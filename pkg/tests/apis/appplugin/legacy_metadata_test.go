package appplugin

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana/pkg/apiserver/rest"
	legacyplugins "github.com/grafana/grafana/pkg/legacyapi/plugins"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationAppPluginLegacySettingsMetadata(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	helper := setupHelperWithPlugin(t, rest.Mode5, testAppSetup{noBackend: true, pluginMetadata: true}, featuremgmt.FlagApppluginsRewriteLegacyAPIs)

	// The adapter has only an HTTP upstream, as in a gateway with no plugin store.
	var paths []string
	handler := &legacyplugins.Handler{API: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		rsp := apis.DoRequest(helper, apis.RequestParams{
			User: helper.Org1.Admin, Method: r.Method, Path: r.URL.RequestURI(), Body: body,
		}, new(any))
		w.WriteHeader(rsp.Response.StatusCode)
		_, _ = w.Write(rsp.Body)
	})}
	for _, saved := range []bool{false, true} {
		if saved {
			saveTestAppSettings(t, helper)
		}
		paths = nil
		request := httptest.NewRequest(http.MethodGet, "/api/plugins/"+testAppID+"/settings", nil)
		call, ok := legacyplugins.ParsePath(request.URL.Path)
		require.True(t, ok)
		response := httptest.NewRecorder()
		namespace := helper.Namespacer(helper.Org1.Admin.Identity.GetOrgID())
		handler.Serve(response, request, namespace, call)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var got map[string]any
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &got))
		local := legacySettings(helper, helper.Org1.Admin)
		require.Equal(t, http.StatusOK, local.Response.StatusCode)
		for _, field := range []string{"id", "name", "type", "enabled", "autoEnabled", "module", "baseUrl", "signature", "signatureType", "signatureOrg", "jsonData", "secureJsonFields"} {
			require.Equal(t, (*local.Result)[field], got[field], field)
		}
		require.NotContains(t, response.Body.String(), "my-secret-value")
		require.Equal(t, []string{
			"/apis/plugins.grafana.app/v0alpha1/namespaces/" + namespace + "/metas/" + testAppID,
			"/apis/" + testAppID + "/v0alpha1/namespaces/" + namespace + "/app/instance",
		}, paths)
	}
}

func TestIntegrationLegacyDatasourceSettingsMetadata(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	helper := setupHelperWithPlugin(t, rest.Mode0, testAppSetup{noBackend: true, pluginMetadata: true}, featuremgmt.FlagApppluginsRewriteLegacyAPIs)
	client := helper.GetResourceClient(apis.ResourceClientArgs{User: helper.Org1.Admin, GVR: schema.GroupVersionResource{
		Group: "plugins.grafana.app", Version: "v0alpha1", Resource: "plugins",
	}})
	// pluginInstallAPISync has already created the record of an installed plugin.
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		_, err := client.Resource.Get(t.Context(), "grafana-testdata-datasource", metav1.GetOptions{})
		require.NoError(c, err)
	}, 30*time.Second, 250*time.Millisecond)
	for _, user := range []apis.User{helper.Org1.Admin, helper.Org1.Viewer} {
		var paths []string
		handler := &legacyplugins.Handler{API: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			paths = append(paths, r.URL.Path)
			rsp := apis.DoRequest(helper, apis.RequestParams{User: user, Path: r.URL.RequestURI()}, new(any))
			w.WriteHeader(rsp.Response.StatusCode)
			_, _ = w.Write(rsp.Body)
		})}
		request := httptest.NewRequest(http.MethodGet, "/api/plugins/grafana-testdata-datasource/settings", nil)
		call, ok := legacyplugins.ParsePath(request.URL.Path)
		require.True(t, ok)
		response := httptest.NewRecorder()
		namespace := helper.Namespacer(user.Identity.GetOrgID())
		handler.Serve(response, request, namespace, call)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var got map[string]any
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &got))
		legacy := apis.DoRequest(helper, apis.RequestParams{User: user, Path: request.URL.Path}, &map[string]any{})
		require.Equal(t, http.StatusOK, legacy.Response.StatusCode, string(legacy.Body))
		for _, field := range []string{"id", "name", "type", "enabled", "autoEnabled", "module", "baseUrl", "defaultNavUrl", "signature", "signatureType", "signatureOrg", "jsonData", "secureJsonFields"} {
			require.Equal(t, (*legacy.Result)[field], got[field], field)
		}
		require.Equal(t, "datasource", got["type"])
		require.Equal(t, []string{"/apis/plugins.grafana.app/v0alpha1/namespaces/" + namespace + "/metas/grafana-testdata-datasource"}, paths,
			"a datasource plugin has no app settings to fetch")
	}
}

func TestIntegrationAppPluginLegacySettingsWithoutMetadataPermissions(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	helper := setupHelperWithPlugin(t, rest.Mode5, testAppSetup{noBackend: true, noMetadataRoles: true}, featuremgmt.FlagApppluginsRewriteLegacyAPIs)
	for _, user := range []apis.User{helper.Org1.Admin, helper.Org1.Viewer} {
		namespace := helper.Namespacer(user.Identity.GetOrgID())
		direct := apis.DoRequest(helper, apis.RequestParams{
			User: user, Path: "/apis/plugins.grafana.app/v0alpha1/namespaces/" + namespace + "/metas/" + testAppID,
		}, new(any))
		require.Equal(t, http.StatusForbidden, direct.Response.StatusCode, string(direct.Body))
		legacy := legacySettings(helper, user)
		require.Equal(t, http.StatusOK, legacy.Response.StatusCode, string(legacy.Body))
		require.Equal(t, testAppID, (*legacy.Result)["id"])
		require.Equal(t, false, (*legacy.Result)["enabled"])
	}
	denied := apis.DoRequest(helper, apis.RequestParams{
		User: helper.Org1.Viewer, Method: http.MethodPost, Path: "/api/plugins/" + testAppID + "/settings",
		Body: []byte(`{"enabled":true}`),
	}, new(any))
	require.Equal(t, http.StatusForbidden, denied.Response.StatusCode, string(denied.Body))
}

func TestIntegrationAppPluginLegacySettingsWithoutPluginRecord(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	for _, noRoles := range []bool{false, true} {
		name := "with metadata permissions"
		if noRoles {
			name = "without metadata permissions"
		}
		t.Run(name, func(t *testing.T) {
			helper := setupHelperWithPlugin(t, rest.Mode5, testAppSetup{noBackend: true, noPluginRecord: true, noMetadataRoles: noRoles}, featuremgmt.FlagApppluginsRewriteLegacyAPIs)
			for _, user := range []apis.User{helper.Org1.Admin, helper.Org1.Viewer} {
				response := legacySettings(helper, user)
				require.Equal(t, http.StatusOK, response.Response.StatusCode, string(response.Body))
				require.Equal(t, testAppID, (*response.Result)["id"])
				require.Equal(t, false, (*response.Result)["enabled"])
			}
			denied := legacySettings(helper, helper.Org1.None)
			require.Equal(t, http.StatusForbidden, denied.Response.StatusCode, string(denied.Body))
			saveTestAppSettings(t, helper)
			response := legacySettings(helper, helper.Org1.Admin)
			require.Equal(t, http.StatusOK, response.Response.StatusCode, string(response.Body))
			require.Equal(t, true, (*response.Result)["enabled"])
			if !noRoles {
				namespace := helper.Namespacer(helper.Org1.Admin.Identity.GetOrgID())
				for _, path := range []string{"plugins/" + testAppID, "metas/missing-app"} {
					response := apis.DoRequest(helper, apis.RequestParams{User: helper.Org1.Admin, Path: "/apis/plugins.grafana.app/v0alpha1/namespaces/" + namespace + "/" + path}, new(any))
					require.Equal(t, http.StatusNotFound, response.Response.StatusCode, string(response.Body))
				}
			}
		})
	}
}
