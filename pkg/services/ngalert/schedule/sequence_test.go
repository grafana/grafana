package schedule

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/grafana/pkg/services/ngalert/engine/rule"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"
)

type fakeSequenceRule struct {
	// these fields help with debugging tests
	UID   string
	Group string
}

func (r *fakeSequenceRule) Eval(e *Evaluation) (bool, *Evaluation) {
	if e.afterEval != nil {
		e.afterEval()
	}
	return true, nil
}

func (r *fakeSequenceRule) Run() error {
	return nil
}

func (r *fakeSequenceRule) Stop(reason error) {
}

func (r *fakeSequenceRule) Update(e *Evaluation) bool {
	return true
}

func (r *fakeSequenceRule) Type() models.RuleType {
	return models.RuleTypeAlerting
}

func (r *fakeSequenceRule) Identifier() models.AlertRuleKeyWithGroup {
	return models.AlertRuleKeyWithGroup{
		AlertRuleKey: models.AlertRuleKey{
			UID: r.UID,
		},
		RuleGroup: r.Group,
	}
}

func (r *fakeSequenceRule) Status() models.RuleStatus {
	return models.RuleStatus{}
}

func TestSequence(t *testing.T) {
	ruleStore := newFakeRulesStore()
	reg := prometheus.NewPedanticRegistry()
	sch := setupScheduler(t, ruleStore, nil, reg, nil, nil, nil)
	// Members of a group or sequence share an org; evaluation units are scoped by org.
	gen := models.RuleGen.With(models.RuleGen.WithNamespaceUID("ns1"), models.RuleGen.WithOrgID(1))

	t.Run("should set callbacks in correct order", func(t *testing.T) {
		nextByGroup := map[string][]string{}
		prevByGroup := map[string][]string{}
		callback := func(next readyToRunItem, prev ...readyToRunItem) func() {
			return func() {
				group := next.rule.RuleGroup
				nextByGroup[group] = append(nextByGroup[group], next.rule.UID)
				if len(prev) > 0 {
					prevByGroup[group] = append(prevByGroup[group], prev[0].rule.UID)
				}
				// Ensure we call the eval the next rule
				next.ruleRoutine.Eval(&next.Evaluation)
			}
		}
		// rg1 : 1, 2
		// rg2 : 3, 4 (prometheus), 5 (prometheus)
		items := []readyToRunItem{
			{
				ruleRoutine: &fakeSequenceRule{UID: "3", Group: "rg2"},
				Evaluation: Evaluation{
					rule: gen.With(
						models.RuleGen.WithUID("3"),
						models.RuleGen.WithGroupIndex(1),
						models.RuleGen.WithGroupName("rg2"),
					).GenerateRef(),
					folderTitle: "folder1",
				},
			},
			{
				ruleRoutine: &fakeSequenceRule{UID: "4", Group: "rg2"},
				Evaluation: Evaluation{
					rule: gen.With(
						models.RuleGen.WithUID("4"),
						models.RuleGen.WithGroupIndex(2),
						models.RuleGen.WithGroupName("rg2"),
						// This rule has the Prometheus rule YAML definition,
						// indicating it was converted from Prometheus.
						models.RuleGen.WithPrometheusOriginalRuleDefinition("test"),
					).GenerateRef(),
					folderTitle: "folder1",
				},
			},
			{
				ruleRoutine: &fakeSequenceRule{UID: "5", Group: "rg2"},
				Evaluation: Evaluation{
					rule: gen.With(
						models.RuleGen.WithUID("5"),
						models.RuleGen.WithGroupIndex(3),
						models.RuleGen.WithGroupName("rg2"),
						// This rule does not have the YAML definition,
						// but still has the label indicating it was converted from Prometheus.
						models.RuleGen.WithLabel(models.ConvertedPrometheusRuleLabel, "true"),
					).GenerateRef(),
					folderTitle: "folder1",
				},
			},
			{
				ruleRoutine: &fakeSequenceRule{UID: "1", Group: "rg1"},
				Evaluation: Evaluation{
					rule: gen.With(
						models.RuleGen.WithUID("1"),
						models.RuleGen.WithGroupIndex(1),
						models.RuleGen.WithGroupName("rg1"),
					).GenerateRef(),
					folderTitle: "folder1",
				},
			},
			{
				ruleRoutine: &fakeSequenceRule{UID: "2", Group: "rg1"},
				Evaluation: Evaluation{
					rule: gen.With(
						models.RuleGen.WithUID("2"),
						models.RuleGen.WithGroupIndex(2),
						models.RuleGen.WithGroupName("rg1"),
					).GenerateRef(),
					folderTitle: "folder1",
				},
			},
		}
		sequences := sch.buildSequences(withEngine(items), callback)
		require.Equal(t, 3, len(sequences))

		// Ensure sequences are sorted by UID
		require.Equal(t, "1", sequences[0].rule.UID)
		require.Equal(t, "2", sequences[1].rule.UID)
		require.Equal(t, "3", sequences[2].rule.UID)

		// Run the sequences
		for _, sequence := range sequences {
			sequence.ruleRoutine.Eval(&sequence.Evaluation)
		}

		// Verify the callbacks were called in the correct order. Since we dont sort these slices they should
		// be in the same order as the items that were added to the sequences
		require.Nil(t, nextByGroup["rg1"])
		require.Nil(t, prevByGroup["rg1"])
		require.Equal(t, []string{"4", "5"}, nextByGroup["rg2"])
		require.Equal(t, []string{"3", "4"}, prevByGroup["rg2"])
	})

	t.Run("sequence group with multiple rules evaluates sequentially", func(t *testing.T) {
		seqGroup := sequenceGroupName(t, "seq-123")
		nextByGroup := map[string][]string{}
		prevByGroup := map[string][]string{}
		callback := func(next readyToRunItem, prev ...readyToRunItem) func() {
			return func() {
				group := next.rule.RuleGroup
				nextByGroup[group] = append(nextByGroup[group], next.rule.UID)
				if len(prev) > 0 {
					prevByGroup[group] = append(prevByGroup[group], prev[0].rule.UID)
				}
				next.ruleRoutine.Eval(&next.Evaluation)
			}
		}

		items := []readyToRunItem{
			{
				ruleRoutine: &fakeSequenceRule{UID: "c1", Group: seqGroup},
				Evaluation: Evaluation{
					rule: gen.With(
						models.RuleGen.WithUID("c1"),
						models.RuleGen.WithGroupIndex(1),
						models.RuleGen.WithGroupName(seqGroup),
					).GenerateRef(),
					folderTitle: "folder1",
				},
			},
			{
				ruleRoutine: &fakeSequenceRule{UID: "c2", Group: seqGroup},
				Evaluation: Evaluation{
					rule: gen.With(
						models.RuleGen.WithUID("c2"),
						models.RuleGen.WithGroupIndex(2),
						models.RuleGen.WithGroupName(seqGroup),
					).GenerateRef(),
					folderTitle: "folder1",
				},
			},
			{
				ruleRoutine: &fakeSequenceRule{UID: "c3", Group: seqGroup},
				Evaluation: Evaluation{
					rule: gen.With(
						models.RuleGen.WithUID("c3"),
						models.RuleGen.WithGroupIndex(3),
						models.RuleGen.WithGroupName(seqGroup),
					).GenerateRef(),
					folderTitle: "folder1",
				},
			},
		}

		sequences := sch.buildSequences(withEngine(items), callback)
		// Three sequence rules should produce one sequence (linked).
		require.Equal(t, 1, len(sequences))
		require.Equal(t, "c1", sequences[0].rule.UID)

		// Run the sequence.
		sequences[0].ruleRoutine.Eval(&sequences[0].Evaluation)

		require.Equal(t, []string{"c2", "c3"}, nextByGroup[seqGroup])
		require.Equal(t, []string{"c1", "c2"}, prevByGroup[seqGroup])
	})
}

