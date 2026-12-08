package router

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/dskit/services"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Earlier sources override later ones, and every source overrides the
// fallback, which serves only what nothing else does.
func TestSourcesLoaderSourcePriority(t *testing.T) {
	fallback := newTestFallback(nil, priorityBackend("shared", "fallback"), priorityBackend("fallback-only", "fallback"))
	fallback.poll(t.Context())
	first := priorityAggregate(priorityBackend("shared", "first"), priorityBackend("both", "first"))
	second := priorityAggregate(priorityBackend("both", "second"), priorityBackend("second-only", "second"))
	loader := newSourcesLoader(SourcesLoaderOptions{Sources: testSources(first, second), Fallback: fallback})

	backends, err := loader.Load(t.Context())
	require.NoError(t, err)
	got := map[string]string{}
	for _, b := range backends {
		got[b.Group().Name] = b.Key()
	}
	require.Equal(t, map[string]string{"shared": "first", "both": "first", "second-only": "second", "fallback-only": "fallback"}, got)
}

// A merge step sees every source's backends, after the priority merge.
func TestSourcesLoaderMergeSteps(t *testing.T) {
	var seen []string
	loader := newSourcesLoader(SourcesLoaderOptions{
		Sources: testSources(priorityAggregate(priorityBackend("a", "a"), priorityBackend("b", "b"))),
		MergeSteps: []MergeStep{func(backends map[string]Backend) {
			for group := range backends {
				seen = append(seen, group)
			}
			delete(backends, "b")
		}},
	})
	backends, err := loader.Load(t.Context())
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"a", "b"}, seen)
	require.Len(t, backends, 1)
	require.Equal(t, "a", backends[0].Group().Name)
}

