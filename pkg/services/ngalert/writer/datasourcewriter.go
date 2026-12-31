package writer

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/benbjohnson/clock"
	gocache "github.com/patrickmn/go-cache"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/httpclient"
	"github.com/grafana/grafana-plugin-sdk-go/config"
	"github.com/grafana/grafana-plugin-sdk-go/data"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/ngalert/metrics"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/adapters"
)

const (
	// We do not need to aggresively refresh data source settings, because a
	// typical recording rule only writes every 60 seconds.
	cacheExpiration = 30 * time.Second

	// Time between cleaning expired data sources.
	cacheCleanupInterval = 10 * time.Minute
)

type backendType string

const (
	grafanaCloudPromType backendType = "grafanacloud-prom"
	prometheusType       backendType = "prometheus"
	amazonPrometheusType backendType = "amazon-prometheus"
)

const (
	// amazonPrometheusRemoteWritePath is appended to an Amazon Managed Prometheus
	// workspace URL to form the remote write endpoint.
	amazonPrometheusRemoteWritePath = "/api/v1/remote_write"

	// amazonPrometheusSigV4Service is the AWS service namespace used to sign
	// Amazon Managed Prometheus requests. It matches the value Grafana's core
	// data source service derives for this type.
	amazonPrometheusSigV4Service = "aps"
)

// supportedRemoteWriteTypes is the set of data source types that recording rules
// can write to. In addition to core Prometheus, the purpose-built Amazon Managed
// Prometheus and VictoriaMetrics data source plugins are supported.
var supportedRemoteWriteTypes = map[string]bool{
	datasources.DS_PROMETHEUS:        true,
	datasources.DS_AMAZON_PROMETHEUS: true,
	datasources.DS_VICTORIA_METRICS:  true,
}

type DatasourceWriterConfig struct {
	// Timeout is the maximum time to wait for a remote write to succeed.
	Timeout time.Duration

	// DetaultDatasourceUID is the data source used if no data source is specified.
	// This exists to cater for upgrading from old versions of Grafana, where rule
	// definitions may not have a target data source specified.
	DefaultDatasourceUID string

	// CustomHeaders is a map of optional custom HTTP headers
	// to include in recording rule write requests.
	CustomHeaders map[string]string

	// MaxBatchSize splits a write larger than this many (estimated) bytes into
	// several requests. 0 never splits.
	MaxBatchSize int
	// MaxWriteConcurrency bounds how many split requests run in parallel.
	// Ignored if MaxBatchSize is 0. 0 defaults to 1 (sequential).
	MaxWriteConcurrency int
}

type PluginContextProvider interface {
	GetWithDataSource(ctx context.Context, pluginID string, user identity.Requester, ds *datasources.DataSource) (backend.PluginContext, error)
}

type DatasourceWriter struct {
	cfg                   DatasourceWriterConfig
	datasources           datasources.DataSourceService
	httpClientProvider    HttpClientProvider
	pluginContextProvider PluginContextProvider
	clock                 clock.Clock
	l                     log.Logger
	metrics               *metrics.RemoteWriter

	writers *gocache.Cache
}

func NewDatasourceWriter(
	cfg DatasourceWriterConfig,
	datasources datasources.DataSourceService,
	httpClientProvider HttpClientProvider,
	pluginContextProvider PluginContextProvider,
	clock clock.Clock,
	l log.Logger,
	metrics *metrics.RemoteWriter,
) *DatasourceWriter {
	return &DatasourceWriter{
		cfg:                   cfg,
		datasources:           datasources,
		httpClientProvider:    httpClientProvider,
		pluginContextProvider: pluginContextProvider,
		clock:                 clock,
		l:                     l,
		metrics:               metrics,
		writers:               gocache.New(cacheExpiration, cacheCleanupInterval),
	}
}

func (w *DatasourceWriter) decrypt(ds *datasources.DataSource) (map[string]string, error) {
	decryptedJsonData, err := w.datasources.DecryptedValues(context.Background(), ds)
	if err != nil {
		w.l.Error("Failed to decrypt secure json data", "error", err)
	}
	return decryptedJsonData, err
}

func getPrometheusType(ds *datasources.DataSource) string {
	if ds.JsonData == nil {
		return ""
	}
	jsonData := ds.JsonData.Get("prometheusType")
	if jsonData == nil {
		return ""
	}
	str, err := jsonData.String()
	if err != nil {
		return ""
	}
	return str
}

