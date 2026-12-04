// Code generated - EDITING IS FUTILE. DO NOT EDIT.

package v0alpha1

// +k8s:openapi-gen=true
type CustomRouteRouteMethod string

const (
	CustomRouteRouteMethodGET    CustomRouteRouteMethod = "GET"
	CustomRouteRouteMethodPOST   CustomRouteRouteMethod = "POST"
	CustomRouteRouteMethodPUT    CustomRouteRouteMethod = "PUT"
	CustomRouteRouteMethodPATCH  CustomRouteRouteMethod = "PATCH"
	CustomRouteRouteMethodDELETE CustomRouteRouteMethod = "DELETE"
)

// OpenAPIModelName returns the OpenAPI model name for CustomRouteRouteMethod.
func (CustomRouteRouteMethod) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomRouteRouteMethod"
}

// +k8s:openapi-gen=true
type CustomRouteSpec struct {
	// api is the name of a CustomAPI in the same namespace, which must have a
	// plugin. Fixed once created.
	Api string `json:"api"`
	// path is the route's path in the namespace, relative to
	// /apis/<group>/<version>/namespaces/<namespace>/, such as summary.
	// <resource>/{name}/<subresource> declares a subresource of a CustomKind
	// of the same API. Fixed once created.
	Path string `json:"path"`
	// methods are the HTTP methods the route serves.
	Methods []CustomRouteRouteMethod `json:"methods"`
	// summary describes the route in the API's OpenAPI document.
	Summary *string `json:"summary,omitempty"`
}

// NewCustomRouteSpec creates a new CustomRouteSpec object.
func NewCustomRouteSpec() *CustomRouteSpec {
	return &CustomRouteSpec{
		Methods: []CustomRouteRouteMethod{},
	}
}

// OpenAPIModelName returns the OpenAPI model name for CustomRouteSpec.
func (CustomRouteSpec) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomRouteSpec"
}
