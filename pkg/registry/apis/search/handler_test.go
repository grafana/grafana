package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/client-go/rest"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	searchv0 "github.com/grafana/grafana/pkg/apis/search/v0alpha1"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

type fakeIndexClient struct {
	got   *resourcepb.ResourceSearchRequest
	resp  *resourcepb.ResourceSearchResponse
	err   error
	calls int
}

func (f *fakeIndexClient) Search(_ context.Context, in *resourcepb.ResourceSearchRequest, _ ...grpc.CallOption) (*resourcepb.ResourceSearchResponse, error) {
	f.got = in
	f.calls++
	return f.resp, f.err
}

func doRequest(t *testing.T, h *Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/search", strings.NewReader(body))
	ctx := identity.WithRequester(r.Context(), &identity.StaticRequester{Namespace: "default"})
	ctx = request.WithNamespace(ctx, "default")
	w := httptest.NewRecorder()
	h.SearchFor(testKind)(w, r.WithContext(ctx))
	return w
}

func emptyResponse() *resourcepb.ResourceSearchResponse {
	return &resourcepb.ResourceSearchResponse{
		ResultFormat:   resourcepb.ResourceSearchRequest_FIELD_VALUES,
		TotalHits:      0,
		TotalHitsExact: true,
	}
}

func TestHandler_TranslatesAndReturnsEnvelope(t *testing.T) {
	client := &fakeIndexClient{resp: emptyResponse()}
	h := NewHandler(client, testProvider(), noop.NewTracerProvider().Tracer(""))

	w := doRequest(t, h, `{
		"apiVersion": "`+searchv0.APIVERSION+`",
		"kind": "`+searchv0.KindSearchQuery+`",
		"where": {"filter": {"field": "panel_type", "operator": "In", "values": ["timeseries"]}},
		"limit": 25
	}`)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	// The backend request is scoped to the caller's namespace and kind.
	require.NotNil(t, client.got)
	assert.Equal(t, "default", client.got.Options.Key.Namespace)
	assert.Equal(t, testKind.group, client.got.Options.Key.Group)
	assert.Equal(t, testKind.resource, client.got.Options.Key.Resource)
	assert.Equal(t, int64(25), client.got.Limit)
	assert.Equal(t, resourcepb.ResourceSearchRequest_FIELD_VALUES, client.got.ResultFormat)

	var out searchv0.SearchResults
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	assert.Equal(t, searchv0.KindSearchResults, out.Kind)
	assert.Equal(t, searchv0.TotalHitsEqual, out.Metadata.TotalHitsRelation)
}

func TestHandler_FolderTreeFlag(t *testing.T) {
	evaluate := func(_ memprovider.InMemoryFlag, ctx openfeature.FlattenedContext) (any, openfeature.ProviderResolutionDetail) {
		return ctx["allowRecursiveSearch"] == true, openfeature.ProviderResolutionDetail{}
	}
	provider := memprovider.NewInMemoryProvider(map[string]memprovider.InMemoryFlag{
		featuremgmt.FlagSearchPerResourceFolderTree: {
			Key: featuremgmt.FlagSearchPerResourceFolderTree, State: memprovider.Enabled,
			Variants: map[string]any{"off": false}, DefaultVariant: "off", ContextEvaluator: &evaluate,
		},
	})
	require.NoError(t, openfeature.SetProviderAndWait(provider))
	t.Cleanup(func() { _ = openfeature.SetProviderAndWait(openfeature.NoopProvider{}) })
	client := &fakeIndexClient{resp: emptyResponse()}
	h := NewHandler(client, testProvider(), noop.NewTracerProvider().Tracer(""))
	body := globalQuery(`{"filter":{"field":"folderTree","operator":"In","values":["team-a","team-b"]}}`)
	for _, tc := range []struct {
		name    string
		enabled bool
		code    int
	}{
		{name: "default off", code: http.StatusUnprocessableEntity},
		{name: "enabled for this request", enabled: true, code: http.StatusOK},
		{name: "disabled for the next request", code: http.StatusUnprocessableEntity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client.got, client.calls = nil, 0
			ctx := identity.WithRequester(t.Context(), &identity.StaticRequester{Namespace: "default"})
			ctx = request.WithNamespace(ctx, "default")
			ctx = openfeature.WithTransactionContext(ctx, openfeature.NewEvaluationContext("default", map[string]any{"allowRecursiveSearch": tc.enabled}))
			r := httptest.NewRequest(http.MethodPost, "/search", strings.NewReader(body)).WithContext(ctx)
			w := httptest.NewRecorder()
			h.SearchFor(testKind)(w, r)
			require.Equal(t, tc.code, w.Code, w.Body.String())
			if !tc.enabled {
				assert.Zero(t, client.calls)
				assert.Nil(t, client.got)
				assert.Contains(t, w.Body.String(), "unknown field")
				return
			}
			require.Equal(t, 1, client.calls)
			require.Len(t, client.got.Options.Fields, 1)
			assert.Equal(t, resource.SEARCH_FIELD_FOLDER_TREE, client.got.Options.Fields[0].Key)
			assert.Equal(t, "in", client.got.Options.Fields[0].Operator)
			assert.Equal(t, []string{"team-a", "team-b"}, client.got.Options.Fields[0].Values)
			assert.Equal(t, "default", client.got.Options.Key.Namespace)
			assert.Equal(t, testKind.group, client.got.Options.Key.Group)
			assert.Equal(t, testKind.resource, client.got.Options.Key.Resource)
			assert.Empty(t, client.got.Federated)
		})
	}

	w := doGlobalRequest(t, h, body)
	require.Equal(t, http.StatusOK, w.Code, "the flag must not disable existing global search: %s", w.Body.String())
	w = doRequest(t, h, globalQuery(`{"filter":{"field":"folder","operator":"In","values":["team-a"]}}`))
	require.Equal(t, http.StatusOK, w.Code, "non-recursive search must remain available: %s", w.Body.String())
}

