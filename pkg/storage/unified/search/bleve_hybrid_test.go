package search_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	authlib "github.com/grafana/authlib/types"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search"
	"github.com/grafana/grafana/pkg/storage/unified/search/rerank"
)

func TestHybridSearchBleveTextFields(t *testing.T) {
	key := &resourcepb.ResourceKey{Namespace: "ns", Group: "dashboard.grafana.app", Resource: "dashboards"}
	gvr := schema.GroupVersionResource{Group: key.Group, Resource: key.Resource, Version: "v1"}
	provider := resource.NewMapProvider(map[schema.GroupVersionResource][]resource.SearchFieldDefinition{
		gvr: {
			{Name: "panel_title", Type: resource.SearchFieldTypeString, Array: true, Capabilities: []resource.SearchCapability{resource.SearchCapabilityText, resource.SearchCapabilityRetrieve}},
			{Name: "category", Type: resource.SearchFieldTypeString, Capabilities: []resource.SearchCapability{resource.SearchCapabilityFilter, resource.SearchCapabilityRetrieve}},
		},
	}, map[schema.GroupResource]string{gvr.GroupResource(): gvr.Version})
	fields := resource.NewSearchFieldsRegistry(nil, nil, map[resource.LowerGroupResource]resource.SearchFieldsProvider{
		resource.NewLowerGroupResource(key.Group, key.Resource): provider,
	})
	backend, err := search.NewBleveBackend(search.BleveOptions{
		Root: t.TempDir(), FileThreshold: threshold, SearchFields: fields,
	}, nil)
	require.NoError(t, err)
	t.Cleanup(backend.Stop)
	ctx := authlib.WithAuthInfo(t.Context(), &identity.StaticRequester{
		Type: authlib.TypeUser, UserID: 1, Namespace: key.Namespace,
	})
	index, err := backend.BuildIndex(ctx, resource.NamespacedResource{
		Namespace: key.Namespace, Group: key.Group, Resource: key.Resource,
	}, 3, "test", noop, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)
	for _, doc := range []*resource.IndexableDocument{
		{Name: "description", Title: "Overview", Description: "Investigating DATABASE connection failures"},
		{Name: "panel", Title: "Operations", Fields: map[string]any{"panel_title": []string{"CPU usage", "Database connections"}}},
		{Name: "filter-only", Title: "Unrelated", Fields: map[string]any{"category": "database"}},
	} {
		doc.Key = &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: doc.Name}
		require.NoError(t, index.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{
			{Action: resource.ActionIndex, Doc: doc},
		}}))
	}

	for _, tc := range []struct {
		name             string
		rerank           bool
		skipRerank       bool
		noServerRegistry bool
	}{
		{name: "rerank", rerank: true},
		{name: "skip rerank", rerank: true, skipRerank: true},
		{name: "no reranker"},
		{name: "index fields without server registry", rerank: true, noServerRegistry: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scorer := &hybridTextScorer{}
			var reranker *rerank.Reranker
			if tc.rerank {
				reranker = &rerank.Reranker{Scorer: scorer, Model: "test/model"}
			}
			searchFields := fields
			wantNames := []string{"description", "panel"}
			wantTexts := []string{"Overview\nInvestigating DATABASE connection failures", "Operations\nCPU usage\nDatabase connections"}
			if tc.noServerRegistry {
				searchFields = nil
			}
			server, err := resource.NewUninitializedSearchServer(resource.ResourceServerOptions{
				Backend: resource.UnimplementedStorageBackend{},
				Search: resource.SearchOptions{
					Backend: backend, SearchFields: searchFields,
					Resources: &resource.TestDocumentBuilderSupplier{GroupsResources: map[string]string{key.Group: key.Resource}},
				},
				AccessClient:  authlib.FixedAccessClient(true),
				Reranker:      reranker,
				IndexMetrics:  resource.ProvideIndexMetrics(prometheus.NewRegistry()),
				VectorMetrics: resource.ProvideVectorMetrics(prometheus.NewRegistry()),
			})
			require.NoError(t, err)

			response, err := server.HybridSearch(ctx, &resourcepb.HybridSearchRequest{
				Key: key, Query: "database", SkipRerank: tc.skipRerank,
			})
			require.NoError(t, err)
			require.Len(t, response.Results, len(wantNames))
			names := make([]string, 0, len(response.Results))
			for _, result := range response.Results {
				names = append(names, result.Key.Name)
				require.Len(t, result.Chunks, 1)
				require.Equal(t, result.Title, result.Chunks[0].Content)
			}
			require.ElementsMatch(t, wantNames, names)
			if tc.rerank && !tc.skipRerank {
				require.Equal(t, "database", scorer.query)
				require.ElementsMatch(t, wantTexts, scorer.texts)
			} else {
				require.Empty(t, scorer.texts)
			}
		})
	}
}

