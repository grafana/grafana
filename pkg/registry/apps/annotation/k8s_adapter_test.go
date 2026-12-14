package annotation

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/snowflake"
	authtypes "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/endpoints/handlers/responsewriters"
	k8srequest "k8s.io/apiserver/pkg/endpoints/request"
	registryrest "k8s.io/apiserver/pkg/registry/rest"
	"k8s.io/utils/ptr"

	annotationv1beta1 "github.com/grafana/grafana/apps/annotation/pkg/apis/annotation/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/util"
)

// errStore returns a configurable error from every method. Used to verify the
// k8s adapter's translation of sentinel errors into apierrors.
type errStore struct {
	err error
}

func (s *errStore) Get(_ context.Context, _, _ string) (*annotationv1beta1.Annotation, error) {
	return nil, s.err
}
func (s *errStore) List(_ context.Context, _ string, _ ListOptions) (*AnnotationList, error) {
	return nil, s.err
}
func (s *errStore) Create(_ context.Context, _ *annotationv1beta1.Annotation) (*annotationv1beta1.Annotation, error) {
	return nil, s.err
}
func (s *errStore) Update(_ context.Context, _ *annotationv1beta1.Annotation) (*annotationv1beta1.Annotation, error) {
	return nil, s.err
}
func (s *errStore) Delete(_ context.Context, _, _ string) error { return s.err }
func (s *errStore) Close() error                                { return nil }

// updatedObjectInfo is a minimal rest.UpdatedObjectInfo for tests that just
// returns the provided object unchanged.
type updatedObjectInfo struct{ obj *annotationv1beta1.Annotation }

func (u *updatedObjectInfo) Preconditions() *metav1.Preconditions { return nil }
func (u *updatedObjectInfo) UpdatedObject(_ context.Context, _ runtime.Object) (runtime.Object, error) {
	return u.obj, nil
}

func newTestAdapterWithLegacyID(store Store, ac authtypes.AccessClient) *k8sRESTAdapter {
	adapter := newTestAdapter(store, ac)
	node, err := snowflake.NewNode(0)
	if err != nil {
		panic(err)
	}
	adapter.snowflakeNode = node
	return adapter
}

// testGetLegacyID is a test helper that extracts the legacy ID from an annotation.
func testGetLegacyID(t *testing.T, anno *annotationv1beta1.Annotation) int64 {
	t.Helper()
	return GetLegacyID(anno)
}

// testGetLegacyData is a test helper that extracts the legacy data blob from an annotation.
func testGetLegacyData(t *testing.T, anno *annotationv1beta1.Annotation) string {
	t.Helper()
	v, _ := GetLegacyData(anno)
	return v
}

// TestToAPIError covers the helper in isolation: each sentinel maps to the
// matching apierror predicate, wrapped sentinels still classify, top-level 4xx
// apierrors pass through, and everything else becomes a generic internal error.
func TestToAPIError(t *testing.T) {
	t.Run("nil passes through", func(t *testing.T) {
		require.NoError(t, toAPIError(nil, "x"))
	})

	t.Run("bare sentinels map to apierrors", func(t *testing.T) {
		cases := []struct {
			name  string
			err   error
			check func(error) bool
		}{
			{"NotFound", ErrNotFound, apierrors.IsNotFound},
			{"AlreadyExists", ErrAlreadyExists, apierrors.IsAlreadyExists},
			{"InvalidInput", ErrInvalidInput, apierrors.IsBadRequest},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				assert.True(t, tc.check(toAPIError(tc.err, "obj")))
			})
		}
	})

	t.Run("wrapped sentinels still classify", func(t *testing.T) {
		err := fmt.Errorf("%w: ns/obj", ErrAlreadyExists)
		assert.True(t, apierrors.IsAlreadyExists(toAPIError(err, "obj")))
	})

	t.Run("goneError is a 410 with StatusReasonGone", func(t *testing.T) {
		err := goneError("obj")
		require.True(t, apierrors.IsGone(err))
		status, ok := err.(apierrors.APIStatus)
		require.True(t, ok)
		assert.Equal(t, int32(http.StatusGone), status.Status().Code)
		assert.Equal(t, metav1.StatusReasonGone, status.Status().Reason)
	})

	t.Run("already an apierror passes through unchanged", func(t *testing.T) {
		in := apierrors.NewForbidden(annotationGR, "obj", errors.New("denied"))
		out := toAPIError(in, "obj")
		assert.Same(t, in, out)
	})

	t.Run("canceled errors map to 499", func(t *testing.T) {
		cases := []struct {
			name string
			err  error
		}{
			{"context.Canceled", context.Canceled},
			{"wrapped context.Canceled", fmt.Errorf("db: %w", context.Canceled)},
			{"grpc Canceled", status.Error(codes.Canceled, "context canceled")},
			{"499 status error", &apierrors.StatusError{ErrStatus: metav1.Status{
				Status: metav1.StatusFailure, Code: 499, Reason: "ClientClosedRequest"}}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				out := toAPIError(tc.err, "obj")
				requireStatusCode(t, out, 499)
				// The cause is kept, so logs and traces still say what was canceled.
				assert.ErrorIs(t, out, tc.err)
			})
		}
	})

	internal := []struct {
		name string
		err  error
	}{
		{"unknown error", errors.New(`ERROR: relation "annotations" does not exist (SQLSTATE 42P01)`)},
		{"5xx apierror", apierrors.NewInternalError(errors.New("dial tcp 10.0.0.1:10000: connection refused"))},
		{"wrapped 4xx apierror", fmt.Errorf("resolve folder: %w", apierrors.NewForbidden(annotationGR, "dash", errors.New(`User "svc" cannot get`)))},
	}
	for _, tc := range internal {
		t.Run(tc.name+" becomes a generic internal error", func(t *testing.T) {
			out := toAPIError(tc.err, "obj")
			assert.True(t, isGenericInternal(out), "got %v", out)
			assert.ErrorIs(t, out, tc.err)
		})
	}

	t.Run("is idempotent", func(t *testing.T) {
		once := toAPIError(errors.New("boom"), "obj")
		assert.Equal(t, once, toAPIError(once, "obj"))
	})
}

