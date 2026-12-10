package state

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/benbjohnson/clock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

// warmTestStore serves the instances it holds, filtered like the SQL store.
type warmTestStore struct {
	FakeInstanceStore
	mtx       sync.Mutex
	instances []*models.AlertInstance
	queries   []models.ListAlertInstancesQuery
	failOrgs  map[int64]bool
}

func (s *warmTestStore) ListAlertInstances(_ context.Context, q *models.ListAlertInstancesQuery) ([]*models.AlertInstance, error) {
	s.mtx.Lock()
	defer s.mtx.Unlock()
	s.queries = append(s.queries, *q)
	if s.failOrgs[q.RuleOrgID] {
		return nil, errors.New("store failure")
	}
	var result []*models.AlertInstance
	for _, inst := range s.instances {
		if inst.RuleOrgID == q.RuleOrgID && slices.Contains(q.RuleUIDs, inst.RuleUID) {
			result = append(result, inst)
		}
	}
	return result, nil
}

func warmTestInstance(orgID int64, ruleUID, label string) *models.AlertInstance {
	labels := models.InstanceLabels{"instance": label}
	_, hash, _ := labels.StringAndHash()
	return &models.AlertInstance{
		AlertInstanceKey: models.AlertInstanceKey{RuleOrgID: orgID, RuleUID: ruleUID, LabelsHash: hash},
		Labels:           labels,
		CurrentState:     models.InstanceStateFiring,
	}
}

func newWarmTestManager(t *testing.T, store InstanceStore, requireWarm bool) *Manager {
	t.Helper()
	return NewManager(ManagerCfg{
		InstanceStore: store,
		Clock:         clock.NewMock(),
		Log:           log.NewNopLogger(),
		RequireWarm:   requireWarm,
	}, NewNoopPersister())
}

func ruleUIDsOf(states []*State) []string {
	uids := make([]string, 0, len(states))
	for _, s := range states {
		uids = append(uids, s.AlertRuleUID)
	}
	slices.Sort(uids)
	return uids
}

func alertingKey(orgID int64, uid string) models.RuleKey {
	return models.RuleKey{OrgID: orgID, Type: models.RuleTypeAlerting, UID: uid}
}

func recordingKey(orgID int64, uid string) models.RuleKey {
	return models.RuleKey{OrgID: orgID, Type: models.RuleTypeRecording, UID: uid}
}

