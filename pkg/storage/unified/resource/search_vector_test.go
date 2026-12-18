package resource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	authlib "github.com/grafana/authlib/types"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search/embed/embedder"
	"github.com/grafana/grafana/pkg/storage/unified/search/vector"
	"github.com/grafana/grafana/pkg/storage/unified/search/vector/filter"
)

// fakeTextEmbedder returns a deterministic fixed-length vector for any
// input, plus an optional injected error. Matches embedder.TextEmbedder.
type fakeTextEmbedder struct {
	dim     int
	wantErr error
	gotIn   embedder.EmbedTextInput
}

func (f *fakeTextEmbedder) EmbedText(_ context.Context, in embedder.EmbedTextInput) (embedder.EmbedTextOutput, error) {
	f.gotIn = in
	if f.wantErr != nil {
		return embedder.EmbedTextOutput{}, f.wantErr
	}
	out := make([]embedder.Embedding, len(in.Texts))
	for i := range in.Texts {
		v := make([]float32, f.dim)
		v[0] = 1
		out[i] = embedder.Embedding{Dense: v}
	}
	return embedder.EmbedTextOutput{Embeddings: out}, nil
}

func newTestEmbedder(client *fakeTextEmbedder) *embedder.Embedder {
	return &embedder.Embedder{
		TextEmbedder: client,
		Model:        "test/model-1",
		VectorType:   embedder.VectorTypeDense,
		Metric:       embedder.CosineDistance,
		Dimensions:   uint32(client.dim),
		Normalized:   true,
	}
}

// fakeVectorBackend records the Search call and returns canned results.
// Other VectorBackend methods are stubbed to keep the test focused on
// the search path.
type fakeVectorBackend struct {
	mu                                  sync.Mutex
	gotNamespace, gotModel, gotResource string
	gotEmbedding                        []float32
	gotLimit                            int
	gotFilters                          []vector.SearchFilter
	results                             []vector.VectorSearchResult
	err                                 error

	// ResolveCollection behavior: default resolves any pair to
	// {PartitionKey: resource}. Set collection to override, or
	// resolveNotFound/resolveErr to exercise those paths.
	collection      *vector.Collection
	collections     map[string]vector.Collection
	resolveCalls    int
	resolveNotFound bool
	resolveErr      error
}

func (f *fakeVectorBackend) ResolveCollection(_ context.Context, group, resource string) (vector.Collection, bool, error) {
	f.resolveCalls++
	if f.resolveErr != nil {
		return vector.Collection{}, false, f.resolveErr
	}
	if f.resolveNotFound {
		return vector.Collection{}, false, nil
	}
	if found, ok := f.collections[group+"/"+resource]; ok {
		return found, true, nil
	}
	if f.collection != nil {
		collection := *f.collection
		if collection.Scope == "" {
			collection.Scope = vector.ScopeTenant
		}
		return collection, true, nil
	}
	return vector.Collection{Group: group, Resource: resource, PartitionKey: resource, Scope: vector.ScopeTenant}, true, nil
}

func (f *fakeVectorBackend) EnsureCollectionWithScope(ctx context.Context, group, resource string, isExternal bool, scope vector.CollectionScope) (vector.Collection, error) {
	return f.EnsureCollection(ctx, group, resource, isExternal)
}

func (f *fakeVectorBackend) EnsureCollection(_ context.Context, group, resource string, isExternal bool) (vector.Collection, error) {
	key := resource
	if isExternal {
		key += "_external"
	}
	return vector.Collection{Group: group, Resource: resource, PartitionKey: key, IsExternal: isExternal}, nil
}

func (f *fakeVectorBackend) Search(_ context.Context, namespace, model, resource string,
	embedding []float32, limit int, filters ...vector.SearchFilter,
) ([]vector.VectorSearchResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gotNamespace = namespace
	f.gotModel = model
	f.gotResource = resource
	f.gotEmbedding = embedding
	f.gotLimit = limit
	f.gotFilters = filters
	return append([]vector.VectorSearchResult(nil), f.results...), f.err
}

// stub the rest of VectorBackend; not exercised by these tests.
func (f *fakeVectorBackend) Upsert(context.Context, []vector.Vector) error { return nil }
func (f *fakeVectorBackend) UpsertReplaceSubresources(context.Context, string, string, string, string, []vector.Vector, []vector.VectorMeta, []string) error {
	return nil
}
func (f *fakeVectorBackend) DeleteRows(context.Context, string, string, string, vector.DeleteSelector) (int64, bool, error) {
	return 0, false, nil
}
func (f *fakeVectorBackend) DeleteSubresources(context.Context, string, string, string, string, []string) error {
	return nil
}
func (f *fakeVectorBackend) UpdateMetadata(context.Context, string, string, *filter.Filter, json.RawMessage, []string) (int64, error) {
	return 0, nil
}

