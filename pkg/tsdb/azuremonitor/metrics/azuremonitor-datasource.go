package metrics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/grafana/grafana-azure-sdk-go/v2/azcredentials"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/grafana/grafana-plugin-sdk-go/backend/tracing"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/open-feature/go-sdk/openfeature"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/sync/singleflight"

	"github.com/grafana/grafana/pkg/tsdb/azuremonitor/kinds/dataquery"
	"github.com/grafana/grafana/pkg/tsdb/azuremonitor/loganalytics"
	azTime "github.com/grafana/grafana/pkg/tsdb/azuremonitor/time"
	"github.com/grafana/grafana/pkg/tsdb/azuremonitor/types"
	"github.com/grafana/grafana/pkg/tsdb/azuremonitor/utils"
)

// AzureMonitorDatasource calls the Azure Monitor API - one of the four API's supported
type AzureMonitorDatasource struct {
	Proxy  types.ServiceProxy
	Logger log.Logger

	// subscriptionCache maps cacheKey (see subscriptionCacheKey) to a
	// subscriptionCacheEntry. Values are inserted on successful fetch and
	// served until expiresAt. Zero-value-ready.
	subscriptionCache sync.Map

	// subscriptionFlights coalesces concurrent lookups for the same cacheKey
	// so that a burst of queries against the same subscription only performs
	// one upstream HTTP call.
	subscriptionFlights singleflight.Group
}

// subscriptionCacheTTL is the lifetime of a cached subscription display name.
// Display names change rarely and are only used for legend formatting, so
// brief staleness after a rename is acceptable.
const subscriptionCacheTTL = 5 * time.Minute

type subscriptionCacheEntry struct {
	displayName string
	expiresAt   time.Time
}

// subscriptionCacheKey composes the fields that disambiguate a subscription
// lookup. orgId and dsId scope to a single Grafana datasource; baseUrl
// disambiguates across Azure clouds (public, government, china) configured
// on the same datasource over time.
func subscriptionCacheKey(orgId, dsId int64, baseUrl, subscriptionId string) string {
	return fmt.Sprintf("%d|%d|%s|%s", orgId, dsId, baseUrl, subscriptionId)
}

// isUserScopedAuth reports whether the datasource issues requests with an
// identity that varies per Grafana user. In those modes persistent caching
// is unsafe: a user who has lost access to a subscription would continue to
// receive a cached display name until the TTL expires. Singleflight
// coalescing within a single burst is still safe and still applied.
func isUserScopedAuth(creds azcredentials.AzureCredentials) bool {
	if creds == nil {
		return false
	}
	switch creds.AzureAuthType() {
	case azcredentials.AzureAuthCurrentUserIdentity, azcredentials.AzureAuthClientSecretObo:
		return true
	}
	return false
}

var (
	// Used to convert the aggregation value to the Azure enum for deep linking
	aggregationTypeMap   = map[string]int{"None": 0, "Total": 1, "Minimum": 2, "Maximum": 3, "Average": 4, "Count": 7}
	resourceNameLandmark = regexp.MustCompile(`(?i)(/(?P<resourceName>[\w-\.]+)/providers/Microsoft\.Insights/metrics)`)
)

const AzureMonitorAPIVersion = "2021-05-01"

func (e *AzureMonitorDatasource) ResourceRequest(rw http.ResponseWriter, req *http.Request, cli *http.Client) (http.ResponseWriter, error) {
	return e.Proxy.Do(rw, req, cli)
}

// Registered in pkg/services/featuremgmt; referenced by name because the
// coreplugins depguard rule forbids importing Grafana core packages.
const batchAPIFlag = "datasources.azureMonitorBatchAPI"

// Defaults to off when the flag cannot be evaluated (e.g. the standalone
// plugin binary has no provider).
func isBatchFlagEnabled(ctx context.Context) bool {
	return openfeature.NewDefaultClient().Boolean(ctx, batchAPIFlag, false, openfeature.TransactionContext(ctx))
}

// multiResourceCompatibleTypes lists the resource types the subscription-level
// ARM metrics API can query for several resources in one request. It mirrors
// azureMetadata/multiResourceCompatibleTypes.json, which the frontend uses;
// TestMultiResourceCompatibleTypesMatchFrontend fails if the two drift apart.
var multiResourceCompatibleTypes = map[string]bool{
	"microsoft.cache/redis":                                 true,
	"microsoft.documentdb/mongoclusters":                    true,
	"microsoft.dbforpostgresql/flexibleservers":             true,
	"microsoft.storagecache/amlfilesystems":                 true,
	"microsoft.monitor/accounts":                            true,
	"microsoft.databoxedge/databoxedgedevices":              true,
	"microsoft.azurestackhci/clusters":                      true,
	"microsoft.dataprotection/backupvaults":                 true,
	"microsoft.networkcloud/baremetalmachines":              true,
	"microsoft.netapp/netappaccounts/capacitypools":         true,
	"microsoft.netapp/netappaccounts/capacitypools/volumes": true,
	"microsoft.network/networkwatchers/connectionmonitors":  true,
	"microsoft.keyvault/vaults":                             true,
	"microsoft.recoveryservices/vaults":                     true,
	"microsoft.sql/servers/databases":                       true,
	"microsoft.sql/servers/elasticpools":                    true,
	"microsoft.compute/virtualmachinescalesets":             true,
	"microsoft.compute/virtualmachines":                     true,
	"microsoft.signalrservice/webpubsub":                    true,
}

