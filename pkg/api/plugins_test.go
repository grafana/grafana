package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/api/dtos"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/log/logtest"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/auth"
	"github.com/grafana/grafana/pkg/plugins/config"
	"github.com/grafana/grafana/pkg/plugins/manager/filestore"
	"github.com/grafana/grafana/pkg/plugins/manager/pluginfakes"
	"github.com/grafana/grafana/pkg/plugins/manager/registry"
	"github.com/grafana/grafana/pkg/plugins/manager/signature"
	"github.com/grafana/grafana/pkg/plugins/manager/signature/statickey"
	"github.com/grafana/grafana/pkg/plugins/pluginassets/modulehash"
	"github.com/grafana/grafana/pkg/plugins/pluginerrs"
	"github.com/grafana/grafana/pkg/plugins/pluginscdn"
	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/acimpl"
	"github.com/grafana/grafana/pkg/services/accesscontrol/actest"
	"github.com/grafana/grafana/pkg/services/authn"
	"github.com/grafana/grafana/pkg/services/authn/authntest"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/org/orgtest"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginaccesscontrol"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginassets"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginchecker"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/provisionedplugins"
	"github.com/grafana/grafana/pkg/services/secrets/kvstore"
	"github.com/grafana/grafana/pkg/services/updatemanager"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/web"
	"github.com/grafana/grafana/pkg/web/webtest"
)

func Test_PluginsInstallAndUninstall(t *testing.T) {
	canInstall := []ac.Permission{{Action: pluginaccesscontrol.ActionInstall}}
	cannotInstall := []ac.Permission{{Action: "plugins:cannotinstall"}}

	pluginID := ""
	localOrg := int64(1)
	globalOrg := int64(ac.GlobalOrgID)

	type testCase struct {
		expectedCode                     int
		permissionOrg                    int64
		permissions                      []ac.Permission
		pluginAdminEnabled               bool
		pluginAdminExternalManageEnabled bool
		singleOrganization               bool
		preInstalledPlugin               bool
	}
	tcs := []testCase{
		{expectedCode: http.StatusOK, permissionOrg: globalOrg, permissions: canInstall, pluginAdminEnabled: true, pluginAdminExternalManageEnabled: true},
		{expectedCode: http.StatusNotFound, permissionOrg: globalOrg, permissions: canInstall, pluginAdminEnabled: false, pluginAdminExternalManageEnabled: true},
		{expectedCode: http.StatusNotFound, permissionOrg: globalOrg, permissions: canInstall, pluginAdminEnabled: false, pluginAdminExternalManageEnabled: false},
		{expectedCode: http.StatusForbidden, permissionOrg: globalOrg, permissions: cannotInstall, pluginAdminEnabled: true, pluginAdminExternalManageEnabled: false},
		{expectedCode: http.StatusOK, permissionOrg: globalOrg, permissions: canInstall, pluginAdminEnabled: true, pluginAdminExternalManageEnabled: false},
		{expectedCode: http.StatusForbidden, permissionOrg: localOrg, permissions: canInstall, pluginAdminEnabled: true, pluginAdminExternalManageEnabled: false},
		{expectedCode: http.StatusForbidden, permissionOrg: localOrg, permissions: cannotInstall, pluginAdminEnabled: true, pluginAdminExternalManageEnabled: false, singleOrganization: true},
		{expectedCode: http.StatusOK, permissionOrg: localOrg, permissions: canInstall, pluginAdminEnabled: true, pluginAdminExternalManageEnabled: false, singleOrganization: true},
		{expectedCode: http.StatusConflict, permissionOrg: globalOrg, permissions: canInstall, pluginAdminEnabled: true, pluginAdminExternalManageEnabled: false, preInstalledPlugin: true},
	}

	testName := func(action string, tc testCase) string {
		return fmt.Sprintf("%s request returns %d when adminEnabled: %t, externalEnabled: %t, permissions: %d: %s, single_org: %t",
			action, tc.expectedCode, tc.pluginAdminEnabled, tc.pluginAdminExternalManageEnabled, tc.permissionOrg, tc.permissions[0].Action, tc.singleOrganization)
	}

	for _, tc := range tcs {
		pluginID = "grafana-test-datasource"
		if tc.preInstalledPlugin {
			pluginID = "grafana-preinstalled-datasource"
		}
		server := SetupAPITestServer(t, func(hs *HTTPServer) {
			hs.Cfg = setting.NewCfg()
			hs.Cfg.PluginAdminEnabled = tc.pluginAdminEnabled
			hs.Cfg.PluginAdminExternalManageEnabled = tc.pluginAdminExternalManageEnabled
			hs.Cfg.RBAC.SingleOrganization = tc.singleOrganization
			hs.Cfg.PreinstallPluginsAsync = []setting.InstallPlugin{{ID: "grafana-preinstalled-datasource", Version: "1.0.0"}}

			hs.orgService = &orgtest.FakeOrgService{ExpectedOrg: &org.Org{}}
			hs.accesscontrolService = &actest.FakeService{}

			hs.pluginInstaller = NewFakePluginInstaller()
			hs.pluginFileStore = &pluginfakes.FakePluginFileStore{}
			hs.pluginStore = pluginstore.NewFakePluginStore(pluginstore.Plugin{
				JSONData: plugins.JSONData{
					ID: pluginID,
				},
			})
			hs.pluginPreinstall = pluginchecker.ProvidePreinstall(hs.Cfg)

			expectedIdentity := &authn.Identity{
				OrgID:       tc.permissionOrg,
				Permissions: map[int64]map[string][]string{},
				OrgRoles:    map[int64]org.RoleType{},
			}
			expectedIdentity.Permissions[tc.permissionOrg] = ac.GroupScopesByActionContext(t.Context(), tc.permissions)
			hs.authnService = &authntest.FakeService{
				ExpectedIdentity: expectedIdentity,
			}

			hs.log = log.NewNopLogger()
		})

		t.Run(testName("Install", tc), func(t *testing.T) {
			input := strings.NewReader(`{"version": "1.0.2"}`)
			endpoint := fmt.Sprintf("/api/plugins/%s/install", pluginID)
			req := webtest.RequestWithSignedInUser(server.NewPostRequest(endpoint, input), userWithPermissions(tc.permissionOrg, tc.permissions))
			res, err := server.SendJSON(req)
			require.NoError(t, err)
			require.Equal(t, tc.expectedCode, res.StatusCode)
			require.NoError(t, res.Body.Close())
		})

		t.Run(testName("Uninstall", tc), func(t *testing.T) {
			input := strings.NewReader("{ }")
			endpoint := fmt.Sprintf("/api/plugins/%s/uninstall", pluginID)
			req := webtest.RequestWithSignedInUser(server.NewPostRequest(endpoint, input), userWithPermissions(tc.permissionOrg, tc.permissions))
			res, err := server.SendJSON(req)
			require.NoError(t, err)
			require.Equal(t, tc.expectedCode, res.StatusCode)
			require.NoError(t, res.Body.Close())
		})
	}
}

