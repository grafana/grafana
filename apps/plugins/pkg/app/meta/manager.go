package meta

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/grafana/authlib/authn"
	authtypes "github.com/grafana/authlib/types"

	pluginsv0alpha1 "github.com/grafana/grafana/apps/plugins/pkg/apis/plugins/v0alpha1"
	"github.com/grafana/grafana/apps/plugins/pkg/app/metrics"
)

const (
	defaultCleanupInterval = 10 * time.Minute
)

// cachedMeta represents a cached metadata entry with expiration time
type cachedMeta struct {
	meta      pluginsv0alpha1.MetaSpec
	provider  string
	ttl       time.Duration
	expiresAt time.Time
}

// ProviderManager searches multiple providers for Plugin Meta in order until one succeeds, and caches
// results with per-provider TTLs.
// It implements app.Runnable to manage the cleanup goroutine lifecycle.
type ProviderManager struct {
	providers []Provider
	cache     map[string]*cachedMeta
	cacheMu   sync.RWMutex
}

// NewProviderManager creates a new ProviderManager that chains the given providers
// and caches results with per-provider TTLs.
func NewProviderManager(providers ...Provider) *ProviderManager {
	if len(providers) == 0 {
		panic("ProviderManager requires at least one provider")
	}

	return &ProviderManager{
		providers: providers,
		cache:     make(map[string]*cachedMeta),
	}
}

// Run implements app.Runnable. It runs the cleanup loop until the context is cancelled.
// This method blocks until the context is cancelled (when the app shuts down).
func (pm *ProviderManager) Run(ctx context.Context) error {
	ticker := time.NewTicker(defaultCleanupInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			pm.cleanupExpired()
		}
	}
}

// Resolve tries each provider in priority order and returns the first one that finds the plugin, caching
// it with the provider's TTL. If none finds it, the result is failed when any provider failed and absent
// only when every provider said so.
func (pm *ProviderManager) Resolve(ctx context.Context, ref PluginRef) Resolution {
	metrics.MetaRequestsTotal.WithLabelValues(ref.ID, ref.Version, callerIdentity(ctx)).Inc()

	cacheKey := pm.cacheKey(ref)

	pm.cacheMu.RLock()
	cached, exists := pm.cache[cacheKey]
	pm.cacheMu.RUnlock()

	if exists && time.Now().Before(cached.expiresAt) {
		metrics.MetaCacheLookupTotal.WithLabelValues("hit").Inc()
		metrics.MetaResolutionsTotal.WithLabelValues(cached.provider, ref.ID).Inc()
		return Resolution{Provider: cached.provider, Outcome: OutcomeFound, Meta: cached.meta, TTL: cached.ttl}
	}

	metrics.MetaCacheLookupTotal.WithLabelValues("miss").Inc()

	var failed *Resolution
	for _, provider := range pm.providers {
		start := time.Now()
		res := provider.Resolve(ctx, ref)
		res.Provider = provider.Name()
		duration := time.Since(start)

		switch res.Outcome {
		case OutcomeFound:
			metrics.MetaFetchDurationSeconds.WithLabelValues(provider.Name(), "success").Observe(duration.Seconds())
			metrics.MetaResolutionsTotal.WithLabelValues(provider.Name(), ref.ID).Inc()

			// Don't cache results with a zero TTL
			if res.TTL == 0 {
				return res
			}

			pm.cacheMu.Lock()
			pm.cache[cacheKey] = &cachedMeta{
				meta:      res.Meta,
				provider:  provider.Name(),
				ttl:       res.TTL,
				expiresAt: time.Now().Add(res.TTL),
			}
			metrics.MetaCacheSize.Set(float64(len(pm.cache)))
			pm.cacheMu.Unlock()

			return res
		case OutcomeAbsent:
			pm.recordMiss(ctx, res, "not_found", duration)
		default:
			if res.Outcome != OutcomeFailed || res.Failure == nil {
				res = Failed(FailureUnavailable, "invalid_resolution", errors.New("provider returned an invalid resolution"))
				res.Provider = provider.Name()
			}
			pm.recordMiss(ctx, res, "error", duration)
			failed = &res
		}
	}

	if failed != nil {
		return *failed
	}
	return Resolution{Outcome: OutcomeAbsent}
}

// ResolveVisible is Resolve with plugins that API responses exclude reported as OutcomeHidden.
// Callers that only need relations between plugins use Resolve, which still sees them.
func (pm *ProviderManager) ResolveVisible(ctx context.Context, ref PluginRef) Resolution {
	res := pm.Resolve(ctx, ref)
	if res.Outcome == OutcomeFound && isAlpha(res.Meta) {
		return Resolution{Provider: res.Provider, Outcome: OutcomeHidden}
	}
	return res
}

func (pm *ProviderManager) recordMiss(ctx context.Context, res Resolution, label string, duration time.Duration) {
	metrics.MetaFetchDurationSeconds.WithLabelValues(res.Provider, label).Observe(duration.Seconds())
	if res.Reason != "" {
		metrics.MetaFetchErrorsTotal.WithLabelValues(res.Provider, res.Reason, originCallerIdentity(ctx)).Inc()
	}
}

// isAlpha mirrors the filtering the legacy /api/plugins endpoint applies.
func isAlpha(spec pluginsv0alpha1.MetaSpec) bool {
	return spec.PluginJson.State != nil && *spec.PluginJson.State == pluginsv0alpha1.MetaJSONDataStateAlpha
}

// cleanupExpired removes expired entries from the cache.
func (pm *ProviderManager) cleanupExpired() {
	now := time.Now()

	pm.cacheMu.Lock()
	defer pm.cacheMu.Unlock()

	evicted := 0
	for key, entry := range pm.cache {
		if now.After(entry.expiresAt) {
			delete(pm.cache, key)
			evicted++
		}
	}

	if evicted > 0 {
		metrics.MetaCacheEvictionsTotal.Add(float64(evicted))
		metrics.MetaCacheSize.Set(float64(len(pm.cache)))
	}
}

// callerIdentity returns the service identity of the caller (from its access token),
// or "unknown" if the request carries no service identity (e.g. an end-user session).
func callerIdentity(ctx context.Context) string {
	return extraIdentity(ctx, authn.ServiceIdentityKey)
}

// originCallerIdentity returns the innermost service identity of the request, i.e. the first
// service in the token chain. Only access-token auth info sets the innermost key, so it falls back
// to callerIdentity for any other identity type: a caller that is not delegating is its own origin.
func originCallerIdentity(ctx context.Context) string {
	if id := extraIdentity(ctx, authn.InnermostServiceIdentityKey); id != "unknown" {
		return id
	}
	return callerIdentity(ctx)
}

func extraIdentity(ctx context.Context, key string) string {
	authInfo, ok := authtypes.AuthInfoFrom(ctx)
	if !ok || authInfo == nil {
		return "unknown"
	}

	identities := authInfo.GetExtra()[key]
	if len(identities) == 0 {
		return "unknown"
	}

	return identities[0]
}

func (pm *ProviderManager) cacheKey(ref PluginRef) string {
	if ref.HasParent() {
		return fmt.Sprintf("%s:%s:%s", ref.ID, ref.Version, ref.GetParentID())
	}
	return fmt.Sprintf("%s:%s", ref.ID, ref.Version)
}
