package sqlstore

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/dlmiddlecote/sqlstats"
	"github.com/go-sql-driver/mysql"
	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"

	"github.com/grafana/grafana/pkg/util/sqlite"
	"github.com/grafana/grafana/pkg/util/xorm"
	"github.com/grafana/grafana/pkg/util/xorm/core"

	"github.com/grafana/grafana/pkg/bus"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/registry"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/sqlstore/migrations"
	"github.com/grafana/grafana/pkg/services/sqlstore/migrator"
	"github.com/grafana/grafana/pkg/services/sqlstore/session"
	"github.com/grafana/grafana/pkg/services/sqlstore/sqlutil"
	"github.com/grafana/grafana/pkg/services/stats"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
)

// ContextSessionKey is used as key to save values in `context.Context`
type ContextSessionKey struct{}

// ServiceName is the name used to register SQLStore in the background services
// dependency graph. It must match the type name produced by the background-services
// adapter (reflect.TypeOf(*SQLStore).String()).
const ServiceName = "*sqlstore.SQLStore"

const (
	mysqlErrParse           uint16 = 1064
	mysqlErrNotSupportedYet uint16 = 1235
)

type SQLStore struct {
	cfg      *setting.Cfg
	features featuremgmt.FeatureToggles
	// skipCloseOnShutdown disables closing the underlying xorm engine in Run.
	// Set for the shared test SQLStore, which is reused across multiple
	// server lifecycles within a single test binary.
	skipCloseOnShutdown bool
	sqlxsession         *session.SessionDB

	bus                          bus.Bus
	dbCfg                        *DatabaseConfig
	engine                       *xorm.Engine
	log                          log.Logger
	dialect                      migrator.Dialect
	migrations                   registry.DatabaseMigrator
	tracer                       tracing.Tracer
	recursiveQueriesAreSupported *bool
	recursiveQueriesMu           sync.Mutex
}

func ProvideService(cfg *setting.Cfg,
	features featuremgmt.FeatureToggles,
	migrations registry.DatabaseMigrator,
	bus bus.Bus, tracer tracing.Tracer) (*SQLStore, error) {
	// This change will make xorm use an empty default schema for postgres and
	// by that mimic the functionality of how it was functioning before
	// xorm's changes above.
	xorm.DefaultPostgresSchema = ""
	s, err := newStore(cfg, nil, features, migrations, bus, tracer)
	if err != nil {
		return nil, err
	}

	if err := s.Migrate(s.dbCfg.MigrationLock); err != nil {
		return nil, err
	}

	if err := s.Reset(); err != nil {
		return nil, err
	}
	s.tracer = tracer

	return s, nil
}

func ProvideServiceForTests(t sqlutil.ITestDB, cfg *setting.Cfg, features featuremgmt.FeatureToggles, bus bus.Bus, migrations registry.DatabaseMigrator) (*SQLStore, error) {
	if _, ok := t.(sqlutil.TestDBPeer); ok {
		return newTestDBPeerStore(cfg, features, migrations, bus)
	}
	ss, err := initTestDB(t, cfg, features, migrations, bus, InitTestDBOpt{})
	if err != nil {
		return nil, err
	}
	// The test SQLStore is a process-wide singleton that outlives any
	// individual server lifecycle (see initTestDB/CleanupTestDB). Closing the
	// engine on shutdown would break subsequent tests that reuse it.
	ss.skipCloseOnShutdown = true
	return ss, nil
}

// NewSQLStoreWithoutSideEffects creates a new *SQLStore without side-effects such as
// running database migrations and/or ensuring main org and admin user exists.
func NewSQLStoreWithoutSideEffects(cfg *setting.Cfg,
	features featuremgmt.FeatureToggles,
	bus bus.Bus, tracer tracing.Tracer) (*SQLStore, error) {
	cfgDBSection := cfg.Raw.Section("database")
	cfgDBSection.Key("ensure_default_org_and_user").SetValue("false")
	return newStore(cfg, nil, features, nil, bus, tracer)
}

