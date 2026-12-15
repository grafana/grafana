package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/quota"
	"github.com/grafana/grafana/pkg/services/sqlstore/migrator"
	"github.com/grafana/grafana/pkg/storage/legacysql"
)

func TestDataSourceTable(t *testing.T) {
	withNamespace := func(ns string) context.Context {
		return identity.WithRequester(t.Context(), &identity.StaticRequester{Namespace: ns})
	}
	fixed := func(schema string) TenantSchemaResolver {
		return func(context.Context) (string, error) { return schema, nil }
	}
	tableFor := func(ss *SqlStore, ctx context.Context) (string, error) {
		helper, err := ss.dbHelper(ctx)
		if err != nil {
			return "", err
		}
		return helper.Table(dataSourceTable), nil
	}
	// withTable builds a store whose provider names tables itself, the way a
	// multi-tenant provider such as enterprise's GetLegacyDB does.
	withTable := func(database db.DB, table func(string) string, opts ...StoreOption) *SqlStore {
		ss := &SqlStore{
			dbProvider: func(context.Context) (*legacysql.LegacyDatabaseHelper, error) {
				return &legacysql.LegacyDatabaseHelper{DB: database, Table: table}, nil
			},
			logger: log.NewNopLogger(),
		}
		for _, opt := range opts {
			opt(ss)
		}
		return ss
	}

	t.Run("unqualified without a resolver", func(t *testing.T) {
		ss := CreateStore(nil, nil)
		table, err := tableFor(ss, withNamespace("stacks-123"))
		require.NoError(t, err)
		require.Equal(t, "data_source", table)
	})

	t.Run("qualified with the resolved schema", func(t *testing.T) {
		ss := CreateStore(nil, nil, WithTenantSchema(fixed("hg_mystack")))
		table, err := tableFor(ss, t.Context())
		require.NoError(t, err)
		require.Equal(t, "hg_mystack.data_source", table)
	})

	t.Run("namespace resolver maps namespace to schema", func(t *testing.T) {
		ss := CreateStore(nil, nil, WithTenantSchema(NamespaceTenantSchema))
		table, err := tableFor(ss, withNamespace("stacks-123"))
		require.NoError(t, err)
		require.Equal(t, "stacks_123.data_source", table)
	})

	t.Run("namespace resolver fails without a requester", func(t *testing.T) {
		ss := CreateStore(nil, nil, WithTenantSchema(NamespaceTenantSchema))
		_, err := tableFor(ss, t.Context())
		require.Error(t, err)
	})

	t.Run("resolver errors are returned", func(t *testing.T) {
		boom := errors.New("boom")
		ss := CreateStore(nil, nil, WithTenantSchema(func(context.Context) (string, error) { return "", boom }))
		_, err := tableFor(ss, t.Context())
		require.ErrorIs(t, err, boom)
	})

	// SQLite always names its primary database "main", so qualifying with it
	// exercises every schema.table statement against a real database.
	t.Run("store operations work with schema-qualified tables", func(t *testing.T) {
		sqlStore := db.NewTestStore(t)
		if sqlStore.GetDialect().DriverName() != migrator.SQLite {
			t.Skip("relies on SQLite's main schema")
		}
		ctx := t.Context()
		ss := CreateStore(sqlStore, log.NewNopLogger(), WithTenantSchema(fixed("main")))

		added, err := ss.AddDataSource(ctx, &datasources.AddDataSourceCommand{
			OrgID: 1, Name: "a", Type: datasources.DS_GRAPHITE, Access: datasources.DS_ACCESS_PROXY, IsDefault: true,
		})
		require.NoError(t, err)
		_, err = ss.AddDataSource(ctx, &datasources.AddDataSourceCommand{
			OrgID: 1, Name: "b", Type: datasources.DS_GRAPHITE, Access: datasources.DS_ACCESS_PROXY, IsDefault: true,
		})
		require.NoError(t, err)

		got, err := ss.GetDataSource(ctx, &datasources.GetDataSourceQuery{OrgID: 1, UID: added.UID})
		require.NoError(t, err)
		require.False(t, got.IsDefault, "adding a second default must clear the first")

		_, err = ss.GetDataSourceInNamespace(ctx, "default", added.UID, datasources.DS_GRAPHITE)
		require.NoError(t, err)

		list, err := ss.GetDataSources(ctx, &datasources.GetDataSourcesQuery{OrgID: 1})
		require.NoError(t, err)
		require.Len(t, list, 2)

		all, err := ss.GetAllDataSources(ctx, &datasources.GetAllDataSourcesQuery{})
		require.NoError(t, err)
		require.Len(t, all, 2)

		byType, err := ss.GetDataSourcesByType(ctx, &datasources.GetDataSourcesByTypeQuery{OrgID: 1, Type: datasources.DS_GRAPHITE})
		require.NoError(t, err)
		require.Len(t, byType, 2)

		_, err = ss.GetPrunableProvisionedDataSources(ctx)
		require.NoError(t, err)

		_, err = ss.UpdateDataSource(ctx, &datasources.UpdateDataSourceCommand{
			ID: got.ID, OrgID: 1, UID: got.UID, Name: "a2", Type: datasources.DS_GRAPHITE, Access: datasources.DS_ACCESS_PROXY,
		})
		require.NoError(t, err)

		counts, err := ss.Count(ctx, &quota.ScopeParameters{OrgID: 1})
		require.NoError(t, err)
		require.NotNil(t, counts)

		cmd := &datasources.DeleteDataSourceCommand{OrgID: 1, UID: got.UID}
		require.NoError(t, ss.DeleteDataSource(ctx, cmd))
		require.EqualValues(t, 1, cmd.DeletedDatasourcesCount)

		// The schema must reach the SQL: an unknown one fails instead of
		// silently falling back to the unqualified table.
		other := CreateStore(sqlStore, log.NewNopLogger(), WithTenantSchema(fixed("nosuchschema")))
		_, err = other.GetDataSources(ctx, &datasources.GetDataSourcesQuery{OrgID: 1})
		require.Error(t, err)
		_, err = other.Count(ctx, nil)
		require.Error(t, err)
	})

	t.Run("tenant schema replaces the provider's table naming", func(t *testing.T) {
		ss := withTable(nil, func(n string) string { return "hg_other." + n }, WithTenantSchema(fixed("hg_mystack")))
		table, err := tableFor(ss, t.Context())
		require.NoError(t, err)
		require.Equal(t, "hg_mystack.data_source", table)
	})

	t.Run("ORM and raw SQL both use the provider's table naming", func(t *testing.T) {
		sqlStore := db.NewTestStore(t)
		if sqlStore.GetDialect().DriverName() != migrator.SQLite {
			t.Skip("relies on SQLite's main schema")
		}
		ctx := t.Context()

		ss := withTable(sqlStore, func(n string) string { return "main." + n })
		ds, err := ss.AddDataSource(ctx, &datasources.AddDataSourceCommand{
			OrgID: 1, Name: "a", Type: datasources.DS_GRAPHITE, Access: datasources.DS_ACCESS_PROXY, IsDefault: true,
		})
		require.NoError(t, err)
		_, err = ss.Count(ctx, &quota.ScopeParameters{OrgID: 1})
		require.NoError(t, err)
		require.NoError(t, ss.DeleteDataSource(ctx, &datasources.DeleteDataSourceCommand{OrgID: 1, UID: ds.UID}))

		// An unknown schema must fail on both paths: GetDataSources goes through
		// the ORM, Count builds raw SQL with quoteTable.
		other := withTable(sqlStore, func(n string) string { return "nosuchschema." + n })
		_, err = other.GetDataSources(ctx, &datasources.GetDataSourcesQuery{OrgID: 1})
		require.Error(t, err)
		_, err = other.Count(ctx, nil)
		require.Error(t, err)
	})

	t.Run("rejects schemas that are not safe identifiers", func(t *testing.T) {
		for _, schema := range []string{"", "org.1", "x; DROP TABLE data_source", `a"b`, "a`b", "a-b"} {
			ss := CreateStore(nil, nil, WithTenantSchema(fixed(schema)))
			_, err := tableFor(ss, t.Context())
			require.Error(t, err, "schema %q", schema)
		}
	})
}
