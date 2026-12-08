package frontendsettings

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/api/dtos"
	"github.com/grafana/grafana/pkg/plugins/config"
	"github.com/grafana/grafana/pkg/plugins/pluginscdn"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/licensing"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
)

func newTestReqContext() *contextmodel.ReqContext {
	return &contextmodel.ReqContext{
		SignedInUser: &user.SignedInUser{},
	}
}

func TestGetBaseFrontendSettings(t *testing.T) {
	t.Run("returns settings without error for a default config", func(t *testing.T) {
		cfg := setting.NewCfg()
		license := &licensing.OSSLicensingService{Cfg: cfg}

		settings, err := GetBaseFrontendSettings(newTestReqContext(), cfg, license, nil)
		require.NoError(t, err)
		require.NotNil(t, settings)

		// Maps should be initialised so callers can safely populate them.
		assert.NotNil(t, settings.Datasources)
		assert.NotNil(t, settings.Panels)
		assert.NotNil(t, settings.Apps)
		assert.NotNil(t, settings.FeatureToggles)

		// The default datasource sentinel is set here and overridden by callers.
		assert.Equal(t, "-- Grafana --", settings.DefaultDatasource)

		// RbacEnabled and LiveNamespaced are always true.
		assert.True(t, settings.RbacEnabled)
		assert.True(t, settings.LiveNamespaced)
	})

	t.Run("does not expose preinstalled plugin URLs", func(t *testing.T) {
		cfg := setting.NewCfg()
		cfg.PreinstallPluginsAsync = []setting.InstallPlugin{{ID: "async-app", Version: "1.0.0", URL: "https://user:secret@catalog.example.com/async-app.zip"}}
		cfg.PreinstallPluginsSync = []setting.InstallPlugin{{ID: "sync-app", Version: "2.0.0", URL: "https://user:secret@catalog.example.com/sync-app.zip"}}

		license := &licensing.OSSLicensingService{Cfg: cfg}

		settings, err := GetBaseFrontendSettings(newTestReqContext(), cfg, license, nil)
		require.NoError(t, err)

		assert.Equal(t, []dtos.PreinstalledPlugin{
			{ID: "async-app", Version: "1.0.0"},
			{ID: "sync-app", Version: "2.0.0"},
		}, settings.PluginCatalogPreinstalledPlugins)

		b, err := json.Marshal(settings)
		require.NoError(t, err)
		assert.NotContains(t, string(b), "secret")
		assert.NotContains(t, string(b), "catalog.example.com")
	})

	t.Run("maps values from config", func(t *testing.T) {
		cfg := setting.NewCfg()
		cfg.AppURL = "https://grafana.example.com/"
		cfg.AppSubURL = "/grafana"
		cfg.Anonymous.Enabled = true
		cfg.PluginImportTelemetryPackages = []string{"custom-router", "custom-history"}

		license := &licensing.OSSLicensingService{Cfg: cfg}

		settings, err := GetBaseFrontendSettings(newTestReqContext(), cfg, license, nil)
		require.NoError(t, err)
		require.NotNil(t, settings)

		assert.Equal(t, "https://grafana.example.com/", settings.AppUrl)
		assert.Equal(t, "/grafana", settings.AppSubUrl)
		assert.True(t, settings.AnonymousEnabled)
		assert.Equal(t, []string{"custom-router", "custom-history"}, settings.PluginImportTelemetryPackages)
	})

	t.Run("enables trusted types policy when CSP template requires it", func(t *testing.T) {
		cfg := setting.NewCfg()
		cfg.CSPEnabled = true
		cfg.CSPTemplate = "require-trusted-types-for 'script';"

		license := &licensing.OSSLicensingService{Cfg: cfg}

		settings, err := GetBaseFrontendSettings(newTestReqContext(), cfg, license, nil)
		require.NoError(t, err)
		assert.True(t, settings.TrustedTypesDefaultPolicyEnabled)
	})

	t.Run("populates unified alerting state history when enabled", func(t *testing.T) {
		cfg := setting.NewCfg()
		cfg.UnifiedAlerting.StateHistory.Enabled = true
		cfg.UnifiedAlerting.StateHistory.Backend = "loki"

		license := &licensing.OSSLicensingService{Cfg: cfg}

		settings, err := GetBaseFrontendSettings(newTestReqContext(), cfg, license, nil)
		require.NoError(t, err)
		require.NotNil(t, settings.UnifiedAlerting.StateHistory)
		assert.Equal(t, "loki", settings.UnifiedAlerting.StateHistory.Backend)
		assert.Equal(t, "loki", settings.UnifiedAlerting.AlertStateHistoryBackend)
	})

	t.Run("sends the prometheus target data source whenever it is set", func(t *testing.T) {
		for _, tc := range []struct {
			backend string
			uid     string
			want    string
		}{
			{backend: "prometheus", uid: "prom-uid", want: "prom-uid"},
			// Grafana Cloud: a separate ruler service writes the metrics, this Grafana only writes to Loki
			{backend: "loki", uid: "prom-uid", want: "prom-uid"},
			{backend: "loki", uid: "", want: ""},
		} {
			cfg := setting.NewCfg()
			cfg.UnifiedAlerting.StateHistory.Enabled = true
			cfg.UnifiedAlerting.StateHistory.Backend = tc.backend
			cfg.UnifiedAlerting.StateHistory.PrometheusTargetDatasourceUID = tc.uid

			license := &licensing.OSSLicensingService{Cfg: cfg}

			settings, err := GetBaseFrontendSettings(newTestReqContext(), cfg, license, nil)
			require.NoError(t, err)
			require.NotNil(t, settings.UnifiedAlerting.StateHistory)
			assert.Equal(t, tc.want, settings.UnifiedAlerting.StateHistory.PrometheusTargetDatasourceUID, tc.backend)
		}
	})

	t.Run("reports whether unified alerting notification history is enabled", func(t *testing.T) {
		for _, enabled := range []bool{true, false} {
			cfg := setting.NewCfg()
			cfg.UnifiedAlerting.NotificationHistory.Enabled = enabled

			license := &licensing.OSSLicensingService{Cfg: cfg}

			settings, err := GetBaseFrontendSettings(newTestReqContext(), cfg, license, nil)
			require.NoError(t, err)
			assert.Equal(t, enabled, settings.UnifiedAlerting.NotificationHistoryEnabled)
		}
	})

	t.Run("populates plugins CDN base URL when the CDN is enabled", func(t *testing.T) {
		cfg := setting.NewCfg()
		license := &licensing.OSSLicensingService{Cfg: cfg}

		pluginsCDN := pluginscdn.ProvideService(&config.PluginManagementCfg{
			PluginsCDNURLTemplate: "https://cdn.example.com",
		})

		settings, err := GetBaseFrontendSettings(newTestReqContext(), cfg, license, pluginsCDN)
		require.NoError(t, err)
		assert.Equal(t, "https://cdn.example.com", settings.PluginsCDNBaseURL)
	})

	t.Run("leaves plugins CDN base URL empty when the CDN is disabled", func(t *testing.T) {
		cfg := setting.NewCfg()
		license := &licensing.OSSLicensingService{Cfg: cfg}

		pluginsCDN := pluginscdn.ProvideService(&config.PluginManagementCfg{})

		settings, err := GetBaseFrontendSettings(newTestReqContext(), cfg, license, pluginsCDN)
		require.NoError(t, err)
		assert.Empty(t, settings.PluginsCDNBaseURL)
	})
}
