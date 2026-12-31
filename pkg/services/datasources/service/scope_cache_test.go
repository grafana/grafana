package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/db/dbtest"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/acimpl"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationDataSourceScopeInvalidation(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	for _, operation := range []string{"create", "rename", "delete"} {
		for _, rollback := range []bool{false, true} {
			name := operation + "/commit"
			if rollback {
				name = operation + "/rollback"
			}
			t.Run(name, func(t *testing.T) {
				const orgID int64 = 12
				database := db.NewTestStore(t)
				store := &SqlStore{dbProvider: legacysql.NewDatabaseProvider(database), logger: log.NewNopLogger()}
				ac := acimpl.ProvideAccessControlTest()
				service := &Service{ac: ac}
				service.registerScopeResolvers(database, store)
				registry := acimpl.ProvideScopeResolverRegistry(ac)
				resolver, _, found := registry.GetWithRevision("datasources:name:")
				require.True(t, found)
				require.True(t, resolver.(accesscontrol.ScopeResolverCachePolicy).CacheScopeResults())
				_, err := store.AddDataSource(t.Context(), &datasources.AddDataSourceCommand{OrgID: orgID, Name: "before", UID: "original"})
				require.NoError(t, err)
				original, err := store.GetDataSource(t.Context(), &datasources.GetDataSourceQuery{OrgID: orgID, UID: "original"})
				require.NoError(t, err)
				_, before, _ := registry.GetWithRevision("datasources:name:")
				rollbackErr := errors.New("roll back resource change")
				err = database.InTransaction(t.Context(), func(ctx context.Context) error {
					var err error
					switch operation {
					case "create":
						_, err = store.AddDataSource(ctx, &datasources.AddDataSourceCommand{OrgID: orgID, Name: "new", UID: "created"})
					case "rename":
						_, err = store.UpdateDataSource(ctx, &datasources.UpdateDataSourceCommand{OrgID: orgID, ID: original.ID, UID: original.UID, Name: "after"})
					case "delete":
						err = store.DeleteDataSource(ctx, &datasources.DeleteDataSourceCommand{OrgID: orgID, UID: original.UID, SkipPublish: true})
					}
					if err != nil {
						return err
					}
					_, during, _ := registry.GetWithRevision("datasources:name:")
					require.Equal(t, before, during, "nested writes must not invalidate before commit")
					if rollback {
						return rollbackErr
					}
					return nil
				})
				_, after, _ := registry.GetWithRevision("datasources:name:")
				if rollback {
					require.ErrorIs(t, err, rollbackErr)
					require.Equal(t, before, after)
				} else {
					require.NoError(t, err)
					require.Greater(t, after, before)
				}
			})
		}
	}
}

func TestDataSourceScopeCacheRequiresCommitNotifications(t *testing.T) {
	ac := acimpl.ProvideAccessControlTest()
	service := &Service{ac: ac, logger: log.NewNopLogger()}
	service.registerScopeResolvers(&dbtest.FakeDB{}, &dataSourceMockRetriever{})
	for _, prefix := range []string{"datasources:id:", "datasources:name:"} {
		resolver, found := acimpl.ProvideScopeResolverRegistry(ac).Get(prefix)
		require.True(t, found)
		_, cacheable := resolver.(accesscontrol.ScopeResolverCachePolicy)
		require.False(t, cacheable)
	}
}