func Test_GetPluginAssetCDNRedirect(t *testing.T) {
	const cdnPluginID = "cdn-plugin"
	const nonCDNPluginID = "non-cdn-plugin"
	t.Run("Plugin CDN asset redirect", func(t *testing.T) {
		cdnPlugin := &plugins.Plugin{
			JSONData: plugins.JSONData{ID: cdnPluginID, Info: plugins.Info{Version: "1.0.0"}},
		}
		nonCdnPlugin := &plugins.Plugin{
			JSONData: plugins.JSONData{ID: nonCDNPluginID, Info: plugins.Info{Version: "2.0.0"}},
		}
		registry := &pluginfakes.FakePluginRegistry{
			Store: map[string]*plugins.Plugin{
				cdnPluginID:    cdnPlugin,
				nonCDNPluginID: nonCdnPlugin,
			},
		}
		cfg := setting.NewCfg()
		cfg.PluginsCDNURLTemplate = "https://cdn.example.com"
		cfg.PluginSettings = map[string]map[string]string{
			cdnPluginID: {"cdn": "true"},
		}

		const cdnFolderBaseURL = "https://cdn.example.com/cdn-plugin/1.0.0/public/plugins/cdn-plugin"

		type tc struct {
			assetURL       string
			expRelativeURL string
		}
		for _, cas := range []tc{
			{"module.js", "module.js"},
			{"other/folder/file.js", "other/folder/file.js"},
			{"double////slashes/file.js", "double/slashes/file.js"},
			{"1.0.0/module.js", "module.js"},
			{"1.0.0/other/folder/file.js", "other/folder/file.js"},
			{"0.9.0/module.js", "0.9.0/module.js"},
		} {
			pluginAssetScenario(
				t,
				"When calling GET for a CDN plugin on",
				fmt.Sprintf("/public/plugins/%s/%s", cdnPluginID, cas.assetURL),
				"/public/plugins/:pluginId/*",
				cfg, registry, func(sc *scenarioContext) {
					// Get the prometheus metric (to test that the handler is instrumented correctly)
					counter := pluginsCDNFallbackRedirectRequests.With(prometheus.Labels{
						"plugin_id":      cdnPluginID,
						"plugin_version": "1.0.0",
					})

					// Encode the prometheus metric and get its value
					var m dto.Metric
					require.NoError(t, counter.Write(&m))
					before := m.Counter.GetValue()

					// Call handler
					callGetPluginAsset(sc)

					// Check redirect code + location
					require.Equal(t, http.StatusTemporaryRedirect, sc.resp.Code, "wrong status code")
					require.Equal(t, cdnFolderBaseURL+"/"+cas.expRelativeURL, sc.resp.Header().Get("Location"), "wrong location header")

					// Check metric
					require.NoError(t, counter.Write(&m))
					require.Equal(t, before+1, m.Counter.GetValue(), "prometheus metric not incremented")
				},
			)
		}
		pluginAssetScenario(
			t,
			"When calling GET for a non-CDN plugin on",
			fmt.Sprintf("/public/plugins/%s/%s", nonCDNPluginID, "module.js"),
			"/public/plugins/:pluginId/*",
			cfg, registry, func(sc *scenarioContext) {
				// Here the metric should not increment
				var m dto.Metric
				counter := pluginsCDNFallbackRedirectRequests.With(prometheus.Labels{
					"plugin_id":      nonCDNPluginID,
					"plugin_version": "2.0.0",
				})
				require.NoError(t, counter.Write(&m))
				require.Zero(t, m.Counter.GetValue())

				// Call handler
				callGetPluginAsset(sc)

				// 404 implies access to fs
				require.Equal(t, http.StatusNotFound, sc.resp.Code)
				require.Empty(t, sc.resp.Header().Get("Location"))

				// Ensure the metric did not change
				require.NoError(t, counter.Write(&m))
				require.Zero(t, m.Counter.GetValue())
			},
		)
	})
}

func Test_GetPluginAssets(t *testing.T) {
	pluginID := "test-plugin"
	pluginDir := "."
	tmpFile, err := os.CreateTemp(pluginDir, "")
	require.NoError(t, err)
	tmpFileInParentDir, err := os.CreateTemp("..", "")
	require.NoError(t, err)
	t.Cleanup(func() {
		err := os.RemoveAll(tmpFile.Name())
		require.NoError(t, err)
		err = os.RemoveAll(tmpFileInParentDir.Name())
		require.NoError(t, err)
	})
	expectedBody := "Plugin test"
	_, err = tmpFile.WriteString(expectedBody)
	require.NoError(t, err)

	requestedFile := filepath.Clean(tmpFile.Name())

	t.Run("Given a request for an existing plugin file", func(t *testing.T) {
		p := createPlugin(plugins.JSONData{ID: pluginID}, plugins.ClassExternal, plugins.NewLocalFS(filepath.Dir(requestedFile)))
		pluginRegistry := &pluginfakes.FakePluginRegistry{
			Store: map[string]*plugins.Plugin{
				p.ID: p,
			},
		}

		url := fmt.Sprintf("/public/plugins/%s/%s", pluginID, requestedFile)
		pluginAssetScenario(t, "When calling GET on", url, "/public/plugins/:pluginId/*",
			setting.NewCfg(), pluginRegistry, func(sc *scenarioContext) {
				callGetPluginAsset(sc)

				require.Equal(t, 200, sc.resp.Code)
				require.Equal(t, expectedBody, sc.resp.Body.String())
			})
	})

	t.Run("Given a request for a relative path", func(t *testing.T) {
		p := createPlugin(plugins.JSONData{ID: pluginID}, plugins.ClassExternal, plugins.NewFakeFS())
		pluginRegistry := &pluginfakes.FakePluginRegistry{
			Store: map[string]*plugins.Plugin{
				p.ID: p,
			},
		}

		url := fmt.Sprintf("/public/plugins/%s/%s", pluginID, tmpFileInParentDir.Name())
		pluginAssetScenario(t, "When calling GET on", url, "/public/plugins/:pluginId/*",
			setting.NewCfg(), pluginRegistry, func(sc *scenarioContext) {
				callGetPluginAsset(sc)

				require.Equal(t, 404, sc.resp.Code)
			})
	})

	t.Run("Given a request for an existing plugin file that is not listed as a signature covered file", func(t *testing.T) {
		p := createPlugin(plugins.JSONData{ID: pluginID}, plugins.ClassCore, plugins.NewLocalFS(filepath.Dir(requestedFile)))
		pluginRegistry := &pluginfakes.FakePluginRegistry{
			Store: map[string]*plugins.Plugin{
				p.ID: p,
			},
		}

		url := fmt.Sprintf("/public/plugins/%s/%s", pluginID, requestedFile)
		pluginAssetScenario(t, "When calling GET on", url, "/public/plugins/:pluginId/*",
			setting.NewCfg(), pluginRegistry, func(sc *scenarioContext) {
				callGetPluginAsset(sc)

				require.Equal(t, 200, sc.resp.Code)
				assert.Equal(t, expectedBody, sc.resp.Body.String())
			})
	})

	t.Run("Given a request for an non-existing plugin file", func(t *testing.T) {
		p := createPlugin(plugins.JSONData{ID: pluginID}, plugins.ClassExternal, plugins.NewFakeFS())
		service := &pluginfakes.FakePluginRegistry{
			Store: map[string]*plugins.Plugin{
				p.ID: p,
			},
		}

		requestedFile := "nonExistent"
		url := fmt.Sprintf("/public/plugins/%s/%s", pluginID, requestedFile)
		pluginAssetScenario(t, "When calling GET on", url, "/public/plugins/:pluginId/*",
			setting.NewCfg(), service, func(sc *scenarioContext) {
				callGetPluginAsset(sc)

				var respJson map[string]any
				err := json.NewDecoder(sc.resp.Body).Decode(&respJson)
				require.NoError(t, err)
				require.Equal(t, 404, sc.resp.Code)
				require.Equal(t, "Plugin file not found", respJson["message"])
			})
	})

	t.Run("Given a request for an non-existing plugin", func(t *testing.T) {
		requestedFile := "nonExistent"
		url := fmt.Sprintf("/public/plugins/%s/%s", pluginID, requestedFile)
		pluginAssetScenario(t, "When calling GET on", url, "/public/plugins/:pluginId/*",
			setting.NewCfg(), pluginfakes.NewFakePluginRegistry(), func(sc *scenarioContext) {
				callGetPluginAsset(sc)

				var respJson map[string]any
				err := json.NewDecoder(sc.resp.Body).Decode(&respJson)
				require.NoError(t, err)
				require.Equal(t, 404, sc.resp.Code)
				require.Equal(t, "Plugin not found", respJson["message"])
			})
	})
}

