package proxydb

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	dbproxyv1 "github.com/grafana/grafana/pkg/storage/dbproxy/api/dbproxy/v1"
	"github.com/grafana/grafana/pkg/storage/dbproxy/sqldriver"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/util/xorm"
	"github.com/grafana/grafana/pkg/util/xorm/core"
)

type fixtureServer struct {
	dbproxyv1.UnimplementedDatabaseProxyServiceServer
	query func(*dbproxyv1.QueryRequest, grpc.ServerStreamingServer[dbproxyv1.QueryResponse]) error
}

var fixtureDriverSequence atomic.Uint64

func registerFixtureDriver(purpose string, proxyDriver driver.Driver) string {
	name := fmt.Sprintf("single-tenant-db-proxy-test-%s-%d-mysql", purpose, fixtureDriverSequence.Add(1))
	core.RegisterDriver(name, core.QueryDriver("mysql"))
	sql.Register(name, proxyDriver)
	return name
}

func (f *fixtureServer) Query(req *dbproxyv1.QueryRequest, stream grpc.ServerStreamingServer[dbproxyv1.QueryResponse]) error {
	return f.query(req, stream)
}

func fixtureProvider(t *testing.T, purpose string, query func(*dbproxyv1.QueryRequest, grpc.ServerStreamingServer[dbproxyv1.QueryResponse]) error) (legacysql.LegacyDatabaseProvider, *xorm.Engine) {
	t.Helper()
	listener := bufconn.Listen(1024 * 1024)
	server := grpc.NewServer()
	dbproxyv1.RegisterDatabaseProxyServiceServer(server, &fixtureServer{query: query})
	go func() { _ = server.Serve(listener) }()
	conn, err := grpc.NewClient("passthrough:///proxydb-test", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
		return listener.DialContext(ctx)
	}))
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, conn.Close())
		server.Stop()
		require.NoError(t, listener.Close())
	})
	return providerFromClient(t, purpose, dbproxyv1.NewDatabaseProxyServiceClient(conn))
}

func providerFromClient(t *testing.T, purpose string, client dbproxyv1.DatabaseProxyServiceClient) (legacysql.LegacyDatabaseProvider, *xorm.Engine) {
	t.Helper()
	name := registerFixtureDriver(purpose, sqldriver.New(client))
	provider, engine, err := newProvider(name)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, engine.Close()) })
	return provider, engine
}

