package reconciler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana/apps/provisioning/pkg/controller"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"

	foldermanifest "github.com/grafana/grafana/apps/folder/pkg/apis/manifestdata"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search/embed"
	"github.com/grafana/grafana/pkg/storage/unified/search/embed/dashboard"
	"github.com/grafana/grafana/pkg/storage/unified/search/embed/embedder"
	"github.com/grafana/grafana/pkg/storage/unified/search/embed/enrollment"
	"github.com/grafana/grafana/pkg/storage/unified/search/vector"
	"github.com/grafana/grafana/pkg/storage/unified/sql/rvmanager"
)

const dashGroup = "dashboard.grafana.app"
const dashRes = "dashboards"
const testModel = "test-model"

// testRVBase anchors test RVs to a "now" snowflake RV
var testRVBase = resource.ToSnowflakeRV(time.Now().UnixMicro())

// snowflakeRV returns a snowflake-format RV offset from testRVBase
func snowflakeRV(offset int64) int64 { return testRVBase + offset }

// minimalDashboard returns a single-panel dashboard payload that the
// dashboard extractor will turn into one embed.Item.
func minimalDashboard(uid, title string) []byte {
	body, _ := json.Marshal(map[string]any{
		"uid":   uid,
		"title": title,
		"panels": []any{
			map[string]any{"id": 1, "title": "CPU", "description": "CPU usage"},
		},
	})
	return body
}

// multiPanelDashboard returns a dashboard with N panels — used to verify
// per-dashboard embedding does one EmbedText call regardless of panel count.
func multiPanelDashboard(uid, title string, n int) []byte {
	panels := make([]any, n)
	for i := range n {
		panels[i] = map[string]any{"id": i + 1, "title": uid, "description": "panel"}
	}
	body, _ := json.Marshal(map[string]any{"uid": uid, "title": title, "panels": panels})
	return body
}

// newReconciler builds a Reconciler without running a cycle. Tests that
// want the sweep should set vec.latestRV first (so the sweep doesn't
// short-circuit on RV=0) and call s.sweep(ctx) explicitly.
func newReconciler(t *testing.T, st *fakeStorage, vec *fakeVector) (*Reconciler, *fakeText) {
	t.Helper()
	text := &fakeText{dim: 4}
	s, err := New(Options{
		Storage:       st,
		VectorBackend: vec,
		BatchEmbedder: embedder.NewBatchEmbedder(*newFakeEmbedder(text)),
		Builders:      []embed.Builder{dashboard.New()},
		Interval:      time.Hour,
	})
	require.NoError(t, err)
	return s, text
}

// newReconcilerWithBuilders is newReconciler with an explicit builder set.
func newReconcilerWithBuilders(t *testing.T, st *fakeStorage, vec *fakeVector, builders ...embed.Builder) *Reconciler {
	t.Helper()
	s, err := New(Options{
		Storage:       st,
		VectorBackend: vec,
		BatchEmbedder: embedder.NewBatchEmbedder(*newFakeEmbedder(&fakeText{dim: 4})),
		Builders:      builders,
		Interval:      time.Hour,
	})
	require.NoError(t, err)
	return s
}

type skippingBuilder struct{ embed.Builder }

func (b skippingBuilder) Extract(ctx context.Context, key *resourcepb.ResourceKey, value []byte, folderTitle string) ([]embed.Item, error) {
	if key.Name == "skip" {
		return nil, fmt.Errorf("unsupported stored API version: %w", embed.ErrSkip)
	}
	return b.Builder.Extract(ctx, key, value, folderTitle)
}

// dashEvent builds a reconcileEvent with the dashboard group/resource pre-filled.
func dashEvent(action resourcepb.WatchEvent_Type, ns, name string, rv int64, value []byte) *reconcileEvent {
	if rv > 0 && rv < 10000 {
		rv = snowflakeRV(rv)
	}
	return &reconcileEvent{
		action:    action,
		group:     dashGroup,
		resource:  dashRes,
		namespace: ns,
		name:      name,
		value:     value,
		rv:        rv,
	}
}

// addStoredEvent updates the storage fixture and delivers its bootstrap notification.
func addStoredEvent(t *testing.T, s *Reconciler, ev *reconcileEvent) {
	t.Helper()
	st := s.storage.(*fakeStorage)
	st.mu.Lock()
	stored := &resource.ModifiedResource{
		Key:    resourcepb.ResourceKey{Group: ev.group, Resource: ev.resource, Namespace: ev.namespace, Name: ev.name},
		Action: ev.action, ResourceVersion: ev.rv, Value: ev.value,
	}
	replaced := false
	for i, old := range st.changes {
		if old.Key.Group == ev.group && old.Key.Resource == ev.resource && old.Key.Namespace == ev.namespace && old.Key.Name == ev.name {
			if old.ResourceVersion <= ev.rv {
				st.changes[i] = stored
			}
			replaced = true
			break
		}
	}
	if !replaced {
		st.changes = append(st.changes, stored)
	}
	st.mu.Unlock()
	s.observeWrite(&resource.WrittenEvent{Key: &stored.Key, ResourceVersion: ev.rv, Type: ev.action, Value: ev.value})
}

func retryCount(s *Reconciler) int {
	n := 0
	for _, state := range s.retries {
		if state.attempts < maxEventAttempts {
			n++
		}
	}
	return n
}

func dashChange(action resourcepb.WatchEvent_Type, ns, name string, rv int64, value []byte) *resource.ModifiedResource {
	return &resource.ModifiedResource{
		Action: action,
		Key: resourcepb.ResourceKey{
			Group: dashGroup, Resource: dashRes, Namespace: ns, Name: name,
		},
		ResourceVersion: rv,
		Value:           value,
	}
}

// change builds a ModifiedResource for a group/resource without a
// dedicated helper.
func change(group, res, ns, name string, rv int64, value []byte) *resource.ModifiedResource {
	return &resource.ModifiedResource{
		Action:          resourcepb.WatchEvent_ADDED,
		Key:             resourcepb.ResourceKey{Group: group, Resource: res, Namespace: ns, Name: name},
		ResourceVersion: rv,
		Value:           value,
	}
}

func TestReconciler_NewValidatesInputs(t *testing.T) {
	cases := []struct {
		name string
		mod  func(*Options)
	}{
		{"missing builders", func(o *Options) { o.Builders = nil }},
		{"duplicated builders", func(o *Options) { o.Builders = []embed.Builder{dashboard.New(), dashboard.New()} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := Options{
				Storage:       &fakeStorage{},
				VectorBackend: newFakeVector(),
				Builders:      []embed.Builder{dashboard.New()},
			}
			tc.mod(&opts)
			_, err := New(opts)
			require.Error(t, err)
		})
	}
}

func TestReconciler_UnseededSweep_NoOp(t *testing.T) {
	st := &fakeStorage{}
	vec := newFakeVector()
	s, text := newReconciler(t, st, vec)

	s.sweep(t.Context())

	assert.Empty(t, vec.upserts)
	assert.Empty(t, vec.deletes)
	assert.Equal(t, 0, text.calls)
	assert.Equal(t, int64(0), vec.latestRV)
}

// TestReconciler_ObservesProcessDuration verifies the per-event histogram
// fires when an event is processed. A regression here would mean the wiring
// between processEvent and VectorMetrics is broken.
func TestReconciler_ObservesProcessDuration(t *testing.T) {
	reg := prometheus.NewPedanticRegistry()
	m := resource.ProvideVectorMetrics(reg)

	text := &fakeText{dim: 4}
	s, err := New(Options{
		Storage:       &fakeStorage{},
		VectorBackend: newFakeVector(),
		BatchEmbedder: embedder.NewBatchEmbedder(*newFakeEmbedder(text)),
		Builders:      []embed.Builder{dashboard.New()},
		Interval:      time.Hour,
		Metrics:       m,
	})
	require.NoError(t, err)

	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "dash-1", 100, minimalDashboard("dash-1", "Dash 1")))
	s.sweep(t.Context())

	// One successful observation under the (group, resource, status) labels
	// the production code uses.
	require.Equal(t, 1, testutil.CollectAndCount(m.ReconcilerProcessDuration, "grafana_vector_storage_reconciler_process_duration_seconds"))
}

func TestReconciler_RecordEmbeddingCounts(t *testing.T) {
	reg := prometheus.NewPedanticRegistry()
	m := resource.ProvideVectorMetrics(reg)
	vec := newFakeVector()
	vec.counts = []vector.EmbeddingCount{
		{Resource: "dashboards", Model: testModel, Count: 7, APIGroup: dashGroup, APIResource: dashRes},
		{Resource: "folders", Model: testModel, Count: 3},
		{Resource: "opaque-generated-key", Model: testModel, Count: 3},
	}
	s, err := New(Options{
		Storage:       &fakeStorage{},
		VectorBackend: vec,
		BatchEmbedder: embedder.NewBatchEmbedder(*newFakeEmbedder(&fakeText{dim: 4})),
		Builders:      []embed.Builder{dashboard.New()},
		Interval:      time.Hour,
		Metrics:       m,
	})
	require.NoError(t, err)

	const metricName = "grafana_vector_storage_embeddings_stored"
	const expositionHeader = "# HELP grafana_vector_storage_embeddings_stored Number of stored embedding rows by partition key (resource), model, api_group, and api_resource. The API labels are empty for partitions without a catalog entry. Sampled by the replica holding the reconciler lock.\n# TYPE grafana_vector_storage_embeddings_stored gauge\n"
	expectStored := func(samples string) {
		t.Helper()
		require.NoError(t, testutil.GatherAndCompare(reg, strings.NewReader(expositionHeader+samples), metricName))
	}
	s.recordEmbeddingCounts(t.Context())
	expectStored(`grafana_vector_storage_embeddings_stored{api_group="dashboard.grafana.app",api_resource="dashboards",model="test-model",resource="dashboards"} 7
grafana_vector_storage_embeddings_stored{api_group="",api_resource="",model="test-model",resource="folders"} 3
grafana_vector_storage_embeddings_stored{api_group="",api_resource="",model="test-model",resource="opaque-generated-key"} 3
`)
	vec.counts[2].APIGroup = "widgets.example.com"
	vec.counts[2].APIResource = "widgets"
	s.recordEmbeddingCounts(t.Context())
	expectStored(`grafana_vector_storage_embeddings_stored{api_group="dashboard.grafana.app",api_resource="dashboards",model="test-model",resource="dashboards"} 7
grafana_vector_storage_embeddings_stored{api_group="",api_resource="",model="test-model",resource="folders"} 3
grafana_vector_storage_embeddings_stored{api_group="widgets.example.com",api_resource="widgets",model="test-model",resource="opaque-generated-key"} 3
`)

	// A label pair that disappears must stop being exported, not linger at
	// its last value.
	vec.counts = []vector.EmbeddingCount{{Resource: "dashboards", Model: testModel, Count: 9, APIGroup: dashGroup, APIResource: dashRes}}
	s.recordEmbeddingCounts(t.Context())
	assert.Equal(t, 1, testutil.CollectAndCount(m.EmbeddingsStored, "grafana_vector_storage_embeddings_stored"))
	assert.Equal(t, 9.0, testutil.ToFloat64(m.EmbeddingsStored.WithLabelValues("dashboards", testModel, dashGroup, dashRes)))

	// A backend error leaves the last good sample in place.
	vec.counts, vec.countsErr = nil, errors.New("boom")
	s.recordEmbeddingCounts(t.Context())
	assert.Equal(t, 9.0, testutil.ToFloat64(m.EmbeddingsStored.WithLabelValues("dashboards", testModel, dashGroup, dashRes)))
	vec.countsErr = nil
	vec.counts = nil
	s.recordEmbeddingCounts(t.Context())
	assert.Zero(t, testutil.CollectAndCount(m.EmbeddingsStored, "grafana_vector_storage_embeddings_stored"))
}

func TestReconciler_HappyPath_PerDashboardEmbed(t *testing.T) {
	// Two dashboards from different namespaces should produce two
	// EmbedText calls (one per dashboard) and two Upsert calls.
	vec := newFakeVector()
	s, text := newReconciler(t, &fakeStorage{}, vec)

	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns-a", "dash-1", 100, minimalDashboard("dash-1", "Dash 1")))
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns-b", "dash-2", 200, minimalDashboard("dash-2", "Dash 2")))

	s.sweep(t.Context())

	assert.Equal(t, 2, text.calls, "one EmbedText call per dashboard")
	require.Len(t, vec.upserts, 2, "one Upsert per dashboard")
}

func TestReconciler_HappyPath_StampsBuilderVersion(t *testing.T) {
	// Upserted vectors carry the builder's content-format version, not
	// whatever the RV or an arbitrary literal happens to be.
	vec := newFakeVector()
	s, _ := newReconciler(t, &fakeStorage{}, vec)
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "dash-1", 100, minimalDashboard("dash-1", "Dash 1")))

	s.sweep(t.Context())

	require.Len(t, vec.upserts, 1)
	require.NotEmpty(t, vec.upserts[0])
	for _, v := range vec.upserts[0] {
		assert.Equal(t, dashboard.New().Version(), v.ContentVersion)
	}
}

func TestReconciler_MultiPanelDashboard_SingleEmbedCall(t *testing.T) {
	// All panels of one dashboard go through BatchEmbedder.Embed in
	// a single call (provider-side chunking handles panel count).
	vec := newFakeVector()
	s, text := newReconciler(t, &fakeStorage{}, vec)
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "big", 100, multiPanelDashboard("big", "Big Dash", 12)))

	s.sweep(t.Context())

	assert.Equal(t, 1, text.calls)
	require.Len(t, vec.upserts, 1)
	assert.Len(t, vec.upserts[0], 12, "12 panels = 12 vectors in the upsert")
}

func TestReconciler_DeleteEvent_CallsVectorDelete(t *testing.T) {
	vec := newFakeVector()
	s, text := newReconciler(t, &fakeStorage{}, vec)
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_DELETED, "ns", "dash-x", 50, nil))

	s.sweep(t.Context())

	require.Len(t, vec.deletes, 1)
	assert.Equal(t, deleteCall{Namespace: "ns", Model: testModel, Resource: dashRes, UID: "dash-x"}, vec.deletes[0])
	assert.Equal(t, 0, text.calls, "delete does not call the embedder")
}

