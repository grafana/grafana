package resource

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"math"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	"github.com/grafana/grafana-app-sdk/logging"
	gocache "github.com/patrickmn/go-cache"
	"github.com/prometheus/client_golang/prometheus"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/util/testutil"
	"github.com/stretchr/testify/require"
)

// partialDeleteKV simulates a partial chunked delete: the first data-section BatchDelete
// deletes only its first key and then returns an error; later calls delegate fully. GC
// deletes oldest-first, so the deletion marker (highest RV) is last and survives the
// partial failure — the next GC pass must re-find it and finish.
type partialDeleteKV struct {
	KV
	failedOnce bool
}

func (p *partialDeleteKV) BatchDelete(ctx context.Context, section string, keys []string) error {
	if !p.failedOnce && section == dataSection && len(keys) > 1 {
		p.failedOnce = true
		if err := p.KV.BatchDelete(ctx, section, keys[:1]); err != nil {
			return err
		}
		return errors.New("simulated partial batch delete failure")
	}
	return p.KV.BatchDelete(ctx, section, keys)
}

// scanFailureKV makes the garbage collection scan of one group fail. getGroupResources
// probes the data section one key at a time, so only larger reads are treated as a scan.
// onScan runs before the failure, which lets a test cancel the context at that point.
type scanFailureKV struct {
	KV
	failPrefix string
	err        error
	onScan     func()
}

func (f *scanFailureKV) Keys(ctx context.Context, section string, opt ListOptions) iter.Seq2[string, error] {
	if section == dataSection && opt.Limit > 1 && strings.HasPrefix(opt.StartKey, f.failPrefix) {
		if f.onScan != nil {
			f.onScan()
		}
		return func(yield func(string, error) bool) {
			yield("", f.err)
		}
	}
	return f.KV.Keys(ctx, section, opt)
}

// writeEventOption is a function that modifies writeEventOptions
type writeEventOption func(*writeEventOptions)

type writeEventOptions struct {
	Namespace  string
	Group      string
	Resource   string
	Folder     string
	Value      []byte
	PreviousRV int64
}

func writeEvent(t *testing.T, ctx context.Context, storageBackend *kvStorageBackend, resourceName string, action resourcepb.WatchEvent_Type, opts ...writeEventOption) (int64, error) {
	// Default options
	options := writeEventOptions{
		Namespace: "namespace",
		Group:     "group",
		Resource:  "resource",
		Folder:    "folderuid",
	}

	// Apply options
	for _, opt := range opts {
		opt(&options)
	}

	u := unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": options.Group + "/v1",
			"kind":       options.Resource,
			"metadata": map[string]any{
				"name":      resourceName,
				"namespace": options.Namespace,
			},
			"spec": map[string]any{
				"value": resourceName + " " + resourcepb.WatchEvent_Type_name[int32(action)],
			},
		},
	}
	value, err := u.MarshalJSON()
	require.NoError(t, err)

	res := &unstructured.Unstructured{
		Object: map[string]any{},
	}
	meta, err := utils.MetaAccessor(res)
	require.NoError(t, err)
	meta.SetFolder(options.Folder)

	event := WriteEvent{
		Type:  action,
		Value: value,
		GUID:  uuid.NewV4().String(),
		Key: &resourcepb.ResourceKey{
			Namespace: options.Namespace,
			Group:     options.Group,
			Resource:  options.Resource,
			Name:      resourceName,
		},
		PreviousRV: options.PreviousRV,
	}

	switch action {
	case resourcepb.WatchEvent_DELETED:
		event.ObjectOld = meta

		obj, err := utils.MetaAccessor(res)
		if err != nil {
			return 0, err
		}
		now := metav1.Now()
		obj.SetDeletionTimestamp(&now)
		obj.SetUpdatedTimestamp(&now.Time)
		obj.SetManagedFields(nil)
		obj.SetFinalizers(nil)
		obj.SetGeneration(utils.DeletedGeneration)
		obj.SetAnnotation(utils.AnnoKeyKubectlLastAppliedConfig, "") // clears it
		event.Object = obj
	case resourcepb.WatchEvent_ADDED:
		event.Object = meta
	case resourcepb.WatchEvent_MODIFIED:
		event.Object = meta //
		event.ObjectOld = meta
	default:
		panic(fmt.Sprintf("invalid action: %s", action))
	}

	return storageBackend.WriteEvent(ctx, event)
}