func TestXormSessionsUseCurrentStackAndQueryName(t *testing.T) {
	var mu sync.Mutex
	seen := make(map[string]string)
	mysqlParser := core.QueryDriver("mysql")
	sqliteParser := core.QueryDriver("sqlite3")
	registrySize := core.RegisteredDriverSize()
	provider, engine := fixtureProvider(t, "isolation", func(req *dbproxyv1.QueryRequest, stream grpc.ServerStreamingServer[dbproxyv1.QueryResponse]) error {
		mu.Lock()
		seen[req.Namespace] = req.QueryName
		mu.Unlock()
		if strings.Contains(req.Sql, "SELECT flag") {
			if err := stream.Send(&dbproxyv1.QueryResponse{Columns: []*dbproxyv1.Column{{Name: "flag", ValueType: dbproxyv1.ValueType_VALUE_TYPE_BYTES, DatabaseTypeName: "BIT"}}}); err != nil {
				return err
			}
			return stream.Send(&dbproxyv1.QueryResponse{Rows: []*dbproxyv1.Row{{Values: []*dbproxyv1.Value{{Kind: &dbproxyv1.Value_BytesValue{BytesValue: []byte{1}}}}}}})
		}
		if err := stream.Send(&dbproxyv1.QueryResponse{Columns: []*dbproxyv1.Column{{Name: "dashboard_uid", ValueType: dbproxyv1.ValueType_VALUE_TYPE_STRING}}}); err != nil {
			return err
		}
		return stream.Send(&dbproxyv1.QueryResponse{Rows: []*dbproxyv1.Row{{Values: []*dbproxyv1.Value{{Kind: &dbproxyv1.Value_StringValue{StringValue: req.Namespace}}}}}})
	})
	require.Same(t, core.QueryDriver("mysql"), core.QueryDriver(DriverName))
	require.Equal(t, registrySize+1, core.RegisteredDriverSize())
	require.Equal(t, core.DbType("mysql"), engine.Dialect().DBType())

	type readResult struct {
		namespace string
		rows      []struct {
			DashboardUID string `xorm:"dashboard_uid"`
		}
		err error
	}
	results := make(chan readResult, 2)
	for _, namespace := range []string{"stacks-1", "stacks-2"} {
		go func(namespace string) {
			ctx := request.WithNamespace(sqldriver.WithQueryName(t.Context(), "usageinsights.dashboard_stats.list"), namespace)
			helper, err := provider(ctx)
			if err != nil {
				results <- readResult{namespace: namespace, err: err}
				return
			}
			var rows []struct {
				DashboardUID string `xorm:"dashboard_uid"`
			}
			err = helper.DB.WithDbSession(ctx, func(sess *sqlstore.DBSession) error {
				return sess.Prepare().SQL("SELECT dashboard_uid FROM dashboard_usage_sums WHERE org_id = ?", int64(1)).Find(&rows)
			})
			results <- readResult{namespace: namespace, rows: rows, err: err}
		}(namespace)
	}
	for range 2 {
		result := <-results
		require.NoError(t, result.err)
		require.Len(t, result.rows, 1)
		require.Equal(t, result.namespace, result.rows[0].DashboardUID)
	}
	mu.Lock()
	require.Equal(t, map[string]string{"stacks-1": "usageinsights.dashboard_stats.list", "stacks-2": "usageinsights.dashboard_stats.list"}, seen)
	mu.Unlock()

	ctx := sqldriver.WithQuery(t.Context(), "stacks-3", "direct.sqlx")
	helper, err := provider(ctx)
	require.NoError(t, err)
	var got string
	require.NoError(t, helper.DB.GetSqlxSession().Get(ctx, &got, "SELECT dashboard_uid FROM dashboard_usage_sums WHERE org_id = ?", int64(1)))
	require.Equal(t, "stacks-3", got)
	bitCtx := request.WithNamespace(sqldriver.WithQueryName(t.Context(), "test.bit"), "stacks-3")
	var bitRow struct {
		Flag *int64 `xorm:"BIT flag"`
	}
	require.NoError(t, helper.DB.WithDbSession(bitCtx, func(sess *sqlstore.DBSession) error {
		_, err := sess.SQL("SELECT flag FROM dashboard_usage_sums").Get(&bitRow)
		return err
	}))
	require.NotNil(t, bitRow.Flag)
	require.Equal(t, int64(1), *bitRow.Flag)

	extra, err := engine.NewDB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, extra.Close()) })
	rows, err := extra.QueryContext(sqldriver.WithQuery(t.Context(), "stacks-4", "direct.newdb"), "SELECT dashboard_uid")
	require.NoError(t, err)
	require.True(t, rows.Next())
	require.NoError(t, rows.Scan(&got))
	require.Equal(t, "stacks-4", got)
	require.NoError(t, rows.Close())
	require.NoError(t, engine.Close())
	err = helper.DB.GetSqlxSession().Get(ctx, &got, "SELECT dashboard_uid")
	require.ErrorContains(t, err, "database is closed")
	rows, err = extra.QueryContext(sqldriver.WithQuery(t.Context(), "stacks-5", "direct.newdb.after-close"), "SELECT dashboard_uid")
	require.NoError(t, err)
	require.True(t, rows.Next())
	require.NoError(t, rows.Scan(&got))
	require.Equal(t, "stacks-5", got)
	require.NoError(t, rows.Close())
	require.NoError(t, extra.Close())
	require.Same(t, mysqlParser, core.QueryDriver("mysql"))
	require.Same(t, sqliteParser, core.QueryDriver("sqlite3"))
	require.Equal(t, registrySize+1, core.RegisteredDriverSize())
}