// needsResourceFanOut reports whether a multi-resource query must be split into
// one resource-level request per resource on the legacy ARM path. buildQuery
// sends multi-resource queries as a single subscription-level request using the
// query-level subscription and region, which only works for multi-resource
// compatible types and when no resource overrides that subscription or region.
// The batch-enabled editor allows selections that break both rules.
func needsResourceFanOut(model dataquery.AzureMonitorQuery) bool {
	az := model.AzureMonitor
	if az == nil || len(az.Resources) <= 1 {
		return false
	}
	ns := ""
	if az.MetricNamespace != nil {
		ns = strings.ToLower(strings.TrimSpace(*az.MetricNamespace))
	}
	if !multiResourceCompatibleTypes[ns] {
		return true
	}
	sub := ""
	if model.Subscription != nil {
		sub = *model.Subscription
	}
	region := ""
	if az.Region != nil {
		region = *az.Region
	}
	for _, r := range az.Resources {
		if r.Subscription != nil && *r.Subscription != "" && !strings.EqualFold(*r.Subscription, sub) {
			return true
		}
		if r.Region != nil && *r.Region != "" && !strings.EqualFold(*r.Region, region) {
			return true
		}
	}
	return false
}

// executeTimeSeriesQuery does the following:
// 1. build the AzureMonitor url and querystring for each query
// 2. executes each query by calling the Azure Monitor API
// 3. parses the responses for each query into data frames
func (e *AzureMonitorDatasource) ExecuteTimeSeriesQuery(ctx context.Context, originalQueries []backend.DataQuery, dsInfo types.DatasourceInfo, client *http.Client, url string, fromAlert bool) (*backend.QueryDataResponse, error) {
	// Short-circuiting keeps the flag evaluation off the hot path for
	// datasources that did not opt in via batchAPIEnabled.
	if dsInfo.Settings.BatchAPIEnabled && isBatchFlagEnabled(ctx) {
		// The batch data-plane service only exists when the datasource has a
		// metrics data-plane route (e.g. metrics.monitor.azure.com, or .cn for
		// China); customized-cloud configs must supply the metricsDataPlane
		// route themselves. When it is missing we cannot serve batch queries, so
		// fail the request and prompt the user to fix their cloud configuration
		// rather than silently returning results from a different endpoint.
		svc, ok := dsInfo.Services[types.RouteAzureMonitorBatchMetrics]
		if !ok {
			e.Logger.Error("Azure Monitor datasource has batchAPIEnabled=true but no batch metrics service is configured")
			return nil, backend.DownstreamError(errors.New("the Azure Monitor metrics batch service is not configured; please validate your Azure cloud configuration includes the metrics data plane route"))
		}
		e.Logger.Debug("routing metrics queries to the Batch data-plane API", "api", "batch", "endpoint", svc.URL, "numQueries", len(originalQueries))
		return e.executeBatchTimeSeriesQuery(ctx, originalQueries, dsInfo, client, svc.HTTPClient, svc.URL)
	}
	if dsInfo.Settings.BatchAPIEnabled {
		e.Logger.Warn("Azure Monitor datasource has batchAPIEnabled=true but the datasources.azureMonitorBatchAPI feature flag is off; falling back to the legacy ARM metrics endpoint")
	}
	e.Logger.Debug("routing metrics queries to the ARM control-plane API", "api", "arm", "endpoint", url, "numQueries", len(originalQueries))

	result := backend.NewQueryDataResponse()
	for _, query := range originalQueries {
		// Queries saved while the batch API was enabled can select resources
		// that a single subscription-level request cannot serve. Fetch those
		// per resource instead. A decode error is left for buildQuery to report.
		var model dataquery.AzureMonitorQuery
		if err := json.Unmarshal(query.JSON, &model); err == nil && needsResourceFanOut(model) {
			e.executeFannedOutQuery(ctx, query, model, dsInfo, client, url, result)
			continue
		}
		azureQuery, err := e.buildQuery(query, dsInfo)
		if err != nil {
			result.Responses[query.RefID] = backend.ErrorResponseWithErrorSource(err)
			continue
		}
		res, err := e.executeQuery(ctx, azureQuery, dsInfo, client, url)
		if err != nil {
			result.Responses[query.RefID] = backend.ErrorResponseWithErrorSource(err)
			continue
		}
		result.Responses[query.RefID] = *res
	}

	return result, nil
}

