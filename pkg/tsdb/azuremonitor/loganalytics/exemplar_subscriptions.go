package loganalytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"go.opentelemetry.io/otel/attribute"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/grafana/grafana-plugin-sdk-go/backend/tracing"

	"github.com/grafana/grafana/pkg/tsdb/azuremonitor/types"
	"github.com/grafana/grafana/pkg/tsdb/azuremonitor/utils"
)

// maxPages bounds how many pages the subscription list may return. A server that keeps returning
// new nextLink values would otherwise page until the query times out. Correlation paging has its
// own cap, maxCorrelationPages.
const maxPages = 100

// maxErrorSnippet is how much of an error response body getARM puts in its error message.
const maxErrorSnippet = 300

// armFailure is an Azure Monitor request that did not return a usable response. status is the HTTP
// status, or 0 when no response was received.
type armFailure struct {
	status int
	err    error
}

func (e *armFailure) Error() string { return e.err.Error() }

func (e *armFailure) Unwrap() error { return e.err }

// serviceWide reports whether the failure would affect every subscription: no response, an
// authentication failure, or a server error. Azure Resource Manager throttles per subscription,
// so a 429 leaves that subscription unqueried and the walk carries on.
func (e *armFailure) serviceWide() bool {
	return e.status == 0 || e.status == http.StatusUnauthorized || e.status/100 == 5
}

// isServiceWide reports whether err is an Azure Monitor failure that would affect every subscription.
func isServiceWide(err error) bool {
	var failure *armFailure
	return errors.As(err, &failure) && failure.serviceWide()
}

// getARM sends a GET to an Azure Monitor URL and returns the body of a 2xx response. Other statuses
// are returned as an *armFailure that carries the status.
func getARM(ctx context.Context, svc types.DatasourceService, requestURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, &armFailure{err: err}
	}
	res, err := svc.HTTPClient.Do(req)
	if err != nil {
		return nil, &armFailure{err: armTransportError(err)}
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode/100 != 2 {
		// Only the start of an error body goes into the message, so read no more than that.
		snippet, _ := io.ReadAll(io.LimitReader(res.Body, maxErrorSnippet))
		return nil, &armFailure{
			status: res.StatusCode,
			err:    fmt.Errorf("request returned %s: %s", res.Status, strings.TrimSpace(string(snippet))),
		}
	}
	// A 2xx body is read whole, as getCorrelationWorkspaces and GetFirstSubscriptionOrDefault read
	// the same APIs. A cut-short page would fail to decode and be reported as unreadable.
	body, err := io.ReadAll(res.Body)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, &armFailure{err: armTransportError(err)}
		}
		return nil, &armFailure{err: fmt.Errorf("azure monitor response could not be read: %w", err)}
	}
	return body, nil
}

// armTransportError names a canceled query or a deadline separately from a connection failure.
func armTransportError(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return fmt.Errorf("the query was canceled: %w", err)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("the query reached its time limit: %w", err)
	default:
		return fmt.Errorf("could not reach Azure Monitor: %w", err)
	}
}

