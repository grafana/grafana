package folders

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	grpccodes "google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metainternalversion "k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	apitypes "k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/apimachinery/pkg/watch"
	apirequest "k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/logging"
	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	dashv2beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2beta1"
	foldersv1 "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	pending "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

type fakePendingStorage struct {
	grafanarest.Storage
	entry *pending.PendingFolderDeletion
}

func (s *fakePendingStorage) Create(ctx context.Context, obj runtime.Object, _ rest.ValidateObjectFunc, _ *metav1.CreateOptions) (runtime.Object, error) {
	if !identity.IsServiceIdentity(ctx) {
		return nil, errors.New("not internal")
	}
	if s.entry != nil {
		return nil, apierrors.NewAlreadyExists(pending.PendingFolderDeletionResourceInfo.GroupResource(), s.entry.Name)
	}
	s.entry = obj.(*pending.PendingFolderDeletion).DeepCopy()
	return s.entry, nil
}

func (s *fakePendingStorage) Get(_ context.Context, _ string, _ *metav1.GetOptions) (runtime.Object, error) {
	return s.entry, nil
}

type rolledBackPendingStorage struct {
	fakePendingStorage
	conflicts int
}

func (s *rolledBackPendingStorage) Create(ctx context.Context, obj runtime.Object, validation rest.ValidateObjectFunc, options *metav1.CreateOptions) (runtime.Object, error) {
	if s.conflicts > 0 {
		s.conflicts--
		entry := obj.(*pending.PendingFolderDeletion)
		entry.ResourceVersion = "rolled-back"
		return nil, apierrors.NewAlreadyExists(pending.PendingFolderDeletionResourceInfo.GroupResource(), entry.Name)
	}
	return s.fakePendingStorage.Create(ctx, obj, validation, options)
}

func (s *rolledBackPendingStorage) Get(ctx context.Context, name string, options *metav1.GetOptions) (runtime.Object, error) {
	if s.entry == nil {
		return nil, apierrors.NewNotFound(pending.PendingFolderDeletionResourceInfo.GroupResource(), name)
	}
	return s.fakePendingStorage.Get(ctx, name, options)
}

func TestPendingDeleteRecorderRolledBackBatch(t *testing.T) {
	for _, conflicts := range []int{1, 100} {
		t.Run(fmt.Sprint(conflicts), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store := &rolledBackPendingStorage{conflicts: conflicts}
				ctx := apirequest.WithNamespace(t.Context(), "default")
				f := &foldersv1.Folder{ObjectMeta: metav1.ObjectMeta{Name: "reports", UID: "uid-a"}}
				err := pendingRecorder(store)(ctx, f)
				if conflicts == 1 {
					require.NoError(t, err)
					require.Equal(t, "uid-a", store.entry.Spec.FolderUID)
					require.Empty(t, store.entry.ResourceVersion, "retry must use a fresh copy")
				} else {
					require.True(t, apierrors.IsServiceUnavailable(err), "unconfirmed intent must be retryable, not a folder 404: %v", err)
					require.Nil(t, store.entry)
				}
			})
		})
	}
}

func TestPendingDeleteRecorderIdempotent(t *testing.T) {
	store := &fakePendingStorage{}
	record := pendingRecorder(store)
	ctx := apirequest.WithNamespace(t.Context(), "default")
	f := &foldersv1.Folder{ObjectMeta: metav1.ObjectMeta{Name: "reports", UID: "CalculatedUID-AbC123"}}
	require.NoError(t, record(ctx, f))
	require.Equal(t, "default", store.entry.Namespace)
	require.Equal(t, "reports-CalculatedUID-AbC123", store.entry.Name)
	require.Equal(t, "reports", store.entry.Spec.FolderName)
	require.Equal(t, "CalculatedUID-AbC123", store.entry.Spec.FolderUID)
	require.Nil(t, store.entry.Spec.DeletionTimestamp)
	stamp := "2026-11-11T12:00:00Z"
	store.entry.Spec.DeletionTimestamp = &stamp
	require.NoError(t, record(ctx, f))
	require.Equal(t, &stamp, store.entry.Spec.DeletionTimestamp)
	store.entry.Spec.FolderName = "different"
	require.Error(t, record(ctx, f))
	store.entry.Spec.FolderName = f.Name
	store.entry.Spec.FolderUID = "different"
	require.Error(t, record(ctx, f))
}

func TestPendingDeleteRecorderCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &rolledBackPendingStorage{conflicts: 100}
		ctx, cancel := context.WithCancel(apirequest.WithNamespace(t.Context(), "default"))
		result := make(chan error, 1)
		go func() {
			result <- pendingRecorder(store)(ctx, &foldersv1.Folder{ObjectMeta: metav1.ObjectMeta{Name: "reports", UID: "uid-a"}})
		}()
		synctest.Wait()
		cancel()
		require.ErrorIs(t, <-result, context.Canceled)
		require.Nil(t, store.entry)
	})
}

func TestPendingDeleteAuthorizesOriginalCaller(t *testing.T) {
	user := &identity.StaticRequester{}
	ctx := identity.WithRequester(apirequest.WithNamespace(t.Context(), "default"), user)
	for _, allowed := range []bool{false, true} {
		t.Run(fmt.Sprint(allowed), func(t *testing.T) {
			store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"reports": {ObjectMeta: metav1.ObjectMeta{Name: "reports", Namespace: "default", UID: "uid-a", Annotations: map[string]string{utils.AnnoKeyFolder: "parent"}}}}}
			pending := &fakePendingStorage{}
			access := &recordingAccessClient{allow: func(req authlib.CheckRequest, parent string) bool {
				require.Nil(t, pending.entry)
				require.Equal(t, "parent", parent)
				require.Equal(t, authlib.CheckRequest{Namespace: "default", Group: "folder.grafana.app", Resource: "folders", Name: "reports", Verb: utils.VerbDelete}, req)
				return allowed
			}}
			wrapped := newPendingDeleteStorage(store, pending, func(context.Context) bool { return true }, access)
			_, _, err := wrapped.Delete(ctx, "reports", func(ctx context.Context, _ runtime.Object) error {
				caller, err := identity.GetRequester(ctx)
				require.NoError(t, err)
				require.Same(t, user, caller)
				return nil
			}, nil)
			require.Len(t, access.checks, 1)
			require.Same(t, user, access.users[0])
			if allowed {
				require.NoError(t, err)
				require.NotNil(t, pending.entry)
			} else {
				require.True(t, apierrors.IsForbidden(err))
				require.Nil(t, pending.entry)
				require.Empty(t, store.deleted)
			}
		})
	}
}

func allowPendingDelete(context.Context, *foldersv1.Folder) error { return nil }

type deadlineDeleteStorage struct {
	*fakeFolderStorage
	delete func(context.Context) (runtime.Object, bool, error)
}

func (s deadlineDeleteStorage) Delete(ctx context.Context, _ string, _ rest.ValidateObjectFunc, _ *metav1.DeleteOptions) (runtime.Object, bool, error) {
	return s.delete(ctx)
}

func withoutRealTimeErrorBackoff(t *testing.T) {
	t.Helper()
	// The Kubernetes late-request logger's global backoff uses a real clock.
	// Keep it out of synctest; all bubble goroutines finish before restoration.
	handlers := utilruntime.ErrorHandlers
	utilruntime.ErrorHandlers = nil
	t.Cleanup(func() { utilruntime.ErrorHandlers = handlers })
}

func TestPendingDeleteDeadline(t *testing.T) {
	withoutRealTimeErrorBackoff(t)
	for _, tc := range []struct {
		name          string
		callerTimeout time.Duration
		cancelCaller  bool
		cooperative   bool
	}{
		{name: "uncooperative storage"},
		{name: "cooperative storage", cooperative: true},
		{name: "earlier caller deadline", callerTimeout: 10 * time.Second},
		{name: "caller cancellation", cancelCaller: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				release := make(chan struct{})
				defer close(release)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tc.callerTimeout > 0 {
					var stop context.CancelFunc
					ctx, stop = context.WithTimeout(ctx, tc.callerTimeout)
					defer stop()
				}
				store := deadlineDeleteStorage{
					fakeFolderStorage: &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"reports": {ObjectMeta: metav1.ObjectMeta{Name: "reports", UID: "a"}}}},
					delete: func(ctx context.Context) (runtime.Object, bool, error) {
						if tc.cooperative {
							<-ctx.Done()
							return nil, false, ctx.Err()
						}
						<-release
						return nil, true, nil
					},
				}
				pending := &fakePendingStorage{}
				wrapped := &pendingDeleteStorage{Storage: store, authorize: allowPendingDelete, enabled: func(context.Context) bool { return true }, record: pendingRecorder(pending)}
				result := make(chan error, 1)
				go func() {
					_, _, err := wrapped.Delete(apirequest.WithNamespace(ctx, "default"), "reports", nil, nil)
					result <- err
				}()
				synctest.Wait()
				if tc.cancelCaller {
					cancel()
				} else if tc.callerTimeout > 0 {
					<-time.After(tc.callerTimeout)
				} else {
					<-time.After(time.Minute)
				}
				synctest.Wait()
				select {
				case err := <-result:
					require.True(t, apierrors.IsTimeout(err), "expected caller-visible timeout, got %v", err)
				default:
					t.Fatal("delete still waiting on storage after its deadline")
				}
				require.NotNil(t, pending.entry, "timeout must retain durable intent")
			})
		})
	}
}

func TestPendingDeleteDeadlineStartsAfterRecordingAndPreservesResult(t *testing.T) {
	withoutRealTimeErrorBackoff(t)
	storageErr := errors.New("delete failed")
	for _, tc := range []struct {
		name         string
		deleted      bool
		err          error
		cancelCaller bool
		statusObject bool
		panicStorage bool
	}{
		{name: "deleted", deleted: true},
		{name: "failure status object preserves original tuple", deleted: true, statusObject: true},
		{name: "storage panic propagates", panicStorage: true},
		{name: "not deleted"},
		{name: "error with deleted", deleted: true, err: storageErr},
		{name: "error without deleted", err: storageErr},
		{name: "cancellation wins over success", deleted: true, cancelCaller: true},
		{name: "cancellation wins over unrelated error", deleted: true, err: storageErr, cancelCaller: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				want := &foldersv1.Folder{ObjectMeta: metav1.ObjectMeta{Name: "reports", UID: "a"}}
				var result runtime.Object = want
				if tc.statusObject {
					result = &metav1.Status{Status: metav1.StatusFailure, Reason: metav1.StatusReasonConflict, Code: http.StatusConflict}
				}
				store := deadlineDeleteStorage{
					fakeFolderStorage: &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"reports": want}},
					delete: func(ctx context.Context) (runtime.Object, bool, error) {
						deadline, ok := ctx.Deadline()
						assert.True(t, ok)
						assert.Equal(t, time.Minute, time.Until(deadline))
						if tc.cancelCaller {
							// Cancel before publishing the storage result so either finisher
							// select outcome must yield the caller-visible timeout.
							cancel()
						}
						if tc.panicStorage {
							panic(http.ErrAbortHandler)
						}
						return result, tc.deleted, tc.err
					},
				}
				wrapped := &pendingDeleteStorage{Storage: store, authorize: allowPendingDelete, enabled: func(context.Context) bool { return true }, record: func(ctx context.Context, _ *foldersv1.Folder) error {
					_, bounded := ctx.Deadline()
					require.False(t, bounded)
					<-time.After(2 * time.Minute)
					return ctx.Err()
				}}
				if tc.panicStorage {
					require.PanicsWithValue(t, http.ErrAbortHandler, func() {
						_, _, _ = wrapped.Delete(ctx, "reports", nil, nil)
					})
					return
				}
				obj, deleted, err := wrapped.Delete(ctx, "reports", nil, nil)
				if tc.cancelCaller {
					require.True(t, apierrors.IsTimeout(err), "expected timeout instead of storage result, got %v", err)
					require.Nil(t, obj)
					require.False(t, deleted)
					return
				}
				require.Same(t, result, obj)
				require.Equal(t, tc.deleted, deleted)
				require.Equal(t, tc.err, err)
			})
		})
	}
}

func TestPendingDeleteRecordsBeforeStorage(t *testing.T) {
	for _, mode := range []string{"success", "failure", "dry run", "disabled"} {
		t.Run(mode, func(t *testing.T) {
			store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"reports": {ObjectMeta: metav1.ObjectMeta{Name: "reports", UID: "uid-a"}}}}
			calls := 0
			wrapped := &pendingDeleteStorage{Storage: store, authorize: allowPendingDelete, enabled: func(context.Context) bool { return mode != "disabled" }, record: func(_ context.Context, f *foldersv1.Folder) error {
				calls++
				require.Empty(t, store.deleted)
				require.Equal(t, apitypes.UID("uid-a"), f.UID)
				if mode == "failure" {
					return errors.New("pending store unavailable")
				}
				return nil
			}}
			opts := &metav1.DeleteOptions{}
			if mode == "dry run" {
				opts.DryRun = []string{metav1.DryRunAll}
			}
			_, _, err := wrapped.Delete(t.Context(), "reports", nil, opts)
			if mode == "failure" {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			if mode == "dry run" || mode == "disabled" {
				require.Zero(t, calls)
			} else {
				require.Equal(t, 1, calls)
			}
			if mode == "failure" || mode == "dry run" {
				require.Empty(t, store.deleted)
			} else {
				require.Equal(t, []string{"reports"}, store.deleted)
			}
		})
	}
}

func TestPendingDeleteValidationAndFailure(t *testing.T) {
	for _, mode := range []string{"validation", "precondition", "delete failure"} {
		t.Run(mode, func(t *testing.T) {
			store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"reports": {ObjectMeta: metav1.ObjectMeta{Name: "reports", UID: "uid-a"}}}}
			pending := &fakePendingStorage{}
			wrapped := &pendingDeleteStorage{Storage: store, authorize: allowPendingDelete, enabled: func(context.Context) bool { return true }, record: func(ctx context.Context, f *foldersv1.Folder) error {
				err := pendingRecorder(pending)(ctx, f)
				delete(store.existing, f.Name)
				return err
			}}
			opts := &metav1.DeleteOptions{}
			if mode == "precondition" {
				uid := apitypes.UID("wrong")
				opts.Preconditions = &metav1.Preconditions{UID: &uid}
			}
			_, _, err := wrapped.Delete(apirequest.WithNamespace(t.Context(), "default"), "reports", func(context.Context, runtime.Object) error {
				if mode == "validation" {
					return errors.New("validation failed")
				}
				return nil
			}, opts)
			require.Error(t, err)
			require.Empty(t, store.deleted)
			if mode == "delete failure" {
				require.True(t, apierrors.IsNotFound(err))
				require.NotNil(t, pending.entry, "delete failure must retain durable intent")
			} else {
				require.Nil(t, pending.entry)
			}
		})
	}
}

func TestPendingDeletePinsIdentity(t *testing.T) {
	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"reports": {ObjectMeta: metav1.ObjectMeta{Name: "reports", UID: "uid-a"}}}}
	wrapped := &pendingDeleteStorage{Storage: store, authorize: allowPendingDelete, enabled: func(context.Context) bool { return true }, record: func(context.Context, *foldersv1.Folder) error {
		store.existing["reports"] = &foldersv1.Folder{ObjectMeta: metav1.ObjectMeta{Name: "reports", UID: "uid-b"}}
		return nil
	}}
	opts := &metav1.DeleteOptions{}
	_, _, err := wrapped.Delete(t.Context(), "reports", nil, opts)
	require.True(t, apierrors.IsConflict(err))
	require.Empty(t, store.deleted)
	require.Nil(t, opts.Preconditions)
}

// newDashboardCascade wires a cascade storage to a fake dashboard apiserver client seeded with objs.
func newDashboardCascade(store grafanarest.Storage, searcher resourcepb.ResourceIndexClient, objs ...runtime.Object) (*cascadeDeleteStorage, *dynamicfake.FakeDynamicClient) {
	gvr := dashv1.DashboardResourceInfo.GroupVersionResource()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{gvr: "DashboardList"}, objs...)
	s := &cascadeDeleteStorage{Storage: store, searcher: searcher, dashboardClient: func(context.Context) (*dynamic.NamespaceableResourceInterface, error) {
		c := dyn.Resource(gvr)
		return &c, nil
	}, variableClient: nilVariableClient}
	return s, dyn
}

func newVariableCascade(store grafanarest.Storage, searcher resourcepb.ResourceIndexClient, objs ...runtime.Object) (*cascadeDeleteStorage, *dynamicfake.FakeDynamicClient) {
	gvr := dashv2beta1.VariableResourceInfo.GroupVersionResource()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{gvr: "VariableList"}, objs...)
	s := &cascadeDeleteStorage{Storage: store, searcher: searcher, variableClient: func(context.Context) (*dynamic.NamespaceableResourceInterface, error) {
		c := dyn.Resource(gvr)
		return &c, nil
	}, dashboardClient: nilDashboardClient}
	return s, dyn
}

func newNotebookCascade(store grafanarest.Storage, searcher resourcepb.ResourceIndexClient, objs ...runtime.Object) (*cascadeDeleteStorage, *dynamicfake.FakeDynamicClient) {
	gvr := dashv2beta1.NotebookResourceInfo.GroupVersionResource()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{gvr: "NotebookList"}, objs...)
	s := &cascadeDeleteStorage{Storage: store, searcher: searcher, notebookClient: func(context.Context) (*dynamic.NamespaceableResourceInterface, error) {
		c := dyn.Resource(gvr)
		return &c, nil
	}, dashboardClient: nilDashboardClient, variableClient: nilVariableClient}
	return s, dyn
}

// newDashboardPreferencesCascade wires a cascade storage to a fake dashboard preferences apiserver
// client holding tiers in namespace default.
func newDashboardPreferencesCascade(t *testing.T, store grafanarest.Storage, searcher resourcepb.ResourceIndexClient, tiers ...string) (*cascadeDeleteStorage, *dynamicfake.FakeDynamicClient) {
	t.Helper()
	dyn := newDashboardPreferencesFake()
	seedDashboardPreferences(t, dyn, "default", tiers...)
	s := &cascadeDeleteStorage{Storage: store, searcher: searcher, dashboardClient: nilDashboardClient, variableClient: nilVariableClient,
		dashboardPreferencesClient: func(context.Context) (*dynamic.NamespaceableResourceInterface, error) {
			c := dyn.Resource(prefsGVR)
			return &c, nil
		}}
	return s, dyn
}

// fakeFolderStorage records folder deletes and label stamps; only Delete/Update are exercised.
type fakeFolderStorage struct {
	grafanarest.Storage
	existing map[string]*foldersv1.Folder
	deleted  []string
	stamped  []string
	updates  int
	getErr   map[string]error
	// userGetErr fails reads by name for callers other than the service identity, as an access check would.
	userGetErr map[string]error
	// deleteCalls lists every Delete call, whether or not it found the folder.
	deleteCalls []string
	// finalizersChangedOnUpdate lists folders whose finalizers an update changed.
	finalizersChangedOnUpdate []string
	// deletedOnUpdate lists folders the store deleted because an update emptied a terminating folder's finalizers.
	deletedOnUpdate []string
	// finalizersAtDelete records each folder's finalizers when it was deleted.
	finalizersAtDelete map[string][]string
	// beforeUpdate runs at the start of Update, to simulate a concurrent change.
	beforeUpdate func(name string)
	// beforeDelete runs at the start of Delete, to simulate a concurrent change.
	beforeDelete func()
	// failAfterUpdate fails an update by name after it is stored, as a write whose response is lost.
	failAfterUpdate map[string]error
	// unlisted keeps folders out of List, as a selector that does not match them would.
	unlisted map[string]bool
	// updateErr fails an update by name before the stored folder is read, so nothing is written.
	updateErr map[string]error
	// replayUpdate makes the next update of a folder run its transform a second time on what it just
	// stored, as the store's retry does when a write it stored is answered with a conflict.
	replayUpdate map[string]bool
	// beforeGet runs at the start of Get, to count reads.
	beforeGet     func(name string)
	deleteOptions *metav1.DeleteOptions
	// pageSize, when set, makes List page by name.
	pageSize  int
	listCalls []metainternalversion.ListOptions
}

func (f *fakeFolderStorage) List(_ context.Context, opts *metainternalversion.ListOptions) (runtime.Object, error) {
	if opts != nil {
		f.listCalls = append(f.listCalls, *opts.DeepCopy())
	}
	names := make([]string, 0, len(f.existing))
	for name := range f.existing {
		if !f.unlisted[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	size := f.pageSize
	if opts != nil && opts.Limit > 0 && (size == 0 || int(opts.Limit) < size) {
		size = int(opts.Limit)
	}
	start := 0
	if opts != nil && opts.Continue != "" {
		start, _ = strconv.Atoi(opts.Continue)
	}
	list := &foldersv1.FolderList{}
	for i := start; i < len(names); i++ {
		if size > 0 && i-start == size {
			list.Continue = strconv.Itoa(i)
			break
		}
		list.Items = append(list.Items, *f.existing[names[i]].DeepCopy())
	}
	return list, nil
}

func TestPendingDeleteCollectionRecordsEachFolder(t *testing.T) {
	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{
		"a": {ObjectMeta: metav1.ObjectMeta{Name: "a", UID: "uid-a", ResourceVersion: "1"}},
		"b": {ObjectMeta: metav1.ObjectMeta{Name: "b", UID: "uid-b", ResourceVersion: "2"}},
	}}
	inner := &watchableFolderStorage{fakeFolderStorage: store}
	var recorded []string
	wrapped := &pendingDeleteStorage{Storage: inner, authorize: allowPendingDelete, enabled: func(context.Context) bool { return true }, record: func(_ context.Context, f *foldersv1.Folder) error {
		require.NotContains(t, store.deleted, f.Name)
		recorded = append(recorded, f.Name)
		return nil
	}}
	_, err := (pendingCollectionDeleter{storage: wrapped, inner: inner}).DeleteCollection(t.Context(), nil, &metav1.DeleteOptions{}, nil)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"a", "b"}, recorded)
	require.ElementsMatch(t, recorded, store.deleted)
	require.False(t, inner.deletedCollection, "must not bypass per-folder intent recording")
}

type pagedFolderStorage struct {
	*watchableFolderStorage
	list func(*metainternalversion.ListOptions) (runtime.Object, error)
}

func (s *pagedFolderStorage) List(_ context.Context, options *metainternalversion.ListOptions) (runtime.Object, error) {
	return s.list(options)
}

func TestPendingDeleteCollectionPagination(t *testing.T) {
	for _, limit := range []int64{1, 0} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{
				"a": {ObjectMeta: metav1.ObjectMeta{Name: "a", UID: "uid-a", ResourceVersion: "1"}},
				"b": {ObjectMeta: metav1.ObjectMeta{Name: "b", UID: "uid-b", ResourceVersion: "2"}},
			}}
			remaining := int64(1)
			first := &foldersv1.FolderList{ListMeta: metav1.ListMeta{ResourceVersion: "10", Continue: "next", RemainingItemCount: &remaining}, Items: []foldersv1.Folder{*store.existing["a"].DeepCopy()}}
			second := &foldersv1.FolderList{ListMeta: metav1.ListMeta{ResourceVersion: "10"}, Items: []foldersv1.Folder{*store.existing["b"].DeepCopy()}}
			calls := 0
			inner := &pagedFolderStorage{watchableFolderStorage: &watchableFolderStorage{fakeFolderStorage: store}, list: func(options *metainternalversion.ListOptions) (runtime.Object, error) {
				calls++
				require.Equal(t, "team=ops", options.LabelSelector.String())
				require.Equal(t, "metadata.namespace=default", options.FieldSelector.String())
				if options.Continue == "" {
					require.Equal(t, "10", options.ResourceVersion)
					return first.DeepCopy(), nil
				}
				require.Equal(t, "next", options.Continue)
				require.Empty(t, options.ResourceVersion)
				require.Empty(t, options.ResourceVersionMatch)
				return second.DeepCopy(), nil
			}}
			wrapped := &pendingDeleteStorage{Storage: inner, authorize: allowPendingDelete, enabled: func(context.Context) bool { return true }, record: func(context.Context, *foldersv1.Folder) error { return nil }}
			options := &metainternalversion.ListOptions{Limit: limit, ResourceVersion: "10", ResourceVersionMatch: metav1.ResourceVersionMatchNotOlderThan,
				LabelSelector: labels.SelectorFromSet(labels.Set{"team": "ops"}), FieldSelector: fields.OneTermEqualSelector("metadata.namespace", "default")}
			deleter := pendingCollectionDeleter{storage: wrapped, inner: inner}
			originalOptions := options.DeepCopy()
			obj, err := deleter.DeleteCollection(t.Context(), nil, nil, options)
			require.NoError(t, err)
			result := obj.(*foldersv1.FolderList)
			require.Equal(t, first.ListMeta, result.ListMeta, "retain the original list metadata, as generic Store does")
			require.Equal(t, originalOptions, options, "do not mutate caller options")
			want := []string{"a", "b"}
			if limit > 0 {
				want = want[:1]
			}
			require.Equal(t, want, store.deleted)
			require.Equal(t, len(want), calls, "explicit limit must not fetch the next page")
			require.Len(t, result.Items, len(want))
			if limit > 0 {
				options.Continue, options.ResourceVersion, options.ResourceVersionMatch = result.Continue, "", ""
				_, err = deleter.DeleteCollection(t.Context(), nil, nil, options)
				require.NoError(t, err)
				require.Equal(t, []string{"a", "b"}, store.deleted, "returned continuation is usable")
			}
		})
	}
}

