// Code generated - EDITING IS FUTILE. DO NOT EDIT.

package v0alpha1

// +k8s:openapi-gen=true
type CustomAPISpec struct {
	// title is the human-readable name of the API.
	Title       string  `json:"title"`
	Description *string `json:"description,omitempty"`
	// plugin is the ID of the plugin that owns the API, and that the router
	// sends its kinds' admission hooks and its routes to. Fixed once created.
	Plugin *string `json:"plugin,omitempty"`
}

// NewCustomAPISpec creates a new CustomAPISpec object.
func NewCustomAPISpec() *CustomAPISpec {
	return &CustomAPISpec{}
}

// OpenAPIModelName returns the OpenAPI model name for CustomAPISpec.
func (CustomAPISpec) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomAPISpec"
}
