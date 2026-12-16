package dashboard

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/admission"
	"k8s.io/apiserver/pkg/registry/rest"

	authlib "github.com/grafana/authlib/types"

	dashv2beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2beta1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

const testDeleteFinalizer = "comments.grafana.app/test"

type fixedNotebookDeleteExtras string

func (f fixedNotebookDeleteExtras) DeleteFinalizer(context.Context) string { return string(f) }

func terminatingNotebook(name string, finalizers ...string) *dashv2beta1.Notebook {
	nb := newNotebook(name)
	now := metav1.Now()
	nb.DeletionTimestamp = &now
	nb.Finalizers = finalizers
	nb.Labels = map[string]string{utils.LabelKeyTerminating: utils.LabelValueTerminating}
	return nb
}

func TestNotebookDeleteStrategy(t *testing.T) {
	ctx := t.Context()

	t.Run("stamps the finalizer and the terminating label when the extras return one", func(t *testing.T) {
		nb := newNotebook("nb")
		s := notebookDeleteStrategy{extras: fixedNotebookDeleteExtras(testDeleteFinalizer)}

		require.False(t, s.CheckGracefulDelete(ctx, nb, &metav1.DeleteOptions{}))

		require.Equal(t, []string{testDeleteFinalizer}, nb.Finalizers)
		require.Equal(t, utils.LabelValueTerminating, nb.Labels[utils.LabelKeyTerminating])
	})

	t.Run("does not add the finalizer twice", func(t *testing.T) {
		nb := newNotebook("nb")
		nb.Finalizers = []string{testDeleteFinalizer}
		s := notebookDeleteStrategy{extras: fixedNotebookDeleteExtras(testDeleteFinalizer)}

		s.CheckGracefulDelete(ctx, nb, &metav1.DeleteOptions{})

		require.Equal(t, []string{testDeleteFinalizer}, nb.Finalizers)
	})

	// Without a finalizer the store deletes the notebook at once, so nothing is stamped.
	t.Run("leaves the notebook alone with the no-op extras", func(t *testing.T) {
		nb := newNotebook("nb")
		s := notebookDeleteStrategy{extras: NoopNotebookDeleteExtras{}}

		require.False(t, s.CheckGracefulDelete(ctx, nb, &metav1.DeleteOptions{}))

		require.Empty(t, nb.Finalizers)
		require.NotContains(t, nb.Labels, utils.LabelKeyTerminating)
	})

	t.Run("labels a notebook held back by another finalizer", func(t *testing.T) {
		nb := newNotebook("nb")
		nb.Finalizers = []string{"someone-else"}
		s := notebookDeleteStrategy{}

		s.CheckGracefulDelete(ctx, nb, &metav1.DeleteOptions{})

		require.Equal(t, []string{"someone-else"}, nb.Finalizers)
		require.Equal(t, utils.LabelValueTerminating, nb.Labels[utils.LabelKeyTerminating])
	})
}

func TestDashboardsAPIBuilderValidateTerminatingNotebook(t *testing.T) {
	builder := &DashboardsAPIBuilder{}
	userCtx := identity.WithRequester(t.Context(), &identity.StaticRequester{Type: "user", UserUID: "u1", OrgID: 1})
	serviceCtx := identity.WithServiceIdentityContext(t.Context(), 1)

	t.Run("refuses a user update of a notebook being deleted", func(t *testing.T) {
		old := terminatingNotebook("nb", testDeleteFinalizer)
		nb := newNotebook("nb")

		err := builder.Validate(userCtx, notebookAttributesWithOld(admission.Update, nb, old, &metav1.UpdateOptions{}), nil)

		require.True(t, apierrors.IsConflict(err), "expected a Conflict, got %v", err)
	})

	t.Run("lets a service identity release the finalizer", func(t *testing.T) {
		old := terminatingNotebook("nb", testDeleteFinalizer)
		nb := terminatingNotebook("nb")

		err := builder.Validate(serviceCtx, notebookAttributesWithOld(admission.Update, nb, old, &metav1.UpdateOptions{}), nil)

		require.NoError(t, err)
	})

	t.Run("lets a user update a notebook that is not being deleted", func(t *testing.T) {
		err := builder.Validate(userCtx, notebookAttributesWithOld(admission.Update, newNotebook("nb"), newNotebook("nb"), &metav1.UpdateOptions{}), nil)

		require.NoError(t, err)
	})
}

