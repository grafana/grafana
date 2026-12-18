package status

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	model "github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v1beta1"
	"github.com/grafana/grafana/pkg/services/ngalert/engine/eval"
	"github.com/grafana/grafana/pkg/services/ngalert/engine/state"
	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
)

func TestToAlertRuleStatus(t *testing.T) {
	evalTime := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	withEval := func(s *state.State) *state.State {
		s.LastEvaluationTime = evalTime
		s.EvaluationDuration = 250 * time.Millisecond
		return s
	}

	tests := []struct {
		name         string
		states       []*state.State
		execErrState ngmodels.ExecutionErrorState
		paused       bool
		wantState    model.AlertRuleAlertRuleState
		wantReason   model.AlertRuleAlertRuleStateReason
		wantHealth   model.AlertRuleAlertRuleHealth
		wantError    string
		wantEval     bool
		wantTotals   *model.AlertRuleAlertRuleInstanceTotals
	}{
		{
			name:       "firing",
			states:     []*state.State{withEval(&state.State{State: eval.Alerting})},
			wantState:  model.AlertRuleAlertRuleStateFiring,
			wantReason: model.AlertRuleAlertRuleStateReasonEvaluated,
			wantHealth: model.AlertRuleAlertRuleHealthOK,
			wantEval:   true,
			wantTotals: &model.AlertRuleAlertRuleInstanceTotals{Firing: new(int64(1))},
		},
		{
			name:       "pending",
			states:     []*state.State{withEval(&state.State{State: eval.Pending})},
			wantState:  model.AlertRuleAlertRuleStatePending,
			wantReason: model.AlertRuleAlertRuleStateReasonEvaluated,
			wantHealth: model.AlertRuleAlertRuleHealthOK,
			wantEval:   true,
			wantTotals: &model.AlertRuleAlertRuleInstanceTotals{Pending: new(int64(1))},
		},
		{
			name:       "normal is healthy",
			states:     []*state.State{withEval(&state.State{State: eval.Normal})},
			wantState:  model.AlertRuleAlertRuleStateHealthy,
			wantReason: model.AlertRuleAlertRuleStateReasonEvaluated,
			wantHealth: model.AlertRuleAlertRuleHealthOK,
			wantEval:   true,
			wantTotals: &model.AlertRuleAlertRuleInstanceTotals{Healthy: new(int64(1))},
		},
		{
			name:         "error keeps healthy state with error health",
			execErrState: ngmodels.ErrorErrState,
			states:       []*state.State{withEval(&state.State{State: eval.Error, Error: errors.New("boom")})},
			wantState:    model.AlertRuleAlertRuleStateHealthy,
			wantReason:   model.AlertRuleAlertRuleStateReasonEvaluated,
			wantHealth:   model.AlertRuleAlertRuleHealthError,
			wantError:    "boom",
			wantEval:     true,
			wantTotals:   &model.AlertRuleAlertRuleInstanceTotals{Error: new(int64(1))},
		},
		{
			name:       "nodata keeps healthy state with nodata health",
			states:     []*state.State{withEval(&state.State{State: eval.NoData})},
			wantState:  model.AlertRuleAlertRuleStateHealthy,
			wantReason: model.AlertRuleAlertRuleStateReasonEvaluated,
			wantHealth: model.AlertRuleAlertRuleHealthNoData,
			wantEval:   true,
			wantTotals: &model.AlertRuleAlertRuleInstanceTotals{Nodata: new(int64(1))},
		},
		{
			name:       "keep-last reason (comma-joined) maps to KeepLast",
			states:     []*state.State{withEval(&state.State{State: eval.Alerting, StateReason: ngmodels.ConcatReasons(ngmodels.StateReasonNoData, ngmodels.StateReasonKeepLast)})},
			wantState:  model.AlertRuleAlertRuleStateFiring,
			wantReason: model.AlertRuleAlertRuleStateReasonKeepLast,
			wantHealth: model.AlertRuleAlertRuleHealthOK,
			wantEval:   true,
			wantTotals: &model.AlertRuleAlertRuleInstanceTotals{Firing: new(int64(1))},
		},
		{
			name: "exec error mapped to another state is also counted as error",
			states: []*state.State{
				withEval(&state.State{State: eval.Alerting, Error: errors.New("boom")}),
				withEval(&state.State{State: eval.Normal}),
			},
			execErrState: ngmodels.AlertingErrState,
			wantState:    model.AlertRuleAlertRuleStateFiring,
			wantReason:   model.AlertRuleAlertRuleStateReasonEvaluated,
			wantHealth:   model.AlertRuleAlertRuleHealthError,
			wantError:    "boom",
			wantEval:     true,
			wantTotals:   &model.AlertRuleAlertRuleInstanceTotals{Firing: new(int64(1)), Healthy: new(int64(1)), Error: new(int64(1))},
		},
		{
			name:       "paused overrides health",
			states:     []*state.State{withEval(&state.State{State: eval.Normal})},
			paused:     true,
			wantState:  model.AlertRuleAlertRuleStateInactive,
			wantReason: model.AlertRuleAlertRuleStateReasonEvaluated,
			wantHealth: model.AlertRuleAlertRuleHealthPaused,
			wantEval:   true,
		},
		{
			name:       "no states is inactive/unknown",
			states:     nil,
			wantState:  model.AlertRuleAlertRuleStateInactive,
			wantReason: model.AlertRuleAlertRuleStateReasonEvaluated,
			wantHealth: model.AlertRuleAlertRuleHealthUnknown,
			wantEval:   false,
			wantTotals: &model.AlertRuleAlertRuleInstanceTotals{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := toAlertRuleStatus(model.AlertRuleStatus{}, tc.states, tc.execErrState, tc.paused)

			require.Equal(t, tc.wantState, *got.State)
			require.Equal(t, tc.wantReason, *got.StateReason)
			require.Equal(t, tc.wantHealth, *got.Health)
			require.Equal(t, tc.wantTotals, got.Totals)

			if tc.wantError != "" {
				require.NotNil(t, got.LastError)
				require.Equal(t, tc.wantError, *got.LastError)
			} else {
				require.Nil(t, got.LastError)
			}

			if tc.wantEval {
				require.NotNil(t, got.LastEvaluationTime)
				require.True(t, got.LastEvaluationTime.Equal(evalTime))
				require.NotNil(t, got.EvaluationDuration)
				require.InDelta(t, 0.25, *got.EvaluationDuration, 0.001)
			} else {
				require.Nil(t, got.LastEvaluationTime)
				require.Nil(t, got.EvaluationDuration)
			}

			// Blob must round-trip through the JSON shape the read path unmarshals.
			data, err := json.Marshal(got)
			require.NoError(t, err)
			var back model.AlertRuleStatus
			require.NoError(t, json.Unmarshal(data, &back))
			require.Equal(t, got, back)
		})
	}
}

