package cascadedelete

import (
	"context"
	"fmt"

	"github.com/open-feature/go-sdk/openfeature"

	"github.com/grafana/grafana/pkg/services/featuremgmt"
)

// VariablesEnabled reports whether global variables are enabled for a namespace.
type VariablesEnabled func(ctx context.Context, namespace string) (bool, error)

// NewVariableHandler deletes a folder's global variables while enabled reports them on for the
// folder's namespace. Otherwise it lists none, so the folder is released and its variables stay.
func NewVariableHandler(search ChildLister, deleter ChildDeleter, enabled VariablesEnabled) KindHandler {
	h := variables{search: search, enabled: enabled}
	return KindHandler{Kind: ChildVariable, Lister: h, Deleter: deleter}
}

type variables struct {
	search  ChildLister
	enabled VariablesEnabled
}

func (h variables) ListChildren(ctx context.Context, namespace, folderUID string, kind ChildKind, offset, limit int64) ([]Child, int64, error) {
	on, err := h.enabled(ctx, namespace)
	if err != nil {
		return nil, 0, err
	}
	if !on {
		return nil, 0, nil
	}
	return h.search.ListChildren(ctx, namespace, folderUID, kind, offset, limit)
}

// GlobalVariablesEnabled evaluates grafana.dashboardGlobalVariables for namespace, targeting the
// namespace as request handling does. An unknown flag reads as off, as it does in the folders and
// dashboard APIs. Any other failure is an error, so the folder is retried rather than released with its
// variables left behind. That includes a parse error or a type mismatch, which a remote provider also
// returns for a malformed or empty response, a rejected evaluation context, and a provider that is not
// ready, which the client reports without an error code.
func GlobalVariablesEnabled(ctx context.Context, namespace string) (bool, error) {
	return variablesEnabled(ctx, openfeature.NewDefaultClient(), namespace)
}

func variablesEnabled(ctx context.Context, client *openfeature.Client, namespace string) (bool, error) {
	evalCtx := openfeature.NewEvaluationContext(namespace, map[string]any{"namespace": namespace})
	details, err := client.BooleanValueDetails(ctx, featuremgmt.FlagGrafanaDashboardGlobalVariables, false, evalCtx)
	if err == nil {
		return details.Value, nil
	}
	if details.ErrorCode == openfeature.FlagNotFoundCode {
		return false, nil
	}
	return false, fmt.Errorf("evaluate %s: %w", featuremgmt.FlagGrafanaDashboardGlobalVariables, err)
}
