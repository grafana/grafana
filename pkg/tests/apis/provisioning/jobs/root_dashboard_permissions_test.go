package jobs

import (
	"encoding/json"
	"net/http"
	"os"
	"path"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/tests/apis/provisioning/common"
)

func rootDashboardFile(t *testing.T, uid, title string, annotations map[string]string) []byte {
	t.Helper()
	metadata := map[string]any{"name": uid}
	if len(annotations) > 0 {
		metadata["annotations"] = annotations
	}
	data, err := json.Marshal(map[string]any{
		"apiVersion": "dashboard.grafana.app/v1",
		"kind":       "Dashboard",
		"metadata":   metadata,
		"spec":       map[string]any{"title": title, "schemaVersion": 41},
	})
	require.NoError(t, err)
	return data
}

func fileAnnotations(t *testing.T, filePath string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filePath) //nolint:gosec
	require.NoError(t, err)
	var obj struct {
		Metadata struct {
			Annotations map[string]any `json:"annotations"`
		} `json:"metadata"`
	}
	require.NoError(t, json.Unmarshal(data, &obj))
	return obj.Metadata.Annotations
}

// TestIntegrationProvisioning_RootDashboardGrantPermissions verifies that a dashboard Git Sync
// creates at the top level gets the default permissions only when its file asks for them, and
// that saving it from Grafana keeps the request in the file.
func TestIntegrationProvisioning_RootDashboardGrantPermissions(t *testing.T) {
	helper := sharedHelper(t)

	const (
		repo        = "root-dashboard-grants"
		optedInUID  = "root-opted-in"
		optedOutUID = "root-opted-out"
	)
	grant := map[string]string{utils.AnnoKeyGrantPermissions: utils.AnnoGrantPermissionsDefault}

	localPath := path.Join(helper.ProvisioningPath, repo)
	require.NoError(t, os.MkdirAll(localPath, 0o750))
	require.NoError(t, os.WriteFile(path.Join(localPath, "opted-in.json"), rootDashboardFile(t, optedInUID, "Opted in", grant), 0o600))
	require.NoError(t, os.WriteFile(path.Join(localPath, "opted-out.json"), rootDashboardFile(t, optedOutUID, "Opted out", nil), 0o600))

	helper.CreateLocalRepo(t, common.TestRepo{
		Name:       repo,
		LocalPath:  localPath,
		SyncTarget: "folderless",
		Workflows:  []string{"write"},
	})
	helper.RequireRepoDashboardCount(t, repo, 2)

	t.Run("a file that asks for the default permissions gets them", func(t *testing.T) {
		common.RequireDefaultRootDashboardPermissions(t, helper, optedInUID)
		common.RequireDashboardAccessible(t, helper, optedInUID, "viewer", "viewer")
		common.RequireDashboardAccessible(t, helper, optedInUID, "editor", "editor")
	})

	t.Run("a file that does not ask gets no default permissions", func(t *testing.T) {
		perms := common.DashboardPermissions(t, helper, optedOutUID)
		common.RequirePermissionLacksRole(t, perms, "Editor", common.FolderPermissionEdit)
		common.RequirePermissionLacksRole(t, perms, "Viewer", common.FolderPermissionView)
	})

	files := helper.NewFilesClient(repo)

	t.Run("saving the dashboard from Grafana keeps the request in the file", func(t *testing.T) {
		// Like the dashboard editor, the body comes from the stored dashboard, which never holds it.
		resp := files.Put(t, "opted-in.json", rootDashboardFile(t, optedInUID, "Opted in, edited", nil))
		require.Equal(t, http.StatusOK, resp.StatusCode, resp.BodyString())
		require.Equal(t, utils.AnnoGrantPermissionsDefault, fileAnnotations(t, path.Join(localPath, "opted-in.json"))[utils.AnnoKeyGrantPermissions])
	})

	t.Run("moving the dashboard with new content keeps the request in the file", func(t *testing.T) {
		resp := helper.PostFilesRequest(t, repo, common.FilesPostOptions{
			TargetPath:   "moved.json",
			OriginalPath: "opted-in.json",
			Body:         string(rootDashboardFile(t, optedInUID, "Opted in, moved", nil)),
			Message:      "move with new content",
		})
		require.NoError(t, resp.Body.Close())
		require.Equal(t, http.StatusOK, resp.StatusCode)
		require.Equal(t, utils.AnnoGrantPermissionsDefault, fileAnnotations(t, path.Join(localPath, "moved.json"))[utils.AnnoKeyGrantPermissions])
	})
}
