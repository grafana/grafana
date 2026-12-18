package state

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

// warmTestStore serves the instances it holds, filtered by org like the SQL store.
type warmTestStore struct {
	FakeInstanceStore
	instances []*models.AlertInstance
	queries   []models.ListAlertInstancesQuery
	failOrgs  map[int64]bool
}

func (s *warmTestStore) ListAlertInstances(_ context.Context, q *models.ListAlertInstancesQuery) ([]*models.AlertInstance, error) {
	s.queries = append(s.queries, *q)
	if s.failOrgs[q.RuleOrgID] {
		return nil, errors.New("store failure")
	}
	var result []*models.AlertInstance
	for _, inst := range s.instances {
		if inst.RuleOrgID == q.RuleOrgID {
			result = append(result, inst)
		}
	}
	return result, nil
}

func ruleUIDsOf(states []*State) []string {
	uids := make([]string, 0, len(states))
	for _, s := range states {
		uids = append(uids, s.AlertRuleUID)
	}
	slices.Sort(uids)
	return uids
}

func warmRule(key models.RuleKey) WarmRule {
	return WarmRule{Key: key}
}

func TestManager_Warm(t *testing.T) {
	t.Run("loads the state of the given rules, one query per org", func(t *testing.T) {
		store := &warmTestStore{instances: []*models.AlertInstance{
			firingTestInstance(1, "a", "1"),
			firingTestInstance(1, "a", "2"),
			firingTestInstance(1, "b", "1"),
			firingTestInstance(1, "deleted", "1"),
			firingTestInstance(2, "a", "1"),
			firingTestInstance(2, "c", "1"),
		}}
		st := newTestManager(t, store, false)

		st.Warm(t.Context(), []WarmRule{
			warmRule(alertingKey(1, "a")),
			warmRule(alertingKey(1, "b")),
			warmRule(alertingKey(2, "c")),
		}, store)

		assert.Equal(t, []string{"a", "a", "b"}, ruleUIDsOf(st.cache.getAll(1)))
		assert.Equal(t, []string{"c"}, ruleUIDsOf(st.cache.getAll(2)))
		require.Len(t, store.queries, 2)
		for _, q := range store.queries {
			assert.Empty(t, q.RuleUIDs)
			assert.Empty(t, q.RuleUID)
		}
	})

	t.Run("falls back to the rule's annotations for states persisted without any", func(t *testing.T) {
		withAnnotations := firingTestInstance(1, "a", "persisted")
		withAnnotations.Annotations = models.InstanceAnnotations{"summary": "persisted"}
		store := &warmTestStore{instances: []*models.AlertInstance{
			withAnnotations,
			firingTestInstance(1, "a", "bare"),
			firingTestInstance(1, "b", "bare"),
		}}
		st := newTestManager(t, store, false)

		st.Warm(t.Context(), []WarmRule{
			{Key: alertingKey(1, "a"), Annotations: map[string]string{"summary": "rule"}},
			warmRule(alertingKey(1, "b")),
		}, store)

		summaries := map[string]string{}
		for _, s := range st.cache.getStatesForRuleUID(1, "a") {
			summaries[s.Labels["instance"]] = s.Annotations["summary"]
		}
		assert.Equal(t, map[string]string{"persisted": "persisted", "bare": "rule"}, summaries)
		statesB := st.cache.getStatesForRuleUID(1, "b")
		require.Len(t, statesB, 1)
		assert.NotNil(t, statesB[0].Annotations)
	})

	t.Run("does not load alert instances for recording rules", func(t *testing.T) {
		store := &warmTestStore{instances: []*models.AlertInstance{
			firingTestInstance(1, "recording", "1"),
		}}
		st := newTestManager(t, store, true)

		st.Warm(t.Context(), []WarmRule{warmRule(recordingKey(1, "recording"))}, store)

		assert.Empty(t, store.queries)
		assert.Empty(t, st.cache.getAll(1))
		assert.Equal(t, Ready, st.Ready())
	})

	t.Run("loads an alert rule's state when a recording rule shares its UID", func(t *testing.T) {
		store := &warmTestStore{instances: []*models.AlertInstance{firingTestInstance(1, "shared", "1")}}
		st := newTestManager(t, store, false)

		st.Warm(t.Context(), []WarmRule{
			{Key: alertingKey(1, "shared"), Annotations: map[string]string{"summary": "alert"}},
			{Key: recordingKey(1, "shared"), Annotations: map[string]string{"summary": "recording"}},
		}, store)

		states := st.cache.getStatesForRuleUID(1, "shared")
		require.Len(t, states, 1)
		assert.Equal(t, "alert", states[0].Annotations["summary"])
	})

	t.Run("replaces state already in the cache", func(t *testing.T) {
		store := &warmTestStore{instances: []*models.AlertInstance{firingTestInstance(1, "a", "1")}}
		st := newTestManager(t, store, false)
		cached := AlertInstanceToState(firingTestInstance(1, "a", "1"), log.NewNopLogger())
		st.cache.set(cached)

		st.Warm(t.Context(), []WarmRule{warmRule(alertingKey(1, "a"))}, store)

		states := st.cache.getStatesForRuleUID(1, "a")
		require.Len(t, states, 1)
		assert.NotSame(t, cached, states[0])
	})

	t.Run("an org that fails to load starts empty and does not block the others", func(t *testing.T) {
		store := &warmTestStore{
			instances: []*models.AlertInstance{
				firingTestInstance(1, "a", "1"),
				firingTestInstance(2, "b", "1"),
			},
			failOrgs: map[int64]bool{1: true},
		}
		st := newTestManager(t, store, true)

		st.Warm(t.Context(), []WarmRule{warmRule(alertingKey(1, "a")), warmRule(alertingKey(2, "b"))}, store)

		assert.Empty(t, st.cache.getAll(1))
		assert.Len(t, st.cache.getAll(2), 1)
		assert.Equal(t, Ready, st.Ready())
	})

	t.Run("marks the manager ready without an instance reader", func(t *testing.T) {
		st := newTestManager(t, nil, true)
		require.Equal(t, NotReady, st.Ready())

		st.Warm(t.Context(), []WarmRule{warmRule(alertingKey(1, "a"))}, nil)

		assert.Equal(t, Ready, st.Ready())
	})
}
