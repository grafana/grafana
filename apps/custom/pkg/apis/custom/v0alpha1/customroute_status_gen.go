// Code generated - EDITING IS FUTILE. DO NOT EDIT.

package v0alpha1

// +k8s:openapi-gen=true
type CustomRoutestatusOperatorState struct {
	// lastEvaluation is the ResourceVersion last evaluated
	LastEvaluation string `json:"lastEvaluation"`
	// state describes the state of the lastEvaluation.
	// It is limited to three possible states for machine evaluation.
	State CustomRouteStatusOperatorStateState `json:"state"`
	// descriptiveState is an optional more descriptive state field which has no requirements on format
	DescriptiveState *string `json:"descriptiveState,omitempty"`
	// details contains any extra information that is operator-specific
	Details map[string]interface{} `json:"details,omitempty"`
}

// NewCustomRoutestatusOperatorState creates a new CustomRoutestatusOperatorState object.
func NewCustomRoutestatusOperatorState() *CustomRoutestatusOperatorState {
	return &CustomRoutestatusOperatorState{}
}

// OpenAPIModelName returns the OpenAPI model name for CustomRoutestatusOperatorState.
func (CustomRoutestatusOperatorState) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomRoutestatusOperatorState"
}

// +k8s:openapi-gen=true
type CustomRouteStatus struct {
	// operatorStates is a map of operator ID to operator state evaluations.
	// Any operator which consumes this kind SHOULD add its state evaluation information to this field.
	OperatorStates map[string]CustomRoutestatusOperatorState `json:"operatorStates,omitempty"`
	// additionalFields is reserved for future use
	AdditionalFields map[string]interface{} `json:"additionalFields,omitempty"`
}

// NewCustomRouteStatus creates a new CustomRouteStatus object.
func NewCustomRouteStatus() *CustomRouteStatus {
	return &CustomRouteStatus{}
}

// OpenAPIModelName returns the OpenAPI model name for CustomRouteStatus.
func (CustomRouteStatus) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomRouteStatus"
}

// +k8s:openapi-gen=true
type CustomRouteStatusOperatorStateState string

const (
	CustomRouteStatusOperatorStateStateSuccess    CustomRouteStatusOperatorStateState = "success"
	CustomRouteStatusOperatorStateStateInProgress CustomRouteStatusOperatorStateState = "in_progress"
	CustomRouteStatusOperatorStateStateFailed     CustomRouteStatusOperatorStateState = "failed"
)

// OpenAPIModelName returns the OpenAPI model name for CustomRouteStatusOperatorStateState.
func (CustomRouteStatusOperatorStateState) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.custom.pkg.apis.custom.v0alpha1.CustomRouteStatusOperatorStateState"
}
