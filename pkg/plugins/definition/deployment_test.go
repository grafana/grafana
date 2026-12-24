package definition

import (
	"encoding/json"
	"testing"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/stretchr/testify/require"
)

func TestPluginDeploymentWebhooks(t *testing.T) {
	const group = "widgets.ext.grafana.app"
	declared := &app.ManifestData{Group: group, Operator: &app.ManifestOperatorInfo{
		Webhooks: &app.ManifestOperatorWebhookProperties{ValidationPath: "/validate/widgets"},
	}}

	var d PluginDeployment
	require.NoError(t, json.Unmarshal([]byte(`{"definition":{},"host":"https://widgets.example"}`), &d))
	require.Equal(t, OperatorWebhooks{ValidationPath: "/validate/widgets"}, d.WebhooksFor(group, declared),
		"a deployment written before the field falls back to the manifest's operator")
	require.Equal(t, OperatorWebhooks{}, d.WebhooksFor(group, &app.ManifestData{Group: group}))

	d.Webhooks = map[string]OperatorWebhooks{group: {MutationPath: "/mutate/widgets"}}
	raw, err := json.Marshal(d)
	require.NoError(t, err)
	require.Contains(t, string(raw), `"webhooks":{"widgets.ext.grafana.app":{"mutationPath":"/mutate/widgets"}}`)
	var decoded PluginDeployment
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Equal(t, OperatorWebhooks{MutationPath: "/mutate/widgets"}, decoded.WebhooksFor(group, declared),
		"the deployment's paths replace the manifest's")
}
