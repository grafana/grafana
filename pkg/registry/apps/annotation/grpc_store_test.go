package annotation

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	authtypes "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8srequest "k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/utils/ptr"

	annotationv1beta1 "github.com/grafana/grafana/apps/annotation/pkg/apis/annotation/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	storev1 "github.com/grafana/grafana/pkg/registry/apps/annotation/storepb/v1"
)

// mockGRPCServer implements the gRPC AnnotationStore service for testing
type mockGRPCServer struct {
	store       Store
	tagProvider TagProvider
	lifecycle   LifecycleManager
	storev1.UnimplementedAnnotationStoreServer
}

var _ storev1.AnnotationStoreServer = (*mockGRPCServer)(nil)

func newMockGRPCServer(store Store) *mockGRPCServer {
	server := &mockGRPCServer{
		store: store,
	}

	if tp, ok := store.(TagProvider); ok {
		server.tagProvider = tp
	}
	if lm, ok := store.(LifecycleManager); ok {
		server.lifecycle = lm
	}

	return server
}

func (s *mockGRPCServer) Get(ctx context.Context, req *storev1.GetRequest) (*storev1.GetResponse, error) {
	anno, err := s.store.Get(ctx, req.Namespace, req.Name)
	if err != nil {
		return nil, mapToGRPCStatus(err)
	}

	return &storev1.GetResponse{
		Annotation: toProtoAnnotation(anno),
	}, nil
}

func (s *mockGRPCServer) List(ctx context.Context, req *storev1.ListRequest) (*storev1.ListResponse, error) {
	opts := fromProtoListOptions(req.Options)

	result, err := s.store.List(ctx, req.Namespace, opts)
	if err != nil {
		return nil, mapToGRPCStatus(err)
	}

	items := make([]*storev1.Annotation, 0, len(result.Items))
	for i := range result.Items {
		items = append(items, toProtoAnnotation(&result.Items[i]))
	}

	return &storev1.ListResponse{
		Items:    items,
		Continue: result.Continue,
	}, nil
}

func (s *mockGRPCServer) Create(ctx context.Context, req *storev1.CreateRequest) (*storev1.CreateResponse, error) {
	anno := fromProtoAnnotation(req.Annotation)

	created, err := s.store.Create(ctx, anno)
	if err != nil {
		return nil, mapToGRPCStatus(err)
	}

	return &storev1.CreateResponse{
		Annotation: toProtoAnnotation(created),
	}, nil
}

func (s *mockGRPCServer) Update(ctx context.Context, req *storev1.UpdateRequest) (*storev1.UpdateResponse, error) {
	anno := fromProtoAnnotation(req.Annotation)

	updated, err := s.store.Update(ctx, anno)
	if err != nil {
		return nil, mapToGRPCStatus(err)
	}

	return &storev1.UpdateResponse{
		Annotation: toProtoAnnotation(updated),
	}, nil
}

func (s *mockGRPCServer) Delete(ctx context.Context, req *storev1.DeleteRequest) (*storev1.DeleteResponse, error) {
	err := s.store.Delete(ctx, req.Namespace, req.Name)
	if err != nil {
		return nil, mapToGRPCStatus(err)
	}

	return &storev1.DeleteResponse{}, nil
}

func (s *mockGRPCServer) Cleanup(ctx context.Context, req *storev1.CleanupRequest) (*storev1.CleanupResponse, error) {
	if s.lifecycle == nil {
		return nil, status.Error(codes.Unimplemented, "cleanup not supported")
	}

	before := time.UnixMilli(req.BeforeMs).UTC()
	count, err := s.lifecycle.Cleanup(ctx, before)
	if err != nil {
		return nil, mapToGRPCStatus(err)
	}

	return &storev1.CleanupResponse{
		DeletedCount: count,
	}, nil
}

