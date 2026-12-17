package orgimpl

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/configprovider"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/db/dbtest"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/dashboards/dashboardpreferences/dashboardpreferencestest"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/org/orgdelete"
	"github.com/grafana/grafana/pkg/services/quota/quotaimpl"
	"github.com/grafana/grafana/pkg/services/searchusers/sortopts"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/services/sqlstore/migrator"
	"github.com/grafana/grafana/pkg/services/supportbundles/supportbundlestest"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/services/user/userimpl"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/tests/testsuite"
	"github.com/grafana/grafana/pkg/util/testutil"
	"github.com/grafana/grafana/pkg/util/xorm"
	"github.com/grafana/grafana/pkg/util/xorm/core"
)

func TestMain(m *testing.M) {
	testsuite.Run(m)
}

var registerOrgSQLMockXormDriverOnce sync.Once

type orgSQLMockXormDriver struct{}

func (orgSQLMockXormDriver) Parse(string, string) (*core.Uri, error) {
	return &core.Uri{DbType: core.SQLITE}, nil
}

type sqlmockOrgDB struct {
	dbtest.FakeDB
	engine *xorm.Engine
}

func (d *sqlmockOrgDB) WithDbSession(_ context.Context, callback sqlstore.DBTransactionFunc) error {
	return d.withSession(callback)
}

func (d *sqlmockOrgDB) WithTransactionalDbSession(_ context.Context, callback sqlstore.DBTransactionFunc) error {
	return d.withSession(callback)
}

func (d *sqlmockOrgDB) withSession(callback sqlstore.DBTransactionFunc) error {
	sess := &sqlstore.DBSession{Session: d.engine.NewSession()}
	defer sess.Close()
	return callback(sess)
}

func (d *sqlmockOrgDB) GetDBType() core.DbType {
	return core.SQLITE
}

func (d *sqlmockOrgDB) GetDialect() migrator.Dialect {
	return migrator.NewSQLite3Dialect()
}

func (d *sqlmockOrgDB) Quote(value string) string {
	return d.engine.Quote(value)
}

func TestStoreUsesProviderTables(t *testing.T) {
	registerOrgSQLMockXormDriverOnce.Do(func() {
		if core.QueryDriver("sqlmock") == nil {
			core.RegisterDriver("sqlmock", orgSQLMockXormDriver{})
		}
	})

	dsn := "orgimpl-store"
	mockDB, mock, err := sqlmock.NewWithDSN(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = mockDB.Close() })

	engine, err := xorm.NewEngine("sqlmock", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = engine.Close() })

	legacyDB := &sqlmockOrgDB{engine: engine}
	type contextKey struct{}
	ctx := context.WithValue(t.Context(), contextKey{}, "provider context")
	calls := 0
	tables := make([]string, 0, 2)
	provider := func(gotCtx context.Context) (*legacysql.LegacyDatabaseHelper, error) {
		require.Equal(t, "provider context", gotCtx.Value(contextKey{}))
		calls++
		return &legacysql.LegacyDatabaseHelper{
			DB: legacyDB,
			Table: func(name string) string {
				tables = append(tables, name)
				return "test_schema." + name
			},
		}, nil
	}
	store := &sqlStore{sql: provider, log: log.NewNopLogger()}

	mock.ExpectQuery(regexp.QuoteMeta("FROM `test_schema`.`org`")).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(int64(42)))
	_, err = store.Get(ctx, 42)
	require.NoError(t, err)

	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "test_schema"."org_user"