func TestHandler_FolderTreePropagatesUnsupportedBackend(t *testing.T) {
	featuremgmt.WithEnabledFlags(t, featuremgmt.FlagSearchPerResourceFolderTree)
	result := &resourcepb.ErrorResult{Code: http.StatusBadRequest, Message: "folderTree can only be searched in the global search index"}
	grpcStatus, err := status.New(codes.InvalidArgument, result.Message).WithDetails(result)
	require.NoError(t, err)
	for name, client := range map[string]*fakeIndexClient{
		"transport":                   {err: grpcStatus.Err()},
		"transport with partial body": {resp: &resourcepb.ResourceSearchResponse{TotalHits: 1}, err: grpcStatus.Err()},
	} {
		t.Run(name, func(t *testing.T) {
			h := NewHandler(client, testProvider(), noop.NewTracerProvider().Tracer(""))
			w := doRequest(t, h, globalQuery(`{"filter":{"field":"folderTree","operator":"In","values":["team-a"]}}`))
			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), result.Message)
			assert.Equal(t, 1, client.calls, "an unsupported filter must not be retried as a non-recursive search")
			require.Len(t, client.got.Options.Fields, 1)
			assert.Equal(t, resource.SEARCH_FIELD_FOLDER_TREE, client.got.Options.Fields[0].Key)
		})
	}
}

func TestHandler_RejectsInvalidBody(t *testing.T) {
	h := NewHandler(&fakeIndexClient{resp: emptyResponse()}, testProvider(), noop.NewTracerProvider().Tracer(""))

	valid := `{"apiVersion":"` + searchv0.APIVERSION + `","kind":"` + searchv0.KindSearchQuery + `"}`
	for name, body := range map[string]string{
		"malformed json": `{`,
		"empty body":     ``,
		"unknown field":  `{"apiVersion":"` + searchv0.APIVERSION + `","kind":"` + searchv0.KindSearchQuery + `","nope":1}`,
		// Only the first value would be acted on, so a body carrying more than
		// one is not the request the caller thinks they sent.
		"trailing object":  valid + `{"kind":"other"}`,
		"trailing garbage": valid + ` nonsense`,
	} {
		t.Run(name, func(t *testing.T) {
			w := doRequest(t, h, body)
			assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
		})
	}
}

func TestHandler_RejectsUndeclaredField(t *testing.T) {
	client := &fakeIndexClient{resp: emptyResponse()}
	h := NewHandler(client, testProvider(), noop.NewTracerProvider().Tracer(""))

	w := doRequest(t, h, `{
		"apiVersion": "`+searchv0.APIVERSION+`",
		"kind": "`+searchv0.KindSearchQuery+`",
		"where": {"filter": {"field": "not_declared", "operator": "In", "values": ["x"]}}
	}`)

	assert.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
	// A rejected request must never reach the backend.
	assert.Nil(t, client.got)

	var status metav1.Status
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &status))
	assert.Contains(t, w.Body.String(), "not_declared")
}

func TestHandler_RejectsWrongEnvelopeKind(t *testing.T) {
	client := &fakeIndexClient{resp: emptyResponse()}
	h := NewHandler(client, testProvider(), noop.NewTracerProvider().Tracer(""))

	w := doRequest(t, h, `{
		"apiVersion": "`+searchv0.APIVERSION+`",
		"kind": "`+searchv0.KindTrashQuery+`"
	}`)

	assert.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
	assert.Nil(t, client.got)
}

func TestHandler_PropagatesBackendErrorResult(t *testing.T) {
	result := &resourcepb.ErrorResult{
		Code: http.StatusUnprocessableEntity, Reason: string(metav1.StatusReasonInvalid), Message: "invalid search field",
		Details: &resourcepb.ErrorDetails{
			Group: searchv0.GROUP, Kind: searchv0.KindSearchQuery, Name: "query", Uid: "query-uid",
			Causes: []*resourcepb.ErrorCause{{Reason: "FieldValueInvalid", Field: "where", Message: "invalid filter"}},
		},
	}
	grpcStatus, err := status.New(codes.Unknown, "transport message").WithDetails(result)
	require.NoError(t, err)
	var statusErr *apierrors.StatusError
	require.ErrorAs(t, resource.StatusError(result), &statusErr)
	want := statusErr.Status()
	for name, client := range map[string]*fakeIndexClient{
		"grpc details":         {err: grpcStatus.Err()},
		"wrapped grpc details": {err: fmt.Errorf("search: %w", grpcStatus.Err())},
		"grpc details with partial response": {
			resp: &resourcepb.ResourceSearchResponse{TotalHits: 1, Rows: []*resourcepb.ResourceSearchRow{{}}},
			err:  grpcStatus.Err(),
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := NewHandler(client, testProvider(), noop.NewTracerProvider().Tracer(""))
			for route, call := range map[string]func() *httptest.ResponseRecorder{
				"search": func() *httptest.ResponseRecorder { return doRequest(t, h, globalQuery("")) },
				"global": func() *httptest.ResponseRecorder { return doGlobalRequest(t, h, globalQuery("")) },
				"trash":  func() *httptest.ResponseRecorder { return doTrashRequest(t, h, trashBody("")) },
			} {
				t.Run(route, func(t *testing.T) {
					w := call()
					require.NotNil(t, client.got)
					require.Equal(t, int(result.Code), w.Code, w.Body.String())
					var got metav1.Status
					require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
					assert.Equal(t, want, got)
				})
			}
		})
	}
}