func TestGarbageCollectionGroupResource(t *testing.T) {
	gcConfig := GarbageCollectionConfig{
		Enabled:          true,
		DryRun:           false,
		Interval:         time.Minute,
		BatchSize:        100,
		DashboardsMaxAge: 24 * time.Hour,
	}

	t.Run("can garbage collect a deleted resource", func(t *testing.T) {
		ctx := testutil.NewTestContext(t, time.Now().Add(30*time.Second))

		storageBackend := setupTestStorageBackend(t, func(opts *KVBackendOptions) {
			opts.GarbageCollection = gcConfig
		})
		b := storageBackend

		server, err := NewResourceServer(ResourceServerOptions{
			Backend: storageBackend,
		})
		require.NoError(t, err)
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 30*time.Second)
			defer cancel()
			_ = server.Stop(ctx)
		})

		rv1, err := writeEvent(t, ctx, storageBackend, "resource1", resourcepb.WatchEvent_ADDED)
		require.NoError(t, err)

		_, err = writeEvent(t, ctx, storageBackend, "resource1", resourcepb.WatchEvent_DELETED,
			func(o *writeEventOptions) {
				o.PreviousRV = rv1
			})
		require.NoError(t, err)

		listResp, err := server.List(ctx, &resourcepb.ListRequest{
			Source: resourcepb.ListRequest_STORE,
			Options: &resourcepb.ListOptions{
				Key: &resourcepb.ResourceKey{
					Namespace: "namespace",
					Group:     "group",
					Resource:  "resource",
				},
			},
		})
		require.NoError(t, err)
		require.Empty(t, listResp.Items)

		cutoffTimestamp := b.garbageCollectionCutoffTimestamp("group", "resource", time.Now().Add(time.Hour).UnixMicro()) // Everything eligible for deletion
		_, err = b.garbageCollectGroupResource(ctx, "group", "resource", cutoffTimestamp)
		require.NoError(t, err)

		// count how many history entries there are after GC runs - should be 0
		historyResp := storageBackend.kv.Keys(ctx, dataSection, ListOptions{
			StartKey: "group/resource/namespace/",
			EndKey:   "group/resource/namespace0",
		})
		count := 0
		historyResp(func(k string, err error) bool {
			require.NoError(t, err)
			count++
			return true
		})
		require.Equal(t, 0, count)
	})

	t.Run("will only garbage collect eligible resources before cutoff", func(t *testing.T) {
		ctx := testutil.NewTestContext(t, time.Now().Add(30*time.Second))

		storageBackend := setupTestStorageBackend(t, func(opts *KVBackendOptions) {
			opts.GarbageCollection = gcConfig
		})
		b := storageBackend

		server, err := NewResourceServer(ResourceServerOptions{
			Backend: storageBackend,
		})
		require.NoError(t, err)
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 30*time.Second)
			defer cancel()
			_ = server.Stop(ctx)
		})

		rv1, err := writeEvent(t, ctx, storageBackend, "resource1", resourcepb.WatchEvent_ADDED)
		require.NoError(t, err)
		rv2, err := writeEvent(t, ctx, storageBackend, "resource1", resourcepb.WatchEvent_DELETED,
			func(o *writeEventOptions) {
				o.PreviousRV = rv1
			})
		require.NoError(t, err)

		rv3, err := writeEvent(t, ctx, storageBackend, "resource2", resourcepb.WatchEvent_ADDED)
		require.NoError(t, err)
		_, err = writeEvent(t, ctx, storageBackend, "resource2", resourcepb.WatchEvent_DELETED,
			func(o *writeEventOptions) {
				o.PreviousRV = rv3
			})
		require.NoError(t, err)

		cutoffTimestamp := b.garbageCollectionCutoffTimestamp("group", "resource", rv2+1)
		_, err = b.garbageCollectGroupResource(ctx, "group", "resource", cutoffTimestamp)
		require.NoError(t, err)

		historyResp, err := server.List(ctx, &resourcepb.ListRequest{
			Source: resourcepb.ListRequest_HISTORY,
			Options: &resourcepb.ListOptions{
				Key: &resourcepb.ResourceKey{
					Namespace: "namespace",
					Group:     "group",
					Resource:  "resource",
					Name:      "resource1",
				},
			},
		})
		require.NoError(t, err)
		require.Len(t, historyResp.Items, 0)

		historyResp, err = server.List(ctx, &resourcepb.ListRequest{
			Source: resourcepb.ListRequest_TRASH,
			Options: &resourcepb.ListOptions{
				Key: &resourcepb.ResourceKey{
					Namespace: "namespace",
					Group:     "group",
					Resource:  "resource",
					Name:      "resource2",
				},
			},
		})
		require.NoError(t, err)
		require.Len(t, historyResp.Items, 1)
	})

	t.Run("will not delete rows for other eligible resources", func(t *testing.T) {
		ctx := testutil.NewTestContext(t, time.Now().Add(30*time.Second))

		storageBackend := setupTestStorageBackend(t, func(opts *KVBackendOptions) {
			opts.GarbageCollection = gcConfig
		})
		b := storageBackend

		server, err := NewResourceServer(ResourceServerOptions{
			Backend: storageBackend,
		})
		require.NoError(t, err)
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 30*time.Second)
			defer cancel()
			_ = server.Stop(ctx)
		})

		rv1, err := writeEvent(t, ctx, storageBackend, "resource1", resourcepb.WatchEvent_ADDED)
		require.NoError(t, err)
		_, err = writeEvent(t, ctx, storageBackend, "resource1", resourcepb.WatchEvent_DELETED,
			func(o *writeEventOptions) {
				o.PreviousRV = rv1
			})
		require.NoError(t, err)

		rv2, err := writeEvent(t, ctx, storageBackend, "resource1", resourcepb.WatchEvent_ADDED,
			func(o *writeEventOptions) {
				o.Resource = "other-resource"
			})
		require.NoError(t, err)
		_, err = writeEvent(t, ctx, storageBackend, "resource1", resourcepb.WatchEvent_DELETED,
			func(o *writeEventOptions) {
				o.PreviousRV = rv2
				o.Resource = "other-resource"
			})
		require.NoError(t, err)

		cutoffTimestamp := b.garbageCollectionCutoffTimestamp("group", "resource", time.Now().Add(time.Hour).UnixMicro()) // everything eligible for deletion
		_, err = b.garbageCollectGroupResource(ctx, "group", "resource", cutoffTimestamp)
		require.NoError(t, err)

		historyResp, err := server.List(ctx, &resourcepb.ListRequest{
			Source: resourcepb.ListRequest_HISTORY,
			Options: &resourcepb.ListOptions{
				Key: &resourcepb.ResourceKey{
					Namespace: "namespace",
					Group:     "group",
					Resource:  "resource",
					Name:      "resource1",
				},
			},
		})
		require.NoError(t, err)
		require.Len(t, historyResp.Items, 0)

		trashResp, err := server.List(ctx, &resourcepb.ListRequest{
			Source: resourcepb.ListRequest_TRASH,
			Options: &resourcepb.ListOptions{
				Key: &resourcepb.ResourceKey{
					Namespace: "namespace",
					Group:     "group",
					Resource:  "other-resource",
					Name:      "resource1",
				},
			},
		})
		require.NoError(t, err)
		require.Len(t, trashResp.Items, 1)
	})

	t.Run("will delete resources in multiple batches", func(t *testing.T) {
		ctx := testutil.NewTestContext(t, time.Now().Add(30*time.Second))

		storageBackend := setupTestStorageBackend(t, func(opts *KVBackendOptions) {
			opts.GarbageCollection = gcConfig
		})
		b := storageBackend

		server, err := NewResourceServer(ResourceServerOptions{
			Backend: storageBackend,
		})
		require.NoError(t, err)
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 30*time.Second)
			defer cancel()
			_ = server.Stop(ctx)
		})

		rv1, err := writeEvent(t, ctx, storageBackend, "resource1", resourcepb.WatchEvent_ADDED)
		require.NoError(t, err)
		_, err = writeEvent(t, ctx, storageBackend, "resource1", resourcepb.WatchEvent_DELETED,
			func(o *writeEventOptions) {
				o.PreviousRV = rv1
			})
		require.NoError(t, err)

		rv2, err := writeEvent(t, ctx, storageBackend, "resource2", resourcepb.WatchEvent_ADDED)
		require.NoError(t, err)
		_, err = writeEvent(t, ctx, storageBackend, "resource2", resourcepb.WatchEvent_DELETED,
			func(o *writeEventOptions) {
				o.PreviousRV = rv2
			})
		require.NoError(t, err)

		trashResp, err := server.List(ctx, &resourcepb.ListRequest{
			Source: resourcepb.ListRequest_TRASH,
			Options: &resourcepb.ListOptions{
				Key: &resourcepb.ResourceKey{
					Namespace: "namespace",
					Group:     "group",
					Resource:  "resource",
				},
			},
		})
		require.NoError(t, err)
		require.Len(t, trashResp.Items, 2)

		cutoffTimestamp := b.garbageCollectionCutoffTimestamp("group", "resource", time.Now().Add(time.Hour).UnixMicro()) // everything eligible for deletion
		b.garbageCollection.BatchSize = 1
		_, err = b.garbageCollectGroupResource(ctx, "group", "resource", cutoffTimestamp)
		require.NoError(t, err)

		trashResp, err = server.List(ctx, &resourcepb.ListRequest{
			Source: resourcepb.ListRequest_TRASH,
			Options: &resourcepb.ListOptions{
				Key: &resourcepb.ResourceKey{
					Namespace: "namespace",
					Group:     "group",
					Resource:  "resource",
				},
			},
		})
		require.NoError(t, err)
		require.Empty(t, trashResp.Items)
	})

	t.Run("will delete rows from before the resource gets deleted, but it will keep rows from after the resource gets recreated with same name", func(t *testing.T) {
		ctx := testutil.NewTestContext(t, time.Now().Add(30*time.Second))

		storageBackend := setupTestStorageBackend(t, func(opts *KVBackendOptions) {
			opts.GarbageCollection = gcConfig
		})
		b := storageBackend

		server, err := NewResourceServer(ResourceServerOptions{
			Backend: storageBackend,
		})
		require.NoError(t, err)
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 30*time.Second)
			defer cancel()
			_ = server.Stop(ctx)
		})

		rv1, err := writeEvent(t, ctx, storageBackend, "resource1", resourcepb.WatchEvent_ADDED)
		require.NoError(t, err)

		_, err = writeEvent(t, ctx, storageBackend, "resource1", resourcepb.WatchEvent_DELETED,
			func(o *writeEventOptions) {
				o.PreviousRV = rv1
			})
		require.NoError(t, err)

		_, err = writeEvent(t, ctx, storageBackend, "resource1", resourcepb.WatchEvent_ADDED)
		require.NoError(t, err)

		cutoffTimestamp := b.garbageCollectionCutoffTimestamp("group", "resource", time.Now().Add(time.Hour).UnixMicro()) // everything eligible for deletion
		_, err = b.garbageCollectGroupResource(ctx, "group", "resource", cutoffTimestamp)
		require.NoError(t, err)

		historyResp, err := server.List(ctx, &resourcepb.ListRequest{
			Source: resourcepb.ListRequest_HISTORY,
			Options: &resourcepb.ListOptions{
				Key: &resourcepb.ResourceKey{
					Namespace: "namespace",
					Group:     "group",
					Resource:  "resource",
					Name:      "resource1",
				},
			},
		})
		require.NoError(t, err)
		require.Len(t, historyResp.Items, 1)
	})

	t.Run("pagination does not delete resources that were recreated", func(t *testing.T) {
		ctx := testutil.NewTestContext(t, time.Now().Add(30*time.Second))

		cfg := gcConfig
		cfg.BatchSize = 3
		storageBackend := setupTestStorageBackend(t, func(opts *KVBackendOptions) {
			opts.GarbageCollection = cfg
		})
		b := storageBackend

		// other-dash: 2 keys (created, deleted)
		rv1, err := writeEvent(t, ctx, storageBackend, "other-dash", resourcepb.WatchEvent_ADDED)
		require.NoError(t, err)
		_, err = writeEvent(t, ctx, storageBackend, "other-dash", resourcepb.WatchEvent_DELETED,
			func(o *writeEventOptions) { o.PreviousRV = rv1 })
		require.NoError(t, err)

		// my-dash: 5 keys (created, updated, deleted, created again and updated again) — first batch ends with a my-dash key
		rv1, err = writeEvent(t, ctx, storageBackend, "my-dash", resourcepb.WatchEvent_ADDED)
		require.NoError(t, err)
		rv2, err := writeEvent(t, ctx, storageBackend, "my-dash", resourcepb.WatchEvent_MODIFIED,
			func(o *writeEventOptions) { o.PreviousRV = rv1 })
		require.NoError(t, err)
		_, err = writeEvent(t, ctx, storageBackend, "my-dash", resourcepb.WatchEvent_DELETED,
			func(o *writeEventOptions) { o.PreviousRV = rv2 })
		require.NoError(t, err)
		rv4, err := writeEvent(t, ctx, storageBackend, "my-dash", resourcepb.WatchEvent_ADDED)
		require.NoError(t, err)
		_, err = writeEvent(t, ctx, storageBackend, "my-dash", resourcepb.WatchEvent_MODIFIED,
			func(o *writeEventOptions) { o.PreviousRV = rv4 })
		require.NoError(t, err)

		cutoffTimestamp := b.garbageCollectionCutoffTimestamp("group", "resource", time.Now().Add(time.Hour).UnixMicro())
		_, err = b.garbageCollectGroupResource(ctx, "group", "resource", cutoffTimestamp)
		require.NoError(t, err)

		// other-dash was deleted and not recreated: all of its history is removed.
		// my-dash was recreated after delete; GC collects its trash (created, updated,
		// deleted) but retains the two revisions from the recreation (created, updated).
		// BatchSize=3 exercises pagination across both resources without dropping the
		// recreated my-dash revisions.
		historyResp := storageBackend.kv.Keys(ctx, dataSection, ListOptions{
			StartKey: "group/resource/namespace/",
			EndKey:   "group/resource/namespace0",
		})
		count := 0
		historyResp(func(k string, err error) bool {
			require.NoError(t, err)
			require.Contains(t, k, "/my-dash/")
			require.NotContains(t, k, "/other-dash/")
			count++
			return true
		})
		require.Equal(t, 2, count)
	})

	t.Run("garbage collects the trash of a resource recreated with the same name", func(t *testing.T) {
		ctx := testutil.NewTestContext(t, time.Now().Add(30*time.Second))

		storageBackend := setupTestStorageBackend(t, func(opts *KVBackendOptions) {
			opts.GarbageCollection = gcConfig
		})
		b := storageBackend

		// replicates an object being deleted then recreated with the same name
		revisions := []DataAction{
			DataActionCreated,
			DataActionUpdated,
			DataActionDeleted,
			DataActionDeleted,
			DataActionDeleted,
			DataActionCreated,
			DataActionUpdated,
		}
		for _, action := range revisions {
			err := storageBackend.dataStore.Save(ctx, DataKey{
				Namespace:       "namespace",
				Group:           "group",
				Resource:        "resource",
				Name:            "resource1",
				Folder:          "folderuid",
				ResourceVersion: requireGeneratedResourceVersion(t, storageBackend.resourceVersions),
				Action:          action,
			}, bytes.NewReader([]byte("{}")))
			require.NoError(t, err)
		}

		countKeys := func() int {
			it := storageBackend.kv.Keys(ctx, dataSection, ListOptions{
				StartKey: "group/resource/namespace/",
				EndKey:   "group/resource/namespace0",
			})
			count := 0
			it(func(_ string, err error) bool {
				require.NoError(t, err)
				count++
				return true
			})
			return count
		}

		require.Equal(t, 7, countKeys(), "expected 7 revisions before GC")

		cutoffTimestamp := b.garbageCollectionCutoffTimestamp("group", "resource", time.Now().Add(time.Hour).UnixMicro()) // everything eligible for deletion
		_, err := b.garbageCollectGroupResource(ctx, "group", "resource", cutoffTimestamp)
		require.NoError(t, err)

		require.Equal(t, 2, countKeys(), "expected only the recreated revisions to remain")
	})
}