func TestManager_WarmRules(t *testing.T) {
	t.Run("loads the state of the given rules only, one query per org", func(t *testing.T) {
		store := &warmTestStore{instances: []*models.AlertInstance{
			warmTestInstance(1, "a", "1"),
			warmTestInstance(1, "a", "2"),
			warmTestInstance(1, "b", "1"),
			warmTestInstance(1, "not-started", "1"),
			warmTestInstance(2, "a", "1"),
			warmTestInstance(2, "c", "1"),
		}}
		st := newWarmTestManager(t, store, false)

		st.WarmRules(t.Context(), []models.RuleKey{
			alertingKey(1, "a"),
			alertingKey(1, "b"),
			alertingKey(2, "c"),
		})

		assert.Equal(t, []string{"a", "a", "b"}, ruleUIDsOf(st.cache.getAll(1)))
		assert.Equal(t, []string{"c"}, ruleUIDsOf(st.cache.getAll(2)))
		for _, s := range st.cache.getAll(1) {
			assert.NotNil(t, s.Annotations)
		}

		require.Len(t, store.queries, 2)
		for _, q := range store.queries {
			assert.NotEmpty(t, q.RuleUIDs, "an empty RuleUIDs would read the whole org")
			assert.Empty(t, q.RuleUID)
		}
	})

	t.Run("does not load alert instances for recording rules", func(t *testing.T) {
		store := &warmTestStore{instances: []*models.AlertInstance{
			warmTestInstance(1, "shared", "1"),
			warmTestInstance(1, "recording-only", "1"),
		}}
		st := newWarmTestManager(t, store, true)

		st.WarmRules(t.Context(), []models.RuleKey{recordingKey(1, "shared"), recordingKey(1, "recording-only")})

		assert.Empty(t, store.queries)
		assert.Empty(t, st.cache.getAll(1))
		assert.Equal(t, Ready, st.Ready())
	})

	t.Run("loads an alert rule's state when a recording rule shares its UID", func(t *testing.T) {
		store := &warmTestStore{instances: []*models.AlertInstance{warmTestInstance(1, "shared", "1")}}
		st := newWarmTestManager(t, store, false)

		st.WarmRules(t.Context(), []models.RuleKey{recordingKey(1, "shared"), alertingKey(1, "shared")})

		require.Len(t, store.queries, 1)
		assert.Equal(t, []string{"shared"}, store.queries[0].RuleUIDs)
		assert.Equal(t, []string{"shared"}, ruleUIDsOf(st.cache.getAll(1)))
	})

	t.Run("skips rules that already have state in the cache", func(t *testing.T) {
		store := &warmTestStore{instances: []*models.AlertInstance{
			warmTestInstance(1, "a", "persisted"),
			warmTestInstance(1, "b", "persisted"),
		}}
		st := newWarmTestManager(t, store, false)
		live := AlertInstanceToState(warmTestInstance(1, "a", "live"), log.NewNopLogger())
		st.cache.set(live)

		st.WarmRules(t.Context(), []models.RuleKey{alertingKey(1, "a"), alertingKey(1, "b")})

		require.Len(t, store.queries, 1)
		assert.Equal(t, []string{"b"}, store.queries[0].RuleUIDs)
		statesA := st.cache.getStatesForRuleUID(1, "a")
		require.Len(t, statesA, 1)
		assert.Same(t, live, statesA[0])
	})

	t.Run("does not query when every rule is already cached", func(t *testing.T) {
		store := &warmTestStore{}
		st := newWarmTestManager(t, store, false)
		st.cache.set(AlertInstanceToState(warmTestInstance(1, "a", "live"), log.NewNopLogger()))

		st.WarmRules(t.Context(), []models.RuleKey{alertingKey(1, "a")})

		assert.Empty(t, store.queries)
	})

	t.Run("splits large orgs into batches", func(t *testing.T) {
		store := &warmTestStore{}
		keys := make([]models.RuleKey, 0, 2*warmRulesBatchSize+1)
		for i := range 2*warmRulesBatchSize + 1 {
			uid := fmt.Sprintf("rule-%d", i)
			keys = append(keys, alertingKey(1, uid))
			store.instances = append(store.instances, warmTestInstance(1, uid, "1"))
		}
		st := newWarmTestManager(t, store, false)

		st.WarmRules(t.Context(), keys)

		require.Len(t, store.queries, 3)
		total := 0
		for _, q := range store.queries {
			assert.LessOrEqual(t, len(q.RuleUIDs), warmRulesBatchSize)
			total += len(q.RuleUIDs)
		}
		assert.Equal(t, len(keys), total)
		assert.Len(t, st.cache.getAll(1), len(keys))
	})

	t.Run("a failing org starts empty and does not block the others", func(t *testing.T) {
		store := &warmTestStore{
			instances: []*models.AlertInstance{
				warmTestInstance(1, "a", "1"),
				warmTestInstance(2, "b", "1"),
			},
			failOrgs: map[int64]bool{1: true},
		}
		st := newWarmTestManager(t, store, true)

		st.WarmRules(t.Context(), []models.RuleKey{alertingKey(1, "a"), alertingKey(2, "b")})

		assert.Empty(t, st.cache.getAll(1))
		assert.Len(t, st.cache.getAll(2), 1)
		assert.Equal(t, Ready, st.Ready())
	})

	t.Run("marks the manager ready even without a store or keys", func(t *testing.T) {
		st := newWarmTestManager(t, nil, true)
		require.Equal(t, NotReady, st.Ready())

		st.WarmRules(t.Context(), nil)

		assert.Equal(t, Ready, st.Ready())
	})
}

// deleteRecordingStore records the rules whose instances were deleted.
type deleteRecordingStore struct {
	FakeInstanceStore
	deleted []models.RuleKey
}

func (s *deleteRecordingStore) DeleteAlertInstancesByRule(_ context.Context, key models.RuleKey) error {
	s.deleted = append(s.deleted, key)
	return nil
}

func TestManager_StateOfOtherKindWithSameUID(t *testing.T) {
	newManagerWithState := func(t *testing.T) (*Manager, *deleteRecordingStore) {
		t.Helper()
		store := &deleteRecordingStore{}
		st := newWarmTestManager(t, store, false)
		st.cache.set(AlertInstanceToState(warmTestInstance(1, "shared", "1"), log.NewNopLogger()))
		return st, store
	}

	t.Run("forgetting a recording rule keeps the alert rule's state", func(t *testing.T) {
		st, _ := newManagerWithState(t)

		assert.Empty(t, st.ForgetStateByRuleUID(t.Context(), recordingKey(1, "shared")))
		assert.Len(t, st.cache.getStatesForRuleUID(1, "shared"), 1)
	})

	t.Run("deleting a recording rule keeps the alert rule's state", func(t *testing.T) {
		st, store := newManagerWithState(t)

		assert.Empty(t, st.DeleteStateByRuleUID(t.Context(), recordingKey(1, "shared"), models.StateReasonRuleDeleted))
		assert.Len(t, st.cache.getStatesForRuleUID(1, "shared"), 1)
		assert.Empty(t, store.deleted)
	})

	t.Run("deleting the alert rule removes its state", func(t *testing.T) {
		st, store := newManagerWithState(t)

		assert.Len(t, st.DeleteStateByRuleUID(t.Context(), alertingKey(1, "shared"), models.StateReasonRuleDeleted), 1)
		assert.Empty(t, st.cache.getStatesForRuleUID(1, "shared"))
		assert.Equal(t, []models.RuleKey{alertingKey(1, "shared")}, store.deleted)
	})
}
