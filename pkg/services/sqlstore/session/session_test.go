package session_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/sqlstore/session"
)

func TestTransactionContextOptInCancelsTransaction(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)

		mock.ExpectBegin()
		mock.ExpectRollback()
		mock.ExpectClose()

		ctx, cancel := context.WithCancel(t.Context())
		sess := session.GetSessionWithTransactionContext(sqlx.NewDb(db, "sqlmock"))
		err = sess.WithTransaction(ctx, func(*session.SessionTx) error {
			cancel()
			// Let database/sql finish its automatic rollback before the callback returns.
			synctest.Wait()
			return context.Canceled
		})
		require.NoError(t, db.Close())
		require.ErrorIs(t, err, context.Canceled)
		require.NotErrorIs(t, err, sql.ErrTxDone)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestTransactionContextOptInPreservesCallbackError(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)

	mock.ExpectBegin()
	mock.ExpectRollback()
	mock.ExpectClose()

	want := errors.New("callback failed")
	sess := session.GetSessionWithTransactionContext(sqlx.NewDb(db, "sqlmock"))
	err = sess.WithTransaction(t.Context(), func(*session.SessionTx) error { return want })
	require.ErrorIs(t, err, want)
	require.NoError(t, db.Close())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestTransactionContextOptInRejectsCanceledBegin(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	mock.ExpectClose()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	sess := session.GetSessionWithTransactionContext(sqlx.NewDb(db, "sqlmock"))
	err = sess.WithTransaction(ctx, func(*session.SessionTx) error {
		t.Fatal("callback should not run after canceled begin")
		return nil
	})
	require.ErrorIs(t, err, context.Canceled)
	require.NoError(t, db.Close())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestLegacySessionTransactionDoesNotInheritCallerContext(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	mock.ExpectBegin()
	mock.ExpectCommit()
	mock.ExpectClose()

	ctx, cancel := context.WithCancel(t.Context())
	sess := session.GetSession(sqlx.NewDb(db, "sqlmock"))
	err = sess.WithTransaction(ctx, func(*session.SessionTx) error {
		cancel()
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, db.Close())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestTransactionContextOptInPreservesRollbackAndCallbackErrors(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	wantCallback := errors.New("callback failed")
	wantRollback := errors.New("rollback failed")
	mock.ExpectBegin()
	mock.ExpectRollback().WillReturnError(wantRollback)
	mock.ExpectClose()

	sess := session.GetSessionWithTransactionContext(sqlx.NewDb(db, "sqlmock"))
	err = sess.WithTransaction(t.Context(), func(*session.SessionTx) error { return wantCallback })
	require.ErrorIs(t, err, wantCallback)
	require.ErrorIs(t, err, wantRollback)
	require.NoError(t, db.Close())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestTransactionContextOptInRollsBackOnPanic(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	mock.ExpectBegin()
	mock.ExpectRollback()
	mock.ExpectClose()

	sess := session.GetSessionWithTransactionContext(sqlx.NewDb(db, "sqlmock"))
	require.PanicsWithValue(t, "callback panic", func() {
		_ = sess.WithTransaction(t.Context(), func(*session.SessionTx) error {
			panic("callback panic")
		})
	})
	require.NoError(t, db.Close())
	require.NoError(t, mock.ExpectationsWereMet())
}