func (f *fakeVectorBackend) DeleteNamespace(context.Context, string) (int64, error) {
	return 0, nil
}
func (f *fakeVectorBackend) GetSubresourceContent(context.Context, string, string, string, string) (map[string]string, string, error) {
	return nil, "", nil
}
func (f *fakeVectorBackend) GetSubresourceState(context.Context, string, string, string, string) (map[string]vector.SubresourceState, string, error) {
	return nil, "", nil
}
func (f *fakeVectorBackend) Exists(context.Context, string, string, string, string) (bool, error) {
	return false, nil
}
func (f *fakeVectorBackend) CountStoredEmbeddings(context.Context) ([]vector.EmbeddingCount, error) {
	return nil, nil
}
func (f *fakeVectorBackend) ContentVersion(context.Context, string, string, string, string) (int, bool, error) {
	return 0, false, nil
}
func (f *fakeVectorBackend) UpdateContentVersion(context.Context, string, string, string, string, int) error {
	return nil
}
func (f *fakeVectorBackend) UpdateFolder(context.Context, string, string, string, string, string) error {
	return nil
}
func (f *fakeVectorBackend) GetLatestRV(context.Context) (int64, error) { return 0, nil }
func (f *fakeVectorBackend) SetLatestRV(context.Context, int64) error   { return nil }
func (f *fakeVectorBackend) TryAcquireReconcilerLock(context.Context) (func(), bool, error) {
	return func() {}, true, nil
}
func (f *fakeVectorBackend) BackfillContentVersion(context.Context, string, string) (int, error) {
	return 0, nil
}

func (f *fakeVectorBackend) ListIncompleteBackfillJobs(context.Context, string) ([]vector.BackfillJob, error) {
	return nil, nil
}
func (f *fakeVectorBackend) CreateBackfillJob(_ context.Context, _, _ string, _ int64, _ int) error {
	return nil
}
func (f *fakeVectorBackend) ReopenStaleBackfillJobs(context.Context, string, string, int, int64) (bool, error) {
	return false, nil
}
func (f *fakeVectorBackend) UpdateBackfillJobCheckpoint(context.Context, int64, string, string) error {
	return nil
}
func (f *fakeVectorBackend) MarkBackfillJobError(context.Context, int64, string) error {
	return nil
}
func (f *fakeVectorBackend) CompleteBackfillJob(context.Context, int64) error { return nil }
func (f *fakeVectorBackend) TryAcquireBackfillLock(context.Context) (func(), bool, error) {
	return func() {}, true, nil
}
func (f *fakeVectorBackend) WithEntityLock(ctx context.Context, _, _, _ string, fn func(context.Context) error) error {
	return fn(ctx)
}

// newTestSearchServer builds a searchServer with just the fields the
// VectorSearch handler needs, skipping all of newSearchServer's larger
// initialization (which requires a SearchBackend, blob storage, etc.).
// access defaults to FixedAccessClient(true) — pass a custom AccessClient
// to exercise authz filtering.
func newTestSearchServer(emb *embedder.Embedder, backend vector.VectorBackend, access ...authlib.AccessClient) *searchServer {
	ac := authlib.FixedAccessClient(true)
	if len(access) > 0 && access[0] != nil {
		ac = access[0]
	}
	return &searchServer{
		log:           log.New("test"),
		vectorBackend: backend,
		embedder:      emb,
		access:        ac,
		indexMetrics:  ProvideIndexMetrics(nil),
		vectorMetrics: ProvideVectorMetrics(nil),
		// validKey()'s pair, allowed on both lists so tests exercise paths past the allowlist.
		collectionAllowlist: vector.NewCollectionAllowlist([]string{"g/r"}, []string{"g/r"}),
	}
}

// authedCtx returns a context with a static user in namespace "ns" —
// required by the handler's requireUserNamespace and AuthInfoFrom checks
// (validKey() uses the same namespace).
func authedCtx() context.Context {
	return authlib.WithAuthInfo(context.Background(),
		&identity.StaticRequester{UserID: 1, UserUID: "u", Namespace: "ns", Type: authlib.TypeUser},
	)
}

func validKey() *resourcepb.ResourceKey {
	return &resourcepb.ResourceKey{Namespace: "ns", Group: "g", Resource: "r"}
}

func TestVectorSearch_HappyPath(t *testing.T) {
	emb := newTestEmbedder(&fakeTextEmbedder{dim: 4})
	backend := &fakeVectorBackend{
		results: []vector.VectorSearchResult{
			{UID: "u1", Title: "T1", Subresource: "panel/1", Content: "c1", Score: 0.05, Folder: "f1", Metadata: []byte(`{"k":"v"}`)},
			{UID: "u2", Title: "T2", Subresource: "panel/2", Content: "c2", Score: 0.20, Folder: "f1"},
		},
	}
	s := newTestSearchServer(emb, backend)

	resp, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key:   validKey(),
		Query: "api latency",
		Limit: 10,
	})
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Len(t, resp.Results, 2)

	// Results map fields one-for-one and pass Score through unchanged.
	assert.Equal(t, "u1", resp.Results[0].Name)
	assert.Equal(t, "T1", resp.Results[0].Title)
	assert.Equal(t, "panel/1", resp.Results[0].Subresource)
	assert.Equal(t, "c1", resp.Results[0].Content)
	assert.Equal(t, 0.05, resp.Results[0].Score)
	assert.Equal(t, "f1", resp.Results[0].Folder)
	assert.JSONEq(t, `{"k":"v"}`, string(resp.Results[0].Metadata))

	// Order preserved (ascending distance — backend already returned in order).
	assert.Equal(t, "u2", resp.Results[1].Name)
	assert.Equal(t, 0.20, resp.Results[1].Score)

	// Backend was called with the right context fields.
	assert.Equal(t, "ns", backend.gotNamespace)
	assert.Equal(t, "test/model-1", backend.gotModel)
	assert.Equal(t, "r", backend.gotResource)
	assert.Equal(t, 10, backend.gotLimit)
}

