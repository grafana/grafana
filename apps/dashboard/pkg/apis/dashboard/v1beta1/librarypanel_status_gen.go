// Code generated - EDITING IS FUTILE. DO NOT EDIT.

package v1beta1

// +k8s:openapi-gen=true
type LibraryPanelStatus struct {
	Warnings []string `json:"warnings,omitempty"`
}

// NewLibraryPanelStatus creates a new LibraryPanelStatus object.
func NewLibraryPanelStatus() *LibraryPanelStatus {
	return &LibraryPanelStatus{}
}

// OpenAPIModelName returns the OpenAPI model name for LibraryPanelStatus.
func (LibraryPanelStatus) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.dashboard.pkg.apis.dashboard.v1beta1.LibraryPanelStatus"
}
