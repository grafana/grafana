package router

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/sony/gobreaker/v2"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/authlib/authn"
	authlibtypes "github.com/grafana/authlib/types"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

// unknownGroupLabel replaces groups the router does not serve, so arbitrary
// client paths cannot create new series.
const unknownGroupLabel = "unknown"

// noGroupLabel is the group of requests that name no API group, such as root
// discovery (/apis) and the OpenAPI index (/openapi/v3), so the group label is
// never empty. Their route label tells them apart.
const noGroupLabel = "none"

// routerMetrics is the router's request and event instrumentation. Like the
// Kubernetes apiserver, it counts every request, but keeps long-running
// requests (watches) out of the duration histogram and the in-flight gauge,
// so one watch lasting half an hour doesn't distort latency or look like
// load. Route state, such as the groups served and breaker states, is read at
// scrape time by routerCollector.
type routerMetrics struct {
	// Keep checking a request's group and recording its series atomic with
	// removal, or an observation can recreate a series just deleted.
	groupsMu           sync.RWMutex
	inFlight           prometheus.Gauge
	longRunning        *prometheus.GaugeVec
	requests           *prometheus.CounterVec
	duration           *prometheus.HistogramVec
	backendFailures    *prometheus.CounterVec
	breakerTransitions *prometheus.CounterVec
	discoveryResults   *prometheus.CounterVec
}

func newRouterMetrics(reg prometheus.Registerer) *routerMetrics {
	m := &routerMetrics{
		inFlight: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: "grafana",
			Subsystem: "router",
			Name:      "http_requests_in_flight",
			Help:      "Number of requests, other than watches, currently being served by the router.",
		}),
		longRunning: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: "grafana",
			Subsystem: "router",
			Name:      "longrunning_requests",
			Help:      "Number of watches currently being served by the router.",
		}, []string{"group"}),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "grafana",
			Subsystem: "router",
			Name:      "http_requests_total",
			Help:      "Requests served by the router, watches included, by group, verb, route (backend, fallback, discovery, openapi, not_found, invalid, unauthenticated, forbidden or not_admitted), status code and caller.",
		}, []string{"group", "verb", "route", "status_code", "caller"}),
		// No status code, as in Kubernetes: it would multiply the histogram's
		// series, and grafana_router_http_requests_total carries it.
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace:                       "grafana",
			Subsystem:                       "router",
			Name:                            "http_request_duration_seconds",
			Help:                            "Latency of requests, other than watches, served by the router, by group, verb and route (backend, fallback, discovery, openapi, not_found, invalid, unauthenticated, forbidden or not_admitted).",
			NativeHistogramBucketFactor:     1.1,
			NativeHistogramMaxBucketNumber:  160,
			NativeHistogramMinResetDuration: time.Hour,
		}, []string{"group", "verb", "route"}),
		backendFailures: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "grafana",
			Subsystem: "router",
			Name:      "backend_failures_total",
			Help:      "Requests whose backend could not be reached or answered, by group, plugin ID (empty for other backends) and reason: breaker_open, timeout, transport, redirect_rejected, stack_origin_mismatch, auth or loop.",
		}, []string{"group", "plugin_id", "reason"}),
		breakerTransitions: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "grafana",
			Subsystem: "router",
			Name:      "breaker_transitions_total",
			Help:      "Circuit breaker state changes, by group and the state entered: closed, half-open or open.",
		}, []string{"group", "state"}),
		discoveryResults: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "grafana",
			Subsystem: "router",
			Name:      "discovery_results_total",
			Help:      "How each group's aggregated discovery was obtained: provided, cached, fetched, stale or unavailable.",
		}, []string{"group", "result"}),
	}
	m.inFlight = registerOrReuse(reg, m.inFlight)
	m.longRunning = registerOrReuse(reg, m.longRunning)
	m.requests = registerOrReuse(reg, m.requests)
	m.duration = registerOrReuse(reg, m.duration)
	m.backendFailures = registerOrReuse(reg, m.backendFailures)
	m.breakerTransitions = registerOrReuse(reg, m.breakerTransitions)
	m.discoveryResults = registerOrReuse(reg, m.discoveryResults)
	return m
}

