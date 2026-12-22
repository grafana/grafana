package rule

import (
	"maps"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

func testQueries() []models.AlertQuery {
	return []models.AlertQuery{
		{
			RefID:             "A",
			DatasourceUID:     "test-ds",
			RelativeTimeRange: models.RelativeTimeRange{From: models.Duration(600 * time.Second)},
			Model:             []byte(`{"refId":"A","expr":"up"}`),
		},
		{
			RefID:         "B",
			DatasourceUID: "__expr__",
			Model:         []byte(`{"refId":"B","type":"math","expression":"$A > 0"}`),
		},
	}
}

func testAlertRule() *models.AlertRule {
	dashboardUID := "test-dashboard"
	panelID := int64(7)
	missing := int64(3)
	return &models.AlertRule{
		ID:                          42,
		GUID:                        "test-guid",
		OrgID:                       1,
		Title:                       "test alert",
		Condition:                   "B",
		Data:                        testQueries(),
		Updated:                     time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		IntervalSeconds:             60,
		Version:                     3,
		UID:                         "test-uid",
		NamespaceUID:                "test-folder",
		DashboardUID:                &dashboardUID,
		PanelID:                     &panelID,
		RuleGroup:                   "test-group",
		RuleGroupIndex:              1,
		NoDataState:                 models.NoData,
		ExecErrState:                models.AlertingErrState,
		For:                         5 * time.Minute,
		KeepFiringFor:               time.Minute,
		Annotations:                 map[string]string{"summary": "test"},
		Labels:                      map[string]string{"severity": "critical"},
		MissingSeriesEvalsToResolve: &missing,
	}
}

func testRecordingRule() *models.AlertRule {
	r := testAlertRule()
	r.UID = "test-recording-uid"
	r.Condition = "A"
	r.Data = testQueries()[:1]
	r.Record = &models.Record{Metric: "test_metric", From: "A", TargetDatasourceUID: "test-target-ds"}
	return r
}

func decodeSingle(t *testing.T, r *models.AlertRule) *Rule {
	t.Helper()
	out := Decode([]*models.AlertRule{r}, map[models.FolderKey]string{r.GetFolderKey(): "Test Folder"}, nil, DecodeOptions{})
	require.Len(t, out, 1)
	return out[0]
}

func TestDecodeAlertingRule(t *testing.T) {
	src := testAlertRule()
	r := decodeSingle(t, src)

	assert.Equal(t, models.AlertRuleKey{OrgID: 1, UID: "test-uid"}, r.Key())
	assert.Equal(t, int64(3), r.Version())
	assert.Equal(t, "test alert", r.Title())
	assert.Equal(t, "test-folder", r.FolderUID())
	assert.Equal(t, "Test Folder", r.FolderTitle())
	assert.Equal(t, int64(42), r.LegacyID())
	assert.Equal(t, KindAlerting, r.Kind())
	assert.False(t, r.Paused())
	assert.Equal(t, time.Minute, r.Interval())
	assert.Nil(t, r.Sequence())
	assert.Equal(t, "B", r.Condition())
	assert.Equal(t, testQueries(), r.Queries())
	assert.Equal(t, map[string]string{"severity": "critical"}, r.Labels())
	assert.Equal(t, map[string]string{"summary": "test"}, r.Annotations())
	assert.Nil(t, r.RoutingLabels())
	assert.Nil(t, r.Recording())
	missing := int64(3)
	assert.Equal(t, &AlertingSpec{
		For:                         5 * time.Minute,
		KeepFiringFor:               time.Minute,
		NoDataState:                 NoDataNoData,
		ExecErrState:                ExecErrAlerting,
		MissingSeriesEvalsToResolve: &missing,
	}, r.Alerting())
	dashboardUID := "test-dashboard"
	panelID := int64(7)
	assert.Equal(t, Display{Group: "test-group", GroupIndex: 1, DashboardUID: &dashboardUID, PanelID: &panelID}, r.Display())
	assert.Equal(t, EditorFlags{}, r.Editor())
	assert.Equal(t, EvalUnitKey{OrgID: 1, Kind: UnitAlertRule, ID: "test-uid"}, r.EvalUnit())
}

func TestDecodeRecordingRule(t *testing.T) {
	r := decodeSingle(t, testRecordingRule())
	assert.Equal(t, KindRecording, r.Kind())
	assert.Nil(t, r.Alerting())
	assert.Equal(t, &RecordingSpec{Metric: "test_metric", From: "A", TargetDatasourceUID: "test-target-ds"}, r.Recording())
	assert.Equal(t, EvalUnitKey{OrgID: 1, Kind: UnitRecordingRule, ID: "test-recording-uid"}, r.EvalUnit())
}

func TestEvalUnitSeparatesKindsSharingAUID(t *testing.T) {
	alerting := testAlertRule()
	recording := testRecordingRule()
	recording.UID = alerting.UID
	a := decodeSingle(t, alerting)
	r := decodeSingle(t, recording)
	assert.Equal(t, "1/alertrule/test-uid", a.EvalUnit().String())
	assert.Equal(t, "1/recordingrule/test-uid", r.EvalUnit().String())
}

func TestRuleKeyMatchesModel(t *testing.T) {
	for _, src := range []*models.AlertRule{testAlertRule(), testRecordingRule()} {
		assert.Equal(t, src.GetRuleKey(), decodeSingle(t, src).RuleKey())
	}
}

func TestDecodeEditorFlagsAndImported(t *testing.T) {
	src := testAlertRule()
	src.Metadata.EditorSettings = models.EditorSettings{SimplifiedQueryAndExpressionsSection: true, SimplifiedNotificationsSection: true}
	src.Labels[models.ConvertedPrometheusRuleLabel] = "true"
	r := decodeSingle(t, src)
	assert.Equal(t, EditorFlags{SimplifiedQueryAndExpressions: true, SimplifiedNotifications: true}, r.Editor())
	assert.True(t, r.Display().ImportedPrometheus)
}

func TestDecodeRoutingLabels(t *testing.T) {
	features := featuremgmt.WithFeatures()
	for name, settings := range map[string]*models.NotificationSettings{
		"contact point": {ContactPointRouting: &models.ContactPointRouting{Receiver: "receiver", GroupBy: []string{"alertname", "grafana_folder", "team"}}},
		"policy":        {PolicyRouting: &models.PolicyRouting{Policy: "policy"}},
		"empty":         {},
	} {
		t.Run(name, func(t *testing.T) {
			src := testAlertRule()
			src.NotificationSettings = settings
			r := Decode([]*models.AlertRule{src}, nil, nil, DecodeOptions{Features: features})[0]
			assert.Equal(t, map[string]string(settings.ToLabels(features)), r.RoutingLabels())
			assert.NotNil(t, r.RoutingLabels(), "a rule with notification settings has non-nil routing labels")
		})
	}
}

func TestDecodeNotificationSettingsFingerprint(t *testing.T) {
	t.Run("no settings", func(t *testing.T) {
		_, ok := decodeSingle(t, testAlertRule()).NotificationSettingsFingerprint()
		assert.False(t, ok)
	})
	mute := &models.NotificationSettings{ContactPointRouting: &models.ContactPointRouting{Receiver: "receiver", MuteTimeIntervals: []string{"t1"}}}
	active := &models.NotificationSettings{ContactPointRouting: &models.ContactPointRouting{Receiver: "receiver", ActiveTimeIntervals: []string{"t1"}}}
	for name, settings := range map[string]*models.NotificationSettings{
		"mute":   mute,
		"active": active,
		"policy": {PolicyRouting: &models.PolicyRouting{Policy: "policy"}},
		"empty":  {},
	} {
		t.Run(name, func(t *testing.T) {
			src := testAlertRule()
			src.NotificationSettings = settings
			// The toggle is off, so the routing labels of mute and active are the same: the fingerprint must not follow it.
			fp, ok := Decode([]*models.AlertRule{src}, nil, nil, DecodeOptions{Features: featuremgmt.WithFeatures()})[0].NotificationSettingsFingerprint()
			assert.True(t, ok)
			assert.Equal(t, uint64(settings.Fingerprint(nil)), fp)
		})
	}
	assert.NotEqual(t, mute.Fingerprint(nil), active.Fingerprint(nil))
}

func TestGetEvalConditionMatchesModel(t *testing.T) {
	withOrigin := func(labels map[string]string) *models.AlertRule {
		r := testAlertRule()
		maps.Copy(r.Labels, labels)
		return r
	}
	for name, src := range map[string]*models.AlertRule{
		"alerting":  testAlertRule(),
		"recording": testRecordingRule(),
		"origin with uid": withOrigin(map[string]string{
			models.PluginGrafanaOriginLabel: "plugin/app", models.PluginGrafanaOriginUIDLabel: "uid-1",
		}),
		"origin without uid": withOrigin(map[string]string{models.PluginGrafanaOriginLabel: "plugin/app"}),
		"slo origin": withOrigin(map[string]string{
			models.PluginGrafanaOriginLabel: models.PluginGrafanaSLOOrigin, models.PluginGrafanaSLOUUIDLabel: "slo-1",
		}),
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, src.GetEvalCondition(), decodeSingle(t, src).GetEvalCondition().ToModel())
			assert.Equal(t,
				src.GetEvalCondition().WithSource("scheduler").WithFolder("folder"),
				decodeSingle(t, src).GetEvalCondition().WithSource("scheduler").WithFolder("folder").ToModel(),
			)
		})
	}
}

