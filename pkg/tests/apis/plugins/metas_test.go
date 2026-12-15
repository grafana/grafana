package plugins

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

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
		for _, user := range []apis.User{helper.Org1.Admin, helper.Org1.Viewer} {
			list := apis.DoRequest(helper, apis.RequestParams{User: user, Path: path}, &unstructured.UnstructuredList{})
			require.Equal(t, http.StatusOK, list.Response.StatusCode, string(list.Body))
			ids := make(map[string]bool)
			for _, item := range list.Result.Items {
				ids[item.GetName()] = true
				require.NotContains(t, item.Object, "status")
			}
			require.True(t, ids["piechart"])
			require.True(t, ids["table"])
			get := apis.DoRequest(helper, apis.RequestParams{User: user, Path: path + "/piechart"}, &unstructured.Unstructured{})
			require.Equal(t, http.StatusOK, get.Response.StatusCode, string(get.Body))
			require.Equal(t, "piechart", get.Result.GetName())
			id, _, err := unstructured.NestedString(get.Result.Object, "spec", "pluginJson", "id")
			require.NoError(t, err)
			require.Equal(t, "piechart", id)
			require.NotContains(t, get.Result.Object, "status")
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
			require.Equal(t, http.StatusMethodNotAllowed, response.Response.StatusCode, string(response.Body))
		}
	})
}