func Test_GetPluginAssets_CacheHeaders(t *testing.T) {
	pluginDir := t.TempDir()
	moduleContent := "module content"
	require.NoError(t, os.WriteFile(filepath.Join(pluginDir, "module.js"), []byte(moduleContent), 0o600))
	chunkContent := "chunk content"
	require.NoError(t, os.WriteFile(filepath.Join(pluginDir, "chunk.js"), []byte(chunkContent), 0o600))
	weakETag := func(content string) string {
		sum := sha256.Sum256([]byte(content))
		return `W/"` + hex.EncodeToString(sum[:]) + `"`
	}
	moduleETag := weakETag(moduleContent)
	expectedETags := map[string]string{
		"module.js": moduleETag,
		"chunk.js":  weakETag(chunkContent),
	}

	tcs := []struct {
		name                 string
		env                  string
		version              string
		file                 string
		rawQuery             string
		ifNoneMatch          string
		expectedStatus       int
		expectedCacheControl string
	}{
		{
			name:                 "module.js with matching _cache keeps public cache",
			env:                  setting.Prod,
			version:              "1.2.3",
			file:                 "module.js",
			rawQuery:             "_cache=1.2.3",
			expectedStatus:       http.StatusOK,
			expectedCacheControl: "public, max-age=3600",
		},
		{
			name:                 "module.js without _cache keeps public cache",
			env:                  setting.Prod,
			version:              "1.2.3",
			file:                 "module.js",
			expectedStatus:       http.StatusOK,
			expectedCacheControl: "public, max-age=3600",
		},
		{
			name:                 "module.js with different _cache is not stored",
			env:                  setting.Prod,
			version:              "1.2.3",
			file:                 "module.js",
			rawQuery:             "_cache=1.2.4",
			expectedStatus:       http.StatusOK,
			expectedCacheControl: "no-store",
		},
		{
			name:                 "module.js with different _cache in dev mode is not stored",
			env:                  setting.Dev,
			version:              "1.2.3",
			file:                 "module.js",
			rawQuery:             "_cache=1.2.4",
			expectedStatus:       http.StatusOK,
			expectedCacheControl: "no-store",
		},
		{
			name:                 "module.js with matching _cache in dev mode keeps dev headers",
			env:                  setting.Dev,
			version:              "1.2.3",
			file:                 "module.js",
			rawQuery:             "_cache=1.2.3",
			expectedStatus:       http.StatusOK,
			expectedCacheControl: "max-age=0, must-revalidate, no-cache",
		},
		{
			// The frontend uses encodeURI, which does not encode "+".
			name:                 "module.js with unencoded plus in matching _cache keeps public cache",
			env:                  setting.Prod,
			version:              "1.2.3+build.1",
			file:                 "module.js",
			rawQuery:             "_cache=1.2.3+build.1",
			expectedStatus:       http.StatusOK,
			expectedCacheControl: "public, max-age=3600",
		},
		{
			name:                 "module.js with encoded plus in matching _cache keeps public cache",
			env:                  setting.Prod,
			version:              "1.2.3+build.1",
			file:                 "module.js",
			rawQuery:             "_cache=1.2.3%2Bbuild.1",
			expectedStatus:       http.StatusOK,
			expectedCacheControl: "public, max-age=3600",
		},
		{
			// Without a version the frontend sends a page load timestamp.
			name:                 "module.js of a plugin without version keeps public cache",
			env:                  setting.Prod,
			version:              "",
			file:                 "module.js",
			rawQuery:             "_cache=1734500000000",
			expectedStatus:       http.StatusOK,
			expectedCacheControl: "public, max-age=3600",
		},
		{
			name:                 "other file with different _cache keeps public cache",
			env:                  setting.Prod,
			version:              "1.2.3",
			file:                 "chunk.js",
			rawQuery:             "_cache=abcdef",
			expectedStatus:       http.StatusOK,
			expectedCacheControl: "public, max-age=3600",
		},
		{
			name:                 "module.js with matching ETag returns not modified",
			env:                  setting.Prod,
			version:              "1.2.3",
			file:                 "module.js",
			rawQuery:             "_cache=1.2.3",
			ifNoneMatch:          moduleETag,
			expectedStatus:       http.StatusNotModified,
			expectedCacheControl: "public, max-age=3600",
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			p := createPlugin(plugins.JSONData{ID: "test-plugin", Info: plugins.Info{Version: tc.version}},
				plugins.ClassExternal, plugins.NewLocalFS(pluginDir))
			pluginRegistry := &pluginfakes.FakePluginRegistry{
				Store: map[string]*plugins.Plugin{p.ID: p},
			}
			cfg := setting.NewCfg()
			cfg.Env = tc.env

			url := "/public/plugins/test-plugin/" + tc.file
			pluginAssetScenario(t, "When calling GET on", url, "/public/plugins/:pluginId/*", cfg, pluginRegistry,
				func(sc *scenarioContext) {
					sc.fakeReqWithParams("GET", sc.url, map[string]string{})
					sc.req.URL.RawQuery = tc.rawQuery
					if tc.ifNoneMatch != "" {
						sc.req.Header.Set("If-None-Match", tc.ifNoneMatch)
					}
					sc.exec()

					require.Equal(t, tc.expectedStatus, sc.resp.Code)
					assert.Equal(t, tc.expectedCacheControl, sc.resp.Header().Get("Cache-Control"))
					assert.Equal(t, expectedETags[tc.file], sc.resp.Header().Get("ETag"))
					if tc.expectedStatus == http.StatusOK {
						assert.NotEmpty(t, sc.resp.Body.String())
					}
				})
		})
	}
}