func newStore(cfg *setting.Cfg, engine *xorm.Engine, features featuremgmt.FeatureToggles,
	migrations registry.DatabaseMigrator, bus bus.Bus, tracer tracing.Tracer) (*SQLStore, error) {
	ss := &SQLStore{
		cfg:        cfg,
		log:        log.New("sqlstore"),
		migrations: migrations,
		bus:        bus,
		tracer:     tracer,
		features:   features,
	}

	if err := ss.initEngine(engine); err != nil {
		return nil, fmt.Errorf("%v: %w", "failed to connect to database", err)
	}

	ss.dialect = migrator.NewDialect(ss.engine.DriverName())

	// if err := ss.Reset(); err != nil {
	// 	return nil, err
	// }
	// // Make sure the changes are synced, so they get shared with eventual other DB connections
	// // XXX: Why is this only relevant when not skipping migrations?
	// if !ss.dbCfg.SkipMigrations {
	// 	if err := ss.Sync(); err != nil {
	// 		return nil, err
	// 	}
	// }

	return ss, nil
}

// Migrate performs database migrations.
// Has to be done in a second phase (after initialization), since other services can register migrations during
// the initialization phase.
func (ss *SQLStore) Migrate(isDatabaseLockingEnabled bool) error {
	if ss.dbCfg.SkipMigrations || ss.migrations == nil {
		return nil
	}

	migrator := migrator.NewMigrator(ss.engine, ss.cfg)
	ss.migrations.AddMigration(migrator)

	if err := prometheus.Register(migrator); err != nil {
		ss.log.Warn("Failed to register migrator metrics", "error", err)
	}

	ctx, span := ss.tracer.Start(context.Background(), "SQLStore.Migrate")
	defer span.End()

	return migrator.RunMigrations(ctx, isDatabaseLockingEnabled, ss.dbCfg.MigrationLockAttemptTimeout)
}

// Run is the background service lifecycle hook. It blocks until the provided
// context is cancelled (i.e. Grafana shutdown), then closes the underlying
// xorm engine so the database driver can send a clean disconnect (e.g. the
// Postgres protocol-level Terminate message) and release pooled connections.
//
// SQLStore is wired into the background-services dependency graph such that
// every other background service (and Core) transitively depends on it,
// guaranteeing this Close runs last during shutdown.
func (ss *SQLStore) Run(ctx context.Context) error {
	<-ctx.Done()
	if ss.skipCloseOnShutdown {
		return nil
	}
	ss.log.Info("Closing database engine")
	if err := ss.engine.Close(); err != nil {
		ss.log.Error("Failed to close database engine", "error", err)
		return err
	}
	return nil
}

// Reset resets database state.
// If default org and user creation is enabled, it will be ensured they exist in the database.
func (ss *SQLStore) Reset() error {
	if ss.dbCfg.EnsureDefaultOrgAndUser {
		return ss.ensureMainOrgAndAdminUser(false)
	}
	return nil
}

// Quote quotes the value in the used SQL dialect
func (ss *SQLStore) Quote(value string) string {
	return ss.engine.Quote(value)
}

// GetDialect return the dialect
func (ss *SQLStore) GetDialect() migrator.Dialect {
	return ss.dialect
}

func (ss *SQLStore) GetDBType() core.DbType {
	return ss.engine.Dialect().DBType()
}

func (ss *SQLStore) GetEngine() *xorm.Engine {
	return ss.engine
}

func (ss *SQLStore) Bus() bus.Bus {
	return ss.bus
}

func (ss *SQLStore) GetSqlxSession() *session.SessionDB {
	if ss.sqlxsession == nil {
		ss.sqlxsession = session.GetSession(sqlx.NewDb(ss.engine.DB().DB, ss.GetDialect().DriverName()))
	}
	return ss.sqlxsession
}