func TestPendingDeleteCollectionInterleavedUpdates(t *testing.T) {
	for _, tc := range []struct {
		name              string
		callerRV          bool
		updateAfterRecord bool
		replacement       bool
		wantConflict      bool
		wantIntent        bool
	}{
		{name: "same UID updated after list", wantIntent: true},
		{name: "caller RV updated after list", callerRV: true, wantConflict: true},
		{name: "caller RV updated after recording", callerRV: true, updateAfterRecord: true, wantConflict: true, wantIntent: true},
		{name: "replacement after list", replacement: true, wantConflict: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := ctxWithNamespace()
			store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{
				"a": {ObjectMeta: metav1.ObjectMeta{Name: "a", UID: "uid-a", ResourceVersion: "1"}},
			}}
			update := func() {
				obj, err := store.Get(ctx, "a", &metav1.GetOptions{})
				require.NoError(t, err)
				changed := obj.(*foldersv1.Folder).DeepCopy()
				changed.ResourceVersion = "2"
				if tc.replacement {
					changed.UID = "replacement-uid"
				}
				_, _, err = store.Update(ctx, "a", rest.DefaultUpdatedObjectInfo(changed), nil, nil, false, &metav1.UpdateOptions{})
				require.NoError(t, err)
			}
			inner := &pagedFolderStorage{watchableFolderStorage: &watchableFolderStorage{fakeFolderStorage: store}, list: func(options *metainternalversion.ListOptions) (runtime.Object, error) {
				page, err := store.List(ctx, options)
				require.NoError(t, err)
				if !tc.updateAfterRecord {
					update()
				}
				return page, nil
			}}
			intent := &fakePendingStorage{}
			wrapped := &pendingDeleteStorage{Storage: inner, authorize: allowPendingDelete, enabled: func(context.Context) bool { return true }, record: func(ctx context.Context, f *foldersv1.Folder) error {
				if err := pendingRecorder(intent)(ctx, f); err != nil {
					return err
				}
				if tc.updateAfterRecord {
					update()
				}
				return nil
			}}
			options := &metav1.DeleteOptions{}
			if tc.callerRV {
				rv := "1"
				options.Preconditions = &metav1.Preconditions{ResourceVersion: &rv}
			}
			originalOptions := options.DeepCopy()
			_, err := (pendingCollectionDeleter{storage: wrapped, inner: inner}).DeleteCollection(ctx, nil, options, &metainternalversion.ListOptions{Limit: 1})
			if tc.wantConflict {
				require.True(t, apierrors.IsConflict(err), "got %v", err)
				require.Empty(t, store.deleted)
				obj, getErr := store.Get(ctx, "a", &metav1.GetOptions{})
				require.NoError(t, getErr)
				current := obj.(*foldersv1.Folder)
				require.Equal(t, "2", current.ResourceVersion)
				uid := apitypes.UID("uid-a")
				if tc.replacement {
					uid = "replacement-uid"
				}
				require.Equal(t, uid, current.UID)
			} else {
				require.NoError(t, err)
				require.Equal(t, []string{"a"}, store.deleted)
				require.Empty(t, store.existing)
			}
			if tc.wantIntent {
				require.NotNil(t, intent.entry)
				require.Equal(t, "a-uid-a", intent.entry.Name)
				require.Equal(t, "a", intent.entry.Spec.FolderName)
				require.Equal(t, "uid-a", intent.entry.Spec.FolderUID)
			} else {
				require.Nil(t, intent.entry)
			}
			require.Equal(t, originalOptions, options, "caller preconditions must not be mutated")
		})
	}
}

func TestPendingDeleteOptionalInterfaces(t *testing.T) {
	plain := &fakeFolderStorage{}
	optional := &watchableFolderStorage{fakeFolderStorage: plain}
	for _, tc := range []struct {
		name  string
		store grafanarest.Storage
		want  bool
	}{{"plain", plain, false}, {"optional", optional, true}} {
		t.Run(tc.name, func(t *testing.T) {
			wrapped := newPendingDeleteStorage(tc.store, nil, func(context.Context) bool { return false }, nil)
			w, watchOK := wrapped.(rest.Watcher)
			c, collectionOK := wrapped.(rest.CollectionDeleter)
			require.Equal(t, tc.want, watchOK)
			require.Equal(t, tc.want, collectionOK)
			if tc.want {
				_, err := w.Watch(t.Context(), nil)
				require.NoError(t, err)
				_, err = c.DeleteCollection(t.Context(), nil, nil, nil)
				require.NoError(t, err)
				require.True(t, optional.watched)
				require.True(t, optional.deletedCollection)
			}
		})
	}
}

func (f *fakeFolderStorage) Get(ctx context.Context, name string, _ *metav1.GetOptions) (runtime.Object, error) {
	if f.beforeGet != nil {
		f.beforeGet(name)
	}
	if err := f.userGetErr[name]; err != nil && !identity.IsServiceIdentity(ctx) {
		return nil, err
	}
	if err := f.getErr[name]; err != nil {
		return nil, err
	}
	fol, ok := f.existing[name]
	if !ok {
		return nil, apierrors.NewNotFound(foldersv1.FolderResourceInfo.GroupResource(), name)
	}
	return fol, nil
}

func (f *fakeFolderStorage) Delete(ctx context.Context, name string, deleteValidation rest.ValidateObjectFunc, options *metav1.DeleteOptions) (runtime.Object, bool, error) {
	if f.beforeDelete != nil {
		f.beforeDelete()
	}
	f.deleteOptions = options
	f.deleteCalls = append(f.deleteCalls, name)
	fol, ok := f.existing[name]
	if !ok {
		return nil, false, apierrors.NewNotFound(foldersv1.FolderResourceInfo.GroupResource(), name)
	}
	if f.finalizersAtDelete == nil {
		f.finalizersAtDelete = map[string][]string{}
	}
	// Mirror the store: the delete strategy edits a folder that is not yet terminating, while delete
	// admission still sees the stored one.
	persisted := fol.DeepCopy()
	if persisted.DeletionTimestamp == nil {
		cascadeFinalizerDeleteStrategy{}.CheckGracefulDelete(ctx, persisted, options)
	}
	f.finalizersAtDelete[name] = persisted.Finalizers
	// Mirror genericregistry: run delete admission against the fetched object before removing it.
	if deleteValidation != nil {
		if err := deleteValidation(ctx, fol); err != nil {
			return nil, false, err
		}
	}
	// Mirror generic storage enforcing preconditions against the target object.
	if pre := options.Preconditions; pre != nil {
		if (pre.UID != nil && *pre.UID != fol.UID) || (pre.ResourceVersion != nil && *pre.ResourceVersion != fol.ResourceVersion) {
			return nil, false, apierrors.NewConflict(foldersv1.FolderResourceInfo.GroupResource(), name, errors.New("precondition failed"))
		}
	}
	if isDryRun(options.DryRun) {
		return fol, false, nil
	}
	// Mirror the store: a folder already terminating is held by its finalizers until they are released.
	if fol.DeletionTimestamp != nil && len(persisted.Finalizers) > 0 {
		return fol, false, nil
	}
	delete(f.existing, name)
	f.deleted = append(f.deleted, name)
	return fol, false, nil
}

func (f *fakeFolderStorage) Update(ctx context.Context, name string, objInfo rest.UpdatedObjectInfo, _ rest.ValidateObjectFunc, _ rest.ValidateObjectUpdateFunc, _ bool, options *metav1.UpdateOptions) (runtime.Object, bool, error) {
	if f.beforeUpdate != nil {
		f.beforeUpdate(name)
	}
	f.updates++
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if err := f.updateErr[name]; err != nil {
		return nil, false, err
	}
	fol, ok := f.existing[name]
	if !ok {
		return nil, false, apierrors.NewNotFound(foldersv1.FolderResourceInfo.GroupResource(), name)
	}
	obj, err := objInfo.UpdatedObject(ctx, fol)
	if err != nil {
		return nil, false, err
	}
	if f.replayUpdate[name] {
		delete(f.replayUpdate, name)
		stored := obj.(*foldersv1.Folder).DeepCopy()
		stored.ResourceVersion += "-stored" // the store bumps it, as a real write does
		f.existing[name] = stored
		if obj, err = objInfo.UpdatedObject(ctx, stored); err != nil {
			return nil, false, err
		}
	}
	updated := obj.(*foldersv1.Folder)
	if isDryRun(options.DryRun) {
		return updated, false, nil
	}
	// Mirror the store, which deletes a terminating folder once an update leaves it no finalizers.
	if fol.DeletionTimestamp != nil && len(updated.Finalizers) == 0 {
		delete(f.existing, name)
		f.deletedOnUpdate = append(f.deletedOnUpdate, name)
		return updated, false, nil
	}
	if !slices.Equal(fol.Finalizers, updated.Finalizers) {
		f.finalizersChangedOnUpdate = append(f.finalizersChangedOnUpdate, name)
	}
	f.existing[name] = updated
	if updated.Labels[utils.LabelKeyFolderTerminating] == utils.LabelValueFolderTerminating {
		f.stamped = append(f.stamped, name)
	}
	if err := f.failAfterUpdate[name]; err != nil {
		delete(f.failAfterUpdate, name)
		return nil, false, err
	}
	return updated, false, nil
}

func isDryRun(dryRun []string) bool {
	return len(dryRun) > 0
}

// watchableFolderStorage adds the optional Watcher/CollectionDeleter interfaces to the fake.
type watchableFolderStorage struct {
	*fakeFolderStorage
	watched              bool
	deletedCollection    bool
	collectionValidation rest.ValidateObjectFunc
}

func (w *watchableFolderStorage) Watch(context.Context, *metainternalversion.ListOptions) (watch.Interface, error) {
	w.watched = true
	return watch.NewEmptyWatch(), nil
}

func (w *watchableFolderStorage) DeleteCollection(_ context.Context, validation rest.ValidateObjectFunc, _ *metav1.DeleteOptions, _ *metainternalversion.ListOptions) (runtime.Object, error) {
	w.deletedCollection = true
	w.collectionValidation = validation
	return nil, nil
}

// fakeCascadeSearcher returns folder children and dashboards by folder UID, keyed off the request's
// resource and the folder field filter.
type fakeCascadeSearcher struct {
	resourcepb.ResourceIndexClient
	childrenByParent   map[string][]string
	dashboardsByFolder map[string][]string
	variablesByFolder  map[string][]string
	notebooksByFolder  map[string][]string
	// errByResource fails searches for a resource with a nil response, as a unified storage server does.
	errByResource map[string]error
	searchCtx     context.Context
	requests      []*resourcepb.ResourceSearchRequest
}

func (s *fakeCascadeSearcher) Search(ctx context.Context, req *resourcepb.ResourceSearchRequest, _ ...grpc.CallOption) (*resourcepb.ResourceSearchResponse, error) {
	s.searchCtx = ctx
	s.requests = append(s.requests, req)
	if err := s.errByResource[req.Options.Key.Resource]; err != nil {
		return nil, err
	}
	var names []string
	for _, uid := range folderFilterValues(req) {
		switch req.Options.Key.Resource {
		case foldersv1.FolderResourceInfo.GroupVersionResource().Resource:
			names = append(names, s.childrenByParent[uid]...)
		case dashv1.DashboardResourceInfo.GroupVersionResource().Resource:
			names = append(names, s.dashboardsByFolder[uid]...)
		case dashv2beta1.VariableResourceInfo.GroupVersionResource().Resource:
			names = append(names, s.variablesByFolder[uid]...)
		case dashv2beta1.NotebookResourceInfo.GroupVersionResource().Resource:
			names = append(names, s.notebooksByFolder[uid]...)
		}
	}
	rows := make([]*resourcepb.ResourceSearchRow, 0, len(names))
	for _, n := range names {
		rows = append(rows, &resourcepb.ResourceSearchRow{Key: &resourcepb.ResourceKey{Name: n}})
	}

	// Honor offset/limit so multi-page enumeration is exercised.
	total := int64(len(rows))
	start := min(req.Offset, total)
	end := total
	if req.Limit > 0 && start+req.Limit < end {
		end = start + req.Limit
	}
	return &resourcepb.ResourceSearchResponse{ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES, Rows: rows[start:end], TotalHits: total}, nil
}

func folderFilterValues(req *resourcepb.ResourceSearchRequest) []string {
	if req.Options == nil {
		return nil
	}
	for _, f := range req.Options.Fields {
		if f.Key == resource.SEARCH_FIELD_FOLDER {
			return f.Values
		}
	}
	return nil
}

// linkTree gives each folder the search lists under a parent that parent's annotation, as the stored
// folders behind a real index have. A folder that already names a parent keeps it.
func linkTree(store *fakeFolderStorage, childrenByParent map[string][]string) {
	for parent, children := range childrenByParent {
		for _, child := range children {
			f, ok := store.existing[child]
			if !ok || f.GetAnnotations()[utils.AnnoKeyFolder] != "" {
				continue
			}
			if f.Annotations == nil {
				f.Annotations = map[string]string{}
			}
			f.Annotations[utils.AnnoKeyFolder] = parent
		}
	}
}

func newFolder(name string) *foldersv1.Folder {
	f := &foldersv1.Folder{}
	f.Name = name
	return f
}

func unstructuredDashboard(namespace, name string) *unstructured.Unstructured {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(dashv1.DashboardResourceInfo.GroupVersionKind())
	u.SetNamespace(namespace)
	u.SetName(name)
	return u
}

func unstructuredVariable(namespace, name string) *unstructured.Unstructured {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(dashv2beta1.VariableResourceInfo.GroupVersionKind())
	u.SetNamespace(namespace)
	u.SetName(name)
	return u
}

// nilDashboardClient stands in for deployments where no dashboard apiserver client is configured.
func nilDashboardClient(context.Context) (*dynamic.NamespaceableResourceInterface, error) {
	return nil, nil
}

func nilVariableClient(context.Context) (*dynamic.NamespaceableResourceInterface, error) {
	return nil, nil
}

func ctxWithNamespace() context.Context {
	ctx := apirequest.WithNamespace(context.Background(), "default")
	// A requester is required now that Delete captures it before the cascade.
	return identity.WithRequester(ctx, &identity.StaticRequester{})
}

// forceDelete is the gracePeriodSeconds=0 opt-in required to cascade-delete a non-empty folder.
func forceDelete() *metav1.DeleteOptions {
	zero := int64(0)
	return &metav1.DeleteOptions{GracePeriodSeconds: &zero}
}

func TestCascadeDelete_PendingIntentAuthorizesOriginalCaller(t *testing.T) {
	for _, denied := range []string{"root", "child"} {
		t.Run(denied, func(t *testing.T) {
			setKubernetesFolderCascadeDeleteToggle(t, true)
			ctx := ctxWithNamespace()
			user, err := identity.GetRequester(ctx)
			require.NoError(t, err)
			store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{
				"root": {ObjectMeta: metav1.ObjectMeta{Name: "root", Namespace: "default", UID: "uid-root", Annotations: map[string]string{utils.AnnoKeyFolder: "parent"}}},
			}}
			searcher := &fakeCascadeSearcher{}
			if denied == "child" {
				store.existing["child"] = &foldersv1.Folder{ObjectMeta: metav1.ObjectMeta{Name: "child", Namespace: "default", UID: "uid-child", Annotations: map[string]string{utils.AnnoKeyFolder: "root"}}}
				searcher.childrenByParent = map[string][]string{"root": {"child"}}
			}
			pending := &fakePendingStorage{}
			access := &recordingAccessClient{}
			access.allow = func(req authlib.CheckRequest, _ string) bool {
				caller := access.users[len(access.users)-1]
				return identity.IsServiceIdentityAuth(caller) || req.Resource != "folders" || req.Verb != utils.VerbDelete || req.Name != denied
			}
			wrapped := newPendingDeleteStorage(store, pending, func(context.Context) bool { return true }, access)
			cascade, _ := newDashboardCascade(wrapped, searcher)
			cascade.accessClient = access

			_, _, err = cascade.Delete(ctx, "root", nil, forceDelete())
			require.True(t, apierrors.IsForbidden(err), "original caller lacks folder delete permission: %v", err)
			if denied == "root" {
				require.Nil(t, pending.entry, "denied root must not create privileged intent")
			} else {
				require.NotNil(t, pending.entry)
				require.Equal(t, "root", pending.entry.Spec.FolderName, "only the authorized root may have intent")
			}
			require.NotContains(t, store.stamped, denied, "authorization must precede cascade mutations")
			require.Empty(t, store.deleted)
			var deleteChecks int
			for i, check := range access.checks {
				require.Same(t, user, access.users[i])
				if check.req.Resource == "folders" && check.req.Verb == utils.VerbDelete && check.req.Name == denied {
					deleteChecks++
					require.Equal(t, denied, check.req.Name)
					parent := "parent"
					if denied == "child" {
						parent = "root"
					}
					require.Equal(t, parent, check.folder)
				}
			}
			require.Equal(t, 1, deleteChecks)
		})
	}
}

type interleavingFolderStorage struct {
	*fakeFolderStorage
	afterGet     func()
	beforeUpdate func(context.Context, rest.UpdatedObjectInfo) error
	afterUpdate  func()
}

func (s *interleavingFolderStorage) Get(ctx context.Context, name string, options *metav1.GetOptions) (runtime.Object, error) {
	obj, err := s.fakeFolderStorage.Get(ctx, name, options)
	if s.afterGet != nil {
		s.afterGet()
	}
	return obj, err
}

func (s *interleavingFolderStorage) Update(ctx context.Context, name string, info rest.UpdatedObjectInfo, createValidation rest.ValidateObjectFunc, updateValidation rest.ValidateObjectUpdateFunc, force bool, options *metav1.UpdateOptions) (runtime.Object, bool, error) {
	if s.beforeUpdate != nil {
		if err := s.beforeUpdate(ctx, info); err != nil {
			return nil, false, err
		}
	}
	obj, created, err := s.fakeFolderStorage.Update(ctx, name, info, createValidation, updateValidation, force, options)
	if err == nil && s.afterUpdate != nil {
		s.afterUpdate()
	}
	return obj, created, err
}

func TestCascadeDelete_RootPreconditionsSurvivePreparation(t *testing.T) {
	for _, precondition := range []string{"UID", "resourceVersion"} {
		t.Run(precondition, func(t *testing.T) {
			setKubernetesFolderCascadeDeleteToggle(t, true)
			original := newFolder("root")
			original.UID, original.ResourceVersion = "uid-a", "1"
			replacement := original.DeepCopy()
			replacement.UID, replacement.ResourceVersion = "uid-b", "2"
			base := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": original}}
			store := &interleavingFolderStorage{fakeFolderStorage: base}
			store.afterGet = func() { base.existing["root"] = replacement; store.afterGet = nil }
			pending := &fakePendingStorage{}
			wrapped := newPendingDeleteStorage(store, pending, func(context.Context) bool { return true }, &recordingAccessClient{})
			searcher := &fakeCascadeSearcher{}
			cascade, _ := newDashboardCascade(wrapped, searcher)
			contents := &recordingContentsDeleter{}
			cascade.contentsDeleter = contents
			options := forceDelete()
			options.Preconditions = &metav1.Preconditions{}
			if precondition == "UID" {
				options.Preconditions.UID = &original.UID
			} else {
				options.Preconditions.ResourceVersion = &original.ResourceVersion
			}
			_, _, err := cascade.Delete(ctxWithNamespace(), "root", nil, options)
			require.True(t, apierrors.IsConflict(err), "%v", err)
			require.Equal(t, replacement, base.existing["root"])
			require.Nil(t, pending.entry)
			require.Empty(t, base.stamped)
			require.Empty(t, base.deleted)
			require.Empty(t, contents.folders)
			require.Empty(t, searcher.requests)
		})
	}
}

func TestCascadeDelete_StampChecksPreparedIdentity(t *testing.T) {
	for _, target := range []string{"root", "child"} {
		for _, retry := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/retry=%t", target, retry), func(t *testing.T) {
				setKubernetesFolderCascadeDeleteToggle(t, true)
				base := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root"), "child": newFolder("child")}}
				base.existing["root"].UID, base.existing["child"].UID = "root-uid", "child-uid"
				original := base.existing[target]
				replacement := original.DeepCopy()
				replacement.UID = "replacement-uid"
				replacement.ResourceVersion = "replacement-version"
				searcher := &fakeCascadeSearcher{childrenByParent: map[string][]string{"root": {"child"}}}
				linkTree(base, searcher.childrenByParent)
				contents := &recordingContentsDeleter{}
				store := &interleavingFolderStorage{fakeFolderStorage: base}
				var recorded []string
				wrapped := &pendingDeleteStorage{Storage: store, authorize: allowPendingDelete, enabled: func(context.Context) bool { return true }, record: func(_ context.Context, f *foldersv1.Folder) error {
					recorded = append(recorded, string(f.UID))
					if f.Name == target {
						store.beforeUpdate = func(ctx context.Context, info rest.UpdatedObjectInfo) error {
							// Only the stamp is interleaved; the undo that may follow is not.
							store.beforeUpdate = nil
							if retry {
								_, err := info.UpdatedObject(ctx, original)
								require.NoError(t, err, "first update attempt sees the recorded identity")
							}
							base.existing[target] = replacement
							return nil
						}
					}
					return nil
				}}
				cascade, _ := newDashboardCascade(wrapped, searcher)
				cascade.contentsDeleter = contents
				_, _, err := cascade.Delete(ctxWithNamespace(), "root", nil, forceDelete())
				require.Equal(t, replacement, base.existing[target])
				require.NotContains(t, base.stamped, target)
				require.Contains(t, recorded, string(original.UID), "old intent may remain")
				require.NotContains(t, recorded, "replacement-uid")
				if target == "root" {
					require.True(t, apierrors.IsConflict(err), "%v", err)
					require.Empty(t, base.deleted)
					require.Empty(t, contents.folders)
					require.Empty(t, searcher.requests)
				} else {
					// The replaced descendant is gone as far as the walk goes: it is left alone and the root finishes.
					require.NoError(t, err)
					require.Equal(t, []string{"root"}, base.deleted)
					require.Equal(t, []string{"root"}, contents.folders)
					for _, req := range searcher.requests {
						require.Equal(t, []string{"root"}, folderFilterValues(req), "only the authorized root may enumerate children")
					}
				}
			})
		}
	}
}

// conflictOnUpdateStorage fails the update of one folder with a conflict that is not about its UID.
type conflictOnUpdateStorage struct {
	*fakeFolderStorage
	name string
}

func (s *conflictOnUpdateStorage) Update(ctx context.Context, name string, objInfo rest.UpdatedObjectInfo, validate rest.ValidateObjectFunc, validateUpdate rest.ValidateObjectUpdateFunc, force bool, options *metav1.UpdateOptions) (runtime.Object, bool, error) {
	if name == s.name {
		return nil, false, apierrors.NewConflict(foldersv1.FolderResourceInfo.GroupResource(), name, errors.New("a concurrent write"))
	}
	return s.fakeFolderStorage.Update(ctx, name, objInfo, validate, validateUpdate, force, options)
}

