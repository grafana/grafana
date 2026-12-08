package annotation

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"testing"
	"time"

	authtypes "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8srequest "k8s.io/apiserver/pkg/endpoints/request"
	registryrest "k8s.io/apiserver/pkg/registry/rest"

	annotationv1beta1 "github.com/grafana/grafana/apps/annotation/pkg/apis/annotation/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/registry/apis/dashboard/folderresolver"
)

var testTracer = noop.NewTracerProvider().Tracer("")

// newTestAdapter builds a k8sRESTAdapter with the observability deps wired to
// no-op test implementations. An optional folderResolver may be passed; otherwise
// a no-op resolver is used (sufficient for tests that don't exercise dashboard authz).
func newTestAdapter(store Store, ac authtypes.AccessClient, fr ...DashboardFolderResolver) *k8sRESTAdapter {
	var resolver DashboardFolderResolver = folderresolver.NoopResolver{}
	if len(fr) > 0 && fr[0] != nil {
		resolver = fr[0]
	}
	return &k8sRESTAdapter{
		store:          store,
		tracer:         testTracer,
		accessClient:   ac,
		folderResolver: resolver,
		logger:         log.NewNopLogger(),
		metrics:        ProvideMetrics(nil),
		// use a large retention window in case of long-running tests.
		retentionTTL: 200 * 365 * 24 * time.Hour,
	}
}

// fakeAccessClient delegates allow/deny to fn. Single Check is synthesized into a BatchCheckItem
// so tests can assert on item.Folder.
type fakeAccessClient struct {
	fn        func(item authtypes.BatchCheckItem) bool
	namespace string
	err       error
}

func (c *fakeAccessClient) Check(_ context.Context, _ authtypes.AuthInfo, req authtypes.CheckRequest, _ string) (authtypes.CheckResponse, error) {
	c.namespace = req.Namespace
	if c.err != nil {
		return authtypes.CheckResponse{}, c.err
	}
	return authtypes.CheckResponse{Allowed: c.fn(authtypes.BatchCheckItem{
		Verb:        req.Verb,
		Group:       req.Group,
		Resource:    req.Resource,
		Subresource: req.Subresource,
		Name:        req.Name,
	})}, nil
}

func (c *fakeAccessClient) Compile(_ context.Context, _ authtypes.AuthInfo, _ authtypes.ListRequest) (authtypes.ItemChecker, authtypes.Zookie, error) {
	return nil, nil, nil
}

// openFGACorrelationID mirrors the validation OpenFGA applies to BatchCheck correlation IDs.
var openFGACorrelationID = regexp.MustCompile(`^[\w\d-]{1,36}$`)

func (c *fakeAccessClient) BatchCheck(_ context.Context, _ authtypes.AuthInfo, req authtypes.BatchCheckRequest) (authtypes.BatchCheckResponse, error) {
	c.namespace = req.Namespace
	if c.err != nil {
		return authtypes.BatchCheckResponse{}, c.err
	}
	results := make(map[string]authtypes.BatchCheckResult, len(req.Checks))
	for _, item := range req.Checks {
		if !openFGACorrelationID.MatchString(item.CorrelationID) {
			return authtypes.BatchCheckResponse{}, fmt.Errorf("invalid correlation id %q", item.CorrelationID)
		}
		results[item.CorrelationID] = authtypes.BatchCheckResult{Allowed: c.fn(item)}
	}
	return authtypes.BatchCheckResponse{Results: results}, nil
}

// fakeFolderResolver returns folders[uid]
type fakeFolderResolver struct {
	folders map[string]string
	err     error
	calls   map[string]int
}

func newFakeFolderResolver(folders map[string]string) *fakeFolderResolver {
	return &fakeFolderResolver{folders: folders, calls: map[string]int{}}
}

func (f *fakeFolderResolver) ResolveFolder(_ context.Context, _ string, dashboardUID string) (string, error) {
	f.calls[dashboardUID]++
	if f.err != nil {
		return "", f.err
	}
	return f.folders[dashboardUID], nil
}

