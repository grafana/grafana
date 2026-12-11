package api

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/components/simplejson"
	"github.com/grafana/grafana/pkg/configprovider"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/remotecache"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/infra/usagestats"
	"github.com/grafana/grafana/pkg/login/social"
	"github.com/grafana/grafana/pkg/login/social/socialimpl"
	"github.com/grafana/grafana/pkg/login/social/socialtest"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/config"
	"github.com/grafana/grafana/pkg/plugins/manager/pluginfakes"
	"github.com/grafana/grafana/pkg/plugins/manager/registry"
	"github.com/grafana/grafana/pkg/plugins/manager/signature"
	"github.com/grafana/grafana/pkg/plugins/manager/signature/statickey"
	pluginassets2 "github.com/grafana/grafana/pkg/plugins/pluginassets"
	"github.com/grafana/grafana/pkg/plugins/pluginassets/modulehash"
	"github.com/grafana/grafana/pkg/plugins/pluginscdn"
	accesscontrolmock "github.com/grafana/grafana/pkg/services/accesscontrol/mock"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/authn/authntest"
	"github.com/grafana/grafana/pkg/services/contexthandler/ctxkey"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/dashboards"
	"github.com/grafana/grafana/pkg/services/datasources"
	datafakes "github.com/grafana/grafana/pkg/services/datasources/fakes"
	"github.com/grafana/grafana/pkg/services/datasources/guardian"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/licensing"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginassets"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
	"github.com/grafana/grafana/pkg/services/publicdashboards"
	"github.com/grafana/grafana/pkg/services/rendering"
	"github.com/grafana/grafana/pkg/services/ssosettings/ssosettingstests"
	"github.com/grafana/grafana/pkg/services/supportbundles/supportbundlestest"
	"github.com/grafana/grafana/pkg/services/updatemanager"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/util/testutil"
	"github.com/grafana/grafana/pkg/web"
)

func TestGetEnabledOAuthProvidersUsesCallerContext(t *testing.T) {
	type contextKey struct{}

	ctx := context.WithValue(t.Context(), contextKey{}, "request-tenant")
	hs := &HTTPServer{SocialService: &socialtest.FakeSocialService{
		GetOAuthInfoProvidersFunc: func(gotCtx context.Context) (map[string]*social.OAuthInfo, error) {
			assert.Equal(t, "request-tenant", gotCtx.Value(contextKey{}))
			return map[string]*social.OAuthInfo{
				social.GitHubProviderName: {Name: "GitHub", Icon: "github"},
			}, nil
		},
	}}

	providers := hs.getEnabledOAuthProviders(ctx)

	assert.Equal(t, map[string]any{
		social.GitHubProviderName: map[string]string{"name": "GitHub", "icon": "github"},
	}, providers)
}

func setupTestEnvironment(t *testing.T, cfg *setting.Cfg, features featuremgmt.FeatureToggles, pstore pluginstore.Store, psettings pluginsettings.Service, passets *pluginassets.Service) (*web.Mux, *HTTPServer) {
	t.Helper()
	cfgProvider, err := configprovider.ProvideService(cfg)
	require.NoError(t, err)
	db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	// nolint:staticcheck
	cfg.IsFeatureToggleEnabled = features.IsEnabledGlobally

	{
		oldVersion := setting.BuildVersion
		oldCommit := setting.BuildCommit
		t.Cleanup(func() {
			setting.BuildVersion = oldVersion
			setting.BuildCommit = oldCommit
		})
	}

	pluginsCfg := &config.PluginManagementCfg{
		PluginsCDNURLTemplate: cfg.PluginsCDNURLTemplate,
		PluginSettings:        cfg.PluginSettings,
	}
	pluginsCDN := pluginscdn.ProvideService(pluginsCfg)

	var pluginStore = pstore
	if pluginStore == nil {
		pluginStore = &pluginstore.FakePluginStore{}
	}

	var pluginsSettings = psettings
	if pluginsSettings == nil {
		pluginsSettings = &pluginsettings.FakePluginSettings{}
	}

	var pluginsAssets = passets
	if pluginsAssets == nil {
		sig := signature.ProvideService(pluginsCfg, statickey.New())
		calc := modulehash.NewCalculator(pluginsCfg, registry.NewInMemory(), pluginsCDN, sig)
		pluginsAssets = pluginassets.ProvideService(calc)
	}

	hs := &HTTPServer{
		authnService: &authntest.FakeService{},
		Cfg:          cfg,
		Features:     features,
		License:      &licensing.OSSLicensingService{Cfg: cfg},
		RenderService: &rendering.RenderingService{
			Cfg: cfg,
		},
		SQLStore:             db.InitTestDB(t), //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
		SettingsProvider:     setting.ProvideProvider(cfg),
		pluginStore:          pluginStore,
		grafanaUpdateChecker: &updatemanager.GrafanaService{},
		AccessControl:        accesscontrolmock.New(),
		PluginSettings:       pluginsSettings,
		pluginsCDNService:    pluginsCDN,
		pluginAssets:         pluginsAssets,
		namespacer:           request.GetNamespaceMapper(cfg),
		SocialService:        socialimpl.ProvideService(t.Context(), cfgProvider, features, &usagestats.UsageStatsMock{}, supportbundlestest.NewFakeBundleService(), remotecache.NewFakeCacheStorage(), nil, ssosettingstests.NewFakeService()),
		tracer:               tracing.InitializeTracerForTest(),
		DataSourcesService:   &datafakes.FakeDataSourceService{},

		dsGuardian:              guardian.ProvideGuardian(),
		publicDashboardsService: &publicdashboards.FakePublicDashboardService{},
	}

	m := web.New()
	m.Use(getContextHandler(t, cfg).Middleware)
	m.UseMiddleware(web.Renderer(filepath.Join("", "views"), "[[", "]]"))
	m.Get("/api/frontend/settings/", hs.GetFrontendSettings)

	return m, hs
}

