package folder

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/operators/runner"
	"github.com/grafana/grafana/pkg/services/folder/cascadedelete"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
)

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
	return &runner.Runtime{Cfg: cfg}
}

func TestLegacyHandlers_NoneWithoutAFactory(t *testing.T) {
	withFactory(t, nil)

	handlers, closeDB, err := legacyHandlers(context.Background(), testRuntime(time.Hour))
	require.NoError(t, err)
	require.Empty(t, handlers, "the cascade covers unified storage only")
	require.NotNil(t, closeDB, "callers defer this unconditionally")
	closeDB()
}

func TestLegacyHandlers_NoneWhenTheFactoryReturnsNoProvider(t *testing.T) {
	closed := false
	withFactory(t, func(context.Context, *runner.Runtime) (legacysql.LegacyDatabaseProvider, func(), error) {
		return nil, func() { closed = true }, nil
	})

	handlers, closeDB, err := legacyHandlers(context.Background(), testRuntime(time.Hour))
	require.NoError(t, err)
	require.Empty(t, handlers, "an unconfigured legacy database turns the feature off")
	closeDB()
	require.True(t, closed, "the factory's closer still runs")
}

func TestLegacyHandlers_AlertRuleHandlerWhenAProviderIsOpen(t *testing.T) {
	withFactory(t, func(context.Context, *runner.Runtime) (legacysql.LegacyDatabaseProvider, func(), error) {
		return legacysql.NewDatabaseProvider(nil), func() {}, nil
	})

	handlers, closeDB, err := legacyHandlers(context.Background(), testRuntime(time.Hour))
	require.NoError(t, err)
	defer closeDB()
	require.Len(t, handlers, 1)
	require.Equal(t, cascadedelete.ChildAlertRule, handlers[0].Kind)
	require.NotNil(t, handlers[0].Lister)
	require.NotNil(t, handlers[0].Deleter)
}

func TestLegacyHandlers_FactoryErrorStopsStartup(t *testing.T) {
	closed := false
	withFactory(t, func(context.Context, *runner.Runtime) (legacysql.LegacyDatabaseProvider, func(), error) {
		return nil, func() { closed = true }, errors.New("dial tcp: refused")
	})

	handlers, closeDB, err := legacyHandlers(context.Background(), testRuntime(time.Hour))
	require.ErrorContains(t, err, "open legacy database")
	require.ErrorContains(t, err, "dial tcp: refused")
	require.Empty(t, handlers)
	require.True(t, closed, "the caller never defers this closer, so legacyHandlers owns it")
	require.NotNil(t, closeDB)
	closeDB()
}

// A factory that opens nothing to close must not panic the operator at shutdown.
func TestLegacyHandlers_NilCloserIsReplaced(t *testing.T) {
	withFactory(t, func(context.Context, *runner.Runtime) (legacysql.LegacyDatabaseProvider, func(), error) {
		return legacysql.NewDatabaseProvider(nil), nil, nil
	})

	handlers, closeDB, err := legacyHandlers(context.Background(), testRuntime(time.Hour))
	require.NoError(t, err)
	require.Len(t, handlers, 1)
	require.NotNil(t, closeDB, "callers defer this unconditionally")
	closeDB()
}

func TestNewRuleStore_CarriesTheRetentionAndTheStacksDatabase(t *testing.T) {
	store := newRuleStore(testRuntime(72*time.Hour), legacysql.NewDatabaseProvider(nil))

	require.Equal(t, 72*time.Hour, store.Cfg.DeletedRuleRetention, "the store stamps this on the rules it soft-deletes")
	require.NotNil(t, store.LegacyDatabaseProvider, "without it the queries run against bare table names")
}
