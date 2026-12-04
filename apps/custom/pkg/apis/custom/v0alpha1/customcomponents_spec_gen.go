// Code generated - EDITING IS FUTILE. DO NOT EDIT.

package v0alpha1

// +k8s:openapi-gen=true
type CustomComponentsSpec struct {
	Api       string                 `json:"api"`
	Version   string                 `json:"version"`
	Schemas   map[string]interface{} `json:"schemas,omitempty"`
	Responses map[string]interface{} `json:"responses,omitempty"`
	Examples  map[string]interface{} `json:"examples,omitempty"`
}

// NewCustomComponentsSpec creates a new CustomComponentsSpec object.
func NewCustomComponentsSpec() *CustomComponentsSpec {
	return &CustomComponentsSpec{}
}

// OpenAPIModelName returns the OpenAPI model name for CustomComponentsSpec.
func (CustomComponentsSpec) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomComponentsSpec"
}
