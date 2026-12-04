package folders

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	apirequest "k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"

	authlib "github.com/grafana/authlib/types"
	foldersv1 "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
)

// terminatingStore marks a folder terminating on delete as the store does: validation and the delete
// strategy run on the folder in the same step that sets the deletion timestamp, and a failure
// persists nothing. A folder that is already terminating is left as it is.
type terminatingStore struct {
	*fakeFolderStorage
	deleteErr error
}

func (s *terminatingStore) Delete(ctx context.Context, name string, v rest.ValidateObjectFunc, o *metav1.DeleteOptions) (runtime.Object, bool, error) {
	f := s.existing[name]
	if f.DeletionTimestamp != nil {
		return f, false, nil
	}
	updated := f.DeepCopy()
	cascadeFinalizerDeleteStrategy{}.CheckGracefulDelete(ctx, updated, o)
	if v != nil {
		if err := v(ctx, updated); err != nil {
			return nil, false, err
		}
	}
	if s.deleteErr != nil {
		return nil, false, s.deleteErr
	}
	now := metav1.Now()
	updated.DeletionTimestamp = &now
	s.existing[name] = updated
	return updated, false, nil
}

var (
	requesterUser = &identity.StaticRequester{Type: authlib.TypeUser, UserID: 7, UserUID: "fg57", OrgID: 1}
	requesterApp  = &identity.StaticRequester{Type: authlib.TypeAccessPolicy, UserUID: "controller", OrgID: 1}
	leftoverUser  = &foldersv1.FolderCascadeDeleteRequester{Sub: "user:1", Identifier: "first", Type: foldersv1.FolderCascadeDeleteRequesterTypeUser}
)

func requesterCtx(user identity.Requester) context.Context {
	return identity.WithRequester(apirequest.WithNamespace(context.Background(), "default"), user)
}

func setRequesterToggles(t *testing.T, async bool) {
	t.Helper()
	setOpenFeatureToggles(t, map[string]bool{
		featuremgmt.FlagKubernetesFolderCascadeDelete:             true,
		featuremgmt.FlagFolderAsyncCascadeDeleteThroughController: async,
	})
}

func newRequesterStore() (*terminatingStore, *cascadeDeleteStorage) {
	root := newFolder("root")
	root.UID = "uid-1"
	root.ResourceVersion = "1"
	root.Finalizers = []string{foldersv1.CascadeDeleteFinalizer}
	store := &terminatingStore{fakeFolderStorage: &fakeFolderStorage{existing: map[string]*foldersv1.Folder{"root": root}}}
	return store, &cascadeDeleteStorage{Storage: store, accessClient: &recordingAccessClient{}}
}

func addSubfolder(store *terminatingStore) {
	now := metav1.Now()
	store.existing["root"].DeletionTimestamp = &now
	child := newFolder("child")
	child.Finalizers = []string{foldersv1.CascadeDeleteFinalizer}
	child.Annotations = map[string]string{utils.AnnoKeyFolder: "root"}
	store.existing["child"] = child
}

func TestCascadeDelete_RecordsTheRequesterInTheDeleteWrite(t *testing.T) {
	serviceAccount := &identity.StaticRequester{Type: authlib.TypeServiceAccount, UserID: 9, UserUID: "sa-1", OrgID: 1}
	tests := []struct {
		name string
		user identity.Requester
		want foldersv1.FolderCascadeDeleteRequester
	}{
		{"user", requesterUser, foldersv1.FolderCascadeDeleteRequester{Sub: "user:7", Identifier: "fg57", Type: foldersv1.FolderCascadeDeleteRequesterTypeUser}},
		{"service account", serviceAccount, foldersv1.FolderCascadeDeleteRequester{Sub: "service-account:9", Identifier: "sa-1", Type: foldersv1.FolderCascadeDeleteRequesterTypeServiceAccount}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setRequesterToggles(t, true)
			store, s := newRequesterStore()

			_, _, err := s.Delete(requesterCtx(tt.user), "root", nil, forceDelete())
			require.NoError(t, err)

			got := store.existing["root"]
			require.NotNil(t, got.DeletionTimestamp)
			require.NotNil(t, got.Status.CascadeDelete)
			require.Equal(t, &tt.want, got.Status.CascadeDelete.Requester)
		})
	}
}