func TestGarbageCollectionLoop(t *testing.T) {
	gcConfig := GarbageCollectionConfig{
		Enabled:          true,
		Interval:         time.Minute,
		BatchSize:        100,
		DashboardsMaxAge: 24 * time.Hour,
	}

	t.Run("can delete eligble resources", func(t *testing.T) {
		ctx := testutil.NewTestContext(t, time.Now().Add(2*time.Minute))

		storageBackend := setupTestStorageBackend(t, func(opts *KVBackendOptions) {
			opts.GarbageCollection = gcConfig
		})
		b := storageBackend

		server, err := NewResourceServer(ResourceServerOptions{
			Backend: storageBackend,
		})
		require.NoError(t, err)
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 30*time.Second)
			defer cancel()
			_ = server.Stop(ctx)
		})

		rv1, err := writeEvent(t, ctx, storageBackend, "resource1", resourcepb.WatchEvent_ADDED)
		require.NoError(t, err)
		_, err = writeEvent(t, ctx, storageBackend, "resource1", resourcepb.WatchEvent_DELETED,
			func(o *writeEventOptions) {
				o.PreviousRV = rv1
			})
		require.NoError(t, err)

		// count how many history entries there are before GC runs - should be 2 (created and deleted)
		historyResp := storageBackend.kv.Keys(ctx, dataSection, ListOptions{
			StartKey: "group/resource/namespace/",
			EndKey:   "group/resource/namespace0",
		})
		count := 0
		historyResp(func(k string, err error) bool {
			require.NoError(t, err)
			count++
			return true
		})
		require.Equal(t, 2, count)

		cutoffTimestamp := time.Now().Add(time.Hour).UnixMicro() // everything eligible for deletion
		b.runGarbageCollection(ctx, cutoffTimestamp)

		// count how many history entries there are after GC runs - should be 0
		historyResp = storageBackend.kv.Keys(ctx, dataSection, ListOptions{
			StartKey: "group/resource/namespace/",
			EndKey:   "group/resource/namespace0",
		})
		count = 0
		historyResp(func(k string, err error) bool {
			require.NoError(t, err)
			count++
			return true
		})
		require.Equal(t, 0, count)
	})

	t.Run("nothing is eligible to delete", func(t *testing.T) {
		ctx := testutil.NewTestContext(t, time.Now().Add(2*time.Minute))

		storageBackend := setupTestStorageBackend(t, func(opts *KVBackendOptions) {
			opts.GarbageCollection = gcConfig
		})
		b := storageBackend

		server, err := NewResourceServer(ResourceServerOptions{
			Backend: storageBackend,
		})
		require.NoError(t, err)
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 30*time.Second)
			defer cancel()
			_ = server.Stop(ctx)
		})

		rv1, err := writeEvent(t, ctx, storageBackend, "resource1", resourcepb.WatchEvent_ADDED)
		require.NoError(t, err)
		_, err = writeEvent(t, ctx, storageBackend, "resource1", resourcepb.WatchEvent_DELETED,
			func(o *writeEventOptions) {
				o.PreviousRV = rv1
			})
		require.NoError(t, err)

		// count how many history entries there are before GC runs - should be 2 (created and deleted)
		historyResp := storageBackend.kv.Keys(ctx, dataSection, ListOptions{
			StartKey: "group/resource/namespace/",
			EndKey:   "group/resource/namespace0",
		})
		count := 0
		historyResp(func(k string, err error) bool {
			require.NoError(t, err)
			count++
			return true
		})
		require.Equal(t, 2, count)

		cutoffTimestamp := time.Now().Add(-time.Hour).UnixMicro() // nothing eligible for deletion
		b.runGarbageCollection(ctx, cutoffTimestamp)

		// count how many history entries there are after GC runs - should still be 2
		historyResp = storageBackend.kv.Keys(ctx, dataSection, ListOptions{
			StartKey: "group/resource/namespace/",
			EndKey:   "group/resource/namespace0",
		})
		count = 0
		historyResp(func(k string, err error) bool {
			require.NoError(t, err)
			count++
			return true
		})
		require.Equal(t, 2, count)
	})

	t.Run("will respect dashboard retention settings", func(t *testing.T) {
		ctx := testutil.NewTestContext(t, time.Now().Add(2*time.Minute))

		storageBackend := setupTestStorageBackend(t, func(opts *KVBackendOptions) {
			opts.GarbageCollection = gcConfig
		})
		b := storageBackend

		server, err := NewResourceServer(ResourceServerOptions{
			Backend: storageBackend,
		})
		require.NoError(t, err)
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 30*time.Second)
			defer cancel()
			_ = server.Stop(ctx)
		})

		rv1, err := writeEvent(t, ctx, storageBackend, "dashboard1", resourcepb.WatchEvent_ADDED,
			func(o *writeEventOptions) {
				o.Group = "dashboard.grafana.app"
				o.Resource = "dashboards"
			})
		require.NoError(t, err)
		_, err = writeEvent(t, ctx, storageBackend, "dashboard1", resourcepb.WatchEvent_DELETED,
			func(o *writeEventOptions) {
				o.Namespace = "namespace"
				o.PreviousRV = rv1
				o.Group = "dashboard.grafana.app"
				o.Resource = "dashboards"
			})
		require.NoError(t, err)

		rv2, err := writeEvent(t, ctx, storageBackend, "resource1", resourcepb.WatchEvent_ADDED)
		require.NoError(t, err)
		_, err = writeEvent(t, ctx, storageBackend, "resource1", resourcepb.WatchEvent_DELETED,
			func(o *writeEventOptions) {
				o.PreviousRV = rv2
			})
		require.NoError(t, err)

		cutoffTimestamp := time.Now().Add(1 * time.Hour).UnixMicro() // everything eligible for deletion (except dashboards)
		b.runGarbageCollection(ctx, cutoffTimestamp)

		// count how many history entries there are for group/resource - should be 0 (they were deleted by GC)
		historyResp := storageBackend.kv.Keys(ctx, dataSection, ListOptions{
			StartKey: "group/resource/",
			EndKey:   "group/resource0",
		})
		count := 0
		historyResp(func(k string, err error) bool {
			require.NoError(t, err)
			count++
			return true
		})
		require.Equal(t, 0, count)

		// count how many history entries there are for dashboard.grafana.app/dashboards - should be 2 (created and deleted)
		historyResp = storageBackend.kv.Keys(ctx, dataSection, ListOptions{
			StartKey: "dashboard.grafana.app/dashboards/",
			EndKey:   "dashboard.grafana.app/dashboards0",
		})
		count = 0
		historyResp(func(k string, err error) bool {
			require.NoError(t, err)
			count++
			return true
		})
		require.Equal(t, 2, count)

		trashResp, err := server.List(ctx, &resourcepb.ListRequest{
			Source: resourcepb.ListRequest_TRASH,
			Options: &resourcepb.ListOptions{
				Key: &resourcepb.ResourceKey{
					Namespace: "namespace",
					Group:     "dashboard.grafana.app",
					Resource:  "dashboards",
				},
			},
		})
		require.NoError(t, err)
		require.Len(t, trashResp.Items, 1)
	})
}

