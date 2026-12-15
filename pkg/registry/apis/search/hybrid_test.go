package search

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	grpc_retry "github.com/grpc-ecosystem/go-grpc-middleware/retry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	searchv0 "github.com/grafana/grafana/pkg/apis/search/v0alpha1"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

type fakeHybridIndexClient struct {
	request  *resourcepb.HybridSearchRequest
	response *resourcepb.HybridSearchResponse
	err      error
}

func (f *fakeHybridIndexClient) HybridSearch(_ context.Context, in *resourcepb.HybridSearchRequest, _ ...grpc.CallOption) (*resourcepb.HybridSearchResponse, error) {
	f.request = in
	return f.response, f.err
}

func hybridQuery() *searchv0.HybridSearchQuery {
	return &searchv0.HybridSearchQuery{
		TypeMeta: metav1.TypeMeta{APIVersion: searchv0.APIVERSION, Kind: searchv0.KindHybridSearchQuery},
		Query:    "cpu",
	}
}

func hybridBody(t *testing.T, q *searchv0.HybridSearchQuery) string {
	t.Helper()
	body, err := json.Marshal(q)
	require.NoError(t, err)
	return string(body)
}

func doHybridRequest(handler http.HandlerFunc, body, namespace, callerNamespace string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/search/hybrid", strings.NewReader(body))
	ctx := identity.WithRequester(r.Context(), &identity.StaticRequester{Namespace: callerNamespace})
	if namespace != "" {
		ctx = request.WithNamespace(ctx, namespace)
	}
	w := httptest.NewRecorder()
	handler(w, r.WithContext(ctx))
	return w
}

func TestHybridSearchHandler(t *testing.T) {
	client := &fakeHybridIndexClient{response: &resourcepb.HybridSearchResponse{Results: []*resourcepb.HybridSearchResult{
		{
			Key:   &resourcepb.ResourceKey{Namespace: "tenant-b", Group: testKind.group, Resource: testKind.resource, Name: "z"},
			Score: 0.9, Title: "CPU", Folder: "f1", FolderTitle: "Operations", ManagedByKind: "repo", ManagedById: "repository",
			Tags: []string{"prod", "team-a"},
			Chunks: []*resourcepb.HybridSearchChunk{
				{Subresource: "panel/7", Content: "CPU by host", Metadata: []byte(`{"language":"promql"}`)},
				{Subresource: "panel/9", Content: "CPU total"},
			},
		},
		{Key: &resourcepb.ResourceKey{Namespace: "tenant-b", Group: testKind.group, Resource: testKind.resource, Name: "a"}},
	}}}
	h := NewHybridHandler(client, noop.NewTracerProvider().Tracer(""))
	q := hybridQuery()
	q.Query = "cpu*"
	q.SemanticQuery = "CPU usage for host *"
	q.Limit = 12
	q.MinRelevance = "low"
	q.Filters = []searchv0.HybridSearchFilter{
		{Field: "uid", Values: []string{"z", "a"}},
		{Field: "folder", Values: []string{"f1"}},
		{Field: "datasource_uid", Values: []string{"prometheus"}},
		{Field: "language", Values: []string{"promql", "sql"}},
	}

	w := doHybridRequest(h.HybridSearchFor(testKind), hybridBody(t, q), "tenant-b", "tenant-a")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NotNil(t, client.request)
	assert.Equal(t, &resourcepb.ResourceKey{Namespace: "tenant-b", Group: testKind.group, Resource: testKind.resource}, client.request.Key)
	assert.Equal(t, q.Query, client.request.Query)
	assert.Equal(t, q.SemanticQuery, client.request.SemanticQuery)
	assert.Equal(t, int64(12), client.request.Limit)
	assert.Equal(t, "low", client.request.MinRelevance)
	assert.False(t, client.request.SkipRerank)
	assert.Equal(t, []*resourcepb.Requirement{
		{Key: "uid", Operator: "in", Values: []string{"z", "a"}},
		{Key: "folder", Operator: "in", Values: []string{"f1"}},
		{Key: "datasource_uid", Operator: "in", Values: []string{"prometheus"}},
		{Key: "language", Operator: "in", Values: []string{"promql", "sql"}},
	}, client.request.Filters)
	assert.JSONEq(t, `{
		"apiVersion":"search.grafana.app/v0alpha1", "kind":"HybridSearchResults",
		"items":[
			{"resource":{"group":"dashboard.grafana.app","resource":"dashboards","kind":"Dashboard","name":"z"},
			 "score":0.9,"title":"CPU","folder":"f1","folderTitle":"Operations",
			 "managedBy":{"kind":"repo","id":"repository"},
			 "tags":["prod","team-a"],
			 "chunks":[{"subresource":"panel/7","content":"CPU by host"},{"subresource":"panel/9","content":"CPU total"}]},
			{"resource":{"group":"dashboard.grafana.app","resource":"dashboards","kind":"Dashboard","name":"a"},"score":0,"title":"","folder":"","chunks":[]}
		]
	}`, w.Body.String())
}

