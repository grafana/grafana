package git

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/tests/apis/provisioning/common"
)

// TestIntegrationProvisioning_MigrateToBranch_KeepsFolderPermissions checks the
// goal of the takeoverBy mark: a folder that is exported to a branch keeps its
// UID and its permissions, and the repository manages it after the branch is merged.
func TestIntegrationProvisioning_MigrateToBranch_KeepsFolderPermissions(t *testing.T) {
	helper := sharedGitHelper(t)
	ctx := t.Context()

	folderUID := helper.CreateUnmanagedFolder(t, "Branch Permissions Folder", "")
	dashUID := helper.CreateUnmanagedDashboard(t, "Branch Permissions Dashboard", folderUID)

	// Permissions that differ from the defaults for a new root folder.
	common.SetFolderPermissions(t, helper.ProvisioningTestHelper, folderUID,
		common.RolePermission{Role: "Editor", Permission: common.FolderPermissionAdmin},
		common.RolePermission{Role: "Viewer", Permission: common.FolderPermissionEdit},
	)
	folderPermsBefore := common.FolderPermissions(t, helper.ProvisioningTestHelper, folderUID)
	common.RequirePermissionContainsRole(t, folderPermsBefore, "Editor", common.FolderPermissionAdmin)
	common.RequirePermissionContainsRole(t, folderPermsBefore, "Viewer", common.FolderPermissionEdit)

	setDashboardPermissions(t, helper, dashUID,
		common.RolePermission{Role: "Editor", Permission: common.FolderPermissionAdmin},
		common.RolePermission{Role: "Viewer", Permission: common.FolderPermissionEdit},
	)
	dashPermsBefore := dashboardPermissions(t, helper, dashUID)
	common.RequirePermissionContainsRole(t, dashPermsBefore, "Viewer", common.FolderPermissionEdit)

	const repo = "migrate-branch-permissions-repo"
	const branch = "feature-permissions"
	_, local := helper.CreateFolderlessTargetGitRepo(t, repo, nil, "write", "branch")
	helper.SyncAndWait(t, repo)

	helper.TriggerJobAndWaitForSuccess(t, repo, provisioning.JobSpec{
		Action: provisioning.JobActionMigrate,
		Migrate: &provisioning.MigrateJobOptions{
			Message: "Migrate a dashboard to a branch",
			Branch:  branch,
			Resources: []provisioning.ResourceRef{
				{Name: dashUID, Kind: "Dashboard", Group: "dashboard.grafana.app"},
			},
		},
	})

	// Before the merge: the dashboard is gone, the folder stays unmanaged and is marked.
	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		_, err := helper.DashboardsV1.Resource.Get(ctx, dashUID, metav1.GetOptions{})
		assert.True(collect, apierrors.IsNotFound(err), "dashboard should be deleted, got err: %v", err)
	}, common.WaitTimeoutDefault, common.WaitIntervalDefault)

	folder, err := helper.Folders.Resource.Get(ctx, folderUID, metav1.GetOptions{})
	require.NoError(t, err, "the folder must not be deleted by a branch migration")
	require.Empty(t, folder.GetAnnotations()[utils.AnnoKeyManagerIdentity], "the folder must stay unmanaged before the merge")
	require.True(t, strings.HasPrefix(folder.GetAnnotations()[utils.AnnoKeyTakeoverBy], "repo:"+repo+"@"),
		"the folder must be marked for takeover, got %q", folder.GetAnnotations()[utils.AnnoKeyTakeoverBy])
	common.RequireRolePermissionSetEqual(t, folderPermsBefore, common.FolderPermissions(t, helper.ProvisioningTestHelper, folderUID))

	// Merge the branch, like a merged pull request, then sync the configured branch.
	_, err = local.Git("fetch", "origin", branch)
	require.NoError(t, err)
	_, err = local.Git("merge", "--no-edit", "origin/"+branch)
	require.NoError(t, err)
	_, err = local.Git("push", "origin", "main")
	require.NoError(t, err)
	helper.SyncAndWait(t, repo)

	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		f, err := helper.Folders.Resource.Get(ctx, folderUID, metav1.GetOptions{})
		if !assert.NoError(collect, err, "the folder must still exist with the same UID") {
			return
		}
		assert.Equal(collect, repo, f.GetAnnotations()[utils.AnnoKeyManagerIdentity], "the repository must manage the folder after the merge")
		assert.Empty(collect, f.GetAnnotations()[utils.AnnoKeyTakeoverBy], "the claim must clear the mark")
	}, common.WaitTimeoutDefault, common.WaitIntervalDefault)

	common.RequireRolePermissionSetEqual(t, folderPermsBefore, common.FolderPermissions(t, helper.ProvisioningTestHelper, folderUID))

	// The dashboard is deleted and created again from the repository file.
	// Report what happens to its own permissions.
	dash, err := helper.DashboardsV1.Resource.Get(ctx, dashUID, metav1.GetOptions{})
	require.NoError(t, err, "the dashboard must come back with the same UID")
	require.Equal(t, repo, dash.GetAnnotations()[utils.AnnoKeyManagerIdentity])
	t.Logf("dashboard permissions before: %v", dashPermsBefore)
	t.Logf("dashboard permissions after:  %v", dashboardPermissions(t, helper, dashUID))
}

func setDashboardPermissions(t *testing.T, helper *common.GitTestHelper, dashUID string, items ...common.RolePermission) {
	t.Helper()
	entries := make([]map[string]interface{}, 0, len(items))
	for _, item := range items {
		entries = append(entries, map[string]interface{}{"role": item.Role, "permission": item.Permission})
	}
	_, code, err := common.PostHelper(t, *helper.K8sTestHelper,
		fmt.Sprintf("/api/dashboards/uid/%s/permissions", dashUID),
		map[string]interface{}{"items": entries},
		helper.Org1.Admin)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, code)
}

func dashboardPermissions(t *testing.T, helper *common.GitTestHelper, dashUID string) []interface{} {
	t.Helper()
	addr := helper.GetEnv().Server.HTTPServer.Listener.Addr().String()
	resp, err := http.Get(fmt.Sprintf("http://admin:admin@%s/api/dashboards/uid/%s/permissions", addr, dashUID)) //nolint:gosec
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var perms []interface{}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&perms))
	return perms
}
