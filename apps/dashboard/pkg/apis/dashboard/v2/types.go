package v2

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// Used in OpenAPI generation to ensure the correct package is used for the generated schema
const OpenAPIPrefix = "com.github.grafana.grafana.apps.dashboard.pkg.apis.dashboard.v2."

// This is like the legacy DTO where access and metadata are all returned in a single call
// +k8s:deepcopy-gen=true
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object
type DashboardWithAccessInfo struct {
	Dashboard `json:",inline"`

	Access DashboardAccess `json:"access"`
}

func (DashboardWithAccessInfo) OpenAPIModelName() string {
	return OpenAPIPrefix + "DashboardWithAccessInfo"
}

// +k8s:deepcopy-gen=true
type DashboardAccess struct {
	// Metadata fields
	Slug     string `json:"slug,omitempty"`
	Url      string `json:"url,omitempty"`
	IsPublic bool   `json:"isPublic"`

	// The permissions part
	CanSave                bool                  `json:"canSave"`
	CanEdit                bool                  `json:"canEdit"`
	CanAdmin               bool                  `json:"canAdmin"`
	CanStar                bool                  `json:"canStar"`
	CanDelete              bool                  `json:"canDelete"`
	AnnotationsPermissions *AnnotationPermission `json:"annotationsPermissions"`
}

func (DashboardAccess) OpenAPIModelName() string {
	return OpenAPIPrefix + "DashboardAccess"
}

// +k8s:deepcopy-gen=true
type AnnotationPermission struct {
	Dashboard AnnotationActions `json:"dashboard"`
}

func (AnnotationPermission) OpenAPIModelName() string {
	return OpenAPIPrefix + "AnnotationPermission"
}

// +k8s:deepcopy-gen=true
type AnnotationActions struct {
	CanAdd    bool `json:"canAdd"`
	CanEdit   bool `json:"canEdit"`
	CanDelete bool `json:"canDelete"`
}

func (AnnotationActions) OpenAPIModelName() string {
	return OpenAPIPrefix + "AnnotationActions"
}

// +k8s:deepcopy-gen=true
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object
type VariableUsage struct {
	metav1.TypeMeta `json:",inline"`

	UsedBy        VariableUsageDashboards `json:"usedBy"`
	MightBeUsedBy VariableUsageDashboards `json:"mightBeUsedBy"`
}

func (VariableUsage) OpenAPIModelName() string {
	return OpenAPIPrefix + "VariableUsage"
}

// +k8s:deepcopy-gen=true
type VariableUsageDashboards struct {
	Total  int64 `json:"total"`
	Hidden int64 `json:"hidden"`
	// +listType=atomic
	Items []VariableUsageDashboard `json:"items"`
}

func (VariableUsageDashboards) OpenAPIModelName() string {
	return OpenAPIPrefix + "VariableUsageDashboards"
}

type VariableUsageDashboard struct {
	Name  string `json:"name"`
	Title string `json:"title"`
}

func (VariableUsageDashboard) OpenAPIModelName() string {
	return OpenAPIPrefix + "VariableUsageDashboard"
}
