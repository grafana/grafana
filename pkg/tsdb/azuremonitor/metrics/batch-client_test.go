package metrics

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/grafana/grafana/pkg/tsdb/azuremonitor/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func makeBatch(region, subscription, namespace, metricNames, interval, aggregation, dimFilter string, from, to time.Time, resourceIDs []string, queries []*types.AzureMonitorQuery) Batch {
	return Batch{
		Key: batchGroupKey{
			Region:       region,
			Subscription: subscription,
			Namespace:    namespace,
			MetricNames:  metricNames,
			Interval:     interval,
			Aggregation:  aggregation,
			DimFilter:    dimFilter,
			From:         from.UTC().Format(time.RFC3339),
			To:           to.UTC().Format(time.RFC3339),
		},
		ResourceIDs:  resourceIDs,
		Queries:      queries,
		DataPlaneURL: "https://metrics.monitor.azure.com",
	}
}

func TestGetRegionalEndpoint(t *testing.T) {
	tests := []struct {
		name         string
		region       string
		dataPlaneURL string
		expected     string
		expectErr    bool
	}{
		{"public cloud", "westus2", "https://metrics.monitor.azure.com", "westus2.metrics.monitor.azure.com", false},
		{"region is lowercased", "WestUS2", "https://metrics.monitor.azure.com", "westus2.metrics.monitor.azure.com", false},
		{"empty region uses global endpoint", "", "https://metrics.monitor.azure.com", "global.metrics.monitor.azure.com", false},
		{"china cloud", "chinaeast2", "https://metrics.monitor.azure.cn", "chinaeast2.metrics.monitor.azure.cn", false},
		{"china cloud global", "", "https://metrics.monitor.azure.cn", "global.metrics.monitor.azure.cn", false},
		{"us government cloud", "usgovvirginia", "https://metrics.monitor.azure.us", "usgovvirginia.metrics.monitor.azure.us", false},
		{"empty URL errors", "westus2", "", "", true},
		{"scheme-less URL errors", "westus2", "metrics.monitor.azure.cn", "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			endpoint, err := getRegionalEndpoint(tc.region, tc.dataPlaneURL)
			if tc.expectErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.expected, endpoint)
		})
	}
}

func TestBuildBatchURL(t *testing.T) {
	from := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2024, 1, 1, 1, 0, 0, 0, time.UTC)

	t.Run("builds URL with base path and all query parameters", func(t *testing.T) {
		batch := makeBatch("westus2", "sub-123", "Microsoft.Compute/virtualMachines", "Percentage CPU",
			"PT1M", "Average", "", from, to, nil, nil)
		u, err := buildBatchURL(batch)
		require.NoError(t, err)
		assert.Contains(t, u, "https://westus2.metrics.monitor.azure.com/subscriptions/sub-123/metrics:getBatch")
		parsed, err := url.Parse(u)
		require.NoError(t, err)
		q := parsed.Query()
		assert.Equal(t, batchAPIVersion, q.Get("api-version"))
		assert.Equal(t, "Microsoft.Compute/virtualMachines", q.Get("metricnamespace"))
		assert.Equal(t, "Percentage CPU", q.Get("metricnames"))
		assert.Equal(t, "2024-01-01T00:00:00Z", q.Get("starttime"))
		assert.Equal(t, "2024-01-01T01:00:00Z", q.Get("endtime"))
		assert.Equal(t, "PT1M", q.Get("interval"))
		assert.Equal(t, "Average", q.Get("aggregation"))
		assert.Empty(t, q.Get("filter"), "no filter param when no dimension filter is set")
	})

	t.Run("omits interval and aggregation when empty", func(t *testing.T) {
		batch := makeBatch("westus2", "sub-123", "Microsoft.Compute/virtualMachines", "Percentage CPU",
			"", "", "", from, to, nil, nil)
		u, err := buildBatchURL(batch)
		require.NoError(t, err)
		parsed, err := url.Parse(u)
		require.NoError(t, err)
		q := parsed.Query()
		assert.Empty(t, q.Get("interval"))
		assert.Empty(t, q.Get("aggregation"))
	})

	t.Run("forwards dimension filter unchanged", func(t *testing.T) {
		batch := makeBatch("westus2", "sub-123", "Microsoft.Compute/virtualMachines", "Percentage CPU",
			"PT1M", "Average", "VMName eq 'vm1'", from, to, nil, nil)
		u, err := buildBatchURL(batch)
		require.NoError(t, err)
		parsed, err := url.Parse(u)
		require.NoError(t, err)
		assert.Equal(t, "VMName eq 'vm1'", parsed.Query().Get("filter"))
	})

	t.Run("forwards top from group key when set", func(t *testing.T) {
		batch := makeBatch("westus2", "sub-123", "Microsoft.Compute/virtualMachines", "Percentage CPU",
			"PT1M", "Average", "", from, to, nil, nil)
		batch.Key.Top = "10"
		u, err := buildBatchURL(batch)
		require.NoError(t, err)
		parsed, err := url.Parse(u)
		require.NoError(t, err)
		assert.Equal(t, "10", parsed.Query().Get("top"))
	})

	t.Run("uses global endpoint for empty region", func(t *testing.T) {
		batch := makeBatch("", "sub-123", "Microsoft.Compute/virtualMachines", "Percentage CPU",
			"PT1M", "Average", "", from, to, nil, nil)
		u, err := buildBatchURL(batch)
		require.NoError(t, err)
		assert.Contains(t, u, "global.metrics.monitor.azure.com")
	})

	t.Run("derives host from a sovereign-cloud data-plane URL", func(t *testing.T) {
		batch := makeBatch("chinaeast2", "sub-123", "Microsoft.Compute/virtualMachines", "Percentage CPU",
			"PT1M", "Average", "", from, to, nil, nil)
		batch.DataPlaneURL = "https://metrics.monitor.azure.cn"
		u, err := buildBatchURL(batch)
		require.NoError(t, err)
		assert.Contains(t, u, "https://chinaeast2.metrics.monitor.azure.cn/subscriptions/sub-123/metrics:getBatch")
	})
}

