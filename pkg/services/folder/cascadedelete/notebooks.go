package cascadedelete

import (
	"context"

	"github.com/open-feature/go-sdk/openfeature"

	"github.com/grafana/grafana/pkg/services/featuremgmt"
)

// NotebooksEnabled reports whether notebooks are enabled for a namespace.
type NotebooksEnabled func(ctx context.Context, namespace string) (bool, error)

// NewNotebookHandler deletes a folder's notebooks while enabled reports them on for the folder's
// namespace. Otherwise it lists none, so the folder is released and its notebooks stay.
func NewNotebookHandler(search ChildLister, deleter ChildDeleter, enabled NotebooksEnabled) KindHandler {
	return KindHandler{Kind: ChildNotebook, Lister: flagGatedLister{search: search, enabled: enabled}, Deleter: deleter}
}

// DashboardNotebooksEnabled evaluates dashboard.notebooks for namespace.
func DashboardNotebooksEnabled(ctx context.Context, namespace string) (bool, error) {
	return notebooksEnabled(ctx, openfeature.NewDefaultClient(), namespace)
}

func notebooksEnabled(ctx context.Context, client *openfeature.Client, namespace string) (bool, error) {
	return flagEnabled(ctx, client, featuremgmt.FlagDashboardNotebooks, namespace)
}