// TestK8sAdapter_StoreErrorMapping verifies the full chain: store returns a
// sentinel → adapter returns the correct apierror. This is the test that
// pins the contract between Store implementations and the K8s boundary.
func TestK8sAdapter_StoreErrorMapping(t *testing.T) {
	ns := "org-1"
	allowAll := &fakeAccessClient{fn: func(_ authtypes.BatchCheckItem) bool { return true }}

	cases := []struct {
		name      string
		storeErr  error
		predicate func(error) bool
	}{
		{"not found", ErrNotFound, apierrors.IsNotFound},
		{"already exists", fmt.Errorf("%w: ns/obj", ErrAlreadyExists), apierrors.IsAlreadyExists},
		{"invalid input", fmt.Errorf("%w: bad time", ErrInvalidInput), apierrors.IsBadRequest},
		{"unknown", errors.New("failed to query annotations: ERROR: connection reset"), isGenericInternal},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			adapter := newTestAdapter(&errStore{err: tc.storeErr}, allowAll)
			ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)

			t.Run("Get", func(t *testing.T) {
				_, err := adapter.Get(ctx, "obj", &metav1.GetOptions{})
				assert.True(t, tc.predicate(err), "got %v", err)
			})

			t.Run("Create", func(t *testing.T) {
				obj := &annotationv1beta1.Annotation{
					ObjectMeta: metav1.ObjectMeta{Name: "obj", Namespace: ns},
					Spec:       annotationv1beta1.AnnotationSpec{Time: 1000},
				}
				_, err := adapter.Create(ctx, obj, nil, &metav1.CreateOptions{})
				assert.True(t, tc.predicate(err), "got %v", err)
			})

			t.Run("Update", func(t *testing.T) {
				_, _, err := adapter.Update(ctx, "obj", &updatedObjectInfo{}, nil, nil, false, &metav1.UpdateOptions{})
				assert.True(t, tc.predicate(err), "got %v", err)
			})

			t.Run("Delete", func(t *testing.T) {
				_, _, err := adapter.Delete(ctx, "obj", nil, &metav1.DeleteOptions{})
				assert.True(t, tc.predicate(err), "got %v", err)
			})

			t.Run("List", func(t *testing.T) {
				_, err := adapter.List(ctx, &internalversion.ListOptions{})
				assert.True(t, tc.predicate(err), "got %v", err)
			})
		})
	}
}

func isGenericInternal(err error) bool {
	status := responsewriters.ErrorToAPIStatus(err)
	return status.Code == http.StatusInternalServerError && status.Message == "an internal error occurred"
}

func TestK8sAdapter_DependencyErrorsAreInternal(t *testing.T) {
	ns := "org-1"
	ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)
	allowAll := &fakeAccessClient{fn: func(_ authtypes.BatchCheckItem) bool { return true }}
	dashUID := "dash-1"
	seed := func(t *testing.T) Store {
		store := NewMemoryStore()
		_, err := store.Create(ctx, &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "a-1", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "test", Time: 1000, DashboardUID: &dashUID},
		})
		require.NoError(t, err)
		return store
	}

	t.Run("authz failure", func(t *testing.T) {
		adapter := newTestAdapter(seed(t), &failingAccessClient{err: errors.New("dial tcp 10.0.0.1:10000: connection refused")})
		_, err := adapter.List(ctx, &internalversion.ListOptions{})
		assert.True(t, isGenericInternal(err), "got %v", err)
	})

	t.Run("folder resolver 4xx", func(t *testing.T) {
		resolver := newFakeFolderResolver(nil)
		resolver.err = apierrors.NewForbidden(annotationGR, dashUID, errors.New(`User "svc" cannot get`))
		adapter := newTestAdapter(seed(t), allowAll, resolver)
		_, err := adapter.Get(ctx, "a-1", &metav1.GetOptions{})
		assert.True(t, isGenericInternal(err), "got %v", err)
	})
}

type failingAccessClient struct {
	fakeAccessClient
	err error
}

