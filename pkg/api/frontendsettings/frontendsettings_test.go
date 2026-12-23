package frontendsettings

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	"github.com/grafana/grafana/pkg/web"
)

func newTestReqContext() *contextmodel.ReqContext {
	return &contextmodel.ReqContext{
		Context:      &web.Context{Req: httptest.NewRequest(http.MethodGet, "/", nil)},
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

	t.Run("carries the operator nav overrides from both INI sections", func(t *testing.T) {
		cfg := setting.NewCfg()
		sections, err := cfg.Raw.NewSection("navigation.app_sections")
		require.NoError(t, err)
		_, err = sections.NewKey("grafana-collector-app", "connections 1")
		require.NoError(t, err)
		_, err = sections.NewKey("grafana-asserts-app", "observability")
		require.NoError(t, err)

		pages, err := cfg.Raw.NewSection("navigation.app_standalone_pages")
		require.NoError(t, err)
		_, err = pages.NewKey("/a/grafana-pdc-app", "nonexistent")
		require.NoError(t, err)
		_, err = pages.NewKey("/connections/infrastructure", "connections notanumber")
		require.NoError(t, err)

		license := &licensing.OSSLicensingService{Cfg: cfg}
		settings, err := GetBaseFrontendSettings(newTestReqContext(), cfg, license, nil)
		require.NoError(t, err)

		assert.Equal(t, map[string]dtos.FrontendSettingsNavigationPlacementDTO{
			"grafana-collector-app": {SectionID: "connections", SortWeight: 1},
			// no weight given, so it keeps whatever the frontend's built-in config has
			"grafana-asserts-app": {SectionID: "observability"},
		}, settings.Navigation.AppSections)

		assert.Equal(t, map[string]dtos.FrontendSettingsNavigationPlacementDTO{
			// a section that does not exist is how an operator hides a page
			"/a/grafana-pdc-app": {SectionID: "nonexistent"},
			// an unparseable weight is ignored rather than failing the whole setting
			"/connections/infrastructure": {SectionID: "connections"},
		}, settings.Navigation.AppStandalonePages)
	})

	t.Run("sends the CARTO API key only to visitors who can view a map", func(t *testing.T) {
		for _, tc := range []struct {
			name              string
			subURL            string
			snapshotsDisabled bool
			reqCtx            func(*contextmodel.ReqContext)
			wantKey           string
		}{
			{name: "signed-in user", reqCtx: func(c *contextmodel.ReqContext) { c.IsSignedIn = true }, wantKey: "carto-key"},
			{name: "anonymous viewer", reqCtx: func(c *contextmodel.ReqContext) { c.AllowAnonymous = true }, wantKey: "carto-key"},
			{name: "public dashboard viewer", reqCtx: func(c *contextmodel.ReqContext) { c.PublicDashboardAccessToken = "token" }, wantKey: "carto-key"},
			{name: "signed-out snapshot viewer", reqCtx: func(c *contextmodel.ReqContext) { c.Req.URL.Path = "/dashboard/snapshot/abc" }, wantKey: "carto-key"},
			{name: "signed-out viewer of an embedded snapshot panel", reqCtx: func(c *contextmodel.ReqContext) { c.Req.URL.Path = "/dashboard-solo/snapshot/abc" }, wantKey: "carto-key"},
			{name: "signed-out snapshot viewer under a sub path", subURL: "/grafana", reqCtx: func(c *contextmodel.ReqContext) { c.Req.URL.Path = "/grafana/dashboard/snapshot/abc" }, wantKey: "carto-key"},
			{name: "signed-out visitor on the snapshot list", reqCtx: func(c *contextmodel.ReqContext) { c.Req.URL.Path = "/dashboard/snapshots/" }, wantKey: ""},
			{name: "signed-out snapshot viewer with snapshots disabled", snapshotsDisabled: true, reqCtx: func(c *contextmodel.ReqContext) { c.Req.URL.Path = "/dashboard/snapshot/abc" }, wantKey: ""},
			{name: "signed-out visitor, such as on the login page", reqCtx: func(c *contextmodel.ReqContext) { c.Req.URL.Path = "/login" }, wantKey: ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				cfg := setting.NewCfg()
				cfg.AppSubURL = tc.subURL
				cfg.SnapshotEnabled = !tc.snapshotsDisabled
				cfg.GeomapCartoAPIKey = "carto-key"
				license := &licensing.OSSLicensingService{Cfg: cfg}
				reqCtx := newTestReqContext()
				tc.reqCtx(reqCtx)

				settings, err := GetBaseFrontendSettings(reqCtx, cfg, license, nil)
				require.NoError(t, err)
				assert.Equal(t, tc.wantKey, settings.GeomapCartoApiKey)
			})
		}
	})

	t.Run("reports unified alerting as disabled for disabled orgs", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			enabled bool
			orgID   int64
			want    bool
		}{
			{name: "enabled, org not in the list", enabled: true, orgID: 1, want: true},
			{name: "enabled, org in the list", enabled: true, orgID: 2, want: false},
			{name: "disabled globally", enabled: false, orgID: 1, want: false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				cfg := setting.NewCfg()
				cfg.UnifiedAlerting.Enabled = &tc.enabled
				cfg.UnifiedAlerting.DisabledOrgs = map[int64]struct{}{2: {}}
				license := &licensing.OSSLicensingService{Cfg: cfg}
				reqCtx := newTestReqContext()
				reqCtx.OrgID = tc.orgID

				settings, err := GetBaseFrontendSettings(reqCtx, cfg, license, nil)
				require.NoError(t, err)
				assert.Equal(t, tc.want, settings.UnifiedAlertingEnabled)
			})
		}
	})

	t.Run("leaves the nav overrides empty when no sections are configured", func(t *testing.T) {
		cfg := setting.NewCfg()
		license := &licensing.OSSLicensingService{Cfg: cfg}

		settings, err := GetBaseFrontendSettings(newTestReqContext(), cfg, license, nil)
		require.NoError(t, err)
		assert.Empty(t, settings.Navigation.AppSections)
		assert.Empty(t, settings.Navigation.AppStandalonePages)
	})
}
