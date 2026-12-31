package schedule

import (
	"fmt"
	"hash/fnv"
	"sort"
	"time"

	enginerule "github.com/grafana/grafana/pkg/services/ngalert/engine/rule"
	"github.com/grafana/grafana/pkg/services/ngalert/metrics"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/util"
)

// maxPluginOriginLabelLen is an arbitrary cap, not a Prometheus limit (label values
// have none). Real values are short (e.g. "plugin/grafana-slo-app"); this just keeps
// an unvalidated user-set label from growing unbounded.
const maxPluginOriginLabelLen = 64

// sanitizePluginOriginLabel applies the same policy as eval.sanitizeHeaderValue,
// since it comes from the same rule label: strip control characters and cap the
// length.
func sanitizePluginOriginLabel(origin string) string {
	return util.SanitizeControlChars(origin, maxPluginOriginLabelLen)
}

// hashUIDs returns a fnv64 hash of the UIDs for all alert rules.
// The order of the alert rules does not matter as hashUIDs sorts
// the UIDs in increasing order.
func hashUIDs(alertRules []*enginerule.Rule) uint64 {
	h := fnv.New64()
	for _, uid := range sortedUIDs(alertRules) {
		// We can ignore err as fnv64 does not return an error
		// nolint:errcheck,gosec
		h.Write([]byte(uid))
	}
	return h.Sum64()
}

// sortedUIDs returns a slice of sorted UIDs.
func sortedUIDs(alertRules []*enginerule.Rule) []string {
	uids := make([]string, 0, len(alertRules))
	for _, alertRule := range alertRules {
		uids = append(uids, alertRule.UID())
	}
	sort.Strings(uids)
	return uids
}

type ruleKey struct {
	orgID     int64
	ruleGroup models.AlertRuleGroupKeyWithFolderFullpath
	ruleType  models.RuleType
	state     string
	// intervalBucket is derived from the rule's evaluation interval, which is shared by all
	// rules in a group, so it does not add series beyond those of the group.
	intervalBucket string
}

// intervalBuckets are the upper bounds (inclusive) of the interval_bucket label values, in ascending order.
var intervalBuckets = []struct {
	maxSeconds int64
	label      string
}{
	{10, "<=10s"},
	{30, "10s-30s"},
	{60, "30s-1m"},
	{5 * 60, "1m-5m"},
	{15 * 60, "5m-15m"},
	{30 * 60, "15m-30m"},
	{60 * 60, "30m-1h"},
	{6 * 60 * 60, "1h-6h"},
	{12 * 60 * 60, "6h-12h"},
	{24 * 60 * 60, "12h-1d"},
}

// intervalBucketOverflowLabel is the label value for intervals above the largest bucket.
const intervalBucketOverflowLabel = ">1d"

// intervalBucketLabel maps a rule evaluation interval to a bounded label value.
// Buckets are non-overlapping and non-cumulative. A range such as "10s-30s" excludes its lower
// bound and includes its upper bound (i.e. 10s < interval <= 30s), so each rule falls into exactly one bucket.
func intervalBucketLabel(intervalSeconds int64) string {
	for _, b := range intervalBuckets {
		if intervalSeconds <= b.maxSeconds {
			return b.label
		}
	}
	return intervalBucketOverflowLabel
}

