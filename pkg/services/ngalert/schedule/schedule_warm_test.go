package schedule

import (
	"slices"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"

	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/state"
)

func warmQueries(is *state.FakeInstanceStore) []models.ListAlertInstancesQuery {
	var queries []models.ListAlertInstancesQuery
	for _, op := range is.RecordedOps() {
		if q, ok := op.(models.ListAlertInstancesQuery); ok {
			slices.Sort(q.RuleUIDs)
			queries = append(queries, q)
		}
	}
	slices.SortFunc(queries, func(a, b models.ListAlertInstancesQuery) int {
		return int(a.RuleOrgID - b.RuleOrgID)
	})
	return queries
}

func TestProcessTick_WarmsStateOfStartedRoutines(t *testing.T) {
	ruleStore := newFakeRulesStore()
	instanceStore := &state.FakeInstanceStore{}
	sch := setupScheduler(t, ruleStore, instanceStore, prometheus.NewPedanticRegistry(), nil, nil, nil)

	gen := models.RuleGen.With(models.RuleGen.WithIntervalMatching(sch.baseInterval))
	org1 := gen.With(models.RuleGen.WithOrgID(1)).GenerateManyRef(2)
	org2 := gen.With(models.RuleGen.WithOrgID(2)).GenerateRef()
	ruleStore.PutRule(t.Context(), append(org1, org2)...)

	ctx := t.Context()
	dispatcherGroup, ctx := errgroup.WithContext(ctx)
	tick := time.Unix(0, 0).UTC()

	tick = tick.Add(sch.baseInterval)
	sch.processTick(ctx, dispatcherGroup, tick)

	org1UIDs := []string{org1[0].UID, org1[1].UID}
	slices.Sort(org1UIDs)
	require.Equal(t, []models.ListAlertInstancesQuery{
		{RuleOrgID: 1, RuleUIDs: org1UIDs},
		{RuleOrgID: 2, RuleUIDs: []string{org2.UID}},
	}, warmQueries(instanceStore), "the first tick warms every started routine, batched by org")

	t.Run("routines that keep running are not warmed again", func(t *testing.T) {
		tick = tick.Add(sch.baseInterval)
		sch.processTick(ctx, dispatcherGroup, tick)

		assert.Len(t, warmQueries(instanceStore), 2)
	})

	t.Run("a new rule warms only its own state", func(t *testing.T) {
		added := gen.With(models.RuleGen.WithOrgID(1)).GenerateRef()
		ruleStore.PutRule(t.Context(), added)

		tick = tick.Add(sch.baseInterval)
		sch.processTick(ctx, dispatcherGroup, tick)

		queries := warmQueries(instanceStore)
		require.Len(t, queries, 3)
		assert.Contains(t, queries, models.ListAlertInstancesQuery{RuleOrgID: 1, RuleUIDs: []string{added.UID}})
	})
}
