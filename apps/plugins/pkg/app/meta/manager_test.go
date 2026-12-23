package meta

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/grafana/authlib/authn"
	authtypes "github.com/grafana/authlib/types"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pluginsv0alpha1 "github.com/grafana/grafana/apps/plugins/pkg/apis/plugins/v0alpha1"
	"github.com/grafana/grafana/apps/plugins/pkg/app/metrics"
)

func TestNewProviderManager(t *testing.T) {
	t.Run("panics with no providers", func(t *testing.T) {
		assert.Panics(t, func() {
			NewProviderManager()
		})
	})

	t.Run("creates manager with providers", func(t *testing.T) {
		provider1 := &mockProvider{}
		provider2 := &mockProvider{}

		pm := NewProviderManager(provider1, provider2)

		require.NotNil(t, pm)
		assert.Len(t, pm.providers, 2)
		assert.NotNil(t, pm.cache)
	})
}

func TestProviderManager_Resolve(t *testing.T) {
	ctx := t.Context()

	t.Run("returns cached result when available and not expired", func(t *testing.T) {
		cachedMeta := pluginsv0alpha1.MetaSpec{
			PluginJson: pluginsv0alpha1.MetaJSONData{
				Id:   "test-plugin",
				Name: "Test Plugin",
				Type: pluginsv0alpha1.MetaJSONDataTypeDatasource,
			},
		}

		provider := &mockProvider{
			resolveFunc: func(ctx context.Context, ref PluginRef) Resolution {
				return Found(cachedMeta, time.Hour)
			},
		}

		pm := NewProviderManager(provider)

		result1 := pm.Resolve(ctx, PluginRef{ID: "test-plugin", Version: "1.0.0"})
		require.Equal(t, OutcomeFound, result1.Outcome)
		assert.Equal(t, cachedMeta, result1.Meta)
		assert.Equal(t, time.Hour, result1.TTL)

		provider.resolveFunc = func(ctx context.Context, ref PluginRef) Resolution {
			return Found(pluginsv0alpha1.MetaSpec{PluginJson: pluginsv0alpha1.MetaJSONData{Id: "different"}}, time.Hour)
		}

		result2 := pm.Resolve(ctx, PluginRef{ID: "test-plugin", Version: "1.0.0"})
		require.Equal(t, OutcomeFound, result2.Outcome)
		assert.Equal(t, cachedMeta, result2.Meta)
		assert.Equal(t, time.Hour, result2.TTL)
	})

	t.Run("fetches from provider when not cached", func(t *testing.T) {
		expectedMeta := pluginsv0alpha1.MetaSpec{
			PluginJson: pluginsv0alpha1.MetaJSONData{
				Id:   "test-plugin",
				Name: "Test Plugin",
				Type: pluginsv0alpha1.MetaJSONDataTypeDatasource,
			},
		}
		expectedTTL := 2 * time.Hour

		provider := &mockProvider{
			resolveFunc: func(ctx context.Context, ref PluginRef) Resolution {
				return Found(expectedMeta, expectedTTL)
			},
		}

		pm := NewProviderManager(provider)

		result := pm.Resolve(ctx, PluginRef{ID: "test-plugin", Version: "1.0.0"})
		require.Equal(t, OutcomeFound, result.Outcome)
		assert.Equal(t, expectedMeta, result.Meta)
		assert.Equal(t, expectedTTL, result.TTL)

		pm.cacheMu.RLock()
		cached, exists := pm.cache["test-plugin:1.0.0"]
		pm.cacheMu.RUnlock()

		assert.True(t, exists)
		assert.Equal(t, expectedMeta, cached.meta)
		assert.Equal(t, expectedTTL, cached.ttl)
	})

	t.Run("does not cache result with zero TTL", func(t *testing.T) {
		zeroTTLMeta := pluginsv0alpha1.MetaSpec{
			PluginJson: pluginsv0alpha1.MetaJSONData{
				Id:   "test-plugin",
				Name: "Zero TTL Plugin",
				Type: pluginsv0alpha1.MetaJSONDataTypeDatasource,
			},
		}

		provider := &mockProvider{
			resolveFunc: func(ctx context.Context, ref PluginRef) Resolution {
				return Found(zeroTTLMeta, 0)
			},
		}

		pm := NewProviderManager(provider)

		result := pm.Resolve(ctx, PluginRef{ID: "test-plugin", Version: "1.0.0"})
		require.Equal(t, OutcomeFound, result.Outcome)
		assert.Equal(t, zeroTTLMeta, result.Meta)
		assert.Equal(t, time.Duration(0), result.TTL)

		pm.cacheMu.RLock()
		_, exists := pm.cache["test-plugin:1.0.0"]
		pm.cacheMu.RUnlock()

		assert.False(t, exists, "zero TTL results should not be cached")
	})

	t.Run("tries next provider when first is absent", func(t *testing.T) {
		expectedMeta := pluginsv0alpha1.MetaSpec{
			PluginJson: pluginsv0alpha1.MetaJSONData{
				Id:   "test-plugin",
				Name: "Test Plugin",
				Type: pluginsv0alpha1.MetaJSONDataTypeDatasource,
			},
		}

		provider1 := &mockProvider{
			resolveFunc: func(ctx context.Context, ref PluginRef) Resolution {
				return Absent("")
			},
		}
		provider2 := &mockProvider{
			resolveFunc: func(ctx context.Context, ref PluginRef) Resolution {
				return Found(expectedMeta, time.Hour)
			},
		}

		pm := NewProviderManager(provider1, provider2)

		result := pm.Resolve(ctx, PluginRef{ID: "test-plugin", Version: "1.0.0"})
		require.Equal(t, OutcomeFound, result.Outcome)
		assert.Equal(t, expectedMeta, result.Meta)
	})

	t.Run("returns absent when all providers are absent", func(t *testing.T) {
		provider1 := &mockProvider{
			resolveFunc: func(ctx context.Context, ref PluginRef) Resolution {
				return Absent("")
			},
		}
		provider2 := &mockProvider{
			resolveFunc: func(ctx context.Context, ref PluginRef) Resolution {
				return Absent("")
			},
		}

		pm := NewProviderManager(provider1, provider2)

		result := pm.Resolve(ctx, PluginRef{ID: "test-plugin", Version: "1.0.0"})

		assert.Equal(t, OutcomeAbsent, result.Outcome)
		assert.Nil(t, result.Failure)
	})

	t.Run("returns failed when a provider fails and another is absent", func(t *testing.T) {
		expectedErr := errors.New("network error")

		provider1 := &mockProvider{
			resolveFunc: func(ctx context.Context, ref PluginRef) Resolution {
				return Failed(FailureUnavailable, "network", expectedErr)
			},
		}
		provider2 := &mockProvider{
			resolveFunc: func(ctx context.Context, ref PluginRef) Resolution {
				return Absent("")
			},
		}

		pm := NewProviderManager(provider1, provider2)

		result := pm.Resolve(ctx, PluginRef{ID: "test-plugin", Version: "1.0.0"})

		assert.Equal(t, OutcomeFailed, result.Outcome)
		require.NotNil(t, result.Failure)
		assert.Equal(t, FailureUnavailable, result.Failure.Kind)
		assert.ErrorIs(t, result.Failure.Err, expectedErr)
	})

	t.Run("skips expired cache entries", func(t *testing.T) {
		expiredMeta := pluginsv0alpha1.MetaSpec{
			PluginJson: pluginsv0alpha1.MetaJSONData{
				Id:   "test-plugin",
				Name: "Expired Plugin",
				Type: pluginsv0alpha1.MetaJSONDataTypeDatasource,
			},
		}
		expectedMeta := pluginsv0alpha1.MetaSpec{
			PluginJson: pluginsv0alpha1.MetaJSONData{
				Id:   "test-plugin",
				Name: "Test Plugin",
				Type: pluginsv0alpha1.MetaJSONDataTypeDatasource,
			},
		}

		callCount := 0
		provider := &mockProvider{
			resolveFunc: func(ctx context.Context, ref PluginRef) Resolution {
				callCount++
				if callCount == 1 {
					return Found(expiredMeta, time.Nanosecond)
				}
				return Found(expectedMeta, time.Hour)
			},
		}

		pm := NewProviderManager(provider)

		result1 := pm.Resolve(ctx, PluginRef{ID: "test-plugin", Version: "1.0.0"})
		require.Equal(t, OutcomeFound, result1.Outcome)
		assert.Equal(t, expiredMeta, result1.Meta)

		time.Sleep(2 * time.Nanosecond)

		result2 := pm.Resolve(ctx, PluginRef{ID: "test-plugin", Version: "1.0.0"})
		require.Equal(t, OutcomeFound, result2.Outcome)
		assert.Equal(t, expectedMeta, result2.Meta)
		assert.Equal(t, 2, callCount)
	})

	t.Run("uses first successful provider", func(t *testing.T) {
		expectedMeta1 := pluginsv0alpha1.MetaSpec{
			PluginJson: pluginsv0alpha1.MetaJSONData{
				Id:   "test-plugin",
				Name: "Provider 1 Plugin",
				Type: pluginsv0alpha1.MetaJSONDataTypeDatasource,
			},
		}
		expectedMeta2 := pluginsv0alpha1.MetaSpec{
			PluginJson: pluginsv0alpha1.MetaJSONData{
				Id:   "test-plugin",
				Name: "Provider 2 Plugin",
				Type: pluginsv0alpha1.MetaJSONDataTypeDatasource,
			},
		}

		provider1 := &mockProvider{
			resolveFunc: func(ctx context.Context, ref PluginRef) Resolution {
				return Found(expectedMeta1, time.Hour)
			},
		}
		provider2 := &mockProvider{
			resolveFunc: func(ctx context.Context, ref PluginRef) Resolution {
				return Found(expectedMeta2, time.Hour)
			},
		}

		pm := NewProviderManager(provider1, provider2)

		result := pm.Resolve(ctx, PluginRef{ID: "test-plugin", Version: "1.0.0"})
		require.Equal(t, OutcomeFound, result.Outcome)
		assert.Equal(t, expectedMeta1, result.Meta)
	})
}

