package schedule

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/prometheus/common/model"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/featuremgmt"
	enginerule "github.com/grafana/grafana/pkg/services/ngalert/engine/rule"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

// The tests in this file pin today's scheduler behaviour with literal values, so a later refactor
// (the engine rule type) can prove it did not change them. The expected values were recorded by running
// the tests on unmodified main. Do not update them to make a refactor pass.

func goldenQueries() []models.AlertQuery {
	return []models.AlertQuery{
		{
			RefID:             "A",
			DatasourceUID:     "golden-ds",
			QueryType:         "",
			RelativeTimeRange: models.RelativeTimeRange{From: models.Duration(600 * time.Second), To: 0},
			Model:             []byte(`{"refId":"A","expr":"up"}`),
		},
		{
			RefID:             "B",
			DatasourceUID:     "__expr__",
			RelativeTimeRange: models.RelativeTimeRange{From: 0, To: 0},
			Model:             []byte(`{"refId":"B","type":"math","expression":"$A > 0"}`),
		},
	}
}

func goldenAlertRule() *models.AlertRule {
	return &models.AlertRule{
		ID:              42,
		GUID:            "golden-guid",
		OrgID:           1,
		Title:           "golden alert",
		Condition:       "B",
		Data:            goldenQueries(),
		Updated:         time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		IntervalSeconds: 60,
		Version:         3,
		UID:             "golden-uid",
		NamespaceUID:    "golden-folder",
		RuleGroup:       "golden-group",
		RuleGroupIndex:  1,
		NoDataState:     models.NoData,
		ExecErrState:    models.AlertingErrState,
		For:             5 * time.Minute,
		Annotations:     map[string]string{"summary": "golden"},
		Labels:          map[string]string{"severity": "critical", "team": "alerting"},
	}
}

func goldenRecordingRule() *models.AlertRule {
	r := goldenAlertRule()
	r.UID = "golden-recording-uid"
	r.Title = "golden recording"
	r.Condition = "A"
	r.Data = goldenQueries()[:1]
	r.NoDataState = models.NoData
	r.ExecErrState = models.ErrorErrState
	r.Record = &models.Record{Metric: "golden_metric", From: "A", TargetDatasourceUID: "golden-target-ds"}
	return r
}

func goldenDuration(s string) *model.Duration {
	d, err := model.ParseDuration(s)
	if err != nil {
		panic(err)
	}
	return &d
}

