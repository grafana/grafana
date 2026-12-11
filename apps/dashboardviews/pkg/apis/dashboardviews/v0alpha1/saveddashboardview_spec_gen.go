// Code generated - EDITING IS FUTILE. DO NOT EDIT.

package v0alpha1

import (
	json "encoding/json"
	errors "errors"
)

// +k8s:openapi-gen=true
type SavedDashboardViewSavedViewVariable struct {
	Name string `json:"name"`
	// "adhoc" | "query" | "custom" | ...
	Type string `json:"type"`
	// value is omitted for ad hoc variables, which use filters instead.
	Value   *SavedDashboardViewStringOrArrayOfString `json:"value,omitempty"`
	Filters []SavedDashboardViewSavedViewFilter      `json:"filters,omitempty"`
	// originFilters records edits to the dashboard's own default filters and group-bys, which live
	// apart from filters. Only entries that differ from the dashboard default are stored.
	OriginFilters []SavedDashboardViewSavedViewOriginFilter `json:"originFilters,omitempty"`
}

// NewSavedDashboardViewSavedViewVariable creates a new SavedDashboardViewSavedViewVariable object.
func NewSavedDashboardViewSavedViewVariable() *SavedDashboardViewSavedViewVariable {
	return &SavedDashboardViewSavedViewVariable{}
}

// OpenAPIModelName returns the OpenAPI model name for SavedDashboardViewSavedViewVariable.
func (SavedDashboardViewSavedViewVariable) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.dashboardviews.pkg.apis.dashboardviews.v0alpha1.SavedDashboardViewSavedViewVariable"
}

// +k8s:openapi-gen=true
type SavedDashboardViewSavedViewFilter struct {
	Key      string `json:"key"`
	Operator string `json:"operator"`
	Value    string `json:"value"`
	// values holds the selection for multi-value operators.
	Values []string `json:"values,omitempty"`
	// Display labels, kept so applied filters show the same chips as when they were saved.
	KeyLabel    *string  `json:"keyLabel,omitempty"`
	ValueLabels []string `json:"valueLabels,omitempty"`
}

// NewSavedDashboardViewSavedViewFilter creates a new SavedDashboardViewSavedViewFilter object.
func NewSavedDashboardViewSavedViewFilter() *SavedDashboardViewSavedViewFilter {
	return &SavedDashboardViewSavedViewFilter{}
}

// OpenAPIModelName returns the OpenAPI model name for SavedDashboardViewSavedViewFilter.
func (SavedDashboardViewSavedViewFilter) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.dashboardviews.pkg.apis.dashboardviews.v0alpha1.SavedDashboardViewSavedViewFilter"
}

// +k8s:openapi-gen=true
type SavedDashboardViewSavedViewOriginFilter struct {
	Key      string `json:"key"`
	Operator string `json:"operator"`
	Value    string `json:"value"`
	// values holds the selection for multi-value operators.
	Values []string `json:"values,omitempty"`
	// dismissed marks a default group-by the viewer removed.
	Dismissed *bool `json:"dismissed,omitempty"`
}

// NewSavedDashboardViewSavedViewOriginFilter creates a new SavedDashboardViewSavedViewOriginFilter object.
func NewSavedDashboardViewSavedViewOriginFilter() *SavedDashboardViewSavedViewOriginFilter {
	return &SavedDashboardViewSavedViewOriginFilter{}
}

// OpenAPIModelName returns the OpenAPI model name for SavedDashboardViewSavedViewOriginFilter.
func (SavedDashboardViewSavedViewOriginFilter) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.dashboardviews.pkg.apis.dashboardviews.v0alpha1.SavedDashboardViewSavedViewOriginFilter"
}

// +k8s:openapi-gen=true
type SavedDashboardViewSavedViewSectionFilter struct {
	SectionKind SavedDashboardViewSavedViewSectionFilterSectionKind `json:"sectionKind"`
	SectionKey  string                                              `json:"sectionKey"`
	// sectionTitle guards against layout edits leaving sectionKey pointing at a different section.
	SectionTitle *string                               `json:"sectionTitle,omitempty"`
	Variables    []SavedDashboardViewSavedViewVariable `json:"variables"`
}

// NewSavedDashboardViewSavedViewSectionFilter creates a new SavedDashboardViewSavedViewSectionFilter object.
func NewSavedDashboardViewSavedViewSectionFilter() *SavedDashboardViewSavedViewSectionFilter {
	return &SavedDashboardViewSavedViewSectionFilter{
		Variables: []SavedDashboardViewSavedViewVariable{},
	}
}

// OpenAPIModelName returns the OpenAPI model name for SavedDashboardViewSavedViewSectionFilter.
func (SavedDashboardViewSavedViewSectionFilter) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.dashboardviews.pkg.apis.dashboardviews.v0alpha1.SavedDashboardViewSavedViewSectionFilter"
}

