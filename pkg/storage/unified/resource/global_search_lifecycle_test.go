package resource

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	badger "github.com/dgraph-io/badger/v4"
	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/app"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// multiTypeStorage answers per resource type, so a test can tell which types an
// index read from and what each of them returned.
type multiTypeStorage struct {
	mockStorageBackend

	// Names whose stored body cannot be turned into a document.
	broken map[string]bool
	bodies map[string][]byte

	live     map[NamespacedResource][]string
	listRVs  map[NamespacedResource]int64
	modified map[NamespacedResource][]*ModifiedResource

	listed         []NamespacedResource
	modifiedSince  []NamespacedResource
	historyListed  []NamespacedResource
	lastSinceRVSet []int64
}

func keyOf(k *resourcepb.ResourceKey) NamespacedResource {
	return NamespacedResource{Namespace: k.GetNamespace(), Group: k.GetGroup(), Resource: k.GetResource()}
}

func (m *multiTypeStorage) ListIterator(_ context.Context, req *resourcepb.ListRequest, cb func(ListIterator) error) (int64, error) {
	key := keyOf(req.GetOptions().GetKey())
	m.listed = append(m.listed, key)

	rv := m.listRVs[key]
	if rv == 0 {
		rv = 1
	}
	return rv, cb(&namedListIterator{names: m.live[key], rv: rv, keysOnly: req.GetKeysOnly(), broken: m.broken, bodies: m.bodies})
}

// namedListIterator lists objects under their own names and resource version,
// which is what a caller comparing an index with storage has to see.
type namedListIterator struct {
	names    []string
	rv       int64
	keysOnly bool
	broken   map[string]bool
	bodies   map[string][]byte
	pos      int
}

func (i *namedListIterator) Next() bool {
	i.pos++
	return i.pos <= len(i.names)
}
func (i *namedListIterator) Error() error           { return nil }
func (i *namedListIterator) ContinueToken() string  { return "" }
func (i *namedListIterator) ResourceVersion() int64 { return i.rv }
func (i *namedListIterator) Namespace() string      { return "ns" }
func (i *namedListIterator) Name() string           { return i.names[i.pos-1] }
func (i *namedListIterator) Folder() string         { return "" }
func (i *namedListIterator) Value() []byte {
	if i.keysOnly {
		// A keys-only listing reads no bodies.
		return nil
	}
	name := i.names[i.pos-1]
	if i.broken[name] {
		return []byte("not an object")
	}
	if value, ok := i.bodies[name]; ok {
		return value
	}
	return testObjectJSON(name, name)
}

func (m *multiTypeStorage) ListHistory(_ context.Context, req *resourcepb.ListRequest, _ func(ListIterator) error) (int64, error) {
	m.historyListed = append(m.historyListed, keyOf(req.GetOptions().GetKey()))
	return 0, nil
}

func (m *multiTypeStorage) ListModifiedSince(_ context.Context, key NamespacedResource, sinceRV int64, _ *time.Time) (int64, iter.Seq2[*ModifiedResource, error]) {
	m.modifiedSince = append(m.modifiedSince, key)
	m.lastSinceRVSet = append(m.lastSinceRVSet, sinceRV)

	events := m.modified[key]
	rv := m.listRVs[key]
	if rv == 0 {
		rv = 1
	}
	return rv, func(yield func(*ModifiedResource, error) bool) {
		for _, e := range events {
			if !yield(e, nil) {
				return
			}
		}
	}
}

// Construct outside synctest bubbles: the builder cache starts a cleanup goroutine with no stop hook.
func globalTestServer(t *testing.T, storage StorageBackend, search *mockSearchBackend) *searchServer {
	t.Helper()
	server, err := newSearchServer(SearchOptions{
		Backend: search,
		Resources: &TestDocumentBuilderSupplier{GroupsResources: map[string]string{
			"dashboard.grafana.app": "dashboards",
			"folder.grafana.app":    "folders",
		}},
		GlobalIndexEnabled:      true,
		GlobalIndexStartupBuild: true,
		InitMinCount:            1,
	}, storage, nil, nil, nil, nil, nil, ProvideIndexMetrics(nil), nil, nil)
	require.NoError(t, err)
	return server
}

func dashboardType(namespace string) NamespacedResource {
	return NamespacedResource{Namespace: namespace, Group: "dashboard.grafana.app", Resource: "dashboards"}
}

func folderType(namespace string) NamespacedResource {
	return NamespacedResource{Namespace: namespace, Group: "folder.grafana.app", Resource: "folders"}
}

// indexedNames returns the name of every document handed to the index, by
// resource type, so a test can see what the index actually holds.
func indexedNames(t *testing.T, idx *MockResourceIndex) map[NamespacedResource][]string {
	t.Helper()
	out := map[NamespacedResource][]string{}
	for _, item := range idx.bulkItems {
		require.Equal(t, ActionIndex, item.Action, "unexpected removal")
		require.NotNil(t, item.Doc)
		key := keyOf(item.Doc.Key)
		out[key] = append(out[key], item.Doc.Key.GetName())
	}
	return out
}

func TestGlobalIndexBuildReadsEveryCoveredType(t *testing.T) {
	storage := &multiTypeStorage{
		live: map[NamespacedResource][]string{
			dashboardType("ns"):    {"dash-a", "dash-b"},
			folderType("ns"):       {"folder-a"},
			dashboardType("other"): {"not-mine"},
		},
		// The folder listing is the newer of the two.
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 10, folderType("ns"): 20},
	}
	search := &mockSearchBackend{}
	server := globalTestServer(t, storage, search)

	idx, err := server.build(t.Context(), GlobalSearchKey("ns"), 3, "test", false, time.Time{})
	require.NoError(t, err)

	assert.ElementsMatch(t, []NamespacedResource{dashboardType("ns"), folderType("ns")}, storage.listed,
		"one listing per covered type, in this namespace only")

	assert.Equal(t, map[NamespacedResource][]string{
		dashboardType("ns"): {"dash-a", "dash-b"},
		folderType("ns"):    {"folder-a"},
	}, indexedNames(t, idx.(*MockResourceIndex)))

	// A namespace-wide index holds only live documents, so the pass that restores
	// deleted ones does not run.
	assert.Empty(t, storage.historyListed)
}

// Per-resource indexes are unchanged: they read their own type and restore their
// trash, whatever the namespace-wide index does.
func TestPerResourceIndexIsUnaffected(t *testing.T) {
	storage := &multiTypeStorage{
		live: map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}, folderType("ns"): {"folder-a"}},
	}
	search := &mockSearchBackend{keepsDeletedDocuments: true}
	server := globalTestServer(t, storage, search)

	idx, err := server.build(t.Context(), dashboardType("ns"), 1, "test", false, time.Time{})
	require.NoError(t, err)

	assert.Equal(t, []NamespacedResource{dashboardType("ns")}, storage.listed)
	assert.Equal(t, []NamespacedResource{dashboardType("ns")}, storage.historyListed, "trash is restored as before")
	assert.Equal(t, map[NamespacedResource][]string{
		dashboardType("ns"): {"dash-a"},
	}, indexedNames(t, idx.(*MockResourceIndex)))
}

func TestGlobalIndexesAreIsolatedByNamespace(t *testing.T) {
	storage := &multiTypeStorage{
		live: map[NamespacedResource][]string{
			dashboardType("a"): {"a-dash"},
			dashboardType("b"): {"b-dash"},
		},
	}
	search := &mockSearchBackend{}
	server := globalTestServer(t, storage, search)

	for _, namespace := range []string{"a", "b"} {
		idx, err := server.build(t.Context(), GlobalSearchKey(namespace), 1, "test", false, time.Time{})
		require.NoError(t, err)

		for key := range indexedNames(t, idx.(*MockResourceIndex)) {
			assert.Equal(t, namespace, key.Namespace)
		}
	}
}

// A namespace-wide index has no resource-specific fields. Per-resource indexes
// must still use their own builders.
func TestGlobalIndexKeepsStandardFieldsOnly(t *testing.T) {
	storage := &multiTypeStorage{
		live: map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}},
	}
	search := &mockSearchBackend{}
	server := globalTestServer(t, storage, search)

	global, err := server.build(t.Context(), GlobalSearchKey("ns"), 1, "test", false, time.Time{})
	require.NoError(t, err)
	built := global.(*MockResourceIndex).indexedItems()
	require.Len(t, built, 1)
	assert.Empty(t, built[0].Doc.Fields, "a namespace-wide index builds no resource-specific fields")

	perResource, err := server.build(t.Context(), dashboardType("ns"), 1, "test", false, time.Time{})
	require.NoError(t, err)
	kept := perResource.(*MockResourceIndex).indexedItems()
	require.Len(t, kept, 1)
	assert.NotEmpty(t, kept[0].Doc.Fields, "a per-resource index keeps its own fields")
}

func TestGlobalIndexDoesNotResolveTypeSpecificBuilders(t *testing.T) {
	for _, path := range []string{"build", "rebuild type", "reconcile", "write notification"} {
		t.Run(path, func(t *testing.T) {
			storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
				live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}},
				listRVs: map[NamespacedResource]int64{dashboardType("ns"): 20},
			}}
			server, idx := repairServer(t, storage, nil)

			resolved := 0
			builders := make([]DocumentBuilderInfo, 0, len(GlobalSearchResourceTypes()))
			for _, gr := range GlobalSearchResourceTypes() {
				builders = append(builders, DocumentBuilderInfo{
					GroupResource: gr,
					Namespaced: func(context.Context, string, BlobSupport) (DocumentBuilder, error) {
						resolved++
						return nil, errors.New("type-specific builder must not be resolved")
					},
				})
			}
			var err error
			server.builders, err = newBuilderCache(builders, 100, time.Minute)
			require.NoError(t, err)

			key := GlobalSearchKey("ns")
			src := dashboardType("ns")
			switch path {
			case "build":
				var built ResourceIndex
				built, err = server.build(t.Context(), key, 1, "test", false, time.Time{})
				if err == nil {
					idx = built.(*MockResourceIndex)
				}
			case "rebuild type":
				_, err = server.rebuildResourceType(t.Context(), idx, key, src)
			case "reconcile":
				_, err = server.reconcileResourceType(t.Context(), idx, key, src)
			case "write notification":
				err = server.writeCurrentState(t.Context(), idx, src, []string{"dash-a"})
			}
			require.NoError(t, err)
			require.Zero(t, resolved, "dashboard builder resolution fetches Sprinkles")

			items := idx.indexedItems()
			require.Len(t, items, 1)
			doc := items[0].Doc
			require.NotNil(t, doc)
			assert.Equal(t, "dash-a", doc.Title)
			assert.Equal(t, []string{"tag-a"}, doc.Tags)
			assert.Equal(t, int64(20), doc.RV)
			assert.Empty(t, doc.Fields)
			assert.Empty(t, doc.SelectableFields)
		})
	}
}

// The existing lifecycle metrics have to cover this index too, or a build nobody
// can see is the first sign of trouble.
func TestGlobalIndexBuildIsVisibleInMetrics(t *testing.T) {
	storage := &multiTypeStorage{
		live: map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}, folderType("ns"): {"folder-a"}},
	}
	metrics := ProvideIndexMetrics(prometheus.NewPedanticRegistry())
	search := &mockSearchBackend{}
	server, err := newSearchServer(SearchOptions{
		Backend: search,
		Resources: &TestDocumentBuilderSupplier{GroupsResources: map[string]string{
			"dashboard.grafana.app": "dashboards",
			"folder.grafana.app":    "folders",
		}},
		GlobalIndexEnabled: true,
		InitMinCount:       1,
	}, storage, nil, nil, nil, nil, nil, metrics, nil, nil)
	require.NoError(t, err)

	key := GlobalSearchKey("ns")
	_, err = server.build(t.Context(), key, 2, "test", false, time.Time{})
	require.NoError(t, err)

	// Reported under the index's own key, so it is one series rather than mixed in
	// with the per-resource indexes.
	labels := []string{IndexPhaseConvert, IndexPathBuild, key.Group, key.Resource}
	assert.Equal(t, 2.0, testutil.ToFloat64(metrics.BuildDocuments.WithLabelValues(labels...)),
		"both documents are counted, whichever type they came from")
}

// With the index switched off, nothing brings one into existence: not an index
// the previous run left recorded as open, and not a request that names it.
func TestGlobalIndexStaysOffWhenSwitchedOff(t *testing.T) {
	storage := &multiTypeStorage{
		live: map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}},
	}
	search := &mockSearchBackend{openIndexStats: []ResourceStats{
		{NamespacedResource: dashboardType("ns"), Count: 1},
		{NamespacedResource: GlobalSearchKey("ns"), Count: 1},
	}}
	server, err := newSearchServer(SearchOptions{
		Backend: search,
		Resources: &TestDocumentBuilderSupplier{GroupsResources: map[string]string{
			"dashboard.grafana.app": "dashboards",
			"folder.grafana.app":    "folders",
		}},
		GlobalIndexEnabled: false,
		InitMinCount:       1,
	}, storage, nil, nil, nil, nil, nil, ProvideIndexMetrics(nil), nil, nil)
	require.NoError(t, err)

	_, err = server.buildIndexes(t.Context())
	require.NoError(t, err)
	for _, call := range search.buildIndexCalls {
		assert.False(t, call.key.IsGlobal(), "a restored namespace-wide index must not be built while switched off")
	}
	assert.NotEmpty(t, search.buildIndexCalls, "the per-resource index is still built")

	_, err = server.getOrCreateIndex(t.Context(), nil, GlobalSearchKey("ns"), "test")
	require.Error(t, err)
	assert.Nil(t, search.GetIndex(GlobalSearchKey("ns")))
}

