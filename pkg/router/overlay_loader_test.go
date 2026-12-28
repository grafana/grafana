package router

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/dskit/services"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
)

type fakeBackendLoader struct {
	backends []Backend
	err      error
}

func (f fakeBackendLoader) Load(context.Context) ([]Backend, error) { return f.backends, f.err }
func (f fakeBackendLoader) Notify(context.Context) (<-chan struct{}, error) {
	return make(chan struct{}), nil
}

func TestOverlayLoaderServesBaseUntilRemotesPoll(t *testing.T) {
	remote := newSourcesLoader(SourcesLoaderOptions{Sources: []*PolledSource{{source: "remote"}}})
	l := newOverlayLoader(fakeBackendLoader{}, remote)

	got, err := l.Load(t.Context())
	require.NoError(t, err, "a remote that has not polled must not fail the base groups")
	require.Empty(t, got)

	_, err = newOverlayLoader(fakeBackendLoader{err: errors.New("boom")}, remote).Load(t.Context())
	require.Error(t, err, "a base failure still fails the load")
}

// The router reports the overlay's polls as its own, so they show in
// grafana_router_source_* and on the status page.
func TestOverlayLoaderReportsRemoteSources(t *testing.T) {
	const name = "remote_apiserver.example:443"
	target := testAggregateTarget(name)
	storeBackends(&target.PolledSource, priorityBackend("folder.grafana.app", "1"))
	target.status.recordSuccess(time.Now())
	target.status.recordFailure()
	remote := newSourcesLoader(SourcesLoaderOptions{Sources: testSources(target)})
	l := newOverlayLoader(fakeBackendLoader{}, remote)

	statuses := l.sourceStatuses()
	require.Len(t, statuses, 1)
	require.Equal(t, aggregateSource(name), statuses[0].Source)
	require.Equal(t, uint64(1), statuses[0].Successes)
	require.Equal(t, uint64(1), statuses[0].Failures)

	reg := prometheus.NewRegistry()
	svc := newService(NewGrafanaRouter(l, nil), reg)
	require.NoError(t, svc.router.reconcile(t.Context()))
	families, err := reg.Gather()
	require.NoError(t, err)
	polls := map[string]float64{}
	for _, family := range families {
		if family.GetName() != "grafana_router_source_polls_total" {
			continue
		}
		for _, m := range family.GetMetric() {
			labels := map[string]string{}
			for _, lp := range m.GetLabel() {
				labels[lp.GetName()] = lp.GetValue()
			}
			require.Equal(t, aggregateSource(name), labels["source"])
			polls[labels["result"]] = m.GetCounter().GetValue()
		}
	}
	require.Equal(t, map[string]float64{"success": 1, "failure": 1}, polls)
}

// A base group the overlay also serves is taken over by it, and reported as
// shadowed, as a sources loader reports a group two sources offer.
func TestOverlayLoaderReportsBaseGroupsItTakesOver(t *testing.T) {
	target := testAggregateTarget("remote")
	storeBackends(&target.PolledSource, priorityBackend("pathfinder.ext.grafana.app", "remote"), priorityBackend("folder.grafana.app", "remote"))
	target.status.recordSuccess(time.Now())
	remote := newSourcesLoader(SourcesLoaderOptions{Sources: testSources(target)})
	base := fakeBackendLoader{backends: []Backend{
		priorityBackend("pathfinder.ext.grafana.app", "local"),
		priorityBackend("dashboard.grafana.app", "local"),
	}}
	l := newOverlayLoader(base, remote)

	require.Empty(t, l.shadowedGroups(), "nothing is shadowed before a load")
	got, err := l.Load(t.Context())
	require.NoError(t, err)
	require.Len(t, got, 4)
	require.Equal(t, []shadowedGroup{{Group: "pathfinder.ext.grafana.app", Source: "test", By: "test"}}, l.shadowedGroups())
}

// A static overlay serves its backends from the first load, marked as remote
// services, and reports the base groups it takes over. It has no polls to
// report and never notifies.
func TestStaticOverlayLoader(t *testing.T) {
	base := fakeBackendLoader{backends: []Backend{
		priorityBackend("folder.grafana.app", "local"),
		priorityBackend("dashboard.grafana.app", "local"),
	}}
	l := NewStaticOverlayLoader(base, []Backend{priorityBackend("folder.grafana.app", "remote")}).(*overlayLoader)
	require.NoError(t, services.StartAndAwaitRunning(t.Context(), l))

	got, err := l.Load(t.Context())
	require.NoError(t, err)
	require.Len(t, got, 3)
	var marked int
	for _, b := range got {
		if _, ok := b.(remoteServiceBackend); ok {
			marked++
			require.Equal(t, "folder.grafana.app", b.Group().Name)
		}
	}
	require.Equal(t, 1, marked)
	require.Equal(t, []shadowedGroup{{Group: "folder.grafana.app", Source: "test", By: "test"}}, l.shadowedGroups())
	require.Empty(t, l.sourceStatuses())
	require.Empty(t, l.counters())
	require.Empty(t, l.durations())
	require.NoError(t, services.StopAndAwaitTerminated(t.Context(), l))

	synctest.Test(t, func(t *testing.T) {
		notify, err := newOverlayLoader(fakeBackendLoader{}, staticBackends{priorityBackend("folder.grafana.app", "remote")}).Notify(t.Context())
		require.NoError(t, err)
		synctest.Wait()
		select {
		case <-notify:
			t.Fatal("a static overlay must not notify on its own")
		default:
		}
	})
}

// NewOverlayLoader marks the overlay's backends, so the embedded API server
// keeps the versions they don't serve.
func TestNewOverlayLoaderMarksItsBackends(t *testing.T) {
	target := testAggregateTarget("remote")
	storeBackends(&target.PolledSource, priorityBackend("folder.grafana.app", "remote"))
	target.status.recordSuccess(time.Now())
	l := NewOverlayLoader(fakeBackendLoader{}, SourcesLoaderOptions{Sources: testSources(target)})
	got, err := l.Load(t.Context())
	require.NoError(t, err)
	require.Len(t, got, 1)
	_, marked := got[0].(remoteServiceBackend)
	require.True(t, marked)
}
