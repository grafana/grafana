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
