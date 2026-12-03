// Code generated - EDITING IS FUTILE. DO NOT EDIT.

package v0alpha1

// +k8s:openapi-gen=true
type CustomAPISpec struct {
	// title is the human-readable name of the API.
	Title       string  `json:"title"`
	Description *string `json:"description,omitempty"`
}

// NewCustomAPISpec creates a new CustomAPISpec object.
func NewCustomAPISpec() *CustomAPISpec {
	return &CustomAPISpec{}
}

// OpenAPIModelName returns the OpenAPI model name for CustomAPISpec.
func (CustomAPISpec) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomAPISpec"
}