func TestHandler_TransportErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		code int
	}{
		{name: "ordinary error", err: errors.New("private connection failure"), code: http.StatusInternalServerError},
		{name: "grpc unavailable", err: status.Error(codes.Unavailable, "private connection failure"), code: http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := NewHandler(&fakeIndexClient{err: tc.err}, testProvider(), noop.NewTracerProvider().Tracer(""))
			w := doRequest(t, h, globalQuery(""))
			assert.Equal(t, tc.code, w.Code, w.Body.String())
			assert.NotContains(t, w.Body.String(), "private connection failure")
		})
	}
}

// searchAs runs a search whose caller is scoped to callerNS against the
// namespace in the path.
func searchAs(t *testing.T, h *Handler, callerNS, pathNS string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/search", strings.NewReader(`{
		"apiVersion": "`+searchv0.APIVERSION+`",
		"kind": "`+searchv0.KindSearchQuery+`"
	}`))
	ctx := identity.WithRequester(r.Context(), &identity.StaticRequester{Namespace: callerNS})
	if pathNS != "" {
		ctx = request.WithNamespace(ctx, pathNS)
	}
	w := httptest.NewRecorder()
	h.SearchFor(testKind)(w, r.WithContext(ctx))
	return w
}

func TestHandler_SearchesTheNamespaceFromThePath(t *testing.T) {
	// Whether the caller may reach the namespace is settled by the apiserver
	// authorization chain before the handler runs, so the handler searches what
	// the path asks for. A caller scoped to "*", such as a service identity,
	// reaches a concrete namespace the same way.
	for name, callerNS := range map[string]string{
		"caller scoped to the namespace":   "tenant-b",
		"caller scoped to every namespace": "*",
	} {
		t.Run(name, func(t *testing.T) {
			client := &fakeIndexClient{resp: emptyResponse()}
			h := NewHandler(client, testProvider(), noop.NewTracerProvider().Tracer(""))

			w := searchAs(t, h, callerNS, "tenant-b")

			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			require.NotNil(t, client.got)
			assert.Equal(t, "tenant-b", client.got.Options.Key.Namespace)
		})
	}
}

func TestHandler_RejectsWildcardNamespace(t *testing.T) {
	client := &fakeIndexClient{resp: emptyResponse()}
	h := NewHandler(client, testProvider(), noop.NewTracerProvider().Tracer(""))

	// Searching every namespace at once is not supported, so "*" must be turned
	// away rather than reaching the backend as a namespace of that name. A caller
	// scoped to "*" is allowed to exist; it just has to name a namespace.
	w := searchAs(t, h, "*", "*")

	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Nil(t, client.got)
}

func TestHandler_RequiresNamespace(t *testing.T) {
	client := &fakeIndexClient{resp: emptyResponse()}
	h := NewHandler(client, testProvider(), noop.NewTracerProvider().Tracer(""))

	// Without a namespace there is nothing to scope the search to, and for a
	// caller scoped to "*" falling back to its own namespace would mean
	// searching the literal namespace "*".
	w := searchAs(t, h, "*", "")

	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Nil(t, client.got)
}

var globalKinds = map[schema.GroupResource]string{
	{Group: "dashboard.grafana.app", Resource: "dashboards"}: "Dashboard",
	{Group: "folder.grafana.app", Resource: "folders"}:       "Folder",
}

func doGlobalRequest(t *testing.T, h *Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/global/search", strings.NewReader(body))
	ctx := identity.WithRequester(r.Context(), &identity.StaticRequester{Namespace: "default"})
	ctx = request.WithNamespace(ctx, "default")
	w := httptest.NewRecorder()
	h.GlobalSearchFor(globalKinds)(w, r.WithContext(ctx))
	return w
}

func globalQuery(where string) string {
	body := `{"apiVersion": "` + searchv0.APIVERSION + `", "kind": "` + searchv0.KindSearchQuery + `", "limit": 10`
	if where != "" {
		body += `, "where": ` + where
	}
	return body + `}`
}

func TestGlobalHandler_ReadsTheNamespaceWideIndex(t *testing.T) {
	client := &fakeIndexClient{resp: emptyResponse()}
	h := NewHandler(client, testProvider(), noop.NewTracerProvider().Tracer(""))

	w := doGlobalRequest(t, h, globalQuery(""))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	require.NotNil(t, client.got)
	assert.Equal(t, "default", client.got.Options.Key.Namespace)
	// The reserved pair names the index to read, not a stored resource.
	assert.Equal(t, resource.GlobalSearchGroup, client.got.Options.Key.Group)
	assert.Equal(t, resource.GlobalSearchResource, client.got.Options.Key.Resource)
}

// The caller is told the results are incomplete, rather than seeing a type that
// has nothing in it.
func TestGlobalHandler_ReportsSkippedTypes(t *testing.T) {
	rsp := emptyResponse()
	rsp.SkippedTypes = []string{"folder.grafana.app/folders"}
	h := NewHandler(&fakeIndexClient{resp: rsp}, testProvider(), noop.NewTracerProvider().Tracer(""))

	w := doGlobalRequest(t, h, globalQuery(""))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var got searchv0.GlobalSearchResults
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.Equal(t, searchv0.KindGlobalSearchResults, got.Kind)
	assert.Equal(t, []string{"folder.grafana.app/folders"}, got.Metadata.SkippedTypes)
}

// Folder paths reach the caller as JSON, and a response without any leaves the
// field out.
func TestGlobalHandler_ReturnsFolderPaths(t *testing.T) {
	rsp := emptyResponse()
	rsp.FolderPaths = map[string]*resourcepb.FolderPath{
		"leaf": {Folders: []*resourcepb.FolderPath_Folder{
			{Name: "top", Detached: true},
			{Name: "leaf", Title: "Leaf"},
		}},
	}
	h := NewHandler(&fakeIndexClient{resp: rsp}, testProvider(), noop.NewTracerProvider().Tracer(""))

	w := doGlobalRequest(t, h, globalQuery(""))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var got struct {
		FolderPaths json.RawMessage `json:"folderPaths"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.JSONEq(t, `{"leaf": [{"name": "top", "detached": true}, {"name": "leaf", "title": "Leaf"}]}`, string(got.FolderPaths))

	h = NewHandler(&fakeIndexClient{resp: emptyResponse()}, testProvider(), noop.NewTracerProvider().Tracer(""))
	w = doGlobalRequest(t, h, globalQuery(""))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.NotContains(t, w.Body.String(), "folderPaths")
}

