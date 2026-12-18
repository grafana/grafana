package pluginscdn

import (
	"strings"
	"testing"

	"github.com/grafana/grafana/pkg/plugins/config"
	"github.com/stretchr/testify/require"
)

func TestService(t *testing.T) {
	svc := ProvideService(&config.PluginManagementCfg{
		PluginsCDNURLTemplate: "https://cdn.example.com",
		PluginSettings: map[string]map[string]string{
			"one": {"cdn": "true"},
			"two": {},
		},
	})

	t.Run("IsCDNPlugin", func(t *testing.T) {
		require.True(t, svc.PluginSupported("one"))
		require.False(t, svc.PluginSupported("two"))
		require.False(t, svc.PluginSupported("unknown"))
	})

	t.Run("AssetURL", func(t *testing.T) {
		svc := ProvideService(&config.PluginManagementCfg{
			PluginsCDNURLTemplate: "https://cdn.example.com",
			PluginSettings: map[string]map[string]string{
				"public-panel":  {"cdn": "true"},
				"private-panel": {"cdn": "true", "cdn_token": "hg-1.1767225600.abc123"},
			},
		})

		u, err := svc.AssetURL("public-panel", "1.0.0", "module.js")
		require.NoError(t, err)
		require.Equal(t, "https://cdn.example.com/public-panel/1.0.0/public/plugins/public-panel/module.js", u)

		u, err = svc.AssetURL("private-panel", "1.2.3-sec.10+dabeef", "module.js")
		require.NoError(t, err)
		require.Equal(t, "https://cdn.example.com/_s/hg-1.1767225600.abc123/private-panel/1.2.3-sec.10+dabeef/public/plugins/private-panel/module.js", u)

		// The CDN base URL is unchanged, so the frontend still recognizes tokenized URLs as CDN hosted.
		base, err := svc.BaseURL()
		require.NoError(t, err)
		require.True(t, strings.HasPrefix(u, base))
	})

	t.Run("CDNBaseURL", func(t *testing.T) {
		for _, c := range []struct {
			name       string
			cfgURL     string
			expBaseURL string
		}{
			{
				name:       "valid",
				cfgURL:     "https://grafana-assets.grafana.net/plugin-cdn-test/plugin-cdn",
				expBaseURL: "https://grafana-assets.grafana.net/plugin-cdn-test/plugin-cdn",
			},
			{
				name:       "empty",
				cfgURL:     "",
				expBaseURL: "",
			},
		} {
			t.Run(c.name, func(t *testing.T) {
				u, err := ProvideService(&config.PluginManagementCfg{PluginsCDNURLTemplate: c.cfgURL}).BaseURL()
				require.NoError(t, err)
				require.Equal(t, c.expBaseURL, u)
			})
		}
	})
}
