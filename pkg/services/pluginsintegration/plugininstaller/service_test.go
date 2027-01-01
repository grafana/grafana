package plugininstaller

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/plugins"
	pluginslog "github.com/grafana/grafana/pkg/plugins/log"
	"github.com/grafana/grafana/pkg/plugins/manager/pluginfakes"
	"github.com/grafana/grafana/pkg/plugins/manager/registry"
	"github.com/grafana/grafana/pkg/plugins/repo"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginchecker"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/provisionedplugins"
	"github.com/grafana/grafana/pkg/setting"
)

func TestService_IsDisabled(t *testing.T) {
	tests := []struct {
		name                   string
		preinstallPluginsSync  []setting.InstallPlugin
		preinstallPluginsAsync []setting.InstallPlugin
		expectedDisabled       bool
	}{
		{
			name:                   "enabled when async plugins are configured",
			preinstallPluginsAsync: []setting.InstallPlugin{{ID: "myplugin"}},
			expectedDisabled:       false,
		},
		{
			name:                  "enabled when only sync plugins are configured",
			preinstallPluginsSync: []setting.InstallPlugin{{ID: "myplugin"}},
			expectedDisabled:      false,
		},
		{
			name:             "disabled when no plugins are configured",
			expectedDisabled: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := ProvideService(
				&setting.Cfg{
					PreinstallPluginsSync:  tt.preinstallPluginsSync,
					PreinstallPluginsAsync: tt.preinstallPluginsAsync,
				},
				pluginstore.New(registry.NewInMemory(), &pluginfakes.FakeLoader{}, &pluginfakes.FakeSourceRegistry{}),
				&pluginfakes.FakePluginInstaller{},
				prometheus.NewRegistry(),
				&pluginfakes.FakePluginRepo{},
				&pluginchecker.FakePluginUpdateChecker{},
			)
			require.NoError(t, err)
			require.Equal(t, tt.expectedDisabled, s.IsDisabled())
		})
	}
}

