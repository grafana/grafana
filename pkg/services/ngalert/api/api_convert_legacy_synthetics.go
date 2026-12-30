package api

import (
	"maps"
	"slices"

	apimodels "github.com/grafana/grafana/pkg/services/ngalert/api/tooling/definitions"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

const legacySyntheticsOrigin = "plugin/synthetic-monitoring-app-legacy"

// The Synthetics app discovers imported legacy alerts by their origin label.
// Keep recording rules unchanged: their labels can become metric labels.
func stampLegacySyntheticsAlerts(group apimodels.PrometheusRuleGroup) apimodels.PrometheusRuleGroup {
	group.Rules = slices.Clone(group.Rules)
	for i, rule := range group.Rules {
		if rule.Alert == "" || rule.Record != "" {
			continue
		}
		labels := make(map[string]string, len(rule.Labels)+1)
		maps.Copy(labels, rule.Labels)
		labels[models.PluginGrafanaOriginLabel] = legacySyntheticsOrigin
		group.Rules[i].Labels = labels
	}
	return group
}