func (c *failingAccessClient) BatchCheck(context.Context, authtypes.AuthInfo, authtypes.BatchCheckRequest) (authtypes.BatchCheckResponse, error) {
	return authtypes.BatchCheckResponse{}, c.err
}

func (c *failingAccessClient) Check(context.Context, authtypes.AuthInfo, authtypes.CheckRequest, string) (authtypes.CheckResponse, error) {
	return authtypes.CheckResponse{}, c.err
}

func TestK8sAdapter_Create(t *testing.T) {
	ns := "org-1"
	allowAll := &fakeAccessClient{fn: func(_ authtypes.BatchCheckItem) bool { return true }}

	t.Run("duplicate returns 409", func(t *testing.T) {
		adapter := newTestAdapter(NewMemoryStore(), allowAll)
		ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)

		obj := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "obj", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Time: 1000},
		}
		_, err := adapter.Create(ctx, obj, nil, &metav1.CreateOptions{})
		require.NoError(t, err)

		_, err = adapter.Create(ctx, obj, nil, &metav1.CreateOptions{})
		require.Error(t, err)
		assert.True(t, apierrors.IsAlreadyExists(err), "expected 409 AlreadyExists, got %v", err)
	})

	t.Run("defaults timeEnd to time when unset", func(t *testing.T) {
		adapter := newTestAdapter(NewMemoryStore(), allowAll)
		ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)

		obj := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "point", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "hello", Time: 1000},
		}
		result, err := adapter.Create(ctx, obj, nil, &metav1.CreateOptions{})
		require.NoError(t, err)

		created := result.(*annotationv1beta1.Annotation)
		require.NotNil(t, created.Spec.TimeEnd)
		assert.Equal(t, created.Spec.Time, *created.Spec.TimeEnd)
	})

	t.Run("preserves caller-supplied timeEnd", func(t *testing.T) {
		adapter := newTestAdapter(NewMemoryStore(), allowAll)
		ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)

		timeEnd := int64(2000)
		obj := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "range", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "hello", Time: 1000, TimeEnd: &timeEnd},
		}
		result, err := adapter.Create(ctx, obj, nil, &metav1.CreateOptions{})
		require.NoError(t, err)

		created := result.(*annotationv1beta1.Annotation)
		require.NotNil(t, created.Spec.TimeEnd)
		assert.Equal(t, timeEnd, *created.Spec.TimeEnd)
	})

	t.Run("generates legacy ID when enabled", func(t *testing.T) {
		adapter := newTestAdapterWithLegacyID(NewMemoryStore(), allowAll)
		ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)

		obj := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "test-anno", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "hello", Time: 1000},
		}
		result, err := adapter.Create(ctx, obj, nil, &metav1.CreateOptions{})
		require.NoError(t, err)

		id := testGetLegacyID(t, result.(*annotationv1beta1.Annotation))
		assert.Greater(t, id, int64(0))
		assert.LessOrEqual(t, id, int64(maxSafeJSInt))
	})

	t.Run("preserves caller-supplied legacy ID", func(t *testing.T) {
		adapter := newTestAdapterWithLegacyID(NewMemoryStore(), allowAll)
		ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)

		obj := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "backfilled",
				Namespace: ns,
				Labels:    map[string]string{LabelKeyLegacyID: "12345"},
			},
			Spec: annotationv1beta1.AnnotationSpec{Text: "backfilled", Time: 1000},
		}
		result, err := adapter.Create(ctx, obj, nil, &metav1.CreateOptions{})
		require.NoError(t, err)

		assert.Equal(t, int64(12345), testGetLegacyID(t, result.(*annotationv1beta1.Annotation)))
	})

	t.Run("no legacy ID when disabled", func(t *testing.T) {
		adapter := newTestAdapter(NewMemoryStore(), allowAll)
		ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)

		obj := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "no-id", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "hello", Time: 1000},
		}
		result, err := adapter.Create(ctx, obj, nil, &metav1.CreateOptions{})
		require.NoError(t, err)

		assert.Equal(t, int64(0), testGetLegacyID(t, result.(*annotationv1beta1.Annotation)))
	})

	t.Run("generates unique IDs", func(t *testing.T) {
		adapter := newTestAdapterWithLegacyID(NewMemoryStore(), allowAll)
		ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)

		seen := make(map[int64]struct{}, 50)
		for i := range 50 {
			obj := &annotationv1beta1.Annotation{
				ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("anno-%d", i), Namespace: ns},
				Spec:       annotationv1beta1.AnnotationSpec{Text: "hello", Time: int64(1000 + i)},
			}
			result, err := adapter.Create(ctx, obj, nil, &metav1.CreateOptions{})
			require.NoError(t, err)

			id := testGetLegacyID(t, result.(*annotationv1beta1.Annotation))
			_, dup := seen[id]
			assert.False(t, dup, "duplicate ID: %d", id)
			seen[id] = struct{}{}
		}
	})

	t.Run("preserves caller-supplied legacy data", func(t *testing.T) {
		adapter := newTestAdapterWithLegacyID(NewMemoryStore(), allowAll)
		ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)

		obj := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{
				Name:        "with-data",
				Namespace:   ns,
				Annotations: map[string]string{AnnotationKeyLegacyData: `{"foo":"bar"}`},
			},
			Spec: annotationv1beta1.AnnotationSpec{Text: "hello", Time: 1000},
		}
		result, err := adapter.Create(ctx, obj, nil, &metav1.CreateOptions{})
		require.NoError(t, err)

		assert.Equal(t, `{"foo":"bar"}`, testGetLegacyData(t, result.(*annotationv1beta1.Annotation)))
	})

	t.Run("no legacy data when none supplied", func(t *testing.T) {
		adapter := newTestAdapterWithLegacyID(NewMemoryStore(), allowAll)
		ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)

		obj := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "no-data", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "hello", Time: 1000},
		}
		result, err := adapter.Create(ctx, obj, nil, &metav1.CreateOptions{})
		require.NoError(t, err)

		assert.Empty(t, testGetLegacyData(t, result.(*annotationv1beta1.Annotation)))
	})
}