func TestCanAccessAnnotation(t *testing.T) {
	ns := "default"
	dashUID := "dash-abc"
	folderUID := "folder-xyz"

	ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)

	var captured authtypes.BatchCheckItem
	accessClient := &fakeAccessClient{fn: func(item authtypes.BatchCheckItem) bool {
		captured = item
		return true
	}}
	dashClient := newFakeFolderResolver(map[string]string{dashUID: folderUID})

	t.Run("org annotation - no dashboard lookup", func(t *testing.T) {
		anno := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "org-anno", Namespace: ns},
		}
		allowed, err := canAccessAnnotation(ctx, testTracer, accessClient, dashClient, ns, anno, utils.VerbGet)
		require.NoError(t, err)
		require.True(t, allowed)

		assert.Equal(t, "annotation.grafana.app", captured.Group)
		assert.Equal(t, "annotations", captured.Resource)
		assert.Equal(t, "organization", captured.Name)
		assert.Equal(t, ns, accessClient.namespace)
		assert.Equal(t, utils.VerbGet, captured.Verb)
		assert.Equal(t, "", captured.Subresource)
		assert.Equal(t, "", captured.Folder)
		assert.Equal(t, 0, dashClient.calls[dashUID], "dashboard lookup must not run for org annotations")
	})

	t.Run("dashboard annotation - folder resolved", func(t *testing.T) {
		anno := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "dash-anno", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{DashboardUID: &dashUID},
		}
		allowed, err := canAccessAnnotation(ctx, testTracer, accessClient, dashClient, ns, anno, utils.VerbGet)
		require.NoError(t, err)
		require.True(t, allowed)

		assert.Equal(t, "dashboard.grafana.app", captured.Group)
		assert.Equal(t, "dashboards", captured.Resource)
		assert.Equal(t, "annotations", captured.Subresource)
		assert.Equal(t, dashUID, captured.Name)
		assert.Equal(t, ns, accessClient.namespace)
		assert.Equal(t, utils.VerbGet, captured.Verb)
		assert.Equal(t, folderUID, captured.Folder, "folder must be propagated for inheritance checks")
	})

	t.Run("dashboard annotation - missing dashboard returns empty folder", func(t *testing.T) {
		missing := "gone"
		anno := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "orphan", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{DashboardUID: &missing},
		}
		allowed, err := canAccessAnnotation(ctx, testTracer, accessClient, dashClient, ns, anno, utils.VerbGet)
		require.NoError(t, err)
		require.True(t, allowed)
		assert.Equal(t, "", captured.Folder)
	})

	t.Run("dashboard annotation - lookup error returned", func(t *testing.T) {
		errClient := &fakeFolderResolver{err: fmt.Errorf("boom"), calls: map[string]int{}}
		anno := &annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "dash-anno", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{DashboardUID: &dashUID},
		}
		_, err := canAccessAnnotation(ctx, testTracer, accessClient, errClient, ns, anno, utils.VerbGet)
		require.Error(t, err)
	})
}