// Identity is the whole key, so two resource types can hold the same name
// without one replacing the other.
func TestGlobalIndexKeepsNamesOfDifferentTypesApart(t *testing.T) {
	storage := &multiTypeStorage{
		live: map[NamespacedResource][]string{
			dashboardType("ns"): {"shared-name"},
			folderType("ns"):    {"shared-name"},
		},
	}
	search := &mockSearchBackend{}
	server := globalTestServer(t, storage, search)

	idx, err := server.build(t.Context(), GlobalSearchKey("ns"), 2, "test", false, time.Time{})
	require.NoError(t, err)

	ids := map[string]bool{}
	for _, item := range idx.(*MockResourceIndex).bulkItems {
		ids[SearchID(item.Doc.Key)] = true
	}
	assert.Len(t, ids, 2, fmt.Sprintf("two documents, not one: %v", ids))
}

// reconcileStorage records reads, so tests can show a reconcile reads only what drifted.
type reconcileStorage struct {
	multiTypeStorage

	// Names read, in order.
	read []string
	// Set to refuse batch reads, as a backend without them does.
	noBatchReads bool
	// Runs right after the listing, and as it lists each name.
	afterList func()
	onListed  func(name string)
	// Simulates storage being unavailable.
	readErr    error
	readErrors map[string]*resourcepb.ErrorResult
	// Answers one more batch read than was asked for, as a misbehaving reader would.
	extraBatchResponse bool
	// Titles of stored objects, by name, where a test needs to tell versions apart.
	titles map[string]string
}

func (m *reconcileStorage) ListIterator(ctx context.Context, req *resourcepb.ListRequest, cb func(ListIterator) error) (int64, error) {
	rv, err := m.multiTypeStorage.ListIterator(ctx, req, func(it ListIterator) error {
		return cb(&hookedListIterator{ListIterator: it, onNext: m.onListed})
	})
	if m.afterList != nil {
		m.afterList()
	}
	return rv, err
}

// hookedListIterator runs onNext as it moves to each name.
type hookedListIterator struct {
	ListIterator
	onNext func(name string)
}

func (i *hookedListIterator) Next() bool {
	ok := i.ListIterator.Next()
	if ok && i.onNext != nil {
		i.onNext(i.Name())
	}
	return ok
}

func (m *reconcileStorage) BatchReadResource(_ context.Context, requests []BatchReadRequest, _ bool) (iter.Seq[*BackendReadResponse], error) {
	if m.readErr != nil {
		return nil, m.readErr
	}
	if m.noBatchReads {
		return nil, ErrBatchReadUnsupported
	}
	responses := make([]*BackendReadResponse, 0, len(requests)+1)
	for _, request := range requests {
		responses = append(responses, m.readOne(request.ReadRequest))
	}
	if m.extraBatchResponse && len(responses) > 0 {
		responses = append(responses, responses[0])
	}
	return func(yield func(*BackendReadResponse) bool) {
		for _, response := range responses {
			if !yield(response) {
				return
			}
		}
	}, nil
}

func (m *reconcileStorage) ReadResource(_ context.Context, request *resourcepb.ReadRequest) *BackendReadResponse {
	return m.readOne(request)
}

func (m *reconcileStorage) readOne(request *resourcepb.ReadRequest) *BackendReadResponse {
	key := request.GetKey()
	m.read = append(m.read, key.GetName())
	if err := m.readErrors[key.GetName()]; err != nil {
		return &BackendReadResponse{Error: err}
	}

	src := NamespacedResource{Namespace: key.GetNamespace(), Group: key.GetGroup(), Resource: key.GetResource()}
	rv := m.storedRV(src, key.GetName())
	if rv == 0 {
		return &BackendReadResponse{Error: &resourcepb.ErrorResult{Message: "not found", Code: 404}}
	}
	title := key.GetName()
	if t, ok := m.titles[key.GetName()]; ok {
		title = t
	}
	value, ok := m.bodies[key.GetName()]
	if !ok {
		value = testObjectJSON(key.GetName(), title)
	}
	if m.broken[key.GetName()] {
		value = []byte("not an object")
	}
	return &BackendReadResponse{
		Key:             key,
		ResourceVersion: rv,
		Value:           value,
	}
}

// storedRV is zero when storage does not hold the object.
func (m *reconcileStorage) storedRV(src NamespacedResource, name string) int64 {
	for _, stored := range m.live[src] {
		if stored == name {
			if rv := m.listRVs[src]; rv > 0 {
				return rv
			}
			return 1
		}
	}
	return 0
}

func repairServer(t *testing.T, storage StorageBackend, refs map[schema.GroupResource][]DocumentRef) (*searchServer, *MockResourceIndex) {
	t.Helper()
	idx := &MockResourceIndex{documentRefs: refs}
	search := &mockSearchBackend{cache: map[NamespacedResource]ResourceIndex{GlobalSearchKey("ns"): idx}}
	return globalTestServer(t, storage, search), idx
}

func TestExternalIndexAppliesVerifiedUpdatesDespiteReadFailure(t *testing.T) {
	key := dashboardType("ns")
	storage := &reconcileStorage{
		multiTypeStorage: multiTypeStorage{
			live:   map[NamespacedResource][]string{key: {"moved", "healthy"}},
			broken: map[string]bool{"moved": true},
		},
		readErrors: map[string]*resourcepb.ErrorResult{"unreadable": NewServiceUnavailableError("storage unavailable")},
	}
	server := globalTestServer(t, storage, &mockSearchBackend{})
	info := server.builders.lookup[key.Group][key.Resource]
	builder := StandardDocumentBuilder(nil)
	info.Builder = nil
	var loads int
	info.Namespaced = func(context.Context, string, BlobSupport) (DocumentBuilder, error) {
		loads++
		if loads == 1 {
			return nil, errors.New("datasource lookup temporarily unavailable")
		}
		return builder, nil
	}
	server.builders.lookup[key.Group][key.Resource] = info

	synctest.Test(t, func(t *testing.T) {
		index := &MockResourceIndex{}
		retry, err := server.applyExternalIndexUpdates(t.Context(), index, key, []string{"moved", "unreadable", "healthy"})
		require.NoError(t, err)
		require.Equal(t, 2, loads)
		require.Equal(t, []string{"moved", "unreadable"}, retry)
		require.Len(t, index.bulkItems, 2)
		require.Equal(t, ActionDelete, index.bulkItems[0].Action)
		require.Equal(t, "moved", index.bulkItems[0].Key.Name)
		require.Equal(t, ActionIndex, index.bulkItems[1].Action)
		require.Equal(t, "healthy", index.bulkItems[1].Doc.Key.Name)
	})
}

func TestExternalIndexRemovesStaleHitsWhenBuilderCannotLoad(t *testing.T) {
	key := dashboardType("ns")
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live: map[NamespacedResource][]string{key: {"moved"}},
	}}
	server := globalTestServer(t, storage, &mockSearchBackend{})
	info := server.builders.lookup[key.Group][key.Resource]
	info.Builder = nil
	info.Namespaced = func(context.Context, string, BlobSupport) (DocumentBuilder, error) {
		return nil, errors.New("datasource lookup unavailable")
	}
	server.builders.lookup[key.Group][key.Resource] = info

	synctest.Test(t, func(t *testing.T) {
		index := &MockResourceIndex{}
		names := []string{"deleted", "moved"}
		retry, err := server.applyExternalIndexUpdates(t.Context(), index, key, names)
		require.NoError(t, err)
		require.Equal(t, names, storage.read, "builder failure must not skip the storage reads")
		require.Equal(t, []string{"moved"}, retry, "only the live resource needs a retry")
		require.Len(t, index.bulkItems, len(names))
		for i, item := range index.bulkItems {
			require.Equal(t, ActionDelete, item.Action)
			require.Equal(t, names[i], item.Key.Name)
		}
	})
}

type stalledIndexBlob struct{ BlobSupport }

func (stalledIndexBlob) GetResourceBlob(ctx context.Context, _ *resourcepb.ResourceKey, _ *utils.BlobInfo, _ bool) (*resourcepb.GetBlobResponse, error) {
	if _, ok := ctx.Deadline(); !ok {
		return nil, errors.New("missing blob read deadline")
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestColdGlobalIndexBuildSkipsTimedOutBlob(t *testing.T) {
	for _, cancelBuild := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancel build: %t", cancelBuild), func(t *testing.T) {
			src := dashboardType("ns")
			storage := &multiTypeStorage{
				live:   map[NamespacedResource][]string{src: {"dash-a", "dash-b"}},
				bodies: map[string][]byte{"dash-a": fmt.Appendf(nil, `{"metadata":{"name":"dash-a","annotations":{%q:"blob-uid"}}}`, utils.AnnoKeyBlob)},
			}
			server := globalTestServer(t, storage, &mockSearchBackend{})
			server.builders.blob = stalledIndexBlob{}
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				if cancelBuild {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, time.Second)
					defer cancel()
				}
				idx, err := server.build(ctx, GlobalSearchKey(src.Namespace), 2, "test", false, time.Time{})
				if cancelBuild {
					require.ErrorIs(t, err, context.DeadlineExceeded)
					require.Nil(t, idx)
					require.Zero(t, server.reconcileQueue.Len())
					return
				}
				require.NoError(t, err)
				require.Equal(t, map[NamespacedResource][]string{src: {"dash-b"}}, indexedNames(t, idx.(*MockResourceIndex)))
				lastReconcile, err := idx.ReconciledAt()
				require.NoError(t, err)
				require.True(t, lastReconcile.IsZero(), "a build missing a document must not be marked reconciled")
				require.Equal(t, 1, server.reconcileQueue.Len())
			})
		})
	}
}

type retryIndexBlob struct {
	stalledIndexBlob
	calls           int
	succeedsOnRetry bool
}

func (b *retryIndexBlob) GetResourceBlob(ctx context.Context, key *resourcepb.ResourceKey, info *utils.BlobInfo, proxy bool) (*resourcepb.GetBlobResponse, error) {
	b.calls++
	if b.calls == 2 && b.succeedsOnRetry {
		return &resourcepb.GetBlobResponse{Value: []byte(`{"title":"Dashboard title","tags":["blob-tag"]}`)}, nil
	}
	return b.stalledIndexBlob.GetResourceBlob(ctx, key, info, proxy)
}

func TestGlobalIndexReplacementRetriesTimedOutBlob(t *testing.T) {
	for _, tc := range []struct {
		name            string
		succeedsOnRetry bool
		cancelBuild     bool
	}{
		{name: "retry succeeds", succeedsOnRetry: true},
		{name: "retry times out"},
		{name: "build context expires", cancelBuild: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := dashboardType("ns")
			key := GlobalSearchKey(src.Namespace)
			storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
				live:    map[NamespacedResource][]string{src: {"dash-a", "dash-b"}},
				listRVs: map[NamespacedResource]int64{src: 50},
				bodies: map[string][]byte{"dash-b": fmt.Appendf(nil,
					`{"metadata":{"name":"dash-b","labels":{"team":"search"},"annotations":{%q:"blob-uid"}}}`, utils.AnnoKeyBlob)},
			}}
			server, serving := repairServer(t, storage, nil)
			blob := &retryIndexBlob{succeedsOnRetry: tc.succeedsOnRetry}
			server.builders.blob = blob

			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				if tc.cancelBuild {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, 45*time.Second)
					defer cancel()
				}
				idx, err := server.build(ctx, key, 2, "test", true, time.Time{})
				require.Equal(t, 2, blob.calls)
				if tc.cancelBuild {
					require.ErrorIs(t, err, context.DeadlineExceeded)
					require.Nil(t, idx)
					require.Same(t, serving, server.search.PeekIndex(key))
					return
				}

				require.NoError(t, err)
				built := idx.(*MockResourceIndex)
				require.Equal(t, map[NamespacedResource][]string{src: {"dash-a", "dash-b"}}, indexedNames(t, built))
				doc := built.indexedItems()[1].Doc
				require.Equal(t, "search", doc.Labels["team"])
				if tc.succeedsOnRetry {
					require.Equal(t, "Dashboard title", doc.Title)
					require.Equal(t, int64(50), doc.RV)
					return
				}

				require.Equal(t, "dash-b", doc.Title)
				require.Empty(t, doc.Tags)
				require.Zero(t, doc.RV)
				reconciledAt, err := built.ReconciledAt()
				require.NoError(t, err)
				require.True(t, reconciledAt.IsZero())
				require.Equal(t, 1, server.reconcileQueue.Len())

				// The next reconcile reads the fallback document even though its
				// resource has not changed since the replacement was built.
				built.documentRefs = map[schema.GroupResource][]DocumentRef{
					dashboardsGroupResource: {{Name: "dash-a", RV: 50}, {Name: doc.Name, RV: doc.RV}},
				}
				server.builders.blob = &globalDocumentBlob{response: &resourcepb.GetBlobResponse{Value: []byte(`{"title":"Dashboard title"}`)}}
				_, err = server.reconcileResourceType(ctx, built, key, src)
				require.NoError(t, err)
				require.Equal(t, []string{"dash-b"}, storage.read)
				doc = built.indexedItems()[2].Doc
				require.Equal(t, "Dashboard title", doc.Title)
				require.Equal(t, int64(50), doc.RV)
			})
		})
	}
}