func TestToRecordingRuleStatus(t *testing.T) {
	evalTime := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	tests := []struct {
		name       string
		rs         ngmodels.RuleStatus
		found      bool
		paused     bool
		wantHealth model.RecordingRuleRecordingRuleHealth
		wantError  string
	}{
		{
			name:       "ok maps to recording",
			rs:         ngmodels.RuleStatus{Health: "ok", EvaluationTimestamp: evalTime, EvaluationDuration: 100 * time.Millisecond},
			found:      true,
			wantHealth: model.RecordingRuleRecordingRuleHealthRecording,
		},
		{
			name:       "error with lastError",
			rs:         ngmodels.RuleStatus{Health: "error", LastError: errors.New("boom"), EvaluationTimestamp: evalTime},
			found:      true,
			wantHealth: model.RecordingRuleRecordingRuleHealthError,
			wantError:  "boom",
		},
		{
			name:       "not found maps to unknown",
			rs:         ngmodels.RuleStatus{},
			found:      false,
			wantHealth: model.RecordingRuleRecordingRuleHealthUnknown,
		},
		{
			name:       "paused overrides",
			rs:         ngmodels.RuleStatus{Health: "ok"},
			found:      true,
			paused:     true,
			wantHealth: model.RecordingRuleRecordingRuleHealthPaused,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := toRecordingRuleStatus(model.RecordingRuleStatus{}, tc.rs, tc.found, tc.paused)
			require.Equal(t, tc.wantHealth, *got.Health)
			if tc.wantError != "" {
				require.NotNil(t, got.LastError)
				require.Equal(t, tc.wantError, *got.LastError)
			} else {
				require.Nil(t, got.LastError)
			}

			data, err := json.Marshal(got)
			require.NoError(t, err)
			var back model.RecordingRuleStatus
			require.NoError(t, json.Unmarshal(data, &back))
			require.Equal(t, got, back)
		})
	}
}

