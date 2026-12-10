package rules

import (
	"context"
	"errors"
	"regexp"
	"sync"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/db/dbtest"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/util/xorm"
	"github.com/grafana/grafana/pkg/util/xorm/core"
)

var registerSchedulingSQLMockXormDriverOnce sync.Once

// schedulingSQLMockXormDriver lets xorm open a database/sql connection owned by sqlmock.
type schedulingSQLMockXormDriver struct{}

func (schedulingSQLMockXormDriver) Parse(string, string) (*core.Uri, error) {
	return &core.Uri{DbType: core.SQLITE}, nil
}

// schedulingSQLMockDB is a db.DB whose sessions run on a sqlmock-backed xorm engine, so tests can
// fail a query mid-stream, which a real database cannot reproduce deterministically.
type schedulingSQLMockDB struct {
	dbtest.FakeDB
	engine *xorm.Engine
}

func (d *schedulingSQLMockDB) WithDbSession(_ context.Context, callback sqlstore.DBTransactionFunc) error {
	sess := &sqlstore.DBSession{Session: d.engine.NewSession()}
	defer sess.Close()
	return callback(sess)
}

func (d *schedulingSQLMockDB) GetDBType() core.DbType {
	return core.SQLITE
}

func (d *schedulingSQLMockDB) GetEngine() *xorm.Engine {
	return d.engine
}

func TestRuleStore_GetAlertRulesForScheduling_ReturnsIterationErrorWithoutPartialRules(t *testing.T) {
	registerSchedulingSQLMockXormDriverOnce.Do(func() {
		if core.QueryDriver("sqlmock") == nil {
			core.RegisterDriver("sqlmock", schedulingSQLMockXormDriver{})
		}
	})

	const dsn = "ngalert-scheduling-iteration-error"
	mockDB, mock, err := sqlmock.NewWithDSN(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = mockDB.Close() })

	engine, err := xorm.NewEngine("sqlmock", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = engine.Close() })

	streamErr := errors.New("unexpected EOF")
	rowColumns := []string{"id", "guid", "org_id", "title", "condition", "data", "updated", "interval_seconds", "version", "uid", "namespace_uid", "rule_group"}
	// The first row is delivered intact; the driver reports the failure on the next row of the same
	// result set, which is how a dropped connection surfaces mid-stream.
	rows := sqlmock.NewRows(rowColumns).
		AddRow(int64(1), "guid-1", int64(2), "rule one", "A", "[]", nil, int64(60), int64(1), "rule-1", "folder-1", "group-1").
		AddRow(int64(2), "guid-2", int64(2), "rule two", "A", "[]", nil, int64(60), int64(1), "rule-2", "folder-1", "group-1").
		RowError(1, streamErr)

	mock.ExpectQuery(`^SELECT .* ` + regexp.QuoteMeta("FROM `alert_rule`") + `$`).WillReturnRows(rows)

	store := RuleStore{
		FeatureToggles: featuremgmt.WithFeatures(),
		SQLStore:       &schedulingSQLMockDB{engine: engine},
		Logger:         log.NewNopLogger(),
	}
	query := &ngmodels.GetAlertRulesForSchedulingQuery{}

	err = store.GetAlertRulesForScheduling(t.Context(), query)

	require.ErrorIs(t, err, streamErr)
	require.Nil(t, query.ResultRules)
	require.NoError(t, mock.ExpectationsWereMet())
}