func Test_GetPluginAssets_Versioned(t *testing.T) {
	baseDir := t.TempDir()
	appDir := filepath.Join(baseDir, "app")
	childDir := filepath.Join(appDir, "datasource")
	require.NoError(t, os.MkdirAll(filepath.Join(appDir, "img"), 0o750))
	require.NoError(t, os.MkdirAll(childDir, 0o750))
	files := map[string]string{
		filepath.Join(appDir, "module.js"):       "app module",
		filepath.Join(appDir, "img", "logo.svg"): "app logo",
		filepath.Join(childDir, "module.js"):     "child module",
		filepath.Join(baseDir, "x"):              "outside the plugin",
	}
	for name, content := range files {
		require.NoError(t, os.WriteFile(name, []byte(content), 0o600))
	}
	weakETag := func(content string) string {
		sum := sha256.Sum256([]byte(content))
		return `W/"` + hex.EncodeToString(sum[:]) + `"`
	}

	tcs := []struct {
		name                 string
		appVersion           string
		env                  string
		url                  string
		expectedStatus       int
		expectedCacheControl string
		expectedBody         string
	}{
		{
			name:                 "matching version serves the file",
			appVersion:           "1.2.3",
			url:                  "/public/plugins/test-app/1.2.3/module.js",
			expectedStatus:       http.StatusOK,
			expectedCacheControl: "public, max-age=3600",
			expectedBody:         "app module",
		},
		{
			name:                 "matching version ignores a different _cache value",
			appVersion:           "1.2.3",
			url:                  "/public/plugins/test-app/1.2.3/module.js?_cache=1.2.2",
			expectedStatus:       http.StatusOK,
			expectedCacheControl: "public, max-age=3600",
			expectedBody:         "app module",
		},
		{
			name:                 "matching version serves a nested file",
			appVersion:           "1.2.3",
			url:                  "/public/plugins/test-app/1.2.3/img/logo.svg",
			expectedStatus:       http.StatusOK,
			expectedCacheControl: "public, max-age=3600",
			expectedBody:         "app logo",
		},
		{
			name:                 "matching version in dev mode keeps dev headers",
			appVersion:           "1.2.3",
			env:                  setting.Dev,
			url:                  "/public/plugins/test-app/1.2.3/module.js",
			expectedStatus:       http.StatusOK,
			expectedCacheControl: "max-age=0, must-revalidate, no-cache",
			expectedBody:         "app module",
		},
		{
			name:                 "version with plus serves the file",
			appVersion:           "1.2.3+build.1",
			url:                  "/public/plugins/test-app/1.2.3+build.1/module.js",
			expectedStatus:       http.StatusOK,
			expectedCacheControl: "public, max-age=3600",
			expectedBody:         "app module",
		},
		{
			name:                 "version that the node does not have is not found",
			appVersion:           "1.2.3",
			url:                  "/public/plugins/test-app/1.2.2/module.js",
			expectedStatus:       http.StatusNotFound,
			expectedCacheControl: "no-store",
		},
		{
			name:                 "plugin without version and a version-shaped path is not found",
			appVersion:           "",
			url:                  "/public/plugins/test-app/1.2.3/module.js",
			expectedStatus:       http.StatusNotFound,
			expectedCacheControl: "no-store",
		},
		{
			name:                 "version without a file is not found",
			appVersion:           "1.2.3",
			url:                  "/public/plugins/test-app/1.2.3/",
			expectedStatus:       http.StatusNotFound,
			expectedCacheControl: "no-store",
		},
		{
			name:                 "versioned path cannot leave the plugin directory",
			appVersion:           "1.2.3",
			url:                  "/public/plugins/test-app/1.2.3/../../x",
			expectedStatus:       http.StatusNotFound,
			expectedCacheControl: "no-store",
		},
		{
			name:                 "unversioned module.js keeps public cache",
			appVersion:           "1.2.3",
			url:                  "/public/plugins/test-app/module.js",
			expectedStatus:       http.StatusOK,
			expectedCacheControl: "public, max-age=3600",
			expectedBody:         "app module",
		},
		{
			name:                 "unversioned module.js with a different _cache value is not stored",
			appVersion:           "1.2.3",
			url:                  "/public/plugins/test-app/module.js?_cache=1.2.2",
			expectedStatus:       http.StatusOK,
			expectedCacheControl: "no-store",
			expectedBody:         "app module",
		},
		{
			name:                 "unversioned img/logo.svg keeps public cache",
			appVersion:           "1.2.3",
			url:                  "/public/plugins/test-app/img/logo.svg",
			expectedStatus:       http.StatusOK,
			expectedCacheControl: "public, max-age=3600",
			expectedBody:         "app logo",
		},
		{
			name:                 "unversioned missing file is not found",
			appVersion:           "1.2.3",
			url:                  "/public/plugins/test-app/missing.js",
			expectedStatus:       http.StatusNotFound,
			expectedCacheControl: "no-store",
		},
		{
			name:                 "child plugin with matching version serves its own file",
			appVersion:           "1.2.3",
			url:                  "/public/plugins/test-app-datasource/1.2.3/module.js",
			expectedStatus:       http.StatusOK,
			expectedCacheControl: "public, max-age=3600",
			expectedBody:         "child module",
		},
		{
			name:                 "child plugin with another version is not found",
			appVersion:           "1.2.3",
			url:                  "/public/plugins/test-app-datasource/1.2.2/module.js",
			expectedStatus:       http.StatusNotFound,
			expectedCacheControl: "no-store",
		},
		{
			name:                 "plugin that is not installed is not found",
			appVersion:           "1.2.3",
			url:                  "/public/plugins/other-app/1.2.3/module.js",
			expectedStatus:       http.StatusNotFound,
			expectedCacheControl: "no-store",
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			app := createPlugin(plugins.JSONData{ID: "test-app", Type: plugins.TypeApp, Info: plugins.Info{Version: tc.appVersion}},
				plugins.ClassExternal, plugins.NewLocalFS(appDir))
			// A child without its own version gets the parent's version when Grafana loads it.
			child := createPlugin(plugins.JSONData{ID: "test-app-datasource", Type: plugins.TypeDataSource, Info: plugins.Info{Version: tc.appVersion}},
				plugins.ClassExternal, plugins.NewLocalFS(childDir))
			child.Parent = app
			app.Children = []*plugins.Plugin{child}
			pluginRegistry := &pluginfakes.FakePluginRegistry{
				Store: map[string]*plugins.Plugin{app.ID: app, child.ID: child},
			}
			cfg := setting.NewCfg()
			cfg.Env = setting.Prod
			if tc.env != "" {
				cfg.Env = tc.env
			}

			pluginAssetScenario(t, "When calling GET on", tc.url, "/public/plugins/:pluginId/*", cfg, pluginRegistry,
				func(sc *scenarioContext) {
					sc.fakeReqNoAssertions("GET", sc.url).exec()

					require.Equal(t, tc.expectedStatus, sc.resp.Code)
					assert.Equal(t, tc.expectedCacheControl, sc.resp.Header().Get("Cache-Control"))
					if tc.expectedStatus == http.StatusOK {
						assert.Equal(t, tc.expectedBody, sc.resp.Body.String())
						assert.Equal(t, weakETag(tc.expectedBody), sc.resp.Header().Get("ETag"))
					} else {
						assert.NotContains(t, sc.resp.Body.String(), "outside the plugin")
						assert.Empty(t, sc.resp.Header().Get("ETag"))
					}
				})
		})
	}
}

func TestSplitPluginAssetVersion(t *testing.T) {
	tcs := []struct {
		path              string
		version           string
		expectedPath      string
		expectedVersioned bool
	}{
		{path: "1.2.3/module.js", version: "1.2.3", expectedPath: "module.js", expectedVersioned: true},
		{path: "/1.2.3/img/logo.svg", version: "1.2.3", expectedPath: "img/logo.svg", expectedVersioned: true},
		{path: "1.2.3/module.js", version: "", expectedPath: "1.2.3/module.js"},
		{path: "1.2.2/module.js", version: "1.2.3", expectedPath: "1.2.2/module.js"},
		{path: "img/logo.svg", version: "1.2.3", expectedPath: "img/logo.svg"},
		{path: "module.js", version: "1.2.3", expectedPath: "module.js"},
		{path: "1.2.3", version: "1.2.3", expectedPath: "1.2.3"},
		{path: "1.2.3/", version: "1.2.3", expectedPath: "1.2.3/"},
	}
	for _, tc := range tcs {
		t.Run(tc.version+" "+tc.path, func(t *testing.T) {
			assetPath, versioned := splitPluginAssetVersion(tc.path, tc.version)
			assert.Equal(t, tc.expectedPath, assetPath)
			assert.Equal(t, tc.expectedVersioned, versioned)
		})
	}
}