func TestGlobalIndexRefreshesFolderOnBlobReadTimeout(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(context.Context, *searchServer, *MockResourceIndex, NamespacedResource) error
	}{
		{name: "write notification", run: func(ctx context.Context, s *searchServer, idx *MockResourceIndex, src NamespacedResource) error {
			return s.writeCurrentState(ctx, idx, src, []string{"dash-a"})
		}},
		{name: "reconcile", run: func(ctx context.Context, s *searchServer, idx *MockResourceIndex, src NamespacedResource) error {
			_, err := s.reconcileResourceType(ctx, idx, GlobalSearchKey(src.Namespace), src)
			return err
		}},
		{name: "rebuild", run: func(ctx context.Context, s *searchServer, idx *MockResourceIndex, src NamespacedResource) error {
			_, err := s.rebuildResourceType(ctx, idx, GlobalSearchKey(src.Namespace), src)
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := dashboardType("ns")
			storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
				live:    map[NamespacedResource][]string{src: {"dash-a", "dash-b", "dash-c"}},
				listRVs: map[NamespacedResource]int64{src: 50},
				bodies: map[string][]byte{"dash-a": fmt.Appendf(nil,
					`{"metadata":{"name":"dash-a","annotations":{%q:"blob-uid",%q:"new-folder"}}}`, utils.AnnoKeyBlob, utils.AnnoKeyFolder)},
			}}
			refs := []DocumentRef{{Name: "dash-b", RV: 40}, {Name: "gone", RV: 40}}
			if tc.name != "reconcile" {
				// Reconciliation should also keep processing both passes if a
				// blob in the missing-document pass times out.
				refs = append([]DocumentRef{{Name: "dash-a", RV: 40}}, refs...)
			}
			server, idx := repairServer(t, storage, map[schema.GroupResource][]DocumentRef{dashboardsGroupResource: refs})
			server.builders.blob = stalledIndexBlob{}

			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				err := tc.run(t.Context(), server, idx, src)
				if tc.name == "write notification" {
					require.NoError(t, err)
				} else {
					require.ErrorIs(t, err, context.DeadlineExceeded)
				}
				require.Equal(t, 30*time.Second, time.Since(start))
				var indexed, removed []string
				for _, item := range idx.indexedItems() {
					if item.Action == ActionDelete {
						removed = append(removed, item.Key.Name)
					} else {
						indexed = append(indexed, item.Doc.Key.Name)
						if item.Doc.Key.Name == "dash-a" {
							require.Equal(t, "new-folder", item.Doc.Folder)
							require.Zero(t, item.Doc.RV, "a partial document must remain eligible for repair")
						}
					}
				}
				if tc.name == "write notification" {
					require.Equal(t, []string{"dash-a"}, indexed)
					require.Empty(t, removed)
					return
				}
				require.ElementsMatch(t, []string{"dash-a", "dash-b", "dash-c"}, indexed)
				require.Equal(t, []string{"gone"}, removed)
			})

			idx.bulkItems = nil
			server.builders.blob = &globalDocumentBlob{response: &resourcepb.GetBlobResponse{Value: []byte(`{"title":"New title"}`)}}
			require.NoError(t, tc.run(t.Context(), server, idx, src))
			for _, item := range idx.indexedItems() {
				if item.Action == ActionIndex && item.Doc.Key.Name == "dash-a" {
					require.Equal(t, "New title", item.Doc.Title)
					require.Equal(t, "new-folder", item.Doc.Folder)
					require.Equal(t, int64(50), item.Doc.RV)
					return
				}
			}
			t.Fatal("retry did not index dash-a")
		})
	}
}

func TestReconcileIndexesWhatIsMissing(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a", "dash-b"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 20},
	}}
	// The index holds one of the two, at the current version.
	server, idx := repairServer(t, storage, map[schema.GroupResource][]DocumentRef{
		dashboardsGroupResource: {{Name: "dash-a", RV: 20}},
	})

	res, err := server.reconcileResourceType(t.Context(), idx, GlobalSearchKey("ns"), dashboardType("ns"))
	require.NoError(t, err)
	assert.Equal(t, 1, res.Reindexed)
	assert.Equal(t, 0, res.Removed)

	// Only the missing one was read, and only it was written.
	assert.Equal(t, []string{"dash-b"}, storage.read)
	assert.Equal(t, map[NamespacedResource][]string{
		dashboardType("ns"): {"dash-b"},
	}, indexedNames(t, idx))
}

func TestReconcileIndexesWhatIsOutOfDate(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 30},
	}}
	// Present, but indexed at an older version than storage holds.
	server, idx := repairServer(t, storage, map[schema.GroupResource][]DocumentRef{
		dashboardsGroupResource: {{Name: "dash-a", RV: 20}},
	})

	res, err := server.reconcileResourceType(t.Context(), idx, GlobalSearchKey("ns"), dashboardType("ns"))
	require.NoError(t, err)
	assert.Equal(t, 1, res.Reindexed)
	assert.Equal(t, []string{"dash-a"}, storage.read)
}

// No readable version means out of date, not current.
func TestReconcileIndexesWhatHasNoVersion(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 30},
	}}
	server, idx := repairServer(t, storage, map[schema.GroupResource][]DocumentRef{
		dashboardsGroupResource: {{Name: "dash-a"}},
	})

	res, err := server.reconcileResourceType(t.Context(), idx, GlobalSearchKey("ns"), dashboardType("ns"))
	require.NoError(t, err)
	assert.Equal(t, 1, res.Reindexed)
}

func TestReconcileRemovesWhatStorageNoLongerHas(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 20},
	}}
	// A delete the index never heard about.
	server, idx := repairServer(t, storage, map[schema.GroupResource][]DocumentRef{
		dashboardsGroupResource: {{Name: "dash-a", RV: 20}, {Name: "gone", RV: 19}},
	})

	res, err := server.reconcileResourceType(t.Context(), idx, GlobalSearchKey("ns"), dashboardType("ns"))
	require.NoError(t, err)
	assert.Equal(t, 0, res.Reindexed)
	assert.Equal(t, 1, res.Removed)

	items := idx.indexedItems()
	require.Len(t, items, 1)
	assert.Equal(t, ActionDelete, items[0].Action)
	assert.Equal(t, "gone", items[0].Key.GetName())
	assert.Equal(t, []string{"gone"}, storage.read, "read first, as it may have been created since the listing")
}

// An agreeing index costs no reads or writes.
func TestReconcileDoesNothingWhenTheIndexAgrees(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a", "dash-b"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 20},
	}}
	server, idx := repairServer(t, storage, map[schema.GroupResource][]DocumentRef{
		dashboardsGroupResource: {{Name: "dash-a", RV: 20}, {Name: "dash-b", RV: 20}},
	})

	res, err := server.reconcileResourceType(t.Context(), idx, GlobalSearchKey("ns"), dashboardType("ns"))
	require.NoError(t, err)
	assert.Equal(t, 0, res.Reindexed)
	assert.Equal(t, 0, res.Removed)
	assert.Empty(t, storage.read)
	assert.Empty(t, idx.indexedItems())
}

// The listing is older than the index, so a newer indexed version is kept.
func TestReconcileLeavesNewerDocumentsAlone(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 20},
	}}
	server, idx := repairServer(t, storage, map[schema.GroupResource][]DocumentRef{
		dashboardsGroupResource: {{Name: "dash-a", RV: 25}},
	})

	res, err := server.reconcileResourceType(t.Context(), idx, GlobalSearchKey("ns"), dashboardType("ns"))
	require.NoError(t, err)
	assert.Equal(t, 0, res.Reindexed)
	assert.Equal(t, 0, res.Removed)
}

// A backend without batch reads still gets its objects read, one at a time.
func TestReconcileReadsOneAtATimeWhenBatchesAreUnsupported(t *testing.T) {
	storage := &reconcileStorage{
		multiTypeStorage: multiTypeStorage{
			live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a", "dash-b"}},
			listRVs: map[NamespacedResource]int64{dashboardType("ns"): 20},
		},
		noBatchReads: true,
	}
	server, idx := repairServer(t, storage, nil)

	res, err := server.reconcileResourceType(t.Context(), idx, GlobalSearchKey("ns"), dashboardType("ns"))
	require.NoError(t, err)
	assert.Equal(t, 2, res.Reindexed)
	assert.Equal(t, []string{"dash-a", "dash-b"}, storage.read)
}

// One unreadable object does not stop the rest of the repair.
func TestReconcileSkipsWhatItCannotRead(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 20},
	}}
	server, idx := repairServer(t, storage, nil)

	// The listing reports it, but by the time it is read it is gone.
	storage.afterList = func() { storage.live[dashboardType("ns")] = nil }

	_, err := server.reconcileResourceType(t.Context(), idx, GlobalSearchKey("ns"), dashboardType("ns"))
	require.NoError(t, err)
	assert.Equal(t, []string{"dash-a"}, storage.read, "it was found out of date and read")
	assert.Empty(t, idx.indexedItems())
}

// A storage failure is returned, not mistaken for a deleted object, so the caller
// retries.
func TestReconcileReturnsStorageFailures(t *testing.T) {
	storage := &reconcileStorage{
		multiTypeStorage: multiTypeStorage{
			live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a", "dash-b"}},
			listRVs: map[NamespacedResource]int64{dashboardType("ns"): 20},
		},
		readErr: errors.New("storage is unavailable"),
	}
	server, idx := repairServer(t, storage, nil)

	_, err := server.reconcileResourceType(t.Context(), idx, GlobalSearchKey("ns"), dashboardType("ns"))
	require.Error(t, err)
	assert.Empty(t, idx.indexedItems())
}

func TestReconcileKeepsMissingDocumentRepairsWhenExistingReadFails(t *testing.T) {
	src := dashboardType("ns")
	storage := &reconcileStorage{
		multiTypeStorage: multiTypeStorage{
			live:    map[NamespacedResource][]string{src: {"existing", "missing"}},
			listRVs: map[NamespacedResource]int64{src: 50},
		},
		readErrors: map[string]*resourcepb.ErrorResult{"existing": {Code: http.StatusServiceUnavailable, Message: "storage unavailable"}},
	}
	server, idx := repairServer(t, storage, map[schema.GroupResource][]DocumentRef{
		dashboardsGroupResource: {{Name: "existing", RV: 40}},
	})

	res, err := server.reconcileResourceType(t.Context(), idx, GlobalSearchKey(src.Namespace), src)
	require.ErrorContains(t, err, "storage unavailable")
	require.Equal(t, repairResult{Reindexed: 1}, res)
	require.Equal(t, []string{"missing", "existing"}, storage.read)
	require.Equal(t, map[NamespacedResource][]string{src: {"missing"}}, indexedNames(t, idx))
}

// A build failure does not stop a reconcile, and the next one retries it. This is
// the repair for changes the update path moves past.
func TestReconcileRetriesWhatFailedToBuild(t *testing.T) {
	storage := &reconcileStorage{
		multiTypeStorage: multiTypeStorage{
			live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a", "dash-b"}},
			listRVs: map[NamespacedResource]int64{dashboardType("ns"): 20},
		},
	}
	storage.broken = map[string]bool{"dash-b": true}
	server, idx := repairServer(t, storage, nil)

	res, err := server.reconcileResourceType(t.Context(), idx, GlobalSearchKey("ns"), dashboardType("ns"))
	require.NoError(t, err)
	assert.Equal(t, 1, res.Reindexed, "only what was written counts")
	assert.Equal(t, 1, res.Failed, "and the one that could not be built is reported")
	assert.Equal(t, map[NamespacedResource][]string{
		dashboardType("ns"): {"dash-a"},
	}, indexedNames(t, idx), "the one that failed is left out")

	// Once it builds, the next reconcile finds it still missing and indexes it.
	storage.broken = nil
	idx.documentRefs = map[schema.GroupResource][]DocumentRef{
		dashboardsGroupResource: {{Name: "dash-a", RV: 20}},
	}
	idx.bulkItems = nil
	res, err = server.reconcileResourceType(t.Context(), idx, GlobalSearchKey("ns"), dashboardType("ns"))
	require.NoError(t, err)
	assert.Equal(t, map[NamespacedResource][]string{
		dashboardType("ns"): {"dash-b"},
	}, indexedNames(t, idx))
}

// Standard fields only, as on every other path into this index.
func TestReconcileKeepsStandardFieldsOnly(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 20},
	}}
	server, idx := repairServer(t, storage, nil)

	_, err := server.reconcileResourceType(t.Context(), idx, GlobalSearchKey("ns"), dashboardType("ns"))
	require.NoError(t, err)

	items := idx.indexedItems()
	require.Len(t, items, 1)
	require.NotNil(t, items[0].Doc)
	assert.Empty(t, items[0].Doc.Fields)
	assert.Empty(t, items[0].Doc.SelectableFields)
}

var (
	dashboardsGroupResource = schema.GroupResource{Group: "dashboard.grafana.app", Resource: "dashboards"}
	foldersGroupResource    = schema.GroupResource{Group: "folder.grafana.app", Resource: "folders"}
)

// A document created and indexed after storage listed past its name is live, so
// it is read again rather than removed.
func TestReconcileDoesNotRemoveADocumentIndexedAfterTheListing(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a", "zz"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 20},
	}}
	server, idx := repairServer(t, storage, map[schema.GroupResource][]DocumentRef{
		dashboardsGroupResource: {{Name: "dash-a", RV: 20}, {Name: "zz", RV: 20}},
	})
	storage.onListed = func(name string) {
		if name != "dash-a" {
			return
		}
		// Storage has already read the names after dash-a, as it reads a page at a
		// time, so the listing goes on without "late". The index reaches "late",
		// in name order, after it is written.
		storage.live[dashboardType("ns")] = []string{"dash-a", "late", "zz"}
		idx.documentRefs[dashboardsGroupResource] = []DocumentRef{{Name: "dash-a", RV: 20}, {Name: "late", RV: 21}, {Name: "zz", RV: 20}}
	}

	res, err := server.reconcileResourceType(t.Context(), idx, GlobalSearchKey("ns"), dashboardType("ns"))
	require.NoError(t, err)
	assert.Equal(t, 0, res.Removed)
	assert.Equal(t, []string{"late"}, storage.read)
	for _, item := range idx.indexedItems() {
		assert.NotEqual(t, ActionDelete, item.Action, "removed %s", item.Key.GetName())
	}
}

