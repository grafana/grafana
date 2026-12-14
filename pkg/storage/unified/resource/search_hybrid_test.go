package resource

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"

	authlib "github.com/grafana/authlib/types"

	"github.com/grafana/grafana/pkg/apimachinery/identity"

	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search/embed/embedder"
	"github.com/grafana/grafana/pkg/storage/unified/search/rerank"
	"github.com/grafana/grafana/pkg/storage/unified/search/vector"
)

func hybridKey() *resourcepb.ResourceKey {
	return &resourcepb.ResourceKey{Namespace: "ns", Group: "g", Resource: "r"}
}

func TestHybridSearch_DashboardLifecycleFiltersBothLegs(t *testing.T) {
	for _, tc := range []struct {
		name     string
		filters  []*resourcepb.Requirement
		want     vector.DashboardLifecycle
		operator string
	}{
		{name: "omitted", want: vector.DashboardPublished, operator: "notin"},
		{name: "draft", filters: []*resourcepb.Requirement{{Key: "lifecycle", Values: []string{"draft"}}}, want: vector.DashboardDraft, operator: "in"},
		{name: "all", filters: []*resourcepb.Requirement{{Key: "lifecycle", Values: []string{"all"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := &fakeVectorBackend{}
			s, index, _ := newHybridTestServer(lexFieldValueResponse(), backend)
			s.collectionAllowlist = vector.NewCollectionAllowlist([]string{"dashboard.grafana.app/dashboards"}, nil)
			_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{Namespace: "ns", Resources: []*resourcepb.HybridSearchRequest_Resource{{Group: "dashboard.grafana.app", Resource: "dashboards"}}, Query: "cpu", Filters: tc.filters})
			require.NoError(t, err)
			if tc.want == "" {
				require.Empty(t, backend.gotFilters)
				require.Empty(t, index.gotReq.Options.Labels)
			} else {
				require.Equal(t, []vector.SearchFilter{{DashboardLifecycle: tc.want}}, backend.gotFilters)
				require.Len(t, index.gotReq.Options.Labels, 1)
				require.Equal(t, "grafana.app/lifecycle", index.gotReq.Options.Labels[0].Key)
				require.Equal(t, tc.operator, index.gotReq.Options.Labels[0].Operator)
			}
		})
	}
}

func TestHybridSearch_RejectsInvalidDashboardLifecycle(t *testing.T) {
	for _, filters := range [][]*resourcepb.Requirement{
		{{Key: "lifecycle", Values: []string{"published"}}},
		{{Key: "lifecycle", Values: []string{"draft", "all"}}},
		{{Key: "lifecycle", Operator: "notin", Values: []string{"draft"}}},
		{{Key: "lifecycle", Values: []string{"draft"}}, {Key: "lifecycle", Values: []string{"all"}}},
	} {
		backend := &fakeVectorBackend{}
		s, _, provider := newHybridTestServer(lexFieldValueResponse(), backend)
		s.collectionAllowlist = vector.NewCollectionAllowlist([]string{"dashboard.grafana.app/dashboards"}, nil)
		_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{Namespace: "ns", Resources: []*resourcepb.HybridSearchRequest_Resource{{Group: "dashboard.grafana.app", Resource: "dashboards"}}, Query: "cpu", Filters: filters})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		require.Empty(t, backend.gotFilters)
		require.Empty(t, provider.gotIn.Texts)
	}
}

func TestFuseRRF_OverlapRanksHighest(t *testing.T) {
	lex := []lexicalHit{
		{uid: "a", title: "A", folder: "f1", managerKind: "repo", managerID: "m1"},
		{uid: "b", title: "B", folder: "f2"},
	}
	sem := []vector.VectorSearchResult{
		{UID: "c", Title: "C", Subresource: "panel/1", Content: "c1", Score: 0.1, Folder: "f3"},
		{UID: "a", Title: "A-stale", Subresource: "panel/2", Content: "a2", Score: 0.2, Metadata: []byte(`{"k":"v"}`)},
	}

	out := fuseRRF(hybridKey(), lex, sem)
	require.Len(t, out, 3)

	// dual-leg: lexical rank 1 + semantic rank 2
	assert.Equal(t, "a", out[0].Key.Name)
	assert.Equal(t, "ns", out[0].Key.Namespace)
	assert.Equal(t, "g", out[0].Key.Group)
	assert.Equal(t, "r", out[0].Key.Resource)
	assert.InDelta(t, 1.0/61+1.0/62, out[0].Score, 1e-12)
	// lexical title wins over the embeddings row's stale title
	assert.Equal(t, "A", out[0].Title)
	assert.Equal(t, "f1", out[0].Folder)
	assert.Equal(t, "repo", out[0].ManagedByKind)
	assert.Equal(t, "m1", out[0].ManagedById)
	require.Len(t, out[0].Chunks, 1)
	assert.Equal(t, "panel/2", out[0].Chunks[0].Subresource)
	assert.Equal(t, "a2", out[0].Chunks[0].Content)
	assert.Equal(t, []byte(`{"k":"v"}`), out[0].Chunks[0].Metadata)

	// single-leg rank-1: "c" (1/61) beats "b" (1/62)
	assert.Equal(t, "c", out[1].Key.Name)
	assert.Equal(t, "C", out[1].Title)
	assert.Equal(t, "f3", out[1].Folder)
	assert.Equal(t, "b", out[2].Key.Name)
}

func TestFuseRRF_GroupsChunksPerUID(t *testing.T) {
	sem := []vector.VectorSearchResult{
		{UID: "a", Subresource: "panel/1", Content: "best", Score: 0.1},
		{UID: "b", Subresource: "panel/2", Content: "b", Score: 0.3},
		{UID: "a", Subresource: "panel/9", Content: "second", Score: 0.5},
	}

	out := fuseRRF(hybridKey(), nil, sem)
	require.Len(t, out, 2)

	// "a" groups both chunks best-first; rank comes from the best chunk
	assert.Equal(t, "a", out[0].Key.Name)
	require.Len(t, out[0].Chunks, 2)
	assert.Equal(t, "panel/1", out[0].Chunks[0].Subresource)
	assert.Equal(t, "panel/9", out[0].Chunks[1].Subresource)
	assert.InDelta(t, 1.0/61, out[0].Score, 1e-12)

	// duplicate-uid chunks don't consume semantic ranks: "b" is rank 2
	assert.Equal(t, "b", out[1].Key.Name)
	assert.InDelta(t, 1.0/62, out[1].Score, 1e-12)
}

func TestFuseRRF_Tags(t *testing.T) {
	for _, tc := range []struct {
		name    string
		lex     []lexicalHit
		content string
		want    []string
	}{
		{name: "semantic content does not supply tags", content: "Dashboard → CPU\nTags: team-a, prod, , staging \nrate(cpu[5m])"},
		{name: "no tags line", content: "Dashboard → CPU"},
		{name: "empty tags line", content: "Dashboard → CPU\nTags: "},
		{name: "indexed tags take precedence", lex: []lexicalHit{{uid: "a", tags: []string{"prod"}}}, content: "Dashboard → CPU\nTags: stale", want: []string{"prod"}},
		{name: "empty indexed tags take precedence", lex: []lexicalHit{{uid: "a", tags: []string{}}}, content: "Dashboard → CPU\nTags: stale", want: []string{}},
		{name: "nil indexed tags take precedence", lex: []lexicalHit{{uid: "a"}}, content: "Dashboard → CPU\nTags: stale"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := fuseRRF(hybridKey(), tc.lex, []vector.VectorSearchResult{
				{UID: "a", Content: tc.content},
				{UID: "a", Content: "Other panel\nTags: other"},
			})
			require.Len(t, out, 1)
			assert.Equal(t, tc.want, out[0].Tags)
		})
	}
}

func TestFuseRRF_ChunkCap(t *testing.T) {
	sem := make([]vector.VectorSearchResult, 0, maxChunksPerHybridResult+5)
	for i := range maxChunksPerHybridResult + 5 {
		sem = append(sem, vector.VectorSearchResult{
			UID: "a", Subresource: fmt.Sprintf("panel/%d", i), Content: "c", Score: float64(i),
		})
	}
	out := fuseRRF(hybridKey(), nil, sem)
	require.Len(t, out, 1)
	assert.Len(t, out[0].Chunks, maxChunksPerHybridResult)
	assert.Equal(t, "panel/0", out[0].Chunks[0].Subresource)
}

func TestFuseRRF_LexicalOnlySynthesizesTitleChunk(t *testing.T) {
	lex := []lexicalHit{{uid: "a", title: "My Dashboard", folder: "f"}}
	out := fuseRRF(hybridKey(), lex, nil)
	require.Len(t, out, 1)
	require.Len(t, out[0].Chunks, 1)
	assert.Equal(t, "", out[0].Chunks[0].Subresource)
	assert.Equal(t, "My Dashboard", out[0].Chunks[0].Content)
	assert.Nil(t, out[0].Chunks[0].Metadata)
}

func TestFuseRRF_LexicalRootFolderNotOverwrittenByStaleSemanticFolder(t *testing.T) {
	// "" is the legacy root-folder value, not "unset": a dual-leg hit in
	// the root folder must keep it even when the embeddings row carries a
	// stale non-empty folder.
	lex := []lexicalHit{{uid: "a", title: "A", folder: ""}}
	sem := []vector.VectorSearchResult{
		{UID: "a", Title: "A-stale", Folder: "old-folder", Subresource: "panel/1", Content: "c", Score: 0.1},
	}

	out := fuseRRF(hybridKey(), lex, sem)
	require.Len(t, out, 1)
	assert.Equal(t, "", out[0].Folder)
	assert.Equal(t, "A", out[0].Title)

	// semantic-only hits still get their display fields from the
	// embeddings row
	out = fuseRRF(hybridKey(), nil, sem)
	require.Len(t, out, 1)
	assert.Equal(t, "old-folder", out[0].Folder)
	assert.Equal(t, "A-stale", out[0].Title)
}

func TestFuseRRF_SemanticOnlyTitlePrefersDashboardTitleMetadata(t *testing.T) {
	// Embeddings row titles are chunk-qualified ("Dashboard — Panel");
	// semantic-only hits should surface the resource-level title from
	// metadata when present.
	sem := []vector.VectorSearchResult{
		{UID: "a", Title: "Clean — Panel 5", Metadata: []byte(`{"dashboardTitle":"Clean"}`), Score: 0.1},
		{UID: "b", Title: "Fallback — Panel", Metadata: []byte(`{"other":"x"}`), Score: 0.2},
		{UID: "c", Title: "NoMeta — Panel", Score: 0.3},
	}

	out := fuseRRF(hybridKey(), nil, sem)
	require.Len(t, out, 3)
	assert.Equal(t, "Clean", out[0].Title)
	assert.Equal(t, "Fallback — Panel", out[1].Title)
	assert.Equal(t, "NoMeta — Panel", out[2].Title)
}

func TestFuseRRF_TieBreaksByName(t *testing.T) {
	lex := []lexicalHit{{uid: "z", title: "Z"}}
	sem := []vector.VectorSearchResult{{UID: "m", Title: "M", Score: 0.1}}
	out := fuseRRF(hybridKey(), lex, sem)
	require.Len(t, out, 2)
	assert.Equal(t, "m", out[0].Key.Name)
	assert.Equal(t, "z", out[1].Key.Name)
}

func TestFuseRRF_Empty(t *testing.T) {
	assert.Empty(t, fuseRRF(hybridKey(), nil, nil))
}

func lexFieldValueResponse(rows ...[3]string) *resourcepb.ResourceSearchResponse {
	response := &resourcepb.ResourceSearchResponse{
		ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		Fields: []*resourcepb.ResourceSearchField{
			{Name: SEARCH_FIELD_TITLE, Type: resourcepb.ResourceSearchField_STRING},
			{Name: SEARCH_FIELD_FOLDER, Type: resourcepb.ResourceSearchField_STRING},
		},
	}
	for _, row := range rows {
		response.Rows = append(response.Rows, &resourcepb.ResourceSearchRow{
			Key: &resourcepb.ResourceKey{Name: row[0]},
			Values: []*resourcepb.ResourceSearchValue{
				{FieldIndex: 0, StringValues: []string{row[1]}},
				{FieldIndex: 1, StringValues: []string{row[2]}},
			},
		})
	}
	return response
}

func managerFieldValueResponse(rows ...[3]string) *resourcepb.ResourceSearchResponse {
	response := &resourcepb.ResourceSearchResponse{
		ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		Fields: []*resourcepb.ResourceSearchField{
			{Name: SEARCH_FIELD_MANAGER_KIND, Type: resourcepb.ResourceSearchField_STRING},
			{Name: SEARCH_FIELD_MANAGER_ID, Type: resourcepb.ResourceSearchField_STRING},
		},
	}
	for _, row := range rows {
		response.Rows = append(response.Rows, &resourcepb.ResourceSearchRow{
			Key: &resourcepb.ResourceKey{Name: row[0]},
			Values: []*resourcepb.ResourceSearchValue{
				{FieldIndex: 0, StringValues: []string{row[1]}},
				{FieldIndex: 1, StringValues: []string{row[2]}},
			},
		})
	}
	return response
}

