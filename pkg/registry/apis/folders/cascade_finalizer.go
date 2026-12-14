package folders

import (
	"context"
	"slices"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/registry/rest"

	foldersv1 "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
)

// The cascade-delete finalizer is server-owned: the cascade controller relies on it being present on
// a folder whose delete starts while the flag is on. It is stamped on create and again when the delete
// starts, and stripped when the delete starts with the flag off. A client that adds it would get a
// folder stuck terminating; one that drops it would skip the cascade and orphan the folder's contents.

// applyCascadeDeleteFinalizerOnCreate stamps the finalizer when enabled and otherwise strips any
// client-sent copy, so a flag-off create is identical to one without this feature.
func applyCascadeDeleteFinalizerOnCreate(f *foldersv1.Folder, enabled bool) {
	setCascadeDeleteFinalizer(f, enabled)
}

// preserveCascadeDeleteFinalizerOnUpdate makes the incoming update f carry the same cascade
// finalizer state as the stored folder old, whatever the client sent:
//   - stored folder has it: it is put back if the client left it out. PUT replaces metadata
//     wholesale, so clients that replay whole objects (Terraform, export/import, provisioning) or
//     send "finalizers": null would otherwise drop it and the folder would later be deleted
//     without its cascade.
//   - stored folder lacks it: it is stripped if the client added it. Only a flag-on create or delete
//     may stamp it; adding it in an update would backfill folders that are not being deleted.
//   - stored folder has it and is terminating: the client's finalizers are left as sent, so the
//     finalizer may be removed. This is the only way it goes away, and how the cascade controller
//     releases the folder once its descendants are gone.
//
// The state is read from old, not f, because f is client input: its finalizers and deletion
// timestamp are exactly what is being guarded. Mismatches are corrected silently rather than
// rejected so those whole-object clients keep working.
func preserveCascadeDeleteFinalizerOnUpdate(f, old *foldersv1.Folder) {
	had := hasCascadeDeleteFinalizer(old)
	if had && old.DeletionTimestamp != nil {
		return
	}
	setCascadeDeleteFinalizer(f, had)
}

func hasCascadeDeleteFinalizer(f *foldersv1.Folder) bool {
	return slices.Contains(f.Finalizers, foldersv1.CascadeDeleteFinalizer)
}

func setCascadeDeleteFinalizer(f *foldersv1.Folder, present bool) {
	has := hasCascadeDeleteFinalizer(f)
	switch {
	case present && !has:
		f.Finalizers = append(f.Finalizers, foldersv1.CascadeDeleteFinalizer)
	case !present && has:
		f.Finalizers = slices.DeleteFunc(f.Finalizers, func(s string) bool { return s == foldersv1.CascadeDeleteFinalizer })
		if len(f.Finalizers) == 0 {
			f.Finalizers = nil
		}
	}
}

type cascadeFinalizerOnDeleteKey struct{}

// withCascadeFinalizerOnDelete records whether the folder being deleted must carry the finalizer, for
// the store's delete strategy to apply in the same write that marks it terminating.
func withCascadeFinalizerOnDelete(ctx context.Context, present bool) context.Context {
	return context.WithValue(ctx, cascadeFinalizerOnDeleteKey{}, present)
}

func cascadeFinalizerOnDelete(ctx context.Context) (present, ok bool) {
	present, ok = ctx.Value(cascadeFinalizerOnDeleteKey{}).(bool)
	return present, ok
}

// hasCascadeFinalizerOnDelete reports whether f carries the finalizer once the delete is applied, so
// validation sees the state the delete will persist rather than the stored one.
func hasCascadeFinalizerOnDelete(ctx context.Context, f *foldersv1.Folder) bool {
	if present, ok := cascadeFinalizerOnDelete(ctx); ok {
		return present
	}
	return hasCascadeDeleteFinalizer(f)
}

// cascadeFinalizerDeleteStrategy applies the finalizer and requester decisions carried by the context.
// The store calls CheckGracefulDelete inside the write that sets the deletion timestamp, and skips it
// for folders already terminating, so they change together with the delete or not at all.
type cascadeFinalizerDeleteStrategy struct {
	rest.RESTDeleteStrategy
}

var _ rest.RESTGracefulDeleteStrategy = cascadeFinalizerDeleteStrategy{}

func (cascadeFinalizerDeleteStrategy) CheckGracefulDelete(ctx context.Context, obj runtime.Object, _ *metav1.DeleteOptions) bool {
	if f, ok := obj.(*foldersv1.Folder); ok {
		if present, ok := cascadeFinalizerOnDelete(ctx); ok {
			setCascadeDeleteFinalizer(f, present)
		}
		if requester, ok := cascadeRequesterFromContext(ctx); ok {
			setCascadeDeleteRequester(f, requester)
		}
	}
	return false
}