func TestGarbageCollectionPartialDeleteConverges(t *testing.T) {
	ctx := testutil.NewTestContext(t, time.Now().Add(30*time.Second))

	wrapped := &partialDeleteKV{KV: setupBadgerKV(t)}
	b := setupTestStorageBackend(t, func(opts *KVBackendOptions) {
		opts.GarbageCollection = GarbageCollectionConfig{
			Enabled: true, DryRun: false, Interval: time.Minute, BatchSize: 100, DashboardsMaxAge: 24 * time.Hour,
		}
		opts.KvStore = wrapped
	})

	// One resource, several revisions ending in a deletion.
	rv1, err := writeEvent(t, ctx, b, "resource1", resourcepb.WatchEvent_ADDED)
	require.NoError(t, err)
	rv2, err := writeEvent(t, ctx, b, "resource1", resourcepb.WatchEvent_MODIFIED,
		func(o *writeEventOptions) { o.PreviousRV = rv1 })
	require.NoError(t, err)
	_, err = writeEvent(t, ctx, b, "resource1", resourcepb.WatchEvent_DELETED,
		func(o *writeEventOptions) { o.PreviousRV = rv2 })
	require.NoError(t, err)

	countHistory := func() int {
		it := b.kv.Keys(ctx, dataSection, ListOptions{
			StartKey: "group/resource/namespace/",
			EndKey:   "group/resource/namespace0",
		})
		count := 0
		it(func(_ string, err error) bool {
			require.NoError(t, err)
			count++
			return true
		})
		return count
	}

	cutoff := b.garbageCollectionCutoffTimestamp("group", "resource", time.Now().Add(time.Hour).UnixMicro())

	initial := countHistory()
	require.Equal(t, 3, initial, "expected 3 history revisions before GC")

	// First pass fails mid-delete. It must delete something (partial progress) yet leave
	// the deletion marker (deleted last) behind.
	_, err = b.garbageCollectGroupResource(ctx, "group", "resource", cutoff)
	require.Error(t, err)
	require.True(t, wrapped.failedOnce, "partial delete was not exercised")
	afterPartial := countHistory()
	require.Less(t, afterPartial, initial, "partial delete should have removed at least one revision")
	require.Greater(t, afterPartial, 0, "partial failure should leave the deletion marker behind")

	// Second pass (no injected failure) re-finds the marker and finishes.
	_, err = b.garbageCollectGroupResource(ctx, "group", "resource", cutoff)
	require.NoError(t, err)
	require.Equal(t, 0, countHistory(), "GC did not converge after a partial delete")
}

