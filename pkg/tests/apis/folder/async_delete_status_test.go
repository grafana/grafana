package folder

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"

	folders "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/tests/apiserver"
	"github.com/grafana/grafana/pkg/util/testutil"
)

// An async delete leaves the folder terminating, so it must answer 202; the status is set by the
// upstream HTTP handler.
func TestIntegrationFolderAsyncDeleteReturnsAccepted(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	helper := newFolderEnvironment(t, apiserver.Options{
		FeatureFlags: []string{featuremgmt.FlagFolderAsyncCascadeDeleteThroughController},
	})
	cfg := helper.ClientConfig(helper.Org1.Admin)
	disco, err := discovery.NewDiscoveryClientForConfig(cfg)
	require.NoError(t, err)
	_, err = disco.ServerResourcesForGroupVersion("folder.grafana.app/v1alpha1")
	require.NoError(t, err, "the async flag must register the pending-deletion API at startup")

	dyn, err := dynamic.NewForConfig(cfg)
	require.NoError(t, err)
	ns := helper.Org1.Admin.Identity.Namespace
	client := dyn.Resource(folders.FolderResourceInfo.GroupVersionResource()).Namespace(ns)

	del := func(name string) apiserver.Response[unstructured.Unstructured] {
		return apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
			Method: http.MethodDelete,
			Path:   fmt.Sprintf("/apis/folder.grafana.app/v1/namespaces/%s/folders/%s", ns, name),
			User:   helper.Org1.Admin,
		}, &unstructured.Unstructured{})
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
	rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
		Method: http.MethodDelete,
		Path:   fmt.Sprintf("/apis/folder.grafana.app/v1/namespaces/%s/folders/async-202?dryRun=All", ns),
		User:   helper.Org1.Admin,
	}, &unstructured.Unstructured{})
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