func (s *mockGRPCServer) ListTags(ctx context.Context, req *storev1.ListTagsRequest) (*storev1.ListTagsResponse, error) {
	if s.tagProvider == nil {
		return nil, status.Error(codes.Unimplemented, "tag listing not supported")
	}

	opts := fromProtoTagListOptions(req.Options)

	tags, err := s.tagProvider.ListTags(ctx, req.Namespace, opts)
	if err != nil {
		return nil, mapToGRPCStatus(err)
	}

	protoTags := make([]*storev1.Tag, 0, len(tags))
	for _, tag := range tags {
		protoTags = append(protoTags, &storev1.Tag{
			Name:  tag.Name,
			Count: tag.Count,
		})
	}

	return &storev1.ListTagsResponse{
		Tags: protoTags,
	}, nil
}

func setupGRPCTest(t *testing.T) (Store, func()) {
	t.Helper()
	return setupGRPCTestWithServer(t, newMockGRPCServer(NewMemoryStore()))
}

func setupGRPCTestWithServer(t *testing.T, srv storev1.AnnotationStoreServer) (Store, func()) {
	t.Helper()

	const bufSize = 1024 * 1024
	lis := bufconn.Listen(bufSize)

	// Create and start mock gRPC server
	grpcServer := grpc.NewServer()
	storev1.RegisterAnnotationStoreServer(grpcServer, srv)
	go func() {
		if err := grpcServer.Serve(lis); err != nil {
			t.Logf("Server exited with error: %v", err)
		}
	}()

	// Create gRPC client and store
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) {
			return lis.Dial()
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)
	grpcStore := NewStoreGRPC(conn)

	cleanup := func() {
		err := conn.Close()
		require.NoError(t, err)
		grpcServer.Stop()
		err = lis.Close()
		require.NoError(t, err)
	}

	return grpcStore, cleanup
}

func TestGRPCStore_CreateAndGet(t *testing.T) {
	store, cleanup := setupGRPCTest(t)
	defer cleanup()

	ctx := t.Context()
	namespace := metav1.NamespaceDefault

	// Create annotation
	anno := &annotationv1beta1.Annotation{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-1",
			Namespace: namespace,
		},
		Spec: annotationv1beta1.AnnotationSpec{
			Text: "Test annotation",
			Time: 1000,
			Tags: []string{"tag1", "tag2"},
		},
	}
	anno.SetCreatedBy("user:test-user-123")

	created, err := store.Create(ctx, anno)
	require.NoError(t, err)
	assert.Equal(t, "test-1", created.Name)
	assert.Equal(t, namespace, created.Namespace)
	assert.Equal(t, "Test annotation", created.Spec.Text)
	assert.Equal(t, int64(1000), created.Spec.Time)
	assert.Equal(t, []string{"tag1", "tag2"}, created.Spec.Tags)
	assert.Equal(t, "user:test-user-123", created.GetCreatedBy())

	// Get annotation
	retrieved, err := store.Get(ctx, namespace, "test-1")
	require.NoError(t, err)
	assert.Equal(t, created.Name, retrieved.Name)
	assert.Equal(t, created.Spec.Text, retrieved.Spec.Text)
	assert.Equal(t, created.Spec.Time, retrieved.Spec.Time)
	assert.Equal(t, "user:test-user-123", retrieved.GetCreatedBy())
}

func TestGRPCStore_Update(t *testing.T) {
	store, cleanup := setupGRPCTest(t)
	defer cleanup()

	ctx := t.Context()
	namespace := metav1.NamespaceDefault

	// Create annotation
	anno := &annotationv1beta1.Annotation{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-1",
			Namespace: namespace,
		},
		Spec: annotationv1beta1.AnnotationSpec{
			Text: "Original text",
			Time: 1000,
			Tags: []string{"tag1"},
		},
	}
	created, err := store.Create(ctx, anno)
	require.NoError(t, err)

	// Update annotation
	created.Spec.Text = "Updated text"
	created.Spec.Tags = []string{"tag1", "tag2", "tag3"}

	updated, err := store.Update(ctx, created)
	require.NoError(t, err)
	assert.Equal(t, "Updated text", updated.Spec.Text)
	assert.Equal(t, []string{"tag1", "tag2", "tag3"}, updated.Spec.Tags)

	// Verify update persisted
	retrieved, err := store.Get(ctx, namespace, "test-1")
	require.NoError(t, err)
	assert.Equal(t, "Updated text", retrieved.Spec.Text)
	assert.Equal(t, []string{"tag1", "tag2", "tag3"}, retrieved.Spec.Tags)
}