func TestReconciler_SkipExtract_PreservesVectorsAndAdvancesCursor(t *testing.T) {
	st := &fakeStorage{changes: []*resource.ModifiedResource{
		dashChange(resourcepb.WatchEvent_MODIFIED, "ns", "skip", snowflakeRV(100), dashboardInFolder("skip", "Skip", "folder-b")),
		dashChange(resourcepb.WatchEvent_ADDED, "ns", "good", snowflakeRV(200), minimalDashboard("good", "Good")),
	}}
	vec := newFakeVector()
	vec.latestRV = snowflakeRV(50)
	vec.storedSubs[subsKey("ns", testModel, dashRes, "skip")] = map[string]string{"panel/1": "existing content"}
	vec.storedFolder[subsKey("ns", testModel, dashRes, "skip")] = "folder-a"
	text := &fakeText{dim: 4}
	s, err := New(Options{
		Storage:       st,
		VectorBackend: vec,
		BatchEmbedder: embedder.NewBatchEmbedder(*newFakeEmbedder(text)),
		Builders:      []embed.Builder{skippingBuilder{dashboard.New()}},
		Interval:      time.Hour,
	})
	require.NoError(t, err)

	s.sweep(t.Context())

	assert.Equal(t, map[string]string{"panel/1": "existing content"}, vec.storedContentFor("ns", dashRes, "skip"))
	assert.Equal(t, "folder-b", vec.storedFolder[subsKey("ns", testModel, dashRes, "skip")])
	assert.Empty(t, vec.deletes)
	assert.Empty(t, vec.delsubs)
	require.Len(t, vec.upserts, 1)
	require.NotEmpty(t, vec.upserts[0])
	assert.Equal(t, "good", vec.upserts[0][0].UID)
	assert.Equal(t, 1, text.calls, "only the supported resource reaches the provider")
	assert.Equal(t, snowflakeRV(200), vec.latestRV)
	assert.Zero(t, retryCount(s), "skipped resources are not retried")
}

func TestReconciler_SkipExtract_FolderUpdateErrorRetries(t *testing.T) {
	st := &fakeStorage{changes: []*resource.ModifiedResource{
		dashChange(resourcepb.WatchEvent_MODIFIED, "ns", "skip", snowflakeRV(100), minimalDashboard("skip", "Skip")),
	}}
	vec := newFakeVector()
	vec.latestRV = snowflakeRV(50)
	key := subsKey("ns", testModel, dashRes, "skip")
	vec.storedSubs[key] = map[string]string{"panel/1": "existing content"}
	vec.storedFolder[key] = "folder-a"
	vec.updateFolderErr = errors.New("folder update failed")
	text := &fakeText{dim: 4}
	s, err := New(Options{
		Storage: st, VectorBackend: vec,
		BatchEmbedder: embedder.NewBatchEmbedder(*newFakeEmbedder(text)),
		Builders:      []embed.Builder{skippingBuilder{dashboard.New()}},
		Interval:      time.Hour,
	})
	require.NoError(t, err)

	s.sweep(t.Context())

	assert.Less(t, vec.latestRV, snowflakeRV(100), "the checkpoint cannot pass the failed folder update")
	assert.Equal(t, "folder-a", vec.storedFolder[key])
	assert.Equal(t, 1, retryCount(s))
	assert.Zero(t, text.calls)

	vec.updateFolderErr = nil
	s.sweep(t.Context())

	assert.Equal(t, snowflakeRV(100), vec.latestRV)
	assert.Empty(t, vec.storedFolder[key], "moving to the root also refreshes authorization")
	assert.Equal(t, map[string]string{"panel/1": "existing content"}, vec.storedContentFor("ns", dashRes, "skip"))
	assert.Zero(t, retryCount(s))
}

func TestReconciler_EmptyExtract_DeletesOldVectors(t *testing.T) {
	vec := newFakeVector()
	vec.storedSubs[subsKey("ns", testModel, dashRes, "empty")] = map[string]string{"panel/1": "existing content"}
	s, text := newReconciler(t, &fakeStorage{}, vec)
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns", "empty", 100, []byte(`{"uid":"empty","title":"No panels"}`)))

	s.sweep(t.Context())

	require.Equal(t, []deleteCall{{Namespace: "ns", Model: testModel, Resource: dashRes, UID: "empty"}}, vec.deletes)
	assert.Empty(t, vec.storedContentFor("ns", dashRes, "empty"))
	assert.Empty(t, vec.upserts)
	assert.Zero(t, text.calls)
}

func TestReconciler_StaleSubresources_AreDeletedBeforeUpsert(t *testing.T) {
	// Pre-seed two stored panels under one dashboard, then drive an
	// update whose extract only contains panel/1.
	vec := newFakeVector()
	k := subsKey("ns", testModel, dashRes, "dash-1")
	vec.storedSubs[k] = map[string]string{
		"panel/1": "old content",
		"panel/2": "stale panel that should be deleted",
	}

	s, _ := newReconciler(t, &fakeStorage{}, vec)
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns", "dash-1", 100, minimalDashboard("dash-1", "Dash 1")))
	s.sweep(t.Context())

	require.Len(t, vec.delsubs, 1)
	assert.ElementsMatch(t, []string{"panel/2"}, vec.delsubs[0].Subresources)
	require.Len(t, vec.upserts, 1)
}

// threePanelDashboard builds a 3-panel dashboard with distinct per-panel content.
func threePanelDashboard(panel2Title string) []byte {
	body, _ := json.Marshal(map[string]any{
		"uid": "dash-1", "title": "Dash",
		"panels": []any{
			map[string]any{"id": 1, "title": "CPU", "description": "cpu"},
			map[string]any{"id": 2, "title": panel2Title, "description": "mem"},
			map[string]any{"id": 3, "title": "Disk", "description": "disk"},
		},
	})
	return body
}

// Re-processing with one panel changed re-embeds only that panel.
func TestReconciler_PartialReembed_OnlyChangedPanel(t *testing.T) {
	vec := newFakeVector()
	s, text := newReconciler(t, &fakeStorage{}, vec)

	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "dash-1", 100, threePanelDashboard("Mem")))
	s.sweep(t.Context())
	require.Len(t, vec.upserts, 1)
	require.Len(t, vec.upserts[0], 3, "first write embeds all three panels")
	require.Equal(t, 1, text.calls)

	// Only panel/2's title changes.
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns", "dash-1", 200, threePanelDashboard("Memory")))
	s.sweep(t.Context())

	require.Len(t, vec.upserts, 2, "second write happened")
	require.Len(t, vec.upserts[1], 1, "only the changed panel is re-embedded")
	assert.Equal(t, "panel/2", vec.upserts[1][0].Subresource)
	assert.Equal(t, 2, text.calls)
	assert.Equal(t, []int{1}, text.textSets[1], "embedder called with exactly one text")
	assert.Empty(t, vec.delsubs, "nothing deleted; every panel is still desired")
}

// Re-processing identical content writes nothing but still advances the checkpoint.
func TestReconciler_PartialReembed_NoChangeSkipsWrite(t *testing.T) {
	vec := newFakeVector()
	s, text := newReconciler(t, &fakeStorage{}, vec)

	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "dash-1", 100, minimalDashboard("dash-1", "Dash 1")))
	s.sweep(t.Context())
	require.Len(t, vec.upserts, 1)
	require.Equal(t, 1, text.calls)

	// Re-process byte-identical content at a higher RV.
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns", "dash-1", 200, minimalDashboard("dash-1", "Dash 1")))
	s.sweep(t.Context())

	require.Len(t, vec.upserts, 1, "no re-embed when content is unchanged")
	assert.Equal(t, 1, text.calls, "embedder not called again")
	assert.Empty(t, vec.delsubs, "nothing deleted")
}

func TestReconciler_RemovesNULFromExtractedContentBeforeEmbedding(t *testing.T) {
	vec := newFakeVector()
	s, provider := newReconciler(t, &fakeStorage{}, vec)
	value := minimalDashboard("dash-1", "Dash 1")
	var dashboard map[string]any
	require.NoError(t, json.Unmarshal(value, &dashboard))
	dashboard["panels"].([]any)[0].(map[string]any)["description"] = "CPU\x00 usage"
	dashboard["panels"].([]any)[0].(map[string]any)["targets"] = []any{map[string]any{"expr": "sum(rate(cpu\x00_total[5m]))"}}
	value, err := json.Marshal(dashboard)
	require.NoError(t, err)
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "dash-1", 100, value))
	s.sweep(t.Context())
	require.Equal(t, 1, provider.calls)
	require.Equal(t, [][]string{{"Dash 1 → CPU → CPU usage\nsum(rate(cpu_total[5m]))"}}, provider.texts)
	require.Len(t, vec.upserts, 1)
	require.NotContains(t, vec.upserts[0][0].Content, "\x00")
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns", "dash-1", 200, value))
	s.sweep(t.Context())
	require.Equal(t, 1, provider.calls)
	require.Len(t, vec.upserts, 1)
}

type invalidLaterBuilder struct {
	embed.Builder
	invalid bool
}

func (b *invalidLaterBuilder) Extract(ctx context.Context, key *resourcepb.ResourceKey, value []byte, folderTitle string) ([]embed.Item, error) {
	items, err := b.Builder.Extract(ctx, key, value, folderTitle)
	if err == nil && b.invalid {
		items = append(items, embed.Item{UID: key.Name, Title: "other", Content: "other", Subresource: "panel/2", Metadata: json.RawMessage(`{"private":"bad\u0000"}`)})
	}
	return items, err
}

func TestReconciler_InvalidLaterItemPreservesRowsAndRetriesCorrectedRevision(t *testing.T) {
	builder := &invalidLaterBuilder{Builder: dashboard.New()}
	vec := newFakeVector()
	s := newReconcilerWithBuilders(t, &fakeStorage{}, vec, builder)
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "dash", 100, minimalDashboard("dash", "Before")))
	s.sweep(t.Context())
	require.Len(t, vec.upserts, 1)
	prior := vec.storedState[subsKey("ns", testModel, dashRes, "dash")]["panel/1"]
	builder.invalid = true
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns", "dash", 200, minimalDashboard("dash", "After")))
	s.sweep(t.Context())
	require.Len(t, vec.upserts, 1)
	require.Empty(t, vec.metaWrites)
	require.Empty(t, vec.delsubs)
	require.Equal(t, prior, vec.storedState[subsKey("ns", testModel, dashRes, "dash")]["panel/1"])
	require.Equal(t, 1, retryCount(s))
	builder.invalid = false
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns", "dash", 300, minimalDashboard("dash", "After")))
	s.sweep(t.Context())
	require.Len(t, vec.upserts, 2)
	require.Zero(t, retryCount(s))
}

type metadataOnlyThenInvalidBuilder struct {
	fakeBuilder
	invalid bool
}

func (b *metadataOnlyThenInvalidBuilder) Extract(_ context.Context, key *resourcepb.ResourceKey, value []byte, _ string) ([]embed.Item, error) {
	title := "Before"
	metadata := json.RawMessage(`{"state":"before"}`)
	if string(value) == "after" {
		title = "After"
		metadata = json.RawMessage(`{"state":"after"}`)
	}
	items := []embed.Item{{UID: key.Name, Title: title, Content: "stable content", Metadata: metadata, Folder: "original-folder"}}
	if b.invalid {
		items = append(items, embed.Item{UID: key.Name, Subresource: "part/2", Title: "bad", Content: "bad", Metadata: json.RawMessage(`{"same":"bad\u0000","same":"ok"}`)})
	}
	return items, nil
}

func TestReconciler_InvalidLaterItemBlocksMetadataOnlyWrite(t *testing.T) {
	builder := &metadataOnlyThenInvalidBuilder{fakeBuilder: fakeBuilder{group: "example.test", resource: "records"}}
	vec := newFakeVector()
	vec.latestRV = snowflakeRV(50)
	provider := &fakeText{dim: 4}
	s, err := New(Options{Storage: &fakeStorage{}, VectorBackend: vec, BatchEmbedder: embedder.NewBatchEmbedder(*newFakeEmbedder(provider)), Builders: []embed.Builder{builder}})
	require.NoError(t, err)
	add := func(rv int64, value string) {
		addStoredEvent(t, s, &reconcileEvent{action: resourcepb.WatchEvent_MODIFIED, group: builder.group, resource: builder.resource, namespace: "ns", name: "record", rv: snowflakeRV(rv), value: []byte(value)})
		s.sweep(t.Context())
	}
	add(100, "before")
	require.Equal(t, 1, provider.calls)
	require.Len(t, vec.upserts, 1)
	key := subsKey("ns", testModel, builder.resource, "record")
	before := vec.storedState[key][""]
	require.Equal(t, "original-folder", vec.storedFolder[key])

	builder.invalid = true
	add(200, "after")
	require.Equal(t, 1, provider.calls)
	require.Len(t, vec.upserts, 1)
	require.Empty(t, vec.metaWrites)
	require.Empty(t, vec.delsubs)
	require.Equal(t, before, vec.storedState[key][""])
	require.Equal(t, "original-folder", vec.storedFolder[key])
	require.Equal(t, 1, retryCount(s))

	builder.invalid = false
	add(300, "after")
	require.Equal(t, 1, provider.calls)
	require.Len(t, vec.upserts, 1)
	require.Len(t, vec.metaWrites, 1)
	require.Equal(t, "After", vec.metaWrites[0][0].Title)
	require.JSONEq(t, `{"state":"after"}`, string(vec.metaWrites[0][0].Metadata))
	require.Zero(t, retryCount(s))
}

func TestReconciler_InvalidFolderAnnotationCannotRefreshSkippedResource(t *testing.T) {
	vec := newFakeVector()
	key := subsKey("ns", testModel, dashRes, "skip")
	vec.storedSubs[key] = map[string]string{"panel/1": "old"}
	vec.storedFolder[key] = "original-folder"
	s := newReconcilerWithBuilders(t, &fakeStorage{}, vec, skippingBuilder{dashboard.New()})
	value, err := json.Marshal(map[string]any{"uid": "skip", "title": "Title", "metadata": map[string]any{"annotations": map[string]any{"grafana.app/folder": "bad\x00folder"}}})
	require.NoError(t, err)
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns", "skip", 100, value))
	s.sweep(t.Context())
	require.Equal(t, "original-folder", vec.storedFolder[key])
	require.Equal(t, 1, retryCount(s))
	require.Empty(t, vec.upserts)
}

func TestReconciler_StructuredTitleFailureExhaustsRetriesAndCorrectedRevisionEmbeds(t *testing.T) {
	vec := newFakeVector()
	s, provider := newReconciler(t, &fakeStorage{}, vec)
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "dash", 100, minimalDashboard("dash", "bad\x00title")))
	for range maxEventAttempts {
		s.sweep(t.Context())
	}
	require.Zero(t, provider.calls)
	require.Empty(t, vec.upserts)
	require.Zero(t, retryCount(s))
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns", "dash", 200, minimalDashboard("dash", "corrected")))
	s.sweep(t.Context())
	require.Equal(t, 1, provider.calls)
	require.Len(t, vec.upserts, 1)
}

func TestReconciler_PublishingDraftRefreshesUnchangedPanelsWithoutEmbedding(t *testing.T) {
	vec := newFakeVector()
	s, provider := newReconciler(t, &fakeStorage{}, vec)
	draft := func() []byte {
		var body map[string]any
		require.NoError(t, json.Unmarshal(threePanelDashboard("Mem"), &body))
		body["metadata"] = map[string]any{"labels": map[string]any{"grafana.app/lifecycle": "draft"}}
		out, err := json.Marshal(body)
		require.NoError(t, err)
		return out
	}
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "dash-1", 100, draft()))
	s.sweep(t.Context())
	require.Len(t, vec.upserts, 1)
	require.Equal(t, 1, provider.calls)

	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns", "dash-1", 200, threePanelDashboard("Mem")))
	s.sweep(t.Context())
	require.Equal(t, 1, provider.calls)
	require.Len(t, vec.metaWrites, 1)
	require.Len(t, vec.metaWrites[0], 3)
	for _, row := range vec.metaWrites[0] {
		require.NotContains(t, string(row.Metadata), "lifecycle")
	}

	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns", "dash-1", 300, threePanelDashboard("Mem")))
	s.sweep(t.Context())
	require.Len(t, vec.metaWrites, 1)
	require.Equal(t, 1, provider.calls)
}