func TestK8sAdapter_DryRun(t *testing.T) {
	ns := "org-1"
	allowAll := &fakeAccessClient{fn: func(_ authtypes.BatchCheckItem) bool { return true }}
	dryRunOpt := []string{metav1.DryRunAll}

	t.Run("Create rejects dry-run", func(t *testing.T) {
		store := NewMemoryStore()
		adapter := newTestAdapter(store, allowAll)
		ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)

		obj := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "obj", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "hello", Time: 1000},
		}
		_, err := adapter.Create(ctx, obj, nil, &metav1.CreateOptions{DryRun: dryRunOpt})
		require.Error(t, err)
		assert.True(t, apierrors.IsBadRequest(err), "expected 400 BadRequest, got %v", err)

		_, getErr := store.Get(ctx, ns, "obj")
		assert.True(t, errors.Is(getErr, ErrNotFound), "dry-run must not persist, got %v", getErr)
	})

	t.Run("Update rejects dry-run", func(t *testing.T) {
		adapter := newTestAdapter(NewMemoryStore(), allowAll)
		ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)
		_, err := adapter.Create(ctx, &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "anno", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "hello", Time: 1000},
		}, nil, &metav1.CreateOptions{})
		require.NoError(t, err)

		incoming := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "anno", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "updated", Time: 1000},
		}
		_, _, err = adapter.Update(ctx, "anno", &updatedObjectInfo{obj: incoming}, nil, nil, false, &metav1.UpdateOptions{DryRun: dryRunOpt})
		require.Error(t, err)
		assert.True(t, apierrors.IsBadRequest(err), "expected 400 BadRequest, got %v", err)

		got, err := adapter.Get(ctx, "anno", &metav1.GetOptions{})
		require.NoError(t, err)
		assert.Equal(t, "hello", got.(*annotationv1beta1.Annotation).Spec.Text, "dry-run must not persist")
	})

	t.Run("Delete rejects dry-run", func(t *testing.T) {
		adapter := newTestAdapter(NewMemoryStore(), allowAll)
		ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)
		_, err := adapter.Create(ctx, &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "obj", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "hello", Time: 1000},
		}, nil, &metav1.CreateOptions{})
		require.NoError(t, err)

		_, _, err = adapter.Delete(ctx, "obj", nil, &metav1.DeleteOptions{DryRun: dryRunOpt})
		require.Error(t, err)
		assert.True(t, apierrors.IsBadRequest(err), "expected 400 BadRequest, got %v", err)

		_, getErr := adapter.Get(ctx, "obj", &metav1.GetOptions{})
		require.NoError(t, getErr, "dry-run must not delete")
	})
}

func TestK8sAdapter_Get(t *testing.T) {
	ns := "org-1"
	allowAll := &fakeAccessClient{fn: func(_ authtypes.BatchCheckItem) bool { return true }}

	t.Run("returns the stored legacy data", func(t *testing.T) {
		adapter := newTestAdapterWithLegacyID(NewMemoryStore(), allowAll)
		ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)

		obj := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{
				Name:        "with-data",
				Namespace:   ns,
				Annotations: map[string]string{AnnotationKeyLegacyData: `{"foo":"bar"}`},
			},
			Spec: annotationv1beta1.AnnotationSpec{Text: "hello", Time: 1000},
		}
		_, err := adapter.Create(ctx, obj, nil, &metav1.CreateOptions{})
		require.NoError(t, err)

		got, err := adapter.Get(ctx, "with-data", &metav1.GetOptions{})
		require.NoError(t, err)
		assert.Equal(t, `{"foo":"bar"}`, testGetLegacyData(t, got.(*annotationv1beta1.Annotation)))
	})

	t.Run("soft-deleted annotation returns 410 Gone", func(t *testing.T) {
		adapter := newTestAdapter(NewMemoryStore(), allowAll)
		ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)

		_, err := adapter.Create(ctx, &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "gone", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "hello", Time: 1000},
		}, nil, &metav1.CreateOptions{})
		require.NoError(t, err)
		_, _, err = adapter.Delete(ctx, "gone", nil, &metav1.DeleteOptions{})
		require.NoError(t, err)

		_, err = adapter.Get(ctx, "gone", &metav1.GetOptions{})
		assert.True(t, apierrors.IsGone(err), "expected 410 Gone, got %v", err)
	})
}

