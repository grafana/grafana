// Code generated - EDITING IS FUTILE. DO NOT EDIT.

package v0alpha1

// +k8s:openapi-gen=true
type CustomRoutesRouteComponents struct {
	Schemas   map[string]interface{} `json:"schemas,omitempty"`
	Responses map[string]interface{} `json:"responses,omitempty"`
	Examples  map[string]interface{} `json:"examples,omitempty"`
}

// NewCustomRoutesRouteComponents creates a new CustomRoutesRouteComponents object.
func NewCustomRoutesRouteComponents() *CustomRoutesRouteComponents {
	return &CustomRoutesRouteComponents{}
}

// OpenAPIModelName returns the OpenAPI model name for CustomRoutesRouteComponents.
func (CustomRoutesRouteComponents) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomRoutesRouteComponents"
}

// +k8s:openapi-gen=true
type CustomRoutesSpec struct {
	// api is the name of a CustomAPI in the same namespace, which must have a
	// plugin. Fixed once created.
	Api string `json:"api"`
	// version is the API version the routes are served in. Only v0alpha1 is
	// supported for now. Fixed once created.
	Version string `json:"version"`
	// paths are OpenAPI 3.0 Path Items by path, relative to the version root,
	// such as /namespaces/{namespace}/summary. Every path must start with
	// /namespaces/{namespace}/. <resource>/{name}/<subresource> under it
	// declares a subresource of a CustomKind of the same API.
	Paths map[string]interface{} `json:"paths,omitempty"`
	// components are the reusable OpenAPI schemas, responses and examples the
	// paths reference.
	Components *CustomRoutesRouteComponents `json:"components,omitempty"`
}

// NewCustomRoutesSpec creates a new CustomRoutesSpec object.
func NewCustomRoutesSpec() *CustomRoutesSpec {
	return &CustomRoutesSpec{}
}

// OpenAPIModelName returns the OpenAPI model name for CustomRoutesSpec.
func (CustomRoutesSpec) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomRoutesSpec"
}