// listSubscriptionIDs returns every subscription the identity can see, sorted, following nextLink pages.
func listSubscriptionIDs(ctx context.Context, svc types.DatasourceService) ([]string, error) {
	baseURL, err := url.Parse(svc.URL)
	if err != nil || baseURL.Host == "" {
		return nil, fmt.Errorf("invalid Azure Monitor URL")
	}
	var ids []string
	next := fmt.Sprintf("%s/subscriptions?api-version=%s", strings.TrimRight(svc.URL, "/"), utils.SubscriptionsApiVersion)
	seen := map[string]bool{next: true}
	for pages := 1; next != ""; pages++ {
		if pages > maxPages {
			return nil, backend.DownstreamError(fmt.Errorf("subscription list has more than %d pages", maxPages))
		}
		body, err := getARM(ctx, svc, next)
		if err != nil {
			return nil, err
		}
		var page struct {
			Value []struct {
				SubscriptionID string `json:"subscriptionId"`
			} `json:"value"`
			NextLink string `json:"nextLink"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, backend.DownstreamError(fmt.Errorf("subscription list could not be decoded: %w", err))
		}
		for _, v := range page.Value {
			if v.SubscriptionID != "" {
				ids = append(ids, v.SubscriptionID)
			}
		}
		next = ""
		if page.NextLink != "" {
			nextURL, err := rebaseNextLink(baseURL, page.NextLink)
			if err != nil {
				return nil, backend.DownstreamError(err)
			}
			next = nextURL.String()
			if seen[next] {
				return nil, backend.DownstreamError(fmt.Errorf("subscription list pages loop back to %s", next))
			}
			seen[next] = true
		}
	}
	sort.Strings(ids)
	return ids, nil
}

// correlationResources returns the resources listed by the transactions API, following nextLink
// pages. first is the URL of the first page, including its api-version query.
func correlationResources(ctx context.Context, svc types.DatasourceService, first string) ([]string, error) {
	baseURL, err := url.Parse(svc.URL)
	if err != nil || baseURL.Host == "" {
		return nil, fmt.Errorf("invalid Azure Monitor URL")
	}
	firstURL, err := url.Parse(first)
	if err != nil {
		return nil, fmt.Errorf("invalid correlation URL: %w", err)
	}
	var resources []string
	err = followCorrelationPages(baseURL, firstURL, func(requestURL string) (AzureCorrelationAPIResponse, error) {
		body, err := getARM(ctx, svc, requestURL)
		if err != nil {
			return AzureCorrelationAPIResponse{}, err
		}
		var data AzureCorrelationAPIResponse
		if err := json.Unmarshal(body, &data); err != nil {
			return AzureCorrelationAPIResponse{}, fmt.Errorf("correlation response could not be decoded: %w", err)
		}
		resources = append(resources, data.Properties.Resources...)
		return data, nil
	})
	if err != nil {
		return nil, err
	}
	return resources, nil
}

// listsComponent reports whether resources include an Application Insights component. Other
// resource types are ignored.
func listsComponent(resources []string) bool {
	for _, r := range resources {
		if strings.Contains(strings.ToLower(r), "/providers/microsoft.insights/components/") {
			return true
		}
	}
	return false
}

// subscriptionHasTrace asks subscription-scope correlation whether the subscription has operationID in
// an Application Insights component. It returns the resources that call listed, including later pages.
// A 403 or 404 comes back as an *armFailure. A response with no component returns a nil slice.
func subscriptionHasTrace(ctx context.Context, svc types.DatasourceService, subscription, operationID string) ([]string, error) {
	first := fmt.Sprintf("%s/subscriptions/%s/providers/microsoft.insights/transactions/%s?api-version=%s",
		strings.TrimRight(svc.URL, "/"), url.PathEscape(subscription), url.PathEscape(operationID), correlationAPIVersion)
	resources, err := correlationResources(ctx, svc, first)
	if err != nil {
		return nil, err
	}
	if !listsComponent(resources) {
		return nil, nil
	}
	return resources, nil
}

// subscriptionWalk is the outcome of asking every subscription about one trace.
type subscriptionWalk struct {
	// subscription is the first subscription whose correlation lists a component holding the trace, or
	// "" when none does.
	subscription string
	// resources is what that subscription's correlation listed, including later pages. The query uses
	// this list instead of asking correlation again.
	resources []string
	// total is the number of subscriptions listed.
	total int
	// checked is the number of subscriptions whose correlation answered 200 or 404, so that the trace
	// is known to be absent from them.
	checked int
	// notQueried is the number of subscriptions whose correlation could not tell us whether they hold
	// the trace: a 403, any other failure that does not affect every subscription, or an unreadable
	// response.
	notQueried int
}

// walkSubscriptionsForTrace asks subscription-scope correlation about every subscription, in ID order,
// and returns the first subscription that holds the trace. A 404 or an empty list means the
// subscription did not index the trace, so it counts as checked. A 403, or any other failure that
// would not affect every subscription, means the subscription could not be queried. The walk stops at
// the first match. A failure that would affect every subscription stops the walk with an error.
func walkSubscriptionsForTrace(ctx context.Context, svc types.DatasourceService, operationID string, logger log.Logger) (subscriptionWalk, error) {
	ctx, span := tracing.DefaultTracer().Start(ctx, "azure traces exemplar subscription walk")
	defer span.End()
	var walk subscriptionWalk
	defer func() {
		span.SetAttributes(
			attribute.Int("subscriptions", walk.total),
			attribute.Int("checked", walk.checked),
			attribute.Int("not_queried", walk.notQueried),
			attribute.Bool("found", walk.subscription != ""),
		)
	}()

	subscriptions, err := listSubscriptionIDs(ctx, svc)
	if err != nil {
		return subscriptionWalk{}, fmt.Errorf("could not list subscriptions: %w", err)
	}
	walk.total = len(subscriptions)
	answered := 0
	for _, subscription := range subscriptions {
		found, err := subscriptionHasTrace(ctx, svc, subscription, operationID)
		if err != nil {
			if isServiceWide(err) {
				walk.checked = answered
				return subscriptionWalk{}, fmt.Errorf("subscription %s check failed: %w", subscription, err)
			}
			var failure *armFailure
			if !errors.As(err, &failure) || failure.status != http.StatusNotFound {
				walk.notQueried++
				logger.Debug("exemplar subscription could not be queried", "subscription", subscription, "err", err)
				continue
			}
		}
		answered++
		if len(found) > 0 {
			walk.checked = answered
			walk.subscription = subscription
			walk.resources = found
			return walk, nil
		}
	}
	walk.checked = walk.total - walk.notQueried
	return walk, nil
}
