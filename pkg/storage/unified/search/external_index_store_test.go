package search

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resource/kv"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search/enginepb"
)

func TestReadExternalIndexState(t *testing.T) {
	store := newTestBadgerKV(t)
	key := resource.NamespacedResource{Namespace: "stacks-123", Group: dashboardGroup, Resource: dashboardResource}
	read := func() (*externalIndexState, error) {
		return readExternalIndexState(t.Context(), store, key)
	}
	got, err := read()
	require.NoError(t, err)
	require.Nil(t, got)

	previous := &publishedExternalIndex{Generation: "first", SchemaRevision: "revision", BuildResourceVersion: 15}
	active := &publishedExternalIndex{Generation: "active", SchemaRevision: "revision", BuildResourceVersion: 30}
	saveExternalIndexState(t, store, key, 9, previous)
	saveExternalIndexState(t, store, key, 10, active)
	other := key
	other.Namespace += "4"
	saveExternalIndexState(t, store, other, 11, previous)
	got, err = read()
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Equal(t, active, got.Active)

	saveExternalIndexState(t, store, key, 11, &publishedExternalIndex{Generation: "missing-schema"})
	_, err = read()
	require.ErrorContains(t, err, "incomplete active external search index")

	saveExternalIndexState(t, store, key, 12, &publishedExternalIndex{Generation: "negative-rv", SchemaRevision: "revision", BuildResourceVersion: -1})
	_, err = read()
	require.ErrorContains(t, err, "negative build resource version")
}

func TestReplicasSearchPublishedExternalIndexWithoutWriting(t *testing.T) {
	ctx, runner, _, query := newMemoryPostRankSearch(t)
	key := runner.key
	registry := resource.NewSearchFieldsRegistry(nil, nil, nil)
	_, revision, _ := registry.ForKey(key)
	scope := grpcTestScope(key)
	scope.Indexes[0].SchemaRevision = "previous-revision"
	scope.RequiredFeatures = []string{enginepb.FeatureIndexGenerations}
	docKey := &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: "allowed"}
	engine := &grpcTestEngine{scope: scope, docs: map[string]*enginepb.DocumentWrite{
		docKey.Name: {Key: docKey, Action: &enginepb.DocumentWrite_Upsert{Upsert: &enginepb.SearchDocument{
			Title: "Shared dashboard", ResourceVersion: 10, Folder: "team",
		}}},
	}}
	store := newTestBadgerKV(t)
	metrics := resource.ProvideIndexMetrics(nil)
	newReplica := func() *routedSearchBackend {
		return &routedSearchBackend{
			engine:   newQueryTestClient(t, engine),
			registry: registry,
			metrics:  metrics,
			enabled:  func(string) bool { return true },
		}
	}
	first := newReplica()
	unpublished, err := first.RemoteBackendForSearch(ctx, store, key, query)
	require.NoError(t, err)
	require.Nil(t, unpublished.GetIndex(key), "without shared state, the replica can still build its own generation")

	saveExternalIndexState(t, store, key, 1, nil)
	building, err := first.RemoteBackendForSearch(ctx, store, key, query)
	require.NoError(t, err)
	require.Nil(t, building, "use Bleve while the first shared generation is being built")

	active := &publishedExternalIndex{
		Generation:           scope.Indexes[0].Generation,
		SchemaRevision:       scope.Indexes[0].SchemaRevision,
		BuildResourceVersion: 30,
	}
	saveExternalIndexState(t, store, key, 2, active)
	query.Options = &resourcepb.ListOptions{Key: &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource}}
	query.Query, query.Fields = "Shared", []string{"title", "rv"}
	read := func(replica *routedSearchBackend, wantRV int64) {
		t.Helper()
		selected, err := replica.RemoteBackendForSearch(ctx, store, key, query)
		require.NoError(t, err)
		idx := selected.GetIndex(key)
		require.NotNil(t, idx, "a replica must open the published generation without a build")
		rv, err := idx.UpdateIndex(ctx)
		require.NoError(t, err)
		require.Equal(t, wantRV, rv)
		_, err = selected.BuildIndex(ctx, key, 0, "test", nil, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
		require.ErrorIs(t, err, errReadOnlyExternalIndex)
		require.ErrorIs(t, idx.BulkIndex(&resource.BulkIndexRequest{}), errReadOnlyExternalIndex)
		resp, err := idx.Search(ctx, verbAccessClient{}, query, nil, nil)
		require.NoError(t, err)
		require.Equal(t, wantRV, resp.ResourceVersion)
		require.Len(t, resp.Rows, 1)
		require.Equal(t, docKey.Name, resp.Rows[0].Key.Name)
	}
	read(first, 30)
	read(newReplica(), 30)

	// Starting a replacement carries the previous active generation forward.
	saveExternalIndexState(t, store, key, 3, active)
	read(first, 30)

	// The same replica reads the new generation on its next search.
	replacement := proto.CloneOf(scope)
	replacement.Indexes[0].Generation = "replacement"
	replacement.Indexes[0].SchemaRevision = revision
	engine.mu.Lock()
	engine.scope = replacement
	engine.mu.Unlock()
	saveExternalIndexState(t, store, key, 4, &publishedExternalIndex{
		Generation:           "replacement",
		SchemaRevision:       revision,
		BuildResourceVersion: 45,
	})
	read(first, 45)

	engine.mu.Lock()
	writes := len(engine.batchSizes)
	engine.mu.Unlock()
	require.Zero(t, writes)
}