func TestConditionWithMetadataCopies(t *testing.T) {
	c := decodeSingle(t, testAlertRule()).GetEvalCondition()
	before := maps.Clone(c.Metadata)

	withBoth := c.WithSource("scheduler").WithFolder("folder")

	assert.Equal(t, before, c.Metadata)
	assert.Equal(t, "scheduler", withBoth.Metadata["Source"])
	assert.Equal(t, "folder", withBoth.Metadata["Folder"])
}

func TestRuleIsImmutable(t *testing.T) {
	src := testAlertRule()
	src.NotificationSettings = &models.NotificationSettings{PolicyRouting: &models.PolicyRouting{Policy: "policy"}}
	r := Decode([]*models.AlertRule{src}, nil, []models.SchedulableRuleSequence{{UID: "seq", IntervalSeconds: 120, AlertRuleRefs: []string{src.UID}}}, DecodeOptions{})[0]
	snapshot := *r

	t.Run("Decode does not change its input", func(t *testing.T) {
		assert.Equal(t, "test-group", src.RuleGroup)
		assert.Equal(t, 1, src.RuleGroupIndex)
		assert.Equal(t, int64(60), src.IntervalSeconds)
	})

	t.Run("changing the source after Decode", func(t *testing.T) {
		src.Labels["severity"] = "changed"
		src.Annotations["summary"] = "changed"
		src.Data[0].Model[0] = 'X'
		*src.DashboardUID = "changed"
		*src.PanelID = 99
		*src.MissingSeriesEvalsToResolve = 99
		assert.Equal(t, snapshot, *r)
	})

	t.Run("changing returned values", func(t *testing.T) {
		r.Labels()["severity"] = "changed"
		r.Annotations()["summary"] = "changed"
		r.RoutingLabels()["__grafana_managed_route__"] = "changed"
		q := r.Queries()
		q[0].Model[0] = 'X'
		q[0].RefID = "changed"
		r.Sequence().ID = "changed"
		*r.Alerting().MissingSeriesEvalsToResolve = 99
		r.Alerting().For = 0
		r.Recording() // nil for an alerting rule
		d := r.Display()
		*d.DashboardUID = "changed"
		*d.PanelID = 99
		c := r.GetEvalCondition()
		c.Queries[0].Model[0] = 'X'
		assert.Equal(t, snapshot, *r)
	})
}
