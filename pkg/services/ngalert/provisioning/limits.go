package provisioning

import (
	"context"
	"net/url"
	"sync"
	"time"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/ngalert/metrics"
	"github.com/grafana/grafana/pkg/services/ngalert/remote/client"
	"github.com/grafana/grafana/pkg/setting"
)

// LimitsProvider provides access to alertmanager limits for validation.
// Used for both template and silence limit validation.
// Different implementations are used for local vs remote alertmanager modes.
type LimitsProvider interface {
	// GetLimits retrieves the current limits. Returns nil limits (not an error) if limits are not configured.
	GetLimits(ctx context.Context) (*client.TenantLimits, error)
}

// NoopLimitsProvider is a LimitsProvider that always returns nil limits.
// Used when limits validation should be skipped (e.g., local alertmanager mode
// where limits are enforced at runtime by the alerting library).
type NoopLimitsProvider struct{}

func (p *NoopLimitsProvider) GetLimits(_ context.Context) (*client.TenantLimits, error) {
	return nil, nil
}

const (
	// limitsFetchTimeout bounds a limits lookup so a slow remote Alertmanager cannot stall config reads and writes.
	limitsFetchTimeout = 5 * time.Second
	// limitsCacheTTL avoids a remote request on every config read. Change infrequently, so a long cache is acceptable.
	limitsCacheTTL = 10 * time.Minute
	// limitsErrorCacheTTL is shorter so limits are picked up soon after the remote recovers
	limitsErrorCacheTTL = 10 * time.Second
)

type limitsClient interface {
	GetLimits(ctx context.Context) (*client.TenantLimits, error)
}

// RemoteLimitsProvider fetches limits from a remote alertmanager and caches the result.
type RemoteLimitsProvider struct {
	client  limitsClient
	timeout time.Duration

	// mu is held during a fetch so concurrent callers share one request instead of each waiting on the remote.
	mu      sync.Mutex
	limits  *client.TenantLimits
	err     error
	expires time.Time
}

func NewRemoteLimitsProvider(c limitsClient) *RemoteLimitsProvider {
	return &RemoteLimitsProvider{
		client:  c,
		timeout: limitsFetchTimeout,
	}
}

func (p *RemoteLimitsProvider) GetLimits(ctx context.Context) (*client.TenantLimits, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if time.Now().Before(p.expires) {
		return p.limits, p.err
	}

	fetchCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	limits, err := p.client.GetLimits(fetchCtx)
	if err != nil && ctx.Err() != nil {
		// The caller gave up; that says nothing about the remote, so it must not be cached for other callers.
		return nil, err
	}

	ttl := limitsCacheTTL
	if err != nil {
		ttl = limitsErrorCacheTTL
	}
	p.limits, p.err, p.expires = limits, err, time.Now().Add(ttl)
	return limits, err
}

// NewLimitsProvider returns a RemoteLimitsProvider when the remote Alertmanager is enabled
// and its client can be built, and a NoopLimitsProvider otherwise.
func NewLimitsProvider(cfg setting.RemoteAlertmanagerSettings, remoteEnabled bool, m *metrics.RemoteAlertmanager, tracer tracing.Tracer, logger log.Logger) LimitsProvider {
	if !remoteEnabled {
		// The local Alertmanager enforces limits at runtime in the alerting library.
		return &NoopLimitsProvider{}
	}

	remoteURL, err := url.Parse(cfg.URL)
	if err != nil {
		logger.Error("Failed to parse remote alertmanager URL for limits provider, using noop limits", "error", err)
		return &NoopLimitsProvider{}
	}

	amClient, err := client.New(&client.Config{
		URL:      remoteURL,
		TenantID: cfg.TenantID,
		Password: cfg.Password,
		Logger:   log.New("ngalert.remote.limits"),
		Timeout:  cfg.Timeout,
	}, m, tracer)
	if err != nil {
		logger.Error("Failed to create Alertmanager client for limits provider, using noop limits", "error", err)
		return &NoopLimitsProvider{}
	}
	return NewRemoteLimitsProvider(amClient)
}