// registerOrReuse registers c with reg, or returns the identical collector
// already registered there, so building the router twice on one registry, as
// tests and some module combinations do, shares its metrics instead of
// panicking. A conflicting definition is a programming error, and panics.
func registerOrReuse[C prometheus.Collector](reg prometheus.Registerer, c C) C {
	err := reg.Register(c)
	if err == nil {
		return c
	}
	if already, ok := errors.AsType[prometheus.AlreadyRegisteredError](err); ok {
		if existing, ok := already.ExistingCollector.(C); ok {
			return existing
		}
	}
	panic(err)
}

func (m *routerMetrics) breakerChanged(group string, to gobreaker.State) {
	m.breakerTransitions.WithLabelValues(group, to.String()).Inc()
}

func (m *routerMetrics) discoveryResult(group, result string) {
	m.discoveryResults.WithLabelValues(group, result).Inc()
}

func (m *routerMetrics) backendFailure(group, pluginID, reason string) {
	m.backendFailures.WithLabelValues(group, pluginID, reason).Inc()
}

// forgetGroups deletes the series of groups the router no longer serves, so
// the label-based metrics don't keep every group that ever existed. A watch
// still running on a removed group holds its own gauge, so its end does not
// create a series again; a group served again starts from zero.
func (m *routerMetrics) forgetGroups(groups []string) {
	m.groupsMu.Lock()
	defer m.groupsMu.Unlock()
	for _, group := range groups {
		match := prometheus.Labels{"group": group}
		m.backendFailures.DeletePartialMatch(match)
		m.breakerTransitions.DeletePartialMatch(match)
		m.discoveryResults.DeletePartialMatch(match)
		m.longRunning.DeletePartialMatch(match)
		m.requests.DeletePartialMatch(match)
		m.duration.DeletePartialMatch(match)
	}
}

// newPluginGRPCRequestDuration returns the histogram of gRPC calls to plugin
// deployments, registered with reg unless it is nil. Local plugins are
// measured by the plugin client's grafana_plugin_request_* metrics instead.
// The source const label lets each RemotePlugins register on one registry.
func newPluginGRPCRequestDuration(reg prometheus.Registerer, source string) *prometheus.HistogramVec {
	h := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		ConstLabels:                     prometheus.Labels{"source": source},
		Namespace:                       "grafana",
		Subsystem:                       "router",
		Name:                            "plugin_grpc_request_duration_seconds",
		Help:                            "Latency of gRPC calls to plugin deployments, by plugin, gRPC method and status code.",
		NativeHistogramBucketFactor:     1.1,
		NativeHistogramMaxBucketNumber:  160,
		NativeHistogramMinResetDuration: time.Hour,
	}, []string{"plugin_id", "method", "status_code"})
	if reg != nil {
		h = registerOrReuse(reg, h)
	}
	return h
}

// newPluginGRPCRequestRetries returns the counter of retried unary gRPC calls
// to plugin deployments, registered with reg unless it is nil. Like the
// request duration, the source const label lets each RemotePlugins register
// on one registry.
func newPluginGRPCRequestRetries(reg prometheus.Registerer, source string) *prometheus.CounterVec {
	c := prometheus.NewCounterVec(prometheus.CounterOpts{
		ConstLabels: prometheus.Labels{"source": source},
		Name:        "grafana_router_plugin_grpc_request_retries_total",
		Help:        "Retries of unary gRPC calls to plugin deployments, by plugin and gRPC method.",
	}, []string{"plugin_id", "method"})
	if reg != nil {
		c = registerOrReuse(reg, c)
	}
	return c
}

