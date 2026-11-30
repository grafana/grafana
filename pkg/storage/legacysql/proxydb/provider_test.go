package proxydb

import (
	"context"
	"testing"

	dbproxyv1 "github.com/grafana/grafana/pkg/storage/dbproxy/api/dbproxy/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/storage/dbproxy/sqldriver"
)

func TestProviderConstructionDoesNotQueryAndRejectsContextTransactions(t *testing.T) {
	conn, err := grpc.NewClient("passthrough:///unused", grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	name := registerFixtureDriver("construction", sqldriver.New(dbproxyv1.NewDatabaseProxyServiceClient(conn)))
	provider, engine, err := newProvider(name)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, engine.Close()) })

	ctx := request.WithNamespace(sqldriver.WithQueryName(t.Context(), "usageinsights.dashboard_stats.list"), "stacks-123")
	helper, err := provider(ctx)
	require.NoError(t, err)
	require.Equal(t, "dashboard_usage_sums", helper.Table("dashboard_usage_sums"))
	require.Equal(t, "`dashboard_uid`", helper.DB.Quote("dashboard_uid"))

	called := false
	err = helper.DB.InTransaction(context.Background(), func(context.Context) error {
		called = true
		return nil
	})
	require.ErrorIs(t, err, errContextTransactionsUnsupported)
	require.False(t, called)
}