func malformedFieldValueResponse() *resourcepb.ResourceSearchResponse {
	return &resourcepb.ResourceSearchResponse{
		ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		Fields: []*resourcepb.ResourceSearchField{
			{Name: SEARCH_FIELD_TITLE, Type: resourcepb.ResourceSearchField_STRING},
		},
		Rows: []*resourcepb.ResourceSearchRow{{
			Key: &resourcepb.ResourceKey{Name: "u1"},
			Values: []*resourcepb.ResourceSearchValue{
				{FieldIndex: 0, StringValues: []string{"one", "two"}},
			},
		}},
	}
}

func TestLexicalHitsFromResponse(t *testing.T) {
	response := lexFieldValueResponse(
		[3]string{"u1", "Title One", "f1"},
		[3]string{"u2", "Title Two", "f2"},
	)
	hits, err := lexicalHitsFromResponse(response)
	require.NoError(t, err)
	require.Len(t, hits, 2)
	for i, want := range []lexicalHit{{uid: "u1", title: "Title One", folder: "f1"}, {uid: "u2", title: "Title Two", folder: "f2"}} {
		want.lexical = map[string]*structpb.Value{
			SEARCH_FIELD_TITLE:  structpb.NewStringValue(want.title),
			SEARCH_FIELD_FOLDER: structpb.NewStringValue(want.folder),
		}
		assert.Equal(t, want, hits[i])
	}
}

func TestLexicalHitsFromResponse_ManagerFields(t *testing.T) {
	response := &resourcepb.ResourceSearchResponse{
		ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		Fields: []*resourcepb.ResourceSearchField{
			{Name: SEARCH_FIELD_TITLE, Type: resourcepb.ResourceSearchField_STRING},
			{Name: SEARCH_FIELD_MANAGER_KIND, Type: resourcepb.ResourceSearchField_STRING},
			{Name: SEARCH_FIELD_MANAGER_ID, Type: resourcepb.ResourceSearchField_STRING},
		},
		Rows: []*resourcepb.ResourceSearchRow{{
			Key: &resourcepb.ResourceKey{Name: "u1"},
			Values: []*resourcepb.ResourceSearchValue{
				{FieldIndex: 0, StringValues: []string{"Title"}},
				{FieldIndex: 1, StringValues: []string{"repo"}},
				{FieldIndex: 2, StringValues: []string{"m1"}},
			},
		}},
	}
	hits, err := lexicalHitsFromResponse(response)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, lexicalHit{
		uid: "u1", title: "Title", managerKind: "repo", managerID: "m1",
		lexical: map[string]*structpb.Value{
			SEARCH_FIELD_TITLE:        structpb.NewStringValue("Title"),
			SEARCH_FIELD_MANAGER_KIND: structpb.NewStringValue("repo"),
			SEARCH_FIELD_MANAGER_ID:   structpb.NewStringValue("m1"),
		},
	}, hits[0])
}

func TestLexicalHitsFromResponse_MissingFieldsAndNil(t *testing.T) {
	for _, response := range []*resourcepb.ResourceSearchResponse{
		nil,
		{ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES},
		{
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
			Rows:         []*resourcepb.ResourceSearchRow{nil, {}, {Key: &resourcepb.ResourceKey{Name: "u1"}}},
		},
	} {
		hits, err := lexicalHitsFromResponse(response)
		require.NoError(t, err)
		if len(response.GetRows()) > 0 {
			require.Len(t, hits, 1)
			assert.Equal(t, lexicalHit{uid: "u1", lexical: map[string]*structpb.Value{}}, hits[0])
		} else {
			assert.Empty(t, hits)
		}
	}
}

func TestLexicalHitsFromResponseRejectsUnsupportedFormats(t *testing.T) {
	for _, format := range []resourcepb.ResourceSearchRequest_ResultFormat{
		resourcepb.ResourceSearchRequest_UNSPECIFIED,
		resourcepb.ResourceSearchRequest_RESOURCE_TABLE,
		99,
	} {
		t.Run(format.String(), func(t *testing.T) {
			response := lexFieldValueResponse([3]string{"u1", "Title", "f1"})
			response.ResultFormat = format
			hits, err := lexicalHitsFromResponse(response)
			require.ErrorContains(t, err, "unsupported search result format")
			require.Nil(t, hits)
		})
	}
}

func TestLexicalHitsFromResponse_Tags(t *testing.T) {
	response := &resourcepb.ResourceSearchResponse{
		ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		Fields:       []*resourcepb.ResourceSearchField{{Name: SEARCH_FIELD_TAGS, Type: resourcepb.ResourceSearchField_STRING, IsArray: true}},
		Rows: []*resourcepb.ResourceSearchRow{{
			Key:    &resourcepb.ResourceKey{Name: "dash"},
			Values: []*resourcepb.ResourceSearchValue{{FieldIndex: 0, StringValues: []string{"prod", "team,a"}}},
		}},
	}
	hits, err := lexicalHitsFromResponse(response)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, []string{"prod", "team,a"}, hits[0].tags)
}

func TestLexicalHitsFromResponse_TagPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name     string
		hasField bool
		tags     []string
	}{
		{name: "missing tags field suppresses semantic tags"},
		{name: "omitted tags value suppresses semantic tags", hasField: true},
		{name: "empty tags value suppresses semantic tags", hasField: true, tags: []string{}},
		{name: "indexed tags override semantic tags", hasField: true, tags: []string{"prod"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := &resourcepb.ResourceSearchRow{Key: &resourcepb.ResourceKey{Name: "dash"}}
			response := &resourcepb.ResourceSearchResponse{ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES, Rows: []*resourcepb.ResourceSearchRow{row}}
			if tc.hasField {
				response.Fields = []*resourcepb.ResourceSearchField{{Name: SEARCH_FIELD_TAGS, Type: resourcepb.ResourceSearchField_STRING, IsArray: true}}
			}
			if tc.tags != nil {
				row.Values = []*resourcepb.ResourceSearchValue{{FieldIndex: 0, StringValues: tc.tags}}
			}
			hits, err := lexicalHitsFromResponse(response)
			require.NoError(t, err)
			require.Len(t, hits, 1)
			assert.Equal(t, tc.tags, hits[0].tags)
			out := fuseRRF(hybridKey(), hits, []vector.VectorSearchResult{{UID: "dash", Content: "Dashboard\nTags: stale"}})
			require.Len(t, out, 1)
			assert.Equal(t, tc.tags, out[0].Tags)
		})
	}
}

func TestLexicalHitsFromResponseRejectsNonArrayTags(t *testing.T) {
	_, err := lexicalHitsFromResponse(&resourcepb.ResourceSearchResponse{
		ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		Fields:       []*resourcepb.ResourceSearchField{{Name: SEARCH_FIELD_TAGS, Type: resourcepb.ResourceSearchField_STRING}},
		Rows: []*resourcepb.ResourceSearchRow{{
			Key:    &resourcepb.ResourceKey{Name: "dash"},
			Values: []*resourcepb.ResourceSearchValue{{FieldIndex: 0, StringValues: []string{"prod"}}},
		}},
	})
	require.ErrorContains(t, err, `field "tags": expected string array`)
}

func TestLexicalHitsFromResponseRejectsMalformedFieldValues(t *testing.T) {
	_, err := lexicalHitsFromResponse(malformedFieldValueResponse())
	require.ErrorContains(t, err, `field "title": scalar has 2 values`)
}

func TestValidateHybridSearchRequest(t *testing.T) {
	validate := func(req *resourcepb.HybridSearchRequest) error {
		keys, err := hybridSearchKeys(req)
		if err != nil {
			return err
		}
		return validateHybridSearchQuery(req, len(keys))
	}
	valid := func() *resourcepb.HybridSearchRequest {
		return &resourcepb.HybridSearchRequest{Key: hybridKey(), Query: "q"}
	}

	assert.Nil(t, validate(valid()))

	r := valid()
	r.Key = nil
	require.NotNil(t, validate(r))

	r = valid()
	r.Query = "  "
	require.NotNil(t, validate(r))

	r = valid()
	r.Query = strings.Repeat("x", 1001)
	require.NotNil(t, validate(r))

	r = valid()
	r.SemanticQuery = strings.Repeat("x", 1001)
	require.NotNil(t, validate(r))

	// All validation failures are InvalidArgument status errors, never
	// response-embedded.
	wantInvalid := func(err error, contains string) {
		t.Helper()
		require.Error(t, err)
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
		assert.Contains(t, err.Error(), contains)
	}

	// Kind-specific key checks live in validateHybridSearchFilters.
	r = valid()
	r.Filters = []*resourcepb.Requirement{{Key: "tags", Operator: "in", Values: []string{"prod"}}}
	assert.Nil(t, validate(r))
	wantInvalid(validateHybridSearchFilters(r.Filters, r.Key, false), "tags")
	assert.Nil(t, validateHybridSearchFilters(r.Filters, r.Key, true))

	r = valid()
	r.Filters = []*resourcepb.Requirement{{Key: "", Operator: "in", Values: []string{"x"}}}
	wantInvalid(validate(r), "empty")

	r = valid()
	r.Filters = []*resourcepb.Requirement{{Key: "uid", Operator: "in"}}
	wantInvalid(validate(r), "no values")

	r = valid()
	r.Filters = []*resourcepb.Requirement{{Key: "uid", Operator: "notin", Values: []string{"u1"}}}
	wantInvalid(validate(r), "operator")

	r = valid()
	r.SemanticQuery = "   "
	wantInvalid(validate(r), "whitespace")

	r = valid()
	r.Filters = []*resourcepb.Requirement{
		{Key: "uid", Operator: "in", Values: []string{"u1"}},
		{Key: "uid", Operator: "in", Values: []string{"u2"}},
	}
	wantInvalid(validate(r), "duplicate")

	r = valid()
	r.Key.Resource = "dashboards"
	r.Filters = []*resourcepb.Requirement{{Key: "language", Operator: "in", Values: []string{"promql", "cypher"}}}
	wantInvalid(validateHybridSearchFilters(r.Filters, r.Key, false), "cypher")

	r = valid()
	r.Filters = []*resourcepb.Requirement{{Key: "datasource_uid", Operator: "in", Values: []string{"d"}}}
	wantInvalid(validateHybridSearchFilters(r.Filters, r.Key, false), "dashboards")

	r = valid()
	r.Key.Resource = "dashboards"
	r.Filters = []*resourcepb.Requirement{
		{Key: "uid", Operator: "in", Values: []string{"u"}},
		{Key: "folder", Operator: "in", Values: []string{"f"}},
		{Key: "datasource_uid", Operator: "in", Values: []string{"d"}},
		{Key: "language", Operator: "in", Values: []string{"promql"}},
	}
	assert.Nil(t, validate(r))
	assert.Nil(t, validateHybridSearchFilters(r.Filters, r.Key, false))

	// External contract: no key allowlist.
	r = valid()
	r.Filters = []*resourcepb.Requirement{
		{Key: "uid", Operator: "in", Values: []string{"u"}},
		{Key: "folder", Operator: "in", Values: []string{"f"}},
		{Key: "folderUid", Operator: "in", Values: []string{"f"}},
		{Key: "labels", Operator: "in", Values: []string{"team=infra"}},
	}
	assert.Nil(t, validateHybridSearchFilters(r.Filters, r.Key, true))

	r = valid()
	r.MinRelevance = "low"
	assert.Nil(t, validate(r))

	r = valid()
	r.MinRelevance = ""
	assert.Nil(t, validate(r))

	r = valid()
	r.MinRelevance = "med"
	wantInvalid(validate(r), "unsupported min_relevance")

	r = valid()
	r.MinRelevance = "0.5"
	wantInvalid(validate(r), "unsupported min_relevance")

	r = valid()
	r.SkipRerank = true
	assert.Nil(t, validate(r))

	r = valid()
	r.SkipRerank = true
	r.MinRelevance = "low"
	wantInvalid(validate(r), "min_relevance cannot be combined with skip_rerank")
}

