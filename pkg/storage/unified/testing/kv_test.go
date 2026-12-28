package test

import (
	"io"
	"testing"
	"time"

	badger "github.com/dgraph-io/badger/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resource/kv"
	kvtest "github.com/grafana/grafana/pkg/storage/unified/resource/kv/test"
	"github.com/grafana/grafana/pkg/storage/unified/sql/db/dbimpl"
	"github.com/grafana/grafana/pkg/tests/testsuite"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestBadgerKV(t *testing.T) {
	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	bdb, err := badger.Open(opts)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, bdb.Close()) })

	kvtest.RunKVTest(t, resource.NewBadgerKV(bdb), &kvtest.KVTestOptions{NSPrefix: "badger-kv-test"})
}

func TestMain(m *testing.M) {
	testsuite.Run(m)
}

func TestIntegrationSQLKV(t *testing.T) {
	dbstore := db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	eDB, err := dbimpl.ProvideResourceDB(dbstore, setting.NewCfg(), nil)
	require.NoError(t, err)
	dbConn, err := eDB.Init(t.Context())
	require.NoError(t, err)
	sqlKV, err := kv.NewSQLKV(dbConn.SqlDB(), dbConn.DriverName())
	require.NoError(t, err)

	kvtest.RunKVTest(t, sqlKV, &kvtest.KVTestOptions{NSPrefix: "sql-kv-test"})
}

// A compare and swap, update or delete that waits on the lock of a row that
// another transaction deletes and re-creates must act on the new row. On
// Postgres the waiting statement finds its row deleted and can't see the new
// one, so without a retry it reports the key missing although it never was, or
// for a delete, leaves the new row in place.
func TestIntegrationSQLKVBatchOnReplacedRow(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	eDB, err := dbimpl.ProvideResourceDB(db.NewTestStore(t), setting.NewCfg(), nil)
	require.NoError(t, err)
	dbConn, err := eDB.Init(t.Context())
	require.NoError(t, err)
	dialect, err := kv.DialectFromDriver(dbConn.DriverName())
	require.NoError(t, err)

	// Only Postgres reports a re-created row missing: MySQL's locking reads
	// see the latest committed row, and SQLite has no row locks to wait on.
	if dialect.Name() != "postgres" {
		t.Skipf("replaced rows only affect Postgres, not %s", dialect.Name())
	}
	// Counts the sessions blocked by the replacing transaction, so the test
	// commits only once the batch is waiting on it.
	const lockWaitQuery = "SELECT COUNT(*) FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid))"

	sqlDB := dbConn.SqlDB()
	sqlKV, err := kv.NewSQLKV(sqlDB, dbConn.DriverName())
	require.NoError(t, err)

	// replaceWhileWaiting stores old at key, then runs op while another
	// transaction deletes key and saves replacement, and returns op's result.
	replaceWhileWaiting := func(t *testing.T, key string, op kv.BatchOp) error {
		ctx := t.Context()
		require.NoError(t, sqlKV.Batch(ctx, kv.EventsSection, []kv.BatchOp{{Mode: kv.BatchOpPut, Key: key, Value: []byte("old")}}))

		// Batch commits before it returns, so the replacement runs Delete and
		// Save in a transaction the test commits once op is waiting on it.
		tx, err := sqlDB.BeginTx(ctx, nil)
		require.NoError(t, err)
		defer func() { _ = tx.Rollback() }()
		var blocker int
		require.NoError(t, tx.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&blocker))
		txCtx := kv.ContextWithDBTX(ctx, tx)
		require.NoError(t, sqlKV.Delete(txCtx, kv.EventsSection, key))
		writer, err := sqlKV.Save(txCtx, kv.EventsSection, key)
		require.NoError(t, err)
		_, err = writer.Write([]byte("replacement"))
		require.NoError(t, err)
		require.NoError(t, writer.Close())

		done := make(chan error, 1)
		go func() { done <- sqlKV.Batch(ctx, kv.EventsSection, []kv.BatchOp{op}) }()
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			var waiting int
			if assert.NoError(c, sqlDB.QueryRowContext(ctx, lockWaitQuery, blocker).Scan(&waiting)) {
				assert.Positive(c, waiting, "batch is not waiting for the row lock")
			}
		}, 10*time.Second, 10*time.Millisecond)
		require.NoError(t, tx.Commit())
		return <-done
	}

	get := func(t *testing.T, key string) string {
		reader, err := sqlKV.Get(t.Context(), kv.EventsSection, key)
		require.NoError(t, err)
		value, err := io.ReadAll(reader)
		require.NoError(t, err)
		require.NoError(t, reader.Close())
		return string(value)
	}

	t.Run("compare and swap sees the new row", func(t *testing.T) {
		key := "cas-" + kvtest.GenerateRandomKVPrefix()
		err := replaceWhileWaiting(t, key, kv.BatchOp{Mode: kv.BatchOpCompareAndSwap, Key: key, Expected: []byte("replacement"), Value: []byte("swapped")})
		require.NoError(t, err)
		require.Equal(t, "swapped", get(t, key))
	})

	t.Run("compare and swap fails against the new row", func(t *testing.T) {
		key := "cas-old-" + kvtest.GenerateRandomKVPrefix()
		err := replaceWhileWaiting(t, key, kv.BatchOp{Mode: kv.BatchOpCompareAndSwap, Key: key, Expected: []byte("old"), Value: []byte("swapped")})
		require.ErrorIs(t, err, kv.ErrCompareAndSwapFailed)
		require.Equal(t, "replacement", get(t, key))
	})

	t.Run("update sees the new row", func(t *testing.T) {
		key := "update-" + kvtest.GenerateRandomKVPrefix()
		err := replaceWhileWaiting(t, key, kv.BatchOp{Mode: kv.BatchOpUpdate, Key: key, Value: []byte("updated")})
		require.NoError(t, err)
		require.Equal(t, "updated", get(t, key))
	})

	t.Run("delete removes the new row", func(t *testing.T) {
		key := "delete-" + kvtest.GenerateRandomKVPrefix()
		err := replaceWhileWaiting(t, key, kv.BatchOp{Mode: kv.BatchOpDelete, Key: key})
		require.NoError(t, err)
		_, err = sqlKV.Get(t.Context(), kv.EventsSection, key)
		require.ErrorIs(t, err, kv.ErrNotFound)
	})
}
