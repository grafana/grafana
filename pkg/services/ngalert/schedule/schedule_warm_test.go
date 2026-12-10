package schedule

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"

	"github.com/grafana/grafana/pkg/services/ngalert/eval"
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

// ruleInstanceStore keeps instances per rule, like the SQL store.
type ruleInstanceStore struct {
	state.FakeInstanceStore
	mtx       sync.Mutex
	instances map[models.AlertRuleKey][]models.AlertInstance
}

func (s *ruleInstanceStore) ListAlertInstances(_ context.Context, q *models.ListAlertInstancesQuery) ([]*models.AlertInstance, error) {
	s.mtx.Lock()
	defer s.mtx.Unlock()
	var result []*models.AlertInstance
	for key, instances := range s.instances {
		if key.OrgID != q.RuleOrgID || !slices.Contains(q.RuleUIDs, key.UID) {
			continue
		}
		for i := range instances {
			result = append(result, &instances[i])
		}
	}
	return result, nil
}

func (s *ruleInstanceStore) SaveAlertInstancesForRule(_ context.Context, key models.RuleKey, instances []models.AlertInstance) error {
	s.mtx.Lock()
	defer s.mtx.Unlock()
	s.instances[key.AlertRuleKey()] = slices.Clone(instances)
	return nil
}

func (s *ruleInstanceStore) DeleteAlertInstancesByRule(_ context.Context, key models.RuleKey) error {
	s.mtx.Lock()
	defer s.mtx.Unlock()
	delete(s.instances, key.AlertRuleKey())
	return nil
}

func (s *ruleInstanceStore) forRule(key models.AlertRuleKey) []models.AlertInstance {
	s.mtx.Lock()
	defer s.mtx.Unlock()
	return slices.Clone(s.instances[key])
}

func TestProcessTick_TypeChangeDoesNotRestoreStaleState(t *testing.T) {
	store := &ruleInstanceStore{instances: map[models.AlertRuleKey][]models.AlertInstance{}}
	ruleStore := newFakeRulesStore()
	sch := setupScheduler(t, ruleStore, nil, prometheus.NewPedanticRegistry(), nil, nil, nil, withInstanceStore(store))

	evalCh := make(chan evalAppliedInfo, 10)
	stopCh := make(chan models.AlertRuleKey, 10)
	sch.evalAppliedFunc = func(key models.AlertRuleKey, now time.Time) { evalCh <- evalAppliedInfo{alertDefKey: key, now: now} }
	sch.stopAppliedFunc = func(key models.AlertRuleKey) { stopCh <- key }

	gen := models.RuleGen.With(
		models.RuleGen.WithOrgID(1),
		models.RuleGen.WithInterval(sch.baseInterval),
		models.RuleGen.WithKeepFiringFor(0),
		models.RuleGen.WithIsPaused(false),
		withQueryForState(t, eval.Alerting),
	)
	alerting := gen.GenerateRef()
	key := alerting.GetKey()
	ruleStore.PutRule(t.Context(), alerting)

	ctx := t.Context()
	dispatcherGroup, ctx := errgroup.WithContext(ctx)
	tick := time.Unix(0, 0).UTC()

	tick = tick.Add(sch.baseInterval)
	firstFiring := tick
	sch.processTick(ctx, dispatcherGroup, tick)
	assertEvalRun(t, evalCh, tick, key)
	require.NotEmpty(t, store.forRule(key), "the alerting rule persists its firing instances")

	recording := models.CopyRule(alerting)
	recording.Version++
	models.ConvertToRecordingRule(recording)
	ruleStore.PutRule(t.Context(), recording)

	tick = tick.Add(sch.baseInterval)
	sch.processTick(ctx, dispatcherGroup, tick)
	assertStopRun(t, stopCh, key)
	assertEvalRun(t, evalCh, tick, key)
	assert.Empty(t, sch.stateManager.GetStatesForRuleUID(t.Context(), key.OrgID, key.UID), "the restarted alerting routine forgets its cache")
	require.NotEmpty(t, store.forRule(key), "a restart for a type change keeps the instances in the database")

	alertingAgain := models.CopyRule(alerting)
	alertingAgain.Version = recording.Version + 1
	alertingAgain.Annotations = map[string]string{"changed": "definition"}
	ruleStore.PutRule(t.Context(), alertingAgain)

	tick = tick.Add(sch.baseInterval)
	sch.processTick(ctx, dispatcherGroup, tick)
	assertStopRun(t, stopCh, key)
	assertEvalRun(t, evalCh, tick, key)

	states := sch.stateManager.GetStatesForRuleUID(t.Context(), key.OrgID, key.UID)
	require.NotEmpty(t, states)
	for _, s := range states {
		assert.NotEqual(t, firstFiring, s.StartsAt, "state from before the type change must not be restored")
		assert.Equal(t, tick, s.StartsAt, "the new alerting definition starts firing from its own first evaluation")
	}
}