func TestExternalIndexWriterHandoff(t *testing.T) {
	for name, newKV := range map[string]func(*testing.T) kv.KV{"Badger": newTestBadgerKV, "SQLite": newExternalIndexSQLiteKV} {
		t.Run(name, func(t *testing.T) {
			ctx, runner, _, query := newMemoryPostRankSearch(t)
			key := runner.key
			store := &externalIndexTestClock{KV: newKV(t)}
			store.now.Store(1_000)
			engine := &externalIndexTestEngine{}
			first := newExternalIndexTestReplica(t, engine)
			second := newExternalIndexTestReplica(t, engine)
			query.Options = &resourcepb.ListOptions{Key: &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource}}
			query.Query, query.Fields = "Shared", []string{"title", "rv"}

			writer, err := first.acquireExternalIndexWriter(ctx, store, key)
			require.NoError(t, err)
			require.ErrorContains(t, writer.publish(ctx), "has not finished building")
			buildExternalIndexTestGeneration(t, ctx, writer, 30)
			require.NoError(t, writer.publish(ctx))

			store.now.Add(externalIndexWriterTTL.Milliseconds() - 1)
			require.NoError(t, writer.renew(ctx))
			store.now.Add(1)
			_, err = second.acquireExternalIndexWriter(ctx, store, key)
			require.ErrorIs(t, err, errExternalIndexWriterHeld, "renewal keeps the writer past the original expiry")

			store.now.Add(externalIndexWriterTTL.Milliseconds() - 1)
			require.ErrorIs(t, writer.renew(ctx), errExternalIndexWriterLost)
			require.ErrorIs(t, writer.publish(ctx), errExternalIndexWriterLost)
			replacement, err := second.acquireExternalIndexWriter(ctx, store, key)
			require.NoError(t, err)
			oldRef, newRef := writer.backend.index.scope.Indexes[0], replacement.backend.index.scope.Indexes[0]
			require.NotEqual(t, oldRef.Generation, newRef.Generation)
			searchBoth := func(wantRV int64) {
				t.Helper()
				for _, replica := range []*routedSearchBackend{first, second} {
					selected, err := replica.RemoteBackendForSearch(ctx, store, key, query)
					require.NoError(t, err)
					require.NotNil(t, selected)
					index := selected.GetIndex(key)
					require.NotNil(t, index)
					resp, err := index.Search(ctx, verbAccessClient{}, query, nil, nil)
					require.NoError(t, err)
					require.Equal(t, wantRV, resp.ResourceVersion)
					require.Len(t, resp.Rows, 1)
					require.Equal(t, fmt.Sprintf("dashboard-%d", wantRV), resp.Rows[0].Key.Name)
				}
			}
			searchBoth(30)
			buildExternalIndexTestGeneration(t, ctx, replacement, 45)
			searchBoth(30)
			require.NoError(t, replacement.publish(ctx))
			searchBoth(45)
			require.ErrorIs(t, writer.publish(ctx), errExternalIndexWriterLost)
		})
	}
}

