package schedule

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/ngalert/engine/rule"
	models "github.com/grafana/grafana/pkg/services/ngalert/models"
)

func TestHashUIDs(t *testing.T) {
	decode := func(rules ...*models.AlertRule) []*rule.Rule {
		return rule.Decode(rules, nil, nil, rule.DecodeOptions{})
	}
	r := decode(&models.AlertRule{UID: "foo"}, &models.AlertRule{UID: "bar"})
	assert.Equal(t, uint64(0xade76f55c76a1c48), hashUIDs(r))
	// expect the same hash irrespective of order
	r = decode(&models.AlertRule{UID: "bar"}, &models.AlertRule{UID: "foo"})
	assert.Equal(t, uint64(0xade76f55c76a1c48), hashUIDs(r))
	// expect a different hash
	r = decode(&models.AlertRule{UID: "bar"})
	assert.Equal(t, uint64(0xd8d9a5186bad3880), hashUIDs(r))
	// slice with no items
	r = decode()
	assert.Equal(t, uint64(0xcbf29ce484222325), hashUIDs(r))
	// a different slice with no items should have the same hash
	r = []*rule.Rule{}
	assert.Equal(t, uint64(0xcbf29ce484222325), hashUIDs(r))
}

func TestSchedule_resetMetricsOnStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const orgID int64 = 1

		ruleStore := newFakeRulesStore()
		reg := prometheus.NewPedanticRegistry()
		realClock := clock.New()
		sch := setupScheduler(t, ruleStore, nil, reg, nil, nil, nil, withSchedulerClock(realClock))

		alertRule := models.RuleGen.With(
			models.RuleGen.WithOrgID(orgID),
			models.RuleGen.WithInterval(time.Second),
			models.RuleGen.WithNotificationSettingsGen(models.NotificationSettingsGen()),
			models.RuleGen.WithEditorSettingsSimplifiedQueryAndExpressionsSection(true),
			models.RuleGen.WithPrometheusOriginalRuleDefinition("test"),
		).GenerateRef()
		ruleStore.PutRule(t.Context(), alertRule)

		ctx, cancel := context.WithCancel(t.Context())
		stopped := make(chan struct{})
		go func() {
			_ = sch.Run(ctx)
			close(stopped)
		}()

		// Initialize the scheduler ticker before advancing through rule evaluation.
		synctest.Wait()

		// Complete three scheduled ticks so rule and rule-group metrics are populated.
		synctest.Sleep(3 * time.Second)

		require.Positive(t, testutil.ToFloat64(sch.metrics.SchedulableAlertRules))

		groupRulesCount, err := testutil.GatherAndCount(reg, "grafana_alerting_rule_group_rules")
		require.NoError(t, err)
		require.Greater(t, groupRulesCount, 0)

		cancel()
		<-stopped

		// Verify metrics are reset after stop
		require.Equal(t, 0.0, testutil.ToFloat64(sch.metrics.BehindSeconds))
		require.Equal(t, 0.0, testutil.ToFloat64(sch.metrics.Ticker.LastTickTime))
		require.Equal(t, 0.0, testutil.ToFloat64(sch.metrics.Ticker.NextTickTime))
		require.Equal(t, 0.0, testutil.ToFloat64(sch.metrics.SchedulableAlertRules))
		require.Equal(t, 0.0, testutil.ToFloat64(sch.metrics.SchedulableAlertRulesHash))

		err = testutil.GatherAndCompare(reg, bytes.NewBufferString(""), "grafana_alerting_rule_group_rules")
		require.NoError(t, err)
		err = testutil.GatherAndCompare(reg, bytes.NewBufferString(""), "grafana_alerting_rule_groups")
		require.NoError(t, err)
		err = testutil.GatherAndCompare(reg, bytes.NewBufferString(""), "grafana_alerting_simple_routing_rules")
		require.NoError(t, err)
		err = testutil.GatherAndCompare(reg, bytes.NewBufferString(""), "grafana_alerting_simplified_editor_rules")
		require.NoError(t, err)
		err = testutil.GatherAndCompare(reg, bytes.NewBufferString(""), "grafana_alerting_prometheus_imported_rules")
		require.NoError(t, err)
	})
}

