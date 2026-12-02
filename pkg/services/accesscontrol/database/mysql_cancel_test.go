package database_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/database"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationCancelMySQLPermissionSearch(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	if !db.IsTestDbMySQL() {
		t.Skip("requires the MySQL process list")
	}
	store := db.NewTestStore(t)
	search := database.ProvideService(store)
	pool := store.GetEngine().DB().DB
	ctx := t.Context()

	lock, err := pool.Conn(ctx)
	require.NoError(t, err)
	defer lock.Close()
	_, err = lock.ExecContext(ctx, "LOCK TABLES permission WRITE")
	require.NoError(t, err)
	defer func() {
		_, err := lock.ExecContext(ctx, "UNLOCK TABLES")
		require.NoError(t, err)
	}()

	searchCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := search.SearchUsersPermissions(searchCtx, 1, accesscontrol.SearchOptions{ActionPrefix: "folders:"})
		result <- err
	}()

	// Keep the table locked while verifying cancellation so only the server
	// interrupt can make the pending search disappear.
	var id uint64
	require.Eventually(t, func() bool {
		return pool.QueryRowContext(ctx, `SELECT ID FROM information_schema.PROCESSLIST
			WHERE DB = DATABASE() AND ID <> CONNECTION_ID() AND INFO LIKE '%INNER JOIN permission AS p%'
			AND STATE LIKE 'Waiting for table%lock' LIMIT 1`).Scan(&id) == nil
	}, 5*time.Second, 20*time.Millisecond, "search never reached MySQL")
	cancel()
	select {
	case err := <-result:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("permission search did not return after cancellation")
	}
	require.Eventually(t, func() bool {
		var count int
		err := pool.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.PROCESSLIST WHERE ID = ? AND INFO IS NOT NULL", id).Scan(&count)
		return err == nil && count == 0
	}, time.Second, 20*time.Millisecond, "permission search still running in MySQL after cancellation")
}

// Hold two otherwise identical searches inside MySQL execution. Each must stop
// on its own request's cancellation even when the other is still waiting.
func TestIntegrationMySQLPermissionSearchCancellationIsolation(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	if !db.IsTestDbMySQL() {
		t.Skip("requires MySQL named locks")
	}
	store := db.NewTestStore(t)
	search := database.ProvideService(store)
	pool := store.GetEngine().DB().DB
	ctx := t.Context()
	for _, q := range []string{
		"RENAME TABLE permission TO saved_permission",
		`CREATE VIEW permission AS SELECT 123456 AS role_id, 'cancel:read' AS action,
			CAST(IF(GET_LOCK(DATABASE(), 30), RELEASE_LOCK(DATABASE()), 0) AS CHAR) AS scope`,
		"INSERT INTO user_role (org_id, user_id, role_id, created) VALUES (1, 1, 123456, NOW())",
	} {
		_, err := pool.ExecContext(ctx, q)
		require.NoError(t, err)
	}
	lock, err := pool.Conn(ctx)
	require.NoError(t, err)
	defer lock.Close()
	var acquired int
	require.NoError(t, lock.QueryRowContext(ctx, "SELECT GET_LOCK(DATABASE(), 0)").Scan(&acquired))
	require.Equal(t, 1, acquired)
	defer func() { _, err := lock.ExecContext(ctx, "DO RELEASE_LOCK(DATABASE())"); require.NoError(t, err) }()

	start := func(ctx context.Context) <-chan error {
		res := make(chan error, 1)
		go func() {
			_, err := search.SearchUsersPermissions(ctx, 1, accesscontrol.SearchOptions{Action: "cancel:read"})
			res <- err
		}()
		return res
	}
	waitForSearches := func(want int) {
		t.Helper()
		require.Eventually(t, func() bool {
			var count int
			err := pool.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.PROCESSLIST
				WHERE DB = DATABASE() AND STATE = 'User lock'`).Scan(&count)
			return err == nil && count == want
		}, 2*time.Second, 20*time.Millisecond, "expected %d executing searches", want)
	}
	manual, cancel := context.WithCancel(ctx)
	defer cancel()
	first := start(manual)
	waitForSearches(1)
	deadline, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	second := start(deadline)
	waitForSearches(2)

	cancel()
	require.ErrorIs(t, <-first, context.Canceled)
	waitForSearches(1)
	select {
	case err := <-second:
		t.Fatalf("concurrent search ended early: %v", err)
	default:
	}
	require.ErrorIs(t, <-second, context.DeadlineExceeded)
	waitForSearches(0)
}