func (ss *SQLStore) ensureMainOrgAndAdminUser(test bool) error {
	ctx := context.Background()
	err := ss.WithTransactionalDbSession(ctx, func(sess *DBSession) error {
		ss.log.Debug("Ensuring main org and admin user exist")

		// If this is a test database, don't exit early when any user is found.
		if !test {
			var stats stats.SystemUserCountStats
			// TODO: Should be able to rename "Count" to "count", for more standard SQL style
			// Just have to make sure it gets deserialized properly into models.SystemUserCountStats
			rawSQL := `SELECT COUNT(id) AS Count FROM ` + ss.dialect.Quote("user")
			if _, err := sess.SQL(rawSQL).Get(&stats); err != nil {
				return fmt.Errorf("could not determine if admin user exists: %w", err)
			}
			if stats.Count > 0 {
				return nil
			}
		}

		// ensure admin user
		if !ss.cfg.DisableInitAdminCreation {
			ss.log.Debug("Creating default admin user")

			if _, err := ss.createUser(ctx, sess, user.CreateUserCommand{
				Login:    ss.cfg.AdminUser,
				Email:    ss.cfg.AdminEmail,
				Password: user.Password(ss.cfg.AdminPassword),
				IsAdmin:  true,
			}); err != nil {
				return fmt.Errorf("failed to create admin user: %w", err)
			}

			ss.log.Info("Created default admin", "user", ss.cfg.AdminUser)
		}

		ss.log.Debug("Creating default org", "name", mainOrgName)
		if _, err := ss.getOrCreateOrg(sess, mainOrgName); err != nil {
			return fmt.Errorf("failed to create default organization: %w", err)
		}

		ss.log.Info("Created default organization")
		return nil
	})

	return err
}

// initEngine initializes ss.engine.
func (ss *SQLStore) initEngine(engine *xorm.Engine) error {
	if ss.engine != nil {
		ss.log.Debug("Already connected to database")
		return nil
	}

	dbCfg, err := NewDatabaseConfig(ss.cfg, ss.features)
	if err != nil {
		return err
	}

	ss.dbCfg = dbCfg

	if ss.cfg.DatabaseInstrumentQueries {
		ss.dbCfg.Type = WrapDatabaseDriverWithHooks(ss.dbCfg.Type, ss.tracer)
	}

	ss.log.Info("Connecting to DB", "dbtype", ss.dbCfg.Type)
	if ss.dbCfg.AzureEntraAuth {
		ss.log.Info("Signing in to the database with Microsoft Entra ID access tokens")
	}
	if ss.dbCfg.Type == migrator.SQLite {
		ss.log.Info("Using SQLite driver", "driver", sqlite.DriverType())
	}
	if ss.dbCfg.Type == migrator.SQLite && strings.HasPrefix(ss.dbCfg.ConnectionString, "file:") &&
		!strings.HasPrefix(ss.dbCfg.ConnectionString, "file::memory:") {
		_, err := os.Stat(ss.dbCfg.Path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("can't check for existence of %q: %w", ss.dbCfg.Path, err)
		}
		exists := err == nil

		const perms = 0o640
		if !exists {
			ss.log.Info("Creating SQLite database file", "path", ss.dbCfg.Path)
			f, err := os.OpenFile(ss.dbCfg.Path, os.O_CREATE|os.O_RDWR, perms)
			if err != nil {
				return fmt.Errorf("failed to create SQLite database file %q: %w", ss.dbCfg.Path, err)
			}
			if err := f.Close(); err != nil {
				return fmt.Errorf("failed to create SQLite database file %q: %w", ss.dbCfg.Path, err)
			}
		} else {
			fi, err := os.Lstat(ss.dbCfg.Path)
			if err != nil {
				return fmt.Errorf("failed to stat SQLite database file %q: %w", ss.dbCfg.Path, err)
			}
			m := fi.Mode() & os.ModePerm
			if m|perms != perms {
				ss.log.Warn("SQLite database file has broader permissions than it should",
					"path", ss.dbCfg.Path, "mode", m, "expected", os.FileMode(perms))
			}
		}
	}
	if engine == nil {
		// Ensure that parseTime is enabled for MySQL
		if strings.Contains(ss.dbCfg.Type, migrator.MySQL) && !strings.Contains(ss.dbCfg.ConnectionString, "parseTime=") {
			if strings.Contains(ss.dbCfg.ConnectionString, "?") {
				ss.dbCfg.ConnectionString += "&parseTime=true"
			} else {
				ss.dbCfg.ConnectionString += "?parseTime=true"
			}
		}

		var err error
		engine, err = ss.openEngine(ss.dbCfg.ConnectionString)
		if err != nil {
			return err
		}
		// Only for MySQL or MariaDB, verify we can connect with the current connection string's system var for transaction isolation.
		// If not, create a new engine with a compatible connection string.
		if ss.dbCfg.Type == migrator.MySQL {
			engine, err = ss.ensureTransactionIsolationCompatibility(engine, ss.dbCfg.ConnectionString)
			if err != nil {
				return err
			}
		}
	}

	engine.SetMaxOpenConns(ss.dbCfg.MaxOpenConn)
	engine.SetMaxIdleConns(ss.dbCfg.MaxIdleConn)
	engine.SetConnMaxLifetime(time.Second * time.Duration(ss.dbCfg.ConnMaxLifetime))

	// configure sql logging
	debugSQL := ss.cfg.Raw.Section("database").Key("log_queries").MustBool(false)
	if !debugSQL {
		engine.SetLogger(&xorm.DiscardLogger{})
	} else {
		// add stack to database calls to be able to see what repository initiated queries. Top 7 items from the stack as they are likely in the xorm library.
		engine.SetLogger(NewXormLogger(log.LvlInfo, log.WithSuffix(log.New("sqlstore.xorm"), log.CallerContextKey, log.StackCaller(log.DefaultCallerDepth))))
		engine.ShowSQL(true)
		engine.ShowExecTime(true)
	}

	// initialize and register metrics wrapper around the *sql.DB
	db := engine.DB().DB

	if err := prometheus.Register(collectors.NewDBStatsCollector(db, "grafana")); err != nil {
		ss.log.Warn("Failed to register 'Prometheus collector' sqlstore stats collector", "error", err)
	}

	// TODO(@macabu/2026-03-04): Remove on G14 as these metrics are the same as the ones above.
	if ss.cfg.DatabaseRegisterDeprecatedMetrics {
		if err := prometheus.Register(sqlstats.NewStatsCollector("grafana", db)); err != nil {
			ss.log.Warn("Failed to register 'sqlstats' sqlstore stats collector", "error", err)
		}
		if err := prometheus.Register(newSQLStoreMetrics(db)); err != nil {
			ss.log.Warn("Failed to register 'Grafana legacy' sqlstore metrics", "error", err)
		}
	}

	ss.engine = engine
	return nil
}

