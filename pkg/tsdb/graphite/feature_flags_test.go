package graphite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/httpclient"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/grafana/grafana-plugin-sdk-go/config"
	"github.com/open-feature/go-sdk/openfeature"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
)

type fakeFlags struct {
	mu      sync.Mutex
	value   bool
	err     error
	calls   int
	flag    string
	evalCtx openfeature.EvaluationContext
}

func (f *fakeFlags) BooleanValue(_ context.Context, flag string, _ bool, evalCtx openfeature.EvaluationContext, _ ...openfeature.Option) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.flag = flag
	f.evalCtx = evalCtx
	return f.value, f.err
}

func withOpenFeatureConfig(ctx context.Context, providerType, url, contextJSON string) context.Context {
	return config.WithGrafanaConfig(ctx, config.NewGrafanaCfg(map[string]string{
		config.OpenFeatureProviderURL:  url,
		config.OpenFeatureProviderType: providerType,
		config.OpenFeatureContext:      contextJSON,
	}))
}

type fakeOFREP struct {
	url      string
	mu       sync.Mutex
	status   int
	value    bool
	hold     chan struct{}
	contexts []map[string]any
}

func (f *fakeOFREP) set(status int, value bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status, f.value = status, value
}

func (f *fakeOFREP) requests() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.contexts)
}