// TestK8sAdapter_Update_StoreErrors covers Update separately because its store
// error can come from either the pre-fetch Get or the Update call itself.
func TestK8sAdapter_Update(t *testing.T) {
	ns := "org-1"
	allowAll := &fakeAccessClient{fn: func(_ authtypes.BatchCheckItem) bool { return true }}

	seedWithData := func(t *testing.T) (*k8sRESTAdapter, context.Context) {
		t.Helper()
		adapter := newTestAdapterWithLegacyID(NewMemoryStore(), allowAll)
		ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)
		_, err := adapter.Create(ctx, &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{
				Name:        "anno",
				Namespace:   ns,
				Annotations: map[string]string{AnnotationKeyLegacyData: `{"foo":"bar"}`},
			},
			Spec: annotationv1beta1.AnnotationSpec{Text: "hello", Time: 1000},
		}, nil, &metav1.CreateOptions{})
		require.NoError(t, err)
		return adapter, ctx
	}

	t.Run("pre-fetch returns NotFound", func(t *testing.T) {
		adapter := newTestAdapter(&errStore{err: ErrNotFound}, allowAll)
		ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)
		obj := &annotationv1beta1.Annotation{ObjectMeta: metav1.ObjectMeta{Name: "obj", Namespace: ns}}
		_, _, err := adapter.Update(ctx, "obj", &updatedObjectInfo{obj: obj}, nil, nil, false, &metav1.UpdateOptions{})
		assert.True(t, apierrors.IsNotFound(err), "got %v", err)
	})

	t.Run("preserves legacy data when the update omits it", func(t *testing.T) {
		adapter, ctx := seedWithData(t)

		// Incoming object has no legacy data annotation — the omitted case.
		incoming := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "anno", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "updated", Time: 1000, TimeEnd: ptr.To(int64(1000))},
		}
		updated, _, err := adapter.Update(ctx, "anno", &updatedObjectInfo{obj: incoming}, nil, nil, false, &metav1.UpdateOptions{})
		require.NoError(t, err)
		assert.Equal(t, `{"foo":"bar"}`, testGetLegacyData(t, updated.(*annotationv1beta1.Annotation)))

		got, err := adapter.Get(ctx, "anno", &metav1.GetOptions{})
		require.NoError(t, err)
		assert.Equal(t, `{"foo":"bar"}`, testGetLegacyData(t, got.(*annotationv1beta1.Annotation)))
	})

	t.Run("clears legacy data when the update supplies an empty value", func(t *testing.T) {
		adapter, ctx := seedWithData(t)

		// Present-but-empty annotation signals an explicit clear.
		incoming := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{
				Name:        "anno",
				Namespace:   ns,
				Annotations: map[string]string{AnnotationKeyLegacyData: ""},
			},
			Spec: annotationv1beta1.AnnotationSpec{Text: "updated", Time: 1000, TimeEnd: ptr.To(int64(1000))},
		}
		_, _, err := adapter.Update(ctx, "anno", &updatedObjectInfo{obj: incoming}, nil, nil, false, &metav1.UpdateOptions{})
		require.NoError(t, err)

		got, err := adapter.Get(ctx, "anno", &metav1.GetOptions{})
		require.NoError(t, err)
		assert.Empty(t, testGetLegacyData(t, got.(*annotationv1beta1.Annotation)))
	})

	t.Run("overwrites legacy data when the update supplies a new value", func(t *testing.T) {
		adapter, ctx := seedWithData(t)

		incoming := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{
				Name:        "anno",
				Namespace:   ns,
				Annotations: map[string]string{AnnotationKeyLegacyData: `{"baz":"qux"}`},
			},
			Spec: annotationv1beta1.AnnotationSpec{Text: "updated", Time: 1000, TimeEnd: ptr.To(int64(1000))},
		}
		_, _, err := adapter.Update(ctx, "anno", &updatedObjectInfo{obj: incoming}, nil, nil, false, &metav1.UpdateOptions{})
		require.NoError(t, err)

		got, err := adapter.Get(ctx, "anno", &metav1.GetOptions{})
		require.NoError(t, err)
		assert.Equal(t, `{"baz":"qux"}`, testGetLegacyData(t, got.(*annotationv1beta1.Annotation)))
	})

	t.Run("updating a soft-deleted annotation returns 410 Gone", func(t *testing.T) {
		adapter, ctx := seedWithData(t)
		_, _, err := adapter.Delete(ctx, "anno", nil, &metav1.DeleteOptions{})
		require.NoError(t, err)

		incoming := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "anno", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "updated", Time: 1000},
		}
		_, _, err = adapter.Update(ctx, "anno", &updatedObjectInfo{obj: incoming}, nil, nil, false, &metav1.UpdateOptions{})
		assert.True(t, apierrors.IsGone(err), "expected 410 Gone, got %v", err)
	})

	t.Run("rejects updates to immutable fields", func(t *testing.T) {
		cases := []struct {
			name   string
			mutate func(*annotationv1beta1.Annotation)
		}{
			{"time", func(a *annotationv1beta1.Annotation) { a.Spec.Time = 2000 }},
			{"timeEnd", func(a *annotationv1beta1.Annotation) { a.Spec.TimeEnd = new(int64(3000)) }},
			{"dashboardUID", func(a *annotationv1beta1.Annotation) { a.Spec.DashboardUID = new("dash") }},
			{"panelID", func(a *annotationv1beta1.Annotation) { a.Spec.PanelID = new(int64(7)) }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				adapter, ctx := seedWithData(t)
				incoming := &annotationv1beta1.Annotation{
					ObjectMeta: metav1.ObjectMeta{Name: "anno", Namespace: ns},
					Spec:       annotationv1beta1.AnnotationSpec{Text: "updated", Time: 1000, TimeEnd: ptr.To(int64(1000))},
				}
				tc.mutate(incoming)
				_, _, err := adapter.Update(ctx, "anno", &updatedObjectInfo{obj: incoming}, nil, nil, false, &metav1.UpdateOptions{})
				assert.True(t, apierrors.IsBadRequest(err), "expected 400 BadRequest, got %v", err)
			})
		}
	})

	t.Run("allows updates that leave immutable fields unchanged", func(t *testing.T) {
		adapter, ctx := seedWithData(t)
		incoming := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "anno", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "updated text", Time: 1000, TimeEnd: ptr.To(int64(1000)), Tags: []string{"new"}},
		}
		updated, _, err := adapter.Update(ctx, "anno", &updatedObjectInfo{obj: incoming}, nil, nil, false, &metav1.UpdateOptions{})
		require.NoError(t, err)
		assert.Equal(t, "updated text", updated.(*annotationv1beta1.Annotation).Spec.Text)
	})

	t.Run("treats omitted timeEnd on a point annotation as unchanged", func(t *testing.T) {
		adapter, ctx := seedWithData(t)
		incoming := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "anno", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "updated text", Time: 1000},
		}
		updated, _, err := adapter.Update(ctx, "anno", &updatedObjectInfo{obj: incoming}, nil, nil, false, &metav1.UpdateOptions{})
		require.NoError(t, err)
		assert.Equal(t, ptr.To(int64(1000)), updated.(*annotationv1beta1.Annotation).Spec.TimeEnd)
	})
}

