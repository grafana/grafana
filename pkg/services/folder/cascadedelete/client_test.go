package cascadedelete

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	authnlib "github.com/grafana/authlib/authn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	grpccodes "google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	clientrest "k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	dashv2beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2beta1"
	foldersv1 "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	pending "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

func TestPendingClientCaptureAndRemove(t *testing.T) {
	p := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "folder.grafana.app/v1alpha1", "kind": "PendingFolderDeletion",
		"metadata": map[string]any{"name": "reports-folder-uid", "namespace": testNamespace, "uid": "entry-uid", "resourceVersion": "7"},
		"spec":     map[string]any{"folderName": "reports", "folderUID": "folder-uid"},
	}}
	fake := newFake(p)
	client := NewPendingClient(fake)
	ctx := t.Context()
	page, err := client.List(ctx, "", "")
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	entry := &page.Items[0]
	original := entry.DeepCopy()
	stamp := metav1.Date(2026, 11, 11, 13, 0, 0, 123456789, time.FixedZone("UTC+1", 3600))
	require.NoError(t, client.Capture(ctx, entry, stamp))
	require.Equal(t, original, entry)
	u, err := fake.Resource(pendingGVR).Namespace(testNamespace).Get(ctx, "reports-folder-uid", metav1.GetOptions{})
	require.NoError(t, err)
	value, _, err := unstructured.NestedString(u.Object, "spec", "deletionTimestamp")
	require.NoError(t, err)
	require.Equal(t, "2026-11-11T12:00:00.123456789Z", value)
	require.Equal(t, "7", u.GetResourceVersion())
	require.Equal(t, testNamespace, u.GetNamespace())
	captured, err := client.Get(ctx, testNamespace, "reports-folder-uid")
	require.NoError(t, err)
	fake.ClearActions()
	require.NoError(t, client.Capture(ctx, captured, metav1.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)))
	require.Empty(t, fake.Actions())
	require.Equal(t, value, *captured.Spec.DeletionTimestamp)
	fake.PrependReactor("delete", "pendingfolderdeletions", func(action k8stesting.Action) (bool, runtime.Object, error) {
		opts := action.(k8stesting.DeleteAction).GetDeleteOptions()
		require.NotNil(t, opts.Preconditions)
		require.Equal(t, types.UID("entry-uid"), *opts.Preconditions.UID)
		require.Equal(t, "7", *opts.Preconditions.ResourceVersion)
		return false, nil, nil
	})
	require.NoError(t, client.Remove(ctx, entry))
	_, err = fake.Resource(pendingGVR).Namespace(testNamespace).Get(ctx, "reports-folder-uid", metav1.GetOptions{})
	require.True(t, apierrors.IsNotFound(err))
}

