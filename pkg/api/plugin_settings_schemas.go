package api

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/grafana/grafana/pkg/api/response"
	"github.com/grafana/grafana/pkg/plugins"
	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginaccesscontrol"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/settingsschema"
	"github.com/grafana/grafana/pkg/web"
)

// settingsSchemas returns the parsed settings schemas of the installed plugins,
// created on first use so the server and tests each have their own.
func (hs *HTTPServer) settingsSchemas() *settingsschema.Cache {
	hs.settingsSchemaCacheOnce.Do(func() { hs.settingsSchemaCache = settingsschema.NewCache() })
	return hs.settingsSchemaCache
}

type pluginSettingsSchemaItem struct {
	PluginID  string                 `json:"pluginId"`
	Name      string                 `json:"name"`
	Version   string                 `json:"version,omitempty"`
	Placement map[string]any         `json:"placement"`
	Schema    *settingsschema.Schema `json:"schema,omitempty"`
}

type pluginSettingsSchemaList struct {
	Items []pluginSettingsSchemaItem `json:"items"`
}

func newPluginSettingsSchemaItem(p pluginstore.Plugin, schema *settingsschema.Schema, full bool) pluginSettingsSchemaItem {
	item := pluginSettingsSchemaItem{PluginID: p.ID, Name: p.Name, Version: p.Info.Version, Placement: schema.Placement(p.ID)}
	if full {
		item.Schema = schema
	}
	return item
}

// logUnusableSettingsSchema logs a schema problem once per plugin and file
// content: the cache hands the same error back on every request until the file changes.
func (hs *HTTPServer) logUnusableSettingsSchema(pluginID string, err error, msg string) {
	if !settingsschema.IsRepeated(err) {
		hs.log.Warn(msg, "pluginId", pluginID, "error", err)
	}
}

// GetPluginSettingsSchemas lists the settings schemas of the installed app
// plugins that are enabled in the current org and that the user can configure.
// The list holds summaries; ?include=schema adds each plugin's full schema.
func (hs *HTTPServer) GetPluginSettingsSchemas(c *contextmodel.ReqContext) response.Response {
	ctx := c.Req.Context()
	enabled, err := hs.pluginSettings(ctx, c.GetOrgID())
	if err != nil {
		return response.Error(http.StatusInternalServerError, "Failed to get list of plugins", err)
	}

	full := c.Query("include") == "schema"
	hasAccess := ac.HasAccess(hs.AccessControl, c)
	items := make([]pluginSettingsSchemaItem, 0)
	for _, p := range hs.pluginStore.Plugins(ctx, plugins.TypeApp) {
		if p.IncludedInAppID != "" || p.FS == nil {
			continue
		}
		if s, ok := enabled[p.ID]; ok && !s.Enabled {
			continue
		}
		if !hasAccess(ac.EvalPermission(pluginaccesscontrol.ActionWrite, pluginaccesscontrol.ScopeProvider.GetResourceScope(p.ID))) {
			continue
		}
		schema, err := hs.settingsSchemas().Get(p.ID, p.FS)
		if err != nil {
			// One plugin's broken file must not hide the others.
			hs.logUnusableSettingsSchema(p.ID, err, "Skipping plugin settings schema")
			continue
		}
		if schema == nil {
			continue
		}
		items = append(items, newPluginSettingsSchemaItem(p, schema, full))
	}
	slices.SortFunc(items, func(a, b pluginSettingsSchemaItem) int { return strings.Compare(a.PluginID, b.PluginID) })
	return response.JSON(http.StatusOK, pluginSettingsSchemaList{Items: items})
}

