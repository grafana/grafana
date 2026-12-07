// Code generated - EDITING IS FUTILE. DO NOT EDIT.

package v0alpha1

// +k8s:openapi-gen=true
type CustomAPIstatusOperatorState struct {
	// lastEvaluation is the ResourceVersion last evaluated
	LastEvaluation string `json:"lastEvaluation"`
	// state describes the state of the lastEvaluation.
	// It is limited to three possible states for machine evaluation.
	State CustomAPIStatusOperatorStateState `json:"state"`
	// descriptiveState is an optional more descriptive state field which has no requirements on format
	DescriptiveState *string `json:"descriptiveState,omitempty"`
	// details contains any extra information that is operator-specific
	Details map[string]interface{} `json:"details,omitempty"`
}

// NewCustomAPIstatusOperatorState creates a new CustomAPIstatusOperatorState object.
func NewCustomAPIstatusOperatorState() *CustomAPIstatusOperatorState {
	return &CustomAPIstatusOperatorState{}
}

// OpenAPIModelName returns the OpenAPI model name for CustomAPIstatusOperatorState.
func (CustomAPIstatusOperatorState) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomAPIstatusOperatorState"
}

// +k8s:openapi-gen=true
type CustomAPIStatus struct {
	// operatorStates is a map of operator ID to operator state evaluations.
	// Any operator which consumes this kind SHOULD add its state evaluation information to this field.
	OperatorStates map[string]CustomAPIstatusOperatorState `json:"operatorStates,omitempty"`
	// additionalFields is reserved for future use
	AdditionalFields map[string]interface{} `json:"additionalFields,omitempty"`
}

// NewCustomAPIStatus creates a new CustomAPIStatus object.
func NewCustomAPIStatus() *CustomAPIStatus {
	return &CustomAPIStatus{}
}

// OpenAPIModelName returns the OpenAPI model name for CustomAPIStatus.
func (CustomAPIStatus) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomAPIStatus"
}

// +k8s:openapi-gen=true
type CustomAPIStatusOperatorStateState string

const (
	CustomAPIStatusOperatorStateStateSuccess    CustomAPIStatusOperatorStateState = "success"
	CustomAPIStatusOperatorStateStateInProgress CustomAPIStatusOperatorStateState = "in_progress"
	CustomAPIStatusOperatorStateStateFailed     CustomAPIStatusOperatorStateState = "failed"
)

// OpenAPIModelName returns the OpenAPI model name for CustomAPIStatusOperatorStateState.
func (CustomAPIStatusOperatorStateState) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomAPIStatusOperatorStateState"
}
