package router

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestDurationStats(t *testing.T) {
	var stats DurationStats
	stats.Observe(time.Millisecond)
	stats.Observe(200 * time.Millisecond)
	stats.Observe(time.Minute)
	snap := stats.Snapshot()
	require.Equal(t, uint64(3), snap.count)
	require.InDelta(t, 60.201, snap.sum, 0.001)
	require.Equal(t, uint64(1), snap.buckets[0.005])
	require.Equal(t, uint64(2), snap.buckets[0.25])
	require.Equal(t, uint64(2), snap.buckets[30], "the minute is only in +Inf")
}

func TestReconcileAndPollDurationsAreReported(t *testing.T) {
	reg := prometheus.NewRegistry()
	svc := newService(NewGrafanaRouter(&mutableLoader{}, nil), reg)
	require.NoError(t, svc.router.reconcile(t.Context()))

	families, err := reg.Gather()
	require.NoError(t, err)
	var found bool
	for _, family := range families {
		if family.GetName() == "grafana_router_reconcile_duration_seconds" {
			found = true
			require.Equal(t, uint64(1), family.GetMetric()[0].GetHistogram().GetSampleCount())
		}
	}
	require.True(t, found)

	source := &PolledSource{source: "test", fetcher: failingFetcher{}, cooldown: newCooldown(time.Minute, time.Second, time.Minute)}
	source.poll(t.Context(), make(chan struct{}, 1))
	require.Equal(t, uint64(1), source.status.status("test").Duration.count, "a failed poll is measured too")
}

type failingFetcher struct{}

func (failingFetcher) Fetch(context.Context) ([]Backend, int, error) {
	return nil, 0, errors.New("down")
}

// A removed group's series are deleted, and another group's are not.
func TestRemovedGroupsLoseTheirSeries(t *testing.T) {
	const kept, removed = "kept.grafana.app", "removed.grafana.app"
	loader := &mutableLoader{backends: []Backend{
		&fakeBackend{group: metav1.APIGroup{Name: kept}, key: "1"},
		&fakeBackend{group: metav1.APIGroup{Name: removed}, key: "1"},
	}}
	svc := newService(NewGrafanaRouter(loader, nil), prometheus.NewRegistry())
	require.NoError(t, svc.router.reconcile(t.Context()))
	m := svc.metrics
	for _, group := range []string{kept, removed} {
		m.backendFailure(group, "", failureTimeout)
		m.breakerChanged(group, 2)
		m.discoveryResult(group, discoveryCached)
		m.longRunning.WithLabelValues(group).Inc()
	}

	loader.backends = loader.backends[:1]
	require.NoError(t, svc.router.reconcile(t.Context()))
	for name, collector := range map[string]prometheus.Collector{
		"backend_failures": m.backendFailures, "breaker_transitions": m.breakerTransitions, "discovery_results": m.discoveryResults,
		"longrunning": m.longRunning,
	} {
		require.Equal(t, 1, testutil.CollectAndCount(collector), name)
	}
	require.Equal(t, 1.0, testutil.ToFloat64(m.longRunning.WithLabelValues(kept)))
}

// A failure the backend reports while its discovery is read is counted under
// the group, and is not attributed to the request that caused the read.
func TestDiscoveryReadReportsBackendFailures(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		setPluginID(req, "test-app")
		SetFailure(req, failureTransport)
		w.WriteHeader(http.StatusBadGateway)
	})
	req, outcome := withRequestOutcome(httptest.NewRequest(http.MethodGet, "/apis", nil))
	var gotPlugin, gotReason string
	status, err := readDiscoveryReporting(req, handler, APIsPrefix, "application/json", &struct{}{}, func(pluginID, reason string) {
		gotPlugin, gotReason = pluginID, reason
	})
	require.Error(t, err)
	require.Equal(t, http.StatusBadGateway, status)
	require.Equal(t, "test-app", gotPlugin)
	require.Equal(t, failureTransport, gotReason)
	require.Empty(t, outcome.failure)
	require.Empty(t, outcome.pluginID)
}

func TestBackendDiscoveryFailuresReachTheRouter(t *testing.T) {
	entry := servingEntry{
		group:   metav1.APIGroup{Name: "test.grafana.app", Versions: []metav1.GroupVersionForDiscovery{{GroupVersion: "test.grafana.app/v1", Version: "v1"}}},
		key:     "1",
		breaker: newGroupBreaker("test.grafana.app"),
		handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			SetFailure(req, failureTimeout)
			w.WriteHeader(http.StatusGatewayTimeout)
		}),
	}
	var failures []string
	_, complete := backendDiscovery(httptest.NewRequest(http.MethodGet, "/apis", nil), "test.grafana.app", entry, func(_, reason string) {
		failures = append(failures, reason)
	})
	require.False(t, complete)
	require.Equal(t, []string{failureTimeout}, failures, "the failed /apis read stops the per-version reads")
}

func TestOverdueDiscoveryFetches(t *testing.T) {
	c := &discoveryCache{deadlines: map[string]time.Time{
		"stuck": time.Now().Add(-time.Second),
		"slow":  time.Now().Add(time.Hour),
	}}
	require.Equal(t, 1, c.overdue())
	c.fetchDone("stuck")
	require.Zero(t, c.overdue())
}

// A sources loader reports its fallback's durations, which the router
// exports as histograms.
func TestLoaderDurationCollectors(t *testing.T) {
	var stats DurationStats
	stats.Observe(time.Millisecond)
	fallback := newTestFallback(nil)
	fallback.durations = []LoaderDuration{{
		Metric: "stack_lookup_duration_seconds", Help: "Lookups.",
		ByResult: map[string]DurationSnapshot{"resolved": stats.Snapshot(), "not_found": stats.Snapshot(), "error": stats.Snapshot()},
	}}
	reg := prometheus.NewRegistry()
	for _, collector := range newLoaderDurationCollectors(newSourcesLoader(SourcesLoaderOptions{Fallback: fallback})) {
		reg.MustRegister(collector)
	}
	families, err := reg.Gather()
	require.NoError(t, err)
	require.Len(t, families, 1)
	require.Equal(t, "grafana_router_stack_lookup_duration_seconds", families[0].GetName())
	require.Len(t, families[0].GetMetric(), 3)
}