// +k8s:openapi-gen=true
type SavedDashboardViewSpec struct {
	// dashboardUID is the dashboard this view belongs to.
	DashboardUID string `json:"dashboardUID"`
	// name is the user-facing title, distinct from the generated metadata.name.
	Name      string                                  `json:"name"`
	TimeRange SavedDashboardViewV0alpha1SpecTimeRange `json:"timeRange"`
	Variables []SavedDashboardViewSavedViewVariable   `json:"variables"`
	// sectionFilters captures ad hoc filters scoped to a tab or row.
	SectionFilters []SavedDashboardViewSavedViewSectionFilter `json:"sectionFilters,omitempty"`
}

// NewSavedDashboardViewSpec creates a new SavedDashboardViewSpec object.
func NewSavedDashboardViewSpec() *SavedDashboardViewSpec {
	return &SavedDashboardViewSpec{
		TimeRange: *NewSavedDashboardViewV0alpha1SpecTimeRange(),
		Variables: []SavedDashboardViewSavedViewVariable{},
	}
}

// OpenAPIModelName returns the OpenAPI model name for SavedDashboardViewSpec.
func (SavedDashboardViewSpec) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.dashboardviews.pkg.apis.dashboardviews.v0alpha1.SavedDashboardViewSpec"
}

// +k8s:openapi-gen=true
type SavedDashboardViewV0alpha1SpecTimeRange struct {
	From     string  `json:"from"`
	To       string  `json:"to"`
	Timezone *string `json:"timezone,omitempty"`
}

// NewSavedDashboardViewV0alpha1SpecTimeRange creates a new SavedDashboardViewV0alpha1SpecTimeRange object.
func NewSavedDashboardViewV0alpha1SpecTimeRange() *SavedDashboardViewV0alpha1SpecTimeRange {
	return &SavedDashboardViewV0alpha1SpecTimeRange{}
}

// OpenAPIModelName returns the OpenAPI model name for SavedDashboardViewV0alpha1SpecTimeRange.
func (SavedDashboardViewV0alpha1SpecTimeRange) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.dashboardviews.pkg.apis.dashboardviews.v0alpha1.SavedDashboardViewV0alpha1SpecTimeRange"
}

// +k8s:openapi-gen=true
type SavedDashboardViewSavedViewSectionFilterSectionKind string

const (
	SavedDashboardViewSavedViewSectionFilterSectionKindTab SavedDashboardViewSavedViewSectionFilterSectionKind = "tab"
	SavedDashboardViewSavedViewSectionFilterSectionKindRow SavedDashboardViewSavedViewSectionFilterSectionKind = "row"
)

// OpenAPIModelName returns the OpenAPI model name for SavedDashboardViewSavedViewSectionFilterSectionKind.
func (SavedDashboardViewSavedViewSectionFilterSectionKind) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.dashboardviews.pkg.apis.dashboardviews.v0alpha1.SavedDashboardViewSavedViewSectionFilterSectionKind"
}

// +k8s:openapi-gen=true
type SavedDashboardViewStringOrArrayOfString struct {
	String        *string  `json:"String,omitempty"`
	ArrayOfString []string `json:"ArrayOfString,omitempty"`
}

// NewSavedDashboardViewStringOrArrayOfString creates a new SavedDashboardViewStringOrArrayOfString object.
func NewSavedDashboardViewStringOrArrayOfString() *SavedDashboardViewStringOrArrayOfString {
	return &SavedDashboardViewStringOrArrayOfString{}
}

// MarshalJSON implements a custom JSON marshalling logic to encode `SavedDashboardViewStringOrArrayOfString` as JSON.
func (resource SavedDashboardViewStringOrArrayOfString) MarshalJSON() ([]byte, error) {
	if resource.String != nil {
		return json.Marshal(resource.String)
	}

	if resource.ArrayOfString != nil {
		return json.Marshal(resource.ArrayOfString)
	}

	return []byte("null"), nil
}

// UnmarshalJSON implements a custom JSON unmarshalling logic to decode `SavedDashboardViewStringOrArrayOfString` from JSON.
func (resource *SavedDashboardViewStringOrArrayOfString) UnmarshalJSON(raw []byte) error {
	if raw == nil {
		return nil
	}

	var errList []error

	// String
	var String string
	if err := json.Unmarshal(raw, &String); err != nil {
		errList = append(errList, err)
		resource.String = nil
	} else {
		resource.String = &String
		return nil
	}

	// ArrayOfString
	var ArrayOfString []string
	if err := json.Unmarshal(raw, &ArrayOfString); err != nil {
		errList = append(errList, err)
		resource.ArrayOfString = nil
	} else {
		resource.ArrayOfString = ArrayOfString
		return nil
	}

	return errors.Join(errList...)
}

// OpenAPIModelName returns the OpenAPI model name for SavedDashboardViewStringOrArrayOfString.
func (SavedDashboardViewStringOrArrayOfString) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.dashboardviews.pkg.apis.dashboardviews.v0alpha1.SavedDashboardViewStringOrArrayOfString"
}
