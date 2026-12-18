package metrics

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/grafana/grafana/pkg/tsdb/azuremonitor/types"
	"github.com/grafana/grafana/pkg/tsdb/azuremonitor/utils"
)

const batchAPIVersion = "2023-10-01"

// validRegionRe matches valid Azure region names: non-empty sequences of ASCII
// letters and digits (e.g. "eastus", "westeurope", "northcentralus").
// An empty string is also accepted; it maps to the global endpoint.
var validRegionRe = regexp.MustCompile(`^[a-zA-Z0-9]*$`)

// maxConcurrentBatches limits how many Metrics Batch API requests run in parallel.
const maxConcurrentBatches = 10

// maxBatchResponseBodyBytes caps how much of a batch response body is read into
// memory, guarding against unexpectedly large or malicious responses.
const maxBatchResponseBodyBytes = 32 * 1024 * 1024 // 32 MB

// batchRequestBody is the JSON body sent in a Metrics Batch API POST request.
type batchRequestBody struct {
	ResourceIDs []string `json:"resourceids"`
}

// executeBatchRequests runs all batch requests in parallel (up to maxConcurrentBatches
// at a time) and returns one batchResult per input batch, preserving input order.
func executeBatchRequests(ctx context.Context, batches []Batch, cli *http.Client, logger log.Logger) []batchResult {
	results := make([]batchResult, len(batches))
	// sem is a counting semaphore: a buffered channel with maxConcurrentBatches
	// slots. Sending acquires a slot (blocking once full); receiving releases one.
	// This caps how many requests run at once without limiting the total.
	sem := make(chan struct{}, maxConcurrentBatches)
	var wg sync.WaitGroup
	for i, batch := range batches {
		wg.Add(1)
		sem <- struct{}{} // acquire a slot; blocks here if maxConcurrentBatches are already in flight
		go func(idx int, b Batch) {
			defer wg.Done()
			defer func() { <-sem }() // release the slot when this goroutine finishes
			resp, status, err := executeBatchRequest(ctx, b, cli, logger)
			// Write to results[idx] (not append) so output order matches input order;
			// each goroutine owns a distinct index, so this is safe without a lock.
			results[idx] = batchResult{Batch: b, Response: resp, StatusCode: status, Err: err}
		}(i, batch)
	}
	wg.Wait()
	return results
}

// getRegionalEndpoint returns the Metrics Batch API hostname for the given
// region, derived from the datasource's data-plane route URL so sovereign
// clouds (e.g. metrics.monitor.azure.cn) get their own domain. An empty region
// falls back to the global endpoint. The route URL is validated when the batch
// service is created, so an invalid dataPlaneURL here indicates a Batch
// constructed without createBatches and is returned as an error.
func getRegionalEndpoint(region, dataPlaneURL string) (string, error) {
	u, err := url.Parse(dataPlaneURL)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid metrics data-plane URL %q", dataPlaneURL)
	}
	if region == "" {
		return fmt.Sprintf("global.%s", u.Host), nil
	}
	return fmt.Sprintf("%s.%s", strings.ToLower(region), u.Host), nil
}

// buildBatchURL constructs the full URL for a Metrics Batch API POST request,
// including all query parameters derived from the batch's group key.
func buildBatchURL(batch Batch) (string, error) {
	endpoint, err := getRegionalEndpoint(batch.Key.Region, batch.DataPlaneURL)
	if err != nil {
		return "", err
	}

	params := url.Values{}
	params.Set("api-version", batchAPIVersion)
	params.Set("metricnamespace", batch.Key.Namespace)
	params.Set("metricnames", batch.Key.MetricNames)
	params.Set("starttime", batch.Key.From)
	params.Set("endtime", batch.Key.To)
	if batch.Key.Interval != "" {
		params.Set("interval", batch.Key.Interval)
	}
	if batch.Key.Aggregation != "" {
		params.Set("aggregation", batch.Key.Aggregation)
	}
	// Only forward user-supplied dimension filters. Resource separation is handled
	// automatically by the batch API via the resourceids body parameter; adding
	// Microsoft.ResourceId here causes a 400 "invalid at Resource level" error.
	if batch.Key.DimFilter != "" {
		params.Set("filter", batch.Key.DimFilter)
	}
	if batch.Key.Top != "" {
		params.Set("top", batch.Key.Top)
	}

	return fmt.Sprintf("https://%s/subscriptions/%s/metrics:getBatch?%s",
		endpoint, url.PathEscape(batch.Key.Subscription), params.Encode()), nil
}