func TestProviderManager_Run(t *testing.T) {
	t.Run("runs cleanup loop until context cancelled", func(t *testing.T) {
		pm := NewProviderManager(&mockProvider{})

		ctx, cancel := context.WithCancel(t.Context())

		done := make(chan error, 1)
		go func() {
			done <- pm.Run(ctx)
		}()

		time.Sleep(10 * time.Millisecond)
		cancel()

		err := <-done
		require.NoError(t, err)
	})
}

func TestProviderManager_cleanupExpired(t *testing.T) {
	t.Run("removes expired entries", func(t *testing.T) {
		validMeta := pluginsv0alpha1.MetaSpec{PluginJson: pluginsv0alpha1.MetaJSONData{Id: "valid"}}
		expiredMeta1 := pluginsv0alpha1.MetaSpec{PluginJson: pluginsv0alpha1.MetaJSONData{Id: "expired1"}}
		expiredMeta2 := pluginsv0alpha1.MetaSpec{PluginJson: pluginsv0alpha1.MetaJSONData{Id: "expired2"}}

		provider := &mockProvider{
			resolveFunc: func(ctx context.Context, ref PluginRef) Resolution {
				switch ref.ID {
				case "valid":
					return Found(validMeta, time.Hour)
				case "expired1":
					return Found(expiredMeta1, time.Nanosecond)
				case "expired2":
					return Found(expiredMeta2, time.Nanosecond)
				}
				return Absent("")
			},
		}

		pm := NewProviderManager(provider)
		ctx := t.Context()

		require.Equal(t, OutcomeFound, pm.Resolve(ctx, PluginRef{ID: "expired1", Version: "1.0.0"}).Outcome)
		require.Equal(t, OutcomeFound, pm.Resolve(ctx, PluginRef{ID: "expired2", Version: "1.0.0"}).Outcome)
		require.Equal(t, OutcomeFound, pm.Resolve(ctx, PluginRef{ID: "valid", Version: "1.0.0"}).Outcome)

		time.Sleep(2 * time.Nanosecond)

		pm.cleanupExpired()

		provider.resolveFunc = func(ctx context.Context, ref PluginRef) Resolution {
			if ref.ID == "valid" {
				return Found(validMeta, time.Hour)
			}
			return Absent("")
		}

		result := pm.Resolve(ctx, PluginRef{ID: "expired1", Version: "1.0.0"})
		assert.Equal(t, OutcomeAbsent, result.Outcome)

		result = pm.Resolve(ctx, PluginRef{ID: "valid", Version: "1.0.0"})
		require.Equal(t, OutcomeFound, result.Outcome)
		assert.Equal(t, validMeta, result.Meta)
	})

	t.Run("handles empty cache", func(t *testing.T) {
		pm := NewProviderManager(&mockProvider{})
		pm.cleanupExpired()
	})
}