func getRemoteWriteURL(ds *datasources.DataSource) (*url.URL, error) {
	u, err := url.Parse(ds.URL)
	if err != nil {
		return nil, err
	}

	// Amazon Managed Prometheus: the data source URL points at the workspace root
	// (e.g. https://aps-workspaces.<region>.amazonaws.com/workspaces/<ws-id>), so the
	// remote write path is appended directly. The generic Mimir/Cortex handling below
	// would drop the /workspaces/<ws-id> prefix, so AMP must be handled explicitly.
	if ds.Type == datasources.DS_AMAZON_PROMETHEUS {
		return u.JoinPath(amazonPrometheusRemoteWritePath), nil
	}

	// VictoriaMetrics data sources do not set prometheusType, so they would otherwise
	// fall through to the Mimir/Cortex handling below.
	if ds.Type == datasources.DS_VICTORIA_METRICS {
		return getVictoriaMetricsRemoteWriteURL(u), nil
	}

	if getPrometheusType(ds) == "Prometheus" {
		return u.JoinPath("/api/v1/write"), nil
	}

	// All other cases assume Mimir/Cortex, as these systems are much more likely to be
	// used as a remote write target, where as Prometheus does not recommend it.

	// Mimir/Cortex are more complicated, as Grafana has to be configured with the
	// base URL for where the Prometheus API is located, e.g. /api/prom or /prometheus.
	//
	// - For "legacy" routes, /push is located on the same level as /api/v1/query.
	//
	//   For example:
	//     Grafana will be configured with <host>/api/prom
	//     The query API is at /api/prom/api/v1/query
	//     The push API is at /api/prom/push
	//
	// - For "new" routes, /push is located at the Mimir root, not Prometheus root.
	//
	//   For example:
	//     Grafana will be configured with e.g. <host>/prometheus
	//     The query API is at /prometheus/api/v1/query
	//     But push API is at /push
	//
	// Unfortunately, the prefixes can also be configured,

	cleanPath := path.Clean(u.Path)

	// If the suffix is /api/prom, assume Mimir/Cortex with legacy routes.
	if strings.HasSuffix(cleanPath, "/api/prom") {
		u.Path = path.Join(u.Path, "/push")
		return u, nil
	}

	// If the suffix is /prometheus, assume Mimir/Cortex with new routes.
	if strings.HasSuffix(cleanPath, "/prometheus") {
		u.Path = path.Join(path.Dir(u.Path), "/api/v1/push")
		return u, nil
	}

	// The user has configured an unknown prefix, so fall back to taking
	// the host as the Mimir root. This is less than ideal.
	u.Path = "/api/v1/push"
	return u, nil
}

// getVictoriaMetricsRemoteWriteURL derives the remote write URL from a VictoriaMetrics
// data source URL. Single-node VictoriaMetrics accepts remote write at /api/v1/write
// relative to both its root and its /prometheus prefix. Cluster data sources point at
// the vmselect query route (/select/<tenant>/prometheus), which rejects writes, so the
// matching vminsert route (/insert/<tenant>/prometheus) is used instead. The host is
// kept as is: this only reaches vminsert when both routes are served from the same
// address, e.g. behind vmauth.
func getVictoriaMetricsRemoteWriteURL(u *url.URL) *url.URL {
	segments := strings.Split(strings.TrimSuffix(u.Path, "/"), "/")
	if n := len(segments); n >= 3 && segments[n-3] == "select" && segments[n-1] == "prometheus" {
		segments[n-3] = "insert"
		rewritten := *u
		rewritten.Path = strings.Join(segments, "/")
		rewritten.RawPath = ""
		u = &rewritten
	}
	return u.JoinPath("/api/v1/write")
}

