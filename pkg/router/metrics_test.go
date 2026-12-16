package router

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	authnlib "github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

// metricsService serves group through a real reverse proxy to upstream.
func metricsService(t *testing.T, group, upstream string) *Service {
	t.Helper()
	backend := proxyBackend(t, group, upstream, &http.Transport{})
	svc := newService(NewGrafanaRouter(&mutableLoader{backends: []Backend{backend}}, nil), prometheus.NewRegistry())
	require.NoError(t, svc.router.reconcile(t.Context()))
	return svc
}

// The helpers below read the request's group as the router's callers do.

// withRequestOutcome gives req an outcome to record, as instrument does.
func withRequestOutcome(req *http.Request) (*http.Request, *requestOutcome) {
	outcome := &requestOutcome{}
	return req.WithContext(context.WithValue(req.Context(), requestOutcomeKey{}, outcome)), outcome
}

// requestVerb returns the verb instrument labels req with.
func requestVerb(req *http.Request) string {
	if info, err := utils.NewRequestInfo(req); err == nil && info.Verb != "" {
		return info.Verb
	}
	return utils.LowerMethod(req.Method)
}

func (m *routerMetrics) instrumentRequest(gr *GrafanaRouter, w http.ResponseWriter, req *http.Request) {
	_, parseInfo := gr.handlerFor(req.URL.Path)
	m.instrument(gr, w, req, gr.handleTree, parseInfo)
}

func requestGroupOf(req *http.Request) string {
	// As instrument does, a request that didn't parse names no group.
	if info, err := utils.NewRequestInfo(req); err == nil {
		return requestGroup(req.URL.Path, info.APIGroup)
	}
	return requestGroup(req.URL.Path, "")
}

func instrumented(svc *Service, target string) int {
	recorder := httptest.NewRecorder()
	svc.metrics.instrumentRequest(svc.router, recorder, newAuthenticatedRequest(http.MethodGet, target, nil))
	return recorder.Code
}

// requestCount reads grafana_router_http_requests_total, and checks that the
// duration histogram, which has no status code, observed at least as many.
func requestCount(t *testing.T, svc *Service, group, verb, route, status string) uint64 {
	t.Helper()
	count := uint64(requests(t, svc.metrics, group, verb, route, status))
	require.GreaterOrEqual(t, histogramCount(t, svc.metrics.duration.WithLabelValues(group, verb, route)), count)
	return count
}

func requests(t *testing.T, m *routerMetrics, group, verb, route, status string) float64 {
	t.Helper()
	ch := make(chan prometheus.Metric)
	go func() {
		m.requests.Collect(ch)
		close(ch)
	}()
	want := map[string]string{"group": group, "verb": verb, "route": route, "status_code": status}
	var sum float64
	for metric := range ch {
		var out dto.Metric
		require.NoError(t, metric.Write(&out))
		matched := 0
		for _, label := range out.GetLabel() {
			if value, ok := want[label.GetName()]; ok && value == label.GetValue() {
				matched++
			}
		}
		if matched == len(want) {
			sum += out.GetCounter().GetValue()
		}
	}
	return sum
}

func TestCallerLabel(t *testing.T) {
	withServiceIdentity := func(typ types.IdentityType, serviceIdentity string) *identity.StaticRequester {
		return &identity.StaticRequester{
			Type:              typ,
			UserUID:           "test",
			AccessTokenClaims: &authnlib.Claims[authnlib.AccessTokenClaims]{Rest: authnlib.AccessTokenClaims{ServiceIdentity: serviceIdentity}},
		}
	}
	_, service := identity.WithServiceIdentity(t.Context(), 1)
	_, provisioning, err := identity.WithProvisioningIdentity(t.Context(), "default")
	require.NoError(t, err)

	for name, tc := range map[string]struct {
		requester identity.Requester
		want      string
	}{
		"no requester":                   {nil, "unknown"},
		"no identity type":               {&identity.StaticRequester{}, "unknown"},
		"user":                           {&identity.StaticRequester{Type: types.TypeUser, UserUID: "u"}, "user"},
		"service account":                {&identity.StaticRequester{Type: types.TypeServiceAccount, UserUID: "sa"}, "service-account"},
		"access policy":                  {withServiceIdentity(types.TypeAccessPolicy, ""), "access-policy"},
		"access policy with a service":   {withServiceIdentity(types.TypeAccessPolicy, "provisioning.grafana.app"), "provisioning.grafana.app"},
		"plugin access policy":           {withServiceIdentity(types.TypeAccessPolicy, "plugin:test-app"), "plugin:test-app"},
		"internal service identity":      {service, "service"},
		"internal provisioning identity": {provisioning, "provisioning"},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, tc.want, callerLabel(tc.requester))
		})
	}
}