func TestHybridSearchBlevePrioritizesLiteralTitlesBeforeLimit(t *testing.T) {
	key := &resourcepb.ResourceKey{Namespace: "ns", Group: "dashboard.grafana.app", Resource: "dashboards"}
	backend, err := search.NewBleveBackend(search.BleveOptions{Root: t.TempDir(), FileThreshold: threshold}, nil)
	require.NoError(t, err)
	t.Cleanup(backend.Stop)
	ctx := authlib.WithAuthInfo(t.Context(), &identity.StaticRequester{Type: authlib.TypeUser, UserID: 1, Namespace: key.Namespace})
	index, err := backend.BuildIndex(ctx, resource.NamespacedResource{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource}, 50, "test", noop, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)
	add := func(name, title string, folders ...string) {
		t.Helper()
		folder := ""
		if len(folders) > 0 {
			folder = folders[0]
		}
		require.NoError(t, index.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{{Action: resource.ActionIndex, Doc: &resource.IndexableDocument{
			Key: &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: name}, Name: name, Title: title, Folder: folder,
		}}}}))
	}
	for i := range 45 {
		add(fmt.Sprintf("ordinary-%02d", i), "ExampleCo | Shop | Stage | Api")
	}
	add("phrase-prefix", "ExampleCo | Sg | Stage | Api 4 | EKS")
	add("phrase-middle", "Overview: ExampleCo | Sg | Stage | Api 4 | EKS")
	add("near-number", "ExampleCo | Sg | Stage | Api 40")
	add("exact", "eXaMpLeCo | Sg | Stage | Api 4")
	server, err := resource.NewUninitializedSearchServer(resource.ResourceServerOptions{
		Backend:      resource.UnimplementedStorageBackend{},
		Search:       resource.SearchOptions{Backend: backend, Resources: &resource.TestDocumentBuilderSupplier{GroupsResources: map[string]string{key.Group: key.Resource}}},
		AccessClient: authlib.FixedAccessClient(true), IndexMetrics: resource.ProvideIndexMetrics(prometheus.NewRegistry()), VectorMetrics: resource.ProvideVectorMetrics(prometheus.NewRegistry()),
	})
	require.NoError(t, err)
	for _, limit := range []int64{1, 20, 50} {
		response, err := server.HybridSearch(ctx, &resourcepb.HybridSearchRequest{Key: key, Query: "ExampleCo | Sg | Stage | Api 4", Limit: limit, SkipRerank: true})
		require.NoError(t, err)
		require.NotEmpty(t, response.Results)
		require.Equal(t, "exact", response.Results[0].Key.Name)
		if limit > 1 {
			first := map[string]bool{response.Results[1].Key.Name: true, response.Results[2].Key.Name: true}
			require.Equal(t, map[string]bool{"phrase-prefix": true, "phrase-middle": true}, first)
		}
	}
	for name, title := range map[string]string{
		"fox-exact": "Big fat fox", "fox-prefix": "Big fat fox jumps", "fox-middle": "The big fat fox jumps",
		"fox-split": "Big very fat fox", "fox-reordered": "Fat big fox", "fox-left-boundary": "Abig fat fox", "fox-right-boundary": "Big fat foxes",
	} {
		add(name, title)
	}
	fox, err := server.HybridSearch(ctx, &resourcepb.HybridSearchRequest{Key: key, Query: "big fat fox", Limit: 20, SemanticQuery: "an unrelated semantic phrase", SkipRerank: true})
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(fox.Results), 3)
	require.Equal(t, "fox-exact", fox.Results[0].Key.Name)
	require.ElementsMatch(t, []string{"fox-prefix", "fox-middle"}, []string{fox.Results[1].Key.Name, fox.Results[2].Key.Name})
	for name, title := range map[string]string{
		"punct-exact": "Café [a*b?]", "punct-middle": "Overview: Café [a*b?] details",
		"punct-left-boundary": "XCafé [a*b?]", "punct-right-boundary": "Café [a*b?]\u0301",
		"stopword-exact": "The fox", "stopword-middle": "Guide: the fox jumps", "stopword-missing": "Fox jumps",
	} {
		add(name, title)
	}
	punct, err := server.HybridSearch(ctx, &resourcepb.HybridSearchRequest{Key: key, Query: "café [a*b?]", Limit: 20, SkipRerank: true})
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(punct.Results), 2)
	require.Equal(t, "punct-exact", punct.Results[0].Key.Name)
	require.Equal(t, "punct-middle", punct.Results[1].Key.Name)
	stopword, err := server.HybridSearch(ctx, &resourcepb.HybridSearchRequest{Key: key, Query: "the fox", Limit: 20, SkipRerank: true})
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(stopword.Results), 2)
	require.Equal(t, "stopword-exact", stopword.Results[0].Key.Name)
	require.Equal(t, "stopword-middle", stopword.Results[1].Key.Name)
	for _, tc := range []struct {
		name         string
		fail         bool
		minRelevance string
		wantFirst    string
	}{
		{name: "successful reranking still puts exact title first", wantFirst: "exact"},
		{name: "explicit relevance threshold removes exact title", minRelevance: "high", wantFirst: "phrase-middle"},
		{name: "failed reranking retains title priority", fail: true, wantFirst: "exact"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scorer := &literalTitleScorer{fail: tc.fail}
			rerankingServer, err := resource.NewUninitializedSearchServer(resource.ResourceServerOptions{
				Backend:      resource.UnimplementedStorageBackend{},
				Search:       resource.SearchOptions{Backend: backend, Resources: &resource.TestDocumentBuilderSupplier{GroupsResources: map[string]string{key.Group: key.Resource}}},
				AccessClient: authlib.FixedAccessClient(true), Reranker: &rerank.Reranker{Scorer: scorer, Model: "test/model", Thresholds: rerank.RelevanceThresholds{High: 0.5}},
				IndexMetrics: resource.ProvideIndexMetrics(prometheus.NewRegistry()), VectorMetrics: resource.ProvideVectorMetrics(prometheus.NewRegistry()),
			})
			require.NoError(t, err)
			response, err := rerankingServer.HybridSearch(ctx, &resourcepb.HybridSearchRequest{Key: key, Query: "ExampleCo | Sg | Stage | Api 4", Limit: 20, MinRelevance: tc.minRelevance})
			require.NoError(t, err)
			require.NotEmpty(t, response.Results)
			require.Equal(t, tc.wantFirst, response.Results[0].Key.Name)
			require.Equal(t, "ExampleCo | Sg | Stage | Api 4", scorer.query)
			if !tc.fail && tc.minRelevance == "" {
				require.Less(t, response.Results[0].Score, response.Results[1].Score)
			}
		})
	}
	add("allowed-phrase", "Guide: ExampleCo | Sg | Stage | Api 4", "allowed")
	add("denied-exact", "ExampleCo | Sg | Stage | Api 4", "denied")
	restrictedServer, err := resource.NewUninitializedSearchServer(resource.ResourceServerOptions{
		Backend:      resource.UnimplementedStorageBackend{},
		Search:       resource.SearchOptions{Backend: backend, Resources: &resource.TestDocumentBuilderSupplier{GroupsResources: map[string]string{key.Group: key.Resource}}},
		AccessClient: &testAccessClient{allowedFolders: map[string]bool{"allowed": true}},
		IndexMetrics: resource.ProvideIndexMetrics(prometheus.NewRegistry()), VectorMetrics: resource.ProvideVectorMetrics(prometheus.NewRegistry()),
	})
	require.NoError(t, err)
	restricted, err := restrictedServer.HybridSearch(ctx, &resourcepb.HybridSearchRequest{Key: key, Query: "ExampleCo | Sg | Stage | Api 4", Limit: 1, SkipRerank: true})
	require.NoError(t, err)
	require.Len(t, restricted.Results, 1)
	require.Equal(t, "allowed-phrase", restricted.Results[0].Key.Name)
}