func TestWithDbSessionRequiresAttributionBeforeCallback(t *testing.T) {
	var attempts atomic.Int32
	provider, engine := fixtureProvider(t, "metadata", func(*dbproxyv1.QueryRequest, grpc.ServerStreamingServer[dbproxyv1.QueryResponse]) error {
		attempts.Add(1)
		return fmt.Errorf("unexpected query")
	})
	helper, err := provider(t.Context())
	require.NoError(t, err)
	called := false
	err = helper.DB.WithDbSession(t.Context(), func(*sqlstore.DBSession) error { called = true; return nil })
	require.ErrorContains(t, err, "namespace")
	err = helper.DB.WithDbSession(request.WithNamespace(t.Context(), "stacks-1"), func(*sqlstore.DBSession) error { called = true; return nil })
	require.ErrorContains(t, err, "query name")
	require.False(t, called)
	_, err = engine.DB().QueryContext(t.Context(), "SELECT 1")
	require.ErrorContains(t, err, "namespace")
	var n int64
	err = helper.DB.GetSqlxSession().Get(t.Context(), &n, "SELECT 1")
	require.ErrorContains(t, err, "namespace")
	transactionCtx := context.WithValue(request.WithNamespace(sqldriver.WithQueryName(t.Context(), "test.transaction"), "stacks-1"), sqlstore.ContextSessionKey{}, &sqlstore.DBSession{})
	err = helper.DB.WithDbSession(transactionCtx, func(*sqlstore.DBSession) error { called = true; return nil })
	require.ErrorContains(t, err, "transaction")
	require.False(t, called)
	supported, err := helper.DB.RecursiveQueriesAreSupported()
	require.False(t, supported)
	require.ErrorContains(t, err, "unsupported")
	ctx, cancel := context.WithCancel(request.WithNamespace(sqldriver.WithQueryName(t.Context(), "test.cancel"), "stacks-1"))
	cancel()
	err = helper.DB.WithDbSession(ctx, func(*sqlstore.DBSession) error { called = true; return nil })
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, called)
	require.Zero(t, attempts.Load())
}

func TestSessionQueryReturnsLateStreamFailure(t *testing.T) {
	var attempts atomic.Int32
	provider, _ := fixtureProvider(t, "query-late-error", func(req *dbproxyv1.QueryRequest, stream grpc.ServerStreamingServer[dbproxyv1.QueryResponse]) error {
		attempts.Add(1)
		if err := stream.Send(&dbproxyv1.QueryResponse{Columns: []*dbproxyv1.Column{{Name: "dashboard_uid", ValueType: dbproxyv1.ValueType_VALUE_TYPE_STRING}}}); err != nil {
			return err
		}
		if err := stream.Send(&dbproxyv1.QueryResponse{Rows: []*dbproxyv1.Row{
			{Values: []*dbproxyv1.Value{{Kind: &dbproxyv1.Value_StringValue{StringValue: "dashboard-a"}}}},
			{Values: []*dbproxyv1.Value{{Kind: &dbproxyv1.Value_StringValue{StringValue: "dashboard-b"}}}},
		}}); err != nil {
			return err
		}
		if req.QueryName == "test.query.late" {
			return status.Error(codes.FailedPrecondition, "late query failure")
		}
		return nil
	})
	ctx := request.WithNamespace(sqldriver.WithQueryName(t.Context(), "test.query.late"), "stacks-123")
	helper, err := provider(ctx)
	require.NoError(t, err)
	var rows []map[string][]byte
	err = helper.DB.WithDbSession(ctx, func(sess *sqlstore.DBSession) error {
		rows, err = sess.Query("SELECT dashboard_uid FROM dashboard_usage_sums")
		return err
	})
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	require.ErrorContains(t, err, "late query failure")
	require.Nil(t, rows)
	require.EqualValues(t, 1, attempts.Load())

	successCtx := request.WithNamespace(sqldriver.WithQueryName(t.Context(), "test.query.success"), "stacks-123")
	err = helper.DB.WithDbSession(successCtx, func(sess *sqlstore.DBSession) error {
		rows, err = sess.Query("SELECT dashboard_uid FROM dashboard_usage_sums")
		return err
	})
	require.NoError(t, err)
	require.Equal(t, []map[string][]byte{
		{"dashboard_uid": []byte("dashboard-a")},
		{"dashboard_uid": []byte("dashboard-b")},
	}, rows)
	require.EqualValues(t, 2, attempts.Load())
}