func TestBuildBatchRequest(t *testing.T) {
	from := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2024, 1, 1, 1, 0, 0, 0, time.UTC)
	ids := []string{"/sub/rg/vm1", "/sub/rg/vm2"}

	batch := makeBatch("westus2", "sub-123", "Microsoft.Compute/virtualMachines", "Percentage CPU",
		"PT1M", "Average", "", from, to, ids, nil)
	req, err := buildBatchRequest(context.Background(), batch)
	require.NoError(t, err)

	// Request line and headers.
	assert.Equal(t, "POST", req.Method)
	assert.Equal(t, "application/json", req.Header.Get("Content-Type"))
	expectedURL, err := buildBatchURL(batch)
	require.NoError(t, err)
	assert.Equal(t, expectedURL, req.URL.String())

	// Body: resource IDs are sent under the exact "resourceids" key (casing
	// matters for the Azure API).
	bodyBytes, err := io.ReadAll(req.Body)
	require.NoError(t, err)

	var body batchRequestBody
	require.NoError(t, json.Unmarshal(bodyBytes, &body))
	assert.Equal(t, ids, body.ResourceIDs)

	var raw map[string]any
	require.NoError(t, json.Unmarshal(bodyBytes, &raw))
	assert.Contains(t, raw, "resourceids")
	assert.NotContains(t, raw, "resourceIds")
}

// minimalBatchResponse returns a valid batch response JSON for a single resource.
func minimalBatchResponse(resourceID string) []byte {
	resp := batchResponse{
		Values: []batchResponseValue{
			{
				ResourceID:     resourceID,
				StartTime:      "2024-01-01T00:00:00Z",
				EndTime:        "2024-01-01T01:00:00Z",
				Interval:       "PT1M",
				Namespace:      "microsoft.compute/virtualmachines",
				ResourceRegion: "westus2",
				Value: []batchMetric{
					{
						AzureMetricValue: types.AzureMetricValue{
							Name: types.AzureMetricName{Value: "Percentage CPU", LocalizedValue: "Percentage CPU"},
							Unit: "Percent",
						},
						ErrorCode: "Success",
					},
				},
			},
		},
	}
	b, _ := json.Marshal(resp)
	return b
}

// roundTripFunc is a http.RoundTripper that redirects requests to a test server.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// redirectToServer returns an *http.Client whose requests are transparently
// forwarded to srv regardless of the original URL's host.
func redirectToServer(srv *httptest.Server) *http.Client {
	cli := srv.Client()
	cli.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		req.URL.Host = srv.Listener.Addr().String()
		req.URL.Scheme = "http"
		return http.DefaultTransport.RoundTrip(req)
	})
	return cli
}

