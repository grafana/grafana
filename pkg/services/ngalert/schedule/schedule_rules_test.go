package schedule

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	enginerule "github.com/grafana/grafana/pkg/services/ngalert/engine/rule"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

// TestScheduleRulesOutput pins what Rules returns: the rules the scheduler runs, with the interval it uses and,
// for members of a stored sequence, the sequence, plus the folder titles. The stored group and index stay as
// saved, so a status API built on Rules shows the same group as one built on the database.
func TestScheduleRulesOutput(t *testing.T) {
	sch := setupScheduler(t, newFakeRulesStore(), nil, nil, nil, nil, nil)
	sch.schedulableAlertRules.minRuleInterval = 30 * time.Second

	newRule := func(uid, group string, index int, interval int64) *models.AlertRule {
		return &models.AlertRule{
			ID: int64(index), OrgID: 1, UID: uid, Title: uid, NamespaceUID: "rules-folder",
			RuleGroup: group, RuleGroupIndex: index, IntervalSeconds: interval, Version: 2,
			Labels: map[string]string{"team": "alerting"},
		}
	}
	rules := []*models.AlertRule{
		newRule("lone", "lone-group", 1, 60),
		newRule("clamped", "short-group", 1, 10),
		newRule("member-1", "legacy-group", 1, 60),
		newRule("member-2", "legacy-group", 2, 60),
	}
	originals := make([]*models.AlertRule, len(rules))
	for i, r := range rules {
		originals[i] = models.CopyRule(r)
	}
	seqs := []models.SchedulableRuleSequence{{
		UID: "rules-seq", IntervalSeconds: 600, AlertRuleRefs: []string{"member-2", "member-1"},
	}}
	folders := map[models.FolderKey]string{{OrgID: 1, UID: "rules-folder"}: "Rules Folder"}
	sch.schedulableAlertRules.set(rules, folders, seqs)

	type shown struct {
		group      string
		groupIndex int
		interval   time.Duration
		sequence   *enginerule.SequenceRef
	}
	member := func(index int) *enginerule.SequenceRef {
		return &enginerule.SequenceRef{ID: "rules-seq", Index: index, Interval: 10 * time.Minute, Source: enginerule.SequenceFromStore}
	}
	expected := map[string]shown{
		"lone":     {group: "lone-group", groupIndex: 1, interval: time.Minute},
		"clamped":  {group: "short-group", groupIndex: 1, interval: 30 * time.Second},
		"member-1": {group: "legacy-group", groupIndex: 1, interval: 10 * time.Minute, sequence: member(2)},
		"member-2": {group: "legacy-group", groupIndex: 2, interval: 10 * time.Minute, sequence: member(1)},
	}

	got, gotFolders := sch.Rules()
	require.Equal(t, folders, gotFolders)
	require.Len(t, got, len(expected))
	for _, r := range got {
		display := r.Display()
		//nolint:staticcheck // the status API still groups rules by the legacy group
		require.Equal(t, expected[r.UID()], shown{group: display.Group, groupIndex: display.GroupIndex, interval: r.Interval(), sequence: r.Sequence()}, r.UID())
	}
	for i := range rules {
		require.Equal(t, originals[i], rules[i], "set changed the fetched rules")
	}
}
