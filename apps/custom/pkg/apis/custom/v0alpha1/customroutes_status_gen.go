// Code generated - EDITING IS FUTILE. DO NOT EDIT.

package v0alpha1

// +k8s:openapi-gen=true
type CustomRoutesstatusOperatorState struct {
	// lastEvaluation is the ResourceVersion last evaluated
	LastEvaluation string `json:"lastEvaluation"`
	// state describes the state of the lastEvaluation.
	// It is limited to three possible states for machine evaluation.
	State CustomRoutesStatusOperatorStateState `json:"state"`
	// descriptiveState is an optional more descriptive state field which has no requirements on format
	DescriptiveState *string `json:"descriptiveState,omitempty"`
	// details contains any extra information that is operator-specific
	Details map[string]interface{} `json:"details,omitempty"`
}

// NewCustomRoutesstatusOperatorState creates a new CustomRoutesstatusOperatorState object.
func NewCustomRoutesstatusOperatorState() *CustomRoutesstatusOperatorState {
	return &CustomRoutesstatusOperatorState{}
}

// OpenAPIModelName returns the OpenAPI model name for CustomRoutesstatusOperatorState.
func (CustomRoutesstatusOperatorState) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomRoutesstatusOperatorState"
}

// +k8s:openapi-gen=true
type CustomRoutesStatus struct {
	// operatorStates is a map of operator ID to operator state evaluations.
	// Any operator which consumes this kind SHOULD add its state evaluation information to this field.
	OperatorStates map[string]CustomRoutesstatusOperatorState `json:"operatorStates,omitempty"`
	// additionalFields is reserved for future use
	AdditionalFields map[string]interface{} `json:"additionalFields,omitempty"`
}

// NewCustomRoutesStatus creates a new CustomRoutesStatus object.
func NewCustomRoutesStatus() *CustomRoutesStatus {
	return &CustomRoutesStatus{}
}

// OpenAPIModelName returns the OpenAPI model name for CustomRoutesStatus.
func (CustomRoutesStatus) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomRoutesStatus"
}

// +k8s:openapi-gen=true
type CustomRoutesStatusOperatorStateState string

const (
	CustomRoutesStatusOperatorStateStateSuccess    CustomRoutesStatusOperatorStateState = "success"
	CustomRoutesStatusOperatorStateStateInProgress CustomRoutesStatusOperatorStateState = "in_progress"
	CustomRoutesStatusOperatorStateStateFailed     CustomRoutesStatusOperatorStateState = "failed"
)

// OpenAPIModelName returns the OpenAPI model name for CustomRoutesStatusOperatorStateState.
func (CustomRoutesStatusOperatorStateState) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomRoutesStatusOperatorStateState"
}