func TestHybridSearchNamespace(t *testing.T) {
	folderKind := kindRef{group: "folder.grafana.app", version: "v1", resource: "folders", kind: "Folder"}
	for _, tc := range []struct {
		name, namespace, caller string
		wantStatus              int
	}{
		{"concrete namespace", "tenant-b", "tenant-b", http.StatusOK},
		{"wildcard identity", "tenant-b", "*", http.StatusOK},
		{"missing namespace", "", "tenant-b", http.StatusBadRequest},
		{"wildcard path", "*", "*", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &fakeHybridIndexClient{response: &resourcepb.HybridSearchResponse{}}
			h := NewHybridHandler(client, noop.NewTracerProvider().Tracer(""))
			w := doHybridRequest(h.HybridSearchFor(folderKind), hybridBody(t, hybridQuery()), tc.namespace, tc.caller)
			require.Equal(t, tc.wantStatus, w.Code, w.Body.String())
			if tc.wantStatus != http.StatusOK {
				assert.Nil(t, client.request)
				return
			}
			assert.Equal(t, &resourcepb.ResourceKey{Namespace: "tenant-b", Group: folderKind.group, Resource: folderKind.resource}, client.request.Key)
			assert.JSONEq(t, `{"apiVersion":"search.grafana.app/v0alpha1","kind":"HybridSearchResults","items":[]}`, w.Body.String())
		})
	}
}

func TestHybridSearchRejectsInvalidBody(t *testing.T) {
	valid := hybridBody(t, hybridQuery())
	with := func(fields string) string { return strings.TrimSuffix(valid, "}") + "," + fields + "}" }
	for name, body := range map[string]string{
		"empty":             "",
		"malformed":         "{",
		"array":             "[]",
		"trailing object":   valid + `{}`,
		"trailing garbage":  valid + `invalid`,
		"unknown field":     with(`"namespace":"other"`),
		"pagination":        with(`"continue":"next"`),
		"sorting":           with(`"sort":[]`),
		"facets":            with(`"facets":[]`),
		"filter operator":   with(`"filters":[{"field":"uid","values":["a"],"operator":"NotIn"}]`),
		"wrong value type":  with(`"limit":"50"`),
		"oversized request": with(`"semanticQuery":"` + strings.Repeat("a", maxRequestBody) + `"`),
	} {
		t.Run(name, func(t *testing.T) {
			client := &fakeHybridIndexClient{}
			h := NewHybridHandler(client, noop.NewTracerProvider().Tracer(""))
			w := doHybridRequest(h.HybridSearchFor(testKind), body, "default", "default")
			assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			assert.Nil(t, client.request)
		})
	}
}

