package jaeger

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-logfmt/logfmt"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/grafana/grafana/pkg/tsdb/jaeger/types"
	"github.com/grafana/grafana/pkg/tsdb/jaeger/utils"
)

type JaegerClient struct {
	logger     log.Logger
	url        string
	httpClient *http.Client
	settings   backend.DataSourceInstanceSettings
}

func New(hc *http.Client, logger log.Logger, settings backend.DataSourceInstanceSettings) (JaegerClient, error) {
	client := JaegerClient{
		logger:     logger,
		url:        settings.URL,
		httpClient: hc,
		settings:   settings,
	}
	return client, nil
}

// doGet performs a GET request with the given context so that contextual HTTP middleware
// (e.g. Forward OAuth Identity, x-grafana-id) can attach headers to the outgoing request.
func (j *JaegerClient) doGet(ctx context.Context, rawURL string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil) // #nosec G704 -- datasource client targets operator-configured URL
	if err != nil {
		return nil, err
	}
	res, err := j.httpClient.Do(req) // #nosec G704 -- datasource client targets operator-configured URL
	if err != nil {
		j.logger.Error("Jaeger request failed", "error", err)
		return nil, err
	}
	if res != nil && res.StatusCode/100 != 2 {
		j.logger.Warn("Jaeger request returned non-2xx status", "status", res.StatusCode, "statusText", res.Status)
	}
	return res, nil
}

// readResponseBody reads the response body and decompresses it based on Content-Encoding.
func readResponseBody(res *http.Response) ([]byte, error) {
	encoding := res.Header.Get("Content-Encoding")
	body, err := utils.Decode(encoding, res.Body)
	if err != nil {
		return nil, backend.DownstreamErrorf("failed to read response body: %w", err)
	}
	return body, nil
}

func (j *JaegerClient) Services(ctx context.Context) ([]string, error) {
	var response types.ServicesResponse
	services := []string{}

	u, err := url.JoinPath(j.url, "/api/services")
	if err != nil {
		return services, backend.DownstreamErrorf("failed to join url: %w", err)
	}

	res, err := j.doGet(ctx, u)
	if err != nil {
		return services, err
	}

	defer func() {
		if closeErr := res.Body.Close(); closeErr != nil {
			j.logger.Warn("Failed to close response body", "error", closeErr)
		}
	}()

	if res.StatusCode/100 != 2 {
		return services, backend.DownstreamErrorf("request failed: %s", res.Status)
	}

	body, err := readResponseBody(res)
	if err != nil {
		return services, err
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return services, backend.DownstreamErrorf("failed to unmarshal Jaeger response: %w", err)
	}

	services = response.Data
	return services, err
}

func (j *JaegerClient) Operations(ctx context.Context, s string) ([]string, error) {
	var response types.ServicesResponse
	operations := []string{}

	if s == "." || s == ".." {
		return operations, backend.DownstreamErrorf("invalid service name: %q", s)
	}

	u, err := url.JoinPath(j.url, "/api/services/", url.PathEscape(s), "/operations")
	if err != nil {
		return operations, backend.DownstreamErrorf("failed to join url: %w", err)
	}

	res, err := j.doGet(ctx, u)
	if err != nil {
		return operations, err
	}

	defer func() {
		if closeErr := res.Body.Close(); closeErr != nil {
			j.logger.Warn("Failed to close response body", "error", closeErr)
		}
	}()

	if res.StatusCode/100 != 2 {
		return operations, backend.DownstreamErrorf("request failed: %s", res.Status)
	}

	body, err := readResponseBody(res)
	if err != nil {
		return operations, err
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return operations, backend.DownstreamErrorf("failed to unmarshal Jaeger response: %w", err)
	}

	operations = response.Data
	return operations, err
}

func (j *JaegerClient) Search(ctx context.Context, query *JaegerQuery, start, end int64) (*data.Frame, error) {
	u, err := url.JoinPath(j.url, "/api/traces")
	if err != nil {
		return nil, backend.DownstreamErrorf("failed to join url path: %w", err)
	}

	jaegerURL, err := url.Parse(u)
	if err != nil {
		return nil, backend.DownstreamErrorf("failed to parse Jaeger URL: %w", err)
	}

	var queryTags string
	if query.Tags != "" {
		tagMap := make(map[string]string)
		decoder := logfmt.NewDecoder(strings.NewReader(query.Tags))
		for decoder.ScanRecord() {
			for decoder.ScanKeyval() {
				key := decoder.Key()
				value := decoder.Value()
				tagMap[string(key)] = string(value)
			}
		}

		marshaledTags, err := json.Marshal(tagMap)
		if err != nil {
			return nil, backend.DownstreamErrorf("failed to convert tags to JSON: %w", err)
		}

		queryTags = string(marshaledTags)
	}

	queryParams := map[string]string{
		"service":     query.Service,
		"operation":   query.Operation,
		"tags":        queryTags,
		"minDuration": query.MinDuration,
		"maxDuration": query.MaxDuration,
	}

	urlQuery := jaegerURL.Query()
	if query.Limit > 0 {
		urlQuery.Set("limit", fmt.Sprintf("%d", query.Limit))
	}

	if start > 0 {
		urlQuery.Set("start", fmt.Sprintf("%d", start))
	}
	if end > 0 {
		urlQuery.Set("end", fmt.Sprintf("%d", end))
	}

	for key, value := range queryParams {
		if value != "" {
			urlQuery.Set(key, value)
		}
	}

	jaegerURL.RawQuery = urlQuery.Encode()
	resp, err := j.doGet(ctx, jaegerURL.String())
	if err != nil {
		if backend.IsDownstreamHTTPError(err) {
			return nil, backend.DownstreamError(err)
		}
		return nil, err
	}

	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			j.logger.Warn("Failed to close response body", "error", closeErr)
		}
	}()

	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("request failed: %s", resp.Status)
		if backend.ErrorSourceFromHTTPStatus(resp.StatusCode) == backend.ErrorSourceDownstream {
			return nil, backend.DownstreamError(err)
		}
		return nil, err
	}

	body, err := readResponseBody(resp)
	if err != nil {
		return nil, backend.DownstreamErrorf("failed to read response: %w", err)
	}
	var result types.TracesResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, backend.DownstreamErrorf("failed to unmarshal Jaeger response: %w", err)
	}

	frames := utils.TransformSearchResponse(result.Data, j.settings.UID, j.settings.Name)
	return frames, nil
}

