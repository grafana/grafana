package dashboard

import (
	"context"
	"errors"
	"fmt"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/registry/generic/registry"
	"k8s.io/apiserver/pkg/registry/rest"
	"k8s.io/apiserver/pkg/util/dryrun"
	"k8s.io/utils/ptr"

	authlib "github.com/grafana/authlib/types"

	dashv2beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2beta1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
)

// NotebookDeleteExtras lets other builds (Enterprise) hold a notebook back once its delete starts,
// until what they keep about it (comments) is cleaned up. The OSS build ships a no-op, so a
// notebook is deleted at once.
type NotebookDeleteExtras interface {
	// DeleteFinalizer is the finalizer to stamp on a notebook in the request's namespace when its
	// delete starts, or "" for none. Whoever returns one must run the controller that removes it:
	// a notebook whose finalizer nobody removes stays terminating for good.
	DeleteFinalizer(ctx context.Context) string
}

type NoopNotebookDeleteExtras struct{}

func (NoopNotebookDeleteExtras) DeleteFinalizer(context.Context) string { return "" }

func ProvideNoopNotebookDeleteExtras() NotebookDeleteExtras {
	return NoopNotebookDeleteExtras{}
}

// notebookDeleteStrategy stamps the finalizer notebookStore decided on, and the terminating label, on
// a notebook whose delete starts. The store calls CheckGracefulDelete inside the write that sets the
// deletion timestamp, and skips it for notebooks already terminating, so the stamp lands with the
// delete or not at all. Stamping only here, rather than on create, needs no backfill of existing
// notebooks.
type notebookDeleteStrategy struct {
	rest.RESTDeleteStrategy
}

var _ rest.RESTGracefulDeleteStrategy = notebookDeleteStrategy{}

func (s notebookDeleteStrategy) CheckGracefulDelete(ctx context.Context, obj runtime.Object, _ *metav1.DeleteOptions) bool {
	nb, ok := obj.(*dashv2beta1.Notebook)
	if !ok {
		return false
	}
	// Every delete goes through notebookStore.Delete, which decides; without a decision nothing is stamped.
	finalizer, _ := notebookDeleteFinalizerFrom(ctx)
	if finalizer != "" && !slices.Contains(nb.Finalizers, finalizer) {
		nb.Finalizers = append(nb.Finalizers, finalizer)
	}
	// Any finalizer keeps the notebook readable after the delete, including one a client added.
	if len(nb.Finalizers) > 0 {
		if nb.Labels == nil {
			nb.Labels = map[string]string{}
		}
		nb.Labels[utils.LabelKeyTerminating] = utils.LabelValueTerminating
	}
	// No grace period: the finalizers alone decide whether the delete waits.
	return false
}

type notebookDeleteFinalizerKey struct{}

// withNotebookDeleteFinalizer passes the finalizer notebookStore decided on to the delete strategy,
// so the strategy stamps the one the requester was authorized for.
func withNotebookDeleteFinalizer(ctx context.Context, finalizer string) context.Context {
	return context.WithValue(ctx, notebookDeleteFinalizerKey{}, finalizer)
}

func notebookDeleteFinalizerFrom(ctx context.Context) (string, bool) {
	finalizer, ok := ctx.Value(notebookDeleteFinalizerKey{}).(string)
	return finalizer, ok
}

// notebookStore is the notebook storage, with two changes to delete:
//
//   - A delete that leaves the notebook behind a finalizer is a write to it, which storage
//     authorizes as an update. So that deleting doesn't take write access, the requester's delete
//     access is checked here and that write is done as the service identity, as folders do.
//   - It answers 202 Accepted, rather than 200 OK, to a delete that leaves the notebook
//     terminating: a 200 reads as "deleted" while the notebook is still there.
//
// It serves no collection delete: the store would delete each notebook without going through
// Delete, skipping both. Nothing deletes notebooks as a collection.
type notebookStore struct {
	grafanarest.Storage
	rest.Watcher
	extras NotebookDeleteExtras
	access authlib.AccessClient
}

func newNotebookStore(store *registry.Store, extras NotebookDeleteExtras, access authlib.AccessClient) notebookStore {
	return notebookStore{Storage: store, Watcher: store, extras: extras, access: access}
}

func (s notebookStore) Delete(ctx context.Context, name string, deleteValidation rest.ValidateObjectFunc, options *metav1.DeleteOptions) (runtime.Object, bool, error) {
	d := notebookDeleter{store: s.Storage, extras: s.extras, access: s.access}
	obj, deleted, err := d.delete(ctx, name, deleteValidation, options)
	return acceptedIfPending(options, obj, deleted, err)
}