func TestReconciler_EquivalentMetadataAndStoredTitleSkipWrite(t *testing.T) {
	vec := newFakeVector()
	s, provider := newReconciler(t, &fakeStorage{}, vec)
	title := strings.Repeat("x", 1100)
	value := minimalDashboard("dash-1", title)
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "dash-1", 100, value))
	s.sweep(t.Context())
	require.Len(t, vec.upserts, 1)
	key := subsKey("ns", testModel, dashRes, "dash-1")
	state := vec.storedState[key]["panel/1"]
	require.Len(t, []rune(state.Title), 1024)
	state.Metadata = []byte(`{"panelIds":[1],"dashboardTitle":"` + title + `"}`)
	vec.storedState[key]["panel/1"] = state

	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns", "dash-1", 200, value))
	s.sweep(t.Context())
	require.Len(t, vec.upserts, 1)
	require.Empty(t, vec.metaWrites)
	require.Equal(t, 1, provider.calls)
}

type metadataChangingBuilder struct{ fakeBuilder }

func (b metadataChangingBuilder) Extract(_ context.Context, key *resourcepb.ResourceKey, value []byte, _ string) ([]embed.Item, error) {
	return []embed.Item{{UID: key.Name, Title: "Item", Content: "unchanged", Metadata: value}}, nil
}

func TestReconciler_NonDashboardMetadataChangeUsesExistingVector(t *testing.T) {
	builder := metadataChangingBuilder{fakeBuilder{group: "example.test", resource: "records"}}
	vec := newFakeVector()
	vec.latestRV = snowflakeRV(50)
	s := newReconcilerWithBuilders(t, &fakeStorage{}, vec, builder)
	add := func(rv int64, metadata string) {
		addStoredEvent(t, s, &reconcileEvent{action: resourcepb.WatchEvent_MODIFIED, group: builder.group, resource: builder.resource, namespace: "ns", name: "record", rv: rv, value: []byte(metadata)})
		s.sweep(t.Context())
	}
	add(snowflakeRV(100), `{"a":1}`)
	require.Len(t, vec.upserts, 1)
	add(snowflakeRV(200), `{"a":2}`)
	require.Len(t, vec.upserts, 1)
	require.Len(t, vec.metaWrites, 1)
	require.JSONEq(t, `{"a":2}`, string(vec.metaWrites[0][0].Metadata))
}

func TestReconciler_NilMetadataNoOp(t *testing.T) {
	builder := fakeBuilder{group: "example.test", resource: "records"}
	vec := newFakeVector()
	vec.latestRV = snowflakeRV(50)
	s := newReconcilerWithBuilders(t, &fakeStorage{}, vec, builder)
	for _, rv := range []int64{100, 200} {
		addStoredEvent(t, s, &reconcileEvent{action: resourcepb.WatchEvent_MODIFIED, group: builder.group, resource: builder.resource, namespace: "ns", name: "record", rv: snowflakeRV(rv), value: []byte("text")})
		s.sweep(t.Context())
	}
	require.Len(t, vec.upserts, 1)
	require.Empty(t, vec.metaWrites)
}

func TestReconciler_PublishingWithOneEditedPanelReusesOtherVectors(t *testing.T) {
	vec := newFakeVector()
	s, provider := newReconciler(t, &fakeStorage{}, vec)
	var body map[string]any
	require.NoError(t, json.Unmarshal(threePanelDashboard("Mem"), &body))
	body["metadata"] = map[string]any{"labels": map[string]any{"grafana.app/lifecycle": "draft"}}
	draft, err := json.Marshal(body)
	require.NoError(t, err)
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "dash-1", 100, draft))
	s.sweep(t.Context())
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns", "dash-1", 200, threePanelDashboard("Memory")))
	s.sweep(t.Context())
	require.Equal(t, 2, provider.calls)
	require.Equal(t, []int{1}, provider.textSets[1])
	require.Len(t, vec.upserts, 2)
	require.Equal(t, "panel/2", vec.upserts[1][0].Subresource)
	require.Len(t, vec.metaWrites, 1)
	require.Len(t, vec.metaWrites[0], 2)
	for _, row := range vec.metaWrites[0] {
		require.NotContains(t, string(row.Metadata), "lifecycle")
	}
}

// dashboardInFolder sets the folder UID via the grafana.app/folder annotation.
func dashboardInFolder(uid, title, folderUID string) []byte {
	body, _ := json.Marshal(map[string]any{
		"uid": uid, "title": title,
		"metadata": map[string]any{
			"annotations": map[string]any{"grafana.app/folder": folderUID},
		},
		"panels": []any{
			map[string]any{"id": 1, "title": "CPU", "description": "CPU usage"},
		},
	})
	return body
}

// A folder move doesn't change content but must refresh the authz
// folder, so it forces a re-embed.
func TestReconciler_PartialReembed_FolderMoveReembeds(t *testing.T) {
	vec := newFakeVector()
	s, text := newReconciler(t, &fakeStorage{}, vec)

	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "dash-1", 100, dashboardInFolder("dash-1", "Dash", "folder-a")))
	s.sweep(t.Context())
	require.Len(t, vec.upserts, 1)
	require.Equal(t, "folder-a", vec.upserts[0][0].Folder)
	require.Equal(t, 1, text.calls)

	// Move to folder-b; panel content is identical.
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns", "dash-1", 200, dashboardInFolder("dash-1", "Dash", "folder-b")))
	s.sweep(t.Context())

	require.Len(t, vec.upserts, 2, "folder move re-embeds despite unchanged content")
	assert.Equal(t, "folder-b", vec.upserts[1][0].Folder, "stored folder refreshed to the new folder")
	assert.Equal(t, 2, text.calls)
}

// TestReconciler_FolderTitle_PrefixesBreadcrumb covers the wiring: the
// reconciler resolves the folder title via storage and passes it to Extract,
// which prefixes the breadcrumb.
func TestReconciler_FolderTitle_PrefixesBreadcrumb(t *testing.T) {
	vec := newFakeVector()
	storage := &fakeStorage{}
	storage.setFolderTitle("ns", "folder-a", "Production")
	s, _ := newReconciler(t, storage, vec)

	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "dash-1", 100, dashboardInFolder("dash-1", "Dash", "folder-a")))
	s.sweep(t.Context())

	require.Len(t, vec.upserts, 1)
	require.NotEmpty(t, vec.upserts[0])
	assert.Contains(t, vec.upserts[0][0].Content, "Production → Dash")
}

// TestReconciler_FolderTitleResolveError_BlocksAdvance covers the retry
// contract: a folder-title storage error is treated like any other
// per-event failure — it blocks the cursor and retains retry metadata, rather
// than being swallowed.
func TestReconciler_FolderTitleResolveError_BlocksAdvance(t *testing.T) {
	vec := newFakeVector()
	storage := &fakeStorage{readErr: errBoom}
	s, text := newReconciler(t, storage, vec)

	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "dash-1", 100, dashboardInFolder("dash-1", "Dash", "folder-a")))
	s.sweep(t.Context())

	assert.Empty(t, vec.upserts)
	assert.Equal(t, 0, text.calls, "resolver error must short-circuit before embedding")

	_, hasPending := s.retries[retryKey(dashGroup, dashRes, "ns", "dash-1")]
	assert.True(t, hasPending, "resolver error retains retry metadata for retry")
}

// A panel removed with no other change must delete the stale row without
// embedding anything (empty changed, non-empty desired).
func TestReconciler_PartialReembed_DeleteOnly(t *testing.T) {
	vec := newFakeVector()
	s, text := newReconciler(t, &fakeStorage{}, vec)

	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "dash-1", 100, threePanelDashboard("Mem")))
	s.sweep(t.Context())
	require.Len(t, vec.upserts[0], 3)
	require.Equal(t, 1, text.calls)

	// Drop panel/3 (Disk); panels 1 and 2 are byte-identical.
	twoPanel, _ := json.Marshal(map[string]any{
		"uid": "dash-1", "title": "Dash",
		"panels": []any{
			map[string]any{"id": 1, "title": "CPU", "description": "cpu"},
			map[string]any{"id": 2, "title": "Mem", "description": "mem"},
		},
	})
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns", "dash-1", 200, twoPanel))
	s.sweep(t.Context())

	assert.Equal(t, 1, text.calls, "no embed; surviving panels unchanged")
	require.Len(t, vec.delsubs, 1, "the removed panel is deleted")
	assert.ElementsMatch(t, []string{"panel/3"}, vec.delsubs[0].Subresources)
}

// Two panels can map to the same subresource (explicit id N and an
// id-less panel at positional index N both yield panel/N). A stale row
// must still be detected and deleted — a per-item match count would
// double-count the collision and wrongly skip the cleanup.
func TestReconciler_PartialReembed_SubresourceCollision_DeletesStale(t *testing.T) {
	vec := newFakeVector()
	s, text := newReconciler(t, &fakeStorage{}, vec)

	collide, _ := json.Marshal(map[string]any{
		"uid": "dash-1", "title": "Dash",
		"panels": []any{
			map[string]any{"id": 1, "title": "X", "description": "d"}, // panel/1
			map[string]any{"title": "X", "description": "d"},          // no id, idx 1 → panel/1
		},
	})

	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "dash-1", 100, collide))
	s.sweep(t.Context())
	require.Equal(t, 1, text.calls)

	// A stale subresource that no longer exists in the dashboard.
	vec.storedSubs[subsKey("ns", testModel, dashRes, "dash-1")]["panel/9"] = "stale"

	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns", "dash-1", 200, collide))
	s.sweep(t.Context())

	require.Len(t, vec.delsubs, 1, "stale row deleted despite the subresource collision")
	assert.ElementsMatch(t, []string{"panel/9"}, vec.delsubs[0].Subresources)
}

// A newer stored revision is picked up by the next sweep.
func TestReconciler_SameResourceHigherRV_ReembedsNextCycle(t *testing.T) {
	vec := newFakeVector()
	s, text := newReconciler(t, &fakeStorage{}, vec)

	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "dash-1", 100, minimalDashboard("dash-1", "Dash 1")))
	s.sweep(t.Context())
	require.Len(t, vec.upserts, 1)
	require.Equal(t, 1, text.calls)

	// Same dashboard at a higher RV: dedup keeps the new one.
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns", "dash-1", 200, minimalDashboard("dash-1", "Dash 1 v2")))
	s.sweep(t.Context())
	require.Len(t, vec.upserts, 2)
	require.Equal(t, 2, text.calls)
}

func TestReconciler_UnknownAction_BlocksAdvance(t *testing.T) {
	vec := newFakeVector()
	s, text := newReconciler(t, &fakeStorage{}, vec)
	addStoredEvent(t, s, &reconcileEvent{
		action:    resourcepb.WatchEvent_BOOKMARK,
		group:     dashGroup,
		resource:  dashRes,
		namespace: "ns",
		name:      "weird",
		rv:        snowflakeRV(50),
	})
	s.sweep(t.Context())

	assert.Empty(t, vec.upserts)
	assert.Empty(t, vec.deletes)
	assert.Equal(t, 0, text.calls)
	assert.Equal(t, snowflakeRV(50)-1, vec.latestRV, "checkpoint stops at (failed - 1)")
}

// ---------- Sweep ----------

func TestReconciler_Sweep_SkipsWhenCursorIsZero(t *testing.T) {
	st := &fakeStorage{}
	st.changes = []*resource.ModifiedResource{
		dashChange(resourcepb.WatchEvent_ADDED, "ns", "dash-1", 100, minimalDashboard("dash-1", "Dash 1")),
	}
	vec := newFakeVector() // latestRV stays 0
	s, text := newReconciler(t, st, vec)

	s.sweep(t.Context())
	s.sweep(t.Context())

	assert.Empty(t, vec.upserts, "the sweep is a no-op when cursor is 0")
	assert.Equal(t, 0, text.calls)
}

func TestReconciler_Sweep_PullsCrossNamespaceEvents(t *testing.T) {
	// Cursor non-zero → the sweep walks every namespace in one pass via
	// cross-namespace ListModifiedSince, processes each event,
	// them per-dashboard.
	st := &fakeStorage{}
	st.changes = []*resource.ModifiedResource{
		dashChange(resourcepb.WatchEvent_ADDED, "ns-a", "dash-1", snowflakeRV(100), minimalDashboard("dash-1", "Dash 1")),
		dashChange(resourcepb.WatchEvent_ADDED, "ns-b", "dash-2", snowflakeRV(200), minimalDashboard("dash-2", "Dash 2")),
	}
	vec := newFakeVector()
	vec.latestRV = snowflakeRV(50) // anything below the change RVs
	s, text := newReconciler(t, st, vec)

	s.sweep(t.Context())
	s.sweep(t.Context())

	require.Len(t, vec.upserts, 2)
	assert.Equal(t, 2, text.calls)
	assert.Equal(t, snowflakeRV(200), vec.latestRV)
}

func TestReconciler_Sweep_FiltersBelowCursor(t *testing.T) {
	st := &fakeStorage{}
	st.changes = []*resource.ModifiedResource{
		dashChange(resourcepb.WatchEvent_ADDED, "ns", "old", snowflakeRV(100), minimalDashboard("old", "Old")),
		dashChange(resourcepb.WatchEvent_ADDED, "ns", "new", snowflakeRV(200), minimalDashboard("new", "New")),
	}
	vec := newFakeVector()
	vec.latestRV = snowflakeRV(150)
	s, _ := newReconciler(t, st, vec)

	s.sweep(t.Context())
	s.sweep(t.Context())

	require.Len(t, vec.upserts, 1)
	assert.Equal(t, "new", vec.upserts[0][0].UID)
}

// ---------- Dedup ----------

// Storage filters stale revisions when listing from the checkpoint.
func TestReconciler_FiltersEventsAtOrBelowCursor(t *testing.T) {
	vec := newFakeVector()
	vec.latestRV = snowflakeRV(150)
	s, text := newReconciler(t, &fakeStorage{}, vec)

	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "old", snowflakeRV(100), minimalDashboard("old", "Old")))
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "new", snowflakeRV(200), minimalDashboard("new", "New")))

	s.sweep(t.Context())

	assert.Equal(t, 1, text.calls)
	require.Len(t, vec.upserts, 1)
	assert.Equal(t, "new", vec.upserts[0][0].UID)

	// A late copy of "new" from below the cursor must not replace what is
	// already indexed for it.
	indexed := vec.storedContentFor("ns", dashRes, "new")
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns", "new", snowflakeRV(140), minimalDashboard("new", "Stale")))
	s.sweep(t.Context())

	assert.Len(t, vec.upserts, 1, "the stale copy is not embedded")
	assert.Equal(t, indexed, vec.storedContentFor("ns", dashRes, "new"), "indexed content untouched")
}

// ---------- Retry cap ----------

