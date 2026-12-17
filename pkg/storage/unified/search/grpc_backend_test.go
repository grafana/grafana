package search

import (
	"context"
	"fmt"
	"io"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search/enginepb"
)

func TestGRPCSearchBackendRoutesBuildUpdateAndSearch(t *testing.T) {
	ctx, runner, _, query := newMemoryPostRankSearch(t)
	key := runner.key
	registry := resource.NewSearchFieldsRegistry(nil, nil, nil)
	service := &grpcTestEngine{}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	server := grpc.NewServer()
	enginepb.RegisterSearchEngineServer(server, service)
	var wg sync.WaitGroup
	wg.Go(func() { _ = server.Serve(listener) })
	t.Cleanup(func() { server.Stop(); wg.Wait() })

	bleve, err := NewBleveBackend(BleveOptions{Root: t.TempDir(), FileThreshold: 1000, SearchFields: registry}, nil)
	require.NoError(t, err)
	conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	metrics := resource.ProvideIndexMetrics(nil)
	var enabled atomic.Bool
	client := &writeDeadlineClient{SearchEngineClient: enginepb.NewSearchEngineClient(conn), t: t}
	backend := &routedSearchBackend{
		SearchBackend: bleve,
		engine:        client,
		registry:      registry,
		postRank:      PostRankAuthzConfig{MaxWindow: 2},
		metrics:       metrics,
		enabled:       func(namespace string) bool { return namespace == key.Namespace && enabled.Load() },
	}
	t.Cleanup(backend.Stop)

	builder := resource.StandardDocumentBuilder(registry)
	document := func(name, title, folder string, rv int64) *resource.BulkIndexItem {
		t.Helper()
		k := &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: name}
		body := fmt.Appendf(nil, `{"apiVersion":"dashboard.grafana.app/v1","kind":"Dashboard","metadata":{"name":%q,"namespace":%q},"spec":{"title":%q}}`, name, key.Namespace, title)
		doc, err := builder.BuildDocument(ctx, k, rv, body)
		require.NoError(t, err)
		doc.Folder = folder
		return &resource.BulkIndexItem{Action: resource.ActionIndex, Doc: doc}
	}
	build := func(idx resource.ResourceIndex) (int64, error) {
		return 10, idx.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{
			document("allowed", "Shared dashboard", "team", 10), document("hidden", "Shared dashboard", "private", 9),
		}})
	}
	local, err := backend.BuildIndex(ctx, key, 2, "test", build, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)
	require.IsType(t, &bleveIndex{}, local)
	require.Same(t, local, backend.GetIndex(key))

	enabled.Store(true)
	selected, err := backend.RemoteBackendForSearch(ctx, nil, key, query)
	require.NoError(t, err)
	require.IsType(t, &grpcSearchBackend{}, selected)
	service.mu.Lock()
	service.scope = proto.CloneOf(selected.(*grpcSearchBackend).index.scope)
	service.mu.Unlock()
	var next *resource.BulkIndexItem
	var fromRV int64
	remote, err := selected.BuildIndex(ctx, key, 2, "test", build, func(_ context.Context, idx resource.ResourceIndex, from int64) (int64, int, error) {
		fromRV = from
		if next == nil {
			require.Nil(t, selected.GetIndex(key), "catch-up must finish before publication")
			return from, 0, nil
		}
		return next.Doc.RV, 1, idx.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{next}})
	}, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)
	require.EqualValues(t, 10, fromRV)
	require.Same(t, remote, selected.GetIndex(key))
	require.Same(t, local, backend.GetIndex(key), "maintenance must keep using the local backend")
	require.NotSame(t, local, remote)
	other := key
	other.Namespace = "other-namespace"
	require.Nil(t, backend.GetIndex(other))

	query.Options = &resourcepb.ListOptions{Key: &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource}}
	query.Query, query.Fields = "Shared", []string{"title", "rv"}
	_, err = remote.Search(ctx, nil, query, nil, nil)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	query.IsDeleted = true
	_, err = remote.Search(ctx, verbAccessClient{}, query, nil, nil)
	require.Equal(t, codes.Unimplemented, status.Code(err))
	query.IsDeleted = false
	resp, err := remote.Search(ctx, verbAccessClient{}, query, nil, nil)
	require.NoError(t, err)
	require.Len(t, resp.Rows, 1)
	require.Equal(t, "allowed", resp.Rows[0].Key.Name)
	histogram := func(vec *prometheus.HistogramVec, labels ...string) *dto.Histogram {
		m := &dto.Metric{}
		require.NoError(t, vec.WithLabelValues(labels...).(prometheus.Metric).Write(m))
		return m.GetHistogram()
	}
	require.EqualValues(t, 1, histogram(metrics.SearchAuthDuration, "post_rank", "page", "success").GetSampleCount())
	require.Positive(t, histogram(metrics.SearchAuthChecks, "post_rank", "page").GetSampleSum())
	require.EqualValues(t, 1, histogram(metrics.SearchAuthReturned, "post_rank", "page").GetSampleSum())

	next = document("allowed", "Renamed dashboard", "team", 11)
	next.Doc.Fields = map[string]any{"undeclared": "invalid"}
	rv, err := remote.UpdateIndex(ctx)
	require.ErrorContains(t, err, "undeclared app field")
	require.EqualValues(t, 10, rv)
	service.mu.Lock()
	batches := len(service.batchSizes)
	service.mu.Unlock()
	require.Equal(t, 1, batches, "the invalid update must not reach the adapter")
	next.Doc.Fields = nil
	requestCtx, cancelRequest := context.WithCancel(ctx)
	defer cancelRequest()
	client.onWrite = cancelRequest
	rv, err = remote.UpdateIndex(requestCtx)
	client.onWrite = nil
	require.ErrorIs(t, requestCtx.Err(), context.Canceled)
	require.NoError(t, err, "request cancellation must not interrupt a submitted write")
	require.EqualValues(t, 10, fromRV)
	require.EqualValues(t, 11, rv)
	query.Query = "Renamed"
	resp, err = remote.Search(ctx, verbAccessClient{}, query, nil, nil)
	require.NoError(t, err)
	require.Len(t, resp.Rows, 1)
	require.EqualValues(t, 11, resp.Rows[0].ResourceVersion)

	next.Doc.RV, next.Doc.IsDeleted = 12, new(true)
	rv, err = remote.UpdateIndex(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 12, rv)
	resp, err = remote.Search(ctx, verbAccessClient{}, query, nil, nil)
	require.NoError(t, err)
	require.Empty(t, resp.Rows)

	// The timeout does not tell Grafana whether the adapter applied the batch.
	next = document("allowed", "Applied before deadline", "team", 13)
	service.failAfterWrite.Store(true)
	rv, err = remote.UpdateIndex(ctx)
	require.Equal(t, codes.DeadlineExceeded, status.Code(err))
	require.EqualValues(t, 12, rv)
	service.failAfterWrite.Store(false)
	next = document("allowed", "Must not be sent", "team", 14)
	rv, err = remote.UpdateIndex(ctx)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	require.EqualValues(t, 12, rv)
	require.EqualValues(t, 12, fromRV)
	err = remote.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{next}})
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	service.mu.Lock()
	applied := service.docs["allowed"].GetUpsert().GetResourceVersion()
	service.mu.Unlock()
	require.EqualValues(t, 13, applied, "the timed-out batch applied, but later writes did not")
	enabled.Store(false)
	selected, err = backend.RemoteBackendForSearch(ctx, nil, key, query)
	require.NoError(t, err)
	require.Nil(t, selected)
	require.Same(t, local, backend.GetIndex(key))
}