func TestRequestMetricsCallerLabel(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	t.Cleanup(upstream.Close)
	svc := metricsService(t, "test-app", upstream.URL)

	require.Equal(t, http.StatusNoContent, instrumented(svc, "/apis/test-app/v1/namespaces/ns/things"))
	require.Equal(t, 1.0, testutil.ToFloat64(svc.metrics.requests.WithLabelValues("test-app", "list", routeBackend, "204", "user")))

	require.Equal(t, http.StatusBadRequest, instrumented(svc, "/apis//v1/things"))
	require.Equal(t, 1.0, testutil.ToFloat64(svc.metrics.requests.WithLabelValues(noGroupLabel, "get", routeInvalid, "400", "user")))

	req := httptest.NewRequest(http.MethodGet, "/apis/test-app/v1/namespaces/ns/things", nil)
	svc.metrics.instrumentRequest(svc.router, httptest.NewRecorder(), req)
	require.Equal(t, 1.0, testutil.ToFloat64(svc.metrics.requests.WithLabelValues("test-app", "list", routeUnauthenticated, "401", "unknown")))
}

func TestRequestMetricsRouteLabel(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	t.Cleanup(upstream.Close)
	svc := metricsService(t, "test-app", upstream.URL)

	for _, tc := range []struct {
		target, group, verb, route, status string
	}{
		{"/apis/test-app/v1/namespaces/ns/things", "test-app", "list", routeBackend, "204"},
		{"/apis/other-app/v1/namespaces/ns/things", unknownGroupLabel, "list", routeNotFound, "404"},
		{"/apis", noGroupLabel, "get", routeDiscovery, "200"},
		{"/openapi/v3", noGroupLabel, "get", routeOpenAPI, "200"},
		{"/apis//v1/things", noGroupLabel, "get", routeInvalid, "400"}, // rejected, so labeled by its method
		{"/openapi/v3/apis/test-app/v1", "test-app", "get", routeBackend, "204"},
		{"/openapi/v3/apis/other-app/v1", unknownGroupLabel, "get", routeNotFound, "404"},
		{"/version", noGroupLabel, "get", routeNotFound, "404"},
	} {
		instrumented(svc, tc.target)
		require.Equal(t, uint64(1), requestCount(t, svc, tc.group, tc.verb, tc.route, tc.status), tc.target)
	}
}

func TestBackendFailureReasons(t *testing.T) {
	t.Run("transport, then breaker_open", func(t *testing.T) {
		closed := httptest.NewServer(http.NotFoundHandler())
		closed.Close()
		svc := metricsService(t, "test-app", closed.URL)
		for range 6 {
			require.Equal(t, http.StatusBadGateway, instrumented(svc, "/apis/test-app/v1/things"))
		}
		require.Equal(t, http.StatusServiceUnavailable, instrumented(svc, "/apis/test-app/v1/things"))
		require.Equal(t, 6.0, testutil.ToFloat64(svc.metrics.backendFailures.WithLabelValues("test-app", "", failureTransport)))
		require.Equal(t, 1.0, testutil.ToFloat64(svc.metrics.backendFailures.WithLabelValues("test-app", "", failureBreakerOpen)))
		require.Equal(t, 1.0, testutil.ToFloat64(svc.metrics.breakerTransitions.WithLabelValues("test-app", "open")))
	})
	t.Run("redirect_rejected", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			http.Redirect(w, req, "https://elsewhere.example.com", http.StatusFound)
		}))
		t.Cleanup(upstream.Close)
		svc := metricsService(t, "test-app", upstream.URL)
		require.Equal(t, http.StatusBadGateway, instrumented(svc, "/apis/test-app/v1/things"))
		require.Equal(t, 1.0, testutil.ToFloat64(svc.metrics.backendFailures.WithLabelValues("test-app", "", failureRedirectRejected)))
	})
}