func TestHybridLexicalRequest(t *testing.T) {
	req := &resourcepb.HybridSearchRequest{
		Key:   hybridKey(),
		Query: "cpu",
		Filters: []*resourcepb.Requirement{
			{Key: "uid", Operator: "in", Values: []string{"u1"}},
			{Key: "folder", Operator: "in", Values: []string{"f1"}},
			{Key: "datasource_uid", Operator: "in", Values: []string{"ds1"}},
			{Key: "language", Operator: "in", Values: []string{"promql", "logql"}},
		},
	}
	out := hybridLexicalRequest(req, req.Key, 40)

	assert.Equal(t, "cpu", out.Query)
	assert.Equal(t, int64(40), out.Limit)
	assert.Same(t, req.Key, out.Options.Key)
	assert.Equal(t, resourcepb.ResourceSearchRequest_FIELD_VALUES, out.ResultFormat)
	assert.Equal(t, []string{SEARCH_FIELD_TITLE, SEARCH_FIELD_FOLDER, SEARCH_FIELD_MANAGER_KIND, SEARCH_FIELD_MANAGER_ID, SEARCH_FIELD_TAGS}, out.Fields)

	require.Len(t, out.Options.Fields, 4)
	assert.Equal(t, SEARCH_FIELD_NAME, out.Options.Fields[0].Key)
	assert.Equal(t, []string{"u1"}, out.Options.Fields[0].Values)
	assert.Equal(t, SEARCH_FIELD_FOLDER, out.Options.Fields[1].Key)
	assert.Equal(t, "reference.DataSource", out.Options.Fields[2].Key)
	assert.Equal(t, []string{"ds1"}, out.Options.Fields[2].Values)
	assert.Equal(t, SEARCH_FIELD_PREFIX+"ds_types", out.Options.Fields[3].Key)
	want := append(append([]string{}, languageToDSTypes["promql"]...), languageToDSTypes["logql"]...)
	assert.ElementsMatch(t, want, out.Options.Fields[3].Values)
}

func TestHybridVectorFilters(t *testing.T) {
	filters := hybridVectorFilters([]*resourcepb.Requirement{
		{Key: "uid", Operator: "in", Values: []string{"u1"}},
		{Key: "folder", Operator: "in", Values: []string{"f1"}},
		{Key: "datasource_uid", Operator: "in", Values: []string{"ds1", "ds2"}},
		{Key: "language", Operator: "in", Values: []string{"promql"}},
	})
	require.Len(t, filters, 4)
	assert.Equal(t, vector.SearchFilter{Field: "uid", Values: []string{"u1"}}, filters[0])
	assert.Equal(t, vector.SearchFilter{Field: "folder", Values: []string{"f1"}}, filters[1])
	assert.Equal(t, vector.SearchFilter{Field: "datasourceUid", Values: []string{"ds1", "ds2"}}, filters[2])
	assert.Equal(t, vector.SearchFilter{Field: "language", Values: []string{"promql"}}, filters[3])
}

func TestHybridVectorFilters_RootFolderSentinels(t *testing.T) {
	// filtering by either root sentinel must match rows stored with the other
	f := hybridVectorFilters([]*resourcepb.Requirement{
		{Key: "folder", Operator: "in", Values: []string{"general"}},
	})
	require.Len(t, f, 1)
	assert.ElementsMatch(t, []string{"general", ""}, f[0].Values)

	f = hybridVectorFilters([]*resourcepb.Requirement{
		{Key: "folder", Operator: "in", Values: []string{"", "f1"}},
	})
	require.Len(t, f, 1)
	assert.ElementsMatch(t, []string{"", "f1", "general"}, f[0].Values)

	f = hybridVectorFilters([]*resourcepb.Requirement{
		{Key: "folder", Operator: "in", Values: []string{"f1"}},
	})
	require.Len(t, f, 1)
	assert.Equal(t, []string{"f1"}, f[0].Values)
}

func TestHybridFetchDepth(t *testing.T) {
	assert.Equal(t, 20, hybridFetchDepth(10))
	assert.Equal(t, 200, hybridFetchDepth(150))
}

type fakeSearchBackend struct {
	idx ResourceIndex
}

type hybridRoutingBackend struct {
	*fakeSearchBackend
	remote      SearchBackend
	err         error
	localBuilds int
}

func (b *hybridRoutingBackend) RemoteBackendForSearch(_ context.Context, _ KV, _ NamespacedResource, _ *resourcepb.ResourceSearchRequest) (SearchBackend, error) {
	return b.remote, b.err
}

func (b *hybridRoutingBackend) PublishInitialExternalIndex(_ context.Context, _ KV, _ NamespacedResource, _ func(context.Context, ResourceIndex) (int64, error)) error {
	return nil
}

func (b *hybridRoutingBackend) BuildIndex(ctx context.Context, key NamespacedResource, size int64, reason string, build BuildFn, update UpdateFn, rebuild bool, t time.Time, age time.Duration, options BuildIndexOptions) (ResourceIndex, error) {
	b.localBuilds++
	return b.fakeSearchBackend.BuildIndex(ctx, key, size, reason, build, update, rebuild, t, age, options)
}

func (f *fakeSearchBackend) LoadOpenIndexStats(time.Time, time.Duration) ([]ResourceStats, error) {
	return nil, nil
}
func (f *fakeSearchBackend) WriteOpenIndexStats(time.Time) error        { return nil }
func (f *fakeSearchBackend) GetIndex(NamespacedResource) ResourceIndex  { return f.idx }
func (f *fakeSearchBackend) PeekIndex(NamespacedResource) ResourceIndex { return f.idx }
func (f *fakeSearchBackend) TotalDocs() int64                           { return 0 }
func (f *fakeSearchBackend) GetOpenIndexes() []NamespacedResource       { return nil }
func (f *fakeSearchBackend) RemoveExpiredTrash(context.Context)         {}
func (f *fakeSearchBackend) SnapshotCountThreshold() int64              { return 0 }
func (f *fakeSearchBackend) Stop()                                      {}
func (f *fakeSearchBackend) BuildIndex(context.Context, NamespacedResource, int64, string, BuildFn, UpdateFn, bool, time.Time, time.Duration, BuildIndexOptions) (ResourceIndex, error) {
	return f.idx, nil
}

type hybridFakeIndex struct {
	MockResourceIndex
	mu     sync.Mutex
	resp   *resourcepb.ResourceSearchResponse
	err    error
	gotReq *resourcepb.ResourceSearchRequest

	// Folder-title resolution issues a second Search against the folders
	// index; route it separately so lexical-leg assertions stay stable.
	folderResp   *resourcepb.ResourceSearchResponse
	folderErr    error
	gotFolderReq *resourcepb.ResourceSearchRequest

	// Managed-by resolution reuses the lexical leg's index with no Query;
	// route by that.
	managedByResp   *resourcepb.ResourceSearchResponse
	managedByErr    error
	gotManagedByReq *resourcepb.ResourceSearchRequest
}

type hybridTitleFakeIndex struct {
	*hybridFakeIndex
	supplemental []*resourcepb.ResourceSearchResponse
	titleErr     error
}

func (h *hybridTitleFakeIndex) SearchHybridTitleCandidates(_ context.Context, _ authlib.AccessClient, _ *resourcepb.ResourceSearchRequest, _ *SearchIndexes, _ *SearchStats) ([]*resourcepb.ResourceSearchResponse, error) {
	return h.supplemental, h.titleErr
}

func (h *hybridFakeIndex) Search(_ context.Context, _ authlib.AccessClient, req *resourcepb.ResourceSearchRequest, _ *SearchIndexes, _ *SearchStats) (*resourcepb.ResourceSearchResponse, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if req.Options.GetKey().GetResource() == "folders" {
		h.gotFolderReq = req
		if h.folderResp == nil && h.folderErr == nil {
			return lexFieldValueResponse(), nil
		}
		return h.folderResp, h.folderErr
	}
	if req.Query == "" {
		h.gotManagedByReq = req
		if h.managedByResp == nil && h.managedByErr == nil {
			return lexFieldValueResponse(), nil
		}
		return h.managedByResp, h.managedByErr
	}
	h.gotReq = req
	return h.resp, h.err
}

func newHybridTestServer(lexResp *resourcepb.ResourceSearchResponse, backend *fakeVectorBackend, access ...authlib.AccessClient) (*searchServer, *hybridFakeIndex, *fakeTextEmbedder) {
	idx := &hybridFakeIndex{resp: lexResp}
	emb := &fakeTextEmbedder{dim: 4}
	s := newTestSearchServer(newTestEmbedder(emb), backend, access...)
	s.search = &fakeSearchBackend{idx: idx}
	if s.vectorMetrics == nil {
		s.vectorMetrics = ProvideVectorMetrics(prometheus.NewRegistry())
	}
	return s, idx, emb
}

func TestHybridSearch_TitleLookupKeepsRetainedTitleAndLexicalVote(t *testing.T) {
	s, ordinary, _ := newHybridTestServer(lexFieldValueResponse(
		[3]string{"same", "Renamed title", "f"}, [3]string{"ordinary", "Other title", "f"},
	), &fakeVectorBackend{})
	s.search = &fakeSearchBackend{idx: &hybridTitleFakeIndex{hybridFakeIndex: ordinary, supplemental: []*resourcepb.ResourceSearchResponse{
		lexFieldValueResponse([3]string{"same", "literal title", "f"}, [3]string{"new", "literal title", "f"}),
	}}}
	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{Key: validKey(), Query: "literal title", Limit: 3, SkipRerank: true})
	require.NoError(t, err)
	require.Len(t, resp.Results, 3)
	require.Equal(t, "new", resp.Results[0].Key.Name)
	require.Equal(t, "same", resp.Results[1].Key.Name)
	require.Equal(t, "Renamed title", resp.Results[1].Title)
	require.InDelta(t, 1.0/61, resp.Results[1].Score, 1e-12)
}

func TestHybridSearch_UnavailableTitleLookupKeepsOrdinaryResults(t *testing.T) {
	s, ordinary, _ := newHybridTestServer(lexFieldValueResponse([3]string{"ordinary", "Ordinary title", "f"}), &fakeVectorBackend{})
	s.search = &fakeSearchBackend{idx: &hybridTitleFakeIndex{hybridFakeIndex: ordinary, titleErr: status.Error(codes.Unavailable, "title lookup unavailable")}}
	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{Key: validKey(), Query: "literal title", SkipRerank: true})
	require.NoError(t, err)
	require.Len(t, resp.Results, 1)
	require.Equal(t, "ordinary", resp.Results[0].Key.Name)
}

func TestHybridSearch_TitleLookupErrorsFailTheRequest(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		response *resourcepb.ResourceSearchResponse
		wantCode codes.Code
	}{
		{name: "downstream cancellation", err: context.Canceled, wantCode: codes.Internal},
		{name: "authorization denied", err: status.Error(codes.PermissionDenied, "access check failed"), wantCode: codes.PermissionDenied},
		{name: "malformed response", response: malformedFieldValueResponse(), wantCode: codes.Internal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, ordinary, _ := newHybridTestServer(lexFieldValueResponse([3]string{"ordinary", "Ordinary title", "f"}), &fakeVectorBackend{})
			s.search = &fakeSearchBackend{idx: &hybridTitleFakeIndex{hybridFakeIndex: ordinary, supplemental: []*resourcepb.ResourceSearchResponse{tc.response}, titleErr: tc.err}}
			resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{Key: validKey(), Query: "literal title", SkipRerank: true})
			require.Nil(t, resp)
			require.Equal(t, tc.wantCode, status.Code(err))
		})
	}
}

func TestHybridSearch_RemoteSelectedIndexKeepsExistingOrderAndPendingError(t *testing.T) {
	local := &hybridFakeIndex{resp: lexFieldValueResponse([3]string{"local", "literal title", "f"})}
	remote := &hybridFakeIndex{resp: lexFieldValueResponse([3]string{"remote-first", "Ordinary", "f"}, [3]string{"remote-literal", "literal title", "f"})}
	for _, tc := range []struct {
		name     string
		remote   SearchBackend
		err      error
		wantCode codes.Code
	}{
		{name: "remote result", remote: &fakeSearchBackend{idx: remote}},
		{name: "pending generation", err: ErrExternalSearchIndexPending, wantCode: codes.Unavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _ := newHybridTestServer(lexFieldValueResponse(), &fakeVectorBackend{})
			routing := &hybridRoutingBackend{fakeSearchBackend: &fakeSearchBackend{idx: local}, remote: tc.remote, err: tc.err}
			s.search = routing
			resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{Key: validKey(), Query: "literal title", Limit: 2, SkipRerank: true})
			if tc.wantCode != codes.OK {
				require.Nil(t, resp)
				require.Equal(t, tc.wantCode, status.Code(err))
			} else {
				require.NoError(t, err)
				require.Len(t, resp.Results, 2)
				require.Equal(t, "remote-first", resp.Results[0].Key.Name)
				require.Equal(t, "remote-literal", resp.Results[1].Key.Name)
			}
			require.Zero(t, routing.localBuilds)
			require.Nil(t, local.gotReq)
		})
	}
}