func TestPendingClientListOptions(t *testing.T) {
	for _, namespace := range []string{"", testNamespace} {
		t.Run("namespace="+namespace, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path := "/apis/folder.grafana.app/v1alpha1"
				if namespace != "" {
					path += "/namespaces/" + namespace
				}
				assert.Equal(t, path+"/pendingfolderdeletions", r.URL.Path)
				assert.Equal(t, "100", r.URL.Query().Get("limit"))
				assert.Equal(t, "previous-page", r.URL.Query().Get("continue"))
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"apiVersion":"folder.grafana.app/v1alpha1","kind":"PendingFolderDeletionList","metadata":{"continue":"next-page"},"items":[]}`))
			}))
			defer server.Close()
			dyn, err := dynamic.NewForConfig(&clientrest.Config{Host: server.URL})
			require.NoError(t, err)
			page, err := NewPendingClient(dyn).List(t.Context(), namespace, "previous-page")
			require.NoError(t, err)
			require.Equal(t, "next-page", page.Continue)
		})
	}
}

func TestPendingClientRemoveRequiresPreconditions(t *testing.T) {
	for _, metadata := range []metav1.ObjectMeta{
		{Name: "reports-folder-uid", ResourceVersion: "7"},
		{Name: "reports-folder-uid", UID: "entry-uid"},
	} {
		fake := newFake()
		err := NewPendingClient(fake).Remove(t.Context(), &pending.PendingFolderDeletion{ObjectMeta: metadata, Spec: pending.PendingFolderDeletionSpec{FolderName: "reports", FolderUID: "folder-uid"}})
		require.ErrorContains(t, err, "without UID and resource version")
		require.Empty(t, fake.Actions())
	}
}

func TestPendingClientPropagatesAPIErrors(t *testing.T) {
	for _, verb := range []string{"get", "list", "update", "delete"} {
		t.Run(verb, func(t *testing.T) {
			fake := newFake()
			want := apierrors.NewConflict(pendingGVR.GroupResource(), "reports-folder-uid", errors.New("changed"))
			fake.PrependReactor(verb, "pendingfolderdeletions", func(k8stesting.Action) (bool, runtime.Object, error) {
				return true, nil, want
			})
			client := NewPendingClient(fake)
			entry := &pending.PendingFolderDeletion{ObjectMeta: metav1.ObjectMeta{Name: "reports-folder-uid", Namespace: testNamespace, UID: "entry-uid", ResourceVersion: "7"}, Spec: pending.PendingFolderDeletionSpec{FolderName: "reports", FolderUID: "folder-uid"}}
			var err error
			switch verb {
			case "get":
				_, err = client.Get(t.Context(), testNamespace, entry.Name)
			case "list":
				_, err = client.List(t.Context(), testNamespace, "")
			case "update":
				err = client.Capture(t.Context(), entry, metav1.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC))
			case "delete":
				err = client.Remove(t.Context(), entry)
			}
			require.Same(t, want, err)
		})
	}
}

func newFake(objs ...runtime.Object) *dynamicfake.FakeDynamicClient {
	return dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		folderGVR: "FolderList",
		{Group: "folder.grafana.app", Version: "v1alpha1", Resource: "pendingfolderdeletions"}: "PendingFolderDeletionList",
		dashboardGVR: "DashboardList",
	}, objs...)
}

// testParent is the folder the child objects below live in.
const testParent = "a"

func childObject(gvk schema.GroupVersionKind, name string, terminating bool, finalizers ...string) *unstructured.Unstructured {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(gvk)
	u.SetNamespace(testNamespace)
	u.SetName(name)
	u.SetUID(types.UID(name + "-uid"))
	u.SetResourceVersion("7")
	u.SetAnnotations(map[string]string{utils.AnnoKeyFolder: testParent})
	u.SetFinalizers(finalizers)
	if terminating {
		ts := metav1.Now()
		u.SetDeletionTimestamp(&ts)
	}
	return u
}

func unstructuredFolder(name string, terminating bool, finalizers ...string) *unstructured.Unstructured {
	return childObject(foldersv1.FolderResourceInfo.GroupVersionKind(), name, terminating, finalizers...)
}

func unstructuredDashboard(name string, terminating bool, finalizers ...string) *unstructured.Unstructured {
	return childObject(dashv1.DashboardResourceInfo.GroupVersionKind(), name, terminating, finalizers...)
}

func unstructuredPanel(name string, terminating bool, finalizers ...string) *unstructured.Unstructured {
	return childObject(dashv0.LibraryPanelResourceInfo.GroupVersionKind(), name, terminating, finalizers...)
}

func unstructuredVariable(name string, terminating bool, finalizers ...string) *unstructured.Unstructured {
	return childObject(dashv2beta1.VariableResourceInfo.GroupVersionKind(), name, terminating, finalizers...)
}

func moved(u *unstructured.Unstructured) *unstructured.Unstructured {
	u.SetAnnotations(map[string]string{utils.AnnoKeyFolder: "elsewhere"})
	return u
}

func deleteActions(dyn *dynamicfake.FakeDynamicClient) []k8stesting.DeleteActionImpl {
	var out []k8stesting.DeleteActionImpl
	for _, a := range dyn.Actions() {
		if d, ok := a.(k8stesting.DeleteActionImpl); ok {
			out = append(out, d)
		}
	}
	return out
}

func deleteChild(t *testing.T, dyn *dynamicfake.FakeDynamicClient, kind ChildKind, name string) (DeleteOutcome, error) {
	t.Helper()
	return NewDynamicClients(dyn).Delete(t.Context(), testNamespace, testParent, Child{Kind: kind, Name: name})
}

func TestDynamicClients_Delete(t *testing.T) {
	for _, tc := range []struct {
		kind ChildKind
		gvr  schema.GroupVersionResource
		obj  func(name string, terminating bool, finalizers ...string) *unstructured.Unstructured
		// plain is the outcome of deleting a child without finalizers. The folders API stamps the
		// finalizer on a subfolder, so it only goes terminating.
		plain DeleteOutcome
	}{
		{kind: ChildDashboard, gvr: dashboardGVR, obj: unstructuredDashboard, plain: DeleteOutcomeDeleted},
		{kind: ChildLibraryPanel, gvr: libraryPanelGVR, obj: unstructuredPanel, plain: DeleteOutcomeDeleted},
		{kind: ChildVariable, gvr: variableGVR, obj: unstructuredVariable, plain: DeleteOutcomeDeleted},
		{kind: ChildFolder, gvr: folderGVR, obj: unstructuredFolder, plain: DeleteOutcomePending},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			t.Run("force-deletes with uid and resourceVersion preconditions", func(t *testing.T) {
				dyn := newFake(tc.obj("c", false))
				outcome, err := deleteChild(t, dyn, tc.kind, "c")
				require.NoError(t, err)
				require.Equal(t, tc.plain, outcome)

				dels := deleteActions(dyn)
				require.Len(t, dels, 1)
				require.Equal(t, tc.gvr, dels[0].GetResource())
				pre := dels[0].DeleteOptions.Preconditions
				require.Equal(t, types.UID("c-uid"), *pre.UID)
				require.Equal(t, "7", *pre.ResourceVersion)
				require.NotNil(t, dels[0].DeleteOptions.GracePeriodSeconds)
				require.Equal(t, int64(0), *dels[0].DeleteOptions.GracePeriodSeconds)
			})
			t.Run("held by finalizers is pending", func(t *testing.T) {
				dyn := newFake(tc.obj("c", false, otherFinalizer))
				outcome, err := deleteChild(t, dyn, tc.kind, "c")
				require.NoError(t, err)
				require.Equal(t, DeleteOutcomePending, outcome)
				require.Len(t, deleteActions(dyn), 1)
			})
			t.Run("terminating is skipped", func(t *testing.T) {
				dyn := newFake(tc.obj("c", true, otherFinalizer))
				outcome, err := deleteChild(t, dyn, tc.kind, "c")
				require.NoError(t, err)
				require.Equal(t, DeleteOutcomeTerminating, outcome)
				require.Empty(t, deleteActions(dyn))
			})
			t.Run("moved to another folder is not deleted", func(t *testing.T) {
				// A stale search hit must not delete the child from the folder it moved to.
				dyn := newFake(moved(tc.obj("c", false)))
				outcome, err := deleteChild(t, dyn, tc.kind, "c")
				require.NoError(t, err)
				require.Equal(t, DeleteOutcomeGone, outcome)
				require.Empty(t, deleteActions(dyn))
			})
			t.Run("missing is gone", func(t *testing.T) {
				outcome, err := deleteChild(t, newFake(), tc.kind, "c")
				require.NoError(t, err)
				require.Equal(t, DeleteOutcomeGone, outcome)
			})
			t.Run("delete error is returned", func(t *testing.T) {
				dyn := newFake(tc.obj("c", false))
				dyn.PrependReactor("delete", tc.gvr.Resource, func(k8stesting.Action) (bool, runtime.Object, error) {
					return true, nil, apierrors.NewConflict(tc.gvr.GroupResource(), "c", errors.New("changed"))
				})
				_, err := deleteChild(t, dyn, tc.kind, "c")
				require.True(t, apierrors.IsConflict(err))
			})
		})
	}
}

func patchActions(dyn *dynamicfake.FakeDynamicClient) []k8stesting.PatchActionImpl {
	var out []k8stesting.PatchActionImpl
	for _, a := range dyn.Actions() {
		if p, ok := a.(k8stesting.PatchActionImpl); ok {
			out = append(out, p)
		}
	}
	return out
}

// ctxRecorder keeps the context of the last Get and Delete, which the dynamic fake drops.
type ctxRecorder struct {
	dynamic.Interface
	getCtx, deleteCtx context.Context
}

type recordingResource struct {
	dynamic.NamespaceableResourceInterface
	rec *ctxRecorder
}

type recordingNamespaced struct {
	dynamic.ResourceInterface
	rec *ctxRecorder
}

func (r *ctxRecorder) Resource(gvr schema.GroupVersionResource) dynamic.NamespaceableResourceInterface {
	return &recordingResource{NamespaceableResourceInterface: r.Interface.Resource(gvr), rec: r}
}

func (r *recordingResource) Namespace(ns string) dynamic.ResourceInterface {
	return &recordingNamespaced{ResourceInterface: r.NamespaceableResourceInterface.Namespace(ns), rec: r.rec}
}

func (r *recordingNamespaced) Get(ctx context.Context, name string, opts metav1.GetOptions, sub ...string) (*unstructured.Unstructured, error) {
	r.rec.getCtx = ctx
	return r.ResourceInterface.Get(ctx, name, opts, sub...)
}

func (r *recordingNamespaced) Delete(ctx context.Context, name string, opts metav1.DeleteOptions, sub ...string) error {
	r.rec.deleteCtx = ctx
	return r.ResourceInterface.Delete(ctx, name, opts, sub...)
}

func TestDynamicClients_DeleteActsAsTheRequester(t *testing.T) {
	subject := &authnlib.TokenExchangeSubject{Sub: "user:42", Identifier: "user-uid", Type: "user", Namespace: testNamespace}
	child := Child{Kind: ChildDashboard, Name: "d1"}

	t.Run("only the delete is made as the requester", func(t *testing.T) {
		rec := &ctxRecorder{Interface: newFake(unstructuredDashboard("d1", false))}
		ctx := withRequester(t.Context(), subject, (&taggingActAs{}).actAs)

		_, err := NewDynamicClients(rec).Delete(ctx, testNamespace, testParent, child)
		require.NoError(t, err)
		require.Equal(t, "user:42", actorOf(rec.deleteCtx))
		require.Empty(t, actorOf(rec.getCtx), "reading the child back stays the controller's own call")
	})

	t.Run("a failure to act as the requester leaves the child alone", func(t *testing.T) {
		dyn := newFake(unstructuredDashboard("d1", false))
		boom := errors.New("user not found")
		ctx := withRequester(t.Context(), subject, (&taggingActAs{err: boom}).actAs)

		_, err := NewDynamicClients(dyn).Delete(ctx, testNamespace, testParent, child)
		require.ErrorIs(t, err, boom)
		require.Empty(t, deleteActions(dyn))
	})

	t.Run("without a requester the delete is the service's own", func(t *testing.T) {
		rec := &ctxRecorder{Interface: newFake(unstructuredDashboard("d1", false))}

		_, err := NewDynamicClients(rec).Delete(t.Context(), testNamespace, testParent, child)
		require.NoError(t, err)
		require.Empty(t, actorOf(rec.deleteCtx))
	})
}

func TestDynamicClients_UpdateCascadeStatus(t *testing.T) {
	dyn := newFake(unstructuredFolder("a", true, foldersv1.CascadeDeleteFinalizer))
	dyn.PrependReactor("patch", "folders", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, unstructuredFolder("a", true), nil
	})
	c := NewDynamicClients(dyn)
	two, started := int64(2), int64(1000)

	require.NoError(t, c.UpdateCascadeStatus(t.Context(), testNamespace, "a", foldersv1.FolderCascadeDeleteStatus{
		State:     foldersv1.FolderCascadeDeleteStatusStateInProgress,
		Total:     &two,
		Remaining: &two,
		Started:   &started,
	}))

	patches := patchActions(dyn)
	require.Len(t, patches, 1)
	require.Equal(t, "status", patches[0].GetSubresource())
	require.Equal(t, types.MergePatchType, patches[0].GetPatchType())
	require.JSONEq(t, `{"status":{"cascadeDelete":{
		"state":"InProgress","total":2,"remaining":2,"started":1000,"errors":null,"finished":null
	}}}`, string(patches[0].GetPatch()))
}

func TestDynamicClients_RemoveFinalizer(t *testing.T) {
	t.Run("removes only ours", func(t *testing.T) {
		dyn := newFake(unstructuredFolder("a", true, otherFinalizer, foldersv1.CascadeDeleteFinalizer))
		c := NewDynamicClients(dyn)

		require.NoError(t, c.RemoveFinalizer(t.Context(), testNamespace, "a", []string{otherFinalizer, foldersv1.CascadeDeleteFinalizer}))

		patches := patchActions(dyn)
		require.Len(t, patches, 1)
		require.Equal(t, types.JSONPatchType, patches[0].GetPatchType())
		require.Empty(t, patches[0].GetSubresource())
		var ops []map[string]any
		require.NoError(t, json.Unmarshal(patches[0].GetPatch(), &ops))
		require.Equal(t, []map[string]any{
			{"op": "test", "path": "/metadata/finalizers/1", "value": foldersv1.CascadeDeleteFinalizer},
			{"op": "remove", "path": "/metadata/finalizers/1"},
		}, ops)

		got, err := dyn.Resource(folderGVR).Namespace(testNamespace).Get(t.Context(), "a", metav1.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, []string{otherFinalizer}, got.GetFinalizers())
	})
	t.Run("stale finalizer list fails instead of removing another entry", func(t *testing.T) {
		dyn := newFake(unstructuredFolder("a", true, otherFinalizer))
		err := NewDynamicClients(dyn).RemoveFinalizer(t.Context(), testNamespace, "a", []string{foldersv1.CascadeDeleteFinalizer})
		require.Error(t, err)
		got, getErr := dyn.Resource(folderGVR).Namespace(testNamespace).Get(t.Context(), "a", metav1.GetOptions{})
		require.NoError(t, getErr)
		require.Equal(t, []string{otherFinalizer}, got.GetFinalizers())
	})
	t.Run("no-op without our finalizer", func(t *testing.T) {
		dyn := newFake(unstructuredFolder("a", true, otherFinalizer))
		require.NoError(t, NewDynamicClients(dyn).RemoveFinalizer(t.Context(), testNamespace, "a", []string{otherFinalizer}))
		require.Empty(t, patchActions(dyn))
	})
	t.Run("already gone", func(t *testing.T) {
		dyn := newFake()
		require.NoError(t, NewDynamicClients(dyn).RemoveFinalizer(t.Context(), testNamespace, "a", []string{foldersv1.CascadeDeleteFinalizer}))
	})
}

// pagedSearcher serves names per resource in pages, honoring offset/limit.
type pagedSearcher struct {
	resourcepb.ResourceIndexClient
	byResource map[string][]string
	err        error
	// format overrides the result format the server reports; FIELD_VALUES when unset.
	format   resourcepb.ResourceSearchRequest_ResultFormat
	requests []*resourcepb.ResourceSearchRequest
}

func (s *pagedSearcher) Search(_ context.Context, req *resourcepb.ResourceSearchRequest, _ ...grpc.CallOption) (*resourcepb.ResourceSearchResponse, error) {
	s.requests = append(s.requests, req)
	if s.err != nil {
		return nil, s.err
	}
	names := s.byResource[req.Options.Key.Resource]
	total := int64(len(names))
	start := min(req.Offset, total)
	end := min(start+req.Limit, total)
	rows := make([]*resourcepb.ResourceSearchRow, 0, end-start)
	for _, n := range names[start:end] {
		rows = append(rows, &resourcepb.ResourceSearchRow{Key: &resourcepb.ResourceKey{Name: n}})
	}
	format := s.format
	if format == resourcepb.ResourceSearchRequest_UNSPECIFIED {
		format = resourcepb.ResourceSearchRequest_FIELD_VALUES
	}
	return &resourcepb.ResourceSearchResponse{ResultFormat: format, Rows: rows, TotalHits: total}, nil
}

func TestSearchChildLister(t *testing.T) {
	s := &pagedSearcher{byResource: map[string][]string{
		folderGVR.Resource:    {"f1", "f2", "f3"},
		dashboardGVR.Resource: {"d1", "d2"},
	}}
	l := NewSearchChildLister(s)
	ctx := t.Context()

	page, total, err := l.ListChildren(ctx, testNamespace, "parent", ChildFolder, 0, 2)
	require.NoError(t, err)
	require.Equal(t, []Child{{ChildFolder, "f1"}, {ChildFolder, "f2"}}, page)
	require.Equal(t, int64(3), total)

	page, total, err = l.ListChildren(ctx, testNamespace, "parent", ChildFolder, 2, 2)
	require.NoError(t, err)
	require.Equal(t, []Child{{ChildFolder, "f3"}}, page)
	require.Equal(t, int64(3), total)

	page, total, err = l.ListChildren(ctx, testNamespace, "parent", ChildDashboard, 0, 100)
	require.NoError(t, err)
	require.Equal(t, []Child{{ChildDashboard, "d1"}, {ChildDashboard, "d2"}}, page)
	require.Equal(t, int64(2), total)

	require.Len(t, s.requests, 3)
	for _, req := range s.requests {
		require.Equal(t, testNamespace, req.Options.Key.Namespace)
		require.Len(t, req.Options.Fields, 1)
		require.Equal(t, resource.SEARCH_FIELD_FOLDER, req.Options.Fields[0].Key)
		require.Equal(t, []string{"parent"}, req.Options.Fields[0].Values)
	}
	require.Equal(t, folderGVR.Resource, s.requests[1].Options.Key.Resource)
	require.Equal(t, int64(2), s.requests[1].Offset)
	require.Equal(t, int64(2), s.requests[1].Limit)
	require.Equal(t, dashboardGVR.Resource, s.requests[2].Options.Key.Resource)
}

func TestSearchChildLister_Error(t *testing.T) {
	_, _, err := NewSearchChildLister(&pagedSearcher{err: errors.New("index down")}).ListChildren(t.Context(), testNamespace, "parent", ChildFolder, 0, 10)
	require.ErrorContains(t, err, "index down")
}

func TestSearchChildLister_StatusError(t *testing.T) {
	result := &resourcepb.ErrorResult{
		Code:    503,
		Reason:  string(metav1.StatusReasonServiceUnavailable),
		Message: "index unavailable",
		Details: &resourcepb.ErrorDetails{RetryAfterSeconds: 7},
	}
	st, err := grpcstatus.New(grpccodes.Unavailable, result.Message).WithDetails(result)
	require.NoError(t, err)

	children, total, err := NewSearchChildLister(&pagedSearcher{err: st.Err()}).ListChildren(t.Context(), testNamespace, "parent", ChildDashboard, 0, 10)

	require.Nil(t, children)
	require.Zero(t, total)
	var apiStatus apierrors.APIStatus
	require.ErrorAs(t, err, &apiStatus)
	require.Equal(t, metav1.Status{
		Status:  metav1.StatusFailure,
		Code:    503,
		Reason:  metav1.StatusReasonServiceUnavailable,
		Message: "index unavailable",
		Details: &metav1.StatusDetails{RetryAfterSeconds: 7},
	}, apiStatus.Status())
	require.ErrorContains(t, err, `search dashboards in folder "parent"`)
}

func TestSearchChildLister_RejectsUnexpectedResultFormat(t *testing.T) {
	// A response in another format must not read as an empty folder, which would release it.
	for _, format := range []resourcepb.ResourceSearchRequest_ResultFormat{
		resourcepb.ResourceSearchRequest_ResultFormat(99),
		resourcepb.ResourceSearchRequest_RESOURCE_TABLE,
	} {
		s := &pagedSearcher{byResource: map[string][]string{}, format: format}
		_, _, err := NewSearchChildLister(s).ListChildren(t.Context(), testNamespace, "parent", ChildDashboard, 0, 10)
		require.ErrorContains(t, err, "unexpected search result format")
	}
}

func TestDynamicClients_Get(t *testing.T) {
	dyn := newFake(unstructuredFolder("c", true, foldersv1.CascadeDeleteFinalizer))
	clients := NewDynamicClients(dyn)

	f, err := clients.Get(t.Context(), testNamespace, "c")
	require.NoError(t, err)
	require.Equal(t, "c", f.Name)
	require.Equal(t, testNamespace, f.Namespace)
	require.NotNil(t, f.DeletionTimestamp)
	require.Equal(t, []string{foldersv1.CascadeDeleteFinalizer}, f.Finalizers)
	require.Equal(t, testParent, f.Annotations[utils.AnnoKeyFolder])

	_, err = clients.Get(t.Context(), testNamespace, "missing")
	require.True(t, apierrors.IsNotFound(err), "got %v", err)
}