func TestVectorSearch_DashboardLifecycleModes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		filters []*resourcepb.Requirement
		want    vector.DashboardLifecycle
		invalid bool
	}{
		{name: "omitted", want: vector.DashboardPublished},
		{name: "draft", filters: []*resourcepb.Requirement{{Key: "lifecycle", Operator: "in", Values: []string{"draft"}}}, want: vector.DashboardDraft},
		{name: "all", filters: []*resourcepb.Requirement{{Key: "lifecycle", Values: []string{"all"}}}},
		{name: "bad value", filters: []*resourcepb.Requirement{{Key: "lifecycle", Values: []string{"published"}}}, invalid: true},
		{name: "multiple values", filters: []*resourcepb.Requirement{{Key: "lifecycle", Values: []string{"draft", "all"}}}, invalid: true},
		{name: "bad operator", filters: []*resourcepb.Requirement{{Key: "lifecycle", Operator: "notin", Values: []string{"draft"}}}, invalid: true},
		{name: "duplicate", filters: []*resourcepb.Requirement{{Key: "lifecycle", Values: []string{"draft"}}, {Key: "lifecycle", Values: []string{"all"}}}, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := &fakeVectorBackend{}
			s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend)
			s.collectionAllowlist = vector.NewCollectionAllowlist([]string{"dashboard.grafana.app/dashboards"}, nil)
			key := &resourcepb.ResourceKey{Namespace: "ns", Group: "dashboard.grafana.app", Resource: "dashboards"}
			_, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{Key: key, Query: "cpu", Filters: tc.filters})
			if tc.invalid {
				require.Equal(t, codes.InvalidArgument, status.Code(err))
				require.Equal(t, 0, backend.gotLimit)
				return
			}
			require.NoError(t, err)
			if tc.want == "" {
				require.Empty(t, backend.gotFilters)
			} else {
				require.Equal(t, []vector.SearchFilter{{DashboardLifecycle: tc.want}}, backend.gotFilters)
			}
		})
	}
}

func TestVectorSearch_OtherCollectionsKeepLiteralLifecycleMetadata(t *testing.T) {
	for _, collection := range []vector.Collection{
		{Group: "other.grafana.app", Resource: "dashboards", PartitionKey: "dashboards"},
		{Group: "docs.example.com", Resource: "manuals", PartitionKey: "manuals_external", IsExternal: true},
	} {
		backend := &fakeVectorBackend{collection: &collection}
		s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend)
		s.collectionAllowlist = vector.NewCollectionAllowlist([]string{collection.Group + "/" + collection.Resource}, []string{collection.Group + "/" + collection.Resource})
		filter := &resourcepb.Requirement{Key: "lifecycle", Values: []string{"draft"}}
		_, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{Key: &resourcepb.ResourceKey{Namespace: "ns", Group: collection.Group, Resource: collection.Resource}, Query: "cpu", Filters: []*resourcepb.Requirement{filter}})
		require.NoError(t, err)
		require.Equal(t, []vector.SearchFilter{{Field: "lifecycle", Values: []string{"draft"}}}, backend.gotFilters)
	}
}

func TestVectorSearch_ScoreUnchanged_NoConversion(t *testing.T) {
	// Prove that Score on the wire is the raw cosine distance from the
	// backend, NOT 1 - distance. grafana-assistant-app's RAG pipeline
	// depends on this.
	backend := &fakeVectorBackend{
		results: []vector.VectorSearchResult{{UID: "u", Title: "t", Score: 0.42}},
	}
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend)
	resp, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q", Limit: 1,
	})
	require.NoError(t, err)
	assert.Equal(t, 0.42, resp.Results[0].Score)
}

func TestVectorSearch_QueryTaskIsRetrievalQuery(t *testing.T) {
	// Indexing uses TaskRetrievalDocument; query side must use
	// TaskRetrievalQuery so model task projections line up.
	fake := &fakeTextEmbedder{dim: 4}
	s := newTestSearchServer(newTestEmbedder(fake), &fakeVectorBackend{})
	_, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q", Limit: 1,
	})
	require.NoError(t, err)
	assert.Equal(t, embedder.TaskRetrievalQuery, fake.gotIn.Task)
}

func TestVectorSearch_LimitDefaultAndCeiling(t *testing.T) {
	t.Run("zero limit defaults to 50", func(t *testing.T) {
		backend := &fakeVectorBackend{}
		s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend)
		_, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
			Key: validKey(), Query: "q", Limit: 0,
		})
		require.NoError(t, err)
		assert.Equal(t, defaultVectorSearchLimit, backend.gotLimit)
	})
	t.Run("over-ceiling clamps to max", func(t *testing.T) {
		backend := &fakeVectorBackend{}
		s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend)
		_, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
			Key: validKey(), Query: "q", Limit: 9999,
		})
		require.NoError(t, err)
		assert.Equal(t, maxVectorSearchLimit, backend.gotLimit)
	})
}

