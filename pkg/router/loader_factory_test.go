package router

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
)

// ProvideRoutesLoader never loads the cloud sources, which only the
// enterprise cloud loader reads, in middleware mode or not.
func TestProvideRoutesLoader_NeverLoadsCloudSources(t *testing.T) {
	for name, features := range map[string]featuremgmt.FeatureToggles{
		"grafana":    featuremgmt.WithFeatures(),
		"middleware": featuremgmt.WithFeatures(featuremgmt.FlagGrafanaUseRouterMiddleware), //nolint:staticcheck
	} {
		for key, value := range map[string]string{
			"st_discovery_url": "https://discovery.example.com",
			"plugins_url":      "https://plugins.invalid/plugins",
			"core_url":         "https://core.invalid/plugins",
		} {
			t.Run(name+"/"+key, func(t *testing.T) {
				cfg := setting.NewCfg()
				cfg.Raw.Section("cloud_router").Key(key).SetValue(value)
				deps := PluginLoaderDependencies{PluginDependencies: PluginDependencies{Features: features}}
				loader, err := ProvideRoutesLoader(t.Context(), cfg, deps, nil, nil)
				require.NoError(t, err)
				require.IsType(t, noRoutesLoader{}, loader)
			})
		}
	}
}