func TestGoldenRuleFingerprint(t *testing.T) {
	const folderTitle = "Golden Folder"

	fixtures := []struct {
		name string
		rule func() *models.AlertRule
		want string
	}{
		{"alerting rule", goldenAlertRule, "314d5f67d13e21f8"},
		// Recording rules have their own fingerprint, without the alerting-only fields.
		{"recording rule", goldenRecordingRule, "5cbcacb0ecf7cc34"},
		{"paused rule", func() *models.AlertRule {
			r := goldenAlertRule()
			r.IsPaused = true
			return r
		}, "1252985ec64ed619"},
		{"dashboard uid and panel id", func() *models.AlertRule {
			r := goldenAlertRule()
			r.DashboardUID = new("golden-dashboard")
			r.PanelID = new(int64(7))
			return r
		}, "d59df66c18723cc3"},
		{"contact point settings with default timings", func() *models.AlertRule {
			r := goldenAlertRule()
			r.NotificationSettings = &models.NotificationSettings{
				ContactPointRouting: &models.ContactPointRouting{Receiver: "golden-receiver"},
			}
			return r
		}, "8ffb0a2d6f799437"},
		{"contact point settings with non-default timings", func() *models.AlertRule {
			r := goldenAlertRule()
			r.NotificationSettings = &models.NotificationSettings{
				ContactPointRouting: &models.ContactPointRouting{
					Receiver:            "golden-receiver",
					GroupBy:             []string{"alertname", "cluster"},
					GroupWait:           goldenDuration("30s"),
					GroupInterval:       goldenDuration("5m"),
					RepeatInterval:      goldenDuration("4h"),
					MuteTimeIntervals:   []string{"mute-1"},
					ActiveTimeIntervals: []string{"active-1"},
				},
			}
			return r
		}, "9600744ffb099817"},
		{"policy settings", func() *models.AlertRule {
			r := goldenAlertRule()
			r.NotificationSettings = &models.NotificationSettings{
				PolicyRouting: &models.PolicyRouting{Policy: "golden-policy"},
			}
			return r
		}, "ce4afed80461fa49"},
		{"imported prometheus rule", func() *models.AlertRule {
			r := goldenAlertRule()
			r.Labels = map[string]string{models.ConvertedPrometheusRuleLabel: "true"}
			r.Metadata.PrometheusStyleRule = &models.PrometheusStyleRule{OriginalRuleDefinition: "alert: golden"}
			return r
		}, "8061b48b082abb9b"},
		{"sequence member", func() *models.AlertRule {
			r := goldenAlertRule()
			models.EnrichRulesWithSequenceMembership(
				[]*models.AlertRule{r},
				[]models.SchedulableRuleSequence{{UID: "golden-seq", IntervalSeconds: 120, AlertRuleRefs: []string{r.UID}}},
			)
			return r
		}, "314d5f67d13e21f8"}, // same as the plain alerting rule: sequence membership is not hashed
	}

	for _, f := range fixtures {
		t.Run(f.name, func(t *testing.T) {
			got := ruleWithFolder{rule: ruleFrom(f.rule()), folderTitle: folderTitle}.Fingerprint().String()
			require.Equal(t, f.want, got)
		})
	}

	t.Run("fields that do not change the fingerprint", func(t *testing.T) {
		base := ruleWithFolder{rule: ruleFrom(goldenAlertRule()), folderTitle: folderTitle}.Fingerprint()
		mutations := map[string]func(r *models.AlertRule){
			"RuleGroup":       func(r *models.AlertRule) { r.RuleGroup = "another-group" },
			"RuleGroupIndex":  func(r *models.AlertRule) { r.RuleGroupIndex = 9 },
			"IntervalSeconds": func(r *models.AlertRule) { r.IntervalSeconds = 600 },
			"Version":         func(r *models.AlertRule) { r.Version = 99 },
			"Updated":         func(r *models.AlertRule) { r.Updated = r.Updated.Add(time.Hour) },
			"UpdatedBy":       func(r *models.AlertRule) { r.UpdatedBy = new(models.UserUID("another-user")) },
		}
		for field, mutate := range mutations {
			t.Run(field, func(t *testing.T) {
				r := goldenAlertRule()
				mutate(r)
				require.Equal(t, base, ruleWithFolder{rule: ruleFrom(r), folderTitle: folderTitle}.Fingerprint())
			})
		}
	})
}

