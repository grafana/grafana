package resourcepermission

import (
	"context"
	"time"

	"github.com/grafana/dskit/backoff"

	"github.com/grafana/grafana/pkg/services/sqlstore/session"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/util/sqlite"
)

var sqliteBusyBackoff = backoff.Config{
	MinBackoff: 50 * time.Millisecond,
	MaxBackoff: 500 * time.Millisecond,
	MaxRetries: 5,
}

// withWriteTransaction runs fn in a transaction, again when SQLite is busy. A
// transaction that reads before it writes needs this: SQLite refuses its first
// write while another connection writes, or once one has since the read, and
// the busy timeout does not apply. fn starts over each time, so it must keep
// no state from an attempt that failed.
func (s *ResourcePermSqlBackend) withWriteTransaction(ctx context.Context, dbHelper *legacysql.LegacyDatabaseHelper, fn func(*session.SessionTx) error) error {
	return s.retryWhenBusy(ctx, func() error {
		return dbHelper.DB.GetSqlxSession().WithTransaction(ctx, fn)
	})
}

func (s *ResourcePermSqlBackend) retryWhenBusy(ctx context.Context, operation func() error) error {
	retries := backoff.New(ctx, sqliteBusyBackoff)
	for {
		err := operation()
		if err == nil || !sqlite.IsBusyOrLocked(err) {
			return err
		}
		retries.Wait()
		if !retries.Ongoing() {
			return err
		}
		s.logger.FromContext(ctx).Debug("retrying a write SQLite was too busy for", "retry", retries.NumRetries(), "error", err)
	}
}