func TestK8sAdapter_Delete(t *testing.T) {
	ns := "org-1"
	allowAll := &fakeAccessClient{fn: func(_ authtypes.BatchCheckItem) bool { return true }}

	seed := func(t *testing.T, name string) (*k8sRESTAdapter, context.Context) {
		t.Helper()
		adapter := newTestAdapter(NewMemoryStore(), allowAll)
		ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)
		_, err := adapter.Create(ctx, &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "hello", Time: 1000},
		}, nil, &metav1.CreateOptions{})
		require.NoError(t, err)
		return adapter, ctx
	}

	t.Run("deleting an existing annotation succeeds", func(t *testing.T) {
		adapter, ctx := seed(t, "obj")
		_, _, err := adapter.Delete(ctx, "obj", nil, &metav1.DeleteOptions{})
		require.NoError(t, err)
	})

	t.Run("deleting a missing annotation returns 404", func(t *testing.T) {
		adapter := newTestAdapter(NewMemoryStore(), allowAll)
		ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)
		_, _, err := adapter.Delete(ctx, "missing", nil, &metav1.DeleteOptions{})
		assert.True(t, apierrors.IsNotFound(err), "expected 404, got %v", err)
	})

	t.Run("re-deleting a soft-deleted annotation is an idempotent no-op", func(t *testing.T) {
		adapter, ctx := seed(t, "obj")
		_, _, err := adapter.Delete(ctx, "obj", nil, &metav1.DeleteOptions{})
		require.NoError(t, err)
		_, _, err = adapter.Delete(ctx, "obj", nil, &metav1.DeleteOptions{})
		require.NoError(t, err)
	})

	t.Run("getting a soft-deleted annotation returns 410 Gone", func(t *testing.T) {
		adapter, ctx := seed(t, "obj")
		_, _, err := adapter.Delete(ctx, "obj", nil, &metav1.DeleteOptions{})
		require.NoError(t, err)

		_, err = adapter.Get(ctx, "obj", &metav1.GetOptions{})
		assert.True(t, apierrors.IsGone(err), "expected 410 Gone, got %v", err)
	})
}

