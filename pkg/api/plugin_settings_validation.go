package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/experimental/pluginschema"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/grafana/grafana/pkg/api/response"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/settingsschema"
)

// pluginSettingsSchemas holds the parsed settings schemas of installed plugins.
// Entries are keyed by plugin and file content, so one cache serves every server.
var pluginSettingsSchemas = settingsschema.NewCache()

// settingsProblem is one invalid value in a rejected settings update.
type settingsProblem struct {
	// Path is `jsonData.<path>` or `secureJsonData.<key>`.
	Path    string `json:"path"`
	Message string `json:"message"`
}

// maxSettingsProblems bounds the errors in a 422 response.
const maxSettingsProblems = 50

// writesThroughSettingsAPI reports whether the settings service sends this
// plugin's writes through the settings API, whose admission validates them.
func (hs *HTTPServer) writesThroughSettingsAPI(ctx context.Context, pluginID string, orgID int64) bool {
	w, ok := hs.PluginSettings.(pluginsettings.SettingsAPIWriter)
	return ok && w.WritesThroughSettingsAPI(ctx, pluginID, orgID)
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
	_, validator, err := pluginSettingsSchemas.Get(p.ID, p.FS)
	if err != nil {
		if !settingsschema.IsRepeated(err) {
			hs.log.Warn("Not validating plugin settings: unusable schema", "pluginId", p.ID, "error", err)
		}
		return nil
	}
	if validator == nil {
		return nil
	}

	secure := settingsschema.SecretState{Sent: cmd.SecureJsonData, Set: map[string]bool{}}
	if slices.ContainsFunc(validator.Settings().SecureValues, func(v pluginschema.SecureValueInfo) bool { return v.Required }) {
		ps, err := hs.PluginSettings.GetPluginSettingByPluginID(ctx, &pluginsettings.GetByPluginIDArgs{PluginID: p.ID, OrgID: c.GetOrgID()})
		switch {
		case err == nil:
			for k, val := range hs.PluginSettings.DecryptedValues(ps) {
				if val != "" {
					secure.Set[k] = true
				}
			}
		case !errors.Is(err, pluginsettings.ErrPluginSettingNotFound):
			hs.log.Error("Could not read the stored plugin settings to validate an update", "pluginId", p.ID, "error", err)
			return response.Error(http.StatusInternalServerError, "Failed to validate plugin settings", nil)
		}
	}
	for k, v := range cmd.EncryptedSecureJsonData {
		secure.Set[k] = len(v) > 0
	}
	// An empty value deletes the secret.
	for k, v := range cmd.SecureJsonData {
		secure.Set[k] = v != ""
	}

	found := validator.Validate(cmd.JsonData, secure)
	if len(found) == 0 {
		return nil
	}
	problems := make([]settingsProblem, 0, len(found))
	for _, e := range found {
		problems = append(problems, settingsProblem{Path: legacySettingsPath(e.Path), Message: e.Message})
	}
	if mode != "enforce" {
		hs.log.Warn("Plugin settings do not match the plugin's schema", "pluginId", p.ID, "problems", summarizeSettingsProblems(problems))
		return nil
	}
	return invalidPluginSettings(problems)
}

// legacySettingsPath names a validator or settings API path as the legacy
// endpoint's body does.
func legacySettingsPath(path string) string {
	path = strings.TrimPrefix(path, "spec.")
	if key, ok := strings.CutPrefix(path, "secure."); ok {
		return "secureJsonData." + key
	}
	return path
}

func invalidPluginSettings(problems []settingsProblem) response.Response {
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

// settingsAPIErrorResponse answers a settings update the settings API
// refused, as the legacy endpoint does: its validation causes become the
// errors of a 422, and any other client error keeps its status. It returns nil
// for an error that is not a refusal by the settings API.
func settingsAPIErrorResponse(err error) response.Response {
	var se *apierrors.StatusError
	if !errors.As(err, &se) {
		return nil
	}
	status := se.ErrStatus
	if status.Code < 400 || status.Code >= 500 {
		return nil
	}
	if status.Code == http.StatusUnprocessableEntity && status.Details != nil && len(status.Details.Causes) > 0 {
		problems := make([]settingsProblem, 0, len(status.Details.Causes))
		for _, c := range status.Details.Causes {
			problems = append(problems, settingsProblem{Path: legacySettingsPath(c.Field), Message: causeMessage(c.Message)})
		}
		return invalidPluginSettings(problems)
	}
	return response.Error(int(status.Code), status.Message, nil)
}

// causeMessage turns the message of a settings API cause back into the
// validator's message.
func causeMessage(m string) string {
	if m == "Required value" {
		return "is required"
	}
	return strings.TrimPrefix(m, "Invalid value: ")
}

func summarizeSettingsProblems(problems []settingsProblem) string {
	parts := make([]string, 0, min(len(problems), maxSettingsProblems))
	for _, p := range problems[:min(len(problems), maxSettingsProblems)] {
		parts = append(parts, p.Path+" "+p.Message)
	}
	return strings.Join(parts, "; ")
}