// statusCodeLabels holds the status_code label of each valid HTTP status, so
// counting a request doesn't format one.
var statusCodeLabels = func() (labels [600]string) {
	for code := 100; code < len(labels); code++ {
		labels[code] = strconv.Itoa(code)
	}
	return labels
}()

func statusCodeLabel(status int) string {
	if status >= 100 && status < len(statusCodeLabels) {
		return statusCodeLabels[status]
	}
	return strconv.Itoa(status)
}

// requestGroup returns the group a request is for: the group of an
// /apis/<group>/... path, as apiGroup reads it, or of an
// /openapi/v3/apis/<group>/<version> document, which is served by the same
// backend. The /apis/discovery tree has no group.
func requestGroup(path, group string) string {
	if isDiscoveryPath(path) {
		return ""
	}
	if group, _, ok := ParseOpenAPIGroupVersionPath(path); ok {
		if group == DiscoveryGroup {
			return ""
		}
		return group
	}
	return group
}

// namesGroup reports whether path has a non-empty segment after /apis/,
// outside the discovery tree, even when that segment is not a valid group or
// the path is not canonical. Its metrics then count under unknownGroupLabel,
// not under noGroupLabel.
func namesGroup(path string) bool {
	rest, ok := strings.CutPrefix(path, APIsPrefix+"/")
	segment, _, _ := strings.Cut(rest, "/")
	return ok && segment != "" && !isDiscoveryPath(path)
}

// instrument serves req through handle with request metrics, then logs the
// outcome.
func (m *routerMetrics) instrument(gr *GrafanaRouter, w http.ResponseWriter, req *http.Request, handle http.HandlerFunc, parseInfo bool) {
	start := time.Now()
	// The recorder and the outcome live as long as the request, so they are
	// allocated together.
	state := &struct {
		rec     statusRecorder
		outcome requestOutcome
	}{rec: statusRecorder{ResponseWriter: w, status: http.StatusOK}}
	rec, outcome := &state.rec, &state.outcome
	outcome.caller, _ = identity.GetRequester(req.Context())
	// When the handler reads request info, it is parsed here for the verb
	// label, and kept on the outcome and in the context so the handler doesn't
	// parse the request again. Otherwise the verb is the HTTP method, which is
	// what the parse would give for a path outside /apis.
	ctx := context.WithValue(req.Context(), requestOutcomeKey{}, outcome)
	verb := utils.LowerMethod(req.Method)
	var info *request.RequestInfo
	if parseInfo {
		if parsed, err := utils.NewRequestInfo(req); err == nil {
			info = parsed
			outcome.info = info
			ctx = request.WithRequestInfo(ctx, info)
			if info.Verb != "" {
				verb = info.Verb
			}
		}
	}
	req = req.WithContext(ctx)
	verb = metricVerb(verb)
	// A request that parsed names a valid group, or none.
	var apiGroup string
	if info != nil {
		apiGroup = info.APIGroup
	}
	group := requestGroup(req.URL.Path, apiGroup)
	metricGroup := group
	if label, ok := gr.customAPIMetricGroup(group); ok {
		metricGroup = label
	} else if group != "" && !gr.KnownGroup(group) || group == "" && namesGroup(req.URL.Path) {
		metricGroup = unknownGroupLabel
	}
	route := func() string {
		if outcome.route == "" {
			return routeNotFound
		}
		return outcome.route
	}
	// The router rejects a non-canonical path before routing, so it is no
	// group's request, even when its first segment names a served group.
	resultGroup := func() string {
		if outcome.route == routeInvalid && metricGroup != "" {
			return unknownGroupLabel
		}
		// A group retired while the request ran has had its series deleted
		// (forgetGroups), and recording under its name would create them
		// again, for good. The router swaps its routes before deleting.
		if metricGroup != "" && metricGroup == group && !gr.KnownGroup(group) {
			return unknownGroupLabel
		}
		if metricGroup == "" {
			return noGroupLabel
		}
		return metricGroup
	}
	finish := func(duration time.Duration) {
		m.groupsMu.RLock()
		label := resultGroup()
		m.requests.WithLabelValues(label, verb, route(), statusCodeLabel(rec.status), callerLabel(outcome.caller)).Inc()
		if verb != "watch" {
			m.duration.WithLabelValues(label, verb, route()).Observe(duration.Seconds())
		}
		if outcome.failure != "" {
			m.backendFailures.WithLabelValues(label, outcome.pluginID, outcome.failure).Inc()
		}
		m.groupsMu.RUnlock()
		logRequest(req, group, rec.status, duration)
	}

	if verb == "watch" {
		m.groupsMu.RLock()
		watches := m.longRunning.WithLabelValues(resultGroup())
		watches.Inc()
		m.groupsMu.RUnlock()
		defer watches.Dec()
		defer func() { finish(time.Since(start)) }()
		handle(rec.writer(), req)
		return
	}

	m.inFlight.Inc()
	defer m.inFlight.Dec()
	// Deferred, because ReverseProxy panics with http.ErrAbortHandler when a
	// body copy fails after the headers went out (a client that left, or a
	// backend that died mid-body). Those requests must still be counted.
	returned := false
	defer func() {
		if !returned && !rec.wroteHeader {
			// A panic before any header: the server drops the connection, so
			// the recorder's default 200 would count a failure as a success.
			rec.status = http.StatusInternalServerError
		}
		finish(time.Since(start))
	}()
	handle(rec.writer(), req)
	returned = true
}