// An object deleted after the listing reported it is read as not found, and goes
// from the index.
func TestReconcileRemovesWhatWasDeletedSinceTheListing(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 20},
	}}
	server, idx := repairServer(t, storage, map[schema.GroupResource][]DocumentRef{
		dashboardsGroupResource: {{Name: "dash-a", RV: 10}},
	})
	storage.afterList = func() { storage.live[dashboardType("ns")] = nil }

	res, err := server.reconcileResourceType(t.Context(), idx, GlobalSearchKey("ns"), dashboardType("ns"))
	require.NoError(t, err)
	assert.Equal(t, repairResult{Removed: 1}, res)
	items := idx.indexedItems()
	require.Len(t, items, 1)
	assert.Equal(t, ActionDelete, items[0].Action)
	assert.Equal(t, "dash-a", items[0].Key.GetName())
}

// Storage lists a name after the names that extend it with "-" or ".", while
// the index lists it before them. With real storage, an index that agrees costs
// no reads or writes all the same.
func TestReconcileMatchesNamesStorageListsInAnotherOrder(t *testing.T) {
	db, err := badger.Open(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	store, err := NewKVStorageBackend(KVBackendOptions{KvStore: NewBadgerKV(db)})
	require.NoError(t, err)
	writer, err := NewResourceServer(ResourceServerOptions{Backend: store})
	require.NoError(t, err)
	t.Cleanup(func() { _ = writer.Stop(context.WithoutCancel(t.Context())) })
	ctx := authlib.WithAuthInfo(t.Context(), &identity.StaticRequester{
		Type: authlib.TypeUser, Login: "testuser", UserID: 1, UserUID: "u1", OrgRole: authlib.RoleAdmin, IsGrafanaAdmin: true,
	})

	const ns = "default" // storage refuses names as short as "ns"
	// In index order, which is plain string order.
	names := []string{"a", "a-1", "a-1-x", "a.b", "b"}
	refs := make([]DocumentRef, 0, len(names))
	for _, name := range names {
		key := &resourcepb.ResourceKey{Namespace: ns, Group: "dashboard.grafana.app", Resource: "dashboards", Name: name}
		rsp, err := writer.Create(ctx, &resourcepb.CreateRequest{Key: key, Value: fmt.Appendf(nil,
			`{"apiVersion":"dashboard.grafana.app/v1","kind":"Dashboard","metadata":{"name":%q,"namespace":%q},"spec":{"title":%q}}`, name, ns, name)})
		require.NoError(t, err)
		require.NotNil(t, rsp)
		read := store.ReadResource(ctx, &resourcepb.ReadRequest{Key: key})
		require.Nil(t, read.Error)
		refs = append(refs, DocumentRef{Name: name, RV: read.ResourceVersion})
	}

	var listed []string
	_, err = store.ListIterator(ctx, &resourcepb.ListRequest{KeysOnly: true, Options: &resourcepb.ListOptions{
		Key: &resourcepb.ResourceKey{Namespace: ns, Group: "dashboard.grafana.app", Resource: "dashboards"},
	}}, func(it ListIterator) error {
		for it.Next() {
			listed = append(listed, it.Name())
		}
		return it.Error()
	})
	require.NoError(t, err)
	require.NotEqual(t, names, listed, "storage lists them in another order")

	idx := &MockResourceIndex{documentRefs: map[schema.GroupResource][]DocumentRef{dashboardsGroupResource: refs}}
	server := globalTestServer(t, store, &mockSearchBackend{cache: map[NamespacedResource]ResourceIndex{GlobalSearchKey(ns): idx}})
	res, err := server.reconcileResourceType(ctx, idx, GlobalSearchKey(ns), dashboardType(ns))
	require.NoError(t, err)
	assert.Equal(t, repairResult{}, res)
	assert.Empty(t, idx.indexedItems())
}

// Reads are chunked, but writes are not split per read chunk: each write has a
// fixed cost.
func TestReconcileWritesInFullBatches(t *testing.T) {
	names := make([]string, 0, 3*readChunkSize)
	for i := range 3 * readChunkSize {
		names = append(names, fmt.Sprintf("dash-%03d", i))
	}
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): names},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 20},
	}}
	server, idx := repairServer(t, storage, nil)

	res, err := server.reconcileResourceType(t.Context(), idx, GlobalSearchKey("ns"), dashboardType("ns"))
	require.NoError(t, err)
	assert.Equal(t, len(names), res.Reindexed)
	assert.Equal(t, 1, idx.bulkCalls)
}

// Large removals are split into normal-sized writes.
func TestReconcileRemovesInBatches(t *testing.T) {
	gone := make([]DocumentRef, 0, maxBatchSize+1)
	for i := range maxBatchSize + 1 {
		gone = append(gone, DocumentRef{Name: fmt.Sprintf("gone-%d", i), RV: 1})
	}
	server, idx := repairServer(t, &reconcileStorage{}, map[schema.GroupResource][]DocumentRef{
		dashboardsGroupResource: gone,
	})

	res, err := server.reconcileResourceType(t.Context(), idx, GlobalSearchKey("ns"), dashboardType("ns"))
	require.NoError(t, err)
	assert.Equal(t, maxBatchSize+1, res.Removed)
	assert.Equal(t, 2, idx.bulkCalls)
}

// An import can restore older versions, so a rebuild rewrites everything and
// removes what the import dropped.
func TestRebuildTypeRewritesTheWholeType(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a", "dash-b"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 50},
	}}
	server, idx := repairServer(t, storage, map[schema.GroupResource][]DocumentRef{
		// Newer than the restored version, and one the import dropped.
		dashboardsGroupResource: {{Name: "dash-a", RV: 100}, {Name: "gone", RV: 90}},
	})

	res, err := server.rebuildResourceType(t.Context(), idx, GlobalSearchKey("ns"), dashboardType("ns"))
	require.NoError(t, err)
	assert.Equal(t, repairResult{Reindexed: 2, Removed: 1}, res)

	var written, removed []string
	for _, item := range idx.indexedItems() {
		if item.Action == ActionDelete {
			removed = append(removed, item.Key.GetName())
			continue
		}
		written = append(written, item.Doc.Key.GetName())
	}
	assert.Equal(t, []string{"dash-a", "dash-b"}, written)
	assert.Equal(t, []string{"gone"}, removed)
	assert.Empty(t, storage.read, "bodies come from the listing, not from reads one by one")
}

// The old document may describe what the import replaced, so it is removed.
func TestRebuildTypeRemovesWhatFailsToBuild(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a", "dash-b"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 50},
	}}
	storage.broken = map[string]bool{"dash-b": true}
	server, idx := repairServer(t, storage, map[schema.GroupResource][]DocumentRef{
		dashboardsGroupResource: {{Name: "dash-a", RV: 40}, {Name: "dash-b", RV: 40}},
	})

	res, err := server.rebuildResourceType(t.Context(), idx, GlobalSearchKey("ns"), dashboardType("ns"))
	require.NoError(t, err)
	assert.Equal(t, repairResult{Reindexed: 1, Removed: 1, Failed: 1}, res)
}

// Same ordering guarantee as a reconcile.
func TestRebuildTypeDoesNotRemoveADocumentIndexedAfterTheListing(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 50},
	}}
	server, idx := repairServer(t, storage, map[schema.GroupResource][]DocumentRef{
		dashboardsGroupResource: {{Name: "dash-a", RV: 50}},
	})
	storage.afterList = func() {
		storage.live[dashboardType("ns")] = append(storage.live[dashboardType("ns")], "late")
		idx.documentRefs[dashboardsGroupResource] = append(idx.documentRefs[dashboardsGroupResource], DocumentRef{Name: "late", RV: 51})
	}

	res, err := server.rebuildResourceType(t.Context(), idx, GlobalSearchKey("ns"), dashboardType("ns"))
	require.NoError(t, err)
	assert.Equal(t, 0, res.Removed)
}

func TestRebuildTypeRefusesAPerResourceIndex(t *testing.T) {
	server, idx := repairServer(t, &reconcileStorage{}, nil)

	_, err := server.rebuildResourceType(t.Context(), idx, dashboardType("ns"), dashboardType("ns"))
	require.Error(t, err)
	assert.Empty(t, idx.indexedItems())
}

// Comparing with live objects would remove a per-resource index's trash.
func TestReconcileRefusesAPerResourceIndex(t *testing.T) {
	server, idx := repairServer(t, &reconcileStorage{}, nil)

	_, err := server.reconcileResourceType(t.Context(), idx, dashboardType("ns"), dashboardType("ns"))
	require.Error(t, err)
	assert.Empty(t, idx.indexedItems())
}

func TestReconcileRefusesAnotherNamespace(t *testing.T) {
	server, idx := repairServer(t, &reconcileStorage{}, nil)

	_, err := server.reconcileResourceType(t.Context(), idx, GlobalSearchKey("ns"), dashboardType("other"))
	require.Error(t, err)
	assert.Empty(t, idx.indexedItems())
}

// importedAt is what storage reports as the last import of dashboards and folders
// in namespace ns.
func importedAt(dashboards, folders time.Time) []ResourceLastImportTime {
	var out []ResourceLastImportTime
	if !dashboards.IsZero() {
		out = append(out, ResourceLastImportTime{NamespacedResource: dashboardType("ns"), LastImportTime: dashboards})
	}
	if !folders.IsZero() {
		out = append(out, ResourceLastImportTime{NamespacedResource: folderType("ns"), LastImportTime: folders})
	}
	return out
}

// heldAt is what an index holding both covered types records, with the import
// time it caught up with for each, zero for none.
func heldAt(dashboards, folders time.Time) map[schema.GroupResource]TypeBuild {
	return map[schema.GroupResource]TypeBuild{dashboardsGroupResource: {StorageImportTime: dashboards}, foldersGroupResource: {StorageImportTime: folders}}
}

var (
	importMonday  = time.Date(2026, 9, 28, 10, 0, 0, 0, time.UTC)
	importTuesday = importMonday.Add(24 * time.Hour)
)

// A build records every type it indexed, with the import each has, so a restart
// neither rebuilds types the index caught up with nor takes them for new ones.
func TestGlobalIndexBuildRecordsCompletedTypeBuilds(t *testing.T) {
	storage := &multiTypeStorage{
		live: map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}, folderType("ns"): {"folder-a"}},
	}
	storage.lastImportTimes = importedAt(importMonday, time.Time{})
	server := globalTestServer(t, storage, &mockSearchBackend{})

	idx, err := server.build(t.Context(), GlobalSearchKey("ns"), 2, "test", false, time.Time{})
	require.NoError(t, err)

	builds, err := idx.CompletedTypeBuilds()
	require.NoError(t, err)
	assert.Equal(t, heldAt(importMonday, time.Time{}), builds, "a type never imported is recorded too")
}

// An import into one type rebuilds that type, not the whole index, and records it.
func TestImportRebuildsOnlyTheImportedType(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}, folderType("ns"): {"folder-a"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 50, folderType("ns"): 50},
	}}
	storage.lastImportTimes = importedAt(importTuesday, importMonday)
	server, idx := repairServer(t, storage, nil)
	idx.completedTypeBuilds = heldAt(importMonday, importMonday)

	require.NoError(t, server.syncTypes(t.Context(), GlobalSearchKey("ns"), nil))

	assert.Equal(t, map[NamespacedResource][]string{
		dashboardType("ns"): {"dash-a"},
	}, indexedNames(t, idx), "folders were not imported again, so they are left alone")
	assert.Equal(t, importTuesday, idx.completedTypeBuilds[dashboardsGroupResource].StorageImportTime)
}

func TestImportCheckContinuesAfterBlobTimeout(t *testing.T) {
	dashboards, folders := dashboardType("ns"), folderType("ns")
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:   map[NamespacedResource][]string{dashboards: {"dash-a"}, folders: {"folder-a"}},
		bodies: map[string][]byte{"dash-a": fmt.Appendf(nil, `{"metadata":{"name":"dash-a","annotations":{%q:"blob-uid"}}}`, utils.AnnoKeyBlob)},
	}}
	storage.lastImportTimes = importedAt(importTuesday, importTuesday)
	server, idx := repairServer(t, storage, nil)
	idx.completedTypeBuilds = heldAt(importMonday, importMonday)
	server.builders.blob = stalledIndexBlob{}
	key := GlobalSearchKey("ns")

	synctest.Test(t, func(t *testing.T) {
		err := server.syncTypes(t.Context(), key, nil)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Equal(t, []NamespacedResource{dashboards, folders}, storage.listed)
		require.Equal(t, map[NamespacedResource][]string{dashboards: {"dash-a"}, folders: {"folder-a"}}, indexedNames(t, idx))
		require.Equal(t, heldAt(importMonday, importTuesday), idx.completedTypeBuilds)
	})

	server.builders.blob = &globalDocumentBlob{response: &resourcepb.GetBlobResponse{Value: []byte(`{"title":"Restored"}`)}}
	storage.listed = nil
	idx.bulkItems = nil
	require.NoError(t, server.syncTypes(t.Context(), key, nil))
	require.Equal(t, []NamespacedResource{dashboards}, storage.listed)
	require.Equal(t, map[NamespacedResource][]string{dashboards: {"dash-a"}}, indexedNames(t, idx))
	require.Equal(t, heldAt(importTuesday, importTuesday), idx.completedTypeBuilds)
}

// Nothing is done when storage reports the import the index already caught up
// with, or no import at all.
func TestImportCheckLeavesCaughtUpTypesAlone(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live: map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}, folderType("ns"): {"folder-a"}},
	}}
	storage.lastImportTimes = importedAt(importMonday, time.Time{})
	server, idx := repairServer(t, storage, nil)
	idx.completedTypeBuilds = heldAt(importMonday, time.Time{})

	require.NoError(t, server.syncTypes(t.Context(), GlobalSearchKey("ns"), nil))
	assert.Empty(t, idx.indexedItems())
	assert.Empty(t, storage.listed)
}

