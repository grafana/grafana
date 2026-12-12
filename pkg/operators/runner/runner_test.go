package runner

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
)

func TestJoinStopError(t *testing.T) {
	runErr, stopErr := errors.New("run"), errors.New("stop")
	wrappedCancel := fmt.Errorf("watch: %w", context.Canceled)

	tests := []struct {
		name          string
		run, stop     error
		want          []error
		wantCancelled bool
	}{
		{name: "no errors"},
		{name: "plain shutdown stays a cancellation", run: context.Canceled, wantCancelled: true},
		{name: "stop failure hidden by Run cancellation", run: context.Canceled, stop: stopErr, want: []error{stopErr}},
		{name: "Run failure hidden by stop cancellation", run: runErr, stop: wrappedCancel, want: []error{runErr}},
		{name: "Run failure joined with cancellation", run: errors.Join(runErr, context.Canceled), want: []error{runErr}},
		{name: "Run failure inside a wrapped join", run: fmt.Errorf("controller: %w", errors.Join(context.Canceled, runErr)), want: []error{runErr}},
		{name: "stop failure inside a wrapped join", run: context.Canceled, stop: fmt.Errorf("watch: %w", errors.Join(stopErr, context.Canceled)), want: []error{stopErr}},
		{name: "both failures kept", run: errors.Join(context.Canceled, runErr), stop: stopErr, want: []error{runErr, stopErr}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := joinStopError(tt.run, tt.stop)
			for _, w := range tt.want {
				require.ErrorIs(t, err, w)
			}
			assert.Equal(t, tt.wantCancelled, errors.Is(err, context.Canceled))
			if tt.want == nil && !tt.wantCancelled {
				assert.NoError(t, err)
			}
		})
	}
}

// uncomparableErr cannot be compared with ==, and its Unwrap returns nil like
// errutil.Error.
type uncomparableErr struct{ details []string }

func (e uncomparableErr) Error() string { return "uncomparable" }
func (e uncomparableErr) Unwrap() error { return nil }

func TestJoinStopErrorKeepsWrappersIntact(t *testing.T) {
	t.Run("keeps a wrapper with nothing to strip", func(t *testing.T) {
		stopErr := fmt.Errorf("stop store: %w", errors.New("flush failed"))
		err := joinStopError(context.Canceled, stopErr)
		require.ErrorIs(t, err, stopErr)
		require.NotErrorIs(t, err, context.Canceled)
		assert.Equal(t, "stop store: flush failed", err.Error())
	})

	t.Run("keeps an error whose Unwrap returns nil", func(t *testing.T) {
		stopErr := uncomparableErr{details: []string{"a"}}
		err := joinStopError(context.Canceled, stopErr)
		require.ErrorAs(t, err, new(uncomparableErr))
		require.NotErrorIs(t, err, context.Canceled)
	})

	t.Run("does not panic on uncomparable errors next to cancellation", func(t *testing.T) {
		stopErr := fmt.Errorf("stop: %w", errors.Join(uncomparableErr{details: []string{"a"}}, context.Canceled))
		var err error
		require.NotPanics(t, func() { err = joinStopError(context.Canceled, stopErr) })
		require.ErrorAs(t, err, new(uncomparableErr))
		require.NotErrorIs(t, err, context.Canceled)
		assert.Equal(t, stopErr.Error(), err.Error())
	})
}

type fakeHealth struct{ ready bool }

func (h *fakeHealth) SetReady()    { h.ready = true }
func (h *fakeHealth) SetNotReady() { h.ready = false }

func TestReadinessIgnoresReadyAfterContextDone(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	health := &fakeHealth{}
	r := &readiness{ctx: ctx, health: health}

	assert.False(t, r.ready())
	assert.False(t, health.ready)
}

// A host without a health endpoint passes no Health.
func TestReadinessWithoutHealth(t *testing.T) {
	r := &readiness{ctx: t.Context()}
	assert.True(t, r.ready())
	r.stop()
	assert.False(t, r.ready())
}

func TestRunFillsMissingRuntime(t *testing.T) {
	global := otel.GetTracerProvider()
	rt := &Runtime{}
	op := Operator{Name: "test", Build: func(rt *Runtime) (*Parts, error) {
		require.NotNil(t, rt.Logger)
		require.NotNil(t, rt.Registerer)
		require.NotNil(t, rt.Tracer)
		return &Parts{Run: func(context.Context, func()) error { return nil }}, nil
	}}

	require.NoError(t, Run(t.Context(), op, rt, nil))
	// An in-process host shares the global provider with the Grafana server.
	assert.Same(t, global, otel.GetTracerProvider())
}