func (e *AzureMonitorDatasource) buildQuery(query backend.DataQuery, dsInfo types.DatasourceInfo) (*types.AzureMonitorQuery, error) {
	var target string
	// GrafanaSql is not present on the generated AzureMonitorQuery type yet;
	// embedding lets us pick it up in the same Unmarshal pass.
	// TODO: Move GrafanaSql to the generated type.
	var queryJSONModel struct {
		dataquery.AzureMonitorQuery
		GrafanaSql bool `json:"grafanaSql"`
	}
	err := json.Unmarshal(query.JSON, &queryJSONModel)
	if err != nil {
		return nil, fmt.Errorf("failed to decode the Azure Monitor query object from JSON: %w", err)
	}

	azJSONModel := queryJSONModel.AzureMonitor
	if azJSONModel == nil {
		// A query saved through the API can set queryType "Azure Monitor" without the azureMonitor object.
		return nil, backend.DownstreamError(fmt.Errorf("query %s: the Azure Monitor metrics query has no azureMonitor object", query.RefID))
	}
	// Legacy: If only MetricDefinition is set, use it as namespace
	if azJSONModel.MetricDefinition != nil && *azJSONModel.MetricDefinition != "" &&
		azJSONModel.MetricNamespace != nil && *azJSONModel.MetricNamespace == "" {
		azJSONModel.MetricNamespace = azJSONModel.MetricDefinition
	}

	azJSONModel.DimensionFilters = MigrateDimensionFilters(azJSONModel.DimensionFilters)

	alias := ""
	if azJSONModel.Alias != nil {
		alias = *azJSONModel.Alias
	}
	azureURL := ""
	if queryJSONModel.Subscription != nil {
		azureURL = BuildSubscriptionMetricsURL(*queryJSONModel.Subscription)
	}
	filterInBody := true
	resourceIDs := []string{}
	resourceMap := map[string]dataquery.AzureMonitorResource{}
	if hasOne, resourceGroup, resourceName := hasOneResource(queryJSONModel.AzureMonitorQuery); hasOne {
		ub := UrlBuilder{
			ResourceURI: azJSONModel.ResourceUri,
			// Alternative, used to reconstruct resource URI if it's not present
			DefaultSubscription: &dsInfo.Settings.SubscriptionId,
			Subscription:        queryJSONModel.Subscription,
			ResourceGroup:       resourceGroup,
			MetricNamespace:     azJSONModel.MetricNamespace,
			ResourceName:        resourceName,
		}

		// Construct the resourceURI (for legacy query objects pre Grafana 9)
		resourceUri, err := ub.BuildResourceURI()
		if err != nil {
			return nil, err
		}

		// POST requests are only supported at the subscription level
		filterInBody = false
		if resourceUri != nil {
			azureURL = fmt.Sprintf("%s/providers/microsoft.insights/metrics", *resourceUri)
			// Store the resource URI in the map lowercased to avoid case sensitivity issues
			uriLower := strings.ToLower(*resourceUri)
			resourceMap[uriLower] = dataquery.AzureMonitorResource{ResourceGroup: resourceGroup, ResourceName: resourceName}
		}
	} else {
		for _, r := range azJSONModel.Resources {
			ub := UrlBuilder{
				DefaultSubscription: &dsInfo.Settings.SubscriptionId,
				Subscription:        queryJSONModel.Subscription,
				ResourceGroup:       r.ResourceGroup,
				MetricNamespace:     azJSONModel.MetricNamespace,
				ResourceName:        r.ResourceName,
			}
			resourceUri, err := ub.BuildResourceURI()
			if err != nil {
				return nil, err
			}

			if resourceUri != nil {
				// Store the resource URI in the map lowercased to avoid case sensitivity issues
				uriLower := strings.ToLower(*resourceUri)
				resourceMap[uriLower] = r
			}
			resourceIDs = append(resourceIDs, fmt.Sprintf("Microsoft.ResourceId eq '%s'", *resourceUri))
		}
	}

	dimensionFilterString, err := buildDimensionFilterString(azJSONModel)
	if err != nil {
		return nil, err
	}

	filterString := strings.Join(resourceIDs, " or ")

	if dimensionFilterString != "" {
		if filterString != "" {
			filterString = fmt.Sprintf("(%s) and (%s)", filterString, dimensionFilterString)
		} else {
			filterString = dimensionFilterString
		}
	}

	params, err := getParams(azJSONModel, query)
	if err != nil {
		return nil, err
	}
	target = params.Encode()

	sub := ""
	if queryJSONModel.Subscription != nil {
		sub = *queryJSONModel.Subscription
	}

	azureQuery := &types.AzureMonitorQuery{
		URL:          azureURL,
		Target:       target,
		Params:       params,
		RefID:        query.RefID,
		Alias:        alias,
		TimeRange:    query.TimeRange,
		Dimensions:   azJSONModel.DimensionFilters,
		Resources:    resourceMap,
		Subscription: sub,
		GrafanaSql:   queryJSONModel.GrafanaSql,
	}
	if filterString != "" {
		if filterInBody {
			azureQuery.BodyFilter = filterString
		} else {
			azureQuery.Params.Add("$filter", filterString)
		}
	}

	return azureQuery, nil
}

