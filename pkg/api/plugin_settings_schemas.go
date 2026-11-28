package api

import (
	"net/http"
	"sort"
	"strings"

	"github.com/grafana/grafana/pkg/api/response"
	"github.com/grafana/grafana/pkg/plugins"
	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginaccesscontrol"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/settingsschema"
)

type pluginSettingsSchemaItem struct {
	PluginID string                 `json:"pluginId"`
	Name     string                 `json:"name"`
	Version  string                 `json:"version,omitempty"`
	Schema   *settingsschema.Schema `json:"schema"`
}

type pluginSettingsSchemaList struct {
	Items []pluginSettingsSchemaItem `json:"items"`
}

// GetPluginSettingsSchemas lists the settings schemas of the installed app
// plugins that are enabled in the current org and that the user can configure.
func (hs *HTTPServer) GetPluginSettingsSchemas(c *contextmodel.ReqContext) response.Response {
	ctx := c.Req.Context()
	enabled, err := hs.pluginSettings(ctx, c.GetOrgID())
	if err != nil {
		return response.Error(http.StatusInternalServerError, "Failed to get list of plugins", err)
	}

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
		schema, err := settingsschema.Load(p.FS)
		if err != nil {
			// One plugin's broken file must not hide the others.
			hs.log.Warn("Skipping plugin settings schema", "pluginId", p.ID, "error", err)
			continue
		}
		if schema == nil {
			continue
		}
		items = append(items, pluginSettingsSchemaItem{PluginID: p.ID, Name: p.Name, Version: p.Info.Version, Schema: schema})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].PluginID < items[j].PluginID })
	return response.JSON(http.StatusOK, pluginSettingsSchemaList{Items: items})
}

// validatePluginSettings checks a settings update against the schema the plugin
// ships, as [plugins] settings_schema_validation says. It returns the response
// to send when the update is rejected, otherwise nil.
func (hs *HTTPServer) validatePluginSettings(c *contextmodel.ReqContext, p pluginstore.Plugin, cmd *pluginsettings.UpdatePluginSettingCmd) response.Response {
	mode := hs.Cfg.PluginsSettingsSchemaValidation
	if mode == "off" || p.FS == nil {
		return nil
	}
	ctx := c.Req.Context()
	schema, err := settingsschema.Load(p.FS)
	if err != nil {
		hs.log.Warn("Not validating plugin settings: unusable schema", "pluginId", p.ID, "error", err)
		return nil
	}
	if schema == nil {
		return nil
	}

	var secretsSet map[string]bool
	for _, v := range schema.SecureValues {
		if !v.Required {
			continue
		}
		ps, err := hs.PluginSettings.GetPluginSettingByPluginID(ctx, &pluginsettings.GetByPluginIDArgs{PluginID: p.ID, OrgID: c.GetOrgID()})
		if err == nil {
			secretsSet = map[string]bool{}
			for k, val := range hs.PluginSettings.DecryptedValues(ps) {
				secretsSet[k] = val != ""
			}
		}
		break
	}

	problems := schema.Validate(cmd.JsonData, cmd.SecureJsonData, secretsSet)
	if len(problems) == 0 {
		return nil
	}
	if mode != "enforce" {
		hs.log.Warn("Plugin settings do not match the plugin's schema", "pluginId", p.ID, "problems", summarizeSettingsProblems(problems))
		return nil
	}
	return response.JSON(http.StatusUnprocessableEntity, map[string]any{
		"message": "Invalid plugin settings",
		"errors":  problems,
	})
}

func summarizeSettingsProblems(problems []settingsschema.Error) string {
	parts := make([]string, 0, len(problems))
	for _, p := range problems {
		parts = append(parts, p.Path+" "+p.Message)
	}
	return strings.Join(parts, "; ")
}