func TestShouldEvaluateSequentially(t *testing.T) {
	gen := models.RuleGen.With(models.RuleGen.WithNamespaceUID("ns1"), models.RuleGen.WithOrgID(1))

	makeItem := func(uid, group string) readyToRunItem {
		return readyToRunItem{
			ruleRoutine: &fakeSequenceRule{UID: uid, Group: group},
			Evaluation: Evaluation{
				rule: gen.With(
					models.RuleGen.WithUID(uid),
					models.RuleGen.WithGroupName(group),
				).GenerateRef(),
				folderTitle: "folder1",
			},
		}
	}

	makePrometheusItem := func(uid, group string) readyToRunItem {
		return readyToRunItem{
			ruleRoutine: &fakeSequenceRule{UID: uid, Group: group},
			Evaluation: Evaluation{
				rule: gen.With(
					models.RuleGen.WithUID(uid),
					models.RuleGen.WithGroupName(group),
					models.RuleGen.WithPrometheusOriginalRuleDefinition("test"),
				).GenerateRef(),
				folderTitle: "folder1",
			},
		}
	}

	// sequenceCount is how many sequences buildSequences makes of the items: 1 when two items are chained.
	sequenceCount := func(sch *schedule, items ...readyToRunItem) int {
		return len(sch.buildSequences(withEngine(items), func(readyToRunItem, ...readyToRunItem) func() { return func() {} }))
	}

	t.Run("sequence group with two rules is chained", func(t *testing.T) {
		sch := setupScheduler(t, newFakeRulesStore(), nil, nil, nil, nil, nil)
		seqGroup := sequenceGroupName(t, "my-seq")
		require.Equal(t, 1, sequenceCount(sch, makeItem("a", seqGroup), makeItem("b", seqGroup)))
	})

	t.Run("sequence group with one rule", func(t *testing.T) {
		sch := setupScheduler(t, newFakeRulesStore(), nil, nil, nil, nil, nil)
		seqGroup := sequenceGroupName(t, "solo")
		require.Equal(t, 1, sequenceCount(sch, makeItem("a", seqGroup)))
	})

	t.Run("sequence group is chained under jitter by group", func(t *testing.T) {
		sch := setupScheduler(t, newFakeRulesStore(), nil, nil, nil, nil, nil)
		sch.jitterEvaluations = JitterByGroup
		seqGroup := sequenceGroupName(t, "jitter-test")
		require.Equal(t, 1, sequenceCount(sch, makeItem("a", seqGroup), makeItem("b", seqGroup)))
	})

	t.Run("sequence group is chained under jitter by rule", func(t *testing.T) {
		sch := setupScheduler(t, newFakeRulesStore(), nil, nil, nil, nil, nil)
		sch.jitterEvaluations = JitterByRule
		seqGroup := sequenceGroupName(t, "jitter-rule")
		require.Equal(t, 1, sequenceCount(sch, makeItem("a", seqGroup), makeItem("b", seqGroup)))
	})

	t.Run("regular group with two rules is not chained", func(t *testing.T) {
		sch := setupScheduler(t, newFakeRulesStore(), nil, nil, nil, nil, nil)
		require.Equal(t, 2, sequenceCount(sch, makeItem("a", "regular-group"), makeItem("b", "regular-group")))
	})

	t.Run("unpadded sequence prefix is not treated as sequence group", func(t *testing.T) {
		sch := setupScheduler(t, newFakeRulesStore(), nil, nil, nil, nil, nil)
		// A user-creatable group name that happens to start with the prefix
		// but is not padded to sentinel length should NOT be sequential.
		fakeGroup := models.RuleSequenceGroupPrefix + "user-created"
		require.Equal(t, 2, sequenceCount(sch, makeItem("a", fakeGroup), makeItem("b", fakeGroup)))
	})

	t.Run("prometheus imported group with two rules is chained", func(t *testing.T) {
		sch := setupScheduler(t, newFakeRulesStore(), nil, nil, nil, nil, nil)
		require.Equal(t, 1, sequenceCount(sch, makePrometheusItem("a", "prom-group"), makePrometheusItem("b", "prom-group")))
	})

	t.Run("no items make no sequences", func(t *testing.T) {
		sch := setupScheduler(t, newFakeRulesStore(), nil, nil, nil, nil, nil)
		require.Equal(t, 0, sequenceCount(sch))
	})
}