// buildDimensionFilterString constructs the dimension portion of the metrics
// API $filter from either the legacy single dimension/dimensionFilter fields
// or the DimensionFilters list.
func buildDimensionFilterString(azJSONModel *dataquery.AzureMetricQuery) (string, error) {
	// old model
	dimension := ""
	if azJSONModel.Dimension != nil {
		dimension = strings.TrimSpace(*azJSONModel.Dimension)
	}
	dimensionFilter := ""
	if azJSONModel.DimensionFilter != nil {
		dimensionFilter = strings.TrimSpace(*azJSONModel.DimensionFilter)
	}

	if dimension != "" && dimensionFilter != "" && dimension != "None" && len(azJSONModel.DimensionFilters) == 0 {
		return fmt.Sprintf("%s eq '%s'", dimension, dimensionFilter), nil
	}

	// The metrics API accepts at most one 'sw' clause per dimension: it
	// rejects both "sw ... or sw ..." (or is only valid between eq clauses)
	// and "sw ... and sw ..." (multiple sw values for one dimension), so fail
	// here with a clearer message than the API's. Values are counted across
	// all filter entries because the same dimension may appear more than once
	// in the list, and dimension names are compared case-insensitively
	// because the API treats them that way.
	swValueCounts := map[string]int{}
	for _, filter := range azJSONModel.DimensionFilters {
		if filter.Operator == nil || *filter.Operator != "sw" {
			continue
		}
		filterDimension := ""
		if filter.Dimension != nil {
			filterDimension = *filter.Dimension
		}
		key := strings.ToLower(filterDimension)
		swValueCounts[key] += len(filter.Filters)
		if swValueCounts[key] > 1 {
			return "", backend.DownstreamError(fmt.Errorf("the Azure Monitor API supports only one 'starts with' filter value per dimension, but dimension %q has %d", filterDimension, swValueCounts[key]))
		}
	}

	dimSB := strings.Builder{}
	for i, filter := range azJSONModel.DimensionFilters {
		if len(filter.Filters) == 0 {
			dimSB.WriteString(fmt.Sprintf("%s eq '*'", *filter.Dimension))
		} else {
			dimSB.WriteString(types.ConstructFiltersString(filter))
		}
		if i != len(azJSONModel.DimensionFilters)-1 {
			dimSB.WriteString(" and ")
		}
	}
	return dimSB.String(), nil
}

func getParams(azJSONModel *dataquery.AzureMetricQuery, query backend.DataQuery) (url.Values, error) {
	params := url.Values{}

	timeGrain := azJSONModel.TimeGrain
	timeGrains := azJSONModel.AllowedTimeGrainsMs

	if timeGrain != nil && *timeGrain == "auto" {
		var err error
		timeGrain, err = azTime.SetAutoTimeGrain(query.Interval.Milliseconds(), timeGrains)
		if err != nil {
			return nil, err
		}
	}
	params.Add("api-version", AzureMonitorAPIVersion)
	params.Add("timespan", fmt.Sprintf("%v/%v", query.TimeRange.From.UTC().Format(time.RFC3339), query.TimeRange.To.UTC().Format(time.RFC3339)))
	if timeGrain != nil {
		params.Add("interval", *timeGrain)
	}
	if azJSONModel.Aggregation != nil {
		params.Add("aggregation", *azJSONModel.Aggregation)
	}
	if azJSONModel.MetricName != nil {
		params.Add("metricnames", *azJSONModel.MetricName)
	}
	if azJSONModel.CustomNamespace != nil && *azJSONModel.CustomNamespace != "" {
		params.Add("metricnamespace", *azJSONModel.CustomNamespace)
	} else if azJSONModel.MetricNamespace != nil {
		params.Add("metricnamespace", *azJSONModel.MetricNamespace)
	}
	if azJSONModel.Region != nil && *azJSONModel.Region != "" {
		params.Add("region", *azJSONModel.Region)
	}
	if azJSONModel.Top != nil && *azJSONModel.Top != "" {
		params.Add("top", *azJSONModel.Top)
	}

	return params, nil
}

func (e *AzureMonitorDatasource) retrieveSubscriptionDetails(cli *http.Client, ctx context.Context, subscriptionId string, baseUrl string, dsId int64, orgId int64, creds azcredentials.AzureCredentials) (string, error) {
	userScoped := isUserScopedAuth(creds)
	cacheKey := subscriptionCacheKey(orgId, dsId, baseUrl, subscriptionId)

	// Persistent caching is only safe in auth modes where every request from
	// this datasource uses the same Azure identity. In user-scoped modes the
	// request is authorised on behalf of the current Grafana user, so a
	// cached display name could be served to a user who has since lost
	// access. Singleflight coalescing of concurrent callers is still applied
	// in both modes.
	if !userScoped {
		if entry, ok := e.loadSubscriptionCacheEntry(cacheKey); ok {
			return entry.displayName, nil
		}
	}

	// Coalesce concurrent misses for the same cacheKey. Callers that arrive
	// while a fetch is in flight will share its result (and its error), which
	// is acceptable for this short-lived lookup.
	result, err, _ := e.subscriptionFlights.Do(cacheKey, func() (any, error) {
		if !userScoped {
			// Re-check under the flight: another caller may have refreshed
			// the entry between the fast-path miss and acquiring the flight
			// slot.
			if entry, ok := e.loadSubscriptionCacheEntry(cacheKey); ok {
				return entry.displayName, nil
			}
		}

		displayName, err := e.fetchSubscriptionDisplayName(cli, ctx, subscriptionId, baseUrl, dsId, orgId)
		if err != nil {
			return "", err
		}

		if !userScoped {
			e.subscriptionCache.Store(cacheKey, subscriptionCacheEntry{
				displayName: displayName,
				expiresAt:   time.Now().Add(subscriptionCacheTTL),
			})
		}
		return displayName, nil
	})
	if err != nil {
		return "", err
	}
	return result.(string), nil
}