func callerLabel(requester identity.Requester) string {
	if requester == nil || requester.GetIdentityType() == "" {
		return "unknown"
	}
	if ids := requester.GetExtra()[authn.ServiceIdentityKey]; len(ids) > 0 && ids[0] != "" {
		return ids[0]
	}
	if identity.IsServiceIdentityAuth(requester) {
		_, name, _ := authlibtypes.ParseTypeID(requester.GetUID())
		return name
	}
	return string(requester.GetIdentityType())
}

// metricVerbs are the verb label's values: the Kubernetes verbs, plus the
// lowercased HTTP methods that paths outside the resource API report.
var metricVerbs = map[string]bool{
	"get": true, "list": true, "watch": true, "create": true, "update": true, "patch": true,
	"delete": true, "deletecollection": true,
	"head": true, "options": true, "post": true, "put": true, "connect": true, "trace": true,
}

// metricVerb limits verb to metricVerbs. A request can carry any method, and
// each distinct value would otherwise create new series.
func metricVerb(verb string) string {
	if metricVerbs[verb] {
		return verb
	}
	return "other"
}

// routerCollector exports route state, read from the router when scraped, so
// nothing needs updating as routes change and group labels stay limited to
// served groups.
type routerCollector struct {
	router *GrafanaRouter

	ready           *prometheus.Desc
	lastReconcile   *prometheus.Desc
	reconciles      *prometheus.Desc
	reconcileErrors *prometheus.Desc
	groups          *prometheus.Desc
	breaker         *prometheus.Desc
	shadowed        *prometheus.Desc
	skipped         *prometheus.Desc
	lastSuccess     *prometheus.Desc
	polls           *prometheus.Desc

	reconcileDuration *prometheus.Desc
	pollDuration      *prometheus.Desc
	discoveryOverdue  *prometheus.Desc
}