func TestVectorSearch_FilterTranslation(t *testing.T) {
	backend := &fakeVectorBackend{}
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend)
	_, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key:   validKey(),
		Query: "q",
		Limit: 1,
		Filters: []*resourcepb.Requirement{
			{Key: "uid", Values: []string{"u1", "u2"}},
			{Key: "folder", Values: []string{"f1"}},
			{Key: "datasource_uid", Values: []string{"prom-1"}},
			{Key: "", Values: []string{"ignored"}}, // dropped: empty key
			nil,                                    // dropped: nil
		},
	})
	require.NoError(t, err)

	require.Len(t, backend.gotFilters, 3)
	assert.Equal(t, "uid", backend.gotFilters[0].Field)
	assert.ElementsMatch(t, []string{"u1", "u2"}, backend.gotFilters[0].Values)
	assert.Equal(t, "folder", backend.gotFilters[1].Field)
	assert.Equal(t, "datasource_uid", backend.gotFilters[2].Field)
}

func TestVectorSearch_NoEmbedderReturnsUnimplemented(t *testing.T) {
	s := newTestSearchServer(nil, &fakeVectorBackend{})
	_, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.Error(t, err)
	assert.Equal(t, codes.Unimplemented, status.Code(err))
}

func TestVectorSearch_NoVectorBackendReturnsUnimplemented(t *testing.T) {
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), nil)
	_, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.Error(t, err)
	assert.Equal(t, codes.Unimplemented, status.Code(err))
}

func TestVectorSearch_EmptyQueryReturnsBadRequestError(t *testing.T) {
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), &fakeVectorBackend{})
	_, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "   ",
	})
	assert.Equal(t, int32(400), rpcErrorResult(t, err).Code)
}

func TestVectorSearch_QueryTooLongReturnsBadRequestError(t *testing.T) {
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), &fakeVectorBackend{})
	_, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key:   validKey(),
		Query: strings.Repeat("a", 1001),
	})
	respErr := rpcErrorResult(t, err)
	assert.Equal(t, int32(400), respErr.Code)
}

func TestVectorSearch_MissingKeyReturnsBadRequestError(t *testing.T) {
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), &fakeVectorBackend{})
	_, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key:   &resourcepb.ResourceKey{Namespace: "ns"}, // missing group/resource
		Query: "q",
	})
	assert.Equal(t, int32(400), rpcErrorResult(t, err).Code)
}

func TestVectorSearch_EmbedderErrorReturnsInternal(t *testing.T) {
	wantErr := errors.New("upstream blew up")
	emb := newTestEmbedder(&fakeTextEmbedder{dim: 4, wantErr: wantErr})
	s := newTestSearchServer(emb, &fakeVectorBackend{})
	_, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.Error(t, err)
	assert.Equal(t, codes.Internal, status.Code(err))
}

func TestVectorSearch_RetryableEmbedderErrorIsRetryable(t *testing.T) {
	for _, tt := range []struct {
		name      string
		err       *embedder.RetryableError
		wantCode  codes.Code
		wantDelay time.Duration
	}{
		{name: "throttled", err: &embedder.RetryableError{Err: errors.New("throttled"), RetryAfter: 30 * time.Second, Throttled: true}, wantCode: codes.ResourceExhausted, wantDelay: 30 * time.Second},
		{name: "transient", err: &embedder.RetryableError{Err: errors.New("provider unavailable")}, wantCode: codes.Unavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			emb := newTestEmbedder(&fakeTextEmbedder{dim: 4, wantErr: fmt.Errorf("bedrock: invoke: %w", tt.err)})
			s := newTestSearchServer(emb, &fakeVectorBackend{})
			_, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{Key: validKey(), Query: "q"})
			st := status.Convert(err)
			assert.Equal(t, tt.wantCode, st.Code())
			assert.Equal(t, "embed query", st.Message())
			assertRetryDelay(t, st, tt.wantDelay)
		})
	}
}

func TestVectorSearch_BackendErrorReturnsInternal(t *testing.T) {
	backend := &fakeVectorBackend{err: errors.New("db is on fire")}
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend)
	_, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.Error(t, err)
	assert.Equal(t, codes.Internal, status.Code(err))
}

// canceledAuthedCtx returns an authed context that is already canceled,
// mimicking a client that disconnected mid-request.
func canceledAuthedCtx() context.Context {
	ctx, cancel := context.WithCancel(authedCtx())
	cancel()
	return ctx
}