func TestProviderManager_cacheKey(t *testing.T) {
	pm := NewProviderManager(&mockProvider{})

	tests := []struct {
		name     string
		ref      PluginRef
		expected string
	}{
		{
			name:     "basic key",
			ref:      PluginRef{ID: "test-plugin", Version: "1.0.0"},
			expected: "test-plugin:1.0.0",
		},
		{
			name:     "empty version",
			ref:      PluginRef{ID: "test-plugin", Version: ""},
			expected: "test-plugin:",
		},
		{
			name:     "empty plugin ID",
			ref:      PluginRef{ID: "", Version: "1.0.0"},
			expected: ":1.0.0",
		},
		{
			name:     "with parent ID",
			ref:      PluginRef{ID: "child-plugin", Version: "1.0.0", ParentID: new("parent-plugin")},
			expected: "child-plugin:1.0.0:parent-plugin",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key := pm.cacheKey(tt.ref)
			assert.Equal(t, tt.expected, key)
		})
	}
}

type mockProvider struct {
	resolveFunc func(ctx context.Context, ref PluginRef) Resolution
}

func (m *mockProvider) Name() string {
	return "mock"
}

func (m *mockProvider) Resolve(ctx context.Context, ref PluginRef) Resolution {
	if m.resolveFunc != nil {
		return m.resolveFunc(ctx, ref)
	}
	return Absent("")
}