func TestCascadeDelete_DescendantReplacedDuringTheWalk(t *testing.T) {
	// walk is a root with a descendant, deleted synchronously, and the folder that takes the descendant's name.
	walk := func(t *testing.T) (*fakeFolderStorage, *cascadeDeleteStorage, *foldersv1.Folder) {
		t.Helper()
		setCascadeToggles(t, true, false)
		root, child := newFolder("root"), newFolder("child")
		root.UID, child.UID = "root-uid", "child-uid"
		store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": root, "child": child}}
		linkTree(store, map[string][]string{"root": {"child"}})
		s, _ := newDashboardCascade(store, &fakeCascadeSearcher{childrenByParent: map[string][]string{"root": {"child"}}})
		replacement := newFolder("child")
		replacement.UID = "recreated-uid"
		return store, s, replacement
	}
	// leftAlone checks that the walk finished the root without touching the folder that took the name.
	leftAlone := func(t *testing.T, store *fakeFolderStorage, replacement *foldersv1.Folder, err error) {
		t.Helper()
		require.NoError(t, err, "a replaced descendant is gone as far as the walk goes")
		require.Same(t, replacement, store.existing["child"], "the new folder is neither labelled terminating nor deleted")
		require.Equal(t, []string{"root"}, store.deleted)
	}

	t.Run("before it is marked terminating", func(t *testing.T) {
		store, s, replacement := walk(t)
		store.beforeUpdate = func(name string) {
			if name == "child" {
				store.existing["child"] = replacement
			}
		}

		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
		leftAlone(t, store, replacement, err)
	})

	t.Run("before the final delete", func(t *testing.T) {
		store, s, replacement := walk(t)
		var swapped bool
		store.beforeDelete = func() {
			if !swapped {
				swapped = true
				store.existing["child"] = replacement
			}
		}

		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
		leftAlone(t, store, replacement, err)
	})

	t.Run("a conflict that is not about the UID is returned", func(t *testing.T) {
		store, s, _ := walk(t)
		s.Storage = &conflictOnUpdateStorage{fakeFolderStorage: store, name: "child"}

		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
		require.True(t, apierrors.IsConflict(err), "got %v", err)
		require.Empty(t, store.deleted, "the descendant is still there, so the root is not deleted")
	})
}

func TestCascadeDelete_RootResourceVersionAllowsOwnStamp(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)
	root, child := newFolder("root"), newFolder("child")
	root.ResourceVersion, child.ResourceVersion = "1", "child-version"
	root.UID, child.UID = "root-uid", "child-uid"
	base := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": root, "child": child}}
	store := &interleavingFolderStorage{fakeFolderStorage: base, afterUpdate: func() {
		if current := base.existing["root"]; current != nil {
			current.ResourceVersion = "after-stamp"
		}
	}}
	wrapped := &pendingDeleteStorage{Storage: store, authorize: allowPendingDelete, enabled: func(context.Context) bool { return true }, record: func(context.Context, *foldersv1.Folder) error { return nil }}
	linkTree(base, map[string][]string{"root": {"child"}})
	cascade, _ := newDashboardCascade(wrapped, &fakeCascadeSearcher{childrenByParent: map[string][]string{"root": {"child"}}})
	options := forceDelete()
	options.Preconditions = &metav1.Preconditions{UID: &root.UID, ResourceVersion: &root.ResourceVersion}
	_, _, err := cascade.Delete(ctxWithNamespace(), "root", nil, options)
	require.NoError(t, err)
	require.Equal(t, []string{"child", "root"}, base.deleted)
	require.Equal(t, "1", *options.Preconditions.ResourceVersion, "caller options must not be mutated")
}

func TestCascadeDelete_DeletesSubtreeDepthFirst(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{
		"root": newFolder("root"), "child": newFolder("child"), "leaf": newFolder("leaf"),
	}}
	searcher := &fakeCascadeSearcher{
		childrenByParent:   map[string][]string{"root": {"child"}, "child": {"leaf"}},
		dashboardsByFolder: map[string][]string{"child": {"dash-1"}},
	}
	linkTree(store, searcher.childrenByParent)

	var recorded []string
	wrapped := &pendingDeleteStorage{Storage: store, authorize: allowPendingDelete, enabled: func(context.Context) bool { return true }, record: func(_ context.Context, f *foldersv1.Folder) error {
		require.NotContains(t, store.deleted, f.Name)
		recorded = append(recorded, f.Name)
		return nil
	}}
	s, dyn := newDashboardCascade(wrapped, searcher, unstructuredDashboard("default", "dash-1"))

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
	require.NoError(t, err)
	for _, request := range searcher.requests {
		require.Equal(t, resourcepb.ResourceSearchRequest_FIELD_VALUES, request.ResultFormat)
		require.Equal(t, []string{resource.SEARCH_FIELD_NAME}, request.Fields)
	}

	// Leaves are deleted before their parents, and every folder in the subtree is stamped.
	require.Equal(t, []string{"leaf", "child", "root"}, store.deleted)
	require.Equal(t, []string{"root", "child", "leaf", "leaf", "child", "root"}, recorded)
	require.ElementsMatch(t, []string{"root", "child", "leaf"}, store.stamped)

	gvr := dashv1.DashboardResourceInfo.GroupVersionResource()
	_, err = dyn.Resource(gvr).Namespace("default").Get(ctxWithNamespace(), "dash-1", metav1.GetOptions{})
	require.True(t, apierrors.IsNotFound(err), "dashboard should be deleted")
}

func TestCascadeDelete_SkipsASubfolderThatMovedOut(t *testing.T) {
	// Search can still list a subfolder under the folder it just moved out of. Stamping it would block
	// writes in the tree it moved to, and deleting it would delete a folder outside the cascade.
	setKubernetesFolderCascadeDeleteToggle(t, true)
	moved := newFolder("moved")
	moved.Annotations = map[string]string{utils.AnnoKeyFolder: "elsewhere"}
	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root"), "moved": moved, "elsewhere": newFolder("elsewhere")}}
	searcher := &fakeCascadeSearcher{childrenByParent: map[string][]string{"root": {"moved"}}}
	linkTree(store, searcher.childrenByParent)
	s, _ := newDashboardCascade(store, searcher)
	access := &recordingAccessClient{}
	s.accessClient = access

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
	require.NoError(t, err)
	require.Equal(t, []string{"root"}, store.deleted)
	require.NotContains(t, store.stamped, "moved")
	for _, check := range access.checks {
		require.NotEqual(t, "moved", check.req.Name, "its contents are not checked against the folder it left")
	}
}

func TestCascadeDelete_SkipsASubfolderThatMovesOutBeforeItIsStamped(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)
	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root"), "child": newFolder("child"), "elsewhere": newFolder("elsewhere")}}
	searcher := &fakeCascadeSearcher{childrenByParent: map[string][]string{"root": {"child"}}}
	linkTree(store, searcher.childrenByParent)
	store.beforeUpdate = func(name string) {
		if name == "child" {
			store.existing["child"].Annotations[utils.AnnoKeyFolder] = "elsewhere"
		}
	}
	s, _ := newDashboardCascade(store, searcher)

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
	require.NoError(t, err)
	require.Equal(t, []string{"root"}, store.deleted)
	require.NotContains(t, store.existing["child"].Labels, utils.LabelKeyFolderTerminating, "the stamp re-checks where the folder is")
}

func TestCascadeDelete_DeletesAllDashboardsInFolder(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	searcher := &fakeCascadeSearcher{dashboardsByFolder: map[string][]string{"root": {"dash-1", "dash-2"}}}
	s, dyn := newDashboardCascade(store, searcher,
		unstructuredDashboard("default", "dash-1"), unstructuredDashboard("default", "dash-2"))

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
	require.NoError(t, err)
	require.Equal(t, []string{"root"}, store.deleted)

	gvr := dashv1.DashboardResourceInfo.GroupVersionResource()
	for _, name := range []string{"dash-1", "dash-2"} {
		_, err := dyn.Resource(gvr).Namespace("default").Get(ctxWithNamespace(), name, metav1.GetOptions{})
		require.True(t, apierrors.IsNotFound(err), "dashboard %s should be deleted", name)
	}
}

func TestCascadeDelete_DeletesDashboardsAcrossPages(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	// Force multi-page enumeration to guard against offset paging skipping items mid-delete.
	prev := childFolderPageSize
	childFolderPageSize = 2
	t.Cleanup(func() { childFolderPageSize = prev })

	names := []string{"d1", "d2", "d3", "d4", "d5"}
	objs := make([]runtime.Object, len(names))
	for i, n := range names {
		objs[i] = unstructuredDashboard("default", n)
	}
	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	searcher := &fakeCascadeSearcher{dashboardsByFolder: map[string][]string{"root": names}}
	s, dyn := newDashboardCascade(store, searcher, objs...)

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
	require.NoError(t, err)

	gvr := dashv1.DashboardResourceInfo.GroupVersionResource()
	for _, n := range names {
		_, err := dyn.Resource(gvr).Namespace("default").Get(ctxWithNamespace(), n, metav1.GetOptions{})
		require.True(t, apierrors.IsNotFound(err), "dashboard %s should be deleted", n)
	}
}

func TestCascadeDelete_PropagatesDeleteOptionsToDashboards(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	searcher := &fakeCascadeSearcher{dashboardsByFolder: map[string][]string{"root": {"dash-1"}}}
	s, dyn := newDashboardCascade(store, searcher, unstructuredDashboard("default", "dash-1"))

	// Capture the options the dashboard delete is called with.
	var got metav1.DeleteOptions
	dyn.PrependReactor("delete", "dashboards", func(a k8stesting.Action) (bool, runtime.Object, error) {
		got = a.(k8stesting.DeleteActionImpl).DeleteOptions
		return false, nil, nil
	})

	opts := forceDelete()
	opts.DryRun = []string{metav1.DryRunAll}
	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, opts)
	require.NoError(t, err)

	require.Equal(t, []string{metav1.DryRunAll}, got.DryRun)
	require.NotNil(t, got.GracePeriodSeconds)
	require.Equal(t, int64(0), *got.GracePeriodSeconds)
}

func TestCascadeDelete_DeletesAllVariablesInFolder(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)
	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	searcher := &fakeCascadeSearcher{variablesByFolder: map[string][]string{"root": {"var-1", "var-2"}}}
	s, dyn := newVariableCascade(store, searcher,
		unstructuredVariable("default", "var-1"), unstructuredVariable("default", "var-2"))

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
	require.NoError(t, err)
	for _, request := range searcher.requests {
		require.Equal(t, resourcepb.ResourceSearchRequest_FIELD_VALUES, request.ResultFormat)
		require.Equal(t, []string{resource.SEARCH_FIELD_NAME}, request.Fields)
	}

	gvr := dashv2beta1.VariableResourceInfo.GroupVersionResource()
	for _, name := range []string{"var-1", "var-2"} {
		_, err := dyn.Resource(gvr).Namespace("default").Get(ctxWithNamespace(), name, metav1.GetOptions{})
		require.True(t, apierrors.IsNotFound(err), "variable %s should be deleted", name)
	}
}

func TestCascadeDelete_DeletesAllNotebooksInFolder(t *testing.T) {
	setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagKubernetesFolderCascadeDelete: true, featuremgmt.FlagDashboardNotebooks: true})
	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	// The index still lists nb-moved in "root" although it has since moved elsewhere.
	searcher := &fakeCascadeSearcher{notebooksByFolder: map[string][]string{"root": {"nb-1", "nb-2", "nb-moved"}}}
	notebook := func(name, folderUID string) *unstructured.Unstructured {
		u := &unstructured.Unstructured{}
		u.SetGroupVersionKind(dashv2beta1.NotebookResourceInfo.GroupVersionKind())
		u.SetNamespace("default")
		u.SetName(name)
		u.SetAnnotations(map[string]string{utils.AnnoKeyFolder: folderUID})
		return u
	}
	s, dyn := newNotebookCascade(store, searcher, notebook("nb-1", "root"), notebook("nb-2", "root"), notebook("nb-moved", "other"))

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
	require.NoError(t, err)

	gvr := dashv2beta1.NotebookResourceInfo.GroupVersionResource()
	for _, name := range []string{"nb-1", "nb-2"} {
		_, err := dyn.Resource(gvr).Namespace("default").Get(ctxWithNamespace(), name, metav1.GetOptions{})
		require.True(t, apierrors.IsNotFound(err), "notebook %s should be deleted", name)
	}
	_, err = dyn.Resource(gvr).Namespace("default").Get(ctxWithNamespace(), "nb-moved", metav1.GetOptions{})
	require.NoError(t, err, "a notebook that moved out of the folder must survive")
}

func TestCascadeDelete_LeavesNotebooksAloneWhenNotebooksAreOff(t *testing.T) {
	setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagKubernetesFolderCascadeDelete: true, featuremgmt.FlagDashboardNotebooks: false})
	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	searcher := &fakeCascadeSearcher{notebooksByFolder: map[string][]string{"root": {"nb-1"}}}
	nb := &unstructured.Unstructured{}
	nb.SetGroupVersionKind(dashv2beta1.NotebookResourceInfo.GroupVersionKind())
	nb.SetNamespace("default")
	nb.SetName("nb-1")
	nb.SetAnnotations(map[string]string{utils.AnnoKeyFolder: "root"})
	s, dyn := newNotebookCascade(store, searcher, nb)

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
	require.NoError(t, err)

	gvr := dashv2beta1.NotebookResourceInfo.GroupVersionResource()
	_, err = dyn.Resource(gvr).Namespace("default").Get(ctxWithNamespace(), "nb-1", metav1.GetOptions{})
	require.NoError(t, err, "the notebook apiserver rejects deletes while notebooks are off, so the sweep must not try")
}

// recordingContentsDeleter records the folders whose contents were requested for deletion, the
// requester each deletion was attributed to, and the ctx each call received. Every call returns err.
type panickingContentsDeleter struct{}

func (panickingContentsDeleter) DeleteInFolder(context.Context, string, string, identity.Requester) error {
	panic("contents cleanup failed")
}

type recordingContentsDeleter struct {
	folders   []string
	deletedBy []identity.Requester
	gotCtx    []context.Context
	err       error
}

func (r *recordingContentsDeleter) DeleteInFolder(ctx context.Context, _, folderUID string, user identity.Requester) error {
	r.folders = append(r.folders, folderUID)
	r.deletedBy = append(r.deletedBy, user)
	r.gotCtx = append(r.gotCtx, ctx)
	return r.err
}

func TestCascadeDelete_DeletesContentsPerFolder(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{
		"root": newFolder("root"), "child": newFolder("child"),
	}}
	searcher := &fakeCascadeSearcher{childrenByParent: map[string][]string{"root": {"child"}}}
	linkTree(store, searcher.childrenByParent)
	deleter := &recordingContentsDeleter{}
	s := &cascadeDeleteStorage{Storage: store, searcher: searcher, dashboardClient: nilDashboardClient, variableClient: nilVariableClient, contentsDeleter: deleter}

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"root", "child"}, deleter.folders)

	requester, err := identity.GetRequester(ctxWithNamespace())
	require.NoError(t, err)
	for _, got := range deleter.deletedBy {
		require.Equal(t, requester, got, "contents must be attributed to the real requester, not the service identity used to enumerate the cascade")
	}
}

func TestCascadeDelete_MarksUncheckedDeleteAuthorizedOnlyWhenAccessClientChecked(t *testing.T) {
	t.Run("accessClient wired and checks pass: ctx is marked for this folder", func(t *testing.T) {
		setKubernetesFolderCascadeDeleteToggle(t, true)
		store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
		deleter := &recordingContentsDeleter{}
		s := &cascadeDeleteStorage{
			Storage: store, searcher: &fakeCascadeSearcher{}, dashboardClient: nilDashboardClient,
			variableClient: nilVariableClient, contentsDeleter: deleter, accessClient: &recordingAccessClient{},
		}

		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
		require.NoError(t, err)
		require.Len(t, deleter.gotCtx, 1)

		requester, err := identity.GetRequester(ctxWithNamespace())
		require.NoError(t, err)
		require.True(t, folder.IsUncheckedDeleteAuthorized(deleter.gotCtx[0], 1, requester, []string{"root"}),
			"an Unchecked contentsDeleter must be able to trust ctx once checkFolderContentsAccess has passed")
	})

	t.Run("no accessClient wired: ctx is not marked, since nothing was actually checked", func(t *testing.T) {
		setKubernetesFolderCascadeDeleteToggle(t, true)
		store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
		deleter := &recordingContentsDeleter{}
		s := &cascadeDeleteStorage{
			Storage: store, searcher: &fakeCascadeSearcher{}, dashboardClient: nilDashboardClient,
			variableClient: nilVariableClient, contentsDeleter: deleter,
		}

		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
		require.NoError(t, err)
		require.Len(t, deleter.gotCtx, 1)

		requester, err := identity.GetRequester(ctxWithNamespace())
		require.NoError(t, err)
		require.False(t, folder.IsUncheckedDeleteAuthorized(deleter.gotCtx[0], 1, requester, []string{"root"}),
			"checkFolderContentsAccess is a no-op without an accessClient, so ctx must not claim authorization")
	})
}

func TestCascadeDelete_RejectsEnumerationIdentityAsRequester(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	deleter := &recordingContentsDeleter{}
	s := &cascadeDeleteStorage{Storage: store, searcher: &fakeCascadeSearcher{}, dashboardClient: nilDashboardClient, variableClient: nilVariableClient, contentsDeleter: deleter}

	// Simulates the original bug: the real requester was lost somewhere upstream and Delete
	// captured the enumeration identity (the one WithServiceIdentityContext mints) in its place.
	ctx, _ := identity.WithServiceIdentity(apirequest.WithNamespace(t.Context(), "default"), 1)

	_, _, err := s.Delete(ctx, "root", nil, forceDelete())
	require.True(t, apierrors.IsForbidden(err), "must be a 403, not a generic error: %v", err)
	require.Empty(t, store.deleted, "folder must not be deleted when the requester is the enumeration identity")
	require.Empty(t, store.stamped, "folder must not be left stamped terminating when this guard rejects the request")
	require.Empty(t, deleter.folders)
}

func TestCascadeDelete_SkipsContentsOnDryRun(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	// A server-side dry-run must not mutate contents: DeleteInFolders has no dry-run mode.
	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	deleter := &recordingContentsDeleter{}
	s := &cascadeDeleteStorage{Storage: store, searcher: &fakeCascadeSearcher{}, dashboardClient: nilDashboardClient, variableClient: nilVariableClient, contentsDeleter: deleter}

	opts := forceDelete()
	opts.DryRun = []string{metav1.DryRunAll}
	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, opts)
	require.NoError(t, err)
	require.Empty(t, deleter.folders, "contents must not be deleted on dry-run")
}

func TestCascadeDelete_DashboardNotFoundTolerated(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	// The index returns a dashboard absent from the apiserver (stale entry / prior partial run).
	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	searcher := &fakeCascadeSearcher{dashboardsByFolder: map[string][]string{"root": {"dash-ghost"}}}
	s, _ := newDashboardCascade(store, searcher)

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
	require.NoError(t, err)
	require.Equal(t, []string{"root"}, store.deleted)
}

func TestCascadeDelete_DashboardClientNilSkips(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	// No dashboard client configured: dashboards are skipped but the folder still cascades.
	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	searcher := &fakeCascadeSearcher{dashboardsByFolder: map[string][]string{"root": {"dash-1"}}}
	s := &cascadeDeleteStorage{Storage: store, searcher: searcher, dashboardClient: nilDashboardClient, variableClient: nilVariableClient}

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
	require.NoError(t, err)
	require.Equal(t, []string{"root"}, store.deleted)
}

func TestCascadeDelete_DashboardClientErrorAborts(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	searcher := &fakeCascadeSearcher{dashboardsByFolder: map[string][]string{"root": {"dash-1"}}}
	s := &cascadeDeleteStorage{Storage: store, searcher: searcher, dashboardClient: func(context.Context) (*dynamic.NamespaceableResourceInterface, error) {
		return nil, errors.New("boom")
	}, variableClient: nilVariableClient}

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
	require.Error(t, err)
	require.Empty(t, store.deleted, "folder must not be deleted when dashboard cleanup fails")
}

func TestCascadeDelete_DashboardDeleteErrorPropagates(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	searcher := &fakeCascadeSearcher{dashboardsByFolder: map[string][]string{"root": {"dash-1"}}}
	s, dyn := newDashboardCascade(store, searcher, unstructuredDashboard("default", "dash-1"))

	// A non-NotFound delete failure aborts the cascade.
	dyn.PrependReactor("delete", "dashboards", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("delete failed")
	})

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
	require.Error(t, err)
	require.Empty(t, store.deleted, "folder must not be deleted when a dashboard delete fails")
}

func TestCascadeDelete_FailedWalkRemovesTheTerminatingLabel(t *testing.T) {
	// A stamp left behind would block every change to the folders' trees, as if they were still being deleted.
	setKubernetesFolderCascadeDeleteToggle(t, true)

	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root"), "child": newFolder("child")}}
	searcher := &fakeCascadeSearcher{
		childrenByParent:   map[string][]string{"root": {"child"}},
		dashboardsByFolder: map[string][]string{"child": {"dash-1"}},
	}
	linkTree(store, searcher.childrenByParent)
	s, dyn := newDashboardCascade(store, searcher, unstructuredDashboard("default", "dash-1"))
	dyn.PrependReactor("delete", "dashboards", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("delete failed")
	})

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
	require.Error(t, err)
	require.ElementsMatch(t, []string{"root", "child"}, store.stamped, "both folders were stamped before the failure")
	for _, name := range []string{"root", "child"} {
		require.NotContains(t, store.existing[name].Labels, utils.LabelKeyFolderTerminating, name)
	}
}

func TestCascadeDelete_UnmarkTerminatingOnFailureGuards(t *testing.T) {
	walkErr := errors.New("walk failed")
	labelled := func(uid, token string) *foldersv1.Folder {
		f := newFolder("f")
		f.UID = apitypes.UID(uid)
		f.Labels = map[string]string{utils.LabelKeyFolderTerminating: utils.LabelValueFolderTerminating}
		f.Annotations = map[string]string{utils.AnnoKeyFolderTerminatingWalk: token}
		return f
	}
	unmark := func(t *testing.T, stored *foldersv1.Folder, options *metav1.DeleteOptions) *fakeFolderStorage {
		store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"f": stored}}
		s := &cascadeDeleteStorage{Storage: store}
		s.unmarkTerminatingOnFailure(ctxWithNamespace(), labelled("uid-1", "walk-1"), "walk-1", options, &walkErr)
		return store
	}

	t.Run("a dry run removes nothing", func(t *testing.T) {
		store := unmark(t, labelled("uid-1", "walk-1"), &metav1.DeleteOptions{DryRun: []string{metav1.DryRunAll}})
		require.Zero(t, store.updates)
	})

	t.Run("a folder that replaced the walked one keeps its label", func(t *testing.T) {
		store := unmark(t, labelled("uid-2", "walk-1"), &metav1.DeleteOptions{})
		require.Equal(t, utils.LabelValueFolderTerminating, store.existing["f"].Labels[utils.LabelKeyFolderTerminating])
	})

	t.Run("the walk's own label goes, with its token", func(t *testing.T) {
		store := unmark(t, labelled("uid-1", "walk-1"), &metav1.DeleteOptions{})
		require.NotContains(t, store.existing["f"].Labels, utils.LabelKeyFolderTerminating)
		require.NotContains(t, store.existing["f"].Annotations, utils.AnnoKeyFolderTerminatingWalk)
	})
}

func TestCascadeDelete_FailedWalkRemovesTheLabelAfterTheRequestEnds(t *testing.T) {
	// A walk that fails because the client went away still cleans up.
	setKubernetesFolderCascadeDeleteToggle(t, true)
	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	searcher := &fakeCascadeSearcher{dashboardsByFolder: map[string][]string{"root": {"dash-1"}}}
	ctx, cancel := context.WithCancel(ctxWithNamespace())
	s, dyn := newDashboardCascade(store, searcher, unstructuredDashboard("default", "dash-1"))
	dyn.PrependReactor("delete", "dashboards", func(k8stesting.Action) (bool, runtime.Object, error) {
		cancel()
		return true, nil, context.Canceled
	})

	_, _, err := s.Delete(ctx, "root", nil, forceDelete())
	require.Error(t, err)
	require.NotContains(t, store.existing["root"].Labels, utils.LabelKeyFolderTerminating)
}