func TestIntegrationHTTPServer_GetFrontendSettings_hideVersionAnonymous(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	type buildInfo struct {
		Version string `json:"version"`
		Commit  string `json:"commit"`
		Env     string `json:"env"`
	}
	type settings struct {
		BuildInfo buildInfo `json:"buildInfo"`
	}

	cfg := setting.NewCfg()
	cfg.Env = "testing"
	cfg.BuildVersion = "7.8.9"
	cfg.BuildCommit = "01234567"

	m, hs := setupTestEnvironment(t, cfg, featuremgmt.WithFeatures(), nil, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/frontend/settings", nil)

	// TODO: Remove
	setting.BuildVersion = cfg.BuildVersion
	setting.BuildCommit = cfg.BuildCommit

	tests := []struct {
		desc        string
		hideVersion bool
		expected    settings
	}{
		{
			desc:        "Not hiding version",
			hideVersion: false,
			expected: settings{
				BuildInfo: buildInfo{
					Version: setting.BuildVersion,
					Commit:  setting.BuildCommit,
					Env:     cfg.Env,
				},
			},
		},
		{
			desc:        "Hiding version",
			hideVersion: true,
			expected: settings{
				BuildInfo: buildInfo{
					Version: "",
					Commit:  "",
					Env:     cfg.Env,
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.desc, func(t *testing.T) {
			hs.Cfg.Anonymous.HideVersion = test.hideVersion
			expected := test.expected

			recorder := httptest.NewRecorder()
			m.ServeHTTP(recorder, req)
			got := settings{}
			err := json.Unmarshal(recorder.Body.Bytes(), &got)
			require.NoError(t, err)
			require.GreaterOrEqual(t, 400, recorder.Code, "status codes higher than 400 indicate a failure")

			assert.EqualValues(t, expected, got)
		})
	}
}

func TestIntegrationHTTPServer_GetFrontendSettings_pluginsCDNBaseURL(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	type settings struct {
		PluginsCDNBaseURL string `json:"pluginsCDNBaseURL"`
	}

	tests := []struct {
		desc      string
		mutateCfg func(*setting.Cfg)
		expected  settings
	}{
		{
			desc: "With CDN",
			mutateCfg: func(cfg *setting.Cfg) {
				cfg.PluginsCDNURLTemplate = "https://cdn.example.com"
			},
			expected: settings{PluginsCDNBaseURL: "https://cdn.example.com"},
		},
		{
			desc: "Without CDN",
			mutateCfg: func(cfg *setting.Cfg) {
				cfg.PluginsCDNURLTemplate = ""
			},
			expected: settings{PluginsCDNBaseURL: ""},
		},
		{
			desc:     "CDN is disabled by default",
			expected: settings{PluginsCDNBaseURL: ""},
		},
	}

	for _, test := range tests {
		t.Run(test.desc, func(t *testing.T) {
			cfg := setting.NewCfg()
			if test.mutateCfg != nil {
				test.mutateCfg(cfg)
			}
			m, _ := setupTestEnvironment(t, cfg, featuremgmt.WithFeatures(), nil, nil, nil)
			req := httptest.NewRequest(http.MethodGet, "/api/frontend/settings", nil)

			recorder := httptest.NewRecorder()
			m.ServeHTTP(recorder, req)
			var got settings
			err := json.Unmarshal(recorder.Body.Bytes(), &got)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, recorder.Code)
			require.EqualValues(t, test.expected, got)
		})
	}
}

func TestIntegrationHTTPServer_GetFrontendSettings_cachingDefaultTTLMs(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	type cachingSettings struct {
		Enabled           bool  `json:"enabled"`
		CleanCacheEnabled bool  `json:"cleanCacheEnabled"`
		DefaultTTLMs      int64 `json:"defaultTTLMs"`
	}
	type settings struct {
		Caching cachingSettings `json:"caching"`
	}

	tests := []struct {
		desc       string
		setEnv     func(*testing.T)
		expectedMs int64
	}{
		{
			desc: "default TTL is 5 minutes (300000ms) when not overridden",
			setEnv: func(t *testing.T) {
				t.Setenv("GF_CACHING_TTL", "")
			},
			expectedMs: 300000, // 5 * time.Minute
		},
		{
			desc: "TTL from GF_CACHING_TTL env override",
			setEnv: func(t *testing.T) {
				t.Setenv("GF_CACHING_TTL", "10m")
			},
			expectedMs: 600000, // 10 minutes in ms
		},
		{
			desc: "TTL parses duration string 1m",
			setEnv: func(t *testing.T) {
				t.Setenv("GF_CACHING_TTL", "1m")
			},
			expectedMs: 60000, // 1 minute in ms
		},
	}

	for _, test := range tests {
		t.Run(test.desc, func(t *testing.T) {
			if test.setEnv != nil {
				test.setEnv(t)
			}
			cfg := setting.NewCfg()
			m, _ := setupTestEnvironment(t, cfg, featuremgmt.WithFeatures(), nil, nil, nil)
			req := httptest.NewRequest(http.MethodGet, "/api/frontend/settings", nil)

			recorder := httptest.NewRecorder()
			m.ServeHTTP(recorder, req)
			var got settings
			err := json.Unmarshal(recorder.Body.Bytes(), &got)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, recorder.Code)
			require.Equal(t, test.expectedMs, got.Caching.DefaultTTLMs, "caching.defaultTTLMs")
		})
	}
}

func TestIntegrationHTTPServer_GetFrontendSettings_apps(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	type settings struct {
		Apps map[string]*plugins.AppDTO `json:"apps"`
	}

	tests := []struct {
		desc           string
		pluginStore    func() pluginstore.Store
		pluginSettings func() pluginsettings.Service
		pluginAssets   func() *pluginassets.Service
		expected       settings
	}{
		{
			desc: "disabled app with preload",
			pluginStore: func() pluginstore.Store {
				return &pluginstore.FakePluginStore{
					PluginList: []pluginstore.Plugin{
						{
							Module: fmt.Sprintf("/%s/module.js", "test-app"),
							// ModuleHash: "sha256-test",
							JSONData: plugins.JSONData{
								ID:      "test-app",
								Info:    plugins.Info{Version: "0.5.0"},
								Type:    plugins.TypeApp,
								Preload: true,
							},
							FS:              &pluginfakes.FakePluginFS{},
							LoadingStrategy: plugins.LoadingStrategyScript,
						},
					},
				}
			},
			pluginSettings: func() pluginsettings.Service {
				return &pluginsettings.FakePluginSettings{
					Plugins: newAppSettings("test-app", false),
				}
			},
			pluginAssets: newPluginAssets(),
			expected: settings{
				Apps: map[string]*plugins.AppDTO{
					"test-app": {
						ID:              "test-app",
						Preload:         false,
						Path:            "/test-app/module.js",
						Version:         "0.5.0",
						LoadingStrategy: plugins.LoadingStrategyScript,
						// ModuleHash:      "sha256-test",
					},
				},
			},
		},
		{
			desc: "enabled app with preload",
			pluginStore: func() pluginstore.Store {
				return &pluginstore.FakePluginStore{
					PluginList: []pluginstore.Plugin{
						{
							Module: fmt.Sprintf("/%s/module.js", "test-app"),
							// ModuleHash: "sha256-test",
							JSONData: plugins.JSONData{
								ID:      "test-app",
								Info:    plugins.Info{Version: "0.5.0"},
								Type:    plugins.TypeApp,
								Preload: true,
							},
							FS:              &pluginfakes.FakePluginFS{},
							LoadingStrategy: plugins.LoadingStrategyScript,
						},
					},
				}
			},
			pluginSettings: func() pluginsettings.Service {
				return &pluginsettings.FakePluginSettings{
					Plugins: newAppSettings("test-app", true),
				}
			},
			pluginAssets: newPluginAssets(),
			expected: settings{
				Apps: map[string]*plugins.AppDTO{
					"test-app": {
						ID:              "test-app",
						Preload:         true,
						Path:            "/test-app/module.js",
						Version:         "0.5.0",
						LoadingStrategy: plugins.LoadingStrategyScript,
						// ModuleHash:      "sha256-test",
					},
				},
			},
		},
		{
			desc: "angular app plugin",
			pluginStore: func() pluginstore.Store {
				return &pluginstore.FakePluginStore{
					PluginList: []pluginstore.Plugin{
						{
							Module: fmt.Sprintf("/%s/module.js", "test-app"),
							JSONData: plugins.JSONData{
								ID:      "test-app",
								Info:    plugins.Info{Version: "0.5.0"},
								Type:    plugins.TypeApp,
								Preload: true,
							},
							Angular:         plugins.AngularMeta{Detected: true},
							FS:              &pluginfakes.FakePluginFS{},
							LoadingStrategy: plugins.LoadingStrategyFetch,
						},
					},
				}
			},
			pluginSettings: func() pluginsettings.Service {
				return &pluginsettings.FakePluginSettings{
					Plugins: newAppSettings("test-app", true),
				}
			},
			pluginAssets: newPluginAssets(),
			expected: settings{
				Apps: map[string]*plugins.AppDTO{
					"test-app": {
						ID:              "test-app",
						Preload:         true,
						Path:            "/test-app/module.js",
						Version:         "0.5.0",
						Angular:         plugins.AngularMeta{Detected: true},
						LoadingStrategy: plugins.LoadingStrategyFetch,
					},
				},
			},
		},
		{
			desc: "app plugin with create plugin version compatible with script loading strategy",
			pluginStore: func() pluginstore.Store {
				return &pluginstore.FakePluginStore{
					PluginList: []pluginstore.Plugin{
						{
							Module: fmt.Sprintf("/%s/module.js", "test-app"),
							JSONData: plugins.JSONData{
								ID:      "test-app",
								Info:    plugins.Info{Version: "0.5.0"},
								Type:    plugins.TypeApp,
								Preload: true,
							},
							LoadingStrategy: plugins.LoadingStrategyScript,
						},
					},
				}
			},
			pluginSettings: func() pluginsettings.Service {
				return &pluginsettings.FakePluginSettings{
					Plugins: newAppSettings("test-app", true),
				}
			},
			pluginAssets: newPluginAssetsWithConfig(&config.PluginManagementCfg{
				PluginSettings: map[string]map[string]string{
					"test-app": {
						pluginassets2.CreatePluginVersionCfgKey: pluginassets2.CreatePluginVersionScriptSupportEnabled,
					},
				},
			}),
			expected: settings{
				Apps: map[string]*plugins.AppDTO{
					"test-app": {
						ID:              "test-app",
						Preload:         true,
						Path:            "/test-app/module.js",
						Version:         "0.5.0",
						LoadingStrategy: plugins.LoadingStrategyScript,
					},
				},
			},
		},
		{
			desc: "app plugin with CDN fs",
			pluginStore: func() pluginstore.Store {
				return &pluginstore.FakePluginStore{
					PluginList: []pluginstore.Plugin{
						{
							Class:  plugins.ClassExternal,
							Module: fmt.Sprintf("/%s/module.js", "test-app"),
							JSONData: plugins.JSONData{
								ID:      "test-app",
								Info:    plugins.Info{Version: "0.5.0"},
								Type:    plugins.TypeApp,
								Preload: true,
							},
							FS: &pluginfakes.FakePluginFS{TypeFunc: func() plugins.FSType {
								return plugins.FSTypeCDN
							}},
							LoadingStrategy: plugins.LoadingStrategyFetch,
						},
					},
				}
			},
			pluginSettings: func() pluginsettings.Service {
				return &pluginsettings.FakePluginSettings{
					Plugins: newAppSettings("test-app", true),
				}
			},
			pluginAssets: newPluginAssets(),
			expected: settings{
				Apps: map[string]*plugins.AppDTO{
					"test-app": {
						ID:              "test-app",
						Preload:         true,
						Path:            "/test-app/module.js",
						Version:         "0.5.0",
						LoadingStrategy: plugins.LoadingStrategyFetch,
					},
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.desc, func(t *testing.T) {
			cfg := setting.NewCfg()
			m, _ := setupTestEnvironment(t, cfg, featuremgmt.WithFeatures(), test.pluginStore(), test.pluginSettings(), test.pluginAssets())
			req := httptest.NewRequest(http.MethodGet, "/api/frontend/settings", nil)

			recorder := httptest.NewRecorder()
			m.ServeHTTP(recorder, req)
			var got settings
			err := json.Unmarshal(recorder.Body.Bytes(), &got)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, recorder.Code)
			require.EqualValues(t, test.expected, got)
		})
	}
}

func TestIntegrationHTTPServer_GetFrontendSettings_datasourceExtensions(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	type settings struct {
		Datasources map[string]plugins.DataSourceDTO `json:"datasources"`
	}

	extensionPoints := []plugins.ExtensionPoint{
		{Id: "test-app/configure-extension-point/v1", Title: "Configure", Description: "Lets other plugins extend the config page"},
	}

	t.Run("configured datasource instance", func(t *testing.T) {
		pluginStore := &pluginstore.FakePluginStore{
			PluginList: []pluginstore.Plugin{
				{
					Module: fmt.Sprintf("/%s/module.js", "test-app"),
					JSONData: plugins.JSONData{
						ID:   "test-app",
						Info: plugins.Info{Version: "0.5.0"},
						Type: plugins.TypeDataSource,
						Extensions: plugins.Extensions{
							ExtensionPoints: extensionPoints,
						},
					},
					FS:              &pluginfakes.FakePluginFS{},
					LoadingStrategy: plugins.LoadingStrategyScript,
				},
			},
		}

		cfg := setting.NewCfg()
		m, hs := setupTestEnvironment(t, cfg, featuremgmt.WithFeatures(), pluginStore, nil, nil)

		_, err := hs.DataSourcesService.AddDataSource(t.Context(), &datasources.AddDataSourceCommand{
			Name:  "test-app",
			Type:  "test-app",
			OrgID: 1,
		})
		require.NoError(t, err)

		signedInUser := &user.SignedInUser{OrgID: 1}
		m.UseMiddleware(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ctx := r.Context()
				reqContext := &contextmodel.ReqContext{
					Context:      web.FromContext(ctx),
					SignedInUser: signedInUser,
				}
				ctx = context.WithValue(ctx, ctxkey.Key{}, reqContext)
				*reqContext.Req = *reqContext.Req.WithContext(ctx)
				next.ServeHTTP(w, r.WithContext(ctx))
			})
		})

		req := httptest.NewRequest(http.MethodGet, "/api/frontend/settings", nil)
		recorder := httptest.NewRecorder()
		m.ServeHTTP(recorder, req)

		var got settings
		err = json.Unmarshal(recorder.Body.Bytes(), &got)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, recorder.Code)

		require.Contains(t, got.Datasources, "test-app")
		require.Equal(t, extensionPoints, got.Datasources["test-app"].PluginMeta.Extensions.ExtensionPoints)
	})

	t.Run("built-in datasource", func(t *testing.T) {
		pluginStore := &pluginstore.FakePluginStore{
			PluginList: []pluginstore.Plugin{
				{
					Module: fmt.Sprintf("/%s/module.js", "test-builtin-app"),
					JSONData: plugins.JSONData{
						ID:      "test-builtin-app",
						Name:    "test-builtin-app",
						Info:    plugins.Info{Version: "0.5.0"},
						Type:    plugins.TypeDataSource,
						BuiltIn: true,
						Extensions: plugins.Extensions{
							ExtensionPoints: extensionPoints,
						},
					},
				},
			},
		}

		cfg := setting.NewCfg()
		m, _ := setupTestEnvironment(t, cfg, featuremgmt.WithFeatures(), pluginStore, nil, nil)
		req := httptest.NewRequest(http.MethodGet, "/api/frontend/settings", nil)
		recorder := httptest.NewRecorder()
		m.ServeHTTP(recorder, req)

		var got settings
		err := json.Unmarshal(recorder.Body.Bytes(), &got)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, recorder.Code)

		require.Contains(t, got.Datasources, "test-builtin-app")
		require.Equal(t, extensionPoints, got.Datasources["test-builtin-app"].PluginMeta.Extensions.ExtensionPoints)
	})
}

