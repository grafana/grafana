package resource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	authnlib "github.com/grafana/authlib/authn"
	authlib "github.com/grafana/authlib/types"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/storage/unified/resourceclient/resourceutil"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search/embed/embedder"
	"github.com/grafana/grafana/pkg/storage/unified/search/vector"
	"github.com/grafana/grafana/pkg/storage/unified/search/vector/filter"
)

// fakeWriteStore implements vectorWriteStore for handler tests.
type fakeWriteStore struct {
	// EnsureCollection/ResolveCollection behavior
	resolveFound bool
	collection   vector.Collection
	ensureErr    error
	resolveErr   error
	resolveCalls int

	// recorded calls
	ensured      []string // "group/resource"
	upserts      [][]vector.Vector
	upsertErr    error
	replaceCalls []replaceCall
	replaceErr   error
	stored       map[string]string // subresource -> content (GetSubresourceContent)
	storedFolder string
	deleteCalls  []deleteRowsCall
	deleteErr    error
	deleted      int64
	hasMore      bool
	lockCalls    int
	updateCalls  []updateMetadataCall
	updateErr    error
	updated      int64
}

type updateMetadataCall struct {
	Namespace, Resource string
	Filter              *filter.Filter
	Set                 json.RawMessage
	Unset               []string
}

type replaceCall struct {
	Namespace, Model, Resource, UID string
	Changed                         []vector.Vector
	MetadataOnly                    []vector.VectorMeta
	Desired                         []string
}

type deleteRowsCall struct {
	Namespace, Model, Resource string
	Sel                        vector.DeleteSelector
}

func (f *fakeWriteStore) ResolveCollection(_ context.Context, group, resource string) (vector.Collection, bool, error) {
	f.resolveCalls++
	if f.resolveErr != nil {
		return vector.Collection{}, false, f.resolveErr
	}
	if !f.resolveFound {
		return vector.Collection{}, false, nil
	}
	return f.collectionFor(group, resource), true, nil
}

func (f *fakeWriteStore) EnsureCollectionWithScope(_ context.Context, group, resource string, isExternal bool, scope vector.CollectionScope) (vector.Collection, error) {
	if f.ensureErr != nil {
		return vector.Collection{}, f.ensureErr
	}
	f.ensured = append(f.ensured, group+"/"+resource)
	return f.collectionFor(group, resource), nil
}

func (f *fakeWriteStore) collectionFor(group, resource string) vector.Collection {
	if f.collection.PartitionKey != "" {
		return f.collection
	}
	return vector.Collection{Group: group, Resource: resource, PartitionKey: resource + "_external", IsExternal: true, Scope: vector.ScopeTenant}
}

func (f *fakeWriteStore) Upsert(_ context.Context, vs []vector.Vector) error {
	if f.upsertErr != nil {
		return f.upsertErr
	}
	f.upserts = append(f.upserts, vs)
	return nil
}

func (f *fakeWriteStore) UpsertReplaceSubresources(_ context.Context, ns, model, res, uid string, changed []vector.Vector, metadataOnly []vector.VectorMeta, desired []string) error {
	if f.replaceErr != nil {
		return f.replaceErr
	}
	f.replaceCalls = append(f.replaceCalls, replaceCall{ns, model, res, uid, changed, metadataOnly, desired})
	return nil
}

func (f *fakeWriteStore) GetSubresourceContent(context.Context, string, string, string, string) (map[string]string, string, error) {
	return f.stored, f.storedFolder, nil
}

func (f *fakeWriteStore) DeleteRows(_ context.Context, ns, model, res string, sel vector.DeleteSelector) (int64, bool, error) {
	if f.deleteErr != nil {
		return 0, false, f.deleteErr
	}
	f.deleteCalls = append(f.deleteCalls, deleteRowsCall{ns, model, res, sel})
	return f.deleted, f.hasMore, nil
}

func (f *fakeWriteStore) UpdateMetadata(_ context.Context, ns, res string, fl *filter.Filter, set json.RawMessage, unset []string) (int64, error) {
	if f.updateErr != nil {
		return 0, f.updateErr
	}
	f.updateCalls = append(f.updateCalls, updateMetadataCall{ns, res, fl, set, unset})
	return f.updated, nil
}

func (f *fakeWriteStore) WithEntityLock(ctx context.Context, _, _, _ string, fn func(context.Context) error) error {
	f.lockCalls++
	return fn(ctx)
}

func newTestVectorStoreServer(store *fakeWriteStore) *VectorStoreServer {
	s := NewVectorStoreServer(nil, newTestEmbedder(&fakeTextEmbedder{dim: 4}), []string{"g/r"}, nil, nil, nil)
	s.store = store // swap the nil concrete backend for the fake
	return s
}

type countingTextEmbedder struct {
	client *fakeTextEmbedder
	calls  int
}

func (c *countingTextEmbedder) EmbedText(ctx context.Context, in embedder.EmbedTextInput) (embedder.EmbedTextOutput, error) {
	c.calls++
	return c.client.EmbedText(ctx, in)
}

func vsAuthedCtx() context.Context {
	return vsAuthedCtxAs("")
}

// vsAuthedCtxAs builds an authed context carrying the given service identity
// ("" = a token with no serviceIdentity claim).
func vsAuthedCtxAs(service string) context.Context {
	r := &identity.StaticRequester{UserID: 1, UserUID: "u", Namespace: "ns", Type: authlib.TypeUser}
	if service != "" {
		r.AccessTokenClaims = &authnlib.Claims[authnlib.AccessTokenClaims]{
			Rest: authnlib.AccessTokenClaims{ServiceIdentity: service},
		}
	}
	return authlib.WithAuthInfo(context.Background(), r)
}

func TestVectorStore_ServiceIdentityGate(t *testing.T) {
	s := newTestVectorStoreServer(&fakeWriteStore{})
	s.allowedServices = map[string]struct{}{"assistant": {}}

	// Allowed identity passes.
	_, err := s.Upsert(vsAuthedCtxAs("assistant"), validUpsertReq())
	require.NoError(t, err)

	// Wrong identity and identity-less tokens are denied.
	for _, svc := range []string{"intruder", ""} {
		_, err = s.Upsert(vsAuthedCtxAs(svc), validUpsertReq())
		require.Error(t, err)
		assert.Equal(t, codes.PermissionDenied, status.Code(err), "service %q", svc)
	}

	// Empty config = no restriction.
	s.allowedServices = nil
	_, err = s.Upsert(vsAuthedCtx(), validUpsertReq())
	require.NoError(t, err)

	// A stray comma in the config (empty entry) must not admit
	// identity-less tokens.
	s = newTestVectorStoreServer(&fakeWriteStore{})
	s2 := NewVectorStoreServer(nil, newTestEmbedder(&fakeTextEmbedder{dim: 4}), []string{"g/r"}, []string{"", "assistant"}, nil, nil)
	s2.store = s.store
	_, err = s2.Upsert(vsAuthedCtx(), validUpsertReq())
	require.Error(t, err)
	assert.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = s2.Upsert(vsAuthedCtxAs("assistant"), validUpsertReq())
	require.NoError(t, err)
}

func validUpsertReq() *resourcepb.VectorUpsertRequest {
	return &resourcepb.VectorUpsertRequest{
		Namespace: "ns", Group: "g", Resource: "r",
		Inputs: []*resourcepb.EmbeddingInput{{Uid: "u1", Content: "hello", Title: "T"}},
	}
}

func TestVectorStore_NoIdentityIsUnauthenticated(t *testing.T) {
	s := newTestVectorStoreServer(&fakeWriteStore{})
	_, err := s.Upsert(t.Context(), validUpsertReq())
	require.Error(t, err)
	assert.Equal(t, codes.Unauthenticated, status.Code(err))
}

