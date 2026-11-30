package graphite

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"sync"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/grafana/grafana-plugin-sdk-go/config"
	"github.com/open-feature/go-sdk-contrib/providers/ofrep"
	"github.com/open-feature/go-sdk/openfeature"
)

const flagStreamingRenderDecoder = "graphite.streaming-render-decoder"

const (
	ofrepRequestTimeout  = 5 * time.Second
	ofrepDefaultCacheTTL = time.Minute
)

// booleanFlagEvaluator evaluates boolean feature flags, as *openfeature.Client does.
type booleanFlagEvaluator interface {
	BooleanValue(ctx context.Context, flag string, defaultValue bool, evalCtx openfeature.EvaluationContext, options ...openfeature.Option) (bool, error)
}

// streamingRenderDecoderEnabled evaluates flagStreamingRenderDecoder for the
// request's namespace. Any discovery or evaluation error turns it off.
func (s *Service) streamingRenderDecoderEnabled(ctx context.Context, pluginCtx backend.PluginContext) bool {
	of, err := config.GrafanaConfigFromContext(ctx).OpenFeature()
	if err != nil && !errors.Is(err, config.ErrOpenFeatureNotConfigured) {
		return false
	}
	evalCtx := flagEvaluationContext(pluginCtx, of.ContextAttrs)
	// Plugins can call only an OFREP host endpoint without credentials. Other hosts
	// answer through the process's own provider, a no-op in a standalone plugin.
	if of.ProviderType == "ofrep" {
		return s.ofrep.isEnabled(ctx, s.logger, of, flagStreamingRenderDecoder, evalCtx)
	}
	flags := s.flags
	if flags == nil {
		flags = openfeature.NewDefaultClient()
	}
	enabled, err := flags.BooleanValue(ctx, flagStreamingRenderDecoder, false, evalCtx)
	return err == nil && enabled
}

// flagEvaluationContext sets the plugin namespace as the targeting key and the namespace
// attribute, then adds the host's OpenFeature context attributes, which win on a name clash.
func flagEvaluationContext(pluginCtx backend.PluginContext, hostAttrs map[string]string) openfeature.EvaluationContext {
	namespace := cmp.Or(pluginCtx.Namespace, hostAttrs["namespace"])
	attrs := make(map[string]any, len(hostAttrs)+1)
	if namespace != "" {
		attrs["namespace"] = namespace
	}
	for k, v := range hostAttrs {
		attrs[k] = v
	}
	return openfeature.NewEvaluationContext(namespace, attrs)
}

// ofrepFlags caches answers from the host's OFREP endpoint for the host's TTL and refreshes them in
// the background, so queries never wait. The answer is false before the first request and after a failed one.
type ofrepFlags struct {
	mu         sync.Mutex
	providers  map[string]*ofrep.Provider
	answers    map[string]ofrepAnswer
	refreshing map[string]bool
	refreshes  sync.WaitGroup
}

type ofrepAnswer struct {
	enabled bool
	expires time.Time
}

func newOFREPFlags() *ofrepFlags {
	return &ofrepFlags{providers: map[string]*ofrep.Provider{}, answers: map[string]ofrepAnswer{}, refreshing: map[string]bool{}}
}

func (f *ofrepFlags) isEnabled(ctx context.Context, logger log.Logger, of config.OpenFeatureConfig, flag string, evalCtx openfeature.EvaluationContext) bool {
	key := flag + "|" + of.URL + "|" + evalCtx.TargetingKey()
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.answers[key]
	if (!ok || !time.Now().Before(a.expires)) && !f.refreshing[key] {
		f.refreshing[key] = true
		// The refresh outlives the query that starts it.
		refreshCtx := context.WithoutCancel(ctx)
		f.refreshes.Go(func() { f.refresh(refreshCtx, logger, of, flag, evalCtx, key) })
	}
	return a.enabled
}

func (f *ofrepFlags) refresh(ctx context.Context, logger log.Logger, of config.OpenFeatureConfig, flag string, evalCtx openfeature.EvaluationContext, key string) {
	flat := openfeature.FlattenedContext{openfeature.TargetingKey: evalCtx.TargetingKey()}
	maps.Copy(flat, evalCtx.Attributes())
	detail := f.provider(of.URL).BooleanEvaluation(ctx, flag, false, flat)
	failed := detail.Reason == openfeature.ErrorReason
	if failed {
		logger.Warn("Feature flag evaluation failed", "flag", flag, "error", detail.ResolutionError.Error())
	}
	a := ofrepAnswer{enabled: !failed && detail.Value, expires: time.Now().Add(cmp.Or(of.CacheTTL, ofrepDefaultCacheTTL))}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers[key] = a
	delete(f.refreshing, key)
}

func (f *ofrepFlags) provider(url string) *ofrep.Provider {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.providers[url]
	if !ok {
		p = ofrep.NewProvider(url, ofrep.WithTimeout(ofrepRequestTimeout))
		f.providers[url] = p
	}
	return p
}