func TestCollectionAncestorCheckKeepsARejectionOverALateAllow(t *testing.T) {
	// The registry validates a collection's items concurrently; a walk that started before a parent was
	// stamped must not replace the rejection a later walk cached.
	synctest.Test(t, func(t *testing.T) {
		grand := newFolder("grand")
		parent := newFolder("parent")
		parent.Annotations = map[string]string{utils.AnnoKeyFolder: "grand"}
		store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"grand": grand, "parent": parent}}
		reachedGrand, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		store.beforeGet = func(name string) {
			if name == "grand" {
				once.Do(func() {
					close(reachedGrand)
					<-release
				})
			}
		}
		check := (&cascadeDeleteStorage{Storage: store}).newCollectionAncestorCheck(true)
		child := func(name string) *foldersv1.Folder {
			f := newFolder(name)
			f.Annotations = map[string]string{utils.AnnoKeyFolder: "parent"}
			return f
		}

		firstDone := make(chan error, 1)
		go func() { firstDone <- check(ctxWithNamespace(), child("one")) }()
		<-reachedGrand
		parent.Labels = map[string]string{utils.LabelKeyFolderTerminating: utils.LabelValueFolderTerminating}
		require.True(t, apierrors.IsConflict(check(ctxWithNamespace(), child("two"))))
		close(release)
		require.NoError(t, <-firstDone, "the walk that started first saw no stamp")
		require.True(t, apierrors.IsConflict(check(ctxWithNamespace(), child("three"))), "the cached rejection stands")
	})
}

func TestCascadeDelete_OneSyncWalkHoldsAFolderAtATime(t *testing.T) {
	// The label is a lock: a walk that found it already set would share it with a walk that may remove
	// it on failure, so it refuses instead.
	terminating := func(name string) *foldersv1.Folder {
		f := newFolder(name)
		f.Labels = map[string]string{utils.LabelKeyFolderTerminating: utils.LabelValueFolderTerminating}
		return f
	}

	t.Run("a delete of a folder another walk holds is refused", func(t *testing.T) {
		setKubernetesFolderCascadeDeleteToggle(t, true)
		store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": terminating("root")}}
		s, _ := newDashboardCascade(store, &fakeCascadeSearcher{})

		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
		require.True(t, apierrors.IsConflict(err), "got %v", err)
		require.ErrorContains(t, err, "already being deleted")
		require.ErrorContains(t, err, `grafana.app/folder-terminating to "false"`, "a label no delete is behind can be cleared")
		var status apierrors.APIStatus
		require.ErrorAs(t, err, &status)
		require.Len(t, status.Status().Details.Causes, 1)
		require.Equal(t, foldersv1.CauseTypeFolderTerminating, status.Status().Details.Causes[0].Type)
		require.Empty(t, store.deleted)
		require.Equal(t, utils.LabelValueFolderTerminating, store.existing["root"].Labels[utils.LabelKeyFolderTerminating])
	})

	t.Run("a stamp write that was stored but failed leaves no label", func(t *testing.T) {
		setKubernetesFolderCascadeDeleteToggle(t, true)
		store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
		store.failAfterUpdate = map[string]error{"root": errors.New("response lost")}
		s, _ := newDashboardCascade(store, &fakeCascadeSearcher{})

		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
		require.Error(t, err)
		require.NotContains(t, store.existing["root"].Labels, utils.LabelKeyFolderTerminating)
		require.NotContains(t, store.existing["root"].Annotations, utils.AnnoKeyFolderTerminatingWalk)
	})

	t.Run("a stamp the store replays after storing it keeps the walk going", func(t *testing.T) {
		setKubernetesFolderCascadeDeleteToggle(t, true)
		store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
		store.replayUpdate = map[string]bool{"root": true}
		s, _ := newDashboardCascade(store, &fakeCascadeSearcher{})

		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
		require.NoError(t, err, "the walk's own label is not another walk's")
		require.Equal(t, []string{"root"}, store.deleted)
	})

	t.Run("a replayed stamp that fails its precondition is still undone", func(t *testing.T) {
		// The replay sees the version the stored stamp bumped, so a delete pinned to the old one fails;
		// the stamp it stored must not stay.
		setKubernetesFolderCascadeDeleteToggle(t, true)
		root := newFolder("root")
		root.ResourceVersion = "1"
		store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": root}}
		store.replayUpdate = map[string]bool{"root": true}
		s, _ := newDashboardCascade(store, &fakeCascadeSearcher{})
		options := forceDelete()
		options.Preconditions = &metav1.Preconditions{ResourceVersion: new("1")}

		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, options)
		require.Error(t, err)
		require.NotContains(t, store.existing["root"].Labels, utils.LabelKeyFolderTerminating)
	})

	t.Run("a stamp that failed before writing is not undone", func(t *testing.T) {
		setKubernetesFolderCascadeDeleteToggle(t, true)
		store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
		store.updateErr = map[string]error{"root": apierrors.NewServiceUnavailable("storage down")}
		s, _ := newDashboardCascade(store, &fakeCascadeSearcher{})

		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
		require.Error(t, err)
		require.Equal(t, 1, store.updates, "nothing was written, so there is nothing to undo")
	})

	t.Run("a walk that panics still removes its label", func(t *testing.T) {
		setKubernetesFolderCascadeDeleteToggle(t, true)
		store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
		s, _ := newDashboardCascade(store, &fakeCascadeSearcher{})
		s.contentsDeleter = panickingContentsDeleter{}

		require.Panics(t, func() { _, _, _ = s.Delete(ctxWithNamespace(), "root", nil, forceDelete()) })
		require.NotContains(t, store.existing["root"].Labels, utils.LabelKeyFolderTerminating)
	})

	t.Run("a walk that fails leaves a label another walk stamped since", func(t *testing.T) {
		setKubernetesFolderCascadeDeleteToggle(t, true)
		store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
		searcher := &fakeCascadeSearcher{dashboardsByFolder: map[string][]string{"root": {"dash-1"}}}
		s, dyn := newDashboardCascade(store, searcher, unstructuredDashboard("default", "dash-1"))
		dyn.PrependReactor("delete", "dashboards", func(k8stesting.Action) (bool, runtime.Object, error) {
			// Meanwhile someone cleared the label and another walk stamped the folder again.
			store.existing["root"].Annotations[utils.AnnoKeyFolderTerminatingWalk] = "other-walk"
			return true, nil, errors.New("delete failed")
		})

		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
		require.Error(t, err)
		require.Equal(t, utils.LabelValueFolderTerminating, store.existing["root"].Labels[utils.LabelKeyFolderTerminating])
	})

	t.Run("a walk that reaches a subfolder another walk holds stops and releases only its own label", func(t *testing.T) {
		setKubernetesFolderCascadeDeleteToggle(t, true)
		store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root"), "child": terminating("child")}}
		linkTree(store, map[string][]string{"root": {"child"}})
		s, _ := newDashboardCascade(store, &fakeCascadeSearcher{childrenByParent: map[string][]string{"root": {"child"}}})

		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
		require.True(t, apierrors.IsConflict(err), "got %v", err)
		require.Empty(t, store.deleted)
		require.NotContains(t, store.existing["root"].Labels, utils.LabelKeyFolderTerminating, "this walk stamped root")
		require.Equal(t, utils.LabelValueFolderTerminating, store.existing["child"].Labels[utils.LabelKeyFolderTerminating], "another walk holds child")
	})
}

func TestCascadeDelete_ContentSearchErrorAborts(t *testing.T) {
	unavailable := &resourcepb.ErrorResult{
		Code:    http.StatusServiceUnavailable,
		Reason:  string(metav1.StatusReasonServiceUnavailable),
		Message: "index unavailable",
		Details: &resourcepb.ErrorDetails{RetryAfterSeconds: 5},
	}
	st, err := grpcstatus.New(grpccodes.Unavailable, unavailable.Message).WithDetails(unavailable)
	require.NoError(t, err)

	for name, newCascade := range map[string]func(grafanarest.Storage, resourcepb.ResourceIndexClient, ...runtime.Object) (*cascadeDeleteStorage, *dynamicfake.FakeDynamicClient){
		dashv1.DashboardResourceInfo.GroupVersionResource().Resource:     newDashboardCascade,
		dashv2beta1.VariableResourceInfo.GroupVersionResource().Resource: newVariableCascade,
	} {
		t.Run(name, func(t *testing.T) {
			setKubernetesFolderCascadeDeleteToggle(t, true)
			store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
			searcher := &fakeCascadeSearcher{errByResource: map[string]error{name: fmt.Errorf("search: %w", st.Err())}}
			s, _ := newCascade(store, searcher)

			_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())

			require.Empty(t, store.deleted, "folder must not be deleted when its contents cannot be listed")
			var apiStatus apierrors.APIStatus
			require.ErrorAs(t, err, &apiStatus)
			require.Equal(t, metav1.Status{
				Status:  metav1.StatusFailure,
				Code:    http.StatusServiceUnavailable,
				Reason:  metav1.StatusReasonServiceUnavailable,
				Message: "index unavailable",
				Details: &metav1.StatusDetails{RetryAfterSeconds: 5},
			}, apiStatus.Status())
		})
	}
}

func TestCascadeDelete_IdempotentOnMissingChild(t *testing.T) {
	for _, writerEnabled := range []bool{false, true} {
		t.Run(fmt.Sprint(writerEnabled), func(t *testing.T) {
			setKubernetesFolderCascadeDeleteToggle(t, true)
			// "ghost" is returned by the index but absent from storage (stale entry / prior partial run).
			store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
			store.existing["root"].UID = "root-uid"
			searcher := &fakeCascadeSearcher{childrenByParent: map[string][]string{"root": {"ghost"}}}
			linkTree(store, searcher.childrenByParent)
			access := &recordingAccessClient{allow: func(req authlib.CheckRequest, folder string) bool {
				return req.Name != "ghost" && folder != "ghost"
			}}
			pending := &fakePendingStorage{}
			wrapped := newPendingDeleteStorage(store, pending, func(context.Context) bool { return writerEnabled }, access)
			s := &cascadeDeleteStorage{Storage: wrapped, searcher: searcher, dashboardClient: nilDashboardClient, variableClient: nilVariableClient, accessClient: access}
			_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
			require.NoError(t, err)
			require.Equal(t, []string{"root"}, store.deleted)
			for _, check := range access.checks {
				require.NotEqual(t, "ghost", check.req.Name)
				require.NotEqual(t, "ghost", check.folder)
			}
			if writerEnabled {
				require.Equal(t, "root", pending.entry.Spec.FolderName)
			} else {
				require.Nil(t, pending.entry)
			}
		})
	}
}

func TestCascadeDelete_NonForceDoesNotEmptyFolder(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	// Without the force opt-in, the folder must not be emptied before validation runs.
	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	searcher := &fakeCascadeSearcher{
		childrenByParent:   map[string][]string{"root": {"child"}},
		dashboardsByFolder: map[string][]string{"root": {"dash-1"}},
	}
	linkTree(store, searcher.childrenByParent)
	s, dyn := newDashboardCascade(store, searcher, unstructuredDashboard("default", "dash-1"))

	// Stand-in for validateOnDelete rejecting a non-empty folder.
	reject := func(context.Context, runtime.Object) error { return errors.New("folder is not empty") }

	_, _, err := s.Delete(ctxWithNamespace(), "root", reject, &metav1.DeleteOptions{})
	require.Error(t, err)
	require.Empty(t, store.deleted)
	require.Empty(t, store.stamped, "folder must not be stamped/cascaded without the force opt-in")

	gvr := dashv1.DashboardResourceInfo.GroupVersionResource()
	_, err = dyn.Resource(gvr).Namespace("default").Get(ctxWithNamespace(), "dash-1", metav1.GetOptions{})
	require.NoError(t, err, "dashboard must not be deleted without the force opt-in")
}

func TestCascadeDelete_MissingRequestedFolderReturnsNotFound(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	// Deleting a folder that doesn't exist must still return 404, not a fake success.
	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{}}
	s := &cascadeDeleteStorage{Storage: store, searcher: &fakeCascadeSearcher{}, dashboardClient: nilDashboardClient, variableClient: nilVariableClient}

	_, _, err := s.Delete(ctxWithNamespace(), "ghost", nil, forceDelete())
	require.True(t, apierrors.IsNotFound(err))
}

func TestCascadeDelete_DryRunDoesNotMutate(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	// A dry-run force delete must not stamp or delete anything.
	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	s := &cascadeDeleteStorage{Storage: store, searcher: &fakeCascadeSearcher{}, dashboardClient: nilDashboardClient, variableClient: nilVariableClient}

	opts := forceDelete()
	opts.DryRun = []string{metav1.DryRunAll}
	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, opts)
	require.NoError(t, err)

	require.Empty(t, store.stamped, "dry-run must not stamp the terminating label")
	require.Empty(t, store.deleted, "dry-run must not delete the folder")
}

func TestCascadeDelete_RootValidationRejectsBeforeCascade(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root"), "child": newFolder("child")}}
	searcher := &fakeCascadeSearcher{
		childrenByParent:   map[string][]string{"root": {"child"}},
		dashboardsByFolder: map[string][]string{"root": {"dash-1"}},
	}
	linkTree(store, searcher.childrenByParent)
	s, dyn := newDashboardCascade(store, searcher, unstructuredDashboard("default", "dash-1"))

	// Root admission rejects: nothing in the subtree may be touched.
	reject := func(context.Context, runtime.Object) error { return errors.New("not allowed") }

	_, _, err := s.Delete(ctxWithNamespace(), "root", reject, forceDelete())
	require.Error(t, err)
	require.Empty(t, store.deleted)
	require.Empty(t, store.stamped)
	require.Contains(t, store.existing, "child", "child must survive a rejected root delete")

	gvr := dashv1.DashboardResourceInfo.GroupVersionResource()
	_, getErr := dyn.Resource(gvr).Namespace("default").Get(ctxWithNamespace(), "dash-1", metav1.GetOptions{})
	require.NoError(t, getErr, "dashboard must survive a rejected root delete")
}

func TestCascadeDelete_StalePreconditionAbortsBeforeCascade(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	root := newFolder("root")
	root.UID = "uid-1"
	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": root, "child": newFolder("child")}}
	searcher := &fakeCascadeSearcher{childrenByParent: map[string][]string{"root": {"child"}}}
	linkTree(store, searcher.childrenByParent)
	s := &cascadeDeleteStorage{Storage: store, searcher: searcher, dashboardClient: nilDashboardClient, variableClient: nilVariableClient}

	stale := apitypes.UID("uid-stale")
	opts := forceDelete()
	opts.Preconditions = &metav1.Preconditions{UID: &stale}

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, opts)
	require.True(t, apierrors.IsConflict(err))
	require.Empty(t, store.deleted)
	require.Empty(t, store.stamped)
	require.Contains(t, store.existing, "child", "child must survive a failed precondition")
}

func TestCascadeDelete_MatchingPreconditionProceeds(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	// Root precondition matches; the child (different uid) must not inherit it and still be deleted.
	root := newFolder("root")
	root.UID = "uid-1"
	child := newFolder("child")
	child.UID = "uid-2"
	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": root, "child": child}}
	searcher := &fakeCascadeSearcher{childrenByParent: map[string][]string{"root": {"child"}}}
	linkTree(store, searcher.childrenByParent)
	s := &cascadeDeleteStorage{Storage: store, searcher: searcher, dashboardClient: nilDashboardClient, variableClient: nilVariableClient}

	uid := apitypes.UID("uid-1")
	opts := forceDelete()
	opts.Preconditions = &metav1.Preconditions{UID: &uid}

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, opts)
	require.NoError(t, err)
	require.Equal(t, []string{"child", "root"}, store.deleted)
}

func TestCascadeDelete_ForwardsOptionalInterfaces(t *testing.T) {
	setAsyncCascadeDeleteOff(t)
	setKubernetesFolderCascadeDeleteToggle(t, false)

	inner := &watchableFolderStorage{fakeFolderStorage: &fakeFolderStorage{existing: map[string]*foldersv1.Folder{}}}
	s := newCascadeDeleteStorage(inner, &fakeCascadeSearcher{}, nilDashboardClient, nilVariableClient, nilVariableClient, nil, nil, nil, nil)

	watcher, ok := s.(rest.Watcher)
	require.True(t, ok, "watch must be exposed when the wrapped store supports it")
	_, err := watcher.Watch(ctxWithNamespace(), nil)
	require.NoError(t, err)
	require.True(t, inner.watched)

	deleter, ok := s.(rest.CollectionDeleter)
	require.True(t, ok, "deletecollection must be exposed when the wrapped store supports it")
	_, err = deleter.DeleteCollection(ctxWithNamespace(), nil, nil, nil)
	require.NoError(t, err)
	require.True(t, inner.deletedCollection)
}

func TestCascadeDelete_RejectsForcedCollectionDelete(t *testing.T) {
	// A forced collection delete skips the contents check, so it is rejected with the flag on or off.
	for name, enabled := range map[string]bool{"cascade flag on": true, "cascade flag off": false} {
		t.Run(name, func(t *testing.T) {
			setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagKubernetesFolderCascadeDelete: enabled, featuremgmt.FlagFolderAsyncCascadeDeleteThroughController: false})

			inner := &watchableFolderStorage{fakeFolderStorage: &fakeFolderStorage{existing: map[string]*foldersv1.Folder{}}}
			deleter := newCascadeDeleteStorage(inner, &fakeCascadeSearcher{}, nilDashboardClient, nilVariableClient, nilVariableClient, nil, nil, nil, nil).(rest.CollectionDeleter)

			_, err := deleter.DeleteCollection(ctxWithNamespace(), nil, forceDelete(), nil)
			require.True(t, apierrors.IsBadRequest(err))
			require.False(t, inner.deletedCollection, "underlying collection delete must not run")

			// A non-force collection delete still forwards (the per-folder empty check protects it).
			_, err = deleter.DeleteCollection(ctxWithNamespace(), nil, &metav1.DeleteOptions{}, nil)
			require.NoError(t, err)
			require.True(t, inner.deletedCollection)
		})
	}
}

func TestCascadeDelete_CollectionDeleteNotSupportedWithAsyncCascade(t *testing.T) {
	for name, opts := range map[string]*metav1.DeleteOptions{"plain": {}, "forced": forceDelete(), "dry run": {DryRun: []string{metav1.DryRunAll}}} {
		t.Run(name, func(t *testing.T) {
			setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagFolderAsyncCascadeDeleteThroughController: true})
			inner := &watchableFolderStorage{fakeFolderStorage: &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"a": newFolder("a")}}}
			deleter := newCascadeDeleteStorage(inner, &fakeCascadeSearcher{}, nilDashboardClient, nilVariableClient, nilVariableClient, nil, nil, nil, nil).(rest.CollectionDeleter)

			_, err := deleter.DeleteCollection(ctxWithNamespace(), nil, opts, nil)
			require.True(t, apierrors.IsMethodNotSupported(err), "got %v", err)
			require.False(t, inner.deletedCollection, "underlying collection delete must not run")
		})
	}

	t.Run("flag off still forwards", func(t *testing.T) {
		setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagFolderAsyncCascadeDeleteThroughController: false})
		inner := &watchableFolderStorage{fakeFolderStorage: &fakeFolderStorage{existing: map[string]*foldersv1.Folder{}}}
		deleter := newCascadeDeleteStorage(inner, &fakeCascadeSearcher{}, nilDashboardClient, nilVariableClient, nilVariableClient, nil, nil, nil, nil).(rest.CollectionDeleter)
		_, err := deleter.DeleteCollection(ctxWithNamespace(), nil, &metav1.DeleteOptions{}, nil)
		require.NoError(t, err)
		require.True(t, inner.deletedCollection)
	})
}

// setAsyncCascadeDeleteOff turns the async cascade flag off for t; flag state is per (sub)test.
func setAsyncCascadeDeleteOff(t *testing.T) {
	t.Helper()
	setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagFolderAsyncCascadeDeleteThroughController: false})
}

