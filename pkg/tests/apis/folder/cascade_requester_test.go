package folder

import (
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/tests/apiserver"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationFolderCascadeRecordsRequesterInStatus(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	helper := newFolderEnvironment(t, apiserver.Options{
		FeatureFlags: []string{featuremgmt.FlagFolderAsyncCascadeDeleteThroughController},
	})
	client := helper.GetResourceClient(t, apiserver.ResourceClientArgs{User: helper.Org1.Admin, GVR: gvr})
	ctx := t.Context()

	_, err := client.Create(ctx, newFolderObject(gvr.GroupVersion().String(), "req-root"), metav1.CreateOptions{})
	require.NoError(t, err)

	// No controller runs, so the folder stays terminating and its status can be read.
	zero := int64(0)
	require.NoError(t, client.Delete(ctx, "req-root", metav1.DeleteOptions{GracePeriodSeconds: &zero}))

	got, err := client.Get(ctx, "req-root", metav1.GetOptions{})
	require.NoError(t, err)
	require.NotNil(t, got.GetDeletionTimestamp())
	requester, found, err := unstructured.NestedMap(got.Object, "status", "cascadeDelete", "requester")
	require.NoError(t, err)
	require.True(t, found, "status.cascadeDelete.requester is recorded")
	require.Equal(t, "user", requester["type"])
	require.Equal(t, helper.Org1.Admin.Identity.GetIdentifier(), requester["identifier"])
	require.Equal(t, helper.Org1.Admin.Identity.GetSubject(), requester["sub"])
}

func TestIntegrationFolderCascadeRejectedDeleteRecordsNoRequester(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	helper := newFolderEnvironment(t, apiserver.Options{
		FeatureFlags: []string{featuremgmt.FlagFolderAsyncCascadeDeleteThroughController},
	})
	client := helper.GetResourceClient(t, apiserver.ResourceClientArgs{User: helper.Org1.Admin, GVR: gvr})
	ctx := t.Context()

	_, err := client.Create(ctx, newFolderObject(gvr.GroupVersion().String(), "rej-root"), metav1.CreateOptions{})
	require.NoError(t, err)
	child := newFolderObject(gvr.GroupVersion().String(), "rej-child")
	child.SetAnnotations(map[string]string{"grafana.app/folder": "rej-root"})
	_, err = client.Create(ctx, child, metav1.CreateOptions{})
	require.NoError(t, err)

	// Not forced, so the folder must be empty, and it is not.
	require.Error(t, client.Delete(ctx, "rej-root", metav1.DeleteOptions{}))

	got, err := client.Get(ctx, "rej-root", metav1.GetOptions{})
	require.NoError(t, err)
	require.Nil(t, got.GetDeletionTimestamp())
	_, found, err := unstructured.NestedMap(got.Object, "status", "cascadeDelete")
	require.NoError(t, err)
	require.False(t, found, "a delete that did not start leaves no status.cascadeDelete behind")
}