func TestHybridSearch_TitlePriorityPrecedesRerankerCandidateCap(t *testing.T) {
	ordinaryRows := make([][3]string, 200)
	semanticRows := make([]vector.VectorSearchResult, 200)
	supplementalRows := make([][3]string, 200)
	for i := range 200 {
		ordinaryRows[i] = [3]string{fmt.Sprintf("lex-%03d", i), "ordinary", "f"}
		semanticRows[i] = vector.VectorSearchResult{UID: fmt.Sprintf("sem-%03d", i), Title: "semantic", Content: "semantic"}
		supplementalRows[i] = [3]string{fmt.Sprintf("title-%03d", i), "literal title extras", "f"}
	}
	supplementalRows[0][1] = "Overview: literal title extras"
	supplementalRows[199][1] = "literal title"
	s, ordinary, _ := newHybridTestServer(lexFieldValueResponse(ordinaryRows...), &fakeVectorBackend{results: semanticRows})
	s.search = &fakeSearchBackend{idx: &hybridTitleFakeIndex{hybridFakeIndex: ordinary, supplemental: []*resourcepb.ResourceSearchResponse{lexFieldValueResponse(supplementalRows...)}}}
	scorer := &fakeRerankScorer{}
	s.reranker = rerankTestReranker(scorer, rerank.RelevanceThresholds{})
	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{Key: validKey(), Query: "literal title", Limit: 200})
	require.NoError(t, err)
	require.Len(t, scorer.gotTexts, maxRerankCandidates)
	require.Equal(t, "literal title", scorer.gotTexts[0])
	require.Equal(t, "Overview: literal title extras", scorer.gotTexts[1], "a higher-ranked middle phrase stays ahead of a lower-ranked prefix phrase")
	require.Equal(t, "literal title extras", scorer.gotTexts[2])
	require.Equal(t, "title-199", resp.Results[0].Key.Name)
}

func TestHybridSearch_FusesBothLegs(t *testing.T) {
	lexResp := lexFieldValueResponse(
		[3]string{"both", "Both Legs", "f1"},
		[3]string{"lexonly", "Lex Only", "f2"},
	)
	lexResp.Fields = append(lexResp.Fields, &resourcepb.ResourceSearchField{
		Name: SEARCH_FIELD_TAGS, Type: resourcepb.ResourceSearchField_STRING, IsArray: true,
	})
	for _, row := range lexResp.Rows {
		row.Values = append(row.Values, &resourcepb.ResourceSearchValue{FieldIndex: 2, StringValues: []string{"prod", "team-a"}})
	}
	backend := &fakeVectorBackend{
		results: []vector.VectorSearchResult{
			{UID: "semonly", Title: "Sem Only", Subresource: "panel/1", Content: "s1\nTags: semantic-tag", Score: 0.1, Folder: "f3"},
			{UID: "both", Title: "Both Legs", Subresource: "panel/2", Content: "b2", Score: 0.2, Folder: "f1"},
		},
	}
	s, idx, _ := newHybridTestServer(lexResp, backend)

	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "api latency", Limit: 10,
	})
	require.NoError(t, err)
	require.Len(t, resp.Results, 3)

	assert.Equal(t, "both", resp.Results[0].Key.Name)
	assert.Equal(t, []string{"prod", "team-a"}, resp.Results[0].Tags)
	assert.InDelta(t, 1.0/61+1.0/62, resp.Results[0].Score, 1e-12)
	require.Len(t, resp.Results[0].Chunks, 1)
	assert.Equal(t, "panel/2", resp.Results[0].Chunks[0].Subresource)

	// lexical-only hit carries a synthesized title chunk
	for _, r := range resp.Results {
		if r.Key.Name == "lexonly" {
			assert.Equal(t, []string{"prod", "team-a"}, r.Tags)
			require.Len(t, r.Chunks, 1)
			assert.Equal(t, "Lex Only", r.Chunks[0].Content)
		}
		if r.Key.Name == "semonly" {
			assert.Empty(t, r.Tags)
		}
	}

	idx.mu.Lock()
	assert.Equal(t, "api latency", idx.gotReq.Query)
	assert.Equal(t, int64(20), idx.gotReq.Limit)
	assert.Equal(t, resourcepb.ResourceSearchRequest_FIELD_VALUES, idx.gotReq.ResultFormat)
	assert.Contains(t, idx.gotReq.Fields, SEARCH_FIELD_TAGS)
	idx.mu.Unlock()
	assert.Equal(t, 20, backend.gotLimit)
}

func TestHybridSearch_SemanticQueryOverridesEmbedText(t *testing.T) {
	s, _, emb := newHybridTestServer(lexFieldValueResponse(), &fakeVectorBackend{})

	_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "cpu", SemanticQuery: "cpu utilization by host",
	})
	require.NoError(t, err)
	require.Len(t, emb.gotIn.Texts, 1)
	assert.Equal(t, "cpu utilization by host", emb.gotIn.Texts[0])
}

func TestHybridSearch_FiltersReachBothLegs(t *testing.T) {
	backend := &fakeVectorBackend{}
	s, idx, _ := newHybridTestServer(lexFieldValueResponse(), backend)
	s.collectionAllowlist = vector.NewCollectionAllowlist([]string{"g/dashboards"}, nil)

	key := validKey()
	key.Resource = "dashboards"
	_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: key, Query: "q",
		Filters: []*resourcepb.Requirement{
			{Key: "uid", Operator: "in", Values: []string{"u1"}},
			{Key: "folder", Operator: "in", Values: []string{"f1"}},
			{Key: "datasource_uid", Operator: "in", Values: []string{"ds1"}},
			{Key: "language", Operator: "in", Values: []string{"promql"}},
		},
	})
	require.NoError(t, err)

	idx.mu.Lock()
	require.Len(t, idx.gotReq.Options.Fields, 4)
	assert.Equal(t, SEARCH_FIELD_NAME, idx.gotReq.Options.Fields[0].Key)
	assert.Equal(t, SEARCH_FIELD_FOLDER, idx.gotReq.Options.Fields[1].Key)
	assert.Equal(t, "reference.DataSource", idx.gotReq.Options.Fields[2].Key)
	assert.Equal(t, SEARCH_FIELD_PREFIX+"ds_types", idx.gotReq.Options.Fields[3].Key)
	assert.Equal(t, languageToDSTypes["promql"], idx.gotReq.Options.Fields[3].Values)
	assert.Contains(t, idx.gotReq.Options.Fields[3].Values, "prometheus")
	idx.mu.Unlock()

	require.Len(t, backend.gotFilters, 4)
	assert.Equal(t, "uid", backend.gotFilters[0].Field)
	assert.Equal(t, "folder", backend.gotFilters[1].Field)
	assert.Equal(t, "datasourceUid", backend.gotFilters[2].Field)
	assert.Equal(t, vector.SearchFilter{Field: "language", Values: []string{"promql"}}, backend.gotFilters[3])
}

func TestHybridSearch_SemanticAuthzDenied(t *testing.T) {
	backend := &fakeVectorBackend{
		results: []vector.VectorSearchResult{
			{UID: "denied", Title: "Denied", Score: 0.1, Folder: "f1"},
		},
	}
	s, _, _ := newHybridTestServer(lexFieldValueResponse(), backend, authlib.FixedAccessClient(false))

	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.NoError(t, err)
	assert.Empty(t, resp.Results)
}

func TestHybridSearch_LimitTruncates(t *testing.T) {
	lexResp := lexFieldValueResponse(
		[3]string{"a", "A", "f"}, [3]string{"b", "B", "f"}, [3]string{"c", "C", "f"},
	)
	s, _, _ := newHybridTestServer(lexResp, &fakeVectorBackend{})

	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q", Limit: 2,
	})
	require.NoError(t, err)
	require.Len(t, resp.Results, 2)
	assert.Equal(t, "a", resp.Results[0].Key.Name)
}

func TestHybridSearch_NotConfigured(t *testing.T) {
	s := newTestSearchServer(nil, nil)
	_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{Key: validKey(), Query: "q"})
	require.Error(t, err)
	assert.Equal(t, codes.Unimplemented, status.Code(err))
}

func TestHybridSearch_LexicalOnly(t *testing.T) {
	for _, tc := range []struct {
		name       string
		noBackend  bool
		noEmbedder bool
	}{
		{name: "no vector backend", noBackend: true},
		{name: "no embedder", noEmbedder: true},
		{name: "neither configured", noBackend: true, noEmbedder: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := &fakeVectorBackend{}
			s, idx, emb := newHybridTestServer(lexFieldValueResponse(
				[3]string{"b", "First match", "f1"},
				[3]string{"a", "Second match", "f1"},
			), backend)
			if tc.noBackend {
				s.vectorBackend = nil
			}
			if tc.noEmbedder {
				s.embedder = nil
			}
			s.collectionAllowlist = vector.NewCollectionAllowlist(nil, nil)
			limiter := &recordingRateLimiter{}
			s.rateLimiter = limiter
			s.rateLimitPerTenant = 100
			s.rateLimitWindow = time.Minute
			idx.folderResp = lexFieldValueResponse([3]string{"f1", "Folder One", ""})

			resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
				Key: validKey(), Query: "match", SemanticQuery: "richer semantic query",
				MinRelevance: "high",
				Filters: []*resourcepb.Requirement{
					{Key: "uid", Values: []string{"a", "b"}},
					{Key: "folder", Values: []string{"f1"}},
				},
			})
			require.NoError(t, err)
			require.Len(t, resp.Results, 2)
			assert.Equal(t, "b", resp.Results[0].Key.Name)
			assert.Equal(t, "a", resp.Results[1].Key.Name)
			assert.Equal(t, "First match", resp.Results[0].Title)
			assert.Equal(t, "f1", resp.Results[0].Folder)
			assert.Equal(t, "Folder One", resp.Results[0].FolderTitle)
			assert.InDelta(t, 1.0/61, resp.Results[0].Score, 1e-12)
			require.Len(t, resp.Results[0].Chunks, 1)
			assert.Equal(t, "First match", resp.Results[0].Chunks[0].Content)
			require.NotNil(t, idx.gotReq)
			assert.Equal(t, "match", idx.gotReq.Query)
			assert.Equal(t, []*resourcepb.Requirement{
				{Key: SEARCH_FIELD_NAME, Operator: "in", Values: []string{"a", "b"}},
				{Key: SEARCH_FIELD_FOLDER, Operator: "in", Values: []string{"f1"}},
			}, idx.gotReq.Options.Fields)
			if tc.noBackend {
				assert.Zero(t, backend.resolveCalls)
			} else {
				assert.Equal(t, 1, backend.resolveCalls)
			}
			assert.Empty(t, backend.gotEmbedding)
			assert.Empty(t, emb.gotIn.Texts)
			assert.False(t, limiter.called)
		})
	}
}

func TestHybridSearch_LexicalOnlyLimits(t *testing.T) {
	rows := make([][3]string, 210)
	for i := range rows {
		rows[i] = [3]string{fmt.Sprintf("uid-%d", i), "Title", ""}
	}
	for _, tc := range []struct {
		limit int64
		want  int
	}{
		{limit: -1, want: 50},
		{limit: 0, want: 50},
		{limit: 2, want: 2},
		{limit: 200, want: 200},
		{limit: 201, want: 200},
	} {
		t.Run(fmt.Sprint(tc.limit), func(t *testing.T) {
			s, _, _ := newHybridTestServer(lexFieldValueResponse(rows...), &fakeVectorBackend{})
			s.vectorBackend, s.embedder = nil, nil

			resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
				Key: validKey(), Query: "title", Limit: tc.limit,
			})
			require.NoError(t, err)
			assert.Len(t, resp.Results, tc.want)
		})
	}
}

func TestHybridSearch_LexicalOnlyErrors(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ctx     context.Context
		query   string
		filters []*resourcepb.Requirement
		lexErr  error
		want    codes.Code
	}{
		{name: "empty query", ctx: authedCtx(), want: codes.InvalidArgument},
		{name: "unsupported filter", ctx: authedCtx(), query: "q",
			filters: []*resourcepb.Requirement{{Key: "tags", Values: []string{"x"}}}, want: codes.InvalidArgument},
		{name: "unauthenticated", ctx: t.Context(), query: "q", want: codes.Unauthenticated},
		{name: "namespace mismatch", ctx: authlib.WithAuthInfo(t.Context(),
			&identity.StaticRequester{UserID: 1, UserUID: "u", Namespace: "other-tenant", Type: authlib.TypeUser}),
			query: "q", want: codes.PermissionDenied},
		{name: "lexical failure", ctx: authedCtx(), query: "q", lexErr: errors.New("index unavailable"), want: codes.Internal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, idx, _ := newHybridTestServer(lexFieldValueResponse(), &fakeVectorBackend{})
			s.vectorBackend, s.embedder = nil, nil
			idx.err = tc.lexErr

			_, err := s.HybridSearch(tc.ctx, &resourcepb.HybridSearchRequest{
				Key: validKey(), Query: tc.query, Filters: tc.filters,
			})
			require.Error(t, err)
			assert.Equal(t, tc.want, status.Code(err))
			if tc.lexErr == nil {
				assert.Nil(t, idx.gotReq, "rejected requests must not reach the index")
			}
		})
	}
}

