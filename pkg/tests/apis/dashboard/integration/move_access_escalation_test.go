package integration

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationDashboardMoveAccessEscalation(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	t.Run("rbac", func(t *testing.T) {
		helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
			DisableAnonymous:        true,
			DisableAuthZClientCache: true,
		})
		t.Cleanup(helper.Shutdown)
		runDashboardMoveAccessEscalationTests(t, helper)
		runGeneralFolderAdminMoveTest(t, helper)
	})

	t.Run("zanzana", func(t *testing.T) {
		helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
			AppModeProduction:                   true,
			DisableAnonymous:                    true,
			DisableAuthZClientCache:             true,
			DisableZanzanaCache:                 true,
			DisableZanzanaServerCheckQueryCache: true,
			ZanzanaReconciliationInterval:       1 * time.Second,
			ZanzanaReconcilerMode:               setting.ZanzanaReconcilerModeMT,
			APIServerStorageType:                "unified",
			RBACSingleOrganization:              true,
			DBMaxConns:                          10,
			EnableFeatureToggles:                apis.ZanzanaMTReconcilerFeatureToggles,
		})
		t.Cleanup(helper.Shutdown)
		runDashboardMoveAccessEscalationTests(t, helper)
	})
}

func runDashboardMoveAccessEscalationTests(t *testing.T, helper *apis.K8sTestHelper) {
	admin := helper.Org1.Admin
	editor := helper.Org1.Editor
	adminClient := getResourceClient(t, helper, admin, getDashboardGVR())
	editorClient := getResourceClient(t, helper, editor, getDashboardGVR())

	team, err := createFolder(t, helper, admin, "team")
	require.NoError(t, err)
	team2, err := createFolder(t, helper, admin, "team2")
	require.NoError(t, err)
	own, err := createFolder(t, helper, editor, "own")
	require.NoError(t, err)

	newDashboard := func(t *testing.T, uid, folderUID string) {
		t.Helper()
		var folderPtr *string
		if folderUID != "" {
			folderPtr = &folderUID
		}
		_, err := createDashboard(t, adminClient, uid, folderPtr, &uid, helper)
		require.NoError(t, err)
	}

	legacyMove := func(t *testing.T, user apis.User, uid, folderUID string) (int, string) {
		t.Helper()
		body, err := json.Marshal(map[string]any{
			"dashboard": map[string]any{"uid": uid, "title": uid, "schemaVersion": 42},
			"folderUid": folderUID,
			"overwrite": true,
		})
		require.NoError(t, err)
		rsp := apis.DoRequest(helper, apis.RequestParams{
			User:        user,
			Method:      http.MethodPost,
			Path:        "/api/dashboards/db",
			Body:        body,
			ContentType: "application/json",
		}, &map[string]any{})
		return rsp.Response.StatusCode, string(rsp.Body)
	}

	k8sMove := func(t *testing.T, uid, folderUID string) error {
		t.Helper()
		obj, err := editorClient.Resource.Get(t.Context(), uid, v1.GetOptions{})
		require.NoError(t, err)
		meta, err := utils.MetaAccessor(obj)
		require.NoError(t, err)
		meta.SetFolder(folderUID)
		_, err = editorClient.Resource.Update(t.Context(), obj, v1.UpdateOptions{})
		return err
	}

	folderOf := func(t *testing.T, uid string) string {
		t.Helper()
		obj, err := adminClient.Resource.Get(t.Context(), uid, v1.GetOptions{})
		require.NoError(t, err)
		meta, err := utils.MetaAccessor(obj)
		require.NoError(t, err)
		return meta.GetFolder()
	}

	t.Run("editor cannot move a dashboard into a folder they admin with the legacy API", func(t *testing.T) {
		newDashboard(t, "legacy-target", team.UID)
		code, body := legacyMove(t, editor, "legacy-target", own.UID)
		require.Equal(t, http.StatusForbidden, code, body)
		require.Equal(t, team.UID, folderOf(t, "legacy-target"))
	})

	t.Run("editor cannot move a dashboard into a folder they admin with the k8s API", func(t *testing.T) {
		newDashboard(t, "k8s-target", team.UID)
		err := k8sMove(t, "k8s-target", own.UID)
		require.Error(t, err)
		require.True(t, apierrors.IsForbidden(err), err.Error())
		require.Equal(t, team.UID, folderOf(t, "k8s-target"))
	})

	t.Run("editor cannot move a root dashboard into a folder they admin", func(t *testing.T) {
		newDashboard(t, "root-target", "")
		code, body := legacyMove(t, editor, "root-target", own.UID)
		require.Equal(t, http.StatusForbidden, code, body)
	})

	t.Run("editor can still move a dashboard between folders they edit", func(t *testing.T) {
		newDashboard(t, "same-tier", team.UID)
		code, body := legacyMove(t, editor, "same-tier", team2.UID)
		require.Equal(t, http.StatusOK, code, body)
		require.NoError(t, k8sMove(t, "same-tier", team.UID))
	})

	t.Run("editor can move a dashboard out of a folder they admin", func(t *testing.T) {
		newDashboard(t, "from-own", own.UID)
		code, body := legacyMove(t, editor, "from-own", team.UID)
		require.Equal(t, http.StatusOK, code, body)
	})

	t.Run("admin can move a dashboard into any folder", func(t *testing.T) {
		newDashboard(t, "admin-move", team.UID)
		code, body := legacyMove(t, admin, "admin-move", own.UID)
		require.Equal(t, http.StatusOK, code, body)
	})
}

