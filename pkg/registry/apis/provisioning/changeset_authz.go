package provisioning

import (
	"context"

	"github.com/open-feature/go-sdk/openfeature"

	"github.com/grafana/grafana/pkg/services/featuremgmt"
)

// changeSetAuthzMode is a value of the provisioning.changeSetAuthz feature flag. It selects how
// the files API and the admission of move and delete jobs authorize resource changes.
type changeSetAuthzMode string

const (
	// changeSetAuthzDisabled authorizes with the existing authorizers.
	changeSetAuthzDisabled changeSetAuthzMode = "disabled"
	// changeSetAuthzShadow keeps the decision of the existing authorizers, with the change set
	// authorizer evaluated alongside them once it is wired in.
	changeSetAuthzShadow changeSetAuthzMode = "shadow"
	// changeSetAuthzEnabled authorizes with the change set authorizer once it is wired in.
	changeSetAuthzEnabled changeSetAuthzMode = "enabled"
)

// changeSetAuthzModeFor evaluates the provisioning.changeSetAuthz flag for the request in ctx,
// with the repository namespace as the targeting key. Any value other than "shadow" or
// "enabled", including a value that is not a string, is changeSetAuthzDisabled.
func changeSetAuthzModeFor(ctx context.Context, namespace string) changeSetAuthzMode {
	// The apiserver only gets a per-request namespace in the OpenFeature context when the
	// request carries it as baggage, so a per-namespace rollout needs it set here.
	if namespace != "" {
		ctx = openfeature.MergeTransactionContext(ctx, openfeature.NewEvaluationContext(namespace, map[string]any{
			"namespace": namespace,
		}))
	}
	value, _ := openfeature.NewDefaultClient().StringValue(ctx, featuremgmt.FlagProvisioningChangeSetAuthz, string(changeSetAuthzDisabled), openfeature.TransactionContext(ctx))
	switch mode := changeSetAuthzMode(value); mode {
	case changeSetAuthzShadow, changeSetAuthzEnabled:
		return mode
	default:
		return changeSetAuthzDisabled
	}
}