func TestReconciler_RetryCap_DropsEventAfterMaxAttempts(t *testing.T) {
	vec := newFakeVector()
	vec.upsertErr = errBoom
	s, _ := newReconciler(t, &fakeStorage{}, vec)
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "boom", 100, minimalDashboard("boom", "Boom")))

	for range maxEventAttempts {
		s.sweep(t.Context())
	}

	require.Equal(t, 0, retryCount(s), "event dropped after max attempts")
	assert.Empty(t, vec.upserts)

	// A subsequent healthy event proves the reconciler is unblocked.
	vec.upsertErr = nil
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns-other", "ok", 200, minimalDashboard("ok", "OK")))
	s.sweep(t.Context())
	require.Len(t, vec.upserts, 1)
}

// ---------- pickLatestRV unit ----------

// ---------- Pod-lifetime lock ----------

func TestReconciler_AcquireLockBlocking_BlocksUntilAvailable(t *testing.T) {
	vec := newFakeVector()
	vec.lockUnavailable = true
	s, _ := newReconciler(t, &fakeStorage{}, vec)
	s.lockRetryInterval = 10 * time.Millisecond

	ctx := t.Context()

	type result struct {
		release func()
		err     error
	}
	done := make(chan result, 1)
	go func() {
		r, err := s.acquireLockBlocking(ctx)
		done <- result{r, err}
	}()

	select {
	case <-done:
		t.Fatal("acquireLockBlocking returned despite lock being held")
	case <-time.After(50 * time.Millisecond):
	}

	vec.mu.Lock()
	vec.lockUnavailable = false
	vec.mu.Unlock()

	select {
	case r := <-done:
		require.NoError(t, r.err)
		require.NotNil(t, r.release)
		r.release()
	case <-time.After(time.Second):
		t.Fatal("acquireLockBlocking didn't return after lock became available")
	}
}

func TestReconciler_AcquireLockBlocking_RespectsContextCancel(t *testing.T) {
	vec := newFakeVector()
	vec.lockUnavailable = true
	s, _ := newReconciler(t, &fakeStorage{}, vec)
	s.lockRetryInterval = 100 * time.Millisecond

	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()

	_, err := s.acquireLockBlocking(ctx)
	require.ErrorIs(t, err, context.Canceled)
}

// ---------- Startup pagination ----------

func TestReconciler_Sweep_CheckpointsAfterFullListing(t *testing.T) {
	st := &fakeStorage{}
	// Emit in DESC order, as the event store does.
	for i := 6; i >= 0; i-- {
		rv := snowflakeRV(int64(100 + i*10))
		name := fmt.Sprintf("dash-%d", i)
		st.changes = append(st.changes,
			dashChange(resourcepb.WatchEvent_ADDED, "ns", name, rv, minimalDashboard(name, name)))
	}

	vec := newFakeVector()
	vec.latestRV = snowflakeRV(50)
	s, _ := newReconciler(t, st, vec)

	s.sweep(t.Context())

	require.Len(t, vec.upserts, 7, "every listed resource must be processed")
	assert.Equal(t, snowflakeRV(160), vec.latestRV, "cursor advances to highest RV")
	assert.Equal(t, 0, retryCount(s), "no retries after startup")
	assert.Equal(t, 1, vec.setLatestRVCalls, "cursor advances exactly once at end of startup")
}

// Advancing mid-listing would skip the lower RVs yielded later.
func TestReconciler_Sweep_DescOrderDoesNotDropEvents(t *testing.T) {
	st := &fakeStorage{}
	// Strictly descending RV order, as the event store yields.
	for i := 5; i >= 0; i-- {
		rv := snowflakeRV(int64(100 + i*10))
		name := fmt.Sprintf("dash-%d", i)
		st.changes = append(st.changes,
			dashChange(resourcepb.WatchEvent_ADDED, "ns", name, rv, minimalDashboard(name, name)))
	}

	vec := newFakeVector()
	vec.latestRV = snowflakeRV(50)
	s, _ := newReconciler(t, st, vec)

	s.sweep(t.Context())

	assert.Len(t, vec.upserts, 6, "every event embedded in descending RV order")
	assert.Equal(t, snowflakeRV(150), vec.latestRV)
}

// When SetLatestRV fails after the embeds succeeded, the cursor stays
// put and the next sweep re-lists from it. Nothing is re-enqueued: only
// a re-walk can prove the RV again.
func TestReconciler_Sweep_CheckpointWriteFailure_RetriesNextRun(t *testing.T) {
	st := &fakeStorage{changes: []*resource.ModifiedResource{
		dashChange(resourcepb.WatchEvent_ADDED, "ns", "dash-1", snowflakeRV(100), minimalDashboard("dash-1", "Dash 1")),
	}}
	vec := newFakeVector()
	vec.latestRV = snowflakeRV(50)
	vec.setLatestRVErr = errBoom
	s, _ := newReconciler(t, st, vec)

	s.sweep(t.Context())

	require.Len(t, vec.upserts, 1, "embeds succeeded even though the cursor write failed")
	assert.Equal(t, snowflakeRV(50), vec.latestRV, "cursor stays at old value when SetLatestRV errors")
	assert.Zero(t, retryCount(s), "nothing queued; the next walk re-proves the RV")

	vec.setLatestRVErr = nil
	s.sweep(t.Context())

	assert.Equal(t, snowflakeRV(100), vec.latestRV, "the next sweep advances the cursor")
}

func TestChooseTarget(t *testing.T) {
	const noFail = int64(1<<63 - 1)
	cases := []struct {
		name                                    string
		sinceRv, latestRv, lowestFailedRv, want int64
	}{
		{"no failures advances to latest", 50, 200, noFail, 200},
		{"failure advances to fail-1", 50, 200, 120, 119},
		{"failure at sinceRv+1 stays put", 50, 200, 51, 50},
		{"failure at sinceRv stays put", 50, 200, 50, 50},
		{"failure above snapshot cannot lift ceiling", 50, 200, 300, 200},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := pickLatestRV(tc.sinceRv, tc.latestRv, tc.lowestFailedRv)
			require.Equal(t, tc.want, got)
		})
	}
}

// newRunnable builds a Reconciler with short intervals for the Run tests.
// The caller must cancel the context to make Run exit.
func newRunnable(t *testing.T, st *fakeStorage, vec *fakeVector) (*Reconciler, *fakeText) {
	t.Helper()
	text := &fakeText{dim: 4}
	s, err := New(Options{
		Storage:           st,
		VectorBackend:     vec,
		BatchEmbedder:     embedder.NewBatchEmbedder(*newFakeEmbedder(text)),
		Builders:          []embed.Builder{dashboard.New()},
		Interval:          5 * time.Millisecond,
		LockRetryInterval: 1 * time.Millisecond,
	})
	require.NoError(t, err)
	return s, text
}

// TestReconciler_Run_ExitsOnContextCancel covers the happy-path
// shutdown: Run holds the lock for the pod's lifetime and only
// returns when ctx is cancelled, propagating ctx.Err().
func TestReconciler_Run_ExitsOnContextCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		vec := newFakeVector()
		s, _ := newRunnable(t, &fakeStorage{}, vec)

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- s.Run(ctx) }()

		// Finish the startup sweep and seed-watch registration before inspecting reconciler state.
		synctest.Wait()

		require.GreaterOrEqual(t, vec.lockAttempts, 1)

		cancel()
		select {
		case err := <-done:
			require.ErrorIs(t, err, context.Canceled)
		case <-time.After(time.Second):
			t.Fatal("Run did not exit after ctx cancel")
		}

		vec.mu.Lock()
		defer vec.mu.Unlock()
		assert.Equal(t, 1, vec.lockReleases, "lock released exactly once on shutdown")
	})
}

// TestReconciler_Run_BlocksUntilLockAvailable pins the
// one-replica-active invariant: Run retries the advisory lock at
// lockRetryInterval and only proceeds once it succeeds. Flipping
// lockUnavailable to false mid-flight unblocks it.
func TestReconciler_Run_BlocksUntilLockAvailable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		vec := newFakeVector()
		vec.lockUnavailable = true
		s, _ := newRunnable(t, &fakeStorage{}, vec)

		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		done := make(chan error, 1)
		go func() { done <- s.Run(ctx) }()

		// Finish the first failed lock acquisition before advancing through its retry delay.
		synctest.Wait()

		// Trigger the next lock attempt while the competing holder still owns it.
		synctest.Sleep(s.lockRetryInterval)

		require.GreaterOrEqual(t, vec.lockAttempts, 2)

		vec.mu.Lock()
		attemptsBefore := vec.lockAttempts
		vec.lockUnavailable = false
		vec.mu.Unlock()

		// Trigger the next lock retry after the competing holder releases it.
		synctest.Sleep(s.lockRetryInterval)

		require.Greater(t, vec.lockAttempts, attemptsBefore)

		cancel()
		select {
		case err := <-done:
			require.ErrorIs(t, err, context.Canceled)
		case <-time.After(time.Second):
			t.Fatal("Run did not exit after ctx cancel")
		}

		vec.mu.Lock()
		defer vec.mu.Unlock()
		assert.Equal(t, 1, vec.lockReleases, "lock released after a successful acquire")
	})
}

// TestReconciler_Run_ContextCancelDuringLockWait exits cleanly even
// when the lock is never available — ctx cancellation must unstick
// acquireLockBlocking and Run must NOT call the release function
// (it never acquired).
func TestReconciler_Run_ContextCancelDuringLockWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		vec := newFakeVector()
		vec.lockUnavailable = true
		s, _ := newRunnable(t, &fakeStorage{}, vec)

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- s.Run(ctx) }()

		// Finish the startup sweep and seed-watch registration before inspecting reconciler state.
		synctest.Wait()

		require.GreaterOrEqual(t, vec.lockAttempts, 1)

		cancel()
		select {
		case err := <-done:
			require.ErrorIs(t, err, context.Canceled)
		case <-time.After(time.Second):
			t.Fatal("Run did not exit after ctx cancel")
		}

		vec.mu.Lock()
		defer vec.mu.Unlock()
		assert.Equal(t, 0, vec.lockReleases, "no lock to release when ctx is cancelled mid-wait")
	})
}

func TestReconciler_Run_RunsStartupAndCycles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := &fakeStorage{}
		st.changes = []*resource.ModifiedResource{
			dashChange(resourcepb.WatchEvent_ADDED, "ns", "startup-1", snowflakeRV(100), minimalDashboard("startup-1", "Startup 1")),
		}
		vec := newFakeVector()
		vec.latestRV = snowflakeRV(50) // > 0 so the sweep actually runs
		s, _ := newRunnable(t, st, vec)

		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		done := make(chan error, 1)
		go func() { done <- s.Run(ctx) }()

		// Finish the startup sweep and seed-watch registration before inspecting reconciler state.
		synctest.Wait()

		require.True(t, len(vec.upserts) >= 1)

		// The next sweep discovers the new stored resource.
		addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns", "live-1", snowflakeRV(200), minimalDashboard("live-1", "Live 1")))

		// Consume the new write before advancing to the sweep that embeds it.
		synctest.Wait()

		// Complete the scheduled sweep and checkpoint update for the new write.
		synctest.Sleep(s.interval)

		require.True(t, len(vec.upserts) >= 2)

		cancel()
		select {
		case err := <-done:
			require.ErrorIs(t, err, context.Canceled)
		case <-time.After(time.Second):
			t.Fatal("Run did not exit after ctx cancel")
		}
	})
}

func labeledDashboard(uid, title string) []byte {
	body, _ := json.Marshal(map[string]any{
		"metadata": map[string]any{
			"name":   uid,
			"labels": map[string]any{controller.LabelPendingDelete: "true"},
		},
		"spec": map[string]any{"uid": uid, "title": title},
	})
	return body
}

func TestReconciler_PendingDeleteLabel_SkipsUpsert(t *testing.T) {
	vec := newFakeVector()
	s, text := newReconciler(t, &fakeStorage{}, vec)

	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns", "dash-1", 100, labeledDashboard("dash-1", "Dash 1")))
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "dash-2", 200, minimalDashboard("dash-2", "Dash 2")))

	s.sweep(t.Context())

	require.Len(t, vec.upserts, 1, "only the unlabeled resource should be embedded")
	assert.Equal(t, 1, text.calls, "skipped event must not call the embedder")
	assert.Equal(t, 0, retryCount(s), "skipped events are not retried")
}

func TestReconciler_PendingDeleteLabel_DeleteEventStillProcessed(t *testing.T) {
	vec := newFakeVector()
	s, _ := newReconciler(t, &fakeStorage{}, vec)

	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_DELETED, "ns", "dash-x", 50, nil))

	s.sweep(t.Context())

	require.Len(t, vec.deletes, 1, "deletes must still drop vectors regardless of labels")
}

func TestReconciler_PendingDeleteLabel_RestoreReembeds(t *testing.T) {
	vec := newFakeVector()
	s, _ := newReconciler(t, &fakeStorage{}, vec)

	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns", "dash-1", 100, labeledDashboard("dash-1", "Dash 1")))
	s.sweep(t.Context())
	require.Empty(t, vec.upserts, "labeled resource is skipped")

	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_MODIFIED, "ns", "dash-1", 200, minimalDashboard("dash-1", "Dash 1")))
	s.sweep(t.Context())
	require.Len(t, vec.upserts, 1, "unlabeled (restored) resource embeds again")
}

// TestReconciler_Run_WrittenKeySeedsSweep pins the seed path: Run watches
// written keys of the enrolled types, the first one seeds the checkpoint, the
// sweep embeds it, and the watch is closed once the checkpoint is persisted.
func TestReconciler_Run_WrittenKeySeedsSweep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		vec := newFakeVector()
		st := &fakeStorage{changes: []*resource.ModifiedResource{
			dashChange(resourcepb.WatchEvent_MODIFIED, "ns", "watched", snowflakeRV(500), minimalDashboard("watched", "Watched")),
		}}
		s, _ := newRunnable(t, st, vec)
		done := runReconciler(t, s)

		// Finish the startup sweep and seed-watch registration before inspecting reconciler state.
		synctest.Wait()

		_, _, calls := st.keysWatch()
		require.Equal(t, 1, calls)
		assert.Equal(t, []schema.GroupResource{{Group: dashGroup, Resource: dashRes}}, st.keysTypes)

		keys, watchCtx, _ := st.keysWatch()
		keys <- &resource.WrittenEvent{
			Key:             &resourcepb.ResourceKey{Group: dashGroup, Resource: dashRes, Namespace: "ns", Name: "watched"},
			ResourceVersion: snowflakeRV(500),
		}

		// Consume the new write before advancing to the sweep that embeds it.
		synctest.Wait()

		// Complete the scheduled sweep and checkpoint update for the new write.
		synctest.Sleep(s.interval)

		require.True(t, vec.hasUpsertFor("ns", dashRes, "watched"))

		require.Error(t, watchCtx.Err())

		done()
		_, _, calls = st.keysWatch()
		assert.Equal(t, 1, calls, "a seeded reconciler must not watch again")
	})
}

