package api

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	apimodels "github.com/grafana/grafana/pkg/services/ngalert/api/tooling/definitions"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

func TestConvertLegacySynthetics(t *testing.T) {
	const (
		originKey   = models.PluginGrafanaOriginLabel
		otherOrigin = "plugin/grafana-synthetic-monitoring-app"
		legacyExpr  = `instance_job_severity:probe_success:mean5m{alert_sensitivity="high"} < 80`
	)
	legacyGroup := func() apimodels.PrometheusRuleGroup {
		return apimodels.PrometheusRuleGroup{
			Name: "default",
			Rules: []apimodels.PrometheusRule{
				{Alert: "Renamed probe alert", Expr: legacyExpr, Labels: map[string]string{"team": "sre"}},
				{Alert: "Edited alert with an origin", Expr: legacyExpr, Labels: map[string]string{originKey: otherOrigin, "namespace": "edited"}},
				{Record: "instance_job_severity:probe_success:mean5m", Expr: "avg(probe_success)"},
				{Record: "another_record", Expr: "avg(probe_success)", Labels: map[string]string{originKey: otherOrigin}},
			},
		}
	}

	t.Run("bulk import stamps only alerts in the exact source group and replays without new UIDs", func(t *testing.T) {
		srv, _, store := createConvertPrometheusSrv(t)
		req := createRequestCtx()
		req.Req.Header.Set(datasourceUIDHeader, existingDSUID)

		var uids map[string]string
		for range 2 {
			config := map[string][]apimodels.PrometheusRuleGroup{
				"synthetic_monitoring": {
					legacyGroup(),
					{Name: "new", Rules: []apimodels.PrometheusRule{{Alert: "Modern", Expr: "up == 0", Labels: map[string]string{originKey: otherOrigin}}}},
				},
				"other": {{Name: "default", Rules: []apimodels.PrometheusRule{{Alert: "Unrelated", Expr: "up == 0", Labels: map[string]string{"namespace": "synthetic_monitoring"}}}}},
			}
			resp := srv.RouteConvertPrometheusPostRuleGroups(req, config)
			require.Equal(t, http.StatusAccepted, resp.Status())
			rules, err := store.ListAlertRules(req.Req.Context(), &models.ListAlertRulesQuery{OrgID: req.GetOrgID()})
			require.NoError(t, err)
			require.Len(t, rules, 6)
			currentUIDs := make(map[string]string, len(rules))
			for _, rule := range rules {
				currentUIDs[rule.Title] = rule.UID
				switch rule.Title {
				case "Renamed probe alert":
					require.Equal(t, legacySyntheticsOrigin, rule.Labels[originKey])
					require.Equal(t, "sre", rule.Labels["team"])
				case "Edited alert with an origin":
					require.Equal(t, legacySyntheticsOrigin, rule.Labels[originKey])
					require.Equal(t, "edited", rule.Labels["namespace"])
				case "Modern", "another_record":
					require.Equal(t, otherOrigin, rule.Labels[originKey])
				case "Unrelated", "instance_job_severity:probe_success:mean5m":
					require.NotContains(t, rule.Labels, originKey)
				default:
					t.Fatalf("unexpected rule title: %s", rule.Title)
				}
			}
			if uids != nil {
				require.Equal(t, uids, currentUIDs)
			}
			uids = currentUIDs
		}
	})

	t.Run("single group import uses the same stamp", func(t *testing.T) {
		srv, _, store := createConvertPrometheusSrv(t)
		req := createRequestCtx()
		req.Req.Header.Set(datasourceUIDHeader, existingDSUID)
		resp := srv.RouteConvertPrometheusPostRuleGroup(req, "synthetic_monitoring", legacyGroup())
		require.Equal(t, http.StatusAccepted, resp.Status())
		rules, err := store.ListAlertRules(req.Req.Context(), &models.ListAlertRulesQuery{OrgID: req.GetOrgID()})
		require.NoError(t, err)
		require.Len(t, rules, 4)
		for _, rule := range rules {
			if rule.Record == nil {
				require.Equal(t, legacySyntheticsOrigin, rule.Labels[originKey])
			} else {
				require.NotEqual(t, legacySyntheticsOrigin, rule.Labels[originKey])
			}
		}
	})
}