// The transaction_isolation system variable isn't compatible with MySQL < 5.7.20 or MariaDB. If we get an error saying this
// system variable is unknown, then replace it with it's older version tx_isolation which is compatible with MySQL < 5.7.20 and MariaDB.
func (ss *SQLStore) ensureTransactionIsolationCompatibility(engine *xorm.Engine, connectionString string) (*xorm.Engine, error) {
	var result string
	_, err := engine.SQL("SELECT 1").Get(&result)

	if mysqlError, ok := errors.AsType[*mysql.MySQLError](err); ok {
		// if there was an error due to transaction isolation
		if strings.Contains(mysqlError.Message, "Unknown system variable 'transaction_isolation'") {
			ss.log.Debug("transaction_isolation system var is unknown, overriding in connection string with tx_isolation instead")
			// replace with compatible system var for transaction isolation
			connectionString = strings.ReplaceAll(connectionString, "&transaction_isolation", "&tx_isolation")
			// recreate the xorm engine with new connection string that is compatible
			engine, err = ss.openEngine(connectionString)
			if err != nil {
				return nil, err
			}
		}
	} else if err != nil {
		return nil, err
	}

	return engine, nil
}

// openEngine opens an engine for the configured database with the given connection string.
func (ss *SQLStore) openEngine(connectionString string) (*xorm.Engine, error) {
	var wrapDriver func(driver.Driver) driver.Driver
	if ss.cfg.DatabaseInstrumentQueries {
		wrapDriver = func(d driver.Driver) driver.Driver { return wrapDriverWithHooks(d, ss.tracer) }
	}
	return ss.dbCfg.openEngine(ss.dbCfg.Type, connectionString, wrapDriver)
}

func (ss *SQLStore) GetMigrationLockAttemptTimeout() int {
	return ss.dbCfg.MigrationLockAttemptTimeout
}

func (ss *SQLStore) RecursiveQueriesAreSupported() (bool, error) {
	ss.recursiveQueriesMu.Lock()
	defer ss.recursiveQueriesMu.Unlock()
	if ss.recursiveQueriesAreSupported != nil {
		return *ss.recursiveQueriesAreSupported, nil
	}
	recursiveQueriesAreSupported := func() (bool, error) {
		var result []int
		if err := ss.WithDbSession(context.Background(), func(sess *DBSession) error {
			recQry := `WITH RECURSIVE cte (n) AS
			(
			SELECT 1
			UNION ALL
			SELECT n + 1 FROM cte WHERE n < 2
			)
			SELECT * FROM cte;
		`
			err := sess.SQL(recQry).Find(&result)
			return err
		}); err != nil {
			if driverErr, ok := errors.AsType[*mysql.MySQLError](err); ok {
				if driverErr.Number == mysqlErrParse || driverErr.Number == mysqlErrNotSupportedYet {
					return false, nil
				}
			}
			return false, err
		}
		return true, nil
	}

	areSupported, err := recursiveQueriesAreSupported()
	if err != nil {
		return false, err
	}
	ss.recursiveQueriesAreSupported = &areSupported
	return *ss.recursiveQueriesAreSupported, nil
}