func TestGRPCSearchIndexBatchesWrites(t *testing.T) {
	key := resource.NamespacedResource{Namespace: "default", Group: dashboardGroup, Resource: dashboardResource}
	registry := resource.NewSearchFieldsRegistry(nil, nil, nil)
	_, revision, _ := registry.ForKey(key)
	scope := grpcTestScope(key)
	scope.Indexes[0].SchemaRevision = revision
	service := &grpcTestEngine{scope: scope}
	client := &writeDeadlineClient{SearchEngineClient: newQueryTestClient(t, service), t: t}
	backend, err := newGRPCSearchBackend(client, key, scope.Indexes[0].Generation, registry, PostRankAuthzConfig{}, nil)
	require.NoError(t, err)
	items := make([]*resource.BulkIndexItem, 1001)
	for n := range items {
		name := fmt.Sprintf("doc-%04d", n)
		items[n] = &resource.BulkIndexItem{Action: resource.ActionDelete, Key: &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: name}}
	}
	// The upsert and following delete must be sent in order in separate batches.
	repeated := items[2].Key
	items[0] = &resource.BulkIndexItem{Action: resource.ActionIndex, Doc: &resource.IndexableDocument{Key: repeated, Title: "first"}}
	_, err = backend.BuildIndex(t.Context(), key, 0, "test", func(idx resource.ResourceIndex) (int64, error) {
		invalid := slices.Clone(items)
		invalid[len(invalid)-1] = &resource.BulkIndexItem{Action: resource.ActionIndex, Doc: &resource.IndexableDocument{
			Key: items[len(items)-1].Key, Fields: map[string]any{"undeclared": "invalid"},
		}}
		require.ErrorContains(t, idx.BulkIndex(&resource.BulkIndexRequest{Items: invalid}), "undeclared app field")
		service.mu.Lock()
		writes := len(service.batchSizes)
		service.mu.Unlock()
		require.Zero(t, writes, "invalid later chunks must prevent all writes")
		return 1, idx.BulkIndex(&resource.BulkIndexRequest{Items: items})
	}, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)
	service.mu.Lock()
	defer service.mu.Unlock()
	require.Equal(t, []int{2, 998, 1}, service.batchSizes)
	require.Empty(t, service.docs)
}

