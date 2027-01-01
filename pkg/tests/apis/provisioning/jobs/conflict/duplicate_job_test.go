package conflict

import (
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
)

// The job name is set by admission. Two jobs that must not run together get the same name,
// so the API server rejects the second one, whatever name the client sent.
func TestIntegrationProvisioning_DuplicateJobIsRejected(t *testing.T) {
	helper := sharedHelper(t)
	createRepository(t, helper, "test-repo")

	spec := provisioning.JobSpec{
		Action:     provisioning.JobActionPull,
		Repository: "test-repo",
		Pull:       &provisioning.SyncJobOptions{},
	}

	first := helper.CreateJob(t, spec)
	require.Equal(t, "test-repo-sync", first.GetName(), "the client does not choose the name")

	second := helper.BuildJob(t, spec)
	second.SetName("another-name")
	_, err := helper.Jobs.Resource.Create(t.Context(), second, metav1.CreateOptions{})
	require.Error(t, err)
	require.True(t, apierrors.IsAlreadyExists(err), "got: %v", err)
	require.Contains(t, err.Error(), "test-repo-sync", "the error names the job")
}