// TestGoldenEvaluationFingerprint pins the fingerprint of an evaluation as the scheduler builds it: from a rule
// put through the registry, so with the interval raised to the minimum or set by its sequence and, for members
// of a stored sequence, with the sequence group name and index. None of these change the fingerprint.
func TestGoldenEvaluationFingerprint(t *testing.T) {
	const folderTitle = "Golden Folder"
	storedSeq := func(r *models.AlertRule) []models.SchedulableRuleSequence {
		seq := models.SchedulableRuleSequence{UID: "golden-seq", IntervalSeconds: 600}
		if r.Record != nil {
			seq.RecordingRuleRefs = []string{r.UID}
		} else {
			seq.AlertRuleRefs = []string{r.UID}
		}
		return []models.SchedulableRuleSequence{seq}
	}
	evalFingerprint := func(t *testing.T, r *models.AlertRule, seqs []models.SchedulableRuleSequence, minInterval time.Duration, folder string) fingerprint {
		t.Helper()
		reg := &alertRulesRegistry{minRuleInterval: minInterval, features: featuremgmt.WithFeatures()}
		reg.set([]*models.AlertRule{r}, map[models.FolderKey]string{r.GetFolderKey(): folder}, seqs)
		return (&Evaluation{rule: reg.rules[r.GetKey()], folderTitle: folder}).Fingerprint()
	}

	t.Run("interval and sequence", func(t *testing.T) {
		for _, f := range []struct {
			name string
			rule func() *models.AlertRule
			want string
		}{
			{"alerting rule", goldenAlertRule, "314d5f67d13e21f8"},
			{"recording rule", goldenRecordingRule, "5cbcacb0ecf7cc34"},
		} {
			t.Run(f.name, func(t *testing.T) {
				cases := map[string]struct {
					seqs        func(*models.AlertRule) []models.SchedulableRuleSequence
					minInterval time.Duration
					check       func(t *testing.T, r *enginerule.Rule)
				}{
					"plain": {
						check: func(t *testing.T, r *enginerule.Rule) {
							require.Equal(t, time.Minute, r.Interval())
						},
					},
					"interval raised to the minimum": {
						minInterval: 5 * time.Minute,
						check: func(t *testing.T, r *enginerule.Rule) {
							require.Equal(t, 5*time.Minute, r.Interval())
						},
					},
					"stored sequence member": {
						seqs: storedSeq,
						check: func(t *testing.T, r *enginerule.Rule) {
							require.Equal(t, 10*time.Minute, r.Interval())
							require.Equal(t, &enginerule.SequenceRef{ID: "golden-seq", Index: 1, Interval: 10 * time.Minute, Source: enginerule.SequenceFromStore}, r.Sequence())
						},
					},
				}
				for name, c := range cases {
					t.Run(name, func(t *testing.T) {
						r := f.rule()
						var seqs []models.SchedulableRuleSequence
						if c.seqs != nil {
							seqs = c.seqs(r)
						}
						reg := &alertRulesRegistry{minRuleInterval: c.minInterval, features: featuremgmt.WithFeatures()}
						reg.set([]*models.AlertRule{r}, nil, seqs)
						c.check(t, reg.get(r.GetKey()))
						require.Equal(t, f.want, evalFingerprint(t, r, seqs, c.minInterval, folderTitle).String())
					})
				}
			})
		}
	})

	t.Run("rule edits", func(t *testing.T) {
		type edit struct {
			mutate  func(r *models.AlertRule)
			changes bool
		}
		alerting := map[string]edit{
			"UID":              {func(r *models.AlertRule) { r.UID = "another-uid" }, true},
			"Title":            {func(r *models.AlertRule) { r.Title = "another title" }, true},
			"NamespaceUID":     {func(r *models.AlertRule) { r.NamespaceUID = "another-folder" }, true},
			"Labels":           {func(r *models.AlertRule) { r.Labels["team"] = "another" }, true},
			"Condition":        {func(r *models.AlertRule) { r.Condition = "A" }, true},
			"NoDataState":      {func(r *models.AlertRule) { r.NoDataState = models.OK }, true},
			"ExecErrState":     {func(r *models.AlertRule) { r.ExecErrState = models.ErrorErrState }, true},
			"query model":      {func(r *models.AlertRule) { r.Data[0].Model = []byte(`{"refId":"A","expr":"down"}`) }, true},
			"query datasource": {func(r *models.AlertRule) { r.Data[0].DatasourceUID = "another-ds" }, true},
			"query time range": {func(r *models.AlertRule) { r.Data[0].RelativeTimeRange.From = models.Duration(time.Hour) }, true},
			"DashboardUID":     {func(r *models.AlertRule) { r.DashboardUID = new("golden-dashboard") }, true},
			"PanelID":          {func(r *models.AlertRule) { r.PanelID = new(int64(7)) }, true},
			"IsPaused":         {func(r *models.AlertRule) { r.IsPaused = true }, true},
			"NotificationSettings": {func(r *models.AlertRule) {
				r.NotificationSettings = &models.NotificationSettings{PolicyRouting: &models.PolicyRouting{Policy: "p"}}
			}, true},
			"RuleGroup":                   {func(r *models.AlertRule) { r.RuleGroup = "another-group" }, false},
			"RuleGroupIndex":              {func(r *models.AlertRule) { r.RuleGroupIndex = 9 }, false},
			"IntervalSeconds":             {func(r *models.AlertRule) { r.IntervalSeconds = 600 }, false},
			"Version":                     {func(r *models.AlertRule) { r.Version = 99 }, false},
			"Annotations":                 {func(r *models.AlertRule) { r.Annotations["summary"] = "another" }, false},
			"For":                         {func(r *models.AlertRule) { r.For = time.Hour }, false},
			"KeepFiringFor":               {func(r *models.AlertRule) { r.KeepFiringFor = time.Hour }, false},
			"MissingSeriesEvalsToResolve": {func(r *models.AlertRule) { r.MissingSeriesEvalsToResolve = new(int64(5)) }, false},
		}
		recording := map[string]edit{
			"Record.Metric":              {func(r *models.AlertRule) { r.Record.Metric = "another_metric" }, true},
			"Record.From":                {func(r *models.AlertRule) { r.Record.From = "B" }, true},
			"Record.TargetDatasourceUID": {func(r *models.AlertRule) { r.Record.TargetDatasourceUID = "another-ds" }, true},
			"Labels":                     {func(r *models.AlertRule) { r.Labels["team"] = "another" }, true},
			"query model":                {func(r *models.AlertRule) { r.Data[0].Model = []byte(`{"refId":"A","expr":"down"}`) }, true},
			"IsPaused":                   {func(r *models.AlertRule) { r.IsPaused = true }, true},
			"Condition":                  {func(r *models.AlertRule) { r.Condition = "B" }, false},
			"NoDataState":                {func(r *models.AlertRule) { r.NoDataState = models.OK }, false},
			"ExecErrState":               {func(r *models.AlertRule) { r.ExecErrState = models.OkErrState }, false},
			"DashboardUID":               {func(r *models.AlertRule) { r.DashboardUID = new("golden-dashboard") }, false},
			"NotificationSettings": {func(r *models.AlertRule) {
				r.NotificationSettings = &models.NotificationSettings{PolicyRouting: &models.PolicyRouting{Policy: "p"}}
			}, false},
			"RuleGroup":       {func(r *models.AlertRule) { r.RuleGroup = "another-group" }, false},
			"IntervalSeconds": {func(r *models.AlertRule) { r.IntervalSeconds = 600 }, false},
		}
		for kind, k := range map[string]struct {
			rule  func() *models.AlertRule
			edits map[string]edit
		}{
			"alerting":  {goldenAlertRule, alerting},
			"recording": {goldenRecordingRule, recording},
		} {
			for name, e := range k.edits {
				for _, inSequence := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s/%s/stored sequence=%v", kind, name, inSequence), func(t *testing.T) {
						seqsFor := func(r *models.AlertRule) []models.SchedulableRuleSequence {
							if inSequence {
								return storedSeq(r)
							}
							return nil
						}
						base := k.rule()
						edited := k.rule()
						e.mutate(edited)
						before := evalFingerprint(t, base, seqsFor(base), 30*time.Second, folderTitle)
						after := evalFingerprint(t, edited, seqsFor(edited), 30*time.Second, folderTitle)
						if e.changes {
							require.NotEqual(t, before, after)
						} else {
							require.Equal(t, before, after)
						}
					})
				}
			}
			t.Run(kind+"/folder title", func(t *testing.T) {
				r := k.rule()
				require.NotEqual(t, evalFingerprint(t, r, nil, 0, folderTitle), evalFingerprint(t, r, nil, 0, "another folder"))
			})
			t.Run(kind+"/joining a stored sequence", func(t *testing.T) {
				r := k.rule()
				require.Equal(t, evalFingerprint(t, r, nil, 0, folderTitle), evalFingerprint(t, r, storedSeq(r), 0, folderTitle))
			})
		}
		// The settings are hashed with the new simplified routing hash whatever the toggle says, so moving a time
		// interval from mute to active resets the state even when the toggle is off and the routing labels stay the same.
		t.Run("alerting/mute vs active time intervals", func(t *testing.T) {
			withIntervals := func(mute, active []string) *models.AlertRule {
				r := goldenAlertRule()
				r.NotificationSettings = &models.NotificationSettings{ContactPointRouting: &models.ContactPointRouting{
					Receiver: "golden-receiver", MuteTimeIntervals: mute, ActiveTimeIntervals: active,
				}}
				return r
			}
			muted, active := withIntervals([]string{"t1"}, nil), withIntervals(nil, []string{"t1"})
			require.NotEqual(t, evalFingerprint(t, muted, nil, 0, folderTitle), evalFingerprint(t, active, nil, 0, folderTitle))
		})
	})
}