func TestGarbageCollectionLoopGroupFailure(t *testing.T) {
	gcConfig := GarbageCollectionConfig{
		Enabled:          true,
		Interval:         time.Minute,
		BatchSize:        100,
		DashboardsMaxAge: 24 * time.Hour,
	}

	// writes a created and a deleted revision, both old enough to be collected
	writeDeletedResource := func(t *testing.T, ctx context.Context, b *kvStorageBackend, group string) {
		t.Helper()
		for _, action := range []DataAction{DataActionCreated, DataActionDeleted} {
			err := b.dataStore.Save(ctx, DataKey{
				Namespace:       "namespace",
				Group:           group,
				Resource:        "resource",
				Name:            "resource1",
				Folder:          "folderuid",
				ResourceVersion: requireGeneratedResourceVersion(t, b.resourceVersions),
				Action:          action,
			}, bytes.NewReader([]byte("{}")))
			require.NoError(t, err)
		}
	}

	countKeys := func(t *testing.T, ctx context.Context, b *kvStorageBackend, group string) int {
		t.Helper()
		it := b.kv.Keys(ctx, dataSection, ListOptions{
			StartKey: group + "/resource/",
			EndKey:   PrefixRangeEnd(group + "/resource/"),
		})
		count := 0
		it(func(_ string, err error) bool {
			require.NoError(t, err)
			count++
			return true
		})
		return count
	}

	t.Run("a failing group does not stop the groups after it", func(t *testing.T) {
		ctx := testutil.NewTestContext(t, time.Now().Add(30*time.Second))

		wrapped := &scanFailureKV{
			KV:         setupBadgerKV(t),
			failPrefix: "agroup/resource/",
			err:        errors.New("simulated scan failure"),
		}
		b := setupTestStorageBackend(t, func(opts *KVBackendOptions) {
			opts.GarbageCollection = gcConfig
			opts.KvStore = wrapped
		})

		writeDeletedResource(t, ctx, b, "agroup")
		writeDeletedResource(t, ctx, b, "bgroup")
		require.Equal(t, 2, countKeys(t, ctx, b, "agroup"))
		require.Equal(t, 2, countKeys(t, ctx, b, "bgroup"))

		b.runGarbageCollection(ctx, time.Now().Add(time.Hour).UnixMicro())

		require.Equal(t, 2, countKeys(t, ctx, b, "agroup"), "the failing group should be left alone")
		require.Equal(t, 0, countKeys(t, ctx, b, "bgroup"), "the later group should still be collected")
	})

	t.Run("a cancelled context stops the cycle", func(t *testing.T) {
		ctx, cancel := context.WithCancel(testutil.NewTestContext(t, time.Now().Add(30*time.Second)))
		defer cancel()

		wrapped := &scanFailureKV{
			KV:         setupBadgerKV(t),
			failPrefix: "agroup/resource/",
			err:        context.Canceled,
			onScan:     func() { cancel() },
		}
		b := setupTestStorageBackend(t, func(opts *KVBackendOptions) {
			opts.GarbageCollection = gcConfig
			opts.KvStore = wrapped
		})

		writeDeletedResource(t, ctx, b, "agroup")
		writeDeletedResource(t, ctx, b, "bgroup")

		b.runGarbageCollection(ctx, time.Now().Add(time.Hour).UnixMicro())

		require.Equal(t, 2, countKeys(t, t.Context(), b, "bgroup"), "shutdown should stop the cycle")
	})
}

