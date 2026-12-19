package elasticsearch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search/enginepb"
	"github.com/grafana/grafana/pkg/storage/unified/search/enginequery"
	"github.com/grafana/grafana/pkg/storage/unified/search/grpcbackend"
)

func TestElasticsearchIndexThroughAdapter(t *testing.T) {
	endpoint := strings.TrimRight(os.Getenv("ELASTICSEARCH_TEST_URL"), "/")
	if endpoint == "" {
		t.Skip("ELASTICSEARCH_TEST_URL must point to a disposable Elasticsearch instance")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	key := &resourcepb.ResourceKey{Namespace: "default", Group: "dashboard.grafana.app", Resource: "dashboards", Name: "built"}
	indexKey := resource.NamespacedResource{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource}
	const revision = "test-schema"
	generation := fmt.Sprintf("QUERY-TEST-%d", time.Now().UnixNano())
	scope := &enginepb.IndexScope{Namespace: key.Namespace, Indexes: []*enginepb.IndexReference{{Group: key.Group, Resource: key.Resource, Generation: generation, SchemaRevision: revision}}}
	provider := resource.NewMapProvider(map[schema.GroupVersionResource][]resource.SearchFieldDefinition{
		{Group: key.Group, Version: "v1", Resource: key.Resource}: {
			{Name: "views", Path: "spec.views", Type: resource.SearchFieldTypeInt64, Capabilities: []resource.SearchCapability{resource.SearchCapabilityRetrieve}},
			{Name: "summary", Path: "spec.summary", Type: resource.SearchFieldTypeString, Capabilities: []resource.SearchCapability{resource.SearchCapabilityText, resource.SearchCapabilityPartial}},
		},
	}, nil)
	opts := ElasticsearchAdapterOptions{Endpoint: endpoint, Key: indexKey, SchemaRevision: revision, Fields: provider}
	client := startTestAdapter(t, opts)
	gr := resource.NewLowerGroupResource(key.Group, key.Resource)
	builder := resource.StandardDocumentBuilder(resource.NewSearchFieldsRegistry(nil, nil, map[resource.LowerGroupResource]resource.SearchFieldsProvider{gr: provider}))
	defs, err := resource.SearchableFieldsFromProvider(provider, key.Group, key.Resource)
	require.NoError(t, err)
	writer := grpcbackend.IndexWriter{Client: client, Scope: scope, Definitions: defs}
	id := resource.SearchID(key)
	build := func(title, release string, rv int64) *resource.BulkIndexItem {
		t.Helper()
		payload := fmt.Appendf(nil, `{"apiVersion":"dashboard.grafana.app/v1","kind":"Dashboard","metadata":{"name":"built","namespace":"default","labels":{"team":"search","team.name":"backend","grafana.app/team":"storage","release":%q}},"spec":{"title":%q,"views":%d}}`, release, title, rv)
		doc, err := builder.BuildDocument(ctx, key, rv, payload)
		require.NoError(t, err)
		return &resource.BulkIndexItem{Action: resource.ActionIndex, Doc: doc}
	}
	write := func(item *resource.BulkIndexItem) error {
		t.Helper()
		batches, err := writer.PrepareBatches([]*resource.BulkIndexItem{item})
		require.NoError(t, err)
		require.Len(t, batches, 1)
		_, err = client.WriteDocuments(ctx, batches[0])
		return err
	}
	query := func(text string) *grpcbackend.QueryBackend {
		return &grpcbackend.QueryBackend{Client: client, Scope: scope, Query: &enginepb.QuerySpec{
			Text: text, DocumentScope: &enginepb.DocumentScope{State: enginepb.DocumentState_DOCUMENT_STATE_LIVE},
		}}
	}
	find := func(text string) []*enginequery.Hit {
		t.Helper()
		result, err := query(text).Search(ctx, enginequery.Request{Size: 2, Fields: []string{"title", "views", "labels.team", "labels.team.name", "labels.grafana.app/team", "labels.release", "labels.missing"}})
		require.NoError(t, err)
		return result.Hits
	}

	const rv int64 = 1800000000000000001
	initial := build("Initial dashboard", "2026-01-01", rv)
	initial.Doc.Source = &utils.SourceProperties{Path: "dashboards/test.json", Checksum: "commit-a"}
	require.Equal(t, codes.FailedPrecondition, status.Code(write(initial)))
	_, err = client.EnsureIndex(ctx, &enginepb.EnsureIndexRequest{IndexScope: scope, RequireNew: true})
	require.NoError(t, err)
	cleanTestGeneration(t, opts, scope)
	_, err = client.EnsureIndex(ctx, &enginepb.EnsureIndexRequest{IndexScope: scope})
	require.NoError(t, err)
	_, err = client.EnsureIndex(ctx, &enginepb.EnsureIndexRequest{IndexScope: scope, RequireNew: true})
	require.Equal(t, codes.AlreadyExists, status.Code(err))
	require.Empty(t, find("Initial"))

	require.NoError(t, write(initial))

	candidates, err := client.SearchCandidates(ctx, &enginepb.SearchCandidatesRequest{
		IndexScope: scope, Query: query("Initial").Query, WindowSize: 1,
	})
	require.NoError(t, err)
	require.Len(t, candidates.Hits, 1)
	require.NotNil(t, candidates.Hits[0].ResourceVersion)
	require.Equal(t, rv, candidates.Hits[0].GetResourceVersion())
	require.Empty(t, candidates.Fields)
	require.Empty(t, candidates.Hits[0].Values)

	trash := query("")
	trash.Query.DocumentScope.State = enginepb.DocumentState_DOCUMENT_STATE_TRASH
	_, err = trash.Search(ctx, enginequery.Request{Size: 1})
	require.Equal(t, codes.Unimplemented, status.Code(err))
	_, err = trash.Lookup(ctx, enginequery.LookupRequest{IDs: []string{id}})
	require.Equal(t, codes.Unimplemented, status.Code(err))

	bySource := query("")
	bySource.Query.Requirements = []*enginepb.Requirement{
		{Key: resource.SEARCH_FIELD_SOURCE_PATH, Operator: enginepb.SelectorOperator_SELECTOR_OPERATOR_EXACT_EQUALS, Values: []string{"dashboards/test.json"}},
		{Key: resource.SEARCH_FIELD_SOURCE_CHECKSUM, Operator: enginepb.SelectorOperator_SELECTOR_OPERATOR_EXACT_EQUALS, Values: []string{"commit-a"}},
	}
	matchingSource, err := bySource.Search(ctx, enginequery.Request{Size: 1})
	require.NoError(t, err)
	require.Len(t, matchingSource.Hits, 1)
	require.Equal(t, id, matchingSource.Hits[0].ID)
	bySource.Query.Requirements[1].Values = []string{"commit-b"}
	matchingSource, err = bySource.Search(ctx, enginequery.Request{Size: 1})
	require.NoError(t, err)
	require.Empty(t, matchingSource.Hits)

	hits := find("Initial")
	require.Len(t, hits, 1)
	require.Equal(t, id, hits[0].ID)
	require.Equal(t, "Initial dashboard", hits[0].Fields["title"])
	require.Equal(t, rv, hits[0].Fields["views"])
	require.Equal(t, "search", hits[0].Fields["labels.team"])
	require.Equal(t, "backend", hits[0].Fields["labels.team.name"])
	require.Equal(t, "storage", hits[0].Fields["labels.grafana.app/team"])
	require.Equal(t, "2026-01-01", hits[0].Fields["labels.release"])
	require.NotContains(t, hits[0].Fields, "labels.missing")
	metadata, err := query("Initial").ReadAuthzMetadata(ctx, []string{id})
	require.NoError(t, err)
	require.Contains(t, metadata.Values, id)
	require.Empty(t, metadata.Values[id].Folder)
	lookup := enginequery.LookupRequest{IDs: []string{id}, Fields: []string{"views", "labels.team", "labels.grafana.app/team", "labels.missing"}}
	loaded, err := query("Initial").Lookup(ctx, lookup)
	require.NoError(t, err)
	require.Len(t, loaded.Hits, 1)
	require.Equal(t, "", loaded.Hits[0].Fields[resource.SEARCH_FIELD_FOLDER])
	require.Equal(t, "search", loaded.Hits[0].Fields["labels.team"])
	require.Equal(t, "storage", loaded.Hits[0].Fields["labels.grafana.app/team"])
	require.NotContains(t, loaded.Hits[0].Fields, "labels.missing")
	require.Equal(t, hits[0].StableSortKey, loaded.Hits[0].StableSortKey)
	_, err = query("Renamed").Search(ctx, enginequery.Request{Size: 1, SearchAfter: hits[0].Cursor})
	require.Equal(t, codes.InvalidArgument, status.Code(err), "cursor must not be reused with a different query")

	wrongGeneration := query("Initial")
	wrongGeneration.Scope = proto.CloneOf(scope)
	wrongGeneration.Scope.Indexes[0].Generation += "-not-created"
	_, err = wrongGeneration.Search(ctx, enginequery.Request{Size: 1, SearchAfter: hits[0].Cursor})
	require.Equal(t, codes.InvalidArgument, status.Code(err), "cursor must not cross generations")
	_, err = wrongGeneration.Search(ctx, enginequery.Request{Size: 1})
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	_, err = wrongGeneration.ReadAuthzMetadata(ctx, []string{id})
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	_, err = wrongGeneration.Lookup(ctx, lookup)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	deletion := &enginepb.DocumentWrite{Key: key, Action: &enginepb.DocumentWrite_Delete{Delete: &emptypb.Empty{}}}
	_, err = client.WriteDocuments(ctx, &enginepb.WriteDocumentsRequest{IndexScope: wrongGeneration.Scope, Writes: []*enginepb.DocumentWrite{deletion}})
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	_, err = client.WriteDocuments(ctx, &enginepb.WriteDocumentsRequest{IndexScope: wrongGeneration.Scope})
	require.Equal(t, codes.FailedPrecondition, status.Code(err), "empty writes must still verify the generation")
	_, err = client.WriteDocuments(ctx, &enginepb.WriteDocumentsRequest{IndexScope: scope})
	require.NoError(t, err)
	wrongTenant := proto.CloneOf(scope)
	wrongTenant.Namespace = "another-tenant"
	_, err = client.EnsureIndex(ctx, &enginepb.EnsureIndexRequest{IndexScope: wrongTenant, RequireNew: true})
	require.Equal(t, codes.PermissionDenied, status.Code(err))

	wrong := proto.CloneOf(key)
	wrong.Namespace = "another-tenant"
	_, err = client.WriteDocuments(ctx, &enginepb.WriteDocumentsRequest{IndexScope: scope, Writes: []*enginepb.DocumentWrite{
		{Key: key, Action: &enginepb.DocumentWrite_Delete{Delete: &emptypb.Empty{}}},
		{Key: wrong, Action: &enginepb.DocumentWrite_Delete{Delete: &emptypb.Empty{}}},
	}})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	require.Len(t, find("Initial"), 1, "invalid batch must not write the valid first item")

	require.NoError(t, write(build("Renamed dashboard", "nightly", rv+1)))
	require.Empty(t, find("Initial"))
	loaded, err = query("Initial").Lookup(ctx, lookup)
	require.NoError(t, err)
	require.Empty(t, loaded.Hits, "scoped reads must recheck membership")
	hits = find("Renamed")
	require.Len(t, hits, 1)
	require.Equal(t, id, hits[0].ID)
	require.Equal(t, rv+1, hits[0].Fields["views"])
	require.Equal(t, "nightly", hits[0].Fields["labels.release"])
	filtered := query("Renamed")
	filtered.Query.Requirements = []*enginepb.Requirement{
		{Key: "labels.team", Operator: enginepb.SelectorOperator_SELECTOR_OPERATOR_EQUALS, Values: []string{"search"}},
		{Key: "labels.team.name", Operator: enginepb.SelectorOperator_SELECTOR_OPERATOR_EQUALS, Values: []string{"backend"}},
		{Key: "labels.release", Operator: enginepb.SelectorOperator_SELECTOR_OPERATOR_EQUALS, Values: []string{"nightly"}},
	}
	matches, err := filtered.Search(ctx, enginequery.Request{Size: 1})
	require.NoError(t, err)
	require.Len(t, matches.Hits, 1)
	require.Equal(t, id, matches.Hits[0].ID)

	deleteItem := &resource.BulkIndexItem{Action: resource.ActionDelete, Key: key}
	require.NoError(t, write(deleteItem))
	require.NoError(t, write(deleteItem), "already-deleted document is a no-op")
	require.Empty(t, find("Renamed"))

	t.Run("partial search requires a substring", func(t *testing.T) {
		for _, name := range []string{"Database Overview", "DataBaseOps", "Metadata"} {
			item := build(name, "nightly", rv+2)
			item.Doc.Key = proto.CloneOf(key)
			item.Doc.Key.Name = strings.ToLower(strings.ReplaceAll(name, " ", "-"))
			item.Doc.Fields["summary"] = name
			require.NoError(t, write(item))
		}
		wildcard := query("*BASEO*")
		wildcard.Query.QueryFields = []*enginepb.QueryField{{Name: "summary", Boost: 1}}
		res, err := wildcard.Search(t.Context(), enginequery.Request{Size: 10, Fields: []string{"title"}})
		require.NoError(t, err)
		require.Len(t, res.Hits, 1)
		require.Equal(t, "DataBaseOps", res.Hits[0].Fields["title"])

		cases := map[string]*grpcbackend.QueryBackend{
			"title text":       query("DATABASE"),
			"title filter":     query(""),
			"app field text":   query("DATABASE"),
			"app short prefix": query("DA"),
		}
		cases["title filter"].Query.Requirements = []*enginepb.Requirement{{Key: "title", Operator: enginepb.SelectorOperator_SELECTOR_OPERATOR_EQUALS, Values: []string{"database"}}}
		for _, name := range []string{"app field text", "app short prefix"} {
			cases[name].Query.QueryFields = []*enginepb.QueryField{{Name: "summary", Boost: 1}}
		}
		for name, backend := range cases {
			t.Run(name, func(t *testing.T) {
				res, err := backend.Search(t.Context(), enginequery.Request{Size: 10, Fields: []string{"title"}})
				require.NoError(t, err)
				titles := make([]any, 0, len(res.Hits))
				for _, hit := range res.Hits {
					titles = append(titles, hit.Fields["title"])
				}
				require.ElementsMatch(t, []any{"Database Overview", "DataBaseOps"}, titles)
			})
		}
	})
}

func TestElasticsearchIndexGenerationScope(t *testing.T) {
	opts := ElasticsearchAdapterOptions{
		Endpoint:       "http://127.0.0.1:9200",
		Key:            resource.NamespacedResource{Namespace: "default", Group: "dashboard.grafana.app", Resource: "dashboards"},
		SchemaRevision: "test-schema", Fields: resource.NewMapProvider(nil, nil),
	}
	adapter, err := newElasticsearchAdapter(opts)
	require.NoError(t, err)
	scope := generationScope(opts, "generation-a")
	target, err := adapter.indexForScope(scope)
	require.NoError(t, err)
	require.Equal(t, "grafana-default_dashboard.grafana.app_dashboards_generation-a", target.name)
	require.Equal(t, "generation-a", target.generation)

	legacy := proto.CloneOf(scope)
	legacy.RequiredFeatures = nil
	legacyTarget, err := adapter.indexForScope(legacy)
	require.NoError(t, err)
	require.Equal(t, target, legacyTarget)
	other := proto.CloneOf(scope)
	other.RequiredFeatures = append(other.RequiredFeatures, "unknown")
	_, err = adapter.indexForScope(other)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	other = proto.CloneOf(scope)
	other.Indexes[0].Generation = ""
	_, err = adapter.indexForScope(other)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	other = proto.CloneOf(scope)
	other.Namespace = "another-tenant"
	_, err = adapter.indexForScope(other)
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	otherOpts := opts
	otherOpts.Key.Namespace = other.Namespace
	otherAdapter, err := newElasticsearchAdapter(otherOpts)
	require.NoError(t, err)
	otherTarget, err := otherAdapter.indexForScope(other)
	require.NoError(t, err)
	require.Equal(t, "grafana-another-tenant_dashboard.grafana.app_dashboards_generation-a", otherTarget.name)
}

func TestElasticsearchGenerationIndexName(t *testing.T) {
	const prefix = "grafana-default_dashboard.grafana.app_dashboards_"
	ref := &enginepb.IndexReference{Group: "dashboard.grafana.app", Resource: "dashboards", Generation: "build"}
	literal, err := generationIndexName("default", ref)
	require.NoError(t, err)
	require.Equal(t, prefix+"build", literal)
	ref.Generation = "BUILD"
	encoded, err := generationIndexName("default", ref)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(encoded, prefix+"."))
	require.NotEqual(t, literal, encoded)
	ref.Generation = strings.Repeat("a", 255-len(prefix))
	name, err := generationIndexName("default", ref)
	require.NoError(t, err)
	require.Len(t, name, 255)
	ref.Generation += "a"
	_, err = generationIndexName("default", ref)
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	ref.Generation = strings.Repeat("A", (255-len(prefix)-1)*5/8)
	name, err = generationIndexName("default", ref)
	require.NoError(t, err)
	require.LessOrEqual(t, len(name), 255)
	ref.Generation += "A"
	_, err = generationIndexName("default", ref)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestElasticsearchSeparateGenerationsAcrossAdapters(t *testing.T) {
	endpoint := strings.TrimRight(os.Getenv("ELASTICSEARCH_TEST_URL"), "/")
	if endpoint == "" {
		t.Skip("ELASTICSEARCH_TEST_URL must point to a disposable Elasticsearch instance")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	opts := ElasticsearchAdapterOptions{
		Endpoint:       endpoint,
		Key:            resource.NamespacedResource{Namespace: "default", Group: "dashboard.grafana.app", Resource: "dashboards"},
		SchemaRevision: "test-schema", Fields: resource.NewMapProvider(nil, nil),
	}
	writer, reader := startTestAdapter(t, opts), startTestAdapter(t, opts)
	generation := fmt.Sprintf("shared-test-%d", time.Now().UnixNano())
	old, replacement := generationScope(opts, generation+"-old"), generationScope(opts, generation+"-replacement")
	key := &resourcepb.ResourceKey{Namespace: opts.Key.Namespace, Group: opts.Key.Group, Resource: opts.Key.Resource, Name: "shared-name"}
	query := &enginepb.QuerySpec{DocumentScope: &enginepb.DocumentScope{State: enginepb.DocumentState_DOCUMENT_STATE_LIVE}}
	fields := []*enginepb.RequestedField{{Name: "title", ResponseKey: "title"}}

	ensure := func(scope *enginepb.IndexScope, title string, rv int64) {
		t.Helper()
		_, err := writer.EnsureIndex(ctx, &enginepb.EnsureIndexRequest{IndexScope: scope, RequireNew: true})
		require.NoError(t, err)
		cleanTestGeneration(t, opts, scope)
		_, err = writer.WriteDocuments(ctx, &enginepb.WriteDocumentsRequest{IndexScope: scope, Writes: []*enginepb.DocumentWrite{{
			Key: key, Action: &enginepb.DocumentWrite_Upsert{Upsert: &enginepb.SearchDocument{Title: title, ResourceVersion: rv}},
		}}})
		require.NoError(t, err)
	}
	find := func(scope *enginepb.IndexScope) *enginepb.SearchCandidatesResponse {
		t.Helper()
		resp, err := reader.SearchCandidates(ctx, &enginepb.SearchCandidatesRequest{IndexScope: scope, Query: query, WindowSize: 1, Fields: fields})
		require.NoError(t, err)
		return resp
	}
	checkReads := func(scope *enginepb.IndexScope, title string, rv int64) *enginepb.Cursor {
		t.Helper()
		result := find(scope)
		require.Len(t, result.Hits, 1)
		require.Equal(t, rv, result.Hits[0].GetResourceVersion())
		require.Len(t, result.Hits[0].Values, 1)
		require.Equal(t, []string{title}, result.Hits[0].Values[0].GetStringValues())
		for _, spec := range []*enginepb.QuerySpec{nil, query} {
			read, err := reader.ReadDocuments(ctx, &enginepb.ReadDocumentsRequest{IndexScope: scope, Keys: []*resourcepb.ResourceKey{key}, Fields: fields, Query: spec})
			require.NoError(t, err)
			require.Len(t, read.Hits, 1)
			require.Len(t, read.Hits[0].Values, 1)
			require.Equal(t, []string{title}, read.Hits[0].Values[0].GetStringValues())
		}
		return result.Hits[0].Cursor
	}

	ensure(old, "Old dashboard", 1)
	cursor := checkReads(old, "Old dashboard", 1)
	ensure(replacement, "Replacement dashboard", 2)
	checkReads(old, "Old dashboard", 1)
	checkReads(replacement, "Replacement dashboard", 2)
	_, err := reader.SearchCandidates(ctx, &enginepb.SearchCandidatesRequest{
		IndexScope: replacement, Query: query, WindowSize: 1,
		StartPosition: &enginepb.SearchCandidatesRequest_SearchAfter{SearchAfter: cursor},
	})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = writer.WriteDocuments(ctx, &enginepb.WriteDocumentsRequest{IndexScope: old, Writes: []*enginepb.DocumentWrite{{
		Key: key, Action: &enginepb.DocumentWrite_Delete{Delete: &emptypb.Empty{}},
	}}})
	require.NoError(t, err)
	require.Empty(t, find(old).Hits)
	checkReads(replacement, "Replacement dashboard", 2)
}

func TestElasticsearchTransportKeepsConfiguredOrigin(t *testing.T) {
	const path = "/index%2Dname/_search?allow_partial_search_results=false"
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		assert.Equal(t, path, r.RequestURI)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	opts, _ := documentRefsTestIndex(server.URL+"/", "test-generation")
	adapter, err := newElasticsearchAdapter(opts)
	require.NoError(t, err)
	t.Cleanup(adapter.backend.Client.CloseIdleConnections)
	for _, invalid := range []string{"relative/path", "//example.invalid/path", "https://example.invalid/path"} {
		require.ErrorContains(t, adapter.backend.JSON(t.Context(), http.MethodGet, invalid, nil, nil), "invalid Elasticsearch request path")
	}
	require.NoError(t, adapter.backend.JSON(t.Context(), http.MethodGet, path, nil, nil))
	fallback := &NativeBackend{Client: server.Client(), Endpoint: server.URL + "/not-an-origin"}
	require.ErrorContains(t, fallback.JSON(t.Context(), http.MethodGet, path, nil, nil), "expected an Elasticsearch HTTP(S) origin")
	fallback.Endpoint = server.URL
	require.NoError(t, fallback.JSON(t.Context(), http.MethodGet, path, nil, nil))
	require.EqualValues(t, 2, requests.Load())
}

func TestElasticsearchTransportRejectsCrossOriginRedirect(t *testing.T) {
	var otherRequests atomic.Int64
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		otherRequests.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(other.Close)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/other":
			http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
		case "/same":
			http.Redirect(w, r, "/ok", http.StatusTemporaryRedirect)
		case "/ok":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	backend := &NativeBackend{Client: server.Client(), Endpoint: server.URL}
	require.NoError(t, backend.Request(t.Context(), http.MethodPost, "/same", "text/plain", []byte("write"), nil))
	var redirected *HTTPError
	err := backend.Request(t.Context(), http.MethodPost, "/other", "text/plain", []byte("write"), nil)
	require.ErrorAs(t, err, &redirected)
	require.Equal(t, http.StatusTemporaryRedirect, redirected.Status)
	require.Zero(t, otherRequests.Load())
}

func TestElasticsearchTransportRedirectOriginPorts(t *testing.T) {
	for _, tc := range []struct {
		name, origin, destination string
		wantErr                   error
	}{
		{name: "HTTPS default port", origin: "https://search.example", destination: "https://search.example:443/index"},
		{name: "HTTP default port", origin: "http://SEARCH.example:80", destination: "http://search.example/index"},
		{name: "different port", origin: "https://search.example", destination: "https://search.example:9200/index", wantErr: http.ErrUseLastResponse},
		{name: "different scheme", origin: "https://search.example", destination: "http://search.example:443/index", wantErr: http.ErrUseLastResponse},
		{name: "different hostname", origin: "https://search.example", destination: "https://other.example:443/index", wantErr: http.ErrUseLastResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			origin, err := parseElasticsearchOrigin(tc.origin)
			require.NoError(t, err)
			destination, err := url.Parse(tc.destination)
			require.NoError(t, err)
			backend := &NativeBackend{Client: http.DefaultClient}
			client := backend.clientForOrigin(origin)
			require.ErrorIs(t, client.CheckRedirect(&http.Request{URL: destination}, []*http.Request{{URL: origin}}), tc.wantErr)
		})
	}
}

func TestElasticsearchDocumentRefsUseOneSnapshot(t *testing.T) {
	endpoint := strings.TrimRight(os.Getenv("ELASTICSEARCH_TEST_URL"), "/")
	if endpoint == "" {
		t.Skip("ELASTICSEARCH_TEST_URL must point to a disposable Elasticsearch instance")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	opts, scope := documentRefsTestIndex(endpoint, fmt.Sprintf("refs-%d", time.Now().UnixNano()))
	client := startTestAdapter(t, opts)
	_, err := client.EnsureIndex(ctx, &enginepb.EnsureIndexRequest{IndexScope: scope, RequireNew: true})
	require.NoError(t, err)
	cleanTestGeneration(t, opts, scope)
	request := &enginepb.ListDocumentRefsRequest{IndexScope: scope}
	read := func(req *enginepb.ListDocumentRefsRequest) enginepb.SearchEngine_ListDocumentRefsClient {
		t.Helper()
		stream, err := client.ListDocumentRefs(ctx, req)
		require.NoError(t, err)
		return stream
	}
	_, err = read(request).Recv()
	require.ErrorIs(t, err, io.EOF)

	wrongTenant := proto.CloneOf(request)
	wrongTenant.IndexScope.Namespace += "-other"
	_, err = read(wrongTenant).Recv()
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	missing := proto.CloneOf(request)
	missing.IndexScope.Indexes[0].Generation += "-missing"
	_, err = read(missing).Recv()
	require.Equal(t, codes.FailedPrecondition, status.Code(err))

	docKey := func(i int) *resourcepb.ResourceKey {
		return &resourcepb.ResourceKey{
			Namespace: opts.Key.Namespace, Group: opts.Key.Group, Resource: opts.Key.Resource,
			Name: fmt.Sprintf("dashboard-%04d", i),
		}
	}
	const count = documentRefsPageSize + 2
	const baseRV int64 = 1800000000000000001
	writes := make([]*enginepb.DocumentWrite, 0, count)
	for i := count - 1; i >= 0; i-- {
		writes = append(writes, &enginepb.DocumentWrite{Key: docKey(i), Action: &enginepb.DocumentWrite_Upsert{Upsert: &enginepb.SearchDocument{
			Title: "Dashboard", ResourceVersion: baseRV + int64(i),
		}}})
	}
	for batch := range slices.Chunk(writes, 1000) {
		_, err := client.WriteDocuments(ctx, &enginepb.WriteDocumentsRequest{IndexScope: scope, Writes: batch})
		require.NoError(t, err)
	}

	adapter, err := newElasticsearchAdapter(opts)
	require.NoError(t, err)
	t.Cleanup(adapter.backend.Client.CloseIdleConnections)
	var refs []*enginepb.DocumentRef
	var pageSizes []int
	err = adapter.ListDocumentRefs(request, &documentRefsTestStream{ctx: ctx, send: func(response *enginepb.ListDocumentRefsResponse) error {
		pageSizes = append(pageSizes, len(response.Refs))
		refs = append(refs, response.Refs...)
		if len(pageSizes) != 1 {
			return nil
		}
		// Change the next page before the adapter asks Elasticsearch for it.
		_, err := client.WriteDocuments(ctx, &enginepb.WriteDocumentsRequest{IndexScope: scope, Writes: []*enginepb.DocumentWrite{
			{Key: docKey(count - 1), Action: &enginepb.DocumentWrite_Delete{Delete: &emptypb.Empty{}}},
			{Key: docKey(count), Action: &enginepb.DocumentWrite_Upsert{Upsert: &enginepb.SearchDocument{Title: "New", ResourceVersion: baseRV + count}}},
		}})
		return err
	}})
	require.NoError(t, err)
	require.Equal(t, []int{documentRefsPageSize, 2}, pageSizes)
	require.Len(t, refs, count)
	for i, ref := range refs {
		require.Equal(t, docKey(i).Name, ref.Name)
		require.Equal(t, baseRV+int64(i), ref.ResourceVersion)
	}

	live := read(request)
	_, err = live.Recv()
	require.NoError(t, err)
	last, err := live.Recv()
	require.NoError(t, err)
	require.Len(t, last.Refs, 2)
	require.Equal(t, docKey(count).Name, last.Refs[1].Name)
	_, err = live.Recv()
	require.ErrorIs(t, err, io.EOF)
}

func TestElasticsearchDocumentRefsRejectFailedPageAndClosePIT(t *testing.T) {
	opts, scope := documentRefsTestIndex("", "test-generation")
	name, err := generationIndexName(opts.Key.Namespace, scope.Indexes[0])
	require.NoError(t, err)
	key := resourcepb.ResourceKey{Namespace: opts.Key.Namespace, Group: opts.Key.Group, Resource: opts.Key.Resource}
	hits := make([]elasticsearchObject, documentRefsPageSize)
	for i := range hits {
		key.Name = fmt.Sprintf("dashboard-%04d", i)
		hits[i] = elasticsearchObject{
			"_id": resource.SearchID(&key), "sort": []any{key.Name, i},
			"fields": elasticsearchObject{resource.SEARCH_FIELD_NAME: []string{key.Name}, resource.SEARCH_FIELD_RV_STRING: []string{"1"}},
		}
	}
	firstPage := elasticsearchObject{
		"pit_id": "first-page-pit", "_shards": elasticsearchObject{"total": 1, "successful": 1, "failed": 0},
		"hits": elasticsearchObject{"hits": hits},
	}
	for scenario, nextPage := range map[string]struct {
		status   int
		body     string
		closePIT string
	}{
		"timeout":            {http.StatusOK, `{"pit_id":"updated-pit","timed_out":true,"_shards":{"total":1,"successful":1,"failed":0},"hits":{"hits":[]}}`, "updated-pit"},
		"missing counts":     {http.StatusOK, `{"pit_id":"updated-pit","_shards":{},"hits":{"hits":[]}}`, "updated-pit"},
		"unaccounted shards": {http.StatusOK, `{"pit_id":"updated-pit","_shards":{"total":2,"successful":1,"failed":0},"hits":{"hits":[]}}`, "updated-pit"},
		"expired PIT":        {http.StatusNotFound, `{"error":{"type":"search_phase_execution_exception","root_cause":[{"type":"search_context_missing_exception"}]},"status":404}`, "first-page-pit"},
	} {
		t.Run(scenario, func(t *testing.T) {
			var closed atomic.Bool
			var searched atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "GET /" + name + "/_mapping":
					assert.NoError(t, json.NewEncoder(w).Encode(elasticsearchObject{name: elasticsearchObject{
						"mappings": elasticsearchObject{"_meta": elasticsearchObject{
							"owner": "grafana-search-adapter-v3", "namespace": opts.Key.Namespace, "group": opts.Key.Group,
							"resource": opts.Key.Resource, "generation": "test-generation", "schema_revision": opts.SchemaRevision,
						}},
					}}))
				case "POST /" + name + "/_pit":
					assert.Equal(t, "false", r.URL.Query().Get("allow_partial_search_results"))
					_, _ = io.WriteString(w, `{"id":"initial-pit"}`)
				case "POST /_search":
					var body elasticsearchObject
					assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
					assert.Equal(t, "false", r.URL.Query().Get("allow_partial_search_results"))
					assert.Equal(t, false, body["_source"])
					assert.Equal(t, false, body["track_total_hits"])
					assert.Equal(t, []any{resource.SEARCH_FIELD_NAME, resource.SEARCH_FIELD_RV_STRING}, body["docvalue_fields"])
					if searched.Add(1) == 1 {
						assert.NoError(t, json.NewEncoder(w).Encode(firstPage))
					} else {
						w.WriteHeader(nextPage.status)
						_, _ = io.WriteString(w, nextPage.body)
					}
				case "DELETE /_pit":
					var body elasticsearchObject
					assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
					assert.Equal(t, nextPage.closePIT, body["id"])
					closed.Store(true)
					_, _ = io.WriteString(w, `{}`)
				default:
					t.Errorf("unexpected Elasticsearch request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			t.Cleanup(server.Close)
			opts := opts
			opts.Endpoint = server.URL
			client := startTestAdapter(t, opts)
			stream, err := client.ListDocumentRefs(t.Context(), &enginepb.ListDocumentRefsRequest{IndexScope: scope})
			require.NoError(t, err)
			res, err := stream.Recv()
			require.NoError(t, err)
			require.Len(t, res.Refs, documentRefsPageSize)
			res, err = stream.Recv()
			require.Nil(t, res)
			require.Equal(t, codes.Unavailable, status.Code(err))
			require.True(t, closed.Load())
		})
	}
}

func documentRefsTestIndex(endpoint, generation string) (ElasticsearchAdapterOptions, *enginepb.IndexScope) {
	opts := ElasticsearchAdapterOptions{
		Endpoint: endpoint, SchemaRevision: "test-schema", Fields: resource.NewMapProvider(nil, nil),
		Key: resource.NamespacedResource{Namespace: "default", Group: "dashboard.grafana.app", Resource: "dashboards"},
	}
	return opts, generationScope(opts, generation)
}

type documentRefsTestStream struct {
	grpc.ServerStream
	ctx  context.Context
	send func(*enginepb.ListDocumentRefsResponse) error
}

func (s *documentRefsTestStream) Context() context.Context { return s.ctx }
func (s *documentRefsTestStream) Send(response *enginepb.ListDocumentRefsResponse) error {
	return s.send(response)
}

func cleanTestGeneration(t *testing.T, opts ElasticsearchAdapterOptions, scope *enginepb.IndexScope) {
	t.Helper()
	adapter, err := newElasticsearchAdapter(opts)
	require.NoError(t, err)
	t.Cleanup(adapter.backend.Client.CloseIdleConnections)
	target, err := adapter.indexForScope(scope)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 15*time.Second)
		defer cancel()
		err := adapter.backend.JSON(ctx, http.MethodDelete, "/"+target.name, nil, nil)
		var httpErr *HTTPError
		if !errors.As(err, &httpErr) || httpErr.Status != http.StatusNotFound {
			require.NoError(t, err)
		}
	})
}

func generationScope(opts ElasticsearchAdapterOptions, generation string) *enginepb.IndexScope {
	return &enginepb.IndexScope{
		Namespace: opts.Key.Namespace, RequiredFeatures: []string{enginepb.FeatureIndexGenerations},
		Indexes: []*enginepb.IndexReference{{
			Group: opts.Key.Group, Resource: opts.Key.Resource, Generation: generation, SchemaRevision: opts.SchemaRevision,
		}},
	}
}

func startTestAdapter(t *testing.T, opts ElasticsearchAdapterOptions) enginepb.SearchEngineClient {
	t.Helper()
	listener, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan error, 1)
	go func() { stopped <- ServeElasticsearchAdapter(ctx, listener, opts, false) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-stopped:
			require.NoError(t, err)
		case <-time.After(5 * time.Second):
			t.Error("adapter did not stop")
		}
	})
	conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	return enginepb.NewSearchEngineClient(conn)
}
