package folder

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"

	foldersv1 "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/operators/runner"
	"github.com/grafana/grafana/pkg/services/folder/cascadedelete"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
)

func legacyHandlers(ctx context.Context, rt *runner.Runtime) ([]cascadedelete.KindHandler, func(), error) {
	return cascadeHandlers(ctx, rt, nil, nil)
}

// withFactory sets the package-level factory for one test.
func withFactory(t *testing.T, f LegacyDBFactory) {
	t.Helper()
	prev := legacyDBFactory
	legacyDBFactory = f
	t.Cleanup(func() { legacyDBFactory = prev })
}

func testRuntime(retention time.Duration) *runner.Runtime {
	cfg := setting.NewCfg()
	cfg.UnifiedAlerting.DeletedRuleRetention = retention
	rt := &runner.Runtime{Cfg: cfg}
	rt.SetDefaults("folder-controller-test")
	return rt
}

func TestCascadeHandlers_NoFactoryStopsStartup(t *testing.T) {
	withFactory(t, nil)

	handlers, closeDB, err := legacyHandlers(t.Context(), testRuntime(time.Hour))
	require.ErrorContains(t, err, "tenant database provider")
	require.Empty(t, handlers)
	require.NotNil(t, closeDB, "callers defer this unconditionally")
	closeDB()
}

func TestCascadeHandlers_NoProviderStopsStartup(t *testing.T) {
	closed := false
	withFactory(t, func(context.Context, *runner.Runtime) (legacysql.LegacyDatabaseProvider, func(), error) {
		return nil, func() { closed = true }, nil
	})

	handlers, closeDB, err := legacyHandlers(t.Context(), testRuntime(time.Hour))
	require.ErrorContains(t, err, "tenant database provider")
	require.Empty(t, handlers)
	require.True(t, closed, "startup failure must close the factory's resources")
	closeDB()
}

func TestLegacyHandlers_AlertRuleHandlerWhenAProviderIsOpen(t *testing.T) {
	withFactory(t, func(context.Context, *runner.Runtime) (legacysql.LegacyDatabaseProvider, func(), error) {
		return legacysql.NewDatabaseProvider(nil), func() {}, nil
	})

	handlers, closeDB, err := legacyHandlers(t.Context(), testRuntime(time.Hour))
	require.NoError(t, err)
	defer closeDB()
	require.Len(t, handlers, 2)
	require.Equal(t, cascadedelete.ChildLibraryPanel, handlers[1].Kind, "blocked panels must not starve rule cleanup")
	require.Equal(t, cascadedelete.ChildAlertRule, handlers[0].Kind)
	require.NotNil(t, handlers[0].Lister)
	require.NotNil(t, handlers[0].Deleter)
}

func TestLegacyHandlers_DeleteRelistUsesListTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rt := testRuntime(time.Hour)
		rt.Cfg.SectionWithEnvOverrides("operator").Key("legacy_db_list_timeout").SetValue("3s")
		withFactory(t, func(context.Context, *runner.Runtime) (legacysql.LegacyDatabaseProvider, func(), error) {
			return func(ctx context.Context) (*legacysql.LegacyDatabaseHelper, error) {
				deadline, ok := ctx.Deadline()
				require.True(t, ok)
				require.Equal(t, 3*time.Second, time.Until(deadline))
				<-ctx.Done()
				return nil, ctx.Err()
			}, nil, nil
		})
		handlers, closeDB, err := legacyHandlers(t.Context(), rt)
		require.NoError(t, err)
		defer closeDB()
		_, err = handlers[0].Deleter.Delete(t.Context(), "stacks-123", "folder", cascadedelete.Child{Kind: cascadedelete.ChildAlertRule, Name: "folder"})
		require.ErrorIs(t, err, context.DeadlineExceeded)
	})
}

func TestLegacyHandlers_FactoryErrorStopsStartup(t *testing.T) {
	closed := false
	withFactory(t, func(context.Context, *runner.Runtime) (legacysql.LegacyDatabaseProvider, func(), error) {
		return nil, func() { closed = true }, errors.New("dial tcp: refused")
	})

	handlers, closeDB, err := legacyHandlers(t.Context(), testRuntime(time.Hour))
	require.ErrorContains(t, err, "open legacy database")
	require.ErrorContains(t, err, "dial tcp: refused")
	require.Empty(t, handlers)
	require.True(t, closed, "the caller never defers this closer, so legacyHandlers owns it")
	require.NotNil(t, closeDB)
	closeDB()
}

