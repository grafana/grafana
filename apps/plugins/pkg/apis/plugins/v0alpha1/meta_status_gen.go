// Code generated - EDITING IS FUTILE. DO NOT EDIT.

package v0alpha1

// +k8s:openapi-gen=true
type MetaStatus struct {
	// Present when the plugin's metadata could not be resolved. The spec is then empty, so identify
	// the plugin by metadata.name and check this before reading anything else.
	Resolution *MetaV0alpha1StatusResolution `json:"resolution,omitempty"`
}

// NewMetaStatus creates a new MetaStatus object.
func NewMetaStatus() *MetaStatus {
	return &MetaStatus{}
}

// OpenAPIModelName returns the OpenAPI model name for MetaStatus.
func (MetaStatus) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.plugins.pkg.apis.plugins.v0alpha1.MetaStatus"
}

// +k8s:openapi-gen=true
type MetaV0alpha1StatusResolution struct {
	Reason    MetaV0alpha1StatusResolutionReason `json:"reason"`
	Message   string                             `json:"message"`
	Retryable bool                               `json:"retryable"`
}

// NewMetaV0alpha1StatusResolution creates a new MetaV0alpha1StatusResolution object.
func NewMetaV0alpha1StatusResolution() *MetaV0alpha1StatusResolution {
	return &MetaV0alpha1StatusResolution{}
}

// OpenAPIModelName returns the OpenAPI model name for MetaV0alpha1StatusResolution.
func (MetaV0alpha1StatusResolution) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.plugins.pkg.apis.plugins.v0alpha1.MetaV0alpha1StatusResolution"
}

// +k8s:openapi-gen=true
type MetaV0alpha1StatusResolutionReason string

const (
	MetaV0alpha1StatusResolutionReasonNotFound    MetaV0alpha1StatusResolutionReason = "NotFound"
	MetaV0alpha1StatusResolutionReasonUnavailable MetaV0alpha1StatusResolutionReason = "Unavailable"
	MetaV0alpha1StatusResolutionReasonInvalid     MetaV0alpha1StatusResolutionReason = "Invalid"
)

// OpenAPIModelName returns the OpenAPI model name for MetaV0alpha1StatusResolutionReason.
func (MetaV0alpha1StatusResolutionReason) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.plugins.pkg.apis.plugins.v0alpha1.MetaV0alpha1StatusResolutionReason"
}