func TestMiddlewareCountsRequestsInItsTrees(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	t.Cleanup(upstream.Close)
	svc := metricsService(t, "test-app", upstream.URL)
	svc.middleware = true
	embedded := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	serve := func(target string) int {
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req = req.WithContext(identity.WithRequester(req.Context(), &identity.StaticRequester{Namespace: "*"}))
		svc.HandleFunc(recorder, req, embedded)
		return recorder.Code
	}

	require.Equal(t, http.StatusTeapot, serve("/livez"))
	require.Zero(t, testutil.CollectAndCount(svc.metrics.requests), "requests outside the router's trees are not the router's")
	require.Zero(t, testutil.CollectAndCount(svc.metrics.duration))

	// The router serves the whole /apis tree, including groups it has no backend for.
	require.Equal(t, http.StatusNotFound, serve("/apis/dashboard.grafana.app/v1/namespaces/ns/dashboards"))
	require.Equal(t, uint64(1), requestCount(t, svc, unknownGroupLabel, "list", routeNotFound, "404"))

	require.Equal(t, http.StatusNoContent, serve("/apis/test-app/v1/namespaces/ns/things"))
	require.Equal(t, uint64(1), requestCount(t, svc, "test-app", "list", routeBackend, "204"))

	// The router rejects a non-canonical path itself, so it is the router's to count.
	invalid := "/apis/dashboard.grafana.app/../test-app/v1/things"
	require.Equal(t, http.StatusBadRequest, serve(invalid))
	verb := requestVerb(httptest.NewRequest(http.MethodGet, invalid, nil))
	require.Equal(t, uint64(1), requestCount(t, svc, unknownGroupLabel, verb, routeInvalid, "400"))

	// It is no group's request, even when its first segment is a served group.
	require.Equal(t, http.StatusBadRequest, serve("/apis/test-app/../other-app/v1/things"))
	require.Equal(t, uint64(2), requestCount(t, svc, unknownGroupLabel, verb, routeInvalid, "400"))
	require.Zero(t, requestCount(t, svc, "test-app", verb, routeInvalid, "400"))
}

func TestDiscoveryResultMetrics(t *testing.T) {
	svc := newService(NewGrafanaRouter(&mutableLoader{backends: []Backend{
		&providerBackend{
			fakeBackend: fakeBackend{group: metav1.APIGroup{Name: "provided.ext.grafana.app"}, key: "1"},
			discovery:   thingsDiscovery("provided.ext.grafana.app"),
		},
		&fakeBackend{group: metav1.APIGroup{Name: cachedGroup}, key: "1", handler: &countingDiscoveryBackend{group: cachedGroup}},
	}}, nil), prometheus.NewRegistry())
	require.NoError(t, svc.router.reconcile(t.Context()))

	aggregatedDiscovery(t, svc.router)
	aggregatedDiscovery(t, svc.router)
	results := svc.metrics.discoveryResults
	require.Equal(t, 2.0, testutil.ToFloat64(results.WithLabelValues("provided.ext.grafana.app", discoveryProvided)))
	require.Equal(t, 1.0, testutil.ToFloat64(results.WithLabelValues(cachedGroup, discoveryFetched)))
	require.Equal(t, 1.0, testutil.ToFloat64(results.WithLabelValues(cachedGroup, discoveryCached)))
}

// statusLoader is a loader that reports fixed source status.
type statusLoader struct {
	backends []Backend
	err      error
	shadowed []shadowedGroup
	sources  []sourceStatus
}

func (l *statusLoader) Load(context.Context) ([]Backend, error) { return l.backends, l.err }
func (l *statusLoader) Notify(context.Context) (<-chan struct{}, error) {
	return make(chan struct{}), nil
}
func (l *statusLoader) shadowedGroups() []shadowedGroup { return l.shadowed }
func (l *statusLoader) sourceStatuses() []sourceStatus  { return l.sources }
func (l *statusLoader) counters() []LoaderCounter {
	return []LoaderCounter{
		{
			Metric: "stack_lookups_total", Status: "stackLookups", ByResult: map[string]uint64{"cache_hit": 3, "resolved": 1},
			Help: "Single-tenant stack lookups, by result: cache_hit, resolved, not_found, throttled or error.",
		},
		{
			Metric: "stack_discovery_cache_total", ByResult: map[string]uint64{"hit": 5, "miss": 2},
			Help: "Single-tenant discovery requests looked up in the cache shared by each stack's callers, by result: hit or miss.",
		},
	}
}

