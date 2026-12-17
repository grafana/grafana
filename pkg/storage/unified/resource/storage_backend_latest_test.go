package resource

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/grafana/grafana/pkg/apimachinery/utils"

	"github.com/grafana/grafana/pkg/storage/unified/resource/kv"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationDataStore_LatestKeys(t *testing.T) {
	runDataStoreTestWith(t, "badger", setupTestDataStore, testDataStoreLatestKeys)
	runDataStoreTestWith(t, "sqlkv", setupTestDataStoreSqlKv, testDataStoreLatestKeys)
}

func testDataStoreLatestKeys(t *testing.T, ctx context.Context, ds *dataStore) {
	testutil.SkipIntegrationTestInShortMode(t)
	revision := func(name string, rv int64, action DataAction) DataKey {
		return DataKey{Group: "latest.grafana.app", Resource: "items", Namespace: "default", Name: name, ResourceVersion: rv, Action: action, Folder: "f"}
	}
	latestOf := func(t *testing.T, name string) latestRecord {
		t.Helper()
		state, err := ds.getLatest(ctx, getRequestKey(revision(name, 1, DataActionCreated)))
		require.NoError(t, err)
		return state.record
	}
	historyExists := func(t *testing.T, key DataKey) bool {
		t.Helper()
		_, err := ds.Get(ctx, key)
		if err == nil {
			return true
		}
		require.ErrorIs(t, err, ErrNotFound)
		return false
	}

	t.Run("save moves the latest key only forward", func(t *testing.T) {
		require.NoError(t, ds.Save(ctx, revision("save", 20, DataActionCreated), strings.NewReader("v20")))
		require.NoError(t, ds.Save(ctx, revision("save", 10, DataActionCreated), strings.NewReader("v10")))
		require.Equal(t, newLatestRecord(revision("save", 20, DataActionCreated)), latestOf(t, "save"))

		require.NoError(t, ds.Save(ctx, revision("save", 30, DataActionDeleted), strings.NewReader("v30")))
		require.Equal(t, newLatestRecord(revision("save", 30, DataActionDeleted)), latestOf(t, "save"))

		_, err := ds.GetLatestResourceKey(ctx, getRequestKey(revision("save", 1, DataActionCreated)))
		require.ErrorIs(t, err, ErrNotFound, "a tombstone hides the object")
		key, err := ds.GetResourceKeyAtRevision(ctx, getRequestKey(revision("save", 1, DataActionCreated)), 0, true)
		require.NoError(t, err)
		require.Equal(t, revision("save", 30, DataActionDeleted), key)
	})

	t.Run("write fences writers based on the same state", func(t *testing.T) {
		first := revision("fenced", 10, DataActionCreated)
		require.NoError(t, ds.write(ctx, first, []byte("v10"), nil))

		// A second create of the object loses, and stores nothing.
		duplicate := revision("fenced", 11, DataActionCreated)
		require.ErrorIs(t, ds.write(ctx, duplicate, []byte("v11"), nil), errLatestChanged)
		require.False(t, historyExists(t, duplicate))

		state, err := ds.getLatest(ctx, getRequestKey(first))
		require.NoError(t, err)
		winner, loser := revision("fenced", 20, DataActionUpdated), revision("fenced", 21, DataActionUpdated)
		require.NoError(t, ds.write(ctx, winner, []byte("v20"), &state))
		require.ErrorIs(t, ds.write(ctx, loser, []byte("v21"), &state), errLatestChanged)
		require.False(t, historyExists(t, loser))
		require.Equal(t, newLatestRecord(winner), latestOf(t, "fenced"))
	})

	t.Run("concurrent writes based on the same state admit one", func(t *testing.T) {
		base := revision("concurrent", 10, DataActionCreated)
		require.NoError(t, ds.write(ctx, base, []byte("v10"), nil))
		state, err := ds.getLatest(ctx, getRequestKey(base))
		require.NoError(t, err)

		const writers = 4
		errs := make([]error, writers)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range writers {
			wg.Go(func() {
				<-start
				errs[i] = ds.write(ctx, revision("concurrent", int64(20+i), DataActionUpdated), []byte("v"), &state)
			})
		}
		close(start)
		wg.Wait()

		winners := 0
		for i, err := range errs {
			if err == nil {
				winners++
				require.Equal(t, newLatestRecord(revision("concurrent", int64(20+i), DataActionUpdated)), latestOf(t, "concurrent"))
				continue
			}
			require.ErrorIs(t, err, errLatestChanged)
			require.False(t, historyExists(t, revision("concurrent", int64(20+i), DataActionUpdated)))
		}
		require.Equal(t, 1, winners)
	})

	t.Run("latest keys stay out of history scans", func(t *testing.T) {
		require.NoError(t, ds.Save(ctx, revision("hidden", 10, DataActionCreated), strings.NewReader("v")))

		groups, err := newDataStore(ds.kv).getGroupResources(ctx)
		require.NoError(t, err)
		require.Contains(t, groups, GroupResource{Group: "latest.grafana.app", Resource: "items"})

		_, err = ParseKey(latestKey(getRequestKey(revision("hidden", 10, DataActionCreated))))
		require.Error(t, err)
	})

	t.Run("deleteLatestIf leaves records it does not match", func(t *testing.T) {
		key := getRequestKey(revision("conditional", 1, DataActionCreated))
		require.NoError(t, ds.Save(ctx, revision("conditional", 10, DataActionDeleted), strings.NewReader("v")))

		require.NoError(t, ds.deleteLatestIf(ctx, key, func(latest latestRecord) bool { return latest.ResourceVersion == 9 }))
		require.Equal(t, int64(10), latestOf(t, "conditional").ResourceVersion)

		require.NoError(t, ds.deleteLatestIf(ctx, key, func(latest latestRecord) bool { return latest.ResourceVersion == 10 }))
		_, err := ds.getLatest(ctx, key)
		require.ErrorIs(t, err, ErrNotFound)
		require.NoError(t, ds.deleteLatestIf(ctx, key, func(latestRecord) bool { return true }), "a missing key is not an error")
	})

	t.Run("deleteLatestKeys removes one collection", func(t *testing.T) {
		other := revision("kept", 10, DataActionCreated)
		other.Namespace = "org-2"
		require.NoError(t, ds.Save(ctx, other, strings.NewReader("v")))
		require.NoError(t, ds.Save(ctx, revision("removed", 10, DataActionCreated), strings.NewReader("v")))

		collection := ListRequestKey{Group: "latest.grafana.app", Resource: "items", Namespace: "default"}
		count, err := ds.deleteLatestKeys(ctx, collection, true)
		require.NoError(t, err)
		require.Positive(t, count)
		require.Equal(t, int64(10), latestOf(t, "removed").ResourceVersion, "a dry run deletes nothing")

		deleted, err := ds.deleteLatestKeys(ctx, collection, false)
		require.NoError(t, err)
		require.Equal(t, count, deleted)
		_, err = ds.getLatest(ctx, getRequestKey(revision("removed", 1, DataActionCreated)))
		require.ErrorIs(t, err, ErrNotFound)
		_, err = ds.getLatest(ctx, getRequestKey(other))
		require.NoError(t, err)
	})
}

