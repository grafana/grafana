package dashboard

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apiserver/pkg/registry/generic/registry"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

func TestNotebookRevisionReplay(t *testing.T) {
	created := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	notebook := &unstructured.Unstructured{}
	notebook.SetNamespace("stacks-123")
	notebook.SetUID("stable-uid")
	notebook.SetGeneration(1)
	notebook.SetCreationTimestamp(metav1.NewTime(created))
	notebook.SetAnnotations(map[string]string{utils.AnnoKeyCreatedBy: "service-account:123"})
	var rows [][]any
	record := func(msg string, args ...any) {
		require.Equal(t, "Notebook revision persisted", msg)
		rows = append(rows, args)
	}
	store := &registry.Store{}
	registerNotebookRevisionHooks(store, record)
	store.AfterCreate(notebook, &metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}})
	store.AfterCreate(notebook, &metav1.CreateOptions{})
	store.AfterUpdate(notebook, &metav1.UpdateOptions{}) // unchanged first generation
	notebook.SetGeneration(2)
	notebook.SetAnnotations(map[string]string{utils.AnnoKeyUpdatedBy: "user:123", utils.AnnoKeyUpdatedTimestamp: "2026-12-03T12:00:00Z"})
	store.AfterUpdate(notebook, &metav1.UpdateOptions{DryRun: []string{metav1.DryRunAll}})
	store.AfterUpdate(notebook, &metav1.UpdateOptions{})
	notebook.SetResourceVersion("different-storage-version")
	store.AfterUpdate(notebook, &metav1.UpdateOptions{})
	require.Len(t, rows, 3)
	require.Equal(t, [][]any{
		{"stack_id", int64(123), "notebook_uid", "stable-uid", "notebook_revision", int64(1), "operation", "create", "actor_kind", "service_account", "event_timestamp", "2026-12-01T12:00:00Z"},
		{"stack_id", int64(123), "notebook_uid", "stable-uid", "notebook_revision", int64(2), "operation", "update", "actor_kind", "user", "event_timestamp", "2026-12-03T12:00:00Z"},
	}, rows[:2])
	require.Equal(t, rows[1], rows[2])
	notebook.SetNamespace("default")
	store.AfterUpdate(notebook, &metav1.UpdateOptions{})
	notebook.SetNamespace("stacks-123")
	deleted := metav1.Now()
	notebook.SetDeletionTimestamp(&deleted)
	store.AfterUpdate(notebook, &metav1.UpdateOptions{})
	require.Len(t, rows, 3)
}

func TestNotebookActorKind(t *testing.T) {
	require.Equal(t, "access_policy", notebookActorKind("access-policy:123"))
	for _, actor := range []string{"", "user:", "strange:123"} {
		require.Equal(t, "other", notebookActorKind(actor))
	}
}