func TestVectorStore_NamespaceMismatchIsPermissionDenied(t *testing.T) {
	s := newTestVectorStoreServer(&fakeWriteStore{})
	ctx := authlib.WithAuthInfo(t.Context(),
		&identity.StaticRequester{UserID: 1, UserUID: "u", Namespace: "other", Type: authlib.TypeUser})
	_, err := s.Upsert(ctx, validUpsertReq())
	require.Error(t, err)
	assert.Equal(t, codes.PermissionDenied, status.Code(err))
}

func TestVectorStore_CollectionNotAllowlistedIsNotFound(t *testing.T) {
	s := newTestVectorStoreServer(&fakeWriteStore{})
	req := validUpsertReq()
	req.Group = "not-allowed"
	_, err := s.Upsert(vsAuthedCtx(), req)
	require.Error(t, err)
	assert.Equal(t, codes.NotFound, status.Code(err))
}

func TestVectorStore_MissingKeyFieldsIsInvalidArgument(t *testing.T) {
	s := newTestVectorStoreServer(&fakeWriteStore{})
	for _, mutate := range []func(*resourcepb.VectorUpsertRequest){
		func(r *resourcepb.VectorUpsertRequest) { r.Namespace = "" },
		func(r *resourcepb.VectorUpsertRequest) { r.Group = "" },
		func(r *resourcepb.VectorUpsertRequest) { r.Resource = "" },
	} {
		req := validUpsertReq()
		mutate(req)
		_, err := s.Upsert(vsAuthedCtx(), req)
		require.Error(t, err)
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
	}
}

func TestVectorStore_UpsertHappyPath(t *testing.T) {
	store := &fakeWriteStore{}
	s := newTestVectorStoreServer(store)

	resp, err := s.Upsert(vsAuthedCtx(), &resourcepb.VectorUpsertRequest{
		Namespace: "ns", Group: "g", Resource: "r",
		Inputs: []*resourcepb.EmbeddingInput{
			{Uid: "u1", Content: "hello", Title: "One", Folder: "fold-1", Metadata: []byte(`{"k":"v"}`)},
			{Uid: "u2", Subresource: "chunk/1", Content: "world", Title: "Two"},
		},
	})
	require.NoError(t, err)
	assert.EqualValues(t, 2, resp.Upserted)
	assert.Empty(t, resp.Failures)

	// Provisioned exactly once, then wrote both rows with the partition key.
	assert.Equal(t, []string{"g/r"}, store.ensured)
	require.Len(t, store.upserts, 1)
	rows := store.upserts[0]
	require.Len(t, rows, 2)
	assert.Equal(t, "r_external", rows[0].Resource, "rows carry the partition key, not the resource name")
	assert.Equal(t, "ns", rows[0].Namespace)
	assert.Equal(t, "test/model-1", rows[0].Model)
	assert.Equal(t, "u1", rows[0].UID)
	assert.Equal(t, "One", rows[0].Title)
	assert.Equal(t, "fold-1", rows[0].Folder)
	assert.Equal(t, "hello", rows[0].Content)
	assert.NotEmpty(t, rows[0].Embedding)
	assert.Equal(t, "chunk/1", rows[1].Subresource)
	assert.Empty(t, rows[1].Folder, "folder is optional and per-input")
}

func TestVectorStore_UpsertValidation(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*resourcepb.VectorUpsertRequest)
	}{
		{"empty inputs", func(r *resourcepb.VectorUpsertRequest) { r.Inputs = nil }},
		{"too many inputs", func(r *resourcepb.VectorUpsertRequest) {
			r.Inputs = make([]*resourcepb.EmbeddingInput, 501)
			for i := range r.Inputs {
				r.Inputs[i] = &resourcepb.EmbeddingInput{Uid: "u", Content: "c", Title: "t"}
			}
		}},
		{"missing uid", func(r *resourcepb.VectorUpsertRequest) { r.Inputs[0].Uid = "" }},
		{"missing content", func(r *resourcepb.VectorUpsertRequest) { r.Inputs[0].Content = "" }},
		{"missing title", func(r *resourcepb.VectorUpsertRequest) { r.Inputs[0].Title = "" }},
		{"oversized metadata", func(r *resourcepb.VectorUpsertRequest) {
			r.Inputs[0].Metadata = []byte(`{"k":"` + strings.Repeat("x", 4096) + `"}`)
		}},
		{"invalid metadata json", func(r *resourcepb.VectorUpsertRequest) { r.Inputs[0].Metadata = []byte(`{not json`) }},
		{"metadata array not object", func(r *resourcepb.VectorUpsertRequest) { r.Inputs[0].Metadata = []byte(`[1,2]`) }},
		{"metadata scalar not object", func(r *resourcepb.VectorUpsertRequest) { r.Inputs[0].Metadata = []byte(`"x"`) }},
		{"metadata null not object", func(r *resourcepb.VectorUpsertRequest) { r.Inputs[0].Metadata = []byte(`null`) }},
		{"oversized uid", func(r *resourcepb.VectorUpsertRequest) { r.Inputs[0].Uid = strings.Repeat("u", 257) }},
		{"oversized multibyte uid", func(r *resourcepb.VectorUpsertRequest) { r.Inputs[0].Uid = strings.Repeat("ü", 257) }},
		{"oversized subresource", func(r *resourcepb.VectorUpsertRequest) { r.Inputs[0].Subresource = strings.Repeat("s", 257) }},
		{"oversized content", func(r *resourcepb.VectorUpsertRequest) {
			r.Inputs[0].Content = strings.Repeat("x", maxContentBytes+1)
		}},
		{"oversized folder", func(r *resourcepb.VectorUpsertRequest) { r.Inputs[0].Folder = strings.Repeat("f", 257) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeWriteStore{}
			s := newTestVectorStoreServer(store)
			req := validUpsertReq()
			tc.mutate(req)
			_, err := s.Upsert(vsAuthedCtx(), req)
			require.Error(t, err)
			assert.Equal(t, codes.InvalidArgument, status.Code(err))
			assert.Empty(t, store.ensured, "validation failures must not provision")
			assert.Empty(t, store.upserts)
		})
	}
}

func TestVectorStore_UpsertAccepts500Inputs(t *testing.T) {
	store := &fakeWriteStore{}
	s := newTestVectorStoreServer(store)
	req := validUpsertReq()
	req.Inputs = make([]*resourcepb.EmbeddingInput, 500)
	for i := range req.Inputs {
		req.Inputs[i] = &resourcepb.EmbeddingInput{Uid: fmt.Sprintf("uid/%d", i), Content: "content", Title: "title"}
	}

	resp, err := s.Upsert(vsAuthedCtx(), req)
	require.NoError(t, err)
	assert.EqualValues(t, 500, resp.Upserted)
	require.Len(t, store.upserts, 1)
	assert.Len(t, store.upserts[0], 500)
}

func TestVectorStore_UpsertEmbedFailureIsInternal(t *testing.T) {
	store := &fakeWriteStore{}
	s := NewVectorStoreServer(nil, newTestEmbedder(&fakeTextEmbedder{dim: 4, wantErr: errors.New("provider down")}), []string{"g/r"}, nil, nil, nil)
	s.store = store
	_, err := s.Upsert(vsAuthedCtx(), validUpsertReq())
	require.Error(t, err)
	assert.Equal(t, codes.Internal, status.Code(err))
	assert.Empty(t, store.upserts)
}

func TestVectorStore_UpsertStorageFailureIsInternal(t *testing.T) {
	store := &fakeWriteStore{upsertErr: errors.New("db down")}
	s := newTestVectorStoreServer(store)
	_, err := s.Upsert(vsAuthedCtx(), validUpsertReq())
	require.Error(t, err)
	assert.Equal(t, codes.Internal, status.Code(err))
}

