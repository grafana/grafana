package git

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

// TestIntegrationProvisioning_MigrateToBranch_SkipResourceDeletionKeepsV2Content checks that
// marking a retained dashboard for takeover does not change its content. The dashboard
// is stored as v2beta1, so a write through the preferred version would convert it.
func TestIntegrationProvisioning_MigrateToBranch_SkipResourceDeletionKeepsV2Content(t *testing.T) {
	helper := sharedGitHelper(t)
	ctx := t.Context()

	dash := helper.LoadYAMLOrJSONFile("../exportunifiedtorepository/dashboard-test-v2beta1.yaml")
	created, err := helper.DashboardsV2beta1.Resource.Create(ctx, dash, metav1.CreateOptions{})
	require.NoError(t, err)
	name := created.GetName()

	before, err := helper.DashboardsV2beta1.Resource.Get(ctx, name, metav1.GetOptions{})
	require.NoError(t, err)

	const repo = "migrate-branch-v2-repo"
	helper.CreateFolderlessTargetGitRepo(t, repo, nil, "write", "branch")
	helper.SyncAndWait(t, repo)

	helper.TriggerJobAndWaitForSuccess(t, repo, provisioning.JobSpec{
		Action: provisioning.JobActionMigrate,
		Migrate: &provisioning.MigrateJobOptions{
			Message:              "Migrate a v2 dashboard to a branch",
			Branch:               "feature-v2",
			SkipResourceDeletion: true,
			Resources: []provisioning.ResourceRef{
				{Name: name, Kind: "Dashboard", Group: "dashboard.grafana.app"},
			},
		},
	})

	after, err := helper.DashboardsV2beta1.Resource.Get(ctx, name, metav1.GetOptions{})
	require.NoError(t, err, "the dashboard must stay on the instance")
	require.True(t, strings.HasPrefix(after.GetAnnotations()[utils.AnnoKeyTakeoverBy], "repo:"+repo+"@"),
		"the dashboard must be marked, got %q", after.GetAnnotations()[utils.AnnoKeyTakeoverBy])
	require.Equal(t, before.Object["spec"], after.Object["spec"], "marking must not change the dashboard content")

	beforeStored, _, _ := unstructured.NestedString(before.Object, "status", "conversion", "storedVersion")
	afterStored, _, _ := unstructured.NestedString(after.Object, "status", "conversion", "storedVersion")
	t.Logf("stored version before=%q after=%q", beforeStored, afterStored)
	require.Equal(t, beforeStored, afterStored, "marking must not change the version that the dashboard is stored at")
}