func TestHybridSearchValidation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		edit  func(*searchv0.HybridSearchQuery)
		field string
	}{
		{"missing envelope", func(q *searchv0.HybridSearchQuery) { q.TypeMeta = metav1.TypeMeta{} }, "apiVersion"},
		{"wrong version", func(q *searchv0.HybridSearchQuery) { q.APIVersion = "search.grafana.app/v9" }, "apiVersion"},
		{"wrong kind", func(q *searchv0.HybridSearchQuery) { q.Kind = searchv0.KindSearchQuery }, "kind"},
		{"missing query", func(q *searchv0.HybridSearchQuery) { q.Query = "" }, "query"},
		{"blank query", func(q *searchv0.HybridSearchQuery) { q.Query = " \t" }, "query"},
		{"query byte limit", func(q *searchv0.HybridSearchQuery) { q.Query = strings.Repeat("é", 501) }, "query"},
		{"semantic byte limit", func(q *searchv0.HybridSearchQuery) { q.SemanticQuery = strings.Repeat("é", 501) }, "semanticQuery"},
		{"blank semantic query", func(q *searchv0.HybridSearchQuery) { q.SemanticQuery = " \t" }, "semanticQuery"},
		{"negative limit", func(q *searchv0.HybridSearchQuery) { q.Limit = -1 }, "limit"},
		{"unknown relevance", func(q *searchv0.HybridSearchQuery) { q.MinRelevance = "med" }, "minRelevance"},
		{"threshold without reranking", func(q *searchv0.HybridSearchQuery) { q.MinRelevance, q.SkipRerank = "low", true }, "minRelevance"},
		{"undeclared filter", func(q *searchv0.HybridSearchQuery) {
			q.Filters = []searchv0.HybridSearchFilter{{Field: "panel_type", Values: []string{"timeseries"}}}
		}, "filters[0].field"},
		{"empty filter values", func(q *searchv0.HybridSearchQuery) {
			q.Filters = []searchv0.HybridSearchFilter{{Field: "uid"}}
		}, "filters[0].values"},
		{"wildcard uid filter", func(q *searchv0.HybridSearchQuery) {
			q.Filters = []searchv0.HybridSearchFilter{{Field: "uid", Values: []string{"*"}}}
		}, "filters[0].values[0]"},
		{"wildcard folder prefix", func(q *searchv0.HybridSearchQuery) {
			q.Filters = []searchv0.HybridSearchFilter{{Field: "folder", Values: []string{"prod-*"}}}
		}, "filters[0].values[0]"},
		{"wildcard within datasource value", func(q *searchv0.HybridSearchQuery) {
			q.Filters = []searchv0.HybridSearchFilter{
				{Field: "folder", Values: []string{"prod"}},
				{Field: "datasource_uid", Values: []string{"prom", "prom*prod"}},
			}
		}, "filters[1].values[1]"},
		{"duplicate filter", func(q *searchv0.HybridSearchQuery) {
			q.Filters = []searchv0.HybridSearchFilter{{Field: "uid", Values: []string{"a"}}, {Field: "uid", Values: []string{"b"}}}
		}, "filters[1].field"},
		{"unknown language", func(q *searchv0.HybridSearchQuery) {
			q.Filters = []searchv0.HybridSearchFilter{{Field: "language", Values: []string{"cypher"}}}
		}, "filters[0].values[0]"},
		{"empty lifecycle", func(q *searchv0.HybridSearchQuery) {
			q.Filters = []searchv0.HybridSearchFilter{{Field: "lifecycle"}}
		}, "filters[0].values"},
		{"multiple lifecycle values", func(q *searchv0.HybridSearchQuery) {
			q.Filters = []searchv0.HybridSearchFilter{{Field: "lifecycle", Values: []string{"draft", "all"}}}
		}, "filters[0].values"},
		{"unsupported lifecycle", func(q *searchv0.HybridSearchQuery) {
			q.Filters = []searchv0.HybridSearchFilter{{Field: "lifecycle", Values: []string{"published"}}}
		}, "filters[0].values[0]"},
		{"duplicate lifecycle", func(q *searchv0.HybridSearchQuery) {
			q.Filters = []searchv0.HybridSearchFilter{{Field: "lifecycle", Values: []string{"draft"}}, {Field: "lifecycle", Values: []string{"all"}}}
		}, "filters[1].field"},
		{"combined filter value limit", func(q *searchv0.HybridSearchQuery) {
			q.Filters = []searchv0.HybridSearchFilter{{Field: "uid", Values: make([]string, 600)}, {Field: "folder", Values: make([]string, 401)}}
		}, "filters"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := hybridQuery()
			tc.edit(q)
			client := &fakeHybridIndexClient{}
			h := NewHybridHandler(client, noop.NewTracerProvider().Tracer(""))
			w := doHybridRequest(h.HybridSearchFor(testKind), hybridBody(t, q), "default", "default")
			assert.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
			var apiStatus metav1.Status
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &apiStatus))
			require.NotNil(t, apiStatus.Details)
			require.NotEmpty(t, apiStatus.Details.Causes)
			assert.Equal(t, tc.field, apiStatus.Details.Causes[0].Field)
			if tc.name == "combined filter value limit" {
				assert.Contains(t, apiStatus.Details.Causes[0].Message, "must not exceed 1000 values in total")
			}
			assert.Nil(t, client.request)
		})
	}
}

