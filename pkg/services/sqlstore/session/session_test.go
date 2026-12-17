package session

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/util/sqlite"
)

func newTestSQLiteDB(t *testing.T) *sqlx.DB {
	t.Helper()
	// A file database, so that every pooled connection sees the same data and
	// locks. No busy timeout, so a lock conflict fails at once with SQLITE_BUSY.
	db, err := sqlx.Open("sqlite3", filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec("CREATE TABLE t (id INTEGER PRIMARY KEY)")
	require.NoError(t, err)
	return db
}

func countRows(t *testing.T, db *sqlx.DB) int {
	t.Helper()
	var n int
	require.NoError(t, db.Get(&n, "SELECT COUNT(*) FROM t"))
	return n
}

func noBackoff(int) time.Duration { return 0 }

func TestWithTransactionSQLiteBusyRetry(t *testing.T) {
	t.Run("retries when another connection holds the write lock", func(t *testing.T) {
		ctx := t.Context()
		db := newTestSQLiteDB(t)
		locker, err := db.Connx(ctx)
		require.NoError(t, err)
		t.Cleanup(func() { _ = locker.Close() })
		_, err = locker.ExecContext(ctx, "BEGIN IMMEDIATE")
		require.NoError(t, err)

		// The backoff runs after the failed attempt has rolled back, so the
		// other connection can commit and release its lock there.
		sess := GetSession(db).WithSQLiteBusyRetry(3, func(int) time.Duration {
			_, err := locker.ExecContext(ctx, "COMMIT")
			require.NoError(t, err)
			return 0
		})

		attempts := 0
		err = sess.WithTransaction(ctx, func(tx *SessionTx) error {
			attempts++
			var n int
			if err := tx.Get(ctx, &n, "SELECT COUNT(*) FROM t"); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "INSERT INTO t (id) VALUES (1)")
			if attempts == 1 {
				require.True(t, sqlite.IsBusyOrLocked(err), "expected a busy error, got %v", err)
			}
			return err
		})
		require.NoError(t, err)
		require.Equal(t, 2, attempts)
		require.Equal(t, 1, countRows(t, db))
	})

	t.Run("rolls back each failed attempt", func(t *testing.T) {
		ctx := t.Context()
		db := newTestSQLiteDB(t)
		sess := GetSession(db).WithSQLiteBusyRetry(3, noBackoff)

		attempts := 0
		err := sess.WithTransaction(ctx, func(tx *SessionTx) error {
			attempts++
			if _, err := tx.Exec(ctx, "INSERT INTO t (id) VALUES (?)", attempts); err != nil {
				return err
			}
			if attempts <= 2 {
				return sqlite.ErrTestBusy
			}
			return nil
		})
		require.NoError(t, err)
		require.Equal(t, 3, attempts)
		var ids []int
		require.NoError(t, db.Select(&ids, "SELECT id FROM t"))
		require.Equal(t, []int{3}, ids)
	})

	t.Run("stops after the configured retries", func(t *testing.T) {
		ctx := t.Context()
		db := newTestSQLiteDB(t)
		var backoffs []int
		sess := GetSession(db).WithSQLiteBusyRetry(2, func(retry int) time.Duration {
			backoffs = append(backoffs, retry)
			return 0
		})

		attempts := 0
		err := sess.WithTransaction(ctx, func(tx *SessionTx) error {
			attempts++
			return sqlite.ErrTestLocked
		})
		require.ErrorIs(t, err, sqlite.ErrTestLocked)
		require.Equal(t, 3, attempts)
		require.Equal(t, []int{0, 1}, backoffs)
	})

	t.Run("does not retry other errors", func(t *testing.T) {
		ctx := t.Context()
		db := newTestSQLiteDB(t)
		sess := GetSession(db).WithSQLiteBusyRetry(3, noBackoff)

		errOther := errors.New("other")
		attempts := 0
		err := sess.WithTransaction(ctx, func(tx *SessionTx) error {
			attempts++
			if _, err := tx.Exec(ctx, "INSERT INTO t (id) VALUES (1)"); err != nil {
				return err
			}
			return errOther
		})
		require.ErrorIs(t, err, errOther)
		require.Equal(t, 1, attempts)
		require.Equal(t, 0, countRows(t, db))
	})

	t.Run("does not retry without retries configured", func(t *testing.T) {
		ctx := t.Context()
		db := newTestSQLiteDB(t)
		sess := GetSession(db)

		attempts := 0
		err := sess.WithTransaction(ctx, func(tx *SessionTx) error {
			attempts++
			return sqlite.ErrTestBusy
		})
		require.ErrorIs(t, err, sqlite.ErrTestBusy)
		require.Equal(t, 1, attempts)
	})

	t.Run("does not retry on other databases", func(t *testing.T) {
		ctx := t.Context()
		db := newTestSQLiteDB(t)
		// The driver name decides whether to retry; mysql keeps "?" placeholders.
		sess := GetSession(sqlx.NewDb(db.DB, "mysql")).WithSQLiteBusyRetry(3, noBackoff)

		attempts := 0
		err := sess.WithTransaction(ctx, func(tx *SessionTx) error {
			attempts++
			return sqlite.ErrTestBusy
		})
		require.ErrorIs(t, err, sqlite.ErrTestBusy)
		require.Equal(t, 1, attempts)
	})

	t.Run("stops retrying when the context is cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		db := newTestSQLiteDB(t)
		sess := GetSession(db).WithSQLiteBusyRetry(3, func(int) time.Duration {
			cancel()
			return time.Hour
		})

		attempts := 0
		err := sess.WithTransaction(ctx, func(tx *SessionTx) error {
			attempts++
			return sqlite.ErrTestBusy
		})
		require.ErrorIs(t, err, sqlite.ErrTestBusy)
		require.Equal(t, 1, attempts)
	})
}