func TestGRPCStore_Delete(t *testing.T) {
	store, cleanup := setupGRPCTest(t)
	defer cleanup()

	ctx := t.Context()
	namespace := metav1.NamespaceDefault

	// Create annotation
	anno := &annotationv1beta1.Annotation{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-1",
			Namespace: namespace,
		},
		Spec: annotationv1beta1.AnnotationSpec{
			Text: "Test annotation",
			Time: 1000,
			Tags: []string{"tag1"},
		},
	}
	_, err := store.Create(ctx, anno)
	require.NoError(t, err)

	// Delete annotation
	err = store.Delete(ctx, namespace, "test-1")
	require.NoError(t, err)

	// Verify deletion
	got, err := store.Get(ctx, namespace, "test-1")
	require.NoError(t, err)
	require.NotNil(t, got.DeletionTimestamp, "expected tombstone to survive the gRPC round-trip")
	assert.False(t, got.DeletionTimestamp.IsZero())
}

func TestGRPCStore_List(t *testing.T) {
	store, cleanup := setupGRPCTest(t)
	defer cleanup()

	ctx := t.Context()
	namespace := metav1.NamespaceDefault

	// Create multiple annotations
	dashUID := "dash-1"
	panelID := int64(5)
	annotations := []*annotationv1beta1.Annotation{
		{
			ObjectMeta: metav1.ObjectMeta{Name: "anno-1", Namespace: namespace, Annotations: map[string]string{"grafana.com/createdBy": "user:alice"}},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "First", Time: 1000, DashboardUID: &dashUID, PanelID: &panelID, Tags: []string{"tag1", "tag2"}},
		},
		{
			ObjectMeta: metav1.ObjectMeta{Name: "anno-2", Namespace: namespace, Annotations: map[string]string{"grafana.com/createdBy": "user:bob"}},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "Second", Time: 2000, Tags: []string{"tag2", "tag3"}},
		},
		{
			ObjectMeta: metav1.ObjectMeta{Name: "anno-3", Namespace: namespace, Annotations: map[string]string{"grafana.com/createdBy": "user:alice"}},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "Third", Time: 3000, Tags: []string{"tag1"}},
		},
	}

	for _, anno := range annotations {
		_, err := store.Create(ctx, anno)
		require.NoError(t, err)
	}

	t.Run("list all", func(t *testing.T) {
		result, err := store.List(ctx, namespace, ListOptions{})
		require.NoError(t, err)
		assert.Len(t, result.Items, 3)
	})

	t.Run("list with limit", func(t *testing.T) {
		result, err := store.List(ctx, namespace, ListOptions{Limit: 2})
		require.NoError(t, err)
		assert.Len(t, result.Items, 2)
	})

	t.Run("list with time range", func(t *testing.T) {
		result, err := store.List(ctx, namespace, ListOptions{
			From: 1500,
			To:   2500,
		})
		require.NoError(t, err)
		assert.Len(t, result.Items, 1)
		assert.Equal(t, "Second", result.Items[0].Spec.Text)
	})

	t.Run("list with dashboard filter", func(t *testing.T) {
		result, err := store.List(ctx, namespace, ListOptions{
			DashboardUID: dashUID,
		})
		require.NoError(t, err)
		assert.Len(t, result.Items, 1)
		assert.Equal(t, "First", result.Items[0].Spec.Text)
	})

	t.Run("list with tags (match all)", func(t *testing.T) {
		result, err := store.List(ctx, namespace, ListOptions{
			Tags:         []string{"tag2", "tag3"},
			TagsMatchAny: false,
		})
		require.NoError(t, err)
		assert.Len(t, result.Items, 1)
		assert.Equal(t, "Second", result.Items[0].Spec.Text)
	})

	t.Run("list with tags (match any)", func(t *testing.T) {
		result, err := store.List(ctx, namespace, ListOptions{
			Tags:         []string{"tag2", "tag3"},
			TagsMatchAny: true,
		})
		require.NoError(t, err)
		assert.Len(t, result.Items, 2)
	})

	t.Run("list with created_by filter", func(t *testing.T) {
		result, err := store.List(ctx, namespace, ListOptions{
			CreatedBy: "user:alice",
		})
		require.NoError(t, err)
		assert.Len(t, result.Items, 2)
		assert.Equal(t, "user:alice", result.Items[0].GetCreatedBy())
		assert.Equal(t, "user:alice", result.Items[1].GetCreatedBy())
	})

	t.Run("Deleted filter round-trips and surfaces tombstones", func(t *testing.T) {
		require.NoError(t, store.Delete(ctx, namespace, "anno-3"))

		findTombstone := func(items []annotationv1beta1.Annotation) *annotationv1beta1.Annotation {
			for i := range items {
				if items[i].Name == "anno-3" {
					return &items[i]
				}
			}
			return nil
		}

		findLive := func(items []annotationv1beta1.Annotation, name string) *annotationv1beta1.Annotation {
			for i := range items {
				if items[i].Name == name && items[i].DeletionTimestamp == nil {
					return &items[i]
				}
			}
			return nil
		}

		excluded, err := store.List(ctx, namespace, ListOptions{})
		require.NoError(t, err)
		assert.Nil(t, findTombstone(excluded.Items), "tombstone must be hidden by default")

		included, err := store.List(ctx, namespace, ListOptions{Deleted: DeletedInclude})
		require.NoError(t, err)
		assert.Len(t, included.Items, 3, "DeletedInclude must return live annotations plus the tombstone")
		tombstone := findTombstone(included.Items)
		require.NotNil(t, tombstone, "DeletedInclude must surface the tombstone")
		require.NotNil(t, tombstone.DeletionTimestamp, "tombstone must carry a deletionTimestamp over the wire")
		assert.NotNil(t, findLive(included.Items, "anno-1"), "DeletedInclude must also return live annotations")
		assert.NotNil(t, findLive(included.Items, "anno-2"), "DeletedInclude must also return live annotations")

		only, err := store.List(ctx, namespace, ListOptions{Deleted: DeletedOnly})
		require.NoError(t, err)
		require.NotEmpty(t, only.Items, "DeletedOnly must surface the tombstone")
		for i := range only.Items {
			assert.NotNil(t, only.Items[i].DeletionTimestamp, "DeletedOnly must return only tombstones")
		}
		require.NotNil(t, findTombstone(only.Items), "DeletedOnly must include anno-3")
	})
}