func (j *JaegerClient) Trace(ctx context.Context, traceID string, start, end int64, refID string) (*data.Frame, error) {
	logger := j.logger.FromContext(ctx)
	var response types.TracesResponse

	if traceID == "" {
		return nil, backend.DownstreamErrorf("traceID is empty")
	}

	traceUrl, err := url.JoinPath(j.url, "/api/traces", url.QueryEscape(traceID))
	if err != nil {
		return nil, backend.DownstreamErrorf("failed to join url path: %w", err)
	}

	var jsonData types.SettingsJSONData
	if err := json.Unmarshal(j.settings.JSONData, &jsonData); err != nil {
		return nil, backend.DownstreamErrorf("failed to parse settings JSON data: %w", err)
	}

	// Add time parameters if trace ID time is enabled and time range is provided
	if jsonData.TraceIdTimeParams.Enabled {
		if start > 0 || end > 0 {
			parsedURL, err := url.Parse(traceUrl)
			if err != nil {
				return nil, backend.DownstreamErrorf("failed to parse url: %w", err)
			}

			query := parsedURL.Query()
			if start > 0 {
				query.Set("start", fmt.Sprintf("%d", start))
			}
			if end > 0 {
				query.Set("end", fmt.Sprintf("%d", end))
			}

			parsedURL.RawQuery = query.Encode()
			traceUrl = parsedURL.String()
		}
	}

	res, err := j.doGet(ctx, traceUrl)
	if err != nil {
		if backend.IsDownstreamHTTPError(err) {
			return nil, backend.DownstreamError(err)
		}
		return nil, err
	}

	defer func() {
		if closeErr := res.Body.Close(); closeErr != nil {
			logger.Warn("Failed to close response body", "error", closeErr)
		}
	}()

	if res != nil && res.StatusCode/100 != 2 {
		err := fmt.Errorf("request failed: %s", res.Status)
		if backend.ErrorSourceFromHTTPStatus(res.StatusCode) == backend.ErrorSourceDownstream {
			return nil, backend.DownstreamError(err)
		}
		return nil, err
	}

	body, err := readResponseBody(res)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, backend.DownstreamErrorf("failed to unmarshal Jaeger response: %w", err)
	}

	// We only support one trace at a time
	// this is how it was implemented in the frontend before
	// Handle empty result set to avoid index out of range panic (e.g. trace not found or empty search)
	if len(response.Data) == 0 {
		return utils.TransformTraceResponse(types.TraceResponse{}, refID), nil
	}
	return utils.TransformTraceResponse(response.Data[0], refID), nil
}

func (j *JaegerClient) Dependencies(ctx context.Context, start, end int64) (types.DependenciesResponse, error) {
	logger := j.logger.FromContext(ctx)
	var dependencies types.DependenciesResponse

	u, err := url.JoinPath(j.url, "/api/dependencies")
	if err != nil {
		return dependencies, backend.DownstreamErrorf("failed to join url path: %w", err)
	}

	// Add time parameters
	parsedURL, err := url.Parse(u)
	if err != nil {
		return dependencies, backend.DownstreamErrorf("failed to parse url: %w", err)
	}

	query := parsedURL.Query()
	if end > 0 {
		query.Set("endTs", fmt.Sprintf("%d", end))
	}
	if start > 0 {
		lookback := end - start
		query.Set("lookback", fmt.Sprintf("%d", lookback))
	}

	parsedURL.RawQuery = query.Encode()
	u = parsedURL.String()

	res, err := j.doGet(ctx, u)
	if err != nil {
		if backend.IsDownstreamHTTPError(err) {
			return dependencies, backend.DownstreamError(err)
		}
		return dependencies, err
	}

	defer func() {
		if closeErr := res.Body.Close(); closeErr != nil {
			logger.Warn("Failed to close response body", "error", closeErr)
		}
	}()

	if res != nil && res.StatusCode/100 != 2 {
		err := fmt.Errorf("request failed: %s", res.Status)
		if backend.ErrorSourceFromHTTPStatus(res.StatusCode) == backend.ErrorSourceDownstream {
			return dependencies, backend.DownstreamError(err)
		}
		return dependencies, err
	}

	body, err := readResponseBody(res)
	if err != nil {
		return dependencies, err
	}
	if err := json.Unmarshal(body, &dependencies); err != nil {
		return dependencies, backend.DownstreamErrorf("failed to unmarshal Jaeger response: %w", err)
	}

	return dependencies, nil
}