// gcCycleKV returns one key per page and can fail at a chosen stage of GC.
type gcCycleKV struct {
	KV
	dataKeys   []string
	failAt     string
	cancelWait context.CancelFunc
}

func (k *gcCycleKV) Keys(_ context.Context, _ string, opts ListOptions) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		// Resource discovery requests one key; GC scans request a full batch.
		listing := opts.Limit == 1
		if (listing && k.failAt == "list") || (!listing && k.failAt == "scan") {
			yield("", errors.New("scan failed"))
			return
		}
		for _, key := range k.dataKeys {
			if key < opts.StartKey || (opts.EndKey != "" && key >= opts.EndKey) {
				continue
			}
			if !yield(key, nil) {
				return
			}
			if !listing && k.failAt == "partial scan" {
				yield("", errors.New("scan failed after one key"))
			}
			if !listing && k.cancelWait != nil {
				// Interrupt the ten-second batch wait after one virtual second.
				go func() {
					<-time.After(time.Second)
					k.cancelWait()
				}()
			}
			return
		}
	}
}

// Get reports no latest key, so collected objects leave none to delete.
func (k *gcCycleKV) Get(_ context.Context, _ string, _ string) (io.ReadCloser, error) {
	return nil, ErrNotFound
}

func (k *gcCycleKV) BatchDelete(_ context.Context, _ string, _ []string) error {
	if k.failAt == "delete" {
		return errors.New("delete failed")
	}
	return nil
}

