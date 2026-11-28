// Code generated - EDITING IS FUTILE. DO NOT EDIT.

package v0alpha1

// +k8s:openapi-gen=true
type SettingsSchemaSchemaSettings struct {
	// JSON schema of the plugin's jsonData. Kept open: it is the plugin's own
	// schema, x-grafana-* extensions included.
	Spec map[string]interface{} `json:"spec"`
	// +listType=atomic
	SecureValues []SettingsSchemaSecureValue `json:"secureValues,omitempty"`
}

// NewSettingsSchemaSchemaSettings creates a new SettingsSchemaSchemaSettings object.
func NewSettingsSchemaSchemaSettings() *SettingsSchemaSchemaSettings {
	return &SettingsSchemaSchemaSettings{
		Spec: map[string]interface{}{},
	}
}

// OpenAPIModelName returns the OpenAPI model name for SettingsSchemaSchemaSettings.
func (SettingsSchemaSchemaSettings) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.plugins.pkg.apis.plugins.v0alpha1.SettingsSchemaSchemaSettings"
}

// +k8s:openapi-gen=true
type SettingsSchemaSecureValue struct {
	Key         string  `json:"key"`
	Description *string `json:"description,omitempty"`
	Required    *bool   `json:"required,omitempty"`
}

// NewSettingsSchemaSecureValue creates a new SettingsSchemaSecureValue object.
func NewSettingsSchemaSecureValue() *SettingsSchemaSecureValue {
	return &SettingsSchemaSecureValue{}
}

// OpenAPIModelName returns the OpenAPI model name for SettingsSchemaSecureValue.
func (SettingsSchemaSecureValue) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.plugins.pkg.apis.plugins.v0alpha1.SettingsSchemaSecureValue"
}

// +k8s:openapi-gen=true
type SettingsSchemaSpec struct {
	PluginId string `json:"pluginId"`
	// Version of the plugin the schema was read from.
	Version string `json:"version"`
	// The `settings` block of the plugin's schema/v0alpha1.json, verbatim.
	Settings SettingsSchemaSchemaSettings `json:"settings"`
}

// NewSettingsSchemaSpec creates a new SettingsSchemaSpec object.
func NewSettingsSchemaSpec() *SettingsSchemaSpec {
	return &SettingsSchemaSpec{
		Settings: *NewSettingsSchemaSchemaSettings(),
	}
}

// OpenAPIModelName returns the OpenAPI model name for SettingsSchemaSpec.
func (SettingsSchemaSpec) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.plugins.pkg.apis.plugins.v0alpha1.SettingsSchemaSpec"
}
