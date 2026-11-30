package proxydb

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/services/sqlstore"
	dbproxyv1 "github.com/grafana/grafana/pkg/storage/dbproxy/api/dbproxy/v1"
	"github.com/grafana/grafana/pkg/storage/dbproxy/sqldriver"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/storage/unified/migrations"
	"github.com/grafana/grafana/pkg/storage/unified/migrations/contract"
)

const testMigrationID = "librarypanels migration"

func TestMigrationStatusAcrossTenantsOnOneProxyPool(t *testing.T) {
	provider, _ := fixtureProvider(t, "migration-status", func(req *dbproxyv1.QueryRequest, stream grpc.ServerStreamingServer[dbproxyv1.QueryResponse]) error {
		if req.Sql != "SELECT COUNT(*) FROM `unifiedstorage_migration_log` WHERE migration_id = ? AND success = ?" ||
			len(req.Parameters) != 2 || req.Parameters[0].GetStringValue() != testMigrationID || !req.Parameters[1].GetBoolValue() {
			return fmt.Errorf("unexpected migration query: %s", req.Sql)
		}
		var count int64
		switch req.Namespace {
		case "stacks-1", "stacks-5", "stacks-7":
			count = 1
		case "stacks-2": // No successful migration.
		case "stacks-3":
			return migrationQueryError("1146", "42S02")
		case "stacks-4":
			return status.Error(codes.PermissionDenied, "migration log not readable")
		case "stacks-6":
			return migrationQueryError("1054", "42S22")
		default:
			return fmt.Errorf("unexpected stack: %s", req.Namespace)
		}
		if err := stream.Send(&dbproxyv1.QueryResponse{Columns: []*dbproxyv1.Column{{Name: "count", ValueType: dbproxyv1.ValueType_VALUE_TYPE_INT64}}}); err != nil {
			return err
		}
		if err := stream.Send(&dbproxyv1.QueryResponse{Rows: []*dbproxyv1.Row{{Values: []*dbproxyv1.Value{{Kind: &dbproxyv1.Value_Int64Value{Int64Value: count}}}}}}); err != nil {
			return err
		}
		switch req.Namespace {
		case "stacks-5":
			return status.Error(codes.Unavailable, "query stream interrupted")
		case "stacks-7":
			return migrationQueryError("1146", "42S02")
		}
		return nil
	})

	for _, tt := range []struct {
		namespace string
		want      contract.StorageMode
		code      codes.Code
	}{
		{"stacks-1", contract.StorageModeUnified, codes.OK},
		{"stacks-2", contract.StorageModeLegacy, codes.OK},
		{"stacks-3", contract.StorageModeLegacy, codes.OK},
		{"stacks-4", contract.StorageModeLegacy, codes.PermissionDenied},
		{"stacks-5", contract.StorageModeLegacy, codes.Unavailable},
		{"stacks-6", contract.StorageModeLegacy, codes.FailedPrecondition},
		{"stacks-7", contract.StorageModeLegacy, codes.FailedPrecondition},
		{"stacks-1", contract.StorageModeUnified, codes.OK},
	} {
		got, err := readMigrationStatus(t, t.Context(), provider, tt.namespace)
		require.Equal(t, tt.code, status.Code(err), "%s: %v", tt.namespace, err)
		require.Equal(t, tt.want, got, tt.namespace)
	}
}

func TestXormCountRejectsLateProxyError(t *testing.T) {
	provider, _ := fixtureProvider(t, "late-count", func(_ *dbproxyv1.QueryRequest, stream grpc.ServerStreamingServer[dbproxyv1.QueryResponse]) error {
		if err := stream.Send(&dbproxyv1.QueryResponse{Columns: []*dbproxyv1.Column{{Name: "count", ValueType: dbproxyv1.ValueType_VALUE_TYPE_INT64}}}); err != nil {
			return err
		}
		if err := stream.Send(&dbproxyv1.QueryResponse{Rows: []*dbproxyv1.Row{{Values: []*dbproxyv1.Value{{Kind: &dbproxyv1.Value_Int64Value{Int64Value: 1}}}}}}); err != nil {
			return err
		}
		return status.Error(codes.Unavailable, "query stream interrupted")
	})
	ctx := request.WithNamespace(sqldriver.WithQueryName(t.Context(), "folder.legacy_counts"), "stacks-1")
	helper, err := provider(ctx)
	require.NoError(t, err)
	err = helper.DB.WithDbSession(ctx, func(sess *sqlstore.DBSession) error {
		count, err := sess.Table("library_element").Count()
		require.Zero(t, count)
		return err
	})
	require.Equal(t, codes.Unavailable, status.Code(err))
}

func migrationQueryError(code, state string) error {
	st, err := status.New(codes.FailedPrecondition, "SQL query failed").WithDetails(&dbproxyv1.QueryError{
		Reason:        dbproxyv1.ErrorReason_ERROR_REASON_SQL_ERROR,
		DatabaseError: &dbproxyv1.DatabaseError{Code: code, SqlState: state},
	})
	if err != nil {
		return err
	}
	return st.Err()
}

// TestMigrationStatusThroughRealProxy requires a local proxy backed by disposable MySQL.
// The migrated stack must have a successful testMigrationID row; the other stack must
// have a schema but no unifiedstorage_migration_log table. The token must authorize both.
func TestMigrationStatusThroughRealProxy(t *testing.T) {
	address := os.Getenv("FOLDER_COUNTS_TEST_PROXY_ADDRESS")
	if address == "" {
		t.Skip("set FOLDER_COUNTS_TEST_PROXY_ADDRESS to run against a disposable proxy fixture")
	}
	token := os.Getenv("FOLDER_COUNTS_TEST_PROXY_TOKEN")
	migrated := os.Getenv("FOLDER_COUNTS_TEST_MIGRATED_STACK")
	missing := os.Getenv("FOLDER_COUNTS_TEST_MISSING_LOG_STACK")
	require.NotEmpty(t, token)
	require.NotEmpty(t, migrated)
	require.NotEmpty(t, missing)
	require.NotEqual(t, migrated, missing)
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	provider, _ := providerFromClient(t, "real-migration-status", dbproxyv1.NewDatabaseProxyServiceClient(conn))
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ctx = metadata.AppendToOutgoingContext(ctx, "x-access-token", token)
	for _, tt := range []struct {
		namespace string
		want      contract.StorageMode
	}{
		{migrated, contract.StorageModeUnified},
		{missing, contract.StorageModeLegacy},
	} {
		t.Run(tt.namespace, func(t *testing.T) {
			got, err := readMigrationStatus(t, ctx, provider, tt.namespace)
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func readMigrationStatus(t *testing.T, ctx context.Context, provider legacysql.LegacyDatabaseProvider, namespace string) (contract.StorageMode, error) {
	t.Helper()
	resource := schema.ParseGroupResource("librarypanels.dashboard.grafana.app")
	ids := map[schema.GroupResource]string{resource: testMigrationID}
	ctx = request.WithNamespace(sqldriver.WithQueryName(ctx, "folder.legacy_counts"), namespace)
	helper, err := provider(ctx)
	require.NoError(t, err)
	var got contract.StorageMode
	err = helper.DB.WithDbSession(ctx, func(sess *sqlstore.DBSession) error {
		reader := migrations.NewSessionStatusReader(sess, helper, nil, ids)
		var err error
		got, err = reader.GetStorageMode(ctx, resource)
		return err
	})
	return got, err
}
