package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/mux"
	"github.com/grafana/dskit/services"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana/pkg/router"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
)

// The router target's /readyz stays not ready until each of its sources has
// polled successfully once. A source that is down holds it until the source
// answers (or the first-poll grace period passes), so a pod that starts while
// an operator restarts does not serve without that operator's groups.
func TestRouterReadyzWaitsForEverySourcesFirstPoll(t *testing.T) {
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_ = json.NewEncoder(w).Encode(metav1.APIGroupList{Groups: []metav1.APIGroup{{
			Name:     "slow.ext.grafana.app",
			Versions: []metav1.GroupVersionForDiscovery{{GroupVersion: "slow.ext.grafana.app/v1", Version: "v1"}},
		}}})
	}))
	t.Cleanup(slow.Close)
	var downUp atomic.Bool
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !downUp.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(metav1.APIGroupList{Groups: []metav1.APIGroup{{
			Name:     "down.ext.grafana.app",
			Versions: []metav1.GroupVersionForDiscovery{{GroupVersion: "down.ext.grafana.app/v1", Version: "v1"}},
		}}})
	}))
	t.Cleanup(down.Close)

	cfg := setting.NewCfg()
	cfg.Target = []string{"router"}
	sources := make([]*router.PolledSource, 0, 2)
	for _, target := range []struct{ name, url string }{{"slow", slow.URL}, {"down", down.URL}} {
		source, err := router.NewAggregateSource(router.AggregateSourceOptions{
			Name:           target.name,
			URL:            target.url,
			Client:         &http.Client{Transport: router.NewAggregateTransport(nil), Timeout: router.DefaultDiscoveryTimeout},
			ProxyTransport: router.NewAggregateTransport(nil),
		})
		require.NoError(t, err)
		sources = append(sources, source)
	}
	loader := router.NewSourcesLoader(router.SourcesLoaderOptions{Sources: sources})
	svc, err := router.ProvideService(cfg, featuremgmt.WithFeatures(), loader, prometheus.NewRegistry(), router.NewGrafanaRouter(nil, nil))
	require.NoError(t, err)

	httpRouter := mux.NewRouter()
	health := NewHealthNotifier()
	RegisterHealthEndpoints(httpRouter, health)
	require.NoError(t, svc.RegisterTargetRoutes(httpRouter, health))
	require.NoError(t, services.StartAndAwaitRunning(t.Context(), svc))
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		require.NoError(t, services.StopAndAwaitTerminated(context.WithoutCancel(t.Context()), svc))
	})

	readyz := func() int {
		rec := httptest.NewRecorder()
		httpRouter.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
		return rec.Code
	}
	// Longer than the router's readiness check interval: the down target has
	// failed its first poll, but the slow one hasn't answered.
	require.Never(t, func() bool { return readyz() == http.StatusOK }, 2*time.Second, 50*time.Millisecond)

	// The slow one answered, but a failed first poll does not end the wait for
	// the down one.
	close(release)
	require.Never(t, func() bool { return readyz() == http.StatusOK }, 2*time.Second, 50*time.Millisecond)

	// Its next poll, after the first backoff, succeeds.
	downUp.Store(true)
	require.Eventually(t, func() bool { return readyz() == http.StatusOK }, 20*time.Second, 50*time.Millisecond)
}
