package proxydb

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/emptypb"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/bus"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	dbproxyv1 "github.com/grafana/grafana/pkg/storage/dbproxy/api/dbproxy/v1"
	"github.com/grafana/grafana/pkg/storage/dbproxy/sqldriver"
	"github.com/grafana/grafana/pkg/storage/legacysql"
)

// txCommand records one command a transaction stream received.
type txCommand struct {
	Kind      string
	Namespace string
	QueryName string
	SQL       string
}

// transactionServer answers every transaction command with success, except
// that commitErr, when set, ends the stream after a commit is received.
type transactionServer struct {
	dbproxyv1.UnimplementedDatabaseProxyServiceServer
	commitErr error

	mu       sync.Mutex
	commands []txCommand
}

func (s *transactionServer) record(c txCommand) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commands = append(s.commands, c)
}

func (s *transactionServer) recorded() []txCommand {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]txCommand(nil), s.commands...)
}

func (s *transactionServer) Transaction(stream grpc.BidiStreamingServer[dbproxyv1.TransactionRequest, dbproxyv1.TransactionResponse]) error {
	ok := &dbproxyv1.TransactionResponse{Result: &dbproxyv1.TransactionResponse_Ok{Ok: &emptypb.Empty{}}}
	for {
		req, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		switch cmd := req.Command.(type) {
		case *dbproxyv1.TransactionRequest_Begin:
			s.record(txCommand{Kind: "begin", Namespace: cmd.Begin.GetNamespace()})
			if err := stream.Send(ok); err != nil {
				return err
			}
		case *dbproxyv1.TransactionRequest_Exec:
			s.record(txCommand{Kind: "exec", QueryName: cmd.Exec.GetQueryName(), SQL: cmd.Exec.GetSql()})
			if err := stream.Send(&dbproxyv1.TransactionResponse{Result: &dbproxyv1.TransactionResponse_Exec{Exec: &dbproxyv1.ExecResponse{RowsAffected: 1}}}); err != nil {
				return err
			}
		case *dbproxyv1.TransactionRequest_Query:
			s.record(txCommand{Kind: "query", QueryName: cmd.Query.GetQueryName(), SQL: cmd.Query.GetSql()})
			schema := &dbproxyv1.TransactionResponse{Result: &dbproxyv1.TransactionResponse_Query{Query: &dbproxyv1.QueryResponse{
				Columns: []*dbproxyv1.Column{{Name: "n", ValueType: dbproxyv1.ValueType_VALUE_TYPE_INT64}},
			}}}
			rows := &dbproxyv1.TransactionResponse{Result: &dbproxyv1.TransactionResponse_Query{Query: &dbproxyv1.QueryResponse{
				Rows: []*dbproxyv1.Row{{Values: []*dbproxyv1.Value{{Kind: &dbproxyv1.Value_Int64Value{Int64Value: 7}}}}},
			}}}
			for _, reply := range []*dbproxyv1.TransactionResponse{schema, rows, ok} {
				if err := stream.Send(reply); err != nil {
					return err
				}
			}
		case *dbproxyv1.TransactionRequest_Commit:
			s.record(txCommand{Kind: "commit"})
			if s.commitErr != nil {
				return s.commitErr
			}
			return stream.Send(ok)
		case *dbproxyv1.TransactionRequest_Rollback:
			s.record(txCommand{Kind: "rollback"})
			return stream.Send(ok)
		default:
			return status.Error(codes.InvalidArgument, "unexpected command")
		}
	}
}

func transactionProvider(t *testing.T, server *transactionServer, opts ...Option) legacysql.LegacyDatabaseProvider {
	t.Helper()
	listener := bufconn.Listen(1024 * 1024)
	grpcServer := grpc.NewServer()
	dbproxyv1.RegisterDatabaseProxyServiceServer(grpcServer, server)
	go func() { _ = grpcServer.Serve(listener) }()
	conn, err := grpc.NewClient("passthrough:///proxydb-transaction-test", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
		return listener.DialContext(ctx)
	}))
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, conn.Close())
		grpcServer.Stop()
		require.NoError(t, listener.Close())
	})
	name := registerFixtureDriver("transaction", sqldriver.New(dbproxyv1.NewDatabaseProxyServiceClient(conn)))
	provider, engine, err := newProvider(name, opts...)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, engine.Close()) })
	return provider
}

type committedEvent struct{ Name string }

func attributed(t *testing.T, queryName string) context.Context {
	return request.WithNamespace(sqldriver.WithQueryName(t.Context(), queryName), "stacks-123")
}

