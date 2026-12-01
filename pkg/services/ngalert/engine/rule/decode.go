package rule

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

// DecodeOptions configures Decode.
type DecodeOptions struct {
	// Features decides how notification settings become routing labels.
	Features featuremgmt.FeatureToggles
	// MinInterval is the minimum rule interval. Shorter intervals are raised to it.
	MinInterval time.Duration
}

// Decode builds engine rules from storage rules, in the same order. It is the only place that works out
// sequence membership, from three inputs:
//  1. seqs, the rule sequence store's sequences;
//  2. a sequence group name (sequence_for_uid_…) on the rule, which the remote ruler API sends;
//  3. an imported Prometheus group, which is evaluated in order as an implicit sequence.
//
// They apply in that order, per rule. A rule in neither 1 nor 2 that shares (org, folder, group) with an
// imported rule is in the group's implicit sequence. folders maps folder keys to titles. Decode does not
// change its inputs.
func Decode(rules []*models.AlertRule, folders map[models.FolderKey]string, seqs []models.SchedulableRuleSequence, opts DecodeOptions) []*Rule {
	type membership struct {
		id       string
		interval int64
		index    int
	}
	// Keyed by rule UID only, like the store's membership: a sequence's members are in the sequence's folder.
	stored := make(map[string]membership)
	for _, seq := range seqs {
		idx := 1
		for _, uid := range seq.RecordingRuleRefs {
			stored[uid] = membership{seq.UID, seq.IntervalSeconds, idx}
			idx++
		}
		for _, uid := range seq.AlertRuleRefs {
			stored[uid] = membership{seq.UID, seq.IntervalSeconds, idx}
			idx++
		}
	}

	type groupKey struct {
		orgID     int64
		folderUID string
		group     string
	}
	result := make([]*Rule, len(rules))
	rest := map[groupKey][]int{}
	var restKeys []groupKey
	// The highest explicit index per sequence ID, so implicit members of a half-converted group come after the
	// members that already have a real sequence with the same UID.
	maxIndex := map[EvalUnitKey]int{}

	for i, src := range rules {
		r := decodeOne(src, folders, opts.Features)
		result[i] = r
		interval := src.IntervalSeconds
		switch m, ok := stored[src.UID]; {
		case ok:
			interval = m.interval
			r.sequence = &SequenceRef{ID: m.id, Index: m.index, Source: SequenceFromStore}
		case models.IsRuleSequenceGroup(src.RuleGroup):
			r.sequence = &SequenceRef{ID: sequenceUIDFromGroupName(src.RuleGroup), Index: src.RuleGroupIndex, Source: SequenceFromGroupName}
		default:
			k := groupKey{src.OrgID, src.NamespaceUID, src.RuleGroup}
			if _, seen := rest[k]; !seen {
				restKeys = append(restKeys, k)
			}
			rest[k] = append(rest[k], i)
		}
		if r.sequence != nil {
			u := r.EvalUnit()
			maxIndex[u] = max(maxIndex[u], r.sequence.Index)
		}
		r.interval = effectiveInterval(interval, opts.MinInterval)
	}

	for _, k := range restKeys {
		members := rest[k]
		if !slices.ContainsFunc(members, func(i int) bool { return rules[i].ImportedPrometheusRule() }) {
			continue
		}
		slices.SortStableFunc(members, func(a, b int) int { return models.RulesGroupComparer(rules[a], rules[b]) })
		id := ImportedGroupSequenceUID(k.orgID, k.folderUID, k.group)
		offset := maxIndex[EvalUnitKey{OrgID: k.orgID, Kind: UnitSequence, ID: id}]
		for rank, i := range members {
			result[i].sequence = &SequenceRef{ID: id, Index: offset + rank + 1, Source: SequenceFromImportedGroup}
		}
	}

	for _, r := range result {
		if r.sequence != nil {
			r.sequence.Interval = r.interval
		}
	}
	return result
}

func decodeOne(src *models.AlertRule, folders map[models.FolderKey]string, features featuremgmt.FeatureToggles) *Rule {
	r := &Rule{
		key:         src.GetKey(),
		version:     src.Version,
		title:       src.Title,
		folderUID:   src.NamespaceUID,
		folderTitle: folders[src.GetFolderKey()],
		legacyID:    src.ID,
		paused:      src.IsPaused,
		condition:   src.Condition,
		queries:     cloneQueries(src.Data),
		labels:      maps.Clone(src.Labels),
		annotations: maps.Clone(src.Annotations),
		display: Display{
			Group:              src.RuleGroup,
			GroupIndex:         src.RuleGroupIndex,
			DashboardUID:       src.DashboardUID,
			PanelID:            src.PanelID,
			ImportedPrometheus: src.ImportedPrometheusRule(),
		}.clone(),
		editor: EditorFlags{
			SimplifiedQueryAndExpressions: src.Metadata.EditorSettings.SimplifiedQueryAndExpressionsSection,
			SimplifiedNotifications:       src.Metadata.EditorSettings.SimplifiedNotificationsSection,
		},
	}
	if src.NotificationSettings != nil {
		r.routingLabels = maps.Clone(map[string]string(src.NotificationSettings.ToLabels(features)))
	}
	if src.Record != nil {
		r.kind = KindRecording
		r.recording = &RecordingSpec{
			Metric:              src.Record.Metric,
			From:                src.Record.From,
			TargetDatasourceUID: src.Record.TargetDatasourceUID,
		}
	} else {
		r.kind = KindAlerting
		spec := AlertingSpec{
			For:                         src.For,
			KeepFiringFor:               src.KeepFiringFor,
			NoDataState:                 NoDataState(src.NoDataState),
			ExecErrState:                ExecErrState(src.ExecErrState),
			MissingSeriesEvalsToResolve: src.MissingSeriesEvalsToResolve,
		}.clone()
		r.alerting = &spec
	}
	return r
}

func effectiveInterval(seconds int64, minInterval time.Duration) time.Duration {
	if minSeconds := int64(minInterval.Seconds()); seconds < minSeconds {
		seconds = minSeconds
	}
	return time.Duration(seconds) * time.Second
}

// sequenceUIDFromGroupName returns the sequence UID in a name that models.IsRuleSequenceGroup accepts. It keeps
// the raw UID when the UID fails validation, because such a group is still evaluated as a sequence today.
func sequenceUIDFromGroupName(group string) string {
	if g, err := models.ParseRuleSequenceGroup(group); err == nil {
		return g.GetSequenceUID()
	}
	return strings.TrimRight(strings.TrimPrefix(group, models.RuleSequenceGroupPrefix), "*")
}
