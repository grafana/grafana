package orphanedfolder

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	foldersv1 "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/tests/apis/provisioning/common"
	"github.com/grafana/grafana/pkg/tests/testinfra"
)

var env = common.NewSharedEnv(func(opts *testinfra.GrafanaOpts) {
	opts.EnableFeatureToggles = append(opts.EnableFeatureToggles, featuremgmt.FlagFolderAsyncCascadeDeleteThroughController)
})

func TestMain(m *testing.M) {
	env.RunTestMain(m)
}

// With the async cascade on, a folder carries the cascade finalizer. Once its repository is gone,
// storage only lets the write that marks it terminating through. The requester is recorded in that
// same write, so the folder is attributed and still deletable.
func TestIntegrationProvisioning_AsyncCascadeDeletesOrphanedManagedFolders(t *testing.T) {
	helper := env.GetCleanHelper(t)

	const repo = "orphaned-async"
	helper.CreateLocalRepo(t, common.TestRepo{
		Name:       repo,
		SyncTarget: "folder",
		Copies:     map[string]string{"../testdata/text-options.json": "nested/dashboard.json"},
	})

	var nestedFolder string
	for _, f := range helper.RequireRepoFolderCount(t, repo, 2) {
		require.Contains(t, f.GetFinalizers(), foldersv1.CascadeDeleteFinalizer, "folder %s should carry the cascade finalizer", f.GetName())
		if f.GetName() != repo {
			nestedFolder = f.GetName()
		}
	}
	require.NotEmpty(t, nestedFolder)

	// Keep only the cleanup finalizer, so the repository goes away and its folders stay.
	patch := fmt.Appendf(nil, `[{"op":"replace","path":"/metadata/finalizers","value":[%q]}]`, repository.CleanFinalizer)
	_, err := helper.Repositories.Resource.Patch(t.Context(), repo, types.JSONPatchType, patch, metav1.PatchOptions{})
	require.NoError(t, err)
	require.NoError(t, helper.Repositories.Resource.Delete(t.Context(), repo, metav1.DeleteOptions{}))
	helper.WaitForRepositoryDeleted(t, repo)

	// The folders may still be terminating at the end, so drop the finalizer for the shared cleanup to remove them.
	t.Cleanup(func() {
		for _, name := range []string{nestedFolder, repo} {
			_, err := helper.Folders.Resource.Patch(context.WithoutCancel(t.Context()), name, types.MergePatchType, []byte(`{"metadata":{"finalizers":null}}`), metav1.PatchOptions{})
			if !apierrors.IsNotFound(err) {
				require.NoError(t, err)
			}
		}
	})

	forceDelete := metav1.DeleteOptions{GracePeriodSeconds: new(int64)}
	// The nested folder goes first: deleting the root wakes the in-process controller, which marks the
	// nested folder terminating and would conflict with a delete of it that is in flight.
	for _, tc := range []struct{ name, folder string }{
		{"an orphaned nested folder", nestedFolder},
		{"an orphaned root folder", repo},
	} {
		name, folder := tc.name, tc.folder
		t.Run(name+" can be deleted", func(t *testing.T) {
			require.NoError(t, helper.Folders.Resource.Delete(t.Context(), folder, forceDelete))

			// The controller may already have removed the folder; otherwise it is terminating.
			got, err := helper.Folders.Resource.Get(t.Context(), folder, metav1.GetOptions{})
			if !apierrors.IsNotFound(err) {
				require.NoError(t, err)
				require.NotNil(t, got.GetDeletionTimestamp(), "the folder should be terminating")
				_, found, err := unstructured.NestedMap(got.Object, "status", "cascadeDelete", "requester")
				require.NoError(t, err)
				require.True(t, found, "the requester is recorded with the delete")
			}
		})
	}
}