func TestExecuteBatchRequest(t *testing.T) {
	from := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2024, 1, 1, 1, 0, 0, 0, time.UTC)

	t.Run("returns parsed response on success", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(minimalBatchResponse("/sub/rg/vm1"))
		}))
		defer srv.Close()

		batch := makeBatch("westus2", "sub-123", "Microsoft.Compute/virtualMachines", "Percentage CPU",
			"PT1M", "Average", "", from, to, []string{"/sub/rg/vm1"}, nil)

		resp, _, err := executeBatchRequest(context.Background(), batch, redirectToServer(srv), log.DefaultLogger)
		require.NoError(t, err)
		require.Len(t, resp.Values, 1)
		assert.Equal(t, "/sub/rg/vm1", resp.Values[0].ResourceID)
		assert.Equal(t, "PT1M", resp.Values[0].Interval)
	})

	t.Run("returns error on non-2xx status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, `{"error":"Forbidden"}`, http.StatusForbidden)
		}))
		defer srv.Close()

		batch := makeBatch("westus2", "sub-123", "Microsoft.Compute/virtualMachines", "Percentage CPU",
			"PT1M", "Average", "", from, to, []string{"/sub/rg/vm1"}, nil)

		_, _, err := executeBatchRequest(context.Background(), batch, redirectToServer(srv), log.DefaultLogger)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "403")
	})

	t.Run("returns error on invalid JSON response", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("not json"))
		}))
		defer srv.Close()

		batch := makeBatch("westus2", "sub-123", "Microsoft.Compute/virtualMachines", "Percentage CPU",
			"PT1M", "Average", "", from, to, []string{"/sub/rg/vm1"}, nil)

		_, _, err := executeBatchRequest(context.Background(), batch, redirectToServer(srv), log.DefaultLogger)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to unmarshal")
	})
}

func TestExecuteBatchRequests(t *testing.T) {
	from := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2024, 1, 1, 1, 0, 0, 0, time.UTC)

	t.Run("executes all batches and preserves order", func(t *testing.T) {
		var requestCount atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestCount.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(minimalBatchResponse("/sub/rg/vm1"))
		}))
		defer srv.Close()

		batches := []Batch{
			makeBatch("westus2", "sub-1", "Microsoft.Compute/virtualMachines", "Percentage CPU", "PT1M", "Average", "", from, to, []string{"/sub/rg/vm1"}, nil),
			makeBatch("eastus", "sub-2", "Microsoft.Compute/virtualMachines", "Percentage CPU", "PT1M", "Average", "", from, to, []string{"/sub/rg/vm2"}, nil),
			makeBatch("westus2", "sub-3", "Microsoft.Compute/virtualMachines", "Percentage CPU", "PT1M", "Average", "", from, to, []string{"/sub/rg/vm3"}, nil),
		}

		results := executeBatchRequests(context.Background(), batches, redirectToServer(srv), log.DefaultLogger)

		assert.Equal(t, int32(3), requestCount.Load())
		require.Len(t, results, 3)
		for i, res := range results {
			assert.Equal(t, batches[i].Key, res.Batch.Key, "result order must match input order")
			assert.NoError(t, res.Err)
		}
	})

	t.Run("records error per batch without stopping others", func(t *testing.T) {
		var callCount atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := callCount.Add(1)
			if n == 2 {
				http.Error(w, "server error", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(minimalBatchResponse("/sub/rg/vm1"))
		}))
		defer srv.Close()

		batches := []Batch{
			makeBatch("westus2", "sub-1", "Microsoft.Compute/virtualMachines", "Percentage CPU", "PT1M", "Average", "", from, to, nil, nil),
			makeBatch("eastus", "sub-2", "Microsoft.Compute/virtualMachines", "Percentage CPU", "PT1M", "Average", "", from, to, nil, nil),
			makeBatch("westus2", "sub-3", "Microsoft.Compute/virtualMachines", "Percentage CPU", "PT1M", "Average", "", from, to, nil, nil),
		}

		results := executeBatchRequests(context.Background(), batches, redirectToServer(srv), log.DefaultLogger)

		require.Len(t, results, 3)
		var errCount int
		for _, res := range results {
			if res.Err != nil {
				errCount++
			}
		}
		assert.Equal(t, 1, errCount, "exactly one batch should have failed")
	})

	t.Run("empty input returns empty results", func(t *testing.T) {
		results := executeBatchRequests(context.Background(), nil, http.DefaultClient, log.DefaultLogger)
		assert.Empty(t, results)
	})
}

// debugRecorder captures Debug calls; requests run concurrently, so it locks.
type debugRecorder struct {
	log.Logger
	mu    sync.Mutex
	debug []map[string]any
}

