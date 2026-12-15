package cascadedelete

import (
	"context"

	"github.com/open-feature/go-sdk/openfeature"

	"github.com/grafana/grafana/pkg/services/featuremgmt"
)

// VariablesEnabled reports whether global variables are enabled for a namespace.
type VariablesEnabled func(ctx context.Context, namespace string) (bool, error)

// NewVariableHandler deletes a folder's global variables while enabled reports them on for the
// folder's namespace. Otherwise it lists none, so the folder is released and its variables stay.
func NewVariableHandler(search ChildLister, deleter ChildDeleter, enabled VariablesEnabled) KindHandler {
	return KindHandler{Kind: ChildVariable, Lister: flagGatedLister{search: search, enabled: enabled}, Deleter: deleter}
}

// GlobalVariablesEnabled evaluates grafana.dashboardGlobalVariables for namespace.
func GlobalVariablesEnabled(ctx context.Context, namespace string) (bool, error) {
	return variablesEnabled(ctx, openfeature.NewDefaultClient(), namespace)
}

func variablesEnabled(ctx context.Context, client *openfeature.Client, namespace string) (bool, error) {
	return flagEnabled(ctx, client, featuremgmt.FlagGrafanaDashboardGlobalVariables, namespace)
}
