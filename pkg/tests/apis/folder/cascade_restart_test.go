package folder

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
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
	// A name per run, so a repeated run does not start on the previous one's data.
	t.Setenv("SQLITE_TEST_DB", filepath.Join(restartDBDir, fmt.Sprintf("cascade-restart-%d.db", time.Now().UnixNano())))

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
	e := newCascadeEnv(t, first)
	e.createFolder("restart-a", "")
	e.createFolder("restart-b", "restart-a")
	e.createFolder("restart-keep", "")
	e.createDashboards("restart-b", "restart-b1")
	rootVar := e.createVariable("restart-a", "rootvar")
	childVar := e.createVariable("restart-b", "childvar")
	keptVar := e.createVariable("restart-keep", "keptvar")
	e.waitIndexed("restart-a", 1)
	e.waitIndexed("restart-b", 1)
	e.waitVariablesIndexed("restart-a", 1)
	e.waitVariablesIndexed("restart-b", 1)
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
	e = newCascadeEnv(t, second)
	// Recovery may finish before this point, so the folder itself cannot prove the data survived. An
	// unrelated folder can: nothing deletes it.
	require.NotNil(t, e.getFolder("restart-keep"), "the first server's data must survive the restart")

	// Nothing touches the folder after the restart, so only recovery can release it.
	poll(t, func() bool { return e.getFolder("restart-a") == nil })
	require.Nil(t, e.getFolder("restart-b"), "the child folder should be gone")
	require.False(t, e.dashboardExists("restart-b1"), "the dashboard should be gone")
	require.False(t, e.variableExists(rootVar), "the deleted folder's variable should be gone")
	require.False(t, e.variableExists(childVar), "the subfolder's variable should be gone")
	require.True(t, e.variableExists(keptVar), "a variable outside the deleted tree must stay")
}