func TestCanAccessAnnotations(t *testing.T) {
	ns := "default"
	dashUID := "dash-abc"
	otherDashUID := "dash-other"
	folderUID := "folder-xyz"

	ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)

	orgAnno := annotationv1beta1.Annotation{
		ObjectMeta: metav1.ObjectMeta{Name: "org-anno", Namespace: ns},
	}
	dashAnno := annotationv1beta1.Annotation{
		ObjectMeta: metav1.ObjectMeta{Name: "dash-anno", Namespace: ns},
		Spec:       annotationv1beta1.AnnotationSpec{DashboardUID: &dashUID},
	}
	dashAnno2 := annotationv1beta1.Annotation{
		ObjectMeta: metav1.ObjectMeta{Name: "dash-anno-2", Namespace: ns},
		Spec:       annotationv1beta1.AnnotationSpec{DashboardUID: &dashUID},
	}
	otherDashAnno := annotationv1beta1.Annotation{
		ObjectMeta: metav1.ObjectMeta{Name: "other-dash-anno", Namespace: ns},
		Spec:       annotationv1beta1.AnnotationSpec{DashboardUID: &otherDashUID},
	}

	t.Run("empty items returns nil", func(t *testing.T) {
		client := &fakeAccessClient{fn: func(_ authtypes.BatchCheckItem) bool { return true }}
		dashClient := newFakeFolderResolver(nil)
		allowed, err := canAccessAnnotations(ctx, testTracer, client, dashClient, ns, nil, utils.VerbList)
		require.NoError(t, err)
		assert.Nil(t, allowed)
	})

	t.Run("all allowed", func(t *testing.T) {
		client := &fakeAccessClient{fn: func(_ authtypes.BatchCheckItem) bool { return true }}
		dashClient := newFakeFolderResolver(map[string]string{dashUID: folderUID})
		allowed, err := canAccessAnnotations(ctx, testTracer, client, dashClient, ns, []annotationv1beta1.Annotation{orgAnno, dashAnno}, utils.VerbList)
		require.NoError(t, err)
		assert.Equal(t, []bool{true, true}, allowed)
	})

	t.Run("all denied", func(t *testing.T) {
		client := &fakeAccessClient{fn: func(_ authtypes.BatchCheckItem) bool { return false }}
		dashClient := newFakeFolderResolver(map[string]string{dashUID: folderUID})
		allowed, err := canAccessAnnotations(ctx, testTracer, client, dashClient, ns, []annotationv1beta1.Annotation{orgAnno, dashAnno}, utils.VerbList)
		require.NoError(t, err)
		assert.Equal(t, []bool{false, false}, allowed)
	})

	t.Run("mixed - allow org deny dashboard", func(t *testing.T) {
		client := &fakeAccessClient{fn: func(req authtypes.BatchCheckItem) bool {
			return req.Group == "annotation.grafana.app"
		}}
		dashClient := newFakeFolderResolver(map[string]string{dashUID: folderUID})
		allowed, err := canAccessAnnotations(ctx, testTracer, client, dashClient, ns, []annotationv1beta1.Annotation{orgAnno, dashAnno}, utils.VerbList)
		require.NoError(t, err)
		assert.Equal(t, []bool{true, false}, allowed)
	})

	t.Run("inherited folder permission allows access", func(t *testing.T) {
		// Caller has annotation perm at folder scope, not dashboard. Folder must be forwarded.
		client := &fakeAccessClient{fn: func(req authtypes.BatchCheckItem) bool {
			return req.Group == "dashboard.grafana.app" && req.Folder == folderUID
		}}
		dashClient := newFakeFolderResolver(map[string]string{dashUID: folderUID})
		allowed, err := canAccessAnnotations(ctx, testTracer, client, dashClient, ns, []annotationv1beta1.Annotation{dashAnno}, utils.VerbList)
		require.NoError(t, err)
		assert.Equal(t, []bool{true}, allowed)
	})

	t.Run("correct check fields for dashboard annotation", func(t *testing.T) {
		var captured []authtypes.BatchCheckItem
		client := &fakeAccessClient{fn: func(req authtypes.BatchCheckItem) bool {
			captured = append(captured, req)
			return true
		}}
		dashClient := newFakeFolderResolver(map[string]string{dashUID: folderUID})
		_, err := canAccessAnnotations(ctx, testTracer, client, dashClient, ns, []annotationv1beta1.Annotation{dashAnno}, utils.VerbList)
		require.NoError(t, err)
		require.Len(t, captured, 1)
		assert.Equal(t, "dashboard.grafana.app", captured[0].Group)
		assert.Equal(t, "dashboards", captured[0].Resource)
		assert.Equal(t, "annotations", captured[0].Subresource)
		assert.Equal(t, dashUID, captured[0].Name)
		assert.Equal(t, utils.VerbList, captured[0].Verb)
		assert.Equal(t, folderUID, captured[0].Folder)
	})

	t.Run("dashboard lookup deduped within batch", func(t *testing.T) {
		client := &fakeAccessClient{fn: func(_ authtypes.BatchCheckItem) bool { return true }}
		dashClient := newFakeFolderResolver(map[string]string{dashUID: folderUID, otherDashUID: ""})
		_, err := canAccessAnnotations(ctx, testTracer, client, dashClient, ns, []annotationv1beta1.Annotation{dashAnno, dashAnno2, otherDashAnno, orgAnno}, utils.VerbList)
		require.NoError(t, err)
		assert.Equal(t, 1, dashClient.calls[dashUID], "duplicate dashboard UIDs in batch should be looked up once")
		assert.Equal(t, 1, dashClient.calls[otherDashUID])
	})

	t.Run("checks deduped by scope and results mapped back to items", func(t *testing.T) {
		orgAnno2 := annotationv1beta1.Annotation{
			ObjectMeta: metav1.ObjectMeta{Name: "org-anno-2", Namespace: ns},
			Spec:       annotationv1beta1.AnnotationSpec{DashboardUID: new(string)},
		}
		var captured []authtypes.BatchCheckItem
		client := &fakeAccessClient{fn: func(req authtypes.BatchCheckItem) bool {
			captured = append(captured, req)
			return req.Name == dashUID
		}}
		dashClient := newFakeFolderResolver(map[string]string{dashUID: folderUID, otherDashUID: ""})
		items := []annotationv1beta1.Annotation{dashAnno, orgAnno, otherDashAnno, dashAnno2, orgAnno2}
		allowed, err := canAccessAnnotations(ctx, testTracer, client, dashClient, ns, items, utils.VerbList)
		require.NoError(t, err)
		assert.Len(t, captured, 3, "one check per unique scope")
		assert.Equal(t, []bool{true, false, false, true, false}, allowed)
	})

	t.Run("no auth info returns error", func(t *testing.T) {
		ctxNoAuth := k8srequest.WithNamespace(t.Context(), ns)
		client := &fakeAccessClient{fn: func(_ authtypes.BatchCheckItem) bool { return true }}
		dashClient := newFakeFolderResolver(nil)
		_, err := canAccessAnnotations(ctxNoAuth, testTracer, client, dashClient, ns, []annotationv1beta1.Annotation{orgAnno}, utils.VerbList)
		require.Error(t, err)
		assert.True(t, apierrors.IsUnauthorized(err))
	})
}