var testSQLStoreSetup = false
var testSQLStore *SQLStore
var testSQLStoreMutex sync.Mutex
var testSQLStoreCleanup []func()

// InitTestDBOpt contains options for InitTestDB.
type InitTestDBOpt struct {
	FeatureFlags []string
	Cfg          *setting.Cfg
}

// InitTestDBWithMigration initializes the test DB given custom migrations.
//
// Deprecated: use NewTestStore with WithMigrator instead. It gives each test
// an isolated, temporary database instead of sharing one database with
// truncation between tests. New calls fail lint (staticcheck SA1019).
func InitTestDBWithMigration(t sqlutil.ITestDB, migration registry.DatabaseMigrator, opts ...InitTestDBOpt) *SQLStore {
	t.Helper()
	features := getFeaturesForTesting(opts...)
	cfg := getCfgForTesting(opts...)
	store, err := initTestDB(t, cfg, features, migration, bus.ProvideBus(tracing.InitializeTracerForTest()), opts...)
	if err != nil {
		t.Fatalf("failed to initialize sql store: %s", err)
	}
	return store
}

// InitTestDB initializes the test DB.
//
// Deprecated: use NewTestStore instead. It gives each test an isolated,
// temporary database instead of sharing one database with truncation between
// tests, which also allows tests to run in parallel. New calls fail lint
// (staticcheck SA1019).
func InitTestDB(t sqlutil.ITestDB, opts ...InitTestDBOpt) (*SQLStore, *setting.Cfg) {
	t.Helper()
	features := getFeaturesForTesting(opts...)
	cfg := getCfgForTesting(opts...)

	store, err := initTestDB(t, cfg, features, migrations.ProvideOSSMigrations(features),
		bus.ProvideBus(tracing.InitializeTracerForTest()), opts...)
	if err != nil {
		t.Fatalf("failed to initialize sql store: %s", err)
	}
	return store, store.cfg
}

func SetupTestDB() {
	testSQLStoreMutex.Lock()
	defer testSQLStoreMutex.Unlock()
	if testSQLStoreSetup {
		fmt.Printf("ERROR: Test DB already set up, SetupTestDB called twice\n")
		os.Exit(1)
	}
	testSQLStoreSetup = true
}

func CleanupTestDB() {
	testSQLStoreMutex.Lock()
	defer testSQLStoreMutex.Unlock()
	if !testSQLStoreSetup {
		fmt.Printf("ERROR: Test DB not set up, SetupTestDB not called\n")
		os.Exit(1)
	}
	if testSQLStore != nil {
		if err := testSQLStore.GetEngine().Close(); err != nil {
			fmt.Printf("Failed to close testSQLStore engine: %s\n", err)
		}

		for _, cleanup := range testSQLStoreCleanup {
			cleanup()
		}

		testSQLStoreCleanup = []func(){}
		testSQLStore = nil
	}
}

func getCfgForTesting(opts ...InitTestDBOpt) *setting.Cfg {
	cfg := setting.NewCfg()
	for _, opt := range opts {
		if len(opt.FeatureFlags) > 0 {
			cfg = opt.Cfg
		}
	}
	return cfg
}

func getFeaturesForTesting(opts ...InitTestDBOpt) featuremgmt.FeatureToggles {
	featureKeys := []any{
		featuremgmt.FlagPanelTitleSearch,
	}
	for _, opt := range opts {
		if len(opt.FeatureFlags) > 0 {
			for _, f := range opt.FeatureFlags {
				featureKeys = append(featureKeys, f)
			}
		}
	}
	return featuremgmt.WithFeatures(featureKeys...)
}

