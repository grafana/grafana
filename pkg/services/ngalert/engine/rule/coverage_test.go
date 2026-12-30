package rule

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

// fieldUse classifies one storage field. Exactly one of change and ignored is set.
type fieldUse struct {
	// change modifies the field so that the decoded rule must differ.
	change func(*models.AlertRule)
	// ignored says why the engine does not need the field.
	ignored string
}

// TestDecodeCoversEveryAlertRuleField fails when a field is added to models.AlertRule (or its metadata)
// without deciding whether the engine needs it. A decoded field must change the decoded rule.
func TestDecodeCoversEveryAlertRuleField(t *testing.T) {
	ruleFields := map[string]fieldUse{
		"ID":              {change: func(r *models.AlertRule) { r.ID++ }},
		"GUID":            {ignored: "identity across orgs; the engine keys rules by org and UID"},
		"OrgID":           {change: func(r *models.AlertRule) { r.OrgID++ }},
		"Title":           {change: func(r *models.AlertRule) { r.Title = "changed" }},
		"Condition":       {change: func(r *models.AlertRule) { r.Condition = "A" }},
		"Data":            {change: func(r *models.AlertRule) { r.Data = r.Data[:1] }},
		"Updated":         {ignored: "audit metadata"},
		"UpdatedBy":       {ignored: "audit metadata"},
		"IntervalSeconds": {change: func(r *models.AlertRule) { r.IntervalSeconds = 120 }},
		"Version":         {change: func(r *models.AlertRule) { r.Version++ }},
		"UID":             {change: func(r *models.AlertRule) { r.UID = "changed" }},
		"NamespaceUID":    {change: func(r *models.AlertRule) { r.NamespaceUID = "changed" }},
		"FolderFullpath":  {ignored: "the folder title comes from the folders argument of Decode"},
		"DashboardUID":    {change: func(r *models.AlertRule) { v := "changed"; r.DashboardUID = &v }},
		"PanelID":         {change: func(r *models.AlertRule) { v := int64(99); r.PanelID = &v }},
		"RuleGroup":       {change: func(r *models.AlertRule) { r.RuleGroup = "changed" }},
		"RuleGroupIndex":  {change: func(r *models.AlertRule) { r.RuleGroupIndex = 5 }},
		"Record": {change: func(r *models.AlertRule) {
			r.Record = &models.Record{Metric: "m", From: "A", TargetDatasourceUID: "ds"}
		}},
		"NoDataState":   {change: func(r *models.AlertRule) { r.NoDataState = models.OK }},
		"ExecErrState":  {change: func(r *models.AlertRule) { r.ExecErrState = models.OkErrState }},
		"For":           {change: func(r *models.AlertRule) { r.For = time.Hour }},
		"KeepFiringFor": {change: func(r *models.AlertRule) { r.KeepFiringFor = time.Hour }},
		"Annotations":   {change: func(r *models.AlertRule) { r.Annotations = map[string]string{"a": "b"} }},
		"Labels":        {change: func(r *models.AlertRule) { r.Labels = map[string]string{"a": "b"} }},
		"IsPaused":      {change: func(r *models.AlertRule) { r.IsPaused = true }},
		"NotificationSettings": {change: func(r *models.AlertRule) {
			r.NotificationSettings = &models.NotificationSettings{PolicyRouting: &models.PolicyRouting{Policy: "p"}}
		}},
		"Metadata": {ignored: "covered field by field below"},
		"MissingSeriesEvalsToResolve": {change: func(r *models.AlertRule) {
			v := int64(10)
			r.MissingSeriesEvalsToResolve = &v
		}},
		"K8sStatus": {ignored: "app-platform status, opaque to the engine"},
	}
	metadataFields := map[string]fieldUse{
		"EditorSettings": {change: func(r *models.AlertRule) {
			r.Metadata.EditorSettings.SimplifiedNotificationsSection = true
		}},
		"PrometheusStyleRule": {change: func(r *models.AlertRule) {
			r.Metadata.PrometheusStyleRule = &models.PrometheusStyleRule{OriginalRuleDefinition: "alert: x"}
		}},
	}

	check := func(t *testing.T, typ reflect.Type, uses map[string]fieldUse) {
		var fields []string
		for f := range typ.Fields() {
			fields = append(fields, f.Name)
		}
		classified := make([]string, 0, len(uses))
		for name, use := range uses {
			classified = append(classified, name)
			require.Truef(t, (use.change == nil) != (use.ignored == ""), "field %s must be either decoded or ignored", name)
		}
		slices.Sort(fields)
		slices.Sort(classified)
		require.Equalf(t, fields, classified, "classify every field of %s", typ)

		decode := func(r *models.AlertRule) *Rule {
			return Decode([]*models.AlertRule{r}, nil, nil, DecodeOptions{Features: featuremgmt.WithFeatures()})[0]
		}
		base := decode(testAlertRule())
		for name, use := range uses {
			if use.change == nil {
				continue
			}
			t.Run(name, func(t *testing.T) {
				src := testAlertRule()
				use.change(src)
				assert.NotEqual(t, *base, *decode(src), "changing %s must change the decoded rule", name)
			})
		}
	}

	t.Run("AlertRule", func(t *testing.T) { check(t, reflect.TypeFor[models.AlertRule](), ruleFields) })
	t.Run("AlertRuleMetadata", func(t *testing.T) { check(t, reflect.TypeFor[models.AlertRuleMetadata](), metadataFields) })
}