//go:fix inline
func ptr(s string) *string {
	return new(s)
}

func TestCallerIdentity(t *testing.T) {
	t.Run("returns unknown when context has no auth info", func(t *testing.T) {
		assert.Equal(t, "unknown", callerIdentity(t.Context()))
	})

	t.Run("returns unknown when auth info has no service identity", func(t *testing.T) {
		authInfo := authn.NewAccessTokenAuthInfo(authn.Claims[authn.AccessTokenClaims]{})
		ctx := authtypes.WithAuthInfo(t.Context(), authInfo)

		assert.Equal(t, "unknown", callerIdentity(ctx))
	})

	t.Run("returns the caller's service identity", func(t *testing.T) {
		authInfo := authn.NewAccessTokenAuthInfo(authn.Claims[authn.AccessTokenClaims]{
			Rest: authn.AccessTokenClaims{ServiceIdentity: "advisor"},
		})
		ctx := authtypes.WithAuthInfo(t.Context(), authInfo)

		assert.Equal(t, "advisor", callerIdentity(ctx))
	})
}

// extraOnlyAuthInfo mimics identity types that expose a service identity but never set the innermost key.
type extraOnlyAuthInfo struct {
	authtypes.AuthInfo
	extra map[string][]string
}

func (a extraOnlyAuthInfo) GetExtra() map[string][]string { return a.extra }

func TestOriginCallerIdentity(t *testing.T) {
	t.Run("returns unknown when context has no auth info", func(t *testing.T) {
		assert.Equal(t, "unknown", originCallerIdentity(t.Context()))
	})

	t.Run("returns the innermost service identity when present", func(t *testing.T) {
		ctx := authtypes.WithAuthInfo(t.Context(), extraOnlyAuthInfo{extra: map[string][]string{
			authn.ServiceIdentityKey:          {"hosted-grafana-api"},
			authn.InnermostServiceIdentityKey: {"stack-state-service"},
		}})

		assert.Equal(t, "stack-state-service", originCallerIdentity(ctx))
		assert.Equal(t, "hosted-grafana-api", callerIdentity(ctx))
	})

	t.Run("falls back to the caller when the innermost key is not set", func(t *testing.T) {
		ctx := authtypes.WithAuthInfo(t.Context(), extraOnlyAuthInfo{extra: map[string][]string{
			authn.ServiceIdentityKey: {"stack-state-service"},
		}})

		assert.Equal(t, "stack-state-service", originCallerIdentity(ctx))
	})
}

