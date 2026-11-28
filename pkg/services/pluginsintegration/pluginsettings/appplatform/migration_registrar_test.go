package appplatform

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/dskit/services"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings/appplatform/migrator"
	pluginsettingsservice "github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings/service"
	"github.com/grafana/grafana/pkg/services/secrets/fakes"
	sqlmigrator "github.com/grafana/grafana/pkg/services/sqlstore/migrator"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/migrations"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	sqlBackend "github.com/grafana/grafana/pkg/storage/unified/sql"
	"github.com/grafana/grafana/pkg/storage/unified/sql/db/dbimpl"
	"github.com/grafana/grafana/pkg/tests/testsuite"
	"github.com/grafana/grafana/pkg/util/testutil"
	"github.com/grafana/grafana/pkg/util/xorm"
)

func TestMain(m *testing.M) {
	testsuite.Run(m)
}

// The migration runs inside the SQLite write transaction the runner keeps in
// its context, as at startup, on an instance with a stack id.
func TestIntegrationPluginSettingsMigrationSQLite(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	if !db.IsTestDbSQLite() {
		t.Skip("SQLite-only: the migration shares its write transaction with unified storage")
	}
	ctx := testutil.NewTestContext(t, time.Now().Add(time.Minute))

	store := db.NewTestStore(t)
	_, err := store.GetEngine().Exec("INSERT OR IGNORE INTO org (id, name, created, updated, version) VALUES " +
		"(1, 'main', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, 1), (2, 'other', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, 1)")
	require.NoError(t, err)
	legacy := pluginsettingsservice.ProvideService(store, fakes.NewFakeSecretsService())
	for _, args := range []*pluginsettings.UpdateArgs{
		{OrgID: 1, PluginID: "alpha-app", Enabled: true, SecureJSONData: map[string]string{"token": "secret"}},
		{OrgID: 1, PluginID: "beta-app", Enabled: false},
		{OrgID: 2, PluginID: "alpha-app", Enabled: true},
	} {
		require.NoError(t, legacy.UpdatePluginSetting(ctx, args))
	}

	resourceDB, err := dbimpl.ProvideResourceDB(store, setting.NewCfg(), nil)
	require.NoError(t, err)
	backend, err := sqlBackend.NewBackend(sqlBackend.BackendOptions{DBProvider: resourceDB})
	require.NoError(t, err)
	svc, ok := backend.(services.Service)
	require.True(t, ok)
	require.NoError(t, services.StartAndAwaitRunning(ctx, svc))
	t.Cleanup(func() { _ = services.StopAndAwaitTerminated(context.Background(), svc) })
	server, err := resource.NewResourceServer(resource.ResourceServerOptions{Backend: backend, AccessClient: authlib.FixedAccessClient(true)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = server.Stop(context.Background()) })
	client := resource.NewLocalResourceClient(server)

	def := PluginSettingsMigration(migrator.ProvidePluginSettingsMigrator(store))
	registry := migrations.NewMigrationRegistry()
	registry.Register(def)
	cfg := setting.NewCfg()
	cfg.StackID = "42"
	runner := migrations.NewMigrationRunner(
		withoutIndexes{migrations.ProvideUnifiedMigrator(client, registry)},
		noLocks{}, noRenames{}, cfg, def,
		def.CreateValidators(client, migrations.ValidatorOptions{DriverName: sqlmigrator.SQLite}),
	)

	engine := store.GetEngine()
	sess := engine.NewSession()
	defer sess.Close()
	require.NoError(t, sess.Begin())
	started := time.Now()
	require.NoError(t, runner.Run(ctx, sess, sqlmigrator.NewMigrator(engine, cfg), migrations.RunOptions{DriverName: sqlmigrator.SQLite}))
	require.NoError(t, sess.Commit())
	// A write on another connection waits the 30s busy timeout for this transaction.
	require.Less(t, time.Since(started), 10*time.Second, "nothing waits for the migration's write lock")

	list := func(namespace string) map[string]*apppluginV0.Settings {
		t.Helper()
		resp, err := client.List(identity.WithServiceIdentityContext(ctx, 1), &resourcepb.ListRequest{
			Options: &resourcepb.ListOptions{Key: &resourcepb.ResourceKey{
				Namespace: namespace, Group: apppluginV0.GROUP, Resource: apppluginV0.APP_RESOURCE_NAME,
			}},
		})
		require.NoError(t, err)
		out := map[string]*apppluginV0.Settings{}
		for _, item := range resp.Items {
			obj := &apppluginV0.Settings{}
			require.NoError(t, json.Unmarshal(item.Value, obj))
			out[obj.Name] = obj
		}
		return out
	}

	stored := list("stacks-42")
	require.Len(t, stored, 2, "org 1's settings, in the namespace the settings API serves")
	require.True(t, stored["alpha-app"].Spec.Enabled)
	require.Nil(t, stored["alpha-app"].Secure)
	require.Equal(t, `["token"]`, stored["alpha-app"].Annotations[pluginsettings.AnnoKeyLegacySecrets])
	require.False(t, stored["beta-app"].Spec.Enabled)
	require.Empty(t, list("default"))
	require.Empty(t, list("org-2"), "org 2 shares the stack's namespace, so it is not migrated over org 1")
}

// withoutIndexes leaves out the search index rebuild, which needs a search
// server and is not what this test is about.
type withoutIndexes struct {
	migrations.UnifiedMigrator
}

func (withoutIndexes) RebuildIndexes(context.Context, migrations.RebuildIndexOptions) error {
	return nil
}

// noLocks is the SQLite table locker: the transaction is the lock.
type noLocks struct{}

func (noLocks) LockMigrationTables(context.Context, *xorm.Session, []string) (func(context.Context) error, error) {
	return func(context.Context) error { return nil }, nil
}

// noRenames: the plugin settings migration renames no table.
type noRenames struct{}

func (noRenames) Init(*xorm.Session, *sqlmigrator.Migrator) {}

func (noRenames) RenameTables(context.Context, []string, func(context.Context) error) error {
	return nil
}

func (noRenames) RecoverRenamedTables([]string) error { return nil }