func TestExternalIndexWriterDelayedTransition(t *testing.T) {
	for _, tc := range []struct {
		name          string
		publish       bool
		takeoverFirst bool
	}{
		{name: "renew-before-takeover"},
		{name: "publish-before-takeover", publish: true},
		{name: "renew-after-takeover", takeoverFirst: true},
		{name: "publish-after-takeover", publish: true, takeoverFirst: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			key := resource.NamespacedResource{Namespace: "stacks-123", Group: dashboardGroup, Resource: dashboardResource}
			store := &externalIndexTestClock{KV: newTestBadgerKV(t)}
			store.now.Store(1_000)
			engine := &externalIndexTestEngine{}
			first := newExternalIndexTestReplica(t, engine)
			second := newExternalIndexTestReplica(t, engine)
			writer, err := first.acquireExternalIndexWriter(ctx, store, key)
			require.NoError(t, err)
			buildExternalIndexTestGeneration(t, ctx, writer, 30)

			blocked := &externalIndexDelayedBatch{KV: store, started: make(chan struct{}), resume: make(chan struct{})}
			writer.store = blocked
			advance := writer.renew
			if tc.publish {
				advance = writer.publish
			}
			store.now.Add(externalIndexWriterTTL.Milliseconds() / 2)
			result := make(chan error, 1)
			go func() { result <- advance(ctx) }()
			select {
			case <-blocked.started:
			case err := <-result:
				t.Fatalf("transition did not reach Batch: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}

			// The first writer checked its lease before expiry, but its Batch runs after it.
			store.now.Add(externalIndexWriterTTL.Milliseconds()/2 + 1)
			wantWriter, wantActiveRV := writer, int64(30)
			if tc.takeoverFirst {
				wantWriter, err = second.acquireExternalIndexWriter(ctx, store, key)
				require.NoError(t, err)
				if tc.publish {
					wantActiveRV = 45
					buildExternalIndexTestGeneration(t, ctx, wantWriter, wantActiveRV)
					require.NoError(t, wantWriter.publish(ctx))
				}
			}
			close(blocked.resume)
			if tc.takeoverFirst {
				require.ErrorIs(t, <-result, errExternalIndexWriterLost)
			} else {
				require.NoError(t, <-result, "expiry alone does not reserve the next record")
			}
			state, err := readExternalIndexState(ctx, store, key)
			require.NoError(t, err)
			generation := wantWriter.backend.index.scope.Indexes[0].Generation
			require.Equal(t, generation, state.Writer.Generation)
			if tc.publish {
				require.NotNil(t, state.Active)
				require.Equal(t, generation, state.Active.Generation)
				require.Equal(t, wantActiveRV, state.Active.BuildResourceVersion)
			} else {
				require.Nil(t, state.Active)
				if !tc.takeoverFirst {
					_, err := second.acquireExternalIndexWriter(ctx, store, key)
					require.ErrorIs(t, err, errExternalIndexWriterHeld, "the late renewal extended the lease")
				}
			}
		})
	}
}

func newExternalIndexTestReplica(t *testing.T, engine enginepb.SearchEngineServer) *routedSearchBackend {
	t.Helper()
	return &routedSearchBackend{
		engine:   newQueryTestClient(t, engine),
		registry: resource.NewSearchFieldsRegistry(nil, nil, nil),
		enabled:  func(string) bool { return true },
	}
}

func buildExternalIndexTestGeneration(t *testing.T, ctx context.Context, writer *externalIndexWriter, rv int64) {
	t.Helper()
	backend := writer.backend
	key := backend.index.key
	require.Equal(t, []string{enginepb.FeatureIndexGenerations}, backend.index.scope.RequiredFeatures)
	_, err := backend.BuildIndex(ctx, key, 1, "test", func(index resource.ResourceIndex) (int64, error) {
		doc := &resource.IndexableDocument{
			Key:   &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: fmt.Sprintf("dashboard-%d", rv)},
			Title: "Shared dashboard", Folder: "team", RV: rv - 1,
		}
		return rv, index.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{{Action: resource.ActionIndex, Doc: doc}}})
	}, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)
}

