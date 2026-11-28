package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/localcache"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/log/logtest"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/manager/pluginfakes"
	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginaccesscontrol"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/plugincontext"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/web/webtest"
)

const schemaFixtureDir = "../services/pluginsintegration/settingsschema/testdata"

func schemaFixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(schemaFixtureDir, name))
	require.NoError(t, err)
	return raw
}

func appWithSchema(id string, schema []byte) *plugins.Plugin {
	files := map[string][]byte{}
	if schema != nil {
		files["schema/v0alpha1.json"] = schema
	}
	return createPlugin(plugins.JSONData{
		ID: id, Type: plugins.TypeApp, Name: "Name of " + id,
		Info: plugins.Info{Version: "1.2.3"},
	}, plugins.ClassExternal, plugins.NewInMemoryFS(files))
}

func writePermission(ids ...string) []ac.Permission {
	perms := make([]ac.Permission, 0, len(ids))
	for _, id := range ids {
		perms = append(perms, ac.Permission{Action: pluginaccesscontrol.ActionWrite, Scope: "plugins:id:" + id})
	}
	return perms
}

func newSchemaTestServer(t *testing.T, registry *pluginfakes.FakePluginRegistry, ps pluginsettings.Service, mode string, logger log.Logger) *webtest.Server {
	t.Helper()
	return SetupAPITestServer(t, func(hs *HTTPServer) {
		store, err := pluginstore.NewPluginStoreForTest(registry, &pluginfakes.FakeLoader{}, &pluginfakes.FakeSourceRegistry{})
		require.NoError(t, err)
		hs.Cfg = setting.NewCfg()
		hs.Cfg.PluginsSettingsSchemaValidation = mode
		hs.PluginSettings = ps
		hs.pluginStore = store
		hs.log = logger
		hs.pluginContextProvider = plugincontext.ProvideService(hs.Cfg, localcache.ProvideService(), store, nil, nil, ps, nil)
	})
}

func TestGetPluginSettingsSchemas(t *testing.T) {
	good := schemaFixture(t, "poc-settings.json")
	registry := &pluginfakes.FakePluginRegistry{Store: map[string]*plugins.Plugin{}}
	for _, p := range []*plugins.Plugin{
		appWithSchema("zeta-app", good),
		appWithSchema("alpha-app", good),
		appWithSchema("broken-app", []byte(`{"settings": {"spec": `)),
		appWithSchema("no-schema-app", nil),
		appWithSchema("disabled-app", good),
		appWithSchema("forbidden-app", good),
	} {
		registry.Store[p.ID] = p
	}
	ps := &pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{
		"alpha-app":    {OrgID: 1, PluginID: "alpha-app", Enabled: true},
		"zeta-app":     {OrgID: 1, PluginID: "zeta-app", Enabled: true},
		"broken-app":   {OrgID: 1, PluginID: "broken-app", Enabled: true},
		"disabled-app": {OrgID: 1, PluginID: "disabled-app", Enabled: false},
	}}
	logger := &logtest.Fake{}
	server := newSchemaTestServer(t, registry, ps, "warn", logger)
	all := writePermission("alpha-app", "zeta-app", "broken-app", "no-schema-app", "disabled-app")

	t.Run("lists enabled, permitted, valid schemas in plugin id order and keeps annotations", func(t *testing.T) {
		res, err := server.Send(webtest.RequestWithSignedInUser(server.NewGetRequest("/api/plugins/settings-schemas"), userWithPermissions(1, all)))
		require.NoError(t, err)
		defer func() { _ = res.Body.Close() }()
		require.Equal(t, http.StatusOK, res.StatusCode)

		var body struct {
			Items []struct {
				PluginID string `json:"pluginId"`
				Name     string `json:"name"`
				Version  string `json:"version"`
				Schema   struct {
					Spec         map[string]any   `json:"spec"`
					SecureValues []map[string]any `json:"secureValues"`
				} `json:"schema"`
			} `json:"items"`
		}
		require.NoError(t, json.NewDecoder(res.Body).Decode(&body))
		require.Len(t, body.Items, 2)
		require.Equal(t, "alpha-app", body.Items[0].PluginID)
		require.Equal(t, "zeta-app", body.Items[1].PluginID)
		require.Equal(t, "Name of alpha-app", body.Items[0].Name)
		require.Equal(t, "1.2.3", body.Items[0].Version)
		require.Contains(t, body.Items[0].Schema.Spec, "x-grafana-sections")
		require.Equal(t, "apiKey", body.Items[0].Schema.SecureValues[0]["key"])
		require.GreaterOrEqual(t, logger.WarnLogs.Calls, 1, "the malformed schema is logged")
	})

	t.Run("only plugins the user can write", func(t *testing.T) {
		res, err := server.Send(webtest.RequestWithSignedInUser(server.NewGetRequest("/api/plugins/settings-schemas"), userWithPermissions(1, writePermission("zeta-app"))))
		require.NoError(t, err)
		defer func() { _ = res.Body.Close() }()
		require.Equal(t, http.StatusOK, res.StatusCode)
		var body struct {
			Items []struct {
				PluginID string `json:"pluginId"`
			} `json:"items"`
		}
		require.NoError(t, json.NewDecoder(res.Body).Decode(&body))
		require.Len(t, body.Items, 1)
		require.Equal(t, "zeta-app", body.Items[0].PluginID)
	})

	t.Run("without plugins:write is forbidden", func(t *testing.T) {
		perms := []ac.Permission{{Action: pluginaccesscontrol.ActionAppAccess, Scope: "plugins:id:alpha-app"}}
		res, err := server.Send(webtest.RequestWithSignedInUser(server.NewGetRequest("/api/plugins/settings-schemas"), userWithPermissions(1, perms)))
		require.NoError(t, err)
		defer func() { _ = res.Body.Close() }()
		require.Equal(t, http.StatusForbidden, res.StatusCode)
	})
}