// interleavingKV runs before once, ahead of the first data section batch, to
// slip a competing write in after a writer read the object's latest key.
type interleavingKV struct {
	KV
	once   sync.Once
	before func()
}

func (k *interleavingKV) Batch(ctx context.Context, section string, ops []BatchOp) error {
	if section == kv.DataSection && k.before != nil {
		k.once.Do(k.before)
	}
	return k.KV.Batch(ctx, section, ops)
}

// A writer whose lease expired, for example because it stalled past the TTL,
// must not overwrite the revision another writer stored in the meantime.
func TestKvStorageBackend_WriteEvent_FencesConcurrentWriter(t *testing.T) {
	ctx := t.Context()
	store := &interleavingKV{}
	backend := setupTestStorageBackend(t, func(opts *KVBackendOptions) {
		store.KV = opts.KvStore
		opts.KvStore = store
	})
	obj, rv := createAndWriteTestObject(t, backend)

	// The competitor writes through the store directly, as its own lease would
	// let it, and takes the place of the update below.
	direct := newDataStore(store.KV)
	objectKey := GetRequestKey{Group: "apps", Resource: "resources", Namespace: "default", Name: "test-resource"}
	var competitor DataKey
	store.before = func() {
		state, err := direct.getLatest(ctx, objectKey)
		require.NoError(t, err)
		generated, err := backend.generateResourceVersion(state.record.ResourceVersion)
		require.NoError(t, err)
		competitor = state.dataKey(objectKey)
		competitor.ResourceVersion = generated.rv
		competitor.Action = DataActionUpdated
		require.NoError(t, direct.write(ctx, competitor, []byte(`{"competitor":true}`), &state))
	}

	_, err := writeObject(t, backend, obj, resourcepb.WatchEvent_MODIFIED, rv)
	require.Error(t, err)
	require.True(t, apierrors.IsConflict(err), "got %v", err)

	latest, err := backend.dataStore.GetLatestResourceKey(ctx, objectKey)
	require.NoError(t, err)
	require.Equal(t, competitor, latest)
	var revisions int
	for _, err := range backend.dataStore.Keys(ctx, ListRequestKey(objectKey), SortOrderAsc) {
		require.NoError(t, err)
		revisions++
	}
	require.Equal(t, 2, revisions, "the fenced writer must not store its revision")
}

