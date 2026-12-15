package cascadedelete

import (
	"context"
	"fmt"

	"github.com/open-feature/go-sdk/openfeature"

	"github.com/grafana/grafana/pkg/services/featuremgmt"
)

// NotebooksEnabled reports whether notebooks are enabled for a namespace.
type NotebooksEnabled func(ctx context.Context, namespace string) (bool, error)

// NewNotebookHandler deletes a folder's notebooks while enabled reports them on for the folder's
// namespace. Otherwise it lists none, so the folder is released and its notebooks stay.
func NewNotebookHandler(search ChildLister, deleter ChildDeleter, enabled NotebooksEnabled) KindHandler {
	h := notebooks{search: search, enabled: enabled}
	return KindHandler{Kind: ChildNotebook, Lister: h, Deleter: deleter}
}

type notebooks struct {
	search  ChildLister
	enabled NotebooksEnabled
}

func (h notebooks) ListChildren(ctx context.Context, namespace, folderUID string, kind ChildKind, offset, limit int64) ([]Child, int64, error) {
	on, err := h.enabled(ctx, namespace)
	if err != nil {
		return nil, 0, err
	}
	if !on {
		return nil, 0, nil
	}
	return h.search.ListChildren(ctx, namespace, folderUID, kind, offset, limit)
}

// DashboardNotebooksEnabled evaluates dashboard.notebooks for namespace, targeting the namespace as
// request handling does. As for variables, an unknown flag reads as off and any other failure is an
// error, so the folder is retried rather than released with its notebooks left behind.
func DashboardNotebooksEnabled(ctx context.Context, namespace string) (bool, error) {
	return notebooksEnabled(ctx, openfeature.NewDefaultClient(), namespace)
}

func notebooksEnabled(ctx context.Context, client *openfeature.Client, namespace string) (bool, error) {
	evalCtx := openfeature.NewEvaluationContext(namespace, map[string]any{"namespace": namespace})
	details, err := client.BooleanValueDetails(ctx, featuremgmt.FlagDashboardNotebooks, false, evalCtx)
	if err == nil {
		return details.Value, nil
	}
	if details.ErrorCode == openfeature.FlagNotFoundCode {
		return false, nil
	}
	return false, fmt.Errorf("evaluate %s: %w", featuremgmt.FlagDashboardNotebooks, err)
}