func TestDashboardsAPIBuilderMutateTerminatingNotebook(t *testing.T) {
	builder := &DashboardsAPIBuilder{}
	ctx := t.Context()

	t.Run("keeps the terminating label on an update of a notebook being deleted", func(t *testing.T) {
		old := terminatingNotebook("nb", testDeleteFinalizer)
		nb := newNotebook("nb")
		nb.DeletionTimestamp = old.DeletionTimestamp

		require.NoError(t, builder.Mutate(ctx, notebookAttributesWithOld(admission.Update, nb, old, &metav1.UpdateOptions{}), nil))

		require.Equal(t, utils.LabelValueTerminating, nb.Labels[utils.LabelKeyTerminating])
	})

	t.Run("adds no label to a notebook that is not being deleted", func(t *testing.T) {
		nb := newNotebook("nb")

		require.NoError(t, builder.Mutate(ctx, notebookAttributesWithOld(admission.Update, nb, newNotebook("nb"), &metav1.UpdateOptions{}), nil))

		require.NotContains(t, nb.Labels, utils.LabelKeyTerminating)
	})
}

func TestAcceptedIfPending(t *testing.T) {
	nb := newNotebook("nb")

	cases := map[string]struct {
		options    *metav1.DeleteOptions
		deleted    bool
		err        error
		wantAccept bool
	}{
		"left terminating": {options: &metav1.DeleteOptions{}, wantAccept: true},
		"deleted at once":  {options: &metav1.DeleteOptions{}, deleted: true},
		"failed":           {options: &metav1.DeleteOptions{}, err: apierrors.NewNotFound(dashv2beta1.NotebookResourceInfo.GroupResource(), "nb")},
		"dry run":          {options: &metav1.DeleteOptions{DryRun: []string{metav1.DryRunAll}}},
		"no options":       {options: nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			obj, deleted, err := acceptedIfPending(tc.options, nb, tc.deleted, tc.err)

			require.Same(t, nb, obj)
			require.Equal(t, tc.deleted, deleted)
			require.Equal(t, tc.err, err)
			if tc.options == nil {
				return
			}
			orphan := tc.options.OrphanDependents //nolint:staticcheck // SA1019: the field the apiserver handler reads to pick 202.
			if tc.wantAccept {
				require.NotNil(t, orphan)
				require.False(t, *orphan)
			} else {
				require.Nil(t, orphan)
			}
		})
	}
}

// fakeNotebookStore records the identity and the finalizer decision each delete runs with.
type fakeNotebookStore struct {
	nb *dashv2beta1.Notebook

	deletes         int
	deletedAsSvc    bool
	finalizer       string
	finalizerPassed bool
}

func (f *fakeNotebookStore) Get(context.Context, string, *metav1.GetOptions) (runtime.Object, error) {
	return f.nb.DeepCopy(), nil
}

func (f *fakeNotebookStore) Delete(ctx context.Context, _ string, _ rest.ValidateObjectFunc, _ *metav1.DeleteOptions) (runtime.Object, bool, error) {
	f.deletes++
	f.deletedAsSvc = identity.IsServiceIdentity(ctx)
	f.finalizer, f.finalizerPassed = notebookDeleteFinalizerFrom(ctx)
	return f.nb, false, nil
}

