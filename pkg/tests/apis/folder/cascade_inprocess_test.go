package folder

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"

	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	folders "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/dashboards"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/folder/cascadedelete"
	"github.com/grafana/grafana/pkg/services/org"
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
		dyn, err := dynamic.NewForConfig(helper.NewAdminRestConfig())
		require.NoError(t, err)
		orgID := helper.Org1.Admin.Identity.GetOrgID()
		ns := helper.Namespacer(orgID)
		return &cascadeEnv{
			t:       t,
			ctx:     identity.WithServiceIdentityContext(context.WithoutCancel(t.Context()), orgID),
			folders: dyn.Resource(folders.FolderResourceInfo.GroupVersionResource()).Namespace(ns),
			dashes:  dyn.Resource(dashv1.DashboardResourceInfo.GroupVersionResource()).Namespace(ns),
			lister:  cascadedelete.NewSearchChildLister(helper.GetEnv().ResourceClient),
			ns:      ns,
		}, helper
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

	t.Run("a nested delete does not wait for a re-list per level", func(t *testing.T) {
		e := newEnv(t, testinfra.GrafanaOpts{
			EnableFeatureToggles: []string{featuremgmt.FlagFolderAsyncCascadeDeleteThroughController},
		})
		// Only the root waits for a 10s re-list. Waiting one per level would take over 30s here.
		e.createFolder("deep-1", "")
		e.createFolder("deep-2", "deep-1")
		e.createFolder("deep-3", "deep-2")
		e.createFolder("deep-4", "deep-3")
		e.createDashboards("deep-4", "deep-4-dash")
		e.waitIndexed("deep-3", 1)
		e.waitIndexed("deep-4", 1)

		zero := int64(0)
		start := time.Now()
		require.NoError(t, e.folders.Delete(e.ctx, "deep-1", metav1.DeleteOptions{GracePeriodSeconds: &zero}))
		poll(t, func() bool { return e.getFolder("deep-1") == nil })

		require.Less(t, time.Since(start), 25*time.Second, "the cascade waited for a re-list at each level")
		for _, name := range []string{"deep-2", "deep-3", "deep-4"} {
			require.Nil(t, e.getFolder(name), "folder %s should be gone", name)
		}
		require.False(t, e.dashboardExists("deep-4-dash"))
	})

	t.Run("disable_controllers leaves the folder terminating", func(t *testing.T) {
		e := newEnv(t, testinfra.GrafanaOpts{
			EnableFeatureToggles: []string{featuremgmt.FlagFolderAsyncCascadeDeleteThroughController},
			DisableControllers:   true,
		})
		seed(e, "disabled")

		zero := int64(0)
		require.NoError(t, e.folders.Delete(e.ctx, "disabled-a", metav1.DeleteOptions{GracePeriodSeconds: &zero}))

		// A loop, not require.Never, whose condition can outlive the test.
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			require.NotNil(t, e.getFolder("disabled-b"), "no controller should have cascaded")
			require.True(t, e.dashboardExists("disabled-a1"), "no controller should have cascaded")
		}
		a := e.getFolder("disabled-a")
		require.NotNil(t, a)
		require.NotNil(t, a.DeletionTimestamp, "the folder should be terminating, waiting for a controller")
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