func TestCascadeDelete_RecordsTheRequesterOfARepositoryManagedFolder(t *testing.T) {
	setRequesterToggles(t, true)
	store, s := newRequesterStore()
	store.existing["root"].Annotations = map[string]string{utils.AnnoKeyManagerKind: string(utils.ManagerKindRepo)}

	_, _, err := s.Delete(requesterCtx(requesterUser), "root", nil, forceDelete())
	require.NoError(t, err)
	require.Equal(t, cascadeDeleteRequesterOf(requesterUser), store.existing["root"].Status.CascadeDelete.Requester)
}

func TestCascadeDelete_ReplacesALeftoverRequester(t *testing.T) {
	setRequesterToggles(t, true)
	store, s := newRequesterStore()
	store.existing["root"].Status.CascadeDelete = &foldersv1.FolderCascadeDeleteStatus{Requester: leftoverUser, Errors: []string{"kept"}}

	_, _, err := s.Delete(requesterCtx(requesterUser), "root", nil, forceDelete())
	require.NoError(t, err)
	got := store.existing["root"].Status.CascadeDelete
	require.Equal(t, cascadeDeleteRequesterOf(requesterUser), got.Requester)
	require.Equal(t, []string{"kept"}, got.Errors)
}

func TestCascadeDelete_ClearsALeftoverRequesterForCallersThatRecordNone(t *testing.T) {
	t.Run("a caller that is not a user or service account", func(t *testing.T) {
		for name, user := range map[string]identity.Requester{
			"access policy": requesterApp,
			"anonymous":     &identity.StaticRequester{Type: authlib.TypeAnonymous},
		} {
			t.Run(name, func(t *testing.T) {
				setRequesterToggles(t, true)
				store, s := newRequesterStore()
				store.existing["root"].Status.CascadeDelete = &foldersv1.FolderCascadeDeleteStatus{Requester: leftoverUser}

				_, _, err := s.Delete(requesterCtx(user), "root", nil, forceDelete())
				require.NoError(t, err)
				require.NotNil(t, store.existing["root"].DeletionTimestamp)
				require.Nil(t, store.existing["root"].Status.CascadeDelete, "clearing the requester leaves no empty status")
			})
		}
	})

	t.Run("a controller subfolder delete, whatever the flag", func(t *testing.T) {
		for _, async := range []bool{true, false} {
			t.Run(fmt.Sprintf("async cascade %t", async), func(t *testing.T) {
				setRequesterToggles(t, async)
				store, s := newRequesterStore()
				addSubfolder(store)
				store.existing["child"].Status.CascadeDelete = &foldersv1.FolderCascadeDeleteStatus{Requester: leftoverUser}

				_, _, err := s.Delete(requesterCtx(requesterApp), "child", nil, forceDelete())
				require.NoError(t, err)
				require.NotNil(t, store.existing["child"].DeletionTimestamp)
				require.Nil(t, store.existing["child"].Status.CascadeDelete)
			})
		}
	})
}

func TestCascadeDelete_KeepsTheRequesterOfATerminatingFolder(t *testing.T) {
	setRequesterToggles(t, true)
	store, s := newRequesterStore()
	store.existing["root"].Status.CascadeDelete = &foldersv1.FolderCascadeDeleteStatus{Requester: leftoverUser}
	now := metav1.Now()
	store.existing["root"].DeletionTimestamp = &now

	_, _, err := s.Delete(requesterCtx(requesterUser), "root", nil, forceDelete())
	require.NoError(t, err)
	require.Equal(t, leftoverUser, store.existing["root"].Status.CascadeDelete.Requester)
}