func TestLegacyHandlers_AlertRuleListingRequiresTenantRoute(t *testing.T) {
	unavailable := errors.New("database unavailable")
	for _, tc := range []struct {
		name                 string
		providerErr, wantErr error
	}{
		{"not configured", ErrLegacyDBNotConfigured, ErrLegacyDBNotConfigured},
		{"temporarily unavailable", unavailable, unavailable},
		{"permanently deleted", legacysql.ErrNamespaceDeleted, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withFactory(t, func(context.Context, *runner.Runtime) (legacysql.LegacyDatabaseProvider, func(), error) {
				return func(context.Context) (*legacysql.LegacyDatabaseHelper, error) { return nil, tc.providerErr }, nil, nil
			})
			handlers, closeDB, err := legacyHandlers(t.Context(), testRuntime(time.Hour))
			require.NoError(t, err)
			defer closeDB()
			children, total, err := handlers[0].Lister.ListChildren(t.Context(), "stacks-123", "folder", cascadedelete.ChildAlertRule, 0, 10)
			require.ErrorIs(t, err, tc.wantErr)
			require.Empty(t, children)
			require.Zero(t, total)
		})
	}
}

func TestCascadeHandlers_UnconfiguredPanelNamespaceKeepsFinalizer(t *testing.T) {
	withFactory(t, func(context.Context, *runner.Runtime) (legacysql.LegacyDatabaseProvider, func(), error) {
		return func(context.Context) (*legacysql.LegacyDatabaseHelper, error) { return nil, ErrLegacyDBNotConfigured }, nil, nil
	})
	now := metav1.Now()
	folder := &foldersv1.Folder{ObjectMeta: metav1.ObjectMeta{
		Namespace: "stacks-123", Name: "folder", DeletionTimestamp: &now,
		Finalizers: []string{foldersv1.CascadeDeleteFinalizer},
	}}
	scheme := runtime.NewScheme()
	scheme.AddKnownTypes(folderGVR.GroupVersion(), &foldersv1.Folder{})
	clients := cascadedelete.NewDynamicClients(dynamicfake.NewSimpleDynamicClient(scheme, folder))
	handlers, closeDB, err := cascadeHandlers(t.Context(), testRuntime(time.Hour), nil, clients)
	require.NoError(t, err)
	defer closeDB()

	r := cascadedelete.Reconciler{Handlers: handlers, Folders: clients}
	_, err = r.Reconcile(t.Context(), folder)
	require.ErrorIs(t, err, ErrLegacyDBNotConfigured)
	got, err := clients.Get(t.Context(), folder.Namespace, folder.Name)
	require.NoError(t, err)
	require.Contains(t, got.Finalizers, foldersv1.CascadeDeleteFinalizer)
	require.NotNil(t, got.Status.CascadeDelete)
	require.Equal(t, foldersv1.FolderCascadeDeleteStatusStateFailed, got.Status.CascadeDelete.State)
	require.Contains(t, got.Status.CascadeDelete.Errors, "list librarypanels: "+ErrLegacyDBNotConfigured.Error())
}

// A factory that opens nothing to close must not panic the operator at shutdown.
func TestLegacyHandlers_NilCloserIsReplaced(t *testing.T) {
	withFactory(t, func(context.Context, *runner.Runtime) (legacysql.LegacyDatabaseProvider, func(), error) {
		return legacysql.NewDatabaseProvider(nil), nil, nil
	})

	handlers, closeDB, err := legacyHandlers(t.Context(), testRuntime(time.Hour))
	require.NoError(t, err)
	require.Len(t, handlers, 2)
	require.NotNil(t, closeDB, "callers defer this unconditionally")
	closeDB()
}

func TestNewRuleStore_CarriesTheRetentionAndTheStacksDatabase(t *testing.T) {
	store := newRuleStore(testRuntime(72*time.Hour), legacysql.NewDatabaseProvider(nil), 0)

	require.Equal(t, 72*time.Hour, store.Cfg.DeletedRuleRetention, "the store stamps this on the rules it soft-deletes")
	require.NotNil(t, store.LegacyDatabaseProvider, "without it the queries run against bare table names")
}

func TestInProcessDeps_UseTheServersDatabaseNotTheFactory(t *testing.T) {
	withFactory(t, func(context.Context, *runner.Runtime) (legacysql.LegacyDatabaseProvider, func(), error) {
		t.Fatal("the registered factory must not run in-process")
		return nil, nil, nil
	})
	deps := &InProcessDeps{LegacyDB: legacysql.NewDatabaseProvider(nil)}

	handlers, closeDB, err := buildCascadeHandlers(t.Context(), testRuntime(time.Hour), deps.openLegacyDB, nil, nil)
	require.NoError(t, err)
	require.Len(t, handlers, 2)
	closeDB()
}

func TestInProcessDeps_WithoutADatabaseStopsStartup(t *testing.T) {
	deps := &InProcessDeps{}

	handlers, closeDB, err := buildCascadeHandlers(t.Context(), testRuntime(time.Hour), deps.openLegacyDB, nil, nil)
	require.ErrorContains(t, err, "legacy database provider")
	require.Empty(t, handlers)
	require.NotNil(t, closeDB, "callers defer this unconditionally")
	closeDB()
}