// Without the NATS notifier the seed comes from the watch stream instead.
func TestReconciler_Run_SeedFallsBackToWatchStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		vec := newFakeVector()
		st := &fakeStorage{
			changes: []*resource.ModifiedResource{
				dashChange(resourcepb.WatchEvent_MODIFIED, "ns", "watched", snowflakeRV(500), minimalDashboard("watched", "Watched")),
			},
			keysErr: resource.ErrWrittenKeysUnsupported,
			watchCh: make(chan *resource.WrittenEvent, 1),
		}
		s, _ := newRunnable(t, st, vec)
		done := runReconciler(t, s)

		st.watchCh <- &resource.WrittenEvent{
			Type:            resourcepb.WatchEvent_MODIFIED,
			Key:             &resourcepb.ResourceKey{Group: dashGroup, Resource: dashRes, Namespace: "ns", Name: "watched"},
			Value:           minimalDashboard("watched", "Watched"),
			ResourceVersion: snowflakeRV(500),
		}

		// Consume the new write before advancing to the sweep that embeds it.
		synctest.Wait()

		// Complete the scheduled sweep and checkpoint update for the new write.
		synctest.Sleep(s.interval)

		require.True(t, vec.hasUpsertFor("ns", dashRes, "watched"))
		done()
	})
}

// A watch that cannot be opened, as while the bus is unreachable, must not
// stop the reconciler from holding the lock and sweeping.
func TestReconciler_Run_SeedWatchErrorContinues(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		vec := newFakeVector()
		st := &fakeStorage{keysErr: errBoom}
		s, _ := newRunnable(t, st, vec)
		done := runReconciler(t, s)

		// Finish the startup sweep and seed-watch registration before inspecting reconciler state.
		synctest.Wait()

		_, _, calls := st.keysWatch()
		require.Equal(t, 1, calls)

		// Finish the startup sweep and seed-watch registration before inspecting reconciler state.
		synctest.Wait()

		require.True(t, vec.lockReleases == 0 && vec.lockAttempts >= 1)
		done()
	})
}

// Writes only seed the first checkpoint, so a reconciler that starts with one
// opens no watch.
func TestReconciler_Run_NoSeedWatchWithCheckpoint(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		vec := newFakeVector()
		vec.latestRV = snowflakeRV(50)
		st := &fakeStorage{}
		s, _ := newRunnable(t, st, vec)
		done := runReconciler(t, s)

		// Finish the startup sweep and seed-watch registration before inspecting reconciler state.
		synctest.Wait()

		require.True(t, len(st.lastCalledWith) > 0)
		done()
		_, _, calls := st.keysWatch()
		assert.Zero(t, calls)
	})
}

// runReconciler runs s until the returned function is called, which cancels
// Run and checks that it exits with the context's error.
func runReconciler(t *testing.T, s *Reconciler) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	return func() {
		t.Helper()
		cancel()
		select {
		case err := <-done:
			require.ErrorIs(t, err, context.Canceled)
		case <-time.After(time.Second):
			t.Fatal("Run did not exit after ctx cancel")
		}
	}
}

func TestReconciler_Run_LaunchesBackfiller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Run drives the backfiller and waits for it on shutdown.
		vec := newFakeVector()
		bf := &fakeBackfiller{blocked: true}
		text := &fakeText{dim: 4}
		s, err := New(Options{
			Storage:           &fakeStorage{},
			VectorBackend:     vec,
			BatchEmbedder:     embedder.NewBatchEmbedder(*newFakeEmbedder(text)),
			Builders:          []embed.Builder{dashboard.New()},
			Backfiller:        bf,
			Interval:          5 * time.Millisecond,
			LockRetryInterval: 1 * time.Millisecond,
		})
		require.NoError(t, err)

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- s.Run(ctx) }()

		// Finish the startup sweep and seed-watch registration before inspecting reconciler state.
		synctest.Wait()

		require.True(t, bf.runCount() == 1)

		cancel()
		select {
		case err := <-done:
			require.ErrorIs(t, err, context.Canceled)
		case <-time.After(time.Second):
			t.Fatal("Run did not exit after ctx cancel")
		}
	})
}

func TestReconciler_EnsureResourceInitialized_UsesEventRV(t *testing.T) {
	// Bounds the job by the triggering event's RV; idempotent per process.
	vec := newFakeVector()
	s, _ := newReconciler(t, &fakeStorage{}, vec)
	b := dashboard.New()

	partition, err := s.ensureResourceInitialized(t.Context(), b, snowflakeRV(777))
	require.NoError(t, err)
	assert.Equal(t, dashRes, partition)

	assert.Equal(t, []string{dashRes}, vec.ensuredPartitions)
	require.Len(t, vec.backfillJobs, 1)
	assert.Equal(t, dashRes, vec.backfillJobs[0].Resource)
	assert.Equal(t, testModel, vec.backfillJobs[0].Model)
	assert.Equal(t, snowflakeRV(777), vec.backfillJobs[0].StoppingRV)
	assert.Equal(t, b.Version(), vec.backfillJobs[0].ContentVersion, "job is stamped with the builder's content version")

	// Second event for the same resource: no-op (no new partition or job).
	partition, err = s.ensureResourceInitialized(t.Context(), b, snowflakeRV(999))
	require.NoError(t, err)
	assert.Equal(t, dashRes, partition)
	assert.Len(t, vec.ensuredPartitions, 1)
	assert.Len(t, vec.backfillJobs, 1)
	assert.Equal(t, snowflakeRV(777), vec.backfillJobs[0].StoppingRV)
}

func TestReconciler_EnsureResourceInitialized_CreateError(t *testing.T) {
	// A CreateBackfillJob failure surfaces (and leaves the resource unmarked,
	// so the next event retries).
	vec := newFakeVector()
	vec.createBackfillErr = errors.New("db unavailable")
	s, _ := newReconciler(t, &fakeStorage{}, vec)

	_, err := s.ensureResourceInitialized(t.Context(), dashboard.New(), snowflakeRV(1))
	require.Error(t, err)
	assert.Empty(t, vec.backfillJobs)
}

// The cursor may only move to an RV every builder proved complete, and
// it must move even when this builder saw nothing, or it ages off the
// event store and every later listing falls onto the full data-store
// scan.
func TestReconciler_Sweep_AdvancesCursor(t *testing.T) {
	widgets := fakeBuilder{group: "test.grafana.app", resource: "widgets"}
	dashAt := func(rv int64, name string) *resource.ModifiedResource {
		return dashChange(resourcepb.WatchEvent_ADDED, "ns", name, rv, minimalDashboard(name, name))
	}

	tests := []struct {
		name        string
		builders    []embed.Builder
		changes     []*resource.ModifiedResource
		itemErr     error
		snapshotRv  int64
		cursor      int64
		wantCursor  int64
		wantUpserts int
		wantPending int
	}{
		{
			name: "a write landing mid-walk does not lift the listing ceiling",
			changes: []*resource.ModifiedResource{
				dashAt(snowflakeRV(200), "dash-1"),
				dashAt(snowflakeRV(300), "dash-2"),
			},
			snapshotRv:  snowflakeRV(200),
			cursor:      snowflakeRV(50),
			wantCursor:  snowflakeRV(200),
			wantUpserts: 2,
		},
		{
			name: "no changes for this builder still rides the store's latest RV",
			changes: []*resource.ModifiedResource{
				dashAt(snowflakeRV(100), "dash-1"), // at the cursor, so skipped
				change("other.grafana.app", "others", "ns", "other-1", snowflakeRV(300), nil),
			},
			cursor:     snowflakeRV(100),
			wantCursor: snowflakeRV(300),
		},
		{
			name:        "interrupted walk proves nothing",
			changes:     []*resource.ModifiedResource{dashAt(snowflakeRV(100), "dash-1"), dashAt(snowflakeRV(200), "dash-2")},
			itemErr:     errBoom,
			cursor:      snowflakeRV(50),
			wantCursor:  snowflakeRV(50),
			wantUpserts: 1,
		},
		{
			name:     "one builder's failure holds the cursor for all of them",
			builders: []embed.Builder{dashboard.New(), widgets},
			changes: []*resource.ModifiedResource{
				dashAt(snowflakeRV(200), "dash-1"),
				change(widgets.group, widgets.resource, "ns", "widget-1", snowflakeRV(150), []byte("boom")),
			},
			cursor:      snowflakeRV(50),
			wantCursor:  snowflakeRV(150) - 1,
			wantUpserts: 1,
			wantPending: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			st := &fakeStorage{changes: tc.changes, itemErr: tc.itemErr, itemErrI: 1, latestRvOverride: tc.snapshotRv}
			vec := newFakeVector()
			vec.latestRV = tc.cursor
			builders := tc.builders
			if builders == nil {
				builders = []embed.Builder{dashboard.New()}
			}
			s := newReconcilerWithBuilders(t, st, vec, builders...)

			s.sweep(t.Context())

			assert.Equal(t, tc.wantCursor, vec.latestRV, "cursor")
			assert.Len(t, vec.upserts, tc.wantUpserts, "upserts")
			assert.Equal(t, tc.wantPending, retryCount(s), "awaiting retry")
		})
	}
}

// A write in flight when the walk read its ceiling shows up below the
// cursor on the next sweep, inside the backend's lookback window. The
// walk has to embed it: nothing else ever will.
func TestReconciler_Sweep_EmbedsWriteRecoveredByLookback(t *testing.T) {
	st := &fakeStorage{
		changes:  []*resource.ModifiedResource{dashChange(resourcepb.WatchEvent_ADDED, "ns", "late", snowflakeRV(95), minimalDashboard("late", "Late"))},
		lookback: 10,
	}
	vec := newFakeVector()
	vec.latestRV = snowflakeRV(100)
	s, _ := newReconciler(t, st, vec)

	s.sweep(t.Context())

	require.Len(t, vec.upserts, 1)
	assert.Equal(t, "late", vec.upserts[0][0].UID)
}

// A failed lookback write must remain visible to the next sweep.
func TestReconciler_Sweep_RetriesFailedLookbackWrite(t *testing.T) {
	st := &fakeStorage{
		changes:  []*resource.ModifiedResource{dashChange(resourcepb.WatchEvent_ADDED, "ns", "late", snowflakeRV(95), minimalDashboard("late", "Late"))},
		lookback: 10,
	}
	vec := newFakeVector()
	vec.latestRV = snowflakeRV(100)
	vec.upsertErr = errBoom
	s, _ := newReconciler(t, st, vec)

	s.sweep(t.Context())
	require.Equal(t, 1, retryCount(s), "the failed write is awaiting retry")

	vec.upsertErr = nil
	s.sweep(t.Context())

	assert.True(t, vec.hasUpsertFor("ns", dashRes, "late"), "the retry must embed it")
	assert.Zero(t, retryCount(s))
}

// Delivery is at-most-once on the NATS notifier, so a write can never
// arrive. If the cursor moves on the strength of the events that did
// arrive, the missing one is jumped over and never looked at again.
func TestReconciler_Sweep_EmbedsEventWithheldFromWatch(t *testing.T) {
	st := &fakeStorage{}
	for i, name := range []string{"dash-100", "dash-101", "dash-102"} {
		st.changes = append(st.changes, dashChange(resourcepb.WatchEvent_ADDED, "ns", name,
			snowflakeRV(int64(100+i)), minimalDashboard(name, name)))
	}

	vec := newFakeVector()
	vec.latestRV = snowflakeRV(99)
	s, _ := newReconciler(t, st, vec)

	// dash-101's event is dropped in transit; the other two arrive.
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "dash-100", snowflakeRV(100), minimalDashboard("dash-100", "dash-100")))
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "dash-102", snowflakeRV(102), minimalDashboard("dash-102", "dash-102")))

	s.sweep(t.Context())

	assert.True(t, vec.hasUpsertFor("ns", dashRes, "dash-101"),
		"the withheld write must be embedded by the sweep")
	assert.Equal(t, snowflakeRV(102), vec.latestRV, "cursor advances only once the sweep has covered the window")
}

// A repeat sweep at an unchanged cursor passes the previous call's
// timestamp, so the backend can skip its lookback window.
func TestReconciler_Sweep_SkipsLookbackOnRepeatSinceRv(t *testing.T) {
	st := &fakeStorage{changes: []*resource.ModifiedResource{
		dashChange(resourcepb.WatchEvent_ADDED, "ns", "dash-1", snowflakeRV(100), minimalDashboard("dash-1", "Dash 1")),
	}}
	vec := newFakeVector()
	vec.latestRV = snowflakeRV(100) // already at the store's latest: the cursor won't move
	s, _ := newReconciler(t, st, vec)

	s.sweep(t.Context())
	s.sweep(t.Context())

	require.Len(t, st.lastCalledWith, 2)
	assert.Nil(t, st.lastCalledWith[0], "first sweep at this cursor needs the lookback")
	assert.NotNil(t, st.lastCalledWith[1], "repeat sweep at the same cursor can skip it")
}

// A failed seed leaves the cursor at 0, where the sweep cannot run at
// all, so its seed RV is retained until the write succeeds.
func TestReconciler_Sweep_RetriesFailedSeed(t *testing.T) {
	st := &fakeStorage{changes: []*resource.ModifiedResource{
		dashChange(resourcepb.WatchEvent_ADDED, "ns", "dash-1", snowflakeRV(100), minimalDashboard("dash-1", "Dash 1")),
	}}
	vec := newFakeVector() // latestRV stays 0
	vec.setLatestRVErr = errBoom
	s, _ := newReconciler(t, st, vec)

	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "dash-1", snowflakeRV(100), minimalDashboard("dash-1", "Dash 1")))
	s.sweep(t.Context())

	require.Zero(t, vec.latestRV, "the seed write failed")
	require.Equal(t, snowflakeRV(100), s.seedRV, "only the seed RV is retained")

	vec.setLatestRVErr = nil
	s.sweep(t.Context())

	assert.Equal(t, snowflakeRV(100), vec.latestRV, "the retried seed lets the sweep run and advance")
}

// The retry cap exists so a permanently broken resource can't wedge the
// cursor. The sweep re-lists that resource from storage every interval,
// so it must not hand it a fresh retry budget each time.
func TestReconciler_Sweep_DoesNotResetExhaustedRetries(t *testing.T) {
	st := &fakeStorage{changes: []*resource.ModifiedResource{
		dashChange(resourcepb.WatchEvent_ADDED, "ns", "boom", snowflakeRV(100), minimalDashboard("boom", "Boom")),
		dashChange(resourcepb.WatchEvent_ADDED, "ns", "ok", snowflakeRV(200), minimalDashboard("ok", "OK")),
	}}
	vec := newFakeVector()
	vec.latestRV = snowflakeRV(50)
	vec.upsertErrFn = func(vs []vector.Vector) error {
		for _, v := range vs {
			if v.UID == "boom" {
				return errBoom
			}
		}
		return nil
	}
	s, _ := newReconciler(t, st, vec)

	// Re-listing must not give a broken revision a fresh budget.
	for range maxEventAttempts + 3 {
		s.sweep(t.Context())
	}

	assert.True(t, vec.hasUpsertFor("ns", dashRes, "ok"), "the healthy resource is embedded")
	assert.Equal(t, snowflakeRV(200), vec.latestRV, "cursor moves past the resource that exhausted its retries")
	assert.Zero(t, retryCount(s), "the broken resource is no longer awaiting retry")
}