func TestGRPCSearchBackendCancelsBuildWrites(t *testing.T) {
	ctx, waitCancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer waitCancel()
	buildCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	started, cancelled := make(chan struct{}), make(chan struct{})
	var writes atomic.Int64
	engine := &externalIndexTestEngine{afterWrite: func(ctx context.Context, _ *enginepb.WriteDocumentsRequest) error {
		if writes.Add(1) != 1 {
			return nil
		}
		close(started)
		<-ctx.Done()
		close(cancelled)
		return ctx.Err()
	}}
	key := externalDashboardKey("default")
	backend, err := newGRPCSearchBackend(newQueryTestClient(t, engine), key, "cancel-test", resource.NewSearchFieldsRegistry(nil, nil, nil), PostRankAuthzConfig{}, nil)
	require.NoError(t, err)
	docKey := &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: "dashboard"}
	result := make(chan error, 1)
	go func() {
		_, err := backend.BuildIndex(buildCtx, key, 0, "test", func(index resource.ResourceIndex) (int64, error) {
			// Two writes to the same key are sent in separate batches.
			return 30, index.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{
				{Action: resource.ActionIndex, Doc: &resource.IndexableDocument{Key: docKey, Title: "Dashboard"}},
				{Action: resource.ActionDelete, Key: docKey},
			}})
		}, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
		result <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("the first write did not reach the adapter")
	}
	cancel()
	select {
	case <-cancelled:
	case <-ctx.Done():
		t.Fatal("the adapter write did not observe build cancellation")
	}
	select {
	case err := <-result:
		require.Equal(t, codes.Canceled, status.Code(err))
	case <-ctx.Done():
		t.Fatal("the build did not stop")
	}
	require.EqualValues(t, 1, writes.Load())
	require.Nil(t, backend.GetIndex(key))
}

func TestGRPCSearchIndexDocumentRefsStreamErrors(t *testing.T) {
	key := externalDashboardKey("default")
	for _, tc := range []struct {
		name        string
		engine      enginepb.SearchEngineServer
		next        int
		code        codes.Code
		unsupported bool
		notReusable bool
	}{
		{name: "older adapter", engine: &grpcTestEngine{}, code: codes.Unimplemented, unsupported: true},
		{name: "error after a page", engine: &failingDocumentRefsEngine{code: codes.Unavailable}, next: 1, code: codes.Unavailable},
		{name: "invalid indexed version after a page", engine: &failingDocumentRefsEngine{code: codes.FailedPrecondition}, next: 1, code: codes.FailedPrecondition, notReusable: true},
		{name: "unimplemented after a page", engine: &failingDocumentRefsEngine{code: codes.Unimplemented}, next: 1, code: codes.Unimplemented},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idx := &grpcSearchIndex{key: key, scope: grpcTestScope(key), client: newQueryTestClient(t, tc.engine)}
			var names []string
			var terminal error
			for ref, err := range idx.ListDocumentRefs(t.Context(), schema.GroupResource{Group: key.Group, Resource: key.Resource}) {
				if err != nil {
					terminal = err
					break
				}
				names = append(names, ref.Name)
			}
			require.Len(t, names, tc.next)
			require.Equal(t, tc.code, status.Code(terminal))
			if tc.unsupported {
				require.ErrorIs(t, terminal, resource.ErrListDocumentRefsUnsupported)
			} else {
				require.NotErrorIs(t, terminal, resource.ErrListDocumentRefsUnsupported)
			}
			if tc.notReusable {
				require.ErrorIs(t, terminal, errExternalIndexNotReusable)
			} else {
				require.NotErrorIs(t, terminal, errExternalIndexNotReusable)
			}
		})
	}
}