func TestCascadeDelete_RejectsCollectionDeleteOfFinalizerFolders(t *testing.T) {
	finalizerFolder := func(name string) *foldersv1.Folder {
		f := newFolder(name)
		f.Finalizers = []string{foldersv1.CascadeDeleteFinalizer}
		return f
	}
	newStore := func(folders ...*foldersv1.Folder) *watchableFolderStorage {
		store := &watchableFolderStorage{fakeFolderStorage: &fakeFolderStorage{existing: map[string]*foldersv1.Folder{}}}
		for _, f := range folders {
			store.existing[f.Name] = f
		}
		return store
	}
	deleter := func(t *testing.T, store *watchableFolderStorage) rest.CollectionDeleter {
		setAsyncCascadeDeleteOff(t)
		return newCascadeDeleteStorage(store, &fakeCascadeSearcher{}, nilDashboardClient, nilVariableClient, nilVariableClient, nil, nil, nil, nil).(rest.CollectionDeleter)
	}

	t.Run("a selection with a finalizer folder is rejected before anything is deleted", func(t *testing.T) {
		store := newStore(newFolder("a"), finalizerFolder("b"))
		_, err := deleter(t, store).DeleteCollection(ctxWithNamespace(), nil, &metav1.DeleteOptions{}, nil)
		require.True(t, apierrors.IsBadRequest(err), "got %v", err)
		require.Contains(t, err.Error(), `"b"`)
		require.False(t, store.deletedCollection, "underlying collection delete must not run")
	})

	t.Run("a dry run is rejected too", func(t *testing.T) {
		store := newStore(finalizerFolder("a"))
		_, err := deleter(t, store).DeleteCollection(ctxWithNamespace(), nil, &metav1.DeleteOptions{DryRun: []string{metav1.DryRunAll}}, nil)
		require.True(t, apierrors.IsBadRequest(err), "got %v", err)
		require.False(t, store.deletedCollection)
	})

	terminatingParent := func() *foldersv1.Folder {
		parent := newFolder("parent")
		parent.Labels = map[string]string{utils.LabelKeyFolderTerminating: utils.LabelValueFolderTerminating}
		return parent
	}
	childOf := func(name, parent string) *foldersv1.Folder {
		f := newFolder(name)
		f.Annotations = map[string]string{utils.AnnoKeyFolder: parent}
		return f
	}

	t.Run("a selection with a folder under a terminating folder is rejected before anything is deleted", func(t *testing.T) {
		store := newStore(newFolder("a"), terminatingParent(), childOf("child", "parent"))
		store.unlisted = map[string]bool{"parent": true}
		_, err := deleter(t, store).DeleteCollection(ctxWithNamespace(), nil, &metav1.DeleteOptions{}, nil)
		require.True(t, apierrors.IsConflict(err), "got %v", err)
		require.ErrorContains(t, err, `folder "parent" is being deleted`)
		require.False(t, store.deletedCollection, "underlying collection delete must not run")
	})

	t.Run("a folder created under a terminating folder after the listing is rejected when it is about to be deleted", func(t *testing.T) {
		store := newStore(terminatingParent())
		store.unlisted = map[string]bool{"parent": true}
		_, err := deleter(t, store).DeleteCollection(ctxWithNamespace(), nil, &metav1.DeleteOptions{}, nil)
		require.NoError(t, err)
		require.NotNil(t, store.collectionValidation)

		err = store.collectionValidation(ctxWithNamespace(), childOf("late", "parent"))
		require.True(t, apierrors.IsConflict(err), "got %v", err)
	})

	t.Run("a walk that a backend error stopped rejects the delete as retryable", func(t *testing.T) {
		store := newStore(newFolder("grand"), childOf("parent", "grand"), childOf("child", "parent"))
		store.getErr = map[string]error{"grand": errors.New("storage unavailable")}
		_, err := deleter(t, store).DeleteCollection(ctxWithNamespace(), nil, &metav1.DeleteOptions{}, nil)
		require.True(t, apierrors.IsServiceUnavailable(err), "got %v", err)
		require.False(t, store.deletedCollection)
	})

	t.Run("the delete backstop sees a delete that started after the preflight", func(t *testing.T) {
		store := newStore(newFolder("parent"), childOf("one", "parent"), childOf("two", "parent"))
		_, err := deleter(t, store).DeleteCollection(ctxWithNamespace(), nil, &metav1.DeleteOptions{}, nil)
		require.NoError(t, err)

		require.NoError(t, store.collectionValidation(ctxWithNamespace(), store.existing["one"]))
		store.existing["parent"].Labels = map[string]string{utils.LabelKeyFolderTerminating: utils.LabelValueFolderTerminating}
		err = store.collectionValidation(ctxWithNamespace(), store.existing["two"])
		require.True(t, apierrors.IsConflict(err), "the sibling's allow is not reused, got %v", err)
	})

	t.Run("a parent that was missing is read again for a sibling", func(t *testing.T) {
		store := newStore(terminatingParent(), childOf("one", "parent"), childOf("two", "parent"))
		reads := 0
		store.beforeGet = func(name string) {
			if name != "parent" {
				return
			}
			reads++
			if reads == 1 {
				store.getErr = map[string]error{"parent": apierrors.NewNotFound(foldersv1.FolderResourceInfo.GroupResource(), "parent")}
			} else {
				store.getErr = nil
			}
		}
		store.unlisted = map[string]bool{"parent": true}
		_, err := deleter(t, store).DeleteCollection(ctxWithNamespace(), nil, &metav1.DeleteOptions{}, nil)
		require.True(t, apierrors.IsConflict(err), "got %v", err)
		require.False(t, store.deletedCollection)
	})

	t.Run("a selection with a folder a sync walk holds is rejected before anything is deleted", func(t *testing.T) {
		store := newStore(newFolder("a"), terminatingParent())
		_, err := deleter(t, store).DeleteCollection(ctxWithNamespace(), nil, &metav1.DeleteOptions{}, nil)
		require.True(t, apierrors.IsConflict(err), "got %v", err)
		require.ErrorContains(t, err, "already being deleted")
		require.False(t, store.deletedCollection)
	})

	t.Run("siblings share one read of their parent", func(t *testing.T) {
		store := newStore(newFolder("parent"), childOf("one", "parent"), childOf("two", "parent"), childOf("three", "parent"))
		gets := 0
		store.beforeGet = func(name string) {
			if name == "parent" {
				gets++
			}
		}
		_, err := deleter(t, store).DeleteCollection(ctxWithNamespace(), nil, &metav1.DeleteOptions{}, nil)
		require.NoError(t, err)
		require.Equal(t, 1, gets, "the preflight reads a shared parent once")
	})

	t.Run("a finalizer folder on a later page is found", func(t *testing.T) {
		store := newStore(newFolder("a"), newFolder("b"), finalizerFolder("c"))
		store.pageSize = 1
		_, err := deleter(t, store).DeleteCollection(ctxWithNamespace(), nil, &metav1.DeleteOptions{}, nil)
		require.True(t, apierrors.IsBadRequest(err), "got %v", err)
		require.False(t, store.deletedCollection)
	})

	t.Run("resource version constraints are accepted with a limit and reach the preflight", func(t *testing.T) {
		store := newStore(newFolder("a"), newFolder("b"))
		opts := &metainternalversion.ListOptions{Limit: 1, ResourceVersion: "7", ResourceVersionMatch: metav1.ResourceVersionMatchNotOlderThan}
		_, err := deleter(t, store).DeleteCollection(ctxWithNamespace(), nil, &metav1.DeleteOptions{}, opts)
		require.NoError(t, err)
		require.True(t, store.deletedCollection)
		require.Len(t, store.listCalls, 1)
		require.Equal(t, "7", store.listCalls[0].ResourceVersion)
		require.Equal(t, metav1.ResourceVersionMatchNotOlderThan, store.listCalls[0].ResourceVersionMatch)
	})

	t.Run("resource version constraints are not supported without a limit", func(t *testing.T) {
		for name, opts := range map[string]*metainternalversion.ListOptions{
			"resourceVersion":      {ResourceVersion: "7"},
			"resourceVersionMatch": {ResourceVersionMatch: metav1.ResourceVersionMatchExact},
			"negative limit":       {Limit: -1, ResourceVersion: "7", ResourceVersionMatch: metav1.ResourceVersionMatchExact},
		} {
			t.Run(name, func(t *testing.T) {
				store := newStore(newFolder("a"))
				_, err := deleter(t, store).DeleteCollection(ctxWithNamespace(), nil, &metav1.DeleteOptions{}, opts)
				require.True(t, apierrors.IsBadRequest(err), "got %v", err)
				require.False(t, store.deletedCollection)
				require.Empty(t, store.listCalls, "rejected before listing")
			})
		}
	})

	t.Run("a caller limit selects only the first page, as the registry does", func(t *testing.T) {
		store := newStore(newFolder("a"), finalizerFolder("b"))
		store.pageSize = 1
		_, err := deleter(t, store).DeleteCollection(ctxWithNamespace(), nil, &metav1.DeleteOptions{}, &metainternalversion.ListOptions{Limit: 1})
		require.NoError(t, err)
		require.True(t, store.deletedCollection)
	})

	t.Run("the preflight pages with the registry's page size unless the caller sets a limit", func(t *testing.T) {
		store := newStore(newFolder("a"))
		_, err := deleter(t, store).DeleteCollection(ctxWithNamespace(), nil, &metav1.DeleteOptions{}, nil)
		require.NoError(t, err)
		require.NotEmpty(t, store.listCalls)
		require.EqualValues(t, deleteCollectionPageSize, store.listCalls[0].Limit)

		store = newStore(newFolder("a"), newFolder("b"))
		_, err = deleter(t, store).DeleteCollection(ctxWithNamespace(), nil, &metav1.DeleteOptions{}, &metainternalversion.ListOptions{Limit: 1})
		require.NoError(t, err)
		require.EqualValues(t, 1, store.listCalls[0].Limit)
	})

	t.Run("folders without the finalizer are forwarded", func(t *testing.T) {
		store := newStore(newFolder("a"), newFolder("b"))
		store.pageSize = 1
		_, err := deleter(t, store).DeleteCollection(ctxWithNamespace(), nil, &metav1.DeleteOptions{}, nil)
		require.NoError(t, err)
		require.True(t, store.deletedCollection)
	})

	t.Run("a list error is returned and nothing is deleted", func(t *testing.T) {
		store := &watchableFolderStorage{fakeFolderStorage: &fakeFolderStorage{}}
		setAsyncCascadeDeleteOff(t)
		c := cascadeCollectionDeleter{lister: failingLister{}, inner: store, newAncestorCheck: (&cascadeDeleteStorage{Storage: store}).newCollectionAncestorCheck}
		_, err := c.DeleteCollection(ctxWithNamespace(), nil, &metav1.DeleteOptions{}, nil)
		require.Error(t, err)
		require.False(t, store.deletedCollection)
	})

	t.Run("a list without list metadata fails closed", func(t *testing.T) {
		store := &watchableFolderStorage{fakeFolderStorage: &fakeFolderStorage{}}
		setAsyncCascadeDeleteOff(t)
		c := cascadeCollectionDeleter{lister: noListMetaLister{}, inner: store, newAncestorCheck: (&cascadeDeleteStorage{Storage: store}).newCollectionAncestorCheck}
		_, err := c.DeleteCollection(ctxWithNamespace(), nil, &metav1.DeleteOptions{}, nil)
		require.Error(t, err)
		require.False(t, store.deletedCollection)
	})

	t.Run("a folder created after the listing is rejected when it is about to be deleted", func(t *testing.T) {
		store := newStore(newFolder("a"))
		_, err := deleter(t, store).DeleteCollection(ctxWithNamespace(), nil, &metav1.DeleteOptions{}, nil)
		require.NoError(t, err)
		require.NotNil(t, store.collectionValidation)

		err = store.collectionValidation(t.Context(), finalizerFolder("late"))
		require.True(t, apierrors.IsBadRequest(err), "got %v", err)
		require.NoError(t, store.collectionValidation(t.Context(), newFolder("plain")))
	})

	t.Run("the caller's own delete validation still runs", func(t *testing.T) {
		store := newStore(newFolder("a"))
		denied := errors.New("denied")
		var seen runtime.Object
		_, err := deleter(t, store).DeleteCollection(ctxWithNamespace(), func(_ context.Context, obj runtime.Object) error {
			seen = obj
			return denied
		}, &metav1.DeleteOptions{}, nil)
		require.NoError(t, err)

		plain := newFolder("plain")
		require.ErrorIs(t, store.collectionValidation(t.Context(), plain), denied)
		require.Same(t, plain, seen)
	})
}

// noListMetaLister returns a list with items but no readable list metadata.
type noListMetaLister struct{ rest.Lister }

type listWithoutMeta struct {
	metav1.TypeMeta
	Items []foldersv1.Folder
}

func (l *listWithoutMeta) DeepCopyObject() runtime.Object { return l }

func (noListMetaLister) List(context.Context, *metainternalversion.ListOptions) (runtime.Object, error) {
	return &listWithoutMeta{Items: []foldersv1.Folder{*newFolder("a")}}, nil
}

type failingLister struct{ rest.Lister }

func (failingLister) List(context.Context, *metainternalversion.ListOptions) (runtime.Object, error) {
	return nil, errors.New("list failed")
}

func TestCascadeDelete_OptionalInterfacesNotExposedWhenUnsupported(t *testing.T) {
	// Wrapped store lacks Watcher/CollectionDeleter: the wrapper must not advertise those verbs.
	s := newCascadeDeleteStorage(&fakeFolderStorage{}, &fakeCascadeSearcher{}, nilDashboardClient, nilVariableClient, nilVariableClient, nil, nil, nil, nil)

	_, isWatcher := s.(rest.Watcher)
	require.False(t, isWatcher)

	_, isCollectionDeleter := s.(rest.CollectionDeleter)
	require.False(t, isCollectionDeleter)
}

func TestCascadeDelete_SearchesRunUnderServiceIdentity(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	// The cascade search must run with an injected service identity, not the (unfiltered) request
	// context, so it enumerates resources the requester can't individually see.
	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	searcher := &fakeCascadeSearcher{dashboardsByFolder: map[string][]string{"root": {"dash-1"}}}
	s := &cascadeDeleteStorage{Storage: store, searcher: searcher, dashboardClient: nilDashboardClient, variableClient: nilVariableClient}

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
	require.NoError(t, err)

	require.NotNil(t, searcher.searchCtx)
	_, err = identity.GetRequester(searcher.searchCtx)
	require.NoError(t, err, "cascade search should carry the injected service identity")
}

func TestCascadeDelete_DisabledDelegates(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, false)

	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root"), "child": newFolder("child")}}
	searcher := &fakeCascadeSearcher{childrenByParent: map[string][]string{"root": {"child"}}}
	linkTree(store, searcher.childrenByParent)

	s := &cascadeDeleteStorage{Storage: store, searcher: searcher, dashboardClient: nilDashboardClient, variableClient: nilVariableClient}

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
	require.NoError(t, err)

	// With the flag off only the requested folder is deleted; no cascade, no stamping.
	require.Equal(t, []string{"root"}, store.deleted)
	require.Empty(t, store.stamped)
}

// setCascadeToggles sets the cascade-delete and async-cascade flags together; flag state is per
// (sub)test and a second call would replace the first.
func setCascadeToggles(t *testing.T, cascade, async bool) {
	t.Helper()
	setOpenFeatureToggles(t, map[string]bool{
		featuremgmt.FlagKubernetesFolderCascadeDelete:             cascade,
		featuremgmt.FlagFolderAsyncCascadeDeleteThroughController: async,
	})
}

func TestCascadeDelete_FinalizerFolderDelegates(t *testing.T) {
	setCascadeToggles(t, true, true)

	// A folder carrying the cascade finalizer is left to the cascade controller: the forced delete
	// only marks it terminating, with no synchronous walk of its subtree.
	root := newFolder("root")
	root.Finalizers = []string{foldersv1.CascadeDeleteFinalizer}
	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": root, "child": newFolder("child")}}
	searcher := &fakeCascadeSearcher{
		childrenByParent:   map[string][]string{"root": {"child"}},
		dashboardsByFolder: map[string][]string{"root": {"dash-1"}},
	}
	linkTree(store, searcher.childrenByParent)
	s, dyn := newDashboardCascade(store, searcher, unstructuredDashboard("default", "dash-1"))

	validated := false
	validate := func(context.Context, runtime.Object) error { validated = true; return nil }

	_, _, err := s.Delete(ctxWithNamespace(), "root", validate, forceDelete())
	require.NoError(t, err)
	require.True(t, validated, "delete validation must still run")
	require.Equal(t, []string{"root"}, store.deleted)
	require.Empty(t, store.stamped)
	require.Contains(t, store.existing, "child")

	gvr := dashv1.DashboardResourceInfo.GroupVersionResource()
	_, err = dyn.Resource(gvr).Namespace("default").Get(ctxWithNamespace(), "dash-1", metav1.GetOptions{})
	require.NoError(t, err, "dashboard must be left for the cascade controller")
}

func TestCascadeDelete_FinalizerFolderChecksContentsAccess(t *testing.T) {
	newStore := func() *fakeFolderStorage {
		root := newFolder("root")
		root.Finalizers = []string{foldersv1.CascadeDeleteFinalizer}
		return &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": root}}
	}

	t.Run("denied requester cannot mark the folder terminating", func(t *testing.T) {
		setCascadeToggles(t, true, true)
		store := newStore()
		access := &recordingAccessClient{allow: func(req authlib.CheckRequest, _ string) bool { return req.Resource != cascadeAlertRuleResource }}
		s := &cascadeDeleteStorage{Storage: store, accessClient: access}

		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
		require.True(t, apierrors.IsForbidden(err), "got %v", err)
		require.Empty(t, store.deleted, "the controller must never be handed a folder the requester may not empty")
	})

	t.Run("allowed requester delegates to the controller", func(t *testing.T) {
		setCascadeToggles(t, true, true)
		store := newStore()
		access := &recordingAccessClient{}
		s := &cascadeDeleteStorage{Storage: store, accessClient: access}

		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
		require.NoError(t, err)
		require.Equal(t, []string{"root"}, store.deleted)
		require.NotEmpty(t, access.checks)
	})

	t.Run("the authorized version is pinned as a precondition", func(t *testing.T) {
		setCascadeToggles(t, true, true)
		store := newStore()
		store.existing["root"].UID, store.existing["root"].ResourceVersion = "uid-1", "7"
		s := &cascadeDeleteStorage{Storage: store, accessClient: &recordingAccessClient{}}

		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
		require.NoError(t, err)
		pre := store.deleteOptions.Preconditions
		require.NotNil(t, pre)
		require.Equal(t, apitypes.UID("uid-1"), *pre.UID)
		require.Equal(t, "7", *pre.ResourceVersion)
	})

	t.Run("a change after the check fails the delete with a conflict", func(t *testing.T) {
		setCascadeToggles(t, true, true)
		store := newStore()
		store.existing["root"].UID, store.existing["root"].ResourceVersion = "uid-1", "7"
		store.beforeDelete = func() { store.existing["root"].ResourceVersion = "8" }
		s := &cascadeDeleteStorage{Storage: store, accessClient: &recordingAccessClient{}}

		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
		require.True(t, apierrors.IsConflict(err), "got %v", err)
		require.Empty(t, store.deleted)
	})

	t.Run("caller preconditions are kept, and a stale one is a conflict", func(t *testing.T) {
		setCascadeToggles(t, true, true)
		store := newStore()
		store.existing["root"].UID, store.existing["root"].ResourceVersion = "uid-1", "7"
		s := &cascadeDeleteStorage{Storage: store, accessClient: &recordingAccessClient{}}

		for _, pre := range []*metav1.Preconditions{
			{ResourceVersion: new("6")},
			{UID: new(apitypes.UID("other"))},
		} {
			opts := forceDelete()
			opts.Preconditions = pre
			_, _, err := s.Delete(ctxWithNamespace(), "root", nil, opts)
			require.True(t, apierrors.IsConflict(err), "got %v", err)
			require.Empty(t, store.deleted)
		}

		opts := forceDelete()
		opts.Preconditions = &metav1.Preconditions{ResourceVersion: new("7")}
		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, opts)
		require.NoError(t, err)
		require.Equal(t, []string{"root"}, store.deleted)
		require.Equal(t, apitypes.UID("uid-1"), *store.deleteOptions.Preconditions.UID, "the UID is pinned too")
		require.Nil(t, opts.Preconditions.UID, "the caller's options are not modified")
	})

	t.Run("a dry run runs the check and leaves the folder alone", func(t *testing.T) {
		setCascadeToggles(t, true, true)
		opts := forceDelete()
		opts.DryRun = []string{metav1.DryRunAll}

		denied := newStore()
		s := &cascadeDeleteStorage{Storage: denied, accessClient: &recordingAccessClient{allow: func(req authlib.CheckRequest, _ string) bool { return req.Resource != cascadeAlertRuleResource }}}
		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, opts)
		require.True(t, apierrors.IsForbidden(err), "got %v", err)

		allowed := newStore()
		s = &cascadeDeleteStorage{Storage: allowed, accessClient: &recordingAccessClient{}}
		_, _, err = s.Delete(ctxWithNamespace(), "root", nil, opts)
		require.NoError(t, err)
		require.Empty(t, allowed.deleted)
		require.Contains(t, allowed.existing, "root")
	})

	t.Run("without an access client the check is skipped, as in the synchronous path", func(t *testing.T) {
		setCascadeToggles(t, true, true)
		store := newStore()
		s := &cascadeDeleteStorage{Storage: store}

		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
		require.NoError(t, err)
		require.Equal(t, []string{"root"}, store.deleted)
	})

	t.Run("checks the requester even with the cascade flag off", func(t *testing.T) {
		// validateOnDelete allows a forced delete of a finalizer folder whatever the flag says.
		setCascadeToggles(t, false, true)
		store := newStore()
		access := &recordingAccessClient{allow: func(req authlib.CheckRequest, _ string) bool { return req.Resource != cascadeAlertRuleResource }}
		s := &cascadeDeleteStorage{Storage: store, accessClient: access}

		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
		require.True(t, apierrors.IsForbidden(err), "got %v", err)
		require.Empty(t, store.deleted)
	})

	// serviceCtx is the cascade controller's caller: an access policy with no folder permissions.
	serviceCtx := func() context.Context {
		return identity.WithRequester(apirequest.WithNamespace(t.Context(), "default"),
			&identity.StaticRequester{Type: authlib.TypeAccessPolicy, UserUID: "access-policy:grafana", Namespace: "default"})
	}
	// subfolderOf builds a store holding a finalizer subfolder under a parent, terminating or not.
	subfolderOf := func(terminatingParent bool) *fakeFolderStorage {
		parent := newFolder("parent")
		parent.Finalizers = []string{foldersv1.CascadeDeleteFinalizer}
		if terminatingParent {
			now := metav1.Now()
			parent.DeletionTimestamp = &now
		}
		child := newFolder("child")
		child.Finalizers = []string{foldersv1.CascadeDeleteFinalizer}
		child.Annotations = map[string]string{utils.AnnoKeyFolder: "parent"}
		return &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"parent": parent, "child": child}}
	}

	t.Run("a service deleting a subfolder of a terminating folder is not checked", func(t *testing.T) {
		// The controller carries out a delete authorized at the root; a service has no permissions to check.
		setCascadeToggles(t, false, false)
		store := subfolderOf(true)
		access := &recordingAccessClient{allow: func(authlib.CheckRequest, string) bool { return false }}
		s := &cascadeDeleteStorage{Storage: store, accessClient: access}

		_, _, err := s.Delete(serviceCtx(), "child", nil, forceDelete())
		require.NoError(t, err)
		require.Equal(t, []string{"child"}, store.deleted)
		require.Empty(t, access.checks)
	})

	t.Run("the exemption holds with the async flag on too, and the finalizer is kept with it off", func(t *testing.T) {
		for _, async := range []bool{true, false} {
			setCascadeToggles(t, false, async)
			store := subfolderOf(true)
			access := &recordingAccessClient{allow: func(authlib.CheckRequest, string) bool { return false }}
			s := &cascadeDeleteStorage{Storage: store, accessClient: access}

			_, _, err := s.Delete(serviceCtx(), "child", nil, forceDelete())
			require.NoError(t, err, "async=%v", async)
			require.Equal(t, []string{"child"}, store.deleted)
			require.Empty(t, access.checks)
			require.Zero(t, store.updates, "the finalizer is neither stamped nor stripped, async=%v", async)
		}
	})

	t.Run("a cascade already handed to the controller finishes after the async flag is turned off", func(t *testing.T) {
		setCascadeToggles(t, false, false)
		store := subfolderOf(true)
		store.existing["child"].Finalizers = nil
		searcher := &mockSearchClient{stats: &resourcepb.ResourceStatsResponse{Stats: []*resourcepb.ResourceStatsResponse_Stats{
			{Group: "dashboard.grafana.app", Resource: "dashboards", Count: 1},
		}}}
		validate := func(ctx context.Context, obj runtime.Object) error {
			return validateOnDelete(ctx, obj.(*foldersv1.Folder), searcher, forceDelete(), false, nil)
		}
		access := &recordingAccessClient{allow: func(authlib.CheckRequest, string) bool { return false }}
		s := &cascadeDeleteStorage{Storage: store, accessClient: access}

		_, _, err := s.Delete(serviceCtx(), "child", validate, forceDelete())
		require.NoError(t, err, "a non-empty subfolder is not refused")
		require.Equal(t, []string{foldersv1.CascadeDeleteFinalizer}, store.finalizersAtDelete["child"], "it is handed to the controller")
		require.Empty(t, access.checks)
	})

	t.Run("a service deleting a subfolder keeps the caller's version precondition", func(t *testing.T) {
		setCascadeToggles(t, false, true)
		store := subfolderOf(true)
		store.existing["child"].Finalizers = nil
		store.existing["child"].ResourceVersion = "3"
		s := &cascadeDeleteStorage{Storage: store}

		stale := "2"
		_, _, err := s.Delete(serviceCtx(), "child", nil, &metav1.DeleteOptions{Preconditions: &metav1.Preconditions{ResourceVersion: &stale}})
		require.True(t, apierrors.IsConflict(err), "got %v", err)
		require.Empty(t, store.deleted)
		require.Equal(t, "2", *store.deleteOptions.Preconditions.ResourceVersion)
	})

	t.Run("a user deleting a subfolder of a terminating folder is rejected", func(t *testing.T) {
		// Only a service is exempt: the subfolder of a cascade in progress belongs to that cascade.
		setCascadeToggles(t, false, true)
		store := subfolderOf(true)
		access := &recordingAccessClient{allow: func(authlib.CheckRequest, string) bool { return false }}
		s := &cascadeDeleteStorage{Storage: store, accessClient: access}

		_, _, err := s.Delete(ctxWithNamespace(), "child", nil, forceDelete())
		require.True(t, apierrors.IsConflict(err), "got %v", err)
		require.ErrorContains(t, err, `folder "parent" is being deleted`)
		require.Empty(t, store.deleted)
	})

	// requesterCtx is the user recorded as the requester of the parent's cascade, deleting through OBO.
	requesterCtx := func() context.Context {
		return identity.WithRequester(apirequest.WithNamespace(t.Context(), "default"),
			&identity.StaticRequester{Type: authlib.TypeUser, UserID: 42, UserUID: "u-42", Namespace: "default"})
	}
	recordRequester := func(store *fakeFolderStorage, sub, uid string) {
		store.existing["parent"].Status.CascadeDelete = &foldersv1.FolderCascadeDeleteStatus{Requester: &foldersv1.FolderCascadeDeleteRequester{
			Sub: sub, Identifier: uid, Type: foldersv1.FolderCascadeDeleteRequesterTypeUser,
		}}
	}

	t.Run("the requester deleting a subfolder of their terminating folder is not checked", func(t *testing.T) {
		for _, async := range []bool{true, false} {
			setCascadeToggles(t, false, async)
			store := subfolderOf(true)
			store.existing["child"].Finalizers = nil
			recordRequester(store, "user:42", "u-42")
			access := &recordingAccessClient{allow: func(authlib.CheckRequest, string) bool { return false }}
			s := &cascadeDeleteStorage{Storage: store, accessClient: access}

			_, _, err := s.Delete(requesterCtx(), "child", nil, forceDelete())
			require.NoError(t, err, "async=%v", async)
			require.Equal(t, []string{"child"}, store.deleted)
			require.Empty(t, access.checks)
			require.Equal(t, []string{foldersv1.CascadeDeleteFinalizer}, store.finalizersAtDelete["child"], "it is handed to the controller, async=%v", async)
		}
	})

	t.Run("the requester's subfolder delete is pinned to the version it was read at", func(t *testing.T) {
		setCascadeToggles(t, false, true)
		newStore := func() *fakeFolderStorage {
			store := subfolderOf(true)
			store.existing["child"].UID, store.existing["child"].ResourceVersion = "uid-c", "7"
			recordRequester(store, "user:42", "u-42")
			return store
		}

		replaced := newStore()
		replaced.beforeDelete = func() { replaced.existing["child"].ResourceVersion = "8" }
		s := &cascadeDeleteStorage{Storage: replaced, accessClient: &recordingAccessClient{}}
		_, _, err := s.Delete(requesterCtx(), "child", nil, &metav1.DeleteOptions{})
		require.True(t, apierrors.IsConflict(err), "got %v", err)
		require.Empty(t, replaced.deleted)

		// A retry on a child already terminating is pinned too, so a folder that took its name is left alone.
		retried := newStore()
		now := metav1.Now()
		retried.existing["child"].DeletionTimestamp = &now
		retried.beforeDelete = func() {
			replacement := newFolder("child")
			replacement.UID, replacement.ResourceVersion = "uid-new", "9"
			replacement.Annotations = map[string]string{utils.AnnoKeyFolder: "parent"}
			retried.existing["child"] = replacement
		}
		s = &cascadeDeleteStorage{Storage: retried, accessClient: &recordingAccessClient{}}
		_, _, err = s.Delete(requesterCtx(), "child", nil, &metav1.DeleteOptions{})
		require.True(t, apierrors.IsConflict(err), "got %v", err)
		require.Empty(t, retried.deleted)
		require.Nil(t, retried.existing["child"].DeletionTimestamp, "the replacement is left untouched")

		kept := newStore()
		s = &cascadeDeleteStorage{Storage: kept, accessClient: &recordingAccessClient{}}
		opts := &metav1.DeleteOptions{Preconditions: &metav1.Preconditions{ResourceVersion: new("7")}}
		_, _, err = s.Delete(requesterCtx(), "child", nil, opts)
		require.NoError(t, err)
		require.Equal(t, []string{"child"}, kept.deleted)
		require.Equal(t, apitypes.UID("uid-c"), *kept.deleteOptions.Preconditions.UID, "the UID is pinned too")
		require.Nil(t, opts.Preconditions.UID, "the caller's options are not modified")
		//nolint:staticcheck // SA1019: the field the handler reads to answer 202.
		require.False(t, ptr.Deref(opts.OrphanDependents, true), "the caller's options still get the 202 marker")
	})

	t.Run("the requester is not exempt under a parent held by another finalizer", func(t *testing.T) {
		// Terminating alone is not the cascade: only the cascade finalizer hands the subtree to the controller.
		setCascadeToggles(t, false, true)
		store := subfolderOf(true)
		store.existing["parent"].Finalizers = []string{"example.com/other"}
		recordRequester(store, "user:42", "u-42")
		access := &recordingAccessClient{allow: func(authlib.CheckRequest, string) bool { return false }}
		s := &cascadeDeleteStorage{Storage: store, accessClient: access}

		_, _, err := s.Delete(requesterCtx(), "child", nil, forceDelete())
		require.True(t, apierrors.IsForbidden(err), "got %v", err)
		require.Empty(t, store.deleted)
		require.Nil(t, store.existing["child"].DeletionTimestamp, "the child is left untouched")
	})

	t.Run("a user who may not read the parent is checked, not refused", func(t *testing.T) {
		// A grant scoped to the folder being deleted says nothing about its parent.
		setCascadeToggles(t, false, true)
		store := subfolderOf(false)
		store.userGetErr = map[string]error{"parent": apierrors.NewForbidden(foldersv1.FolderResourceInfo.GroupResource(), "parent", errors.New("denied"))}
		access := &recordingAccessClient{}
		s := &cascadeDeleteStorage{Storage: store, accessClient: access}

		_, _, err := s.Delete(requesterCtx(), "child", nil, forceDelete())
		require.NoError(t, err)
		require.Equal(t, []string{"child"}, store.deleted)
		require.NotEmpty(t, access.checks, "not exempt, so the contents are checked")
	})

	t.Run("a recorded requester does not exempt another user", func(t *testing.T) {
		// The caller is user:42 / u-42; a match on only one of the two fields is another identity.
		for _, recorded := range [][2]string{{"user:7", "u-7"}, {"user:42", "u-7"}, {"user:7", "u-42"}} {
			setCascadeToggles(t, false, true)
			store := subfolderOf(true)
			recordRequester(store, recorded[0], recorded[1])
			access := &recordingAccessClient{allow: func(authlib.CheckRequest, string) bool { return false }}
			s := &cascadeDeleteStorage{Storage: store, accessClient: access}

			_, _, err := s.Delete(requesterCtx(), "child", nil, forceDelete())
			require.True(t, apierrors.IsConflict(err), "recorded %v: got %v", recorded, err)
			require.Empty(t, store.deleted)
		}
	})

	t.Run("a user is still checked when the parent is gone", func(t *testing.T) {
		// The terminating check lets the delete through when the parent is gone, so the
		// contents check must still run after it.
		setCascadeToggles(t, false, true)
		store := subfolderOf(true)
		delete(store.existing, "parent")
		access := &recordingAccessClient{allow: func(authlib.CheckRequest, string) bool { return false }}
		s := &cascadeDeleteStorage{Storage: store, accessClient: access}

		_, _, err := s.Delete(ctxWithNamespace(), "child", nil, forceDelete())
		require.True(t, apierrors.IsForbidden(err), "got %v", err)
		require.Empty(t, store.deleted)
		require.NotEmpty(t, access.checks)
	})

	t.Run("the requester is not exempt when the parent is not terminating", func(t *testing.T) {
		setCascadeToggles(t, false, true)
		store := subfolderOf(false)
		recordRequester(store, "user:42", "u-42")
		access := &recordingAccessClient{allow: func(authlib.CheckRequest, string) bool { return false }}
		s := &cascadeDeleteStorage{Storage: store, accessClient: access}

		_, _, err := s.Delete(requesterCtx(), "child", nil, forceDelete())
		require.True(t, apierrors.IsForbidden(err), "got %v", err)
		require.Empty(t, store.deleted)
	})

	t.Run("a failure reading the parent is returned, not reported as a permission failure", func(t *testing.T) {
		setCascadeToggles(t, false, false)
		store := subfolderOf(true)
		boom := errors.New("storage unavailable")
		store.getErr = map[string]error{"parent": boom}
		access := &recordingAccessClient{allow: func(authlib.CheckRequest, string) bool { return false }}
		s := &cascadeDeleteStorage{Storage: store, accessClient: access}

		_, _, err := s.Delete(serviceCtx(), "child", nil, forceDelete())
		require.ErrorIs(t, err, boom)
		require.False(t, apierrors.IsForbidden(err))
		require.Empty(t, store.deleted)
		require.Empty(t, access.checks)
	})

	t.Run("a service deleting a subfolder whose parent is gone is checked", func(t *testing.T) {
		setCascadeToggles(t, false, true)
		store := subfolderOf(true)
		delete(store.existing, "parent")
		access := &recordingAccessClient{allow: func(authlib.CheckRequest, string) bool { return false }}
		s := &cascadeDeleteStorage{Storage: store, accessClient: access}

		_, _, err := s.Delete(serviceCtx(), "child", nil, forceDelete())
		require.True(t, apierrors.IsForbidden(err), "got %v", err)
		require.Empty(t, store.deleted)
	})

	t.Run("a service deleting a root folder is checked like a user", func(t *testing.T) {
		setCascadeToggles(t, false, true)
		store := newStore()
		access := &recordingAccessClient{allow: func(authlib.CheckRequest, string) bool { return false }}
		s := &cascadeDeleteStorage{Storage: store, accessClient: access}

		_, _, err := s.Delete(serviceCtx(), "root", nil, forceDelete())
		require.True(t, apierrors.IsForbidden(err), "got %v", err)
		require.Empty(t, store.deleted)
	})

	t.Run("a service deleting a subfolder of a folder that is not terminating is checked", func(t *testing.T) {
		setCascadeToggles(t, false, true)
		store := subfolderOf(false)
		access := &recordingAccessClient{allow: func(authlib.CheckRequest, string) bool { return false }}
		s := &cascadeDeleteStorage{Storage: store, accessClient: access}

		_, _, err := s.Delete(serviceCtx(), "child", nil, forceDelete())
		require.True(t, apierrors.IsForbidden(err), "got %v", err)
		require.Empty(t, store.deleted)
	})
}