// batchResponse is the top-level JSON response from the Metrics Batch API.
type batchResponse struct {
	Values []batchResponseValue `json:"values"`
}

// batchResponseValue is a per-resource entry within the batch response.
type batchResponseValue struct {
	ResourceID     string        `json:"resourceid"`
	StartTime      string        `json:"starttime"`
	EndTime        string        `json:"endtime"`
	Interval       string        `json:"interval"`
	Namespace      string        `json:"namespace"`
	ResourceRegion string        `json:"resourceregion"`
	Value          []batchMetric `json:"value"`
}

// batchMetric is a single metric within a batchResponseValue.
// It embeds the shared AzureMetricValue and adds the batch-API-specific ErrorCode field.
type batchMetric struct {
	types.AzureMetricValue
	ErrorCode string `json:"errorCode"`
}

// batchResult holds the outcome of executing a single batch request. StatusCode is the
// HTTP status of the batch response (0 if the request never completed, e.g. a network
// error); it is used to decide whether a failure is retryable via the fallback path.
type batchResult struct {
	Batch      Batch
	Response   *batchResponse
	StatusCode int
	Err        error
}

// executeBatchRequest sends a single Metrics Batch API request and parses the response.
// It returns the HTTP status code alongside the result so callers can classify failures
// (0 means the request never completed). Each request is logged at debug level, as the
// legacy per-resource path logs each ARM call it makes.
func executeBatchRequest(ctx context.Context, batch Batch, cli *http.Client, logger log.Logger) (*batchResponse, int, error) {
	req, err := buildBatchRequest(ctx, batch)
	if err != nil {
		return nil, 0, err
	}

	// Build the logged URL before sending: the transport may rewrite req.URL in place.
	logURL := batchURLForLog(req.URL)
	start := time.Now()
	result, status, err := sendBatchRequest(cli, req)
	args := []any{"url", logURL, "numResources", len(batch.ResourceIDs), "status", status, "duration", time.Since(start).String()}
	if err != nil {
		args = append(args, "error", truncateForLog(errorForLog(err, logURL), maxLoggedErrorBytes))
	}
	logger.Debug("metrics:getBatch request", args...)
	return result, status, err
}

// maxLoggedErrorBytes caps how much of an error, which can carry the whole Azure response body,
// goes into the debug log.
const maxLoggedErrorBytes = 2048

// batchURLForLog returns u without the dimension filter, whose values come from the query and
// aren't needed to tell which endpoint was called.
func batchURLForLog(u *url.URL) string {
	logged := *u
	params := logged.Query()
	params.Del("filter")
	logged.RawQuery = params.Encode()
	return logged.String()
}

// errorForLog returns err's message with the request URL that a transport error carries, which
// includes the dimension filter, replaced by the logged URL.
func errorForLog(err error, logURL string) string {
	msg := err.Error()
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.URL != "" {
		msg = strings.ReplaceAll(msg, urlErr.URL, logURL)
	}
	return msg
}

// truncateForLog keeps at most limit bytes of s, without splitting a UTF-8 character.
func truncateForLog(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + " [truncated]"
}

// sendBatchRequest sends a built Metrics Batch API request and parses the response.
func sendBatchRequest(cli *http.Client, req *http.Request) (*batchResponse, int, error) {
	resp, err := cli.Do(req)
	if err != nil {
		return nil, 0, backend.DownstreamError(err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBatchResponseBodyBytes))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("failed to read batch response body: %w", err)
	}

	if resp.StatusCode/100 != 2 {
		return nil, resp.StatusCode, utils.CreateResponseErrorFromStatusCode(resp.StatusCode, resp.Status, body)
	}

	var result batchResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("failed to unmarshal batch response: %w", err)
	}

	return &result, resp.StatusCode, nil
}

// buildBatchRequest creates the HTTP POST request for a Metrics Batch API call.
// The request URL carries all query parameters; the body carries the resource IDs.
func buildBatchRequest(ctx context.Context, batch Batch) (*http.Request, error) {
	if !validRegionRe.MatchString(batch.Key.Region) {
		return nil, fmt.Errorf("invalid batch region %q: must contain only ASCII letters and digits", batch.Key.Region)
	}

	rawURL, err := buildBatchURL(batch)
	if err != nil {
		return nil, err
	}

	bodyBytes, err := json.Marshal(batchRequestBody{ResourceIDs: batch.ResourceIDs})
	if err != nil {
		return nil, fmt.Errorf("failed to marshal batch request body: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to create batch request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	return req, nil
}