func TestK8sRESTAdapter_UpdateScopeEscalation(t *testing.T) {
	const ns = "default"
	dashUID := "dash-abc"

	ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)

	orgAnno := &annotationv1beta1.Annotation{
		ObjectMeta: metav1.ObjectMeta{Name: "org-anno", Namespace: ns},
	}

	store := NewMemoryStore()
	_, err := store.Create(ctx, orgAnno)
	require.NoError(t, err)

	// Allow writes on org annotations (annotation.grafana.app) but deny on dashboard scope.
	// The update attempts to move an org annotation onto a dashboard the caller cannot write.
	adapter := newTestAdapter(store, &fakeAccessClient{fn: func(req authtypes.BatchCheckItem) bool {
		return req.Group == "annotation.grafana.app"
	}}, newFakeFolderResolver(map[string]string{dashUID: ""}))

	orgAnno.Spec.DashboardUID = &dashUID
	_, _, err = adapter.Update(ctx, orgAnno.Name, registryrest.DefaultUpdatedObjectInfo(orgAnno), nil, nil, false, nil)
	require.Error(t, err)
	assert.True(t, apierrors.IsForbidden(err))
}

func TestK8sRESTAdapter_ListFiltersUnauthorized(t *testing.T) {
	const ns = "default"
	dashUID := "dash-abc"

	ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)

	store := NewMemoryStore()
	orgAnno := &annotationv1beta1.Annotation{
		ObjectMeta: metav1.ObjectMeta{Name: "org-anno", Namespace: ns},
	}
	dashAnno := &annotationv1beta1.Annotation{
		ObjectMeta: metav1.ObjectMeta{Name: "dash-anno", Namespace: ns},
		Spec:       annotationv1beta1.AnnotationSpec{DashboardUID: &dashUID},
	}
	_, err := store.Create(ctx, orgAnno)
	require.NoError(t, err)
	_, err = store.Create(ctx, dashAnno)
	require.NoError(t, err)

	t.Run("filters out denied annotations", func(t *testing.T) {
		adapter := newTestAdapter(store, &fakeAccessClient{fn: func(req authtypes.BatchCheckItem) bool {
			return req.Group == "annotation.grafana.app"
		}}, newFakeFolderResolver(map[string]string{dashUID: ""}))

		obj, err := adapter.List(ctx, &internalversion.ListOptions{})
		require.NoError(t, err)

		list := obj.(*annotationv1beta1.AnnotationList)
		require.Len(t, list.Items, 1)
		assert.Equal(t, "org-anno", list.Items[0].Name)
	})

	t.Run("returns all when all allowed", func(t *testing.T) {
		adapter := newTestAdapter(store, &fakeAccessClient{fn: func(_ authtypes.BatchCheckItem) bool { return true }}, newFakeFolderResolver(map[string]string{dashUID: ""}))

		obj, err := adapter.List(ctx, &internalversion.ListOptions{})
		require.NoError(t, err)

		list := obj.(*annotationv1beta1.AnnotationList)
		assert.Len(t, list.Items, 2)
	})

	t.Run("returns empty when all denied", func(t *testing.T) {
		adapter := newTestAdapter(store, &fakeAccessClient{fn: func(_ authtypes.BatchCheckItem) bool { return false }}, newFakeFolderResolver(map[string]string{dashUID: ""}))

		obj, err := adapter.List(ctx, &internalversion.ListOptions{})
		require.NoError(t, err)

		list := obj.(*annotationv1beta1.AnnotationList)
		assert.Empty(t, list.Items)
	})
}

