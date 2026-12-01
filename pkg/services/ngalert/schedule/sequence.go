package schedule

import (
	"cmp"
	"slices"
	"strings"

	"github.com/grafana/grafana/pkg/services/ngalert/engine/rule"
)

// sequence represents a group of rules that should be evaluated in order.
// It is a convenience type that wraps readyToRunItem as an indicator of what
// is being represented.
type sequence readyToRunItem

// buildSequences organizes rules into evaluation sequences where rules in the same engine sequence
// are linked together. The first rule in each sequence will trigger the evaluation of subsequent
// rules in that sequence through the afterEval callback.
//
// For example, if we have rules A, B, C in sequence S1 and rules D, E in sequence S2:
// - A will have afterEval set to evaluate B
// - B will have afterEval set to evaluate C
// - D will have afterEval set to evaluate E
//
// The function returns a slice of sequences, where each sequence represents a group of rules
// that should be evaluated in order.
func (sch *schedule) buildSequences(items []readyToRunItem, runJobFn func(next readyToRunItem, prev ...readyToRunItem) func()) []sequence {
	result := make([]sequence, 0, len(items))

	// Step 1: Group the rules that are in a sequence by their evaluation unit
	units := map[rule.EvalUnitKey][]readyToRunItem{}
	var keys []rule.EvalUnitKey
	for _, item := range items {
		if item.engine.Sequence() == nil {
			result = append(result, sequence(item))
			continue
		}
		u := item.engine.EvalUnit()
		i, ok := units[u]
		if !ok {
			keys = append(keys, u)
		}
		units[u] = append(i, item)
	}

	// Step 2: Build evaluation sequences for each unit
	for _, key := range keys {
		unitItems := units[key]

		if sch.shouldEvaluateSequentially(unitItems) {
			result = append(result, sch.buildSequence(key, unitItems, runJobFn))
			continue
		}

		for _, item := range unitItems {
			result = append(result, sequence(item))
		}
	}

	// sort the sequences by UID
	slices.SortFunc(result, func(a, b sequence) int {
		return strings.Compare(a.rule.UID, b.rule.UID)
	})

	return result
}

func (sch *schedule) buildSequence(unit rule.EvalUnitKey, unitItems []readyToRunItem, runJobFn func(next readyToRunItem, prev ...readyToRunItem) func()) sequence {
	if len(unitItems) < 2 {
		return sequence(unitItems[0])
	}

	slices.SortFunc(unitItems, func(a, b readyToRunItem) int {
		return cmp.Or(
			cmp.Compare(a.engine.Sequence().Index, b.engine.Sequence().Index),
			cmp.Compare(a.engine.LegacyID(), b.engine.LegacyID()),
		)
	})

	// iterate over the unit items backwards to set the afterEval callback
	for i := len(unitItems) - 2; i >= 0; i-- {
		unitItems[i].afterEval = runJobFn(unitItems[i+1], unitItems[i])
	}

	uids := make([]string, 0, len(unitItems))
	for _, item := range unitItems {
		uids = append(uids, item.rule.UID)
	}
	sch.log.Debug("Sequence created", "unit", unit.String(), "sequence", strings.Join(uids, "->"))

	return sequence(unitItems[0])
}

// shouldEvaluateSequentially reports whether the members of one engine sequence are chained.
func (sch *schedule) shouldEvaluateSequentially(unitItems []readyToRunItem) bool {
	// if jitter by rule is enabled, we can't evaluate rules sequentially
	if sch.jitterEvaluations == JitterByRule {
		return false
	}

	// if there is only one rule, there are no rules to sequence
	return len(unitItems) > 1
}