// An object that cannot be built would fail again, so it does not keep the type
// unrecorded, which would rebuild it at every check.
func TestImportCheckRecordsDespiteObjectsThatCannotBeBuilt(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a", "dash-b"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 50},
	}}
	storage.broken = map[string]bool{"dash-b": true}
	storage.lastImportTimes = importedAt(importTuesday, time.Time{})
	server, idx := repairServer(t, storage, nil)
	idx.completedTypeBuilds = heldAt(importMonday, time.Time{})

	require.NoError(t, server.syncTypes(t.Context(), GlobalSearchKey("ns"), nil))
	assert.Equal(t, importTuesday, idx.completedTypeBuilds[dashboardsGroupResource].StorageImportTime)
}

// A failure to read storage or the index is transient, so the import stays
// unrecorded and the next check tries again.
func TestImportCheckRetriesAfterAReadFailure(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 50},
	}}
	storage.lastImportTimes = importedAt(importTuesday, time.Time{})
	server, idx := repairServer(t, storage, nil)
	idx.completedTypeBuilds = heldAt(importMonday, time.Time{})
	idx.documentRefsErr = errors.New("index unavailable")

	require.Error(t, server.syncTypes(t.Context(), GlobalSearchKey("ns"), nil))
	assert.Equal(t, importMonday, idx.completedTypeBuilds[dashboardsGroupResource].StorageImportTime, "not recorded")

	idx.documentRefsErr = nil
	require.NoError(t, server.syncTypes(t.Context(), GlobalSearchKey("ns"), nil))
	assert.Equal(t, importTuesday, idx.completedTypeBuilds[dashboardsGroupResource].StorageImportTime)
}

// An import no longer rebuilds the whole global index: its reserved key is never
// imported, so the rebuild scan sees no import for it.
func TestImportDoesNotRebuildTheGlobalIndex(t *testing.T) {
	storage := &mockStorageBackend{lastImportTimes: importedAt(importTuesday, importTuesday)}
	s := &searchServer{storage: storage}

	times, err := s.getLastImportTimes(t.Context(), []NamespacedResource{GlobalSearchKey("ns")})
	require.NoError(t, err)
	assert.True(t, times[GlobalSearchKey("ns")].IsZero())
}

// The scan queues only the types storage reports as imported since the index
// caught up, so the rebuild workers, not the scan, do the work.
func TestImportQueuesARebuildOfOnlyTheImportedType(t *testing.T) {
	storage := &reconcileStorage{}
	storage.lastImportTimes = importedAt(importTuesday, importMonday)
	server, idx := repairServer(t, storage, nil)
	idx.completedTypeBuilds = heldAt(importMonday, importMonday)

	completeChs, err := server.queueTypeSyncs(t.Context(), []NamespacedResource{GlobalSearchKey("ns"), dashboardType("ns")}, nil)
	require.NoError(t, err)

	queued := server.rebuildQueue.Elements()
	require.Len(t, queued, 1)
	assert.Equal(t, GlobalSearchKey("ns"), queued[0].NamespacedResource)
	assert.Equal(t, []schema.GroupResource{dashboardsGroupResource}, queued[0].staleTypes)
	assert.Len(t, completeChs, 1, "so an explicit rebuild can wait for it")
}

func TestImportQueuesNothingWhenCaughtUp(t *testing.T) {
	storage := &reconcileStorage{}
	storage.lastImportTimes = importedAt(importMonday, time.Time{})
	server, idx := repairServer(t, storage, nil)
	idx.completedTypeBuilds = heldAt(importMonday, time.Time{})

	_, err := server.queueTypeSyncs(t.Context(), []NamespacedResource{GlobalSearchKey("ns")}, nil)
	require.NoError(t, err)
	assert.Zero(t, server.rebuildQueue.Len())
}

// Two requests for the same index before its turn are one rebuild covering both
// types.
func TestRebuildRequestsCombineImportedTypes(t *testing.T) {
	folders := foldersGroupResource
	a := rebuildRequest{NamespacedResource: GlobalSearchKey("ns"), staleTypes: []schema.GroupResource{dashboardsGroupResource}}
	b := rebuildRequest{NamespacedResource: GlobalSearchKey("ns"), staleTypes: []schema.GroupResource{folders, dashboardsGroupResource}}

	c, ok := combineRebuildRequests(a, b)
	require.True(t, ok)
	assert.Equal(t, []schema.GroupResource{dashboardsGroupResource, folders}, c.staleTypes)
}

// A worker given imported types rebuilds just those when no full rebuild is due.
func TestRebuildWorkerRebuildsOnlyImportedTypes(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}, folderType("ns"): {"folder-a"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 50, folderType("ns"): 50},
	}}
	storage.lastImportTimes = importedAt(importTuesday, time.Time{})
	server, idx := repairServer(t, storage, nil)
	// Current, so nothing but the import calls for a rebuild.
	idx.buildInfo = IndexBuildInfo{BuildTime: time.Now(), Features: CurrentIndexFeatures()}

	server.rebuildIndex(t.Context(), rebuildRequest{
		NamespacedResource: GlobalSearchKey("ns"),
		staleTypes:         []schema.GroupResource{dashboardsGroupResource},
	})

	assert.Equal(t, map[NamespacedResource][]string{
		dashboardType("ns"): {"dash-a"},
	}, indexedNames(t, idx), "folders were not imported, so they are not rewritten")
	assert.Equal(t, importTuesday, idx.completedTypeBuilds[dashboardsGroupResource].StorageImportTime)
}

// When a full rebuild is due anyway it wins: it rewrites every type, imported or
// not.
func TestRebuildWorkerPrefersAFullRebuildWhenDue(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live: map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}},
	}}
	storage.lastImportTimes = importedAt(importTuesday, time.Time{})
	search := &mockSearchBackend{}
	server := globalTestServer(t, storage, search)
	idx := &MockResourceIndex{buildInfo: IndexBuildInfo{BuildTime: importMonday, Features: CurrentIndexFeatures()}}
	search.cache = map[NamespacedResource]ResourceIndex{GlobalSearchKey("ns"): idx}

	server.rebuildIndex(t.Context(), rebuildRequest{
		NamespacedResource: GlobalSearchKey("ns"),
		minBuildTime:       importTuesday, // built before this, so a full rebuild is due
		staleTypes:         []schema.GroupResource{dashboardsGroupResource},
	})

	require.Len(t, search.buildIndexCalls, 1)
	assert.Equal(t, GlobalSearchKey("ns"), search.buildIndexCalls[0].key)
	assert.Empty(t, idx.indexedItems(), "the old index is replaced, not written to")
}

// An explicit rebuild of a global index catches up with imports of its covered
// types, and waits for it, as it did before only those types were rebuilt.
func TestRebuildIndexesCatchesUpAGlobalIndexWithImports(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 50},
	}}
	storage.lastImportTimes = importedAt(importTuesday, time.Time{})
	server, idx := repairServer(t, storage, nil)
	// Current in every other way, so only the import calls for work.
	idx.buildInfo = IndexBuildInfo{BuildTime: time.Now(), Features: CurrentIndexFeatures(), SearchFieldsHash: GlobalSearchFieldsHash()}
	require.NoError(t, server.init(t.Context()))
	t.Cleanup(server.stop)

	rsp, err := server.RebuildIndexes(t.Context(), &resourcepb.RebuildIndexesRequest{
		Namespace: "ns",
		Keys:      []*resourcepb.ResourceKey{{Namespace: "ns", Group: GlobalSearchGroup, Resource: GlobalSearchResource}},
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), rsp.RebuildCount)
	assert.Equal(t, importTuesday, idx.completedTypeBuilds[dashboardsGroupResource].StorageImportTime, "caught up before it returned")
}

// An explicit rebuild that cannot check a global index for imports reports it,
// rather than claiming it rebuilt nothing.
func TestRebuildIndexesReportsAFailedImportCheck(t *testing.T) {
	server, idx := repairServer(t, &reconcileStorage{}, nil)
	idx.completedTypeBuildsErr = errors.New("index unavailable")

	_, err := server.RebuildIndexes(t.Context(), &resourcepb.RebuildIndexesRequest{
		Namespace: "ns",
		Keys:      []*resourcepb.ResourceKey{{Namespace: "ns", Group: GlobalSearchGroup, Resource: GlobalSearchResource}},
	})
	rspErr := rpcErrorResult(t, err)
	assert.Contains(t, rspErr.Message, "index unavailable")
}

// Only a newer import counts, as for a per-resource index. An older time than
// the one recorded does not rebuild the type.
func TestImportCheckIgnoresAnOlderImportTime(t *testing.T) {
	storage := &reconcileStorage{}
	storage.lastImportTimes = importedAt(importMonday, time.Time{})
	server, idx := repairServer(t, storage, nil)
	idx.completedTypeBuilds = heldAt(importTuesday, time.Time{})

	completeChs, err := server.queueTypeSyncs(t.Context(), []NamespacedResource{GlobalSearchKey("ns")}, nil)
	require.NoError(t, err)
	assert.Empty(t, completeChs)
	assert.Zero(t, server.rebuildQueue.Len())
}

// A type rebuild replays no events first: a global index has none to replay.
func TestImportedTypeRebuildDoesNotUpdateTheIndex(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 50},
	}}
	storage.lastImportTimes = importedAt(importTuesday, time.Time{})
	server, idx := repairServer(t, storage, nil)

	require.NoError(t, server.syncTypes(t.Context(), GlobalSearchKey("ns"), nil))
	assert.Zero(t, idx.updateIndexCalls)
	assert.Equal(t, importTuesday, idx.completedTypeBuilds[dashboardsGroupResource].StorageImportTime)
}

// watchStorage hands out one stream of written keys a test controls.
type watchStorage struct {
	reconcileStorage

	keys chan *WrittenEvent
	// The watch stream, for a backend that cannot report written keys.
	events chan *WrittenEvent
	// Types asked for, and the reconnect callback, so a test can check them,
	// guarded by mu: the watch runs in its own goroutine.
	mu     sync.Mutex
	types  []schema.GroupResource
	onLost func(namespace string)
	err    error
}

func (m *watchStorage) WatchWrittenKeys(_ context.Context, types []schema.GroupResource, onLost func(namespace string)) (<-chan *WrittenEvent, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.types = types
	m.onLost = onLost
	return m.keys, nil
}

func (m *watchStorage) WatchWriteEvents(context.Context) (<-chan *WrittenEvent, error) {
	return m.events, nil
}

func (m *watchStorage) onReconnectSet() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.onLost != nil
}

func (m *watchStorage) watchedTypes() []schema.GroupResource {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.types
}

func (m *watchStorage) reconnect() {
	m.mu.Lock()
	onLost := m.onLost
	m.mu.Unlock()
	onLost("")
}

func writtenKey(key NamespacedResource, name string) *WrittenEvent {
	return &WrittenEvent{Key: &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: name}}
}

// A written key names an object; its current state is read from storage and
// written, and nothing is replayed.
func TestWatchWritesTheCurrentStateOfNotifiedObjects(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 50},
	}}
	server, idx := repairServer(t, storage, nil)

	server.applyWrittenKeys(t.Context(), []*WrittenEvent{
		writtenKey(dashboardType("ns"), "dash-a"),
		writtenKey(folderType("ns"), "folder-a"),
	})

	items := idx.indexedItems()
	require.Len(t, items, 2)
	assert.Equal(t, ActionIndex, items[0].Action)
	assert.Equal(t, "dash-a", items[0].Doc.Key.Name)
	assert.Empty(t, items[0].Doc.Fields, "standard fields only")
	assert.Equal(t, ActionDelete, items[1].Action)
	assert.Equal(t, "folder-a", items[1].Key.Name)
	assert.Zero(t, idx.updateIndexCalls, "nothing is replayed from the event log")
}

// A late create for an object deleted since then must not bring it back.
func TestWatchLateCreateOfADeletedObjectRemovesIt(t *testing.T) {
	server, idx := repairServer(t, &reconcileStorage{}, nil)

	server.applyWrittenKeys(t.Context(), []*WrittenEvent{
		writtenKey(dashboardType("ns"), "dash-gone"),
	})

	items := idx.indexedItems()
	require.Len(t, items, 1)
	assert.Equal(t, ActionDelete, items[0].Action)
}

// Several notifications for one object in a batch are one read and one write.
func TestWatchReadsEachObjectOnce(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live: map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}},
	}}
	server, idx := repairServer(t, storage, nil)

	server.applyWrittenKeys(t.Context(), []*WrittenEvent{
		writtenKey(dashboardType("ns"), "dash-a"),
		writtenKey(dashboardType("ns"), "dash-a"),
	})

	assert.Equal(t, []string{"dash-a"}, storage.read)
	assert.Len(t, idx.indexedItems(), 1)
}

// An object that cannot be built is removed, so a reconcile sees it missing.
func TestWatchRemovesWhatFailsToBuild(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live: map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}},
	}}
	storage.broken = map[string]bool{"dash-a": true}
	server, idx := repairServer(t, storage, nil)

	server.applyWrittenKeys(t.Context(), []*WrittenEvent{
		writtenKey(dashboardType("ns"), "dash-a"),
	})

	items := idx.indexedItems()
	require.Len(t, items, 1)
	assert.Equal(t, ActionDelete, items[0].Action)
}

// When storage cannot be read, nothing is written, so the index is not changed
// on a guess; a reconcile repairs it.
func TestWatchWritesNothingWhenStorageFails(t *testing.T) {
	storage := &reconcileStorage{readErr: errors.New("storage unavailable")}
	server, idx := repairServer(t, storage, nil)

	server.applyWrittenKeys(t.Context(), []*WrittenEvent{
		writtenKey(dashboardType("ns"), "dash-a"),
	})

	assert.Empty(t, idx.indexedItems())
}