// loadSubscriptionCacheEntry returns the unexpired cache entry for cacheKey,
// if one exists.
func (e *AzureMonitorDatasource) loadSubscriptionCacheEntry(cacheKey string) (subscriptionCacheEntry, bool) {
	v, ok := e.subscriptionCache.Load(cacheKey)
	if !ok {
		return subscriptionCacheEntry{}, false
	}
	entry := v.(subscriptionCacheEntry)
	if time.Now().After(entry.expiresAt) {
		return subscriptionCacheEntry{}, false
	}
	return entry, true
}

func (e *AzureMonitorDatasource) fetchSubscriptionDisplayName(cli *http.Client, ctx context.Context, subscriptionId string, baseUrl string, dsId int64, orgId int64) (string, error) {
	req, err := e.createRequest(ctx, fmt.Sprintf("%s/subscriptions/%s", baseUrl, subscriptionId))
	if err != nil {
		return "", fmt.Errorf("failed to retrieve subscription details for subscription %s: %s", subscriptionId, err)
	}
	values := req.URL.Query()
	values.Add("api-version", "2022-12-01")
	req.URL.RawQuery = values.Encode()

	_, span := tracing.DefaultTracer().Start(ctx, "azuremonitor subscription query", trace.WithAttributes(
		attribute.String("subscription", subscriptionId),
		attribute.Int64("datasource_id", dsId),
		attribute.Int64("org_id", orgId),
	),
	)
	defer span.End()

	res, err := cli.Do(req)
	if err != nil {
		err = fmt.Errorf("failed to request subscription details: %s", err)
		if backend.IsDownstreamHTTPError(err) {
			err = backend.DownstreamError(err)
		}
		return "", err
	}

	defer func() {
		if err := res.Body.Close(); err != nil {
			e.Logger.Warn("Failed to close response body", "err", err)
		}
	}()

	body, err := io.ReadAll(res.Body)
	if err != nil {
		return "", fmt.Errorf("failed to read response body: %s", err)
	}

	if res.StatusCode/100 != 2 {
		return "", utils.CreateResponseErrorFromStatusCode(res.StatusCode, res.Status, body)
	}

	var data types.SubscriptionsResponse
	err = json.Unmarshal(body, &data)
	if err != nil {
		return "", fmt.Errorf("failed to unmarshal subscription detail response. error: %s, status: %s, body: %s", err, res.Status, string(body))
	}

	return data.DisplayName, nil
}

func (e *AzureMonitorDatasource) executeQuery(ctx context.Context, query *types.AzureMonitorQuery, dsInfo types.DatasourceInfo, cli *http.Client, url string) (*backend.DataResponse, error) {
	req, err := e.createRequest(ctx, url)
	if err != nil {
		return nil, err
	}

	req.URL.Path = path.Join(req.URL.Path, query.URL)
	req.URL.RawQuery = query.Params.Encode()
	if query.BodyFilter != "" {
		req.Method = http.MethodPost
		req.Body = io.NopCloser(strings.NewReader(fmt.Sprintf(`{"filter": "%s"}`, query.BodyFilter)))
	}

	_, span := tracing.DefaultTracer().Start(ctx, "azuremonitor query", trace.WithAttributes(
		attribute.String("target", query.Target),
		attribute.Int64("from", query.TimeRange.From.UnixNano()/int64(time.Millisecond)),
		attribute.Int64("until", query.TimeRange.To.UnixNano()/int64(time.Millisecond)),
		attribute.Int64("datasource_id", dsInfo.DatasourceID),
		attribute.Int64("org_id", dsInfo.OrgID),
	),
	)
	defer span.End()

	res, err := cli.Do(req)
	if err != nil {
		return nil, backend.DownstreamError(err)
	}

	defer func() {
		if err := res.Body.Close(); err != nil {
			e.Logger.Warn("Failed to close response body", "err", err)
		}
	}()

	data, err := e.unmarshalResponse(res)
	if err != nil {
		return nil, err
	}

	subscription, err := e.retrieveSubscriptionDetails(cli, ctx, query.Subscription, dsInfo.Routes["Azure Monitor"].URL, dsInfo.DatasourceID, dsInfo.OrgID, dsInfo.Credentials)
	if err != nil {
		return nil, err
	}

	frames, err := e.parseResponse(data, query, dsInfo.Routes["Azure Portal"].URL, subscription)
	if err != nil {
		return nil, err
	}

	dataResponse := backend.DataResponse{Frames: frames}
	return &dataResponse, nil
}

func (e *AzureMonitorDatasource) createRequest(ctx context.Context, url string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("%v: %w", "failed to create request", err)
	}
	req.Header.Set("Content-Type", "application/json")

	return req, nil
}

func (e *AzureMonitorDatasource) unmarshalResponse(res *http.Response) (types.AzureMonitorResponse, error) {
	if res.StatusCode/100 != 2 {
		body, readErr := io.ReadAll(res.Body)
		if readErr != nil {
			return types.AzureMonitorResponse{}, fmt.Errorf("non-2xx response %s and failed to read body: %w", res.Status, readErr)
		}
		return types.AzureMonitorResponse{}, utils.CreateResponseErrorFromStatusCode(res.StatusCode, res.Status, body)
	}

	var data types.AzureMonitorResponse
	if err := json.NewDecoder(res.Body).Decode(&data); err != nil {
		return types.AzureMonitorResponse{}, err
	}

	return data, nil
}

