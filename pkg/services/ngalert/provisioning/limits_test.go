package provisioning

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/ngalert/metrics"
	"github.com/grafana/grafana/pkg/services/ngalert/remote/client"
)

func TestRemoteLimitsProviderTimeout(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })

	u, err := url.Parse(server.URL)
	require.NoError(t, err)
	mimir, err := client.New(&client.Config{URL: u, Logger: log.NewNopLogger(), Timeout: time.Minute},
		metrics.NewRemoteAlertmanagerMetrics(prometheus.NewRegistry()), tracing.InitializeTracerForTest())
	require.NoError(t, err)

	p := NewRemoteLimitsProvider(mimir)
	p.timeout = 50 * time.Millisecond

	start := time.Now()
	_, err = p.GetLimits(context.Background())
	require.Error(t, err)
	require.Less(t, time.Since(start), 10*time.Second)
}

type fakeLimitsClient struct {
	calls  int
	limits *client.TenantLimits
	err    error
	// block, when set, makes GetLimits wait for its context to end.
	block bool
}

func (f *fakeLimitsClient) GetLimits(ctx context.Context) (*client.TenantLimits, error) {
	f.calls++
	if f.block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return f.limits, f.err
}

func TestRemoteLimitsProviderCache(t *testing.T) {
	limits := &client.TenantLimits{Config: &client.ConfigLimits{MaxGrafanaConfigSizeBytes: 100}}

	t.Run("reuses limits until the cache expires", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c := &fakeLimitsClient{limits: limits}
			p := NewRemoteLimitsProvider(c)

			for range 3 {
				got, err := p.GetLimits(t.Context())
				require.NoError(t, err)
				require.Same(t, limits, got)
			}
			require.Equal(t, 1, c.calls)

			time.Sleep(limitsCacheTTL)
			_, err := p.GetLimits(t.Context())
			require.NoError(t, err)
			require.Equal(t, 2, c.calls)
		})
	})

	t.Run("caches failures for a shorter time", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c := &fakeLimitsClient{err: errors.New("unavailable")}
			p := NewRemoteLimitsProvider(c)

			_, err := p.GetLimits(t.Context())
			require.ErrorContains(t, err, "unavailable")
			_, err = p.GetLimits(t.Context())
			require.ErrorContains(t, err, "unavailable")
			require.Equal(t, 1, c.calls)

			time.Sleep(limitsErrorCacheTTL)
			c.err, c.limits = nil, limits
			got, err := p.GetLimits(t.Context())
			require.NoError(t, err)
			require.Same(t, limits, got)
			require.Equal(t, 2, c.calls)
		})
	})

	t.Run("caches a remote timeout", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c := &fakeLimitsClient{block: true}
			p := NewRemoteLimitsProvider(c)

			_, err := p.GetLimits(t.Context())
			require.ErrorIs(t, err, context.DeadlineExceeded)
			_, err = p.GetLimits(t.Context())
			require.ErrorIs(t, err, context.DeadlineExceeded)
			require.Equal(t, 1, c.calls, "a slow remote must not stall every request for the full timeout")
		})
	})

	t.Run("does not cache a cancellation by the caller", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c := &fakeLimitsClient{block: true}
			p := NewRemoteLimitsProvider(c)

			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			_, err := p.GetLimits(ctx)
			require.ErrorIs(t, err, context.Canceled)

			c.block, c.limits = false, limits
			got, err := p.GetLimits(t.Context())
			require.NoError(t, err)
			require.Same(t, limits, got)
			require.Equal(t, 2, c.calls)
		})
	})
}
