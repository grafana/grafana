// Code generated - EDITING IS FUTILE. DO NOT EDIT.

package v0alpha1

// +k8s:openapi-gen=true
type CustomKindKindVersion struct {
	// name is the version name. Only v0alpha1 is supported for now.
	Name string `json:"name"`
	// schema is the OpenAPI v3 schema of the declared kind's spec.
	Schema map[string]interface{} `json:"schema"`
}

// NewCustomKindKindVersion creates a new CustomKindKindVersion object.
func NewCustomKindKindVersion() *CustomKindKindVersion {
	return &CustomKindKindVersion{
		Schema: map[string]interface{}{},
	}
}

// OpenAPIModelName returns the OpenAPI model name for CustomKindKindVersion.
func (CustomKindKindVersion) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomKindKindVersion"
}

// The hook the plugin runs for each operation on the kind's objects. Every hook
// is one admission review, whose answer accepts or refuses the write: validate
// runs it once the object is final, and mutate runs it earlier and also applies
// the object the plugin returns. An unset operation isn't sent to the plugin.
// +k8s:openapi-gen=true
type CustomKindKindAdmission struct {
	Create *CustomKindAdmissionHook `json:"create,omitempty"`
	Update *CustomKindAdmissionHook `json:"update,omitempty"`
	// A delete has no incoming object to change, so admission refuses mutate.
	Delete *CustomKindAdmissionHook `json:"delete,omitempty"`
}

// NewCustomKindKindAdmission creates a new CustomKindKindAdmission object.
func NewCustomKindKindAdmission() *CustomKindKindAdmission {
	return &CustomKindKindAdmission{}
}

// OpenAPIModelName returns the OpenAPI model name for CustomKindKindAdmission.
func (CustomKindKindAdmission) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomKindKindAdmission"
}

// +k8s:openapi-gen=true
type CustomKindAdmissionHook string

const (
	CustomKindAdmissionHookValidate CustomKindAdmissionHook = "validate"
	CustomKindAdmissionHookMutate   CustomKindAdmissionHook = "mutate"
)

// OpenAPIModelName returns the OpenAPI model name for CustomKindAdmissionHook.
func (CustomKindAdmissionHook) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomKindAdmissionHook"
}

// Each unset endpoint keeps its default.
// +k8s:openapi-gen=true
type CustomKindKindSearch struct {
	// endpoint declares whether the kind serves /search. Defaults to true.
	Endpoint *bool `json:"endpoint,omitempty"`
	// trash declares whether the kind serves /trash. Not supported yet, since
	// only kinds storage allows can serve it: admission refuses true.
	Trash *bool `json:"trash,omitempty"`
	// hybrid declares whether the kind serves /search/hybrid. Not supported
	// yet, since runtime kinds have no embeddings: admission refuses true.
	Hybrid *bool `json:"hybrid,omitempty"`
	// global declares whether the kind is in the namespace-wide search index.
	// Not supported yet, since storage neither indexes runtime kinds there nor
	// has roles to check their results by: admission refuses true.
	Global *bool `json:"global,omitempty"`
}

// NewCustomKindKindSearch creates a new CustomKindKindSearch object.
func NewCustomKindKindSearch() *CustomKindKindSearch {
	return &CustomKindKindSearch{}
}

// OpenAPIModelName returns the OpenAPI model name for CustomKindKindSearch.
func (CustomKindKindSearch) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomKindKindSearch"
}

// +k8s:openapi-gen=true
type CustomKindKindExtensions struct {
	// provisioning declares whether provisioning (Git Sync) manages the kind.
	Provisioning *CustomKindKindProvisioning `json:"provisioning,omitempty"`
	// ui declares how user interfaces display the kind.
	Ui *CustomKindKindUI `json:"ui,omitempty"`
}

// NewCustomKindKindExtensions creates a new CustomKindKindExtensions object.
func NewCustomKindKindExtensions() *CustomKindKindExtensions {
	return &CustomKindKindExtensions{}
}

// OpenAPIModelName returns the OpenAPI model name for CustomKindKindExtensions.
func (CustomKindKindExtensions) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomKindKindExtensions"
}

// +k8s:openapi-gen=true
type CustomKindKindProvisioning struct {
	// enabled declares whether provisioning manages objects of the kind.
	// Defaults to true.
	Enabled *bool `json:"enabled,omitempty"`
}

// NewCustomKindKindProvisioning creates a new CustomKindKindProvisioning object.
func NewCustomKindKindProvisioning() *CustomKindKindProvisioning {
	return &CustomKindKindProvisioning{}
}

// OpenAPIModelName returns the OpenAPI model name for CustomKindKindProvisioning.
func (CustomKindKindProvisioning) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomKindKindProvisioning"
}

// +k8s:openapi-gen=true
type CustomKindKindUI struct {
	// icon is the name of a Grafana UI icon for the kind.
	Icon *string `json:"icon,omitempty"`
	// route is the path of the page of one object, such as
	// /a/my-plugin/widgets/{name}. It must contain {name} and be a page of the
	// CustomAPI's plugin, so only an API with a plugin can have one.
	Route *string `json:"route,omitempty"`
	// createRoute is the path of the page that creates an object, such as
	// /a/my-plugin/widgets/new. It must be a page of the CustomAPI's plugin.
	CreateRoute *string `json:"createRoute,omitempty"`
	// label is the English name of the kind inside a sentence, such as widget.
	Label *string `json:"label,omitempty"`
	// labelPlural is the plural of label, such as widgets.
	LabelPlural *string `json:"labelPlural,omitempty"`
}

// NewCustomKindKindUI creates a new CustomKindKindUI object.
func NewCustomKindKindUI() *CustomKindKindUI {
	return &CustomKindKindUI{}
}

// OpenAPIModelName returns the OpenAPI model name for CustomKindKindUI.
func (CustomKindKindUI) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomKindKindUI"
}

// +k8s:openapi-gen=true
type CustomKindSpec struct {
	// api is the name of a CustomAPI in the same namespace.
	// It is a DNS label of at most 15 characters. Fixed once created.
	Api string `json:"api"`
	// kind is the declared kind's name, such as Widget. At most 31 characters.
	// Fixed once created.
	Kind string `json:"kind"`
	// resource is the lowercase plural name in the API path, such as widgets.
	// It is a DNS label of at most 31 characters. Fixed once created.
	Resource string `json:"resource"`
	// folderScoped places objects of the declared kind in folders. Not
	// supported yet: admission refuses true.
	FolderScoped *bool `json:"folderScoped,omitempty"`
	// versions the declared kind serves. Only v0alpha1 is supported for now.
	Versions []CustomKindKindVersion `json:"versions"`
	// admission declares the hooks the router sends to the plugin of the
	// CustomAPI, for writes of the declared kind's objects. Only allowed when
	// the CustomAPI has a plugin.
	Admission *CustomKindKindAdmission `json:"admission,omitempty"`
	// search declares which search endpoints the declared kind serves.
	Search *CustomKindKindSearch `json:"search,omitempty"`
	// extensions declare how other Grafana features treat the declared kind.
	Extensions *CustomKindKindExtensions `json:"extensions,omitempty"`
}

// NewCustomKindSpec creates a new CustomKindSpec object.
func NewCustomKindSpec() *CustomKindSpec {
	return &CustomKindSpec{
		Versions: []CustomKindKindVersion{},
	}
}

// OpenAPIModelName returns the OpenAPI model name for CustomKindSpec.
func (CustomKindSpec) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomKindSpec"
}