func TestToAlertRuleStatus_preservesBaseAndClearsStaleFields(t *testing.T) {
	staleErr := "boom"
	base := model.AlertRuleStatus{
		State:            new(model.AlertRuleAlertRuleStateFiring),
		Health:           new(model.AlertRuleAlertRuleHealthError),
		LastError:        &staleErr,
		Totals:           &model.AlertRuleAlertRuleInstanceTotals{Firing: new(int64(3))},
		OperatorStates:   map[string]model.AlertRulestatusOperatorState{"other-op": {}},
		AdditionalFields: map[string]any{"foo": "bar"},
	}

	// No states and no error now: every syncer-owned field must reflect the new
	// computation, not the stale base value.
	got := toAlertRuleStatus(base, nil, ngmodels.ErrorErrState, false)

	require.Equal(t, model.AlertRuleAlertRuleStateInactive, *got.State)
	require.Equal(t, model.AlertRuleAlertRuleHealthUnknown, *got.Health)
	require.Nil(t, got.LastError, "stale LastError must be cleared")
	require.Equal(t, &model.AlertRuleAlertRuleInstanceTotals{}, got.Totals, "stale Totals must be recomputed")

	// Fields owned by other writers are preserved from base.
	require.Contains(t, got.OperatorStates, "other-op")
	require.Equal(t, "bar", got.AdditionalFields["foo"])
}

func TestToRecordingRuleStatus_preservesBaseAndClearsStaleFields(t *testing.T) {
	staleErr := "boom"
	base := model.RecordingRuleStatus{
		Health:           new(model.RecordingRuleRecordingRuleHealthError),
		LastError:        &staleErr,
		OperatorStates:   map[string]model.RecordingRulestatusOperatorState{"other-op": {}},
		AdditionalFields: map[string]any{"foo": "bar"},
	}

	got := toRecordingRuleStatus(base, ngmodels.RuleStatus{Health: "ok"}, true, false)

	require.Equal(t, model.RecordingRuleRecordingRuleHealthRecording, *got.Health)
	require.Nil(t, got.LastError, "stale LastError must be cleared")
	require.Contains(t, got.OperatorStates, "other-op")
	require.Equal(t, "bar", got.AdditionalFields["foo"])
}

func TestAlertRuleTotalsFromMap(t *testing.T) {
	got := AlertRuleTotalsFromMap(map[string]int64{
		"normal":     1,
		"alerting":   2,
		"pending":    0,
		"recovering": 4,
		"nodata":     5,
		"error":      6,
		"unknown":    7,
	})
	require.Equal(t, &model.AlertRuleAlertRuleInstanceTotals{
		Healthy:    new(int64(1)),
		Firing:     new(int64(2)),
		Recovering: new(int64(4)),
		Nodata:     new(int64(5)),
		Error:      new(int64(6)),
	}, got)
}
