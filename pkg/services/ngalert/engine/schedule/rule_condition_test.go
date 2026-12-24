package schedule

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/ngalert/engine/eval"
	enginerule "github.com/grafana/grafana/pkg/services/ngalert/engine/rule"
	"github.com/grafana/grafana/pkg/services/ngalert/engine/state"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

// capturingRuleFactory records the conditions the rule routines ask to evaluate, and fails every
// evaluation so that the routines do nothing else.
type capturingRuleFactory struct {
	got chan enginerule.Condition
}

func (f *capturingRuleFactory) CreateForRule(_ eval.EvaluationContext, c enginerule.Condition) (eval.ConditionEvaluator, error) {
	select {
	case f.got <- c:
	default:
	}
	return nil, errors.New("not evaluated in this test")
}

// The routines evaluate the rule's condition. It must be what they evaluated when they built it
// from the stored rule.
func TestRuleRoutineEvaluatesRuleCondition(t *testing.T) {
	gen := models.RuleGen.With(models.RuleGen.WithOrgID(1))
	for name, src := range map[string]*models.AlertRule{
		"alerting":  gen.GenerateRef(),
		"recording": gen.With(gen.WithAllRecordingRules()).GenerateRef(),
	} {
		t.Run(name, func(t *testing.T) {
			src.IsPaused = false
			factory := &capturingRuleFactory{got: make(chan enginerule.Condition, 1)}
			sch := setupScheduler(t, newFakeRulesStore(), &state.FakeInstanceStore{}, nil, nil, nil, nil)
			sch.retryConfig = RetryConfig{MaxAttempts: 1}

			ctx, cancel := context.WithCancel(t.Context())
			t.Cleanup(cancel)
			routine := newRuleFactory(
				sch.appURL,
				sch.disableGrafanaFolder,
				sch.retryConfig,
				sch.alertsSender,
				sch.stateManager,
				factory,
				sch.clock,
				sch.rrCfg,
				sch.metrics,
				sch.log,
				sch.tracer,
				sch.featureToggles,
				sch.recordingWriter,
				sch.recordingRulePluginOriginFilter,
				sch.seriesBudget,
				nil,
				nil,
			).new(ctx, ruleWithFolder{rule: ruleFrom(src), folderTitle: "folder"})
			go func() { _ = routine.Run() }()

			routine.Eval(&Evaluation{scheduledAt: sch.clock.Now(), rule: ruleFrom(src), folderTitle: "folder"})

			select {
			case got := <-factory.got:
				assert.Equal(t, src.GetEvalCondition().WithSource("scheduler").WithFolder("folder"), got.ToModel())
			case <-time.After(5 * time.Second):
				require.FailNow(t, "the routine did not ask to evaluate the rule")
			}
		})
	}
}
