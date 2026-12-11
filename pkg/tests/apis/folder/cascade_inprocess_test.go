package folder

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	folders "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/dashboards"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/util/testutil"
)

// TestIntegrationFolderCascadeControllerInProcess checks that a server with async cascade delete on
// cascades a folder delete itself, with no controller started by the test.
func TestIntegrationFolderCascadeControllerInProcess(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	newEnvWithHelper := func(t *testing.T, opts testinfra.GrafanaOpts) (*cascadeEnv, *apis.K8sTestHelper) {
		t.Helper()
		opts.AppModeProduction = true
		opts.DisableAnonymous = true
		opts.APIServerStorageType = "unified"
		helper := apis.NewK8sTestHelper(t, opts)
		return newCascadeEnv(t, helper), helper
	}
	newEnv := func(t *testing.T, opts testinfra.GrafanaOpts) *cascadeEnv {
		t.Helper()
		e, _ := newEnvWithHelper(t, opts)
		return e
	}
	// seed creates a small tree and waits for the search index, which the controller reads.
	seed := func(e *cascadeEnv, prefix string) {
		e.createFolder(prefix+"-a", "")
		e.createFolder(prefix+"-b", prefix+"-a")
		e.createFolder(prefix+"-keep", "")
		e.createDashboards(prefix+"-a", prefix+"-a1", prefix+"-a2")
		e.createDashboards(prefix+"-b", prefix+"-b1")
		e.createDashboards(prefix+"-keep", prefix+"-keep1")
		e.waitIndexed(prefix+"-a", 3)
		e.waitIndexed(prefix+"-b", 1)
	}

	t.Run("a forced delete cascades without a standalone controller", func(t *testing.T) {
		e := newEnv(t, testinfra.GrafanaOpts{
			EnableFeatureToggles: []string{featuremgmt.FlagFolderAsyncCascadeDeleteThroughController},
		})
		seed(e, "inproc")

		zero := int64(0)
		require.NoError(t, e.folders.Delete(e.ctx, "inproc-a", metav1.DeleteOptions{GracePeriodSeconds: &zero}))

		poll(t, func() bool { return e.getFolder("inproc-a") == nil })
		require.Nil(t, e.getFolder("inproc-b"), "the child folder should be gone")
		for _, d := range []string{"inproc-a1", "inproc-a2", "inproc-b1"} {
			require.False(t, e.dashboardExists(d), "dashboard %s should be gone", d)
		}
		require.NotNil(t, e.getFolder("inproc-keep"), "an unrelated folder must be left alone")
		require.True(t, e.dashboardExists("inproc-keep1"))
	})

	t.Run("alert rules and library panels are deleted with the folder", func(t *testing.T) {
		e, helper := newEnvWithHelper(t, testinfra.GrafanaOpts{
			EnableFeatureToggles: []string{featuremgmt.FlagFolderAsyncCascadeDeleteThroughController},
			UnifiedStorageConfig: map[string]setting.UnifiedStorageConfig{"librarypanels.dashboard.grafana.app": {DualWriterMode: grafanarest.Mode5}},
		})
		orgID := helper.Org1.Admin.Identity.GetOrgID()
		rf := newRuleFixture(e.ctx, helper.GetEnv().SQLStore, orgID)
		dyn, err := dynamic.NewForConfig(helper.NewAdminRestConfig())
		require.NoError(t, err)
		panels := dyn.Resource(dashv0.LibraryPanelResourceInfo.GroupVersionResource()).Namespace(e.ns)
		createPanel := func(folderUID, name string) {
			t.Helper()
			_, err := panels.Create(t.Context(), &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": dashv0.LibraryPanelResourceInfo.GroupVersion().String(), "kind": "LibraryPanel",
				"metadata": map[string]any{"name": name, "annotations": map[string]any{utils.AnnoKeyFolder: folderUID}},
				"spec":     map[string]any{"title": name, "type": "text"},
			}}, metav1.CreateOptions{})
			require.NoError(t, err)
		}
		panelExists := func(name string) bool {
			t.Helper()
			_, err := panels.Get(t.Context(), name, metav1.GetOptions{})
			if err != nil {
				require.True(t, apierrors.IsNotFound(err), "unexpected error: %v", err)
			}
			return err == nil
		}

		e.createFolder("inproc-rp", "")
		e.createFolder("inproc-rp-keep", "")
		createPanel("inproc-rp", "inproc-rp-panel")
		createPanel("inproc-rp-keep", "inproc-rp-keep-panel")
		rf.insert(t, "inproc-rp", "inproc-rp-rule")
		rf.insert(t, "inproc-rp-keep", "inproc-rp-keep-rule")
		require.Len(t, rf.in(t, "inproc-rp"), 1)
		e.waitIndexed("inproc-rp", 1)

		zero := int64(0)
		require.NoError(t, e.folders.Delete(e.ctx, "inproc-rp", metav1.DeleteOptions{GracePeriodSeconds: &zero}))
		poll(t, func() bool { return e.getFolder("inproc-rp") == nil })

		require.Empty(t, rf.in(t, "inproc-rp"), "an alert rule was left behind after the folder was deleted")
		require.False(t, panelExists("inproc-rp-panel"), "a library panel was left behind after the folder was deleted")
		require.Len(t, rf.in(t, "inproc-rp-keep"), 1, "a rule in another folder must survive")
		require.True(t, panelExists("inproc-rp-keep-panel"), "a panel in another folder must survive")
		require.NotNil(t, e.getFolder("inproc-rp-keep"))
	})

	t.Run("deletes do not wait for a re-list at any level", func(t *testing.T) {
		e := newEnv(t, testinfra.GrafanaOpts{
			EnableFeatureToggles: []string{featuremgmt.FlagFolderAsyncCascadeDeleteThroughController},
		})
		// The folders API wakes the controller for each root and the controller wakes it for each
		// subfolder, so nothing waits for the 10s re-list. One delete could finish in time by landing just
		// before a re-list. Two cannot when both must finish within one budget shorter than the re-list
		// period, as re-lists start at least 10s apart.
		e.createFolder("deep-1", "")
		e.createFolder("deep-2", "deep-1")
		e.createFolder("deep-3", "deep-2")
		e.createFolder("deep-4", "deep-3")
		e.createDashboards("deep-4", "deep-4-dash")
		e.createFolder("flat", "")
		e.createDashboards("flat", "flat-dash")
		e.waitIndexed("deep-3", 1)
		e.waitIndexed("deep-4", 1)
		e.waitIndexed("flat", 1)

		zero := int64(0)
		deadline := time.Now().Add(9 * time.Second)
		for _, root := range []string{"deep-1", "flat"} {
			require.NoError(t, e.folders.Delete(e.ctx, root, metav1.DeleteOptions{GracePeriodSeconds: &zero}))
			pollUntil(t, deadline, "folder "+root+" should be gone before a re-list would have seen its delete",
				func() bool { return e.getFolder(root) == nil })
		}

		for _, name := range []string{"deep-2", "deep-3", "deep-4"} {
			require.Nil(t, e.getFolder(name), "folder %s should be gone", name)
		}
		require.False(t, e.dashboardExists("deep-4-dash"))
		require.False(t, e.dashboardExists("flat-dash"))
	})

	t.Run("with delete_as_requester the contents are deleted as the user who deleted the folder", func(t *testing.T) {
		t.Setenv("GF_OPERATOR_DELETE_AS_REQUESTER", "true")
		e, helper := newEnvWithHelper(t, testinfra.GrafanaOpts{
			EnableFeatureToggles: []string{featuremgmt.FlagFolderAsyncCascadeDeleteThroughController},
			UnifiedStorageConfig: map[string]setting.UnifiedStorageConfig{"librarypanels.dashboard.grafana.app": {DualWriterMode: grafanarest.Mode5}},
		})
		orgID := helper.Org1.Admin.Identity.GetOrgID()
		rf := newRuleFixture(e.ctx, helper.GetEnv().SQLStore, orgID)
		admin, err := dynamic.NewForConfig(helper.NewAdminRestConfig())
		require.NoError(t, err)
		panels := admin.Resource(dashv0.LibraryPanelResourceInfo.GroupVersionResource()).Namespace(e.ns)

		e.createFolder("attr-top", "")
		e.createFolder("attr-sub", "attr-top")
		e.createDashboards("attr-top", "attr-top-dash")
		e.createDashboards("attr-sub", "attr-sub-dash")
		_, err = panels.Create(t.Context(), &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": dashv0.LibraryPanelResourceInfo.GroupVersion().String(), "kind": "LibraryPanel",
			"metadata": map[string]any{"name": "attr-sub-panel", "annotations": map[string]any{utils.AnnoKeyFolder: "attr-sub"}},
			"spec":     map[string]any{"title": "attr-sub-panel", "type": "text"},
		}}, metav1.CreateOptions{})
		require.NoError(t, err)
		rf.insert(t, "attr-sub", "attr-sub-rule")
		e.waitIndexed("attr-top", 2)
		e.waitIndexed("attr-sub", 2)

		u := helper.Org1.Editor
		user, err := dynamic.NewForConfig(u.NewRestConfig())
		require.NoError(t, err)

		zero := int64(0)
		require.NoError(t, user.Resource(folders.FolderResourceInfo.GroupVersionResource()).Namespace(e.ns).
			Delete(t.Context(), "attr-top", metav1.DeleteOptions{GracePeriodSeconds: &zero}))
		poll(t, func() bool { return e.getFolder("attr-top") == nil })

		deletedBy := e.dashboardsDeletedBy()
		want := u.Identity.GetUID()
		require.Equal(t, want, deletedBy["attr-top-dash"], "a dashboard in the folder")
		require.Equal(t, want, deletedBy["attr-sub-dash"], "a dashboard in a subfolder, deleted through the subfolder's own cascade")

		panelTrash, err := panels.List(t.Context(), metav1.ListOptions{LabelSelector: utils.LabelKeyGetTrash + "=true"})
		require.NoError(t, err)
		panelDeletedBy := map[string]string{}
		for _, item := range panelTrash.Items {
			panelDeletedBy[item.GetName()] = item.GetAnnotations()[utils.AnnoKeyUpdatedBy]
		}
		require.Equal(t, want, panelDeletedBy["attr-sub-panel"], "a library panel")

		recovered, err := rf.store.ListDeletedRules(rf.ctx, orgID)
		require.NoError(t, err)
		ruleDeletedBy := map[string]string{}
		for _, r := range recovered {
			if r.UpdatedBy != nil {
				ruleDeletedBy[r.Title] = string(*r.UpdatedBy)
			}
		}
		require.Equal(t, u.Identity.GetIdentifier(), ruleDeletedBy["attr-sub-rule"], "an alert rule's recovery copy")
	})

	// The in-process controller deletes as the server's own identity, so the requester's access to
	// the contents is checked by the folders API when the delete is requested, before the controller
	// sees the folder.
	for _, tc := range []struct {
		name    string
		granted string
	}{
		{"alert rules", dashboards.ActionDashboardsDelete},
		{"dashboards", accesscontrol.ActionAlertingRuleDelete},
	} {
		t.Run("a delete without delete access to "+tc.name+" is rejected and the controller leaves the contents alone", func(t *testing.T) {
			e, helper := newEnvWithHelper(t, testinfra.GrafanaOpts{
				EnableFeatureToggles: []string{featuremgmt.FlagFolderAsyncCascadeDeleteThroughController},
			})
			e.createFolder("denied-top", "")
			e.createFolder("denied-a", "denied-top")
			e.createFolder("denied-b", "denied-a")
			e.createDashboards("denied-b", "denied-b1")
			e.waitIndexed("denied-a", 1)

			u := helper.CreateUser("denied", apis.Org1, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{{
				Actions: []string{folder.ActionFoldersRead, folder.ActionFoldersWrite, folder.ActionFoldersDelete,
					dashboards.ActionDashboardsRead, tc.granted},
				Resource: "folders", ResourceAttribute: "uid", ResourceID: "denied-top",
			}})
			user, err := dynamic.NewForConfig(u.NewRestConfig())
			require.NoError(t, err)

			zero := int64(0)
			err = user.Resource(folders.FolderResourceInfo.GroupVersionResource()).Namespace(e.ns).
				Delete(t.Context(), "denied-a", metav1.DeleteOptions{GracePeriodSeconds: &zero})
			require.True(t, apierrors.IsForbidden(err), "expected 403: %v", err)

			// Longer than the controller's re-list, so a folder it would pick up is picked up. A loop,
			// not require.Never, whose condition can outlive the test.
			for deadline := time.Now().Add(12 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
				a := e.getFolder("denied-a")
				require.NotNil(t, a, "a rejected delete must not remove the folder")
				require.Nil(t, a.DeletionTimestamp, "a rejected delete must not mark the folder")
				require.NotNil(t, e.getFolder("denied-b"), "a rejected delete must not touch the contents")
				require.True(t, e.dashboardExists("denied-b1"), "a rejected delete must not touch the contents")
			}
		})
	}
}