func TestKvStorageBackend_GarbageCollectionDeletesLatestTombstones(t *testing.T) {
	ctx := t.Context()
	backend := setupTestStorageBackend(t, func(opts *KVBackendOptions) {
		opts.GarbageCollection = GarbageCollectionConfig{BatchSize: 100, BatchWait: time.Millisecond}
	})
	write := func(name string, action resourcepb.WatchEvent_Type, previousRV int64) int64 {
		rv, err := writeEvent(t, ctx, backend, name, action, func(o *writeEventOptions) { o.PreviousRV = previousRV })
		require.NoError(t, err)
		return rv
	}
	purged := GetRequestKey{Group: "group", Resource: "resource", Namespace: "namespace", Name: "purged"}
	recreated := GetRequestKey{Group: "group", Resource: "resource", Namespace: "namespace", Name: "recreated"}

	write("purged", resourcepb.WatchEvent_DELETED, write("purged", resourcepb.WatchEvent_ADDED, 0))
	write("recreated", resourcepb.WatchEvent_DELETED, write("recreated", resourcepb.WatchEvent_ADDED, 0))
	recreatedRV := write("recreated", resourcepb.WatchEvent_ADDED, 0)

	cutoff := backend.garbageCollectionCutoffTimestamp("group", "resource", time.Now().Add(time.Hour).UnixMicro())
	// Only revisions older than the recreate are trash.
	cutoff = min(cutoff, recreatedRV)
	_, err := backend.garbageCollectGroupResource(ctx, "group", "resource", cutoff)
	require.NoError(t, err)

	_, err = backend.dataStore.getLatest(ctx, purged)
	require.ErrorIs(t, err, ErrNotFound, "a purged object leaves no latest key")
	latest, err := backend.dataStore.GetLatestResourceKey(ctx, recreated)
	require.NoError(t, err)
	require.Equal(t, recreatedRV, latest.ResourceVersion)
}

func TestRunDeletionPass_DeletesLatestKeys(t *testing.T) {
	td, ds, pds := newTestTenantDeleter(t, false)
	saveTestResource(t, ds, testStacksNS1, "apps", "dashboards", "dash1", 100, nil)
	saveTestResource(t, ds, testStacksNS2, "apps", "dashboards", "dash2", 101, nil)
	require.NoError(t, pds.Upsert(t.Context(), testStacksNS1, PendingDeleteRecord{DeleteAfter: pastTime()}))

	td.runDeletionPass(t.Context())

	_, err := ds.getLatest(t.Context(), GetRequestKey{Group: "apps", Resource: "dashboards", Namespace: testStacksNS1, Name: "dash1"})
	require.ErrorIs(t, err, ErrNotFound)
	_, err = ds.getLatest(t.Context(), GetRequestKey{Group: "apps", Resource: "dashboards", Namespace: testStacksNS2, Name: "dash2"})
	require.NoError(t, err, "other tenants keep their latest keys")
}