func TestProviderManager_Resolve_RecordsFetchErrors(t *testing.T) {
	counter := func(reason string) float64 {
		return testutil.ToFloat64(metrics.MetaFetchErrorsTotal.WithLabelValues("mock", reason, "unknown"))
	}
	ref := PluginRef{ID: "test-plugin", Version: "1.0.0"}

	t.Run("counts an absent resolution by reason", func(t *testing.T) {
		pm := NewProviderManager(&mockProvider{resolveFunc: func(context.Context, PluginRef) Resolution {
			return Absent("timeout")
		}})
		before := counter("timeout")

		res := pm.Resolve(t.Context(), ref)

		assert.Equal(t, OutcomeAbsent, res.Outcome)
		assert.Equal(t, before+1, counter("timeout"))
	})

	t.Run("counts a failed resolution by reason", func(t *testing.T) {
		pm := NewProviderManager(&mockProvider{resolveFunc: func(context.Context, PluginRef) Resolution {
			return Failed(FailureInvalid, "missing_cdn_url", ErrMissingCDNURL)
		}})
		before := counter("missing_cdn_url")

		res := pm.Resolve(t.Context(), ref)

		assert.Equal(t, OutcomeFailed, res.Outcome)
		require.NotNil(t, res.Failure)
		assert.ErrorIs(t, res.Failure.Err, ErrMissingCDNURL)
		assert.Equal(t, before+1, counter("missing_cdn_url"))
	})

	t.Run("labels the failure with the origin caller", func(t *testing.T) {
		pm := NewProviderManager(&mockProvider{resolveFunc: func(context.Context, PluginRef) Resolution {
			return Failed(FailureInvalid, "missing_cdn_url", ErrMissingCDNURL)
		}})
		ctx := authtypes.WithAuthInfo(t.Context(), extraOnlyAuthInfo{extra: map[string][]string{
			authn.ServiceIdentityKey:          {"hosted-grafana-api"},
			authn.InnermostServiceIdentityKey: {"advisor.grafana.app"},
		}})
		originCounter := func() float64 {
			return testutil.ToFloat64(metrics.MetaFetchErrorsTotal.WithLabelValues("mock", "missing_cdn_url", "advisor.grafana.app"))
		}
		before := originCounter()

		res := pm.Resolve(ctx, ref)

		assert.Equal(t, OutcomeFailed, res.Outcome)
		assert.Equal(t, before+1, originCounter())
	})

	t.Run("does not count a plain miss", func(t *testing.T) {
		pm := NewProviderManager(&mockProvider{})
		before := counter("not found")

		res := pm.Resolve(t.Context(), ref)

		assert.Equal(t, OutcomeAbsent, res.Outcome)
		assert.Equal(t, before, counter("not found"))
	})
}

func TestProviderManager_Resolve_RecordsResolutions(t *testing.T) {
	resolutions := func(provider, pluginID string) float64 {
		return testutil.ToFloat64(metrics.MetaResolutionsTotal.WithLabelValues(provider, pluginID))
	}

	t.Run("counts fresh fetches and cache hits against the resolving provider", func(t *testing.T) {
		pm := NewProviderManager(
			&namedProvider{name: "first"},
			&namedProvider{name: "second", resolveFunc: func(context.Context, PluginRef) Resolution {
				return Found(pluginsv0alpha1.MetaSpec{}, time.Hour)
			}},
		)
		ref := PluginRef{ID: "resolutions-plugin", Version: "1.0.0"}

		for range 3 {
			require.Equal(t, OutcomeFound, pm.Resolve(t.Context(), ref).Outcome)
		}

		assert.Equal(t, float64(3), resolutions("second", ref.ID))
		assert.Equal(t, float64(0), resolutions("first", ref.ID))
	})

	t.Run("counts uncached results", func(t *testing.T) {
		pm := NewProviderManager(&namedProvider{name: "uncached", resolveFunc: func(context.Context, PluginRef) Resolution {
			return Found(pluginsv0alpha1.MetaSpec{}, 0)
		}})
		ref := PluginRef{ID: "uncached-plugin", Version: "1.0.0"}

		for range 2 {
			require.Equal(t, OutcomeFound, pm.Resolve(t.Context(), ref).Outcome)
		}

		assert.Equal(t, float64(2), resolutions("uncached", ref.ID))
	})
}