func TestGRPCStore_ListTags(t *testing.T) {
	store, cleanup := setupGRPCTest(t)
	defer cleanup()

	ctx := t.Context()
	namespace := metav1.NamespaceDefault

	// Create annotations with various tags
	annotations := []*annotationv1beta1.Annotation{
		{
			ObjectMeta: metav1.ObjectMeta{Name: "anno-1", Namespace: namespace},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "First", Time: 1000, Tags: []string{"prod", "error"}},
		},
		{
			ObjectMeta: metav1.ObjectMeta{Name: "anno-2", Namespace: namespace},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "Second", Time: 2000, Tags: []string{"prod", "warning"}},
		},
		{
			ObjectMeta: metav1.ObjectMeta{Name: "anno-3", Namespace: namespace},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "Third", Time: 3000, Tags: []string{"dev", "error"}},
		},
	}

	for _, anno := range annotations {
		_, err := store.Create(ctx, anno)
		require.NoError(t, err)
	}

	// List all tags
	grpcStore := store.(*storeGRPC)
	tags, err := grpcStore.ListTags(ctx, namespace, TagListOptions{})
	require.NoError(t, err)
	assert.Len(t, tags, 4) // prod, error, warning, dev

	// Verify tag counts
	tagMap := make(map[string]int64)
	for _, tag := range tags {
		tagMap[tag.Name] = tag.Count
	}
	assert.Equal(t, int64(2), tagMap["prod"])
	assert.Equal(t, int64(2), tagMap["error"])
	assert.Equal(t, int64(1), tagMap["warning"])
	assert.Equal(t, int64(1), tagMap["dev"])
}