func TestK8sAdapter_List(t *testing.T) {
	ns := "org-1"
	allowAll := &fakeAccessClient{fn: func(_ authtypes.BatchCheckItem) bool { return true }}

	setup := func(t *testing.T) (*k8sRESTAdapter, context.Context) {
		t.Helper()
		adapter := newTestAdapterWithLegacyID(NewMemoryStore(), allowAll)
		ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)

		for _, tc := range []struct {
			name string
			id   string
		}{
			{"anno-a", "100"},
			{"anno-b", "200"},
		} {
			obj := &annotationv1beta1.Annotation{
				ObjectMeta: metav1.ObjectMeta{
					Name:      tc.name,
					Namespace: ns,
					Labels:    map[string]string{LabelKeyLegacyID: tc.id},
				},
				Spec: annotationv1beta1.AnnotationSpec{Text: tc.name, Time: 1000},
			}
			_, err := adapter.Create(ctx, obj, nil, &metav1.CreateOptions{})
			require.NoError(t, err)
		}
		return adapter, ctx
	}

	t.Run("label selector filters by legacy ID", func(t *testing.T) {
		adapter, ctx := setup(t)
		result, err := adapter.List(ctx, &internalversion.ListOptions{
			LabelSelector: labels.SelectorFromSet(labels.Set{LabelKeyLegacyID: "200"}),
		})
		require.NoError(t, err)
		list := result.(*annotationv1beta1.AnnotationList)
		require.Len(t, list.Items, 1)
		assert.Equal(t, "anno-b", list.Items[0].Name)
	})

	t.Run("non-matching legacy ID label returns empty", func(t *testing.T) {
		adapter, ctx := setup(t)
		result, err := adapter.List(ctx, &internalversion.ListOptions{
			LabelSelector: labels.SelectorFromSet(labels.Set{LabelKeyLegacyID: "999"}),
		})
		require.NoError(t, err)
		list := result.(*annotationv1beta1.AnnotationList)
		assert.Empty(t, list.Items)
	})

	t.Run("no field selector returns all", func(t *testing.T) {
		adapter, ctx := setup(t)
		result, err := adapter.List(ctx, &internalversion.ListOptions{})
		require.NoError(t, err)
		list := result.(*annotationv1beta1.AnnotationList)
		assert.Len(t, list.Items, 2)
	})
}

// TestK8sAdapter_MaxScopeCount pins the contract for Spec.Scopes cardinality
// on both Create and Update:
// - len(Scopes) <= maxScopeCount succeeds;
// - over the limit returns 400 BadRequest and the annotation is not persisted/mutated.
// maxScopeCount = 0 is the configured "no scopes allowed" mode.
func TestK8sAdapter_MaxScopeCount(t *testing.T) {
	ns := "org-1"
	allowAll := &fakeAccessClient{fn: func(_ authtypes.BatchCheckItem) bool { return true }}

	buildScopes := func(n int) []string {
		s := make([]string, n)
		for i := range n {
			s[i] = fmt.Sprintf("scope-%d", i)
		}
		return s
	}

	cases := []struct {
		name          string
		maxScopeCount int
		scopeCount    int
		expectErr     bool
	}{
		{"at limit succeeds", 3, 3, false},
		{"over limit rejected", 3, 4, true},
		{"zero allows no scopes", 0, 0, false},
		{"zero rejects any scopes", 0, 1, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := NewMemoryStore()
			adapter := newTestAdapter(store, allowAll)
			adapter.maxScopeCount = tc.maxScopeCount
			ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)

			name := "anno"
			obj := &annotationv1beta1.Annotation{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
				Spec:       annotationv1beta1.AnnotationSpec{Text: "hello", Time: 1000, Scopes: buildScopes(tc.scopeCount)},
			}
			_, err := adapter.Create(ctx, obj, nil, &metav1.CreateOptions{})

			if !tc.expectErr {
				require.NoError(t, err)
				return
			}

			require.Error(t, err)
			assert.True(t, apierrors.IsBadRequest(err), "expected 400 BadRequest, got %v", err)
			assert.Contains(t, err.Error(), "max allowed")

			_, getErr := store.Get(ctx, ns, name)
			assert.ErrorIs(t, getErr, ErrNotFound, "annotation should not have been persisted")
		})
	}

	t.Run("update over limit rejected", func(t *testing.T) {
		store := NewMemoryStore()
		adapter := newTestAdapter(store, allowAll)
		adapter.maxScopeCount = 2
		ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)

		name := "original"
		orig := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "hello", Time: 1000, Scopes: buildScopes(1)},
		}
		_, err := adapter.Create(ctx, orig, nil, &metav1.CreateOptions{})
		require.NoError(t, err)

		updated := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "hello", Time: 1000, Scopes: buildScopes(3)},
		}
		_, _, err = adapter.Update(ctx, name, &updatedObjectInfo{obj: updated}, nil, nil, false, &metav1.UpdateOptions{})
		require.Error(t, err)
		assert.True(t, apierrors.IsBadRequest(err), "expected 400 BadRequest, got %v", err)
		assert.Contains(t, err.Error(), "max allowed")

		stored, getErr := store.Get(ctx, ns, name)
		require.NoError(t, getErr, "original annotation must still exist")
		assert.Len(t, stored.Spec.Scopes, 1, "stored annotation must not have been mutated")
	})
}