func newStatusService(t *testing.T) (*Service, *statusLoader, *prometheus.Registry) {
	t.Helper()
	first := proxyBackend(t, "first.ext.grafana.app", "https://first.example.com:8443/base", &http.Transport{})
	second := proxyBackend(t, "second.ext.grafana.app", "https://second.example.com", &http.Transport{})
	loader := &statusLoader{
		backends: []Backend{first, second, &dummyBackend{group: "dummy.ext.grafana.app"}},
		shadowed: []shadowedGroup{{Group: "first.ext.grafana.app", Source: aggregateSource("second"), By: aggregateSource("test")}},
		sources: []sourceStatus{
			{Source: SourceCore, LastSuccess: time.Unix(1700000000, 0).UTC(), Successes: 4},
			{Source: "single-tenant", Failures: 2},
			{Source: "plugins", Skipped: 2},
		},
	}
	reg := prometheus.NewRegistry()
	svc := newService(NewGrafanaRouter(loader, nil), reg)
	_ = svc.router.reconcile(t.Context())
	return svc, loader, reg
}

func TestRouterCollector(t *testing.T) {
	svc, loader, reg := newStatusService(t)
	loader.err = errors.New("load failed")
	_ = svc.router.reconcile(t.Context())
	for range 6 { // the default breaker opens after more than five consecutive failures
		tripBreaker(svc.router.served["second.ext.grafana.app"].breaker)
	}

	expected := `
# HELP grafana_router_breaker_state Circuit breaker state of each group: 1 for its current state (closed, half-open or open), 0 for the others.
# TYPE grafana_router_breaker_state gauge
grafana_router_breaker_state{group="dummy.ext.grafana.app",state="closed"} 1
grafana_router_breaker_state{group="dummy.ext.grafana.app",state="half-open"} 0
grafana_router_breaker_state{group="dummy.ext.grafana.app",state="open"} 0
grafana_router_breaker_state{group="first.ext.grafana.app",state="closed"} 1
grafana_router_breaker_state{group="first.ext.grafana.app",state="half-open"} 0
grafana_router_breaker_state{group="first.ext.grafana.app",state="open"} 0
grafana_router_breaker_state{group="second.ext.grafana.app",state="closed"} 0
grafana_router_breaker_state{group="second.ext.grafana.app",state="half-open"} 0
grafana_router_breaker_state{group="second.ext.grafana.app",state="open"} 1
# HELP grafana_router_breaker_transitions_total Circuit breaker state changes, by group and the state entered: closed, half-open or open.
# TYPE grafana_router_breaker_transitions_total counter
grafana_router_breaker_transitions_total{group="second.ext.grafana.app",state="open"} 1
# HELP grafana_router_groups Number of API groups the router serves, by route source.
# TYPE grafana_router_groups gauge
grafana_router_groups{source="aggregate:test"} 2
grafana_router_groups{source="dummy"} 1
# HELP grafana_router_ready Whether the router is ready to serve traffic: 1 ready, 0 not.
# TYPE grafana_router_ready gauge
grafana_router_ready 1
# HELP grafana_router_reconcile_errors_total Number of route reconciles that completed with errors.
# TYPE grafana_router_reconcile_errors_total counter
grafana_router_reconcile_errors_total 1
# HELP grafana_router_reconciles_total Number of completed route reconciles.
# TYPE grafana_router_reconciles_total counter
grafana_router_reconciles_total 2
# HELP grafana_router_shadowed_groups Number of API groups a source other than the loader's fallback offered that a higher-priority source serves instead, in the latest load.
# TYPE grafana_router_shadowed_groups gauge
grafana_router_shadowed_groups{source="aggregate:second"} 1
# HELP grafana_router_skipped_backends Number of backends a route source skipped in its latest successful load or poll. Each skip is logged with its error.
# TYPE grafana_router_skipped_backends gauge
grafana_router_skipped_backends{source="core"} 0
grafana_router_skipped_backends{source="plugins"} 2
grafana_router_skipped_backends{source="single-tenant"} 0
# HELP grafana_router_source_last_success_timestamp_seconds When each route source last loaded successfully, in seconds since the Unix epoch.
# TYPE grafana_router_source_last_success_timestamp_seconds gauge
grafana_router_source_last_success_timestamp_seconds{source="core"} 1.7e+09
# HELP grafana_router_source_polls_total Load or poll attempts of each route source, by result: success or failure.
# TYPE grafana_router_source_polls_total counter
grafana_router_source_polls_total{result="failure",source="core"} 0
grafana_router_source_polls_total{result="failure",source="plugins"} 0
grafana_router_source_polls_total{result="failure",source="single-tenant"} 2
grafana_router_source_polls_total{result="success",source="core"} 4
grafana_router_source_polls_total{result="success",source="plugins"} 0
grafana_router_source_polls_total{result="success",source="single-tenant"} 0
# HELP grafana_router_stack_discovery_cache_total Single-tenant discovery requests looked up in the cache shared by each stack's callers, by result: hit or miss.
# TYPE grafana_router_stack_discovery_cache_total counter
grafana_router_stack_discovery_cache_total{result="hit"} 5
grafana_router_stack_discovery_cache_total{result="miss"} 2
# HELP grafana_router_stack_lookups_total Single-tenant stack lookups, by result: cache_hit, resolved, not_found, throttled or error.
# TYPE grafana_router_stack_lookups_total counter
grafana_router_stack_lookups_total{result="cache_hit"} 3
grafana_router_stack_lookups_total{result="resolved"} 1
`
	require.NoError(t, testutil.GatherAndCompare(reg, strings.NewReader(expected),
		"grafana_router_breaker_state", "grafana_router_breaker_transitions_total", "grafana_router_groups",
		"grafana_router_ready", "grafana_router_reconcile_errors_total", "grafana_router_reconciles_total",
		"grafana_router_shadowed_groups", "grafana_router_skipped_backends", "grafana_router_source_last_success_timestamp_seconds",
		"grafana_router_source_polls_total", "grafana_router_stack_discovery_cache_total", "grafana_router_stack_lookups_total"))
	require.Equal(t, 1, testutil.CollectAndCount(reg, "grafana_router_last_reconcile_timestamp_seconds"))
}