func (sch *schedule) updateRulesMetrics(alertRules []*enginerule.Rule) {
	// main rule_group_rules metric labels
	buckets := make(map[ruleKey]int64)
	// gauge for rules with notification settings per org
	orgsNfSettings := make(map[int64]int64)
	// gauge for groups per org
	groupsPerOrg := make(map[int64]map[string]struct{})
	// gauge for rules imported from Prometheus per org
	orgsRulesPrometheusImported := make(map[int64]map[string]int64)
	// gauge for rules created by a plugin per org, by origin
	orgsRulesByOrigin := make(map[int64]map[string]int64)

	simplifiedEditorSettingsPerOrg := make(map[int64]map[string]int64) // orgID -> setting -> count

	for _, r := range alertRules {
		orgID := r.OrgID()
		group := displayGroup(r)
		// Count rules by org, type and state
		state := metrics.AlertRuleActiveLabelValue
		if r.Paused() {
			state = metrics.AlertRulePausedLabelValue
		}
		folderKey := models.FolderKey{OrgID: orgID, UID: r.FolderUID()}
		ruleGroup := models.AlertRuleGroupKeyWithFolderFullpath{
			AlertRuleGroupKey: models.AlertRuleGroupKey{OrgID: orgID, NamespaceUID: r.FolderUID(), RuleGroup: group},
			FolderFullpath:    sch.schedulableAlertRules.folderTitles[folderKey],
		}
		key := ruleKey{
			orgID:     orgID,
			ruleGroup: ruleGroup,
			ruleType:  r.RuleKey().Type,
			state:     state,

			intervalBucket: intervalBucketLabel(int64(r.Interval() / time.Second)),
		}
		buckets[key]++

		// Count rules with notification settings per org
		if r.RoutingLabels() != nil {
			orgsNfSettings[orgID]++
		}

		// Count rules with simplified editor settings per org
		editor := r.Editor()
		editorSettingsMap := map[string]bool{
			"simplified_query_and_expressions_section": editor.SimplifiedQueryAndExpressions,
			"simplified_notifications_section":         editor.SimplifiedNotifications,
		}
		for key, value := range editorSettingsMap {
			if value {
				if _, ok := simplifiedEditorSettingsPerOrg[orgID]; !ok {
					simplifiedEditorSettingsPerOrg[orgID] = make(map[string]int64)
				}
				simplifiedEditorSettingsPerOrg[orgID][key]++
			}
		}

		if r.Display().ImportedPrometheus {
			if orgsRulesPrometheusImported[orgID] == nil {
				orgsRulesPrometheusImported[orgID] = make(map[string]int64)
			}
			orgsRulesPrometheusImported[orgID][state]++
		}

		if origin := sanitizePluginOriginLabel(r.Labels()[models.PluginGrafanaOriginLabel]); origin != "" {
			if orgsRulesByOrigin[orgID] == nil {
				orgsRulesByOrigin[orgID] = make(map[string]int64)
			}
			orgsRulesByOrigin[orgID][origin]++
		}

		// Count groups per org
		orgGroups, ok := groupsPerOrg[orgID]
		if !ok {
			orgGroups = make(map[string]struct{})
			groupsPerOrg[orgID] = orgGroups
		}
		orgGroups[group] = struct{}{}
	}

	// Reset metrics to avoid stale data
	sch.metrics.ResetRuleMetrics()

	// Set metrics
	for key, count := range buckets {
		sch.metrics.GroupRules.WithLabelValues(fmt.Sprint(key.orgID), key.ruleType.String(), key.state, makeRuleGroupLabelValue(key.ruleGroup), key.ruleGroup.NamespaceUID, key.intervalBucket).Set(float64(count))
	}
	for orgID, numRulesNfSettings := range orgsNfSettings {
		sch.metrics.SimpleNotificationRules.WithLabelValues(fmt.Sprint(orgID)).Set(float64(numRulesNfSettings))
	}
	for orgID, groups := range groupsPerOrg {
		sch.metrics.Groups.WithLabelValues(fmt.Sprint(orgID)).Set(float64(len(groups)))
	}
	for orgID, counts := range orgsRulesPrometheusImported {
		for state, count := range counts {
			sch.metrics.PrometheusImportedRules.WithLabelValues(fmt.Sprint(orgID), state).Set(float64(count))
		}
	}
	for orgID, settings := range simplifiedEditorSettingsPerOrg {
		for setting, count := range settings {
			sch.metrics.SimplifiedEditorRules.WithLabelValues(fmt.Sprint(orgID), setting).Set(float64(count))
		}
	}
	for orgID, origins := range orgsRulesByOrigin {
		for origin, count := range origins {
			sch.metrics.PluginOriginRules.WithLabelValues(fmt.Sprint(orgID), origin).Set(float64(count))
		}
	}
	// While these are the rules that we iterate over, at the moment there's no 100% guarantee that they'll be
	// scheduled as rules could be removed before we get a chance to evaluate them.
	sch.metrics.SchedulableAlertRules.Set(float64(len(alertRules)))
	sch.metrics.SchedulableAlertRulesHash.Set(float64(hashUIDs(alertRules)))
}

// makeRuleGroupLabelValue returns a string that can be used as a label (rule_group) value for alert rule group metrics.
func makeRuleGroupLabelValue(key models.AlertRuleGroupKeyWithFolderFullpath) string {
	return fmt.Sprintf("%s;%s", key.FolderFullpath, key.RuleGroup)
}
