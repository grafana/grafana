// Code generated - EDITING IS FUTILE. DO NOT EDIT.

package v1beta1

// +k8s:openapi-gen=true
type GetSearchAnnotationItem struct {
	ApiVersion string                  `json:"apiVersion"`
	Kind       string                  `json:"kind"`
	Metadata   map[string]interface{}  `json:"metadata"`
	Spec       GetSearchAnnotationSpec `json:"spec"`
}

// NewGetSearchAnnotationItem creates a new GetSearchAnnotationItem object.
func NewGetSearchAnnotationItem() *GetSearchAnnotationItem {
	return &GetSearchAnnotationItem{
		Metadata: map[string]interface{}{},
		Spec:     *NewGetSearchAnnotationSpec(),
	}
}

// OpenAPIModelName returns the OpenAPI model name for GetSearchAnnotationItem.
func (GetSearchAnnotationItem) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.annotation.pkg.apis.annotation.v1beta1.GetSearchAnnotationItem"
}

// +k8s:openapi-gen=true
type GetSearchAnnotationSpec struct {
	// Text of the annotation.
	Text string `json:"text"`
	// Start time of the annotation, in Unix milliseconds.
	Time int64 `json:"time"`
	// End time of the annotation, in Unix milliseconds.
	// Optional. Set it to make the annotation a region.
	TimeEnd *int64 `json:"timeEnd,omitempty"`
	// UID of the dashboard the annotation belongs to.
	// Optional. Omit it for an organization-wide annotation.
	DashboardUID *string `json:"dashboardUID,omitempty"`
	// ID of the panel the annotation belongs to, within the dashboard set by dashboardUID.
	// Optional. Omit it to show the annotation on every panel of the dashboard.
	PanelID *int64 `json:"panelID,omitempty"`
	// Tags used to categorize and filter annotations.
	Tags []string `json:"tags,omitempty"`
	// Names of the scopes the annotation applies to.
	Scopes []string `json:"scopes,omitempty"`
}

// NewGetSearchAnnotationSpec creates a new GetSearchAnnotationSpec object.
func NewGetSearchAnnotationSpec() *GetSearchAnnotationSpec {
	return &GetSearchAnnotationSpec{}
}

// OpenAPIModelName returns the OpenAPI model name for GetSearchAnnotationSpec.
func (GetSearchAnnotationSpec) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.annotation.pkg.apis.annotation.v1beta1.GetSearchAnnotationSpec"
}

// +k8s:openapi-gen=true
type GetSearchResponse struct {
	Metadata GetSearchV1beta1ResponseMetadata `json:"metadata"`
	// List of annotations matching the query.
	Items []GetSearchAnnotationItem `json:"items"`
}

// NewGetSearchResponse creates a new GetSearchResponse object.
func NewGetSearchResponse() *GetSearchResponse {
	return &GetSearchResponse{
		Metadata: *NewGetSearchV1beta1ResponseMetadata(),
		Items:    []GetSearchAnnotationItem{},
	}
}

// OpenAPIModelName returns the OpenAPI model name for GetSearchResponse.
func (GetSearchResponse) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.annotation.pkg.apis.annotation.v1beta1.GetSearchResponse"
}

// +k8s:openapi-gen=true
type GetSearchV1beta1ResponseMetadata struct {
	// Token for the next page. Pass it as the continue parameter. Empty on the last page.
	Continue *string `json:"continue,omitempty"`
}

// NewGetSearchV1beta1ResponseMetadata creates a new GetSearchV1beta1ResponseMetadata object.
func NewGetSearchV1beta1ResponseMetadata() *GetSearchV1beta1ResponseMetadata {
	return &GetSearchV1beta1ResponseMetadata{}
}

// OpenAPIModelName returns the OpenAPI model name for GetSearchV1beta1ResponseMetadata.
func (GetSearchV1beta1ResponseMetadata) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.annotation.pkg.apis.annotation.v1beta1.GetSearchV1beta1ResponseMetadata"
}