// The fallback serves the groups no backend does, and its counters and
// durations are the loader's.
func TestSourcesLoaderFallbackReportsThroughTheLoader(t *testing.T) {
	fallback := newTestFallback(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	fallback.counters = []LoaderCounter{{Metric: "test_total", ByResult: map[string]uint64{"ok": 1}}}
	fallback.durations = []LoaderDuration{{Metric: "test_seconds"}}
	loader := newSourcesLoader(SourcesLoaderOptions{Fallback: fallback})
	require.Equal(t, fallback.counters, loader.counters())
	require.Equal(t, fallback.durations, loader.durations())
	require.Equal(t, http.Handler(fallback), loader.UnregisteredGroupHandler())

	none := newSourcesLoader(SourcesLoaderOptions{})
	require.Nil(t, none.counters())
	require.Nil(t, none.durations())
	require.Nil(t, none.UnregisteredGroupHandler())
}

// A failed fallback poll fails only a load that finds no group.
func TestSourcesLoaderFallbackFailure(t *testing.T) {
	fallback := newTestFallback(nil)
	fallback.err = errors.New("discovery unavailable")
	fallback.poll(t.Context())

	_, err := newSourcesLoader(SourcesLoaderOptions{Fallback: fallback}).Load(t.Context())
	require.ErrorContains(t, err, "discovery unavailable")

	backends, err := newSourcesLoader(SourcesLoaderOptions{
		Sources:  testSources(priorityAggregate(priorityBackend("a.ext.grafana.app", "a"))),
		Fallback: fallback,
	}).Load(t.Context())
	require.NoError(t, err)
	require.Len(t, backends, 1)
}

func TestSourcesLoaderReportsShadowedGroupsAndSourceStatus(t *testing.T) {
	fallback := newTestFallback(nil, priorityBackend("shared", "fallback"), priorityBackend("st-only", "fallback"))
	base, err := url.Parse("https://baas.example.com")
	require.NoError(t, err)
	shared, err := newAggregateBackend("baas_apiserver", metav1.APIGroup{Name: "shared"}, base, &http.Transport{})
	require.NoError(t, err)
	aggregate := testAggregateTarget("baas_apiserver")
	storeBackends(&aggregate.PolledSource, shared)
	aggregate.status.recordSuccess(time.Now())
	other := testAggregateTarget("other")
	storeBackends(&other.PolledSource, priorityBackend("shared", "other"))
	other.status.recordSuccess(time.Now())
	loader := newSourcesLoader(SourcesLoaderOptions{Sources: testSources(aggregate, other), Fallback: fallback})

	fallback.poll(t.Context())
	backends, err := loader.Load(t.Context())
	require.NoError(t, err)
	require.Len(t, backends, 2)
	// Overriding the fallback is expected; only the other source is shadowed.
	require.Equal(t, []shadowedGroup{{Group: "shared", Source: "test", By: aggregateSource("baas_apiserver")}}, loader.shadowedGroups())

	// Statuses are listed in priority order, highest first, the fallback last.
	statuses := loader.sourceStatuses()
	require.Len(t, statuses, 3)
	require.Equal(t, "aggregate:baas_apiserver", statuses[0].Source)
	require.Equal(t, uint64(1), statuses[0].Successes, "Load serves only once every source has polled")
	require.Equal(t, "test-fallback", statuses[2].Source)
	require.False(t, statuses[2].LastSuccess.IsZero())
	require.Equal(t, uint64(1), statuses[2].Successes)

	fallback.err = errors.New("discovery unavailable")
	fallback.poll(t.Context())
	statuses = loader.sourceStatuses()
	require.False(t, statuses[2].LastSuccess.IsZero(), "the last success is kept after a failure")
	require.Equal(t, uint64(1), statuses[2].Failures)
}

// The router isn't ready until every source has polled successfully once: a
// source that hasn't has an empty snapshot that is not an error, and serving it
// would leave its groups out of discovery. A failed first poll keeps the wait
// open until the first-poll grace has passed.
func TestSourcesLoaderWaitsForEverySourcesFirstPoll(t *testing.T) {
	polled := testAggregateTarget("polled")
	storeBackends(&polled.PolledSource, priorityBackend("polled.ext.grafana.app", "polled"))
	polled.status.recordSuccess(time.Now())
	slow := testAggregateTarget("slow")
	loader := newSourcesLoader(SourcesLoaderOptions{Sources: testSources(polled, slow)})
	router := NewGrafanaRouter(loader, nil)

	err := router.reconcile(t.Context())
	require.ErrorIs(t, err, errFirstPollPending)
	require.ErrorContains(t, err, "aggregate:slow")
	require.Error(t, router.Ready(t.Context()))

	require.True(t, slow.status.recordFailure(), "the first failed attempt is reported")
	require.False(t, slow.status.recordFailure())
	err = router.reconcile(t.Context())
	require.ErrorIs(t, err, errFirstPollPending, "a failed first poll does not end the wait")

	startedAt := time.Now().Add(-2 * firstPollGrace)
	loader.startedAt.Store(&startedAt)
	err = router.reconcile(t.Context())
	require.NoError(t, err, "the wait is bounded by the grace period")
	require.NoError(t, router.Ready(t.Context()))
	require.Contains(t, router.served, "polled.ext.grafana.app")
}

// The fallback is overridden by every other source, so a failed first poll of
// it ends its wait even inside the grace period.
func TestSourcesLoaderDoesNotWaitForFailedFallbackFirstPoll(t *testing.T) {
	fallback := newTestFallback(nil)
	loader := newSourcesLoader(SourcesLoaderOptions{
		Sources:  testSources(priorityAggregate(priorityBackend("a.ext.grafana.app", "a"))),
		Fallback: fallback,
	})

	_, err := loader.Load(t.Context())
	require.ErrorIs(t, err, errFirstPollPending)

	fallback.source.status.recordFailure()
	backends, err := loader.Load(t.Context())
	require.NoError(t, err)
	require.NotEmpty(t, backends)
}

func TestSourcesLoaderGraceStartsWhenPollingStarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		healthy, _ := newShrinkSource(shrinkBackends(1))
		down, fetcher := newShrinkSource(nil)
		fetcher.err = errors.New("source unavailable")
		for _, source := range []*PolledSource{healthy, down} {
			source.cooldown = newCooldown(time.Hour, time.Hour, time.Hour)
		}
		loader := newSourcesLoader(SourcesLoaderOptions{Sources: []*PolledSource{healthy, down}})

		// Building the rest of the server must not consume the polling grace.
		synctest.Sleep(2 * firstPollGrace)
		_, err := loader.Load(t.Context())
		require.ErrorIs(t, err, errFirstPollPending)
		require.NoError(t, services.StartAndAwaitRunning(t.Context(), loader))
		defer func() {
			require.NoError(t, services.StopAndAwaitTerminated(context.WithoutCancel(t.Context()), loader))
		}()
		synctest.Wait()
		require.Equal(t, uint64(1), down.status.failures.Load())

		synctest.Sleep(firstPollGrace - time.Second)
		_, err = loader.Load(t.Context())
		require.ErrorIs(t, err, errFirstPollPending)
		synctest.Sleep(time.Second)
		backends, err := loader.Load(t.Context())
		require.NoError(t, err)
		require.Len(t, backends, 1)
	})
}