func TestVectorSearch_EmbedderContextCanceledReturnsCanceled(t *testing.T) {
	// Mimic the bedrock client's wrapping of a client-disconnect cancellation.
	wantErr := fmt.Errorf("bedrock: invoke: %w", context.Canceled)
	emb := newTestEmbedder(&fakeTextEmbedder{dim: 4, wantErr: wantErr})
	s := newTestSearchServer(emb, &fakeVectorBackend{})
	_, err := s.VectorSearch(canceledAuthedCtx(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.Error(t, err)
	assert.Equal(t, codes.Canceled, status.Code(err))
}

func TestVectorSearch_EmbedderDeadlineExceededReturnsDeadlineExceeded(t *testing.T) {
	ctx, cancel := context.WithTimeout(authedCtx(), 0)
	defer cancel()
	wantErr := fmt.Errorf("bedrock: invoke: %w", context.DeadlineExceeded)
	emb := newTestEmbedder(&fakeTextEmbedder{dim: 4, wantErr: wantErr})
	s := newTestSearchServer(emb, &fakeVectorBackend{})
	_, err := s.VectorSearch(ctx, &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.Error(t, err)
	assert.Equal(t, codes.DeadlineExceeded, status.Code(err))
}

func TestVectorSearch_BackendContextCanceledReturnsCanceled(t *testing.T) {
	backend := &fakeVectorBackend{err: fmt.Errorf("pgvector: %w", context.Canceled)}
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend)
	_, err := s.VectorSearch(canceledAuthedCtx(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.Error(t, err)
	assert.Equal(t, codes.Canceled, status.Code(err))
}

// fakeAccessClient implements authlib.AccessClient with a per-row decision
// function. Used to exercise the post-filter authz path.
type fakeAccessClient struct {
	allow func(name, folder string) bool
}

func (f *fakeAccessClient) Check(_ context.Context, _ authlib.AuthInfo, _ authlib.CheckRequest, _ string) (authlib.CheckResponse, error) {
	return authlib.CheckResponse{Allowed: true}, nil
}

func (f *fakeAccessClient) BatchCheck(_ context.Context, _ authlib.AuthInfo, req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
	results := make(map[string]authlib.BatchCheckResult, len(req.Checks))
	for _, c := range req.Checks {
		allowed := true
		if f.allow != nil {
			allowed = f.allow(c.Name, c.Folder)
		}
		results[c.CorrelationID] = authlib.BatchCheckResult{Allowed: allowed}
	}
	return authlib.BatchCheckResponse{Results: results}, nil
}

func (f *fakeAccessClient) Compile(_ context.Context, _ authlib.AuthInfo, _ authlib.ListRequest) (authlib.ItemChecker, authlib.Zookie, error) {
	if f.allow == nil {
		return func(string, string) bool { return true }, nil, nil
	}
	return authlib.ItemChecker(f.allow), nil, nil
}

func TestVectorSearch_AuthzFiltersUnauthorizedRows(t *testing.T) {
	// Backend returns three rows; AccessClient denies the middle one.
	// Result should be the other two, in original order.
	backend := &fakeVectorBackend{
		results: []vector.VectorSearchResult{
			{UID: "u1", Title: "T1", Score: 0.05, Folder: "f-public"},
			{UID: "u2", Title: "T2", Score: 0.10, Folder: "f-private"},
			{UID: "u3", Title: "T3", Score: 0.15, Folder: "f-public"},
		},
	}
	access := &fakeAccessClient{
		allow: func(_ /*name*/, folder string) bool {
			return folder != "f-private"
		},
	}
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend, access)

	resp, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q", Limit: 10,
	})
	require.NoError(t, err)
	require.Len(t, resp.Results, 2)
	assert.Equal(t, "u1", resp.Results[0].Name)
	assert.Equal(t, "u3", resp.Results[1].Name)
}

func TestVectorSearch_AuthzDenyAllReturnsEmpty(t *testing.T) {
	// When BatchCheck denies every row, the handler should return an empty
	// result set (not an error).
	access := &fakeAccessClient{allow: func(string, string) bool { return false }}
	backend := &fakeVectorBackend{
		results: []vector.VectorSearchResult{{UID: "u1", Title: "T1", Score: 0.1}},
	}
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend, access)

	resp, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q", Limit: 10,
	})
	require.NoError(t, err)
	assert.Empty(t, resp.Results)
}

func TestVectorSearch_NoUserInContextReturnsUnauthenticated(t *testing.T) {
	backend := &fakeVectorBackend{
		results: []vector.VectorSearchResult{{UID: "u1", Score: 0.1}},
	}
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend)

	// t.Context() has no auth info — requireUserNamespace rejects
	// with a 401 ErrorResult before any work happens (same shape as the
	// other delegated-only RPCs).
	resp, err := s.VectorSearch(t.Context(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q",
	})
	respErr := rpcErrorResult(t, err)
	assert.Equal(t, int32(401), respErr.Code)
	assert.Nil(t, resp)
	assert.Empty(t, backend.gotResource, "backend search must not run")
}

func TestVectorSearch_AuthzContextCanceledReturnsCanceled(t *testing.T) {
	// gRPC-backed authz clients surface cancellation as a status error, not
	// a wrapped context.Canceled sentinel — the handler must key off the
	// incoming context, not the error shape.
	access := &erroringAccessClient{err: status.Error(codes.Canceled, "context canceled")}
	backend := &fakeVectorBackend{
		results: []vector.VectorSearchResult{{UID: "u1", Score: 0.1}},
	}
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend, access)
	_, err := s.VectorSearch(canceledAuthedCtx(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.Error(t, err)
	assert.Equal(t, codes.Canceled, status.Code(err))
}

func TestVectorSearch_DownstreamCanceledErrWithLiveContextReturnsInternal(t *testing.T) {
	// A downstream cancellation while the caller's context is still live is
	// a server-side fault, not a client disconnect — stays Internal.
	backend := &fakeVectorBackend{err: fmt.Errorf("pgvector: %w", context.Canceled)}
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend)
	_, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.Error(t, err)
	assert.Equal(t, codes.Internal, status.Code(err))
}

func TestVectorSearch_AuthzCompileErrorReturnsInternal(t *testing.T) {
	access := &erroringAccessClient{err: errors.New("authz service is down")}
	backend := &fakeVectorBackend{
		results: []vector.VectorSearchResult{{UID: "u1", Score: 0.1}},
	}
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend, access)
	_, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.Error(t, err)
	assert.Equal(t, codes.Internal, status.Code(err))
}