func TestHybridSearchLongQueriesReturnConciseErrors(t *testing.T) {
	for _, route := range []struct {
		name    string
		handler func(*HybridHandler) http.HandlerFunc
	}{
		{"resource", func(h *HybridHandler) http.HandlerFunc { return h.HybridSearchFor(testKind) }},
		{"global", func(h *HybridHandler) http.HandlerFunc {
			return h.GlobalHybridSearchFor(nil, nil, authorizer.AuthorizerFunc(func(context.Context, authorizer.Attributes) (authorizer.Decision, string, error) {
				return authorizer.DecisionAllow, "", nil
			}), []searchv0.HybridSearchResource{{Group: testKind.group, Resource: testKind.resource}}, nil)
		}},
	} {
		for _, tc := range []struct {
			name, query, semantic string
			fields                []string
		}{
			{"query", strings.Repeat("q", 3000), "", []string{"query"}},
			{"semantic", "cpu", strings.Repeat("s", 3000), []string{"semanticQuery"}},
			{"blank semantic over limit", "cpu", strings.Repeat(" ", 3000), []string{"semanticQuery"}},
			{"both", strings.Repeat("q", 3000), strings.Repeat("s", 3000), []string{"query", "semanticQuery"}},
			{"query UTF-8 boundary", strings.Repeat("é", 500) + "x", "", []string{"query"}},
			{"semantic UTF-8 boundary", "cpu", strings.Repeat("é", 500) + "x", []string{"semanticQuery"}},
		} {
			t.Run(route.name+"/"+tc.name, func(t *testing.T) {
				client := &fakeHybridIndexClient{}
				q := hybridQuery()
				q.Query, q.SemanticQuery = tc.query, tc.semantic
				w := doHybridRequest(route.handler(NewHybridHandler(client, noop.NewTracerProvider().Tracer(""))), hybridBody(t, q), "default", "default")
				require.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
				require.Less(t, w.Body.Len(), 2048)
				var apiStatus metav1.Status
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &apiStatus))
				require.NotNil(t, apiStatus.Details)
				require.Len(t, apiStatus.Details.Causes, len(tc.fields))
				for i, field := range tc.fields {
					assert.Equal(t, field, apiStatus.Details.Causes[i].Field)
					assert.Equal(t, metav1.CauseType("FieldValueTooLong"), apiStatus.Details.Causes[i].Type)
					assert.Contains(t, apiStatus.Details.Causes[i].Message, "may not be more than 1000 bytes")
				}
				assert.NotContains(t, w.Body.String(), tc.query)
				if tc.semantic != "" {
					assert.NotContains(t, w.Body.String(), tc.semantic)
				}
				assert.Nil(t, client.request)
			})
		}
		t.Run(route.name+"/UTF-8 exact limit", func(t *testing.T) {
			client := &fakeHybridIndexClient{response: &resourcepb.HybridSearchResponse{}}
			q := hybridQuery()
			q.Query, q.SemanticQuery = strings.Repeat("é", 500), strings.Repeat("é", 500)
			w := doHybridRequest(route.handler(NewHybridHandler(client, noop.NewTracerProvider().Tracer(""))), hybridBody(t, q), "default", "default")
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			require.NotNil(t, client.request)
			assert.Equal(t, q.Query, client.request.Query)
			assert.Equal(t, q.SemanticQuery, client.request.SemanticQuery)
		})
	}
}

func TestTranslateHybridSearchOptions(t *testing.T) {
	for _, tc := range []struct {
		name      string
		limit     int64
		wantLimit int64
		skip      bool
	}{
		{"defaults", 0, 50, false},
		{"one result without reranking", 1, 1, true},
		{"capped limit", 201, 200, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := hybridQuery()
			q.Query, q.SemanticQuery = strings.Repeat("é", 500), strings.Repeat("a", 1000)
			q.Limit, q.SkipRerank = tc.limit, tc.skip
			q.Filters = []searchv0.HybridSearchFilter{{Field: "folder", Values: []string{"", "general"}}}
			req, errs := TranslateHybridSearchQuery(q, dashboardsGVR, "default")
			require.Empty(t, errs)
			require.NotNil(t, req)
			assert.Equal(t, tc.wantLimit, req.Limit)
			assert.Equal(t, tc.skip, req.SkipRerank)
			assert.Equal(t, []string{"", "general"}, req.Filters[0].Values)
		})
	}
	for _, relevance := range []string{"lowest", "low", "medium", "high", "highest"} {
		q := hybridQuery()
		q.MinRelevance = relevance
		req, errs := TranslateHybridSearchQuery(q, dashboardsGVR, "default")
		require.Empty(t, errs, relevance)
		assert.Equal(t, relevance, req.MinRelevance)
	}
}

