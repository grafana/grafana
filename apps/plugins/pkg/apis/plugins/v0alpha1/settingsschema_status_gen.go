// Code generated - EDITING IS FUTILE. DO NOT EDIT.

package v0alpha1

// +k8s:openapi-gen=true
type SettingsSchemastatusOperatorState struct {
	// lastEvaluation is the ResourceVersion last evaluated
	LastEvaluation string `json:"lastEvaluation"`
	// state describes the state of the lastEvaluation.
	// It is limited to three possible states for machine evaluation.
	State SettingsSchemaStatusOperatorStateState `json:"state"`
	// descriptiveState is an optional more descriptive state field which has no requirements on format
	DescriptiveState *string `json:"descriptiveState,omitempty"`
	// details contains any extra information that is operator-specific
	Details map[string]interface{} `json:"details,omitempty"`
}

// NewSettingsSchemastatusOperatorState creates a new SettingsSchemastatusOperatorState object.
func NewSettingsSchemastatusOperatorState() *SettingsSchemastatusOperatorState {
	return &SettingsSchemastatusOperatorState{}
}

// OpenAPIModelName returns the OpenAPI model name for SettingsSchemastatusOperatorState.
func (SettingsSchemastatusOperatorState) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.plugins.pkg.apis.plugins.v0alpha1.SettingsSchemastatusOperatorState"
}

// +k8s:openapi-gen=true
type SettingsSchemaStatus struct {
	// operatorStates is a map of operator ID to operator state evaluations.
	// Any operator which consumes this kind SHOULD add its state evaluation information to this field.
	OperatorStates map[string]SettingsSchemastatusOperatorState `json:"operatorStates,omitempty"`
	// additionalFields is reserved for future use
	AdditionalFields map[string]interface{} `json:"additionalFields,omitempty"`
}

// NewSettingsSchemaStatus creates a new SettingsSchemaStatus object.
func NewSettingsSchemaStatus() *SettingsSchemaStatus {
	return &SettingsSchemaStatus{}
}

// OpenAPIModelName returns the OpenAPI model name for SettingsSchemaStatus.
func (SettingsSchemaStatus) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.plugins.pkg.apis.plugins.v0alpha1.SettingsSchemaStatus"
}

// +k8s:openapi-gen=true
type SettingsSchemaStatusOperatorStateState string

const (
	SettingsSchemaStatusOperatorStateStateSuccess    SettingsSchemaStatusOperatorStateState = "success"
	SettingsSchemaStatusOperatorStateStateInProgress SettingsSchemaStatusOperatorStateState = "in_progress"
	SettingsSchemaStatusOperatorStateStateFailed     SettingsSchemaStatusOperatorStateState = "failed"
)

// OpenAPIModelName returns the OpenAPI model name for SettingsSchemaStatusOperatorStateState.
func (SettingsSchemaStatusOperatorStateState) OpenAPIModelName() string {
	return "com.github.grafana.grafana.apps.plugins.pkg.apis.plugins.v0alpha1.SettingsSchemaStatusOperatorStateState"
}