// The groupResource facet lists every type the search covered, so a client can
// show a type that has no results. Skipped types stay out, and other facets and
// requests without the facet are left alone.
func TestGlobalHandler_TypeFacetListsEmptyTypes(t *testing.T) {
	rsp := emptyResponse()
	rsp.Kinds = map[string]string{
		"dashboard.grafana.app/dashboards": "Dashboard",
		"folder.grafana.app/folders":       "Folder",
		"playlist.grafana.app/playlists":   "Playlist",
		"dashboard.grafana.app/notebooks":  "Notebook",
	}
	rsp.SkippedTypes = []string{"dashboard.grafana.app/notebooks"}
	rsp.Facet = map[string]*resourcepb.ResourceSearchResponse_Facet{
		resource.SEARCH_FIELD_GROUP_RESOURCE: {Field: resource.SEARCH_FIELD_GROUP_RESOURCE, Terms: []*resourcepb.ResourceSearchResponse_TermFacet{
			{Term: "dashboard.grafana.app/dashboards", Count: 3},
		}},
		"tags": {Field: "tags", Terms: []*resourcepb.ResourceSearchResponse_TermFacet{{Term: "prod", Count: 1}}},
	}
	search := func(facets string) searchv0.GlobalSearchResults {
		t.Helper()
		h := NewHandler(&fakeIndexClient{resp: rsp}, testProvider(), noop.NewTracerProvider().Tracer(""))
		body := strings.TrimSuffix(globalQuery(""), "}") + `, "facets": ` + facets + `}`
		w := doGlobalRequest(t, h, body)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var got searchv0.GlobalSearchResults
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		return got
	}

	got := search(`["groupResource", "tags"]`)
	assert.Equal(t, []searchv0.FacetTerm{
		{Value: "dashboard.grafana.app/dashboards", Count: 3},
		{Value: "folder.grafana.app/folders", Count: 0},
		{Value: "playlist.grafana.app/playlists", Count: 0},
	}, got.Facets[resource.SEARCH_FIELD_GROUP_RESOURCE])
	assert.Equal(t, []searchv0.FacetTerm{{Value: "prod", Count: 1}}, got.Facets["tags"])

	got = search(`["tags"]`)
	assert.Equal(t, []searchv0.FacetTerm{
		{Value: "dashboard.grafana.app/dashboards", Count: 3},
	}, got.Facets[resource.SEARCH_FIELD_GROUP_RESOURCE], "without the facet requested, the backend's terms are passed on as they are")

	rsp.Facet = nil
	got = search(`["groupResource"]`)
	assert.Equal(t, []searchv0.FacetTerm{
		{Value: "dashboard.grafana.app/dashboards", Count: 0},
		{Value: "folder.grafana.app/folders", Count: 0},
		{Value: "playlist.grafana.app/playlists", Count: 0},
	}, got.Facets[resource.SEARCH_FIELD_GROUP_RESOURCE], "a search without results still lists every type")
}

func TestGlobalHandler_FiltersByResourceType(t *testing.T) {
	client := &fakeIndexClient{resp: emptyResponse()}
	h := NewHandler(client, testProvider(), noop.NewTracerProvider().Tracer(""))

	w := doGlobalRequest(t, h, globalQuery(
		`{"filter": {"field": "`+resource.SEARCH_FIELD_GROUP_RESOURCE+`", "operator": "In", "values": ["folder.grafana.app/folders"]}}`))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	require.Len(t, client.got.Options.Fields, 1)
	assert.Equal(t, resource.SEARCH_FIELD_GROUP_RESOURCE, client.got.Options.Fields[0].Key)
	assert.Equal(t, []string{"folder.grafana.app/folders"}, client.got.Options.Fields[0].Values)
}

