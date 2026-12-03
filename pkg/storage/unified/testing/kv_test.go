package test

import (
	"testing"

	badger "github.com/dgraph-io/badger/v4"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resource/kv"
	kvtest "github.com/grafana/grafana/pkg/storage/unified/resource/kv/test"
	"github.com/grafana/grafana/pkg/storage/unified/sql/db/dbimpl"
	"github.com/grafana/grafana/pkg/tests/testsuite"
)

func TestBadgerKV(t *testing.T) {
	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	bdb, err := badger.Open(opts)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, bdb.Close()) })

	kvtest.RunKVTest(t, resource.NewBadgerKV(bdb), &kvtest.KVTestOptions{NSPrefix: "badger-kv-test"})
}

func TestMain(m *testing.M) {
	testsuite.Run(m)
}

func TestIntegrationSQLKV(t *testing.T) {
	dbstore := db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	eDB, err := dbimpl.ProvideResourceDB(dbstore, setting.NewCfg(), nil)
	require.NoError(t, err)
	dbConn, err := eDB.Init(t.Context())
	require.NoError(t, err)
	sqlKV, err := kv.NewSQLKV(dbConn.SqlDB(), dbConn.DriverName())
	require.NoError(t, err)

	kvtest.RunKVTest(t, sqlKV, &kvtest.KVTestOptions{
		NSPrefix: "sql-kv-test",
		// SqlKV doesn't implement compare and swap yet.
		SkipTests: map[string]bool{kvtest.TestKVBatchCAS: true},
	})
}