func TestIntegrationKVStorageBackendProcessBulkWritesLatestKeys(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	for name, store := range map[string]func(*testing.T) KV{
		"badger": setupBadgerKV,
		"sqlkv":  func(t *testing.T) KV { return setupSqlKV(t) },
	} {
		t.Run(name, func(t *testing.T) {
			backend := setupTestStorageBackend(t, withKV(store(t)))
			const namespace = "stacks-1201"
			collection := BulkSettings{Collection: []*resourcepb.ResourceKey{{
				Namespace: namespace,
				Group:     testBulkImportGroup,
				Resource:  testBulkImportResource,
			}}}
			objectKey := func(name string) GetRequestKey {
				return GetRequestKey{Group: testBulkImportGroup, Resource: testBulkImportResource, Namespace: namespace, Name: name}
			}

			_, err := backend.ProcessBulk(t.Context(), collection, newBatchOnlyBulkIterator([]*resourcepb.BulkRequest{
				newBulkImportRequest(namespace, "stale", resourcepb.BulkRequest_ADDED),
			}))
			require.NoError(t, err)
			_, err = backend.dataStore.GetLatestResourceKey(t.Context(), objectKey("stale"))
			require.NoError(t, err)

			resp, err := backend.ProcessBulk(t.Context(), collection, newBatchOnlyBulkIterator(
				[]*resourcepb.BulkRequest{
					newBulkImportRequest(namespace, "item", resourcepb.BulkRequest_ADDED),
					newBulkImportRequest(namespace, "removed", resourcepb.BulkRequest_ADDED),
				},
				[]*resourcepb.BulkRequest{
					newBulkImportRequest(namespace, "item", resourcepb.BulkRequest_MODIFIED),
					newBulkImportRequest(namespace, "removed", resourcepb.BulkRequest_DELETED),
				},
			))
			require.NoError(t, err)
			require.Empty(t, resp.Rejected)

			_, err = backend.dataStore.getLatest(t.Context(), objectKey("stale"))
			require.ErrorIs(t, err, ErrNotFound, "clearing the collection removes its latest keys")

			// Each object's latest key points at its newest imported revision.
			for _, name := range []string{"item", "removed"} {
				latest, err := backend.dataStore.GetResourceKeyAtRevision(t.Context(), objectKey(name), 0, true)
				require.NoError(t, err)
				var newest DataKey
				for key, err := range backend.dataStore.Keys(t.Context(), ListRequestKey(objectKey(name)), SortOrderAsc) {
					require.NoError(t, err)
					newest = key
				}
				require.Equal(t, newest, latest)
			}
			_, err = backend.dataStore.GetLatestResourceKey(t.Context(), objectKey("removed"))
			require.ErrorIs(t, err, ErrNotFound)

			// The imported objects take writes, which build on their latest keys.
			latest, err := backend.dataStore.GetLatestResourceKey(t.Context(), objectKey("item"))
			require.NoError(t, err)
			obj, err := createTestObjectWithName("item", NamespacedResource{Namespace: namespace, Group: testBulkImportGroup, Resource: testBulkImportResource}, "after import")
			require.NoError(t, err)
			_, err = backend.WriteEvent(t.Context(), writeEventFor(t, obj, objectKey("item"), latest.ResourceVersion))
			require.NoError(t, err)
		})
	}
}

func writeEventFor(t *testing.T, obj *unstructured.Unstructured, key GetRequestKey, previousRV int64) WriteEvent {
	t.Helper()
	meta, err := utils.MetaAccessor(obj)
	require.NoError(t, err)
	return WriteEvent{
		Type:       resourcepb.WatchEvent_MODIFIED,
		Key:        &resourcepb.ResourceKey{Group: key.Group, Resource: key.Resource, Namespace: key.Namespace, Name: key.Name},
		Value:      objectToJSONBytes(t, obj),
		Object:     meta,
		ObjectOld:  meta,
		PreviousRV: previousRV,
	}
}
