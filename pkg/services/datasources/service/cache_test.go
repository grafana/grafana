package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/localcache"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/datasources/guardian"
	"github.com/grafana/grafana/pkg/storage/legacysql"
)

func TestCacheKeysAreNamespaced(t *testing.T) {
	inNS := func(ns string) context.Context {
		return request.WithNamespace(t.Context(), ns)
	}

	require.Equal(t, idKey(inNS("stacks-1"), 5), idKey(inNS("stacks-1"), 5))
	require.NotEqual(t, idKey(inNS("stacks-1"), 5), idKey(inNS("stacks-2"), 5))
	require.NotEqual(t, uidKey(inNS("stacks-1"), 1, "abc"), uidKey(inNS("stacks-2"), 1, "abc"))

	// Joined with "-", both of these would read "a-1-2-y".
	require.NotEqual(t, uidKey(inNS("a-1"), 2, "y"), uidKey(inNS("a"), 1, "2-y"))
}

func TestCacheService_IsolatesTenants(t *testing.T) {
	sqlStore := db.NewTestStore(t)
	dbProvider := legacysql.NewDatabaseProvider(sqlStore)
	store := &SqlStore{dbProvider: dbProvider, logger: log.NewNopLogger()}
	ctx := t.Context()

	ds, err := store.AddDataSource(ctx, &datasources.AddDataSourceCommand{
		OrgID: 1, Name: "ds", Type: datasources.DS_GRAPHITE, Access: datasources.DS_ACCESS_PROXY,
	})
	require.NoError(t, err)

	dc := ProvideCacheService(localcache.New(time.Minute, time.Minute), dbProvider, guardian.ProvideGuardian())
	user := &identity.StaticRequester{OrgID: 1}
	tenantA := request.WithNamespace(ctx, "stacks-1")
	tenantB := request.WithNamespace(ctx, "stacks-2")

	_, err = dc.GetDatasourceByUID(tenantA, ds.UID, user, false)
	require.NoError(t, err)

	// Once the row is gone only a cache hit can return it, so a miss proves the
	// other tenant never sees tenant A's entry.
	require.NoError(t, store.DeleteDataSource(ctx, &datasources.DeleteDataSourceCommand{OrgID: 1, UID: ds.UID}))

	_, err = dc.GetDatasourceByUID(tenantA, ds.UID, user, false)
	require.NoError(t, err)
	_, err = dc.GetDatasource(tenantA, ds.ID, user, false)
	require.NoError(t, err)

	_, err = dc.GetDatasourceByUID(tenantB, ds.UID, user, false)
	require.ErrorIs(t, err, datasources.ErrDataSourceNotFound)
	_, err = dc.GetDatasource(tenantB, ds.ID, user, false)
	require.ErrorIs(t, err, datasources.ErrDataSourceNotFound)
}