func TestGoldenJitterOffsets(t *testing.T) {
	const baseInterval = 10 * time.Second

	// Jitter hashes the evaluation unit key, so JitterByGroup and JitterByRule give the same offset. A change to
	// these values moves every rule's evaluation time: make it only on purpose. Offsets are in ticks of
	// baseInterval. JitterNever is always 0, so it is asserted separately.
	cases := []struct {
		unit     enginerule.EvalUnitKey
		interval time.Duration
		offset   int64
	}{
		{enginerule.EvalUnitKey{OrgID: 1, Kind: enginerule.UnitAlertRule, ID: "jitter-a"}, 10 * time.Second, 0},
		{enginerule.EvalUnitKey{OrgID: 1, Kind: enginerule.UnitAlertRule, ID: "jitter-a"}, time.Minute, 2},
		{enginerule.EvalUnitKey{OrgID: 1, Kind: enginerule.UnitAlertRule, ID: "jitter-a"}, 5 * time.Minute, 2},
		{enginerule.EvalUnitKey{OrgID: 1, Kind: enginerule.UnitAlertRule, ID: "jitter-b"}, time.Minute, 5},
		{enginerule.EvalUnitKey{OrgID: 1, Kind: enginerule.UnitAlertRule, ID: "jitter-b"}, 5 * time.Minute, 5},
		{enginerule.EvalUnitKey{OrgID: 2, Kind: enginerule.UnitAlertRule, ID: "jitter-a"}, time.Minute, 1},
		{enginerule.EvalUnitKey{OrgID: 2, Kind: enginerule.UnitAlertRule, ID: "jitter-a"}, 5 * time.Minute, 25},
		{enginerule.EvalUnitKey{OrgID: 1, Kind: enginerule.UnitRecordingRule, ID: "jitter-a"}, time.Minute, 1},
		{enginerule.EvalUnitKey{OrgID: 1, Kind: enginerule.UnitRecordingRule, ID: "jitter-a"}, 5 * time.Minute, 19},
		{enginerule.EvalUnitKey{OrgID: 1, Kind: enginerule.UnitSequence, ID: "jitter-a"}, time.Minute, 1},
		{enginerule.EvalUnitKey{OrgID: 1, Kind: enginerule.UnitSequence, ID: "jitter-a"}, 5 * time.Minute, 19},
		{enginerule.EvalUnitKey{OrgID: 1, Kind: enginerule.UnitSequence, ID: "golden-seq"}, 2 * time.Minute, 6},
	}

	for _, c := range cases {
		t.Run(fmt.Sprintf("%s/%s", c.unit, c.interval), func(t *testing.T) {
			require.Equal(t, int64(0), jitterOffsetInTicks(c.unit, c.interval, baseInterval, JitterNever))
			require.Equal(t, c.offset, jitterOffsetInTicks(c.unit, c.interval, baseInterval, JitterByGroup))
			require.Equal(t, c.offset, jitterOffsetInTicks(c.unit, c.interval, baseInterval, JitterByRule))
		})
	}
}

