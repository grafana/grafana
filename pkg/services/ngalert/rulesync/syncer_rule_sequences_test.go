package rulesync

import (
	"context"
	"errors"
	"testing"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	alertingrulesv0alpha1 "github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/prom/groupwriter"
)

type fakeGroupWriter struct {
	replaced  []*models.AlertRuleGroup
	message   string
	deleted   []groupwriter.GroupKey
	deleteErr error
}

func (f *fakeGroupWriter) ReplaceGroups(_ context.Context, _ int64, groups []*models.AlertRuleGroup, _ utils.ManagerProperties, message string) error {
	f.replaced = groups
	f.message = message
	return nil
}

func (f *fakeGroupWriter) DeleteGroups(_ context.Context, _ int64, groups []groupwriter.GroupKey, _ utils.ManagerProperties) error {
	f.deleted = append(f.deleted, groups...)
	return f.deleteErr
}

func setRuleSequencesFlag(t *testing.T, enabled bool) {
	t.Helper()
	err := openfeature.SetProviderAndWait(memprovider.NewInMemoryProvider(map[string]memprovider.InMemoryFlag{
		featuremgmt.FlagAlertingPrometheusConversionRuleSequences: {
			Key:      featuremgmt.FlagAlertingPrometheusConversionRuleSequences,
			Variants: map[string]any{"": enabled},
		},
	}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = openfeature.SetProviderAndWait(openfeature.NoopProvider{}) })
}

// newRuleSequencesSyncer returns a syncer that applies g1 and has stale-group to prune.
func newRuleSequencesSyncer(t *testing.T, gw *fakeGroupWriter) (*ExternalRulerSyncer, *fakeConfigClient, *fakeRuleService) {
	t.Helper()
	cs := newFakeConfigClient()
	cs.setSpec(1, "ds1")
	rs := &fakeRuleService{existing: []models.AlertRuleGroupWithFolderFullpath{ownedGroup("folder-ns1", "stale-group")}}
	s := newTestSyncerWithConfigClient(t, cs, &fakeFetcher{cfg: upstreamGroup("g1", "A"), hash: 7}, rs)
	s.namespaceStore = fakeNamespaceStore{children: []*folder.FolderReference{{UID: "folder-ns1", Title: "ns1"}}}
	s.groups = gw
	return s, cs, rs
}

func TestSyncOrg_RuleSequencesFlag(t *testing.T) {
	t.Run("with the flag enabled, groups are written and pruned through the group writer", func(t *testing.T) {
		setRuleSequencesFlag(t, true)
		gw := &fakeGroupWriter{}
		s, _, rs := newRuleSequencesSyncer(t, gw)

		s.SyncOrg(t.Context(), 1)

		require.Len(t, gw.replaced, 1)
		assert.Equal(t, "g1", gw.replaced[0].Title)
		assert.Equal(t, versionMessage, gw.message)
		assert.Equal(t, []groupwriter.GroupKey{{FolderUID: "folder-ns1", Title: "stale-group"}}, gw.deleted)
		assert.Nil(t, rs.replaced)
		assert.Empty(t, rs.deleted)
	})

	t.Run("with the flag disabled, groups are written and pruned through the provisioning service", func(t *testing.T) {
		setRuleSequencesFlag(t, false)
		gw := &fakeGroupWriter{}
		s, _, rs := newRuleSequencesSyncer(t, gw)

		s.SyncOrg(t.Context(), 1)

		require.Len(t, rs.replaced, 1)
		require.Len(t, rs.deleted, 1)
		assert.Nil(t, gw.replaced)
		assert.Empty(t, gw.deleted)
	})

	t.Run("a prune failure through the group writer", func(t *testing.T) {
		for name, tc := range map[string]struct {
			err    error
			synced bool
		}{
			"is ignored when the group's rules are already gone": {err: models.ErrAlertRuleGroupNotFound, synced: true},
			"fails the sync otherwise":                           {err: errors.New("delete failed")},
		} {
			t.Run(name, func(t *testing.T) {
				setRuleSequencesFlag(t, true)
				s, cs, _ := newRuleSequencesSyncer(t, &fakeGroupWriter{deleteErr: tc.err})

				s.SyncOrg(t.Context(), 1)

				cond := syncedCondition(t, cs.statusFor(1))
				if tc.synced {
					require.Equal(t, alertingrulesv0alpha1.ConfigConditionStatusTrue, cond.Status)
					return
				}
				require.Equal(t, ReasonPrune.ConditionReason(), cond.Reason)
			})
		}
	})
}