func TestRequestMetricsVerbLabelIsBounded(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	t.Cleanup(upstream.Close)
	svc := metricsService(t, "test-app", upstream.URL)

	for i := range 20 {
		for _, target := range []string{"/apis", "/apis/test-app/v1/namespaces/ns/things"} {
			req := newAuthenticatedRequest(http.MethodGet, target, nil)
			req.Method = fmt.Sprintf("FOO%d", i)
			svc.metrics.instrumentRequest(svc.router, httptest.NewRecorder(), req)
		}
	}
	require.Equal(t, 2, testutil.CollectAndCount(svc.metrics.requests), "arbitrary methods must not create new series")
	require.Equal(t, 2, testutil.CollectAndCount(svc.metrics.duration))
	require.Equal(t, uint64(20), requestCount(t, svc, noGroupLabel, "other", routeDiscovery, "200"))
	require.Equal(t, uint64(20), requestCount(t, svc, "test-app", "other", routeBackend, "204"))

	for verb, want := range map[string]string{"list": "list", "watch": "watch", "deletecollection": "deletecollection", "head": "head", "foo": "other", "": "other"} {
		require.Equal(t, want, metricVerb(verb), verb)
	}
}

func TestRequestMetricsAuthenticationFailures(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	t.Cleanup(upstream.Close)
	svc := metricsService(t, "test-app", upstream.URL)
	svc.router.authn = tokenAuthenticatorFunc(func(context.Context, string) (identity.Requester, error) {
		return nil, apierrors.NewUnauthorized("invalid token")
	})

	for _, tc := range []struct{ target, group, verb, token string }{
		{"/apis/test-app/v1/namespaces/ns/things", "test-app", "list", ""},
		{"/apis/test-app/v1/namespaces/ns/things", "test-app", "list", "bad-token"},
		{"/apis", noGroupLabel, "get", ""},
		{"/apis/other-app/v1/things", unknownGroupLabel, "list", ""},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.target, nil)
		if tc.token != "" {
			req.Header.Set("X-Access-Token", tc.token)
		}
		recorder := httptest.NewRecorder()
		svc.metrics.instrumentRequest(svc.router, recorder, req)
		require.Equal(t, http.StatusUnauthorized, recorder.Code, tc.target)
	}
	require.Equal(t, uint64(2), requestCount(t, svc, "test-app", "list", routeUnauthenticated, "401"))
	require.Equal(t, uint64(1), requestCount(t, svc, noGroupLabel, "get", routeUnauthenticated, "401"))
	require.Equal(t, uint64(1), requestCount(t, svc, unknownGroupLabel, "list", routeUnauthenticated, "401"))
}