func TestTransactionCommitsInTheRequestStackAndPublishesEvents(t *testing.T) {
	server := &transactionServer{}
	events := bus.ProvideBus(tracing.InitializeTracerForTest())
	var published []string
	events.AddEventListener(func(_ context.Context, e *committedEvent) error {
		published = append(published, e.Name)
		return nil
	})
	provider := transactionProvider(t, server, WithEventBus(events))
	ctx := attributed(t, "pluginsettings.update")
	helper, err := provider(ctx)
	require.NoError(t, err)

	var n int64
	err = helper.DB.WithTransactionalDbSession(ctx, func(sess *sqlstore.DBSession) error {
		if _, err := sess.SQL("SELECT n FROM plugin_setting").Get(&n); err != nil {
			return err
		}
		if _, err := sess.Exec("UPDATE plugin_setting SET enabled = ? WHERE id = ?", true, int64(1)); err != nil {
			return err
		}
		sess.PublishAfterCommit(&committedEvent{Name: "after-commit"})
		require.Empty(t, published, "events wait for the commit")
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, int64(7), n)
	require.Equal(t, []string{"after-commit"}, published)
	require.Equal(t, []txCommand{
		{Kind: "begin", Namespace: "stacks-123"},
		{Kind: "query", QueryName: "pluginsettings.update", SQL: "SELECT n FROM plugin_setting"},
		{Kind: "exec", QueryName: "pluginsettings.update", SQL: "UPDATE plugin_setting SET enabled = ? WHERE id = ?"},
		{Kind: "commit"},
	}, server.recorded())
}

func TestTransactionRollsBackAndReturnsTheCallbackError(t *testing.T) {
	server := &transactionServer{}
	events := bus.ProvideBus(tracing.InitializeTracerForTest())
	published := 0
	events.AddEventListener(func(context.Context, *committedEvent) error {
		published++
		return nil
	})
	provider := transactionProvider(t, server, WithEventBus(events))
	ctx := attributed(t, "pluginsettings.update")
	helper, err := provider(ctx)
	require.NoError(t, err)

	callbackErr := &typedError{}
	err = helper.DB.WithTransactionalDbSession(ctx, func(sess *sqlstore.DBSession) error {
		if _, err := sess.Exec("UPDATE plugin_setting SET enabled = ?", true); err != nil {
			return err
		}
		sess.PublishAfterCommit(&committedEvent{Name: "never"})
		return callbackErr
	})
	// Callers type-assert some errors, such as Kubernetes API statuses.
	require.Same(t, callbackErr, err)
	require.Zero(t, published)
	require.Equal(t, []txCommand{
		{Kind: "begin", Namespace: "stacks-123"},
		{Kind: "exec", QueryName: "pluginsettings.update", SQL: "UPDATE plugin_setting SET enabled = ?"},
		{Kind: "rollback"},
	}, server.recorded())
}

type typedError struct{}

func (*typedError) Error() string { return "typed" }

func TestTransactionCommitWithUnknownOutcomeIsNotRetried(t *testing.T) {
	server := &transactionServer{commitErr: status.Error(codes.Unavailable, "connection lost")}
	events := bus.ProvideBus(tracing.InitializeTracerForTest())
	published := 0
	events.AddEventListener(func(context.Context, *committedEvent) error {
		published++
		return nil
	})
	provider := transactionProvider(t, server, WithEventBus(events))
	ctx := attributed(t, "pluginsettings.update")
	helper, err := provider(ctx)
	require.NoError(t, err)

	calls := 0
	err = helper.DB.WithTransactionalDbSession(ctx, func(sess *sqlstore.DBSession) error {
		calls++
		_, err := sess.Exec("UPDATE plugin_setting SET enabled = ?", true)
		sess.PublishAfterCommit(&committedEvent{Name: "unknown"})
		return err
	})
	require.ErrorIs(t, err, sqldriver.ErrOutcomeUnknown)
	require.Equal(t, 1, calls)
	require.Zero(t, published, "a commit that may not have happened publishes nothing")
	require.Equal(t, []txCommand{
		{Kind: "begin", Namespace: "stacks-123"},
		{Kind: "exec", QueryName: "pluginsettings.update", SQL: "UPDATE plugin_setting SET enabled = ?"},
		{Kind: "commit"},
	}, server.recorded())
}

func TestTransactionWithoutEventBusDropsEvents(t *testing.T) {
	server := &transactionServer{}
	provider := transactionProvider(t, server)
	ctx := attributed(t, "pluginsettings.update")
	helper, err := provider(ctx)
	require.NoError(t, err)

	err = helper.DB.WithTransactionalDbSession(ctx, func(sess *sqlstore.DBSession) error {
		sess.PublishAfterCommit(&committedEvent{Name: "dropped"})
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, []txCommand{{Kind: "begin", Namespace: "stacks-123"}, {Kind: "commit"}}, server.recorded())
}

func TestTransactionRequiresAttributionBeforeBegin(t *testing.T) {
	server := &transactionServer{}
	provider := transactionProvider(t, server)
	helper, err := provider(t.Context())
	require.NoError(t, err)
	called := false
	callback := func(*sqlstore.DBSession) error { called = true; return nil }

	err = helper.DB.WithTransactionalDbSession(t.Context(), callback)
	require.ErrorContains(t, err, "namespace")
	err = helper.DB.WithTransactionalDbSession(request.WithNamespace(t.Context(), "stacks-123"), callback)
	require.ErrorContains(t, err, "query name")

	// A session in the context may belong to another database.
	inOuter := context.WithValue(attributed(t, "pluginsettings.update"), sqlstore.ContextSessionKey{}, &sqlstore.DBSession{})
	err = helper.DB.WithTransactionalDbSession(inOuter, callback)
	require.ErrorIs(t, err, errNestedTransactionsUnsupported)

	canceled, cancel := context.WithCancel(attributed(t, "pluginsettings.update"))
	cancel()
	err = helper.DB.WithTransactionalDbSession(canceled, callback)
	require.ErrorIs(t, err, context.Canceled)

	require.False(t, called)
	require.Empty(t, server.recorded(), "no transaction is opened")
}