func TestNotebookDeleter(t *testing.T) {
	userCtx := identity.WithRequester(t.Context(), &identity.StaticRequester{Type: "user", UserUID: "u1", OrgID: 1})
	stored := func(finalizers ...string) *dashv2beta1.Notebook {
		nb := newNotebook("nb")
		nb.Namespace = "default"
		nb.Finalizers = finalizers
		return nb
	}

	t.Run("a delete that removes the notebook at once is left to storage, as the requester", func(t *testing.T) {
		store := &fakeNotebookStore{nb: stored()}
		d := notebookDeleter{store: store, extras: NoopNotebookDeleteExtras{}, access: authlib.FixedAccessClient(false)}

		_, _, err := d.delete(userCtx, "nb", nil, &metav1.DeleteOptions{})

		require.NoError(t, err, "storage checks the delete, not the access client")
		require.Equal(t, 1, store.deletes)
		require.False(t, store.deletedAsSvc)
		require.True(t, store.finalizerPassed)
		require.Empty(t, store.finalizer)
	})

	t.Run("a delete that stamps a finalizer needs only delete access, and writes as the service", func(t *testing.T) {
		store := &fakeNotebookStore{nb: stored()}
		d := notebookDeleter{store: store, extras: fixedNotebookDeleteExtras(testDeleteFinalizer), access: authlib.FixedAccessClient(true)}

		_, _, err := d.delete(userCtx, "nb", nil, &metav1.DeleteOptions{})

		require.NoError(t, err)
		require.True(t, store.deletedAsSvc)
		require.Equal(t, testDeleteFinalizer, store.finalizer)
	})

	t.Run("a requester who may not delete is refused before the write", func(t *testing.T) {
		store := &fakeNotebookStore{nb: stored()}
		d := notebookDeleter{store: store, extras: fixedNotebookDeleteExtras(testDeleteFinalizer), access: authlib.FixedAccessClient(false)}

		_, _, err := d.delete(userCtx, "nb", nil, &metav1.DeleteOptions{})

		require.True(t, apierrors.IsForbidden(err), "got %v", err)
		require.Zero(t, store.deletes)
	})

	t.Run("deleting a notebook that already has a finalizer also writes as the service", func(t *testing.T) {
		store := &fakeNotebookStore{nb: stored("someone-else")}
		d := notebookDeleter{store: store, extras: NoopNotebookDeleteExtras{}, access: authlib.FixedAccessClient(true)}

		_, _, err := d.delete(userCtx, "nb", nil, &metav1.DeleteOptions{})

		require.NoError(t, err)
		require.True(t, store.deletedAsSvc)
	})

	t.Run("without an access client storage keeps checking the requester", func(t *testing.T) {
		store := &fakeNotebookStore{nb: stored()}
		d := notebookDeleter{store: store, extras: fixedNotebookDeleteExtras(testDeleteFinalizer)}

		_, _, err := d.delete(userCtx, "nb", nil, &metav1.DeleteOptions{})

		require.NoError(t, err)
		require.False(t, store.deletedAsSvc)
		require.Equal(t, testDeleteFinalizer, store.finalizer)
	})
}

func TestNotebookDeleteStrategyUsesTheDecidedFinalizer(t *testing.T) {
	s := notebookDeleteStrategy{extras: fixedNotebookDeleteExtras(testDeleteFinalizer)}

	t.Run("a decision of none is kept, whatever the extras say now", func(t *testing.T) {
		nb := newNotebook("nb")
		s.CheckGracefulDelete(withNotebookDeleteFinalizer(t.Context(), ""), nb, &metav1.DeleteOptions{})
		require.Empty(t, nb.Finalizers)
	})

	t.Run("a collection delete, with no decision, asks the extras", func(t *testing.T) {
		nb := newNotebook("nb")
		s.CheckGracefulDelete(t.Context(), nb, &metav1.DeleteOptions{})
		require.Equal(t, []string{testDeleteFinalizer}, nb.Finalizers)
	})
}