// recordingAccessClient records Check calls and optionally filters by allow.
type recordingAccessClient struct {
	users  []authlib.AuthInfo
	checks []contentsAccessCheck
	allow  func(req authlib.CheckRequest, folder string) bool
	err    error
}

func (c *recordingAccessClient) Check(_ context.Context, user authlib.AuthInfo, req authlib.CheckRequest, folder string) (authlib.CheckResponse, error) {
	c.users = append(c.users, user)
	c.checks = append(c.checks, contentsAccessCheck{req: req, folder: folder})
	if c.err != nil {
		return authlib.CheckResponse{}, c.err
	}
	allowed := true
	if c.allow != nil {
		allowed = c.allow(req, folder)
	}
	return authlib.CheckResponse{Allowed: allowed}, nil
}

func (c *recordingAccessClient) BatchCheck(context.Context, authlib.AuthInfo, authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
	return authlib.BatchCheckResponse{}, nil
}

func (c *recordingAccessClient) Compile(context.Context, authlib.AuthInfo, authlib.ListRequest) (authlib.ItemChecker, authlib.Zookie, error) {
	return func(string, string) bool { return false }, authlib.NoopZookie{}, nil
}

func TestCascadeDelete_RejectsDeleteUnderTerminatingAncestor(t *testing.T) {
	// grand (top) <- parent <- child; each case deletes child.
	tree := func() *fakeFolderStorage {
		grand := newFolder("grand")
		parent := newFolder("parent")
		parent.Annotations = map[string]string{utils.AnnoKeyFolder: "grand"}
		child := newFolder("child")
		child.Annotations = map[string]string{utils.AnnoKeyFolder: "parent"}
		return &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"grand": grand, "parent": parent, "child": child}}
	}
	finalizing := func(f *foldersv1.Folder) {
		now := metav1.Now()
		f.DeletionTimestamp = &now
		f.Finalizers = []string{foldersv1.CascadeDeleteFinalizer}
	}
	requireTerminating := func(t *testing.T, err error, store *fakeFolderStorage, want string) {
		t.Helper()
		require.True(t, apierrors.IsConflict(err), "want a conflict, got %v", err)
		require.ErrorContains(t, err, want)
		require.Empty(t, store.deleted)
	}

	t.Run("a grandparent with the terminating label rejects the delete", func(t *testing.T) {
		setCascadeToggles(t, false, false)
		store := tree()
		store.existing["grand"].Labels = map[string]string{utils.LabelKeyFolderTerminating: utils.LabelValueFolderTerminating}
		s := &cascadeDeleteStorage{Storage: store}

		_, _, err := s.Delete(ctxWithNamespace(), "child", nil, &metav1.DeleteOptions{})
		requireTerminating(t, err, store, `folder "parent" is inside a folder that is being deleted`)
	})

	t.Run("deleting again a folder that is already being deleted is not refused", func(t *testing.T) {
		// A client retrying its own delete changes nothing in the tree, whoever started the parent's.
		setCascadeToggles(t, false, true)
		store := tree()
		finalizing(store.existing["parent"])
		finalizing(store.existing["child"])
		s := &cascadeDeleteStorage{Storage: store}

		_, _, err := s.Delete(ctxWithNamespace(), "child", nil, forceDelete())
		require.NoError(t, err)
	})

	t.Run("a backend error reading a folder above rejects the delete as retryable", func(t *testing.T) {
		setCascadeToggles(t, false, false)
		store := tree()
		store.getErr = map[string]error{"grand": errors.New("storage unavailable")}
		s := &cascadeDeleteStorage{Storage: store}

		_, _, err := s.Delete(ctxWithNamespace(), "child", nil, &metav1.DeleteOptions{})
		require.True(t, apierrors.IsServiceUnavailable(err), "got %v", err)
		require.Empty(t, store.deleted)
	})

	t.Run("a refused service-identity read of a folder above fails the delete", func(t *testing.T) {
		setCascadeToggles(t, false, false)
		store := tree()
		store.getErr = map[string]error{"grand": apierrors.NewForbidden(foldersv1.FolderResourceInfo.GroupResource(), "grand", errors.New("denied"))}
		s := &cascadeDeleteStorage{Storage: store}

		_, _, err := s.Delete(ctxWithNamespace(), "child", nil, &metav1.DeleteOptions{})
		require.True(t, apierrors.IsInternalError(err), "got %v", err)
		require.Empty(t, store.deleted)
	})

	t.Run("a request that ends mid-check returns its own cancellation, not a 503", func(t *testing.T) {
		setCascadeToggles(t, false, false)
		store := tree()
		ctx, cancel := context.WithCancel(ctxWithNamespace())
		store.beforeGet = func(name string) {
			if name == "grand" {
				cancel()
				store.getErr = map[string]error{"grand": apierrors.NewInternalError(errors.New("canceled"))}
			}
		}
		s := &cascadeDeleteStorage{Storage: store}

		_, _, err := s.Delete(ctx, "child", nil, &metav1.DeleteOptions{})
		require.ErrorIs(t, err, context.Canceled)
		require.Empty(t, store.deleted)
	})

	t.Run("a plain delete of a folder a sync walk holds is refused", func(t *testing.T) {
		// It would delete the folder under the walk, once the walk has emptied it.
		setCascadeToggles(t, false, false)
		store := tree()
		store.existing["grand"].Labels = map[string]string{utils.LabelKeyFolderTerminating: utils.LabelValueFolderTerminating}
		s := &cascadeDeleteStorage{Storage: store}

		_, _, err := s.Delete(ctxWithNamespace(), "grand", nil, &metav1.DeleteOptions{})
		require.True(t, apierrors.IsConflict(err), "got %v", err)
		require.ErrorContains(t, err, "already being deleted")
		require.Empty(t, store.deleted)
	})

	t.Run("a folder being deleted without the cascade finalizer is still checked", func(t *testing.T) {
		// Only a folder the async cascade holds is exempt.
		setCascadeToggles(t, false, false)
		store := tree()
		store.existing["grand"].Labels = map[string]string{utils.LabelKeyFolderTerminating: utils.LabelValueFolderTerminating}
		now := metav1.Now()
		store.existing["child"].DeletionTimestamp = &now
		store.existing["child"].Finalizers = []string{"other"}
		s := &cascadeDeleteStorage{Storage: store}

		_, _, err := s.Delete(ctxWithNamespace(), "child", nil, &metav1.DeleteOptions{})
		require.True(t, apierrors.IsConflict(err), "got %v", err)
		require.ErrorContains(t, err, `folder "parent" is inside a folder that is being deleted`)
	})

	t.Run("a delete at the top reads no folder above", func(t *testing.T) {
		setCascadeToggles(t, false, false)
		store := tree()
		var gets []string
		store.beforeGet = func(name string) { gets = append(gets, name) }
		s := &cascadeDeleteStorage{Storage: store}

		_, _, err := s.Delete(ctxWithNamespace(), "grand", nil, &metav1.DeleteOptions{})
		require.NoError(t, err)
		require.Equal(t, []string{"grand"}, gets)
	})

	t.Run("a delete with no terminating ancestor proceeds", func(t *testing.T) {
		setCascadeToggles(t, false, false)
		store := tree()
		s := &cascadeDeleteStorage{Storage: store}

		_, _, err := s.Delete(ctxWithNamespace(), "child", nil, &metav1.DeleteOptions{})
		require.NoError(t, err)
		require.Equal(t, []string{"child"}, store.deleted)
	})
}

func TestCheckFolderContentsAccess(t *testing.T) {
	user := &identity.StaticRequester{}
	folderGVR := foldersv1.FolderResourceInfo.GroupVersionResource()
	varGVR := dashv2beta1.VariableResourceInfo.GroupVersionResource()
	dashGVR := dashv1.DashboardResourceInfo.GroupVersionResource()
	dashCheck := contentsAccessCheck{authlib.CheckRequest{Namespace: "default", Verb: utils.VerbDelete, Group: dashGVR.Group, Resource: dashGVR.Resource}, "folder"}
	folderDeleteCheck := contentsAccessCheck{authlib.CheckRequest{Namespace: "default", Verb: utils.VerbDelete, Group: folderGVR.Group, Resource: folderGVR.Resource, Name: "folder"}, "parent"}

	t.Run("nil accessClient is a no-op", func(t *testing.T) {
		s := &cascadeDeleteStorage{}
		require.NoError(t, s.checkFolderContentsAccess(t.Context(), user, "default", "folder", "parent"))
	})

	t.Run("without global variables, checks alert.rules:delete, folders:write, dashboards:delete and folders:delete only", func(t *testing.T) {
		setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagGrafanaDashboardGlobalVariables: false})
		ac := &recordingAccessClient{}
		s := &cascadeDeleteStorage{accessClient: ac}
		require.NoError(t, s.checkFolderContentsAccess(t.Context(), user, "default", "folder", "parent"))
		require.Equal(t, []contentsAccessCheck{
			{authlib.CheckRequest{Namespace: "default", Verb: utils.VerbDelete, Group: cascadeAlertRuleGroup, Resource: cascadeAlertRuleResource}, "folder"},
			{authlib.CheckRequest{Namespace: "default", Verb: utils.VerbUpdate, Group: folderGVR.Group, Resource: folderGVR.Resource, Name: "folder"}, "parent"},
			dashCheck,
			folderDeleteCheck,
		}, ac.checks)
	})

	t.Run("with global variables, also checks variables:delete on the folder", func(t *testing.T) {
		setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagGrafanaDashboardGlobalVariables: true})
		ac := &recordingAccessClient{}
		s := &cascadeDeleteStorage{accessClient: ac}
		require.NoError(t, s.checkFolderContentsAccess(t.Context(), user, "default", "folder", "parent"))
		require.Equal(t, []contentsAccessCheck{
			{authlib.CheckRequest{Namespace: "default", Verb: utils.VerbDelete, Group: cascadeAlertRuleGroup, Resource: cascadeAlertRuleResource}, "folder"},
			{authlib.CheckRequest{Namespace: "default", Verb: utils.VerbUpdate, Group: folderGVR.Group, Resource: folderGVR.Resource, Name: "folder"}, "parent"},
			dashCheck,
			folderDeleteCheck,
			{authlib.CheckRequest{Namespace: "default", Verb: utils.VerbDelete, Group: varGVR.Group, Resource: varGVR.Resource}, "folder"},
		}, ac.checks)
	})

	nbGVR := dashv2beta1.NotebookResourceInfo.GroupVersionResource()
	nbDeleteCheck := contentsAccessCheck{authlib.CheckRequest{Namespace: "default", Verb: utils.VerbDelete, Group: nbGVR.Group, Resource: nbGVR.Resource}, "folder"}
	denyNotebooks := func(req authlib.CheckRequest, _ string) bool { return req.Resource != nbGVR.Resource }

	t.Run("with notebooks in the folder, also checks notebooks:delete on it", func(t *testing.T) {
		setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagGrafanaDashboardGlobalVariables: false, featuremgmt.FlagDashboardNotebooks: true})
		ac := &recordingAccessClient{}
		searcher := &fakeCascadeSearcher{notebooksByFolder: map[string][]string{"folder": {"nb-1"}}}
		s := &cascadeDeleteStorage{accessClient: ac, searcher: searcher}
		require.NoError(t, s.checkFolderContentsAccess(t.Context(), user, "default", "folder", "parent"))
		require.Equal(t, nbDeleteCheck, ac.checks[len(ac.checks)-1])
	})

	t.Run("denies when notebooks:delete is not allowed and the folder holds notebooks", func(t *testing.T) {
		setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagGrafanaDashboardGlobalVariables: false, featuremgmt.FlagDashboardNotebooks: true})
		ac := &recordingAccessClient{allow: denyNotebooks}
		searcher := &fakeCascadeSearcher{notebooksByFolder: map[string][]string{"folder": {"nb-1"}}}
		s := &cascadeDeleteStorage{accessClient: ac, searcher: searcher}
		err := s.checkFolderContentsAccess(t.Context(), user, "default", "folder", "parent")
		require.True(t, apierrors.IsForbidden(err), "got %v", err)
	})

	t.Run("a subtree without notebooks does not need notebooks:delete", func(t *testing.T) {
		setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagGrafanaDashboardGlobalVariables: false, featuremgmt.FlagDashboardNotebooks: true})
		ac := &recordingAccessClient{allow: denyNotebooks}
		// A notebook elsewhere must not count.
		searcher := &fakeCascadeSearcher{
			childrenByParent:  map[string][]string{"folder": {"child"}, "child": {"grandchild"}},
			notebooksByFolder: map[string][]string{"unrelated": {"nb-1"}},
		}
		s := &cascadeDeleteStorage{accessClient: ac, searcher: searcher}
		require.NoError(t, s.checkFolderContentsAccess(t.Context(), user, "default", "folder", "parent"))
		for _, c := range ac.checks {
			require.NotEqual(t, nbGVR.Resource, c.req.Resource, "no notebooks:delete check")
		}
	})

	t.Run("a notebook only in a deeper subfolder still needs notebooks:delete", func(t *testing.T) {
		setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagGrafanaDashboardGlobalVariables: false, featuremgmt.FlagDashboardNotebooks: true})
		ac := &recordingAccessClient{allow: denyNotebooks}
		searcher := &fakeCascadeSearcher{
			childrenByParent:  map[string][]string{"folder": {"child"}, "child": {"grandchild"}},
			notebooksByFolder: map[string][]string{"grandchild": {"nb-deep"}},
		}
		s := &cascadeDeleteStorage{accessClient: ac, searcher: searcher}
		err := s.checkFolderContentsAccess(t.Context(), user, "default", "folder", "parent")
		require.True(t, apierrors.IsForbidden(err), "got %v", err)
	})

	t.Run("finds notebooks across several pages of child folders", func(t *testing.T) {
		setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagGrafanaDashboardGlobalVariables: false, featuremgmt.FlagDashboardNotebooks: true})
		prev := childFolderPageSize
		childFolderPageSize = 2
		t.Cleanup(func() { childFolderPageSize = prev })
		ac := &recordingAccessClient{allow: denyNotebooks}
		searcher := &fakeCascadeSearcher{
			childrenByParent:  map[string][]string{"folder": {"c1", "c2", "c3", "c4", "c5"}},
			notebooksByFolder: map[string][]string{"c5": {"nb-last"}},
		}
		s := &cascadeDeleteStorage{accessClient: ac, searcher: searcher}
		err := s.checkFolderContentsAccess(t.Context(), user, "default", "folder", "parent")
		require.True(t, apierrors.IsForbidden(err), "got %v", err)
	})

	t.Run("searches as the service identity so notebooks the requester cannot read still count", func(t *testing.T) {
		setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagGrafanaDashboardGlobalVariables: false, featuremgmt.FlagDashboardNotebooks: true})
		searcher := &fakeCascadeSearcher{}
		s := &cascadeDeleteStorage{accessClient: &recordingAccessClient{}, searcher: searcher}
		require.NoError(t, s.checkFolderContentsAccess(t.Context(), user, "default", "folder", "parent"))
		require.True(t, identity.IsServiceIdentity(searcher.searchCtx), "the probe must not run as the requester")
	})

	t.Run("fails closed when the notebook search fails", func(t *testing.T) {
		setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagGrafanaDashboardGlobalVariables: false, featuremgmt.FlagDashboardNotebooks: true})
		searcher := &fakeCascadeSearcher{errByResource: map[string]error{nbGVR.Resource: errors.New("search down")}}
		s := &cascadeDeleteStorage{accessClient: &recordingAccessClient{allow: denyNotebooks}, searcher: searcher}
		err := s.checkFolderContentsAccess(t.Context(), user, "default", "folder", "parent")
		require.ErrorContains(t, err, "search down")
	})

	t.Run("does not check notebooks:delete while notebooks are disabled, so roles without it are not refused", func(t *testing.T) {
		setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagGrafanaDashboardGlobalVariables: false, featuremgmt.FlagDashboardNotebooks: false})
		nbGVR := dashv2beta1.NotebookResourceInfo.GroupVersionResource()
		ac := &recordingAccessClient{allow: func(req authlib.CheckRequest, _ string) bool {
			return req.Resource != nbGVR.Resource
		}}
		s := &cascadeDeleteStorage{accessClient: ac}
		require.NoError(t, s.checkFolderContentsAccess(t.Context(), user, "default", "folder", "parent"))
	})

	t.Run("root folder uses General as the folders:write parent, folder UID for variables", func(t *testing.T) {
		setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagGrafanaDashboardGlobalVariables: true})
		ac := &recordingAccessClient{}
		s := &cascadeDeleteStorage{accessClient: ac}
		require.NoError(t, s.checkFolderContentsAccess(t.Context(), user, "default", "root", ""))
		require.Equal(t, folder.GeneralFolderUID, ac.checks[1].folder)
		require.Equal(t, "root", ac.checks[2].folder, "dashboards")
		require.Equal(t, folder.GeneralFolderUID, ac.checks[3].folder, "folders:delete")
		require.Equal(t, "root", ac.checks[4].folder, "variables")
	})

	t.Run("denies when dashboards:delete is not allowed", func(t *testing.T) {
		setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagGrafanaDashboardGlobalVariables: false})
		ac := &recordingAccessClient{allow: func(req authlib.CheckRequest, _ string) bool {
			return req.Resource != dashGVR.Resource
		}}
		s := &cascadeDeleteStorage{accessClient: ac}
		err := s.checkFolderContentsAccess(t.Context(), user, "default", "folder", "parent")
		require.True(t, apierrors.IsForbidden(err))
	})

	t.Run("denies when alert.rules:delete is not allowed", func(t *testing.T) {
		setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagGrafanaDashboardGlobalVariables: false})
		ac := &recordingAccessClient{allow: func(req authlib.CheckRequest, _ string) bool {
			return req.Resource != cascadeAlertRuleResource
		}}
		s := &cascadeDeleteStorage{accessClient: ac}
		err := s.checkFolderContentsAccess(t.Context(), user, "default", "folder", "parent")
		require.True(t, apierrors.IsForbidden(err))
	})

	t.Run("denies when folders:write is not allowed", func(t *testing.T) {
		setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagGrafanaDashboardGlobalVariables: false})
		ac := &recordingAccessClient{allow: func(req authlib.CheckRequest, _ string) bool {
			return req.Resource != folderGVR.Resource || req.Verb != utils.VerbUpdate
		}}
		s := &cascadeDeleteStorage{accessClient: ac}
		err := s.checkFolderContentsAccess(t.Context(), user, "default", "folder", "parent")
		require.True(t, apierrors.IsForbidden(err))
	})

	t.Run("denies when folders:delete is not allowed", func(t *testing.T) {
		setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagGrafanaDashboardGlobalVariables: false})
		ac := &recordingAccessClient{allow: func(req authlib.CheckRequest, _ string) bool {
			return req.Resource != folderGVR.Resource || req.Verb != utils.VerbDelete
		}}
		s := &cascadeDeleteStorage{accessClient: ac}
		err := s.checkFolderContentsAccess(t.Context(), user, "default", "folder", "parent")
		require.True(t, apierrors.IsForbidden(err))
	})

	t.Run("denies when variables:delete is not allowed", func(t *testing.T) {
		setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagGrafanaDashboardGlobalVariables: true})
		ac := &recordingAccessClient{allow: func(req authlib.CheckRequest, _ string) bool {
			return req.Resource != varGVR.Resource
		}}
		s := &cascadeDeleteStorage{accessClient: ac}
		err := s.checkFolderContentsAccess(t.Context(), user, "default", "folder", "parent")
		require.True(t, apierrors.IsForbidden(err))
	})

	t.Run("surfaces Check transport error as is, not as a denial", func(t *testing.T) {
		setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagGrafanaDashboardGlobalVariables: false})
		boom := errors.New("boom")
		s := &cascadeDeleteStorage{accessClient: &recordingAccessClient{err: boom}}
		err := s.checkFolderContentsAccess(t.Context(), user, "default", "folder", "parent")
		require.ErrorIs(t, err, boom)
		require.False(t, apierrors.IsForbidden(err))
	})
}

