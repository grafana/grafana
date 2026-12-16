package schedule

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/ngalert/engine/rule"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

// TestCompatRuleMatchesEngineRule checks that the compat copy the registry keeps for each rule agrees with the
// rule's engine rule on every field alert state reads. Only the group of a stored sequence's members differs:
// the compat copy carries the sequence's sentinel group name.
func TestCompatRuleMatchesEngineRule(t *testing.T) {
	for _, features := range []featuremgmt.FeatureToggles{
		featuremgmt.WithFeatures(),
		featuremgmt.WithFeatures(featuremgmt.FlagAlertingUseNewSimplifiedRoutingHashAlgorithm),
	} {
		for iter := range 20 {
			rules := models.RuleGen.With(models.RuleGen.WithOrgID(1)).GenerateManyRef(60)

			// Rules 0-9 are in a stored sequence whose interval is at or under the minimum interval.
			var alertRefs, recordingRefs []string
			for _, r := range rules[:10] {
				if r.Record != nil {
					recordingRefs = append(recordingRefs, r.UID)
				} else {
					alertRefs = append(alertRefs, r.UID)
				}
			}
			seqs := []models.SchedulableRuleSequence{{
				UID:               "stored-sequence",
				IntervalSeconds:   int64(10 * (iter%3 + 1)),
				RecordingRuleRefs: recordingRefs,
				AlertRuleRefs:     alertRefs,
			}}
			// Rules 10-19 arrive with a sequence group name, as the remote ruler API sends them.
			g, err := models.NewRuleSequenceGroup("named-sequence")
			require.NoError(t, err)
			for i, r := range rules[10:20] {
				r.RuleGroup = g.String()
				r.RuleGroupIndex = i + 1
			}
			// Rules 20-29 are one imported Prometheus group.
			for i, r := range rules[20:30] {
				r.NamespaceUID = "imported-folder"
				r.RuleGroup = "imported"
				r.Labels = map[string]string{models.ConvertedPrometheusRuleLabel: "true", "n": fmt.Sprint(i)}
			}
			// Rules 30-39 have intervals under the minimum interval.
			for _, r := range rules[30:40] {
				r.IntervalSeconds = 10
			}

			originals := make([]*models.AlertRule, len(rules))
			for i, r := range rules {
				originals[i] = models.CopyRule(r)
			}
			folders := map[models.FolderKey]string{}
			for _, r := range rules {
				folders[r.GetFolderKey()] = "title-" + r.NamespaceUID
			}

			reg := alertRulesRegistry{rules: map[models.AlertRuleKey]scheduledRule{}, minRuleInterval: 30 * time.Second, features: features}
			reg.set(rules, folders, seqs)
			for i := range rules {
				require.Equal(t, originals[i], rules[i], "set changed its input")
			}

			scheduled, _ := reg.scheduled()
			require.Len(t, scheduled, len(rules))
			groupDiffs := 0
			for _, s := range scheduled {
				c, e := s.compat, s.engine
				uid := c.UID
				require.Equal(t, c.GetKey(), e.Key(), uid)
				require.Equal(t, c.ID, e.LegacyID(), uid)
				require.Equal(t, c.Title, e.Title(), uid)
				require.Equal(t, c.Version, e.Version(), uid)
				require.Equal(t, c.NamespaceUID, e.FolderUID(), uid)
				require.Equal(t, c.IsPaused, e.Paused(), uid)
				require.Equal(t, c.Condition, e.Condition(), uid)
				require.Equal(t, c.Data, e.Queries(), uid)
				require.Equal(t, c.GetInterval(), e.Interval(), uid)
				require.Equal(t, len(c.Labels) == 0, len(e.Labels()) == 0, uid)
				if len(c.Labels) > 0 {
					require.Equal(t, c.Labels, e.Labels(), uid)
				}
				require.Equal(t, len(c.Annotations) == 0, len(e.Annotations()) == 0, uid)
				if len(c.Annotations) > 0 {
					require.Equal(t, c.Annotations, e.Annotations(), uid)
				}
				require.Equal(t, c.DashboardUID, e.Display().DashboardUID, uid)
				require.Equal(t, c.PanelID, e.Display().PanelID, uid)
				if c.NotificationSettings == nil {
					require.Nil(t, e.RoutingLabels(), uid)
				} else {
					require.Equal(t, map[string]string(c.NotificationSettings.ToLabels(features)), e.RoutingLabels(), uid)
				}

				if c.Record != nil {
					require.Equal(t, rule.KindRecording, e.Kind(), uid)
				} else {
					require.Equal(t, rule.KindAlerting, e.Kind(), uid)
					a := e.Alerting()
					require.Equal(t, c.For, a.For, uid)
					require.Equal(t, c.KeepFiringFor, a.KeepFiringFor, uid)
					require.Equal(t, string(c.NoDataState), string(a.NoDataState), uid)
					require.Equal(t, string(c.ExecErrState), string(a.ExecErrState), uid)
					require.Equal(t, c.MissingSeriesEvalsToResolve, a.MissingSeriesEvalsToResolve, uid)
				}

				//nolint:staticcheck // compares the legacy group, which the compat copy still carries
				if c.RuleGroup != e.Display().Group || c.RuleGroupIndex != e.Display().GroupIndex {
					groupDiffs++
					require.NotNil(t, e.Sequence(), uid)
					require.Equal(t, rule.SequenceFromStore, e.Sequence().Source, uid)
				}
			}
			require.Equal(t, 10, groupDiffs, "only the members of the stored sequence differ in group")
		}
	}
}