func TestRejectedWatchesAreCounted(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	t.Cleanup(upstream.Close)
	svc := metricsService(t, "test-app", upstream.URL)
	svc.router.authn = tokenAuthenticatorFunc(func(context.Context, string) (identity.Requester, error) {
		return nil, apierrors.NewUnauthorized("invalid token")
	})
	target := "/apis/test-app/v1/namespaces/ns/things?watch=true"

	unauthenticated := httptest.NewRequest(http.MethodGet, target, nil)
	svc.metrics.instrumentRequest(svc.router, httptest.NewRecorder(), unauthenticated)

	upgrade := newAuthenticatedRequest(http.MethodGet, target, nil)
	upgrade.Header.Set("Connection", "Upgrade")
	upgrade.Header.Set("Upgrade", "websocket")
	svc.metrics.instrumentRequest(svc.router, httptest.NewRecorder(), upgrade)

	require.Equal(t, 1.0, requests(t, svc.metrics, "test-app", "watch", routeUnauthenticated, "401"))
	require.Equal(t, 1.0, requests(t, svc.metrics, "test-app", "watch", routeBackend, "400"))
	require.Zero(t, testutil.CollectAndCount(svc.metrics.duration), "rejected watches are still watches")
}

// Building the router twice on one registry, as tests and some module
// combinations do, shares its metrics instead of panicking.
func TestServicesShareOneRegistry(t *testing.T) {
	reg := prometheus.NewRegistry()
	first := newService(NewGrafanaRouter(&mutableLoader{}, nil), reg)
	var second *Service
	require.NotPanics(t, func() { second = newService(NewGrafanaRouter(&mutableLoader{}, nil), reg) })
	require.Same(t, first.metrics.requests, second.metrics.requests)

	// Routers whose loaders report different counters share the registry too.
	require.NotPanics(t, func() { newService(NewGrafanaRouter(&statusLoader{}, nil), reg) })
	require.NotPanics(t, func() { newService(NewGrafanaRouter(&mutableLoader{}, nil), reg) })

	require.NotPanics(t, func() {
		newPluginGRPCRequestDuration(reg, "plugins")
		newPluginGRPCRequestDuration(reg, "plugins")
		newPluginGRPCRequestRetries(reg, "plugins")
		newPluginGRPCRequestRetries(reg, "plugins")
	})
}

func TestStatusCodeLabel(t *testing.T) {
	for _, status := range []int{0, 99, 100, 200, 404, 599, 600, 999} {
		require.Equal(t, strconv.Itoa(status), statusCodeLabel(status), status)
	}
	require.Zero(t, testing.AllocsPerRun(100, func() { _ = statusCodeLabel(http.StatusOK) }))
}

// A backend that dies after sending the headers makes ReverseProxy abort the
// handler with a panic. The request must still be counted and timed.
func TestRequestMetricsCountAbortedResponses(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "1000")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("partial"))
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler) // closes the connection before the body is complete
	}))
	t.Cleanup(upstream.Close)
	svc := metricsService(t, "test-app", upstream.URL)

	// ReverseProxy panics only for requests served by a real http.Server.
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := newAuthenticatedRequest(http.MethodGet, "/apis/test-app/v1/namespaces/ns/things", nil)
		svc.metrics.instrumentRequest(svc.router, w, req.WithContext(context.WithValue(req.Context(), http.ServerContextKey, r.Context().Value(http.ServerContextKey))))
	}))
	t.Cleanup(front.Close)
	resp, err := http.Get(front.URL)
	require.NoError(t, err)
	_, err = io.Copy(io.Discard, resp.Body)
	require.Error(t, err, "the client sees the truncated body")
	_ = resp.Body.Close()

	require.Eventually(t, func() bool {
		return requests(t, svc.metrics, "test-app", "list", routeBackend, "200") == 1
	}, 5*time.Second, 10*time.Millisecond)
	require.Equal(t, uint64(1), requestCount(t, svc, "test-app", "list", routeBackend, "200"))
	require.Zero(t, testutil.ToFloat64(svc.metrics.inFlight))
}