func TestHybridSearchBleveTitleLookupSkipsStopwordsAndBoundsCommonTerms(t *testing.T) {
	key := &resourcepb.ResourceKey{Namespace: "ns", Group: "dashboard.grafana.app", Resource: "dashboards"}
	backend, err := search.NewBleveBackend(search.BleveOptions{Root: t.TempDir(), FileThreshold: threshold,
		PostRankAuthz: search.PostRankAuthzConfig{OverFetchFactor: 1, MaxWindow: 3, MaxCandidates: 3}}, nil)
	require.NoError(t, err)
	t.Cleanup(backend.Stop)
	ctx := authlib.WithAuthInfo(t.Context(), &identity.StaticRequester{Type: authlib.TypeUser, UserID: 1, Namespace: key.Namespace})
	index, err := backend.BuildIndex(ctx, resource.NamespacedResource{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource}, 52, "test", noop, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)
	for i := range 50 {
		name := fmt.Sprintf("false-%02d", i)
		require.NoError(t, index.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{{Action: resource.ActionIndex, Doc: &resource.IndexableDocument{
			Key: &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: name}, Name: name, Title: "common widely term", Folder: "denied",
		}}}}))
	}
	require.NoError(t, index.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{{Action: resource.ActionIndex, Doc: &resource.IndexableDocument{
		Key: &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: "ordinary"}, Name: "ordinary", Title: "common x term", Folder: "allowed",
	}}}}))
	require.NoError(t, index.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{{Action: resource.ActionIndex, Doc: &resource.IndexableDocument{
		Key: &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: "verified"}, Name: "verified", Title: "common term", Folder: "allowed",
	}}}}))
	lookup := index.(interface {
		SearchHybridTitleCandidates(context.Context, authlib.AccessClient, *resourcepb.ResourceSearchRequest, *resource.SearchIndexes, *resource.SearchStats) ([]*resourcepb.ResourceSearchResponse, error)
	})
	access := &countingAccessClient{allowedFolders: map[string]bool{"allowed": true}}
	request := &resourcepb.ResourceSearchRequest{Options: &resourcepb.ListOptions{Key: key}, Query: "the and", Limit: 2,
		Fields: []string{resource.SEARCH_FIELD_TITLE, resource.SEARCH_FIELD_FOLDER}, ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES}
	stopword, err := lookup.SearchHybridTitleCandidates(ctx, access, request, nil, resource.NewSearchStats("test"))
	require.NoError(t, err)
	require.Len(t, stopword, 1, "a query with no indexed terms needs only exact-title lookup")
	require.Zero(t, access.checked)
	request.Query = "common term"
	common, err := lookup.SearchHybridTitleCandidates(ctx, access, request, nil, resource.NewSearchStats("test"))
	require.NoError(t, err)
	require.Len(t, common, 2)
	require.Len(t, common[0].Rows, 1)
	require.Equal(t, "verified", common[0].Rows[0].Key.Name)
	require.LessOrEqual(t, access.checked, 4)
	server, err := resource.NewUninitializedSearchServer(resource.ResourceServerOptions{
		Backend:      resource.UnimplementedStorageBackend{},
		Search:       resource.SearchOptions{Backend: backend, Resources: &resource.TestDocumentBuilderSupplier{GroupsResources: map[string]string{key.Group: key.Resource}}},
		AccessClient: access, IndexMetrics: resource.ProvideIndexMetrics(prometheus.NewRegistry()), VectorMetrics: resource.ProvideVectorMetrics(prometheus.NewRegistry()),
	})
	require.NoError(t, err)
	response, err := server.HybridSearch(ctx, &resourcepb.HybridSearchRequest{Key: key, Query: "common term", Limit: 2, SkipRerank: true})
	require.NoError(t, err)
	require.Len(t, response.Results, 2)
	require.Equal(t, "verified", response.Results[0].Key.Name)
	require.Equal(t, "ordinary", response.Results[1].Key.Name)
}

