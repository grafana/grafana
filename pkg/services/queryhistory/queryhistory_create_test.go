package queryhistory

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/components/simplejson"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationCreateQueryInQueryHistory(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	testScenario(t, "When users tries to create query in query history it should succeed", true, true,
		func(t *testing.T, sc scenarioContext) {
			command := CreateQueryInQueryHistoryCommand{
				DatasourceUID: "NCzh67i",
				Queries: simplejson.NewFromAny(map[string]any{
					"expr": "test",
				}),
			}
			sc.reqContext.Req.Body = mockRequestBody(command)
			permissionsMiddlewareCallback := sc.service.permissionsMiddleware(sc.service.createHandler, "Failed to create query history")

			resp := permissionsMiddlewareCallback(sc.reqContext)
			require.Equal(t, 200, resp.Status())
		})

	testScenario(t, "When users tries to create query in query history without permissions it should fail", true, false,
		func(t *testing.T, sc scenarioContext) {
			command := CreateQueryInQueryHistoryCommand{
				DatasourceUID: "NCzh67i",
				Queries: simplejson.NewFromAny(map[string]any{
					"expr": "test",
				}),
			}

			sc.reqContext.Req.Body = mockRequestBody(command)
			permissionsMiddlewareCallback := sc.service.permissionsMiddleware(sc.service.createHandler, "Failed to create query history")

			resp := permissionsMiddlewareCallback(sc.reqContext)
			require.Equal(t, 401, resp.Status())
		})
}

func TestIntegrationCreateQueryDetailsInsertError(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	signedInUser := &user.SignedInUser{
		UserID: testUserID,
		OrgID:  testOrgID,
	}

	t.Run("returns error and rolls back query_history when query_history_details insert fails", func(t *testing.T) {
		sqlStore := db.NewTestStore(t)
		service := QueryHistoryService{
			Cfg:   setting.NewCfg(),
			store: sqlStore,
			now:   time.Now,
		}

		// Force a real session.Insert error on query_history_details while query_history remains writable.
		err := sqlStore.WithDbSession(t.Context(), func(session *db.Session) error {
			_, err := session.Exec("DROP TABLE query_history_details")
			return err
		})
		require.NoError(t, err)

		queries, err := simplejson.NewJson(mixedQuery)
		require.NoError(t, err)

		_, err = service.CreateQueryInQueryHistory(t.Context(), signedInUser, CreateQueryInQueryHistoryCommand{
			DatasourceUID: testDsUID1,
			Queries:       queries,
		})
		require.Error(t, err)

		// Verify the parent query_history insert was rolled back atomically.
		var historyCount int64
		err = sqlStore.WithDbSession(t.Context(), func(session *db.Session) error {
			var countErr error
			historyCount, countErr = session.Table("query_history").Count(QueryHistory{})
			return countErr
		})
		require.NoError(t, err)
		require.Zero(t, historyCount)
	})

	t.Run("persists query_history and query_history_details atomically on success", func(t *testing.T) {
		sqlStore := db.NewTestStore(t)
		service := QueryHistoryService{
			Cfg:   setting.NewCfg(),
			store: sqlStore,
			now:   time.Now,
		}

		queries, err := simplejson.NewJson(mixedQuery)
		require.NoError(t, err)

		dto, err := service.CreateQueryInQueryHistory(t.Context(), signedInUser, CreateQueryInQueryHistoryCommand{
			DatasourceUID: testDsUID1,
			Queries:       queries,
		})
		require.NoError(t, err)
		require.NotEmpty(t, dto.UID)

		var historyCount, detailsCount int64
		err = sqlStore.WithDbSession(t.Context(), func(session *db.Session) error {
			var countErr error
			historyCount, countErr = session.Table("query_history").Where("uid = ?", dto.UID).Count(QueryHistory{})
			if countErr != nil {
				return countErr
			}
			detailsCount, countErr = session.Table("query_history_details").Where("query_history_item_uid = ?", dto.UID).Count(QueryHistoryDetails{})
			return countErr
		})
		require.NoError(t, err)
		require.Equal(t, int64(1), historyCount)
		require.Equal(t, int64(2), detailsCount)
	})
}
