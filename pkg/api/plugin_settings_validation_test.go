package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/log/logtest"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/manager/pluginfakes"
	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginaccesscontrol"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/web"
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
	})
}

// settingsAPIWriterFake sends every write through the settings API, as the
// settings service does for a plugin on App Platform.
type settingsAPIWriterFake struct {
	*pluginsettings.FakePluginSettings
}

func (settingsAPIWriterFake) WritesThroughSettingsAPI(context.Context, string, int64) bool {
	return true
}

// secretsSetFake reports secrets as already stored, as the real service
// does after decrypting them.
type secretsSetFake struct {
	*pluginsettings.FakePluginSettings
	set map[string]string
}

func (f secretsSetFake) DecryptedValues(*pluginsettings.DTO) map[string]string { return f.set }

type failingGetSettings struct {
	*pluginsettings.FakePluginSettings
	err error
}

func (f *failingGetSettings) GetPluginSettingByPluginID(context.Context, *pluginsettings.GetByPluginIDArgs) (*pluginsettings.DTO, error) {
	return nil, f.err
}

func TestValidatePluginSettings_EncryptedSecretsCountAsSet(t *testing.T) {
	const pID = "schema-app"
	registry := &pluginfakes.FakePluginRegistry{Store: map[string]*plugins.Plugin{pID: appWithSchema(pID, schemaFixture(t, "validation.json"))}}
	ps := &pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{}}
	hs := &HTTPServer{Cfg: setting.NewCfg(), log: log.NewNopLogger(), PluginSettings: ps}
	hs.Cfg.PluginsSettingsSchemaValidation = "enforce"
	plugin := pluginstore.ToGrafanaDTO(registry.Store[pID])
	c := &contextmodel.ReqContext{
		Context:      &web.Context{Req: httptest.NewRequest(http.MethodPost, "/", nil)},
		SignedInUser: &user.SignedInUser{OrgID: 1},
	}
	jsonData := map[string]any{"url": "https://example.com", "mode": "slow"}

	require.NotNil(t, hs.validatePluginSettings(c, plugin, &pluginsettings.UpdatePluginSettingCmd{JsonData: jsonData}), "the required secret is missing")
	require.Nil(t, hs.validatePluginSettings(c, plugin, &pluginsettings.UpdatePluginSettingCmd{
		JsonData:                jsonData,
		EncryptedSecureJsonData: map[string][]byte{"token": []byte("encrypted")},
	}))
}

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

	t.Run("enforce caps the errors it returns", func(t *testing.T) {
		headers := make([]string, 0, 120)
		for i := range 120 {
			headers = append(headers, fmt.Sprintf(`"h%d": 1`, i))
		}
		server := newSchemaTestServer(t, registry, newPS(), "enforce", log.NewNopLogger())
		status, body := post(t, server, pID, `{"enabled": true, "jsonData": {"url": "https://example.com", "mode": "slow", "headers": {`+strings.Join(headers, ",")+`}}, "secureJsonData": {"token": "REPLACE_ME"}}`)
		require.Equal(t, http.StatusUnprocessableEntity, status)
		require.Len(t, body["errors"], 50)
		require.Equal(t, "Invalid plugin settings, and 70 more problems", body["message"])
	})

	t.Run("secret length is enforced and the secret never shows up in the response or the log", func(t *testing.T) {
		logger := &logtest.Fake{}
		server := newSchemaTestServer(t, registry, newPS(), "enforce", logger)
		status, body := post(t, server, pID, `{"enabled": true, "jsonData": {"url": "https://example.com", "mode": "slow"}, "secureJsonData": {"token": "`+canary+`", "apiKey": "`+canary+`"}}`)
		require.Equal(t, http.StatusOK, status, "the fixture's secrets declare no constraints")

		reg := &pluginfakes.FakePluginRegistry{Store: map[string]*plugins.Plugin{"keyed-app": appWithSchema("keyed-app", []byte(`{"settings":{"spec":{"type":"object","properties":{"key":{"type":"string","writeOnly":true,"minLength":32}}},"secureValues":[{"key":"key"}]}}`))}}
		warn := &logtest.Fake{}
		for _, mode := range []string{"enforce", "warn"} {
			ps := &pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{}}
			srv := newSchemaTestServer(t, reg, ps, mode, warn)
			status, body = post(t, srv, "keyed-app", `{"enabled": true, "secureJsonData": {"key": "`+canary+`"}}`)
			raw, err := json.Marshal(body)
			require.NoError(t, err)
			require.NotContains(t, string(raw), canary)
			if mode == "enforce" {
				require.Equal(t, http.StatusUnprocessableEntity, status)
				require.Contains(t, string(raw), "must be at least 32 characters")
			} else {
				require.Equal(t, http.StatusOK, status)
			}
		}
		require.Contains(t, fmt.Sprint(warn.WarnLogs.Ctx...), "secureJsonData.key must be at least 32 characters")
		require.NotContains(t, fmt.Sprint(warn.WarnLogs.Ctx...), canary)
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

	t.Run("enabling a plugin with required settings is not validated, even when enforcing", func(t *testing.T) {
		ps := newPS()
		server := newSchemaTestServer(t, registry, ps, "enforce", log.NewNopLogger())
		status, _ := post(t, server, pID, `{"enabled": true}`)
		require.Equal(t, http.StatusOK, status)
		status, _ = post(t, server, pID, `{"enabled": false}`)
		require.Equal(t, http.StatusOK, status)
	})

	t.Run("a failure to read the stored settings is a 500 that says nothing about it", func(t *testing.T) {
		boom := &failingGetSettings{FakePluginSettings: newPS(), err: errors.New("db password=REPLACE_ME unreachable")}
		logger := &logtest.Fake{}
		server := newSchemaTestServer(t, registry, boom, "enforce", logger)
		status, body := post(t, server, pID, `{"enabled": true, "jsonData": {"url": "https://example.com", "mode": "slow"}}`)
		require.Equal(t, http.StatusInternalServerError, status)
		require.Equal(t, "Failed to validate plugin settings", body["message"])
		require.Equal(t, 1, logger.ErrorLogs.Calls)
	})

	t.Run("a secret the schema does not declare is refused", func(t *testing.T) {
		noSecrets := []byte(`{"settings":{"spec":{"type":"object","properties":{}}}}`)
		reg := &pluginfakes.FakePluginRegistry{Store: map[string]*plugins.Plugin{"form-app": appWithSchema("form-app", noSecrets)}}
		server := newSchemaTestServer(t, reg, &pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{}}, "enforce", log.NewNopLogger())
		status, body := post(t, server, "form-app", `{"enabled": true, "jsonData": {"unknown": 1}, "secureJsonData": {"accessToken": "REPLACE_ME"}}`)
		require.Equal(t, http.StatusUnprocessableEntity, status)
		raw, err := json.Marshal(body["errors"])
		require.NoError(t, err)
		require.JSONEq(t, `[{"path": "secureJsonData.accessToken", "message": "is not a secure value this plugin declares"}]`, string(raw))
	})

	t.Run("a write through the settings API is left to its admission", func(t *testing.T) {
		ps := newPS()
		server := newSchemaTestServer(t, registry, settingsAPIWriterFake{ps}, "enforce", log.NewNopLogger())
		status, _ := post(t, server, pID, invalid)
		require.Equal(t, http.StatusOK, status)
		require.Equal(t, float64(999), ps.Plugins[pID].JSONData["timeout"])
	})

	t.Run("a refusal by the settings API keeps the legacy shape", func(t *testing.T) {
		gk := schema.GroupKind{Group: pID, Kind: "Settings"}
		for name, tc := range map[string]struct {
			err    error
			status int
			body   string
		}{
			"invalid": {
				err: fmt.Errorf("saving: %w", apierrors.NewInvalid(gk, "instance", field.ErrorList{
					field.Invalid(field.NewPath("spec.jsonData.url"), field.OmitValueType{}, "must be a valid URI"),
					field.Required(field.NewPath("secure.token"), ""),
				})),
				status: http.StatusUnprocessableEntity,
				body:   `{"message": "Invalid plugin settings", "errors": [{"path": "jsonData.url", "message": "must be a valid URI"}, {"path": "secureJsonData.token", "message": "is required"}]}`,
			},
			"forbidden": {
				err:    apierrors.NewForbidden(schema.GroupResource{Group: pID, Resource: "app"}, "instance", errors.New("spec.jsonData.tier managed by file-provisioning (settings.yaml)")),
				status: http.StatusForbidden,
			},
			"bad request": {
				err:    apierrors.NewBadRequest("plugin settings are too large"),
				status: http.StatusBadRequest,
			},
			"server error": {
				err:    apierrors.NewInternalError(errors.New("boom")),
				status: http.StatusInternalServerError,
			},
		} {
			t.Run(name, func(t *testing.T) {
				ps := newPS()
				ps.UpdateErr = tc.err
				server := newSchemaTestServer(t, registry, settingsAPIWriterFake{ps}, "enforce", log.NewNopLogger())
				status, body := post(t, server, pID, `{"enabled": true, "jsonData": {"url": "x"}}`)
				require.Equal(t, tc.status, status)
				if tc.body != "" {
					raw, err := json.Marshal(body)
					require.NoError(t, err)
					require.JSONEq(t, tc.body, string(raw))
				}
			})
		}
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