// A handler that panics before writing a header must not be counted as the
// recorder's default 200.
func TestRequestMetricsCountAPanicBeforeAnyHeaderAsAFailure(t *testing.T) {
	svc := metricsService(t, "test-app", "http://127.0.0.1:1")
	req := newAuthenticatedRequest(http.MethodGet, "/apis/test-app/v1/namespaces/ns/things", nil)
	require.PanicsWithValue(t, "boom", func() {
		svc.metrics.instrument(svc.router, httptest.NewRecorder(), req, func(http.ResponseWriter, *http.Request) { panic("boom") }, true)
	})
	require.Zero(t, requests(t, svc.metrics, "test-app", "list", routeNotFound, "200"))
	require.Equal(t, 1.0, requests(t, svc.metrics, "test-app", "list", routeNotFound, "500"))
	require.Zero(t, testutil.ToFloat64(svc.metrics.inFlight))
}

func TestForgetGroupsDropsTheirRequestSeries(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	t.Cleanup(upstream.Close)
	svc := metricsService(t, "test-app", upstream.URL)
	require.Equal(t, http.StatusNoContent, instrumented(svc, "/apis/test-app/v1/namespaces/ns/things"))
	require.Equal(t, 1, testutil.CollectAndCount(svc.metrics.requests))
	require.Equal(t, 1, testutil.CollectAndCount(svc.metrics.duration))

	svc.metrics.forgetGroups([]string{"test-app"})
	require.Zero(t, testutil.CollectAndCount(svc.metrics.requests))
	require.Zero(t, testutil.CollectAndCount(svc.metrics.duration))
}

// A request that outlives its group's removal must not create the series that
// forgetGroups deleted.
func TestRequestMetricsDoNotRecreateARetiredGroupsSeries(t *testing.T) {
	svc := metricsService(t, "test-app", "http://127.0.0.1:1")
	req := newAuthenticatedRequest(http.MethodGet, "/apis/test-app/v1/namespaces/ns/things", nil)
	svc.metrics.instrument(svc.router, httptest.NewRecorder(), req, func(w http.ResponseWriter, _ *http.Request) {
		svc.router.snapshot.Store(&map[string]servingEntry{})
		svc.metrics.forgetGroups([]string{"test-app"})
		w.WriteHeader(http.StatusOK)
	}, true)
	require.Zero(t, svc.metrics.requests.DeletePartialMatch(prometheus.Labels{"group": "test-app"}))
	require.Zero(t, svc.metrics.duration.DeletePartialMatch(prometheus.Labels{"group": "test-app"}))
	require.Equal(t, 1.0, requests(t, svc.metrics, unknownGroupLabel, "list", routeNotFound, "200"))
}

func TestRequestMetricsRemovalDuringObservation(t *testing.T) {
	for _, query := range []string{"", "?watch=true"} {
		t.Run(query, func(t *testing.T) {
			svc := metricsService(t, "test-app", "http://127.0.0.1:1")
			snapshot := svc.router.snapshot.Load()
			req := newAuthenticatedRequest(http.MethodGet, "/apis/test-app/v1/namespaces/ns/things"+query, nil)
			for range 1000 {
				svc.router.snapshot.Store(snapshot)
				start := make(chan struct{})
				var ready, done sync.WaitGroup
				for range 8 {
					ready.Add(1)
					done.Go(func() {
						svc.metrics.instrument(svc.router, httptest.NewRecorder(), req, func(w http.ResponseWriter, _ *http.Request) {
							ready.Done()
							<-start
							w.WriteHeader(http.StatusOK)
						}, true)
					})
				}
				ready.Wait()
				done.Go(func() {
					<-start
					svc.router.snapshot.Store(&map[string]servingEntry{})
					svc.metrics.forgetGroups([]string{"test-app"})
				})
				close(start)
				done.Wait()
				// DeletePartialMatch counts only surviving series, without creating any.
				match := prometheus.Labels{"group": "test-app"}
				require.Zero(t, svc.metrics.requests.DeletePartialMatch(match))
				require.Zero(t, svc.metrics.duration.DeletePartialMatch(match))
				require.Zero(t, svc.metrics.longRunning.DeletePartialMatch(match))
			}
		})
	}
}
