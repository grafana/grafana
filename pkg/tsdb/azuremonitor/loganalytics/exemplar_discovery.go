package loganalytics

import (
	"context"
	"errors"
	"fmt"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"

	"github.com/grafana/grafana/pkg/tsdb/azuremonitor/types"
	"github.com/open-feature/go-sdk/openfeature"
)

// Same flag name the standalone plugin uses. It is not registered in pkg/services/featuremgmt because
// that registry requires lowerCamelCase segments, so the flag is evaluated purely through OpenFeature.
const exemplarSubscriptionDiscoveryFlag = "grafana-azure-monitor-datasource.exemplar-subscription-discovery"

// Defaults to off when the flag cannot be evaluated, in which case exemplar queries use the
// default subscription.
func isExemplarSubscriptionDiscoveryEnabled(ctx context.Context) bool {
	return openfeature.NewDefaultClient().Boolean(ctx, exemplarSubscriptionDiscoveryFlag, false, openfeature.TransactionContext(ctx))
}

// discoverTraceSubscription returns the subscription that holds operationID in an Application Insights
// component, and the resources that subscription's correlation listed. It asks subscription-scope
// correlation about each subscription this identity can see (see walkSubscriptionsForTrace).
func discoverTraceSubscription(ctx context.Context, dsInfo types.DatasourceInfo, operationID string, logger log.Logger) (string, []string, error) {
	if operationID == "" {
		return "", nil, backend.DownstreamError(fmt.Errorf("trace exemplar lookup needs an operation ID"))
	}
	if err := validateTraceOperationID(operationID); err != nil {
		return "", nil, err
	}
	svc, ok := dsInfo.Services["Azure Monitor"]
	if !ok || svc.HTTPClient == nil {
		return "", nil, fmt.Errorf("azure monitor client is not configured")
	}

	walk, err := walkSubscriptionsForTrace(ctx, svc, operationID, logger)
	if err != nil {
		// Only a failed Azure Monitor request is the downstream's doing. Anything else is the plugin's.
		var failure *armFailure
		if errors.As(err, &failure) {
			return "", nil, backend.DownstreamError(err)
		}
		return "", nil, err
	}
	if walk.subscription != "" {
		return walk.subscription, walk.resources, nil
	}
	return "", nil, backend.DownstreamError(notFoundError(operationID, walk))
}

// notFoundError explains why the walk found no subscription, using the counts from the walk.
func notFoundError(operationID string, walk subscriptionWalk) error {
	if walk.total == 0 {
		return fmt.Errorf("trace %s cannot be searched: this identity can see no subscriptions", operationID)
	}
	if walk.checked == 0 {
		if walk.total == 1 {
			return fmt.Errorf("trace %s cannot be searched: this identity cannot read transactions in the subscription it can see", operationID)
		}
		return fmt.Errorf("trace %s cannot be searched: this identity cannot read transactions in any of the %d subscriptions it can see",
			operationID, walk.total)
	}
	if walk.notQueried == 0 {
		return fmt.Errorf("trace %s was not found in %s this identity can read. "+
			"It may be in a subscription this identity cannot see",
			operationID, countSubscriptions(walk.checked))
	}
	unqueried := fmt.Sprintf("one of the %d subscriptions it cannot query for transactions, so this search cannot check their components", walk.notQueried)
	if walk.notQueried == 1 {
		unqueried = "the subscription it cannot query for transactions, so this search cannot check its components"
	}
	return fmt.Errorf("trace %s was not found in %s this identity can read. "+
		"It may be in %s. It may also be in a subscription it cannot see",
		operationID, countSubscriptions(walk.checked), unqueried)
}

// countSubscriptions formats n as "the subscription" or "the n subscriptions".
func countSubscriptions(n int) string {
	if n == 1 {
		return "the subscription"
	}
	return fmt.Sprintf("the %d subscriptions", n)
}