// GetPluginSettingsSchema returns one plugin's full settings schema.
func (hs *HTTPServer) GetPluginSettingsSchema(c *contextmodel.ReqContext) response.Response {
	ctx := c.Req.Context()
	pluginID := web.Params(c.Req)[":pluginId"]
	notFound := response.Error(http.StatusNotFound, "No settings schema for this plugin", nil)

	p, exists := hs.pluginStore.Plugin(ctx, pluginID)
	if !exists || !p.IsApp() || p.IncludedInAppID != "" || p.FS == nil {
		return notFound
	}
	enabled, err := hs.pluginSettings(ctx, c.GetOrgID())
	if err != nil {
		return response.Error(http.StatusInternalServerError, "Failed to get plugin settings", err)
	}
	if s, ok := enabled[p.ID]; ok && !s.Enabled {
		return notFound
	}
	schema, err := hs.settingsSchemas().Get(p.ID, p.FS)
	if err != nil {
		hs.logUnusableSettingsSchema(p.ID, err, "Skipping plugin settings schema")
		return notFound
	}
	if schema == nil {
		return notFound
	}
	return response.JSON(http.StatusOK, newPluginSettingsSchemaItem(p, schema, true))
}

// validatePluginSettings checks a settings update against the schema the plugin
// ships, as [plugins] settings_schema_validation says. It returns the response
// to send when the update is rejected, otherwise nil.
func (hs *HTTPServer) validatePluginSettings(c *contextmodel.ReqContext, p pluginstore.Plugin, cmd *pluginsettings.UpdatePluginSettingCmd) response.Response {
	mode := hs.Cfg.PluginsSettingsSchemaValidation
	if mode == "off" || p.FS == nil {
		return nil
	}
	// A toggle of enabled or pinned carries no settings: it must not be held
	// to the schema's required fields.
	if cmd.JsonData == nil && len(cmd.SecureJsonData) == 0 && len(cmd.EncryptedSecureJsonData) == 0 {
		return nil
	}
	ctx := c.Req.Context()
	schema, err := hs.settingsSchemas().Get(p.ID, p.FS)
	if err != nil {
		hs.logUnusableSettingsSchema(p.ID, err, "Not validating plugin settings: unusable schema")
		return nil
	}
	// A schema without a form only lists pages; the plugin's settings are its own.
	if schema == nil || !schema.HasForm() {
		return nil
	}

	secretsSet := map[string]bool{}
	for k, v := range cmd.EncryptedSecureJsonData {
		secretsSet[k] = len(v) > 0
	}
	if slices.ContainsFunc(schema.SecureValues, func(v settingsschema.SecureValue) bool { return v.Required }) {
		ps, err := hs.PluginSettings.GetPluginSettingByPluginID(ctx, &pluginsettings.GetByPluginIDArgs{PluginID: p.ID, OrgID: c.GetOrgID()})
		switch {
		case err == nil:
			for k, val := range hs.PluginSettings.DecryptedValues(ps) {
				if val != "" {
					secretsSet[k] = true
				}
			}
		case !errors.Is(err, pluginsettings.ErrPluginSettingNotFound):
			hs.log.Error("Could not read the stored plugin settings to validate an update", "pluginId", p.ID, "error", err)
			return response.Error(http.StatusInternalServerError, "Failed to validate plugin settings", nil)
		}
	}

	problems := schema.Validate(cmd.JsonData, cmd.SecureJsonData, secretsSet)
	if len(problems) == 0 {
		return nil
	}
	if mode != "enforce" {
		hs.log.Warn("Plugin settings do not match the plugin's schema", "pluginId", p.ID, "problems", summarizeSettingsProblems(problems))
		return nil
	}
	message := "Invalid plugin settings"
	if extra := len(problems) - maxSettingsProblems; extra > 0 {
		problems = problems[:maxSettingsProblems]
		message = fmt.Sprintf("Invalid plugin settings, and %d more problems", extra)
	}
	return response.JSON(http.StatusUnprocessableEntity, map[string]any{
		"message": message,
		"errors":  problems,
	})
}

// maxSettingsProblems bounds the errors in a 422 response.
const maxSettingsProblems = 50

func summarizeSettingsProblems(problems []settingsschema.Error) string {
	parts := make([]string, 0, min(len(problems), maxSettingsProblems))
	for _, p := range problems[:min(len(problems), maxSettingsProblems)] {
		parts = append(parts, p.Path+" "+p.Message)
	}
	return strings.Join(parts, "; ")
}
