package cascadedelete

import (
	"context"
	"errors"
	"testing"
	"time"

	authnlib "github.com/grafana/authlib/authn"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"k8s.io/apiserver/pkg/endpoints/request"

	folders "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/libraryelements/model"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/storage/unified/migrations"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationCascadeLibraryPanels(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	cfg := setting.NewCfg()
	db := sqlstore.NewTestStore(t, sqlstore.WithCfg(cfg))
	tracer := otel.GetTracerProvider().(*sdktrace.TracerProvider)
	t.Cleanup(func() { require.NoError(t, tracer.Shutdown(context.WithoutCancel(t.Context()))) })
	ctx := t.Context()
	provider := legacysql.NewDatabaseProvider(db)
	m := newMemStore()
	m.addFolder("a", "", folders.CascadeDeleteFinalizer)
	m.userDelete("a")
	search := &pagedSearcher{byResource: map[string][]string{dashboardGVR.Resource: {"survivor"}}}
	a := unstructuredFolder("a", true)
	a.SetLabels(map[string]string{utils.LabelKeyDeprecatedInternalID: "11"})
	folderClient := NewDynamicClients(newFake(a, unstructuredFolder("b", true)))
	var calls []string
	tenantDB := func(ctx context.Context) (*legacysql.LegacyDatabaseHelper, error) {
		ns, ok := request.NamespaceFrom(ctx)
		require.True(t, ok)
		require.Equal(t, testNamespace, ns)
		return provider(ctx)
	}
	newHandler := func(cfg *setting.Cfg) (*libraryPanels, *Reconciler) {
		handler := NewLibraryPanelHandler(tenantDB, cfg, search, folderClient, 0, 0)
		return handler.Lister.(*libraryPanels), &Reconciler{Handlers: []KindHandler{handler}, Folders: m}
	}
	h, r := newHandler(cfg)
	h.unified = tagDeleter{&calls}
	insert := func(org int64, uid, folder string, folderID int64) {
		t.Helper()
		now := time.Now()
		require.NoError(t, db.WithDbSession(ctx, func(s *sqlstore.DBSession) error {
			_, err := s.Table("library_element").Insert(&model.LibraryElement{
				OrgID:     org,
				FolderUID: folder,
				FolderID:  folderID, //nolint:staticcheck // Exercise legacy rows with and without a numeric folder ID.
				UID:       uid,
				Name:      uid,
				Kind:      int64(model.PanelElement),
				Model:     []byte("{}"),
				Version:   1,
				Created:   now,
				Updated:   now,
			})
			return err
		}))
	}
	list := func(folder string, offset, limit int64) ([]Child, int64) {
		t.Helper()
		page, total, err := h.ListChildren(ctx, testNamespace, folder, ChildLibraryPanel, offset, limit)
		require.NoError(t, err)
		return page, total
	}
	exists := func(org int64, uid string) bool {
		t.Helper()
		var n int64
		require.NoError(t, db.WithDbSession(ctx, func(s *sqlstore.DBSession) error {
			var err error
			n, err = s.Table("library_element").Where("org_id=? AND uid=?", org, uid).Count()
			return err
		}))
		return n != 0
	}
	insert(1, "sql-only", "a", 11)
	insert(2, "sql-only", "a", 11)
	insert(1, "outside", "elsewhere", 33)
	res, err := reconcileOnce(t, r, m, "a")
	require.ErrorIs(t, err, model.ErrLibraryElementHasConnections)
	require.False(t, res.Released)
	require.Contains(t, m.get("a").Finalizers, folders.CascadeDeleteFinalizer)
	require.True(t, exists(1, "sql-only"))
	require.Empty(t, calls)
	require.Len(t, search.requests, 1)
	require.Equal(t, []string{"sql-only"}, search.requests[0].Options.Fields[0].Values)
	delete(search.byResource, dashboardGVR.Resource)
	insert(1, "moved", "a", 11)
	page, _ := list("a", 0, 10)
	require.Contains(t, page, Child{ChildLibraryPanel, "moved"})
	require.NoError(t, db.WithDbSession(ctx, func(s *sqlstore.DBSession) error {
		// Older writers moving a panel to General left its former folder_uid behind.
		_, err := s.Exec("UPDATE library_element SET folder_id = 0, version = version + 1 WHERE org_id = ? AND uid = ?", 1, "moved")
		return err
	}))
	outcome, err := h.Delete(ctx, testNamespace, "a", Child{ChildLibraryPanel, "moved"})
	require.NoError(t, err)
	require.Equal(t, DeleteOutcomeGone, outcome)
	require.True(t, exists(1, "moved"))
	_, err = reconcileOnce(t, r, m, "a")
	require.NoError(t, err)
	require.False(t, exists(1, "sql-only"))
	require.True(t, exists(2, "sql-only"))
	require.True(t, exists(1, "outside"))
	res, err = reconcileOnce(t, r, m, "a")
	require.NoError(t, err)
	require.True(t, res.Released)
	require.True(t, exists(1, "moved"), "releasing the former folder must not delete its former panel")

	m.addFolder("b", "", folders.CascadeDeleteFinalizer)
	insert(1, "p1", "b", 22)
	insert(1, "p2", "b", 22)
	cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{libraryPanelGVR.GroupResource().String(): {DualWriterMode: grafanarest.Mode1}}
	h, r = newHandler(cfg)
	page, total := list("b", 1, 1)
	require.Equal(t, int64(2), total)
	require.Equal(t, []Child{{ChildLibraryPanel, "p2"}}, page)
	failed := errors.New("dashboard API unavailable")
	m.failDelete["p2"] = failed
	h.unified = m
	_, err = h.Delete(ctx, testNamespace, "b", page[0])
	require.ErrorIs(t, err, failed)
	require.True(t, exists(1, "p2"))
	h.unified = tagDeleter{&calls}
	_, err = h.Delete(ctx, testNamespace, "b", page[0])
	require.NoError(t, err)
	require.False(t, exists(1, "p2"))
	require.Equal(t, []string{string(ChildLibraryPanel)}, calls)

	m.userDelete("b")
	terminating := unstructuredPanel("p1", true, "test-finalizer")
	terminating.SetAnnotations(map[string]string{utils.AnnoKeyFolder: "b"})
	h.unified = NewDynamicClients(newFake(terminating))
	res, err = reconcileOnce(t, r, m, "b")
	require.NoError(t, err)
	require.False(t, res.Requeue, "an already-terminating mirror must wait for resync")
	require.False(t, res.Released)
	require.True(t, exists(1, "p1"))
	h.unified = tagDeleter{&calls}

	// Migration completes between listing a legacy panel and attempting its delete.
	page, total = list("b", 0, 1)
	require.EqualValues(t, 1, total)
	require.NoError(t, migrations.EnsureMigrationLogTable(ctx, db, cfg))
	require.NoError(t, db.WithDbSession(ctx, func(s *sqlstore.DBSession) error {
		_, err := s.Exec("INSERT INTO unifiedstorage_migration_log (migration_id, "+db.Quote("sql")+", success, "+db.Quote("error")+", timestamp) VALUES (?, ?, ?, ?, ?)", "librarypanels migration", "test", true, "", time.Now())
		return err
	}))
	_, err = h.Delete(ctx, testNamespace, "b", page[0])
	require.NoError(t, err)
	require.True(t, exists(1, "p1"), "a migrated tenant's stale SQL rows must not be deleted")
	require.Len(t, calls, 2)
	search.byResource[libraryPanelGVR.Resource] = []string{"unified-only"}
	page, total = list("b", 0, 1)
	require.EqualValues(t, 1, total)
	require.Equal(t, []Child{{ChildLibraryPanel, "unified-only"}}, page)
}