func TestGlobalHandler_SearchesAFolderAndEverythingBelowIt(t *testing.T) {
	client := &fakeIndexClient{resp: emptyResponse()}
	h := NewHandler(client, testProvider(), noop.NewTracerProvider().Tracer(""))

	w := doGlobalRequest(t, h, globalQuery(
		`{"filter": {"field": "`+resource.SEARCH_FIELD_FOLDER_TREE+`", "operator": "In", "values": ["team-a"]}}`))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	require.Len(t, client.got.Options.Fields, 1)
	assert.Equal(t, resource.SEARCH_FIELD_FOLDER_TREE, client.got.Options.Fields[0].Key)
	assert.Equal(t, []string{"team-a"}, client.got.Options.Fields[0].Values)
}

// Sorting by time is offered on this index and nowhere else, so a request that
// only makes sense here is accepted here.
func TestGlobalHandler_SortsByTime(t *testing.T) {
	client := &fakeIndexClient{resp: emptyResponse()}
	h := NewHandler(client, testProvider(), noop.NewTracerProvider().Tracer(""))

	w := doGlobalRequest(t, h, `{
		"apiVersion": "`+searchv0.APIVERSION+`",
		"kind": "`+searchv0.KindSearchQuery+`",
		"sort": [{"field": "`+resource.SEARCH_FIELD_UPDATED+`", "direction": "desc"}],
		"limit": 10
	}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	require.Len(t, client.got.SortBy, 1)
	assert.Equal(t, resource.SEARCH_FIELD_UPDATED, client.got.SortBy[0].Field)
	assert.True(t, client.got.SortBy[0].Desc)
}

func TestGlobalHandler_RejectsAKindsOwnField(t *testing.T) {
	client := &fakeIndexClient{resp: emptyResponse()}
	h := NewHandler(client, testProvider(), noop.NewTracerProvider().Tracer(""))

	// panel_type belongs to dashboards. This index holds only the fields every
	// resource has, so naming it is a bad request rather than an empty result.
	w := doGlobalRequest(t, h, globalQuery(
		`{"filter": {"field": "panel_type", "operator": "In", "values": ["timeseries"]}}`))
	assert.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "unknown field")
	assert.Nil(t, client.got)
}

func TestGlobalHandler_EachResultNamesItsOwnType(t *testing.T) {
	client := &fakeIndexClient{resp: &resourcepb.ResourceSearchResponse{
		ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		Fields: []*resourcepb.ResourceSearchField{
			{Name: resource.SEARCH_FIELD_TITLE, Type: resourcepb.ResourceSearchField_STRING},
		},
		Rows: []*resourcepb.ResourceSearchRow{
			{
				Key:    &resourcepb.ResourceKey{Namespace: "default", Group: "dashboard.grafana.app", Resource: "dashboards", Name: "dash-a"},
				Values: []*resourcepb.ResourceSearchValue{{StringValues: []string{"A dashboard"}}},
			},
			{
				Key:    &resourcepb.ResourceKey{Namespace: "default", Group: "folder.grafana.app", Resource: "folders", Name: "folder-a"},
				Values: []*resourcepb.ResourceSearchValue{{StringValues: []string{"A folder"}}},
			},
			{
				Key:    &resourcepb.ResourceKey{Namespace: "default", Group: "other.grafana.app", Resource: "others", Name: "other-a"},
				Values: []*resourcepb.ResourceSearchValue{{StringValues: []string{"Something else"}}},
			},
		},
		TotalHits:      3,
		TotalHitsExact: true,
	}}
	h := NewHandler(client, testProvider(), noop.NewTracerProvider().Tracer(""))

	w := doGlobalRequest(t, h, globalQuery(""))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var out searchv0.SearchResults
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	require.Len(t, out.Items, 3)

	assert.Equal(t, searchv0.ResourceRef{Group: "dashboard.grafana.app", Resource: "dashboards", Kind: "Dashboard", Name: "dash-a"}, out.Items[0].Resource)
	assert.Equal(t, searchv0.ResourceRef{Group: "folder.grafana.app", Resource: "folders", Kind: "Folder", Name: "folder-a"}, out.Items[1].Resource)
	// A type the route was not told about keeps its group and resource, which
	// already identify it, and reports no kind rather than another type's.
	assert.Equal(t, searchv0.ResourceRef{Group: "other.grafana.app", Resource: "others", Kind: "", Name: "other-a"}, out.Items[2].Resource)
}

// A query can ask whether the caller may update, delete or set permissions on
// each returned item. The verbs reach the search server once each, the answers
// reach the caller as they came, and an unknown verb is rejected.
func TestGlobalHandler_ReturnsAccessPerItem(t *testing.T) {
	client := &fakeIndexClient{resp: &resourcepb.ResourceSearchResponse{
		ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		Rows: []*resourcepb.ResourceSearchRow{
			{
				Key:    &resourcepb.ResourceKey{Namespace: "default", Group: "dashboard.grafana.app", Resource: "dashboards", Name: "dash-a"},
				Access: map[string]bool{"update": true, "delete": false},
			},
			{Key: &resourcepb.ResourceKey{Namespace: "default", Group: "folder.grafana.app", Resource: "folders", Name: "folder-a"}},
		},
		TotalHits:      2,
		TotalHitsExact: true,
	}}
	h := NewHandler(client, testProvider(), noop.NewTracerProvider().Tracer(""))
	query := func(access string) string {
		return strings.TrimSuffix(globalQuery(""), "}") + `, "access": ` + access + `}`
	}

	w := doGlobalRequest(t, h, query(`["update", "delete", "update"]`))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, []string{"delete", "update"}, client.got.AccessVerbs)
	var out struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	require.Len(t, out.Items, 2)
	assert.JSONEq(t, `{"update": true, "delete": false}`, string(out.Items[0]["access"]))
	assert.NotContains(t, out.Items[1], "access", "an item without answers has no access")

	client.got = nil
	w = doGlobalRequest(t, h, query(`["update", "get"]`))
	assert.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "access[1]")
	assert.Nil(t, client.got)

	// Only the global search offers it for now.
	w = doRequest(t, h, `{"apiVersion": "`+searchv0.APIVERSION+`", "kind": "`+searchv0.KindSearchQuery+`", "access": ["update"]}`)
	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `unknown field \"access\"`)
	assert.Nil(t, client.got)
}