func TestVectorSearch_AuthzMissingServicePermissionReturnsPermissionDenied(t *testing.T) {
	key := validKey()
	access := &erroringAccessClient{err: missingServicePermissionError(true, key.Group, key.Resource, "", "get")}
	backend := &fakeVectorBackend{
		results: []vector.VectorSearchResult{{UID: "u1", Score: 0.1}},
	}
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend, access)
	_, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key: key, Query: "q",
	})
	res := rpcErrorResult(t, err)
	assert.Equal(t, codes.PermissionDenied, status.Code(err))
	assert.Equal(t, int32(http.StatusForbidden), res.GetCode())
	assert.Contains(t, res.GetMessage(), key.Group+"/"+key.Resource+":get")
}

type erroringAccessClient struct {
	fakeAccessClient
	err error
}

func (e *erroringAccessClient) BatchCheck(_ context.Context, _ authlib.AuthInfo, _ authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
	return authlib.BatchCheckResponse{}, e.err
}

// countingAccessClient records the BatchCheck items it received so tests
// can assert on dedup behavior (sub-resources of the same parent should
// share a single batch entry).
type countingAccessClient struct {
	gotItems   []authlib.BatchCheckItem
	batchCalls int
	allow      func(name, folder string) bool
}

func (c *countingAccessClient) Check(_ context.Context, _ authlib.AuthInfo, _ authlib.CheckRequest, _ string) (authlib.CheckResponse, error) {
	return authlib.CheckResponse{Allowed: true}, nil
}
func (c *countingAccessClient) BatchCheck(_ context.Context, _ authlib.AuthInfo, req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
	c.batchCalls++
	c.gotItems = append(c.gotItems, req.Checks...)
	results := make(map[string]authlib.BatchCheckResult, len(req.Checks))
	for _, item := range req.Checks {
		allowed := true
		if c.allow != nil {
			allowed = c.allow(item.Name, item.Folder)
		}
		results[item.CorrelationID] = authlib.BatchCheckResult{Allowed: allowed}
	}
	return authlib.BatchCheckResponse{Results: results}, nil
}
func (c *countingAccessClient) Compile(_ context.Context, _ authlib.AuthInfo, _ authlib.ListRequest) (authlib.ItemChecker, authlib.Zookie, error) {
	return func(string, string) bool { return true }, nil, nil
}

func TestVectorSearch_AuthzDedupForSubresources(t *testing.T) {
	// 5 panels across 2 dashboards. The handler should dedup by (UID, Folder)
	// before sending the BatchCheck request — so 2 entries, not 5.
	backend := &fakeVectorBackend{
		results: []vector.VectorSearchResult{
			{UID: "dash-1", Title: "T1", Subresource: "panel/1", Folder: "f1", Score: 0.05},
			{UID: "dash-1", Title: "T1", Subresource: "panel/2", Folder: "f1", Score: 0.06},
			{UID: "dash-1", Title: "T1", Subresource: "panel/3", Folder: "f1", Score: 0.07},
			{UID: "dash-2", Title: "T2", Subresource: "panel/1", Folder: "f1", Score: 0.10},
			{UID: "dash-2", Title: "T2", Subresource: "panel/2", Folder: "f1", Score: 0.11},
		},
	}
	access := &countingAccessClient{}
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend, access)

	resp, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q", Limit: 10,
	})
	require.NoError(t, err)
	assert.Len(t, resp.Results, 5, "all 5 panels should pass authz")
	assert.Len(t, access.gotItems, 2, "BatchCheck should receive one item per unique (UID, Folder)")
}

func TestVectorSearch_AuthzBatchCheckChunked(t *testing.T) {
	// More unique results than batchCheckChunkSize — handler must split the
	// BatchCheck into multiple requests so we don't blow the per-request cap.
	total := batchCheckChunkSize*2 + 7 // 107 with chunk size 50 — 3 chunks
	results := make([]vector.VectorSearchResult, total)
	for i := range results {
		results[i] = vector.VectorSearchResult{
			UID:    fmt.Sprintf("u%d", i),
			Title:  fmt.Sprintf("T%d", i),
			Folder: "f1",
			Score:  float64(i) / 1000,
		}
	}
	backend := &fakeVectorBackend{results: results}
	access := &countingAccessClient{}
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend, access)

	resp, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q", Limit: int64(total),
	})
	require.NoError(t, err)
	assert.Len(t, resp.Results, total, "all rows should pass authz")
	assert.Len(t, access.gotItems, total, "every unique resource must be checked exactly once")
	assert.Equal(t, 3, access.batchCalls, "expect ceil(107/50) = 3 BatchCheck requests")
}

func TestVectorSearch_AuthzWholeResourcesOneItemEach(t *testing.T) {
	// Each result is a whole resource with a distinct UID. Dedup degenerates
	// to one BatchCheck item per row.
	backend := &fakeVectorBackend{
		results: []vector.VectorSearchResult{
			{UID: "u1", Title: "T1", Folder: "f1", Score: 0.05},
			{UID: "u2", Title: "T2", Folder: "f1", Score: 0.10},
			{UID: "u3", Title: "T3", Folder: "f1", Score: 0.15},
		},
	}
	access := &countingAccessClient{}
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend, access)

	resp, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q", Limit: 10,
	})
	require.NoError(t, err)
	assert.Len(t, resp.Results, 3)
	assert.Len(t, access.gotItems, 3)
}