type namedProvider struct {
	name        string
	resolveFunc func(ctx context.Context, ref PluginRef) Resolution
}

func (p *namedProvider) Name() string { return p.name }

func (p *namedProvider) Resolve(ctx context.Context, ref PluginRef) Resolution {
	if p.resolveFunc != nil {
		return p.resolveFunc(ctx, ref)
	}
	return Absent("")
}

func TestProviderManager_Resolve_AggregatesProviderOutcomes(t *testing.T) {
	ref := PluginRef{ID: "aggregate-plugin", Version: "1.0.0"}
	unavailable := Failed(FailureUnavailable, "503", errors.New("upstream down"))
	invalid := Failed(FailureInvalid, "conversion", errors.New("bad manifest"))
	found := func(context.Context, PluginRef) Resolution {
		return Found(pluginsv0alpha1.MetaSpec{PluginJson: pluginsv0alpha1.MetaJSONData{Id: ref.ID}}, time.Hour)
	}
	returns := func(res Resolution) func(context.Context, PluginRef) Resolution {
		return func(context.Context, PluginRef) Resolution { return res }
	}

	tests := []struct {
		name         string
		providers    []Provider
		wantOutcome  Outcome
		wantKind     FailureKind
		wantProvider string
	}{
		{
			name:        "every provider absent is absent",
			providers:   []Provider{&mockProvider{}, &mockProvider{}},
			wantOutcome: OutcomeAbsent,
		},
		{
			name:         "a failure before an absence is not reported as absent",
			providers:    []Provider{&namedProvider{name: "a", resolveFunc: returns(unavailable)}, &mockProvider{}},
			wantOutcome:  OutcomeFailed,
			wantKind:     FailureUnavailable,
			wantProvider: "a",
		},
		{
			name:         "a failure after an absence is not reported as absent",
			providers:    []Provider{&mockProvider{}, &namedProvider{name: "b", resolveFunc: returns(unavailable)}},
			wantOutcome:  OutcomeFailed,
			wantKind:     FailureUnavailable,
			wantProvider: "b",
		},
		{
			name:         "invalid metadata keeps its kind",
			providers:    []Provider{&mockProvider{}, &namedProvider{name: "b", resolveFunc: returns(invalid)}},
			wantOutcome:  OutcomeFailed,
			wantKind:     FailureInvalid,
			wantProvider: "b",
		},
		{
			name: "the last failure wins",
			providers: []Provider{
				&namedProvider{name: "a", resolveFunc: returns(unavailable)},
				&namedProvider{name: "b", resolveFunc: returns(invalid)},
			},
			wantOutcome:  OutcomeFailed,
			wantKind:     FailureInvalid,
			wantProvider: "b",
		},
		{
			name:         "a later provider can still resolve after an earlier failure",
			providers:    []Provider{&mockProvider{resolveFunc: returns(unavailable)}, &namedProvider{name: "b", resolveFunc: found}},
			wantOutcome:  OutcomeFound,
			wantProvider: "b",
		},
		{
			name:         "a zero outcome is converted to a failure",
			providers:    []Provider{&namedProvider{name: "a", resolveFunc: returns(Resolution{})}},
			wantOutcome:  OutcomeFailed,
			wantKind:     FailureUnavailable,
			wantProvider: "a",
		},
		{
			name:         "a failed outcome without a failure is converted to a failure",
			providers:    []Provider{&namedProvider{name: "a", resolveFunc: returns(Resolution{Outcome: OutcomeFailed})}},
			wantOutcome:  OutcomeFailed,
			wantKind:     FailureUnavailable,
			wantProvider: "a",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := NewProviderManager(tt.providers...).Resolve(t.Context(), ref)

			require.Equal(t, tt.wantOutcome, res.Outcome)
			assert.Equal(t, tt.wantProvider, res.Provider)
			switch tt.wantOutcome {
			case OutcomeFound:
				assert.Equal(t, ref.ID, res.Meta.PluginJson.Id)
				assert.Nil(t, res.Failure)
			case OutcomeFailed:
				require.NotNil(t, res.Failure)
				assert.Equal(t, tt.wantKind, res.Failure.Kind)
			default:
				assert.Nil(t, res.Failure)
			}
		})
	}

	t.Run("invalid resolutions are reported as invalid_resolution", func(t *testing.T) {
		res := NewProviderManager(&mockProvider{resolveFunc: returns(Resolution{})}).Resolve(t.Context(), ref)

		assert.Equal(t, "invalid_resolution", res.Reason)
	})

	t.Run("failures are not cached", func(t *testing.T) {
		calls := 0
		provider := &mockProvider{resolveFunc: func(ctx context.Context, r PluginRef) Resolution {
			calls++
			if calls == 1 {
				return unavailable
			}
			return found(ctx, r)
		}}
		pm := NewProviderManager(provider)

		require.Equal(t, OutcomeFailed, pm.Resolve(t.Context(), ref).Outcome)

		res := pm.Resolve(t.Context(), ref)
		require.Equal(t, OutcomeFound, res.Outcome)
		assert.Equal(t, ref.ID, res.Meta.PluginJson.Id)
	})
}