func (e *AzureMonitorDatasource) parseResponse(amr types.AzureMonitorResponse, query *types.AzureMonitorQuery, azurePortalUrl string, subscription string) (data.Frames, error) {
	if len(amr.Value) == 0 {
		return nil, nil
	}

	frames := data.Frames{}
	for _, series := range amr.Value[0].Timeseries {
		labels := data.Labels{}
		for _, md := range series.Metadatavalues {
			labels[md.Name.LocalizedValue] = md.Value
		}

		// Derive the resource ID/name from the per-series metadata, falling back
		// to the query URL for legacy single-resource responses that don't echo
		// the resource ID.
		resourceID, ok := labels["microsoft.resourceid"]
		if !ok {
			resourceID = labels["Microsoft.ResourceId"]
		}
		resourceIDSlice := strings.Split(resourceID, "/")
		resourceName := ""
		if len(resourceIDSlice) > 1 {
			resourceName = resourceIDSlice[len(resourceIDSlice)-1]
		} else {
			// Deprecated: This is for backward compatibility, the URL should contain
			// the resource ID
			resourceName = extractResourceNameFromMetricsURL(query.URL)
			resourceID = extractResourceIDFromMetricsURL(query.URL)
		}

		frame, err := buildMetricFrame(metricFrameInput{
			query:        query,
			series:       series,
			labels:       labels,
			metricName:   amr.Value[0].Name.LocalizedValue,
			unit:         amr.Value[0].Unit,
			resourceID:   resourceID,
			resourceName: resourceName,
			amr:          &amr,
			subscription: subscription,
		}, azurePortalUrl)
		if err != nil {
			return nil, err
		}
		frames = append(frames, frame)
	}

	return frames, nil
}

// valueForAggregation returns the metric value for the requested aggregation,
// defaulting to Count when the aggregation is unset or unrecognised. Shared by
// the single-resource (parseResponse) and batch (framesFromBatchResponseValue)
// response parsers.
func valueForAggregation(point types.AzureMetricTimeseriesData, aggregation string) *float64 {
	switch aggregation {
	case "Average":
		return point.Average
	case "Total":
		return point.Total
	case "Maximum":
		return point.Maximum
	case "Minimum":
		return point.Minimum
	case "Count":
		return point.Count
	default:
		// No explicit (or an unrecognised) aggregation was requested. Fall back
		// to Count, preserving long-standing behaviour. Azure may not populate
		// Count for such queries, in which case the point renders as empty.
		return point.Count
	}
}

// metricFrameInput carries the per-timeseries values needed to build one data
// frame. It decouples frame construction from whether the data came from the
// single-resource ARM response (parseResponse) or the Metrics Batch response
// (framesFromBatchResponseValue), so both paths produce identical frames.
type metricFrameInput struct {
	query        *types.AzureMonitorQuery
	series       types.AzureMetricTimeseries
	labels       data.Labels // raw metadata labels; the builder finalises them
	metricName   string      // value-field name
	unit         string
	resourceID   string
	resourceName string
	amr          *types.AzureMonitorResponse // used only for legend formatting
	subscription string                      // value substituted for {{subscription}}
}

// buildMetricFrame converts a single timeseries into a data frame, applying the
// shared label/unit/alias/aggregation/deep-link logic and the GrafanaSql frame
// reshaping. Both the single-resource and batch parsers use it so they cannot
// drift.
func buildMetricFrame(in metricFrameInput, azurePortalURL string) (*data.Frame, error) {
	labels := in.labels
	// The single-resource ARM response carries the resource ID as a metadata
	// label; drop it and expose the short resource name instead. (No-op for the
	// batch response, which has no such label.)
	delete(labels, "microsoft.resourceid")
	delete(labels, "Microsoft.ResourceId")
	labels["resourceName"] = in.resourceName

	frame := data.NewFrameOfFieldTypes("", len(in.series.Data), data.FieldTypeTime, data.FieldTypeNullableFloat64)
	frame.Meta = &data.FrameMeta{Type: data.FrameTypeTimeSeriesMulti, TypeVersion: data.FrameTypeVersion{0, 1}}
	frame.RefID = in.query.RefID
	timeField := frame.Fields[0]
	timeField.Name = data.TimeSeriesTimeFieldName
	dataField := frame.Fields[1]
	dataField.Name = in.metricName
	dataField.Labels = labels
	if in.unit != "Unspecified" {
		dataField.SetConfig(&data.FieldConfig{
			Unit: toGrafanaUnit(in.unit),
		})
	}

	if in.query.Alias != "" {
		displayName := formatAzureMonitorLegendKey(in.query, in.resourceID, in.amr, labels, in.subscription)
		if dataField.Config != nil {
			dataField.Config.DisplayName = displayName
		} else {
			dataField.SetConfig(&data.FieldConfig{
				DisplayName: displayName,
			})
		}
	}

	if in.query.GrafanaSql {
		timeField.Name = "time"
		metricFieldName := dataField.Name
		dataField.Name = "value"
		if in.query.Alias == "" {
			if dataField.Config != nil {
				if dataField.Config.DisplayName == "" {
					dataField.Config.DisplayName = metricFieldName
				}
			} else {
				dataField.SetConfig(&data.FieldConfig{
					DisplayName: metricFieldName,
				})
			}
		}

		resourceNameField := data.NewFieldFromFieldType(data.FieldTypeString, len(in.series.Data))
		resourceNameField.Name = "resourceName"
		for i := 0; i < len(in.series.Data); i++ {
			resourceNameField.Set(i, in.resourceName)
		}
		frame.Fields = append(frame.Fields, resourceNameField)
	}

	requestedAgg := in.query.Params.Get("aggregation")
	for i, point := range in.series.Data {
		frame.SetRow(i, point.TimeStamp, valueForAggregation(point, requestedAgg))
	}

	queryURL, err := getQueryUrl(in.query, azurePortalURL, in.resourceID, in.resourceName)
	if err != nil {
		return nil, err
	}
	frameWithLink := loganalytics.AddConfigLinks(*frame, queryURL, nil)
	return &frameWithLink, nil
}