func (f *fakeOFREP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Context map[string]any `json:"context"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.mu.Lock()
	f.contexts = append(f.contexts, body.Context)
	status, value, hold := f.status, f.value, f.hold
	f.mu.Unlock()
	if hold != nil {
		<-hold
	}
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `{"key":%q,"value":%t,"reason":"TARGETING_MATCH","variant":"v"}`, flagStreamingRenderDecoder, value)
}

func (f *fakeOFREP) holdResponses(t *testing.T) (release func()) {
	t.Helper()
	hold := make(chan struct{})
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hold = hold
	release = sync.OnceFunc(func() { close(hold) })
	t.Cleanup(release)
	return release
}

func ofrepHost(t *testing.T) (*fakeOFREP, context.Context) {
	t.Helper()
	host := &fakeOFREP{status: http.StatusOK, value: true}
	mux := http.NewServeMux()
	mux.Handle("POST /ofrep/v1/evaluate/flags/"+flagStreamingRenderDecoder, host)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	host.url = server.URL
	return host, withOpenFeatureConfig(t.Context(), "ofrep", server.URL, `{"slug":"mystack"}`)
}

func expireAnswers(f *ofrepFlags) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, a := range f.answers {
		a.expires = time.Time{}
		f.answers[k] = a
	}
}

func ageAnswers(f *ofrepFlags, d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, a := range f.answers {
		a.expires, a.staleUntil = a.expires.Add(-d), a.staleUntil.Add(-d)
		f.answers[k] = a
	}
}

func TestStreamingRenderDecoderEnabled(t *testing.T) {
	ctx := t.Context()
	pluginCtx := backend.PluginContext{Namespace: "stacks-1"}

	t.Run("off with the default client and no provider", func(t *testing.T) {
		s := &Service{}
		assert.False(t, s.streamingRenderDecoderEnabled(ctx, pluginCtx))
	})

	t.Run("off when the flag is false", func(t *testing.T) {
		flags := &fakeFlags{}
		s := &Service{flags: flags}
		assert.False(t, s.streamingRenderDecoderEnabled(ctx, pluginCtx))
		assert.Equal(t, "graphite.streaming-render-decoder", flags.flag)
	})

	t.Run("on when the flag is true", func(t *testing.T) {
		s := &Service{flags: &fakeFlags{value: true}}
		assert.True(t, s.streamingRenderDecoderEnabled(ctx, pluginCtx))
	})

	t.Run("off when evaluation fails", func(t *testing.T) {
		s := &Service{flags: &fakeFlags{value: true, err: errors.New("provider not ready")}}
		assert.False(t, s.streamingRenderDecoderEnabled(ctx, pluginCtx))
	})

	for _, providerType := range []string{"features-service", "static"} {
		t.Run(providerType+" host: the process's provider targets the namespace with the host context attributes", func(t *testing.T) {
			flags := &fakeFlags{value: true}
			s := &Service{flags: flags}
			assert.True(t, s.streamingRenderDecoderEnabled(withOpenFeatureConfig(ctx, providerType, "http://flags.invalid", `{"slug":"mystack","stackId":"1"}`), pluginCtx))
			assert.Equal(t, "stacks-1", flags.evalCtx.TargetingKey())
			assert.Equal(t, map[string]any{"namespace": "stacks-1", "slug": "mystack", "stackId": "1"}, flags.evalCtx.Attributes())
		})
	}

	t.Run("falls back to the host namespace attribute", func(t *testing.T) {
		flags := &fakeFlags{value: true}
		s := &Service{flags: flags}
		assert.True(t, s.streamingRenderDecoderEnabled(withOpenFeatureConfig(ctx, "features-service", "http://flags.invalid", `{"namespace":"stacks-2"}`), backend.PluginContext{}))
		assert.Equal(t, "stacks-2", flags.evalCtx.TargetingKey())
		assert.Equal(t, map[string]any{"namespace": "stacks-2"}, flags.evalCtx.Attributes())
	})

	t.Run("the host namespace attribute wins over the plugin namespace", func(t *testing.T) {
		flags := &fakeFlags{value: true}
		s := &Service{flags: flags}
		assert.True(t, s.streamingRenderDecoderEnabled(withOpenFeatureConfig(ctx, "features-service", "http://flags.invalid", `{"namespace":"stacks-9"}`), pluginCtx))
		assert.Equal(t, "stacks-1", flags.evalCtx.TargetingKey())
		assert.Equal(t, map[string]any{"namespace": "stacks-9"}, flags.evalCtx.Attributes())
	})

	t.Run("sets the namespace attribute when discovery is not configured", func(t *testing.T) {
		flags := &fakeFlags{value: true}
		s := &Service{flags: flags}
		assert.True(t, s.streamingRenderDecoderEnabled(ctx, pluginCtx))
		assert.Equal(t, "stacks-1", flags.evalCtx.TargetingKey())
		assert.Equal(t, map[string]any{"namespace": "stacks-1"}, flags.evalCtx.Attributes())
	})

	t.Run("sets no namespace attribute without a namespace", func(t *testing.T) {
		flags := &fakeFlags{value: true}
		s := &Service{flags: flags}
		assert.True(t, s.streamingRenderDecoderEnabled(ctx, backend.PluginContext{}))
		assert.Empty(t, flags.evalCtx.TargetingKey())
		assert.Empty(t, flags.evalCtx.Attributes())
	})

	t.Run("off when host discovery is malformed", func(t *testing.T) {
		flags := &fakeFlags{value: true}
		s := &Service{flags: flags}
		assert.False(t, s.streamingRenderDecoderEnabled(withOpenFeatureConfig(ctx, "ofrep", "http://flags.invalid", `not json`), pluginCtx))
	})
}

func TestStreamingRenderDecoderEnabledOverOFREP(t *testing.T) {
	pluginCtx := backend.PluginContext{Namespace: "stacks-1"}
	service := func() *Service {
		return &Service{logger: log.NewNullLogger(), flags: &fakeFlags{}, ofrep: newOFREPFlags()}
	}
	enabledAfterRefresh := func(ctx context.Context, s *Service, pluginCtx backend.PluginContext) bool {
		s.streamingRenderDecoderEnabled(ctx, pluginCtx)
		s.ofrep.refreshes.Wait()
		return s.streamingRenderDecoderEnabled(ctx, pluginCtx)
	}

	t.Run("off before the first answer, then evaluates against the host endpoint once per TTL", func(t *testing.T) {
		host, ctx := ofrepHost(t)
		s := service()
		assert.False(t, s.streamingRenderDecoderEnabled(ctx, pluginCtx))
		s.ofrep.refreshes.Wait()
		assert.True(t, s.streamingRenderDecoderEnabled(ctx, pluginCtx))
		assert.True(t, s.streamingRenderDecoderEnabled(ctx, pluginCtx))
		assert.Equal(t, []map[string]any{{"targetingKey": "stacks-1", "namespace": "stacks-1", "slug": "mystack"}}, host.requests())
		assert.Zero(t, s.flags.(*fakeFlags).calls)
	})

	t.Run("off while the first request waits", func(t *testing.T) {
		host, ctx := ofrepHost(t)
		s := service()
		release := host.holdResponses(t)
		assert.False(t, s.streamingRenderDecoderEnabled(ctx, pluginCtx))
		assert.False(t, s.streamingRenderDecoderEnabled(ctx, pluginCtx))
		release()
		s.ofrep.refreshes.Wait()
		assert.True(t, s.streamingRenderDecoderEnabled(ctx, pluginCtx))
		assert.Len(t, host.requests(), 1)
	})

	t.Run("caches per targeting key", func(t *testing.T) {
		host, ctx := ofrepHost(t)
		s := service()
		enabledAfterRefresh(ctx, s, pluginCtx)
		enabledAfterRefresh(ctx, s, backend.PluginContext{Namespace: "stacks-2"})
		assert.Len(t, host.requests(), 2)
	})

	t.Run("off when the host serves false", func(t *testing.T) {
		host, ctx := ofrepHost(t)
		host.set(http.StatusOK, false)
		assert.False(t, enabledAfterRefresh(ctx, service(), pluginCtx))
	})

	t.Run("off when the first request fails", func(t *testing.T) {
		host, ctx := ofrepHost(t)
		host.set(http.StatusInternalServerError, true)
		assert.False(t, enabledAfterRefresh(ctx, service(), pluginCtx))
	})

	t.Run("off when a refresh finds the flag deleted", func(t *testing.T) {
		host, ctx := ofrepHost(t)
		s := service()
		require.True(t, enabledAfterRefresh(ctx, s, pluginCtx))
		expireAnswers(s.ofrep)
		host.set(http.StatusNotFound, true)
		assert.False(t, enabledAfterRefresh(ctx, s, pluginCtx))
		assert.Len(t, host.requests(), 2)
	})

	t.Run("a GENERAL failure keeps the last answer until ofrepMaxStale past its expiry", func(t *testing.T) {
		host, ctx := ofrepHost(t)
		s := service()
		require.True(t, enabledAfterRefresh(ctx, s, pluginCtx))
		host.set(http.StatusInternalServerError, true)
		ageAnswers(s.ofrep, ofrepDefaultCacheTTL)
		assert.True(t, enabledAfterRefresh(ctx, s, pluginCtx))
		ageAnswers(s.ofrep, ofrepMaxFailureTTL)
		assert.True(t, enabledAfterRefresh(ctx, s, pluginCtx))
		ageAnswers(s.ofrep, ofrepMaxStale)
		assert.False(t, enabledAfterRefresh(ctx, s, pluginCtx))
		assert.Len(t, host.requests(), 4)
	})

	t.Run("a kept answer expires no later than its stale limit", func(t *testing.T) {
		host, ctx := ofrepHost(t)
		s := service()
		require.True(t, enabledAfterRefresh(ctx, s, pluginCtx))
		host.set(http.StatusInternalServerError, true)
		ageAnswers(s.ofrep, ofrepDefaultCacheTTL+ofrepMaxStale-30*time.Second)
		assert.True(t, enabledAfterRefresh(ctx, s, pluginCtx))
		a := s.ofrep.answers[flagStreamingRenderDecoder+"|"+host.url+"|stacks-1"]
		assert.Equal(t, a.staleUntil, a.expires)
	})

	t.Run("a success after a stale period starts a new stale limit", func(t *testing.T) {
		host, ctx := ofrepHost(t)
		s := service()
		require.True(t, enabledAfterRefresh(ctx, s, pluginCtx))
		host.set(http.StatusInternalServerError, true)
		ageAnswers(s.ofrep, ofrepDefaultCacheTTL)
		require.True(t, enabledAfterRefresh(ctx, s, pluginCtx))
		host.set(http.StatusOK, true)
		ageAnswers(s.ofrep, 5*time.Minute)
		require.True(t, enabledAfterRefresh(ctx, s, pluginCtx))
		host.set(http.StatusInternalServerError, true)
		ageAnswers(s.ofrep, 9*time.Minute)
		assert.True(t, enabledAfterRefresh(ctx, s, pluginCtx))
	})

	t.Run("serves the expired answer while one refresh waits", func(t *testing.T) {
		host, ctx := ofrepHost(t)
		s := service()
		require.True(t, enabledAfterRefresh(ctx, s, pluginCtx))
		expireAnswers(s.ofrep)
		release := host.holdResponses(t)
		assert.True(t, s.streamingRenderDecoderEnabled(ctx, pluginCtx))
		assert.True(t, s.streamingRenderDecoderEnabled(ctx, pluginCtx))
		release()
		s.ofrep.refreshes.Wait()
		assert.Len(t, host.requests(), 2)
	})

	t.Run("off past the stale limit while a refresh waits", func(t *testing.T) {
		host, ctx := ofrepHost(t)
		s := service()
		require.True(t, enabledAfterRefresh(ctx, s, pluginCtx))
		ageAnswers(s.ofrep, ofrepDefaultCacheTTL+ofrepMaxStale+time.Second)
		release := host.holdResponses(t)
		assert.False(t, s.streamingRenderDecoderEnabled(ctx, pluginCtx))
		assert.False(t, s.streamingRenderDecoderEnabled(ctx, pluginCtx))
		release()
		s.ofrep.refreshes.Wait()
		assert.True(t, s.streamingRenderDecoderEnabled(ctx, pluginCtx))
		assert.Len(t, host.requests(), 2)
	})

	t.Run("a cancelled caller still caches the answer", func(t *testing.T) {
		host, ctx := ofrepHost(t)
		s := service()
		cancelled, cancel := context.WithCancelCause(ctx)
		cancel(errors.New("query cancelled"))
		assert.False(t, s.streamingRenderDecoderEnabled(cancelled, pluginCtx))
		s.ofrep.refreshes.Wait()
		assert.True(t, s.streamingRenderDecoderEnabled(ctx, pluginCtx))
		assert.Len(t, host.requests(), 1)
	})

	expiry := []struct {
		name     string
		answered bool
		status   int
		want     bool
		wantMin  time.Duration
		wantMax  time.Duration
	}{
		{"an answer lasts the host TTL", false, http.StatusOK, true, 4 * time.Minute, 5 * time.Minute},
		{"a failed first request retries within a minute of a longer host TTL", false, http.StatusInternalServerError, false, 0, time.Minute},
		{"a GENERAL failure keeps the last answer and retries within a minute", true, http.StatusInternalServerError, true, 0, time.Minute},
	}
	for _, tt := range expiry {
		t.Run(tt.name, func(t *testing.T) {
			host, _ := ofrepHost(t)
			ctx := config.WithGrafanaConfig(t.Context(), config.NewGrafanaCfg(map[string]string{
				config.OpenFeatureProviderURL:  host.url,
				config.OpenFeatureProviderType: "ofrep",
				config.OpenFeatureCacheTTL:     "300",
			}))
			s := service()
			if tt.answered {
				require.True(t, enabledAfterRefresh(ctx, s, pluginCtx))
				expireAnswers(s.ofrep)
			}
			host.set(tt.status, true)
			assert.Equal(t, tt.want, enabledAfterRefresh(ctx, s, pluginCtx))
			ttl := time.Until(s.ofrep.answers[flagStreamingRenderDecoder+"|"+host.url+"|stacks-1"].expires)
			assert.Greater(t, ttl, tt.wantMin)
			assert.LessOrEqual(t, ttl, tt.wantMax)
		})
	}
}

func TestProvideServiceSharesTheFlagCache(t *testing.T) {
	tracer := noop.NewTracerProvider().Tracer("graphite-tests")
	first := ProvideService(httpclient.NewProvider(), tracer)
	second := ProvideService(httpclient.NewProvider(), tracer)
	assert.Same(t, processFlags, first.ofrep)
	assert.Same(t, processFlags, second.ofrep)
}

func TestRunQueryStreamingRenderDecoderFlag(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"target":"a","datapoints":[[+Inf,1609459200]]}]`))
	}))
	t.Cleanup(server.Close)

	query := func(refID string) backend.DataQuery {
		return backend.DataQuery{
			RefID:         refID,
			TimeRange:     backend.TimeRange{From: time.Unix(1609459200, 0), To: time.Unix(1609459260, 0)},
			MaxDataPoints: 100,
			JSON:          []byte(`{"target":"a"}`),
		}
	}
	run := func(t *testing.T, flags *fakeFlags) *backend.QueryDataResponse {
		t.Helper()
		s := &Service{logger: log.NewNullLogger(), flags: flags}
		req := &backend.QueryDataRequest{
			PluginContext: backend.PluginContext{Namespace: "stacks-1"},
			Queries:       []backend.DataQuery{query("A"), query("B")},
		}
		res, err := s.RunQuery(t.Context(), req, &datasourceInfo{URL: server.URL, HTTPClient: &http.Client{}})
		require.NoError(t, err)
		return res
	}

	t.Run("flag off keeps the buffered decoder", func(t *testing.T) {
		res := run(t, &fakeFlags{})
		require.Len(t, res.Responses, 1)
		for _, r := range res.Responses {
			require.Error(t, r.Error)
		}
	})

	t.Run("flag on uses the streaming decoder and evaluates once", func(t *testing.T) {
		flags := &fakeFlags{value: true}
		res := run(t, flags)
		assert.Equal(t, 1, flags.calls)
		require.Len(t, res.Responses, 2)
		for _, refID := range []string{"A", "B"} {
			r := res.Responses[refID]
			require.NoError(t, r.Error)
			require.Len(t, r.Frames, 1)
			v := r.Frames[0].Fields[1].At(0).(*float64)
			require.NotNil(t, v)
			assert.True(t, math.IsInf(*v, 1))
		}
	})
}