func TestGarbageCollectionCycleMetrics(t *testing.T) {
	cases := []struct {
		name       string
		failAt     string
		empty      bool
		cancelWait bool
		outcome    string
		batches    float64
		duration   float64
	}{
		{name: "success", outcome: "success", batches: 2, duration: 20},
		{name: "empty", empty: true, outcome: "success"},
		{name: "list error", failAt: "list", outcome: "error"},
		{name: "scan error", failAt: "scan", outcome: "error"},
		{name: "partial scan error", failAt: "partial scan", outcome: "error", batches: 2},
		{name: "delete error", failAt: "delete", outcome: "error", batches: 2},
		{name: "cancelled during wait", cancelWait: true, outcome: "cancelled", batches: 1, duration: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Virtual time makes the batch waits instantaneous and duration assertions exact.
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				store := &gcCycleKV{failAt: tc.failAt}
				if tc.cancelWait {
					store.cancelWait = cancel
				}
				// Two resources produce two nonempty batches; final empty pages do not count.
				if !tc.empty {
					for _, group := range []string{"agroup", "bgroup"} {
						store.dataKeys = append(store.dataKeys, DataKey{Group: group, Resource: "resource", Namespace: "namespace", Name: "name", ResourceVersion: 1, Action: DataActionDeleted}.String())
					}
				}
				reg := prometheus.NewRegistry()
				b := &kvStorageBackend{
					kv:                store,
					dataStore:         &dataStore{kv: store, cache: gocache.New(gocache.NoExpiration, 0)},
					metrics:           newKVBackendMetrics(reg),
					log:               &logging.NoOpLogger{},
					garbageCollection: GarbageCollectionConfig{BatchSize: 100, BatchWait: 10 * time.Second},
				}
				b.runGarbageCollection(ctx, math.MaxInt64)

				// Each histogram records exactly one observation with the cycle's outcome.
				expected := map[string]float64{
					"grafana_storage_server_gc_cycle_duration_seconds": tc.duration,
					"grafana_storage_server_gc_cycle_batches":          tc.batches,
				}
				families, err := reg.Gather()
				require.NoError(t, err)
				for _, family := range families {
					want, ok := expected[family.GetName()]
					if !ok {
						continue
					}
					require.Len(t, family.Metric, 1)
					metric := family.Metric[0]
					require.Len(t, metric.Label, 1)
					require.Equal(t, "outcome", metric.Label[0].GetName())
					require.Equal(t, tc.outcome, metric.Label[0].GetValue())
					require.Equal(t, uint64(1), metric.Histogram.GetSampleCount())
					require.Equal(t, want, metric.Histogram.GetSampleSum(), family.GetName())
					delete(expected, family.GetName())
				}
				require.Empty(t, expected, "both cycle histograms must be present")
			})
		})
	}
}

