package folders

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"k8s.io/apiserver/pkg/endpoints/request"

	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/util/testutil"
)

type panelListClient struct {
	resourcepb.ResourceStoreClient
	list func(*resourcepb.ListRequest) (*resourcepb.ListResponse, error)
}

func (c panelListClient) List(_ context.Context, r *resourcepb.ListRequest, _ ...grpc.CallOption) (*resourcepb.ListResponse, error) {
	return c.list(r)
}

func TestIntegrationLibraryPanelCountTracksOwner(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	const namespace = "stacks-7"
	ctx := request.WithNamespace(t.Context(), namespace)
	db := sqlstore.NewTestStore(t, sqlstore.WithoutMigrator())
	exec := func(statement string, args ...any) {
		t.Helper()
		require.NoError(t, db.WithDbSession(ctx, func(s *sqlstore.DBSession) error { _, err := s.Exec(append([]any{statement}, args...)...); return err }))
	}
	exec("CREATE TABLE library_element (org_id INTEGER, folder_uid VARCHAR(128))")
	exec("INSERT INTO library_element VALUES (?, ?), (?, ?), (?, ?)", 1, "target", 1, "control", 2, "target")
	exec("CREATE TABLE unifiedstorage_migration_log (migration_id VARCHAR(128), success BOOLEAN)")
	cfg := setting.NewCfg()
	setMode := func(mode grafanarest.DualWriterMode) {
		cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{setting.LibraryPanelResource: {DualWriterMode: mode}}
	}
	var cfgErr error
	var unifiedCalls int
	counts := panelCounts{db: legacysql.NewDatabaseProvider(db), cfg: func(c context.Context) (*setting.Cfg, error) {
		require.Equal(t, namespace, request.NamespaceValue(c))
		return cfg, cfgErr
	}, store: panelListClient{list: func(req *resourcepb.ListRequest) (*resourcepb.ListResponse, error) {
		unifiedCalls++
		require.Equal(t, namespace, req.Options.Key.Namespace)
		require.Equal(t, "librarypanels", req.Options.Key.Resource)
		require.True(t, req.KeysOnly)
		return &resourcepb.ListResponse{Items: []*resourcepb.ResourceWrapper{{Namespace: namespace, Name: "other", Folder: "control"}}}, nil
	}}}
	check := func(want int64) {
		t.Helper()
		got, err := counts.count(ctx, "target")
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	setMode(grafanarest.Mode0)
	check(1)
	setMode(grafanarest.Mode1)
	check(1)
	require.Zero(t, unifiedCalls, "the empty mirror cannot release a legacy-owned folder")
	setMode(grafanarest.Mode5)
	check(0)
	setMode(grafanarest.Mode1)
	cfgErr = errors.New("tenant settings unavailable")
	_, err := counts.count(ctx, "target")
	require.ErrorIs(t, err, cfgErr)
	exec("INSERT INTO unifiedstorage_migration_log VALUES (?, ?)", "librarypanels migration", false)
	_, err = counts.count(ctx, "target")
	require.ErrorIs(t, err, cfgErr)
	exec("INSERT INTO unifiedstorage_migration_log VALUES (?, ?)", "librarypanels migration", true)
	check(0) // migrated despite stale SQL, config unavailable
	cfgErr = nil
	check(0) // the log wins over mode 1
	exec("DROP TABLE unifiedstorage_migration_log")
	setMode(grafanarest.Mode5)
	counts.store = panelListClient{list: func(*resourcepb.ListRequest) (*resourcepb.ListResponse, error) {
		setMode(grafanarest.Mode1)
		return &resourcepb.ListResponse{}, nil
	}}
	_, err = counts.count(ctx, "target")
	require.ErrorContains(t, err, "storage changed")
	// A failed migration query must not fall through to the configured mode.
	exec("CREATE TABLE unifiedstorage_migration_log (unexpected INTEGER)")
	_, err = counts.count(ctx, "target")
	require.Error(t, err)
}

func TestCountUnifiedPanelsConsumesAllPages(t *testing.T) {
	const ns = "stacks-8"
	incomplete := errors.New("list interrupted")
	for _, readErr := range []error{nil, incomplete} {
		client := panelListClient{list: func(req *resourcepb.ListRequest) (*resourcepb.ListResponse, error) {
			switch req.NextPageToken {
			case "":
				return &resourcepb.ListResponse{Items: []*resourcepb.ResourceWrapper{{Namespace: ns, Name: "other", Folder: "control"}}, NextPageToken: "next"}, nil
			default:
				require.Equal(t, "next", req.NextPageToken)
				if readErr != nil {
					return nil, readErr
				}
				return &resourcepb.ListResponse{Items: []*resourcepb.ResourceWrapper{{Value: []byte(`{"metadata":{"namespace":"stacks-8","name":"panel","annotations":{"grafana.app/folder":"target"}}}`)}}}, nil
			}
		}}
		n, err := countUnifiedPanels(t.Context(), client, ns, "target")
		require.ErrorIs(t, err, readErr)
		if readErr == nil {
			require.EqualValues(t, 1, n)
		}
	}
}