// Gets the deep link for the given query
// The following unexported types mirror the JSON schema the Azure Portal
// Metrics Explorer blade expects in its ChartDefinition and TimeContext URL
// parameters. They replace nested map[string]any literals so json.Marshal
// does not pay reflect-based boxing on every query.
//
// Field order is chosen to match the serialisation order that the previous
// map[string]any code produced (map keys serialise alphabetically),
// so the resulting URL is byte-identical.

type portalTimeContext struct {
	Absolute portalTimeContextAbsolute `json:"absolute"`
}

type portalTimeContextAbsolute struct {
	Start string `json:"startTime"`
	End   string `json:"endTime"`
}

type portalChartDefinition struct {
	V2Charts []portalV2Chart `json:"v2charts"`
}

// portalV2Chart keeps fields in alphabetical name order to preserve the
// output shape of the prior map[string]any{"filterCollection", "grouping",
// "metrics"} literal.
type portalV2Chart struct {
	FilterCollection *portalFilterCollection       `json:"filterCollection,omitempty"`
	Grouping         *portalGrouping               `json:"grouping,omitempty"`
	Metrics          []types.MetricChartDefinition `json:"metrics"`
}

type portalFilterCollection struct {
	Filters []types.AzureMonitorDimensionFilterBackend `json:"filters"`
}

// portalGrouping fields are in alphabetical order (dimension, sort, top) to
// preserve the output shape of the prior map[string]any literal. Dimension
// is a pointer so a nil value marshals as JSON null, matching the prior
// behaviour when dimension.Dimension was nil.
type portalGrouping struct {
	Dimension *string `json:"dimension"`
	Sort      int     `json:"sort"`
	Top       int     `json:"top"`
}

func getQueryUrl(query *types.AzureMonitorQuery, azurePortalUrl, resourceID, resourceName string) (string, error) {
	aggregationType := aggregationTypeMap["Average"]
	aggregation := query.Params.Get("aggregation")
	if aggregation != "" {
		if aggType, ok := aggregationTypeMap[aggregation]; ok {
			aggregationType = aggType
		}
	}

	timespan, err := json.Marshal(portalTimeContext{
		Absolute: portalTimeContextAbsolute{
			Start: query.TimeRange.From.UTC().Format(time.RFC3339Nano),
			End:   query.TimeRange.To.UTC().Format(time.RFC3339Nano),
		},
	})
	if err != nil {
		return "", err
	}
	escapedTime := url.QueryEscape(string(timespan))

	var filters []types.AzureMonitorDimensionFilterBackend
	var grouping *portalGrouping

	if len(query.Dimensions) > 0 {
		for _, dimension := range query.Dimensions {
			var dimensionInt int
			dimensionFilters := dimension.Filters

			// Only the first dimension determines the splitting shown in the Azure Portal
			if grouping == nil {
				grouping = &portalGrouping{
					Dimension: dimension.Dimension,
					Sort:      2,
					Top:       10,
				}
			}

			if len(dimension.Filters) == 0 {
				continue
			}

			if dimension.Dimension == nil {
				continue
			}

			if dimension.Operator == nil {
				filter := types.AzureMonitorDimensionFilterBackend{
					Key:      *dimension.Dimension,
					Operator: 0,
					Values:   dimensionFilters,
				}
				filters = append(filters, filter)
				continue
			}
			switch *dimension.Operator {
			case "eq":
				dimensionInt = 0
			case "ne":
				dimensionInt = 1
			case "sw":
				dimensionInt = 3
			}

			filter := types.AzureMonitorDimensionFilterBackend{
				Key:      *dimension.Dimension,
				Operator: dimensionInt,
				Values:   dimensionFilters,
			}
			filters = append(filters, filter)
		}
	}

	chart := portalV2Chart{
		Metrics: []types.MetricChartDefinition{
			{
				ResourceMetadata: map[string]string{
					"id": resourceID,
				},
				Name:            query.Params.Get("metricnames"),
				AggregationType: aggregationType,
				Namespace:       query.Params.Get("metricnamespace"),
				MetricVisualization: types.MetricVisualization{
					DisplayName:         query.Params.Get("metricnames"),
					ResourceDisplayName: resourceName,
				},
			},
		},
	}

	if filters != nil {
		chart.FilterCollection = &portalFilterCollection{Filters: filters}
	}
	if grouping != nil {
		chart.Grouping = grouping
	}

	chartDef, err := json.Marshal(portalChartDefinition{
		V2Charts: []portalV2Chart{chart},
	})
	if err != nil {
		return "", err
	}
	escapedChart := url.QueryEscape(string(chartDef))
	// Azure Portal will timeout if the chart definition includes a space character encoded as '+'.
	// url.QueryEscape encodes spaces as '+'.
	// Note: this will not encode '+' literals as those are already encoded as '%2B' by url.QueryEscape
	escapedChart = strings.ReplaceAll(escapedChart, "+", "%20")

	return fmt.Sprintf("%s/#blade/Microsoft_Azure_MonitoringMetrics/Metrics.ReactView/Referer/MetricsExplorer/TimeContext/%s/ChartDefinition/%s", azurePortalUrl, escapedTime, escapedChart), nil
}

