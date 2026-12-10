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
	"github.com/grafana/grafana/pkg/util/sqlite"
	"github.com/grafana/grafana/pkg/util/xorm"
	"github.com/grafana/grafana/pkg/util/xorm/core"
)

var registerSchedulingSQLMockXormDriverOnce sync.Once

type schedulingSQLMockXormDriver struct{}

func (schedulingSQLMockXormDriver) Parse(string, string) (*core.Uri, error) {
	return &core.Uri{DbType: core.SQLITE}, nil
}

type schedulingSQLMockDB struct {
	dbtest.FakeDB
	engine *xorm.Engine
}

func (d *schedulingSQLMockDB) WithDbSession(_ context.Context, callback sqlstore.DBTransactionFunc) error {
	sess := &sqlstore.DBSession{Session: d.engine.NewSession()}
	defer sess.Close()
	err := callback(sess)
	if sqlite.IsBusyOrLocked(err) {
		return callback(sess)
	}
	return err
}

func (d *schedulingSQLMockDB) GetDBType() core.DbType {
	return core.SQLITE
}

func (d *schedulingSQLMockDB) GetEngine() *xorm.Engine {
	return d.engine
}

func TestRuleStore_GetAlertRulesForScheduling_IterationError(t *testing.T) {
	registerSchedulingSQLMockXormDriverOnce.Do(func() {
		if core.QueryDriver("sqlmock") == nil {
			core.RegisterDriver("sqlmock", schedulingSQLMockXormDriver{})
		}
	})

	for _, tc := range []struct {
		name      string
		streamErr error
		retry     bool
	}{
		{name: "returns the error without partial results", streamErr: errors.New("unexpected EOF")},
		{name: "returns only rules from the successful attempt", streamErr: sqlite.ErrTestBusy, retry: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dsn := t.Name()
			mockDB, mock, err := sqlmock.NewWithDSN(dsn)
			require.NoError(t, err)
			t.Cleanup(func() { _ = mockDB.Close() })

			engine, err := xorm.NewEngine("sqlmock", dsn)
			require.NoError(t, err)
			t.Cleanup(func() { _ = engine.Close() })

			rowColumns := []string{"id", "guid", "org_id", "title", "condition", "data", "updated", "interval_seconds", "version", "uid", "namespace_uid", "rule_group"}
			newRows := func() *sqlmock.Rows {
				return sqlmock.NewRows(rowColumns).
					AddRow(int64(1), "guid-1", int64(2), "rule one", "A", "[]", nil, int64(60), int64(1), "rule-1", "folder-1", "group-1").
					AddRow(int64(2), "guid-2", int64(2), "rule two", "A", "[]", nil, int64(60), int64(1), "rule-2", "folder-1", "group-1")
			}
			selectRules := `^SELECT .* ` + regexp.QuoteMeta("FROM `alert_rule`") + `$`
			mock.ExpectQuery(selectRules).WillReturnRows(newRows().RowError(1, tc.streamErr))
			if tc.retry {
				mock.ExpectQuery(selectRules).WillReturnRows(newRows())
			}

			store := RuleStore{
				FeatureToggles: featuremgmt.WithFeatures(),
				SQLStore:       &schedulingSQLMockDB{engine: engine},
				Logger:         log.NewNopLogger(),
			}
			query := &ngmodels.GetAlertRulesForSchedulingQuery{}

			err = store.GetAlertRulesForScheduling(t.Context(), query)

			if tc.retry {
				require.NoError(t, err)
				require.Len(t, query.ResultRules, 2)
				require.Equal(t, []string{"rule-1", "rule-2"}, []string{query.ResultRules[0].UID, query.ResultRules[1].UID})
			} else {
				require.ErrorIs(t, err, tc.streamErr)
				require.Nil(t, query.ResultRules)
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
