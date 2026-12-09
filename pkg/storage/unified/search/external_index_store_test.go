package search

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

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

func saveExternalIndexState(t *testing.T, store kv.KV, key resource.NamespacedResource, slot int, active *publishedExternalIndex) {
	t.Helper()
	value, err := json.Marshal(externalIndexState{Active: active})
	require.NoError(t, err)
	require.NoError(t, store.Batch(t.Context(), kv.ExternalSearchIndexSection, []kv.BatchOp{{
		Mode: kv.BatchOpCreate, Key: fmt.Sprintf("%s%020d", kvResourcePrefix(key), slot), Value: value,
	}}))
}
