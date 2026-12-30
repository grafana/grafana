package folder

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/tests/apiserver"
	"github.com/grafana/grafana/pkg/util/testutil"
)

// SQLite-only: the restart reuses the first server's database file.
func TestIntegrationFolderCascadeRecoversAfterRestart(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	if !db.IsTestDbSQLite() {
		t.Skip("test only on sqlite, the restart reuses the database file")
	}
	t.Parallel()

	opts := apiserver.Options{
		FeatureFlags: []string{featuremgmt.FlagFolderAsyncCascadeDeleteThroughController},
	}
	// The first server leaves the folder terminating without a controller.
	first := newFolderEnvironment(t, opts)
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
	first.Stop()

	// Keep the database and credentials while starting a fresh API server and controller.
	opts.Database = first.DB
	second := startFolderEnvironment(t, opts)
	second.Org1 = first.Org1
	second.StartFolderController(t)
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