func TestVectorStore_UpsertSubresourcesDiff(t *testing.T) {
	// Stored: chunk/1 (same content), chunk/2 (old content), chunk/3 (going away).
	// Inputs: chunk/1 (unchanged -> metadataOnly), chunk/2 (changed -> re-embed), chunk/4 (new -> embed).
	store := &fakeWriteStore{stored: map[string]string{
		"chunk/1": "same", "chunk/2": "old", "chunk/3": "gone",
	}}
	s := newTestVectorStoreServer(store)

	resp, err := s.UpsertSubresources(vsAuthedCtx(), &resourcepb.VectorUpsertSubresourcesRequest{
		Namespace: "ns", Group: "g", Resource: "r", Uid: "ent-1",
		Inputs: []*resourcepb.EmbeddingInput{
			{Subresource: "chunk/1", Content: "same", Title: "T1", Folder: "fold-2", Metadata: []byte(`{"embeddedAt":2}`)},
			{Subresource: "chunk/2", Content: "new", Title: "T2", Folder: "fold-2"},
			{Subresource: "chunk/4", Content: "brand", Title: "T4", Folder: "fold-2"},
		},
	})
	require.NoError(t, err)
	assert.EqualValues(t, 1, resp.Created) // chunk/4
	assert.EqualValues(t, 1, resp.Updated) // chunk/2
	assert.EqualValues(t, 1, resp.Deleted) // chunk/3

	assert.Equal(t, 1, store.lockCalls, "flow runs under the entity lock")
	require.Len(t, store.replaceCalls, 1)
	call := store.replaceCalls[0]
	assert.Equal(t, "ent-1", call.UID)
	assert.Equal(t, "r_external", call.Resource)
	assert.ElementsMatch(t, []string{"chunk/1", "chunk/2", "chunk/4"}, call.Desired)
	require.Len(t, call.Changed, 2) // chunk/2 + chunk/4 embedded
	require.Len(t, call.MetadataOnly, 1)
	assert.Equal(t, "chunk/1", call.MetadataOnly[0].Subresource)
	assert.Equal(t, "fold-2", call.MetadataOnly[0].Folder, "folder refreshes even without re-embed")
	assert.JSONEq(t, `{"embeddedAt":2}`, string(call.MetadataOnly[0].Metadata))
	for _, v := range call.Changed {
		assert.Equal(t, "fold-2", v.Folder)
	}
}

func TestVectorStore_UpsertSubresourcesAccepts501Chunks(t *testing.T) {
	store := &fakeWriteStore{}
	s := newTestVectorStoreServer(store)
	inputs := make([]*resourcepb.EmbeddingInput, 501)
	for i := range inputs {
		inputs[i] = &resourcepb.EmbeddingInput{Subresource: fmt.Sprintf("chunk/%d", i), Content: "content", Title: "title"}
	}

	resp, err := s.UpsertSubresources(vsAuthedCtx(), &resourcepb.VectorUpsertSubresourcesRequest{
		Namespace: "ns", Group: "g", Resource: "r", Uid: "entity", Inputs: inputs,
	})
	require.NoError(t, err)
	assert.EqualValues(t, 501, resp.Created)
	require.Len(t, store.replaceCalls, 1)
	assert.Len(t, store.replaceCalls[0].Changed, 501)
	assert.Len(t, store.replaceCalls[0].Desired, 501)
}

func TestVectorStore_UpsertSubresourcesAccepts2000Chunks(t *testing.T) {
	store := &fakeWriteStore{}
	s := newTestVectorStoreServer(store)
	inputs := make([]*resourcepb.EmbeddingInput, 2000)
	for i := range inputs {
		inputs[i] = &resourcepb.EmbeddingInput{Subresource: fmt.Sprintf("chunk/%d", i), Content: "content", Title: "title"}
	}

	resp, err := s.UpsertSubresources(vsAuthedCtx(), &resourcepb.VectorUpsertSubresourcesRequest{
		Namespace: "ns", Group: "g", Resource: "r", Uid: "entity", Inputs: inputs,
	})
	require.NoError(t, err)
	assert.EqualValues(t, 2000, resp.Created)
	require.Len(t, store.replaceCalls, 1)
	assert.Len(t, store.replaceCalls[0].Changed, 2000)
	assert.Len(t, store.replaceCalls[0].Desired, 2000)
}

func TestVectorStore_UpsertSubresourcesRejects2001ChunksBeforeEmbeddingOrWrites(t *testing.T) {
	store := &fakeWriteStore{}
	s := newTestVectorStoreServer(store)
	counter := &countingTextEmbedder{client: &fakeTextEmbedder{dim: 4}}
	s.embedder.TextEmbedder = counter
	inputs := make([]*resourcepb.EmbeddingInput, 2001)
	for i := range inputs {
		inputs[i] = &resourcepb.EmbeddingInput{Subresource: fmt.Sprintf("chunk/%d", i), Content: "content", Title: "title"}
	}

	_, err := s.UpsertSubresources(vsAuthedCtx(), &resourcepb.VectorUpsertSubresourcesRequest{
		Namespace: "ns", Group: "g", Resource: "r", Uid: "entity", Inputs: inputs,
	})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.EqualError(t, err, "rpc error: code = InvalidArgument desc = too many inputs: 2001 > 2000")
	assert.Zero(t, counter.calls)
	assert.Empty(t, store.ensured)
	assert.Zero(t, store.lockCalls)
	assert.Empty(t, store.replaceCalls)
}

