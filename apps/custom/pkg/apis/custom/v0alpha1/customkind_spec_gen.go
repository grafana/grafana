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