func TestWatchIgnoresWhatTheIndexDoesNotCover(t *testing.T) {
	storage := &reconcileStorage{}
	server, idx := repairServer(t, storage, nil)

	playlists := NamespacedResource{Namespace: "ns", Group: "playlist.grafana.app", Resource: "playlists"}
	server.applyWrittenKeys(t.Context(), []*WrittenEvent{
		writtenKey(playlists, "my-playlist"),
		// Another namespace, which this instance holds no index for.
		writtenKey(dashboardType("other"), "not-mine"),
	})

	assert.Empty(t, storage.read, "nothing read for what no open index here covers")
	assert.Empty(t, idx.indexedItems())
}

// Keys are taken until the watch is cancelled; the stream itself never ends.
func TestWatchAppliesKeysUntilCancelled(t *testing.T) {
	storage := &watchStorage{}
	storage.live = map[NamespacedResource][]string{dashboardType("ns"): {"dash-a", "dash-b"}}
	// Create the builder cache outside the bubble: its cleanup goroutine has no stop hook.
	server, idx := repairServer(t, storage, nil)

	synctest.Test(t, func(t *testing.T) {
		storage.keys = make(chan *WrittenEvent, 4)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		storage.keys <- writtenKey(dashboardType("ns"), "dash-a")
		storage.keys <- writtenKey(dashboardType("ns"), "dash-b")
		done := make(chan struct{})
		go func() {
			defer close(done)
			server.runGlobalIndexWatch(ctx)
		}()

		// Consume the written keys before starting the watch batch deadline.
		synctest.Wait()

		// Flush the pending key batch and finish applying it to the global index.
		synctest.Sleep(globalWatchBatchWait)

		require.Len(t, idx.indexedItems(), 2)
		cancel()
		<-done

		assert.Equal(t, map[NamespacedResource][]string{dashboardType("ns"): {"dash-a", "dash-b"}}, indexedNames(t, idx))
	})
}

// Keys arriving shortly after the first go into one batch, so a burst of
// writes is one read and one write rather than one each. A key arriving later
// starts the next batch.
func TestWatchBatchesKeysArrivingTogether(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		keys := make(chan *WrittenEvent, 3)
		keys <- writtenKey(dashboardType("ns"), "dash-a")
		go func() {
			time.Sleep(globalWatchBatchWait / 2)
			keys <- writtenKey(dashboardType("ns"), "dash-b")
			time.Sleep(globalWatchBatchWait)
			keys <- writtenKey(dashboardType("ns"), "dash-c")
		}()

		batch, ok := nextWrittenKeysBatch(t.Context(), keys)
		require.True(t, ok)
		assert.Len(t, batch, 2)
		batch, ok = nextWrittenKeysBatch(t.Context(), keys)
		require.True(t, ok)
		assert.Len(t, batch, 1)
	})
}

// Keys can be lost before a watch is ready, as while the bus is unreachable,
// and while it is disconnected, so every open global index this instance owns is
// reconciled once the watch is ready and again after a reconnect.
func TestWatchReconcilesOwnedIndexesWhenReadyAndOnReconnect(t *testing.T) {
	storage := &watchStorage{}
	server, _ := repairServer(t, storage, nil)

	synctest.Test(t, func(t *testing.T) {
		storage.keys = make(chan *WrittenEvent)
		server.search.(*mockSearchBackend).openIndexes = []NamespacedResource{GlobalSearchKey("ns"), dashboardType("ns")}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan struct{})
		go func() {
			defer close(done)
			server.runGlobalIndexWatch(ctx)
		}()

		// Settle the global-index watch before inspecting its delivered or queued work.
		synctest.Wait()

		require.Equal(t, 1, server.reconcileQueue.Len())
		assert.Equal(t, GlobalSearchResourceTypes(), storage.watchedTypes())
		req, err := server.reconcileQueue.Next(ctx)
		require.NoError(t, err)
		assert.Equal(t, GlobalSearchKey("ns"), req.NamespacedResource)
		assert.True(t, req.reconcile)

		storage.reconnect()

		// Settle the global-index watch before inspecting its delivered or queued work.
		synctest.Wait()

		require.Equal(t, 1, server.reconcileQueue.Len())
		cancel()
		<-done
	})
}

// The bus delivers keys only of the types the watch asked for, so the watch is
// opened again when the covered types change.
func TestWatchFollowsCoverageChanges(t *testing.T) {
	yes := true
	storage := &watchStorage{}
	server, _ := repairServer(t, storage, nil)

	synctest.Test(t, func(t *testing.T) {
		storage.keys = make(chan *WrittenEvent)
		server.globalCoverage = NewGlobalSearchCoverageRegistry(testBuiltinManifests())
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan struct{})
		go func() {
			defer close(done)
			server.runGlobalIndexWatch(ctx)
		}()

		// Finish opening or replacing the watch before inspecting its covered resource types.
		synctest.Wait()

		require.Equal(t, GlobalSearchResourceTypes(), storage.watchedTypes())

		pages := schema.GroupResource{Group: "x.ext.grafana.app", Resource: "pages"}
		server.globalCoverage.Reload(testBuiltinManifests(), []*app.ManifestData{testGlobalManifest(pages.Group, testGlobalKind("Page", "Pages", &yes))})

		// Finish opening or replacing the watch before inspecting its covered resource types.
		synctest.Wait()

		require.Contains(t, storage.watchedTypes(), pages)
		cancel()
		<-done
	})
}

// scanCountingStorage counts the rebuild scans, each of which reads the import
// times once.
type scanCountingStorage struct {
	*reconcileStorage
	scans atomic.Int32
}

func (m *scanCountingStorage) ListResourceLastImportTimes(ctx context.Context) (map[NamespacedResource]time.Time, error) {
	m.scans.Add(1)
	return m.reconcileStorage.ListResourceLastImportTimes(ctx)
}

// A type added to the coverage is synced into open global indexes at once,
// not at the next periodic scan.
func TestCoverageChangeSyncsTypesAtOnce(t *testing.T) {
	yes := true
	storage := &scanCountingStorage{reconcileStorage: &reconcileStorage{}}
	server, idx := repairServer(t, storage, nil)

	synctest.Test(t, func(t *testing.T) {
		server.search.(*mockSearchBackend).openIndexes = []NamespacedResource{GlobalSearchKey("ns")}
		server.globalCoverage = NewGlobalSearchCoverageRegistry(testBuiltinManifests())
		for _, gr := range GlobalSearchResourceTypes() {
			require.NoError(t, idx.RecordCompletedTypeBuild(gr, TypeBuild{}))
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		server.bgTaskWg.Add(1)
		go server.runPeriodicScanForIndexesToRebuild(ctx)
		t.Cleanup(func() {
			cancel()
			server.bgTaskWg.Wait()
		})

		// After the scan at start, so only the change can queue the sync.

		// Finish the initial index scan before changing coverage, so only the change queues a sync.
		synctest.Wait()

		require.Equal(t, int32(1), storage.scans.Load())

		pages := schema.GroupResource{Group: "x.ext.grafana.app", Resource: "pages"}
		server.globalCoverage.Reload(testBuiltinManifests(), []*app.ManifestData{testGlobalManifest(pages.Group, testGlobalKind("Page", "Pages", &yes))})
		waitCtx, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		req, err := server.rebuildQueue.Next(waitCtx)
		require.NoError(t, err, "a type sync is queued")
		assert.Equal(t, GlobalSearchKey("ns"), req.NamespacedResource)
		assert.Equal(t, []schema.GroupResource{pages}, req.staleTypes)
	})
}

// blockingTypesIndex holds the first DocumentTypes call, which a type-sync scan
// makes after reading the coverage, until released.
type blockingTypesIndex struct {
	*MockResourceIndex
	reached, release chan struct{}
	once             sync.Once
}

func (b *blockingTypesIndex) DocumentTypes() ([]schema.GroupResource, error) {
	b.once.Do(func() {
		close(b.reached)
		<-b.release
	})
	return b.MockResourceIndex.DocumentTypes()
}

// A change while a scan runs, after it read the coverage, still starts another.
func TestCoverageChangeDuringAScanSyncsTypes(t *testing.T) {
	yes := true
	idx := &blockingTypesIndex{MockResourceIndex: &MockResourceIndex{}, reached: make(chan struct{}), release: make(chan struct{})}
	for _, gr := range GlobalSearchResourceTypes() {
		require.NoError(t, idx.RecordCompletedTypeBuild(gr, TypeBuild{}))
	}
	search := &mockSearchBackend{
		cache:       map[NamespacedResource]ResourceIndex{GlobalSearchKey("ns"): idx},
		openIndexes: []NamespacedResource{GlobalSearchKey("ns")},
	}
	server := globalTestServer(t, &reconcileStorage{}, search)
	server.globalCoverage = NewGlobalSearchCoverageRegistry(testBuiltinManifests())
	ctx, cancel := context.WithCancel(t.Context())
	server.bgTaskWg.Add(1)
	go server.runPeriodicScanForIndexesToRebuild(ctx)
	t.Cleanup(func() {
		cancel()
		server.bgTaskWg.Wait()
	})

	<-idx.reached
	pages := schema.GroupResource{Group: "x.ext.grafana.app", Resource: "pages"}
	server.globalCoverage.Reload(testBuiltinManifests(), []*app.ManifestData{testGlobalManifest(pages.Group, testGlobalKind("Page", "Pages", &yes))})
	close(idx.release)

	waitCtx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	req, err := server.rebuildQueue.Next(waitCtx)
	require.NoError(t, err, "a type sync is queued")
	assert.Equal(t, []schema.GroupResource{pages}, req.staleTypes)
}

// A backend that cannot report written keys is followed through its watch
// stream instead, which is slower but still live.
func TestWatchFallsBackToTheWatchStream(t *testing.T) {
	storage := &watchStorage{err: ErrWrittenKeysUnsupported}
	storage.live = map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}}
	server, idx := repairServer(t, storage, nil)

	synctest.Test(t, func(t *testing.T) {
		storage.events = make(chan *WrittenEvent, 1)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan struct{})
		go func() {
			defer close(done)
			server.runGlobalIndexWatch(ctx)
		}()

		storage.events <- &WrittenEvent{Type: resourcepb.WatchEvent_MODIFIED, Key: writtenKey(dashboardType("ns"), "dash-a").Key}

		// Consume the written keys before starting the watch batch deadline.
		synctest.Wait()

		// Flush the pending key batch and finish applying it to the global index.
		synctest.Sleep(globalWatchBatchWait)

		require.Len(t, idx.indexedItems(), 1)
		cancel()
		<-done
	})
}

func TestSearchDoesNotWaitForGlobalIndex(t *testing.T) {
	global := GlobalSearchKey("ns")
	dashboards := NamespacedResource{Namespace: "ns", Group: "dashboard.grafana.app", Resource: "dashboards"}

	globalIdx := &MockResourceIndex{}
	dashboardsIdx := &MockResourceIndex{}
	backend := &mockSearchBackend{
		cache: map[NamespacedResource]ResourceIndex{
			global:     globalIdx,
			dashboards: dashboardsIdx,
		},
	}
	s := &searchServer{
		search:             backend,
		log:                log.NewNopLogger(),
		indexMetrics:       ProvideIndexMetrics(nil),
		globalIndexEnabled: true,
	}

	idx, err := s.getOrCreateIndex(t.Context(), nil, global, "test")
	require.NoError(t, err)
	require.Equal(t, globalIdx, idx)
	// A global index is updated in the background, so the search reads
	// whatever it holds.
	assert.Equal(t, 0, globalIdx.updateIndexCalls)

	idx, err = s.getOrCreateIndex(t.Context(), nil, dashboards, "test")
	require.NoError(t, err)
	require.Equal(t, dashboardsIdx, idx)
	assert.Equal(t, 1, dashboardsIdx.updateIndexCalls)
}

// Fetching an index counts as using it, so notifications leave alone a global
// index another instance now owns, and it can be closed here.
func TestWatchSkipsAGlobalIndexOwnedElsewhere(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live: map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}},
	}}
	server, idx := repairServer(t, storage, nil)
	server.ownsIndexFn = func(NamespacedResource) (bool, error) { return false, nil }

	server.applyWrittenKeys(t.Context(), []*WrittenEvent{
		writtenKey(dashboardType("ns"), "dash-a"),
	})

	assert.Empty(t, storage.read)
	assert.Empty(t, idx.indexedItems())
}

// A global index replays no events, not even when a search opens it.
func TestSearchNeverUpdatesAGlobalIndex(t *testing.T) {
	search := &mockSearchBackend{}
	server := globalTestServer(t, &multiTypeStorage{}, search)
	_, err := server.build(t.Context(), GlobalSearchKey("ns"), 1, "test", false, time.Time{})
	require.NoError(t, err)

	for range 2 {
		idx, err := server.getOrCreateIndex(t.Context(), nil, GlobalSearchKey("ns"), "test")
		require.NoError(t, err)
		assert.Zero(t, idx.(*MockResourceIndex).updateIndexCalls)
	}
}

// A global index reused from disk, or restored from a snapshot, missed what
// changed while it was closed, so it is reconciled at once, whatever its slot.
func TestReopenedGlobalIndexIsReconciledAtOnce(t *testing.T) {
	server := globalTestServer(t, &multiTypeStorage{}, &mockSearchBackend{reusesFromDisk: true})

	_, err := server.build(t.Context(), GlobalSearchKey("ns"), 1, "test", false, time.Time{})
	require.NoError(t, err)

	queued := server.reconcileQueue.Elements()
	require.Len(t, queued, 1)
	assert.Equal(t, GlobalSearchKey("ns"), queued[0].NamespacedResource)
	assert.True(t, queued[0].reconcile)
}

