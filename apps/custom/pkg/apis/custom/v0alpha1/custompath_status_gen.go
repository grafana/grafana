// Code generated - EDITING IS FUTILE. DO NOT EDIT.

package v0alpha1

// +k8s:openapi-gen=true
type CustomPathstatusOperatorState struct {
	// lastEvaluation is the ResourceVersion last evaluated
	LastEvaluation string `json:"lastEvaluation"`
	// state describes the state of the lastEvaluation.
	// It is limited to three possible states for machine evaluation.
	State CustomPathStatusOperatorStateState `json:"state"`
	// descriptiveState is an optional more descriptive state field which has no requirements on format
	DescriptiveState *string `json:"descriptiveState,omitempty"`
	// details contains any extra information that is operator-specific
	Details map[string]interface{} `json:"details,omitempty"`
}

// NewCustomPathstatusOperatorState creates a new CustomPathstatusOperatorState object.
func NewCustomPathstatusOperatorState() *CustomPathstatusOperatorState {
	return &CustomPathstatusOperatorState{}
}

// OpenAPIModelName returns the OpenAPI model name for CustomPathstatusOperatorState.
func (CustomPathstatusOperatorState) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomPathstatusOperatorState"
}

// +k8s:openapi-gen=true
type CustomPathStatus struct {
	// operatorStates is a map of operator ID to operator state evaluations.
	// Any operator which consumes this kind SHOULD add its state evaluation information to this field.
	OperatorStates map[string]CustomPathstatusOperatorState `json:"operatorStates,omitempty"`
	// additionalFields is reserved for future use
	AdditionalFields map[string]interface{} `json:"additionalFields,omitempty"`
}

// NewCustomPathStatus creates a new CustomPathStatus object.
func NewCustomPathStatus() *CustomPathStatus {
	return &CustomPathStatus{}
}

// OpenAPIModelName returns the OpenAPI model name for CustomPathStatus.
func (CustomPathStatus) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomPathStatus"
}

// +k8s:openapi-gen=true
type CustomPathStatusOperatorStateState string

const (
	CustomPathStatusOperatorStateStateSuccess    CustomPathStatusOperatorStateState = "success"
	CustomPathStatusOperatorStateStateInProgress CustomPathStatusOperatorStateState = "in_progress"
	CustomPathStatusOperatorStateStateFailed     CustomPathStatusOperatorStateState = "failed"
)

// OpenAPIModelName returns the OpenAPI model name for CustomPathStatusOperatorStateState.
func (CustomPathStatusOperatorStateState) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomPathStatusOperatorStateState"
}