func Test_GetPluginAssets_VersionedPathIsCleaned(t *testing.T) {
	tcs := []struct {
		name             string
		url              string
		expectedFilename string
	}{
		{name: "parent of the plugin directory", url: "/public/plugins/test-plugin/1.2.3/../x", expectedFilename: "x"},
		{name: "two levels above the plugin directory", url: "/public/plugins/test-plugin/1.2.3/../../x", expectedFilename: "x"},
		{name: "encoded separators", url: "/public/plugins/test-plugin/1.2.3/..%2F..%2Fx", expectedFilename: "x"},
		{name: "another plugin directory", url: "/public/plugins/test-plugin/1.2.3/../other/secret.js", expectedFilename: filepath.Join("other", "secret.js")},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			p := createPlugin(plugins.JSONData{ID: "test-plugin", Info: plugins.Info{Version: "1.2.3"}},
				plugins.ClassExternal, plugins.NewFakeFS())
			store, err := pluginstore.NewPluginStoreForTest(&pluginfakes.FakePluginRegistry{
				Store: map[string]*plugins.Plugin{p.ID: p},
			}, &pluginfakes.FakeLoader{}, &pluginfakes.FakeSourceRegistry{})
			require.NoError(t, err)
			var requested []string
			hs := HTTPServer{
				Cfg:         setting.NewCfg(),
				pluginStore: store,
				pluginFileStore: &pluginfakes.FakePluginFileStore{
					FileFunc: func(ctx context.Context, pluginID, pluginVersion, filename string) (*plugins.File, error) {
						requested = append(requested, filename)
						return nil, plugins.ErrFileNotExist
					},
				},
				log:               log.NewNopLogger(),
				pluginsCDNService: pluginscdn.ProvideService(&config.PluginManagementCfg{}),
			}

			sc := setupScenarioContext(t, tc.url)
			sc.m.Get("/public/plugins/:pluginId/*", func(c *contextmodel.ReqContext) { hs.getPluginAssets(c) })
			sc.fakeReqNoAssertions("GET", sc.url).exec()

			require.Equal(t, http.StatusNotFound, sc.resp.Code)
			assert.Equal(t, "no-store", sc.resp.Header().Get("Cache-Control"))
			assert.Equal(t, []string{tc.expectedFilename}, requested)
		})
	}
}

func Test_GetPluginAssets_ServerErrorIsNotStored(t *testing.T) {
	p := createPlugin(plugins.JSONData{ID: "test-plugin", Info: plugins.Info{Version: "1.2.3"}},
		plugins.ClassExternal, plugins.NewFakeFS())
	store, err := pluginstore.NewPluginStoreForTest(&pluginfakes.FakePluginRegistry{
		Store: map[string]*plugins.Plugin{p.ID: p},
	}, &pluginfakes.FakeLoader{}, &pluginfakes.FakeSourceRegistry{})
	require.NoError(t, err)
	cfg := setting.NewCfg()
	hs := HTTPServer{
		Cfg:         cfg,
		pluginStore: store,
		pluginFileStore: &pluginfakes.FakePluginFileStore{
			FileFunc: func(ctx context.Context, pluginID, pluginVersion, filename string) (*plugins.File, error) {
				return nil, errors.New("disk error")
			},
		},
		log:               log.NewNopLogger(),
		pluginsCDNService: pluginscdn.ProvideService(&config.PluginManagementCfg{}),
	}

	sc := setupScenarioContext(t, "/public/plugins/test-plugin/1.2.3/module.js")
	sc.m.Get("/public/plugins/:pluginId/*", func(c *contextmodel.ReqContext) { hs.getPluginAssets(c) })
	sc.fakeReqNoAssertions("GET", sc.url).exec()

	require.Equal(t, http.StatusInternalServerError, sc.resp.Code)
	assert.Equal(t, "no-store", sc.resp.Header().Get("Cache-Control"))
}

func TestMakePluginResourceRequest(t *testing.T) {
	hs := HTTPServer{
		Cfg:          setting.NewCfg(),
		log:          log.New(),
		pluginClient: &fakePluginClient{},
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)

	resp := httptest.NewRecorder()
	pCtx := backend.PluginContext{}
	err := hs.makePluginResourceRequest(resp, req, pCtx)
	require.NoError(t, err)

	require.True(t, resp.Flushed, "response should be flushed after request is processed")

	res := resp.Result()
	require.NoError(t, res.Body.Close())
	require.Equal(t, http.StatusOK, res.StatusCode)
}

func TestMakePluginResourceRequestContentTypeUnique(t *testing.T) {
	// Ensures Content-Type is present only once, even if it's present with
	// a non-canonical key in the plugin response.

	// Test various upper/lower case combinations for content-type that may be returned by the plugin.
	for _, ctHeader := range []string{"content-type", "Content-Type", "CoNtEnT-TyPe"} {
		t.Run(ctHeader, func(t *testing.T) {
			hs := HTTPServer{
				Cfg: setting.NewCfg(),
				log: log.New(),
				pluginClient: &fakePluginClient{
					headers: map[string][]string{
						// This should be "overwritten" by the HTTP server
						ctHeader: {"application/json"},

						// Another header that should still be present
						"x-another": {"hello"},
					},
				},
			}
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			resp := httptest.NewRecorder()
			pCtx := backend.PluginContext{}
			err := hs.makePluginResourceRequest(resp, req, pCtx)
			require.NoError(t, err)

			require.True(t, resp.Flushed, "response should be flushed after request is processed")
			require.Len(t, resp.Header().Values("Content-Type"), 1, "should have 1 Content-Type header")
			require.Len(t, resp.Header().Values("x-another"), 1, "should have 1 X-Another header")
		})
	}
}