func TestCascadeDelete_FailedDeleteLeavesNoRequester(t *testing.T) {
	setRequesterToggles(t, true)
	store, s := newRequesterStore()
	store.deleteErr = errors.New("boom")

	_, _, err := s.Delete(requesterCtx(requesterUser), "root", nil, forceDelete())
	require.Error(t, err)
	require.Nil(t, store.existing["root"].DeletionTimestamp)
	require.Nil(t, store.existing["root"].Status.CascadeDelete, "the requester is only written with the delete")
}

func TestCascadeDelete_ValidatesOnceInTheDeleteWrite(t *testing.T) {
	setRequesterToggles(t, true)
	store, s := newRequesterStore()
	var calls int
	validate := func(context.Context, runtime.Object) error { calls++; return nil }

	_, _, err := s.Delete(requesterCtx(requesterUser), "root", validate, forceDelete())
	require.NoError(t, err)
	require.Equal(t, 1, calls)
	require.NotNil(t, store.existing["root"].DeletionTimestamp)
}

func TestCascadeDelete_RejectedDeleteRecordsNothing(t *testing.T) {
	setRequesterToggles(t, true)
	store, s := newRequesterStore()
	reject := func(context.Context, runtime.Object) error {
		return apierrors.NewBadRequest("folder is not empty")
	}

	_, _, err := s.Delete(requesterCtx(requesterUser), "root", reject, forceDelete())
	require.True(t, apierrors.IsBadRequest(err), "got %v", err)
	require.Nil(t, store.existing["root"].DeletionTimestamp)
	require.Nil(t, store.existing["root"].Status.CascadeDelete)
}

func TestCascadeDelete_NilOptionsOnADeleteThatSkipsThePin(t *testing.T) {
	t.Run("a terminating folder", func(t *testing.T) {
		setRequesterToggles(t, true)
		store, s := newRequesterStore()
		now := metav1.Now()
		store.existing["root"].DeletionTimestamp = &now

		_, _, err := s.Delete(requesterCtx(requesterUser), "root", nil, nil)
		require.NoError(t, err)
	})

	t.Run("a controller subfolder delete", func(t *testing.T) {
		setRequesterToggles(t, true)
		store, s := newRequesterStore()
		addSubfolder(store)

		_, _, err := s.Delete(requesterCtx(requesterApp), "child", nil, nil)
		require.NoError(t, err)
	})
}

func TestCascadeFinalizerDeleteStrategy_AppliesTheRequesterDecision(t *testing.T) {
	user := cascadeDeleteRequesterOf(requesterUser)
	tests := []struct {
		name   string
		ctx    context.Context
		before *foldersv1.FolderCascadeDeleteStatus
		want   *foldersv1.FolderCascadeDeleteStatus
	}{
		{"no decision leaves the status alone", context.Background(), &foldersv1.FolderCascadeDeleteStatus{Requester: leftoverUser}, &foldersv1.FolderCascadeDeleteStatus{Requester: leftoverUser}},
		{"records on a folder without a status", withCascadeRequesterOnDelete(context.Background(), user), nil, &foldersv1.FolderCascadeDeleteStatus{Requester: user}},
		{"replaces a leftover", withCascadeRequesterOnDelete(context.Background(), user), &foldersv1.FolderCascadeDeleteStatus{Requester: leftoverUser}, &foldersv1.FolderCascadeDeleteStatus{Requester: user}},
		{"nil clears the leftover and the empty status", withCascadeRequesterOnDelete(context.Background(), nil), &foldersv1.FolderCascadeDeleteStatus{Requester: leftoverUser}, nil},
		{"nil keeps the rest of the status", withCascadeRequesterOnDelete(context.Background(), nil), &foldersv1.FolderCascadeDeleteStatus{Requester: leftoverUser, Errors: []string{"e"}}, &foldersv1.FolderCascadeDeleteStatus{Errors: []string{"e"}}},
		{"nil on a folder without a status adds none", withCascadeRequesterOnDelete(context.Background(), nil), nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFolder("root")
			f.Status.CascadeDelete = tt.before

			cascadeFinalizerDeleteStrategy{}.CheckGracefulDelete(tt.ctx, f, nil)
			require.Equal(t, tt.want, f.Status.CascadeDelete)
		})
	}
}