func newRouterCollector(router *GrafanaRouter) *routerCollector {
	name := func(n string) string { return prometheus.BuildFQName("grafana", "router", n) }
	return &routerCollector{
		router: router,
		ready: prometheus.NewDesc(name("ready"),
			"Whether the router is ready to serve traffic: 1 ready, 0 not.", nil, nil),
		lastReconcile: prometheus.NewDesc(name("last_reconcile_timestamp_seconds"),
			"When the latest route reconcile finished, in seconds since the Unix epoch.", nil, nil),
		reconciles: prometheus.NewDesc(name("reconciles_total"),
			"Number of completed route reconciles.", nil, nil),
		reconcileErrors: prometheus.NewDesc(name("reconcile_errors_total"),
			"Number of route reconciles that completed with errors.", nil, nil),
		groups: prometheus.NewDesc(name("groups"),
			"Number of API groups the router serves, by route source.", []string{"source"}, nil),
		breaker: prometheus.NewDesc(name("breaker_state"),
			"Circuit breaker state of each group: 1 for its current state (closed, half-open or open), 0 for the others.", []string{"group", "state"}, nil),
		shadowed: prometheus.NewDesc(name("shadowed_groups"),
			"Number of API groups a source other than the loader's fallback offered that a higher-priority source serves instead, in the latest load.", []string{"source"}, nil),
		skipped: prometheus.NewDesc(name("skipped_backends"),
			"Number of backends a route source skipped in its latest successful load or poll. Each skip is logged with its error.", []string{"source"}, nil),
		lastSuccess: prometheus.NewDesc(name("source_last_success_timestamp_seconds"),
			"When each route source last loaded successfully, in seconds since the Unix epoch.", []string{"source"}, nil),
		polls: prometheus.NewDesc(name("source_polls_total"),
			"Load or poll attempts of each route source, by result: success or failure.", []string{"source", "result"}, nil),
		reconcileDuration: prometheus.NewDesc(name("reconcile_duration_seconds"),
			"How long route reconciles took.", nil, nil),
		pollDuration: prometheus.NewDesc(name("source_poll_duration_seconds"),
			"How long each route source's load or poll attempts took, failed ones included.", []string{"source"}, nil),
		discoveryOverdue: prometheus.NewDesc(name("discovery_fetches_overdue"),
			"Number of backend discovery fetches still running past their deadline. A backend that ignores its context keeps one running for good, and its group serves stale discovery.", nil, nil),
	}
}

// loaderCounterCollector reports one of the loader's counters. Each counter is
// a collector of its own, so routers whose loaders report different counters
// can share a registry: a collector's descriptors must match exactly for a
// second registration to be ignored rather than fail.
type loaderCounterCollector struct {
	status loaderStatus
	metric string
	desc   *prometheus.Desc
}

// newLoaderCounterCollectors returns a collector for each of the loader's
// counters, none if it reports no status.
func newLoaderCounterCollectors(loader RoutesLoader) []prometheus.Collector {
	status, ok := loader.(loaderStatus)
	if !ok {
		return nil
	}
	var collectors []prometheus.Collector
	for _, counter := range status.counters() {
		collectors = append(collectors, &loaderCounterCollector{
			status: status,
			metric: counter.Metric,
			desc:   prometheus.NewDesc(prometheus.BuildFQName("grafana", "router", counter.Metric), counter.Help, []string{"result"}, nil),
		})
	}
	return collectors
}

// loaderDurationCollector reports one of the loader's duration histograms.
type loaderDurationCollector struct {
	loader loaderDurations
	metric string
	desc   *prometheus.Desc
}

func newLoaderDurationCollectors(loader RoutesLoader) []prometheus.Collector {
	durations, ok := loader.(loaderDurations)
	if !ok {
		return nil
	}
	var collectors []prometheus.Collector
	for _, d := range durations.durations() {
		collectors = append(collectors, &loaderDurationCollector{
			loader: durations,
			metric: d.Metric,
			desc:   prometheus.NewDesc(prometheus.BuildFQName("grafana", "router", d.Metric), d.Help, []string{"result"}, nil),
		})
	}
	return collectors
}

func (c *loaderDurationCollector) Describe(ch chan<- *prometheus.Desc) { ch <- c.desc }

func (c *loaderDurationCollector) Collect(ch chan<- prometheus.Metric) {
	for _, d := range c.loader.durations() {
		if d.Metric != c.metric {
			continue
		}
		for result, snap := range d.ByResult {
			ch <- prometheus.MustNewConstHistogram(c.desc, snap.count, snap.sum, snap.buckets, result)
		}
	}
}