// One just built missed what changed after its listing, since notifications
// have nowhere to go until it is published, so it is reconciled too.
func TestFreshGlobalIndexIsReconciled(t *testing.T) {
	server := globalTestServer(t, &multiTypeStorage{}, &mockSearchBackend{})

	_, err := server.build(t.Context(), GlobalSearchKey("ns"), 1, "test", false, time.Time{})
	require.NoError(t, err)

	queued := server.reconcileQueue.Elements()
	require.Len(t, queued, 1)
	assert.True(t, queued[0].reconcile)
}

// A global index gets no updater, so it never asks storage for changes since a
// checkpoint.
func TestGlobalIndexIsBuiltWithoutAnUpdater(t *testing.T) {
	search := &mockSearchBackend{}
	server := globalTestServer(t, &multiTypeStorage{}, search)

	_, err := server.build(t.Context(), GlobalSearchKey("ns"), 1, "test", false, time.Time{})
	require.NoError(t, err)
	assert.Nil(t, search.lastUpdater)
}

// The reader can add an error of its own after the last response; that must not
// be taken for an object.
func TestWatchToleratesAnExtraReadResponse(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live: map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}},
	}}
	storage.extraBatchResponse = true
	server, idx := repairServer(t, storage, nil)

	server.applyWrittenKeys(t.Context(), []*WrittenEvent{
		writtenKey(dashboardType("ns"), "dash-a"),
	})

	assert.Equal(t, map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}}, indexedNames(t, idx))
}

// A stream that never sends does not hold up shutdown.
func TestWatchStopsOnAnIdleStreamWhenCancelled(t *testing.T) {
	storage := &watchStorage{}
	server := globalTestServer(t, storage, &mockSearchBackend{})

	synctest.Test(t, func(t *testing.T) {
		storage.keys = make(chan *WrittenEvent)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan struct{})
		go func() {
			defer close(done)
			server.runGlobalIndexWatch(ctx)
		}()

		// Establish the idle watch before cancelling it to exercise shutdown while awaiting a key.
		synctest.Wait()

		require.True(t, storage.onReconnectSet())
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("still waiting for a key after cancellation")
		}
	})
}

var playlistsGroupResource = schema.GroupResource{Group: "playlist.grafana.app", Resource: "playlists"}

// A type added to what the index covers is indexed on its own and recorded,
// without rebuilding the types the index already holds.
func TestSyncIndexesANewlyCoveredType(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}, folderType("ns"): {"folder-a"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 50, folderType("ns"): 50},
	}}
	server, idx := repairServer(t, storage, nil)
	// Built when only dashboards were covered.
	idx.completedTypeBuilds = map[schema.GroupResource]TypeBuild{dashboardsGroupResource: {}}

	require.NoError(t, server.syncTypes(t.Context(), GlobalSearchKey("ns"), nil))

	assert.Equal(t, map[NamespacedResource][]string{folderType("ns"): {"folder-a"}}, indexedNames(t, idx))
	assert.Equal(t, heldAt(time.Time{}, time.Time{}), idx.completedTypeBuilds)
}

// A type dropped from what the index covers has its documents removed, and is
// forgotten, so it is not removed again.
func TestSyncRemovesATypeNoLongerCovered(t *testing.T) {
	server, idx := repairServer(t, &reconcileStorage{}, map[schema.GroupResource][]DocumentRef{
		playlistsGroupResource: {{Name: "playlist-b", RV: 40}, {Name: "playlist-a", RV: 40}},
	})
	idx.completedTypeBuilds = heldAt(time.Time{}, time.Time{})
	idx.completedTypeBuilds[playlistsGroupResource] = TypeBuild{StorageImportTime: importMonday}

	require.NoError(t, server.syncTypes(t.Context(), GlobalSearchKey("ns"), nil))

	items := idx.indexedItems()
	removed := make([]string, 0, len(items))
	for _, item := range items {
		require.Equal(t, ActionDelete, item.Action)
		assert.Equal(t, playlistsGroupResource, schema.GroupResource{Group: item.Key.Group, Resource: item.Key.Resource})
		removed = append(removed, item.Key.Name)
	}
	assert.Equal(t, []string{"playlist-a", "playlist-b"}, removed)
	assert.Equal(t, heldAt(time.Time{}, time.Time{}), idx.completedTypeBuilds)
	types, err := idx.DocumentTypes()
	require.NoError(t, err)
	assert.NotContains(t, types, playlistsGroupResource, "forgotten from both records")
}

// A removal that fails part way keeps the type recorded, so the next sync
// removes the rest.
func TestSyncRetriesARemovalThatFailedPartWay(t *testing.T) {
	refs := make([]DocumentRef, 0, maxBatchSize+1)
	for i := range maxBatchSize + 1 {
		refs = append(refs, DocumentRef{Name: fmt.Sprintf("playlist-%04d", i), RV: 40})
	}
	server, idx := repairServer(t, &reconcileStorage{}, map[schema.GroupResource][]DocumentRef{playlistsGroupResource: refs})
	idx.completedTypeBuilds = heldAt(time.Time{}, time.Time{})
	idx.completedTypeBuilds[playlistsGroupResource] = TypeBuild{}
	// The first batch of deletes goes through, the second fails.
	idx.failBulkFromCall = 2

	require.Error(t, server.syncTypes(t.Context(), GlobalSearchKey("ns"), nil))
	assert.Contains(t, idx.completedTypeBuilds, playlistsGroupResource, "still recorded")

	idx.failBulkFromCall = 0
	require.NoError(t, server.syncTypes(t.Context(), GlobalSearchKey("ns"), nil))
	assert.NotContains(t, idx.completedTypeBuilds, playlistsGroupResource)
}

// An index reused at startup is synced at once, not at the first tick of the
// rebuild scan.
func TestStartupSyncsTheTypesOfAReusedGlobalIndex(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{folderType("ns"): {"folder-a"}},
		listRVs: map[NamespacedResource]int64{folderType("ns"): 50},
	}}
	server, idx := repairServer(t, storage, nil)

	synctest.Test(t, func(t *testing.T) {
		server.search.(*mockSearchBackend).openIndexes = []NamespacedResource{GlobalSearchKey("ns")}
		// Written when only dashboards were covered.
		idx.completedTypeBuilds = map[schema.GroupResource]TypeBuild{dashboardsGroupResource: {}}
		idx.buildInfo = IndexBuildInfo{BuildTime: time.Now(), Features: CurrentIndexFeatures(), SearchFieldsHash: GlobalSearchFieldsHash()}

		require.NoError(t, server.init(t.Context()))
		t.Cleanup(server.stop)

		// Finish the startup type sync before checking that the reused index includes folders.
		synctest.Wait()

		{
			builds, err := idx.CompletedTypeBuilds()
			require.NoError(t, err)
			_, ok := builds[foldersGroupResource]
			require.True(t, ok)
		}
	})
}

func TestBackgroundStartupSyncsTypesAfterTheInitialScan(t *testing.T) {
	for _, indexedRV := range []int64{50, 100} {
		t.Run(fmt.Sprint(indexedRV), func(t *testing.T) {
			storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
				live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}},
				listRVs: map[NamespacedResource]int64{dashboardType("ns"): 50},
			}}
			storage.lastImportTimes = importedAt(importMonday, time.Time{})
			idx := &MockResourceIndex{
				buildInfo: IndexBuildInfo{BuildTime: time.Now(), Features: CurrentIndexFeatures(), SearchFieldsHash: GlobalSearchFieldsHash()},
				documentRefs: map[schema.GroupResource][]DocumentRef{
					dashboardsGroupResource: {{Name: "dash-a", RV: indexedRV}},
					playlistsGroupResource:  {{Name: "playlist-a", RV: 40}},
				},
				completedTypeBuilds: heldAt(importMonday, time.Time{}),
			}
			idx.completedTypeBuilds[playlistsGroupResource] = TypeBuild{StorageImportTime: importMonday}
			backend := &initialBuildTestBackend{reusedIndex: idx}
			backend.openIndexStats = []ResourceStats{{NamespacedResource: GlobalSearchKey("ns"), Count: 2}}
			// Create the builder cache outside the bubble: its cleanup goroutine has no stop hook.
			server := newInitialBuildTestServer(t, backend, nil, 1)
			server.storage = storage
			server.globalIndexStartupBuild = false

			synctest.Test(t, func(t *testing.T) {
				release := make(chan struct{})
				backend.beforeBuild = func(ctx context.Context, _ NamespacedResource, _ BuildIndexOptions) error {
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-release:
						return nil
					}
				}
				require.NoError(t, server.init(t.Context()))
				defer server.stop()

				// Finish the initial scan while the global build remains blocked, so it cannot queue the later type sync.
				synctest.Wait()

				require.Nil(t, backend.GetIndex(GlobalSearchKey("ns")), "the initial scan must finish before this index opens")
				storage.lastImportTimes = importedAt(importTuesday, time.Time{})
				close(release)

				// Finish the released global build and its deferred startup type sync before reading completed types.
				synctest.Wait()

				builds, err := idx.CompletedTypeBuilds()
				require.NoError(t, err)
				require.Equal(t, importTuesday, builds[dashboardsGroupResource].StorageImportTime, "use the import time at opening, not the cached startup time")
				require.NotContains(t, builds, playlistsGroupResource)
				items := idx.indexedItems()
				require.Len(t, items, 2, "repair imports and removed types without waiting for the next scan")
				require.Equal(t, ActionIndex, items[0].Action)
				require.Equal(t, "dash-a", items[0].Doc.Title)
				require.Equal(t, int64(50), items[0].Doc.RV)
				require.Equal(t, ActionDelete, items[1].Action)
				require.Equal(t, "playlist-a", items[1].Key.Name)
			})
		})
	}
}

// The rebuild scan notices a coverage change the same way it notices an import.
func TestScanQueuesCoverageChanges(t *testing.T) {
	server, idx := repairServer(t, &reconcileStorage{}, nil)
	// Holds dashboards, and a type no longer covered, but not folders.
	idx.completedTypeBuilds = map[schema.GroupResource]TypeBuild{dashboardsGroupResource: {}, playlistsGroupResource: {}}

	_, err := server.queueTypeSyncs(t.Context(), []NamespacedResource{GlobalSearchKey("ns")}, nil)
	require.NoError(t, err)

	queued := server.rebuildQueue.Elements()
	require.Len(t, queued, 1)
	assert.ElementsMatch(t, []schema.GroupResource{foldersGroupResource, playlistsGroupResource}, queued[0].staleTypes)
}

// A type written only in part, as when a release that added it is rolled back
// mid-sync, is never recorded, but its documents are still found and removed.
func TestSyncRemovesAPartlyWrittenTypeNoLongerCovered(t *testing.T) {
	server, idx := repairServer(t, &reconcileStorage{}, map[schema.GroupResource][]DocumentRef{
		playlistsGroupResource: {{Name: "playlist-a", RV: 40}},
	})
	idx.completedTypeBuilds = heldAt(time.Time{}, time.Time{})

	require.NoError(t, server.syncTypes(t.Context(), GlobalSearchKey("ns"), nil))

	items := idx.indexedItems()
	require.Len(t, items, 1)
	assert.Equal(t, ActionDelete, items[0].Action)
	assert.Equal(t, "playlist-a", items[0].Key.Name)
}

// The API that serves this search is enabled separately, so a search before the
// index is enabled is answered as unavailable rather than as a server error.
func TestGlobalSearchIsUnavailableWhileTheIndexIsDisabled(t *testing.T) {
	server := globalTestServer(t, &multiTypeStorage{}, &mockSearchBackend{})
	server.globalIndexEnabled = false

	_, err := server.Search(t.Context(), &resourcepb.ResourceSearchRequest{
		Options:      &resourcepb.ListOptions{Key: &resourcepb.ResourceKey{Namespace: "ns", Group: GlobalSearchGroup, Resource: GlobalSearchResource}},
		Limit:        10,
		ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
	})
	rspErr := rpcErrorResult(t, err)
	assert.Equal(t, int32(http.StatusServiceUnavailable), rspErr.Code)
}

func TestRebuildRequestsCombineReconcile(t *testing.T) {
	a := rebuildRequest{NamespacedResource: GlobalSearchKey("ns"), staleTypes: []schema.GroupResource{dashboardsGroupResource}}
	b := rebuildRequest{NamespacedResource: GlobalSearchKey("ns"), reconcile: true}

	c, ok := combineRebuildRequests(a, b)
	require.True(t, ok)
	assert.True(t, c.reconcile)
	assert.Equal(t, []schema.GroupResource{dashboardsGroupResource}, c.staleTypes)
}

// A reconcile runs through rebuildIndex, so it never overlaps a rebuild of
// the same index, and repairs every covered type.
func TestRebuildWorkerReconcilesTheGlobalIndex(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}, folderType("ns"): {"folder-a"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 50, folderType("ns"): 50},
	}}
	// Missing folder-a, and still holding a dashboard deleted since.
	server, idx := repairServer(t, storage, map[schema.GroupResource][]DocumentRef{
		dashboardsGroupResource: {{Name: "dash-a", RV: 50}, {Name: "dash-gone", RV: 40}},
	})
	idx.buildInfo = IndexBuildInfo{BuildTime: time.Now(), Features: CurrentIndexFeatures(), SearchFieldsHash: GlobalSearchFieldsHash()}

	server.rebuildIndex(t.Context(), rebuildRequest{NamespacedResource: GlobalSearchKey("ns"), reconcile: true})

	var indexed, removed []string
	for _, item := range idx.indexedItems() {
		if item.Action == ActionDelete {
			removed = append(removed, item.Key.Name)
		} else {
			indexed = append(indexed, item.Doc.Key.Name)
		}
	}
	assert.Equal(t, []string{"folder-a"}, indexed)
	assert.Equal(t, []string{"dash-gone"}, removed)
	assert.NotZero(t, idx.reconciledAt, "recorded, so it is not compared again for an interval")
}

