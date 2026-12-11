package dashboard

import (
	"time"

	authlib "github.com/grafana/authlib/types"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/registry/generic/registry"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

func registerNotebookRevisionHooks(store *registry.Store, info func(string, ...any)) {
	store.AfterCreate = func(obj runtime.Object, opts *metav1.CreateOptions) {
		if len(opts.DryRun) == 0 {
			logNotebookRevision(obj, "create", info)
		}
	}
	store.AfterUpdate = func(obj runtime.Object, opts *metav1.UpdateOptions) {
		if len(opts.DryRun) == 0 {
			logNotebookRevision(obj, "update", info)
		}
	}
}

// Called with the object returned by storage. A metadata-only update or retry can
// return the same generation: use its stored edit time so replay cannot turn
// that revision into activity on a later day.
func logNotebookRevision(obj runtime.Object, operation string, info func(string, ...any)) {
	meta, err := utils.MetaAccessor(obj)
	if err != nil || meta.GetUID() == "" || meta.GetDeletionTimestamp() != nil {
		return
	}
	ns, err := authlib.ParseNamespace(meta.GetNamespace())
	if err != nil || ns.StackID <= 0 {
		return
	}

	actor := meta.GetCreatedBy()
	revision := meta.GetGeneration()
	at := meta.GetCreationTimestamp().Time
	switch operation {
	case "create":
		if revision != 1 {
			return
		}
	case "update":
		updated, err := meta.GetUpdatedTimestamp()
		if revision <= 1 || err != nil || updated == nil {
			return
		}
		actor = meta.GetUpdatedBy()
		at = *updated
	default:
		return
	}
	if at.IsZero() {
		return
	}
	info("Notebook revision persisted", "stack_id", ns.StackID, "notebook_uid", string(meta.GetUID()),
		"notebook_revision", revision, "operation", operation, "actor_kind", notebookActorKind(actor), "event_timestamp", at.UTC().Format(time.RFC3339Nano))
}

func notebookActorKind(actor string) string {
	kind, id, err := authlib.ParseTypeID(actor)
	if err == nil && id != "" {
		switch kind {
		case authlib.TypeUser:
			return "user"
		case authlib.TypeAccessPolicy:
			return "access_policy"
		case authlib.TypeServiceAccount:
			return "service_account"
		}
	}
	return "other"
}