func TestHybridSearchDashboardFiltersAreResourceScoped(t *testing.T) {
	for _, gvr := range []schema.GroupVersionResource{
		{Group: "folder.grafana.app", Version: "v1", Resource: "folders"},
		{Group: "other.grafana.app", Version: "v1", Resource: "dashboards"},
	} {
		t.Run(gvr.String(), func(t *testing.T) {
			q := hybridQuery()
			q.Filters = []searchv0.HybridSearchFilter{{Field: "uid", Values: []string{"a"}}, {Field: "folder", Values: []string{"general"}}}
			_, errs := TranslateHybridSearchQuery(q, gvr, "default")
			require.Empty(t, errs)
			for _, extra := range []searchv0.HybridSearchFilter{
				{Field: "datasource_uid", Values: []string{"ds"}},
				{Field: "language", Values: []string{"promql"}},
				{Field: "lifecycle", Values: []string{"draft"}},
			} {
				q.Filters = []searchv0.HybridSearchFilter{extra}
				_, errs = TranslateHybridSearchQuery(q, gvr, "default")
				assert.NotEmpty(t, errs, extra.Field)
			}
		})
	}
}

func TestClusterHybridSearchRejectsDashboardLifecycle(t *testing.T) {
	q := hybridQuery()
	q.Filters = []searchv0.HybridSearchFilter{{Field: "lifecycle", Values: []string{"draft"}}}
	req, errs := translateResourceHybridSearchQuery(q, dashboardsGVR, "", true)
	require.Nil(t, req)
	require.Len(t, errs, 1)
	assert.Equal(t, "filters[0].field", errs[0].Field)
}

func TestHybridSearchDashboardLifecycleHTTP(t *testing.T) {
	for _, tc := range []struct {
		name   string
		values []string
	}{
		{name: "omitted"},
		{name: "draft", values: []string{"draft"}},
		{name: "all", values: []string{"all"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := hybridQuery()
			if tc.values != nil {
				q.Filters = []searchv0.HybridSearchFilter{{Field: "lifecycle", Values: tc.values}}
			}
			client := &fakeHybridIndexClient{response: &resourcepb.HybridSearchResponse{}}
			h := NewHybridHandler(client, noop.NewTracerProvider().Tracer(""))
			w := doHybridRequest(h.HybridSearchFor(testKind), hybridBody(t, q), "default", "default")
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			require.NotNil(t, client.request)
			if tc.values == nil {
				assert.Empty(t, client.request.Filters)
			} else {
				assert.Equal(t, []*resourcepb.Requirement{{Key: "lifecycle", Operator: "in", Values: tc.values}}, client.request.Filters)
			}
		})
	}
}

func TestHybridSearchBackendErrors(t *testing.T) {
	for _, tc := range []struct {
		code          codes.Code
		http          int
		err           error
		publicMessage string
	}{
		{codes.NotFound, http.StatusNotFound, nil, "hybrid search is not enabled for this resource"},
		{codes.Unavailable, http.StatusServiceUnavailable, nil, "hybrid search is temporarily unavailable"},
		{codes.Unimplemented, http.StatusNotImplemented, nil, "unsupported by the storage service"},
		{codes.InvalidArgument, http.StatusBadRequest, nil, ""},
		{codes.PermissionDenied, http.StatusForbidden, nil, ""},
		{codes.Unauthenticated, http.StatusUnauthorized, nil, ""},
		{codes.ResourceExhausted, http.StatusTooManyRequests, nil, ""},
		{codes.Internal, http.StatusInternalServerError, nil, ""},
		{codes.DeadlineExceeded, http.StatusGatewayTimeout, context.DeadlineExceeded, ""},
	} {
		t.Run(tc.code.String(), func(t *testing.T) {
			err := tc.err
			if err == nil {
				err = status.Error(tc.code, "backend rejected the request")
			}
			client := &fakeHybridIndexClient{err: err}
			h := NewHybridHandler(client, noop.NewTracerProvider().Tracer(""))
			w := doHybridRequest(h.HybridSearchFor(testKind), hybridBody(t, hybridQuery()), "default", "default")
			assert.Equal(t, tc.http, w.Code, w.Body.String())
			if tc.code == codes.InvalidArgument {
				assert.Contains(t, w.Body.String(), "backend rejected the request")
			}
			if tc.publicMessage != "" {
				assert.Contains(t, w.Body.String(), tc.publicMessage)
				assert.NotContains(t, w.Body.String(), "backend rejected the request")
			}
		})
	}
}