func TestService_Run(t *testing.T) {
	tests := []struct {
		name                 string
		shouldInstall        bool
		shouldThrowError     bool
		pluginsToInstall     []setting.InstallPlugin
		pluginsToInstallSync []setting.InstallPlugin
		existingPlugins      []*plugins.Plugin
		pluginsToFail        []string
		latestVersion        string
	}{
		{
			name:             "Installs a plugin",
			shouldInstall:    true,
			pluginsToInstall: []setting.InstallPlugin{{ID: "myplugin"}},
		},
		{
			name:             "Install a plugin with version",
			shouldInstall:    true,
			pluginsToInstall: []setting.InstallPlugin{{ID: "myplugin", Version: "1.0.0"}},
		},
		{
			name:             "Skips already installed plugin",
			shouldThrowError: false,
			shouldInstall:    false,
			pluginsToInstall: []setting.InstallPlugin{{ID: "myplugin"}},
			existingPlugins:  []*plugins.Plugin{{JSONData: plugins.JSONData{ID: "myplugin"}}},
		},
		{
			name:             "Still installs a plugin if the plugin version does not match",
			shouldInstall:    true,
			pluginsToInstall: []setting.InstallPlugin{{ID: "myplugin", Version: "2.0.0"}},
			existingPlugins:  []*plugins.Plugin{{JSONData: plugins.JSONData{ID: "myplugin", Info: plugins.Info{Version: "1.0.0"}}}},
		},
		{
			name:             "Install multiple plugins",
			shouldInstall:    true,
			pluginsToInstall: []setting.InstallPlugin{{ID: "myplugin1"}, {ID: "myplugin2"}},
		},
		{
			name:             "Fails to install a plugin but install the rest",
			shouldInstall:    true,
			pluginsToInstall: []setting.InstallPlugin{{ID: "myplugin1"}, {ID: "myplugin2"}},
			pluginsToFail:    []string{"myplugin1"},
		},
		{
			name:                 "Install a plugin from sync list",
			shouldInstall:        true,
			pluginsToInstallSync: []setting.InstallPlugin{{ID: "myplugin"}},
		},
		{
			name:                 "when installation fails in sync mode, it should throw an error",
			shouldInstall:        false,
			shouldThrowError:     true,
			pluginsToInstallSync: []setting.InstallPlugin{{ID: "myplugin"}},
			pluginsToFail:        []string{"myplugin"},
		},
		{
			name:             "Updates a plugin",
			shouldInstall:    true,
			pluginsToInstall: []setting.InstallPlugin{{ID: "myplugin", Version: ""}},
			existingPlugins:  []*plugins.Plugin{{JSONData: plugins.JSONData{ID: "myplugin", Info: plugins.Info{Version: "1.0.0"}}}},
			latestVersion:    "1.0.1",
		},
		{
			name:             "Should not update a plugin if the latest version is installed",
			shouldInstall:    false,
			pluginsToInstall: []setting.InstallPlugin{{ID: "myplugin", Version: ""}},
			existingPlugins:  []*plugins.Plugin{{JSONData: plugins.JSONData{ID: "myplugin", Info: plugins.Info{Version: "1.0.0"}}}},
			latestVersion:    "1.0.0",
		},
		{
			name:             "Should not update a plugin if the latest version is a major version",
			shouldInstall:    false,
			pluginsToInstall: []setting.InstallPlugin{{ID: "myplugin", Version: ""}},
			existingPlugins:  []*plugins.Plugin{{JSONData: plugins.JSONData{ID: "myplugin", Info: plugins.Info{Version: "1.0.0"}}}},
			latestVersion:    "2.0.0",
		},
		{
			name:             "Should install a plugin with a URL",
			shouldInstall:    true,
			pluginsToInstall: []setting.InstallPlugin{{ID: "myplugin", URL: "https://example.com/myplugin.tar.gz"}},
		},
		{
			name:             "Should not update a plugin if the current version is greater than the latest version",
			shouldInstall:    false,
			pluginsToInstall: []setting.InstallPlugin{{ID: "myplugin", Version: ""}},
			existingPlugins:  []*plugins.Plugin{{JSONData: plugins.JSONData{ID: "myplugin", Info: plugins.Info{Version: "1.0.1"}}}},
			latestVersion:    "1.0.0",
		},
		{
			name:             "Should not update a plugin if the current version is equal to the latest version, ignoring the prerelease",
			shouldInstall:    false,
			pluginsToInstall: []setting.InstallPlugin{{ID: "myplugin", Version: ""}},
			existingPlugins:  []*plugins.Plugin{{JSONData: plugins.JSONData{ID: "myplugin", Info: plugins.Info{Version: "1.0.0"}}}},
			latestVersion:    "1.0.0-rc.1",
		},
		{
			name:                 "should install all plugins - sync and async",
			shouldInstall:        true,
			pluginsToInstallSync: []setting.InstallPlugin{{ID: "myplugin"}},
			pluginsToInstall:     []setting.InstallPlugin{{ID: "myplugin2"}},
		},
		{
			name:                 "should install a plugin with a URL regardless of versioning",
			shouldInstall:        true,
			pluginsToInstallSync: []setting.InstallPlugin{{ID: "our-plugin-datasource", URL: "https://s3.our.domain/grafana-plugins/our-plugin-datasource-1.2.1+linux.zip"}},
			existingPlugins:      []*plugins.Plugin{{JSONData: plugins.JSONData{ID: "our-plugin-datasource", Info: plugins.Info{Version: "1.2.2"}}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			preg := registry.NewInMemory()
			for _, plugin := range tt.existingPlugins {
				err := preg.Add(t.Context(), plugin)
				require.NoError(t, err)
			}
			installed := 0
			installedFromURL := 0
			store, err := pluginstore.NewPluginStoreForTest(t, preg, &pluginfakes.FakeLoader{}, &pluginfakes.FakeSourceRegistry{})
			require.NoError(t, err)
			s, err := ProvideService(
				&setting.Cfg{
					PreinstallPluginsAsync: tt.pluginsToInstall,
					PreinstallPluginsSync:  tt.pluginsToInstallSync,
					PreinstallAutoUpdate:   true,
				},
				store,
				&pluginfakes.FakePluginInstaller{
					AddFunc: func(ctx context.Context, pluginID string, version string, opts plugins.AddOpts) error {
						if slices.Contains(tt.pluginsToFail, pluginID) {
							return errors.New("Failed to install plugin")
						}
						if !tt.shouldInstall {
							t.Fatal("Should not install plugin")
							return errors.New("Should not install plugin")
						}
						allPluginsToInstall := append(tt.pluginsToInstallSync, tt.pluginsToInstall...)
						for _, plugin := range allPluginsToInstall {
							if plugin.ID == pluginID && (plugin.Version == version || version == tt.latestVersion) {
								if opts.URL() != "" {
									installedFromURL++
								} else {
									installed++
								}
							}
						}
						return nil
					},
				},
				prometheus.NewRegistry(),
				&pluginfakes.FakePluginRepo{
					GetLatestVersionsFunc: func(_ context.Context, pluginIDs []string, _ repo.CompatOpts) (map[string]string, error) {
						versions := map[string]string{}
						for _, pluginID := range pluginIDs {
							versions[pluginID] = tt.latestVersion
						}
						return versions, nil
					},
				},
				pluginchecker.ProvideService(
					provisionedplugins.NewNoop(),
					&pluginchecker.FakePluginPreinstall{},
				),
			)
			require.NoError(t, err)

			t.Cleanup(func() {
				s.StopAsync()
				ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
				defer cancel()
				err := s.AwaitTerminated(ctx)
				if tt.shouldThrowError {
					require.ErrorContains(t, err, "Failed to install plugin")
					return
				}
				require.NoError(t, err)
			})

			err = s.StartAsync(t.Context())
			require.NoError(t, err)
			err = s.AwaitRunning(t.Context())
			if tt.shouldThrowError {
				require.ErrorContains(t, err, "Failed to install plugin")
				return
			}
			require.NoError(t, err)

			<-s.installComplete

			if tt.shouldInstall {
				expectedInstalled := 0
				expectedInstalledFromURL := 0
				allPluginsToInstall := append(tt.pluginsToInstallSync, tt.pluginsToInstall...)
				for _, plugin := range allPluginsToInstall {
					expectedFailed := slices.Contains(tt.pluginsToFail, plugin.ID)
					if expectedFailed {
						continue
					}
					if plugin.URL != "" {
						expectedInstalledFromURL++
					} else {
						expectedInstalled++
					}
				}
				require.Equal(t, expectedInstalled, installed)
				require.Equal(t, expectedInstalledFromURL, installedFromURL)
			}
		})
	}
}

type statusErr int

func (e statusErr) Error() string   { return http.StatusText(int(e)) }
func (e statusErr) StatusCode() int { return int(e) }

var (
	_ statusError = repo.ErrResponse4xx{}
	_ statusError = repo.ErrResponse5xx{}
)

func TestService_VersionCheck(t *testing.T) {
	preinstall := []setting.InstallPlugin{
		{ID: "outdated"},
		{ID: "current"},
		{ID: "next-major"},
		{ID: "unlisted"},
		{ID: "pinned", Version: "1.1.0"},
		{ID: "from-url", URL: "https://example.com/from-url.zip"},
		{ID: "missing"},
		{ID: "missing-unlisted"},
	}
	installed := map[string]string{"outdated": "1.0.0", "current": "2.0.0", "next-major": "1.0.0", "unlisted": "1.0.0", "pinned": "1.0.0", "from-url": "1.0.0"}
	latestVersions := map[string]string{"outdated": "1.2.0", "current": "2.0.0", "next-major": "2.0.0", "missing": "3.1.0"}
	allUnpinned := []string{"current", "missing", "missing-unlisted", "next-major", "outdated", "unlisted"}
	unsupported := map[string]error{
		"outdated@1.2.0": repo.ErrVersionUnsupported("outdated", "1.2.0", "linux-arm"),
		"missing@3.1.0":  repo.ErrVersionUnsupported("missing", "3.1.0", "linux-arm"),
	}

	tests := []struct {
		name        string
		preinstall  []setting.InstallPlugin
		autoUpdate  bool
		failOnErr   bool
		checkErr    error
		addErrs     map[string]error
		newest      map[string]string
		lookupErr   error
		wantChecked [][]string
		wantLookups []string
		wantAdded   []string
	}{
		{
			name:        "checks all unpinned plugins in one request and installs the versions found",
			autoUpdate:  true,
			wantChecked: [][]string{allUnpinned},
			wantAdded:   []string{"outdated@1.2.0", "pinned@1.1.0", "from-url@", "missing@3.1.0", "missing-unlisted@"},
		},
		{
			name:        "only checks missing plugins when auto update is disabled",
			wantChecked: [][]string{{"missing", "missing-unlisted"}},
			wantAdded:   []string{"pinned@1.1.0", "missing@3.1.0", "missing-unlisted@"},
		},
		{
			name:        "does not check versions when no plugin needs one",
			preinstall:  []setting.InstallPlugin{{ID: "current"}, {ID: "pinned", Version: "1.1.0"}, {ID: "from-url", URL: "https://example.com/from-url.zip"}},
			wantChecked: nil,
			wantAdded:   []string{"pinned@1.1.0"},
		},
		{
			name:        "installs missing plugins without a version when the check fails",
			autoUpdate:  true,
			checkErr:    errors.New("connection refused"),
			wantChecked: [][]string{allUnpinned},
			wantAdded:   []string{"pinned@1.1.0", "from-url@", "missing@", "missing-unlisted@"},
		},
		{
			name:        "backs off when grafana.com rate limits the check",
			autoUpdate:  true,
			checkErr:    statusErr(http.StatusTooManyRequests),
			wantChecked: [][]string{allUnpinned},
			wantAdded:   []string{"from-url@"},
		},
		{
			name:        "backs off when grafana.com fails the check",
			autoUpdate:  true,
			checkErr:    statusErr(http.StatusServiceUnavailable),
			wantChecked: [][]string{allUnpinned},
			wantAdded:   []string{"from-url@"},
		},
		{
			name:        "backs off after grafana.com fails an install",
			autoUpdate:  true,
			addErrs:     map[string]error{"outdated@1.2.0": statusErr(http.StatusBadGateway)},
			wantChecked: [][]string{allUnpinned},
			wantAdded:   []string{"outdated@1.2.0", "from-url@"},
		},
		{
			name:        "does not back off when a plugin URL fails",
			autoUpdate:  true,
			addErrs:     map[string]error{"from-url@": statusErr(http.StatusBadGateway)},
			wantChecked: [][]string{allUnpinned},
			wantAdded:   []string{"outdated@1.2.0", "pinned@1.1.0", "from-url@", "missing@3.1.0", "missing-unlisted@"},
		},
		{
			name:        "keeps installing required plugins in sync mode",
			autoUpdate:  true,
			failOnErr:   true,
			checkErr:    statusErr(http.StatusTooManyRequests),
			wantChecked: [][]string{allUnpinned},
			wantAdded:   []string{"pinned@1.1.0", "from-url@", "missing@", "missing-unlisted@"},
		},
		{
			name:        "falls back to the newest build for this system when the version found has none",
			autoUpdate:  true,
			addErrs:     unsupported,
			newest:      map[string]string{"outdated": "1.1.0"},
			wantChecked: [][]string{allUnpinned},
			wantLookups: []string{"outdated@"},
			wantAdded:   []string{"outdated@1.2.0", "outdated@1.1.0", "pinned@1.1.0", "from-url@", "missing@3.1.0", "missing@", "missing-unlisted@"},
		},
		{
			name:        "keeps an installed plugin when the newest build for this system is the version that failed",
			autoUpdate:  true,
			failOnErr:   true,
			addErrs:     unsupported,
			newest:      map[string]string{"outdated": "1.2.0"},
			wantChecked: [][]string{allUnpinned},
			wantLookups: []string{"outdated@"},
			wantAdded:   []string{"outdated@1.2.0", "pinned@1.1.0", "from-url@", "missing@3.1.0", "missing@", "missing-unlisted@"},
		},
		{
			name:        "keeps an installed plugin when the newest build for this system is a new major",
			autoUpdate:  true,
			failOnErr:   true,
			addErrs:     unsupported,
			newest:      map[string]string{"outdated": "2.0.0"},
			wantChecked: [][]string{allUnpinned},
			wantLookups: []string{"outdated@"},
			wantAdded:   []string{"outdated@1.2.0", "pinned@1.1.0", "from-url@", "missing@3.1.0", "missing@", "missing-unlisted@"},
		},
		{
			name:        "keeps an installed plugin when looking up the newest build for this system fails",
			autoUpdate:  true,
			addErrs:     unsupported,
			lookupErr:   errors.New("connection refused"),
			wantChecked: [][]string{allUnpinned},
			wantLookups: []string{"outdated@"},
			wantAdded:   []string{"outdated@1.2.0", "pinned@1.1.0", "from-url@", "missing@3.1.0", "missing@", "missing-unlisted@"},
		},
		{
			name:        "backs off when grafana.com rate limits the fallback lookup",
			autoUpdate:  true,
			addErrs:     unsupported,
			lookupErr:   statusErr(http.StatusTooManyRequests),
			wantChecked: [][]string{allUnpinned},
			wantLookups: []string{"outdated@"},
			wantAdded:   []string{"outdated@1.2.0", "from-url@"},
		},
		{
			name:        "keeps installing required plugins in sync mode when grafana.com fails the fallback lookup",
			autoUpdate:  true,
			failOnErr:   true,
			addErrs:     unsupported,
			lookupErr:   statusErr(http.StatusServiceUnavailable),
			wantChecked: [][]string{allUnpinned},
			wantLookups: []string{"outdated@"},
			wantAdded:   []string{"outdated@1.2.0", "pinned@1.1.0", "from-url@", "missing@3.1.0", "missing@", "missing-unlisted@"},
		},
		{
			name:        "does not fall back from a pinned version",
			autoUpdate:  true,
			addErrs:     map[string]error{"pinned@1.1.0": repo.ErrVersionUnsupported("pinned", "1.1.0", "linux-arm")},
			newest:      map[string]string{"pinned": "1.2.0"},
			wantChecked: [][]string{allUnpinned},
			wantAdded:   []string{"outdated@1.2.0", "pinned@1.1.0", "from-url@", "missing@3.1.0", "missing-unlisted@"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			preg := registry.NewInMemory()
			for id, version := range installed {
				require.NoError(t, preg.Add(t.Context(), &plugins.Plugin{JSONData: plugins.JSONData{ID: id, Info: plugins.Info{Version: version}}}))
			}
			store, err := pluginstore.NewPluginStoreForTest(t, preg, &pluginfakes.FakeLoader{}, &pluginfakes.FakeSourceRegistry{})
			require.NoError(t, err)

			var checked [][]string
			var lookups []string
			var added []string
			s, err := ProvideService(
				&setting.Cfg{BuildVersion: "13.0.0", PreinstallAutoUpdate: tt.autoUpdate},
				store,
				&pluginfakes.FakePluginInstaller{
					AddFunc: func(_ context.Context, pluginID, version string, _ plugins.AddOpts) error {
						added = append(added, pluginID+"@"+version)
						return tt.addErrs[pluginID+"@"+version]
					},
				},
				prometheus.NewRegistry(),
				&pluginfakes.FakePluginRepo{
					GetLatestVersionsFunc: func(_ context.Context, pluginIDs []string, opts repo.CompatOpts) (map[string]string, error) {
						grafanaVersion, _ := opts.GrafanaVersion()
						require.Equal(t, "13.0.0", grafanaVersion)
						checked = append(checked, slices.Sorted(slices.Values(pluginIDs)))
						return latestVersions, tt.checkErr
					},
					GetPluginArchiveInfoFunc: func(_ context.Context, pluginID, version string, opts repo.CompatOpts) (*repo.PluginArchiveInfo, error) {
						require.Equal(t, repo.NewCompatOpts("13.0.0", runtime.GOOS, runtime.GOARCH), opts)
						lookups = append(lookups, pluginID+"@"+version)
						if tt.lookupErr != nil {
							return nil, tt.lookupErr
						}
						return &repo.PluginArchiveInfo{Version: tt.newest[pluginID]}, nil
					},
					PluginVersionFunc: func(_ context.Context, pluginID, _ string, _ repo.CompatOpts) (repo.VersionData, error) {
						t.Errorf("unexpected per plugin lookup for %s", pluginID)
						return repo.VersionData{}, errors.New("unexpected lookup")
					},
				},
				pluginchecker.ProvideService(provisionedplugins.NewNoop(), &pluginchecker.FakePluginPreinstall{}),
			)
			require.NoError(t, err)

			toInstall := preinstall
			if tt.preinstall != nil {
				toInstall = tt.preinstall
			}
			require.NoError(t, s.installPlugins(t.Context(), toInstall, tt.failOnErr))
			require.Equal(t, tt.wantChecked, checked)
			require.Equal(t, tt.wantLookups, lookups)
			require.Equal(t, tt.wantAdded, added)
		})
	}
}

func TestService_VersionCheckWithGrafanaCom(t *testing.T) {
	tests := []struct {
		status    int
		wantAdded []string
	}{
		{status: http.StatusOK, wantAdded: []string{"installed@1.1.0", "missing@2.0.0"}},
		{status: http.StatusTooManyRequests},
		{status: http.StatusServiceUnavailable},
	}

	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			var reqs []*http.Request
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reqs = append(reqs, r.Clone(r.Context()))
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(`[{"slug": "installed", "version": "1.1.0"}, {"slug": "missing", "version": "2.0.0"}]`))
			}))
			t.Cleanup(srv.Close)

			preg := registry.NewInMemory()
			require.NoError(t, preg.Add(t.Context(), &plugins.Plugin{JSONData: plugins.JSONData{ID: "installed", Info: plugins.Info{Version: "1.0.0"}}}))
			store, err := pluginstore.NewPluginStoreForTest(t, preg, &pluginfakes.FakeLoader{}, &pluginfakes.FakeSourceRegistry{})
			require.NoError(t, err)

			var added []string
			s, err := ProvideService(
				&setting.Cfg{BuildVersion: "13.0.0", PreinstallAutoUpdate: true},
				store,
				&pluginfakes.FakePluginInstaller{
					AddFunc: func(_ context.Context, pluginID, version string, _ plugins.AddOpts) error {
						added = append(added, pluginID+"@"+version)
						return nil
					},
				},
				prometheus.NewRegistry(),
				repo.NewManager(repo.ManagerCfg{BaseURL: srv.URL, Logger: pluginslog.NewTestPrettyLogger()}),
				pluginchecker.ProvideService(provisionedplugins.NewNoop(), &pluginchecker.FakePluginPreinstall{}),
			)
			require.NoError(t, err)

			installs := func() float64 {
				return testutil.ToFloat64(installRequestCounter.WithLabelValues("installed", "1.1.0")) + testutil.ToFloat64(installRequestCounter.WithLabelValues("missing", "2.0.0"))
			}
			before := installs()

			require.NoError(t, s.installPlugins(t.Context(), []setting.InstallPlugin{{ID: "installed"}, {ID: "missing"}}, false))
			require.Equal(t, tt.wantAdded, added)
			require.Equal(t, before+float64(len(tt.wantAdded)), installs())
			require.Len(t, reqs, 1)
			require.Equal(t, "/versioncheck", reqs[0].URL.Path)
			require.Equal(t, "installed,missing", reqs[0].URL.Query().Get("slugIn"))
			require.Equal(t, "13.0.0", reqs[0].URL.Query().Get("grafanaVersion"))
			require.Equal(t, "preinstall", reqs[0].Header.Get("grafana-origin"))
		})
	}
}