func TestMakePluginResourceRequestContentTypeEmpty(t *testing.T) {
	pluginClient := &fakePluginClient{
		statusCode: http.StatusNoContent,
	}
	hs := HTTPServer{
		Cfg:          setting.NewCfg(),
		log:          log.New(),
		pluginClient: pluginClient,
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	resp := httptest.NewRecorder()
	pCtx := backend.PluginContext{}
	err := hs.makePluginResourceRequest(resp, req, pCtx)
	// Go 1.26's httptest.ResponseRecorder.Write returns http.ErrBodyNotAllowed
	// for status codes that disallow a body (204, 304). The error is expected
	// because HTTPResponseSender unconditionally calls Write on the response.
	require.ErrorContains(t, err, "request method or response status code does not allow body")
	require.Zero(t, resp.Header().Get("Content-Type"))
}

func TestPluginMarkdown(t *testing.T) {
	t.Run("Plugin not installed returns error", func(t *testing.T) {
		pluginFileStore := &pluginfakes.FakePluginFileStore{
			FileFunc: func(ctx context.Context, pluginID, pluginVersion, filename string) (*plugins.File, error) {
				return nil, plugins.ErrPluginNotInstalled
			},
		}
		hs := HTTPServer{pluginFileStore: pluginFileStore}

		pluginID := "test-datasource"
		md, err := hs.pluginMarkdown(t.Context(), pluginID, "", "test")
		require.ErrorAs(t, err, &plugins.NotFoundError{PluginID: pluginID})
		require.Equal(t, []byte{}, md)
	})

	t.Run("File fetch will be retried using different casing if error occurs", func(t *testing.T) {
		var requestedFiles []string
		pluginFileStore := &pluginfakes.FakePluginFileStore{
			FileFunc: func(ctx context.Context, pluginID, pluginVersion, filename string) (*plugins.File, error) {
				requestedFiles = append(requestedFiles, filename)
				return nil, errors.New("some error")
			},
		}

		hs := HTTPServer{pluginFileStore: pluginFileStore}

		md, err := hs.pluginMarkdown(t.Context(), "", "", "reAdMe")
		require.NoError(t, err)
		require.Equal(t, []byte{}, md)
		require.Equal(t, []string{"README.md", "readme.md"}, requestedFiles)
	})

	t.Run("File fetch receive cleaned file paths", func(t *testing.T) {
		tcs := []struct {
			filePath string
			expected []string
		}{
			{
				filePath: "../../docs",
				expected: []string{"DOCS.md"},
			},
			{
				filePath: "/../../docs/../docs",
				expected: []string{"DOCS.md"},
			},
			{
				filePath: "readme.md/../../secrets",
				expected: []string{"SECRETS.md"},
			},
		}

		for _, tc := range tcs {
			data := []byte{123}
			var requestedFiles []string
			pluginFileStore := &pluginfakes.FakePluginFileStore{
				FileFunc: func(ctx context.Context, pluginID, pluginVersion, filename string) (*plugins.File, error) {
					requestedFiles = append(requestedFiles, filename)
					return &plugins.File{Content: data}, nil
				},
			}

			hs := HTTPServer{pluginFileStore: pluginFileStore}

			md, err := hs.pluginMarkdown(t.Context(), "test-datasource", "", tc.filePath)
			require.NoError(t, err)
			require.Equal(t, data, md)
			require.Equal(t, tc.expected, requestedFiles)
		}
	})

	t.Run("Non markdown file request returns an error", func(t *testing.T) {
		hs := HTTPServer{pluginFileStore: &pluginfakes.FakePluginFileStore{}}

		md, err := hs.pluginMarkdown(t.Context(), "", "", "test.json")
		require.ErrorIs(t, err, ErrUnexpectedFileExtension)
		require.Equal(t, []byte{}, md)
	})

	t.Run("Happy path", func(t *testing.T) {
		data := []byte{1, 2, 3}

		pluginFileStore := &pluginfakes.FakePluginFileStore{
			FileFunc: func(ctx context.Context, pluginID, pluginVersion, filename string) (*plugins.File, error) {
				return &plugins.File{Content: data}, nil
			},
		}

		hs := HTTPServer{pluginFileStore: pluginFileStore}

		md, err := hs.pluginMarkdown(t.Context(), "", "", "someFile")
		require.NoError(t, err)
		require.Equal(t, data, md)
	})
}

func callGetPluginAsset(sc *scenarioContext) {
	sc.fakeReqWithParams("GET", sc.url, map[string]string{}).exec()
}

func pluginAssetScenario(t *testing.T, desc string, url string, urlPattern string,
	cfg *setting.Cfg, pluginRegistry registry.Service, fn scenarioFunc) {
	t.Run(fmt.Sprintf("%s %s", desc, url), func(t *testing.T) {
		store, err := pluginstore.NewPluginStoreForTest(pluginRegistry, &pluginfakes.FakeLoader{}, &pluginfakes.FakeSourceRegistry{})
		require.NoError(t, err)

		hs := HTTPServer{
			Cfg:             cfg,
			pluginStore:     store,
			pluginFileStore: filestore.ProvideService(pluginRegistry),
			log:             log.NewNopLogger(),
			pluginsCDNService: pluginscdn.ProvideService(&config.PluginManagementCfg{
				PluginsCDNURLTemplate: cfg.PluginsCDNURLTemplate,
				PluginSettings:        cfg.PluginSettings,
			}),
		}

		sc := setupScenarioContext(t, url)
		sc.defaultHandler = func(c *contextmodel.ReqContext) {
			sc.context = c
			hs.getPluginAssets(c)
		}

		sc.m.Get(urlPattern, sc.defaultHandler)

		fn(sc)
	})
}

type fakePluginClient struct {
	plugins.Client

	req *backend.CallResourceRequest

	backend.QueryDataHandlerFunc

	statusCode int
	headers    map[string][]string
}

func (c *fakePluginClient) CallResource(_ context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	c.req = req

	statusCode := http.StatusOK
	if c.statusCode != 0 {
		statusCode = c.statusCode
	}

	// Go 1.26.0 follows RFC 7230 more strictly:
	// https://github.com/golang/go/blame/master/src/net/http/httptest/recorder.go#L113-L115
	var body []byte
	if statusCode != http.StatusNoContent && statusCode != http.StatusNotModified {
		var err error
		body, err = json.Marshal(map[string]any{
			"message": "hello",
		})
		if err != nil {
			return err
		}
	}

	return sender.Send(&backend.CallResourceResponse{
		Status:  statusCode,
		Headers: c.headers,
		Body:    body,
	})
}

func (c *fakePluginClient) QueryData(ctx context.Context, req *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
	if c.QueryDataHandlerFunc != nil {
		return c.QueryDataHandlerFunc.QueryData(ctx, req)
	}

	return backend.NewQueryDataResponse(), nil
}

func Test_PluginsList_AccessControl(t *testing.T) {
	p1 := createPlugin(plugins.JSONData{
		ID: "test-app", Type: "app", Name: "test-app",
		Info: plugins.Info{
			Version: "1.0.0",
		}}, plugins.ClassExternal, plugins.NewFakeFS())
	p2 := createPlugin(
		plugins.JSONData{ID: "mysql", Type: "datasource", Name: "MySQL",
			Info: plugins.Info{
				Author:      plugins.InfoLink{Name: "Grafana Labs", URL: "https://grafana.com"},
				Description: "Data source for MySQL databases",
			}}, plugins.ClassCore, plugins.NewFakeFS())

	pluginRegistry := &pluginfakes.FakePluginRegistry{
		Store: map[string]*plugins.Plugin{
			p1.ID: p1,
			p2.ID: p2,
		},
	}

	pluginSettings := pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{
		"test-app": {ID: 0, OrgID: 1, PluginID: "test-app", PluginVersion: "1.0.0", Enabled: true},
		"mysql":    {ID: 0, OrgID: 1, PluginID: "mysql", PluginVersion: "", Enabled: true}},
	}

	type testCase struct {
		desc            string
		permissions     []ac.Permission
		expectedCode    int
		expectedPlugins []string
	}
	tcs := []testCase{
		{
			desc:            "should only be able to list core plugins",
			permissions:     []ac.Permission{},
			expectedCode:    http.StatusOK,
			expectedPlugins: []string{"mysql"},
		},
		{
			desc:            "should be able to list core plugins and plugins user has permission to",
			permissions:     []ac.Permission{{Action: pluginaccesscontrol.ActionWrite, Scope: "plugins:id:test-app"}},
			expectedCode:    http.StatusOK,
			expectedPlugins: []string{"mysql", "test-app"},
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			server := SetupAPITestServer(t, func(hs *HTTPServer) {
				store, err := pluginstore.NewPluginStoreForTest(pluginRegistry, &pluginfakes.FakeLoader{}, &pluginfakes.FakeSourceRegistry{})
				require.NoError(t, err)

				hs.Cfg = setting.NewCfg()
				hs.PluginSettings = &pluginSettings
				hs.pluginStore = store
				hs.pluginFileStore = filestore.ProvideService(pluginRegistry)
				hs.pluginsUpdateChecker, err = updatemanager.ProvidePluginsService(
					hs.Cfg,
					hs.pluginStore,
					nil, // plugins.Installer
					tracing.InitializeTracerForTest(),
					kvstore.NewFakeFeatureToggles(t, true),
					pluginchecker.ProvideService(provisionedplugins.NewNoop(), &pluginchecker.FakePluginPreinstall{}),
				)
				require.NoError(t, err)
			})

			res, err := server.Send(webtest.RequestWithSignedInUser(server.NewGetRequest("/api/plugins"), userWithPermissions(1, tc.permissions)))
			require.NoError(t, err)
			var result dtos.PluginList
			require.NoError(t, json.NewDecoder(res.Body).Decode(&result))
			require.Len(t, result, len(tc.expectedPlugins))
			for _, plugin := range result {
				require.Contains(t, tc.expectedPlugins, plugin.Id)
			}
			assert.Equal(t, tc.expectedCode, res.StatusCode)
			require.NoError(t, res.Body.Close())
		})
	}
}

