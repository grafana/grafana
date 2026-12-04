// Code generated - EDITING IS FUTILE. DO NOT EDIT.

package v0alpha1

// +k8s:openapi-gen=true
type CustomPathSpec struct {
	Api     string `json:"api"`
	Version string `json:"version"`
	// Relative to the version root, including /namespaces/{namespace}/.
	Path string `json:"path"`
	// An OpenAPI 3.0 Path Item, including its HTTP operations.
	Openapi map[string]interface{} `json:"openapi"`
}

// NewCustomPathSpec creates a new CustomPathSpec object.
func NewCustomPathSpec() *CustomPathSpec {
	return &CustomPathSpec{
		Openapi: map[string]interface{}{},
	}
}

// OpenAPIModelName returns the OpenAPI model name for CustomPathSpec.
func (CustomPathSpec) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomPathSpec"
}