WHERE "user_id" = ?`)).
		WithArgs(int64(42)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, store.DeleteUserFromAll(ctx, 42))

	require.Equal(t, 2, calls)
	require.Equal(t, []string{"org", "org_user"}, tables)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestIntegrationOrgDeleteRenderers(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	type deleteRecord struct {
		OrgID  int64  `xorm:"org_id"`
		Marker string `xorm:"marker"`
	}

	dbStore := db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	store := &sqlStore{sql: legacysql.NewDatabaseProvider(dbStore), log: log.NewNopLogger()}
	err := dbStore.WithDbSession(t.Context(), func(sess *db.Session) error {
		if _, err := sess.Exec("DROP TABLE IF EXISTS org_delete_renderer_test"); err != nil {
			return err
		}
		_, err := sess.Exec("CREATE TABLE org_delete_renderer_test (org_id INTEGER, marker TEXT)")
		return err
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		err := dbStore.WithDbSession(context.WithoutCancel(t.Context()), func(sess *db.Session) error {
			_, err := sess.Exec("DROP TABLE IF EXISTS org_delete_renderer_test")
			return err
		})
		require.NoError(t, err)
	})

	created := &org.Org{Name: "delete-renderer-test", Created: time.Now(), Updated: time.Now()}
	_, err = store.Insert(t.Context(), created)
	require.NoError(t, err)

	deletionService := &DeletionService{store: store}
	deletionService.RegisterDelete(func(dbHelper *legacysql.LegacyDatabaseHelper, orgID int64) (orgdelete.Query, error) {
		return orgdelete.Query{
			SQL:  "INSERT INTO " + quoteTable(dbHelper, "org_delete_renderer_test") + " (org_id, marker) VALUES (?, ?)",
			Args: []any{orgID, "rendered"},
		}, nil
	})

	require.NoError(t, store.Delete(t.Context(), &org.DeleteOrgCommand{ID: created.ID}))

	var records []deleteRecord
	err = dbStore.WithDbSession(t.Context(), func(sess *db.Session) error {
		return sess.Table("org_delete_renderer_test").Find(&records)
	})
	require.NoError(t, err)
	require.Equal(t, []deleteRecord{{OrgID: created.ID, Marker: "rendered"}}, records)
}

func TestIntegrationOrgDataAccess(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	ss := db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	orgStore := sqlStore{
		sql: legacysql.NewDatabaseProvider(ss),
		log: log.NewNopLogger(),
	}

	t.Run("org not found", func(t *testing.T) {
		_, err := orgStore.Get(t.Context(), 1)
		require.Error(t, err, org.ErrOrgNotFound)
	})

	t.Run("org inserted", func(t *testing.T) {
		_, err := orgStore.Insert(t.Context(), &org.Org{
			Version: 1,
			Name:    "test1",
			Created: time.Now(),
			Updated: time.Now(),
		})
		require.NoError(t, err)
	})

	t.Run("insert with org name taken", func(t *testing.T) {
		_, err := orgStore.Insert(t.Context(), &org.Org{
			Version: 1,
			Name:    "test1",
			Created: time.Now(),
			Updated: time.Now(),
		})
		require.Error(t, err, org.ErrOrgNameTaken)
	})

	t.Run("org inserted with next available org ID", func(t *testing.T) {
		orgID, err := orgStore.Insert(t.Context(), &org.Org{
			ID:      55,
			Version: 1,
			Name:    "test2",
			Created: time.Now(),
			Updated: time.Now(),
		})
		require.NoError(t, err)
		_, err = orgStore.Get(t.Context(), orgID)
		require.NoError(t, err)
	})

	t.Run("update with org name taken", func(t *testing.T) {
		err := orgStore.Update(t.Context(), &org.UpdateOrgCommand{
			OrgId: 55,
			Name:  "test1",
		})
		require.Error(t, err, org.ErrOrgNameTaken)
	})

	t.Run("delete by user", func(t *testing.T) {
		err := orgStore.DeleteUserFromAll(t.Context(), 1)
		require.NoError(t, err)
	})

	t.Run("Update org address", func(t *testing.T) {
		// make sure ac2 has no org
		ac2 := &org.Org{ID: 21, Name: "name", Version: 1, Created: time.Now(), Updated: time.Now()}
		_, err := orgStore.Insert(t.Context(), ac2)
		require.NoError(t, err)
		err = orgStore.UpdateAddress(t.Context(), &org.UpdateOrgAddressCommand{
			OrgID: ac2.ID,
			Address: org.Address{
				Address1: "address1",
				Address2: "address2",
				City:     "city",
				ZipCode:  "zip",
				State:    "state",
				Country:  "country",
			},
		})
		require.NoError(t, err)
		orga, err := orgStore.Get(t.Context(), ac2.ID)
		require.NoError(t, err)
		require.Equal(t, "address1", orga.Address1)
	})

	t.Run("Removing org", func(t *testing.T) {
		// make sure ac2 has no org
		ac2 := &org.Org{ID: 22, Name: "ac2", Version: 1, Created: time.Now(), Updated: time.Now()}
		orgId, err := orgStore.Insert(t.Context(), ac2)
		require.NoError(t, err)
		t.Logf("remove: %d\n", orgId)

		err = orgStore.Delete(t.Context(), &org.DeleteOrgCommand{ID: ac2.ID})
		require.NoError(t, err)

		// TODO: this part of the test will be added when we move RemoveOrgUser to org store
		// "Removing user from org should delete user completely if in no other org"
		// // remove ac2 user from ac1 org
		// remCmd := models.RemoveOrgUserCommand{OrgId: ac1.OrgID, UserId: ac2.ID, ShouldDeleteOrphanedUser: true}
		// err = orgStore.RemoveOrgUser(context.Background(), &remCmd)
		// require.NoError(t, err)
		// require.True(t, remCmd.UserWasDeleted)

		// err = orgStore.GetSignedInUser(context.Background(), &models.GetSignedInUserQuery{UserId: ac2.ID})
		// require.Equal(t, err, user.ErrUserNotFound)
	})

	t.Run("Given we have organizations, we can query them by IDs", func(t *testing.T) {
		var err error
		var cmd *org.CreateOrgCommand
		ids := []int64{}

		for i := 1; i < 4; i++ {
			cmd = &org.CreateOrgCommand{Name: fmt.Sprint("Org #", i)}
			result, err := orgStore.CreateWithMember(t.Context(), cmd)
			require.NoError(t, err)

			ids = append(ids, result.ID)
		}

		query := &org.SearchOrgsQuery{IDs: ids}
		result, err := orgStore.Search(t.Context(), query)
		require.NoError(t, err)
		assert.Equal(t, 3, len(result))
	})

	t.Run("Given we have organizations, we can limit and paginate search", func(t *testing.T) {
		ss = db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
		for i := 1; i < 4; i++ {
			cmd := &org.CreateOrgCommand{Name: fmt.Sprint("Orga #", i)}
			_, err := orgStore.CreateWithMember(t.Context(), cmd)
			require.NoError(t, err)
		}

		t.Run("Should be able to search with defaults", func(t *testing.T) {
			query := &org.SearchOrgsQuery{}
			result, err := orgStore.Search(t.Context(), query)

			require.NoError(t, err)
			assert.Equal(t, 3, len(result))
		})

		t.Run("Should be able to limit search", func(t *testing.T) {
			query := &org.SearchOrgsQuery{Limit: 1}
			result, err := orgStore.Search(t.Context(), query)

			require.NoError(t, err)
			assert.Equal(t, 1, len(result))
		})

		t.Run("Should be able to limit and paginate search", func(t *testing.T) {
			query := &org.SearchOrgsQuery{Limit: 2, Page: 1}
			result, err := orgStore.Search(t.Context(), query)

			require.NoError(t, err)
			assert.Equal(t, 1, len(result))
		})

		t.Run("Get org by ID", func(t *testing.T) {
			query := &org.GetOrgByIDQuery{ID: 1}
			result, err := orgStore.GetByID(t.Context(), query)

			require.NoError(t, err)
			assert.Equal(t, "Orga #1", result.Name)
		})

		t.Run("Get org by handler name", func(t *testing.T) {
			query := &org.GetOrgByNameQuery{Name: "Orga #1"}
			result, err := orgStore.GetByName(t.Context(), query)

			require.NoError(t, err)
			assert.Equal(t, int64(1), result.ID)
		})
	})

	t.Run("Testing Account DB Access", func(t *testing.T) {
		ss := db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
		orgStore = sqlStore{
			sql: legacysql.NewDatabaseProvider(ss),
		}
		ids := []int64{}

		for i := 1; i < 4; i++ {
			cmd := &org.CreateOrgCommand{Name: fmt.Sprint("Org #", i)}
			res, err := orgStore.CreateWithMember(t.Context(), cmd)
			require.NoError(t, err)
			ids = append(ids, res.ID)
		}

		t.Run("Given we have organizations, we can query them by IDs", func(t *testing.T) {
			query := &org.SearchOrgsQuery{IDs: ids}
			queryResult, err := orgStore.Search(t.Context(), query)

			require.NoError(t, err)
			require.Equal(t, len(queryResult), 3)
		})

		t.Run("Should be able to search with defaults", func(t *testing.T) {
			query := &org.SearchOrgsQuery{}
			queryResult, err := orgStore.Search(t.Context(), query)

			require.NoError(t, err)
			require.Equal(t, len(queryResult), 3)
		})

		t.Run("Should be able to limit search", func(t *testing.T) {
			query := &org.SearchOrgsQuery{Limit: 1}
			queryResult, err := orgStore.Search(t.Context(), query)

			require.NoError(t, err)
			require.Equal(t, len(queryResult), 1)
		})

		t.Run("Should be able to limit and paginate search", func(t *testing.T) {
			query := &org.SearchOrgsQuery{Limit: 2, Page: 1}
			queryResult, err := orgStore.Search(t.Context(), query)

			require.NoError(t, err)
			require.Equal(t, len(queryResult), 1)
		})
	})
}

func TestIntegrationOrgUserDataAccess(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	ss := db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	orgUserStore := sqlStore{
		sql: legacysql.NewDatabaseProvider(ss),
		log: log.NewNopLogger(),
	}

	t.Run("org user inserted", func(t *testing.T) {
		_, err := orgUserStore.InsertOrgUser(t.Context(), &org.OrgUser{
			ID:      1,
			OrgID:   1,
			UserID:  1,
			Created: time.Now(),
			Updated: time.Now(),
		})
		require.NoError(t, err)
	})

	t.Run("delete by user", func(t *testing.T) {
		err := orgUserStore.DeleteUserFromAll(t.Context(), 1)
		require.NoError(t, err)
	})

	// TODO: these test will be added when store will be CRUD
	// t.Run("Given single org mode", func(t *testing.T) {
	// 	sqlStore.Cfg.AutoAssignOrg = true
	// 	sqlStore.Cfg.AutoAssignOrgId = 1
	// 	sqlStore.Cfg.AutoAssignOrgRole = "Viewer"

	// 	t.Run("Users should be added to default organization", func(t *testing.T) {
	// 		ac1cmd := user.CreateUserCommand{Login: "ac1", Email: "ac1@test.com", Name: "ac1 name"}
	// 		ac2cmd := user.CreateUserCommand{Login: "ac2", Email: "ac2@test.com", Name: "ac2 name"}

	// 		ac1, err := sqlStore.CreateUser(context.Background(), ac1cmd)
	// 		require.NoError(t, err)
	// 		ac2, err := sqlStore.CreateUser(context.Background(), ac2cmd)
	// 		require.NoError(t, err)

	// 		q1 := models.GetUserOrgListQuery{UserId: ac1.ID}
	// 		q2 := models.GetUserOrgListQuery{UserId: ac2.ID}
	// 		err = sqlStore.GetUserOrgList(context.Background(), &q1)
	// 		require.NoError(t, err)
	// 		err = sqlStore.GetUserOrgList(context.Background(), &q2)
	// 		require.NoError(t, err)

	// 		require.Equal(t, q1.Result[0].OrgId, q2.Result[0].OrgId)
	// 		require.Equal(t, string(q1.Result[0].Role), "Viewer")
	// 	})
	// })

	// t.Run("Can get user organizations", func(t *testing.T) {
	// 	query := models.GetUserOrgListQuery{UserId: ac2.ID}
	// 	err := sqlStore.GetUserOrgList(context.Background(), &query)

	// 	require.NoError(t, err)
	// 	require.Equal(t, len(query.Result), 2)
	// })

	t.Run("Update org users", func(t *testing.T) {
		_, err := orgUserStore.InsertOrgUser(t.Context(), &org.OrgUser{
			ID:      1,
			OrgID:   1,
			UserID:  1,
			Created: time.Now(),
			Updated: time.Now(),
		})
		require.NoError(t, err)

		cmd := &org.UpdateOrgUserCommand{
			Role:   org.RoleAdmin,
			UserID: 1,
			OrgID:  1,
		}
		err = orgUserStore.UpdateOrgUser(t.Context(), cmd)
		require.NoError(t, err)
	})
	t.Run("GetOrgUsers and UpdateOrgUsers", func(t *testing.T) {
		ss, cfg := db.InitTestDBWithCfg(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
		_, usrSvc := createOrgAndUserSvc(t, ss, cfg)
		ac1cmd := &user.CreateUserCommand{Login: "ac1", Email: "ac1@test.com", Name: "ac1 name"}
		ac2cmd := &user.CreateUserCommand{Login: "ac2", Email: "ac2@test.com", Name: "ac2 name"}
		ac1, err := usrSvc.Create(t.Context(), ac1cmd)
		require.NoError(t, err)
		ac2, err := usrSvc.Create(t.Context(), ac2cmd)
		require.NoError(t, err)
		cmd := org.AddOrgUserCommand{
			OrgID:  ac1.OrgID,
			UserID: ac2.ID,
			Role:   org.RoleViewer,
		}

		err = orgUserStore.AddOrgUser(t.Context(), &cmd)
		require.NoError(t, err)

		t.Run("Can update org user role", func(t *testing.T) {
			updateCmd := org.UpdateOrgUserCommand{OrgID: ac1.OrgID, UserID: ac2.ID, Role: org.RoleAdmin}
			err = orgUserStore.UpdateOrgUser(t.Context(), &updateCmd)
			require.NoError(t, err)

			orgUsersQuery := org.SearchOrgUsersQuery{
				OrgID: ac1.OrgID,
				User: &user.SignedInUser{
					OrgID:       ac1.OrgID,
					Permissions: map[int64]map[string][]string{ac1.OrgID: {accesscontrol.ActionOrgUsersRead: {accesscontrol.ScopeUsersAll}}},
				},
			}
			result, err := orgUserStore.SearchOrgUsers(t.Context(), &orgUsersQuery)
			require.NoError(t, err)

			require.EqualValues(t, result.OrgUsers[1].Role, org.RoleAdmin)
		})
		t.Run("Can get organization users", func(t *testing.T) {
			query := org.SearchOrgUsersQuery{
				OrgID: ac1.OrgID,
				User: &user.SignedInUser{
					OrgID:       ac1.OrgID,
					Permissions: map[int64]map[string][]string{ac1.OrgID: {accesscontrol.ActionOrgUsersRead: {accesscontrol.ScopeUsersAll}}},
				},
			}
			result, err := orgUserStore.SearchOrgUsers(t.Context(), &query)

			require.NoError(t, err)
			require.Equal(t, len(result.OrgUsers), 2)
			require.Equal(t, result.OrgUsers[0].Role, "Admin")
		})

		t.Run("Can filter organization users by exact UID", func(t *testing.T) {
			for _, uid := range []string{ac2.UID, "missing-uid"} {
				query := org.SearchOrgUsersQuery{
					OrgID: ac1.OrgID, UserUID: uid, Limit: 10, Page: 1,
					User: &user.SignedInUser{
						OrgID:       ac1.OrgID,
						Permissions: map[int64]map[string][]string{ac1.OrgID: {accesscontrol.ActionOrgUsersRead: {accesscontrol.ScopeUsersAll}}},
					},
				}
				result, err := orgUserStore.SearchOrgUsers(t.Context(), &query)
				require.NoError(t, err)
				if uid == ac2.UID {
					require.Len(t, result.OrgUsers, 1)
					require.Equal(t, ac2.ID, result.OrgUsers[0].UserID)
					require.Equal(t, int64(1), result.TotalCount)
				} else {
					require.Empty(t, result.OrgUsers)
					require.Zero(t, result.TotalCount)
				}
			}
		})

		t.Run("Can get organization users with query", func(t *testing.T) {
			query := org.SearchOrgUsersQuery{
				OrgID: ac1.OrgID,
				Query: "AC1", // Use different-case to test case-insensitive search
				User: &user.SignedInUser{
					OrgID:       ac1.OrgID,
					Permissions: map[int64]map[string][]string{ac1.OrgID: {accesscontrol.ActionOrgUsersRead: {accesscontrol.ScopeUsersAll}}},
				},
			}
			result, err := orgUserStore.SearchOrgUsers(t.Context(), &query)

			require.NoError(t, err)
			require.Equal(t, len(result.OrgUsers), 1)
			require.Equal(t, result.OrgUsers[0].Email, ac1.Email)
		})
		t.Run("Can get organization users with query and limit", func(t *testing.T) {
			query := org.SearchOrgUsersQuery{
				OrgID: ac1.OrgID,
				Query: "aC", // Use mixed-case to test case-insensitive search
				Limit: 1,
				User: &user.SignedInUser{
					OrgID:       ac1.OrgID,
					Permissions: map[int64]map[string][]string{ac1.OrgID: {accesscontrol.ActionOrgUsersRead: {accesscontrol.ScopeUsersAll}}},
				},
			}
			result, err := orgUserStore.SearchOrgUsers(t.Context(), &query)

			require.NoError(t, err)
			require.Equal(t, len(result.OrgUsers), 1)
			require.Equal(t, result.OrgUsers[0].Email, ac1.Email)
		})
		t.Run("Can get organization users with custom ordering login-asc", func(t *testing.T) {
			sortOpts, err := sortopts.ParseSortQueryParam("login-asc,email-asc")
			require.NoError(t, err)
			query := org.SearchOrgUsersQuery{
				OrgID:    ac1.OrgID,
				SortOpts: sortOpts,
				User: &user.SignedInUser{
					OrgID:       ac1.OrgID,
					Permissions: map[int64]map[string][]string{ac1.OrgID: {accesscontrol.ActionOrgUsersRead: {accesscontrol.ScopeUsersAll}}},
				},
			}
			result, err := orgUserStore.SearchOrgUsers(t.Context(), &query)

			require.NoError(t, err)
			require.Equal(t, len(result.OrgUsers), 2)
			require.Equal(t, result.OrgUsers[0].Email, ac1.Email)
			require.Equal(t, result.OrgUsers[1].Email, ac2.Email)
		})
		t.Run("Can get organization users with custom ordering login-desc", func(t *testing.T) {
			sortOpts, err := sortopts.ParseSortQueryParam("login-desc,email-asc")
			require.NoError(t, err)
			query := org.SearchOrgUsersQuery{
				OrgID:    ac1.OrgID,
				SortOpts: sortOpts,
				User: &user.SignedInUser{
					OrgID:       ac1.OrgID,
					Permissions: map[int64]map[string][]string{ac1.OrgID: {accesscontrol.ActionOrgUsersRead: {accesscontrol.ScopeUsersAll}}},
				},
			}
			result, err := orgUserStore.SearchOrgUsers(t.Context(), &query)

			require.NoError(t, err)
			require.Equal(t, len(result.OrgUsers), 2)
			require.Equal(t, result.OrgUsers[0].Email, ac2.Email)
			require.Equal(t, result.OrgUsers[1].Email, ac1.Email)
		})
		t.Run("Cannot update role so no one is admin user", func(t *testing.T) {
			remCmd := org.RemoveOrgUserCommand{OrgID: ac1.OrgID, UserID: ac2.ID, ShouldDeleteOrphanedUser: true}
			err := orgUserStore.RemoveOrgUser(t.Context(), &remCmd)
			require.NoError(t, err)
			cmd := org.UpdateOrgUserCommand{OrgID: ac1.OrgID, UserID: ac1.ID, Role: org.RoleViewer}
			err = orgUserStore.UpdateOrgUser(t.Context(), &cmd)
			require.Equal(t, org.ErrLastOrgAdmin, err)
		})

		t.Run("Removing user from org should delete user completely if in no other org", func(t *testing.T) {
			// make sure ac2 has no org
			err := orgUserStore.Delete(t.Context(), &org.DeleteOrgCommand{ID: ac2.OrgID})
			require.NoError(t, err)

			// make sure ac2 is in ac1 org
			cmd := org.AddOrgUserCommand{
				OrgID:  ac1.OrgID,
				UserID: ac2.ID,
				Role:   org.RoleViewer,
			}
			err = orgUserStore.AddOrgUser(t.Context(), &cmd)
			require.NoError(t, err)

			// remove ac2 user from ac1 org
			remCmd := org.RemoveOrgUserCommand{OrgID: ac1.OrgID, UserID: ac2.ID, ShouldDeleteOrphanedUser: true}
			err = orgUserStore.RemoveOrgUser(t.Context(), &remCmd)
			require.NoError(t, err)
			require.True(t, remCmd.UserWasDeleted)
		})

		t.Run("Cannot delete last admin org user", func(t *testing.T) {
			cmd := org.RemoveOrgUserCommand{OrgID: ac1.OrgID, UserID: ac1.ID}
			err := orgUserStore.RemoveOrgUser(t.Context(), &cmd)
			require.Equal(t, err, org.ErrLastOrgAdmin)
		})
	})

	t.Run("SearchOrgUsersByEmails", func(t *testing.T) {
		ss, cfg := db.InitTestDBWithCfg(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
		_, usrSvc := createOrgAndUserSvc(t, ss, cfg)

		ac1, err := usrSvc.Create(t.Context(), &user.CreateUserCommand{Login: "ac1", Email: "ac1@test.com", Name: "ac1 name"})
		require.NoError(t, err)
		ac2, err := usrSvc.Create(t.Context(), &user.CreateUserCommand{Login: "ac2", Email: "ac2@test.com", Name: "ac2 name"})
		require.NoError(t, err)
		ac3, err := usrSvc.Create(t.Context(), &user.CreateUserCommand{Login: "ac3", Email: "ac3@test.com", Name: "ac3 name"})
		require.NoError(t, err)

		// ac1 is already in its own org; add ac2 to that same org, leave ac3 out
		err = orgUserStore.AddOrgUser(t.Context(), &org.AddOrgUserCommand{
			OrgID: ac1.OrgID, UserID: ac2.ID, Role: org.RoleViewer,
		})
		require.NoError(t, err)

		store := sqlStore{sql: legacysql.NewDatabaseProvider(ss), log: log.NewNopLogger()}

		t.Run("returns matched members", func(t *testing.T) {
			result, err := store.SearchOrgUsersByEmails(t.Context(), &org.SearchOrgUsersByEmailsQuery{
				OrgID:  ac1.OrgID,
				Emails: []string{ac1.Email, ac2.Email},
			})
			require.NoError(t, err)
			require.Len(t, result, 2)
			emails := []string{result[0].Email, result[1].Email}
			require.ElementsMatch(t, emails, []string{ac1.Email, ac2.Email})
		})

		t.Run("excludes non-members even when email is listed", func(t *testing.T) {
			result, err := store.SearchOrgUsersByEmails(t.Context(), &org.SearchOrgUsersByEmailsQuery{
				OrgID:  ac1.OrgID,
				Emails: []string{ac1.Email, ac3.Email},
			})
			require.NoError(t, err)
			require.Len(t, result, 1)
			require.Equal(t, ac1.Email, result[0].Email)
		})

		t.Run("returns empty slice for empty email list", func(t *testing.T) {
			result, err := store.SearchOrgUsersByEmails(t.Context(), &org.SearchOrgUsersByEmailsQuery{
				OrgID:  ac1.OrgID,
				Emails: []string{},
			})
			require.NoError(t, err)
			require.Empty(t, result)
		})

		t.Run("returns empty slice when no email matches", func(t *testing.T) {
			result, err := store.SearchOrgUsersByEmails(t.Context(), &org.SearchOrgUsersByEmailsQuery{
				OrgID:  ac1.OrgID,
				Emails: []string{"nobody@test.com"},
			})
			require.NoError(t, err)
			require.Empty(t, result)
		})

		t.Run("excludes hidden users when ExcludeHiddenUsers is set", func(t *testing.T) {
			storeWithHidden := sqlStore{
				sql: legacysql.NewDatabaseProvider(ss),
				log: log.NewNopLogger(),
				cfg: &setting.Cfg{HiddenUsers: map[string]struct{}{ac2.Login: {}}},
			}
			result, err := storeWithHidden.SearchOrgUsersByEmails(t.Context(), &org.SearchOrgUsersByEmailsQuery{
				OrgID:              ac1.OrgID,
				Emails:             []string{ac1.Email, ac2.Email},
				ExcludeHiddenUsers: true,
			})
			require.NoError(t, err)
			require.Len(t, result, 1)
			require.Equal(t, ac1.Email, result[0].Email)
		})

		t.Run("excludes service accounts", func(t *testing.T) {
			sa, err := usrSvc.Create(t.Context(), &user.CreateUserCommand{
				Login:            "sa1",
				Email:            "sa1@test.com",
				Name:             "sa1 name",
				IsServiceAccount: true,
				SkipOrgSetup:     true,
			})
			require.NoError(t, err)
			err = orgUserStore.AddOrgUser(t.Context(), &org.AddOrgUserCommand{
				OrgID: ac1.OrgID, UserID: sa.ID, Role: org.RoleViewer, AllowAddingServiceAccount: true,
			})
			require.NoError(t, err)

			result, err := store.SearchOrgUsersByEmails(t.Context(), &org.SearchOrgUsersByEmailsQuery{
				OrgID:  ac1.OrgID,
				Emails: []string{ac1.Email, sa.Email},
			})
			require.NoError(t, err)
			require.Len(t, result, 1)
			require.Equal(t, ac1.Email, result[0].Email)
		})

		t.Run("matches emails case-insensitively", func(t *testing.T) {
			result, err := store.SearchOrgUsersByEmails(t.Context(), &org.SearchOrgUsersByEmailsQuery{
				OrgID:  ac1.OrgID,
				Emails: []string{"AC1@TEST.COM", "AC2@TEST.COM"},
			})
			require.NoError(t, err)
			require.Len(t, result, 2)
			emails := []string{result[0].Email, result[1].Email}
			require.ElementsMatch(t, emails, []string{ac1.Email, ac2.Email})
		})

		t.Run("returns hidden users when ExcludeHiddenUsers is false", func(t *testing.T) {
			storeWithHidden := sqlStore{
				sql: legacysql.NewDatabaseProvider(ss),
				log: log.NewNopLogger(),
				cfg: &setting.Cfg{HiddenUsers: map[string]struct{}{ac2.Login: {}}},
			}
			result, err := storeWithHidden.SearchOrgUsersByEmails(t.Context(), &org.SearchOrgUsersByEmailsQuery{
				OrgID:  ac1.OrgID,
				Emails: []string{ac1.Email, ac2.Email},
			})
			require.NoError(t, err)
			require.Len(t, result, 2)
		})
	})

	t.Run("Given single org and 2 users inserted", func(t *testing.T) {
		ss, cfg := db.InitTestDBWithCfg(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
		cfg.AutoAssignOrg = true
		cfg.AutoAssignOrgId = 1
		cfg.AutoAssignOrgRole = "Viewer"

		orgSvc, usrSvc := createOrgAndUserSvc(t, ss, cfg)

		testUser := &user.SignedInUser{
			Permissions: map[int64]map[string][]string{
				1: {accesscontrol.ActionOrgUsersRead: []string{accesscontrol.ScopeUsersAll}},
			},
		}

		o, err := orgSvc.CreateWithMember(t.Context(), &org.CreateOrgCommand{Name: "test org"})
		require.NoError(t, err)

		ac1cmd := &user.CreateUserCommand{Login: "ac1", Email: "ac1@test.com", Name: "ac1 name", OrgID: o.ID}
		ac2cmd := &user.CreateUserCommand{Login: "ac2", Email: "ac2@test.com", Name: "ac2 name", OrgID: o.ID}

		ac1, err := usrSvc.Create(t.Context(), ac1cmd)
		require.NoError(t, err)
		testUser.OrgID = ac1.OrgID
		require.Equal(t, int64(1), ac1.OrgID)
		require.NoError(t, err)

		ac2, err := usrSvc.Create(t.Context(), ac2cmd)
		require.Equal(t, int64(1), ac2.OrgID)
		require.NoError(t, err)

		t.Run("Can get organization users paginated with query", func(t *testing.T) {
			query := org.SearchOrgUsersQuery{
				OrgID: ac1.OrgID,
				Page:  1,
				User:  testUser,
			}
			result, err := orgUserStore.SearchOrgUsers(t.Context(), &query)
			require.NoError(t, err)
			require.Equal(t, 2, len(result.OrgUsers))
		})

		t.Run("Can get organization users paginated and limited", func(t *testing.T) {
			query := org.SearchOrgUsersQuery{
				OrgID: ac1.OrgID,
				Limit: 1,
				Page:  1,
				User:  testUser,
			}
			result, err := orgUserStore.SearchOrgUsers(t.Context(), &query)
			require.NoError(t, err)
			require.Equal(t, 1, len(result.OrgUsers))
		})
	})
}

// This test will be refactore after the CRUD store  refactor
func TestIntegrationSQLStore_AddOrgUser(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	store, cfg := db.InitTestDBWithCfg(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	defer func() {
		cfg.AutoAssignOrg, cfg.AutoAssignOrgId, cfg.AutoAssignOrgRole = false, 0, ""
	}()
	cfg.AutoAssignOrg = true
	cfg.AutoAssignOrgId = 1
	cfg.AutoAssignOrgRole = "Viewer"
	orgUserStore := sqlStore{
		sql: legacysql.NewDatabaseProvider(store),
		log: log.NewNopLogger(),
	}
	orgSvc, usrSvc := createOrgAndUserSvc(t, store, cfg)

	o, err := orgSvc.CreateWithMember(t.Context(), &org.CreateOrgCommand{Name: "test org"})
	require.NoError(t, err)

	// create org and admin
	u, err := usrSvc.Create(t.Context(), &user.CreateUserCommand{
		Login: "admin",
		OrgID: o.ID,
	})
	require.NoError(t, err)

	// create a service account with no org
	sa, err := usrSvc.Create(t.Context(), &user.CreateUserCommand{
		Login:            "sa-no-org",
		IsServiceAccount: true,
		SkipOrgSetup:     true,
	})
	require.NoError(t, err)
	require.Equal(t, int64(-1), sa.OrgID)

	// assign the sa to the org but without the override. should fail
	err = orgUserStore.AddOrgUser(t.Context(), &org.AddOrgUserCommand{
		Role:   "Viewer",
		OrgID:  u.OrgID,
		UserID: sa.ID,
	})
	require.Error(t, err)

	// assign the sa to the org with the override. should succeed
	err = orgUserStore.AddOrgUser(t.Context(), &org.AddOrgUserCommand{
		Role:                      "Viewer",
		OrgID:                     u.OrgID,
		UserID:                    sa.ID,
		AllowAddingServiceAccount: true,
	})

	require.NoError(t, err)

	// assert the org has been correctly set
	saFound := new(user.User)
	err = store.WithDbSession(t.Context(), func(sess *db.Session) error {
		has, err := sess.ID(sa.ID).Get(saFound)
		if err != nil {
			return err
		} else if !has {
			return user.ErrUserNotFound
		}
		return nil
	})

	require.NoError(t, err)
	require.Equal(t, saFound.OrgID, u.OrgID)
}

func TestIntegration_SQLStore_GetOrgUsers(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	store, cfg := db.InitTestDBWithCfg(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	orgUserStore := sqlStore{
		sql: legacysql.NewDatabaseProvider(store),
		log: log.NewNopLogger(),
	}
	cfg.IsEnterprise = true
	defer func() {
		cfg.IsEnterprise = false
	}()

	orgSvc, userSvc := createOrgAndUserSvc(t, store, cfg)

	o, err := orgSvc.CreateWithMember(t.Context(), &org.CreateOrgCommand{Name: "test org"})
	require.NoError(t, err)

	seedOrgUsers(t, &orgUserStore, 10, userSvc, o.ID)

	tests := []struct {
		desc             string
		query            *org.SearchOrgUsersQuery
		expectedNumUsers int
	}{
		{
			desc: "should return all users",
			query: &org.SearchOrgUsersQuery{
				OrgID: o.ID,
				User: &user.SignedInUser{
					OrgID:       o.ID,
					Permissions: map[int64]map[string][]string{1: {accesscontrol.ActionOrgUsersRead: {accesscontrol.ScopeUsersAll}}},
				},
			},
			expectedNumUsers: 10,
		},
		{
			desc: "should return no users",
			query: &org.SearchOrgUsersQuery{
				OrgID: o.ID,
				User: &user.SignedInUser{
					OrgID:       o.ID,
					Permissions: map[int64]map[string][]string{1: {accesscontrol.ActionOrgUsersRead: {""}}},
				},
			},
			expectedNumUsers: 0,
		},
		{
			desc: "should return some users",
			query: &org.SearchOrgUsersQuery{
				OrgID: o.ID,
				User: &user.SignedInUser{
					OrgID: o.ID,
					Permissions: map[int64]map[string][]string{1: {accesscontrol.ActionOrgUsersRead: {
						"users:id:1",
						"users:id:5",
						"users:id:9",
					}}},
				},
			},
			expectedNumUsers: 3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			result, err := orgUserStore.SearchOrgUsers(t.Context(), tt.query)
			require.NoError(t, err)
			require.Len(t, result.OrgUsers, tt.expectedNumUsers)

			if !hasWildcardScope(tt.query.User, accesscontrol.ActionOrgUsersRead) {
				for _, u := range result.OrgUsers {
					assert.Contains(t, tt.query.User.GetPermissions()[accesscontrol.ActionOrgUsersRead], fmt.Sprintf("users:id:%d", u.UserID))
				}
			}
		})
	}
}

func seedOrgUsers(t *testing.T, orgUserStore store, numUsers int, usrSvc user.Service, orgID int64) {
	t.Helper()

	// Seed users
	for i := 1; i <= numUsers; i++ {
		user, err := usrSvc.Create(t.Context(), &user.CreateUserCommand{
			Login: fmt.Sprintf("user-%d", i),
		})
		require.NoError(t, err)

		role := org.RoleViewer
		if i == 1 {
			role = org.RoleAdmin
		}

		err = orgUserStore.AddOrgUser(t.Context(), &org.AddOrgUserCommand{
			Role:   role,
			OrgID:  orgID,
			UserID: user.ID,
		})
		require.NoError(t, err)
	}
}

func hasWildcardScope(user identity.Requester, action string) bool {
	for _, scope := range user.GetPermissions()[action] {
		if strings.HasSuffix(scope, ":*") {
			return true
		}
	}
	return false
}

func TestIntegration_SQLStore_GetOrgUsers_PopulatesCorrectly(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	// The millisecond part is not stored in the DB
	constNow := time.Date(2022, 8, 17, 20, 34, 58, 0, time.UTC)
	userimpl.MockTimeNow(constNow)
	defer userimpl.ResetTimeNow()

	store, cfg := db.InitTestDBWithCfg(t, sqlstore.InitTestDBOpt{}) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	orgUserStore := sqlStore{
		sql: legacysql.NewDatabaseProvider(store),
		log: log.NewNopLogger(),
	}
	_, usrSvc := createOrgAndUserSvc(t, store, cfg)

	id, err := orgUserStore.Insert(t.Context(),
		&org.Org{
			ID:      1,
			Created: constNow,
			Updated: constNow,
		})
	require.NoError(t, err)

	newUser, err := usrSvc.Create(t.Context(), &user.CreateUserCommand{
		Login:      "Viewer",
		Email:      "viewer@localhost",
		OrgID:      id,
		IsDisabled: true,
		Name:       "Viewer Localhost",
	})
	require.NoError(t, err)

	err = orgUserStore.AddOrgUser(t.Context(), &org.AddOrgUserCommand{
		Role:   "Viewer",
		OrgID:  1,
		UserID: newUser.ID,
	})
	require.NoError(t, err)

	query := &org.SearchOrgUsersQuery{
		OrgID:  1,
		UserID: newUser.ID,
		User: &user.SignedInUser{
			OrgID:       1,
			Permissions: map[int64]map[string][]string{1: {accesscontrol.ActionOrgUsersRead: {accesscontrol.ScopeUsersAll}}},
		},
	}
	result, err := orgUserStore.SearchOrgUsers(t.Context(), query)
	require.NoError(t, err)
	require.Len(t, result.OrgUsers, 1)

	actual := result.OrgUsers[0]
	assert.Equal(t, int64(1), actual.OrgID)
	assert.Equal(t, int64(1), actual.UserID)
	assert.Equal(t, "viewer@localhost", actual.Email)
	assert.Equal(t, "Viewer Localhost", actual.Name)
	assert.Equal(t, "viewer", actual.Login)
	assert.Equal(t, "Viewer", actual.Role)
	assert.Equal(t, constNow.AddDate(-10, 0, 0), actual.LastSeenAt)
	assert.Equal(t, constNow, actual.Created)
	assert.Equal(t, constNow, actual.Updated)
	assert.Equal(t, true, actual.IsDisabled)
}

func TestIntegration_SQLStore_SearchOrgUsers(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	store, cfg := db.InitTestDBWithCfg(t, sqlstore.InitTestDBOpt{}) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	orgUserStore := sqlStore{
		sql: legacysql.NewDatabaseProvider(store),
		log: log.NewNopLogger(),
		cfg: cfg,
	}

	orgSvc, userSvc := createOrgAndUserSvc(t, store, cfg)

	o, err := orgSvc.CreateWithMember(t.Context(), &org.CreateOrgCommand{Name: "test org"})
	require.NoError(t, err)

	seedOrgUsers(t, &orgUserStore, 10, userSvc, o.ID)

	user1, err := userSvc.GetByLogin(t.Context(), &user.GetUserByLoginQuery{LoginOrEmail: "user-1"})
	require.NoError(t, err)

	cfg.HiddenUsers = map[string]struct{}{
		"user-1": {},
		"user-2": {},
	}

	tests := []struct {
		desc             string
		query            *org.SearchOrgUsersQuery
		expectedNumUsers int
	}{
		{
			desc: "should return all users",
			query: &org.SearchOrgUsersQuery{
				OrgID: o.ID,
				User: &user.SignedInUser{
					OrgID:       o.ID,
					Permissions: map[int64]map[string][]string{o.ID: {accesscontrol.ActionOrgUsersRead: {accesscontrol.ScopeUsersAll}}},
				},
			},
			expectedNumUsers: 10,
		},
		{
			desc: "should return no users",
			query: &org.SearchOrgUsersQuery{
				OrgID: o.ID,
				User: &user.SignedInUser{
					OrgID:       o.ID,
					Permissions: map[int64]map[string][]string{o.ID: {accesscontrol.ActionOrgUsersRead: {""}}},
				},
			},
			expectedNumUsers: 0,
		},
		{
			desc: "should return some users",
			query: &org.SearchOrgUsersQuery{
				OrgID: o.ID,
				User: &user.SignedInUser{
					OrgID: o.ID,
					Permissions: map[int64]map[string][]string{o.ID: {accesscontrol.ActionOrgUsersRead: {
						"users:id:2",
						"users:id:5",
						"users:id:9",
					}}},
				},
			},
			expectedNumUsers: 3,
		},
		{
			desc: "should exclude hidden users when ExcludeHiddenUsers is true and user is nil",
			query: &org.SearchOrgUsersQuery{
				OrgID:                    o.ID,
				ExcludeHiddenUsers:       true,
				User:                     nil,
				DontEnforceAccessControl: true,
			},
			expectedNumUsers: 8,
		},
		{
			desc: "should not exclude hidden users when ExcludeHiddenUsers is true and user is Grafana Admin",
			query: &org.SearchOrgUsersQuery{
				OrgID:              o.ID,
				ExcludeHiddenUsers: true,
				User: &user.SignedInUser{
					OrgID:          o.ID,
					IsGrafanaAdmin: true,
					Permissions:    map[int64]map[string][]string{o.ID: {accesscontrol.ActionOrgUsersRead: {accesscontrol.ScopeUsersAll}}},
				},
			},
			expectedNumUsers: 10,
		},
		{
			desc: "should return all users if ExcludeHiddenUsers is false",
			query: &org.SearchOrgUsersQuery{
				OrgID:              o.ID,
				ExcludeHiddenUsers: false,
				User: &user.SignedInUser{
					OrgID:       o.ID,
					Permissions: map[int64]map[string][]string{o.ID: {accesscontrol.ActionOrgUsersRead: {accesscontrol.ScopeUsersAll}}},
				},
			},
			expectedNumUsers: 10,
		},
		{
			desc: "should include the hidden user when the request is made by the hidden user and ExcludeHiddenUsers is true",
			query: &org.SearchOrgUsersQuery{
				OrgID:              o.ID,
				ExcludeHiddenUsers: true,
				User: &user.SignedInUser{
					UserID:      user1.ID,
					Login:       user1.Login,
					OrgID:       o.ID,
					Permissions: map[int64]map[string][]string{o.ID: {accesscontrol.ActionOrgUsersRead: {accesscontrol.ScopeUsersAll}}},
				},
			},
			expectedNumUsers: 9,
		},
	}

	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			result, err := orgUserStore.SearchOrgUsers(t.Context(), tt.query)
			require.NoError(t, err)
			assert.Len(t, result.OrgUsers, tt.expectedNumUsers)

			// No pagination is applied, so TotalCount should equal to number of returned users
			assert.Equal(t, int64(tt.expectedNumUsers), result.TotalCount)

			if tt.query.User != nil && !hasWildcardScope(tt.query.User, accesscontrol.ActionOrgUsersRead) && !tt.query.User.GetIsGrafanaAdmin() {
				for _, u := range result.OrgUsers {
					assert.Contains(t, tt.query.User.GetPermissions()[accesscontrol.ActionOrgUsersRead], fmt.Sprintf("users:id:%d", u.UserID))
				}
			}
		})
	}

	t.Run("should paginate correctly when ExcludeHiddenUsers is true", func(t *testing.T) {
		query := &org.SearchOrgUsersQuery{
			OrgID:              o.ID,
			ExcludeHiddenUsers: true,
			User: &user.SignedInUser{
				OrgID:       o.ID,
				Permissions: map[int64]map[string][]string{o.ID: {accesscontrol.ActionOrgUsersRead: {accesscontrol.ScopeUsersAll}}},
			},
			Limit: 5,
			Page:  1,
		}
		result, err := orgUserStore.SearchOrgUsers(t.Context(), query)
		require.NoError(t, err)
		assert.Len(t, result.OrgUsers, 5)
		assert.Equal(t, int64(8), result.TotalCount)

		query.Page = 2
		result, err = orgUserStore.SearchOrgUsers(t.Context(), query)
		require.NoError(t, err)
		assert.Len(t, result.OrgUsers, 3)
		assert.Equal(t, int64(8), result.TotalCount)
	})

	t.Run("should return all users if HiddenUsers is empty", func(t *testing.T) {
		oldHiddenUsers := cfg.HiddenUsers
		cfg.HiddenUsers = make(map[string]struct{})
		defer func() { cfg.HiddenUsers = oldHiddenUsers }()

		query := &org.SearchOrgUsersQuery{
			OrgID:              o.ID,
			ExcludeHiddenUsers: true,
			User: &user.SignedInUser{
				OrgID:       o.ID,
				Permissions: map[int64]map[string][]string{o.ID: {accesscontrol.ActionOrgUsersRead: {accesscontrol.ScopeUsersAll}}},
			},
		}
		result, err := orgUserStore.SearchOrgUsers(t.Context(), query)
		require.NoError(t, err)
		assert.Len(t, result.OrgUsers, 10)
		assert.Equal(t, int64(10), result.TotalCount)
	})

	t.Run("should break display name ties by UID across pages", func(t *testing.T) {
		for i, fixture := range []struct{ uid, name string }{
			{"tie-z", "Name sorting A"},
			{"tie-a", "Name sorting A"},
			{"tie-m", "Name sorting A"},
			{"tie-b", "Name sorting B"},
		} {
			u, err := userSvc.Create(t.Context(), &user.CreateUserCommand{UID: fixture.uid, Login: fmt.Sprintf("name-sort-login-%d", i), Name: fixture.name})
			require.NoError(t, err)
			require.NoError(t, orgUserStore.AddOrgUser(t.Context(), &org.AddOrgUserCommand{OrgID: o.ID, UserID: u.ID, Role: org.RoleViewer}))
		}

		for _, tc := range []struct {
			sort string
			want [2][]string
		}{
			{"name-asc", [2][]string{{"tie-a", "tie-m"}, {"tie-z", "tie-b"}}},
			{"name-desc", [2][]string{{"tie-b", "tie-a"}, {"tie-m", "tie-z"}}},
		} {
			t.Run(tc.sort, func(t *testing.T) {
				sortOpts, err := sortopts.ParseSortQueryParam(tc.sort)
				require.NoError(t, err)
				for i, want := range tc.want {
					result, err := orgUserStore.SearchOrgUsers(t.Context(), &org.SearchOrgUsersQuery{
						OrgID: o.ID, DontEnforceAccessControl: true,
						Query: "Name sorting", SortOpts: sortOpts, Limit: 2, Page: i + 1,
					})
					require.NoError(t, err)
					require.Equal(t, int64(4), result.TotalCount)
					require.Len(t, result.OrgUsers, 2)
					assert.Equal(t, want, []string{result.OrgUsers[0].UID, result.OrgUsers[1].UID}, "page %d", i+1)
				}
			})
		}
	})
}

func TestIntegration_SQLStore_RemoveOrgUser(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	store, cfg := db.InitTestDBWithCfg(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	orgUserStore := sqlStore{
		sql: legacysql.NewDatabaseProvider(store),
		log: log.NewNopLogger(),
	}

	orgSvc, usrSvc := createOrgAndUserSvc(t, store, cfg)

	o, err := orgSvc.CreateWithMember(t.Context(), &org.CreateOrgCommand{Name: MainOrgName})
	require.NoError(t, err)

	// create 2nd org
	o2, err := orgSvc.CreateWithMember(t.Context(), &org.CreateOrgCommand{Name: "test org 2"})
	require.NoError(t, err)

	// create org and admin
	_, err = usrSvc.Create(t.Context(), &user.CreateUserCommand{
		Login: "admin",
		OrgID: o.ID,
	})
	require.NoError(t, err)

	// create a user with no org
	viewer, err := usrSvc.Create(t.Context(), &user.CreateUserCommand{
		Login:        "viewer",
		SkipOrgSetup: true,
	})
	require.NoError(t, err)

	// create a user with no org
	viewer2, err := usrSvc.Create(t.Context(), &user.CreateUserCommand{
		Login:        "viewer2",
		SkipOrgSetup: true,
	})
	require.NoError(t, err)

	// create a user with no org
	viewer3, err := usrSvc.Create(t.Context(), &user.CreateUserCommand{
		Login:        "viewer3",
		SkipOrgSetup: true,
	})
	require.NoError(t, err)

	// create an admin user with no org
	admin, err := usrSvc.Create(t.Context(), &user.CreateUserCommand{
		Login:        "serverAdmin",
		SkipOrgSetup: true,
		IsAdmin:      true,
	})
	require.NoError(t, err)

	// assign the user to the org
	err = orgUserStore.AddOrgUser(t.Context(), &org.AddOrgUserCommand{
		Role:   "Viewer",
		OrgID:  o.ID,
		UserID: viewer.ID,
	})
	require.NoError(t, err)

	// assign the admin user to the org
	err = orgUserStore.AddOrgUser(t.Context(), &org.AddOrgUserCommand{
		Role:   "Admin",
		OrgID:  o.ID,
		UserID: admin.ID,
	})
	require.NoError(t, err)

	// assign the viewer3 user to the 2nd org
	err = orgUserStore.AddOrgUser(t.Context(), &org.AddOrgUserCommand{
		Role:   "Viewer",
		OrgID:  o2.ID,
		UserID: viewer3.ID,
	})
	require.NoError(t, err)

	// remove the user org
	err = orgUserStore.RemoveOrgUser(t.Context(), &org.RemoveOrgUserCommand{
		UserID:                   viewer.ID,
		OrgID:                    o.ID,
		ShouldDeleteOrphanedUser: true,
	})
	require.NoError(t, err)

	// remove the admin user
	err = orgUserStore.RemoveOrgUser(t.Context(), &org.RemoveOrgUserCommand{
		UserID:                   admin.ID,
		OrgID:                    o.ID,
		ShouldDeleteOrphanedUser: true,
	})
	require.NoError(t, err)

	// remove the viewer3 user from first org they don't belong to
	err = orgUserStore.RemoveOrgUser(t.Context(), &org.RemoveOrgUserCommand{
		UserID:                   viewer3.ID,
		OrgID:                    o.ID,
		ShouldDeleteOrphanedUser: true,
	})
	require.NoError(t, err)

	// remove the viewer2 user from first org they don't belong to
	err = orgUserStore.RemoveOrgUser(t.Context(), &org.RemoveOrgUserCommand{
		UserID:                   viewer2.ID,
		OrgID:                    o.ID,
		ShouldDeleteOrphanedUser: true,
	})
	require.NoError(t, err)

	// verify the user is deleted
	_, err = usrSvc.GetByID(t.Context(), &user.GetUserByIDQuery{
		ID: viewer.ID,
	})
	require.ErrorIs(t, err, user.ErrUserNotFound)

	// verify the admin user is not deleted
	usr, err := usrSvc.GetByID(t.Context(), &user.GetUserByIDQuery{
		ID: admin.ID,
	})
	require.NoError(t, err)
	assert.NotNil(t, usr)

	// verify the viewer2 user is not deleted
	_, err = usrSvc.GetByID(t.Context(), &user.GetUserByIDQuery{
		ID: viewer2.ID,
	})
	require.NoError(t, err)
	assert.NotNil(t, usr)

	// verify the viewer3 user is not deleted
	_, err = usrSvc.GetByID(t.Context(), &user.GetUserByIDQuery{
		ID: viewer3.ID,
	})
	require.NoError(t, err)
	assert.NotNil(t, usr)
}

func TestIntegration_SQLStore_RemoveOrgUserDeletesUserPreferences(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	t.Run("removed from one of two orgs", func(t *testing.T) {
		f := newPreferencesCleanupFixture(t, nil)
		viewer := f.createViewer(t, f.orgA.ID, f.orgB.ID)

		err := f.store.RemoveOrgUser(t.Context(), &org.RemoveOrgUserCommand{UserID: viewer.ID, OrgID: f.orgB.ID})

		require.NoError(t, err)
		require.Equal(t, []string{f.ns(f.orgB.ID) + "/" + viewer.UID}, f.cleaner.Calls)
	})

	t.Run("removed from an org they aren't in", func(t *testing.T) {
		f := newPreferencesCleanupFixture(t, nil)
		viewer := f.createViewer(t, f.orgA.ID)

		err := f.store.RemoveOrgUser(t.Context(), &org.RemoveOrgUserCommand{UserID: viewer.ID, OrgID: f.orgB.ID})

		require.NoError(t, err)
		require.Empty(t, f.cleaner.Calls)
	})

	t.Run("an orphan is deleted with its preferences", func(t *testing.T) {
		f := newPreferencesCleanupFixture(t, nil)
		viewer := f.createViewer(t, f.orgB.ID)
		cmd := &org.RemoveOrgUserCommand{UserID: viewer.ID, OrgID: f.orgB.ID, ShouldDeleteOrphanedUser: true}

		err := f.store.RemoveOrgUser(t.Context(), cmd)

		require.NoError(t, err)
		require.True(t, cmd.UserWasDeleted)
		require.Equal(t, []string{f.ns(f.orgB.ID) + "/" + viewer.UID}, f.cleaner.Calls)
	})

	t.Run("the last admin can't leave", func(t *testing.T) {
		f := newPreferencesCleanupFixture(t, nil)

		err := f.store.RemoveOrgUser(t.Context(), &org.RemoveOrgUserCommand{UserID: f.bAdmin.ID, OrgID: f.orgB.ID})

		require.ErrorIs(t, err, org.ErrLastOrgAdmin)
		require.Empty(t, f.cleaner.Calls)
	})

	t.Run("a cleanup failure doesn't fail the removal", func(t *testing.T) {
		f := newPreferencesCleanupFixture(t, errors.New("boom"))
		viewer := f.createViewer(t, f.orgA.ID, f.orgB.ID)

		err := f.store.RemoveOrgUser(t.Context(), &org.RemoveOrgUserCommand{UserID: viewer.ID, OrgID: f.orgB.ID})

		require.NoError(t, err)
		require.Equal(t, []string{f.ns(f.orgB.ID) + "/" + viewer.UID}, f.cleaner.Calls)
		orgs, err := f.orgSvc.GetUserOrgList(t.Context(), &org.GetUserOrgListQuery{UserID: viewer.ID})
		require.NoError(t, err)
		require.Len(t, orgs, 1)
		require.Equal(t, f.orgA.ID, orgs[0].OrgID)
	})

	t.Run("Cloud: still in another org of the stack", func(t *testing.T) {
		f := newPreferencesCleanupFixture(t, nil)
		f.cfg.StackID = "123"
		viewer := f.createViewer(t, f.orgA.ID, f.orgB.ID)

		err := f.store.RemoveOrgUser(t.Context(), &org.RemoveOrgUserCommand{UserID: viewer.ID, OrgID: f.orgB.ID})

		require.NoError(t, err)
		require.Empty(t, f.cleaner.Calls)
	})

	t.Run("a removal that rolls back after the user has left sends nothing", func(t *testing.T) {
		f := newPreferencesCleanupFixture(t, nil)
		viewer := f.createViewer(t, f.orgA.ID, f.orgB.ID)
		rolledBack := errors.New("rolled back")
		f.store.sql = legacysql.NewDatabaseProvider(&rollbackAfterCallbackDB{DB: f.db, err: rolledBack})

		err := f.store.RemoveOrgUser(t.Context(), &org.RemoveOrgUserCommand{UserID: viewer.ID, OrgID: f.orgB.ID})

		require.ErrorIs(t, err, rolledBack)
		require.Empty(t, f.cleaner.Calls)
		orgs, err := f.orgSvc.GetUserOrgList(t.Context(), &org.GetUserOrgListQuery{UserID: viewer.ID})
		require.NoError(t, err)
		require.Len(t, orgs, 2, "the removal should have rolled back")
	})

	t.Run("a retry that finds the user already gone sends nothing", func(t *testing.T) {
		f := newPreferencesCleanupFixture(t, nil)
		viewer := f.createViewer(t, f.orgA.ID, f.orgB.ID)
		f.store.sql = legacysql.NewDatabaseProvider(&retryOnceDB{DB: f.db, beforeRetry: func(ctx context.Context) error {
			return f.db.WithDbSession(ctx, func(sess *db.Session) error {
				_, err := sess.Exec("DELETE FROM org_user WHERE org_id = ? AND user_id = ?", f.orgB.ID, viewer.ID)
				return err
			})
		}})

		err := f.store.RemoveOrgUser(t.Context(), &org.RemoveOrgUserCommand{UserID: viewer.ID, OrgID: f.orgB.ID})

		require.NoError(t, err)
		require.Empty(t, f.cleaner.Calls)
	})
}

// rollbackAfterCallbackDB rolls back every transaction with err once its callback has succeeded.
type rollbackAfterCallbackDB struct {
	db.DB
	err error
}

func (d *rollbackAfterCallbackDB) WithTransactionalDbSession(ctx context.Context, callback sqlstore.DBTransactionFunc) error {
	return d.DB.WithTransactionalDbSession(ctx, func(sess *db.Session) error {
		if err := callback(sess); err != nil {
			return err
		}
		return d.err
	})
}

// retryOnceDB runs every transaction's callback twice, as a SQLite retry does: the first run is rolled
// back, and beforeRetry changes the database before the second.
type retryOnceDB struct {
	db.DB
	beforeRetry func(context.Context) error
}

func (d *retryOnceDB) WithTransactionalDbSession(ctx context.Context, callback sqlstore.DBTransactionFunc) error {
	errRetry := errors.New("retry")
	err := d.DB.WithTransactionalDbSession(ctx, func(sess *db.Session) error {
		if err := callback(sess); err != nil {
			return err
		}
		return errRetry
	})
	if !errors.Is(err, errRetry) {
		return fmt.Errorf("the first run must succeed and be rolled back, got %w", err)
	}
	if err := d.beforeRetry(ctx); err != nil {
		return err
	}
	return d.DB.WithTransactionalDbSession(ctx, callback)
}

// preferencesCleanupFixture holds org A and org B, each created with its own admin.
type preferencesCleanupFixture struct {
	cfg        *setting.Cfg
	db         db.DB
	store      *sqlStore
	cleaner    *dashboardpreferencestest.FakeUserCleaner
	orgSvc     org.Service
	usrSvc     user.Service
	orgA, orgB *org.Org
	bAdmin     *user.User
}

func newPreferencesCleanupFixture(t *testing.T, cleanerErr error) *preferencesCleanupFixture {
	t.Helper()

	cfg := setting.NewCfg()
	testDB := db.NewTestStore(t, sqlstore.WithCfg(cfg))
	orgSvc, usrSvc := createOrgAndUserSvc(t, testDB, cfg)
	cleaner := &dashboardpreferencestest.FakeUserCleaner{ExpectedError: cleanerErr}
	f := &preferencesCleanupFixture{
		cfg: cfg,
		db:  testDB,
		store: &sqlStore{
			sql:         legacysql.NewDatabaseProvider(testDB),
			log:         log.NewNopLogger(),
			cfg:         cfg,
			preferences: cleaner,
		},
		cleaner: cleaner,
		orgSvc:  orgSvc,
		usrSvc:  usrSvc,
	}

	aAdmin := f.createUser(t, "a-admin")
	var err error
	f.orgA, err = orgSvc.CreateWithMember(t.Context(), &org.CreateOrgCommand{Name: "org A", UserID: aAdmin.ID})
	require.NoError(t, err)
	f.bAdmin = f.createUser(t, "b-admin")
	f.orgB, err = orgSvc.CreateWithMember(t.Context(), &org.CreateOrgCommand{Name: "org B", UserID: f.bAdmin.ID})
	require.NoError(t, err)
	return f
}

func (f *preferencesCleanupFixture) createUser(t *testing.T, login string) *user.User {
	t.Helper()
	usr, err := f.usrSvc.Create(t.Context(), &user.CreateUserCommand{Login: login, SkipOrgSetup: true})
	require.NoError(t, err)
	require.NotEmpty(t, usr.UID)
	return usr
}

// createViewer creates a user who is a Viewer in each of orgIDs.
func (f *preferencesCleanupFixture) createViewer(t *testing.T, orgIDs ...int64) *user.User {
	t.Helper()
	viewer := f.createUser(t, "viewer")
	for _, orgID := range orgIDs {
		err := f.store.AddOrgUser(t.Context(), &org.AddOrgUserCommand{Role: org.RoleViewer, OrgID: orgID, UserID: viewer.ID})
		require.NoError(t, err)
	}
	return viewer
}

func (f *preferencesCleanupFixture) ns(orgID int64) string {
	return request.GetNamespaceMapper(f.cfg)(orgID)
}

func createOrgAndUserSvc(t *testing.T, store db.DB, cfg *setting.Cfg) (org.Service, user.Service) {
	t.Helper()

	cfgProvider, err := configprovider.ProvideService(cfg)
	require.NoError(t, err)
	quotaService := quotaimpl.ProvideService(t.Context(), legacysql.NewDatabaseProvider(store), cfgProvider)
	orgService, err := ProvideService(legacysql.NewDatabaseProvider(store), cfg, quotaService)
	require.NoError(t, err)
	usrSvc, err := userimpl.ProvideService(
		legacysql.NewDatabaseProvider(store), orgService, cfg, nil, nil, tracing.InitializeTracerForTest(),
		quotaService, supportbundlestest.NewFakeBundleService(), nil,
	)
	require.NoError(t, err)

	return orgService, usrSvc
}

func TestIntegration_OrgUserSearcher(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	store, cfg := db.InitTestDBWithCfg(t, sqlstore.InitTestDBOpt{}) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	orgSvc, userSvc := createOrgAndUserSvc(t, store, cfg)

	o, err := orgSvc.CreateWithMember(t.Context(), &org.CreateOrgCommand{Name: "test org"})
	require.NoError(t, err)
	seedOrgUsers(t, &sqlStore{sql: legacysql.NewDatabaseProvider(store), log: log.NewNopLogger(), cfg: cfg}, 3, userSvc, o.ID)

	// The searcher has no config, so it must work with only the query's hidden users.
	searcher := NewOrgUserSearcher(legacysql.NewDatabaseProvider(store))
	query := func(hidden map[string]struct{}) *org.SearchOrgUsersQuery {
		return &org.SearchOrgUsersQuery{
			OrgID:                    o.ID,
			DontEnforceAccessControl: true,
			ExcludeHiddenUsers:       true,
			HiddenUsers:              hidden,
		}
	}

	t.Run("excludes the hidden users given in the query", func(t *testing.T) {
		result, err := searcher.SearchOrgUsers(t.Context(), query(map[string]struct{}{"user-1": {}}))
		require.NoError(t, err)
		assert.Equal(t, int64(2), result.TotalCount)
		for _, u := range result.OrgUsers {
			assert.NotEqual(t, "user-1", u.Login)
		}
	})

	t.Run("does not panic without hidden users in the query", func(t *testing.T) {
		result, err := searcher.SearchOrgUsers(t.Context(), query(nil))
		require.NoError(t, err)
		assert.Equal(t, int64(3), result.TotalCount)
	})
}
