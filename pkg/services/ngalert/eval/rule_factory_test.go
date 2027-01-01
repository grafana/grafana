package eval

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	enginerule "github.com/grafana/grafana/pkg/services/ngalert/engine/rule"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/user"
)

type recordingFactory struct {
	got       []models.Condition
	evaluator ConditionEvaluator
	err       error
}

func (f *recordingFactory) Create(_ EvaluationContext, condition models.Condition) (ConditionEvaluator, error) {
	f.got = append(f.got, condition)
	return f.evaluator, f.err
}

func TestForRules(t *testing.T) {
	ctx := NewContext(t.Context(), &user.SignedInUser{})
	condition := enginerule.Condition{
		RefID:    "B",
		Queries:  []models.AlertQuery{{RefID: "A"}, {RefID: "B"}},
		Metadata: map[string]string{"Uid": "rule-1", "Source": "scheduler"},
	}

	t.Run("passes the converted condition to Create", func(t *testing.T) {
		f := &recordingFactory{evaluator: &conditionEvaluator{}}

		got, err := ForRules(f).CreateForRule(ctx, condition)

		require.NoError(t, err)
		assert.Same(t, f.evaluator, got)
		require.Len(t, f.got, 1)
		assert.Equal(t, models.Condition{
			Condition: "B",
			Data:      []models.AlertQuery{{RefID: "A"}, {RefID: "B"}},
			Metadata:  map[string]string{"Uid": "rule-1", "Source": "scheduler"},
		}, f.got[0])
	})

	t.Run("returns the error from Create", func(t *testing.T) {
		want := errors.New("boom")

		_, err := ForRules(&recordingFactory{err: want}).CreateForRule(ctx, condition)

		assert.ErrorIs(t, err, want)
	})
}
