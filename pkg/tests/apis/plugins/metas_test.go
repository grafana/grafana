package plugins

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	pluginsv0alpha1 "github.com/grafana/grafana/apps/plugins/pkg/apis/plugins/v0alpha1"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationPluginMeta(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Run("list plugin metas", func(t *testing.T) {
		helper := setupHelper(t)
		ctx := t.Context()
		client := helper.GetResourceClient(apis.ResourceClientArgs{
			User: helper.Org1.Admin,
			GVR:  gvrPlugins,
		})

		plugin1Name := "test-plugin-metas-1"
		plugin1 := helper.LoadYAMLOrJSON(fmt.Sprintf(`{
			"apiVersion": "plugins.grafana.app/v0alpha1",
			"kind": "Plugin",
			"metadata": {"name": "%s"},
			"spec": {"id": "piechart", "version": "1.0.0"}
		}`, plugin1Name))
		_, err := client.Resource.Create(ctx, plugin1, metav1.CreateOptions{})
		require.NoError(t, err)

		plugin2Name := "test-plugin-metas-2"
		plugin2 := helper.LoadYAMLOrJSON(fmt.Sprintf(`{
			"apiVersion": "plugins.grafana.app/v0alpha1",
			"kind": "Plugin",
			"metadata": {"name": "%s"},
			"spec": {"id": "table", "version": "1.0.0"}
		}`, plugin2Name))
		_, err = client.Resource.Create(ctx, plugin2, metav1.CreateOptions{})
		require.NoError(t, err)

		namespace := helper.Namespacer(helper.Org1.Admin.Identity.GetOrgID())
		path := fmt.Sprintf("/apis/plugins.grafana.app/v0alpha1/namespaces/%s/metas", namespace)
		response := apis.DoRequest(helper, apis.RequestParams{
			User:   helper.Org1.Admin,
			Method: "GET",
			Path:   path,
		}, &pluginsv0alpha1.MetaList{})

		require.NotNil(t, response.Result)
		require.NotNil(t, response.Result.Items)
		require.GreaterOrEqual(t, len(response.Result.Items), 2)

		foundIDs := make(map[string]bool)
		for _, item := range response.Result.Items {
			require.NotNil(t, item.Spec.PluginJson)
			foundIDs[item.Spec.PluginJson.Id] = true
			require.NotEmpty(t, item.Spec.PluginJson.Id)
			require.NotEmpty(t, item.Spec.PluginJson.Type)
			require.NotEmpty(t, item.Spec.PluginJson.Name)
		}
		require.True(t, foundIDs["piechart"])
		require.True(t, foundIDs["table"])
	})

	t.Run("list plugin metas with no plugins", func(t *testing.T) {
		helper := setupHelper(t)
		namespace := helper.Namespacer(helper.Org1.Admin.Identity.GetOrgID())
		path := fmt.Sprintf("/apis/plugins.grafana.app/v0alpha1/namespaces/%s/metas", namespace)
		response := apis.DoRequest(helper, apis.RequestParams{
			User:   helper.Org1.Admin,
			Method: "GET",
			Path:   path,
		}, &pluginsv0alpha1.MetaList{})

		require.NotNil(t, response.Result)
		require.NotNil(t, response.Result.Items)
		require.GreaterOrEqual(t, len(response.Result.Items), 0)
	})

	t.Run("get plugin meta", func(t *testing.T) {
		helper := setupHelper(t)
		ctx := t.Context()
		client := helper.GetResourceClient(apis.ResourceClientArgs{
			User: helper.Org1.Admin,
			GVR:  gvrPlugins,
		})

		pluginName := "test-plugin-meta"
		plugin := helper.LoadYAMLOrJSON(fmt.Sprintf(`{
			"apiVersion": "plugins.grafana.app/v0alpha1",
			"kind": "Plugin",
			"metadata": {"name": "%s"},
			"spec": {"id": "piechart", "version": "1.0.0"}
		}`, pluginName))
		_, err := client.Resource.Create(ctx, plugin, metav1.CreateOptions{})
		require.NoError(t, err)

		namespace := helper.Org1.Admin.Identity.GetNamespace()
		path := fmt.Sprintf("/apis/plugins.grafana.app/v0alpha1/namespaces/%s/metas/%s", namespace, pluginName)
		response := apis.DoRequest(helper, apis.RequestParams{
			User:   helper.Org1.Admin,
			Method: "GET",
			Path:   path,
		}, &pluginsv0alpha1.Meta{})

		require.NotNil(t, response.Result)
		require.NotNil(t, response.Result.Spec.PluginJson)
		require.Equal(t, "piechart", response.Result.Spec.PluginJson.Id)
		require.NotEmpty(t, response.Result.Spec.PluginJson.Name)
		require.NotEmpty(t, response.Result.Spec.PluginJson.Type)
	})

	t.Run("get plugin meta for non-existent plugin", func(t *testing.T) {
		helper := setupHelper(t)
		namespace := helper.Org1.Admin.Identity.GetNamespace()
		path := fmt.Sprintf("/apis/plugins.grafana.app/v0alpha1/namespaces/%s/metas/non-existent-plugin", namespace)
		response := apis.DoRequest(helper, apis.RequestParams{
			User:   helper.Org1.Admin,
			Method: "GET",
			Path:   path,
		}, &pluginsv0alpha1.Meta{})

		require.NotNil(t, response.Status)
		require.Equal(t, int32(404), response.Status.Code)
	})

	t.Run("get plugin meta for plugin with non-existent metadata", func(t *testing.T) {
		helper := setupHelper(t)
		ctx := t.Context()
		client := helper.GetResourceClient(apis.ResourceClientArgs{
			User: helper.Org1.Admin,
			GVR:  gvrPlugins,
		})

		pluginName := "test-plugin-meta-not-found"
		plugin := helper.LoadYAMLOrJSON(fmt.Sprintf(`{
			"apiVersion": "plugins.grafana.app/v0alpha1",
			"kind": "Plugin",
			"metadata": {"name": "%s"},
			"spec": {"id": "non-existent-plugin-id", "version": "1.0.0"}
		}`, pluginName))
		_, err := client.Resource.Create(ctx, plugin, metav1.CreateOptions{})
		require.NoError(t, err)

		namespace := helper.Org1.Admin.Identity.GetNamespace()
		path := fmt.Sprintf("/apis/plugins.grafana.app/v0alpha1/namespaces/%s/metas/%s", namespace, pluginName)
		response := apis.DoRequest(helper, apis.RequestParams{
			User:   helper.Org1.Admin,
			Method: "GET",
			Path:   path,
		}, &pluginsv0alpha1.Meta{})

		require.NotNil(t, response.Status)
		require.Equal(t, int32(404), response.Status.Code)
	})

	// With pluginInstallAPISync and pluginStoreServiceLoading, the installed
	// plugins are synced to Plugin records, so they are in meta without anyone
	// creating a record.
	t.Run("installed plugins are available without creating records", func(t *testing.T) {
		helper := setupHelperWithInstallSync(t)
		namespace := helper.Namespacer(helper.Org1.Admin.Identity.GetOrgID())
		base := fmt.Sprintf("/apis/plugins.grafana.app/v0alpha1/namespaces/%s/metas", namespace)

		require.EventuallyWithT(t, func(c *assert.CollectT) {
			list := apis.DoRequest(helper, apis.RequestParams{User: helper.Org1.Admin, Path: base}, &pluginsv0alpha1.MetaList{})
			require.NotNil(c, list.Result)
			ids := make(map[string]bool)
			for _, item := range list.Result.Items {
				ids[item.Spec.PluginJson.Id] = true
			}
			assert.True(c, ids["piechart"])
			assert.True(c, ids["table"])
		}, 30*time.Second, 250*time.Millisecond)

		get := apis.DoRequest(helper, apis.RequestParams{User: helper.Org1.Viewer, Path: base + "/piechart"}, &pluginsv0alpha1.Meta{})
		require.Equal(t, http.StatusOK, get.Response.StatusCode, string(get.Body))
		require.Equal(t, "piechart", get.Result.Spec.PluginJson.Id)
	})
}

