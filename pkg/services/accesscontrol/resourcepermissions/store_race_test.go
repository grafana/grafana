package resourcepermissions

import (
	"context"
	"regexp"
	"sync"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/db/dbtest"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/services/sqlstore/migrator"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/util/sqlite"
	"github.com/grafana/grafana/pkg/util/xorm"
	"github.com/grafana/grafana/pkg/util/xorm/core"
)

var registerSQLMockXormDriverOnce sync.Once

type sqlMockXormDriver struct{}

func (sqlMockXormDriver) Parse(string, string) (*core.Uri, error) {
	return &core.Uri{DbType: core.SQLITE}, nil
}

type sqlmockResourcePermissionsDB struct {
	dbtest.FakeDB
	engine *xorm.Engine
}

func (d *sqlmockResourcePermissionsDB) WithDbSession(_ context.Context, callback sqlstore.DBTransactionFunc) error {
	sess := &sqlstore.DBSession{Session: d.engine.NewSession()}
	defer sess.Close()
	return callback(sess)
}

func (d *sqlmockResourcePermissionsDB) WithTransactionalDbSession(ctx context.Context, callback sqlstore.DBTransactionFunc) error {
	return d.WithDbSession(ctx, callback)
}

func (d *sqlmockResourcePermissionsDB) GetDBType() core.DbType {
	return core.SQLITE
}

func (d *sqlmockResourcePermissionsDB) GetEngine() *xorm.Engine {
	return d.engine
}

func (d *sqlmockResourcePermissionsDB) GetDialect() migrator.Dialect {
	return migrator.NewSQLite3Dialect()
}

// A concurrent request can create the same managed role between the existence
// check and the insert (e.g. concurrent service account creation by the same
// user), or the role can be left over from a partially created service
// account. getOrCreateManagedRole must reuse the existing role instead of
// failing, so service account creation stays idempotent.
func TestGetOrCreateManagedRoleReusesRoleOnInsertRace(t *testing.T) {
	registerSQLMockXormDriverOnce.Do(func() {
		if core.QueryDriver("sqlmock") == nil {
			core.RegisterDriver("sqlmock", sqlMockXormDriver{})
		}
	})

	dsn := "resourcepermissions-store-role-race"
	mockDB, mock, err := sqlmock.NewWithDSN(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = mockDB.Close() })

	engine, err := xorm.NewEngine("sqlmock", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = engine.Close() })

	store := NewStore(setting.NewCfg(), &sqlmockResourcePermissionsDB{engine: engine}, featuremgmt.WithFeatures())

	roleName := accesscontrol.ManagedUserRoleName(1)

	// 1. Existence check misses: the concurrent insert has not committed yet.
	mock.ExpectQuery(regexp.QuoteMeta("WHERE org_id = ? AND name = ?")).
		WillReturnRows(sqlmock.NewRows([]string{"id", "org_id", "name", "uid"}))
	// 2. UID collision check misses.
	mock.ExpectQuery(regexp.QuoteMeta("WHERE org_id=? AND uid=?")).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	// 3. The insert is scoped to a savepoint so the failed insert does not
	// abort the surrounding transaction on Postgres.
	mock.ExpectExec(regexp.QuoteMeta("SAVEPOINT"))
	// 4. The insert loses the race on UNIQUE(org_id, name).
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO")).
		WillReturnError(sqlite.ErrTestUniqueConstraintViolation)
	mock.ExpectExec(regexp.QuoteMeta("ROLLBACK TO SAVEPOINT"))
	// 5. The re-read finds the role created by the concurrent request.
	mock.ExpectQuery(regexp.QuoteMeta("WHERE org_id = ? AND name = ?")).
		WillReturnRows(sqlmock.NewRows([]string{"id", "org_id", "name", "uid"}).AddRow(int64(7), int64(1), roleName, "uid123"))

	err = store.sql.WithTransactionalDbSession(context.Background(), func(sess *db.Session) error {
		role, created, err := store.getOrCreateManagedRole(sess, 1, roleName, store.userAdder(sess, 1, 1))
		require.NoError(t, err)
		require.False(t, created)
		require.Equal(t, int64(7), role.ID)
		require.Equal(t, roleName, role.Name)
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}

// When the role genuinely does not exist after the failed insert (the
// concurrent transaction was rolled back), the original error is returned.
func TestGetOrCreateManagedRoleReturnsErrorWhenRoleStillMissing(t *testing.T) {
	registerSQLMockXormDriverOnce.Do(func() {
		if core.QueryDriver("sqlmock") == nil {
			core.RegisterDriver("sqlmock", sqlMockXormDriver{})
		}
	})

	dsn := "resourcepermissions-store-role-race-missing"
	mockDB, mock, err := sqlmock.NewWithDSN(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = mockDB.Close() })

	engine, err := xorm.NewEngine("sqlmock", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = engine.Close() })

	store := NewStore(setting.NewCfg(), &sqlmockResourcePermissionsDB{engine: engine}, featuremgmt.WithFeatures())

	roleName := accesscontrol.ManagedUserRoleName(2)

	mock.ExpectQuery(regexp.QuoteMeta("WHERE org_id = ? AND name = ?")).
		WillReturnRows(sqlmock.NewRows([]string{"id", "org_id", "name", "uid"}))
	mock.ExpectQuery(regexp.QuoteMeta("WHERE org_id=? AND uid=?")).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectExec(regexp.QuoteMeta("SAVEPOINT"))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO")).
		WillReturnError(sqlite.ErrTestUniqueConstraintViolation)
	mock.ExpectExec(regexp.QuoteMeta("ROLLBACK TO SAVEPOINT"))
	// The re-read finds nothing: the concurrent transaction was rolled back.
	mock.ExpectQuery(regexp.QuoteMeta("WHERE org_id = ? AND name = ?")).
		WillReturnRows(sqlmock.NewRows([]string{"id", "org_id", "name", "uid"}))

	err = store.sql.WithTransactionalDbSession(context.Background(), func(sess *db.Session) error {
		_, _, err := store.getOrCreateManagedRole(sess, 1, roleName, store.userAdder(sess, 1, 2))
		require.ErrorIs(t, err, sqlite.ErrTestUniqueConstraintViolation)
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}
