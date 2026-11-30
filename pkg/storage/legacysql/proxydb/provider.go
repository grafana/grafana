// Package proxydb adapts the single-tenant database proxy to Grafana's legacy
// database interface. The caller owns the engine pool and closes it before
// closing the shared gRPC connection held by the registered driver.
package proxydb

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/bus"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/services/sqlstore/migrator"
	"github.com/grafana/grafana/pkg/services/sqlstore/session"
	"github.com/grafana/grafana/pkg/storage/dbproxy/sqldriver"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/util/xorm"
	"github.com/grafana/grafana/pkg/util/xorm/core"
)

// DriverName differs from the name Grafana Enterprise's former copy of this
// package registers, because xorm panics when a driver name is registered twice.
const DriverName = "grafana-dbproxy-mysql"
const inertDSN = "tcp(localhost:3306)/"

var errNestedTransactionsUnsupported = errors.New("single-tenant database proxy: sessions inside a context transaction are unsupported")
var errContextTransactionsUnsupported = errors.New("single-tenant database proxy: context transactions are unsupported; use WithTransactionalDbSession")
var errRecursiveQueriesUnsupported = errors.New("single-tenant database proxy: recursive-query probing is unsupported")

func init() {
	core.RegisterDriver(DriverName, core.QueryDriver("mysql"))
}

var registerDriverOnce sync.Once

// Option configures a provider.
type Option func(*database)

// WithEventBus publishes the events a transaction queues with
// PublishAfterCommit once it commits. Without a bus they are dropped.
func WithEventBus(events bus.Bus) Option {
	return func(d *database) { d.events = events }
}

// NewProvider binds the process-wide driver and opens its xorm pool without
// making a network query. The caller must reuse the provider and close the
// engine before closing the proxy connection. The driver cannot be rebound.
func NewProvider(proxyDriver driver.Driver, opts ...Option) (legacysql.LegacyDatabaseProvider, *xorm.Engine, error) {
	registered := false
	registerDriverOnce.Do(func() {
		sql.Register(DriverName, proxyDriver)
		registered = true
	})
	if !registered {
		return nil, nil, errors.New("single-tenant database proxy driver is already registered")
	}
	return newProvider(DriverName, opts...)
}

func newProvider(driverName string, opts ...Option) (legacysql.LegacyDatabaseProvider, *xorm.Engine, error) {
	engine, err := xorm.NewEngine(driverName, inertDSN)
	if err != nil {
		return nil, nil, fmt.Errorf("open single-tenant database proxy engine: %w", err)
	}
	engine.DatabaseTZ = time.UTC
	engine.TZLocation = time.UTC
	adapter := &database{engine: engine, dialect: migrator.NewMysqlDialect(), log: log.New("legacysql.proxydb")}
	adapter.sqlx = session.GetSession(sqlx.NewDb(engine.DB().DB, migrator.MySQL))
	for _, opt := range opts {
		opt(adapter)
	}
	return legacysql.NewDatabaseProvider(adapter), engine, nil
}

type database struct {
	engine  *xorm.Engine
	dialect migrator.Dialect
	sqlx    *session.SessionDB
	events  bus.Bus
	log     log.Logger
}

var _ db.DB = (*database)(nil)

// attribute adds the stack namespace and query name that every proxy call
// needs, and fails before any SQL runs when either is missing.
func (d *database) attribute(ctx context.Context, operation string) (context.Context, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("single-tenant database proxy %s: %w", operation, err)
	}
	// A context transaction may belong to another database, so its session
	// must not be reused for proxy queries.
	if sqlstore.IsInTransaction(ctx) {
		return nil, errNestedTransactionsUnsupported
	}
	namespace, ok := request.NamespaceFrom(ctx)
	if !ok || namespace == "" {
		return nil, fmt.Errorf("single-tenant database proxy %s: Kubernetes namespace is required", operation)
	}
	queryName := sqldriver.QueryName(ctx)
	if queryName == "" {
		return nil, fmt.Errorf("single-tenant database proxy %s: query name is required", operation)
	}
	return sqldriver.WithQuery(ctx, namespace, queryName), nil
}

func (d *database) WithDbSession(ctx context.Context, callback sqlstore.DBTransactionFunc) error {
	ctx, err := d.attribute(ctx, "session")
	if err != nil {
		return err
	}
	sess := d.engine.NewSession().Context(ctx)
	defer sess.Close()
	if err := callback(&sqlstore.DBSession{Session: sess}); err != nil {
		return fmt.Errorf("single-tenant database proxy session: %w", err)
	}
	return nil
}

// WithTransactionalDbSession runs callback in one proxy transaction for the
// namespace in ctx. Every statement in it uses the query name in ctx.
//
// It never retries. A commit whose outcome is unknown returns an error that
// matches sqldriver.ErrOutcomeUnknown: the write may have committed, so the
// caller must read the state back before acting again. Callback errors are
// returned unwrapped, so callers can still type-assert them.
func (d *database) WithTransactionalDbSession(ctx context.Context, callback sqlstore.DBTransactionFunc) error {
	ctx, err := d.attribute(ctx, "transaction")
	if err != nil {
		return err
	}
	sess := d.engine.NewSession().Context(ctx)
	defer sess.Close()
	if err := sess.Begin(); err != nil {
		return fmt.Errorf("single-tenant database proxy transaction: begin: %w", err)
	}
	dbSess := &sqlstore.DBSession{Session: sess}
	if err := callback(dbSess); err != nil {
		if rollbackErr := sess.Rollback(); rollbackErr != nil {
			return errors.Join(err, fmt.Errorf("single-tenant database proxy transaction: rollback: %w", rollbackErr))
		}
		return err
	}
	if err := sess.Commit(); err != nil {
		return fmt.Errorf("single-tenant database proxy transaction: commit: %w", err)
	}
	for _, event := range dbSess.AfterCommitEvents() {
		if d.events == nil {
			d.log.FromContext(ctx).Debug("Dropping event after commit: no event bus is configured", "event", fmt.Sprintf("%T", event))
			continue
		}
		if err := d.events.Publish(ctx, event); err != nil {
			d.log.FromContext(ctx).Error("Failed to publish event after commit", "error", err)
		}
	}
	return nil
}

// InTransaction is unsupported: sessions found in a context could belong to
// another database.
func (d *database) InTransaction(context.Context, func(context.Context) error) error {
	return errContextTransactionsUnsupported
}

func (d *database) GetDialect() migrator.Dialect { return d.dialect }
func (d *database) GetDBType() core.DbType       { return core.MYSQL }
func (d *database) GetEngine() *xorm.Engine      { return d.engine }
func (d *database) GetSqlxSession() *session.SessionDB {
	return d.sqlx
}
func (d *database) Quote(value string) string { return d.engine.Quote(value) }
func (d *database) RecursiveQueriesAreSupported() (bool, error) {
	return false, errRecursiveQueriesUnsupported
}
