package state

import (
	"context"
	"testing"

	"github.com/benbjohnson/clock"
	"github.com/stretchr/testify/assert"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

func alertingKey(orgID int64, uid string) models.RuleKey {
	return models.RuleKey{OrgID: orgID, Type: models.RuleTypeAlerting, UID: uid}
}

func recordingKey(orgID int64, uid string) models.RuleKey {
	return models.RuleKey{OrgID: orgID, Type: models.RuleTypeRecording, UID: uid}
}

func firingTestInstance(orgID int64, ruleUID, label string) *models.AlertInstance {
	labels := models.InstanceLabels{"instance": label}
	_, hash, _ := labels.StringAndHash()
	return &models.AlertInstance{
		AlertInstanceKey: models.AlertInstanceKey{RuleOrgID: orgID, RuleUID: ruleUID, LabelsHash: hash},
		Labels:           labels,
		CurrentState:     models.InstanceStateFiring,
	}
}

func newTestManager(t *testing.T, store InstanceStore, requireWarm bool) *Manager {
	t.Helper()
	return NewManager(ManagerCfg{
		InstanceStore: store,
		Clock:         clock.NewMock(),
		Log:           log.NewNopLogger(),
		RequireWarm:   requireWarm,
	}, NewNoopPersister())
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
		st := newTestManager(t, store, false)
		st.cache.set(AlertInstanceToState(firingTestInstance(1, "shared", "1"), log.NewNopLogger()))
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