func TestVectorStore_UpsertSubresourcesValidation(t *testing.T) {
	store := &fakeWriteStore{}
	s := newTestVectorStoreServer(store)

	// Missing uid.
	_, err := s.UpsertSubresources(vsAuthedCtx(), &resourcepb.VectorUpsertSubresourcesRequest{
		Namespace: "ns", Group: "g", Resource: "r",
		Inputs: []*resourcepb.EmbeddingInput{{Subresource: "c", Content: "x", Title: "t"}},
	})
	require.Error(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))

	// Empty inputs.
	_, err = s.UpsertSubresources(vsAuthedCtx(), &resourcepb.VectorUpsertSubresourcesRequest{
		Namespace: "ns", Group: "g", Resource: "r", Uid: "e",
	})
	require.Error(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))

	// 256 multibyte chars fit VARCHAR(256): char count governs, not bytes.
	okReq := validUpsertReq()
	okReq.Inputs[0].Uid = strings.Repeat("ü", 256)
	_, err = s.Upsert(vsAuthedCtx(), okReq)
	require.NoError(t, err)

	// Oversized request uid.
	_, err = s.UpsertSubresources(vsAuthedCtx(), &resourcepb.VectorUpsertSubresourcesRequest{
		Namespace: "ns", Group: "g", Resource: "r", Uid: strings.Repeat("e", 257),
		Inputs: []*resourcepb.EmbeddingInput{{Subresource: "c", Content: "x", Title: "t"}},
	})
	require.Error(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))

	// Mismatched input uid.
	_, err = s.UpsertSubresources(vsAuthedCtx(), &resourcepb.VectorUpsertSubresourcesRequest{
		Namespace: "ns", Group: "g", Resource: "r", Uid: "e",
		Inputs: []*resourcepb.EmbeddingInput{{Uid: "other", Subresource: "c", Content: "x", Title: "t"}},
	})
	require.Error(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))

	// Duplicate subresource in inputs.
	_, err = s.UpsertSubresources(vsAuthedCtx(), &resourcepb.VectorUpsertSubresourcesRequest{
		Namespace: "ns", Group: "g", Resource: "r", Uid: "e",
		Inputs: []*resourcepb.EmbeddingInput{
			{Subresource: "c", Content: "x", Title: "t"},
			{Subresource: "c", Content: "y", Title: "t"},
		},
	})
	require.Error(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestVectorStore_DeleteByUIDs(t *testing.T) {
	store := &fakeWriteStore{resolveFound: true, deleted: 3}
	s := newTestVectorStoreServer(store)

	resp, err := s.Delete(vsAuthedCtx(), &resourcepb.VectorDeleteRequest{
		Namespace: "ns", Group: "g", Resource: "r",
		Selector: &resourcepb.VectorDeleteRequest_Uids{Uids: &resourcepb.StringList{Values: []string{"u1", "u2"}}},
	})
	require.NoError(t, err)
	assert.EqualValues(t, 3, resp.Deleted)
	assert.False(t, resp.HasMore)
	require.Len(t, store.deleteCalls, 1)
	assert.Equal(t, []string{"u1", "u2"}, store.deleteCalls[0].Sel.UIDs)
	assert.Equal(t, "r_external", store.deleteCalls[0].Resource)
	assert.Empty(t, store.ensured, "delete must never provision")
}

func TestVectorStore_DeleteAccepts500UIDs(t *testing.T) {
	store := &fakeWriteStore{resolveFound: true, deleted: 500}
	s := newTestVectorStoreServer(store)
	uids := make([]string, 500)
	for i := range uids {
		uids[i] = fmt.Sprintf("uid/%d", i)
	}

	resp, err := s.Delete(vsAuthedCtx(), &resourcepb.VectorDeleteRequest{
		Namespace: "ns", Group: "g", Resource: "r",
		Selector: &resourcepb.VectorDeleteRequest_Uids{Uids: &resourcepb.StringList{Values: uids}},
	})
	require.NoError(t, err)
	assert.EqualValues(t, 500, resp.Deleted)
	require.Len(t, store.deleteCalls, 1)
	assert.Equal(t, uids, store.deleteCalls[0].Sel.UIDs)
}

func TestVectorStoreScopeConflictStopsUpsertsBeforeEmbedding(t *testing.T) {
	for _, tc := range []struct {
		name  string
		write func(*VectorStoreServer) error
	}{
		{name: "upsert", write: func(s *VectorStoreServer) error {
			_, err := s.Upsert(vsAuthedCtx(), validUpsertReq())
			return err
		}},
		{name: "upsert subresources", write: func(s *VectorStoreServer) error {
			_, err := s.UpsertSubresources(vsAuthedCtx(), &resourcepb.VectorUpsertSubresourcesRequest{
				Namespace: "ns", Group: "g", Resource: "r", Uid: "same-uid",
				Inputs: []*resourcepb.EmbeddingInput{{Subresource: "chunk/1", Content: "content", Title: "Title"}},
			})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeWriteStore{ensureErr: fmt.Errorf("catalog scope conflict: %w", vector.ErrCollectionScopeMismatch)}
			s := newTestVectorStoreServer(store)
			counter := &countingTextEmbedder{client: &fakeTextEmbedder{dim: 4}}
			s.embedder.TextEmbedder = counter

			err := tc.write(s)
			require.Equal(t, codes.Internal, status.Code(err))
			require.Zero(t, counter.calls, "scope conflicts must stop before embedding")
			require.Empty(t, store.upserts)
			require.Empty(t, store.replaceCalls)
			require.Zero(t, store.lockCalls)
		})
	}
}

func TestVectorStore_DeleteAll(t *testing.T) {
	store := &fakeWriteStore{resolveFound: true, deleted: 10000, hasMore: true}
	s := newTestVectorStoreServer(store)

	resp, err := s.Delete(vsAuthedCtx(), &resourcepb.VectorDeleteRequest{
		Namespace: "ns", Group: "g", Resource: "r",
		Selector: &resourcepb.VectorDeleteRequest_DeleteAll{DeleteAll: true},
	})
	require.NoError(t, err)
	assert.EqualValues(t, 10000, resp.Deleted)
	assert.True(t, resp.HasMore)
	require.Len(t, store.deleteCalls, 1)
	assert.True(t, store.deleteCalls[0].Sel.All)
	assert.Equal(t, 10000, store.deleteCalls[0].Sel.Limit)
}

func TestVectorStore_DeleteSelectorValidation(t *testing.T) {
	store := &fakeWriteStore{resolveFound: true}
	s := newTestVectorStoreServer(store)

	// No selector.
	_, err := s.Delete(vsAuthedCtx(), &resourcepb.VectorDeleteRequest{Namespace: "ns", Group: "g", Resource: "r"})
	require.Error(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))

	// delete_all=false.
	_, err = s.Delete(vsAuthedCtx(), &resourcepb.VectorDeleteRequest{
		Namespace: "ns", Group: "g", Resource: "r",
		Selector: &resourcepb.VectorDeleteRequest_DeleteAll{DeleteAll: false},
	})
	require.Error(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))

	// Empty uids list.
	_, err = s.Delete(vsAuthedCtx(), &resourcepb.VectorDeleteRequest{
		Namespace: "ns", Group: "g", Resource: "r",
		Selector: &resourcepb.VectorDeleteRequest_Uids{Uids: &resourcepb.StringList{}},
	})
	require.Error(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))

	// Too many uids.
	many := make([]string, 501)
	for i := range many {
		many[i] = "u"
	}
	_, err = s.Delete(vsAuthedCtx(), &resourcepb.VectorDeleteRequest{
		Namespace: "ns", Group: "g", Resource: "r",
		Selector: &resourcepb.VectorDeleteRequest_Uids{Uids: &resourcepb.StringList{Values: many}},
	})
	require.Error(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))

	// Empty filter ({} parses to no filter) is rejected.
	_, err = s.Delete(vsAuthedCtx(), &resourcepb.VectorDeleteRequest{
		Namespace: "ns", Group: "g", Resource: "r",
		Selector: &resourcepb.VectorDeleteRequest_Filter{Filter: []byte(`{}`)},
	})
	require.Error(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))

	// Malformed filter is rejected.
	_, err = s.Delete(vsAuthedCtx(), &resourcepb.VectorDeleteRequest{
		Namespace: "ns", Group: "g", Resource: "r",
		Selector: &resourcepb.VectorDeleteRequest_Filter{Filter: []byte(`{"$and": "not-an-array"}`)},
	})
	require.Error(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestVectorStore_DeleteByFilter(t *testing.T) {
	store := &fakeWriteStore{resolveFound: true, deleted: 3}
	s := newTestVectorStoreServer(store)

	resp, err := s.Delete(vsAuthedCtx(), &resourcepb.VectorDeleteRequest{
		Namespace: "ns", Group: "g", Resource: "r",
		Selector: &resourcepb.VectorDeleteRequest_Filter{Filter: []byte(`{"status":"stale"}`)},
	})
	require.NoError(t, err)
	assert.EqualValues(t, 3, resp.Deleted)
	require.Len(t, store.deleteCalls, 1)
	sel := store.deleteCalls[0].Sel
	require.NotNil(t, sel.Filter)
	assert.True(t, sel.AllModels)
	assert.Empty(t, sel.UIDs)
	assert.False(t, sel.All)
}

func TestVectorStore_UpdateMetadata(t *testing.T) {
	store := &fakeWriteStore{resolveFound: true, updated: 2}
	s := newTestVectorStoreServer(store)

	resp, err := s.UpdateMetadata(vsAuthedCtx(), &resourcepb.VectorUpdateMetadataRequest{
		Namespace: "ns", Group: "g", Resource: "r",
		Filter: []byte(`{"status":"open"}`),
		Set:    []byte(`{"status":"resolved"}`),
		Unset:  []string{"owner"},
	})
	require.NoError(t, err)
	assert.EqualValues(t, 2, resp.Updated)
	require.Len(t, store.updateCalls, 1)
	c := store.updateCalls[0]
	assert.Equal(t, "r_external", c.Resource)
	require.NotNil(t, c.Filter)
	assert.JSONEq(t, `{"status":"resolved"}`, string(c.Set))
	assert.Equal(t, []string{"owner"}, c.Unset)
}

func TestVectorStore_UpdateMetadataValidation(t *testing.T) {
	store := &fakeWriteStore{resolveFound: true}
	s := newTestVectorStoreServer(store)
	base := func() *resourcepb.VectorUpdateMetadataRequest {
		return &resourcepb.VectorUpdateMetadataRequest{
			Namespace: "ns", Group: "g", Resource: "r",
			Filter: []byte(`{"status":"open"}`), Set: []byte(`{"a":1}`),
		}
	}
	cases := []struct {
		name   string
		mutate func(*resourcepb.VectorUpdateMetadataRequest)
	}{
		{"empty filter", func(r *resourcepb.VectorUpdateMetadataRequest) { r.Filter = []byte(`{}`) }},
		{"malformed filter", func(r *resourcepb.VectorUpdateMetadataRequest) { r.Filter = []byte(`{"$or":5}`) }},
		{"no set or unset", func(r *resourcepb.VectorUpdateMetadataRequest) { r.Set = nil; r.Unset = nil }},
		{"set not an object", func(r *resourcepb.VectorUpdateMetadataRequest) { r.Set = []byte(`[1,2]`) }},
		{"set is null", func(r *resourcepb.VectorUpdateMetadataRequest) { r.Set = []byte(`null`) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := base()
			tc.mutate(req)
			_, err := s.UpdateMetadata(vsAuthedCtx(), req)
			require.Error(t, err)
			assert.Equal(t, codes.InvalidArgument, status.Code(err))
		})
	}
}

func TestVectorStore_FilterTooManyValuesIsInvalidArgument(t *testing.T) {
	store := &fakeWriteStore{resolveFound: true}
	s := newTestVectorStoreServer(store)

	vals := make([]string, maxFilterValues+1)
	for i := range vals {
		vals[i] = "v"
	}
	b, _ := json.Marshal(map[string]any{"uid": map[string]any{"$in": vals}})

	_, err := s.Delete(vsAuthedCtx(), &resourcepb.VectorDeleteRequest{
		Namespace: "ns", Group: "g", Resource: "r",
		Selector: &resourcepb.VectorDeleteRequest_Filter{Filter: b},
	})
	require.Error(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))

	_, err = s.UpdateMetadata(vsAuthedCtx(), &resourcepb.VectorUpdateMetadataRequest{
		Namespace: "ns", Group: "g", Resource: "r", Filter: b, Set: []byte(`{"a":1}`),
	})
	require.Error(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestVectorStore_UpdateMetadataUnprovisionedIsNotFound(t *testing.T) {
	store := &fakeWriteStore{resolveFound: false}
	s := newTestVectorStoreServer(store)
	_, err := s.UpdateMetadata(vsAuthedCtx(), &resourcepb.VectorUpdateMetadataRequest{
		Namespace: "ns", Group: "g", Resource: "r",
		Filter: []byte(`{"status":"open"}`), Set: []byte(`{"a":1}`),
	})
	require.Error(t, err)
	assert.Equal(t, codes.NotFound, status.Code(err))
}

func TestVectorStore_DeleteUnprovisionedIsNotFound(t *testing.T) {
	store := &fakeWriteStore{resolveFound: false}
	s := newTestVectorStoreServer(store)
	_, err := s.Delete(vsAuthedCtx(), &resourcepb.VectorDeleteRequest{
		Namespace: "ns", Group: "g", Resource: "r",
		Selector: &resourcepb.VectorDeleteRequest_Uids{Uids: &resourcepb.StringList{Values: []string{"u"}}},
	})
	require.Error(t, err)
	assert.Equal(t, codes.NotFound, status.Code(err))
}

func TestVectorStore_DeleteInternalCollectionIsNotFound(t *testing.T) {
	// A fat-fingered vector_allowed_external_collections entry naming an
	// internal pair must not let external callers delete its rows, nor
	// learn it exists: same NotFound as an unprovisioned collection.
	store := &fakeWriteStore{
		resolveFound: true,
		collection:   vector.Collection{Group: "g", Resource: "r", PartitionKey: "r", IsExternal: false},
	}
	s := newTestVectorStoreServer(store)
	_, err := s.Delete(vsAuthedCtx(), &resourcepb.VectorDeleteRequest{
		Namespace: "ns", Group: "g", Resource: "r",
		Selector: &resourcepb.VectorDeleteRequest_Uids{Uids: &resourcepb.StringList{Values: []string{"u"}}},
	})
	require.Error(t, err)
	assert.Equal(t, codes.NotFound, status.Code(err))
	assert.Empty(t, store.deleteCalls, "must not delete rows for an internal collection")
}

func TestVectorStore_DeleteResolveFailureWithCancelledContextIsCanceled(t *testing.T) {
	store := &fakeWriteStore{resolveErr: errors.New("db down")}
	s := newTestVectorStoreServer(store)
	ctx, cancel := context.WithCancel(vsAuthedCtx())
	cancel()

	_, err := s.Delete(ctx, &resourcepb.VectorDeleteRequest{
		Namespace: "ns", Group: "g", Resource: "r",
		Selector: &resourcepb.VectorDeleteRequest_Uids{Uids: &resourcepb.StringList{Values: []string{"u"}}},
	})
	require.Error(t, err)
	assert.Equal(t, codes.Canceled, status.Code(err), "a dead caller context wins over the downstream fault")
}

func TestVectorStore_UpsertSubresourcesNoChangesSkipsEmbed(t *testing.T) {
	fake := &fakeTextEmbedder{dim: 4}
	store := &fakeWriteStore{stored: map[string]string{"c": "same"}}
	s := NewVectorStoreServer(nil, newTestEmbedder(fake), []string{"g/r"}, nil, nil, nil)
	s.store = store

	resp, err := s.UpsertSubresources(vsAuthedCtx(), &resourcepb.VectorUpsertSubresourcesRequest{
		Namespace: "ns", Group: "g", Resource: "r", Uid: "e",
		Inputs: []*resourcepb.EmbeddingInput{{Subresource: "c", Content: "same", Title: "t", Metadata: []byte(`{"m":1}`)}},
	})
	require.NoError(t, err)
	assert.Zero(t, resp.Created+resp.Updated+resp.Deleted)
	assert.Empty(t, fake.gotIn.Texts, "nothing embedded")
	require.Len(t, store.replaceCalls, 1, "metadataOnly still written")
	assert.Len(t, store.replaceCalls[0].MetadataOnly, 1)
}

func TestVectorStore_UpsertEmbedQuotaErrorKeepsRetryableCode(t *testing.T) {
	// A provider error already carrying a retryable gRPC code must pass
	// through so client retry policies keyed on ResourceExhausted work.
	store := &fakeWriteStore{}
	s := NewVectorStoreServer(nil, newTestEmbedder(&fakeTextEmbedder{
		dim: 4, wantErr: status.Error(codes.ResourceExhausted, "provider quota"),
	}), []string{"g/r"}, nil, nil, nil)
	s.store = store

	_, err := s.Upsert(vsAuthedCtx(), validUpsertReq())
	require.Error(t, err)
	assert.Equal(t, codes.ResourceExhausted, status.Code(err))
	assert.Empty(t, store.upserts)
}

func TestWriteStatusError_NilErrorIsInternal(t *testing.T) {
	// The embed count-mismatch path passes a nil error; must not panic and
	// must map to Internal.
	err := writeStatusError(t.Context(), nil, "boom")
	require.Error(t, err)
	assert.Equal(t, codes.Internal, status.Code(err))
}

func TestWriteStatusError_RetryableEmbedError(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	expired, cancelExpired := context.WithTimeout(t.Context(), 0)
	defer cancelExpired()
	throttled := fmt.Errorf("embed batch: %w", &embedder.RetryableError{Err: errors.New("provider throttled"), RetryAfter: 2 * time.Second, Throttled: true})
	for _, tt := range []struct {
		name       string
		ctx        context.Context
		err        error
		wantCode   codes.Code
		wantDelay  time.Duration
		wantReason string
	}{
		{name: "throttled", ctx: t.Context(), err: throttled, wantCode: codes.ResourceExhausted, wantDelay: 2 * time.Second, wantReason: embeddingThrottledReason},
		{name: "throttled without hint", ctx: t.Context(), err: &embedder.RetryableError{Err: errors.New("quota"), Throttled: true}, wantCode: codes.ResourceExhausted, wantReason: embeddingThrottledReason},
		{name: "transient", ctx: t.Context(), err: &embedder.RetryableError{Err: errors.New("provider unavailable")}, wantCode: codes.Unavailable, wantReason: embeddingUnavailableReason},
		{name: "transient with hint", ctx: t.Context(), err: &embedder.RetryableError{Err: errors.New("provider unavailable"), RetryAfter: time.Second}, wantCode: codes.Unavailable, wantDelay: time.Second, wantReason: embeddingUnavailableReason},
		{name: "other", ctx: t.Context(), err: errors.New("provider rejected input"), wantCode: codes.Internal},
		{name: "nil", ctx: t.Context(), wantCode: codes.Internal},
		{name: "canceled wins", ctx: canceled, err: throttled, wantCode: codes.Canceled},
		{name: "deadline wins", ctx: expired, err: throttled, wantCode: codes.DeadlineExceeded},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := writeStatusError(tt.ctx, tt.err, "embed batch")
			st := status.Convert(err)
			assert.Equal(t, tt.wantCode, st.Code())
			assert.Equal(t, "embed batch", st.Message(), "provider text must not reach the client")
			assertRetryDelay(t, st, tt.wantDelay)
			assert.Equal(t, tt.wantReason, resourceutil.ErrorResultFromGRPCDetails(err).GetReason())
		})
	}
}