func TestCascadeDelete_ForbiddenWithoutFoldersDelete(t *testing.T) {
	for _, deniedFolder := range []string{"root", "child"} {
		t.Run(deniedFolder, func(t *testing.T) {
			setOpenFeatureToggles(t, map[string]bool{featuremgmt.FlagKubernetesFolderCascadeDelete: true})
			store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root"), "child": newFolder("child")}}
			ac := &recordingAccessClient{allow: func(req authlib.CheckRequest, _ string) bool {
				return req.Resource != "folders" || req.Verb != utils.VerbDelete || req.Name != deniedFolder
			}}
			searcher := &fakeCascadeSearcher{childrenByParent: map[string][]string{"root": {"child"}}}
			linkTree(store, searcher.childrenByParent)
			s, _ := newDashboardCascade(store, searcher)
			contents := &recordingContentsDeleter{}
			s.accessClient, s.contentsDeleter = ac, contents

			_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
			require.True(t, apierrors.IsForbidden(err), "%v", err)
			require.NotContains(t, store.stamped, deniedFolder)
			require.Empty(t, store.deleted)
			require.Empty(t, contents.folders)
		})
	}
}

func TestCascadeDelete_ForbiddenWithoutVariablesDelete(t *testing.T) {
	for _, deniedResource := range []string{dashv2beta1.VariableResourceInfo.GroupVersionResource().Resource, cascadeAlertRuleResource, dashv1.DashboardResourceInfo.GroupVersionResource().Resource} {
		for _, deniedFolder := range []string{"root", "child"} {
			t.Run(deniedResource+"/"+deniedFolder, func(t *testing.T) {
				setOpenFeatureToggles(t, map[string]bool{
					featuremgmt.FlagKubernetesFolderCascadeDelete:   true,
					featuremgmt.FlagGrafanaDashboardGlobalVariables: true,
				})
				store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root"), "child": newFolder("child")}}
				ac := &recordingAccessClient{allow: func(req authlib.CheckRequest, folder string) bool {
					return req.Resource != deniedResource || folder != deniedFolder
				}}
				var recorded []string
				wrapped := &pendingDeleteStorage{Storage: store, authorize: allowPendingDelete, enabled: func(context.Context) bool { return true }, record: func(_ context.Context, f *foldersv1.Folder) error {
					recorded = append(recorded, f.Name)
					return nil
				}}
				searcher := &fakeCascadeSearcher{childrenByParent: map[string][]string{"root": {"child"}}}
				linkTree(store, searcher.childrenByParent)
				s, _ := newDashboardCascade(wrapped, searcher)
				contents := &recordingContentsDeleter{}
				s.accessClient, s.contentsDeleter = ac, contents
				ctx := ctxWithNamespace()
				user, err := identity.GetRequester(ctx)
				require.NoError(t, err)
				_, _, err = s.Delete(ctx, "root", nil, forceDelete())
				require.True(t, apierrors.IsForbidden(err), "%v", err)
				require.NotContains(t, store.stamped, deniedFolder)
				require.Empty(t, store.deleted, "folder must not be deleted when contained-resource deletion is denied")
				require.Empty(t, contents.folders)
				if deniedFolder == "root" {
					require.Empty(t, recorded)
					require.Empty(t, searcher.requests)
				} else {
					require.Equal(t, []string{"root"}, recorded, "only the authorized ancestor may have intent")
					require.Len(t, searcher.requests, 1)
				}
				for _, caller := range ac.users {
					require.Same(t, user, caller)
				}
			})
		}
	}
}

func TestCascadeDelete_DeletesDashboardPreferencesOfEveryFolder(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{
		"root": newFolder("root"), "child": newFolder("child"), "leaf": newFolder("leaf"),
	}}
	searcher := &fakeCascadeSearcher{childrenByParent: map[string][]string{"root": {"child"}, "child": {"leaf"}}}
	linkTree(store, searcher.childrenByParent)
	s, dyn := newDashboardPreferencesCascade(t, store, searcher, "folder-root", "folder-child", "folder-leaf", "folder-other")

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
	require.NoError(t, err)
	require.Equal(t, []string{"leaf", "child", "root"}, store.deleted)

	// The fake folder store runs no AfterDelete, so these are the cascade's own deletes: one per folder.
	var deleted []string
	for _, a := range dyn.Actions() {
		if d, ok := a.(k8stesting.DeleteAction); ok && d.GetResource() == prefsGVR {
			deleted = append(deleted, d.GetName())
		}
	}
	require.Equal(t, []string{"folder-leaf", "folder-child", "folder-root"}, deleted)

	for _, name := range []string{"folder-root", "folder-child", "folder-leaf"} {
		requireDashboardPreferencesGone(t, dyn, "default", name)
	}
	requireDashboardPreferencesStored(t, dyn, "default", "folder-other")
}

func TestCascadeDelete_DeletesDashboardPreferencesBeforeTheFolder(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	s, dyn := newDashboardPreferencesCascade(t, store, &fakeCascadeSearcher{}, "folder-root")

	var stillThere bool
	dyn.PrependReactor("delete", "dashboardpreferences", func(k8stesting.Action) (bool, runtime.Object, error) {
		_, stillThere = store.existing["root"]
		return false, nil, nil
	})

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
	require.NoError(t, err)
	require.True(t, stillThere, "dashboard preferences must be deleted while the folder still exists")
}

func TestCascadeDelete_ContentsFailureKeepsDashboardPreferences(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	s, dyn := newDashboardPreferencesCascade(t, store, &fakeCascadeSearcher{}, "folder-root")
	s.contentsDeleter = &recordingContentsDeleter{err: errors.New("contents boom")}

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
	require.ErrorContains(t, err, "contents boom")
	require.Empty(t, dyn.Actions(), "dashboard preferences must not be deleted when the contents cleanup fails")
	requireDashboardPreferencesStored(t, dyn, "default", "folder-root")
	require.Empty(t, store.deleted)
}

func TestCascadeDelete_DashboardPreferencesNotFoundTolerated(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	s, dyn := newDashboardPreferencesCascade(t, store, &fakeCascadeSearcher{})

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
	require.NoError(t, err)
	require.Len(t, dyn.Actions(), 1, "the missing tier's delete must still be sent")
	require.Equal(t, []string{"root"}, store.deleted)
}

func TestCascadeDelete_DashboardPreferencesDeleteErrorAborts(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	s, dyn := newDashboardPreferencesCascade(t, store, &fakeCascadeSearcher{}, "folder-root")
	dyn.PrependReactor("delete", "dashboardpreferences", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewInternalError(errors.New("boom"))
	})

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
	require.ErrorContains(t, err, "delete folder-root in namespace default")
	require.True(t, apierrors.IsInternalError(err), "want the delete's own error, got %v", err)
	require.Empty(t, store.deleted, "folder must not be deleted when its dashboard preferences delete fails")
	require.Contains(t, store.existing, "root")
}

func TestCascadeDelete_DashboardPreferencesNotServedIsLoggedAndContinues(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	s, dyn := newDashboardPreferencesCascade(t, store, &fakeCascadeSearcher{})
	dyn.PrependReactor("delete", "dashboardpreferences", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewGenericServerResponse(http.StatusNotFound, http.MethodDelete, prefsGVR.GroupResource(), "folder-root", "404 page not found", 0, true)
	})
	var logs bytes.Buffer
	ctx := logging.Context(ctxWithNamespace(), logging.NewSLogLogger(slog.NewJSONHandler(&logs, nil)))

	_, _, err := s.Delete(ctx, "root", nil, forceDelete())
	require.NoError(t, err)
	require.Len(t, dyn.Actions(), 1)
	require.Equal(t, []string{"root"}, store.deleted)

	var warnings []map[string]any
	for _, record := range logRecords(t, &logs) {
		if record["msg"] == "failed to delete folder dashboard preferences" {
			warnings = append(warnings, record)
		}
	}
	require.Len(t, warnings, 1)
	require.Equal(t, "WARN", warnings[0]["level"])
	require.Equal(t, "root", warnings[0]["folder"])
}

func TestCascadeDelete_PropagatesDeleteOptionsToDashboardPreferences(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	s, dyn := newDashboardPreferencesCascade(t, store, &fakeCascadeSearcher{}, "folder-root")

	var got metav1.DeleteOptions
	dyn.PrependReactor("delete", "dashboardpreferences", func(a k8stesting.Action) (bool, runtime.Object, error) {
		got = a.(k8stesting.DeleteActionImpl).DeleteOptions
		return false, nil, nil
	})

	opts := forceDelete()
	opts.DryRun = []string{metav1.DryRunAll}
	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, opts)
	require.NoError(t, err)

	require.Equal(t, []string{metav1.DryRunAll}, got.DryRun)
	require.NotNil(t, got.GracePeriodSeconds)
	require.Equal(t, int64(0), *got.GracePeriodSeconds)
}

func TestCascadeDelete_DashboardPreferencesClientNilSkips(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	s := &cascadeDeleteStorage{Storage: store, searcher: &fakeCascadeSearcher{}, dashboardClient: nilDashboardClient, variableClient: nilVariableClient,
		dashboardPreferencesClient: func(context.Context) (*dynamic.NamespaceableResourceInterface, error) {
			return nil, nil
		}}

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
	require.NoError(t, err)
	require.Equal(t, []string{"root"}, store.deleted)
}

func TestCascadeDelete_DashboardPreferencesClientErrorAborts(t *testing.T) {
	setKubernetesFolderCascadeDeleteToggle(t, true)

	store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
	s := &cascadeDeleteStorage{Storage: store, searcher: &fakeCascadeSearcher{}, dashboardClient: nilDashboardClient, variableClient: nilVariableClient,
		dashboardPreferencesClient: func(context.Context) (*dynamic.NamespaceableResourceInterface, error) {
			return nil, errors.New("no config")
		}}

	_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
	require.ErrorContains(t, err, "get dashboard preferences client")
	require.Empty(t, store.deleted, "folder must not be deleted when the dashboard preferences client fails")
}

// staleGetStorage serves Get from a snapshot taken before a concurrent change, to simulate the folder
// changing between the delete's read and the finalizer write.
type staleGetStorage struct {
	*fakeFolderStorage
	snapshot *foldersv1.Folder
}

func (s *staleGetStorage) Get(context.Context, string, *metav1.GetOptions) (runtime.Object, error) {
	return s.snapshot.DeepCopy(), nil
}

// notFolderGetStorage serves Get with an object that is not a folder.
type notFolderGetStorage struct{ *fakeFolderStorage }

func (notFolderGetStorage) Get(context.Context, string, *metav1.GetOptions) (runtime.Object, error) {
	return &unstructured.Unstructured{}, nil
}

func TestCascadeDelete_NonFolderObjectFailsClosed(t *testing.T) {
	for _, async := range []bool{true, false} {
		setCascadeToggles(t, true, async)
		inner := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"f": newFolder("f")}}
		s := &cascadeDeleteStorage{Storage: notFolderGetStorage{inner}}
		_, _, err := s.Delete(ctxWithNamespace(), "f", nil, &metav1.DeleteOptions{})
		require.Error(t, err, "async=%v", async)
		require.Empty(t, inner.deleted, "no mode is guessed for an unexpected object, async=%v", async)
	}
}

func TestCascadeDelete_AsyncNotebookAuthorizationWhileDisabled(t *testing.T) {
	nb := dashv2beta1.NotebookResourceInfo.GroupVersionResource()
	for _, tc := range []struct {
		name           string
		notebookFolder string
		searchErr      error
		wantAllowed    bool
	}{
		{name: "direct notebook", notebookFolder: "root"},
		{name: "nested notebook", notebookFolder: "child"},
		{name: "empty subtree", notebookFolder: "unrelated", wantAllowed: true},
		{name: "failed probe", searchErr: errors.New("search down")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setOpenFeatureToggles(t, map[string]bool{
				featuremgmt.FlagFolderAsyncCascadeDeleteThroughController: true,
				featuremgmt.FlagDashboardNotebooks:                        false,
			})
			store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root")}}
			searcher := &fakeCascadeSearcher{
				childrenByParent:  map[string][]string{"root": {"child"}},
				notebooksByFolder: map[string][]string{tc.notebookFolder: {"nb"}},
				errByResource:     map[string]error{nb.Resource: tc.searchErr},
			}
			access := &recordingAccessClient{allow: func(req authlib.CheckRequest, _ string) bool {
				return req.Resource != nb.Resource
			}}
			waker, wakes := &CascadeWaker{}, &wakeRecorder{}
			waker.Register(wakes.wake)
			s := &cascadeDeleteStorage{Storage: store, accessClient: access, searcher: searcher, waker: waker}
			ctx := ctxWithNamespace()
			_, _, err := s.Delete(ctx, "root", nil, forceDelete())
			if tc.wantAllowed {
				require.NoError(t, err)
				require.Equal(t, []string{"root"}, store.deleteCalls)
				return
			}
			if tc.searchErr != nil {
				require.ErrorContains(t, err, tc.searchErr.Error())
			} else {
				require.True(t, apierrors.IsForbidden(err), "got %v", err)
				user, err := identity.GetRequester(ctx)
				require.NoError(t, err)
				require.Same(t, user, access.users[len(access.users)-1])
			}
			require.Empty(t, store.deleteCalls)
			require.Zero(t, store.updates)
			require.Empty(t, store.existing["root"].Finalizers)
			require.Empty(t, wakes.got())
		})
	}
}

