package folders

import (
	"context"
	"time"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/open-feature/go-sdk/openfeature"
	"k8s.io/apimachinery/pkg/util/wait"
)

// kubernetesFolderCascadeDeleteEnabled is the master switch for folder.grafana.app cascade
// deletion: opt-in non-empty delete via DeleteOptions.gracePeriodSeconds=0, which removes the
// folder's subtree — child folders, dashboards, variables, folder dashboard preferences, and (in
// the monolith) alert rules and library elements.
func kubernetesFolderCascadeDeleteEnabled(ctx context.Context) bool {
	return openfeature.NewDefaultClient().Boolean(
		ctx,
		featuremgmt.FlagKubernetesFolderCascadeDelete,
		false,
		openfeature.TransactionContext(ctx),
	)
}

// grafanaDashboardGlobalVariablesEnabled is the gate for deleting folder-scoped variables during
// cascade. The variables:delete preflight is skipped when this is off so roles that never needed
// that action are not 403'd on folder delete.
func grafanaDashboardGlobalVariablesEnabled(ctx context.Context) bool {
	return openfeature.NewDefaultClient().Boolean(
		ctx,
		featuremgmt.FlagGrafanaDashboardGlobalVariables,
		false,
		openfeature.TransactionContext(ctx),
	)
}

func folderPendingDeletionWritesEnabled(ctx context.Context) bool {
	return openfeature.NewDefaultClient().Boolean(ctx, featuremgmt.FlagFolderPendingDeletionWrites, false, openfeature.TransactionContext(ctx))
}

// dashboardNotebooksEnabled gates notebook cleanup during cascade. The notebooks:delete preflight
// is skipped when notebooks are off so roles without the action are not 403'd on folder delete.
func dashboardNotebooksEnabled(ctx context.Context) bool {
	return openfeature.NewDefaultClient().Boolean(
		ctx,
		featuremgmt.FlagDashboardNotebooks,
		false,
		openfeature.TransactionContext(ctx),
	)
}

// folderAsyncCascadeDeleteEnabled selects the delete mode: on hands folder deletes to the cascade
// controller through the finalizer, off deletes synchronously.
func folderAsyncCascadeDeleteEnabled(ctx context.Context) bool {
	return openfeature.NewDefaultClient().Boolean(
		ctx,
		featuremgmt.FlagFolderAsyncCascadeDeleteThroughController,
		false,
		openfeature.TransactionContext(ctx),
	)
}

// startupFlagBackoff bounds how long a start waits for a provider that is not ready to answer.
var startupFlagBackoff = wait.Backoff{Duration: 100 * time.Millisecond, Factor: 2, Steps: 5}

// asyncCascadeDeleteEnabledAtStartup reads the async cascade toggle for decisions that cannot change
// until a restart: registering the pending-deletion resource and starting the controller. An error
// that can pass, such as a provider that is not ready, is retried, because taking it for "off" would
// leave the toggle on later with neither in place. A flag the provider does not know is off.
func asyncCascadeDeleteEnabledAtStartup(ctx context.Context) bool {
	client := openfeature.NewDefaultClient()
	return evaluateAtStartup(ctx, startupFlagBackoff, featuremgmt.FlagFolderAsyncCascadeDeleteThroughController, func(ctx context.Context) (openfeature.BooleanEvaluationDetails, error) {
		return client.BooleanValueDetails(ctx, featuremgmt.FlagFolderAsyncCascadeDeleteThroughController, false, openfeature.TransactionContext(ctx))
	})
}

func evaluateAtStartup(ctx context.Context, backoff wait.Backoff, flag string, eval func(context.Context) (openfeature.BooleanEvaluationDetails, error)) bool {
	var enabled bool
	err := wait.ExponentialBackoffWithContext(ctx, backoff, func(ctx context.Context) (bool, error) {
		details, err := eval(ctx)
		switch {
		case err == nil:
			enabled = details.Value
		case details.ErrorCode == openfeature.ProviderNotReadyCode || details.ErrorCode == openfeature.GeneralCode:
			return false, nil
		case details.ErrorCode != openfeature.FlagNotFoundCode:
			// A type mismatch or a parse error will not pass by waiting.
			logging.FromContext(ctx).Error("Could not evaluate the toggle at startup, treating it as off until restart", "flag", flag, "error", err)
		}
		return true, nil
	})
	if err != nil {
		logging.FromContext(ctx).Error("Could not evaluate the toggle at startup, treating it as off until restart", "flag", flag, "error", err)
		return false
	}
	return enabled
}