// goldenSequencePlan renders what buildSequences produced for items: one line per sequence head with its
// interval and the chain of rules evaluated after it, in order.
func goldenSequencePlan(sch *schedule, items []readyToRunItem) []string {
	next := map[string]string{}
	runJobFn := func(n readyToRunItem, prev ...readyToRunItem) func() {
		next[prev[0].rule.UID()] = n.rule.UID()
		return func() {}
	}
	sequences := sch.buildSequences(items, runJobFn)
	plan := make([]string, 0, len(sequences))
	for _, s := range sequences {
		chain := []string{s.rule.UID()}
		for uid, ok := next[s.rule.UID()]; ok; uid, ok = next[uid] {
			chain = append(chain, uid)
		}
		plan = append(plan, fmt.Sprintf("%s @%ds", strings.Join(chain, "->"), int64(s.rule.Interval()/time.Second)))
	}
	return plan
}

// goldenItems puts rules and sequences through the registry, as the fetcher does, and returns them as items
// ready to run.
func goldenItems(rules []*models.AlertRule, seqs []models.SchedulableRuleSequence) []readyToRunItem {
	reg := &alertRulesRegistry{}
	reg.set(rules, nil, seqs)
	scheduled, _ := reg.scheduled()
	items := make([]readyToRunItem, 0, len(scheduled))
	for _, r := range scheduled {
		items = append(items, readyToRunItem{
			ruleRoutine: &fakeSequenceRule{UID: r.UID(), Group: displayGroup(r)},
			Evaluation:  Evaluation{rule: r, folderTitle: "Golden Folder"},
		})
	}
	return items
}

func goldenGroupRule(uid, group string, index int, interval int64) *models.AlertRule {
	r := goldenAlertRule()
	r.UID = uid
	r.ID = int64(index)
	r.RuleGroup = group
	r.RuleGroupIndex = index
	r.IntervalSeconds = interval
	return r
}