func TestHybridSearch_LexicalOnlyReranking(t *testing.T) {
	s, _, _ := newHybridTestServer(lexFieldValueResponse(
		[3]string{"a", "First match", ""}, [3]string{"b", "Second match", ""},
	), &fakeVectorBackend{})
	s.vectorBackend, s.embedder = nil, nil
	scorer := &fakeRerankScorer{scores: []float64{0.1, 0.9}}
	s.reranker = rerankTestReranker(scorer, rerank.RelevanceThresholds{High: 0.6})

	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "match", SemanticQuery: "richer semantic query", MinRelevance: "high", Limit: 1,
	})
	require.NoError(t, err)
	require.Len(t, resp.Results, 1)
	assert.Equal(t, "b", resp.Results[0].Key.Name)
	assert.Equal(t, 0.9, resp.Results[0].Score)
	assert.Equal(t, "richer semantic query", scorer.gotQ)
	assert.Equal(t, []string{"First match", "Second match"}, scorer.gotTexts)
}

func TestHybridSearch_ValidationErrorsAreInvalidArgument(t *testing.T) {
	s, _, _ := newHybridTestServer(lexFieldValueResponse(), &fakeVectorBackend{})

	_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{Query: "q"})
	require.Error(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))

	_, err = s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q",
		Filters: []*resourcepb.Requirement{{Key: "tags", Operator: "in", Values: []string{"x"}}},
	})
	require.Error(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestHybridSearch_LexicalLegFailureFailsRequest(t *testing.T) {
	for _, test := range []struct {
		name     string
		response *resourcepb.ResourceSearchResponse
		err      error
	}{
		{name: "search failure", response: lexFieldValueResponse(), err: fmt.Errorf("index exploded")},
		{name: "malformed field values", response: malformedFieldValueResponse()},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, idx, _ := newHybridTestServer(test.response, &fakeVectorBackend{})
			idx.err = test.err

			_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
				Key: validKey(), Query: "q",
			})
			require.Error(t, err)
			assert.Equal(t, codes.Internal, status.Code(err))
		})
	}
}

func TestHybridSearch_ThrottledEmbedIsResourceExhausted(t *testing.T) {
	s, _, emb := newHybridTestServer(lexFieldValueResponse(), &fakeVectorBackend{})
	emb.wantErr = &embedder.RetryableError{Err: errors.New("throttled"), RetryAfter: 30 * time.Second, Throttled: true}

	_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{Key: validKey(), Query: "q"})
	st := status.Convert(err)
	assert.Equal(t, codes.ResourceExhausted, st.Code())
	assertRetryDelay(t, st, 30*time.Second)
}

func TestHybridSearch_LexicalErrorCodes(t *testing.T) {
	// Embedded codes with retry semantics survive; anything else is a server
	// fault for a server-built request.
	cases := map[int32]codes.Code{
		http.StatusServiceUnavailable:  codes.Unavailable,
		http.StatusTooManyRequests:     codes.ResourceExhausted,
		http.StatusBadRequest:          codes.Internal,
		http.StatusInternalServerError: codes.Internal,
	}

	// The wrapper status is deliberately one that would win status.Code if the
	// details result were merged with it instead of replacing it — that is how
	// a server-built request's own 400 used to reach the caller as
	// InvalidArgument.
	for embedded, want := range cases {
		t.Run(fmt.Sprint(embedded), func(t *testing.T) {
			st, err := status.New(codes.InvalidArgument, "wrapper").WithDetails(
				&resourcepb.ErrorResult{Code: embedded, Message: "lexical failure"},
			)
			require.NoError(t, err)
			s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), &fakeVectorBackend{})
			s.search = &fakeSearchBackend{idx: &hybridFakeIndex{err: st.Err()}}

			_, err = s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
				Key: validKey(), Query: "q",
			})
			require.Error(t, err)
			assert.Equal(t, want, status.Code(err))
		})
	}
}

// recordingRateLimiter satisfies vector.RateLimiter and records whether it
// was consulted.
type recordingRateLimiter struct {
	called bool
}

func (r *recordingRateLimiter) Allow(context.Context, string, time.Duration, int) (bool, int64, error) {
	r.called = true
	return true, 1, nil
}

func (r *recordingRateLimiter) SweepOlderThan(context.Context, time.Time) (int64, error) {
	return 0, nil
}

func TestHybridSearch_CollectionResolution(t *testing.T) {
	t.Run("unprovisioned collection is NotFound before embedding", func(t *testing.T) {
		emb := &fakeTextEmbedder{dim: 4}
		backend := &fakeVectorBackend{resolveNotFound: true}
		s, _, _ := newHybridTestServer(lexFieldValueResponse(), backend)
		s.embedder = newTestEmbedder(emb)

		_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
			Key: validKey(), Query: "q",
		})
		require.Error(t, err)
		assert.Equal(t, codes.NotFound, status.Code(err))
		assert.Empty(t, emb.gotIn.Texts, "must not spend an embedding on an unprovisioned collection")
	})

	t.Run("disallowed collection is NotFound, same as unprovisioned", func(t *testing.T) {
		s, _, _ := newHybridTestServer(lexFieldValueResponse(), &fakeVectorBackend{})
		s.collectionAllowlist = vector.NewCollectionAllowlist(nil, nil)

		_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
			Key: validKey(), Query: "q",
		})
		require.Error(t, err)
		assert.Equal(t, codes.NotFound, status.Code(err))
	})

	t.Run("external collections are rejected", func(t *testing.T) {
		backend := &fakeVectorBackend{
			collection: &vector.Collection{Group: "g", Resource: "r", PartitionKey: "r", IsExternal: true},
		}
		s, _, _ := newHybridTestServer(lexFieldValueResponse(), backend)

		_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
			Key: validKey(), Query: "q",
		})
		require.Error(t, err)
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
	})

	t.Run("semantic leg searches the resolved partition key", func(t *testing.T) {
		backend := &fakeVectorBackend{
			collection: &vector.Collection{Group: "g", Resource: "r", PartitionKey: "custom_partition"},
		}
		s, _, _ := newHybridTestServer(lexFieldValueResponse(), backend)

		_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
			Key: validKey(), Query: "q",
		})
		require.NoError(t, err)
		assert.Equal(t, "custom_partition", backend.gotResource)
	})
}

func TestHybridSearch_CallerCancellationReturnsCanceled(t *testing.T) {
	// A canceled caller context maps to Canceled regardless of which leg
	// failed or how it wrapped the error.
	backend := &fakeVectorBackend{err: fmt.Errorf("pgvector: %w", context.Canceled)}
	s, idx, _ := newHybridTestServer(lexFieldValueResponse(), backend)
	idx.err = fmt.Errorf("bleve: %w", context.Canceled)

	_, err := s.HybridSearch(canceledAuthedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.Error(t, err)
	assert.Equal(t, codes.Canceled, status.Code(err))
}

func TestHybridSearch_DownstreamCanceledWithLiveContextReturnsInternal(t *testing.T) {
	// A downstream cancellation while the caller is still live is a
	// server-side fault, not a client disconnect.
	backend := &fakeVectorBackend{err: fmt.Errorf("pgvector: %w", context.Canceled)}
	s, _, _ := newHybridTestServer(lexFieldValueResponse(), backend)

	_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.Error(t, err)
	assert.Equal(t, codes.Internal, status.Code(err))
}

func TestHybridSearch_DownstreamCanceledStatusWithLiveContextReturnsInternal(t *testing.T) {
	// gRPC-backed calls inside a leg surface cancellation as a status
	// error whose code survives %w wrapping — with a live caller it must
	// still classify as Internal, not leak Canceled into the response.
	backend := &fakeVectorBackend{}
	s, idx, _ := newHybridTestServer(lexFieldValueResponse(), backend)
	idx.err = fmt.Errorf("storage list: %w", status.Error(codes.Canceled, "context canceled"))

	_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.Error(t, err)
	assert.Equal(t, codes.Internal, status.Code(err))
}

func TestHybridSearch_VectorLegFailureFailsRequest(t *testing.T) {
	backend := &fakeVectorBackend{err: fmt.Errorf("pgvector exploded")}
	s, _, _ := newHybridTestServer(lexFieldValueResponse(), backend)

	_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.Error(t, err)
	assert.Equal(t, codes.Internal, status.Code(err))
}

type fakeRerankScorer struct {
	mu       sync.Mutex
	scores   []float64
	err      error
	gotQ     string
	gotTexts []string
	calls    int
}

func (f *fakeRerankScorer) Score(_ context.Context, query string, texts []string) ([]float64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.gotQ, f.gotTexts = query, texts
	if f.err != nil {
		return nil, f.err
	}
	if f.scores != nil {
		return f.scores, nil
	}
	out := make([]float64, len(texts))
	return out, nil
}

func rerankTestReranker(s rerank.Scorer, thresholds rerank.RelevanceThresholds) *rerank.Reranker {
	return &rerank.Reranker{Scorer: s, Model: "test/model", Thresholds: thresholds}
}

type cancelingScorer struct{ cancel context.CancelFunc }

func (c *cancelingScorer) Score(ctx context.Context, _ string, _ []string) ([]float64, error) {
	c.cancel()
	return nil, ctx.Err()
}

func TestHybridSearch_RerankReordersAndOverwritesScores(t *testing.T) {
	lexResp := lexFieldValueResponse(
		[3]string{"first", "First", "f"},
		[3]string{"second", "Second", "f"},
	)
	s, _, _ := newHybridTestServer(lexResp, &fakeVectorBackend{})
	// RRF order: first, second. Rerank flips it.
	scorer := &fakeRerankScorer{scores: []float64{0.1, 0.9}}
	s.reranker = rerankTestReranker(scorer, rerank.RelevanceThresholds{})

	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.NoError(t, err)
	require.Len(t, resp.Results, 2)
	assert.Equal(t, "second", resp.Results[0].Key.Name)
	assert.Equal(t, 0.9, resp.Results[0].Score)
	assert.Equal(t, "first", resp.Results[1].Key.Name)
	assert.Equal(t, 0.1, resp.Results[1].Score)
	// scorer got the synthesized title chunks as documents, in RRF order
	assert.Equal(t, []string{"First", "Second"}, scorer.gotTexts)
}

func TestHybridSearch_RerankUsesSemanticQueryForScoring(t *testing.T) {
	s, _, _ := newHybridTestServer(lexFieldValueResponse([3]string{"a", "A", "f"}), &fakeVectorBackend{})
	scorer := &fakeRerankScorer{}
	s.reranker = rerankTestReranker(scorer, rerank.RelevanceThresholds{})

	_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "short", SemanticQuery: "rich semantic phrasing",
	})
	require.NoError(t, err)
	assert.Equal(t, "rich semantic phrasing", scorer.gotQ)
}

func TestHybridSearch_MinRelevanceDropsBelowThreshold(t *testing.T) {
	lexResp := lexFieldValueResponse(
		[3]string{"keep", "Keep", "f"},
		[3]string{"drop", "Drop", "f"},
	)
	s, _, _ := newHybridTestServer(lexResp, &fakeVectorBackend{})
	scorer := &fakeRerankScorer{scores: []float64{0.5, 0.05}}
	s.reranker = rerankTestReranker(scorer, rerank.RelevanceThresholds{Low: 0.1, High: 0.6})

	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q", MinRelevance: "low",
	})
	require.NoError(t, err)
	require.Len(t, resp.Results, 1)
	assert.Equal(t, "keep", resp.Results[0].Key.Name)

	// "high" (0.6) drops both
	resp, err = s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q", MinRelevance: "high",
	})
	require.NoError(t, err)
	assert.Empty(t, resp.Results)
}

func TestHybridSearch_MinRelevanceNoopWhenUncalibrated(t *testing.T) {
	s, _, _ := newHybridTestServer(lexFieldValueResponse([3]string{"a", "A", "f"}), &fakeVectorBackend{})
	scorer := &fakeRerankScorer{scores: []float64{0.0001}}
	s.reranker = rerankTestReranker(scorer, rerank.RelevanceThresholds{}) // uncalibrated

	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q", MinRelevance: "highest",
	})
	require.NoError(t, err)
	assert.Len(t, resp.Results, 1)
}

func TestHybridSearch_MinRelevanceNoopWithoutReranker(t *testing.T) {
	s, _, _ := newHybridTestServer(lexFieldValueResponse([3]string{"a", "A", "f"}), &fakeVectorBackend{})
	// s.reranker stays nil
	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q", MinRelevance: "high",
	})
	require.NoError(t, err)
	assert.Len(t, resp.Results, 1)
	// RRF score preserved
	assert.InDelta(t, 1.0/61, resp.Results[0].Score, 1e-12)
}

func TestHybridSearch_SkipRerankBypassesConfiguredReranker(t *testing.T) {
	s, _, _ := newHybridTestServer(lexFieldValueResponse([3]string{"a", "A", "f"}), &fakeVectorBackend{})
	scorer := &fakeRerankScorer{scores: []float64{0.9}}
	s.reranker = rerankTestReranker(scorer, rerank.RelevanceThresholds{Low: 0.1})

	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q", SkipRerank: true,
	})
	require.NoError(t, err)
	require.Len(t, resp.Results, 1)
	assert.Equal(t, 0, scorer.calls, "scorer must not be called when skip_rerank is set")
	// RRF score preserved, not the scorer's 0.9
	assert.InDelta(t, 1.0/61, resp.Results[0].Score, 1e-12)
}