func TestGarbageCollectionKeepsRecentlyDeletedBulkImports(t *testing.T) {
	ctx := testutil.NewTestContext(t, time.Now().Add(30*time.Second))
	backend := setupTestStorageBackend(t, withKV(setupSqlKV(t)), func(opts *KVBackendOptions) {
		opts.GarbageCollection = GarbageCollectionConfig{Enabled: true, Interval: time.Minute, BatchSize: 100, DashboardsMaxAge: 365 * 24 * time.Hour}
	})
	const namespace = "default"
	now := time.Now()
	lastEdit := now.Add(-2 * 365 * 24 * time.Hour)
	dashboard := func(name string, action resourcepb.BulkRequest_Action, deletedAt time.Time) *resourcepb.BulkRequest {
		deletion := ""
		if !deletedAt.IsZero() {
			deletion = fmt.Sprintf(`,"deletionTimestamp":%q`, deletedAt.UTC().Format(time.RFC3339))
		}
		return &resourcepb.BulkRequest{
			Key:    &resourcepb.ResourceKey{Namespace: namespace, Group: "dashboard.grafana.app", Resource: "dashboards", Name: name},
			Action: action,
			Value: fmt.Appendf(nil, `{"apiVersion":"dashboard.grafana.app/v1","kind":"Dashboard","metadata":{"name":%q,"namespace":%q,"annotations":{%q:%q}%s},"spec":{}}`,
				name, namespace, utils.AnnoKeyUpdatedTimestamp, lastEdit.UTC().Format(time.RFC3339), deletion),
		}
	}

	// Both dashboards were last edited two years ago; one was deleted yesterday, the other 400 days ago
	resp, err := backend.ProcessBulk(ctx, BulkSettings{
		Collection: []*resourcepb.ResourceKey{{Namespace: namespace, Group: "dashboard.grafana.app", Resource: "dashboards"}},
	}, newBatchOnlyBulkIterator([]*resourcepb.BulkRequest{
		dashboard("deleted-yesterday", resourcepb.BulkRequest_ADDED, time.Time{}),
		dashboard("deleted-yesterday", resourcepb.BulkRequest_DELETED, now.Add(-24*time.Hour)),
		dashboard("deleted-long-ago", resourcepb.BulkRequest_ADDED, time.Time{}),
		dashboard("deleted-long-ago", resourcepb.BulkRequest_DELETED, now.Add(-400*24*time.Hour)),
	}))
	require.NoError(t, err)
	require.Empty(t, resp.Rejected)

	cutoff := backend.garbageCollectionCutoffTimestamp("dashboard.grafana.app", "dashboards", now.UnixMicro())
	_, err = backend.garbageCollectGroupResource(ctx, "dashboard.grafana.app", "dashboards", cutoff)
	require.NoError(t, err)

	remaining := map[string]int{}
	for k, err := range backend.kv.Keys(ctx, dataSection, ListOptions{
		StartKey: "dashboard.grafana.app/dashboards/" + namespace + "/",
		EndKey:   "dashboard.grafana.app/dashboards/" + namespace + "0",
	}) {
		require.NoError(t, err)
		remaining[strings.Split(strings.TrimPrefix(k, "dashboard.grafana.app/dashboards/"+namespace+"/"), "/")[0]]++
	}
	require.Equal(t, 2, remaining["deleted-yesterday"], "a dashboard deleted yesterday must stay restorable")
	require.Zero(t, remaining["deleted-long-ago"], "a deletion past retention is collected")
}