func newAppSettings(id string, enabled bool) map[string]*pluginsettings.DTO {
	return map[string]*pluginsettings.DTO{
		id: {
			ID:       0,
			OrgID:    1,
			PluginID: id,
			Enabled:  enabled,
		},
	}
}

func TestIntegrationHTTPServer_GetFrontendSettings_translations(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	type settings struct {
		Datasources map[string]plugins.DataSourceDTO `json:"datasources"`
		Panels      map[string]*plugins.PanelDTO     `json:"panels"`
		Apps        map[string]*plugins.AppDTO       `json:"apps"`
	}

	tests := []struct {
		desc         string
		pluginStore  func() pluginstore.Store
		expected     settings
		signedInUser *user.SignedInUser
	}{
		{
			desc: "built in datasource plugin with translations",
			pluginStore: func() pluginstore.Store {
				return &pluginstore.FakePluginStore{
					PluginList: []pluginstore.Plugin{
						{
							Module: fmt.Sprintf("/%s/module.js", "test-app"),
							JSONData: plugins.JSONData{
								ID:      "test-app",
								Info:    plugins.Info{Version: "0.5.0"},
								Type:    plugins.TypeDataSource,
								BuiltIn: true,
							},
							Translations: map[string]string{
								"en-US": "public/plugins/test-app/locales/en-US/test-app.json",
								"pt-BR": "public/plugins/test-app/locales/pt-BR/test-app.json",
							},
						},
					},
				}
			},
			expected: settings{
				Datasources: map[string]plugins.DataSourceDTO{
					"": {
						Type:     string(plugins.TypeDataSource),
						JSONData: make(map[string]any),
						PluginMeta: &plugins.PluginMetaDTO{
							JSONData: plugins.JSONData{
								ID:      "test-app",
								Info:    plugins.Info{Version: "0.5.0"},
								Type:    plugins.TypeDataSource,
								BuiltIn: true,
							},
							Module: "/test-app/module.js",
							Translations: map[string]string{
								"en-US": "public/plugins/test-app/locales/en-US/test-app.json",
								"pt-BR": "public/plugins/test-app/locales/pt-BR/test-app.json",
							},
						},
					},
				},
				Panels: map[string]*plugins.PanelDTO{},
				Apps:   map[string]*plugins.AppDTO{},
			},
		},
		{
			desc: "non-builtin datasource plugin with translations",
			pluginStore: func() pluginstore.Store {
				return &pluginstore.FakePluginStore{
					PluginList: []pluginstore.Plugin{
						{
							Module: fmt.Sprintf("/%s/module.js", "test-app"),
							JSONData: plugins.JSONData{
								ID:   "test-app",
								Info: plugins.Info{Version: "0.5.0"},
								Type: plugins.TypeDataSource,
							},
							Translations: map[string]string{
								"en-US": "public/plugins/test-app/locales/en-US/test-app.json",
								"pt-BR": "public/plugins/test-app/locales/pt-BR/test-app.json",
							},
							FS:              &pluginfakes.FakePluginFS{},
							LoadingStrategy: plugins.LoadingStrategyScript,
						},
					},
				}
			},
			signedInUser: &user.SignedInUser{
				OrgID: 1,
			},
			expected: settings{
				Datasources: map[string]plugins.DataSourceDTO{
					"test-app": {
						Type:     "test-app",
						Name:     "test-app",
						JSONData: make(map[string]any),
						Module:   "/test-app/module.js",
						PluginMeta: &plugins.PluginMetaDTO{
							Module: "/test-app/module.js",
							JSONData: plugins.JSONData{
								ID:   "test-app",
								Info: plugins.Info{Version: "0.5.0"},
								Type: plugins.TypeDataSource,
							},
							LoadingStrategy: "script",
							Translations: map[string]string{
								"en-US": "public/plugins/test-app/locales/en-US/test-app.json",
								"pt-BR": "public/plugins/test-app/locales/pt-BR/test-app.json",
							},
						},
					},
				},
				Panels: map[string]*plugins.PanelDTO{},
				Apps:   map[string]*plugins.AppDTO{},
			},
		},
		{
			desc: "panel plugin with translations",
			pluginStore: func() pluginstore.Store {
				return &pluginstore.FakePluginStore{
					PluginList: []pluginstore.Plugin{
						{
							Module: fmt.Sprintf("/%s/module.js", "test-app"),
							JSONData: plugins.JSONData{
								ID:   "test-app",
								Info: plugins.Info{Version: "0.5.0"},
								Type: plugins.TypePanel,
							},
							Translations: map[string]string{
								"en-US": "public/plugins/test-app/locales/en-US/test-app.json",
								"pt-BR": "public/plugins/test-app/locales/pt-BR/test-app.json",
							},
							FS:              &pluginfakes.FakePluginFS{},
							LoadingStrategy: plugins.LoadingStrategyScript,
						},
					},
				}
			},
			expected: settings{
				Datasources: map[string]plugins.DataSourceDTO{},
				Panels: map[string]*plugins.PanelDTO{
					"test-app": {
						ID:              "test-app",
						Info:            plugins.Info{Version: "0.5.0"},
						Sort:            100,
						Module:          "/test-app/module.js",
						LoadingStrategy: "script",
						ModuleHash:      "",
						Translations: map[string]string{
							"en-US": "public/plugins/test-app/locales/en-US/test-app.json",
							"pt-BR": "public/plugins/test-app/locales/pt-BR/test-app.json",
						},
					},
				},
				Apps: map[string]*plugins.AppDTO{},
			},
		},
		{
			desc: "app plugin with translations",
			pluginStore: func() pluginstore.Store {
				return &pluginstore.FakePluginStore{
					PluginList: []pluginstore.Plugin{
						{
							Module: fmt.Sprintf("/%s/module.js", "test-app"),
							JSONData: plugins.JSONData{
								ID:   "test-app",
								Info: plugins.Info{Version: "0.5.0"},
								Type: plugins.TypeApp,
							},
							Translations: map[string]string{
								"en-US": "public/plugins/test-app/locales/en-US/test-app.json",
								"pt-BR": "public/plugins/test-app/locales/pt-BR/test-app.json",
							},
							FS:              &pluginfakes.FakePluginFS{},
							LoadingStrategy: plugins.LoadingStrategyScript,
						},
					},
				}
			},
			expected: settings{
				Datasources: map[string]plugins.DataSourceDTO{},
				Panels:      map[string]*plugins.PanelDTO{},
				Apps: map[string]*plugins.AppDTO{
					"test-app": {
						ID:              "test-app",
						LoadingStrategy: "script",
						ModuleHash:      "",
						Path:            "/test-app/module.js",
						Version:         "0.5.0",
						Translations: map[string]string{
							"en-US": "public/plugins/test-app/locales/en-US/test-app.json",
							"pt-BR": "public/plugins/test-app/locales/pt-BR/test-app.json",
						},
					},
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.desc, func(t *testing.T) {
			cfg := setting.NewCfg()
			m, hs := setupTestEnvironment(t, cfg, featuremgmt.WithFeatures(), test.pluginStore(), nil, nil)

			// Create a request with the appropriate context
			req := httptest.NewRequest(http.MethodGet, "/api/frontend/settings", nil)
			recorder := httptest.NewRecorder()

			if test.signedInUser != nil {
				_, err := hs.DataSourcesService.AddDataSource(t.Context(), &datasources.AddDataSourceCommand{
					Name:  "test-app",
					Type:  "test-app",
					OrgID: 1,
				})
				require.NoError(t, err)
				m.UseMiddleware(func(next http.Handler) http.Handler {
					return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						ctx := r.Context()
						reqContext := &contextmodel.ReqContext{
							Context:      web.FromContext(ctx),
							SignedInUser: test.signedInUser,
						}
						ctx = context.WithValue(ctx, ctxkey.Key{}, reqContext)
						*reqContext.Req = *reqContext.Req.WithContext(ctx)
						next.ServeHTTP(w, r.WithContext(ctx))
					})
				})
			}

			m.ServeHTTP(recorder, req)
			var got settings
			err := json.Unmarshal(recorder.Body.Bytes(), &got)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, recorder.Code)
			require.EqualValues(t, test.expected, got)
		})
	}
}