//nolint:gocyclo
func initTestDB(t sqlutil.ITestDB, testCfg *setting.Cfg,
	features featuremgmt.FeatureToggles,
	migration registry.DatabaseMigrator,
	bus bus.Bus,
	opts ...InitTestDBOpt) (*SQLStore, error) {
	testSQLStoreMutex.Lock()
	defer testSQLStoreMutex.Unlock()
	if !testSQLStoreSetup {
		t.Fatalf(`

ERROR: Test DB not set up, are you missing TestMain?

https://github.com/grafana/grafana/blob/main/contribute/backend/style-guide.md

Example:

package mypkg

import (
	"testing"

	"github.com/grafana/grafana/pkg/tests/testsuite"
)

func TestMain(m *testing.M) {
	testsuite.Run(m)
}

`)
		os.Exit(1)
	}

	if len(opts) == 0 {
		cfgDBSec := testCfg.Raw.Section("database")
		cfgDBSec.Key("ensure_default_org_and_user").SetValue("false")
	}

	if testSQLStore == nil {
		dbType := sqlutil.GetTestDBType()

		cfgDBSec := testCfg.Raw.Section("database")
		cfgDBSec.Key("type").SetValue(dbType)

		testDB, err := sqlutil.GetTestDB(dbType)
		if err != nil {
			return nil, err
		}

		cfgDBSec.Key("connection_string").SetValue(testDB.ConnStr)
		cfgDBSec.Key("path").SetValue(testDB.Path)

		testSQLStoreCleanup = append(testSQLStoreCleanup, testDB.Cleanup)

		// useful if you already have a database that you want to use for tests.
		// cannot just set it on testSQLStore as it overrides the config in Init
		if _, present := os.LookupEnv("SKIP_MIGRATIONS"); present {
			cfgDBSec.Key("skip_migrations").SetValue("true")
		}
		// need to get engine to clean db before we init
		engine, err := xorm.NewEngine(dbType, testDB.ConnStr)
		if err != nil {
			return nil, err
		}

		engine.DatabaseTZ = time.UTC
		engine.TZLocation = time.UTC

		tracer := tracing.InitializeTracerForTest()
		testSQLStore, err = newStore(testCfg, engine, features, migration, bus, tracer)
		if err != nil {
			return nil, err
		}

		if err := testSQLStore.Migrate(false); err != nil {
			return nil, err
		}
	}

	// nolint:staticcheck
	testSQLStore.cfg.IsFeatureToggleEnabled = features.IsEnabledGlobally

	skipTruncate := false
	if skip, present := os.LookupEnv("SKIP_DB_TRUNCATE"); present {
		skipTruncate = strings.ToLower(skip) == "true"
	}
	if !skipTruncate {
		if err := testSQLStore.dialect.TruncateDBTables(testSQLStore.GetEngine()); err != nil {
			return nil, err
		}
		testSQLStore.engine.ResetSequenceGenerator()
	}

	if err := testSQLStore.Reset(); err != nil {
		return nil, err
	}

	// The store outlives the server that created it, so events published after a
	// commit must go to the bus of the server now using it, where its listeners are.
	if bus != nil {
		testSQLStore.bus = bus
	}

	return testSQLStore, nil
}

// newTestDBPeerStore connects another server to the shared test database.
func newTestDBPeerStore(cfg *setting.Cfg, features featuremgmt.FeatureToggles, migrations registry.DatabaseMigrator, bus bus.Bus) (*SQLStore, error) {
	testSQLStoreMutex.Lock()
	ready := testSQLStore != nil
	testSQLStoreMutex.Unlock()
	if !ready {
		return nil, errors.New("a test DB peer needs another server to set up the test database first")
	}

	dbType := sqlutil.GetTestDBType()
	if dbType == migrator.SQLite {
		return nil, errors.New("test DB peers need a server database (MySQL or Postgres)")
	}
	testDB, err := sqlutil.GetTestDB(dbType)
	if err != nil {
		return nil, err
	}
	cfgDBSec := cfg.Raw.Section("database")
	cfgDBSec.Key("type").SetValue(dbType)
	cfgDBSec.Key("connection_string").SetValue(testDB.ConnStr)

	ss, err := newStore(cfg, nil, features, migrations, bus, tracing.InitializeTracerForTest())
	if err != nil {
		return nil, err
	}
	if err := ss.Migrate(ss.dbCfg.MigrationLock); err != nil {
		return nil, err
	}
	if err := ss.Reset(); err != nil {
		return nil, err
	}
	return ss, nil
}
