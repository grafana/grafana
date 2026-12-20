package nats

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/tests/apis/provisioning/common"
)

// TestIntegrationProvisioningNATS_JobProcessedOverNATS proves the job-queue
// driver is woken by a live NATS notification. The repository has sync
// disabled, so the controller queues no job of its own and the pull job below
// is the only job-create notification. The driver can only pick it up that
// quickly if that notification woke it: the informer re-list, the driver's
// only other feed, is 10 minutes out (WithNATS). Reaching a terminal state (or
// being archived away) within liveDeliveryWait therefore proves live delivery.
func TestIntegrationProvisioningNATS_JobProcessedOverNATS(t *testing.T) {
	helper := sharedHelper(t)

	helper.CreateLocalRepo(t, common.TestRepo{Name: "nats-job-repo", SkipSync: true})
	job := helper.CreateJob(t, provisioning.JobSpec{
		Action:     provisioning.JobActionPull,
		Repository: "nats-job-repo",
		Pull:       &provisioning.SyncJobOptions{},
	})

	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		got, err := helper.Jobs.Resource.Get(t.Context(), job.GetName(), metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			// Archived to a historic job — it was picked up and processed.
			return
		}
		if !assert.NoError(collect, err) {
			return
		}
		state := common.MustNestedString(got.Object, "status", "state")
		assert.Contains(collect, []string{
			string(provisioning.JobStateSuccess),
			string(provisioning.JobStateError),
		}, state, "job should be picked up and reach a terminal state")
	}, liveDeliveryWait, liveDeliveryTick, "job should be processed over NATS within %s", liveDeliveryWait)
}