func TestGRPCSearchIndexDocumentRefsReadsStatusAfterSendEOF(t *testing.T) {
	key := externalDashboardKey("default")
	idx := &grpcSearchIndex{
		key: key, scope: grpcTestScope(key),
		client: enginepb.NewSearchEngineClient(searchEngineConn{documentRefsEOFConn{}}),
	}
	var terminal error
	for _, err := range idx.ListDocumentRefs(t.Context(), schema.GroupResource{Group: key.Group, Resource: key.Resource}) {
		terminal = err
	}
	require.Equal(t, codes.Unimplemented, status.Code(terminal))
	require.ErrorIs(t, terminal, resource.ErrListDocumentRefsUnsupported)
}

type documentRefsEOFConn struct{ grpc.ClientConnInterface }

func (documentRefsEOFConn) NewStream(context.Context, *grpc.StreamDesc, string, ...grpc.CallOption) (grpc.ClientStream, error) {
	return documentRefsEOFStream{}, nil
}

type documentRefsEOFStream struct{ grpc.ClientStream }

func (documentRefsEOFStream) SendMsg(any) error { return io.EOF }
func (documentRefsEOFStream) CloseSend() error  { return io.EOF }
func (documentRefsEOFStream) RecvMsg(any) error {
	return status.Error(codes.Unimplemented, "older adapter")
}

type failingDocumentRefsEngine struct {
	enginepb.UnimplementedSearchEngineServer
	code codes.Code
}

func (e *failingDocumentRefsEngine) ListDocumentRefs(_ *enginepb.ListDocumentRefsRequest, stream enginepb.SearchEngine_ListDocumentRefsServer) error {
	if err := stream.Send(&enginepb.ListDocumentRefsResponse{Refs: []*enginepb.DocumentRef{{Name: "dashboard", ResourceVersion: 10}}}); err != nil {
		return err
	}
	return status.Error(e.code, "scan failed after first page")
}

