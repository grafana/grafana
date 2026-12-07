package folder

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/client-go/dynamic"

	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	folders "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder/cascadedelete"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/util/testutil"
)

// SQLite-only: the restart reuses the first server's database file.
func TestIntegrationFolderCascadeRecoversAfterRestart(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	if !db.IsTestDbSQLite() {
		t.Skip("test only on sqlite, the restart reuses the database file")
	}
	dbDir, err := os.MkdirTemp(restartDBDir, "")
	require.NoError(t, err)
	t.Setenv("SQLITE_TEST_DB", filepath.Join(dbDir, "cascade-restart.db"))

	opts := testinfra.GrafanaOpts{
		AppModeProduction:    true,
		DisableAnonymous:     true,
		DisableDBCleanup:     true,
		APIServerStorageType: "unified",
		EnableFeatureToggles: []string{featuremgmt.FlagFolderAsyncCascadeDeleteThroughController},
		// The first server only starts the delete, so the folder is left terminating.
		DisableControllers: true,
	}
	first := apis.NewK8sTestHelper(t, opts)
	e := newRestartCascadeEnv(t, first)
	e.createFolder("restart-a", "")
	e.createFolder("restart-b", "restart-a")
	e.createFolder("restart-keep", "")
	e.createDashboards("restart-b", "restart-b1")
	e.waitIndexed("restart-a", 1)
	e.waitIndexed("restart-b", 1)
	e.forceDelete("restart-a")
	first.Shutdown()

	// Keep the first server's data, and start the controller.
	t.Setenv("SKIP_DB_TRUNCATE", "true")
	opts.DisableControllers = false
	second := apis.NewK8sTestHelperWithOpts(t, apis.K8sTestHelperOpts{
		GrafanaOpts: opts,
		Org1Users:   &first.Org1,
		OrgBUsers:   &first.OrgB,
	})
	e = newRestartCascadeEnv(t, second)
	// Recovery may finish before this point, so the folder itself cannot prove the data survived. An
	// unrelated folder can: nothing deletes it.
	require.NotNil(t, e.getFolder("restart-keep"), "the first server's data must survive the restart")

	// Nothing touches the folder after the restart, so only recovery can release it.
	poll(t, func() bool { return e.getFolder("restart-a") == nil })
	require.Nil(t, e.getFolder("restart-b"), "the child folder should be gone")
	require.False(t, e.dashboardExists("restart-b1"), "the dashboard should be gone")
}

func newRestartCascadeEnv(t *testing.T, helper *apis.K8sTestHelper) *cascadeEnv {
	t.Helper()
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
	}
}
