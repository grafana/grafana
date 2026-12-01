// Code generated - EDITING IS FUTILE. DO NOT EDIT.

package v1beta1

// +k8s:openapi-gen=true
type LibraryPanelSpec struct {
	Title string                 `json:"title"`
	Panel map[string]interface{} `json:"panel"`
}

// NewLibraryPanelSpec creates a new LibraryPanelSpec object.
func NewLibraryPanelSpec() *LibraryPanelSpec {
	return &LibraryPanelSpec{
		Panel: map[string]interface{}{},
	}
}

// OpenAPIModelName returns the OpenAPI model name for LibraryPanelSpec.
func (LibraryPanelSpec) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.dashboard.pkg.apis.dashboard.v1beta1.LibraryPanelSpec"
}