func Test_PluginsList_EmbeddedFilter(t *testing.T) {
	parentApp := createPlugin(plugins.JSONData{
		ID: "parent-app", Type: plugins.TypeApp, Name: "Parent App",
		Info: plugins.Info{Version: "1.0.0"},
	}, plugins.ClassExternal, plugins.NewFakeFS())

	embeddedDS := createPlugin(plugins.JSONData{
		ID: "embedded-ds", Type: plugins.TypeDataSource, Name: "Embedded Datasource",
		Info: plugins.Info{Version: "1.0.0"},
	}, plugins.ClassExternal, plugins.NewFakeFS())
	embeddedDS.IncludedInAppID = "parent-app"

	embeddedPanel := createPlugin(plugins.JSONData{
		ID: "embedded-panel", Type: plugins.TypePanel, Name: "Embedded Panel",
		Info: plugins.Info{Version: "1.0.0"},
	}, plugins.ClassExternal, plugins.NewFakeFS())
	embeddedPanel.IncludedInAppID = "parent-app"

	standaloneDS := createPlugin(plugins.JSONData{
		ID: "standalone-ds", Type: plugins.TypeDataSource, Name: "Standalone Datasource",
		Info: plugins.Info{Version: "1.0.0"},
	}, plugins.ClassCore, plugins.NewFakeFS())

	pluginRegistry := &pluginfakes.FakePluginRegistry{
		Store: map[string]*plugins.Plugin{
			parentApp.ID:     parentApp,
			embeddedDS.ID:    embeddedDS,
			embeddedPanel.ID: embeddedPanel,
			standaloneDS.ID:  standaloneDS,
		},
	}

	pluginSettings := pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{
		"parent-app":     {ID: 0, OrgID: 1, PluginID: "parent-app", PluginVersion: "1.0.0", Enabled: true},
		"embedded-ds":    {ID: 0, OrgID: 1, PluginID: "embedded-ds", PluginVersion: "1.0.0", Enabled: true},
		"embedded-panel": {ID: 0, OrgID: 1, PluginID: "embedded-panel", PluginVersion: "1.0.0", Enabled: true},
		"standalone-ds":  {ID: 0, OrgID: 1, PluginID: "standalone-ds", PluginVersion: "1.0.0", Enabled: true},
	}}

	type testCase struct {
		desc            string
		embeddedParam   string
		expectedPlugins []string
	}
	tcs := []testCase{
		{
			desc:            "no embedded filter returns all plugins",
			embeddedParam:   "",
			expectedPlugins: []string{"parent-app", "embedded-ds", "embedded-panel", "standalone-ds"},
		},
		{
			desc:            "embedded=0 excludes all embedded plugins",
			embeddedParam:   "0",
			expectedPlugins: []string{"parent-app", "standalone-ds"},
		},
		{
			desc:            "embedded=include-datasource includes embedded datasource but excludes embedded panel",
			embeddedParam:   "include-datasource",
			expectedPlugins: []string{"parent-app", "embedded-ds", "standalone-ds"},
		},
		{
			desc:            "embedded=include-panel includes embedded panel but excludes embedded datasource",
			embeddedParam:   "include-panel",
			expectedPlugins: []string{"parent-app", "embedded-panel", "standalone-ds"},
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			server := SetupAPITestServer(t, func(hs *HTTPServer) {
				store, err := pluginstore.NewPluginStoreForTest(pluginRegistry, &pluginfakes.FakeLoader{}, &pluginfakes.FakeSourceRegistry{})
				require.NoError(t, err)

				hs.Cfg = setting.NewCfg()
				hs.PluginSettings = &pluginSettings
				hs.pluginStore = store
				hs.pluginFileStore = filestore.ProvideService(pluginRegistry)
				hs.pluginsUpdateChecker, err = updatemanager.ProvidePluginsService(
					hs.Cfg,
					hs.pluginStore,
					nil,
					tracing.InitializeTracerForTest(),
					kvstore.NewFakeFeatureToggles(t, true),
					pluginchecker.ProvideService(provisionedplugins.NewNoop(), &pluginchecker.FakePluginPreinstall{}),
				)
				require.NoError(t, err)
			})

			url := "/api/plugins"
			if tc.embeddedParam != "" {
				url += "?embedded=" + tc.embeddedParam
			}

			res, err := server.Send(webtest.RequestWithSignedInUser(server.NewGetRequest(url), userWithPermissions(1, []ac.Permission{
				{Action: pluginaccesscontrol.ActionWrite, Scope: "plugins:id:parent-app"},
				{Action: pluginaccesscontrol.ActionWrite, Scope: "plugins:id:embedded-ds"},
				{Action: pluginaccesscontrol.ActionWrite, Scope: "plugins:id:embedded-panel"},
			})))
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, res.StatusCode)

			var result dtos.PluginList
			require.NoError(t, json.NewDecoder(res.Body).Decode(&result))
			require.NoError(t, res.Body.Close())

			resultIDs := make([]string, 0, len(result))
			for _, p := range result {
				resultIDs = append(resultIDs, p.Id)
			}
			require.ElementsMatch(t, tc.expectedPlugins, resultIDs)
		})
	}
}

func createPlugin(jd plugins.JSONData, class plugins.Class, files plugins.FS) *plugins.Plugin {
	return &plugins.Plugin{
		JSONData:        jd,
		Class:           class,
		FS:              files,
		LoadingStrategy: plugins.LoadingStrategyScript,
	}
}

func TestHTTPServer_hasPluginRequestedPermissions(t *testing.T) {
	pluginReg := pluginstore.Plugin{
		JSONData: plugins.JSONData{
			ID: "grafana-test-app",
			IAM: &auth.IAM{
				Permissions: []auth.Permission{{Action: ac.ActionUsersRead, Scope: ac.ScopeUsersAll}, {Action: ac.ActionUsersCreate}},
			},
		},
	}

	tests := []struct {
		name        string
		plugin      pluginstore.Plugin
		orgID       int64
		singleOrg   bool
		permissions map[int64]map[string][]string
		warnCount   int
	}{
		{
			name: "no warn if plugin has no registration",
			plugin: pluginstore.Plugin{
				JSONData: plugins.JSONData{
					ID: "grafana-test-app",
				},
			},
			warnCount: 0,
		},
		{
			name:   "warn if user does not have plugin permissions globally",
			plugin: pluginReg,
			orgID:  1,
			permissions: map[int64]map[string][]string{
				1: {ac.ActionUsersRead: {ac.ScopeUsersAll}, ac.ActionUsersCreate: {}},
			},
			warnCount: 1,
		},
		{
			name:   "no warn if user has plugin permissions globally",
			plugin: pluginReg,
			orgID:  0,
			permissions: map[int64]map[string][]string{
				0: {ac.ActionUsersRead: {ac.ScopeUsersAll}, ac.ActionUsersCreate: {}},
			},
			warnCount: 0,
		},
		{
			name:      "no warn if user has plugin permissions in single organization",
			plugin:    pluginReg,
			singleOrg: true,
			orgID:     1,
			permissions: map[int64]map[string][]string{
				1: {ac.ActionUsersRead: {ac.ScopeUsersAll}, ac.ActionUsersCreate: {}},
			},
			warnCount: 0,
		},
		{
			name:        "warn if user does not have all plugin permissions",
			plugin:      pluginReg,
			singleOrg:   true,
			orgID:       1,
			permissions: map[int64]map[string][]string{1: {ac.ActionUsersCreate: {}}},
			warnCount:   1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logger := &logtest.Fake{}
			hs := &HTTPServer{}
			httpReq, err := http.NewRequest(http.MethodGet, "", nil)
			require.NoError(t, err)

			hs.Cfg = setting.NewCfg()
			hs.Cfg.RBAC.SingleOrganization = tt.singleOrg
			hs.pluginStore = &pluginstore.FakePluginStore{
				PluginList: []pluginstore.Plugin{tt.plugin},
			}
			hs.log = logger
			hs.accesscontrolService = actest.FakeService{}
			hs.AccessControl = acimpl.ProvideAccessControl(featuremgmt.WithFeatures())

			expectedIdentity := &authn.Identity{
				OrgID:       tt.orgID,
				Permissions: tt.permissions,
			}
			hs.authnService = &authntest.FakeService{
				ExpectedIdentity: expectedIdentity,
			}

			c := &contextmodel.ReqContext{
				Context:      &web.Context{Req: httpReq},
				SignedInUser: &user.SignedInUser{OrgID: tt.orgID, Permissions: tt.permissions},
			}
			hs.hasPluginRequestedPermissions(c, "grafana-test-app")

			assert.Equal(t, tt.warnCount, logger.WarnLogs.Calls)
		})
	}
}