type externalIndexTestEngine struct {
	enginepb.UnimplementedSearchEngineServer
	generations sync.Map // generation → *grpcTestEngine
}

func (e *externalIndexTestEngine) EnsureIndex(ctx context.Context, req *enginepb.EnsureIndexRequest) (*emptypb.Empty, error) {
	scope := req.GetIndexScope()
	if len(scope.GetIndexes()) != 1 || scope.Indexes[0].GetGeneration() == "" {
		return nil, status.Error(codes.InvalidArgument, "expected one generation")
	}
	index, _ := e.generations.LoadOrStore(scope.Indexes[0].Generation, &grpcTestEngine{scope: proto.CloneOf(scope)})
	return index.(*grpcTestEngine).EnsureIndex(ctx, req)
}

func (e *externalIndexTestEngine) index(scope *enginepb.IndexScope) (*grpcTestEngine, error) {
	if len(scope.GetIndexes()) != 1 {
		return nil, status.Error(codes.InvalidArgument, "expected one generation")
	}
	index, ok := e.generations.Load(scope.Indexes[0].GetGeneration())
	if !ok {
		return nil, status.Error(codes.NotFound, "generation not found")
	}
	return index.(*grpcTestEngine), nil
}

func (e *externalIndexTestEngine) WriteDocuments(ctx context.Context, req *enginepb.WriteDocumentsRequest) (*emptypb.Empty, error) {
	index, err := e.index(req.GetIndexScope())
	if err != nil {
		return nil, err
	}
	return index.WriteDocuments(ctx, req)
}

func (e *externalIndexTestEngine) SearchCandidates(ctx context.Context, req *enginepb.SearchCandidatesRequest) (*enginepb.SearchCandidatesResponse, error) {
	index, err := e.index(req.GetIndexScope())
	if err != nil {
		return nil, err
	}
	return index.SearchCandidates(ctx, req)
}

func (e *externalIndexTestEngine) ReadDocuments(ctx context.Context, req *enginepb.ReadDocumentsRequest) (*enginepb.ReadDocumentsResponse, error) {
	index, err := e.index(req.GetIndexScope())
	if err != nil {
		return nil, err
	}
	return index.ReadDocuments(ctx, req)
}

func newExternalIndexSQLiteKV(t *testing.T) kv.KV {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	_, err = db.ExecContext(t.Context(), `CREATE TABLE search_snapshot_manifest (key_path TEXT PRIMARY KEY, value BLOB NOT NULL)`)
	require.NoError(t, err)
	store, err := kv.NewSQLKV(db, "sqlite3")
	require.NoError(t, err)
	return store
}

type externalIndexTestClock struct {
	kv.KV
	now atomic.Int64
}

func (s *externalIndexTestClock) UnixTimestamp(ctx context.Context) (int64, error) {
	return s.now.Load(), ctx.Err()
}

type externalIndexDelayedBatch struct {
	kv.KV
	started chan struct{}
	resume  chan struct{}
}

func (s *externalIndexDelayedBatch) Batch(ctx context.Context, section string, ops []kv.BatchOp) error {
	close(s.started)
	select {
	case <-s.resume:
		return s.KV.Batch(ctx, section, ops)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func saveExternalIndexState(t *testing.T, store kv.KV, key resource.NamespacedResource, slot int, active *publishedExternalIndex) {
	t.Helper()
	value, err := json.Marshal(externalIndexState{Active: active})
	require.NoError(t, err)
	require.NoError(t, store.Batch(t.Context(), kv.ExternalSearchIndexSection, []kv.BatchOp{{
		Mode: kv.BatchOpCreate, Key: fmt.Sprintf("%s%020d", kvResourcePrefix(key), slot), Value: value,
	}}))
}