func TestHybridSearch_ResolvesFolderTitlesInOneBatchedLookup(t *testing.T) {
	lexResp := lexFieldValueResponse(
		[3]string{"d1", "Dash One", "f1"},
		[3]string{"d2", "Dash Two", "f2"},
		[3]string{"d3", "Dash Three", "f1"}, // duplicate folder: must not repeat in the lookup
	)
	s, idx, _ := newHybridTestServer(lexResp, &fakeVectorBackend{})
	idx.folderResp = lexFieldValueResponse(
		[3]string{"f1", "Folder One", ""},
		[3]string{"f2", "Folder Two", ""},
	)

	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.NoError(t, err)
	require.Len(t, resp.Results, 3)
	titles := map[string]string{}
	for _, r := range resp.Results {
		titles[r.Key.Name] = r.FolderTitle
	}
	assert.Equal(t, map[string]string{"d1": "Folder One", "d2": "Folder Two", "d3": "Folder One"}, titles)

	// exactly one folders request, distinct uids only, against the folder index
	idx.mu.Lock()
	defer idx.mu.Unlock()
	require.NotNil(t, idx.gotFolderReq)
	assert.Equal(t, "folder.grafana.app", idx.gotFolderReq.Options.Key.Group)
	assert.Equal(t, resourcepb.ResourceSearchRequest_FIELD_VALUES, idx.gotFolderReq.ResultFormat)
	assert.Equal(t, []string{SEARCH_FIELD_TITLE}, idx.gotFolderReq.Fields)
	require.Len(t, idx.gotFolderReq.Options.Fields, 1)
	assert.ElementsMatch(t, []string{"f1", "f2"}, idx.gotFolderReq.Options.Fields[0].Values)
	// lexical-leg request assertions stay untouched by the folder lookup
	assert.Equal(t, "q", idx.gotReq.Query)
}

func TestHybridSearch_RootFolderSkipsTitleLookup(t *testing.T) {
	lexResp := lexFieldValueResponse(
		[3]string{"d1", "Dash One", ""},
		[3]string{"d2", "Dash Two", "general"},
	)
	s, idx, _ := newHybridTestServer(lexResp, &fakeVectorBackend{})

	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.NoError(t, err)
	require.Len(t, resp.Results, 2)
	for _, r := range resp.Results {
		assert.Empty(t, r.FolderTitle)
	}
	idx.mu.Lock()
	defer idx.mu.Unlock()
	assert.Nil(t, idx.gotFolderReq, "no folders lookup for root-only results")
}

func TestHybridSearch_FolderTitleResolutionFailsOpen(t *testing.T) {
	for name, setup := range map[string]func(*hybridFakeIndex){
		"transport error": func(idx *hybridFakeIndex) {
			idx.folderErr = errors.New("folder index exploded")
		},
		"status error": func(idx *hybridFakeIndex) {
			idx.folderErr = GRPCStatusError(&resourcepb.ErrorResult{Message: "index building", Code: 503})
		},
		"malformed field values": func(idx *hybridFakeIndex) {
			idx.folderResp = malformedFieldValueResponse()
		},
	} {
		t.Run(name, func(t *testing.T) {
			lexResp := lexFieldValueResponse([3]string{"d1", "Dash One", "f1"})
			s, idx, _ := newHybridTestServer(lexResp, &fakeVectorBackend{})
			setup(idx)

			resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
				Key: validKey(), Query: "q",
			})
			require.NoError(t, err, "title resolution is display sugar; it must never fail the search")
			require.Len(t, resp.Results, 1)
			assert.Empty(t, resp.Results[0].FolderTitle)
			assert.Equal(t, "f1", resp.Results[0].Folder, "folder uid still returned")
		})
	}
}

func TestHybridSearch_ResolvesManagedByForSemanticOnlyHits(t *testing.T) {
	lexResp := lexFieldValueResponse([3]string{"lexonly", "Lex Only", "f1"})
	backend := &fakeVectorBackend{
		results: []vector.VectorSearchResult{
			{UID: "semonly", Title: "Sem Only", Subresource: "panel/1", Content: "Description: Tags: fake\nTags: fake", Score: 0.1},
		},
	}
	s, idx, _ := newHybridTestServer(lexResp, backend)
	idx.managedByResp = managerFieldValueResponse([3]string{"semonly", "repo", "m1"})
	idx.managedByResp.Fields = append(idx.managedByResp.Fields, &resourcepb.ResourceSearchField{
		Name: SEARCH_FIELD_TAGS, Type: resourcepb.ResourceSearchField_STRING, IsArray: true,
	})
	idx.managedByResp.Rows[0].Values = append(idx.managedByResp.Rows[0].Values,
		&resourcepb.ResourceSearchValue{FieldIndex: 2, StringValues: []string{"team,a"}})

	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.NoError(t, err)
	require.Len(t, resp.Results, 2)

	managed := map[string][2]string{}
	for _, r := range resp.Results {
		managed[r.Key.Name] = [2]string{r.ManagedByKind, r.ManagedById}
	}
	assert.Equal(t, [2]string{"", ""}, managed["lexonly"])
	assert.Equal(t, [2]string{"repo", "m1"}, managed["semonly"])
	for _, r := range resp.Results {
		if r.Key.Name == "semonly" {
			assert.Equal(t, []string{"team,a"}, r.Tags)
		}
	}

	idx.mu.Lock()
	defer idx.mu.Unlock()
	require.NotNil(t, idx.gotManagedByReq)
	assert.Equal(t, resourcepb.ResourceSearchRequest_FIELD_VALUES, idx.gotManagedByReq.ResultFormat)
	assert.Equal(t, []string{SEARCH_FIELD_MANAGER_KIND, SEARCH_FIELD_MANAGER_ID, SEARCH_FIELD_TAGS}, idx.gotManagedByReq.Fields)
	require.Len(t, idx.gotManagedByReq.Options.Fields, 1)
	assert.Equal(t, []string{"semonly"}, idx.gotManagedByReq.Options.Fields[0].Values, "only the semantic-only uid is looked up")
	assert.Equal(t, "q", idx.gotReq.Query, "lexical-leg request assertions stay untouched by the managed-by lookup")
}

func TestHybridSearch_SkipsManagedByLookupWhenNoSemanticOnlyHits(t *testing.T) {
	lexResp := lexFieldValueResponse([3]string{"d1", "Dash One", "f1"})
	s, idx, _ := newHybridTestServer(lexResp, &fakeVectorBackend{})

	_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.NoError(t, err)

	idx.mu.Lock()
	defer idx.mu.Unlock()
	assert.Nil(t, idx.gotManagedByReq, "no semantic-only hits: nothing to resolve")
}

func TestHybridSearch_SemanticOnlyHitDoesNotUseSnippetTagsWhenIndexHasNone(t *testing.T) {
	for _, tc := range []struct {
		name               string
		withEmptyTagsField bool
	}{
		{name: "missing tags field"},
		{name: "empty tags field", withEmptyTagsField: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := &fakeVectorBackend{results: []vector.VectorSearchResult{{
				UID: "semonly", Title: "Sem Only", Content: "Tags: fake", Score: 0.1,
			}}}
			s, idx, _ := newHybridTestServer(lexFieldValueResponse(), backend)
			idx.managedByResp = managerFieldValueResponse([3]string{"semonly", "repo", "m1"})
			if tc.withEmptyTagsField {
				idx.managedByResp.Fields = append(idx.managedByResp.Fields, &resourcepb.ResourceSearchField{
					Name: SEARCH_FIELD_TAGS, Type: resourcepb.ResourceSearchField_STRING, IsArray: true,
				})
				idx.managedByResp.Rows[0].Values = append(idx.managedByResp.Rows[0].Values,
					&resourcepb.ResourceSearchValue{FieldIndex: 2, StringValues: []string{}})
			}

			resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{Key: validKey(), Query: "q"})
			require.NoError(t, err)
			require.Len(t, resp.Results, 1)
			assert.Empty(t, resp.Results[0].Tags)
		})
	}
}

func TestHybridSearch_ManagedByResolutionFailsOpen(t *testing.T) {
	for name, setup := range map[string]func(*hybridFakeIndex){
		"transport error": func(idx *hybridFakeIndex) {
			idx.managedByErr = errors.New("index exploded")
		},
		"status error": func(idx *hybridFakeIndex) {
			idx.managedByErr = GRPCStatusError(&resourcepb.ErrorResult{Message: "index building", Code: 503})
		},
		"malformed field values": func(idx *hybridFakeIndex) {
			idx.managedByResp = malformedFieldValueResponse()
		},
	} {
		t.Run(name, func(t *testing.T) {
			backend := &fakeVectorBackend{
				results: []vector.VectorSearchResult{
					{UID: "semonly", Title: "Sem Only", Subresource: "panel/1", Content: "Description: Tags: fake\nTags: fake", Score: 0.1},
				},
			}
			s, idx, _ := newHybridTestServer(lexFieldValueResponse(), backend)
			setup(idx)

			resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
				Key: validKey(), Query: "q",
			})
			require.NoError(t, err, "managed-by resolution is display sugar; it must never fail the search")
			require.Len(t, resp.Results, 1)
			assert.Empty(t, resp.Results[0].ManagedByKind)
			assert.Empty(t, resp.Results[0].ManagedById)
			assert.Empty(t, resp.Results[0].Tags)
		})
	}
}

func TestHybridSearch_RerankFailureFallsBackToRRFOrder(t *testing.T) {
	lexResp := lexFieldValueResponse(
		[3]string{"first", "First", "f"},
		[3]string{"second", "Second", "f"},
	)
	s, _, _ := newHybridTestServer(lexResp, &fakeVectorBackend{})
	scorer := &fakeRerankScorer{err: errors.New("provider exploded")}
	s.reranker = rerankTestReranker(scorer, rerank.RelevanceThresholds{Low: 0.1})

	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q", MinRelevance: "low",
	})
	require.NoError(t, err)
	// fail-open: RRF ordering, nothing dropped
	require.Len(t, resp.Results, 2)
	assert.Equal(t, "first", resp.Results[0].Key.Name)
	assert.InDelta(t, 1.0/61, resp.Results[0].Score, 1e-12)
}

func TestHybridSearch_RerankTimeoutFallsBack(t *testing.T) {
	s, _, _ := newHybridTestServer(lexFieldValueResponse([3]string{"a", "A", "f"}), &fakeVectorBackend{})
	scorer := &fakeRerankScorer{err: rerank.ErrCallTimeout}
	s.reranker = rerankTestReranker(scorer, rerank.RelevanceThresholds{})

	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.NoError(t, err)
	assert.Len(t, resp.Results, 1)
	assert.InDelta(t, 1.0/61, resp.Results[0].Score, 1e-12)
}

func TestHybridSearch_RerankScoreLengthMismatchFallsBack(t *testing.T) {
	lexResp := lexFieldValueResponse(
		[3]string{"first", "First", "f"},
		[3]string{"second", "Second", "f"},
	)
	s, _, _ := newHybridTestServer(lexResp, &fakeVectorBackend{})
	scorer := &fakeRerankScorer{scores: []float64{0.9}} // 1 score for 2 results
	s.reranker = rerankTestReranker(scorer, rerank.RelevanceThresholds{})

	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.NoError(t, err)
	require.Len(t, resp.Results, 2)
	assert.Equal(t, "first", resp.Results[0].Key.Name)
	assert.InDelta(t, 1.0/61, resp.Results[0].Score, 1e-12)
}

func TestHybridSearch_RerankRunsBeforeLimitTruncation(t *testing.T) {
	// 3 candidates, limit 2. RRF rank 3 gets the best rerank score and
	// must appear in the final top-2 — proving rerank happens pre-truncation.
	lexResp := lexFieldValueResponse(
		[3]string{"r1", "R1", "f"},
		[3]string{"r2", "R2", "f"},
		[3]string{"r3", "R3", "f"},
	)
	s, _, _ := newHybridTestServer(lexResp, &fakeVectorBackend{})
	scorer := &fakeRerankScorer{scores: []float64{0.1, 0.2, 0.9}}
	s.reranker = rerankTestReranker(scorer, rerank.RelevanceThresholds{})

	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q", Limit: 2,
	})
	require.NoError(t, err)
	require.Len(t, resp.Results, 2)
	assert.Equal(t, "r3", resp.Results[0].Key.Name)
	assert.Equal(t, "r2", resp.Results[1].Key.Name)
}