func TestVectorStore_UpsertThrottledEmbedIsResourceExhausted(t *testing.T) {
	store := &fakeWriteStore{}
	s := NewVectorStoreServer(nil, newTestEmbedder(&fakeTextEmbedder{
		dim: 4, wantErr: fmt.Errorf("bedrock: invoke: %w", &embedder.RetryableError{Err: errors.New("throttled"), RetryAfter: time.Minute, Throttled: true}),
	}), []string{"g/r"}, nil, nil, nil)
	s.store = store

	_, err := s.Upsert(vsAuthedCtx(), validUpsertReq())
	st := status.Convert(err)
	assert.Equal(t, codes.ResourceExhausted, st.Code())
	assertRetryDelay(t, st, time.Minute)
	assert.Empty(t, store.upserts)
}

// assertRetryDelay checks the status's RetryInfo; zero means none is attached.
func assertRetryDelay(t *testing.T, st *status.Status, want time.Duration) {
	t.Helper()
	var infos []*errdetails.RetryInfo
	for _, detail := range st.Details() {
		if info, ok := detail.(*errdetails.RetryInfo); ok {
			infos = append(infos, info)
		}
	}
	if want == 0 {
		assert.Empty(t, infos)
		return
	}
	require.Len(t, infos, 1)
	assert.Equal(t, want, infos[0].GetRetryDelay().AsDuration())
}

