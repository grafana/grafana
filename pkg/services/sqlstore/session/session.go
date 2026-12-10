package session

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/grafana/grafana/pkg/util/sqlite"
)

type Session interface {
	Get(ctx context.Context, dest any, query string, args ...any) error
	Exec(ctx context.Context, query string, args ...any) (sql.Result, error)
	NamedExec(ctx context.Context, query string, arg any) (sql.Result, error)
}

type SessionDB struct {
	sqlxdb *sqlx.DB

	txRetries      int
	txRetryBackoff func(retry int) time.Duration
}

func GetSession(sqlxdb *sqlx.DB) *SessionDB {
	return &SessionDB{sqlxdb: sqlxdb}
}

// WithSQLiteBusyRetry makes WithTransaction re-run the transaction up to retries
// times when the callback fails with SQLITE_BUSY or SQLITE_LOCKED, sleeping
// backoff(retry) between attempts. It has no effect on other databases.
//
// busy_timeout does not cover a deferred transaction that reads and then
// writes: SQLite returns BUSY at once on the lock upgrade, so the whole
// transaction has to be rolled back and run again.
func (gs *SessionDB) WithSQLiteBusyRetry(retries int, backoff func(retry int) time.Duration) *SessionDB {
	gs.txRetries = retries
	gs.txRetryBackoff = backoff
	return gs
}

func (gs *SessionDB) Get(ctx context.Context, dest any, query string, args ...any) error {
	return gs.sqlxdb.GetContext(ctx, dest, gs.sqlxdb.Rebind(query), args...)
}

func (gs *SessionDB) Select(ctx context.Context, dest any, query string, args ...any) error {
	return gs.sqlxdb.SelectContext(ctx, dest, gs.sqlxdb.Rebind(query), args...)
}

func (gs *SessionDB) Query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return gs.sqlxdb.QueryContext(ctx, gs.sqlxdb.Rebind(query), args...)
}

func (gs *SessionDB) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return gs.sqlxdb.ExecContext(ctx, gs.sqlxdb.Rebind(query), args...)
}

func (gs *SessionDB) NamedExec(ctx context.Context, query string, arg any) (sql.Result, error) {
	return gs.sqlxdb.NamedExecContext(ctx, gs.sqlxdb.Rebind(query), arg)
}

func (gs *SessionDB) DriverName() string {
	return gs.sqlxdb.DriverName()
}

func (gs *SessionDB) Beginx() (*SessionTx, error) {
	tx, err := gs.sqlxdb.Beginx()
	return &SessionTx{sqlxtx: tx}, err
}

// WithTransaction runs callback in a transaction. On SQLite, when retries are
// configured with WithSQLiteBusyRetry, the callback can run more than once, so
// it must not have side effects outside the transaction.
func (gs *SessionDB) WithTransaction(ctx context.Context, callback func(*SessionTx) error) error {
	if gs.txRetries <= 0 || gs.sqlxdb.DriverName() != "sqlite3" {
		return gs.withTransaction(callback)
	}

	for retry := 0; ; retry++ {
		busy, err := gs.withTransactionCtx(ctx, callback)
		if !busy || retry >= gs.txRetries {
			return err
		}

		var delay time.Duration
		if gs.txRetryBackoff != nil {
			delay = gs.txRetryBackoff(retry)
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return err
		case <-timer.C:
		}
	}
}

// withTransactionCtx runs one attempt of a SQLite transaction. busy reports
// whether the callback failed with a busy or locked error and the transaction
// was rolled back, so that the attempt can be retried.
func (gs *SessionDB) withTransactionCtx(ctx context.Context, callback func(*SessionTx) error) (busy bool, err error) {
	sqlxtx, err := gs.sqlxdb.BeginTxx(ctx, nil)
	if err != nil {
		return false, err
	}
	err = callback(&SessionTx{sqlxtx: sqlxtx})
	if err != nil {
		if rbErr := sqlxtx.Rollback(); rbErr != nil {
			return false, fmt.Errorf("tx err: %v, rb err: %v", err, rbErr)
		}
		return sqlite.IsBusyOrLocked(err), err
	}
	return false, sqlxtx.Commit()
}

func (gs *SessionDB) withTransaction(callback func(*SessionTx) error) error {
	// Instead of begin a transaction, we need to check the transaction in context, if it exists,
	// we can reuse it.
	tx, err := gs.Beginx()
	if err != nil {
		return err
	}
	err = callback(tx)
	if err != nil {
		if rbErr := tx.sqlxtx.Rollback(); rbErr != nil {
			return fmt.Errorf("tx err: %v, rb err: %v", err, rbErr)
		}
		return err
	}
	return tx.sqlxtx.Commit()
}

func (gs *SessionDB) ExecWithReturningId(ctx context.Context, query string, args ...any) (int64, error) {
	return execWithReturningId(ctx, gs.DriverName(), query, gs, args...)
}

type SessionTx struct {
	sqlxtx *sqlx.Tx
}

func (gtx *SessionTx) NamedExec(ctx context.Context, query string, arg any) (sql.Result, error) {
	return gtx.sqlxtx.NamedExecContext(ctx, gtx.sqlxtx.Rebind(query), arg)
}

func (gtx *SessionTx) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return gtx.sqlxtx.ExecContext(ctx, gtx.sqlxtx.Rebind(query), args...)
}

func (gtx *SessionTx) Query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return gtx.sqlxtx.QueryContext(ctx, gtx.sqlxtx.Rebind(query), args...)
}

func (gtx *SessionTx) Get(ctx context.Context, dest any, query string, args ...any) error {
	return gtx.sqlxtx.GetContext(ctx, dest, gtx.sqlxtx.Rebind(query), args...)
}

func (gtx *SessionTx) driverName() string {
	return gtx.sqlxtx.DriverName()
}

func (gtx *SessionTx) ExecWithReturningId(ctx context.Context, query string, args ...any) (int64, error) {
	return execWithReturningId(ctx, gtx.driverName(), query, gtx, args...)
}

func execWithReturningId(ctx context.Context, driverName string, query string, sess Session, args ...any) (int64, error) {
	var id int64
	if driverName == "postgres" {
		query = fmt.Sprintf("%s RETURNING id", query)
		err := sess.Get(ctx, &id, query, args...)
		if err != nil {
			return id, err
		}
		return id, nil
	} else {
		res, err := sess.Exec(ctx, query, args...)
		if err != nil {
			return id, err
		}
		id, err = res.LastInsertId()
		if err != nil {
			return id, err
		}
	}
	return id, nil
}

type SessionQuerier interface {
	Query(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

var _ SessionQuerier = (*SessionDB)(nil)
var _ SessionQuerier = (*SessionTx)(nil)