// The loader tears its sources down once it stops, which closes the managed
// plugin connections.
func TestSourcesLoaderStopClosesPluginConnections(t *testing.T) {
	target, err := newPluginManifestsTarget(SourcePlugins, "http://127.0.0.1:1/plugins", nil, http.DefaultClient,
		defaultPluginGRPCConfig(), PluginDependencies{MetricsRegister: prometheus.NewRegistry()})
	require.NoError(t, err)
	release, err := target.acquireConnection("localhost:50051", "grafana-appsdktest-app")
	require.NoError(t, err)
	defer release()
	loader := newSourcesLoader(SourcesLoaderOptions{Sources: []*PolledSource{&target.PolledSource}})

	require.NoError(t, services.StartAndAwaitRunning(t.Context(), loader))
	target.connectionsMu.Lock()
	require.Len(t, target.connections, 1, "running keeps the connections")
	target.connectionsMu.Unlock()
	require.NoError(t, services.StopAndAwaitTerminated(t.Context(), loader))
	target.connectionsMu.Lock()
	defer target.connectionsMu.Unlock()
	require.True(t, target.closed)
	require.Empty(t, target.connections)
}

// NewPluginManifestsSource applies its options to the source it builds.
func TestNewPluginManifestsSource(t *testing.T) {
	source, err := NewPluginManifestsSource(PluginManifestsSourceOptions{
		Source: SourceCore, URL: "http://core.invalid/plugins", Client: http.DefaultClient,
		GRPC: defaultPluginGRPCConfig(), Trusted: true, PollInterval: time.Minute,
	}, PluginDependencies{MetricsRegister: prometheus.NewRegistry()})
	require.NoError(t, err)
	target := source.fetcher.(*pluginManifestsTarget)
	require.True(t, target.trusted)
	require.Equal(t, SourceCore, source.source)
	require.Equal(t, time.Minute, source.cooldown.steady)
	require.Equal(t, defaultAggregateJitter, source.cooldown.jitter, "a custom interval keeps the poll jitter")

	defaultSource, err := NewPluginManifestsSource(PluginManifestsSourceOptions{
		Source: SourcePlugins, URL: "http://plugins.invalid/plugins", Client: http.DefaultClient,
		GRPC: defaultPluginGRPCConfig(),
	}, PluginDependencies{MetricsRegister: prometheus.NewRegistry()})
	require.NoError(t, err)
	require.Equal(t, DefaultPollInterval, defaultSource.cooldown.steady)
	require.Equal(t, defaultAggregateJitter, defaultSource.cooldown.jitter)

	_, err = NewPluginManifestsSource(PluginManifestsSourceOptions{Source: SourcePlugins, URL: "/relative"}, PluginDependencies{})
	require.ErrorContains(t, err, "must be absolute")
}
