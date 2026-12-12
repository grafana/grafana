package featuremgmt

import (
	"fmt"

	"github.com/grafana/grafana/pkg/infra/features"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
)

// InitOpenFeatureWithCfg initializes OpenFeature from setting.Cfg.
// This is the main entry point for Grafana production code to initialize OpenFeature.
func InitOpenFeatureWithCfg(cfg *setting.Cfg) error {
	contextAttrs := buildContextAttrs(cfg)

	var (
		provider openfeature.FeatureProvider
		err      error
	)
	switch cfg.OpenFeature.ProviderType {
	case features.FeaturesServiceProviderType, features.OFREPProviderType: //nolint:staticcheck // MTFF is deprecated, removal pending
		provider, err = createRemoteProvider(cfg)
	default: // Static provider
		provider, err = newStaticProviderFromCfg(cfg)
	}
	if err != nil {
		return err
	}

	if err := openfeature.SetProviderAndWait(provider); err != nil {
		return fmt.Errorf("failed to set feature provider: %w", err)
	}

	openfeature.SetEvaluationContext(
		openfeature.NewEvaluationContext(cfg.OpenFeature.TargetingKey, contextAttrs),
	)
	return nil
}

// CreateStaticProviderWithStandardFlags creates a static provider with both
// Grafana's standard flags and user-provided flags merged together.
// This is useful for tests and internal Grafana code that needs static providers.
func CreateStaticProviderWithStandardFlags(userFlags map[string]memprovider.InMemoryFlag) (openfeature.FeatureProvider, error) {
	return newStaticProvider(userFlags, standardFeatureFlags)
}

// buildContextAttrs extracts context attributes from Grafana configuration.
func buildContextAttrs(cfg *setting.Cfg) map[string]any {
	contextAttrs := make(map[string]any)
	for k, v := range cfg.OpenFeature.ContextAttrs {
		contextAttrs[k] = v
	}
	return contextAttrs
}

// createRemoteProvider creates a remote OpenFeature provider (OFREP or FeaturesService).
func createRemoteProvider(cfg *setting.Cfg) (openfeature.FeatureProvider, error) {
	// Build authentication config if needed
	var authConfig *features.TokenExchangeConfig                              //nolint:staticcheck // MTFF is deprecated, removal pending
	if cfg.OpenFeature.ProviderType == features.FeaturesServiceProviderType { //nolint:staticcheck // MTFF is deprecated, removal pending
		tokenExchanger, namespace, err := setupTokenExchange(cfg)
		if err != nil {
			return nil, fmt.Errorf("failed to setup token exchange: %w", err)
		}

		authConfig = &features.TokenExchangeConfig{ //nolint:staticcheck // MTFF is deprecated, removal pending
			TokenExchanger: tokenExchanger,
			Namespace:      namespace,
			Audiences:      []string{features.FeaturesProviderAudience}, //nolint:staticcheck // MTFF is deprecated, removal pending
		}
	}

	userAgent := "grafana"
	if cfg.StackID != "" {
		userAgent = fmt.Sprintf("grafana ns/stacks-%s", cfg.StackID)
	}

	// Create HTTP client
	httpcli, err := features.CreateHTTPClientForProvider(
		cfg.OpenFeature.ProviderType,
		authConfig,
		features.HTTPClientOptions{
			InsecureSkipVerify: true,
			CacheTTL:           cfg.OpenFeature.CacheTTL,
			UserAgent:          userAgent,
		},
	)
	if err != nil {
		return nil, err
	}

	// Both FeaturesServiceProviderType and OFREPProviderType use the OFREP provider.
	// We previously used the go-feature-flag SDK provider for FeaturesServiceProviderType,
	// but go-feature-flag's relay proxy implements OFREP.
	return features.NewOFREPProvider(cfg.OpenFeature.URL.String(), httpcli)
}