func TestVectorStore_InternalCollectionMismatchIsNotFound(t *testing.T) {
	// Allowlisted name whose catalog row is internal must answer exactly
	// like an absent collection — not Internal — so callers can't probe.
	store := &fakeWriteStore{ensureErr: fmt.Errorf("collection g/r is internal: %w", vector.ErrCollectionKindMismatch)}
	s := newTestVectorStoreServer(store)

	_, err := s.Upsert(vsAuthedCtx(), validUpsertReq())
	require.Error(t, err)
	assert.Equal(t, codes.NotFound, status.Code(err))

	_, err = s.UpsertSubresources(vsAuthedCtx(), &resourcepb.VectorUpsertSubresourcesRequest{
		Namespace: "ns", Group: "g", Resource: "r", Uid: "u1",
		Inputs: []*resourcepb.EmbeddingInput{{Subresource: "c", Content: "x", Title: "t"}},
	})
	require.Error(t, err)
	assert.Equal(t, codes.NotFound, status.Code(err))
}

func sharedWriteServer(store *fakeWriteStore) *VectorStoreServer {
	s := NewVectorStoreServer(nil, newTestEmbedder(&fakeTextEmbedder{dim: 4}), nil, nil, map[string][]string{"g/r": {"publisher"}}, nil)
	s.store = store
	return s
}

func TestSharedVectorStoreRequiresPublisherAcrossMutations(t *testing.T) {
	store := &fakeWriteStore{resolveFound: true, collection: vector.Collection{Group: "g", Resource: "r", PartitionKey: "r_external", IsExternal: true, Scope: vector.ScopeShared}}
	s := sharedWriteServer(store)
	for _, service := range []string{"", "tenant-scoped-service"} {
		ctx := vsAuthedCtxAs(service)
		_, err := s.Upsert(ctx, validUpsertReq())
		require.Equal(t, codes.PermissionDenied, status.Code(err))
		_, err = s.UpsertSubresources(ctx, &resourcepb.VectorUpsertSubresourcesRequest{Namespace: "ns", Group: "g", Resource: "r", Uid: "u", Inputs: []*resourcepb.EmbeddingInput{{Content: "a", Title: "t"}}})
		require.Equal(t, codes.PermissionDenied, status.Code(err))
		_, err = s.Delete(ctx, &resourcepb.VectorDeleteRequest{Namespace: "ns", Group: "g", Resource: "r", Selector: &resourcepb.VectorDeleteRequest_DeleteAll{DeleteAll: true}})
		require.Equal(t, codes.PermissionDenied, status.Code(err))
		_, err = s.UpdateMetadata(ctx, &resourcepb.VectorUpdateMetadataRequest{Namespace: "ns", Group: "g", Resource: "r", Filter: []byte(`{"x":1}`), Set: []byte(`{"x":2}`)})
		require.Equal(t, codes.PermissionDenied, status.Code(err))
	}
	require.Empty(t, store.upserts)
	require.Empty(t, store.deleteCalls)
	require.Empty(t, store.updateCalls)
}