func TestHybridSearchBleveTitleLookupSharesFiltersAndRevalidation(t *testing.T) {
	key := &resourcepb.ResourceKey{Namespace: "ns", Group: "dashboard.grafana.app", Resource: "dashboards"}
	gvr := schema.GroupVersionResource{Group: key.Group, Resource: key.Resource, Version: "v1"}
	provider := resource.NewMapProvider(map[schema.GroupVersionResource][]resource.SearchFieldDefinition{gvr: {{Name: "ds_types", Type: resource.SearchFieldTypeString, Array: true, Capabilities: []resource.SearchCapability{resource.SearchCapabilityFilter}}}}, nil)
	fields := resource.NewSearchFieldsRegistry(nil, nil, map[resource.LowerGroupResource]resource.SearchFieldsProvider{resource.NewLowerGroupResource(key.Group, key.Resource): provider})
	backend, err := search.NewBleveBackend(search.BleveOptions{Root: t.TempDir(), FileThreshold: threshold, SearchFields: fields}, nil)
	require.NoError(t, err)
	t.Cleanup(backend.Stop)
	ctx := authlib.WithAuthInfo(t.Context(), &identity.StaticRequester{Type: authlib.TypeUser, UserID: 1, Namespace: key.Namespace})
	index, err := backend.BuildIndex(ctx, resource.NamespacedResource{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource}, 2, "test", noop, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)
	put := func(name, folder, datasource, dsType string, draft bool) {
		t.Helper()
		labels := map[string]string{}
		if draft {
			labels[utils.LabelKeyLifecycle] = utils.LifecycleDraft
		}
		require.NoError(t, index.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{{Action: resource.ActionIndex, Doc: &resource.IndexableDocument{
			Key: &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: name}, Name: name, Title: "big fat fox", Folder: folder,
			References: resource.ResourceReferences{{Kind: "DataSource", Name: datasource}}, Fields: map[string]any{"ds_types": []string{dsType}}, Labels: labels,
		}}}}))
	}
	put("good", "allowed", "ds-a", "prometheus", false)
	put("wrong", "denied", "ds-b", "loki", true)
	lookup := index.(interface {
		SearchHybridTitleCandidates(context.Context, authlib.AccessClient, *resourcepb.ResourceSearchRequest, *resource.SearchIndexes, *resource.SearchStats) ([]*resourcepb.ResourceSearchResponse, error)
	})
	for _, tc := range []struct {
		name           string
		fields, labels []*resourcepb.Requirement
	}{
		{name: "uid", fields: []*resourcepb.Requirement{{Key: resource.SEARCH_FIELD_NAME, Operator: "in", Values: []string{"good"}}}},
		{name: "folder", fields: []*resourcepb.Requirement{{Key: resource.SEARCH_FIELD_FOLDER, Operator: "in", Values: []string{"allowed"}}}},
		{name: "datasource", fields: []*resourcepb.Requirement{{Key: "reference.DataSource", Operator: "in", Values: []string{"ds-a"}}}},
		{name: "language", fields: []*resourcepb.Requirement{{Key: "fields.ds_types", Operator: "in", Values: []string{"prometheus"}}}},
		{name: "lifecycle", labels: []*resourcepb.Requirement{{Key: utils.LabelKeyLifecycle, Operator: "notin", Values: []string{utils.LifecycleDraft}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := &resourcepb.ResourceSearchRequest{Options: &resourcepb.ListOptions{Key: key, Fields: tc.fields, Labels: tc.labels}, Query: "big fat fox", Limit: 10,
				Fields: []string{resource.SEARCH_FIELD_TITLE}, ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES}
			responses, err := lookup.SearchHybridTitleCandidates(ctx, authlib.FixedAccessClient(true), request, nil, resource.NewSearchStats("test"))
			require.NoError(t, err)
			for _, response := range responses {
				require.Len(t, response.Rows, 1)
				require.Equal(t, "good", response.Rows[0].Key.Name)
			}
		})
	}
	access := &changingAccessClient{countingAccessClient: countingAccessClient{allowedFolders: map[string]bool{"allowed": true}}}
	access.change = func() { put("good", "denied", "ds-a", "prometheus", false) }
	request := &resourcepb.ResourceSearchRequest{Options: &resourcepb.ListOptions{Key: key}, Query: "big fat fox", Limit: 1,
		Fields: []string{resource.SEARCH_FIELD_TITLE}, ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES}
	responses, err := lookup.SearchHybridTitleCandidates(ctx, access, request, nil, resource.NewSearchStats("test"))
	require.NoError(t, err)
	for _, response := range responses {
		require.Empty(t, response.Rows)
	}
}

