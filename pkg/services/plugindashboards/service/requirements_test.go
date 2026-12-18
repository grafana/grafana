package service

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/components/simplejson"
	"github.com/grafana/grafana/pkg/services/plugindashboards"
)

func TestDataSourceRequirements(t *testing.T) {
	const dashboard = `{
		"__inputs": [
			{"name": "DS_AMP", "label": "AMP", "type": "datasource", "pluginId": "grafana-amazonprometheus-datasource", "pluginName": "Amazon Managed Service for Prometheus"},
			{"name": "DS_CW", "label": "CloudWatch", "type": "datasource", "pluginId": "cloudwatch", "pluginName": "CloudWatch"},
			{"name": "VAR_X", "type": "constant", "label": "x", "value": "1"}
		],
		"templating": {"list": [{"type": "datasource", "name": "ignored", "query": "loki"}]}
	}`

	t.Run("returns datasource inputs of other plugins only, ignoring template variables", func(t *testing.T) {
		data, err := simplejson.NewJson([]byte(dashboard))
		require.NoError(t, err)

		require.Equal(t, []plugindashboards.DataSourceRequirement{
			{Name: "DS_CW", Label: "CloudWatch", PluginID: "cloudwatch", PluginName: "CloudWatch"},
		}, dataSourceRequirements(data, "grafana-amazonprometheus-datasource"))
	})

	t.Run("returns nothing for dashboards without inputs", func(t *testing.T) {
		require.Empty(t, dataSourceRequirements(simplejson.New(), "any"))
		require.Empty(t, dataSourceRequirements(nil, "any"))
	})
}