func TestSharedVectorStorePublishersAreCollectionSpecificAcrossMutations(t *testing.T) {
	for _, tc := range []struct{ resource, allowed, denied string }{
		{"r", "publisher-a", "publisher-b"},
		{"other", "publisher-b", "publisher-a"},
	} {
		for _, method := range []string{"Upsert", "UpsertSubresources", "Delete", "UpdateMetadata"} {
			t.Run(tc.resource+"/"+method, func(t *testing.T) {
				store := &fakeWriteStore{resolveFound: true, collection: vector.Collection{Group: "g", Resource: tc.resource, PartitionKey: "r_external", IsExternal: true, Scope: vector.ScopeShared}}
				embed := &countingTextEmbedder{client: &fakeTextEmbedder{dim: 4}}
				s := NewVectorStoreServer(nil, newTestEmbedder(&fakeTextEmbedder{dim: 4}), nil, nil, map[string][]string{"g/r": {"publisher-a"}, "g/other": {"publisher-b"}}, nil)
				s.store = store
				s.embedder.TextEmbedder = embed
				call := func(service string) error {
					ctx := vsAuthedCtxAs(service)
					switch method {
					case "Upsert":
						req := validUpsertReq()
						req.Resource = tc.resource
						_, err := s.Upsert(ctx, req)
						return err
					case "UpsertSubresources":
						_, err := s.UpsertSubresources(ctx, &resourcepb.VectorUpsertSubresourcesRequest{Namespace: "ns", Group: "g", Resource: tc.resource, Uid: "u", Inputs: []*resourcepb.EmbeddingInput{{Content: "a", Title: "t"}}})
						return err
					case "Delete":
						_, err := s.Delete(ctx, &resourcepb.VectorDeleteRequest{Namespace: "ns", Group: "g", Resource: tc.resource, Selector: &resourcepb.VectorDeleteRequest_DeleteAll{DeleteAll: true}})
						return err
					default:
						_, err := s.UpdateMetadata(ctx, &resourcepb.VectorUpdateMetadataRequest{Namespace: "ns", Group: "g", Resource: tc.resource, Filter: []byte(`{"x":1}`), Set: []byte(`{"x":2}`)})
						return err
					}
				}
				require.Equal(t, codes.PermissionDenied, status.Code(call(tc.denied)))
				require.Empty(t, store.ensured)
				require.Zero(t, store.resolveCalls)
				require.Empty(t, store.upserts)
				require.Empty(t, store.replaceCalls)
				require.Empty(t, store.deleteCalls)
				require.Empty(t, store.updateCalls)
				require.Zero(t, embed.calls)
				require.NoError(t, call(tc.allowed))
				require.NotZero(t, len(store.ensured)+store.resolveCalls)
			})
		}
	}
}

func TestSharedVectorStoreWritesUseSharedNamespace(t *testing.T) {
	store := &fakeWriteStore{resolveFound: true, collection: vector.Collection{Group: "g", Resource: "r", PartitionKey: "r_external", IsExternal: true, Scope: vector.ScopeShared}}
	s := sharedWriteServer(store)
	embed := &fakeTextEmbedder{dim: 4}
	s.embedder.TextEmbedder = embed
	ctx := vsAuthedCtxAs("publisher")
	_, err := s.Upsert(ctx, validUpsertReq())
	require.NoError(t, err)
	require.Equal(t, vector.SharedNamespace, store.upserts[0][0].Namespace)
	require.Equal(t, "ns", embed.gotIn.Tenant)
	_, err = s.UpsertSubresources(ctx, &resourcepb.VectorUpsertSubresourcesRequest{Namespace: "ns", Group: "g", Resource: "r", Uid: "u", Inputs: []*resourcepb.EmbeddingInput{{Content: "a", Title: "t"}}})
	require.NoError(t, err)
	require.Equal(t, vector.SharedNamespace, store.replaceCalls[0].Namespace)
	require.Equal(t, vector.SharedNamespace, store.replaceCalls[0].Changed[0].Namespace)
	_, err = s.Delete(ctx, &resourcepb.VectorDeleteRequest{Namespace: "ns", Group: "g", Resource: "r", Selector: &resourcepb.VectorDeleteRequest_DeleteAll{DeleteAll: true}})
	require.NoError(t, err)
	require.Equal(t, vector.SharedNamespace, store.deleteCalls[0].Namespace)
	_, err = s.UpdateMetadata(ctx, &resourcepb.VectorUpdateMetadataRequest{Namespace: "ns", Group: "g", Resource: "r", Filter: []byte(`{"x":1}`), Set: []byte(`{"x":2}`)})
	require.NoError(t, err)
	require.Equal(t, vector.SharedNamespace, store.updateCalls[0].Namespace)
}

func TestSharedVectorStoreRejectsFolders(t *testing.T) {
	store := &fakeWriteStore{}
	s := sharedWriteServer(store)
	embed := &countingTextEmbedder{client: &fakeTextEmbedder{dim: 4}}
	s.embedder.TextEmbedder = embed
	req := validUpsertReq()
	req.Inputs[0].Folder = "private"
	_, err := s.Upsert(vsAuthedCtxAs("publisher"), req)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = s.UpsertSubresources(vsAuthedCtxAs("publisher"), &resourcepb.VectorUpsertSubresourcesRequest{
		Namespace: "ns", Group: "g", Resource: "r", Uid: "u",
		Inputs: []*resourcepb.EmbeddingInput{{Subresource: "section", Content: "body", Title: "title", Folder: "private"}},
	})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	require.Empty(t, store.ensured, "rejected folders must not provision a collection")
	require.Empty(t, store.upserts)
	require.Empty(t, store.replaceCalls)
	require.Zero(t, embed.calls, "rejected folders must not be embedded")
}

func TestSharedVectorStoreFailsClosedOnPolicyDisagreement(t *testing.T) {
	for _, tc := range []struct {
		name         string
		tenantScoped []string
		shared       map[string][]string
		catalogScope vector.CollectionScope
		want         codes.Code
	}{
		{name: "missing enrollment", catalogScope: vector.ScopeShared, want: codes.NotFound},
		{name: "empty publisher list", shared: map[string][]string{"g/r": {}}, catalogScope: vector.ScopeShared, want: codes.Internal},
		{name: "empty publisher identity", shared: map[string][]string{"g/r": {""}}, catalogScope: vector.ScopeShared, want: codes.Internal},
		{name: "overlapping enrollment", tenantScoped: []string{"g/r"}, shared: map[string][]string{"g/r": {"publisher"}}, catalogScope: vector.ScopeShared, want: codes.Internal},
		{name: "shared enrollment tenant catalog", shared: map[string][]string{"g/r": {"publisher"}}, catalogScope: vector.ScopeTenant, want: codes.Internal},
		{name: "tenant-scoped enrollment shared catalog", tenantScoped: []string{"g/r"}, catalogScope: vector.ScopeShared, want: codes.Internal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeWriteStore{collection: vector.Collection{Group: "g", Resource: "r", PartitionKey: "r_external", IsExternal: true, Scope: tc.catalogScope}}
			s := NewVectorStoreServer(nil, newTestEmbedder(&fakeTextEmbedder{dim: 4}), tc.tenantScoped, nil, tc.shared, nil)
			s.store = store
			_, err := s.Upsert(vsAuthedCtxAs("publisher"), validUpsertReq())
			require.Equal(t, tc.want, status.Code(err))
			require.Empty(t, store.upserts)
		})
	}
}

func TestSharedVectorStoreMarkerNamedTenantHasNoAuthority(t *testing.T) {
	store := &fakeWriteStore{}
	s := sharedWriteServer(store)
	ctx := authlib.WithAuthInfo(t.Context(), &identity.StaticRequester{UserID: 1, UserUID: "u", Namespace: vector.SharedNamespace, Type: authlib.TypeUser})
	req := validUpsertReq()
	req.Namespace = vector.SharedNamespace
	_, err := s.Upsert(ctx, req)
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	req.Namespace = "different-tenant"
	_, err = s.Upsert(ctx, req)
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	require.Empty(t, store.ensured)
}

func TestVectorStoreRejectsClusterNamespaceBeforePublisherMutations(t *testing.T) {
	store := &fakeWriteStore{resolveFound: true, collection: vector.Collection{
		Group: "g", Resource: "r", PartitionKey: "r_external", IsExternal: true, Scope: vector.ScopeShared,
	}}
	s := sharedWriteServer(store)
	ctx := authlib.WithAuthInfo(t.Context(), &identity.StaticRequester{
		Type: authlib.TypeAccessPolicy, Namespace: "*",
		AccessTokenClaims: &authnlib.Claims[authnlib.AccessTokenClaims]{Rest: authnlib.AccessTokenClaims{ServiceIdentity: "publisher"}},
	})

	upsert := validUpsertReq()
	upsert.Namespace = ClusterNamespace
	_, err := s.Upsert(ctx, upsert)
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	require.ErrorContains(t, err, "reserved search namespace")
	_, err = s.Delete(ctx, &resourcepb.VectorDeleteRequest{
		Namespace: ClusterNamespace, Group: "g", Resource: "r", Selector: &resourcepb.VectorDeleteRequest_DeleteAll{DeleteAll: true},
	})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	require.ErrorContains(t, err, "reserved search namespace")
	_, err = s.UpdateMetadata(ctx, &resourcepb.VectorUpdateMetadataRequest{
		Namespace: ClusterNamespace, Group: "g", Resource: "r", Filter: []byte(`{"x":1}`), Set: []byte(`{"x":2}`),
	})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	require.ErrorContains(t, err, "reserved search namespace")
	require.Zero(t, store.resolveCalls)
	require.Empty(t, store.ensured)
	require.Empty(t, store.upserts)
	require.Empty(t, store.deleteCalls)
	require.Empty(t, store.updateCalls)
}