func setupEmbeddingRetry(t *testing.T, cursor int64) (*Reconciler, *fakeStorage, *fakeVector, *fakeText) {
	t.Helper()
	st := &fakeStorage{changes: []*resource.ModifiedResource{
		dashChange(resourcepb.WatchEvent_ADDED, "ns", "dash", snowflakeRV(100), minimalDashboard("dash", "Dash")),
	}}
	vec := newFakeVector()
	vec.latestRV = cursor
	s, text := newReconciler(t, st, vec)
	return s, st, vec, text
}

func TestReconciler_EmbeddingBackoff(t *testing.T) {
	for _, hint := range []time.Duration{0, time.Second, 10 * time.Minute} {
		t.Run(hint.String(), func(t *testing.T) {
			s, st, vec, text := setupEmbeddingRetry(t, snowflakeRV(50))
			addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "dash", snowflakeRV(100), st.changes[0].Value))
			for attempt := range maxEventAttempts - 1 {
				s.embedRetryAt = time.Time{}
				text.failNext = &embedder.RetryableError{Err: errBoom, RetryAfter: hint}
				before := time.Now()
				s.sweep(t.Context())
				require.Equal(t, attempt+1, text.calls)
				require.Equal(t, snowflakeRV(50), vec.latestRV)
				require.Equal(t, attempt+1, s.retries[retryKey(dashGroup, dashRes, "ns", "dash")].attempts)
				require.Equal(t, attempt+1, s.embedBackoff.NumRetries())
				assert.False(t, s.embedRetryAt.Before(before.Add(min(5*time.Minute, max(hint, time.Minute)))))
				assert.True(t, s.embedRetryAt.Before(time.Now().Add(5*time.Minute)), "provider hints cannot exceed the hard cap")
				s.sweep(t.Context())
				require.Equal(t, attempt+1, text.calls, "cooldown suppresses calls")
				require.Len(t, st.lastCalledWith, attempt+1, "cooldown suppresses additional scans")
			}
			s.embedRetryAt = time.Time{}
			s.sweep(t.Context())
			assert.Equal(t, snowflakeRV(100), vec.latestRV)
			assert.Zero(t, retryCount(s))
			assert.Nil(t, s.embedBackoff, "recovery resets backoff")
			assert.Len(t, vec.upserts, 1)
		})
	}
}

func TestReconciler_WatchOnlySeedsCheckpoint(t *testing.T) {
	s, st, vec, text := setupEmbeddingRetry(t, 0)
	key := &resourcepb.ResourceKey{Group: dashGroup, Resource: dashRes, Namespace: "ns", Name: "dash"}
	for _, ev := range []*resource.WrittenEvent{
		nil, {}, {Key: key}, {Key: &resourcepb.ResourceKey{Group: dashGroup, Resource: dashRes}, ResourceVersion: snowflakeRV(1)},
		{Key: &resourcepb.ResourceKey{Group: "other", Resource: "others", Namespace: "ns"}, ResourceVersion: snowflakeRV(1)},
	} {
		s.observeWrite(ev)
	}
	require.Zero(t, s.seedRV)
	for i := 10000; i >= 100; i-- {
		key.Name = fmt.Sprintf("dash-%d", i)
		s.observeWrite(&resource.WrittenEvent{Key: key, ResourceVersion: snowflakeRV(int64(i)), Value: []byte("invalid watch payload")})
	}
	require.Equal(t, snowflakeRV(100), s.seedRV)
	require.Empty(t, s.retries)
	require.Zero(t, text.calls)
	s.sweep(t.Context())
	require.Equal(t, snowflakeRV(100), vec.latestRV)
	require.Len(t, vec.upserts, 1, "embedding reads the valid storage payload")
	require.True(t, s.seeded)
	seed := s.seedRV
	s.observeWrite(&resource.WrittenEvent{Key: key, ResourceVersion: snowflakeRV(50), Value: st.changes[0].Value})
	assert.Equal(t, seed, s.seedRV, "established checkpoint ignores further watch notifications")
}

func TestReconciler_Sweep_ProcessesBeforeReadingNextResource(t *testing.T) {
	s, st, vec, _ := setupEmbeddingRetry(t, snowflakeRV(50))
	st.changes = nil
	for i := range 6 {
		name := fmt.Sprintf("dash-%d", i)
		st.changes = append(st.changes, dashChange(resourcepb.WatchEvent_ADDED, "ns", name,
			snowflakeRV(int64(100+i)), minimalDashboard(name, name)))
	}
	yielded := 0
	st.onYield = func() { yielded++ }
	var atUpsert []int
	vec.onUpsert = func() { atUpsert = append(atUpsert, yielded) }
	s.sweep(t.Context())
	assert.Equal(t, []int{1, 2, 3, 4, 5, 6}, atUpsert)
	assert.Empty(t, s.retries)
}

func TestReconciler_Sweep_LookbackRecovery(t *testing.T) {
	for _, tt := range []struct {
		name    string
		failure error
		restart bool
	}{
		{"insertion failure", errBoom, false},
		{"provider cooldown", &embedder.RetryableError{Err: errBoom}, false},
		{"restart after insertion failure", errBoom, true},
		{"restart during provider cooldown", &embedder.RetryableError{Err: errBoom}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, st, vec, text := setupEmbeddingRetry(t, snowflakeRV(105))
			st.lookback, st.latestRvOverride = 10, snowflakeRV(110)
			if _, ok := errors.AsType[*embedder.RetryableError](tt.failure); ok {
				text.failNext = tt.failure
			} else {
				vec.upsertErr = tt.failure
			}
			s.sweep(t.Context())
			require.Equal(t, snowflakeRV(105), vec.latestRV)
			vec.upsertErr = nil
			if tt.restart {
				s, text = newReconciler(t, st, vec)
			}
			s.embedRetryAt = time.Time{}
			s.sweep(t.Context())
			assert.Nil(t, st.lastCalledWith[1], "failed lookback must be listed again")
			assert.Equal(t, snowflakeRV(110), vec.latestRV)
			assert.Len(t, vec.upserts, 1)
			assert.Empty(t, s.retries)
			assert.Positive(t, text.calls)
		})
	}
}

func TestReconciler_Sweep_RetryReadsNewRevision(t *testing.T) {
	for _, action := range []resourcepb.WatchEvent_Type{resourcepb.WatchEvent_MODIFIED, resourcepb.WatchEvent_DELETED} {
		t.Run(action.String(), func(t *testing.T) {
			s, st, vec, _ := setupEmbeddingRetry(t, snowflakeRV(50))
			vec.upsertErr = errBoom
			for range maxEventAttempts - 1 {
				s.sweep(t.Context())
			}
			require.Equal(t, maxEventAttempts-1, s.retries[retryKey(dashGroup, dashRes, "ns", "dash")].attempts)
			st.changes[0] = dashChange(action, "ns", "dash", snowflakeRV(110), multiPanelDashboard("dash", "New", 2))
			s.sweep(t.Context())
			if action == resourcepb.WatchEvent_MODIFIED {
				require.Equal(t, 1, s.retries[retryKey(dashGroup, dashRes, "ns", "dash")].attempts, "new RV gets a fresh budget")
				vec.upsertErr = nil
				s.sweep(t.Context())
				require.Len(t, vec.upserts, 1)
				assert.Len(t, vec.upserts[0], 2, "new payload is read instead of replaying the failed one")
			} else {
				assert.Empty(t, vec.upserts)
				require.Len(t, vec.deletes, 1)
			}
			assert.Empty(t, s.retries)
			assert.Equal(t, snowflakeRV(110), vec.latestRV)
		})
	}
}

func TestReconciler_Sweep_ExhaustedLookbackIsNotRetried(t *testing.T) {
	s, st, vec, _ := setupEmbeddingRetry(t, snowflakeRV(105))
	st.lookback, st.latestRvOverride = 20, snowflakeRV(110)
	vec.upsertErr = errBoom
	for range maxEventAttempts {
		s.sweep(t.Context())
	}
	require.Equal(t, snowflakeRV(110), vec.latestRV)
	require.Len(t, s.retries, 1)
	s.sweep(t.Context())
	require.Len(t, s.retries, 1, "exhausted record survives a lookback relist")
	s.sweep(t.Context())
	assert.Empty(t, s.retries, "record is forgotten after a completed sweep no longer lists it")
	assert.Equal(t, snowflakeRV(110), vec.latestRV)
}

func TestReconciler_Sweep_PermanentErrorAfterProviderCooldown(t *testing.T) {
	s, _, vec, text := setupEmbeddingRetry(t, snowflakeRV(50))
	text.failNext = &embedder.RetryableError{Err: errBoom}
	s.sweep(t.Context())
	require.Equal(t, 1, s.retries[retryKey(dashGroup, dashRes, "ns", "dash")].attempts)
	s.embedRetryAt = time.Time{}
	vec.upsertErr = errBoom
	for attempt := 2; attempt <= maxEventAttempts; attempt++ {
		s.sweep(t.Context())
		require.Equal(t, attempt, s.retries[retryKey(dashGroup, dashRes, "ns", "dash")].attempts)
	}
	assert.Equal(t, snowflakeRV(100), vec.latestRV, "provider and permanent errors share one allowance")
}

func TestReconciler_Sweep_InterruptedRecovery(t *testing.T) {
	for _, failure := range []string{"provider", "iterator", "cancellation"} {
		t.Run(failure, func(t *testing.T) {
			s, st, vec, text := setupEmbeddingRetry(t, snowflakeRV(105))
			st.changes = nil
			st.lookback, st.latestRvOverride = 20, snowflakeRV(120)
			for i, name := range []string{"a", "b", "c"} {
				st.changes = append(st.changes, dashChange(resourcepb.WatchEvent_ADDED, "ns", name,
					snowflakeRV(int64(100+i*10)), minimalDashboard(name, name)))
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			vec.upsertErrFn = func(v []vector.Vector) error {
				if v[0].UID == "a" {
					return errBoom
				}
				if failure == "cancellation" {
					cancel()
				}
				if failure == "provider" {
					text.failNext = &embedder.RetryableError{Err: errBoom}
				}
				return nil
			}
			if failure == "iterator" {
				st.itemErr, st.itemErrI = errBoom, 2
			}
			s.sweep(ctx)
			require.Equal(t, snowflakeRV(105), vec.latestRV)
			require.Equal(t, 1, s.retries[retryKey(dashGroup, dashRes, "ns", "a")].attempts)
			indexed, calls := len(vec.upserts), text.calls
			vec.upsertErrFn, st.itemErr = nil, nil
			s.embedRetryAt = time.Time{}
			s.sweep(t.Context())
			assert.Nil(t, st.lastCalledWith[1], "interrupted sweep keeps the lookback window")
			assert.Equal(t, 3-indexed, text.calls-calls, "successful content is not re-embedded")
			assert.Len(t, vec.upserts, 3)
			assert.Empty(t, s.retries)
			assert.Equal(t, snowflakeRV(120), vec.latestRV)
		})
	}
}

func TestReconciler_Sweep_SeedSurvivesProviderFailure(t *testing.T) {
	s, st, vec, text := setupEmbeddingRetry(t, 0)
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "dash", snowflakeRV(100), st.changes[0].Value))
	text.failNext = &embedder.RetryableError{Err: errBoom}
	s.sweep(t.Context())
	require.Equal(t, resource.SubtractDurationFromSnowflake(snowflakeRV(100), seedLookback), vec.latestRV)
	s, _ = newReconciler(t, st, vec)
	s.sweep(t.Context())
	assert.Len(t, vec.upserts, 1)
	assert.Equal(t, snowflakeRV(100), vec.latestRV)
}

func TestReconciler_Sweep_CheckpointReadFailure(t *testing.T) {
	s, _, vec, text := setupEmbeddingRetry(t, snowflakeRV(50))
	vec.getLatestRVErr = errBoom
	s.sweep(t.Context())
	assert.Zero(t, text.calls)
	assert.Empty(t, s.retries)
	assert.Equal(t, snowflakeRV(50), vec.latestRV)
	vec.getLatestRVErr = nil
	s.sweep(t.Context())
	assert.Len(t, vec.upserts, 1)
	assert.Equal(t, snowflakeRV(100), vec.latestRV)
}

func TestReconciler_EmbeddingRetryCap(t *testing.T) {
	for _, lookback := range []bool{false, true} {
		t.Run(fmt.Sprint(lookback), func(t *testing.T) {
			cursor := snowflakeRV(50)
			if lookback {
				cursor = snowflakeRV(105)
			}
			s, st, vec, text := setupEmbeddingRetry(t, cursor)
			st.lookback, st.latestRvOverride = 10, snowflakeRV(110)
			s.metrics = resource.ProvideVectorMetrics(prometheus.NewPedanticRegistry())
			key := retryKey(dashGroup, dashRes, "ns", "dash")
			for attempt := range maxEventAttempts {
				s.embedRetryAt = time.Time{}
				text.failNext = &embedder.RetryableError{Err: errBoom}
				s.sweep(t.Context())
				require.Equal(t, attempt+1, text.calls)
				require.Equal(t, cursor, vec.latestRV)
				require.Equal(t, attempt+1, s.retries[key].attempts)
			}
			assert.Equal(t, 1.0, testutil.ToFloat64(s.metrics.ReconcilerEventsDroppedTotal.WithLabelValues(dashGroup, dashRes, "retries_exhausted")))
			s.sweep(t.Context())
			require.Equal(t, maxEventAttempts, text.calls, "cooldown applies after exhaustion")
			st.changes = append(st.changes, dashChange(resourcepb.WatchEvent_ADDED, "ns", "next", snowflakeRV(110), minimalDashboard("next", "Next")))
			s.embedRetryAt = time.Time{}
			s.sweep(t.Context())
			require.Len(t, vec.upserts, 1)
			assert.Equal(t, "next", vec.upserts[0][0].UID, "unprocessed resources remain recoverable through storage")
			assert.Equal(t, maxEventAttempts+1, text.calls, "exhausted resource is not retried")
			assert.Equal(t, snowflakeRV(110), vec.latestRV)
		})
	}
}

// Late writes within KV's lookback window are recovered from storage even
// when a restart discards all watch and retry state after seed persistence.
func TestReconciler_SeedLookback(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprintf("restart=%t", restart), func(t *testing.T) {
			s, st, vec, _ := setupEmbeddingRetry(t, 0)
			st.lookback = 8192
			s.observeWrite(&resource.WrittenEvent{Key: &st.changes[0].Key, ResourceVersion: snowflakeRV(100)})
			vec.onSetLatestRV = func(rv int64) {
				if rv != resource.SubtractDurationFromSnowflake(snowflakeRV(100), seedLookback) {
					return
				}
				late := dashChange(resourcepb.WatchEvent_MODIFIED, "ns", "late", snowflakeRV(90), minimalDashboard("late", "Late"))
				st.changes = append(st.changes, late)
				// Deliver after the seed was copied, while persistence is in flight.
				delivered := make(chan struct{})
				go func() {
					s.observeWrite(&resource.WrittenEvent{Key: &late.Key, ResourceVersion: late.ResourceVersion})
					close(delivered)
				}()
				select {
				case <-delivered:
				case <-time.After(time.Second):
					t.Fatal("watch delivery blocked during seed persistence")
				}
			}
			if restart {
				st.listErr = errBoom
				s.sweep(t.Context())
				require.Equal(t, resource.SubtractDurationFromSnowflake(snowflakeRV(100), seedLookback), vec.latestRV)
				require.Empty(t, vec.upserts)
				st.listErr = nil
				s, _ = newReconciler(t, st, vec)
			}
			s.sweep(t.Context())
			assert.True(t, vec.hasUpsertFor("ns", dashRes, "late"))
			assert.True(t, vec.hasUpsertFor("ns", dashRes, "dash"))
			assert.Equal(t, snowflakeRV(100), vec.latestRV)
			assert.Nil(t, st.lastCalledWith[len(st.lastCalledWith)-1], "initial sweep keeps the lookback")
		})
	}
}

