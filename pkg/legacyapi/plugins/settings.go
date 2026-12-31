package plugins

import (
	"encoding/json"
	"errors"
	"net/http"
	"path"

	"github.com/grafana/grafana/pkg/infra/slugify"
	"github.com/grafana/grafana/pkg/legacyapi/internal/upstream"
)

// pluginSettingsResponse selects the public legacy fields from pluginJson;
// routes, backend configuration and IAM declarations must not be copied into it.
type pluginSettingsResponse struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Type             string            `json:"type"`
	AutoEnabled      bool              `json:"autoEnabled"`
	Info             json.RawMessage   `json:"info"`
	Includes         []map[string]any  `json:"includes"`
	Dependencies     json.RawMessage   `json:"dependencies"`
	Extensions       json.RawMessage   `json:"extensions"`
	State            string            `json:"state"`
	Enabled          bool              `json:"enabled"`
	JSONData         map[string]any    `json:"jsonData"`
	SecureJSONFields map[string]bool   `json:"secureJsonFields"`
	Module           string            `json:"module"`
	ModuleHash       string            `json:"moduleHash,omitempty"`
	LoadingStrategy  string            `json:"loadingStrategy"`
	BaseURL          string            `json:"baseUrl"`
	DefaultNavURL    string            `json:"defaultNavUrl"`
	Signature        string            `json:"signature"`
	SignatureType    string            `json:"signatureType"`
	SignatureOrg     string            `json:"signatureOrg"`
	Translations     map[string]string `json:"translations,omitempty"`
	// These fields are not exposed by the metadata API.
	LatestVersion   string `json:"latestVersion"`
	HasUpdate       bool   `json:"hasUpdate"`
	AngularDetected bool   `json:"angularDetected"`
}

func (h *Handler) pluginMetadata(r *http.Request, namespace, pluginID string) (*pluginSettingsResponse, error) {
	metadataPath := "/apis/plugins.grafana.app/v0alpha1/namespaces/" + namespace + "/metas/" + pluginID
	api := h.MetadataAPI
	if api == nil {
		api = h.API
	}
	rsp, err := upstream.Do(api, r, http.MethodGet, metadataPath, nil, nil)
	if err == nil && rsp.Status == http.StatusNotFound && h.MetadataFallback != nil {
		rsp, err = upstream.Do(h.MetadataFallback, r, http.MethodGet, metadataPath, nil, nil)
	}
	if err != nil {
		return nil, err
	}
	if !rsp.OK() {
		return nil, &apiError{Status: rsp.Status, Message: rsp.Message()}
	}
	var meta struct {
		Spec struct {
			PluginJSON pluginSettingsResponse `json:"pluginJson"`
			Module     struct {
				Path            string `json:"path"`
				Hash            string `json:"hash"`
				LoadingStrategy string `json:"loadingStrategy"`
			} `json:"module"`
			BaseURL   string `json:"baseURL"`
			Signature struct {
				Status string `json:"status"`
				Type   string `json:"type"`
				Org    string `json:"org"`
			} `json:"signature"`
			Translations map[string]string `json:"translations"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(rsp.Body, &meta); err != nil {
		return nil, err
	}
	result := &meta.Spec.PluginJSON
	if (Call{PluginID: result.ID, Subresource: Settings}).validate() != nil {
		return nil, errors.New("invalid plugin metadata response")
	}
	result.Module = meta.Spec.Module.Path
	result.ModuleHash = meta.Spec.Module.Hash
	result.LoadingStrategy = meta.Spec.Module.LoadingStrategy
	result.BaseURL = meta.Spec.BaseURL
	result.Signature = meta.Spec.Signature.Status
	result.SignatureType = meta.Spec.Signature.Type
	result.SignatureOrg = meta.Spec.Signature.Org
	result.Translations = meta.Spec.Translations
	for _, include := range result.Includes {
		if include == nil {
			return nil, errors.New("invalid plugin metadata response: null include")
		}
		if result.Type != "app" {
			include["slug"] = ""
			continue
		}
		slug, _ := include["slug"].(string)
		if slug == "" {
			name, _ := include["name"].(string)
			slug = slugify.Slugify(name)
			include["slug"] = slug
		}
		if include["defaultNav"] == true {
			switch include["type"] {
			case "page":
				result.DefaultNavURL = path.Join("/plugins", result.ID, "page", slug)
			case "dashboard":
				if uid, _ := include["uid"].(string); uid != "" {
					result.DefaultNavURL = "/d/" + uid
				}
			}
		}
	}
	result.DefaultNavURL = path.Join(requestSubURL(r), result.DefaultNavURL)
	return result, nil
}

// serveSettings needs no local plugin store: metadata describes the installed
// plugin, while its app API authorizes and supplies namespace-scoped settings.
func (h *Handler) serveSettings(w http.ResponseWriter, r *http.Request, namespace, pluginID string) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		upstream.WriteError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	plugin, err := h.pluginMetadata(r, namespace, pluginID)
	if err != nil {
		writeSettingsError(w, err)
		return
	}
	if r.Method == http.MethodPost {
		if plugin.Type != "app" {
			upstream.WriteError(w, http.StatusBadRequest, "Plugin is not an app")
			return
		}
		if err := h.authorizeSettingsWrite(r, namespace, plugin.ID); err != nil {
			writeSettingsError(w, err)
			return
		}
		var cmd struct {
			Enabled        bool              `json:"enabled"`
			JSONData       map[string]any    `json:"jsonData"`
			SecureJSONData map[string]string `json:"secureJsonData"`
		}
		if err := json.NewDecoder(r.Body).Decode(&cmd); err != nil {
			upstream.WriteError(w, http.StatusBadRequest, "bad request data")
			return
		}
		if plugin.AutoEnabled && !cmd.Enabled {
			upstream.WriteError(w, http.StatusBadRequest, "Cannot disable auto-enabled plugin")
			return
		}
		if err := h.updateSettings(w, r, namespace, plugin.ID, cmd.Enabled, cmd.JSONData, cmd.SecureJSONData); err != nil {
			writeSettingsError(w, err)
			return
		}
		upstream.WriteJSON(w, http.StatusOK, map[string]string{"message": "Plugin settings updated"})
		return
	}
	if plugin.Type != "app" {
		// Datasource configuration belongs to datasource instances, not app settings.
		plugin.Enabled = false
		plugin.AutoEnabled = false
		plugin.JSONData = nil
		plugin.SecureJSONFields = map[string]bool{}
		upstream.WriteJSON(w, http.StatusOK, plugin)
		return
	}
	settings, err := h.getSettings(r, namespace, plugin.ID)
	if err != nil {
		writeSettingsError(w, err)
		return
	}
	plugin.Enabled = plugin.AutoEnabled || settings.Exists
	plugin.JSONData = settings.JSONData
	plugin.SecureJSONFields = make(map[string]bool, len(settings.SecureFields))
	for _, name := range settings.SecureFields {
		plugin.SecureJSONFields[name] = true
	}
	upstream.WriteJSON(w, http.StatusOK, plugin)
}

func writeSettingsError(w http.ResponseWriter, err error) {
	if apiErr, ok := errors.AsType[*apiError](err); ok {
		upstream.WriteError(w, apiErr.Status, apiErr.Message)
		return
	}
	upstream.WriteError(w, http.StatusInternalServerError, "Failed to access plugin settings")
}
