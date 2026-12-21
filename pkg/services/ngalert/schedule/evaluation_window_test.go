package schedule

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/ngalert/eval"
	"github.com/grafana/grafana/pkg/services/ngalert/eval/eval_mocks"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

type slowEvaluator struct {
	duration time.Duration
}

func (e slowEvaluator) EvaluateRaw(ctx context.Context, _ time.Time) (*backend.QueryDataResponse, error) {
	return nil, nil
}

func (e slowEvaluator) Evaluate(ctx context.Context, now time.Time) (eval.Results, error) {
	select {
	case <-time.After(e.duration):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return eval.Results{{State: eval.Normal, EvaluatedAt: now}}, nil
}

type evaluatedTicks struct {
	mu    sync.Mutex
	ticks map[models.AlertRuleKey][]time.Duration
}

func (e *evaluatedTicks) get(key models.AlertRuleKey) []time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ticks[key]
}

// startWindowScheduler runs a scheduler with a one second base interval and the given rules.
// It returns the scheduled times of finished evaluations, relative to the start of the test.
func startWindowScheduler(t *testing.T, evalDuration time.Duration, rules []*models.AlertRule, configure func(*schedule)) *evaluatedTicks {
	t.Helper()
	begin := time.Now()
	rs := newFakeRulesStore()
	rs.PutRule(t.Context(), rules...)
	sch := setupScheduler(t, rs, nil, nil, nil, eval_mocks.NewEvaluatorFactory(slowEvaluator{duration: evalDuration}), nil, withSchedulerClock(clock.New()))

	result := &evaluatedTicks{ticks: map[models.AlertRuleKey][]time.Duration{}}
	sch.evalAppliedFunc = func(key models.AlertRuleKey, tick time.Time) {
		result.mu.Lock()
		defer result.mu.Unlock()
		result.ticks[key] = append(result.ticks[key], tick.Sub(begin))
	}
	configure(sch)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = sch.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return result
}

func windowTestRules(count int) []*models.AlertRule {
	gen := models.RuleGen
	return gen.With(
		gen.WithOrgID(1),
		gen.WithInterval(time.Second),
		gen.WithIsPaused(false),
		gen.WithNoNotificationSettings(),
	).GenerateManyRef(count)
}

func TestScheduleEvaluationWindow(t *testing.T) {
	t.Run("StartAt skips ticks before the start tick", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rules := windowTestRules(1)
			ticks := startWindowScheduler(t, 0, rules, func(sch *schedule) {
				sch.StartAt(time.Now().Add(3 * time.Second))
			})

			time.Sleep(5*time.Second + 100*time.Millisecond)
			synctest.Wait()

			require.Equal(t, []time.Duration{3 * time.Second, 4 * time.Second, 5 * time.Second}, ticks.get(rules[0].GetKey()))
		})
	})

	t.Run("StopAt evaluates every tick before the stop tick and waits for running evaluations", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			// Two rules start half an interval apart, so the second one is still running at the stop tick.
			rules := windowTestRules(2)
			var sch *schedule
			ticks := startWindowScheduler(t, 900*time.Millisecond, rules, func(s *schedule) { sch = s })

			begin := time.Now()
			require.NoError(t, sch.StopAt(t.Context(), begin.Add(3*time.Second)))
			require.Equal(t, 3*time.Second+400*time.Millisecond, time.Since(begin), "StopAt should return when the last evaluation finishes")

			for _, rule := range rules {
				require.Equal(t, []time.Duration{time.Second, 2 * time.Second}, ticks.get(rule.GetKey()))
			}

			time.Sleep(3 * time.Second)
			synctest.Wait()
			for _, rule := range rules {
				require.Equal(t, []time.Duration{time.Second, 2 * time.Second}, ticks.get(rule.GetKey()), "no tick at or after the stop tick should be evaluated")
			}
		})
	})

	t.Run("StopAt gives up when the context ends", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rules := windowTestRules(1)
			var sch *schedule
			startWindowScheduler(t, 10*time.Second, rules, func(s *schedule) { sch = s })

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			begin := time.Now()
			require.ErrorIs(t, sch.StopAt(ctx, begin.Add(2*time.Second)), context.DeadlineExceeded)
			require.Equal(t, 5*time.Second, time.Since(begin))
		})
	})
}

func TestRecordingRuleDisabledDoesNotBlockLaterEvaluations(t *testing.T) {
	r := blankRecordingRuleForTests(t.Context())
	r.cfg.Enabled = false
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		_ = r.Run()
	}()

	finished := 0
	ok, _ := r.Eval(&Evaluation{done: func() { finished++ }})
	require.True(t, ok)
	<-stopped
	require.Equal(t, 1, finished)

	result := make(chan bool)
	go func() {
		ok, _ := r.Eval(&Evaluation{})
		result <- ok
	}()
	select {
	case ok := <-result:
		require.False(t, ok, "evaluation should be rejected once the routine stopped")
	case <-time.After(5 * time.Second):
		t.Fatal("Eval blocked after the routine stopped")
	}
}
