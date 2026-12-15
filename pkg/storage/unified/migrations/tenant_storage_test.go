package migrations_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/storage/unified/migrations"
	"github.com/grafana/grafana/pkg/storage/unified/migrations/contract"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationTenantStorageResolver(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	panels := schema.ParseGroupResource("librarypanels.dashboard.grafana.app")
	folders := schema.ParseGroupResource("folders.folder.grafana.app")
	rules := schema.ParseGroupResource("teamlbacrules.iam.grafana.app")
	tenants := map[string]*legacysql.LegacyDatabaseHelper{}
	for _, ns := range []string{"stacks-1", "stacks-2", "stacks-3"} {
		store := db.NewTestStore(t, db.WithoutMigrator())
		tenants[ns] = &legacysql.LegacyDatabaseHelper{DB: store, Table: func(name string) string { return "tenant_" + name }}
	}
	require.NoError(t, tenants["stacks-1"].DB.WithDbSession(t.Context(), func(sess *db.Session) error {
		if _, err := sess.Exec("CREATE TABLE tenant_unifiedstorage_migration_log (migration_id VARCHAR(128), success BOOLEAN)"); err != nil {
			return err
		}
		_, err := sess.Exec("INSERT INTO tenant_unifiedstorage_migration_log (migration_id, success) VALUES (?, ?), (?, ?)", "panels", true, "folders", false)
		return err
	}))

	require.NoError(t, tenants["stacks-3"].DB.WithDbSession(t.Context(), func(sess *db.Session) error {
		_, err := sess.Exec("CREATE TABLE tenant_unifiedstorage_migration_log (migration_id VARCHAR(128))")
		return err
	}))

	config := map[string]map[schema.GroupResource]contract.StorageMode{
		"stacks-1": {folders: contract.StorageModeDualWrite},
		"stacks-2": {panels: contract.StorageModeUnified, folders: contract.StorageModeLegacy},
		"stacks-3": {panels: contract.StorageModeDualWrite},
	}
	for _, tc := range []struct {
		name, ns string
		resource schema.GroupResource
		want     contract.StorageMode
		wantErr  string
	}{
		{"migration overrides even unavailable config", "stacks-1", panels, contract.StorageModeUnified, ""},
		{"unsuccessful migration", "stacks-1", folders, contract.StorageModeDualWrite, ""},
		{"pending on a different stack", "stacks-2", folders, contract.StorageModeLegacy, ""},
		{"configured unified without log table", "stacks-2", panels, contract.StorageModeUnified, ""},
		{"pending with unavailable config", "stacks-2", rules, 0, "configuration unavailable"},
		{"unreadable log does not use config", "stacks-3", panels, 0, "check tenant migration status"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := migrations.TenantStorageResolver{
				SQL: func(ctx context.Context) (*legacysql.LegacyDatabaseHelper, error) {
					return tenants[request.NamespaceValue(ctx)], nil
				},
				MigrationIDs: map[schema.GroupResource]string{panels: "panels", folders: "folders", rules: "rules"},
				ConfiguredMode: func(ctx context.Context, gr schema.GroupResource) (contract.StorageMode, error) {
					mode, ok := config[request.NamespaceValue(ctx)][gr]
					if !ok {
						return 0, errors.New("configuration unavailable")
					}
					return mode, nil
				},
			}
			ctx := request.WithNamespace(t.Context(), tc.ns)
			tenant := tenants[tc.ns]
			helper, mode, err := r.Resolve(ctx, tc.resource)
			var sessionMode contract.StorageMode
			sessionErr := tenant.DB.InTransaction(ctx, func(txCtx context.Context) error {
				var err error
				sessionMode, err = r.ResolveInSession(txCtx, tc.resource, sqlstore.SessionFromContext(txCtx), tenant)
				return err
			})
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				require.ErrorContains(t, sessionErr, tc.wantErr)
				require.Nil(t, helper)
				return
			}
			require.NoError(t, err)
			require.NoError(t, sessionErr)
			require.Same(t, tenant, helper)
			require.Equal(t, tc.want, mode)
			require.Equal(t, tc.want, sessionMode)
		})
	}
}