// secretsSetFake reports secrets as already stored, as the real service
// does after decrypting them.
type secretsSetFake struct {
	*pluginsettings.FakePluginSettings
	set map[string]string
}

func (f secretsSetFake) DecryptedValues(*pluginsettings.DTO) map[string]string { return f.set }

func TestUpdatePluginSetting_SchemaValidation(t *testing.T) {
	const pID = "schema-app"
	const canary = "LEAK-CANARY-1234"
	registry := &pluginfakes.FakePluginRegistry{Store: map[string]*plugins.Plugin{
		pID:         appWithSchema(pID, schemaFixture(t, "validation.json")),
		"plain-app": appWithSchema("plain-app", nil),
	}}
	newPS := func() *pluginsettings.FakePluginSettings {
		return &pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{
			pID: {OrgID: 1, PluginID: pID, Enabled: true},
		}}
	}
	post := func(t *testing.T, server *webtest.Server, id, body string) (int, map[string]any) {
		t.Helper()
		req := webtest.RequestWithSignedInUser(
			server.NewPostRequest(fmt.Sprintf("/api/plugins/%s/settings", id), strings.NewReader(body)),
			userWithPermissions(1, writePermission(id)))
		res, err := server.SendJSON(req)
		require.NoError(t, err)
		defer func() { _ = res.Body.Close() }()
		var out map[string]any
		require.NoError(t, json.NewDecoder(res.Body).Decode(&out))
		return res.StatusCode, out
	}
	invalid := fmt.Sprintf(`{"enabled": true, "jsonData": {"url": "%s", "mode": "fast", "timeout": 999}, "secureJsonData": {"token": "%s", "other": "%s"}}`, canary, canary, canary)

	t.Run("enforce rejects with 422 and field paths, saves nothing, never echoes values", func(t *testing.T) {
		ps := newPS()
		server := newSchemaTestServer(t, registry, ps, "enforce", log.NewNopLogger())
		status, body := post(t, server, pID, invalid)
		require.Equal(t, http.StatusUnprocessableEntity, status)
		require.Equal(t, "Invalid plugin settings", body["message"])
		raw, err := json.Marshal(body["errors"])
		require.NoError(t, err)
		require.JSONEq(t, `[
			{"path": "jsonData.timeout", "message": "must be at most 300"},
			{"path": "jsonData.url", "message": "must be a valid URI"},
			{"path": "secureJsonData.other", "message": "is not a secure value this plugin declares"}
		]`, string(raw))
		require.NotContains(t, string(raw), canary)
		require.Nil(t, ps.Plugins[pID].JSONData, "nothing is stored")
	})

	t.Run("enforce accepts valid settings", func(t *testing.T) {
		ps := newPS()
		server := newSchemaTestServer(t, registry, ps, "enforce", log.NewNopLogger())
		status, _ := post(t, server, pID, `{"enabled": true, "jsonData": {"url": "https://example.com", "mode": "slow"}, "secureJsonData": {"token": "REPLACE_ME"}}`)
		require.Equal(t, http.StatusOK, status)
		require.Equal(t, "slow", ps.Plugins[pID].JSONData["mode"])
	})

	t.Run("enforce: a required secret that is already stored may be left out", func(t *testing.T) {
		ps := newPS()
		server := newSchemaTestServer(t, registry, secretsSetFake{ps, map[string]string{"token": "stored"}}, "enforce", log.NewNopLogger())
		status, _ := post(t, server, pID, `{"enabled": true, "jsonData": {"url": "https://example.com", "mode": "slow"}}`)
		require.Equal(t, http.StatusOK, status)
	})

	t.Run("enforce: a required secret that is neither sent nor stored is an error", func(t *testing.T) {
		server := newSchemaTestServer(t, registry, newPS(), "enforce", log.NewNopLogger())
		status, body := post(t, server, pID, `{"enabled": true, "jsonData": {"url": "https://example.com", "mode": "slow"}}`)
		require.Equal(t, http.StatusUnprocessableEntity, status)
		raw, err := json.Marshal(body["errors"])
		require.NoError(t, err)
		require.JSONEq(t, `[{"path": "secureJsonData.token", "message": "is required"}]`, string(raw))
	})

	t.Run("warn logs the paths, not the values, and saves", func(t *testing.T) {
		ps := newPS()
		logger := &logtest.Fake{}
		server := newSchemaTestServer(t, registry, ps, "warn", logger)
		status, _ := post(t, server, pID, invalid)
		require.Equal(t, http.StatusOK, status)
		require.Equal(t, 1, logger.WarnLogs.Calls)
		logged := fmt.Sprint(logger.WarnLogs.Ctx...)
		require.Contains(t, logged, "jsonData.url must be a valid URI")
		require.NotContains(t, logged, canary)
		require.Equal(t, float64(999), ps.Plugins[pID].JSONData["timeout"])
	})

	t.Run("off does not validate", func(t *testing.T) {
		logger := &logtest.Fake{}
		server := newSchemaTestServer(t, registry, newPS(), "off", logger)
		status, _ := post(t, server, pID, invalid)
		require.Equal(t, http.StatusOK, status)
		require.Zero(t, logger.WarnLogs.Calls)
	})

	t.Run("a plugin without a schema is not validated, even when enforcing", func(t *testing.T) {
		ps := &pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{}}
		server := newSchemaTestServer(t, registry, ps, "enforce", log.NewNopLogger())
		status, _ := post(t, server, "plain-app", `{"enabled": true, "jsonData": {"anything": 1}, "secureJsonData": {"whatever": "REPLACE_ME"}}`)
		require.Equal(t, http.StatusOK, status)
	})

	t.Run("a malformed schema does not block saving", func(t *testing.T) {
		reg := &pluginfakes.FakePluginRegistry{Store: map[string]*plugins.Plugin{"bad-app": appWithSchema("bad-app", []byte(`{`))}}
		ps := &pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{}}
		server := newSchemaTestServer(t, reg, ps, "enforce", log.NewNopLogger())
		status, _ := post(t, server, "bad-app", `{"enabled": true, "jsonData": {"a": 1}}`)
		require.Equal(t, http.StatusOK, status)
	})
}