func (w *DatasourceWriter) makeWriter(ctx context.Context, orgID int64, dsUID string) (*PrometheusWriter, error) {
	ds, err := w.datasources.GetDataSource(ctx, &datasources.GetDataSourceQuery{
		UID:   dsUID,
		OrgID: orgID,
	})
	if err != nil {
		return nil, err
	}

	if !supportedRemoteWriteTypes[ds.Type] {
		return nil, fmt.Errorf("can only write to data sources of type prometheus, "+
			"amazon managed prometheus or victoriametrics, but got %q", ds.Type)
	}

	is, err := adapters.ModelToInstanceSettings(ds, w.decrypt)
	if err != nil {
		return nil, err
	}

	httpClientCtx := ctx
	if w.pluginContextProvider != nil {
		pluginCtx, err := w.pluginContextProvider.GetWithDataSource(ctx, ds.Type, nil, ds)
		if err != nil {
			return nil, fmt.Errorf("failed to get plugin context: %w", err)
		}
		httpClientCtx = config.WithGrafanaConfig(ctx, pluginCtx.GrafanaConfig)
	} else {
		// This should not happen, but if the plugin context provider is not set, log a warning.
		w.l.Warn("Plugin context provider is not set for the data source writer, PDC-enabled data sources may not work correctly", "datasource_uid", dsUID, "datasource_type", ds.Type)
	}

	ho, err := is.HTTPClientOptions(httpClientCtx)
	if err != nil {
		return nil, err
	}

	u, err := getRemoteWriteURL(ds)
	if err != nil {
		return nil, err
	}

	// We need to add the writer headers (valid for any data source) and any data-source-specific headers.
	headers := make(http.Header)
	for k, v := range w.cfg.CustomHeaders {
		headers.Add(k, v)
	}

	dsHeaders, err := w.datasources.CustomHeaders(ctx, ds)
	if err != nil {
		return nil, fmt.Errorf("failed to get headers for data source: %w", err)
	}

	for k, values := range dsHeaders {
		// Clear out any custom writer headers before adding the data souce ones.
		headers.Del(k)
		for _, v := range values {
			headers.Add(k, v)
		}
	}

	var backend backendType
	switch {
	case dsUID == string(grafanaCloudPromType):
		backend = grafanaCloudPromType
	case ds.Type == datasources.DS_AMAZON_PROMETHEUS:
		backend = amazonPrometheusType
	default:
		backend = prometheusType
	}

	// The SDK's HTTPClientOptions never populates SigV4.Service; only Grafana's
	// core data source service sets it (via awsServiceNamespace). The AWS signer
	// uses the service name verbatim with no default, so leaving it empty
	// produces a signature AWS rejects with 403. Set it explicitly for AMP.
	sigV4 := ho.SigV4
	if sigV4 != nil && ds.Type == datasources.DS_AMAZON_PROMETHEUS && sigV4.Service == "" {
		sigV4Copy := *sigV4
		sigV4Copy.Service = amazonPrometheusSigV4Service
		sigV4 = &sigV4Copy
	}

	cfg := PrometheusWriterConfig{
		URL: u.String(),
		HTTPOptions: httpclient.Options{
			Timeouts:     ho.Timeouts,
			TLS:          ho.TLS,
			BasicAuth:    ho.BasicAuth,
			Header:       headers,
			ProxyOptions: ho.ProxyOptions,
			// SigV4 is required for Amazon Managed Prometheus, which only accepts
			// SigV4-signed remote_write requests. CustomOptions and Middlewares carry
			// plugin-specific auth (e.g. the AMP data source plugin) that must
			// reach the writer's HTTP client for signing to work.
			SigV4:         sigV4,
			CustomOptions: ho.CustomOptions,
			Middlewares:   ho.Middlewares,
		},
		Timeout:             w.cfg.Timeout,
		BackendType:         backend,
		MaxBatchSize:        w.cfg.MaxBatchSize,
		MaxWriteConcurrency: w.cfg.MaxWriteConcurrency,
	}
	if err != nil {
		return nil, err
	}

	w.l.Debug("Created Prometheus remote writer",
		"datasource_uid", dsUID,
		"type", ds.Type,
		"prometheusType", getPrometheusType(ds),
		"url", cfg.URL,
		"tls", cfg.HTTPOptions.TLS != nil,
		"basic_auth", cfg.HTTPOptions.BasicAuth != nil,
		"timeout", cfg.Timeout)

	return NewPrometheusWriter(
		cfg,
		w.httpClientProvider,
		w.clock,
		w.l,
		w.metrics)
}

func uidKey(orgID int64, uid string) string {
	return fmt.Sprintf("%d-%s", orgID, uid)
}

// getWriter falls back to the default data source when dsUID is empty.
func (w *DatasourceWriter) getWriter(ctx context.Context, dsUID string, orgID int64) (*PrometheusWriter, error) {
	if dsUID == "" {
		if w.cfg.DefaultDatasourceUID == "" {
			return nil, errors.New("data source uid not specified and no default set")
		}
		dsUID = w.cfg.DefaultDatasourceUID
		w.l.Debug("Using default data source for remote write",
			"org_id", orgID, "datasource_uid", dsUID)
	}

	key := uidKey(orgID, dsUID)

	val, ok := w.writers.Get(key)
	if ok {
		writer, ok := val.(*PrometheusWriter)
		if !ok {
			return nil, errors.New("type in cache not a Writer")
		}
		return writer, nil
	}

	writer, err := w.makeWriter(ctx, orgID, dsUID)
	if err != nil {
		w.l.Error("Failed to create writer for data source",
			"org_id", orgID, "datasource_uid", dsUID)
		return nil, err
	}

	w.writers.Set(key, writer, 0)
	return writer, nil
}

func (w *DatasourceWriter) WriteDatasource(ctx context.Context, dsUID string, name string, t time.Time, frames data.Frames, orgID int64, extraLabels map[string]string) error {
	writer, err := w.getWriter(ctx, dsUID, orgID)
	if err != nil {
		return err
	}

	return writer.Write(ctx, name, t, frames, orgID, extraLabels)
}

func (w *DatasourceWriter) WriteStale(ctx context.Context, dsUID string, name string, t time.Time, orgID int64, labelSets []map[string]string) error {
	writer, err := w.getWriter(ctx, dsUID, orgID)
	if err != nil {
		return err
	}

	return writer.WriteStale(ctx, name, t, orgID, labelSets)
}