// TestK8sAdapter_ValidateAnnotation pins the time-bounds validation applied on annotation.time for the Create function.
func TestK8sAdapter_ValidateAnnotation(t *testing.T) {
	ns := "org-1"
	allowAll := &fakeAccessClient{fn: func(_ authtypes.BatchCheckItem) bool { return true }}

	const defaultTTL = 90 * 24 * time.Hour
	now := time.Now().UTC().UnixMilli()
	second := time.Second.Milliseconds()
	futureWindowMs := maxFutureWindow.Milliseconds()
	retentionMs := defaultTTL.Milliseconds()
	veryOldMs := (10 * 365 * 24 * time.Hour).Milliseconds()

	timeEnd := func(ms int64) *int64 { return &ms }

	deletedAt := metav1.NewTime(time.Now().UTC())

	cases := []struct {
		name              string
		time              int64
		timeEnd           *int64
		deletionTimestamp *metav1.Time
		dashboardUID      *string
		retentionTTL      time.Duration
		maxAge            time.Duration
		expectErr         bool
		errContains       string
	}{
		{name: "time is current", time: now, retentionTTL: defaultTTL},
		{name: "time not present", time: 0, retentionTTL: defaultTTL, expectErr: true, errContains: "time is required"},
		{name: "time negative", time: -1, retentionTTL: defaultTTL, expectErr: true, errContains: "time is required"},
		{name: "recent past within retention", time: now - retentionMs/2, retentionTTL: defaultTTL},
		{name: "inside future bound", time: now + futureWindowMs - second, retentionTTL: defaultTTL},
		{name: "too far in the future", time: now + futureWindowMs + second, retentionTTL: defaultTTL, expectErr: true, errContains: "end time cannot be more than 1 week in the future"},
		{name: "older than retention TTL", time: now - retentionMs - second, retentionTTL: defaultTTL, expectErr: true, errContains: "end time cannot be older than"},
		{name: "very old time accepted with no retention", time: now - veryOldMs, retentionTTL: 0},
		{name: "older than max age", time: now - retentionMs/2 - second, maxAge: defaultTTL / 2, expectErr: true, errContains: "end time cannot be older than"},
		{name: "max age takes precedence over retention TTL", time: now - retentionMs/2 - second, retentionTTL: defaultTTL, maxAge: defaultTTL / 2, expectErr: true, errContains: "end time cannot be older than"},
		{name: "max age can exceed retention TTL", time: now - retentionMs - second, retentionTTL: defaultTTL, maxAge: 2 * defaultTTL},
		{name: "future bound enforced with no retention", time: now + futureWindowMs + second, retentionTTL: 0, expectErr: true, errContains: "end time cannot be more than 1 week in the future"},
		{name: "valid timeEnd after time", time: now, timeEnd: timeEnd(now + second), retentionTTL: defaultTTL},
		{name: "timeEnd before time", time: now, timeEnd: timeEnd(now - second), retentionTTL: defaultTTL, expectErr: true, errContains: "timeEnd must be after time"},
		{name: "timeEnd too far in the future", time: now, timeEnd: timeEnd(now + futureWindowMs + second), retentionTTL: defaultTTL, expectErr: true, errContains: "end time cannot be more than 1 week in the future"},
		{name: "region with old time but end within retention", time: now - retentionMs - second, timeEnd: timeEnd(now - second), retentionTTL: defaultTTL},
		{name: "region ending before retention cutoff", time: now - retentionMs - 2*second, timeEnd: timeEnd(now - retentionMs - second), retentionTTL: defaultTTL, expectErr: true, errContains: "end time cannot be older than"},
		{name: "deletionTimestamp set on create", time: now, deletionTimestamp: &deletedAt, retentionTTL: defaultTTL, expectErr: true, errContains: "metadata.deletionTimestamp cannot be set on create"},
		{name: "dashboardUID at max length", time: now, dashboardUID: ptr.To(strings.Repeat("d", util.MaxUIDLength)), retentionTTL: defaultTTL},
		{name: "dashboardUID too long", time: now, dashboardUID: ptr.To(strings.Repeat("d", util.MaxUIDLength+1)), retentionTTL: defaultTTL, expectErr: true, errContains: "dashboardUID cannot be longer than 40 characters"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := NewMemoryStore()
			adapter := newTestAdapter(store, allowAll)
			adapter.retentionTTL = tc.retentionTTL
			adapter.maxAge = tc.maxAge
			ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)

			name := "anno"
			obj := &annotationv1beta1.Annotation{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, DeletionTimestamp: tc.deletionTimestamp},
				Spec:       annotationv1beta1.AnnotationSpec{Text: "test", Time: tc.time, TimeEnd: tc.timeEnd, DashboardUID: tc.dashboardUID},
			}
			_, err := adapter.Create(ctx, obj, nil, &metav1.CreateOptions{})

			if !tc.expectErr {
				require.NoError(t, err)
				return
			}

			require.Error(t, err)
			assert.True(t, apierrors.IsBadRequest(err), "expected 400 BadRequest, got %v", err)
			assert.Contains(t, err.Error(), tc.errContains)

			_, getErr := store.Get(ctx, ns, name)
			assert.ErrorIs(t, getErr, ErrNotFound, "invalid annotation should not have been persisted")
		})
	}
}

// compile-time assertion that errStore implements Store
var _ Store = (*errStore)(nil)

// compile-time assertion that updatedObjectInfo implements rest.UpdatedObjectInfo
var _ registryrest.UpdatedObjectInfo = (*updatedObjectInfo)(nil)
