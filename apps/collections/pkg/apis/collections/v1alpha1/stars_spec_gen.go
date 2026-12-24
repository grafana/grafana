// Code generated - EDITING IS FUTILE. DO NOT EDIT.

package v1alpha1

type StarsResource struct {
	Group string `json:"group"`
	Kind  string `json:"kind"`
	// The set of resources
	// +listType=set
	Names []string `json:"names"`
}

// NewStarsResource creates a new StarsResource object.
func NewStarsResource() *StarsResource {
	return &StarsResource{
		Names: []string{},
	}
}

// OpenAPIModelName returns the OpenAPI model name for StarsResource.
func (StarsResource) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.collections.pkg.apis.collections.v1alpha1.StarsResource"
}

type StarsSpec struct {
	Resource []StarsResource `json:"resource"`
}

// NewStarsSpec creates a new StarsSpec object.
func NewStarsSpec() *StarsSpec {
	return &StarsSpec{
		Resource: []StarsResource{},
	}
}

// OpenAPIModelName returns the OpenAPI model name for StarsSpec.
func (StarsSpec) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.collections.pkg.apis.collections.v1alpha1.StarsSpec"
}
