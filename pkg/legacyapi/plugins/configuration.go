package plugins

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana/pkg/legacyapi/internal/upstream"
)

// appSettings contains the configuration returned by the app settings API.
type appSettings struct {
	// Exists includes synthetic settings returned for auto-enabled apps.
	Exists   bool
	JSONData map[string]any
	// SecureFields are the names of the configured secure values.
	SecureFields []string
}

// apiError is a refusal from the app settings API.
type apiError struct {
	Status  int
	Message string
}

func (e *apiError) Error() string { return e.Message }

// getSettings reads the saved settings of an app plugin from the app settings
// API, which authorizes app access. A refusal from the API is returned as an
// *apiError, so the caller can pass it on.
func (h *Handler) getSettings(r *http.Request, namespace, pluginID string) (*appSettings, error) {
	if namespace == "" || (Call{PluginID: pluginID, Subresource: Settings}).validate() != nil {
		return nil, &apiError{Status: http.StatusBadRequest, Message: "Invalid plugin request"}
	}
	rsp, err := upstream.Do(h.API, r, http.MethodGet, settingsPath(namespace, pluginID), nil, nil)
	if err != nil {
		return nil, err
	}
	if rsp.Status == http.StatusNotFound {
		return &appSettings{}, nil
	}
	if !rsp.OK() {
		return nil, &apiError{Status: rsp.Status, Message: rsp.Message()}
	}
	obj, err := decodeSettings(rsp.Body)
	if err != nil {
		return nil, err
	}
	settings := &appSettings{Exists: true, JSONData: obj["spec"].(map[string]any)}
	secure, _ := obj["secure"].(map[string]any)
	for name := range secure {
		settings.SecureFields = append(settings.SecureFields, name)
	}
	return settings, nil
}

// updateSettings maps enabling to creating settings and disabling to deleting them.
// Existing secure references must survive updates that omit their plaintext values.
// It adds the warnings of a successful write to w's headers.
func (h *Handler) updateSettings(w http.ResponseWriter, r *http.Request, namespace, pluginID string, enabled bool, data map[string]any, secrets map[string]string) error {
	if namespace == "" || (Call{PluginID: pluginID, Subresource: Settings}).validate() != nil {
		return &apiError{Status: http.StatusBadRequest, Message: "Invalid plugin request"}
	}
	path := settingsPath(namespace, pluginID)
	if !enabled {
		rsp, err := upstream.Do(h.SettingsWriteAPI, r, http.MethodDelete, path, nil, nil)
		if err != nil {
			return err
		}
		if !rsp.OK() && rsp.Status != http.StatusNotFound {
			return &apiError{Status: rsp.Status, Message: rsp.Message()}
		}
		return nil
	}
	rsp, err := upstream.Do(h.SettingsWriteAPI, r, http.MethodGet, path, nil, nil)
	if err != nil {
		return err
	}
	method := http.MethodPut
	var obj map[string]any
	if rsp.Status == http.StatusNotFound {
		method = http.MethodPost
		path = strings.TrimSuffix(path, "/"+settingsName)
		obj = map[string]any{
			"apiVersion": pluginID + "/" + settingsVersion,
			"kind":       "Settings",
			"metadata":   map[string]any{"name": settingsName},
		}
	} else if !rsp.OK() {
		return &apiError{Status: rsp.Status, Message: rsp.Message()}
	} else {
		obj, err = decodeSettings(rsp.Body)
		if err != nil {
			return err
		}
	}
	if data == nil {
		data = map[string]any{}
	}
	obj["spec"] = data
	secure, _ := obj["secure"].(map[string]any)
	if secure == nil {
		secure = map[string]any{}
	}
	for name, value := range secrets {
		if value == "" {
			secure[name] = map[string]any{"remove": true}
		} else {
			secure[name] = map[string]any{"create": value}
		}
	}
	obj["secure"] = secure
	body, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	// The settings API rejects a spec that does not match the plugin's schema by
	// default. This endpoint has always accepted any jsonData, so it only warns
	// unless the caller asks for another mode.
	validation := r.URL.Query().Get("fieldValidation")
	if validation == "" {
		validation = metav1.FieldValidationWarn
	}
	query := url.Values{"fieldValidation": {validation}}
	rsp, err = upstream.Do(h.SettingsWriteAPI, r, method, path, query, body)
	if err != nil {
		return err
	}
	if !rsp.OK() {
		return &apiError{Status: rsp.Status, Message: rsp.Message()}
	}
	for _, warning := range rsp.Header.Values("Warning") {
		w.Header().Add("Warning", warning)
	}
	return nil
}

func decodeSettings(body []byte) (map[string]any, error) {
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil {
		return nil, err
	}
	if _, ok := obj["spec"].(map[string]any); !ok {
		return nil, errors.New("invalid plugin settings response: expected spec object")
	}
	if secure := obj["secure"]; secure != nil {
		if _, ok := secure.(map[string]any); !ok {
			return nil, errors.New("invalid plugin settings response: expected secure object")
		}
	}
	return obj, nil
}