// Only the global indexes this instance owns are reconciled here, and only
// once they are due.
func TestReconcileQueuesOnlyOwnedGlobalIndexes(t *testing.T) {
	server, _ := repairServer(t, &reconcileStorage{}, nil)
	search := server.search.(*mockSearchBackend)
	search.cache[GlobalSearchKey("elsewhere")] = &MockResourceIndex{}
	search.cache[dashboardType("ns")] = &MockResourceIndex{}
	server.ownsIndexFn = func(key NamespacedResource) (bool, error) { return key.Namespace == "ns", nil }

	server.queueDueReconciles([]NamespacedResource{GlobalSearchKey("ns"), GlobalSearchKey("elsewhere"), dashboardType("ns")}, time.Now())

	queued := server.reconcileQueue.Elements()
	require.Len(t, queued, 1)
	assert.Equal(t, GlobalSearchKey("ns"), queued[0].NamespacedResource)
	assert.True(t, queued[0].reconcile)
}

// Each index is compared once per interval, at its own slot.
func TestReconcileComesDueAtTheIndexSlot(t *testing.T) {
	server, idx := repairServer(t, &reconcileStorage{}, nil)
	slot := lastReconcileSlot(GlobalSearchKey("ns"), time.Now())

	idx.reconciledAt = slot.Add(time.Second)
	server.queueDueReconciles([]NamespacedResource{GlobalSearchKey("ns")}, slot.Add(globalIndexReconcileInterval-time.Second))
	assert.Zero(t, server.reconcileQueue.Len(), "compared since its slot, and the next is not here yet")

	server.queueDueReconciles([]NamespacedResource{GlobalSearchKey("ns")}, slot.Add(globalIndexReconcileInterval+time.Second))
	assert.Equal(t, 1, server.reconcileQueue.Len(), "its next slot has passed")
}

// Slots repeat every interval, at an offset taken from the key.
func TestReconcileSlotsRepeatEveryInterval(t *testing.T) {
	now := time.Now()
	slot := lastReconcileSlot(GlobalSearchKey("ns"), now)
	assert.False(t, slot.After(now))
	assert.Less(t, now.Sub(slot), globalIndexReconcileInterval)
	assert.Equal(t, slot.Add(globalIndexReconcileInterval), lastReconcileSlot(GlobalSearchKey("ns"), now.Add(globalIndexReconcileInterval)))
}

// A build lists everything, so it counts as a comparison with storage.
func TestGlobalIndexBuildRecordsReconciledAt(t *testing.T) {
	storage := &multiTypeStorage{live: map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}}}
	server := globalTestServer(t, storage, &mockSearchBackend{})
	before := time.Now()

	idx, err := server.build(t.Context(), GlobalSearchKey("ns"), 1, "test", false, time.Time{})
	require.NoError(t, err)

	reconciledAt, err := idx.ReconciledAt()
	require.NoError(t, err)
	assert.False(t, reconciledAt.Before(before))
}

// A reconcile that failed for a type is not recorded, so the next scan tries
// again rather than waiting another interval.
func TestFailedReconcileIsNotRecorded(t *testing.T) {
	server, idx := repairServer(t, &reconcileStorage{}, nil)
	idx.documentRefsErr = errors.New("index unavailable")

	_, err := server.reconcileGlobalIndex(t.Context(), GlobalSearchKey("ns"))
	require.Error(t, err)
	assert.Zero(t, idx.reconciledAt)
}

// Every reconcile is timed under its result, and reports what it repaired.
func TestReconcileIsTimedByResult(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-new", "dash-broken"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 50},
	}}
	storage.broken = map[string]bool{"dash-broken": true}
	server, idx := repairServer(t, storage, map[schema.GroupResource][]DocumentRef{
		dashboardsGroupResource: {{Name: "dash-gone", RV: 40}},
	})

	res, err := server.reconcileGlobalIndex(t.Context(), GlobalSearchKey("ns"))
	require.NoError(t, err)
	assert.Equal(t, repairResult{Reindexed: 1, Removed: 1, Failed: 1}, res)

	idx.documentRefsErr = errors.New("index unavailable")
	_, err = server.reconcileGlobalIndex(t.Context(), GlobalSearchKey("ns"))
	require.Error(t, err)

	observed := func(result string) uint64 {
		m := &dto.Metric{}
		require.NoError(t, server.indexMetrics.GlobalReconcileDuration.WithLabelValues(result).(prometheus.Histogram).Write(m))
		return m.GetHistogram().GetSampleCount()
	}
	assert.Equal(t, uint64(1), observed("success"))
	assert.Equal(t, uint64(1), observed("failure"))
}

// The index is looked up for each batch, so once a rebuild or a reopen has
// replaced it, notifications go to the replacement, not the old one.
func TestWatchWritesToAReplacedIndex(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live: map[NamespacedResource][]string{dashboardType("ns"): {"dash-a", "dash-b"}},
	}}
	server, old := repairServer(t, storage, nil)

	server.applyWrittenKeys(t.Context(), []*WrittenEvent{
		writtenKey(dashboardType("ns"), "dash-a"),
	})
	replacement := &MockResourceIndex{}
	server.search.(*mockSearchBackend).cache[GlobalSearchKey("ns")] = replacement
	server.applyWrittenKeys(t.Context(), []*WrittenEvent{
		writtenKey(dashboardType("ns"), "dash-b"),
	})

	assert.Equal(t, map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}}, indexedNames(t, old))
	assert.Equal(t, map[NamespacedResource][]string{dashboardType("ns"): {"dash-b"}}, indexedNames(t, replacement))
}

// An import can restore an object at an older version than the index holds. A
// written key still makes the index hold what storage holds.
func TestWatchWritesWhatAnImportRestored(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 30},
	}}
	storage.titles = map[string]string{"dash-a": "From the backup"}
	server, idx := repairServer(t, storage, map[schema.GroupResource][]DocumentRef{
		dashboardsGroupResource: {{Name: "dash-a", RV: 50}},
	})
	server.applyWrittenKeys(t.Context(), []*WrittenEvent{writtenKey(dashboardType("ns"), "dash-a")})

	items := idx.indexedItems()
	require.Len(t, items, 1)
	assert.Equal(t, "From the backup", items[0].Doc.Title)
}

// Keys dropped for one namespace reconcile only that namespace's index, if this
// instance owns it and has it open; an empty namespace reconciles every one.
func TestLostKeysReconcileTheirNamespace(t *testing.T) {
	server, _ := repairServer(t, &reconcileStorage{}, nil)
	search := server.search.(*mockSearchBackend)
	search.cache[GlobalSearchKey("other")] = &MockResourceIndex{}
	search.openIndexes = []NamespacedResource{GlobalSearchKey("ns"), GlobalSearchKey("other"), dashboardType("ns")}

	server.queueReconcileAfterLostKeys("ns")
	server.queueReconcileAfterLostKeys("not-open")
	queued := server.reconcileQueue.Elements()
	require.Len(t, queued, 1)
	assert.Equal(t, GlobalSearchKey("ns"), queued[0].NamespacedResource)

	server.queueReconcileAfterLostKeys("")
	assert.Equal(t, 2, server.reconcileQueue.Len(), "every open global index, merged with the one already queued")
}

// Reconciles have their own queue and workers, so a burst of them, as after a
// restart, does not hold up rebuilds.
func TestReconcilesDoNotQueueAheadOfRebuilds(t *testing.T) {
	server, _ := repairServer(t, &reconcileStorage{}, nil)
	for i := range 100 {
		server.queueReconcile(GlobalSearchKey(fmt.Sprintf("ns-%d", i)))
	}
	assert.Equal(t, 100, server.reconcileQueue.Len())
	assert.Zero(t, server.rebuildQueue.Len())
}

// The reconcile workers run queued reconciles, and stop with the server.
func TestReconcileWorkerRunsQueuedReconciles(t *testing.T) {
	storage := &reconcileStorage{multiTypeStorage: multiTypeStorage{
		live:    map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}},
		listRVs: map[NamespacedResource]int64{dashboardType("ns"): 50},
	}}
	server, idx := repairServer(t, storage, nil)

	synctest.Test(t, func(t *testing.T) {
		idx.buildInfo = IndexBuildInfo{BuildTime: time.Now(), Features: CurrentIndexFeatures(), SearchFieldsHash: GlobalSearchFieldsHash()}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan struct{})
		go func() {
			defer close(done)
			server.runGlobalIndexReconciler(ctx)
		}()

		server.queueReconcile(GlobalSearchKey("ns"))

		// Finish the queued reconcile before inspecting its checkpoint and indexed documents.
		synctest.Wait()

		{
			at, err := idx.ReconciledAt()
			require.True(t, err == nil && !at.IsZero())
		}
		assert.Equal(t, map[NamespacedResource][]string{dashboardType("ns"): {"dash-a"}}, indexedNames(t, idx))
		cancel()
		<-done
	})
}

// A reconcile that arrives while the index is being rebuilt is set aside, and
// goes back to the reconcile queue, not the rebuild queue, once that finishes.
func TestReconcileDeferredBehindARebuildReturnsToTheReconcileQueue(t *testing.T) {
	storage := &reconcileStorage{}
	server, idx := repairServer(t, storage, nil)
	idx.buildInfo = IndexBuildInfo{BuildTime: time.Now(), Features: CurrentIndexFeatures(), SearchFieldsHash: GlobalSearchFieldsHash()}
	state := &rebuildState{}
	server.inFlightRebuilds[GlobalSearchKey("ns")] = state

	server.rebuildIndex(t.Context(), rebuildRequest{NamespacedResource: GlobalSearchKey("ns"), reconcile: true})
	require.NotNil(t, state.deferred, "set aside while the rebuild runs")
	assert.Zero(t, server.reconcileQueue.Len()+server.rebuildQueue.Len())

	server.finishRebuild(GlobalSearchKey("ns"), state)

	assert.Equal(t, 1, server.reconcileQueue.Len())
	assert.Zero(t, server.rebuildQueue.Len())
}

func TestOnlyReconcile(t *testing.T) {
	assert.True(t, rebuildRequest{NamespacedResource: GlobalSearchKey("ns"), reconcile: true}.onlyReconcile())
	assert.False(t, rebuildRequest{NamespacedResource: GlobalSearchKey("ns"), reconcile: true, staleTypes: []schema.GroupResource{dashboardsGroupResource}}.onlyReconcile())
	assert.False(t, rebuildRequest{NamespacedResource: GlobalSearchKey("ns"), reconcile: true, minBuildTime: time.Now()}.onlyReconcile())
	assert.False(t, rebuildRequest{NamespacedResource: GlobalSearchKey("ns")}.onlyReconcile())
}

// The other order: a rebuild that arrives while the index is being reconciled is
// set aside, goes back to the rebuild queue, not the reconcile queue, and reports
// completion only once it has run.
func TestRebuildDeferredBehindAReconcileReturnsToTheRebuildQueue(t *testing.T) {
	server, _ := repairServer(t, &reconcileStorage{}, nil)
	state := &rebuildState{}
	server.inFlightRebuilds[GlobalSearchKey("ns")] = state // a reconcile is running

	done := make(chan struct{})
	server.rebuildIndex(t.Context(), rebuildRequest{
		NamespacedResource: GlobalSearchKey("ns"),
		// Built before this, so a full rebuild is due.
		minBuildTime:     time.Now().Add(time.Hour),
		completeChannels: []chan<- struct{}{done},
	})
	require.NotNil(t, state.deferred, "set aside while the reconcile runs")
	requireOpen(t, done, "not complete while set aside")

	server.finishRebuild(GlobalSearchKey("ns"), state)
	assert.Zero(t, server.reconcileQueue.Len())
	require.Equal(t, 1, server.rebuildQueue.Len())
	requireOpen(t, done, "not complete until the follow-up runs")

	req, err := server.rebuildQueue.Next(t.Context())
	require.NoError(t, err)
	server.rebuildIndex(t.Context(), req)
	select {
	case <-done:
	default:
		t.Fatal("not complete after the follow-up ran")
	}
}

func requireOpen(t *testing.T, ch <-chan struct{}, msg string) {
	t.Helper()
	select {
	case <-ch:
		t.Fatal(msg)
	default:
	}
}

// A name storage lists after the names extending it is compared as soon as both
// sides have seen it, so pairs like a/a-1 do not pile up over a long listing.
// Either side can be the one that lists it first.
func TestRefDiffComparesReorderedNamesAsSoonAsBothSidesHaveThem(t *testing.T) {
	nameOrder := make([]string, 0, 2000)
	keyOrder := make([]string, 0, 2000)
	for i := range 1000 {
		base := fmt.Sprintf("p%04d", i)
		nameOrder = append(nameOrder, base, base+"-1")
		keyOrder = append(keyOrder, base+"-1", base)
	}
	for _, tc := range []struct {
		name            string
		indexed, stored []string
	}{
		{"as the index and storage list them", nameOrder, keyOrder},
		{"the other way round", keyOrder, nameOrder},
	} {
		t.Run(tc.name, func(t *testing.T) {
			refs := func(yield func(DocumentRef, error) bool) {
				for _, name := range tc.indexed {
					if !yield(DocumentRef{Name: name, RV: 20}, nil) {
						return
					}
				}
			}
			diff := newRefDiff()
			peak := 0
			listing := &hookedListIterator{
				ListIterator: &namedListIterator{names: tc.stored, rv: 20, keysOnly: true},
				onNext: func(string) {
					peak = max(peak, len(diff.onlyIndexed)+len(diff.onlyStored))
				},
			}

			require.NoError(t, diff.walk(refs, listing))
			assert.LessOrEqual(t, peak, 1)
			assert.Empty(t, diff.onlyIndexed)
			assert.Empty(t, diff.onlyStored)
			assert.Empty(t, diff.outdated)
		})
	}
}