func newPluginAssets() func() *pluginassets.Service {
	return newPluginAssetsWithConfig(&config.PluginManagementCfg{})
}

func newPluginAssetsWithConfig(pCfg *config.PluginManagementCfg) func() *pluginassets.Service {
	return func() *pluginassets.Service {
		cdn := pluginscdn.ProvideService(pCfg)
		calc := modulehash.NewCalculator(pCfg, registry.NewInMemory(), cdn, signature.ProvideService(pCfg, statickey.New()))
		return pluginassets.ProvideService(calc)
	}
}

func TestIntegrationHTTPServer_GetFrontendSettings_publicDashboardDataSourceFiltering(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	enabledPlugins := []string{"prometheus", "loki", "mysql"}

	pluginList := make([]pluginstore.Plugin, len(enabledPlugins))
	pluginSettingsList := make(map[string]*pluginsettings.DTO, len(enabledPlugins))
	for i, name := range enabledPlugins {
		pluginList[i] = pluginstore.Plugin{
			Module:          fmt.Sprintf("/%s/module.js", name),
			JSONData:        plugins.JSONData{ID: name, Info: plugins.Info{Version: "1.0.0"}, Type: plugins.TypeDataSource},
			FS:              &pluginfakes.FakePluginFS{},
			LoadingStrategy: plugins.LoadingStrategyScript,
		}
		pluginSettingsList[name] = &pluginsettings.DTO{ID: int64(i + 1), OrgID: 1, PluginID: name, PluginVersion: "1.0.0", Enabled: true}
	}

	pluginStore := &pluginstore.FakePluginStore{PluginList: pluginList}
	pluginSettings := &pluginsettings.FakePluginSettings{Plugins: pluginSettingsList}

	cfg := setting.NewCfg()
	m, hs := setupTestEnvironment(t, cfg, featuremgmt.WithFeatures(), pluginStore, pluginSettings, nil)

	hs.DataSourcesService = &datafakes.FakeDataSourceService{
		DataSources: []*datasources.DataSource{
			{UID: "ds-uid-1", Name: "Prom", Type: "prometheus", OrgID: 1, JsonData: simplejson.New()},
			{UID: "ds-uid-2", Name: "Loki", Type: "loki", OrgID: 1, JsonData: simplejson.New()},
			{UID: "ds-uid-3", Name: "MySQL", Type: "mysql", OrgID: 1, JsonData: simplejson.New()},
		},
	}

	testDashboard := simplejson.New()
	testDashboard.Set("title", "Test Community Dashboard")
	testDashboard.Set("uid", "test-uid")
	testDashboard.Set("panels", []any{
		map[string]any{"id": 1, "datasource": map[string]any{"uid": "ds-uid-1"}},
		map[string]any{"id": 2, "datasource": map[string]any{"uid": "ds-uid-2"}},
	})

	dash := dashboards.NewDashboardFromJson(testDashboard)
	dash.OrgID = 1

	mockPubDashService := &publicdashboards.FakePublicDashboardService{}
	mockPubDashService.On("FindPublicDashboardAndDashboardByAccessToken", mock.Anything, "test-token").Return(nil, dash, nil)
	hs.publicDashboardsService = mockPubDashService

	m.UseMiddleware(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			reqContext := &contextmodel.ReqContext{
				Context:                    web.FromContext(ctx),
				SignedInUser:               &user.SignedInUser{OrgID: 1},
				PublicDashboardAccessToken: "test-token",
			}
			ctx = context.WithValue(ctx, ctxkey.Key{}, reqContext)
			*reqContext.Req = *reqContext.Req.WithContext(ctx)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	})

	req := httptest.NewRequest(http.MethodGet, "/api/frontend/settings", nil)
	recorder := httptest.NewRecorder()

	m.ServeHTTP(recorder, req)

	type settings struct {
		Datasources map[string]plugins.DataSourceDTO `json:"datasources"`
	}

	var got settings
	err := json.Unmarshal(recorder.Body.Bytes(), &got)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, recorder.Code)

	names := make([]string, 0)
	for name := range got.Datasources {
		// skip default data sources: -- Grafana --, -- Mixed --, -- Dashboard --
		if strings.HasPrefix(name, "--") && strings.HasSuffix(name, "--") {
			continue
		}
		names = append(names, name)
	}

	require.ElementsMatch(t, []string{"Prom", "Loki"}, names)
}

