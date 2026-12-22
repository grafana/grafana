package test

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/grafana/authlib/types"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search"
	"github.com/grafana/grafana/pkg/storage/unified/search/embed/embedder"
	"github.com/grafana/grafana/pkg/storage/unified/search/vector"
	"github.com/grafana/grafana/pkg/storage/unified/sql/db/dbimpl"
	"github.com/grafana/grafana/pkg/util/testutil"
)

const dashboardLifecycleGroup = "dashboard.grafana.app"

func lifecycleDashboardValue(t *testing.T, namespace, name, title string, draft bool) []byte {
	t.Helper()
	labels := map[string]string{}
	if draft {
		labels["grafana.app/lifecycle"] = "draft"
	}
	value, err := json.Marshal(map[string]any{
		"apiVersion": dashboardLifecycleGroup + "/v1beta1",
		"kind":       "Dashboard",
		"metadata": map[string]any{
			"name": name, "namespace": namespace, "labels": labels,
		},
		"spec": map[string]any{
			"uid": name, "title": title, "schemaVersion": 40,
			"panels": []any{map[string]any{"id": 1, "type": "timeseries", "title": "CPU status"}},
		},
	})
	require.NoError(t, err)
	return value
}

func lifecycleDashboardKey(namespace, name string) *resourcepb.ResourceKey {
	return &resourcepb.ResourceKey{Namespace: namespace, Group: dashboardLifecycleGroup, Resource: "dashboards", Name: name}
}

func lifecycleFilter(mode string) []*resourcepb.Requirement {
	return []*resourcepb.Requirement{{Key: "lifecycle", Operator: "in", Values: []string{mode}}}
}

func TestDashboardLifecycleHybridKeywordResults(t *testing.T) {
	const namespace = "stacks-1"
	ctx := types.WithAuthInfo(t.Context(), &identity.StaticRequester{Type: types.TypeUser, Namespace: namespace, UserID: 1})
	cfg := setting.NewCfg()
	cfg.EnableSearch = true
	cfg.IndexPath = t.TempDir()
	metrics := resource.ProvideIndexMetrics(prometheus.NewRegistry())
	searchOptions, err := search.NewSearchOptions(cfg, &search.StandardDocumentBuilders{}, metrics, nil, nil)
	require.NoError(t, err)
	server, err := resource.NewResourceServer(resource.ResourceServerOptions{
		Backend: setupBadgerKV(t), Search: searchOptions, IndexMetrics: metrics,
		VectorMetrics: resource.ProvideVectorMetrics(nil), AccessClient: types.FixedAccessClient(true),
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, server.Stop(context.WithoutCancel(t.Context()))) })

	for _, row := range []struct {
		name, title string
		draft       bool
	}{
		{name: "published", title: "Connection overview", draft: false},
		{name: "draft", title: "Connection", draft: true},
	} {
		_, err := server.Create(ctx, &resourcepb.CreateRequest{
			Key:   lifecycleDashboardKey(namespace, row.name),
			Value: lifecycleDashboardValue(t, namespace, row.name, row.title, row.draft),
		})
		require.NoError(t, err)
	}
	searchKeyword := func(filters []*resourcepb.Requirement) string {
		result, err := server.HybridSearch(ctx, &resourcepb.HybridSearchRequest{
			Key: lifecycleDashboardKey(namespace, ""), Query: "connection", Limit: 1,
			Filters: filters, SkipRerank: true,
		})
		require.NoError(t, err)
		require.Len(t, result.Results, 1)
		return result.Results[0].Key.Name
	}
	require.Eventually(t, func() bool {
		result, err := server.HybridSearch(ctx, &resourcepb.HybridSearchRequest{
			Key: lifecycleDashboardKey(namespace, ""), Query: "connection", Limit: 2,
			Filters: lifecycleFilter("all"), SkipRerank: true,
		})
		return err == nil && len(result.Results) == 2 &&
			result.Results[0].Key.Name == "draft" && result.Results[1].Key.Name == "published"
	}, 10*time.Second, 25*time.Millisecond)
	require.Equal(t, "published", searchKeyword(nil))
	require.Equal(t, "draft", searchKeyword(lifecycleFilter("all")))
}