func TestCascadeDelete_AlignsFinalizerWithAsyncFlag(t *testing.T) {
	folderWith := func(rv string, finalizers ...string) *foldersv1.Folder {
		f := newFolder("f")
		f.ResourceVersion = rv
		f.Finalizers = finalizers
		return f
	}
	cascade := []string{foldersv1.CascadeDeleteFinalizer}
	// run deletes f and reports the finalizers the store would persist with the delete.
	run := func(t *testing.T, async bool, f *foldersv1.Folder, validate rest.ValidateObjectFunc, opts *metav1.DeleteOptions, access authlib.AccessClient) (store *fakeFolderStorage, atDelete []string, err error) {
		t.Helper()
		setCascadeToggles(t, true, async)
		store = &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"f": f}}
		s := &cascadeDeleteStorage{Storage: store, accessClient: access}
		_, _, err = s.Delete(ctxWithNamespace(), "f", validate, opts)
		return store, store.finalizersAtDelete["f"], err
	}

	t.Run("flag on stamps a plain folder", func(t *testing.T) {
		store, atDelete, err := run(t, true, folderWith(""), nil, &metav1.DeleteOptions{}, nil)
		require.NoError(t, err)
		require.Equal(t, cascade, atDelete)
		require.Equal(t, []string{"f"}, store.deleted)
	})

	t.Run("flag off strips a finalizer folder", func(t *testing.T) {
		store, atDelete, err := run(t, false, folderWith("", cascade...), nil, &metav1.DeleteOptions{}, nil)
		require.NoError(t, err)
		require.Empty(t, atDelete)
		require.Equal(t, []string{"f"}, store.deleted)
	})

	t.Run("other finalizers are kept", func(t *testing.T) {
		_, atDelete, err := run(t, false, folderWith("", "other", foldersv1.CascadeDeleteFinalizer), nil, &metav1.DeleteOptions{}, nil)
		require.NoError(t, err)
		require.Equal(t, []string{"other"}, atDelete)
	})

	t.Run("an aligned folder is not written", func(t *testing.T) {
		for name, tc := range map[string]struct {
			async bool
			f     *foldersv1.Folder
		}{
			"flag on, finalizer present": {true, folderWith("", cascade...)},
			"flag off, finalizer absent": {false, folderWith("")},
		} {
			t.Run(name, func(t *testing.T) {
				store, _, err := run(t, tc.async, tc.f, nil, &metav1.DeleteOptions{}, nil)
				require.NoError(t, err)
				require.Zero(t, store.updates)
			})
		}
	})

	t.Run("a terminating folder keeps its finalizer", func(t *testing.T) {
		now := metav1.Now()
		f := folderWith("", cascade...)
		f.DeletionTimestamp = &now
		store, atDelete, err := run(t, false, f, nil, &metav1.DeleteOptions{}, nil)
		require.NoError(t, err)
		require.Equal(t, cascade, atDelete)
		require.Zero(t, store.updates)
	})

	t.Run("a dry run writes nothing", func(t *testing.T) {
		store, atDelete, err := run(t, true, folderWith(""), nil, &metav1.DeleteOptions{DryRun: []string{metav1.DryRunAll}}, nil)
		require.NoError(t, err)
		require.Zero(t, store.updates)
		require.Empty(t, store.existing["f"].Finalizers, "the stored folder is untouched")
		require.Equal(t, cascade, atDelete, "the store sees the stamp in memory")
		require.Equal(t, []string{metav1.DryRunAll}, store.deleteOptions.DryRun)
	})

	t.Run("validation sees the aligned folder, and a rejection leaves no write", func(t *testing.T) {
		var seen bool
		reject := errors.New("not empty")
		store, _, err := run(t, true, folderWith(""), func(ctx context.Context, obj runtime.Object) error {
			seen = hasCascadeFinalizerOnDelete(ctx, obj.(*foldersv1.Folder))
			return reject
		}, &metav1.DeleteOptions{}, nil)
		require.ErrorIs(t, err, reject)
		require.True(t, seen)
		require.Zero(t, store.updates)
		require.Empty(t, store.deleted)
	})

	t.Run("a requester who may not delete the folder, or its contents, leaves no write", func(t *testing.T) {
		folderGVR := foldersv1.FolderResourceInfo.GroupVersionResource()
		for name, deny := range map[string]func(authlib.CheckRequest) bool{
			"the folder": func(req authlib.CheckRequest) bool {
				return req.Verb == utils.VerbDelete && req.Resource == folderGVR.Resource
			},
			"its alert rules": func(req authlib.CheckRequest) bool { return req.Resource == cascadeAlertRuleResource },
			// Checked with global variables off too: the controller may delete them once they are on.
			"its variables": func(req authlib.CheckRequest) bool {
				return req.Resource == dashv2beta1.VariableResourceInfo.GroupVersionResource().Resource
			},
		} {
			for optsName, opts := range map[string]*metav1.DeleteOptions{"forced": forceDelete(), "not forced": {}} {
				t.Run(name+", "+optsName, func(t *testing.T) {
					access := &recordingAccessClient{allow: func(req authlib.CheckRequest, _ string) bool { return !deny(req) }}
					store, _, err := run(t, true, folderWith(""), nil, opts, access)
					require.True(t, apierrors.IsForbidden(err), "got %v", err)
					require.Zero(t, store.updates, "the finalizer is not stamped by a rejected delete")
					require.Empty(t, store.existing["f"].Finalizers)
					require.Empty(t, store.deleted)
				})
			}
		}
	})

	t.Run("a non-forced delete of a non-empty folder is rejected by the real validation before anything is written", func(t *testing.T) {
		searcher := &mockSearchClient{stats: &resourcepb.ResourceStatsResponse{Stats: []*resourcepb.ResourceStatsResponse_Stats{
			{Group: "dashboard.grafana.app", Resource: "dashboards", Count: 1},
		}}}
		validate := func(ctx context.Context, obj runtime.Object) error {
			return validateOnDelete(ctx, obj.(*foldersv1.Folder), searcher, &metav1.DeleteOptions{}, false, nil)
		}
		store, _, err := run(t, true, folderWith(""), validate, &metav1.DeleteOptions{}, nil)
		require.ErrorContains(t, err, "folder.not-empty")
		require.Zero(t, store.updates)
		require.Empty(t, store.deleted)
	})

	t.Run("a dry run validates the folder as the real delete would see it", func(t *testing.T) {
		zero := int64(0)
		dryForce := &metav1.DeleteOptions{GracePeriodSeconds: &zero, DryRun: []string{metav1.DryRunAll}}
		searcher := &mockSearchClient{stats: &resourcepb.ResourceStatsResponse{Stats: []*resourcepb.ResourceStatsResponse_Stats{
			{Group: "dashboard.grafana.app", Resource: "dashboards", Count: 1},
		}}}
		// The cascade flag is off, so only the finalizer lets a forced delete of a non-empty folder pass.
		validate := func(ctx context.Context, obj runtime.Object) error {
			return validateOnDelete(ctx, obj.(*foldersv1.Folder), searcher, dryForce, false, nil)
		}

		t.Run("flag on: the stamp the real delete would persist is seen", func(t *testing.T) {
			store, _, err := run(t, true, folderWith(""), validate, dryForce, nil)
			require.NoError(t, err)
			require.Zero(t, store.updates)
		})
		t.Run("flag off: a delete the strip would make invalid is rejected too", func(t *testing.T) {
			// Only the stamp can make validation laxer than the stored folder; this guards the strip direction.
			setCascadeToggles(t, false, false)
			store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"f": folderWith("", cascade...)}}
			s := &cascadeDeleteStorage{Storage: store}
			_, _, err := s.Delete(ctxWithNamespace(), "f", validate, dryForce)
			require.ErrorContains(t, err, "folder.not-empty")
			require.Zero(t, store.updates)
		})
	})

	t.Run("a requester who may not delete a finalizer folder cannot have it stripped with the flag off", func(t *testing.T) {
		access := &recordingAccessClient{allow: func(authlib.CheckRequest, string) bool { return false }}
		store, _, err := run(t, false, folderWith("", cascade...), nil, &metav1.DeleteOptions{}, access)
		require.True(t, apierrors.IsForbidden(err), "got %v", err)
		require.Zero(t, store.updates)
		require.Empty(t, store.deleted)
		require.Equal(t, utils.VerbDelete, access.checks[0].req.Verb)
	})

	t.Run("a forced delete rejected for its contents leaves the finalizer in place with the flag off", func(t *testing.T) {
		access := &recordingAccessClient{allow: func(req authlib.CheckRequest, _ string) bool { return req.Resource != cascadeAlertRuleResource }}
		store, _, err := run(t, false, folderWith("", cascade...), nil, forceDelete(), access)
		require.True(t, apierrors.IsForbidden(err), "got %v", err)
		require.Zero(t, store.updates, "a rejected delete does not strip the finalizer")
		require.Equal(t, cascade, store.existing["f"].Finalizers)
		require.Empty(t, store.deleted)
	})

	t.Run("a non-forced delete with the flag off needs only the folder's delete permission", func(t *testing.T) {
		access := &recordingAccessClient{allow: func(req authlib.CheckRequest, _ string) bool { return req.Resource != cascadeAlertRuleResource }}
		store, atDelete, err := run(t, false, folderWith("", cascade...), nil, &metav1.DeleteOptions{}, access)
		require.NoError(t, err)
		require.Empty(t, atDelete)
		require.Equal(t, []string{"f"}, store.deleted)
		require.Len(t, access.checks, 1)
	})

	t.Run("a non-forced delete of a terminating folder needs no contents check", func(t *testing.T) {
		for _, async := range []bool{true, false} {
			now := metav1.Now()
			f := folderWith("", cascade...)
			f.DeletionTimestamp = &now
			access := &recordingAccessClient{allow: func(authlib.CheckRequest, string) bool { return false }}
			store, atDelete, err := run(t, async, f, nil, &metav1.DeleteOptions{}, access)
			require.NoError(t, err, "async=%v", async)
			require.Equal(t, cascade, atDelete)
			require.Zero(t, store.updates)
		}
	})

	t.Run("a delete of a finalizer folder checks the contents, delete permission included, forced or not", func(t *testing.T) {
		folderGVR := foldersv1.FolderResourceInfo.GroupVersionResource()
		for name, opts := range map[string]*metav1.DeleteOptions{"forced": forceDelete(), "not forced": {}} {
			t.Run(name, func(t *testing.T) {
				access := &recordingAccessClient{}
				store, _, err := run(t, true, folderWith("1", cascade...), nil, opts, access)
				require.NoError(t, err)
				require.Equal(t, []string{"f"}, store.deleted)
				require.Zero(t, store.updates, "an existing finalizer is not rewritten")
				require.NotNil(t, store.deleteOptions.Preconditions.ResourceVersion, "the checked version is pinned")

				var deletesFolder, deletesRules bool
				for _, c := range access.checks {
					deletesFolder = deletesFolder || (c.req.Verb == utils.VerbDelete && c.req.Resource == folderGVR.Resource && c.req.Name == "f")
					deletesRules = deletesRules || (c.req.Verb == utils.VerbDelete && c.req.Resource == cascadeAlertRuleResource)
				}
				require.True(t, deletesFolder, "folders:delete on the folder")
				require.True(t, deletesRules, "alert rules in the folder")
			})
		}
	})

	t.Run("flag off pins the checked version when it removes the finalizer", func(t *testing.T) {
		store, atDelete, err := run(t, false, folderWith("1", cascade...), nil, &metav1.DeleteOptions{}, nil)
		require.NoError(t, err)
		require.Empty(t, atDelete, "the finalizer is removed")
		require.NotNil(t, store.deleteOptions.Preconditions.ResourceVersion, "the checked version is pinned")
	})

	t.Run("the caller's resourceVersion is checked against the original folder", func(t *testing.T) {
		rv := "1"
		store, _, err := run(t, true, folderWith("1"), nil, &metav1.DeleteOptions{Preconditions: &metav1.Preconditions{ResourceVersion: &rv}}, nil)
		require.NoError(t, err)
		require.NotNil(t, store.deleteOptions.Preconditions.ResourceVersion, "the delete pins the version it stamped")

		stale := "9"
		store, _, err = run(t, true, folderWith("1"), nil, &metav1.DeleteOptions{Preconditions: &metav1.Preconditions{ResourceVersion: &stale}}, nil)
		require.True(t, apierrors.IsConflict(err), "got %v", err)
		require.Zero(t, store.updates)
	})

	t.Run("a change between the read and the write is a conflict", func(t *testing.T) {
		setCascadeToggles(t, true, true)
		current := folderWith("2")
		inner := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"f": current}}
		s := &cascadeDeleteStorage{Storage: &staleGetStorage{fakeFolderStorage: inner, snapshot: folderWith("1")}}
		_, _, err := s.Delete(ctxWithNamespace(), "f", nil, &metav1.DeleteOptions{})
		require.True(t, apierrors.IsConflict(err), "got %v", err)
		require.Empty(t, inner.deleted)
		require.Empty(t, current.Finalizers)
	})

	t.Run("a non-forced delete of a finalizer folder needs its contents' delete permissions with the flag on", func(t *testing.T) {
		deny := &recordingAccessClient{allow: func(req authlib.CheckRequest, _ string) bool { return req.Resource != cascadeAlertRuleResource }}
		store, _, err := run(t, true, folderWith("", cascade...), nil, &metav1.DeleteOptions{}, deny)
		require.True(t, apierrors.IsForbidden(err), "got %v", err)
		require.Empty(t, store.deleted)

		allow := &recordingAccessClient{}
		store, atDelete, err := run(t, true, folderWith("", cascade...), nil, &metav1.DeleteOptions{}, allow)
		require.NoError(t, err)
		require.Equal(t, cascade, atDelete)
		require.Equal(t, []string{"f"}, store.deleted)
		require.Zero(t, store.updates)
	})

	t.Run("a plain folder is handed to the controller with the flag on even when cascade delete is off", func(t *testing.T) {
		setCascadeToggles(t, false, true)
		store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root"), "child": newFolder("child")}}
		linkTree(store, map[string][]string{"root": {"child"}})
		s, _ := newDashboardCascade(store, &fakeCascadeSearcher{childrenByParent: map[string][]string{"root": {"child"}}})
		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
		require.NoError(t, err)
		require.Equal(t, []string{"root"}, store.deleted)
		require.Contains(t, store.existing, "child")
	})

	t.Run("a forced delete of a plain folder is handed to the controller when the flag is on", func(t *testing.T) {
		setCascadeToggles(t, true, true)
		store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": newFolder("root"), "child": newFolder("child")}}
		searcher := &fakeCascadeSearcher{childrenByParent: map[string][]string{"root": {"child"}}}
		linkTree(store, searcher.childrenByParent)
		s, _ := newDashboardCascade(store, searcher)
		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
		require.NoError(t, err)
		require.Equal(t, []string{"root"}, store.deleted, "the subtree is left to the controller")
		require.Contains(t, store.existing, "child")
	})

	t.Run("a synchronous walk removes the finalizer from every descendant", func(t *testing.T) {
		setCascadeToggles(t, true, false)
		withFinalizer := func(name string) *foldersv1.Folder {
			f := newFolder(name)
			f.Finalizers = cascade
			return f
		}
		store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{
			"root": withFinalizer("root"), "child": withFinalizer("child"), "grandchild": withFinalizer("grandchild"),
		}}
		searcher := &fakeCascadeSearcher{childrenByParent: map[string][]string{"root": {"child"}, "child": {"grandchild"}}}
		linkTree(store, searcher.childrenByParent)
		s, _ := newDashboardCascade(store, searcher)
		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
		require.NoError(t, err)
		require.ElementsMatch(t, []string{"grandchild", "child", "root"}, store.deleted)
		for name, finalizers := range store.finalizersAtDelete {
			require.Empty(t, finalizers, "%s must not be left terminating for the controller", name)
		}
		require.Empty(t, store.finalizersChangedOnUpdate, "the finalizer goes with the delete, not the label update")
	})

	t.Run("a dry run of a synchronous walk ends with the same delete as a live one", func(t *testing.T) {
		for name, dryRun := range map[string][]string{"live": nil, "dry run": {metav1.DryRunAll}} {
			t.Run(name, func(t *testing.T) {
				setCascadeToggles(t, true, false)
				root := newFolder("root")
				root.Finalizers = cascade
				store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": root}}
				s, _ := newDashboardCascade(store, &fakeCascadeSearcher{})
				opts := forceDelete()
				opts.DryRun = dryRun

				_, _, err := s.Delete(ctxWithNamespace(), "root", nil, opts)
				require.NoError(t, err)
				require.Empty(t, store.finalizersAtDelete["root"], "the delete is issued without the finalizer, not as a handoff to the controller")
				require.Equal(t, dryRun, store.deleteOptions.DryRun)
				require.Equal(t, dryRun == nil, len(store.deleted) == 1)
			})
		}
	})

	// terminatingChild is a descendant the controller already started deleting, holding a dashboard.
	terminatingChild := func() (*fakeFolderStorage, *fakeCascadeSearcher) {
		setCascadeToggles(t, true, false)
		root, child := newFolder("root"), newFolder("child")
		root.Finalizers, child.Finalizers = cascade, cascade
		child.UID = "child-uid"
		now := metav1.Now()
		child.DeletionTimestamp = &now
		store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": root, "child": child}}
		searcher := &fakeCascadeSearcher{
			childrenByParent:   map[string][]string{"root": {"child"}},
			dashboardsByFolder: map[string][]string{"child": {"dash-1"}},
		}
		linkTree(store, searcher.childrenByParent)
		return store, searcher
	}

	t.Run("a synchronous walk releases a terminating descendant once its contents are gone", func(t *testing.T) {
		store, searcher := terminatingChild()
		s, dyn := newDashboardCascade(store, searcher, unstructuredDashboard("default", "dash-1"))
		var heldWhenDashboardDeleted bool
		dyn.PrependReactor("delete", "dashboards", func(k8stesting.Action) (bool, runtime.Object, error) {
			_, heldWhenDashboardDeleted = store.existing["child"]
			return false, nil, nil
		})

		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
		require.NoError(t, err)
		require.True(t, heldWhenDashboardDeleted, "the folder is held until its contents are removed")
		require.Equal(t, []string{"child"}, store.deletedOnUpdate, "the release lets the store delete it")
		require.NotContains(t, store.deleteCalls, "child", "no delete by name follows, which could reach a folder created in between")
		require.Equal(t, []string{"root"}, store.deleted)
	})

	t.Run("a synchronous walk keeps a terminating descendant's finalizer when its contents are not removed", func(t *testing.T) {
		store, searcher := terminatingChild()
		searcher.errByResource = map[string]error{dashv1.DashboardResourceInfo.GroupVersionResource().Resource: errors.New("search failed")}
		s, _ := newDashboardCascade(store, searcher, unstructuredDashboard("default", "dash-1"))

		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
		require.Error(t, err)
		require.Empty(t, store.deletedOnUpdate)
		require.Equal(t, cascade, store.existing["child"].Finalizers, "the controller still owns it")
		require.Empty(t, store.deleted)
	})

	// recreated is a folder with the same name as the descendant, created after the walk started, with a
	// new UID, and optionally already being deleted.
	recreated := func(terminating bool) *foldersv1.Folder {
		f := newFolder("child")
		f.UID = "recreated-uid"
		if terminating {
			f.Finalizers = cascade
			now := metav1.Now()
			f.DeletionTimestamp = &now
		}
		return f
	}

	t.Run("a synchronous walk leaves a folder recreated under a descendant's name alone", func(t *testing.T) {
		for name, tc := range map[string]struct {
			terminating bool
			swap        func(store *fakeFolderStorage, dyn *dynamicfake.FakeDynamicClient, replacement *foldersv1.Folder)
		}{
			// Without the UID check at the read, the walk would go on to delete it by name.
			"a new folder before the release reads it": {swap: func(store *fakeFolderStorage, dyn *dynamicfake.FakeDynamicClient, replacement *foldersv1.Folder) {
				dyn.PrependReactor("delete", "dashboards", func(k8stesting.Action) (bool, runtime.Object, error) {
					store.existing["child"] = replacement
					return false, nil, nil
				})
			}},
			"a terminating folder between the read and the update": {terminating: true, swap: func(store *fakeFolderStorage, _ *dynamicfake.FakeDynamicClient, replacement *foldersv1.Folder) {
				// The second update of the descendant is the release; the first marks it terminating.
				var childUpdates int
				store.beforeUpdate = func(name string) {
					if name == "child" {
						childUpdates++
						if childUpdates == 2 {
							store.existing["child"] = replacement
						}
					}
				}
			}},
		} {
			t.Run(name, func(t *testing.T) {
				store, searcher := terminatingChild()
				s, dyn := newDashboardCascade(store, searcher, unstructuredDashboard("default", "dash-1"))
				replacement := recreated(tc.terminating)
				tc.swap(store, dyn, replacement)

				_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
				require.NoError(t, err)
				require.Empty(t, store.deletedOnUpdate)
				require.NotContains(t, store.deleteCalls, "child", "the new folder is not deleted by name either")
				require.Same(t, replacement, store.existing["child"])
				require.Equal(t, replacement.Finalizers, store.existing["child"].Finalizers, "its finalizer is not stripped")
			})
		}
	})

	t.Run("a dry run releases nothing", func(t *testing.T) {
		store, searcher := terminatingChild()
		s, _ := newDashboardCascade(store, searcher, unstructuredDashboard("default", "dash-1"))
		opts := forceDelete()
		opts.DryRun = []string{metav1.DryRunAll}

		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, opts)
		require.NoError(t, err)
		require.Empty(t, store.deletedOnUpdate)
		require.Equal(t, cascade, store.existing["child"].Finalizers)
	})

	t.Run("a forced delete of a finalizer folder is walked synchronously when the flag is off", func(t *testing.T) {
		setCascadeToggles(t, true, false)
		root := newFolder("root")
		root.Finalizers = cascade
		store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": root, "child": newFolder("child")}}
		searcher := &fakeCascadeSearcher{childrenByParent: map[string][]string{"root": {"child"}}}
		linkTree(store, searcher.childrenByParent)
		s, _ := newDashboardCascade(store, searcher)
		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, forceDelete())
		require.NoError(t, err)
		require.ElementsMatch(t, []string{"child", "root"}, store.deleted)
	})
}

// The fake removes a folder that is not yet terminating, so these deletes repeat one on a terminating
// folder. The first delete of a folder waking the controller is covered by
// TestIntegrationFolderCascadeControllerInProcess.
func TestCascadeDelete_AsyncDeleteWakesController(t *testing.T) {
	newStorage := func() (*cascadeDeleteStorage, *wakeRecorder) {
		root := newFolder("root")
		now := metav1.Now()
		root.DeletionTimestamp = &now
		root.Finalizers = []string{foldersv1.CascadeDeleteFinalizer}
		w, r := &CascadeWaker{}, &wakeRecorder{}
		w.Register(r.wake)
		store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": root}}
		return &cascadeDeleteStorage{Storage: store, waker: w}, r
	}

	t.Run("an accepted delete wakes the controller", func(t *testing.T) {
		setCascadeToggles(t, false, true)
		s, r := newStorage()
		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, &metav1.DeleteOptions{})
		require.NoError(t, err)
		require.Equal(t, []string{"default/root"}, r.got())
	})

	t.Run("a dry run does not", func(t *testing.T) {
		setCascadeToggles(t, false, true)
		s, r := newStorage()
		_, _, err := s.Delete(ctxWithNamespace(), "root", nil, &metav1.DeleteOptions{DryRun: []string{metav1.DryRunAll}})
		require.NoError(t, err)
		require.Empty(t, r.got())
	})

	t.Run("a failed delete does not", func(t *testing.T) {
		setCascadeToggles(t, false, true)
		s, r := newStorage()
		reject := func(context.Context, runtime.Object) error { return errors.New("rejected") }
		_, _, err := s.Delete(ctxWithNamespace(), "root", reject, &metav1.DeleteOptions{})
		require.Error(t, err)
		require.Empty(t, r.got())
	})
}

// The initial delete, a repeat and a dry run are covered over HTTP by TestIntegrationFolderAsyncDeleteReturnsAccepted;
// the fake removes a folder that is not yet terminating, so only terminating folders are modeled here.
func TestCascadeDelete_AsyncDeleteIsAccepted(t *testing.T) {
	// The handler answers 202 instead of 200 for an undeleted folder when this is false.
	orphanDependents := func(o *metav1.DeleteOptions) *bool { return o.OrphanDependents } //nolint:staticcheck // SA1019: what the handler reads.
	accepted := func(o *metav1.DeleteOptions) bool { v := orphanDependents(o); return v != nil && !*v }
	terminating := func(finalizers ...string) *fakeFolderStorage {
		root := newFolder("root")
		now := metav1.Now()
		root.DeletionTimestamp = &now
		root.Finalizers = finalizers
		return &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": root}}
	}

	t.Run("a repeat delete is accepted with the flag off", func(t *testing.T) {
		setCascadeToggles(t, false, false)
		opts := &metav1.DeleteOptions{}
		_, _, err := (&cascadeDeleteStorage{Storage: terminating(foldersv1.CascadeDeleteFinalizer)}).Delete(ctxWithNamespace(), "root", nil, opts)
		require.NoError(t, err)
		require.True(t, accepted(opts), "the controller keeps the folder until it is done")
	})

	t.Run("a terminating folder held by another finalizer is accepted", func(t *testing.T) {
		setCascadeToggles(t, false, true)
		opts := &metav1.DeleteOptions{}
		_, _, err := (&cascadeDeleteStorage{Storage: terminating("example.com/other")}).Delete(ctxWithNamespace(), "root", nil, opts)
		require.NoError(t, err)
		require.True(t, accepted(opts), "the folder is not gone yet, so the caller has to wait")
	})

	for _, async := range []bool{true, false} {
		t.Run(fmt.Sprintf("provisioning's delete of its terminating folder is accepted, async=%v", async), func(t *testing.T) {
			setCascadeToggles(t, false, async)
			store := terminating("example.com/other", foldersv1.CascadeDeleteFinalizer)
			store.existing["root"].Annotations = map[string]string{utils.AnnoKeyManagerKind: string(utils.ManagerKindRepo), utils.AnnoKeyManagerIdentity: "repo"}
			ctx, _, err := identity.WithProvisioningIdentity(apirequest.WithNamespace(t.Context(), "default"), "default")
			require.NoError(t, err)
			opts := &metav1.DeleteOptions{}
			_, _, err = (&cascadeDeleteStorage{Storage: store}).Delete(ctx, "root", nil, opts)
			require.NoError(t, err)
			require.True(t, accepted(opts), "the folder is not gone yet, so the caller has to wait")
		})
	}

	t.Run("a failed delete is not", func(t *testing.T) {
		setCascadeToggles(t, false, true)
		opts := &metav1.DeleteOptions{}
		// Fails in the store, past the initial Get, so the error has to reach acceptedIfPending.
		reject := func(context.Context, runtime.Object) error { return errors.New("rejected") }
		_, _, err := (&cascadeDeleteStorage{Storage: terminating(foldersv1.CascadeDeleteFinalizer)}).Delete(ctxWithNamespace(), "root", reject, opts)
		require.Error(t, err)
		require.Nil(t, orphanDependents(opts))
	})
}

func TestCascadeDelete_ProvisioningDeletesItsFoldersWithoutTheCascade(t *testing.T) {
	repoManaged := map[string]string{utils.AnnoKeyManagerKind: string(utils.ManagerKindRepo), utils.AnnoKeyManagerIdentity: "repo"}
	for _, tt := range []struct {
		name        string
		annotations map[string]string
		cascades    bool
	}{
		{"repository-managed", repoManaged, false},
		{"managed by the legacy repository annotation", map[string]string{"grafana.app/repoName": "repo"}, false},
		{"not managed", nil, true},
	} {
		for _, async := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, async=%v", tt.name, async), func(t *testing.T) {
				setRequesterToggles(t, async)
				root := newFolder("root")
				root.Finalizers = []string{foldersv1.CascadeDeleteFinalizer}
				root.Annotations = tt.annotations
				store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": root}}
				s := &cascadeDeleteStorage{Storage: store, searcher: &fakeCascadeSearcher{}, dashboardClient: nilDashboardClient, variableClient: nilVariableClient}
				ctx, _, err := identity.WithProvisioningIdentity(apirequest.WithNamespace(t.Context(), "default"), "default")
				require.NoError(t, err)

				_, _, err = s.Delete(ctx, "root", nil, forceDelete())
				require.NoError(t, err)

				// A repository's folders get no finalizer for the controller and no walk, as their writes
				// would go to the repository. Other folders still cascade.
				cascaded := len(store.finalizersAtDelete["root"]) > 0 || len(store.stamped) > 0
				require.Equal(t, tt.cascades, cascaded)
			})
		}
	}
}

func TestCascadeDelete_ProvisioningDeletesOnlyTheFolderItChecked(t *testing.T) {
	for name, change := range map[string]func(*foldersv1.Folder){
		"released from the repository": func(f *foldersv1.Folder) { f.Annotations = nil },
		"replaced under the same name": func(f *foldersv1.Folder) {
			f.Annotations = nil
			f.UID = "uid-2"
		},
	} {
		t.Run(name, func(t *testing.T) {
			setRequesterToggles(t, true)
			root := newFolder("root")
			root.UID, root.ResourceVersion = "uid-1", "7"
			root.Annotations = map[string]string{utils.AnnoKeyManagerKind: string(utils.ManagerKindRepo), utils.AnnoKeyManagerIdentity: "repo"}
			store := &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": root}}
			store.beforeDelete = func() {
				changed := root.DeepCopy()
				change(changed)
				changed.ResourceVersion = "8"
				store.existing["root"] = changed
			}
			s := &cascadeDeleteStorage{Storage: store, searcher: &fakeCascadeSearcher{}, dashboardClient: nilDashboardClient, variableClient: nilVariableClient}
			ctx, _, err := identity.WithProvisioningIdentity(apirequest.WithNamespace(t.Context(), "default"), "default")
			require.NoError(t, err)

			// Skipping the cascade was decided on the folder read first, so a folder changed since must
			// not be deleted on that decision.
			_, _, err = s.Delete(ctx, "root", nil, &metav1.DeleteOptions{})
			require.True(t, apierrors.IsConflict(err), "got %v", err)
			require.Empty(t, store.deleted)
		})
	}
}