// withEngine decodes the items' rules as one batch, as the registry does, and sets each item's engine rule.
func withEngine(items []readyToRunItem) []readyToRunItem {
	rules := make([]*models.AlertRule, len(items))
	for i := range items {
		rules[i] = items[i].rule
	}
	engines := rule.Decode(rules, nil, nil, rule.DecodeOptions{})
	for i := range items {
		items[i].engine = engines[i]
	}
	return items
}

// engineRule decodes r on its own, as the registry does for a rule that is not in a sequence.
func engineRule(r *models.AlertRule) *rule.Rule {
	return rule.Decode([]*models.AlertRule{r}, nil, nil, rule.DecodeOptions{})[0]
}

func TestProcessTick_ImportedGroupsStartsAreSpreadAcrossTheTick(t *testing.T) {
	ruleStore := newFakeRulesStore()
	gen := models.RuleGen
	for group := range 2 {
		for index := range 2 {
			ruleStore.PutRule(t.Context(), gen.With(
				gen.WithOrgID(1),
				gen.WithNamespaceUID("ns"),
				gen.WithGroupName(fmt.Sprintf("imported-%d", group)),
				gen.WithGroupIndex(index+1),
				gen.WithInterval(time.Second),
				gen.WithPrometheusOriginalRuleDefinition("x"),
			).GenerateRef())
		}
	}

	synctest.Test(t, func(t *testing.T) {
		sch := setupScheduler(t, ruleStore, nil, nil, nil, nil, nil)
		sch.jitterEvaluations = JitterByGroup

		offsets := make(chan time.Duration, 4)
		begin := time.Now()
		sch.evalAppliedFunc = func(models.AlertRuleKey, time.Time) {
			offsets <- time.Since(begin)
		}

		ctx, cancel := context.WithCancel(t.Context())
		dispatcherGroup, ctx := errgroup.WithContext(ctx)
		t.Cleanup(func() {
			cancel()
			require.NoError(t, dispatcherGroup.Wait())
		})

		scheduled, _, _ := sch.processTick(ctx, dispatcherGroup, time.Time{}.Add(sch.baseInterval))
		require.Len(t, scheduled, 4)

		time.Sleep(sch.baseInterval)
		synctest.Wait()
		require.Len(t, offsets, 4)

		actual := make([]time.Duration, 0, 4)
		for range 4 {
			actual = append(actual, <-offsets)
		}
		slices.Sort(actual)
		require.Equal(t, []time.Duration{0, 0, 500 * time.Millisecond, 500 * time.Millisecond}, actual)
	})
}
