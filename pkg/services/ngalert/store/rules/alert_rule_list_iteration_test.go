package rules

import (
	"context"
	"errors"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/util/sqlite"
	"github.com/grafana/grafana/pkg/util/xorm"
	"github.com/grafana/grafana/pkg/util/xorm/core"
)

func TestRuleStore_ListAlertRules_IterationError(t *testing.T) {
	registerSchedulingSQLMockXormDriverOnce.Do(func() {
		if core.QueryDriver("sqlmock") == nil {
			core.RegisterDriver("sqlmock", schedulingSQLMockXormDriver{})
		}
	})

	listQuery := func() *ngmodels.ListAlertRulesExtendedQuery {
		return &ngmodels.ListAlertRulesExtendedQuery{ListAlertRulesQuery: ngmodels.ListAlertRulesQuery{OrgID: 2}}
	}
	lists := []struct {
		name string
		list func(ctx context.Context, store RuleStore) (ngmodels.RulesGroup, string, error)
	}{
		{
			name: "ListAlertRules",
			list: func(ctx context.Context, store RuleStore) (ngmodels.RulesGroup, string, error) {
				rules, err := store.ListAlertRules(ctx, &ngmodels.ListAlertRulesQuery{OrgID: 2})
				return rules, "", err
			},
		},
		{
			name: "ListAlertRulesPaginated",
			list: func(ctx context.Context, store RuleStore) (ngmodels.RulesGroup, string, error) {
				return store.ListAlertRulesPaginated(ctx, listQuery())
			},
		},
		{
			name: "ListAlertRulesByGroup",
			list: func(ctx context.Context, store RuleStore) (ngmodels.RulesGroup, string, error) {
				return store.ListAlertRulesByGroup(ctx, listQuery())
			},
		},
	}
	streams := []struct {
		name      string
		streamErr error
		retry     bool
	}{
		{name: "returns the error without partial results", streamErr: errors.New("unexpected EOF")},
		{name: "returns only rules from the successful attempt", streamErr: sqlite.ErrTestBusy, retry: true},
	}

	for _, l := range lists {
		for _, tc := range streams {
			t.Run(l.name+"/"+tc.name, func(t *testing.T) {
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
				selectRules := `^SELECT .* ` + regexp.QuoteMeta("FROM `alert_rule` WHERE") + ` .*$`
				// The first row is delivered, then the stream fails while stepping to the second one.
				mock.ExpectQuery(selectRules).WillReturnRows(newRows().RowError(1, tc.streamErr))
				if tc.retry {
					mock.ExpectQuery(selectRules).WillReturnRows(newRows())
				}

				store := RuleStore{
					FeatureToggles: featuremgmt.WithFeatures(),
					SQLStore:       &schedulingSQLMockDB{engine: engine},
					Logger:         log.NewNopLogger(),
				}

				rules, nextToken, err := l.list(t.Context(), store)

				if tc.retry {
					require.NoError(t, err)
					require.Len(t, rules, 2)
					require.Equal(t, []string{"rule-1", "rule-2"}, []string{rules[0].UID, rules[1].UID})
				} else {
					require.ErrorIs(t, err, tc.streamErr)
					require.Empty(t, rules)
				}
				require.Empty(t, nextToken)
				require.NoError(t, mock.ExpectationsWereMet())
			})
		}
	}
}