func TestIntegrationDashboardLifecycleVectorAndHybridSemanticResults(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	dsn := os.Getenv("PGVECTOR_TEST_DB")
	if dsn == "" {
		t.Skip("PGVECTOR_TEST_DB not set")
	}
	const namespace = "stacks-1"
	ctx := types.WithAuthInfo(t.Context(), &identity.StaticRequester{Type: types.TypeUser, Namespace: namespace, UserID: 1})
	engine := isolatedClusterEmbeddingDB(t, dsn)
	cfg := setting.NewCfg()
	require.NoError(t, vector.MigrateVectorStore(ctx, engine, cfg))
	vectors := vector.NewPgvectorBackend(ctx, dbimpl.NewDB(engine.DB().DB, engine.Dialect().DriverName()), 1000, 0, false, engine)
	store := setupBadgerKV(t)
	cfg.EnableSearch = true
	cfg.VectorAllowedInternalCollections = []string{dashboardLifecycleGroup + "/dashboards"}
	cfg.IndexPath = t.TempDir()
	metrics := resource.ProvideIndexMetrics(prometheus.NewRegistry())
	searchOptions, err := search.NewSearchOptions(cfg, &search.StandardDocumentBuilders{}, metrics, nil, nil)
	require.NoError(t, err)
	searchOptions.AllowedInternalCollections = cfg.VectorAllowedInternalCollections
	collection, err := vectors.EnsureCollection(ctx, dashboardLifecycleGroup, "dashboards", false)
	require.NoError(t, err)
	const model = "test/dashboard-lifecycle"
	require.NoError(t, vectors.Upsert(ctx, []vector.Vector{
		{Namespace: namespace, Resource: collection.PartitionKey, UID: "draft", Title: "Connection", Subresource: "panel/1", Content: "connection pool", Metadata: json.RawMessage(`{"lifecycle":"draft"}`), Embedding: []float32{1, 0}, Model: model},
		{Namespace: namespace, Resource: collection.PartitionKey, UID: "published", Title: "Published status", Subresource: "panel/1", Content: "CPU status", Embedding: []float32{0, 1}, Model: model},
	}))
	provider := &embedder.Embedder{TextEmbedder: schemaEmbeddingFixture{beforeEmbed: func(context.Context, string) error { return nil }}, Model: model}
	server, err := resource.NewResourceServer(resource.ResourceServerOptions{
		Backend: store, Search: searchOptions, VectorBackend: vectors, Embedder: provider,
		IndexMetrics: metrics, VectorMetrics: resource.ProvideVectorMetrics(nil),
		AccessClient: types.FixedAccessClient(true),
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, server.Stop(context.WithoutCancel(t.Context()))) })

	for _, row := range []struct {
		name, title string
		draft       bool
	}{
		{name: "published", title: "Published status"},
		{name: "draft", title: "Connection pool", draft: true},
	} {
		_, err := server.Create(ctx, &resourcepb.CreateRequest{
			Key:   lifecycleDashboardKey(namespace, row.name),
			Value: lifecycleDashboardValue(t, namespace, row.name, row.title, row.draft),
		})
		require.NoError(t, err)
	}
	require.Eventually(t, func() bool {
		result, err := server.HybridSearch(ctx, &resourcepb.HybridSearchRequest{
			Key: lifecycleDashboardKey(namespace, ""), Query: "zzzxqthisnevermatches",
			SemanticQuery: "connection", Limit: 1, Filters: lifecycleFilter("all"), SkipRerank: true,
		})
		return err == nil && len(result.Results) == 1 && result.Results[0].Key.Name == "draft" && len(result.Results[0].Chunks) > 0
	}, 10*time.Second, 25*time.Millisecond)

	for _, tc := range []struct {
		name    string
		filters []*resourcepb.Requirement
		limit   int64
		want    string
	}{
		{name: "default", limit: 1, want: "published"},
		{name: "all", filters: lifecycleFilter("all"), limit: 1, want: "draft"},
		{name: "draft", filters: lifecycleFilter("draft"), limit: 2, want: "draft"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := lifecycleDashboardKey(namespace, "")
			direct, err := server.VectorSearch(ctx, &resourcepb.VectorSearchRequest{
				Key: key, Query: "connection", Limit: tc.limit, Filters: tc.filters,
			})
			require.NoError(t, err)
			require.Len(t, direct.Results, 1)
			require.Equal(t, tc.want, direct.Results[0].Name)

			// Neither dashboard matches the keyword query, so the winner comes from pgvector.
			hybrid, err := server.HybridSearch(ctx, &resourcepb.HybridSearchRequest{
				Key: key, Query: "zzzxqthisnevermatches", SemanticQuery: "connection",
				Limit: tc.limit, Filters: tc.filters, SkipRerank: true,
			})
			require.NoError(t, err)
			require.Len(t, hybrid.Results, 1)
			require.Len(t, hybrid.Results[0].Chunks, 1)
			require.Equal(t, "panel/1", hybrid.Results[0].Chunks[0].Subresource)
			require.Equal(t, tc.want, hybrid.Results[0].Key.Name)
		})
	}
}