func TestProviderManager_ResolveVisible(t *testing.T) {
	alpha := pluginsv0alpha1.MetaJSONDataStateAlpha
	stable := pluginsv0alpha1.MetaJSONDataStateStable
	ref := PluginRef{ID: "visible-plugin", Version: "1.0.0"}
	metaWithState := func(state *pluginsv0alpha1.MetaJSONDataState) pluginsv0alpha1.MetaSpec {
		return pluginsv0alpha1.MetaSpec{PluginJson: pluginsv0alpha1.MetaJSONData{Id: ref.ID, State: state}}
	}
	newManager := func(meta pluginsv0alpha1.MetaSpec) *ProviderManager {
		return NewProviderManager(&namedProvider{name: "visible", resolveFunc: func(context.Context, PluginRef) Resolution {
			return Found(meta, time.Hour)
		}})
	}

	t.Run("hides alpha plugins but Resolve still returns them", func(t *testing.T) {
		meta := metaWithState(&alpha)
		pm := newManager(meta)

		visible := pm.ResolveVisible(t.Context(), ref)
		assert.Equal(t, OutcomeHidden, visible.Outcome)
		assert.Equal(t, "visible", visible.Provider)
		assert.Equal(t, pluginsv0alpha1.MetaSpec{}, visible.Meta)
		assert.Nil(t, visible.Failure)

		res := pm.Resolve(t.Context(), ref)
		require.Equal(t, OutcomeFound, res.Outcome)
		assert.Equal(t, meta, res.Meta)
	})

	t.Run("passes through plugins that are not alpha", func(t *testing.T) {
		tests := []struct {
			name  string
			state *pluginsv0alpha1.MetaJSONDataState
		}{
			{name: "stable", state: &stable},
			{name: "no state", state: nil},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				meta := metaWithState(tt.state)

				res := newManager(meta).ResolveVisible(t.Context(), ref)

				require.Equal(t, OutcomeFound, res.Outcome)
				assert.Equal(t, "visible", res.Provider)
				assert.Equal(t, meta, res.Meta)
				assert.Equal(t, time.Hour, res.TTL)
			})
		}
	})

	t.Run("passes through absent and failed resolutions", func(t *testing.T) {
		assert.Equal(t, OutcomeAbsent, NewProviderManager(&mockProvider{}).ResolveVisible(t.Context(), ref).Outcome)

		failing := NewProviderManager(&mockProvider{resolveFunc: func(context.Context, PluginRef) Resolution {
			return Failed(FailureUnavailable, "", errors.New("down"))
		}})
		assert.Equal(t, OutcomeFailed, failing.ResolveVisible(t.Context(), ref).Outcome)
	})
}
