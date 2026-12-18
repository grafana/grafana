package state_test

import (
	"testing"

	"github.com/benbjohnson/clock"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/ngalert/engine/state"
	"github.com/grafana/grafana/pkg/services/ngalert/metrics"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

func TestManager_QueryStates(t *testing.T) {
	st := state.NewManager(state.ManagerCfg{
		Metrics: metrics.NewNGAlert(prometheus.NewPedanticRegistry()).GetStateMetrics(),
		Clock:   clock.NewMock(),
		Tracer:  tracing.InitializeTracerForTest(),
		Log:     log.NewNopLogger(),
	}, state.NewNoopPersister())

	newState := func(orgID int64, ruleUID string, cacheID data.Fingerprint) *state.State {
		return &state.State{OrgID: orgID, AlertRuleUID: ruleUID, CacheID: cacheID}
	}
	st.Put([]*state.State{
		newState(1, "rule-1", 1),
		newState(1, "rule-1", 2),
		newState(1, "rule-2", 3),
		newState(1, "rule-3", 4),
		newState(2, "rule-1", 5),
		newState(2, "rule-4", 6),
	})

	type ref struct {
		orgID   int64
		ruleUID string
		cacheID data.Fingerprint
	}
	refsOf := func(states []*state.State) []ref {
		refs := make([]ref, 0, len(states))
		for _, s := range states {
			refs = append(refs, ref{s.OrgID, s.AlertRuleUID, s.CacheID})
		}
		return refs
	}

	testCases := []struct {
		name     string
		query    models.AlertInstanceQuery
		expected []ref
	}{
		{
			name:     "several rule UIDs",
			query:    models.AlertInstanceQuery{OrgID: 1, RuleUIDs: []string{"rule-1", "rule-3"}},
			expected: []ref{{1, "rule-1", 1}, {1, "rule-1", 2}, {1, "rule-3", 4}},
		},
		{
			name:     "empty rule UIDs returns every rule in the org",
			query:    models.AlertInstanceQuery{OrgID: 1},
			expected: []ref{{1, "rule-1", 1}, {1, "rule-1", 2}, {1, "rule-2", 3}, {1, "rule-3", 4}},
		},
		{
			name:     "a rule UID shared by two orgs is scoped to the queried org",
			query:    models.AlertInstanceQuery{OrgID: 2, RuleUIDs: []string{"rule-1"}},
			expected: []ref{{2, "rule-1", 5}},
		},
		{
			name:     "rule UIDs of another org are not returned",
			query:    models.AlertInstanceQuery{OrgID: 1, RuleUIDs: []string{"rule-2", "rule-4"}},
			expected: []ref{{1, "rule-2", 3}},
		},
		{
			name:     "duplicate rule UIDs return each state once",
			query:    models.AlertInstanceQuery{OrgID: 1, RuleUIDs: []string{"rule-2", "rule-2"}},
			expected: []ref{{1, "rule-2", 3}},
		},
		{
			name:     "unknown rule UID",
			query:    models.AlertInstanceQuery{OrgID: 1, RuleUIDs: []string{"unknown"}},
			expected: []ref{},
		},
		{
			name:     "unknown org",
			query:    models.AlertInstanceQuery{OrgID: 3, RuleUIDs: []string{"rule-1"}},
			expected: []ref{},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			require.ElementsMatch(t, tc.expected, refsOf(st.QueryStates(t.Context(), tc.query)))
		})
	}

	t.Run("a single rule UID matches GetStatesForRuleUID", func(t *testing.T) {
		require.ElementsMatch(t,
			refsOf(st.GetStatesForRuleUID(t.Context(), 1, "rule-1")),
			refsOf(st.QueryStates(t.Context(), models.AlertInstanceQuery{OrgID: 1, RuleUIDs: []string{"rule-1"}})),
		)
	})

	t.Run("empty rule UIDs matches GetAll", func(t *testing.T) {
		require.ElementsMatch(t,
			refsOf(st.GetAll(t.Context(), 1)),
			refsOf(st.QueryStates(t.Context(), models.AlertInstanceQuery{OrgID: 1})),
		)
	})
}
