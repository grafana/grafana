package resource

import (
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/snowflake"
	"github.com/prometheus/client_golang/prometheus"
	promtest "github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

func TestKvStorageBackend_ResourceVersionForwardJump(t *testing.T) {
	backend := setupTestStorageBackend(t, func(opts *KVBackendOptions) {
		opts.DisableStorageServices = true
		opts.SearchLookback = time.Second
	})
	now := time.Now()
	backend.resourceVersions = newResourceVersionGenerator(42, func() time.Time { return now })
	checkpoint := seedResource(t, backend, t.Context(), "checkpoint", "")
	require.Equal(t, now.UnixMilli(), snowflake.ID(checkpoint).Time())
	now = now.Add(38 * time.Second)
	written := seedResource(t, backend, t.Context(), "after-jump", "")
	require.Equal(t, now.UnixMilli(), snowflake.ID(written).Time())

	latest, modified := backend.ListModifiedSince(t.Context(), appsNamespace, checkpoint, nil)
	require.Equal(t, written, latest)
	found := false
	for item, err := range modified {
		require.NoError(t, err)
		if item.Key.Name == "after-jump" {
			found = true
			require.Equal(t, written, item.ResourceVersion)
		}
	}
	require.True(t, found, "the write after the clock jump must be visible with the one-second lookback")
}

func TestKvStorageBackend_ResourceVersionFailureDoesNotPersist(t *testing.T) {
	backend := setupTestStorageBackend(t, func(opts *KVBackendOptions) {
		opts.DisableStorageServices = true
	})
	now := time.UnixMilli(snowflake.Epoch - 1)
	backend.resourceVersions = newResourceVersionGenerator(42, func() time.Time { return now })
	obj, err := createTestObjectWithName("rejected", appsNamespace, "data")
	require.NoError(t, err)
	meta, err := utils.MetaAccessor(obj)
	require.NoError(t, err)
	rv, err := backend.WriteEvent(t.Context(), WriteEvent{
		Type:   resourcepb.WatchEvent_ADDED,
		Key:    appsKey("rejected"),
		Value:  objectToJSONBytes(t, obj),
		Object: meta,
	})
	require.Zero(t, rv)
	require.True(t, apierrors.IsServiceUnavailable(err), "error: %v", err)
	failures := promtest.ToFloat64(backend.metrics.ResourceVersionGenerationFailures.WithLabelValues(resourceVersionTimestampOutOfRange))
	require.Equal(t, float64(1), failures)
	_, err = backend.eventStore.LastEventKey(t.Context())
	require.ErrorIs(t, err, ErrNotFound)
	for _, err := range backend.dataStore.Keys(t.Context(), ListRequestKey{
		Group: appsNamespace.Group, Resource: appsNamespace.Resource, Namespace: appsNamespace.Namespace,
	}, SortOrderAsc) {
		require.NoError(t, err)
		t.Fatal("generation failure persisted data")
	}
}

// A pod whose clock is behind the one that wrote an object's latest revision
// raises its version past it instead of failing or waiting.
func TestKvStorageBackend_ResourceVersionOrderingAcrossPods(t *testing.T) {
	for _, eventType := range []resourcepb.WatchEvent_Type{resourcepb.WatchEvent_MODIFIED, resourcepb.WatchEvent_DELETED} {
		t.Run(eventType.String(), func(t *testing.T) {
			for _, tc := range []struct {
				name       string
				offset     time.Duration
				node       int64
				wantBumped bool
			}{
				{name: "clock behind", offset: -5 * time.Second, node: 43, wantBumped: true},
				{name: "same millisecond lower node", node: 41, wantBumped: true},
				{name: "equal RV", node: 42, wantBumped: true},
				{name: "same millisecond higher node", node: 43},
				{name: "clock ahead", offset: time.Second, node: 41},
			} {
				t.Run(tc.name, func(t *testing.T) {
					ctx := t.Context()
					podA := setupTestStorageBackend(t, func(opts *KVBackendOptions) {
						opts.DisableStorageServices = true
						opts.Holder = "pod-a"
					})
					podB := setupTestStorageBackend(t, withKV(podA.KV()), func(opts *KVBackendOptions) {
						opts.DisableStorageServices = true
						opts.Holder = "pod-b"
					})
					start := time.Now()
					podA.resourceVersions = newResourceVersionGenerator(42, func() time.Time { return start })
					previousRV := seedResource(t, podA, ctx, "resource", "")
					now := start.Add(tc.offset)
					podB.resourceVersions = newResourceVersionGenerator(tc.node, func() time.Time { return now })

					obj, err := createTestObjectWithName("resource", appsNamespace, "updated")
					require.NoError(t, err)
					meta, err := utils.MetaAccessor(obj)
					require.NoError(t, err)
					event := WriteEvent{
						Type:       eventType,
						Key:        appsKey("resource"),
						Value:      objectToJSONBytes(t, obj),
						Object:     meta,
						ObjectOld:  meta,
						PreviousRV: previousRV,
					}
					operation := "update"
					if eventType == resourcepb.WatchEvent_DELETED {
						operation = "delete"
					}

					rv, err := podB.WriteEvent(ctx, event)
					require.NoError(t, err)
					require.Greater(t, rv, previousRV)
					require.EqualValues(t, tc.node, snowflake.ID(rv).Node(), "a raised version keeps the writer's node bits")
					var wantBumps float64
					if tc.wantBumped {
						wantBumps = 1
					}
					require.Equal(t, wantBumps, promtest.ToFloat64(podB.metrics.ResourceVersionBumps.WithLabelValues(operation)))

					head, err := podA.eventStore.LastEventKey(ctx)
					require.NoError(t, err)
					require.Equal(t, rv, head.ResourceVersion)
					response := podA.ReadResource(ctx, &resourcepb.ReadRequest{Key: event.Key})
					if eventType == resourcepb.WatchEvent_DELETED {
						require.NotNil(t, response.Error)
						require.EqualValues(t, 404, response.Error.Code)
					} else {
						require.Nil(t, response.Error)
						require.Equal(t, rv, response.ResourceVersion)
						require.Equal(t, event.Value, response.Value)
					}
				})
			}
		})
	}
}

// A resource recreated from a pod whose clock is behind still sorts after its
// tombstone, so the recreated revision is the visible one.
func TestKvStorageBackend_RecreateResourceVersionOrdering(t *testing.T) {
	backend := setupTestStorageBackend(t, func(opts *KVBackendOptions) { opts.DisableStorageServices = true })
	now := time.Now()
	backend.resourceVersions = newResourceVersionGenerator(42, func() time.Time { return now })
	created, original := addTestObject(t, backend, t.Context(), appsNamespace, "resource", "original")
	deleted := deleteTestObject(t, backend, t.Context(), original, created, appsNamespace, "resource")
	backend.resourceVersions = newResourceVersionGenerator(41, func() time.Time { return now.Add(-5 * time.Second) })

	obj, err := createTestObjectWithName("resource", appsNamespace, "recreated")
	require.NoError(t, err)
	meta, err := utils.MetaAccessor(obj)
	require.NoError(t, err)
	event := WriteEvent{Type: resourcepb.WatchEvent_ADDED, Key: appsKey("resource"), Value: objectToJSONBytes(t, obj), Object: meta}
	rv, err := backend.WriteEvent(t.Context(), event)
	require.NoError(t, err)
	require.Greater(t, rv, deleted)
	require.Equal(t, float64(1), promtest.ToFloat64(backend.metrics.ResourceVersionBumps.WithLabelValues("create")))

	response := backend.ReadResource(t.Context(), &resourcepb.ReadRequest{Key: event.Key})
	require.Nil(t, response.Error)
	require.Equal(t, rv, response.ResourceVersion)
	require.Equal(t, event.Value, response.Value)
}

func TestKvStorageBackend_ReadResourceVersionsUseEventHead(t *testing.T) {
	backend := setupTestStorageBackend(t, func(opts *KVBackendOptions) { opts.DisableStorageServices = true })
	head := seedResource(t, backend, t.Context(), "resource", "")
	// A nil generator makes any accidental read-side generation fail the test.
	backend.resourceVersions = nil
	listReq := &resourcepb.ListRequest{Options: &resourcepb.ListOptions{Key: appsKey("resource")}}
	listRV, _, err := backend.listResourceKeys(t.Context(), listReq)
	require.NoError(t, err)
	require.Equal(t, head, listRV)
	historyRV, err := backend.ListHistory(t.Context(), listReq, func(it ListIterator) error {
		for it.Next() {
			require.NoError(t, it.Error())
			require.Equal(t, head, it.ResourceVersion())
		}
		return it.Error()
	})
	require.NoError(t, err)
	require.Equal(t, head, historyRV)

	req := &resourcepb.ReadRequest{Key: appsKey("resource"), ResourceVersion: head + 1}
	response := backend.ReadResource(t.Context(), req)
	require.NotNil(t, response.Error)
	require.EqualValues(t, 400, response.Error.Code)
	responses, err := backend.BatchReadResource(t.Context(), asBatchReads([]*resourcepb.ReadRequest{req}), false)
	require.NoError(t, err)
	for response := range responses {
		require.NotNil(t, response.Error)
		require.EqualValues(t, 400, response.Error.Code)
	}
	req.ResourceVersion = head
	require.Nil(t, backend.ReadResource(t.Context(), req).Error)
	responses, err = backend.BatchReadResource(t.Context(), asBatchReads([]*resourcepb.ReadRequest{req}), false)
	require.NoError(t, err)
	for response := range responses {
		require.Nil(t, response.Error)
		require.Equal(t, head, response.ResourceVersion)
	}
}

func TestKvStorageBackend_EmptyStoreResourceVersion(t *testing.T) {
	backend := setupTestStorageBackend(t, func(opts *KVBackendOptions) { opts.DisableStorageServices = true })
	now := time.Now()
	backend.resourceVersions = newResourceVersionGenerator(42, func() time.Time { return now })
	listReq := &resourcepb.ListRequest{Options: &resourcepb.ListOptions{Key: appsKey("resource")}}
	listRV, _, err := backend.listResourceKeys(t.Context(), listReq)
	require.NoError(t, err)
	require.Positive(t, listRV)
	require.Equal(t, now.UnixMilli(), snowflake.ID(listRV).Time())
	historyRV, err := backend.ListHistory(t.Context(), listReq, func(it ListIterator) error { return nil })
	require.NoError(t, err)
	require.Greater(t, historyRV, listRV)
	require.Equal(t, now.UnixMilli(), snowflake.ID(historyRV).Time())

	// A clock that moves back keeps the versions increasing.
	now = now.Add(-time.Second)
	afterRegression, _, err := backend.listResourceKeys(t.Context(), listReq)
	require.NoError(t, err)
	require.Greater(t, afterRegression, historyRV)
	_, err = backend.eventStore.LastEventKey(t.Context())
	require.ErrorIs(t, err, ErrNotFound)
}

func TestResourceVersionBumpMetricsInitialized(t *testing.T) {
	reg := prometheus.NewRegistry()
	newKVBackendMetrics(reg)
	require.NoError(t, promtest.GatherAndCompare(reg, strings.NewReader(`
# HELP grafana_storage_resource_version_bumps_total Writes whose resource version was raised above the local clock to sort after the object's latest revision, by operation (create, update, delete).
# TYPE grafana_storage_resource_version_bumps_total counter
grafana_storage_resource_version_bumps_total{operation="create"} 0
grafana_storage_resource_version_bumps_total{operation="delete"} 0
grafana_storage_resource_version_bumps_total{operation="update"} 0
`), "grafana_storage_resource_version_bumps_total"))
}

func TestResourceVersionGenerationMetrics(t *testing.T) {
	now := time.Now()
	backend := &kvStorageBackend{
		resourceVersions: newResourceVersionGenerator(1, func() time.Time { return now }),
		metrics:          newKVBackendMetrics(prometheus.NewRegistry()),
		log:              &logging.NoOpLogger{},
	}
	_, err := backend.generateResourceVersion(0)
	require.NoError(t, err)
	now = now.Add(-38 * time.Second)
	_, err = backend.generateResourceVersion(0)
	require.NoError(t, err)
	require.Equal(t, float64(38), promtest.ToFloat64(backend.metrics.ResourceVersionClockRegression))
	now = now.Add(38*time.Second + time.Millisecond)
	_, err = backend.generateResourceVersion(0)
	require.NoError(t, err)
	require.Zero(t, promtest.ToFloat64(backend.metrics.ResourceVersionClockRegression))

	now = time.UnixMilli(snowflake.Epoch - 1)
	_, err = backend.generateResourceVersion(0)
	require.Error(t, err)
	require.Equal(t, float64(1), promtest.ToFloat64(backend.metrics.ResourceVersionGenerationFailures.WithLabelValues(resourceVersionTimestampOutOfRange)))
}
