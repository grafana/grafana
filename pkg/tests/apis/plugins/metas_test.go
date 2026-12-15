package plugins

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationPluginMeta(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	helper := setupHelper(t)
	namespace := helper.Namespacer(helper.Org1.Admin.Identity.GetOrgID())
	path := fmt.Sprintf("/apis/plugins.grafana.app/v0alpha1/namespaces/%s/metas", namespace)
	client := helper.GetResourceClient(apis.ResourceClientArgs{User: helper.Org1.Admin, GVR: gvrPlugins})

	t.Run("installed plugins need no stored records", func(t *testing.T) {
		records, err := client.Resource.List(t.Context(), metav1.ListOptions{})
		require.NoError(t, err)
		require.Empty(t, records.Items)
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

	t.Run("stored records do not determine local metadata", func(t *testing.T) {
		before := apis.DoRequest(helper, apis.RequestParams{User: helper.Org1.Admin, Path: path}, &unstructured.UnstructuredList{})
		require.Equal(t, http.StatusOK, before.Response.StatusCode, string(before.Body))
		plugin := helper.LoadYAMLOrJSON(`{
			"apiVersion": "plugins.grafana.app/v0alpha1", "kind": "Plugin",
			"metadata": {"name": "stored-alias"},
			"spec": {"id": "piechart", "version": "1.0.0"}
		}`)
		_, err := client.Resource.Create(t.Context(), plugin, metav1.CreateOptions{})
		require.NoError(t, err)
		after := apis.DoRequest(helper, apis.RequestParams{User: helper.Org1.Admin, Path: path}, &unstructured.UnstructuredList{})
		require.Equal(t, http.StatusOK, after.Response.StatusCode, string(after.Body))
		require.ElementsMatch(t, before.Result.Items, after.Result.Items)
		for _, name := range []string{"stored-alias", "missing-plugin"} {
			response := apis.DoRequest(helper, apis.RequestParams{User: helper.Org1.Admin, Path: path + "/" + name}, new(any))
			require.Equal(t, http.StatusNotFound, response.Response.StatusCode, string(response.Body))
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