type literalTitleScorer struct {
	query string
	fail  bool
}

func (s *literalTitleScorer) Score(_ context.Context, query string, texts []string) ([]float64, error) {
	s.query = query
	if s.fail {
		return nil, errors.New("provider unavailable")
	}
	scores := make([]float64, len(texts))
	for i, text := range texts {
		scores[i] = 0.9
		if strings.EqualFold(text, "ExampleCo | Sg | Stage | Api 4") {
			scores[i] = 0.1
		}
	}
	return scores, nil
}

func TestHybridSearchBleveTextFieldsFollowIndexRebuild(t *testing.T) {
	key := &resourcepb.ResourceKey{Namespace: "ns", Group: "dashboard.grafana.app", Resource: "dashboards"}
	namespacedResource := resource.NamespacedResource{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource}
	gvr := schema.GroupVersionResource{Group: key.Group, Resource: key.Resource, Version: "v1"}
	kind := resource.NewLowerGroupResource(key.Group, key.Resource)
	panelTitle := resource.SearchFieldDefinition{
		Name: "panel_title", Type: resource.SearchFieldTypeString,
		Capabilities: []resource.SearchCapability{resource.SearchCapabilityText, resource.SearchCapabilityRetrieve},
	}
	summary := resource.SearchFieldDefinition{
		Name: "summary", Type: resource.SearchFieldTypeString,
		Capabilities: []resource.SearchCapability{resource.SearchCapabilityText, resource.SearchCapabilityRetrieve},
	}
	providerA := resource.NewMapProvider(map[schema.GroupVersionResource][]resource.SearchFieldDefinition{gvr: {panelTitle}}, nil)
	providerB := resource.NewMapProvider(map[schema.GroupVersionResource][]resource.SearchFieldDefinition{gvr: {panelTitle, summary}}, nil)
	fields := resource.NewSearchFieldsRegistry(nil, nil, nil)
	backend, err := search.NewBleveBackend(search.BleveOptions{
		Root: t.TempDir(), FileThreshold: threshold, SearchFields: fields,
	}, nil)
	require.NoError(t, err)
	t.Cleanup(backend.Stop)
	ctx := authlib.WithAuthInfo(t.Context(), &identity.StaticRequester{
		Type: authlib.TypeUser, UserID: 1, Namespace: key.Namespace,
	})
	items := make([]*resource.BulkIndexItem, 0, 3)
	for _, doc := range []*resource.IndexableDocument{
		{Name: "title", Title: "Database overview", Fields: map[string]any{"summary": "Recovery guidance"}},
		{Name: "panel", Title: "Operations", Fields: map[string]any{"panel_title": "Database connections"}},
		{Name: "summary", Title: "Observability", Fields: map[string]any{"summary": "Database recovery"}},
	} {
		doc.Key = &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: doc.Name}
		items = append(items, &resource.BulkIndexItem{Action: resource.ActionIndex, Doc: doc})
	}
	scorer := &hybridTextScorer{}
	server, err := resource.NewUninitializedSearchServer(resource.ResourceServerOptions{
		Backend: resource.UnimplementedStorageBackend{},
		Search: resource.SearchOptions{
			Backend: backend, SearchFields: fields,
			Resources: &resource.TestDocumentBuilderSupplier{GroupsResources: map[string]string{key.Group: key.Resource}},
		},
		AccessClient:  authlib.FixedAccessClient(true),
		Reranker:      &rerank.Reranker{Scorer: scorer, Model: "test/model"},
		IndexMetrics:  resource.ProvideIndexMetrics(prometheus.NewRegistry()),
		VectorMetrics: resource.ProvideVectorMetrics(prometheus.NewRegistry()),
	})
	require.NoError(t, err)
	wantA := map[string]string{"title": "Database overview", "panel": "Operations\nDatabase connections"}
	wantB := map[string]string{
		"title": "Database overview\nRecovery guidance", "panel": "Operations\nDatabase connections", "summary": "Observability\nDatabase recovery",
	}
	for _, tc := range []struct {
		name        string
		provider    resource.SearchFieldsProvider
		rebuild     bool
		wantTexts   map[string]string
		wantSummary bool
	}{
		{name: "initial index", provider: providerA, rebuild: true, wantTexts: wantA},
		{name: "added field before rebuild", provider: providerB, wantTexts: wantA},
		{name: "added field after rebuild", provider: providerB, rebuild: true, wantTexts: wantB, wantSummary: true},
		{name: "removed fields before rebuild", wantTexts: wantB, wantSummary: true},
		{name: "no manifest fields after rebuild", rebuild: true, wantTexts: map[string]string{"title": "Database overview"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var providers map[resource.LowerGroupResource]resource.SearchFieldsProvider
			if tc.provider != nil {
				providers = map[resource.LowerGroupResource]resource.SearchFieldsProvider{kind: tc.provider}
			}
			fields.Replace(nil, nil, providers)
			if tc.rebuild {
				_, err := backend.BuildIndex(ctx, namespacedResource, int64(len(items)), "test", func(index resource.ResourceIndex) (int64, error) {
					return 1, index.BulkIndex(&resource.BulkIndexRequest{Items: items})
				}, nil, true, time.Time{}, 0, resource.BuildIndexOptions{})
				require.NoError(t, err)
			}
			scorer.texts = nil
			response, err := server.HybridSearch(ctx, &resourcepb.HybridSearchRequest{Key: key, Query: "database"})
			require.NoError(t, err)
			require.Len(t, response.Results, len(tc.wantTexts))
			for _, result := range response.Results {
				require.Contains(t, tc.wantTexts, result.Key.Name)
				if result.Key.Name == "title" && tc.wantSummary {
					require.Equal(t, "Recovery guidance", result.Lexical["summary"].GetStringValue())
				} else if !tc.wantSummary {
					require.NotContains(t, result.Lexical, "summary")
				}
			}
			wantTexts := make([]string, 0, len(tc.wantTexts))
			for _, text := range tc.wantTexts {
				wantTexts = append(wantTexts, text)
			}
			require.ElementsMatch(t, wantTexts, scorer.texts)
		})
	}
}

type hybridTextScorer struct {
	query string
	texts []string
}

func (s *hybridTextScorer) Score(_ context.Context, query string, texts []string) ([]float64, error) {
	s.query, s.texts = query, texts
	scores := make([]float64, len(texts))
	for i := range scores {
		scores[i] = 0.5
	}
	return scores, nil
}
