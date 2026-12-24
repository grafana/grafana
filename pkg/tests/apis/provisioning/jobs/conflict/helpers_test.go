package conflict

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	"github.com/grafana/grafana/pkg/tests/apis/provisioning/common"
	"github.com/grafana/grafana/pkg/tests/testinfra"
)

var env = common.NewSharedEnv(func(opts *testinfra.GrafanaOpts) {
	opts.DisableControllers = true
})

func sharedHelper(t *testing.T) *common.ProvisioningTestHelper {
	t.Helper()
	return env.GetCleanHelper(t)
}

// createRepository creates a healthy local repository. This package runs without
// controllers, so the test marks the repository healthy itself and removes its
// finalizers on cleanup. Jobs can only be created for a healthy repository.
func createRepository(t *testing.T, helper *common.ProvisioningTestHelper, name string) {
	t.Helper()
	helper.CreateRepositoryNoWait(t, common.TestRepo{Name: name, SyncTarget: "folder", SkipSync: true})

	t.Cleanup(func() {
		// Delete first: the admission mutator adds the finalizers back to a live repository.
		ctx := context.WithoutCancel(t.Context())
		_ = helper.Repositories.Resource.Delete(ctx, name, metav1.DeleteOptions{})
		_, _ = helper.Repositories.Resource.Patch(ctx, name, types.MergePatchType,
			[]byte(`{"metadata":{"finalizers":null}}`), metav1.PatchOptions{})
	})

	created, err := helper.Repositories.Resource.Get(t.Context(), name, metav1.GetOptions{})
	require.NoError(t, err)
	require.NoError(t, unstructured.SetNestedField(created.Object, true, "status", "health", "healthy"))
	_, err = helper.Repositories.Resource.UpdateStatus(t.Context(), created, metav1.UpdateOptions{})
	require.NoError(t, err)
}

func TestMain(m *testing.M) {
	env.RunTestMain(m)
}