// formatAzureMonitorLegendKey builds the legend key or timeseries name
// Alias patterns like {{resourcename}} are replaced with the appropriate data values.
func formatAzureMonitorLegendKey(query *types.AzureMonitorQuery, resourceId string, amr *types.AzureMonitorResponse, labels data.Labels, subscription string) string {
	alias := query.Alias
	subscriptionId := query.Subscription
	resource := query.Resources[strings.ToLower(resourceId)]
	metricName := amr.Value[0].Name.LocalizedValue
	namespace := amr.Namespace
	// Could be a collision problem if there were two keys that varied only in case, but I don't think that would happen in azure.
	lowerLabels := data.Labels{}
	for k, v := range labels {
		lowerLabels[strings.ToLower(k)] = v
	}
	keys := make([]string, 0, len(labels))
	for k := range lowerLabels {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	result := types.LegendKeyFormat.ReplaceAllFunc([]byte(alias), func(in []byte) []byte {
		metaPartName := strings.Replace(string(in), "{{", "", 1)
		metaPartName = strings.Replace(metaPartName, "}}", "", 1)
		metaPartName = strings.ToLower(strings.TrimSpace(metaPartName))

		if metaPartName == "subscriptionid" {
			return []byte(subscriptionId)
		}

		if metaPartName == "subscription" {
			if subscription == "" {
				return []byte{}
			}
			return []byte(subscription)
		}

		if metaPartName == "resourcegroup" && resource.ResourceGroup != nil {
			return []byte(*resource.ResourceGroup)
		}

		if metaPartName == "namespace" {
			return []byte(namespace)
		}

		if metaPartName == "resourcename" && resource.ResourceName != nil {
			return []byte(*resource.ResourceName)
		}

		if metaPartName == "metric" {
			return []byte(metricName)
		}

		if metaPartName == "dimensionname" {
			if len(keys) == 0 {
				return []byte{}
			}
			return []byte(keys[0])
		}

		if metaPartName == "dimensionvalue" {
			if len(keys) == 0 {
				return []byte{}
			}
			return []byte(lowerLabels[keys[0]])
		}

		if v, ok := lowerLabels[metaPartName]; ok {
			return []byte(v)
		}
		return in
	})

	return string(result)
}

// Map values from:
//
//	https://docs.microsoft.com/en-us/rest/api/monitor/metrics/list#unit
//
// to
//
//	https://github.com/grafana/grafana/blob/main/packages/grafana-data/src/valueFormats/categories.ts#L24
func toGrafanaUnit(unit string) string {
	switch unit {
	case "BitsPerSecond":
		return "bps"
	case "Bytes":
		return "decbytes" // or ICE
	case "BytesPerSecond":
		return "Bps"
	case "Count":
		return "short" // this is used for integers
	case "CountPerSecond":
		return "cps"
	case "Percent":
		return "percent"
	case "MilliSeconds":
		return "ms"
	case "Seconds":
		return "s"
	}
	return unit // this will become a suffix in the display
	// "ByteSeconds", "Cores", "MilliCores", and "NanoCores" all both:
	// 1. Do not have a corresponding unit in Grafana's current list.
	// 2. Do not have the unit listed in any of Azure Monitor's supported metrics anyways.
}

func extractResourceNameFromMetricsURL(url string) string {
	matches := resourceNameLandmark.FindStringSubmatch(url)
	resourceName := ""

	if matches == nil {
		return resourceName
	}

	for i, name := range resourceNameLandmark.SubexpNames() {
		if name == "resourceName" {
			resourceName = matches[i]
		}
	}

	return resourceName
}

func extractResourceIDFromMetricsURL(url string) string {
	return strings.Split(url, "/providers/microsoft.insights/metrics")[0]
}

func hasOneResource(query dataquery.AzureMonitorQuery) (bool, *string, *string) {
	azJSONModel := query.AzureMonitor
	if len(azJSONModel.Resources) > 1 {
		return false, nil, nil
	}
	if len(azJSONModel.Resources) == 1 {
		return true, azJSONModel.Resources[0].ResourceGroup, azJSONModel.Resources[0].ResourceName
	}
	if (azJSONModel.ResourceGroup != nil && *azJSONModel.ResourceGroup != "") || (azJSONModel.ResourceName != nil && *azJSONModel.ResourceName != "") {
		// Deprecated, Resources should be used instead
		return true, azJSONModel.ResourceGroup, azJSONModel.ResourceName
	}
	return false, nil, nil
}