func TestHybridSearchRetryAfter(t *testing.T) {
	withDelay := func(code codes.Code, d time.Duration) error {
		st, err := status.New(code, "embed query").WithDetails(&errdetails.RetryInfo{RetryDelay: durationpb.New(d)})
		require.NoError(t, err)
		return st.Err()
	}
	for _, tc := range []struct {
		name     string
		err      error
		wantCode int
		want     string
	}{
		{name: "throttled", err: withDelay(codes.ResourceExhausted, 1500*time.Millisecond), wantCode: http.StatusTooManyRequests, want: "2"},
		{name: "unavailable", err: withDelay(codes.Unavailable, 30*time.Second), wantCode: http.StatusServiceUnavailable, want: "30"},
		{name: "no delay", err: status.Error(codes.Unavailable, "down"), wantCode: http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := NewHybridHandler(&fakeHybridIndexClient{err: tc.err}, noop.NewTracerProvider().Tracer(""))
			w := doHybridRequest(h.HybridSearchFor(testKind), hybridBody(t, hybridQuery()), "default", "default")
			assert.Equal(t, tc.wantCode, w.Code, w.Body.String())
			assert.Equal(t, tc.want, w.Header().Get("Retry-After"))
		})
	}
}

func TestHybridSearchRoute(t *testing.T) {
	client := &fakeHybridIndexClient{response: &resourcepb.HybridSearchResponse{}}
	h := NewHybridHandler(client, noop.NewTracerProvider().Tracer(""))
	r := h.HybridSearchRoute("folder.grafana.app", "v1", "folders", "Folder")
	assert.Equal(t, "folders/search/hybrid", r.Path)
	require.NotNil(t, r.Handler)
	require.NotNil(t, r.Spec.Post)
	assert.Nil(t, r.Spec.Get)
	assert.Equal(t, "listFolderHybridSearchV1", r.Spec.Post.OperationId)
	require.Len(t, r.Spec.Post.Parameters, 1)
	param := r.Spec.Post.Parameters[0]
	assert.Equal(t, "namespace", param.Name)
	assert.Equal(t, "path", param.In)
	assert.True(t, param.Required)
	w := doHybridRequest(r.Handler, requestExample(t, r), "default", "default")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "folders", client.request.Key.Resource)

	const pkg = "com.github.grafana.grafana.pkg.apis.search.v0alpha1."
	assert.Equal(t, "#/components/schemas/"+pkg+"HybridSearchQuery", r.Spec.Post.RequestBody.Content["application/json"].Schema.Ref.String())
	assert.Equal(t, "#/components/schemas/"+pkg+"HybridSearchResults", r.Spec.Post.Responses.StatusCodeResponses[200].Content["application/json"].Schema.Ref.String())
	for _, name := range []string{"HybridSearchQuery", "HybridSearchResults", "HybridSearchFilter", "HybridSearchChunk", "ResourceRef"} {
		assert.Contains(t, r.Schemas, pkg+name)
	}
	assert.NotContains(t, r.Schemas, pkg+"SearchQuery")
	assert.NotContains(t, r.Schemas, pkg+"ResultsMetadata")
	for name, schema := range r.Schemas {
		for _, ref := range collectRefs(&schema) {
			assert.Contains(t, r.Schemas, ref, "%s references unpublished schema %s", name, ref)
		}
	}
}