func TestLegacyPanelParentConflicts(t *testing.T) {
	for _, panel := range []legacyPanel{
		{FolderUID: "target", FolderID: 2},
		{FolderUID: "other", FolderID: 1},
	} {
		require.ErrorContains(t, panel.checkParent("target", 1), "conflicting legacy folder identifiers")
	}
	require.NoError(t, (legacyPanel{FolderID: 1}).checkParent("target", 1))
}

func TestCascadePanelModeLookupFailureKeepsFinalizer(t *testing.T) {
	failure := errors.New("tenant database unavailable")
	m := newMemStore()
	m.addFolder("a", "", folders.CascadeDeleteFinalizer)
	m.userDelete("a")
	h := NewLibraryPanelHandler(func(context.Context) (*legacysql.LegacyDatabaseHelper, error) { return nil, failure }, nil, nil, nil, 0, 0)
	r := &Reconciler{Handlers: []KindHandler{h}, Folders: m}
	res, err := reconcileOnce(t, r, m, "a")
	require.ErrorIs(t, err, failure)
	require.False(t, res.Released)
	require.Contains(t, m.get("a").Finalizers, folders.CascadeDeleteFinalizer)
}

func TestCascadePanelDeleteRefusedRequesterLeavesTheRow(t *testing.T) {
	// Legacy and dual-write panels are deleted in the database, not through the transport that acts as
	// the requester, so a refusal must stop the delete before the panel's storage is even looked up.
	boom := errors.New("missing grafana-id-token:sign")
	looked := false
	h := NewLibraryPanelHandler(func(context.Context) (*legacysql.LegacyDatabaseHelper, error) {
		looked = true
		return nil, errors.New("unexpected")
	}, nil, nil, nil, 0, 0)
	subject := &authnlib.TokenExchangeSubject{Sub: "user:42", Identifier: "u-42", Type: "user", Namespace: "stacks-1"}
	ctx := withRequester(t.Context(), subject, (&taggingActAs{err: boom}).actAs)

	_, err := h.Deleter.Delete(ctx, "stacks-1", "a", Child{Kind: ChildLibraryPanel, Name: "p1"})
	require.ErrorIs(t, err, boom)
	require.False(t, looked, "nothing is read or deleted in the database")
}