func TestGRPCSearchBackendRequiresFreshGenerationAfterFailedBuild(t *testing.T) {
	key := resource.NamespacedResource{Namespace: "default", Group: dashboardGroup, Resource: dashboardResource}
	registry := resource.NewSearchFieldsRegistry(nil, nil, nil)
	_, revision, _ := registry.ForKey(key)
	scope := grpcTestScope(key)
	scope.Indexes[0].SchemaRevision = revision
	service := &grpcTestEngine{scope: scope}
	backend, err := newGRPCSearchBackend(newQueryTestClient(t, service), key, scope.Indexes[0].Generation, registry, PostRankAuthzConfig{}, nil)
	require.NoError(t, err)
	build := func(resource.ResourceIndex) (int64, error) { return 10, nil }
	catchUp := func(context.Context, resource.ResourceIndex, int64) (int64, int, error) {
		return 0, 0, status.Error(codes.Unavailable, "catch-up failed")
	}
	result, err := backend.BuildIndex(t.Context(), key, 0, "test", build, catchUp, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.Equal(t, codes.Unavailable, status.Code(err))
	require.Nil(t, result)
	require.Nil(t, backend.GetIndex(key))
	result, err = backend.BuildIndex(t.Context(), key, 0, "test", build, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	require.ErrorContains(t, err, "fresh index generation")
	require.Nil(t, result)
}

type writeDeadlineClient struct {
	enginepb.SearchEngineClient
	t        *testing.T
	previous context.Context
	onWrite  func()
}

func (c *writeDeadlineClient) WriteDocuments(ctx context.Context, req *enginepb.WriteDocumentsRequest, opts ...grpc.CallOption) (*emptypb.Empty, error) {
	c.t.Helper()
	_, hasDeadline := ctx.Deadline()
	require.True(c.t, hasDeadline)
	if c.onWrite != nil {
		c.onWrite()
	}
	require.NoError(c.t, ctx.Err())
	if c.previous != nil {
		require.ErrorIs(c.t, c.previous.Err(), context.Canceled)
	}
	c.previous = ctx
	return c.SearchEngineClient.WriteDocuments(ctx, req, opts...)
}

// A small engine fixture exercises the wire contract without sharing Grafana's query or auth code.
type grpcTestEngine struct {
	enginepb.UnimplementedSearchEngineServer
	scope          *enginepb.IndexScope
	failAfterWrite atomic.Bool
	mu             sync.Mutex
	docs           map[string]*enginepb.DocumentWrite
	batchSizes     []int
}

func (e *grpcTestEngine) EnsureIndex(_ context.Context, req *enginepb.EnsureIndexRequest) (*emptypb.Empty, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !proto.Equal(e.scope, req.IndexScope) || !req.RequireNew || e.docs != nil {
		return nil, status.Error(codes.FailedPrecondition, "expected a new index in the configured scope")
	}
	e.docs = make(map[string]*enginepb.DocumentWrite)
	return &emptypb.Empty{}, nil
}

func (e *grpcTestEngine) WriteDocuments(_ context.Context, req *enginepb.WriteDocumentsRequest) (*emptypb.Empty, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !proto.Equal(e.scope, req.IndexScope) || e.docs == nil {
		return nil, status.Error(codes.FailedPrecondition, "index not initialized")
	}
	e.batchSizes = append(e.batchSizes, len(req.Writes))
	for _, write := range req.Writes {
		if write.GetUpsert() != nil {
			e.docs[write.Key.Name] = write
		} else {
			delete(e.docs, write.Key.Name)
		}
	}
	if e.failAfterWrite.Load() {
		return nil, status.Error(codes.DeadlineExceeded, "write applied before deadline")
	}
	return &emptypb.Empty{}, nil
}

func (e *grpcTestEngine) SearchCandidates(_ context.Context, req *enginepb.SearchCandidatesRequest) (*enginepb.SearchCandidatesResponse, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !proto.Equal(e.scope, req.IndexScope) || len(req.Fields) != 0 || req.Reverse {
		return nil, status.Error(codes.InvalidArgument, "unexpected candidate request")
	}
	r := &enginepb.SearchCandidatesResponse{}
	after := req.GetSearchAfter().GetParts()
	for _, name := range slices.Sorted(maps.Keys(e.docs)) {
		write := e.docs[name]
		if !strings.Contains(write.GetUpsert().Title, req.Query.GetText()) {
			continue
		}
		r.TotalMatches++
		if len(after) != 0 && name <= after[0] || len(r.Hits) >= int(req.WindowSize) {
			continue
		}
		r.Hits = append(r.Hits, &enginepb.Hit{Key: write.Key, Cursor: &enginepb.Cursor{Parts: []string{name}}, StableSortKey: &enginepb.StableSortKey{Value: []byte(name)}})
	}
	return r, nil
}

func (e *grpcTestEngine) ReadDocuments(_ context.Context, req *enginepb.ReadDocumentsRequest) (*enginepb.ReadDocumentsResponse, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !proto.Equal(e.scope, req.IndexScope) {
		return nil, status.Error(codes.InvalidArgument, "unexpected read scope")
	}
	r := &enginepb.ReadDocumentsResponse{}
	for _, f := range req.Fields {
		r.Fields = append(r.Fields, &resourcepb.ResourceSearchField{Name: f.ResponseKey, Type: resourcepb.ResourceSearchField_STRING})
	}
	for _, key := range req.Keys {
		write := e.docs[key.Name]
		doc := write.GetUpsert()
		if doc == nil || !strings.Contains(doc.Title, req.Query.GetText()) {
			continue
		}
		hit := &enginepb.Hit{Key: write.Key, ResourceVersion: new(doc.ResourceVersion), StableSortKey: &enginepb.StableSortKey{Value: []byte(key.Name)}}
		for i, f := range req.Fields {
			var value string
			switch f.Name {
			case resource.SEARCH_FIELD_FOLDER:
				value = doc.Folder
			case resource.SEARCH_FIELD_TITLE:
				value = doc.Title
			default:
				return nil, status.Errorf(codes.InvalidArgument, "unexpected read field %q", f.Name)
			}
			hit.Values = append(hit.Values, &resourcepb.ResourceSearchValue{FieldIndex: uint32(i), StringValues: []string{value}})
		}
		r.Hits = append(r.Hits, hit)
	}
	return r, nil
}