func TestGRPCStore_ErrorCases(t *testing.T) {
	store, cleanup := setupGRPCTest(t)
	defer cleanup()

	ctx := t.Context()
	namespace := metav1.NamespaceDefault

	t.Run("get non-existent annotation", func(t *testing.T) {
		_, err := store.Get(ctx, namespace, "does-not-exist")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not found")
	})

	t.Run("update non-existent annotation", func(t *testing.T) {
		anno := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "does-not-exist", Namespace: namespace},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "Test", Time: 1000},
		}
		_, err := store.Update(ctx, anno)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not found")
	})

	t.Run("create duplicate annotation", func(t *testing.T) {
		anno := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "test-1", Namespace: namespace},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "First", Time: 1000},
		}
		_, err := store.Create(ctx, anno)
		require.NoError(t, err)

		// Try to create again
		_, err = store.Create(ctx, anno)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "already exists")
	})

	t.Run("delete non-existent annotation", func(t *testing.T) {
		err := store.Delete(ctx, namespace, "does-not-exist")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not found")
	})
}

// recordingGRPCServer records grpc client requests so they can be asserted in tests.
type recordingGRPCServer struct {
	*mockGRPCServer
	creates []*storev1.CreateRequest
	updates []*storev1.UpdateRequest
}

func (s *recordingGRPCServer) Create(ctx context.Context, req *storev1.CreateRequest) (*storev1.CreateResponse, error) {
	s.creates = append(s.creates, req)
	return s.mockGRPCServer.Create(ctx, req)
}