// The search server names the kinds it takes from manifests read at runtime,
// which this process may not know, and its names win over this process's.
func TestGlobalHandler_UsesTheKindsTheServerReports(t *testing.T) {
	row := func(group, resourceName, name string) *resourcepb.ResourceSearchRow {
		return &resourcepb.ResourceSearchRow{
			Key:    &resourcepb.ResourceKey{Namespace: "default", Group: group, Resource: resourceName, Name: name},
			Values: []*resourcepb.ResourceSearchValue{{StringValues: []string{name}}},
		}
	}
	client := &fakeIndexClient{resp: &resourcepb.ResourceSearchResponse{
		ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		Fields: []*resourcepb.ResourceSearchField{
			{Name: resource.SEARCH_FIELD_TITLE, Type: resourcepb.ResourceSearchField_STRING},
		},
		Rows: []*resourcepb.ResourceSearchRow{
			row("dashboard.grafana.app", "dashboards", "dash-a"),
			row("x.ext.grafana.app", "pages", "page-a"),
		},
		TotalHits:      3,
		TotalHitsExact: true,
		Kinds: map[string]string{
			"x.ext.grafana.app/pages":    "Page",
			"folder.grafana.app/folders": "Directory",
		},
	}}
	client.resp.Rows = append(client.resp.Rows, row("folder.grafana.app", "folders", "folder-a"))
	h := NewHandler(client, testProvider(), noop.NewTracerProvider().Tracer(""))

	kinds := func() []string {
		t.Helper()
		w := doGlobalRequest(t, h, globalQuery(""))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var out searchv0.GlobalSearchResults
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		got := make([]string, 0, len(out.Items))
		for _, item := range out.Items {
			got = append(got, item.Resource.Kind)
		}
		return got
	}
	assert.Equal(t, []string{"Dashboard", "Page", "Directory"}, kinds(),
		"a kind the server does not name comes from this process; one it names wins")

	// An older server names none; the next response uses this process's kinds,
	// untouched by the previous one.
	client.resp.Kinds = nil
	assert.Equal(t, []string{"Dashboard", "", "Folder"}, kinds())
}