func TestVectorSearch_UnknownCollectionIsNotFound(t *testing.T) {
	// An unprovisioned (group, resource) pair — no catalog row — returns
	// NOT_FOUND without embedding the query or hitting the backend search.
	fake := &fakeTextEmbedder{dim: 4}
	backend := &fakeVectorBackend{resolveNotFound: true}
	s := newTestSearchServer(newTestEmbedder(fake), backend)

	_, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q", Limit: 1,
	})
	respErr := rpcErrorResult(t, err)
	assert.Equal(t, int32(404), respErr.Code)
	assert.Empty(t, backend.gotResource, "backend search must not run")
	assert.Empty(t, fake.gotIn.Texts, "query must not be embedded")
}

func TestVectorSearch_SearchesPartitionKeyNotWireName(t *testing.T) {
	// The backend is addressed by the catalog's partition key, not the
	// resource name the caller sent.
	backend := &fakeVectorBackend{
		collection: &vector.Collection{Group: "g", Resource: "r", PartitionKey: "part_key"},
	}
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend)

	_, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q", Limit: 1,
	})
	require.NoError(t, err)
	assert.Equal(t, "part_key", backend.gotResource)
}

func TestVectorSearch_ExternalCollectionEnforcesAuthz(t *testing.T) {
	// External collections are batch-checked per result like internal resources.
	backend := &fakeVectorBackend{
		collection: &vector.Collection{Group: "g", Resource: "r", PartitionKey: "r_external", IsExternal: true},
		results: []vector.VectorSearchResult{
			{UID: "u1", Title: "T1", Folder: "f-allowed", Score: 0.1},
			{UID: "u2", Title: "T2", Folder: "f-denied", Score: 0.2},
		},
	}
	access := &countingAccessClient{allow: func(_, folder string) bool { return folder == "f-allowed" }}
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend, access)

	resp, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q", Limit: 5,
	})
	require.NoError(t, err)
	require.Len(t, resp.Results, 1)
	assert.Equal(t, "u1", resp.Results[0].Name)
	assert.NotZero(t, access.batchCalls, "BatchCheck must run for external collections")
}

func TestVectorSearch_ResolveCollectionErrorIsInternal(t *testing.T) {
	backend := &fakeVectorBackend{resolveErr: errors.New("catalog down")}
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend)

	_, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q",
	})
	require.Error(t, err)
	assert.Equal(t, codes.Internal, status.Code(err))
}

func TestVectorSearch_NamespaceMismatchIsForbidden(t *testing.T) {
	// A caller authenticated for one namespace must not read another tenant's rows.
	backend := &fakeVectorBackend{
		collection: &vector.Collection{Group: "g", Resource: "r", PartitionKey: "r", IsExternal: true},
		results:    []vector.VectorSearchResult{{UID: "u1", Title: "T1", Score: 0.1}},
	}
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend)

	ctx := authlib.WithAuthInfo(t.Context(),
		&identity.StaticRequester{UserID: 1, UserUID: "u", Namespace: "other-tenant", Type: authlib.TypeUser},
	)
	_, err := s.VectorSearch(ctx, &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q", Limit: 1, // validKey() is namespace "ns"
	})
	respErr := rpcErrorResult(t, err)
	assert.Equal(t, int32(403), respErr.Code)
	assert.Empty(t, backend.gotResource, "backend search must not run")
}

func TestVectorSearch_CollectionNotInAllowlistIsNotFound(t *testing.T) {
	// A provisioned collection outside the config allowlist answers exactly
	// like an unprovisioned one.
	backend := &fakeVectorBackend{}
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend)
	s.collectionAllowlist = vector.NewCollectionAllowlist(nil, nil)

	_, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q", Limit: 1,
	})
	respErr := rpcErrorResult(t, err)
	assert.Equal(t, int32(404), respErr.Code)
	assert.Empty(t, backend.gotResource, "backend search must not run")
}

func TestVectorSearch_AllowlistSeparatesInternalAndExternal(t *testing.T) {
	// An external collection is not covered by the internal list.
	backend := &fakeVectorBackend{
		collection: &vector.Collection{Group: "g", Resource: "r", PartitionKey: "r", IsExternal: true},
	}
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend)
	s.collectionAllowlist = vector.NewCollectionAllowlist([]string{"g/r"}, nil)

	_, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{
		Key: validKey(), Query: "q", Limit: 1,
	})
	respErr := rpcErrorResult(t, err)
	assert.Equal(t, int32(404), respErr.Code)
}

func TestVectorSearchSharedCollectionReadableByTwoTenants(t *testing.T) {
	backend := &fakeVectorBackend{
		collection: &vector.Collection{Group: "docs.example.com", Resource: "manuals", PartitionKey: "manuals_external", IsExternal: true, Scope: vector.ScopeShared},
		results:    []vector.VectorSearchResult{{UID: "guide", Title: "Guide", Content: "shared guide"}},
	}
	s := newTestSearchServer(newTestEmbedder(&fakeTextEmbedder{dim: 4}), backend, authlib.FixedAccessClient(false))
	s.sharedCollectionAllowlist = vector.NewCollectionAllowlist(nil, []string{"docs.example.com/manuals"})
	for _, namespace := range []string{"tenant-a", "tenant-b"} {
		t.Run(namespace, func(t *testing.T) {
			ctx := authlib.WithAuthInfo(t.Context(), &identity.StaticRequester{UserID: 1, UserUID: "reader", Namespace: namespace, Type: authlib.TypeUser})
			response, err := s.VectorSearch(ctx, &resourcepb.VectorSearchRequest{Key: &resourcepb.ResourceKey{Namespace: namespace, Group: "docs.example.com", Resource: "manuals"}, Query: "guide"})
			require.NoError(t, err)
			require.Len(t, response.GetResults(), 1)
			require.Equal(t, "guide", response.GetResults()[0].GetName())
			require.Equal(t, vector.SharedNamespace, backend.gotNamespace)
		})
	}
}