// TestRulesMetricsGroupLabels pins the group and interval labels of a lone rule, of the members of a stored
// sequence and of a rule left in the stored group of those members. A stored sequence's members are counted
// under the sequence group name with the sequence's interval, not under their stored group.
func TestRulesMetricsGroupLabels(t *testing.T) {
	reg := prometheus.NewPedanticRegistry()
	sch := setupScheduler(t, newFakeRulesStore(), nil, reg, nil, nil, nil)

	newRule := func(uid, group string, index int) *models.AlertRule {
		return &models.AlertRule{
			ID: int64(index), OrgID: 1, UID: uid, Title: uid, NamespaceUID: "metrics-folder",
			RuleGroup: group, RuleGroupIndex: index, IntervalSeconds: 60,
		}
	}
	rules := []*models.AlertRule{
		newRule("lone", "lone-group", 1),
		newRule("member-1", "legacy-group", 1),
		newRule("member-2", "legacy-group", 2),
		newRule("left-out", "legacy-group", 3),
	}
	seqs := []models.SchedulableRuleSequence{{
		UID: "metrics-seq", IntervalSeconds: 600, AlertRuleRefs: []string{"member-2", "member-1"},
	}}
	folders := map[models.FolderKey]string{{OrgID: 1, UID: "metrics-folder"}: "Metrics Folder"}
	sch.schedulableAlertRules.set(rules, folders, seqs)

	scheduled, _ := sch.schedulableAlertRules.scheduled()
	sch.updateRulesMetrics(engineRules(scheduled))

	sequenceGroup := "sequence_for_uid_metrics-seq" + strings.Repeat("*", 200-len("sequence_for_uid_metrics-seq"))
	expected := `# HELP grafana_alerting_rule_group_rules The number of alert rules that are scheduled, by type, state and evaluation interval bucket (non-cumulative ranges, lower bound exclusive and upper bound inclusive).
# TYPE grafana_alerting_rule_group_rules gauge
grafana_alerting_rule_group_rules{folder_uid="metrics-folder",interval_bucket="30s-1m",org="1",rule_group="Metrics Folder;legacy-group",state="active",type="alerting"} 1
grafana_alerting_rule_group_rules{folder_uid="metrics-folder",interval_bucket="30s-1m",org="1",rule_group="Metrics Folder;lone-group",state="active",type="alerting"} 1
grafana_alerting_rule_group_rules{folder_uid="metrics-folder",interval_bucket="5m-15m",org="1",rule_group="Metrics Folder;` + sequenceGroup + `",state="active",type="alerting"} 2
# HELP grafana_alerting_rule_groups The number of alert rule groups
# TYPE grafana_alerting_rule_groups gauge
grafana_alerting_rule_groups{org="1"} 3
`
	require.NoError(t, testutil.GatherAndCompare(reg, bytes.NewBufferString(expected), "grafana_alerting_rule_group_rules", "grafana_alerting_rule_groups"))

	// The labels are the ones the compat copies carry.
	for _, s := range scheduled {
		require.Equal(t, s.compat.RuleGroup, displayGroup(s.engine), s.compat.UID)
	}
}

func TestIntervalBucketLabel(t *testing.T) {
	tests := []struct {
		seconds  int64
		expected string
	}{
		{1, "<=10s"},
		{10, "<=10s"},
		{11, "10s-30s"},
		{30, "10s-30s"},
		{31, "30s-1m"},
		{60, "30s-1m"},
		{61, "1m-5m"},
		{300, "1m-5m"},
		{301, "5m-15m"},
		{900, "5m-15m"},
		{901, "15m-30m"},
		{1800, "15m-30m"},
		{1801, "30m-1h"},
		{3600, "30m-1h"},
		{3601, "1h-6h"},
		{6 * 3600, "1h-6h"},
		{6*3600 + 1, "6h-12h"},
		{12 * 3600, "6h-12h"},
		{12*3600 + 1, "12h-1d"},
		{24 * 3600, "12h-1d"},
		{24*3600 + 1, ">1d"},
	}
	for _, tc := range tests {
		require.Equal(t, tc.expected, intervalBucketLabel(tc.seconds), "interval %ds", tc.seconds)
	}
}