// Clients mark provisioned items from these fields, which every index stores.
func TestHandler_ReturnsManagerFields(t *testing.T) {
	body := `{"apiVersion": "` + searchv0.APIVERSION + `", "kind": "` + searchv0.KindSearchQuery + `", "fields": ["manager.kind", "manager.id", "manager.allowEdits"]}`

	for name, do := range map[string]func(*testing.T, *Handler, string) *httptest.ResponseRecorder{
		"one kind": doRequest,
		"global":   doGlobalRequest,
	} {
		t.Run(name, func(t *testing.T) {
			client := &fakeIndexClient{resp: &resourcepb.ResourceSearchResponse{
				ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
				Fields: []*resourcepb.ResourceSearchField{
					{Name: resource.SEARCH_FIELD_MANAGER_KIND, Type: resourcepb.ResourceSearchField_STRING},
					{Name: resource.SEARCH_FIELD_MANAGER_ID, Type: resourcepb.ResourceSearchField_STRING},
					{Name: resource.SEARCH_FIELD_MANAGER_ALLOW_EDITS, Type: resourcepb.ResourceSearchField_BOOLEAN},
				},
				Rows: []*resourcepb.ResourceSearchRow{{
					Key: &resourcepb.ResourceKey{Name: "a"},
					Values: []*resourcepb.ResourceSearchValue{
						{StringValues: []string{"repo"}},
						{FieldIndex: 1, StringValues: []string{"my-repo"}},
						{FieldIndex: 2, BooleanValues: []bool{false}},
					},
				}},
				TotalHits: 1, TotalHitsExact: true,
			}}
			h := NewHandler(client, testProvider(), noop.NewTracerProvider().Tracer(""))

			w := do(t, h, body)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.Equal(t, []string{resource.SEARCH_FIELD_MANAGER_KIND, resource.SEARCH_FIELD_MANAGER_ID, resource.SEARCH_FIELD_MANAGER_ALLOW_EDITS}, client.got.Fields)

			var got struct {
				Items []struct {
					Fields map[string]any `json:"fields"`
				} `json:"items"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
			require.Len(t, got.Items, 1)
			assert.Equal(t, map[string]any{"manager.kind": "repo", "manager.id": "my-repo", "manager.allowEdits": false}, got.Items[0].Fields)
		})
	}
}

// fakeSearchByIndex answers each request from the response for the index it reads.
type fakeSearchByIndex struct {
	resps map[string]*resourcepb.ResourceSearchResponse
	got   []*resourcepb.ResourceSearchRequest
}

func (f *fakeSearchByIndex) Search(_ context.Context, in *resourcepb.ResourceSearchRequest, _ ...grpc.CallOption) (*resourcepb.ResourceSearchResponse, error) {
	f.got = append(f.got, in)
	if res, ok := f.resps[in.GetOptions().GetKey().GetResource()]; ok {
		return res, nil
	}
	return emptyResponse(), nil
}

func (f *fakeSearchByIndex) request(resourceName string) *resourcepb.ResourceSearchRequest {
	for _, r := range f.got {
		if r.GetOptions().GetKey().GetResource() == resourceName {
			return r
		}
	}
	return nil
}

type fakeTypeLister struct {
	types []ExternalType
	err   error
}

func (f fakeTypeLister) ExternalTypes(context.Context, string) ([]ExternalType, error) {
	return f.types, f.err
}

var smType = ExternalType{Name: "synthetic-monitoring", SearchGroup: "synthetic-monitoring", SearchResource: "checks"}

func titledResponse(rows ...*resourcepb.ResourceKey) *resourcepb.ResourceSearchResponse {
	res := emptyResponse()
	res.Fields = []*resourcepb.ResourceSearchField{{Name: resource.SEARCH_FIELD_TITLE, Type: resourcepb.ResourceSearchField_STRING}}
	for _, key := range rows {
		res.Rows = append(res.Rows, &resourcepb.ResourceSearchRow{
			Key:    key,
			Values: []*resourcepb.ResourceSearchValue{{StringValues: []string{"title of " + key.Name}}},
		})
	}
	res.TotalHits = int64(len(rows))
	return res
}

func linkKey(name string) *resourcepb.ResourceKey {
	return &resourcepb.ResourceKey{Namespace: "default", Group: externalResourceGroup, Resource: externalResourceResource, Name: name}
}

func dashboardKey(name string) *resourcepb.ResourceKey {
	return &resourcepb.ResourceKey{Namespace: "default", Group: "dashboard.grafana.app", Resource: "dashboards", Name: name}
}

func globalResults(t *testing.T, w *httptest.ResponseRecorder) searchv0.GlobalSearchResults {
	t.Helper()
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var out searchv0.GlobalSearchResults
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	return out
}

func itemRefs(out searchv0.GlobalSearchResults) []string {
	refs := make([]string, 0, len(out.Items))
	for _, item := range out.Items {
		refs = append(refs, item.Resource.Group+"/"+item.Resource.Resource+"/"+item.Resource.Name)
	}
	return refs
}

func TestGlobalHandler_FilterOnExternalTypeSearchesOnlyLinks(t *testing.T) {
	client := &fakeSearchByIndex{resps: map[string]*resourcepb.ResourceSearchResponse{
		externalResourceResource: rowsResponse(true, 1, true, testRow{key: linkKey("synthetic-monitoring-1"), title: "title of synthetic-monitoring-1", extType: "synthetic-monitoring"}),
	}}
	h := NewHandler(client, nil, noop.NewTracerProvider().Tracer("")).WithExternalTypes(fakeTypeLister{types: []ExternalType{smType}})

	out := globalResults(t, doGlobalRequest(t, h, globalQuery(
		`{"filter": {"field": "groupResource", "operator": "In", "values": ["synthetic-monitoring/checks"]}}`)))

	require.Len(t, client.got, 1, "nothing native can match")
	links := client.request(externalResourceResource)
	require.NotNil(t, links)
	assert.Equal(t, externalResourceGroup, links.Options.Key.Group)
	assert.Equal(t, []*resourcepb.Requirement{{Key: externalTypeField, Operator: "in", Values: []string{"synthetic-monitoring"}}}, links.Options.Fields)
	assert.Equal(t, []string{"synthetic-monitoring/checks/synthetic-monitoring-1"}, itemRefs(out))
}

func TestGlobalHandler_MergesNativeAndLinkHits(t *testing.T) {
	client := &fakeSearchByIndex{resps: map[string]*resourcepb.ResourceSearchResponse{
		resource.GlobalSearchResource: titledResponse(dashboardKey("z-dash")),
		externalResourceResource:      rowsResponse(true, 1, true, testRow{key: linkKey("synthetic-monitoring-1"), title: "title of synthetic-monitoring-1", extType: "synthetic-monitoring"}),
	}}
	other := ExternalType{Name: "other", SearchGroup: "other", SearchResource: "things"}
	h := NewHandler(client, nil, noop.NewTracerProvider().Tracer("")).WithExternalTypes(fakeTypeLister{types: []ExternalType{smType, other}})

	out := globalResults(t, doGlobalRequest(t, h, globalQuery("")))

	native := client.request(resource.GlobalSearchResource)
	require.NotNil(t, native)
	assert.Equal(t, []*resourcepb.Requirement{{Key: resource.SEARCH_FIELD_GROUP_RESOURCE, Operator: "notin", Values: []string{externalResourceGroupResource}}}, native.Options.Fields)
	links := client.request(externalResourceResource)
	require.NotNil(t, links)
	assert.Equal(t, []*resourcepb.Requirement{{Key: externalTypeField, Operator: "in", Values: []string{"other", "synthetic-monitoring"}}}, links.Options.Fields)

	// Ordered by title: "title of synthetic-monitoring-1" before "title of z-dash".
	assert.Equal(t, []string{"synthetic-monitoring/checks/synthetic-monitoring-1", "dashboard.grafana.app/dashboards/z-dash"}, itemRefs(out))
	assert.EqualValues(t, 2, out.Metadata.TotalHits)
}

func TestGlobalHandler_TypeFacetShowsExternalTypes(t *testing.T) {
	native := titledResponse()
	native.Kinds = map[string]string{
		"dashboard.grafana.app/dashboards": "Dashboard",
		externalResourceGroupResource:      "ExternalResource",
	}
	native.Facet = map[string]*resourcepb.ResourceSearchResponse_Facet{
		resource.SEARCH_FIELD_GROUP_RESOURCE: {Field: resource.SEARCH_FIELD_GROUP_RESOURCE, Terms: []*resourcepb.ResourceSearchResponse_TermFacet{
			{Term: "dashboard.grafana.app/dashboards", Count: 2},
		}},
	}
	links := titledResponse()
	links.Facet = map[string]*resourcepb.ResourceSearchResponse_Facet{
		externalTypeField: {Field: externalTypeField, Terms: []*resourcepb.ResourceSearchResponse_TermFacet{
			{Term: "synthetic-monitoring", Count: 3},
		}},
	}
	client := &fakeSearchByIndex{resps: map[string]*resourcepb.ResourceSearchResponse{
		resource.GlobalSearchResource: native,
		externalResourceResource:      links,
	}}
	h := NewHandler(client, nil, noop.NewTracerProvider().Tracer("")).WithExternalTypes(fakeTypeLister{types: []ExternalType{smType}})

	body := strings.TrimSuffix(globalQuery(""), "}") + `, "facets": ["groupResource"]}`
	out := globalResults(t, doGlobalRequest(t, h, body))

	assert.Equal(t, map[string]*resourcepb.ResourceSearchRequest_Facet{
		externalTypeField: {Field: externalTypeField, Limit: DefaultFacetLimit},
	}, client.request(externalResourceResource).Facet)
	assert.Equal(t, []searchv0.FacetTerm{
		{Value: "synthetic-monitoring/checks", Count: 3},
		{Value: "dashboard.grafana.app/dashboards", Count: 2},
	}, out.Facets[resource.SEARCH_FIELD_GROUP_RESOURCE])
	assert.NotContains(t, out.Facets, externalTypeField)
}

func TestGlobalHandler_WithoutExternalTypesSearchesAsBefore(t *testing.T) {
	notInstalled := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(notInstalled.Close)
	missingGroup := &kubernetesExternalTypes{restConfig: func(context.Context) (*rest.Config, error) {
		return &rest.Config{Host: notInstalled.URL}, nil
	}}
	types, err := missingGroup.ExternalTypes(t.Context(), "default")
	require.NoError(t, err, "a group that is not registered is no types, not a failure")
	require.Empty(t, types)

	body := globalQuery(`{"filter": {"field": "groupResource", "operator": "In", "values": ["dashboard.grafana.app/dashboards"]}}`)
	run := func(h *Handler) (*resourcepb.ResourceSearchRequest, string) {
		t.Helper()
		client := &fakeIndexClient{resp: titledResponse(dashboardKey("a"), linkKey("synthetic-monitoring-1"))}
		h.client = client
		w := doGlobalRequest(t, h, body)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.Equal(t, 1, client.calls)
		return client.got, w.Body.String()
	}
	wantReq, wantBody := run(NewHandler(nil, nil, noop.NewTracerProvider().Tracer("")))

	for name, lister := range map[string]ExternalTypeLister{
		"no types":      fakeTypeLister{},
		"listing fails": fakeTypeLister{err: errors.New("boom")},
		"missing group": missingGroup,
	} {
		t.Run(name, func(t *testing.T) {
			gotReq, gotBody := run(NewHandler(nil, nil, noop.NewTracerProvider().Tracer("")).WithExternalTypes(lister))
			assert.True(t, proto.Equal(wantReq, gotReq), "request: got %v, want %v", gotReq, wantReq)
			assert.JSONEq(t, wantBody, gotBody)
		})
	}
}

// A type that later becomes a native kind can be found by both queries.
func TestGlobalHandler_ReturnsAHitFoundByBothQueriesOnce(t *testing.T) {
	migrated := &resourcepb.ResourceKey{Namespace: "default", Group: "synthetic-monitoring", Resource: "checks", Name: "synthetic-monitoring-1"}
	client := &fakeSearchByIndex{resps: map[string]*resourcepb.ResourceSearchResponse{
		resource.GlobalSearchResource: titledResponse(migrated),
		externalResourceResource:      rowsResponse(true, 1, true, testRow{key: linkKey("synthetic-monitoring-1"), title: "title of synthetic-monitoring-1", extType: "synthetic-monitoring"}),
	}}
	h := NewHandler(client, nil, noop.NewTracerProvider().Tracer("")).WithExternalTypes(fakeTypeLister{types: []ExternalType{smType}})

	out := globalResults(t, doGlobalRequest(t, h, globalQuery("")))

	require.Len(t, client.got, 2)
	assert.Equal(t, []string{"synthetic-monitoring/checks/synthetic-monitoring-1"}, itemRefs(out))
}