func TestVectorSearchSharedCollectionRejectsUnauthenticatedAndMismatchedNamespacesBeforeLookup(t *testing.T) {
	for _, tc := range []struct {
		name      string
		ctx       context.Context
		namespace string
		code      int32
	}{
		{name: "missing identity", ctx: t.Context(), namespace: "tenant-a", code: http.StatusUnauthorized},
		{name: "other tenant", ctx: authedCtx(), namespace: "tenant-a", code: http.StatusForbidden},
		{name: "shared storage marker", ctx: authedCtx(), namespace: vector.SharedNamespace, code: http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := &fakeVectorBackend{collection: &vector.Collection{Group: "docs.example.com", Resource: "manuals", PartitionKey: "manuals_external", IsExternal: true, Scope: vector.ScopeShared}}
			embed := &fakeTextEmbedder{dim: 4}
			s := newTestSearchServer(newTestEmbedder(embed), backend)
			s.sharedCollectionAllowlist = vector.NewCollectionAllowlist(nil, []string{"docs.example.com/manuals"})
			response, err := s.VectorSearch(tc.ctx, &resourcepb.VectorSearchRequest{Key: &resourcepb.ResourceKey{Namespace: tc.namespace, Group: "docs.example.com", Resource: "manuals"}, Query: "guide"})
			require.Nil(t, response)
			require.Equal(t, tc.code, rpcErrorResult(t, err).GetCode())
			require.Zero(t, backend.resolveCalls)
			require.Empty(t, embed.gotIn.Texts)
			require.Empty(t, backend.gotNamespace)
		})
	}
}

func TestVectorSearchSharedCatalogAndEnrollmentMustAgree(t *testing.T) {
	shared := vector.Collection{Group: "docs.example.com", Resource: "manuals", PartitionKey: "manuals_external", IsExternal: true, Scope: vector.ScopeShared}
	for _, tc := range []struct {
		name                           string
		catalog                        vector.Collection
		sharedEnrollment               bool
		tenantInternal, tenantExternal bool
		resolveErr                     error
		wantCode                       codes.Code
	}{
		{name: "missing enrollment", catalog: shared, wantCode: codes.NotFound},
		{name: "tenant scope under shared enrollment", catalog: vector.Collection{Group: shared.Group, Resource: shared.Resource, PartitionKey: shared.PartitionKey, IsExternal: true, Scope: vector.ScopeTenant}, sharedEnrollment: true, wantCode: codes.Internal},
		{name: "internal shared collection", catalog: vector.Collection{Group: shared.Group, Resource: shared.Resource, PartitionKey: shared.PartitionKey, Scope: vector.ScopeShared}, sharedEnrollment: true, wantCode: codes.Internal},
		{name: "unknown scope", catalog: vector.Collection{Group: shared.Group, Resource: shared.Resource, PartitionKey: shared.PartitionKey, IsExternal: true, Scope: "other"}, sharedEnrollment: true, wantCode: codes.Internal},
		{name: "overlap with tenant external", catalog: shared, sharedEnrollment: true, tenantExternal: true, wantCode: codes.Internal},
		{name: "overlap with tenant internal", catalog: shared, sharedEnrollment: true, tenantInternal: true, wantCode: codes.Internal},
		{name: "catalog error", catalog: shared, sharedEnrollment: true, resolveErr: errors.New("catalog unavailable"), wantCode: codes.Internal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := &fakeVectorBackend{collection: &tc.catalog, resolveErr: tc.resolveErr}
			embed := &fakeTextEmbedder{dim: 4}
			s := newTestSearchServer(newTestEmbedder(embed), backend)
			s.collectionAllowlist = vector.NewCollectionAllowlist(nil, nil)
			name := "docs.example.com/manuals"
			if tc.tenantInternal {
				s.collectionAllowlist = vector.NewCollectionAllowlist([]string{name}, nil)
			}
			if tc.tenantExternal {
				s.collectionAllowlist = vector.NewCollectionAllowlist(nil, []string{name})
			}
			if tc.sharedEnrollment {
				s.sharedCollectionAllowlist = vector.NewCollectionAllowlist(nil, []string{name})
			}
			response, err := s.VectorSearch(authedCtx(), &resourcepb.VectorSearchRequest{Key: &resourcepb.ResourceKey{Namespace: "ns", Group: shared.Group, Resource: shared.Resource}, Query: "guide"})
			if tc.wantCode == codes.NotFound {
				require.Nil(t, response)
				require.EqualValues(t, http.StatusNotFound, rpcErrorResult(t, err).GetCode())
			} else {
				require.Equal(t, tc.wantCode, status.Code(err))
				require.Nil(t, response)
			}
			require.Empty(t, embed.gotIn.Texts)
			require.Empty(t, backend.gotNamespace)
		})
	}
}