func (s *recordingGRPCServer) Update(ctx context.Context, req *storev1.UpdateRequest) (*storev1.UpdateResponse, error) {
	s.updates = append(s.updates, req)
	return s.mockGRPCServer.Update(ctx, req)
}
func TestGRPCStore_APISendsTimeEnd(t *testing.T) {
	ns := "org-1"
	allowAll := &fakeAccessClient{fn: func(_ authtypes.BatchCheckItem) bool { return true }}

	setup := func(t *testing.T) (*k8sRESTAdapter, *recordingGRPCServer, context.Context) {
		t.Helper()
		srv := &recordingGRPCServer{mockGRPCServer: newMockGRPCServer(NewMemoryStore())}
		store, cleanup := setupGRPCTestWithServer(t, srv)
		t.Cleanup(cleanup)
		ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)
		return newTestAdapter(store, allowAll), srv, ctx
	}

	t.Run("create point sends time_end equal to time", func(t *testing.T) {
		adapter, srv, ctx := setup(t)

		_, err := adapter.Create(ctx, &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "point", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "point", Time: 1000},
		}, nil, &metav1.CreateOptions{})
		require.NoError(t, err)

		require.Len(t, srv.creates, 1)
		spec := srv.creates[0].Annotation.Spec
		require.NotNil(t, spec.TimeEnd)
		assert.Equal(t, spec.Time, *spec.TimeEnd)
	})

	t.Run("create range sends caller-supplied time_end", func(t *testing.T) {
		adapter, srv, ctx := setup(t)

		_, err := adapter.Create(ctx, &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "range", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "range", Time: 1000, TimeEnd: ptr.To(int64(2000))},
		}, nil, &metav1.CreateOptions{})
		require.NoError(t, err)

		require.Len(t, srv.creates, 1)
		spec := srv.creates[0].Annotation.Spec
		require.NotNil(t, spec.TimeEnd)
		assert.Equal(t, int64(2000), *spec.TimeEnd)
	})

	t.Run("update point sends stored time_end", func(t *testing.T) {
		adapter, srv, ctx := setup(t)

		_, err := adapter.Create(ctx, &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "point", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "point", Time: 1000},
		}, nil, &metav1.CreateOptions{})
		require.NoError(t, err)

		got, err := adapter.Get(ctx, "point", &metav1.GetOptions{})
		require.NoError(t, err)
		existing := got.(*annotationv1beta1.Annotation)
		existing.Spec.Text = "updated"

		_, _, err = adapter.Update(ctx, "point", &updatedObjectInfo{obj: existing}, nil, nil, false, &metav1.UpdateOptions{})
		require.NoError(t, err)

		require.Len(t, srv.updates, 1)
		spec := srv.updates[0].Annotation.Spec
		require.NotNil(t, spec.TimeEnd)
		assert.Equal(t, spec.Time, *spec.TimeEnd)
	})

	t.Run("update omitting time_end on a point sends time_end equal to time", func(t *testing.T) {
		adapter, srv, ctx := setup(t)

		_, err := adapter.Create(ctx, &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "point", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "point", Time: 1000},
		}, nil, &metav1.CreateOptions{})
		require.NoError(t, err)

		_, _, err = adapter.Update(ctx, "point", &updatedObjectInfo{obj: &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "point", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "updated", Time: 1000},
		}}, nil, nil, false, &metav1.UpdateOptions{})
		require.NoError(t, err)

		require.Len(t, srv.updates, 1)
		spec := srv.updates[0].Annotation.Spec
		require.NotNil(t, spec.TimeEnd)
		assert.Equal(t, spec.Time, *spec.TimeEnd)
	})
}

// A cancellation has to survive both gRPC translations, otherwise the remote store
// reports an abandoned request as a 500 instead of a 499.
func TestGRPCStore_CancellationSurvivesTranslation(t *testing.T) {
	t.Run("server maps a cancellation to codes.Canceled", func(t *testing.T) {
		cases := []struct {
			name string
			err  error
		}{
			{"bare", context.Canceled},
			{"wrapped", fmt.Errorf("query annotations: %w", context.Canceled)},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				assert.Equal(t, codes.Canceled, status.Code(mapToGRPCStatus(tc.err)))
			})
		}
	})

	t.Run("other errors still map to codes.Internal", func(t *testing.T) {
		assert.Equal(t, codes.Internal, status.Code(mapToGRPCStatus(errors.New("boom"))))
	})

	t.Run("client turns codes.Canceled back into context.Canceled", func(t *testing.T) {
		out := mapGRPCError(status.Error(codes.Canceled, "context canceled"))
		require.Error(t, out)
		assert.ErrorIs(t, out, context.Canceled)
	})

	t.Run("round trip keeps the cancellation and classifies as 499", func(t *testing.T) {
		out := mapGRPCError(mapToGRPCStatus(fmt.Errorf("store: %w", context.Canceled)))
		require.Error(t, out)
		assert.ErrorIs(t, out, context.Canceled)
		assert.True(t, isCanceledErr(out))
		assert.Equal(t, "canceled", statusLabel(out))
		requireStatusCode(t, toAPIError(out, "obj"), 499)
	})

	t.Run("round trip of a real failure stays an internal error", func(t *testing.T) {
		out := mapGRPCError(mapToGRPCStatus(errors.New("connection refused")))
		require.Error(t, out)
		assert.False(t, isCanceledErr(out))
		assert.Equal(t, "error", statusLabel(out))
	})
}