func TestClusterHybridSearchRouteOpenAPI(t *testing.T) {
	h := NewHybridHandler(&fakeHybridIndexClient{}, noop.NewTracerProvider().Tracer(""))
	r := h.ClusterHybridSearchRoute("example.grafana.app", "v1", "widgets", "Widget")
	assert.Equal(t, "widgets/search/hybrid", r.Path)
	require.NotNil(t, r.Spec.Post)
	assert.Empty(t, r.Spec.Post.Parameters)
}

type retryingHybridSearchStub struct {
	code     codes.Code
	attempts int
}

func (s *retryingHybridSearchStub) HybridSearch(ctx context.Context, req *resourcepb.HybridSearchRequest, opts ...grpc.CallOption) (*resourcepb.HybridSearchResponse, error) {
	retry := grpc_retry.UnaryClientInterceptor(
		grpc_retry.WithMax(3),
		grpc_retry.WithBackoff(func(uint) time.Duration { return 0 }),
		grpc_retry.WithCodes(codes.ResourceExhausted, codes.Unavailable),
	)
	err := retry(ctx, resourcepb.ResourceIndex_HybridSearch_FullMethodName, req, nil, nil,
		func(context.Context, string, any, any, *grpc.ClientConn, ...grpc.CallOption) error {
			s.attempts++
			return status.Error(s.code, "test error")
		}, opts...)
	return nil, err
}

func TestHybridSearchRouteRetryPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, namespace string
		route           func(*HybridHandler, string, string, string, string) Route
		wantAttempts    int
	}{
		{name: "cluster", route: (*HybridHandler).ClusterHybridSearchRoute, wantAttempts: 1},
		{name: "namespaced", namespace: "stacks-1", route: (*HybridHandler).HybridSearchRoute, wantAttempts: 3},
	} {
		for _, code := range []codes.Code{codes.ResourceExhausted, codes.Unavailable} {
			t.Run(tc.name+"/"+code.String(), func(t *testing.T) {
				client := &retryingHybridSearchStub{code: code}
				handler := NewHybridHandler(client, noop.NewTracerProvider().Tracer(""))
				route := tc.route(handler, "example.grafana.app", "v1", "widgets", "Widget")
				doHybridRequest(route.Handler, hybridBody(t, hybridQuery()), tc.namespace, "stacks-1")
				require.Equal(t, tc.wantAttempts, client.attempts)
			})
		}
	}
}

func TestClusterHybridSearchRoute(t *testing.T) {
	const group, resource = "example.grafana.app", "widgets"
	for _, tc := range []struct {
		name       string
		filters    []searchv0.HybridSearchFilter
		resources  []searchv0.HybridSearchResource
		wantStatus int
	}{
		{
			name: "UID filter", filters: []searchv0.HybridSearchFilter{{Field: "uid", Values: []string{"widget-1"}}},
			wantStatus: http.StatusOK,
		},
		{
			name: "folder filter", filters: []searchv0.HybridSearchFilter{{Field: "folder", Values: []string{"folder-1"}}},
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "explicit resource selector", resources: []searchv0.HybridSearchResource{{Group: group, Resource: resource}},
			wantStatus: http.StatusUnprocessableEntity,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &fakeHybridIndexClient{response: &resourcepb.HybridSearchResponse{}}
			handler := NewHybridHandler(client, noop.NewTracerProvider().Tracer(""))
			route := handler.ClusterHybridSearchRoute(group, "v1", resource, "Widget")
			query := hybridQuery()
			query.Filters, query.Resources = tc.filters, tc.resources
			w := doHybridRequest(route.Handler, hybridBody(t, query), "", "stacks-1")

			require.Equal(t, tc.wantStatus, w.Code, w.Body.String())
			if tc.wantStatus != http.StatusOK {
				require.Nil(t, client.request)
				return
			}
			require.NotNil(t, client.request)
			assert.Empty(t, client.request.GetNamespace())
			assert.Nil(t, client.request.GetKey())
			assert.True(t, client.request.GetRequireHybridEnabled())
			assert.Equal(t, []*resourcepb.HybridSearchRequest_Resource{{Group: group, Resource: resource}}, client.request.GetResources())
			assert.Equal(t, []*resourcepb.Requirement{{Key: "uid", Operator: "in", Values: []string{"widget-1"}}}, client.request.GetFilters())
		})
	}
}