func Test_PluginsSettings(t *testing.T) {
	pID := "test-datasource"
	p1 := createPlugin(plugins.JSONData{
		ID: pID, Type: "datasource", Name: pID,
		Info: plugins.Info{
			Version: "1.0.0",
		}}, plugins.ClassExternal, plugins.NewFakeFS())
	pluginRegistry := &pluginfakes.FakePluginRegistry{
		Store: map[string]*plugins.Plugin{
			p1.ID: p1,
		},
	}

	pluginSettings := pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{
		pID: {ID: 0, OrgID: 1, PluginID: pID, PluginVersion: "1.0.0"},
	}}

	type testCase struct {
		desc             string
		expectedCode     int
		errCode          plugins.ErrorCode
		expectedSettings dtos.PluginSetting
		expectedError    string
	}
	tcs := []testCase{
		{
			desc:         "should only be able to get plugin settings",
			expectedCode: http.StatusOK,
			expectedSettings: dtos.PluginSetting{
				Id:   pID,
				Name: pID,
				Type: "datasource",
				Info: plugins.Info{
					Version: "1.0.0",
				},
				SecureJsonFields: map[string]bool{},
				LoadingStrategy:  plugins.LoadingStrategyScript,
			},
		},
		{
			desc:          "should return a plugin error",
			expectedCode:  http.StatusInternalServerError,
			errCode:       plugins.ErrorCodeFailedBackendStart,
			expectedError: "Plugin failed to start",
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			server := SetupAPITestServer(t, func(hs *HTTPServer) {
				store, err := pluginstore.NewPluginStoreForTest(pluginRegistry, &pluginfakes.FakeLoader{}, &pluginfakes.FakeSourceRegistry{})
				require.NoError(t, err)

				hs.Cfg = setting.NewCfg()
				hs.PluginSettings = &pluginSettings
				hs.pluginStore = store
				hs.pluginFileStore = filestore.ProvideService(pluginRegistry)
				errTracker := pluginerrs.ProvideErrorTracker()
				if tc.errCode != "" {
					errTracker.Record(t.Context(), &plugins.Error{
						PluginID:  pID,
						ErrorCode: tc.errCode,
					})
				}
				pCfg := &config.PluginManagementCfg{}
				pluginCDN := pluginscdn.ProvideService(pCfg)
				sig := signature.ProvideService(pCfg, statickey.New())
				calc := modulehash.NewCalculator(pCfg, registry.NewInMemory(), pluginCDN, sig)
				hs.pluginAssets = pluginassets.ProvideService(calc)
				hs.pluginErrorResolver = pluginerrs.ProvideStore(errTracker)
				hs.pluginsUpdateChecker, err = updatemanager.ProvidePluginsService(
					hs.Cfg,
					hs.pluginStore,
					&pluginfakes.FakePluginInstaller{},
					tracing.InitializeTracerForTest(),
					kvstore.NewFakeFeatureToggles(t, true),
					pluginchecker.ProvideService(provisionedplugins.NewNoop(), &pluginchecker.FakePluginPreinstall{}),
				)
				require.NoError(t, err)
			})

			res, err := server.Send(webtest.RequestWithSignedInUser(server.NewGetRequest("/api/plugins/"+pID+"/settings"), userWithPermissions(1, []ac.Permission{})))
			require.NoError(t, err)
			assert.Equal(t, tc.expectedCode, res.StatusCode)
			if tc.expectedCode == http.StatusOK {
				var result dtos.PluginSetting
				require.NoError(t, json.NewDecoder(res.Body).Decode(&result))
				require.NoError(t, res.Body.Close())
				assert.Equal(t, tc.expectedSettings, result)
			} else {
				var respJson map[string]any
				err := json.NewDecoder(res.Body).Decode(&respJson)
				require.NoError(t, err)
				require.Equal(t, tc.expectedError, respJson["message"])
			}
		})
	}
}

func Test_UpdatePluginSetting(t *testing.T) {
	pID := "test-app"
	p1 := createPlugin(plugins.JSONData{
		ID: pID, Type: "app", Name: pID,
		Info: plugins.Info{
			Version: "1.0.0",
		},
		AutoEnabled: true,
	}, plugins.ClassExternal, plugins.NewFakeFS(),
	)
	pluginRegistry := &pluginfakes.FakePluginRegistry{
		Store: map[string]*plugins.Plugin{
			p1.ID: p1,
		},
	}

	pluginSettings := pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{
		pID: {ID: 0, OrgID: 1, PluginID: pID, PluginVersion: "1.0.0", Enabled: true},
	}}

	t.Run("should return an error when trying to disable an auto-enabled plugin", func(t *testing.T) {
		server := SetupAPITestServer(t, func(hs *HTTPServer) {
			store, err := pluginstore.NewPluginStoreForTest(pluginRegistry, &pluginfakes.FakeLoader{}, &pluginfakes.FakeSourceRegistry{})
			require.NoError(t, err)

			hs.Cfg = setting.NewCfg()
			hs.PluginSettings = &pluginSettings
			hs.pluginStore = store
			hs.pluginFileStore = filestore.ProvideService(pluginRegistry)
			hs.log = log.NewNopLogger()
		})

		input := strings.NewReader(`{"enabled": false}`)
		endpoint := fmt.Sprintf("/api/plugins/%s/settings", pID)
		req := webtest.RequestWithSignedInUser(server.NewPostRequest(endpoint, input), userWithPermissions(1, []ac.Permission{{Action: pluginaccesscontrol.ActionWrite, Scope: "plugins:id:test-app"}}))
		res, err := server.SendJSON(req)
		require.NoError(t, err)
		require.Equal(t, http.StatusBadRequest, res.StatusCode)
		require.NoError(t, res.Body.Close())
	})

	t.Run("should return a bad request when the jsonData is too large to store", func(t *testing.T) {
		tooLarge := &pluginsettings.FakePluginSettings{
			Plugins:   pluginSettings.Plugins,
			UpdateErr: pluginsettings.ErrPluginSettingDataTooLarge.Errorf("too large"),
		}
		server := SetupAPITestServer(t, func(hs *HTTPServer) {
			store, err := pluginstore.NewPluginStoreForTest(pluginRegistry, &pluginfakes.FakeLoader{}, &pluginfakes.FakeSourceRegistry{})
			require.NoError(t, err)

			hs.Cfg = setting.NewCfg()
			hs.PluginSettings = tooLarge
			hs.pluginStore = store
			hs.pluginFileStore = filestore.ProvideService(pluginRegistry)
			hs.log = log.NewNopLogger()
		})

		input := strings.NewReader(`{"enabled": true, "jsonData": {"key": "value"}}`)
		endpoint := fmt.Sprintf("/api/plugins/%s/settings", pID)
		req := webtest.RequestWithSignedInUser(server.NewPostRequest(endpoint, input), userWithPermissions(1, []ac.Permission{{Action: pluginaccesscontrol.ActionWrite, Scope: "plugins:id:test-app"}}))
		res, err := server.SendJSON(req)
		require.NoError(t, err)
		require.Equal(t, http.StatusBadRequest, res.StatusCode)
		require.NoError(t, res.Body.Close())
	})
}
