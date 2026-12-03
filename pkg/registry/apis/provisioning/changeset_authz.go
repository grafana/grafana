package provisioning

import (
	"context"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/open-feature/go-sdk/openfeature"
	"github.com/prometheus/client_golang/prometheus"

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

// changeSetAuthzReason is why a request runs in its mode. The set of reasons is fixed, so that
// it can be a metric label.
type changeSetAuthzReason string

const (
	// changeSetAuthzReasonFlag is a mode that the flag selects and the server runs.
	changeSetAuthzReasonFlag changeSetAuthzReason = "flag"
	// changeSetAuthzReasonFlagError is disabled because the flag evaluation failed, including a
	// flag value that is not a string.
	changeSetAuthzReasonFlagError changeSetAuthzReason = "flag_error"
	// changeSetAuthzReasonUnexpectedValue is disabled because the flag value names no mode.
	changeSetAuthzReasonUnexpectedValue changeSetAuthzReason = "unexpected_value"
	// changeSetAuthzReasonNotAvailable is disabled because the server does not run the mode that
	// the flag selects for this kind of request yet.
	changeSetAuthzReasonNotAvailable changeSetAuthzReason = "not_available"
	// changeSetAuthzReasonMissingAccessClient is disabled because the server has no access
	// client, which the change set authorizer needs.
	changeSetAuthzReasonMissingAccessClient changeSetAuthzReason = "missing_access_client"
)

// changeSetAuthzModeFor evaluates the provisioning.changeSetAuthz flag for the request in ctx,
// with the repository namespace as the targeting key. A failed evaluation, or a value other
// than "disabled", "shadow" or "enabled", is changeSetAuthzDisabled, with the reason, and is
// logged.
func changeSetAuthzModeFor(ctx context.Context, namespace string) (changeSetAuthzMode, changeSetAuthzReason) {
	// The apiserver only gets a per-request namespace in the OpenFeature context when the
	// request carries it as baggage, so a per-namespace rollout needs it set here.
	if namespace != "" {
		ctx = openfeature.MergeTransactionContext(ctx, openfeature.NewEvaluationContext(namespace, map[string]any{
			"namespace": namespace,
		}))
	}
	details, err := openfeature.NewDefaultClient().StringValueDetails(ctx, featuremgmt.FlagProvisioningChangeSetAuthz, string(changeSetAuthzDisabled), openfeature.TransactionContext(ctx))
	if err != nil {
		logging.FromContext(ctx).Warn("provisioning.changeSetAuthz evaluation failed, using disabled", "namespace", namespace, "error", err)
		return changeSetAuthzDisabled, changeSetAuthzReasonFlagError
	}
	switch mode := changeSetAuthzMode(details.Value); mode {
	case changeSetAuthzDisabled, changeSetAuthzShadow, changeSetAuthzEnabled:
		return mode, changeSetAuthzReasonFlag
	default:
		logging.FromContext(ctx).Warn("provisioning.changeSetAuthz has an unexpected value, using disabled", "namespace", namespace, "value", details.Value)
		return changeSetAuthzDisabled, changeSetAuthzReasonUnexpectedValue
	}
}

// changeSetAuthzSurface is the kind of request that runs in a mode.
type changeSetAuthzSurface string

const (
	changeSetAuthzFiles changeSetAuthzSurface = "files"
	changeSetAuthzJobs  changeSetAuthzSurface = "jobs"
)

// changeSetAuthzModes counts requests by the mode they run in.
type changeSetAuthzModes struct {
	requests *prometheus.CounterVec
}

// newChangeSetAuthzModes registers the counter on reg.
func newChangeSetAuthzModes(reg prometheus.Registerer) *changeSetAuthzModes {
	m := &changeSetAuthzModes{
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "grafana_provisioning_change_set_authz_requests_total",
			Help: "Files API requests and job admissions by the provisioning.changeSetAuthz mode they run in, and the reason for that mode.",
		}, []string{"surface", "mode", "reason"}),
	}
	if reg != nil {
		reg.MustRegister(m.requests)
	}
	return m
}

// record counts one request of surface that runs in mode for reason. A nil m records nothing.
func (m *changeSetAuthzModes) record(surface changeSetAuthzSurface, mode changeSetAuthzMode, reason changeSetAuthzReason) {
	if m == nil {
		return
	}
	m.requests.WithLabelValues(string(surface), string(mode), string(reason)).Inc()
}