// notebookGetDeleter is the part of the store a notebook delete uses.
type notebookGetDeleter interface {
	rest.Getter
	rest.GracefulDeleter
}

type notebookDeleter struct {
	store  notebookGetDeleter
	extras NotebookDeleteExtras
	access authlib.AccessClient
}

func (d notebookDeleter) delete(ctx context.Context, name string, deleteValidation rest.ValidateObjectFunc, options *metav1.DeleteOptions) (runtime.Object, bool, error) {
	var finalizer string
	if d.extras != nil {
		finalizer = d.extras.DeleteFinalizer(ctx)
	}
	ctx = withNotebookDeleteFinalizer(ctx, finalizer)
	if d.access == nil {
		return d.store.Delete(ctx, name, deleteValidation, options)
	}
	existing, err := d.store.Get(ctx, name, &metav1.GetOptions{})
	if err != nil {
		return nil, false, err
	}
	nb, ok := existing.(*dashv2beta1.Notebook)
	if !ok {
		return nil, false, fmt.Errorf("expected a notebook, got %T", existing)
	}
	if finalizer == "" && len(nb.Finalizers) == 0 {
		// Removed at once: storage checks the delete itself.
		return d.store.Delete(ctx, name, deleteValidation, options)
	}
	if err := d.checkDeleteAccess(ctx, nb); err != nil {
		return nil, false, err
	}
	ns, err := authlib.ParseNamespace(nb.Namespace)
	if err != nil {
		return nil, false, err
	}
	return d.store.Delete(identity.WithServiceIdentityContext(ctx, ns.OrgID), name, deleteValidation, options)
}

// checkDeleteAccess refuses the delete unless the requester may delete the notebook, which storage
// no longer checks once the write is done as the service identity.
func (d notebookDeleter) checkDeleteAccess(ctx context.Context, nb *dashv2beta1.Notebook) error {
	user, err := identity.GetRequester(ctx)
	if err != nil {
		return apierrors.NewUnauthorized("valid user is required")
	}
	meta, err := utils.MetaAccessor(nb)
	if err != nil {
		return err
	}
	gvr := dashv2beta1.NotebookResourceInfo.GroupVersionResource()
	resp, err := d.access.Check(ctx, user, authlib.CheckRequest{
		Verb:      utils.VerbDelete,
		Group:     gvr.Group,
		Resource:  gvr.Resource,
		Namespace: nb.Namespace,
		Name:      nb.Name,
	}, meta.GetFolder())
	if err != nil {
		return err
	}
	if !resp.Allowed {
		return apierrors.NewForbidden(gvr.GroupResource(), nb.Name, errors.New("access denied"))
	}
	return nil
}

// acceptedIfPending makes the handler answer 202 for a notebook left terminating: it reads the
// deprecated OrphanDependents after Delete returns, so it is set on the caller's options, not a copy.
func acceptedIfPending(options *metav1.DeleteOptions, obj runtime.Object, deleted bool, err error) (runtime.Object, bool, error) {
	if err == nil && !deleted && options != nil && !dryrun.IsDryRun(options.DryRun) {
		options.OrphanDependents = ptr.To(false) //nolint:staticcheck // SA1019: the field the apiserver handler reads to pick 202.
	}
	return obj, deleted, err
}

// validateTerminatingNotebookUpdate refuses user edits to a notebook whose delete has started.
// Users can't see it any more, and a stale save replays the metadata it read before the delete,
// which would drop the finalizers and release the notebook before its cleanup ran. Only service
// identities (the controllers that own the finalizers) may update it.
func validateTerminatingNotebookUpdate(ctx context.Context, old *dashv2beta1.Notebook) error {
	if old == nil || old.DeletionTimestamp == nil || identity.IsServiceIdentity(ctx) {
		return nil
	}
	return apierrors.NewConflict(dashv2beta1.NotebookResourceInfo.GroupResource(), old.Name,
		fmt.Errorf("the notebook is being deleted"))
}

// preserveTerminatingLabel keeps the terminating label on an update of a notebook being deleted,
// so a controller releasing its finalizer can't make the notebook reappear in lists.
func preserveTerminatingLabel(nb, stored *dashv2beta1.Notebook) {
	if stored == nil || stored.DeletionTimestamp == nil || stored.Labels[utils.LabelKeyTerminating] == "" {
		return
	}
	if nb.Labels == nil {
		nb.Labels = map[string]string{}
	}
	nb.Labels[utils.LabelKeyTerminating] = stored.Labels[utils.LabelKeyTerminating]
}
