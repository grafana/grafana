package folder

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"

	folders "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/util/testutil"
)

// An async delete leaves the folder terminating, so it must answer 202; the status is set by the
// upstream handler, hence real HTTP.
func TestIntegrationFolderAsyncDeleteReturnsAccepted(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := apis.NewK8sTestHelperWithOpts(t, apis.K8sTestHelperOpts{
		GrafanaOpts: testinfra.GrafanaOpts{
			AppModeProduction:    true,
			DisableAnonymous:     true,
			APIServerStorageType: "unified",
			EnableFeatureToggles: []string{featuremgmt.FlagFolderAsyncCascadeDeleteThroughController},
			// No controller, so the folder stays terminating.
			DisableControllers: true,
		},
		CustomHTTPClient: apis.NewIsolatedHTTPClient(t),
	})
	dyn, err := dynamic.NewForConfig(helper.NewAdminRestConfig())
	require.NoError(t, err)
	ns := helper.Namespacer(helper.Org1.Admin.Identity.GetOrgID())
	client := dyn.Resource(folders.FolderResourceInfo.GroupVersionResource()).Namespace(ns)

	del := func(name string) apis.K8sResponse[metav1.Status] {
		return apis.DoRequest(helper, apis.RequestParams{
			Method: http.MethodDelete,
			Path:   fmt.Sprintf("/apis/folder.grafana.app/v1/namespaces/%s/folders/%s", ns, name),
			User:   helper.Org1.Admin,
		}, &metav1.Status{})
	}

	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": folders.FolderResourceInfo.GroupVersion().String(),
		"kind":       "Folder",
		"metadata":   map[string]any{"name": "async-202"},
		"spec":       map[string]any{"title": "async-202"},
	}}
	_, err = client.Create(t.Context(), obj, metav1.CreateOptions{})
	require.NoError(t, err)

	// A dry run deletes nothing, so it is a plain 200 and leaves the folder alone.
	rsp := apis.DoRequest(helper, apis.RequestParams{
		Method: http.MethodDelete,
		Path:   fmt.Sprintf("/apis/folder.grafana.app/v1/namespaces/%s/folders/async-202?dryRun=All", ns),
		User:   helper.Org1.Admin,
	}, &metav1.Status{})
	require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))
	got, err := client.Get(t.Context(), "async-202", metav1.GetOptions{})
	require.NoError(t, err)
	require.Nil(t, got.GetDeletionTimestamp())

	rsp = del("async-202")
	require.Equal(t, http.StatusAccepted, rsp.Response.StatusCode, string(rsp.Body))

	got, err = client.Get(t.Context(), "async-202", metav1.GetOptions{})
	require.NoError(t, err)
	require.NotNil(t, got.GetDeletionTimestamp(), "the folder is still there, terminating")

	// Repeating the delete is accepted too.
	rsp = del("async-202")
	require.Equal(t, http.StatusAccepted, rsp.Response.StatusCode, string(rsp.Body))
}