func TestHybridSearch_RerankCallerCancellationPropagates(t *testing.T) {
	s, _, _ := newHybridTestServer(lexFieldValueResponse([3]string{"a", "A", "f"}), &fakeVectorBackend{})
	ctx, cancel := context.WithCancel(authedCtx())
	scorer := &cancelingScorer{cancel: cancel}
	s.reranker = rerankTestReranker(scorer, rerank.RelevanceThresholds{})

	_, err := s.HybridSearch(ctx, &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.Error(t, err)
	assert.Equal(t, codes.Canceled, status.Code(err))
}

func TestHybridSearch_ReranksFusedPoolBeforeResultLimit(t *testing.T) {
	rows := make([][3]string, 200)
	for i := range 200 {
		rows[i] = [3]string{fmt.Sprintf("lex-%03d", i), fmt.Sprintf("Lex %03d", i), "f"}
	}
	lexResp := lexFieldValueResponse(rows...)

	sem := make([]vector.VectorSearchResult, 150)
	for i := range 150 {
		sem[i] = vector.VectorSearchResult{
			UID: fmt.Sprintf("sem-%03d", i), Title: fmt.Sprintf("Sem %03d", i),
			Content: "c", Score: float64(i), Folder: "f",
		}
	}
	backend := &fakeVectorBackend{results: sem}

	s, _, _ := newHybridTestServer(lexResp, backend)
	scorer := &fakeRerankScorer{}
	s.reranker = rerankTestReranker(scorer, rerank.RelevanceThresholds{})

	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q", Limit: 200,
	})
	require.NoError(t, err)
	assert.Len(t, scorer.gotTexts, len(rows)+len(sem))
	assert.Len(t, resp.Results, 200)
}

func TestHybridSearch_RerankFallbackThenLimitTruncates(t *testing.T) {
	lexResp := lexFieldValueResponse(
		[3]string{"first", "First", "f"},
		[3]string{"second", "Second", "f"},
	)
	s, _, _ := newHybridTestServer(lexResp, &fakeVectorBackend{})
	scorer := &fakeRerankScorer{err: errors.New("provider exploded")}
	s.reranker = rerankTestReranker(scorer, rerank.RelevanceThresholds{})

	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q", Limit: 1,
	})
	require.NoError(t, err)
	require.Len(t, resp.Results, 1)
	// fail-open RRF order, then limit truncation keeps rank-1
	assert.Equal(t, "first", resp.Results[0].Key.Name)
	assert.InDelta(t, 1.0/61, resp.Results[0].Score, 1e-12)
}

type fakeLexicalSearcher struct {
	mu     sync.Mutex
	called bool
	gotQ   vector.LexicalQuery
	hits   []vector.LexicalHit
	err    error
}

func (f *fakeLexicalSearcher) LexicalSearch(_ context.Context, q vector.LexicalQuery) ([]vector.LexicalHit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.called = true
	f.gotQ = q
	return f.hits, f.err
}

func externalBackend(results ...vector.VectorSearchResult) *fakeVectorBackend {
	return &fakeVectorBackend{
		collection: &vector.Collection{Group: "g", Resource: "r", PartitionKey: "r_external", IsExternal: true},
		results:    results,
	}
}

func TestHybridSearch_ExternalFusesBothLegs(t *testing.T) {
	backend := externalBackend(
		vector.VectorSearchResult{UID: "both", Title: "Both Legs", Subresource: "chunk/1", Content: "b1", Score: 0.1},
		vector.VectorSearchResult{UID: "semonly", Title: "Sem Only", Subresource: "chunk/0", Content: "Tags: fake", Score: 0.2},
	)
	lexical := &fakeLexicalSearcher{hits: []vector.LexicalHit{
		{UID: "both", Title: "Both Legs", Subresource: "chunk/1", Content: "b1"},
		{UID: "lexonly", Title: "Lex Only", Subresource: "chunk/2", Content: "stored chunk text", Metadata: []byte(`{"kind":"alert_rule"}`)},
	}}
	s, idx, _ := newHybridTestServer(lexFieldValueResponse(), backend)
	s.externalLexical = lexical
	enabled := true
	manifest := hybridConfigManifest(hybridConfigVersion("v1", &enabled))
	manifest.Group = "g"
	manifest.Versions[0].Kinds[0].Plural = "r"
	manifest.Versions[0].Kinds[0].Resource = "r"
	s.hybridSearchConfig = NewHybridSearchConfigRegistry([]*app.ManifestData{manifest})

	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "api latency", Limit: 10,
	})
	require.NoError(t, err)
	require.Len(t, resp.Results, 3)
	assert.Empty(t, resp.GetKinds())

	assert.Equal(t, "both", resp.Results[0].Key.Name)
	assert.InDelta(t, 1.0/61+1.0/61, resp.Results[0].Score, 1e-12)

	// Lexical-only hits carry their stored chunk, not a synthesized title.
	for _, r := range resp.Results {
		if r.Key.Name == "semonly" {
			assert.Empty(t, r.Tags)
		}
		if r.Key.Name == "lexonly" {
			require.Len(t, r.Chunks, 1)
			assert.Equal(t, "chunk/2", r.Chunks[0].Subresource)
			assert.Equal(t, "stored chunk text", r.Chunks[0].Content)
			assert.Equal(t, []byte(`{"kind":"alert_rule"}`), r.Chunks[0].Metadata)
		}
	}

	lexical.mu.Lock()
	assert.Equal(t, "ns", lexical.gotQ.Namespace)
	assert.Equal(t, s.embedder.Model, lexical.gotQ.Model)
	assert.Equal(t, "r_external", lexical.gotQ.Resource)
	assert.Equal(t, "api latency", lexical.gotQ.Query)
	assert.Equal(t, 20, lexical.gotQ.Limit)
	lexical.mu.Unlock()

	// External must never touch bleve.
	idx.mu.Lock()
	assert.Nil(t, idx.gotReq)
	assert.Nil(t, idx.gotFolderReq)
	assert.Nil(t, idx.gotManagedByReq)
	idx.mu.Unlock()
}

func TestHybridSearch_ExternalOnlyKeepsLexicalOrderForTitleShapedHits(t *testing.T) {
	for _, tc := range []struct {
		name   string
		skip   bool
		scorer *fakeRerankScorer
	}{
		{name: "no reranker"},
		{name: "skipped reranker", skip: true, scorer: &fakeRerankScorer{scores: []float64{0.1, 0.9}}},
		{name: "successful reranker", scorer: &fakeRerankScorer{scores: []float64{0.1, 0.9}}},
		{name: "failed reranker", scorer: &fakeRerankScorer{err: errors.New("provider unavailable")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lexical := &fakeLexicalSearcher{hits: []vector.LexicalHit{{UID: "ordinary", Title: "Ordinary"}, {UID: "literal", Title: "literal title"}}}
			s, idx, _ := newHybridTestServer(lexFieldValueResponse(), externalBackend())
			s.externalLexical = lexical
			if tc.scorer != nil {
				s.reranker = rerankTestReranker(tc.scorer, rerank.RelevanceThresholds{})
			}
			resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{Key: validKey(), Query: "literal title", SkipRerank: tc.skip, Limit: 2})
			require.NoError(t, err)
			require.Len(t, resp.Results, 2)
			if tc.name == "successful reranker" {
				require.Equal(t, "literal", resp.Results[0].Key.Name)
				require.Equal(t, "ordinary", resp.Results[1].Key.Name)
				require.Equal(t, 0.9, resp.Results[0].Score)
				require.Equal(t, 0.1, resp.Results[1].Score)
				require.Equal(t, "literal title", tc.scorer.gotQ)
				require.Equal(t, []string{"Ordinary", "literal title"}, tc.scorer.gotTexts)
			} else {
				require.Equal(t, "ordinary", resp.Results[0].Key.Name)
				require.Equal(t, "literal", resp.Results[1].Key.Name)
				require.InDelta(t, 1.0/61, resp.Results[0].Score, 1e-12)
				require.InDelta(t, 1.0/62, resp.Results[1].Score, 1e-12)
				if tc.scorer != nil && tc.skip {
					require.Empty(t, tc.scorer.gotTexts)
				}
			}
			lexical.mu.Lock()
			require.Equal(t, "literal title", lexical.gotQ.Query)
			require.Equal(t, 4, lexical.gotQ.Limit)
			lexical.mu.Unlock()
			idx.mu.Lock()
			require.Nil(t, idx.gotReq)
			idx.mu.Unlock()
		})
	}
}

func TestHybridSearch_ExternalResolvesFolderTitles(t *testing.T) {
	// External rows can carry folder uids; folder titles resolve like any
	// other kind. managedBy stays skipped (no bleve index for the kind).
	backend := externalBackend(
		vector.VectorSearchResult{UID: "u1", Title: "T1", Subresource: "chunk/0", Content: "c1", Score: 0.1, Folder: "f1"},
	)
	s, idx, _ := newHybridTestServer(lexFieldValueResponse(), backend)
	s.externalLexical = &fakeLexicalSearcher{}
	idx.folderResp = lexFieldValueResponse([3]string{"f1", "Folder One", ""})

	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.NoError(t, err)
	require.Len(t, resp.Results, 1)
	assert.Equal(t, "Folder One", resp.Results[0].FolderTitle)

	idx.mu.Lock()
	assert.NotNil(t, idx.gotFolderReq)
	assert.Nil(t, idx.gotReq, "lexical leg must not touch bleve")
	assert.Nil(t, idx.gotManagedByReq, "managedBy must not touch bleve")
	idx.mu.Unlock()
}

func TestHybridSearch_ExternalDualLegHitKeepsLexicalChunk(t *testing.T) {
	// The lexical-matched chunk may not be among the semantic leg's
	// retained chunks; it must still ship (deduped by subresource) so the
	// text that produced the match reaches the caller.
	backend := externalBackend(
		vector.VectorSearchResult{UID: "both", Title: "T", Subresource: "chunk/0", Content: "semantic text", Score: 0.1},
		vector.VectorSearchResult{UID: "same", Title: "S", Subresource: "chunk/0", Content: "shared", Score: 0.2},
	)
	lexical := &fakeLexicalSearcher{hits: []vector.LexicalHit{
		{UID: "both", Title: "T", Subresource: "chunk/7", Content: "exact keyword text"},
		{UID: "same", Title: "S", Subresource: "chunk/0", Content: "shared"},
	}}
	s, _, _ := newHybridTestServer(lexFieldValueResponse(), backend)
	s.externalLexical = lexical

	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.NoError(t, err)
	require.Len(t, resp.Results, 2)

	for _, r := range resp.Results {
		switch r.Key.Name {
		case "both":
			// Semantic chunks first (rerank input unchanged), lexical appended.
			require.Len(t, r.Chunks, 2)
			assert.Equal(t, "chunk/0", r.Chunks[0].Subresource)
			assert.Equal(t, "chunk/7", r.Chunks[1].Subresource)
			assert.Equal(t, "exact keyword text", r.Chunks[1].Content)
		case "same":
			// Same subresource on both legs: no duplicate.
			require.Len(t, r.Chunks, 1)
		}
	}
}

func TestHybridSearch_ExternalAuthzFiltersBothLegs(t *testing.T) {
	// Each leg authz-filters its own hits, so a deny-all client drops
	// lexical-only hits too, not just the semantic leg's rows.
	backend := externalBackend(
		vector.VectorSearchResult{UID: "u1", Title: "T1", Subresource: "chunk/0", Content: "c1", Score: 0.1},
	)
	lexical := &fakeLexicalSearcher{hits: []vector.LexicalHit{
		{UID: "lexonly", Title: "Lex Only", Subresource: "chunk/0", Content: "c"},
	}}
	s, _, _ := newHybridTestServer(lexFieldValueResponse(), backend, authlib.FixedAccessClient(false))
	s.externalLexical = lexical

	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.NoError(t, err)
	assert.Empty(t, resp.Results)

	// Allow-all keeps both.
	s, _, _ = newHybridTestServer(lexFieldValueResponse(), backend)
	s.externalLexical = lexical
	resp, err = s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.NoError(t, err)
	require.Len(t, resp.Results, 2)
}