func TestIntegrationResolveInSessionCancelsPendingLookup(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	store := db.NewTestStore(t, db.WithoutMigrator())
	helper, err := legacysql.NewDatabaseProvider(store)(t.Context())
	require.NoError(t, err)
	gr := schema.ParseGroupResource("librarypanels.dashboard.grafana.app")
	r := migrations.TenantStorageResolver{
		MigrationIDs: map[schema.GroupResource]string{gr: "panels"},
		ConfiguredMode: func(context.Context, schema.GroupResource) (contract.StorageMode, error) {
			return contract.StorageModeUnified, nil
		},
	}
	pool := store.GetEngine().DB().DB
	pool.SetMaxOpenConns(1)
	conn, err := pool.Conn(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	ctx := request.WithNamespace(t.Context(), "stacks-1")
	require.NoError(t, store.WithDbSession(ctx, func(sess *db.Session) error {
		synctest.Test(t, func(t *testing.T) {
			op, cancel := context.WithCancel(ctx)
			defer cancel()
			waits := pool.Stats().WaitCount
			done := make(chan error, 1)
			go func() {
				_, err := r.ResolveInSession(op, gr, sess, helper)
				done <- err
			}()
			synctest.Wait()
			require.Greater(t, pool.Stats().WaitCount, waits, "the migration read must be waiting for the held connection")
			cancel()
			require.ErrorIs(t, <-done, context.Canceled)
		})
		return nil
	}))
}

func TestIntegrationTenantMigrationLogPostgresSearchPath(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	if !db.IsTestDbPostgres() {
		t.Skip("Postgres-only")
	}
	store := db.NewTestStore(t, db.WithoutMigrator())
	ctx := request.WithNamespace(t.Context(), "stacks-1")
	helper, err := legacysql.NewDatabaseProvider(store)(ctx)
	require.NoError(t, err)
	gr := schema.ParseGroupResource("librarypanels.dashboard.grafana.app")
	r := migrations.TenantStorageResolver{
		MigrationIDs: map[schema.GroupResource]string{gr: "panels"},
		ConfiguredMode: func(context.Context, schema.GroupResource) (contract.StorageMode, error) {
			return contract.StorageModeDualWrite, nil
		},
	}
	require.NoError(t, store.WithTransactionalDbSession(ctx, func(sess *db.Session) error {
		for _, stmt := range []string{
			"CREATE SCHEMA other_tenant",
			"CREATE TABLE other_tenant.unifiedstorage_migration_log (migration_id TEXT, success BOOLEAN)",
			"INSERT INTO other_tenant.unifiedstorage_migration_log VALUES ('panels', true)",
			"SET LOCAL search_path TO public",
		} {
			_, err := sess.Exec(stmt)
			require.NoError(t, err)
		}
		mode, err := r.ResolveInSession(ctx, gr, sess, helper)
		require.NoError(t, err)
		require.Equal(t, contract.StorageModeDualWrite, mode)
		_, err = sess.Exec("SET LOCAL search_path TO other_tenant")
		require.NoError(t, err)
		mode, err = r.ResolveInSession(ctx, gr, sess, helper)
		require.NoError(t, err)
		require.Equal(t, contract.StorageModeUnified, mode)
		return nil
	}))
}

func TestIntegrationTenantMigrationLogPostgresPermissionDenied(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	if !db.IsTestDbPostgres() {
		t.Skip("Postgres-only")
	}
	store := db.NewTestStore(t, db.WithoutMigrator())
	helper := &legacysql.LegacyDatabaseHelper{DB: store, Table: func(name string) string { return "public." + name }}
	gr := schema.ParseGroupResource("librarypanels.dashboard.grafana.app")
	ctx := t.Context()
	err := store.WithTransactionalDbSession(ctx, func(sess *db.Session) error {
		_, err := sess.Exec("CREATE TABLE public.unifiedstorage_migration_log (migration_id TEXT, success BOOLEAN)")
		require.NoError(t, err)
		_, err = sess.Exec("INSERT INTO public.unifiedstorage_migration_log VALUES (?, ?)", "panels", true)
		require.NoError(t, err)
		_, err = sess.Exec("SET LOCAL ROLE pg_read_all_settings")
		require.NoError(t, err)
		reader := migrations.NewSessionStatusReader(sess, helper, nil, map[schema.GroupResource]string{gr: "panels"})
		_, err = reader.GetStorageMode(ctx, gr)
		return err
	})
	require.ErrorContains(t, err, "permission denied for table unifiedstorage_migration_log")
}

func TestTenantStorageResolverRejectsOpenTransaction(t *testing.T) {
	gr := schema.ParseGroupResource("librarypanels.dashboard.grafana.app")
	r := migrations.TenantStorageResolver{
		SQL: func(context.Context) (*legacysql.LegacyDatabaseHelper, error) {
			t.Fatal("an existing transaction must be rejected before tenant lookup")
			return nil, nil
		},
		MigrationIDs: map[schema.GroupResource]string{gr: "panels"},
		ConfiguredMode: func(context.Context, schema.GroupResource) (contract.StorageMode, error) {
			t.Fatal("an existing transaction must not use a configured fallback")
			return 0, nil
		},
	}
	ctx := request.WithNamespace(t.Context(), "stacks-1")
	ctx = context.WithValue(ctx, sqlstore.ContextSessionKey{}, &db.Session{})
	helper, _, err := r.Resolve(ctx, gr)
	require.ErrorContains(t, err, "existing SQL transaction")
	require.Nil(t, helper)
}

func TestTenantStorageResolverRefusesUnknownTenant(t *testing.T) {
	gr := schema.ParseGroupResource("librarypanels.dashboard.grafana.app")
	unavailable := errors.New("stack unavailable")
	for _, tc := range []struct {
		namespace  string
		wantLookup bool
	}{
		{"", false}, {"*", false}, {"stacks-1", true},
	} {
		t.Run("namespace="+tc.namespace, func(t *testing.T) {
			var called bool
			r := migrations.TenantStorageResolver{
				SQL: func(context.Context) (*legacysql.LegacyDatabaseHelper, error) {
					called = true
					return nil, unavailable
				},
				MigrationIDs: map[schema.GroupResource]string{gr: "panels"},
				ConfiguredMode: func(context.Context, schema.GroupResource) (contract.StorageMode, error) {
					t.Fatal("an unknown tenant must not use a configured fallback")
					return 0, nil
				},
			}
			helper, _, err := r.Resolve(request.WithNamespace(t.Context(), tc.namespace), gr)
			require.Nil(t, helper)
			require.Error(t, err)
			require.Equal(t, tc.wantLookup, called)
			if tc.wantLookup {
				require.ErrorIs(t, err, unavailable)
			}
		})
	}
}