var folderGR = schema.GroupResource{Group: "folder.grafana.app", Resource: "folders"}

func folderEvent(t *testing.T, name, version, title, description, parent string, rv int64) *reconcileEvent {
	t.Helper()
	value, err := json.Marshal(map[string]any{
		"apiVersion": folderGR.Group + "/" + version,
		"metadata":   map[string]any{"annotations": map[string]string{"grafana.app/folder": parent}},
		"spec":       map[string]any{"title": title, "description": description},
	})
	require.NoError(t, err)
	return &reconcileEvent{
		action: resourcepb.WatchEvent_MODIFIED,
		group:  folderGR.Group, resource: folderGR.Resource,
		namespace: "ns", name: name, rv: snowflakeRV(rv), value: value,
	}
}

type runtimeReconcilerTest struct {
	reconciler *Reconciler
	storage    *fakeStorage
	vectors    *fakeVector
	configs    *resource.EmbeddingConfigRegistry
	provider   *enrollment.Registry
	metrics    *resource.VectorMetrics
}

func setupRuntimeReconciler(t *testing.T, customBuilders ...embed.Builder) *runtimeReconcilerTest {
	t.Helper()
	configs := resource.NewEmbeddingConfigRegistry()
	metrics := resource.ProvideVectorMetrics(prometheus.NewRegistry())
	allowed := make([]string, 0, len(customBuilders)+1)
	for _, builder := range customBuilders {
		allowed = append(allowed, builder.Group()+"/"+builder.Resource())
	}
	allowed = append(allowed, folderGR.Group+"/"+folderGR.Resource)
	provider, err := enrollment.New(configs, allowed, customBuilders, metrics.EmbedSkippedVersionsTotal)
	require.NoError(t, err)
	storage := &fakeStorage{}
	vectors := newFakeVector()
	s, err := New(Options{
		Storage: storage, VectorBackend: vectors,
		BatchEmbedder:   embedder.NewBatchEmbedder(*newFakeEmbedder(&fakeText{dim: 4})),
		BuilderProvider: provider,
	})
	require.NoError(t, err)
	return &runtimeReconcilerTest{
		reconciler: s, storage: storage, vectors: vectors,
		configs: configs, provider: provider, metrics: metrics,
	}
}

// The seed watch covers every type that may be enrolled, so the first write to
// a type enrolled while it is open seeds the checkpoint without another write.
func TestReconciler_Run_SeedsFromFirstWriteAfterEnrollment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		env := setupRuntimeReconciler(t)
		s, st, vec, configs := env.reconciler, env.storage, env.vectors, env.configs
		s.interval = 5 * time.Millisecond
		s.lockRetryInterval = time.Millisecond
		const partition = "folder_documents"
		vec.collections = map[schema.GroupResource]vector.Collection{
			folderGR: {Group: folderGR.Group, Resource: folderGR.Resource, PartitionKey: partition},
		}
		done := runReconciler(t, s)

		// Establish the seed watch before enrolling folders through the manifest reload.
		synctest.Wait()

		_, _, calls := st.keysWatch()
		require.Equal(t, 1, calls)

		configs.Reload([]*app.ManifestData{foldermanifest.LocalManifest().ManifestData})
		ev := folderEvent(t, "folder", "v1", "Operations", "", "", 200)
		st.mu.Lock()
		st.changes = append(st.changes, &resource.ModifiedResource{
			Key:    resourcepb.ResourceKey{Group: ev.group, Resource: ev.resource, Namespace: ev.namespace, Name: ev.name},
			Action: ev.action, ResourceVersion: ev.rv, Value: ev.value,
		})
		st.mu.Unlock()
		st.publishKey(&resource.WrittenEvent{
			Key:             &resourcepb.ResourceKey{Group: ev.group, Resource: ev.resource, Namespace: ev.namespace, Name: ev.name},
			ResourceVersion: ev.rv,
		})

		// Consume the new write before advancing to the sweep that embeds it.
		synctest.Wait()

		// Complete the scheduled sweep and checkpoint update for the new write.
		synctest.Sleep(s.interval)

		require.True(t, vec.hasUpsertFor("ns", partition, "folder"))
		vec.mu.Lock()
		assert.Positive(t, vec.latestRV, "the checkpoint is persisted")
		require.Len(t, vec.backfillJobs, 1)
		assert.Equal(t, snowflakeRV(200), vec.backfillJobs[0].StoppingRV)
		vec.mu.Unlock()
		done()
		_, _, calls = st.keysWatch()
		assert.Equal(t, 1, calls, "the watch is never reopened")
	})
}

func TestReconciler_RuntimeFolderEnrollment(t *testing.T) {
	env := setupRuntimeReconciler(t)
	s, vec, configs := env.reconciler, env.vectors, env.configs
	const partition = "folder_documents"
	vec.collections = map[schema.GroupResource]vector.Collection{
		folderGR: {Group: folderGR.Group, Resource: folderGR.Resource, PartitionKey: partition},
	}

	// Construction precedes the initial live manifest load.
	addStoredEvent(t, s, folderEvent(t, "folder", "v1", "Before loading", "", "", 100))
	s.sweep(t.Context())
	assert.Zero(t, retryCount(s))
	assert.Empty(t, vec.ensuredCollections)
	assert.Zero(t, vec.setLatestRVCalls)

	manifest := foldermanifest.LocalManifest().ManifestData
	configs.Reload([]*app.ManifestData{manifest})
	require.NoError(t, env.provider.Validate())
	assert.Empty(t, vec.ensuredCollections, "loading declarations alone does not initialize a collection")
	addStoredEvent(t, s, folderEvent(t, "folder", "v1", "Operations", "Service dashboards", "", 200))
	s.sweep(t.Context())

	require.Len(t, vec.upserts, 1)
	assert.Equal(t, partition, vec.upserts[0][0].Resource)
	assert.Equal(t, "title: Operations\ndescription: Service dashboards", vec.upserts[0][0].Content)
	assert.Equal(t, 1, vec.upserts[0][0].ContentVersion)
	assert.Equal(t, []schema.GroupResource{folderGR}, vec.ensuredCollections)
	require.Len(t, vec.backfillJobs, 1)
	assert.Equal(t, partition, vec.backfillJobs[0].Resource)
	assert.Equal(t, snowflakeRV(200), vec.backfillJobs[0].StoppingRV)
	assert.Equal(t, 1, vec.backfillJobs[0].ContentVersion)

	addStoredEvent(t, s, folderEvent(t, "folder", "v1beta1", "Operations", "Service dashboards", "", 210))
	s.sweep(t.Context())
	assert.Len(t, vec.upserts, 1, "content lookup uses the catalog partition, so unchanged text is not re-embedded")

	addStoredEvent(t, s, folderEvent(t, "folder", "v1", "Queued before removal", "", "", 220))
	configs.Reload()
	checkpoint := vec.latestRV
	checkpointWrites := vec.setLatestRVCalls
	s.sweep(t.Context())
	addStoredEvent(t, s, folderEvent(t, "folder", "v1", "While removed", "", "", 230))
	assert.Zero(t, retryCount(s))
	assert.Equal(t, checkpoint, vec.latestRV)
	assert.Equal(t, checkpointWrites, vec.setLatestRVCalls, "empty enrollment must not advance the checkpoint")
	assert.Len(t, vec.upserts, 1)
	assert.Empty(t, vec.deletes)

	configs.Reload([]*app.ManifestData{manifest})
	addStoredEvent(t, s, folderEvent(t, "folder", "v1beta1", "Restored", "New description", "", 240))
	s.sweep(t.Context())
	require.Len(t, vec.upserts, 2)
	assert.Equal(t, "title: Restored\ndescription: New description", vec.upserts[1][0].Content)
	assert.Len(t, vec.backfillJobs, 1, "restoring a declaration reuses its provisioned collection")

	addStoredEvent(t, s, folderEvent(t, "folder", "v2", "Unknown version", "", "parent", 250))
	s.sweep(t.Context())
	assert.Len(t, vec.upserts, 2)
	assert.Empty(t, vec.deletes)
	assert.Equal(t, "parent", vec.storedFolder[subsKey("ns", testModel, partition, "folder")])
	assert.Equal(t, float64(1), testutil.ToFloat64(env.metrics.EmbedSkippedVersionsTotal.WithLabelValues(folderGR.Group, folderGR.Resource, "v2")))

	deleted := folderEvent(t, "folder", "v1", "", "", "", 260)
	deleted.action = resourcepb.WatchEvent_DELETED
	addStoredEvent(t, s, deleted)
	s.sweep(t.Context())
	assert.Equal(t, []deleteCall{{"ns", testModel, partition, "folder"}}, vec.deletes)
	assert.Empty(t, vec.storedContentFor("ns", partition, "folder"))
}

func TestReconciler_SweepKeepsManifestSnapshotAcrossResources(t *testing.T) {
	env := setupRuntimeReconciler(t)
	s, vec, configs := env.reconciler, env.vectors, env.configs
	configs.Reload([]*app.ManifestData{foldermanifest.LocalManifest().ManifestData})
	first := folderEvent(t, "first", "v1", "First title", "First description", "", 100)
	second := folderEvent(t, "second", "v1beta1", "Second title", "Second description", "", 200)
	env.storage.changes = []*resource.ModifiedResource{
		change(folderGR.Group, folderGR.Resource, "ns", first.name, first.rv, first.value),
		change(folderGR.Group, folderGR.Resource, "ns", second.name, second.rv, second.value),
	}
	vec.latestRV = snowflakeRV(50)
	vec.onUpsert = func() {
		configs.Reload([]*app.ManifestData{{
			Group: folderGR.Group,
			Embed: map[string]app.ManifestResourceEmbed{folderGR.Resource: {ReembedVersion: 2}},
			Versions: []app.ManifestVersion{{
				Name: "v1beta1",
				Kinds: []app.ManifestVersionKind{{
					Kind: "Folder", Plural: folderGR.Resource, Resource: folderGR.Resource,
					Embed: &app.ManifestVersionKindEmbed{Fields: []app.ManifestVersionKindEmbedField{{Name: "description", Path: "spec.description"}}},
				}},
			}},
		}})
	}
	s.sweep(t.Context())

	require.Len(t, vec.upserts, 2)
	for _, batch := range vec.upserts {
		assert.Equal(t, 1, batch[0].ContentVersion)
	}
	assert.Equal(t, "title: Second title\ndescription: Second description", vec.upserts[1][0].Content)
	assert.Equal(t, snowflakeRV(200), vec.latestRV)

	addStoredEvent(t, s, folderEvent(t, "second", "v1beta1", "Second title", "Updated description", "", 300))
	s.sweep(t.Context())
	require.Len(t, vec.upserts, 3)
	assert.Equal(t, 2, vec.upserts[2][0].ContentVersion)
	assert.Equal(t, "description: Updated description", vec.upserts[2][0].Content)
}

func TestReconciler_CollectionCacheUsesGroupAndResource(t *testing.T) {
	vec := newFakeVector()
	first := fakeBuilder{group: "first.example.test", resource: "documents"}
	second := fakeBuilder{group: "second.example.test", resource: "documents"}
	vec.collections = map[schema.GroupResource]vector.Collection{
		{Group: first.Group(), Resource: first.Resource()}:   {PartitionKey: "first_documents"},
		{Group: second.Group(), Resource: second.Resource()}: {PartitionKey: "second_documents"},
	}
	s := newReconcilerWithBuilders(t, &fakeStorage{}, vec, first, second)
	for i, builder := range []embed.Builder{first, second} {
		addStoredEvent(t, s, &reconcileEvent{
			action: resourcepb.WatchEvent_ADDED, group: builder.Group(), resource: builder.Resource(),
			namespace: "ns", name: "document", rv: snowflakeRV(int64(i + 100)), value: []byte(`{"spec":{}}`),
		})
	}
	s.sweep(t.Context())
	assert.ElementsMatch(t, []string{"first_documents", "second_documents"}, vec.ensuredPartitions)
	assert.True(t, vec.hasUpsertFor("ns", "first_documents", "document"))
	assert.True(t, vec.hasUpsertFor("ns", "second_documents", "document"))
}

func TestReconciler_NewlyEnrolledResourceKeepsSweepLookback(t *testing.T) {
	env := setupRuntimeReconciler(t, fakeBuilder{group: dashGroup, resource: dashRes})
	s, st, vec := env.reconciler, env.storage, env.vectors
	folder := folderEvent(t, "folder", "v1", "Recently written", "", "", 95)
	st.changes = []*resource.ModifiedResource{change(folder.group, folder.resource, folder.namespace, folder.name, folder.rv, folder.value)}
	st.lookback = 10
	st.latestRvOverride = snowflakeRV(100)
	vec.latestRV = snowflakeRV(100)
	s.sweep(t.Context())

	env.configs.Reload([]*app.ManifestData{foldermanifest.LocalManifest().ManifestData})
	s.sweep(t.Context())

	require.Len(t, st.lastCalledWith, 3)
	assert.NotNil(t, st.lastCalledWith[1], "the existing dashboard builder already covered this lookback")
	assert.Nil(t, st.lastCalledWith[2], "the newly enrolled folder builder still needs the lookback")
	assert.True(t, vec.hasUpsertFor("ns", folderGR.Resource, "folder"))
}

func TestReconciler_MultipleBuildersKeepRetriesSeparate(t *testing.T) {
	first := fakeBuilder{group: "first.example.test", resource: "documents"}
	second := fakeBuilder{group: "second.example.test", resource: "documents"}
	vec := newFakeVector()
	vec.latestRV = snowflakeRV(50)
	vec.collections = map[schema.GroupResource]vector.Collection{
		{Group: first.Group(), Resource: first.Resource()}:   {PartitionKey: "first_documents"},
		{Group: second.Group(), Resource: second.Resource()}: {PartitionKey: "second_documents"},
	}
	vec.upsertErrFn = func(vs []vector.Vector) error {
		if vs[0].Resource == "first_documents" {
			return errBoom
		}
		return nil
	}
	s := newReconcilerWithBuilders(t, &fakeStorage{}, vec, first, second)
	for _, b := range []embed.Builder{first, second} {
		addStoredEvent(t, s, &reconcileEvent{
			action: resourcepb.WatchEvent_ADDED, group: b.Group(), resource: b.Resource(),
			namespace: "ns", name: "same-name", rv: snowflakeRV(100), value: []byte(`{"spec":{}}`),
		})
	}
	for attempt := 1; attempt <= 2; attempt++ {
		s.sweep(t.Context())
		require.Len(t, s.retries, 1)
		assert.Equal(t, attempt, s.retries[retryKey(first.Group(), first.Resource(), "ns", "same-name")].attempts)
		assert.Equal(t, snowflakeRV(100)-1, vec.latestRV)
		assert.True(t, vec.hasUpsertFor("ns", "second_documents", "same-name"))
	}
	vec.upsertErrFn = nil
	s.sweep(t.Context())
	assert.Empty(t, s.retries)
	assert.True(t, vec.hasUpsertFor("ns", "first_documents", "same-name"))
	assert.Equal(t, snowflakeRV(100), vec.latestRV)
}

