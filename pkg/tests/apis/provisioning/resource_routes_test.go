package provisioning

import (
	"encoding/base64"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/kube-openapi/pkg/spec3"

	provisioningapi "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	searchv0 "github.com/grafana/grafana/pkg/apis/search/v0alpha1"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/apis/provisioning/common"
)

func TestIntegrationProvisioning_PerKindRoutes(t *testing.T) {
	helper := sharedHelper(t)
	connectionName := "per-kind-routes"
	privateKey := base64.StdEncoding.EncodeToString([]byte(common.TestGithubPrivateKeyPEM))
	_, err := helper.CreateGithubConnection(t, &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": provisioningapi.APIVERSION,
		"kind":       "Connection",
		"metadata": map[string]any{
			"name":      connectionName,
			"namespace": "default",
		},
		"spec": map[string]any{
			"title": "Per-kind route test",
			"type":  provisioningapi.GitHubRepositoryType,
			"github": map[string]any{
				"appID":          "123456",
				"installationID": "454545",
			},
		},
		"secure": map[string]any{
			"privateKey": map[string]any{"create": privateKey},
		},
	}})
	require.NoError(t, err)

	root := "/apis/" + provisioningapi.GROUP + "/" + provisioningapi.VERSION
	basePath := root + "/namespaces/default/connections/"
	// The cluster-wide endpoint requires a service identity, so check its registration via discovery.
	spec := apis.DoRequest(helper.K8sTestHelper, apis.RequestParams{
		Method: http.MethodGet,
		Path:   "/openapi/v3" + root,
		User:   helper.Org1.Admin,
	}, &spec3.OpenAPI{})
	require.Equal(t, http.StatusOK, spec.Response.StatusCode, string(spec.Body))
	require.NotNil(t, spec.Result)
	require.NotNil(t, spec.Result.Paths)
	paths := spec.Result.Paths.Paths
	require.Contains(t, paths, root+"/connections/list-keys")
	require.NotNil(t, paths[root+"/connections/list-keys"].Post)
	assert.NotContains(t, paths, root+"/namespaces/{namespace}/connections/list-keys")

	search := apis.DoRequest(helper.K8sTestHelper, apis.RequestParams{
		Method: http.MethodPost,
		Path:   basePath + "search",
		User:   helper.Org1.Admin,
		Body: []byte(`{
			"apiVersion":"search.grafana.app/v0alpha1",
			"kind":"SearchQuery"
		}`),
	}, &searchv0.SearchResults{})
	require.Equal(t, http.StatusOK, search.Response.StatusCode, string(search.Body))
	require.NotNil(t, search.Result)
	searchNames := make([]string, 0, len(search.Result.Items))
	for _, item := range search.Result.Items {
		searchNames = append(searchNames, item.Resource.Name)
	}
	assert.Contains(t, searchNames, connectionName)
}