func TestSharedVectorStoreDeleteAndMetadataDoNotProvisionOnMissingOrFailedLookup(t *testing.T) {
	for _, tc := range []struct {
		name      string
		lookupErr error
		want      codes.Code
	}{
		{name: "missing collection", want: codes.NotFound},
		{name: "catalog unavailable", lookupErr: errors.New("catalog unavailable"), want: codes.Internal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeWriteStore{resolveErr: tc.lookupErr}
			s := sharedWriteServer(store)
			ctx := vsAuthedCtxAs("publisher")
			_, err := s.Delete(ctx, &resourcepb.VectorDeleteRequest{Namespace: "ns", Group: "g", Resource: "r", Selector: &resourcepb.VectorDeleteRequest_DeleteAll{DeleteAll: true}})
			require.Equal(t, tc.want, status.Code(err))
			_, err = s.UpdateMetadata(ctx, &resourcepb.VectorUpdateMetadataRequest{Namespace: "ns", Group: "g", Resource: "r", Filter: []byte(`{"x":1}`), Set: []byte(`{"x":2}`)})
			require.Equal(t, tc.want, status.Code(err))
			require.Empty(t, store.deleteCalls)
			require.Empty(t, store.updateCalls)
			require.Empty(t, store.ensured)
		})
	}
}

func TestSharedVectorStoreUnchangedSubresourcesSkipEmbedding(t *testing.T) {
	store := &fakeWriteStore{stored: map[string]string{"chunk": "same"}, collection: vector.Collection{Group: "g", Resource: "r", PartitionKey: "r_external", IsExternal: true, Scope: vector.ScopeShared}}
	s := sharedWriteServer(store)
	embed := &countingTextEmbedder{client: &fakeTextEmbedder{dim: 4}}
	s.embedder.TextEmbedder = embed
	resp, err := s.UpsertSubresources(vsAuthedCtxAs("publisher"), &resourcepb.VectorUpsertSubresourcesRequest{Namespace: "ns", Group: "g", Resource: "r", Uid: "uid", Inputs: []*resourcepb.EmbeddingInput{{Subresource: "chunk", Content: "same", Title: "new title"}}})
	require.NoError(t, err)
	require.Zero(t, embed.calls)
	require.Zero(t, resp.Created)
	require.Zero(t, resp.Updated)
	require.Len(t, store.replaceCalls, 1)
	require.Equal(t, vector.SharedNamespace, store.replaceCalls[0].Namespace)
	require.Len(t, store.replaceCalls[0].MetadataOnly, 1)
}

func TestStripContentNUL(t *testing.T) {
	inputs := []*resourcepb.EmbeddingInput{
		nil,
		{Content: "a\x00b\x00", Title: "t\x00", Subresource: "s\x00", Folder: "f\x00", Metadata: []byte("{\"k\\u0000\":1}")},
		{Content: "clean"},
	}
	require.NoError(t, stripContentNUL(inputs))
	assert.Equal(t, "ab", inputs[1].Content)
	assert.Equal(t, "clean", inputs[2].Content)
	assert.Equal(t, "t\x00", inputs[1].Title, "only content is rewritten")
	assert.Equal(t, "s\x00", inputs[1].Subresource)
	assert.Equal(t, "f\x00", inputs[1].Folder)
	assert.Equal(t, "{\"k\\u0000\":1}", string(inputs[1].Metadata))
}

func TestVectorStore_NULContent(t *testing.T) {
	t.Run("upsert stores stripped content", func(t *testing.T) {
		store := &fakeWriteStore{}
		s := newTestVectorStoreServer(store)
		req := validUpsertReq()
		req.Inputs[0].Content = "he\x00llo"
		_, err := s.Upsert(vsAuthedCtx(), req)
		require.NoError(t, err)
		require.Len(t, store.upserts, 1)
		assert.Equal(t, "hello", store.upserts[0][0].Content)
	})
	t.Run("all-NUL content is rejected as empty", func(t *testing.T) {
		s := newTestVectorStoreServer(&fakeWriteStore{})
		req := validUpsertReq()
		req.Inputs[0].Content = "\x00\x00"
		_, err := s.Upsert(vsAuthedCtx(), req)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	})
	t.Run("identical replay is unchanged", func(t *testing.T) {
		store := &fakeWriteStore{stored: map[string]string{"chunk/0": "ab"}}
		s := newTestVectorStoreServer(store)
		resp, err := s.UpsertSubresources(vsAuthedCtx(), &resourcepb.VectorUpsertSubresourcesRequest{
			Namespace: "ns", Group: "g", Resource: "r", Uid: "ent-1",
			Inputs: []*resourcepb.EmbeddingInput{{Subresource: "chunk/0", Content: "a\x00b", Title: "T"}},
		})
		require.NoError(t, err)
		assert.EqualValues(t, 0, resp.Created)
		assert.EqualValues(t, 0, resp.Updated)
		require.Len(t, store.replaceCalls, 1)
		assert.Empty(t, store.replaceCalls[0].Changed)
		assert.Len(t, store.replaceCalls[0].MetadataOnly, 1)
	})
}

func TestVectorStore_NULContentSizeLimit(t *testing.T) {
	atLimit := strings.Repeat("a", maxContentBytes)
	t.Run("max size plus NUL is rejected on both RPCs", func(t *testing.T) {
		store := &fakeWriteStore{}
		s := newTestVectorStoreServer(store)
		req := validUpsertReq()
		req.Inputs[0].Content = atLimit + "\x00"
		_, err := s.Upsert(vsAuthedCtx(), req)
		require.Equal(t, codes.InvalidArgument, status.Code(err))

		_, err = s.UpsertSubresources(vsAuthedCtx(), &resourcepb.VectorUpsertSubresourcesRequest{
			Namespace: "ns", Group: "g", Resource: "r", Uid: "ent-1",
			Inputs: []*resourcepb.EmbeddingInput{{Subresource: "chunk/0", Content: atLimit + "\x00", Title: "T"}},
		})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		assert.Empty(t, store.upserts)
		assert.Empty(t, store.replaceCalls)
	})
	t.Run("exactly max size is accepted", func(t *testing.T) {
		s := newTestVectorStoreServer(&fakeWriteStore{})
		req := validUpsertReq()
		req.Inputs[0].Content = atLimit
		_, err := s.Upsert(vsAuthedCtx(), req)
		require.NoError(t, err)
	})
	t.Run("all-NUL rejected on UpsertSubresources", func(t *testing.T) {
		s := newTestVectorStoreServer(&fakeWriteStore{})
		_, err := s.UpsertSubresources(vsAuthedCtx(), &resourcepb.VectorUpsertSubresourcesRequest{
			Namespace: "ns", Group: "g", Resource: "r", Uid: "ent-1",
			Inputs: []*resourcepb.EmbeddingInput{{Subresource: "chunk/0", Content: "\x00", Title: "T"}},
		})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	})
}