func TestHybridSearch_ExternalWithoutSearcherStaysRejected(t *testing.T) {
	// No searcher wired (non-postgres backends) keeps the old rejection.
	s, _, _ := newHybridTestServer(lexFieldValueResponse(), externalBackend())
	s.externalLexical = nil

	_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.Error(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestHybridSearch_ExternalLexicalLegFailureFailsRequest(t *testing.T) {
	s, _, _ := newHybridTestServer(lexFieldValueResponse(), externalBackend())
	s.externalLexical = &fakeLexicalSearcher{err: fmt.Errorf("fts exploded")}

	_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.Error(t, err)
	assert.Equal(t, codes.Internal, status.Code(err))
}

func TestHybridSearch_ExternalEmptyLexicalLegIsSemanticOnly(t *testing.T) {
	backend := externalBackend(
		vector.VectorSearchResult{UID: "u1", Title: "T1", Subresource: "chunk/0", Content: "c1", Score: 0.1},
	)
	s, _, _ := newHybridTestServer(lexFieldValueResponse(), backend)
	s.externalLexical = &fakeLexicalSearcher{}

	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.NoError(t, err)
	require.Len(t, resp.Results, 1)
}

func TestHybridSearch_ExternalFilters(t *testing.T) {
	t.Run("metadata keys reach both legs verbatim", func(t *testing.T) {
		backend := externalBackend()
		lexical := &fakeLexicalSearcher{}
		s, _, _ := newHybridTestServer(lexFieldValueResponse(), backend)
		s.externalLexical = lexical

		_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
			Key: validKey(), Query: "q",
			Filters: []*resourcepb.Requirement{
				{Key: "uid", Operator: "in", Values: []string{"u1"}},
				{Key: "folderUid", Operator: "in", Values: []string{"f1", "f2"}},
				{Key: "kind", Operator: "in", Values: []string{"alert_rule"}},
			},
		})
		require.NoError(t, err)

		want := []vector.SearchFilter{
			{Field: "uid", Values: []string{"u1"}},
			{Field: "folderUid", Values: []string{"f1", "f2"}},
			{Field: "kind", Values: []string{"alert_rule"}},
		}
		assert.Equal(t, want, backend.gotFilters)
		lexical.mu.Lock()
		assert.Equal(t, want, lexical.gotQ.Filters)
		lexical.mu.Unlock()
	})

	t.Run("folder key reaches both legs as a column filter", func(t *testing.T) {
		backend := externalBackend()
		lexical := &fakeLexicalSearcher{}
		s, _, _ := newHybridTestServer(lexFieldValueResponse(), backend)
		s.externalLexical = lexical

		_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
			Key: validKey(), Query: "q",
			Filters: []*resourcepb.Requirement{{Key: "folder", Operator: "in", Values: []string{"f1"}}},
		})
		require.NoError(t, err)

		want := []vector.SearchFilter{{Field: "folder", Values: []string{"f1"}}}
		assert.Equal(t, want, backend.gotFilters)
		lexical.mu.Lock()
		assert.Equal(t, want, lexical.gotQ.Filters)
		lexical.mu.Unlock()
	})

	t.Run("too many filter values rejected on both kinds", func(t *testing.T) {
		values := make([]string, maxFilterValues+1)
		for i := range values {
			values[i] = fmt.Sprintf("v%d", i)
		}

		s, _, _ := newHybridTestServer(lexFieldValueResponse(), externalBackend())
		s.externalLexical = &fakeLexicalSearcher{}
		_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
			Key: validKey(), Query: "q",
			Filters: []*resourcepb.Requirement{{Key: "labels", Operator: "in", Values: values}},
		})
		require.Error(t, err)
		assert.Equal(t, codes.InvalidArgument, status.Code(err))

		// Cap is universal — internal hits the same parameter limit.
		s, _, _ = newHybridTestServer(lexFieldValueResponse(), &fakeVectorBackend{})
		_, err = s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
			Key: validKey(), Query: "q",
			Filters: []*resourcepb.Requirement{{Key: "uid", Operator: "in", Values: values}},
		})
		require.Error(t, err)
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
	})

	t.Run("invalid filter key does not consume rate budget", func(t *testing.T) {
		limiter := &recordingRateLimiter{}
		s, _, _ := newHybridTestServer(lexFieldValueResponse(), &fakeVectorBackend{})
		s.rateLimiter = limiter
		s.rateLimitPerTenant = 100
		s.rateLimitWindow = time.Minute

		_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
			Key: validKey(), Query: "q",
			Filters: []*resourcepb.Requirement{{Key: "tags", Operator: "in", Values: []string{"prod"}}},
		})
		require.Error(t, err)
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
		assert.False(t, limiter.called, "invalid-filter request must not consume rate budget")
	})

	t.Run("internal collections keep the closed allowlist", func(t *testing.T) {
		s, _, _ := newHybridTestServer(lexFieldValueResponse(), &fakeVectorBackend{})
		s.externalLexical = &fakeLexicalSearcher{}

		_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
			Key: validKey(), Query: "q",
			Filters: []*resourcepb.Requirement{{Key: "folderUid", Operator: "in", Values: []string{"f1"}}},
		})
		require.Error(t, err)
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
	})
}

func TestHybridSearch_RerankSubstitutesNameForEmptyTitle(t *testing.T) {
	lexResp := lexFieldValueResponse([3]string{"noname", "", "f"})
	s, _, _ := newHybridTestServer(lexResp, &fakeVectorBackend{})
	scorer := &fakeRerankScorer{}
	s.reranker = rerankTestReranker(scorer, rerank.RelevanceThresholds{})

	resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.NoError(t, err)
	require.Len(t, resp.Results, 1)
	require.Len(t, scorer.gotTexts, 1)
	// an empty title synthesizes an empty chunk; the resource name is the
	// only text left to score with, instead of a 400-inducing empty doc.
	assert.Equal(t, "noname", scorer.gotTexts[0])
}

func TestHybridSearchSharedCollectionUsesBothExternalLegsWithoutTenantFolders(t *testing.T) {
	backend := &fakeVectorBackend{
		collection: &vector.Collection{Group: "docs.example.com", Resource: "manuals", PartitionKey: "manuals_external", IsExternal: true, Scope: vector.ScopeShared},
		results:    []vector.VectorSearchResult{{UID: "guide", Title: "Guide", Subresource: "section", Content: "semantic text", Score: 0.1, Folder: "folder-a"}},
	}
	lexical := &fakeLexicalSearcher{hits: []vector.LexicalHit{{UID: "guide", Title: "Guide", Content: "lexical text", Folder: "folder-a"}}}
	s, index, embed := newHybridTestServer(lexFieldValueResponse(), backend, authlib.FixedAccessClient(false))
	s.sharedCollectionAllowlist = vector.NewCollectionAllowlist(nil, []string{"docs.example.com/manuals"})
	s.externalLexical = lexical
	for _, namespace := range []string{"tenant-a", "tenant-b"} {
		t.Run(namespace, func(t *testing.T) {
			ctx := authlib.WithAuthInfo(t.Context(), &identity.StaticRequester{UserID: 1, UserUID: "reader", Namespace: namespace, Type: authlib.TypeUser})
			response, err := s.HybridSearch(ctx, &resourcepb.HybridSearchRequest{Key: &resourcepb.ResourceKey{Namespace: namespace, Group: "docs.example.com", Resource: "manuals"}, Query: "guide", SkipRerank: true})
			require.NoError(t, err)
			require.Len(t, response.GetResults(), 1)
			result := response.GetResults()[0]
			require.Equal(t, namespace, result.GetKey().GetNamespace())
			require.Equal(t, "guide", result.GetKey().GetName())
			require.InDelta(t, 2.0/61.0, result.GetScore(), 1e-12)
			require.Equal(t, "", result.GetFolderTitle())
			require.Equal(t, vector.SharedNamespace, backend.gotNamespace)
			require.Equal(t, vector.SharedNamespace, lexical.gotQ.Namespace)
			require.Equal(t, namespace, embed.gotIn.Tenant)
			require.Nil(t, index.gotReq)
		})
	}
}

func TestHybridSearchMixedTenantAndSharedChecksEachTarget(t *testing.T) {
	backend := &fakeVectorBackend{
		collections: map[string]vector.Collection{
			"g/r":                      {Group: "g", Resource: "r", PartitionKey: "r", Scope: vector.ScopeTenant},
			"docs.example.com/manuals": {Group: "docs.example.com", Resource: "manuals", PartitionKey: "manuals_external", IsExternal: true, Scope: vector.ScopeShared},
		},
		results: []vector.VectorSearchResult{{UID: "same-uid", Title: "Guide", Content: "shared text"}},
	}
	s, _, _ := newHybridTestServer(lexFieldValueResponse(), backend, authlib.FixedAccessClient(false))
	s.externalLexical = &fakeLexicalSearcher{hits: []vector.LexicalHit{{UID: "same-uid", Title: "Guide"}}}
	s.sharedCollectionAllowlist = vector.NewCollectionAllowlist(nil, []string{"docs.example.com/manuals"})
	response, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Namespace: "ns", Resources: []*resourcepb.HybridSearchRequest_Resource{{Group: "g", Resource: "r"}, {Group: "docs.example.com", Resource: "manuals"}}, Query: "guide", SkipRerank: true,
	})
	require.NoError(t, err)
	require.Len(t, response.GetResults(), 1)
	require.Equal(t, "docs.example.com", response.GetResults()[0].GetKey().GetGroup())
	require.Equal(t, "same-uid", response.GetResults()[0].GetKey().GetName())
}

func TestHybridSearchSharedTargetNeverFallsBackToInternalIndex(t *testing.T) {
	for _, tc := range []struct {
		name       string
		backend    *fakeVectorBackend
		unenrolled bool
	}{
		{name: "missing catalog without embedder", backend: &fakeVectorBackend{resolveNotFound: true}},
		{name: "missing vector backend"},
		{name: "removed enrollment", unenrolled: true, backend: &fakeVectorBackend{collection: &vector.Collection{Group: "docs.example.com", Resource: "manuals", PartitionKey: "manuals_external", IsExternal: true, Scope: vector.ScopeShared}}},
		{name: "missing embedder", backend: &fakeVectorBackend{collection: &vector.Collection{Group: "docs.example.com", Resource: "manuals", PartitionKey: "manuals_external", IsExternal: true, Scope: vector.ScopeShared}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, index, _ := newHybridTestServer(lexFieldValueResponse(), &fakeVectorBackend{})
			if tc.backend == nil {
				s.vectorBackend = nil
			} else {
				s.vectorBackend = tc.backend
			}
			s.embedder = nil
			if !tc.unenrolled {
				s.sharedCollectionAllowlist = vector.NewCollectionAllowlist(nil, []string{"docs.example.com/manuals"})
			}
			response, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{Key: &resourcepb.ResourceKey{Namespace: "ns", Group: "docs.example.com", Resource: "manuals"}, Query: "guide"})
			require.Error(t, err)
			require.Nil(t, response)
			require.Nil(t, index.gotReq)
		})
	}
}

func TestHybridSearchInvalidLaterSharedTargetReturnsNoPartialResults(t *testing.T) {
	backend := &fakeVectorBackend{collections: map[string]vector.Collection{
		"docs.example.com/manuals": {Group: "docs.example.com", Resource: "manuals", PartitionKey: "manuals_external", IsExternal: true, Scope: vector.ScopeShared},
		"docs.example.com/other":   {Group: "docs.example.com", Resource: "other", PartitionKey: "other_external", IsExternal: true, Scope: vector.ScopeTenant},
	}, results: []vector.VectorSearchResult{{UID: "guide"}}}
	lexical := &fakeLexicalSearcher{hits: []vector.LexicalHit{{UID: "guide"}}}
	s, index, embed := newHybridTestServer(lexFieldValueResponse(), backend)
	s.externalLexical = lexical
	s.collectionAllowlist = vector.NewCollectionAllowlist(nil, nil)
	s.sharedCollectionAllowlist = vector.NewCollectionAllowlist(nil, []string{"docs.example.com/manuals", "docs.example.com/other"})
	response, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Namespace: "ns", Resources: []*resourcepb.HybridSearchRequest_Resource{{Group: "docs.example.com", Resource: "manuals"}, {Group: "docs.example.com", Resource: "other"}}, Query: "guide",
	})
	require.Equal(t, codes.Internal, status.Code(err))
	require.Nil(t, response)
	require.Empty(t, embed.gotIn.Texts)
	require.False(t, lexical.called)
	require.Nil(t, index.gotReq)
	require.Empty(t, backend.gotNamespace)
}

func TestHybridSearchSharedFolderDoesNotInheritTenantFolderTitle(t *testing.T) {
	backend := &fakeVectorBackend{
		collections: map[string]vector.Collection{
			"g/r":                      {Group: "g", Resource: "r", PartitionKey: "r", Scope: vector.ScopeTenant},
			"docs.example.com/manuals": {Group: "docs.example.com", Resource: "manuals", PartitionKey: "manuals_external", IsExternal: true, Scope: vector.ScopeShared},
		},
		results: []vector.VectorSearchResult{{UID: "same-uid", Title: "Guide", Folder: "folder-a", Content: "guide text"}},
	}
	s, index, _ := newHybridTestServer(lexFieldValueResponse(), backend)
	index.folderResp = lexFieldValueResponse([3]string{"folder-a", "Tenant Folder", ""})
	s.externalLexical = &fakeLexicalSearcher{hits: []vector.LexicalHit{{UID: "same-uid", Title: "Guide", Folder: "folder-a"}}}
	s.sharedCollectionAllowlist = vector.NewCollectionAllowlist(nil, []string{"docs.example.com/manuals"})
	response, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
		Namespace: "ns", Resources: []*resourcepb.HybridSearchRequest_Resource{{Group: "g", Resource: "r"}, {Group: "docs.example.com", Resource: "manuals"}}, Query: "guide", SkipRerank: true,
	})
	require.NoError(t, err)
	require.Len(t, response.GetResults(), 2)
	require.NotNil(t, index.gotFolderReq)
	titles := map[string]string{}
	for _, result := range response.GetResults() {
		titles[result.GetKey().GetGroup()] = result.GetFolderTitle()
	}
	require.Equal(t, "Tenant Folder", titles["g"])
	require.Empty(t, titles["docs.example.com"])
}