func TestAuthorizeReadOrganizationAnnotations(t *testing.T) {
	ctx := identity.WithServiceIdentityContext(t.Context(), 1)

	t.Run("allows when org annotation read is permitted", func(t *testing.T) {
		ac := &fakeAccessClient{fn: func(item authtypes.BatchCheckItem) bool {
			return item.Group == "annotation.grafana.app" &&
				item.Resource == "annotations" &&
				item.Name == "organization" &&
				item.Verb == utils.VerbList
		}}
		require.NoError(t, authorizeReadOrganizationAnnotations(ctx, ac, "default"))
	})

	t.Run("forbids when org annotation read is denied", func(t *testing.T) {
		ac := &fakeAccessClient{fn: func(authtypes.BatchCheckItem) bool { return false }}
		err := authorizeReadOrganizationAnnotations(ctx, ac, "default")
		require.Error(t, err)
		assert.True(t, apierrors.IsForbidden(err), "expected Forbidden, got %v", err)
		assert.ErrorContains(t, err, "requires the annotations:read permission with the organization scope")
	})

	t.Run("unauthorized when no identity is present", func(t *testing.T) {
		ac := &fakeAccessClient{fn: func(authtypes.BatchCheckItem) bool { return true }}
		err := authorizeReadOrganizationAnnotations(t.Context(), ac, "default")
		require.Error(t, err)
		assert.True(t, apierrors.IsUnauthorized(err), "expected Unauthorized, got %v", err)
	})
}

func TestAuthzClientClosedRequest(t *testing.T) {
	ns := "default"
	dashUID := "dash-abc"
	ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), ns)
	items := []annotationv1beta1.Annotation{{
		ObjectMeta: metav1.ObjectMeta{Name: "dash-anno", Namespace: ns},
		Spec:       annotationv1beta1.AnnotationSpec{DashboardUID: &dashUID},
	}}

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()

	tests := []struct {
		name     string
		ctx      context.Context
		err      error
		wantCode int32
	}{
		{"grpc canceled", ctx, status.Error(codes.Canceled, "context canceled"), 499},
		{"wrapped grpc canceled", ctx, fmt.Errorf("wrap: %w", status.Error(codes.Canceled, "context canceled")), 499},
		{"context canceled", ctx, context.Canceled, 499},
		// The folder resolver detaches with context.WithoutCancel, so its work outlives
		// the caller and a canceled request context must not relabel a real failure.
		{"canceled request context does not mask a real error", canceledCtx, errors.New("boom"), 500},
		{"grpc unavailable stays 500", ctx, status.Error(codes.Unavailable, "down"), 500},
		{"plain error stays 500", ctx, errors.New("boom"), 500},
	}
	// Authz returns plain wrapped errors; toAPIError assigns the status, as it does for
	// every error reaching the adapter and the custom routes.
	for _, tt := range tests {
		t.Run("batch check "+tt.name, func(t *testing.T) {
			client := &fakeAccessClient{err: tt.err}
			_, err := canAccessAnnotations(tt.ctx, testTracer, client, newFakeFolderResolver(map[string]string{dashUID: "f"}), ns, items, utils.VerbList)
			requireStatusCode(t, toAPIError(err, ""), tt.wantCode)
		})
		t.Run("org check "+tt.name, func(t *testing.T) {
			client := &fakeAccessClient{err: tt.err}
			err := authorizeReadOrganizationAnnotations(identity.WithServiceIdentityContext(tt.ctx, 1), client, ns)
			requireStatusCode(t, toAPIError(err, ""), tt.wantCode)
		})
		t.Run("folder resolve "+tt.name, func(t *testing.T) {
			resolver := newFakeFolderResolver(nil)
			resolver.err = tt.err
			client := &fakeAccessClient{fn: func(authtypes.BatchCheckItem) bool { return true }}
			_, err := canAccessAnnotations(tt.ctx, testTracer, client, resolver, ns, items, utils.VerbList)
			requireStatusCode(t, toAPIError(err, ""), tt.wantCode)
		})
	}
}

func requireStatusCode(t *testing.T, err error, want int32) {
	t.Helper()
	var apiStatus apierrors.APIStatus
	require.ErrorAs(t, err, &apiStatus)
	assert.Equal(t, want, apiStatus.Status().Code)
}