func (c *loaderCounterCollector) Describe(ch chan<- *prometheus.Desc) { ch <- c.desc }

func (c *loaderCounterCollector) Collect(ch chan<- prometheus.Metric) {
	for _, counter := range c.status.counters() {
		if counter.Metric != c.metric {
			continue
		}
		for result, n := range counter.ByResult {
			ch <- prometheus.MustNewConstMetric(c.desc, prometheus.CounterValue, float64(n), result)
		}
	}
}

func (c *routerCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{
		c.ready, c.lastReconcile, c.reconciles, c.reconcileErrors, c.groups, c.breaker,
		c.shadowed, c.skipped, c.lastSuccess, c.polls, c.reconcileDuration, c.pollDuration, c.discoveryOverdue,
	} {
		ch <- d
	}
}

var breakerStates = []gobreaker.State{gobreaker.StateClosed, gobreaker.StateHalfOpen, gobreaker.StateOpen}

func (c *routerCollector) Collect(ch chan<- prometheus.Metric) {
	ready := 0.0
	if c.router.Ready(context.Background()) == nil {
		ready = 1
	}
	ch <- prometheus.MustNewConstMetric(c.ready, prometheus.GaugeValue, ready)
	if ns := c.router.lastReconcile.Load(); ns != 0 {
		ch <- prometheus.MustNewConstMetric(c.lastReconcile, prometheus.GaugeValue, float64(ns)/1e9)
	}
	ch <- prometheus.MustNewConstMetric(c.reconciles, prometheus.CounterValue, float64(c.router.reconciles.Load()))
	ch <- prometheus.MustNewConstMetric(c.reconcileErrors, prometheus.CounterValue, float64(c.router.reconcileErrors.Load()))
	reconciles := c.router.reconcileDuration.Snapshot()
	ch <- prometheus.MustNewConstHistogram(c.reconcileDuration, reconciles.count, reconciles.sum, reconciles.buckets)
	ch <- prometheus.MustNewConstMetric(c.discoveryOverdue, prometheus.GaugeValue, float64(c.router.discoveryCache.overdue()))

	perSource := map[string]int{}
	for group, entry := range *c.router.snapshot.Load() {
		perSource[entry.source]++
		if !entry.breakerScope.counted() {
			continue
		}
		current := entry.breakerState()
		for _, state := range breakerStates {
			value := 0.0
			if state == current {
				value = 1
			}
			ch <- prometheus.MustNewConstMetric(c.breaker, prometheus.GaugeValue, value, group, state.String())
		}
	}
	for source, n := range perSource {
		ch <- prometheus.MustNewConstMetric(c.groups, prometheus.GaugeValue, float64(n), source)
	}

	status, ok := c.router.loader.(loaderStatus)
	if !ok {
		return
	}
	shadowed := map[string]int{}
	for _, s := range status.shadowedGroups() {
		shadowed[s.Source]++
	}
	for source, n := range shadowed {
		ch <- prometheus.MustNewConstMetric(c.shadowed, prometheus.GaugeValue, float64(n), source)
	}
	for _, s := range status.sourceStatuses() {
		if !s.LastSuccess.IsZero() {
			ch <- prometheus.MustNewConstMetric(c.lastSuccess, prometheus.GaugeValue, float64(s.LastSuccess.UnixNano())/1e9, s.Source)
		}
		ch <- prometheus.MustNewConstMetric(c.polls, prometheus.CounterValue, float64(s.Successes), s.Source, "success")
		ch <- prometheus.MustNewConstMetric(c.polls, prometheus.CounterValue, float64(s.Failures), s.Source, "failure")
		ch <- prometheus.MustNewConstMetric(c.skipped, prometheus.GaugeValue, float64(s.Skipped), s.Source)
		ch <- prometheus.MustNewConstHistogram(c.pollDuration, s.Duration.count, s.Duration.sum, s.Duration.buckets, s.Source)
	}
}