func TestIntegrationPluginMetaAuthorization(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	helper := setupHelper(t)
	namespace := helper.Namespacer(helper.Org1.Admin.Identity.GetOrgID())
	path := fmt.Sprintf("/apis/plugins.grafana.app/v0alpha1/namespaces/%s/metas", namespace)
	client := helper.GetResourceClient(apis.ResourceClientArgs{User: helper.Org1.Admin, GVR: gvrPlugins})

	t.Run("authenticated callers can read metadata", func(t *testing.T) {
		for _, id := range []string{"piechart", "table"} {
			plugin := helper.LoadYAMLOrJSON(fmt.Sprintf(`{
				"apiVersion": "plugins.grafana.app/v0alpha1", "kind": "Plugin",
				"metadata": {"name": "%s"},
				"spec": {"id": "%s", "version": "1.0.0"}
			}`, id, id))
			_, err := client.Resource.Create(t.Context(), plugin, metav1.CreateOptions{})
			require.NoError(t, err)
		}
		noRole := helper.CreateUser("meta-reader-no-role", apis.Org1, org.RoleNone, nil)
		account := helper.CreateServiceAccount(helper.Org1.Admin, "meta-reader-no-role", helper.Org1.OrgID, org.RoleNone)
		token := helper.CreateServiceAccountToken(helper.Org1.Admin, account.Id, helper.Org1.OrgID, "meta-reader", 0)
		for _, tc := range []struct {
			name           string
			request        apis.RequestParams
			noPluginAccess bool
		}{
			{name: "admin", request: apis.RequestParams{User: helper.Org1.Admin}},
			{name: "editor", request: apis.RequestParams{User: helper.Org1.Editor}},
			{name: "viewer", request: apis.RequestParams{User: helper.Org1.Viewer}},
			{name: "no basic role", request: apis.RequestParams{User: noRole}, noPluginAccess: true},
			{name: "service account token without roles", request: apis.RequestParams{Headers: map[string]string{"Authorization": "Bearer " + token}}, noPluginAccess: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				request := tc.request
				if tc.noPluginAccess {
					request.Path = fmt.Sprintf("/apis/plugins.grafana.app/v0alpha1/namespaces/%s/plugins", namespace)
					denied := apis.DoRequest(helper, request, new(any))
					require.Equal(t, http.StatusForbidden, denied.Response.StatusCode, string(denied.Body))
				}
				request.Path = path
				list := apis.DoRequest(helper, request, &unstructured.UnstructuredList{})
				require.Equal(t, http.StatusOK, list.Response.StatusCode, string(list.Body))
				ids := make(map[string]bool)
				for _, item := range list.Result.Items {
					ids[item.GetName()] = true
					require.NotContains(t, item.Object, "status")
				}
				require.True(t, ids["piechart"])
				require.True(t, ids["table"])
				request.Path = path + "/piechart"
				get := apis.DoRequest(helper, request, &unstructured.Unstructured{})
				require.Equal(t, http.StatusOK, get.Response.StatusCode, string(get.Body))
				require.Equal(t, "piechart", get.Result.GetName())
				id, _, err := unstructured.NestedString(get.Result.Object, "spec", "pluginJson", "id")
				require.NoError(t, err)
				require.Equal(t, "piechart", id)
				require.NotContains(t, get.Result.Object, "status")
			})
		}
	})

	t.Run("metadata is read only", func(t *testing.T) {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			writePath := path + "/piechart"
			if method == http.MethodPost {
				writePath = path
			}
			response := apis.DoRequest(helper, apis.RequestParams{User: helper.Org1.Admin, Method: method, Path: writePath, Body: []byte(`{}`)}, new(any))
			require.Equal(t, http.StatusForbidden, response.Response.StatusCode, string(response.Body))
		}
	})
}