// Written keys arrive in no particular order, so a write to another type can be
// delivered only after a newer write has seeded the checkpoint. The seed sits
// far enough below the newer write for the sweep to list the older one and
// create its type's backfill job.
func TestReconciler_Sweep_SeedCoversOlderWriteDeliveredLate(t *testing.T) {
	widgets := fakeBuilder{group: "test.grafana.app", resource: "widgets"}
	newer := snowflakeRV(100)
	older := resource.SubtractDurationFromSnowflake(newer, 2*time.Second)
	st := &fakeStorage{changes: []*resource.ModifiedResource{
		change(widgets.group, widgets.resource, "ns", "widget", older, []byte("widget")),
	}}
	vec := newFakeVector()
	s := newReconcilerWithBuilders(t, st, vec, dashboard.New(), widgets)

	// Only the newer dashboard write has been delivered.
	addStoredEvent(t, s, dashEvent(resourcepb.WatchEvent_ADDED, "ns", "dash", newer, minimalDashboard("dash", "Dash")))
	s.sweep(t.Context())

	assert.True(t, vec.hasUpsertFor("ns", widgets.resource, "widget"), "the older write is listed")
	var stoppingRVs []int64
	for _, job := range vec.backfillJobs {
		if job.Resource == widgets.resource {
			stoppingRVs = append(stoppingRVs, job.StoppingRV)
		}
	}
	assert.Equal(t, []int64{older}, stoppingRVs, "the older write's type gets its backfill job")
}

func TestReconciler_SeedPredecessorSurvivesSQLRVConversion(t *testing.T) {
	sqlSeed := time.Now().Truncate(time.Millisecond).UnixMicro()
	seed := rvmanager.SnowflakeFromRV(sqlSeed)
	legacyPredecessor := rvmanager.RVFromSnowflake(seed - 1)
	assert.Greater(t, legacyPredecessor, sqlSeed, "subtracting one Snowflake tick can cross into the next millisecond when converted to SQL RV")

	predecessor := resource.SubtractDurationFromSnowflake(seed, seedLookback)
	assert.Less(t, rvmanager.RVFromSnowflake(predecessor), sqlSeed)
}

func TestClusterCollectionBackfillsWithoutNewWrites(t *testing.T) {
	const group, plural = "catalog.example.test", "systemschemas"
	st := &fakeStorage{latestRvOverride: snowflakeRV(100)}
	manifest := &app.ManifestData{
		Group: group,
		Embed: map[string]app.ManifestResourceEmbed{plural: {ReembedVersion: 1}},
		Versions: []app.ManifestVersion{{
			Name: "v1alpha1", Kinds: []app.ManifestVersionKind{{
				Kind: "SystemSchema", Plural: plural, Resource: plural, Scope: "Cluster",
				Embed: &app.ManifestVersionKindEmbed{Fields: []app.ManifestVersionKindEmbedField{{Name: "description", Path: "spec.description"}}},
			}},
		}},
	}
	registry, err := enrollment.New(resource.NewEmbeddingConfigRegistry([]*app.ManifestData{manifest}), []string{group + "/" + plural}, nil, nil)
	require.NoError(t, err)
	vec := newFakeVector()
	s, err := New(Options{
		Storage: st, VectorBackend: vec, BuilderProvider: registry,
		BatchEmbedder: embedder.NewBatchEmbedder(*newFakeEmbedder(&fakeText{dim: 4})),
	})
	require.NoError(t, err)

	s.sweep(t.Context())
	require.Equal(t, []backfillJobCall{{Model: testModel, Resource: plural, StoppingRV: snowflakeRV(100), ContentVersion: 1}}, vec.backfillJobs)
	require.Equal(t, snowflakeRV(100), vec.latestRV)

	require.Zero(t, vec.reopenBackfillCalls, "only the backfiller can reset an in-progress job")

	value := []byte(`{"apiVersion":"catalog.example.test/v1alpha1","spec":{"description":"connection pooling"}}`)
	st.changes = []*resource.ModifiedResource{
		change(group, plural, "", "database", snowflakeRV(110), value),
		change(group, plural, "stacks-1", "database", snowflakeRV(120), value),
	}
	st.latestRvOverride = snowflakeRV(120)
	s.sweep(t.Context())
	require.Len(t, vec.upserts, 1)
	require.Equal(t, "**cluster**", vec.upserts[0][0].Namespace)
	require.Equal(t, "description: connection pooling", vec.upserts[0][0].Content)
	require.Equal(t, snowflakeRV(120), vec.latestRV)
}

type clusterTestBuilder struct{ fakeBuilder }

func (clusterTestBuilder) ClusterScoped() bool { return true }

func TestReconciler_ClusterBootstrapPersistsCheckpointBeforeBackfill(t *testing.T) {
	cluster := clusterTestBuilder{fakeBuilder{group: "catalog.example.test", resource: "systemschemas"}}
	head := snowflakeRV(100)
	st := &fakeStorage{latestRvOverride: resource.SubtractDurationFromSnowflake(head, 10*time.Second)}
	vec := newFakeVector()
	vec.setLatestRVErr = errBoom
	s := newReconcilerWithBuilders(t, st, vec, cluster)

	s.sweep(t.Context())
	require.Zero(t, vec.latestRV)
	require.Empty(t, vec.backfillJobs, "a restart must not retain a backfill bound without its checkpoint")

	st.latestRvOverride = head
	vec.setLatestRVErr = nil
	s = newReconcilerWithBuilders(t, st, vec, cluster)
	s.sweep(t.Context())
	require.Len(t, vec.backfillJobs, 1)
	assert.Equal(t, head, vec.backfillJobs[0].StoppingRV)
	assert.Equal(t, head, vec.latestRV)
}

func TestReconciler_ClusterInitializationFailureKeepsIndexingTenantWrites(t *testing.T) {
	cluster := clusterTestBuilder{fakeBuilder{group: "catalog.example.test", resource: "systemschemas"}}
	tenant := fakeBuilder{group: "tenant.example.test", resource: "widgets"}
	st := &fakeStorage{latestRvOverride: snowflakeRV(120), changes: []*resource.ModifiedResource{
		change(cluster.group, cluster.resource, "", "schema", snowflakeRV(110), []byte(`{"spec":{}}`)),
		change(tenant.group, tenant.resource, "ns", "widget", snowflakeRV(120), []byte(`{"spec":{}}`)),
	}}
	vec := newFakeVector()
	vec.latestRV = snowflakeRV(100)
	s := newReconcilerWithBuilders(t, st, vec, cluster, tenant)
	_, err := s.ensureResourceInitialized(t.Context(), tenant, vec.latestRV)
	require.NoError(t, err)
	vec.ensurePartitionErr = errBoom

	s.sweep(t.Context())
	assert.True(t, vec.hasUpsertFor("ns", tenant.resource, "widget"))
	assert.False(t, vec.hasUpsertFor(resource.ClusterNamespace, cluster.resource, "schema"))
	assert.Equal(t, snowflakeRV(100), vec.latestRV)

	vec.ensurePartitionErr = nil
	s.sweep(t.Context())
	assert.True(t, vec.hasUpsertFor(resource.ClusterNamespace, cluster.resource, "schema"))
	assert.Equal(t, snowflakeRV(120), vec.latestRV)
}

func TestReconciler_ManifestScopeChangeRevalidatesCachedCollection(t *testing.T) {
	tenant := fakeBuilder{group: "catalog.example.test", resource: "systemschemas"}
	cluster := clusterTestBuilder{tenant}
	partition := "tenant_systemschemas"
	vec := newFakeVector()
	vec.latestRV = snowflakeRV(100)
	vec.collections = map[schema.GroupResource]vector.Collection{
		{Group: tenant.group, Resource: tenant.resource}: {
			Group: tenant.group, Resource: tenant.resource, PartitionKey: partition, Scope: vector.ScopeTenant,
		},
	}
	st := &fakeStorage{latestRvOverride: snowflakeRV(110), changes: []*resource.ModifiedResource{
		change(cluster.group, cluster.resource, "", "schema", snowflakeRV(110), []byte("schema")),
	}}
	s := newReconcilerWithBuilders(t, st, vec, cluster)
	cached, err := s.ensureResourceInitialized(t.Context(), tenant, vec.latestRV)
	require.NoError(t, err)
	require.Equal(t, partition, cached)

	s.sweep(t.Context())
	assert.Empty(t, vec.upserts)
	assert.Equal(t, snowflakeRV(100), vec.latestRV)
}

func TestReconciler_TenantManifestDoesNotCheckpointPastClusterChanges(t *testing.T) {
	cluster := clusterTestBuilder{fakeBuilder{group: "catalog.example.test", resource: "systemschemas"}}
	tenant := fakeBuilder{group: "tenant.example.test", resource: "widgets"}
	gr := schema.GroupResource{Group: cluster.group, Resource: cluster.resource}
	for _, tc := range []struct {
		name   string
		cached bool
	}{
		{name: "live reload", cached: true},
		{name: "after restart"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deleted := change(gr.Group, gr.Resource, "", "deleted", snowflakeRV(115), nil)
			deleted.Action = resourcepb.WatchEvent_DELETED
			st := &fakeStorage{latestRvOverride: snowflakeRV(120), changes: []*resource.ModifiedResource{
				change(gr.Group, gr.Resource, "", "schema", snowflakeRV(110), []byte("schema")),
				deleted,
				change(tenant.group, tenant.resource, "ns", "widget", snowflakeRV(120), []byte("widget")),
			}}
			vec := newFakeVector()
			vec.latestRV = snowflakeRV(100)
			vec.collections = map[schema.GroupResource]vector.Collection{
				gr: {Group: gr.Group, Resource: gr.Resource, PartitionKey: gr.Resource, Scope: vector.ScopeCluster},
			}
			require.NoError(t, vec.CreateBackfillJob(t.Context(), testModel, gr.Resource, vec.latestRV, cluster.Version()))
			s := newReconcilerWithBuilders(t, st, vec, cluster.fakeBuilder, tenant)
			if tc.cached {
				_, err := s.ensureResourceInitialized(t.Context(), cluster, vec.latestRV)
				require.NoError(t, err)
			}

			s.sweep(t.Context())
			assert.True(t, vec.hasUpsertFor("ns", tenant.resource, "widget"))
			assert.False(t, vec.hasUpsertFor(resource.ClusterNamespace, gr.Resource, "schema"))
			assert.Empty(t, vec.deletes)
			assert.Equal(t, snowflakeRV(100), vec.latestRV)

			s.builders = embed.NewBuilderSnapshot([]embed.Builder{cluster, tenant})
			s.sweep(t.Context())
			assert.True(t, vec.hasUpsertFor(resource.ClusterNamespace, gr.Resource, "schema"))
			assert.Equal(t, []deleteCall{{resource.ClusterNamespace, testModel, gr.Resource, "deleted"}}, vec.deletes)
			assert.Equal(t, snowflakeRV(120), vec.latestRV)
		})
	}
}

func TestReconciler_ClusterFailureKeepsIndexingTenantWrites(t *testing.T) {
	const group, plural = "catalog.example.test", "systemschemas"
	const storedRevision = 2
	tenant := fakeBuilder{group: "tenant.example.test", resource: "widgets"}
	for _, tc := range []struct {
		name             string
		manifestRevision int
		lockErr          error
		versionErr       error
	}{
		{name: "manifest rolled back", manifestRevision: storedRevision - 1},
		{name: "backfill has not reopened", manifestRevision: storedRevision + 1},
		{name: "cluster lock fails", manifestRevision: storedRevision, lockErr: errBoom},
		{name: "backfill version lookup fails", manifestRevision: storedRevision, versionErr: errBoom},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := &app.ManifestData{
				Group: group,
				Embed: map[string]app.ManifestResourceEmbed{plural: {ReembedVersion: tc.manifestRevision}},
				Versions: []app.ManifestVersion{{
					Name: "v1alpha1", Kinds: []app.ManifestVersionKind{{
						Kind: "SystemSchema", Resource: plural, Scope: "Cluster",
						Embed: &app.ManifestVersionKindEmbed{Fields: []app.ManifestVersionKindEmbedField{{Name: "description", Path: "spec.description"}}},
					}},
				}},
			}
			configs := resource.NewEmbeddingConfigRegistry([]*app.ManifestData{manifest})
			registry, err := enrollment.New(configs, []string{group + "/" + plural, tenant.group + "/" + tenant.resource}, []embed.Builder{tenant}, nil)
			require.NoError(t, err)
			clusterValue := []byte(`{"apiVersion":"catalog.example.test/v1alpha1","spec":{"description":"connection pooling"}}`)
			st := &fakeStorage{latestRvOverride: snowflakeRV(120), lookback: 10, changes: []*resource.ModifiedResource{
				change(group, plural, "", "schema", snowflakeRV(110), clusterValue),
				change(group, plural, "", "late-schema", snowflakeRV(95), clusterValue),
				change(tenant.group, tenant.resource, "ns", "widget", snowflakeRV(120), []byte(`{"spec":{}}`)),
			}}
			vec := newFakeVector()
			vec.latestRV = snowflakeRV(100)
			vec.entityLockErr = tc.lockErr
			vec.backfillVersionErr = tc.versionErr
			require.NoError(t, vec.CreateBackfillJob(t.Context(), testModel, plural, vec.latestRV, storedRevision))
			text := &fakeText{dim: 4}
			s, err := New(Options{
				Storage: st, VectorBackend: vec, BuilderProvider: registry,
				BatchEmbedder: embedder.NewBatchEmbedder(*newFakeEmbedder(text)),
			})
			require.NoError(t, err)

			s.sweep(t.Context())
			assert.True(t, vec.hasUpsertFor("ns", tenant.resource, "widget"))
			assert.False(t, vec.hasUpsertFor(resource.ClusterNamespace, plural, "schema"))
			assert.False(t, vec.hasUpsertFor(resource.ClusterNamespace, plural, "late-schema"))
			assert.Equal(t, snowflakeRV(100), vec.latestRV)
			require.Equal(t, 1, text.calls)

			s.sweep(t.Context())
			assert.Equal(t, snowflakeRV(100), vec.latestRV)
			assert.Equal(t, 1, text.calls, "replaying the tenant write should reuse its stored embedding")

			vec.entityLockErr = nil
			vec.backfillVersionErr = nil
			manifest.Embed[plural] = app.ManifestResourceEmbed{ReembedVersion: storedRevision}
			configs.Reload([]*app.ManifestData{manifest})
			s.sweep(t.Context())
			assert.True(t, vec.hasUpsertFor(resource.ClusterNamespace, plural, "schema"))
			assert.True(t, vec.hasUpsertFor(resource.ClusterNamespace, plural, "late-schema"))
			assert.Equal(t, snowflakeRV(120), vec.latestRV)
			assert.Equal(t, 3, text.calls, "only the two cluster objects need embeddings after recovery")
		})
	}
}