func (r *debugRecorder) Debug(msg string, args ...any) {
	entry := map[string]any{"msg": msg}
	for i := 0; i+1 < len(args); i += 2 {
		entry[args[i].(string)] = args[i+1]
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.debug = append(r.debug, entry)
}

func TestExecuteBatchRequestsLogging(t *testing.T) {
	from := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2024, 1, 1, 1, 0, 0, 0, time.UTC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/subscriptions/sub-bad/") {
			http.Error(w, strings.Repeat("x", 5000), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(minimalBatchResponse("/sub/rg/vm1"))
	}))
	defer srv.Close()

	batches := []Batch{
		makeBatch("westus2", "sub-ok", "Microsoft.Compute/virtualMachines", "Percentage CPU", "PT1M", "Average", "Name eq 'filter-value'", from, to, []string{"/sub/rg/vm1", "/sub/rg/vm2"}, nil),
		makeBatch("westus2", "sub-bad", "Microsoft.Compute/virtualMachines", "Percentage CPU", "PT1M", "Average", "", from, to, []string{"/sub/rg/vm3"}, nil),
	}
	logger := &debugRecorder{Logger: log.DefaultLogger}
	executeBatchRequests(context.Background(), batches, redirectToServer(srv), logger)

	require.Len(t, logger.debug, 2, "each batch request is logged once")
	bySub := map[string]map[string]any{}
	for _, entry := range logger.debug {
		assert.Equal(t, "metrics:getBatch request", entry["msg"])
		u := entry["url"].(string)
		assert.Contains(t, u, "https://westus2.metrics.monitor.azure.com/subscriptions/")
		assert.Contains(t, u, "/metrics:getBatch?")
		assert.NotContains(t, u, "filter", "dimension filter values are not logged")
		_, err := time.ParseDuration(entry["duration"].(string))
		assert.NoError(t, err, "duration is logged as a readable string")
		bySub[strings.Split(strings.Split(u, "/subscriptions/")[1], "/")[0]] = entry
	}

	ok, bad := bySub["sub-ok"], bySub["sub-bad"]
	require.NotNil(t, ok)
	require.NotNil(t, bad)
	assert.Equal(t, 2, ok["numResources"])
	assert.Equal(t, http.StatusOK, ok["status"])
	assert.NotContains(t, ok, "error")
	assert.Equal(t, 1, bad["numResources"])
	assert.Equal(t, http.StatusInternalServerError, bad["status"])
	errText, isString := bad["error"].(string)
	require.True(t, isString, "the error is logged as a string")
	assert.LessOrEqual(t, len(errText), maxLoggedErrorBytes+len(" [truncated]"))
	assert.True(t, strings.HasSuffix(errText, " [truncated]"))
}

type failingTransport struct{}

func (failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("connection refused")
}

func TestExecuteBatchRequestTransportErrorLogging(t *testing.T) {
	from := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2024, 1, 1, 1, 0, 0, 0, time.UTC)
	batch := makeBatch("westus2", "sub-1", "Microsoft.Compute/virtualMachines", "Percentage CPU", "PT1M", "Average", "Name eq 'filter-value'", from, to, []string{"/sub/rg/vm1"}, nil)
	logger := &debugRecorder{Logger: log.DefaultLogger}

	_, status, err := executeBatchRequest(context.Background(), batch, &http.Client{Transport: failingTransport{}}, logger)
	require.Error(t, err)
	assert.Equal(t, 0, status)
	require.Len(t, logger.debug, 1)
	errText, isString := logger.debug[0]["error"].(string)
	require.True(t, isString)
	assert.Contains(t, errText, "connection refused")
	assert.Contains(t, errText, "/metrics:getBatch?", "the error keeps the logged URL")
	assert.NotContains(t, errText, "filter", "transport errors don't leak dimension filter values")
}

func TestTruncateForLog(t *testing.T) {
	assert.Equal(t, "short", truncateForLog("short", 10))
	// "é" is two bytes, so a 3-byte limit must not cut the second one in half.
	assert.Equal(t, "é [truncated]", truncateForLog("ééé", 3))
}

func TestBuildBatchRequestRegionValidation(t *testing.T) {
	from := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2024, 1, 1, 1, 0, 0, 0, time.UTC)

	valid := []string{"eastus", "westeurope", "northcentralus", "WestUS2", ""}
	for _, region := range valid {
		_, err := buildBatchRequest(context.Background(),
			makeBatch(region, "sub-1", "Microsoft.Compute/virtualMachines", "Percentage CPU", "PT1M", "Average", "", from, to, nil, nil))
		assert.NoErrorf(t, err, "region %q should be accepted", region)
	}

	invalid := []string{"east.us", "west/europe", "us-east-1", "foo bar", "eastus\n"}
	for _, region := range invalid {
		_, err := buildBatchRequest(context.Background(),
			makeBatch(region, "sub-1", "Microsoft.Compute/virtualMachines", "Percentage CPU", "PT1M", "Average", "", from, to, nil, nil))
		assert.Errorf(t, err, "region %q should be rejected", region)
	}
}