func TestIntegrationHTTPServer_GetFrontendSettings_pluginsWithCDNToken(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	newPlugin := func(id string, pluginType plugins.Type, parent *pluginstore.ParentPlugin) pluginstore.Plugin {
		return pluginstore.Plugin{
			Module:          fmt.Sprintf("/%s/module.js", id),
			JSONData:        plugins.JSONData{ID: id, Info: plugins.Info{Version: "1.0.0"}, Type: pluginType, AutoEnabled: true},
			Parent:          parent,
			FS:              &pluginfakes.FakePluginFS{},
			LoadingStrategy: plugins.LoadingStrategyScript,
		}
	}
	pluginStore := &pluginstore.FakePluginStore{
		PluginList: []pluginstore.Plugin{
			newPlugin("public-panel", plugins.TypePanel, nil),
			newPlugin("private-panel", plugins.TypePanel, nil),
			newPlugin("private-app", plugins.TypeApp, nil),
			newPlugin("private-app-panel", plugins.TypePanel, &pluginstore.ParentPlugin{ID: "private-app", Version: "1.0.0"}),
		},
	}

	dash := dashboards.NewDashboardFromJson(simplejson.NewFromAny(map[string]any{"uid": "test-uid"}))
	pubDashService := &publicdashboards.FakePublicDashboardService{}
	pubDashService.On("FindPublicDashboardAndDashboardByAccessToken", mock.Anything, "test-token").Return(nil, dash, nil)

	type settings struct {
		Apps   map[string]*plugins.AppDTO  `json:"apps"`
		Panels map[string]plugins.PanelDTO `json:"panels"`
	}

	for _, tc := range []struct {
		desc       string
		reqContext func(*contextmodel.ReqContext)
		expApps    []string
		expPanels  []string
	}{
		{
			desc:       "logged out",
			reqContext: func(*contextmodel.ReqContext) {},
			expApps:    []string{},
			expPanels:  []string{"public-panel"},
		},
		{
			desc:       "anonymous",
			reqContext: func(c *contextmodel.ReqContext) { c.IsAnonymous = true },
			expApps:    []string{"private-app"},
			expPanels:  []string{"public-panel", "private-panel", "private-app-panel"},
		},
		{
			desc:       "signed in",
			reqContext: func(c *contextmodel.ReqContext) { c.IsSignedIn = true },
			expApps:    []string{"private-app"},
			expPanels:  []string{"public-panel", "private-panel", "private-app-panel"},
		},
		{
			desc:       "public dashboard",
			reqContext: func(c *contextmodel.ReqContext) { c.PublicDashboardAccessToken = "test-token" },
			expApps:    []string{"private-app"},
			expPanels:  []string{"public-panel", "private-panel", "private-app-panel"},
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			cfg := setting.NewCfg()
			cfg.PluginsCDNURLTemplate = "https://cdn.example.com"
			cfg.PluginSettings = config.PluginSettings{
				"private-panel": {"cdn": "true", "cdn_token": "hg-1.1767225600.abc123"},
				"private-app":   {"cdn": "true", "cdn_token": "hg-1.1767225600.def456"},
			}
			m, hs := setupTestEnvironment(t, cfg, featuremgmt.WithFeatures(), pluginStore, nil, nil)
			hs.publicDashboardsService = pubDashService
			m.UseMiddleware(func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					ctx := r.Context()
					reqContext := &contextmodel.ReqContext{
						Context:      web.FromContext(ctx),
						SignedInUser: &user.SignedInUser{OrgID: 1},
					}
					tc.reqContext(reqContext)
					ctx = context.WithValue(ctx, ctxkey.Key{}, reqContext)
					*reqContext.Req = *reqContext.Req.WithContext(ctx)
					next.ServeHTTP(w, r.WithContext(ctx))
				})
			})

			recorder := httptest.NewRecorder()
			m.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/frontend/settings", nil))
			require.Equal(t, http.StatusOK, recorder.Code)

			var got settings
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &got))
			require.ElementsMatch(t, tc.expApps, slices.Collect(maps.Keys(got.Apps)))
			require.ElementsMatch(t, tc.expPanels, slices.Collect(maps.Keys(got.Panels)))
		})
	}
}
