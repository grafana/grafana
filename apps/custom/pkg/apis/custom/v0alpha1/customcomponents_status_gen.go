// Code generated - EDITING IS FUTILE. DO NOT EDIT.

package v0alpha1

// +k8s:openapi-gen=true
type CustomComponentsstatusOperatorState struct {
	// lastEvaluation is the ResourceVersion last evaluated
	LastEvaluation string `json:"lastEvaluation"`
	// state describes the state of the lastEvaluation.
	// It is limited to three possible states for machine evaluation.
	State CustomComponentsStatusOperatorStateState `json:"state"`
	// descriptiveState is an optional more descriptive state field which has no requirements on format
	DescriptiveState *string `json:"descriptiveState,omitempty"`
	// details contains any extra information that is operator-specific
	Details map[string]interface{} `json:"details,omitempty"`
}

// NewCustomComponentsstatusOperatorState creates a new CustomComponentsstatusOperatorState object.
func NewCustomComponentsstatusOperatorState() *CustomComponentsstatusOperatorState {
	return &CustomComponentsstatusOperatorState{}
}

// OpenAPIModelName returns the OpenAPI model name for CustomComponentsstatusOperatorState.
func (CustomComponentsstatusOperatorState) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomComponentsstatusOperatorState"
}

// +k8s:openapi-gen=true
type CustomComponentsStatus struct {
	// operatorStates is a map of operator ID to operator state evaluations.
	// Any operator which consumes this kind SHOULD add its state evaluation information to this field.
	OperatorStates map[string]CustomComponentsstatusOperatorState `json:"operatorStates,omitempty"`
	// additionalFields is reserved for future use
	AdditionalFields map[string]interface{} `json:"additionalFields,omitempty"`
}

// NewCustomComponentsStatus creates a new CustomComponentsStatus object.
func NewCustomComponentsStatus() *CustomComponentsStatus {
	return &CustomComponentsStatus{}
}

// OpenAPIModelName returns the OpenAPI model name for CustomComponentsStatus.
func (CustomComponentsStatus) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomComponentsStatus"
}

// +k8s:openapi-gen=true
type CustomComponentsStatusOperatorStateState string

const (
	CustomComponentsStatusOperatorStateStateSuccess    CustomComponentsStatusOperatorStateState = "success"
	CustomComponentsStatusOperatorStateStateInProgress CustomComponentsStatusOperatorStateState = "in_progress"
	CustomComponentsStatusOperatorStateStateFailed     CustomComponentsStatusOperatorStateState = "failed"
)

// OpenAPIModelName returns the OpenAPI model name for CustomComponentsStatusOperatorStateState.
func (CustomComponentsStatusOperatorStateState) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomComponentsStatusOperatorStateState"
}