func goldenImported(r *models.AlertRule) *models.AlertRule {
	r.Metadata.PrometheusStyleRule = &models.PrometheusStyleRule{OriginalRuleDefinition: "alert: golden"}
	return r
}

func TestGoldenSequencePlan(t *testing.T) {
	seqGroup := sequenceGroupName(t, "golden-seq")

	inputs := []struct {
		name  string
		build func(t *testing.T) []*models.AlertRule
		seqs  []models.SchedulableRuleSequence
		// want is the plan under every jitter strategy: sequences always evaluate in order.
		want []string
	}{
		{
			name: "rule sequence store membership",
			build: func(t *testing.T) []*models.AlertRule {
				return []*models.AlertRule{
					goldenGroupRule("a2", "legacy-group", 1, 60),
					goldenGroupRule("a1", "legacy-group", 2, 60),
					goldenGroupRule("r1", "legacy-group", 3, 60),
					goldenGroupRule("other", "legacy-group", 4, 60),
				}
			},
			seqs: []models.SchedulableRuleSequence{{
				UID: "golden-seq", IntervalSeconds: 120,
				RecordingRuleRefs: []string{"r1"}, AlertRuleRefs: []string{"a1", "a2"},
			}},
			want: []string{"other @60s", "r1->a1->a2 @120s"},
		},
		{
			name: "sequence group names sent by the remote ruler api",
			build: func(t *testing.T) []*models.AlertRule {
				return []*models.AlertRule{
					goldenGroupRule("c3", seqGroup, 3, 120),
					goldenGroupRule("c1", seqGroup, 1, 120),
					goldenGroupRule("c2", seqGroup, 2, 120),
				}
			},
			want: []string{"c1->c2->c3 @120s"},
		},
		{
			name: "imported prometheus group",
			build: func(t *testing.T) []*models.AlertRule {
				return []*models.AlertRule{
					goldenImported(goldenGroupRule("p2", "prom-group", 2, 60)),
					goldenImported(goldenGroupRule("p1", "prom-group", 1, 60)),
					goldenImported(goldenGroupRule("p3", "prom-group", 3, 60)),
				}
			},
			want: []string{"p1->p2->p3 @60s"},
		},
		{
			name: "plain group that is not imported",
			build: func(t *testing.T) []*models.AlertRule {
				return []*models.AlertRule{
					goldenGroupRule("g1", "plain-group", 1, 60),
					goldenGroupRule("g2", "plain-group", 2, 60),
				}
			},
			want: []string{"g1 @60s", "g2 @60s"},
		},
		{
			name: "lone rule",
			build: func(t *testing.T) []*models.AlertRule {
				return []*models.AlertRule{goldenGroupRule("lone", "lone-group", 1, 60)}
			},
			want: []string{"lone @60s"},
		},
		{
			// Rules of a converted group that are outside its sequence are evaluated on their own.
			name: "converted imported group",
			build: func(t *testing.T) []*models.AlertRule {
				return []*models.AlertRule{
					goldenImported(goldenGroupRule("h1", "prom-group", 1, 60)),
					goldenImported(goldenGroupRule("h2", "prom-group", 2, 60)),
					goldenImported(goldenGroupRule("h3", "prom-group", 3, 60)),
					goldenImported(goldenGroupRule("h4", "prom-group", 4, 60)),
				}
			},
			seqs: []models.SchedulableRuleSequence{{
				UID: "golden-seq", IntervalSeconds: 120, AlertRuleRefs: []string{"h2", "h1"},
			}},
			want: []string{"h2->h1 @120s", "h3 @60s", "h4 @60s"},
		},
	}

	for _, in := range inputs {
		for _, strategy := range []JitterStrategy{JitterByGroup, JitterByRule} {
			t.Run(fmt.Sprintf("%s/%s", in.name, strategy), func(t *testing.T) {
				sch := setupScheduler(t, newFakeRulesStore(), nil, nil, nil, nil, nil)
				sch.jitterEvaluations = strategy
				got := goldenSequencePlan(sch, goldenItems(in.build(t), in.seqs))
				require.Equal(t, in.want, got)
			})
		}
	}
}