// Under Zanzana another check refuses this move first, so only the RBAC leg reaches the move check.
func runGeneralFolderAdminMoveTest(t *testing.T, helper *apis.K8sTestHelper) {
	t.Run("admin of the General folder cannot move a dashboard into it", func(t *testing.T) {
		admin := helper.Org1.Admin
		adminClient := getResourceClient(t, helper, admin, getDashboardGVR())
		team, err := createFolder(t, helper, admin, "general-admin-team")
		require.NoError(t, err)

		generalAdmin := helper.CreateUser("general-admin", apis.Org1, org.RoleViewer, []resourcepermissions.SetResourcePermissionCommand{
			{
				Actions:           []string{"dashboards:read", "dashboards:write", "dashboards:delete", "dashboards:create", "dashboards.permissions:read", "dashboards.permissions:write"},
				Resource:          "folders",
				ResourceAttribute: "uid",
				ResourceID:        "general",
			},
			{
				Actions:           []string{"dashboards:read", "dashboards:write", "dashboards:delete", "folders:read"},
				Resource:          "folders",
				ResourceAttribute: "uid",
				ResourceID:        team.UID,
			},
		})
		generalAdminClient := getResourceClient(t, helper, generalAdmin, getDashboardGVR())

		folderUID, title := team.UID, "into-root"
		_, err = createDashboard(t, adminClient, "into-root", &folderUID, &title, helper)
		require.NoError(t, err)

		obj, err := adminClient.Resource.Get(t.Context(), "into-root", v1.GetOptions{})
		require.NoError(t, err)
		meta, err := utils.MetaAccessor(obj)
		require.NoError(t, err)
		meta.SetFolder("")
		_, err = generalAdminClient.Resource.Update(t.Context(), obj, v1.UpdateOptions{})
		require.Error(t, err)
		require.True(t, apierrors.IsForbidden(err), err.Error())
		require.ErrorContains(t, err, "higher permissions")

		stored, err := adminClient.Resource.Get(t.Context(), "into-root", v1.GetOptions{})
		require.NoError(t, err)
		storedMeta, err := utils.MetaAccessor(stored)
		require.NoError(t, err)
		require.Equal(t, team.UID, storedMeta.GetFolder())
	})
}