func TestRoutingLabelsMatchSettingsFingerprint(t *testing.T) {
	type pair struct {
		name string
		a, b *models.NotificationSettings
	}
	contactPoint := func(cpr models.ContactPointRouting) *models.NotificationSettings {
		return &models.NotificationSettings{ContactPointRouting: &cpr}
	}
	policy := func(p string) *models.NotificationSettings {
		return &models.NotificationSettings{PolicyRouting: &models.PolicyRouting{Policy: p}}
	}
	pairs := []pair{
		{"nil vs set", nil, contactPoint(models.ContactPointRouting{Receiver: "cp-a"})},
		{"nil vs policy", nil, policy("policy-a")},
		{"contact point A vs B", contactPoint(models.ContactPointRouting{Receiver: "cp-a"}), contactPoint(models.ContactPointRouting{Receiver: "cp-b"})},
		{"default vs custom group_by", contactPoint(models.ContactPointRouting{Receiver: "cp-a"}), contactPoint(models.ContactPointRouting{Receiver: "cp-a", GroupBy: []string{"alertname", "cluster"}})},
		{"default vs custom group_wait", contactPoint(models.ContactPointRouting{Receiver: "cp-a"}), contactPoint(models.ContactPointRouting{Receiver: "cp-a", GroupWait: goldenDuration("30s")})},
		{"default vs custom group_interval", contactPoint(models.ContactPointRouting{Receiver: "cp-a"}), contactPoint(models.ContactPointRouting{Receiver: "cp-a", GroupInterval: goldenDuration("5m")})},
		{"default vs custom repeat_interval", contactPoint(models.ContactPointRouting{Receiver: "cp-a"}), contactPoint(models.ContactPointRouting{Receiver: "cp-a", RepeatInterval: goldenDuration("4h")})},
		{"default vs mute time intervals", contactPoint(models.ContactPointRouting{Receiver: "cp-a"}), contactPoint(models.ContactPointRouting{Receiver: "cp-a", MuteTimeIntervals: []string{"t1"}})},
		{"default vs active time intervals", contactPoint(models.ContactPointRouting{Receiver: "cp-a"}), contactPoint(models.ContactPointRouting{Receiver: "cp-a", ActiveTimeIntervals: []string{"t1"}})},
		{"mute vs active time intervals", contactPoint(models.ContactPointRouting{Receiver: "cp-a", MuteTimeIntervals: []string{"t1"}}), contactPoint(models.ContactPointRouting{Receiver: "cp-a", ActiveTimeIntervals: []string{"t1"}})},
		{"policy A vs B", policy("policy-a"), policy("policy-b")},
		{"contact point vs policy", contactPoint(models.ContactPointRouting{Receiver: "cp-a"}), policy("policy-a")},
		{"identical", contactPoint(models.ContactPointRouting{Receiver: "cp-a"}), contactPoint(models.ContactPointRouting{Receiver: "cp-a"})},
	}

	modes := map[string]featuremgmt.FeatureToggles{
		"new simplified routing hash off": featuremgmt.WithFeatures(),
		"new simplified routing hash on":  featuremgmt.WithFeatures(featuremgmt.FlagAlertingUseNewSimplifiedRoutingHashAlgorithm),
	}
	// Pairs that are known not to be equivalent. Fingerprint(nil) always uses the new algorithm, which separates
	// mute from active time intervals, while ToLabels with the toggle off uses the old one, which does not.
	// This is pinned, not fixed: if it is ever fixed this entry must be removed.
	knownDivergent := map[string]map[string]bool{
		"new simplified routing hash off": {"mute vs active time intervals": true},
	}

	for modeName, features := range modes {
		t.Run(modeName, func(t *testing.T) {
			for _, p := range pairs {
				t.Run(p.name, func(t *testing.T) {
					fingerprintsDiffer := p.a.Fingerprint(nil) != p.b.Fingerprint(nil)
					labelsDiffer := !labelsEqual(p.a.ToLabels(features), p.b.ToLabels(features))
					if knownDivergent[modeName][p.name] {
						require.True(t, fingerprintsDiffer)
						require.False(t, labelsDiffer)
						return
					}
					require.Equal(t, fingerprintsDiffer, labelsDiffer,
						"Fingerprint(nil) differs=%v but ToLabels differs=%v", fingerprintsDiffer, labelsDiffer)
				})
			}
		})
	}
}

func labelsEqual(a, b data.Labels) bool {
	return a.String() == b.String()
}
