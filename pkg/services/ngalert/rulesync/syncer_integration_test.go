package rulesync_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana-app-sdk/resource"

	alertingrulesv0alpha1 "github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v0alpha1"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/log"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/ngalert/rulesync"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/apis/alerting/rules/common"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/tests/testsuite"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestMain(m *testing.M) {
	testsuite.Run(m)
}

// TestIntegrationExternalRulerSyncRuleSequences syncs through the embedded API server, so the rules and
// sequences are authorized for the sync worker's own service identity.
func TestIntegrationExternalRulerSyncRuleSequences(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	const group = `
ns:
  - name: group
    interval: 1m
    rules:
      - record: recorded
        expr: vector(1)
      - alert: UsesRecorded
        expr: recorded > %d
`
	var upstream atomic.Value
	ruler := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(upstream.Load().(string)))
	}))
	t.Cleanup(ruler.Close)

	helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
		EnableRecordingRules: true,
		EnableFeatureToggles: []string{featuremgmt.FlagAlertingPrometheusConversionRuleSequences},
	})
	admin := helper.Org1.Admin
	seqClient := common.NewRuleSequenceClient(t, admin)
	alertClient := common.NewAlertRuleClient(t, admin)
	recClient := common.NewRecordingRuleClient(t, admin)
	configClient, err := alertingrulesv0alpha1.NewConfigClientFromGenerator(admin.GetClientRegistry())
	require.NoError(t, err)

	// The datasource proxy looks up the plugin, and Prometheus isn't bundled.
	plugin := &plugins.Plugin{JSONData: plugins.JSONData{ID: datasources.DS_PROMETHEUS, Type: plugins.TypeDataSource}}
	plugin.SetLogger(log.New("ruler-sync-test"))
	require.NoError(t, helper.GetEnv().PluginRegistry.Add(t.Context(), plugin))

	// The background loop polls once a minute at most, so the test runs its syncs itself.
	syncer, ok := helper.GetEnv().Server.HTTPServer.AlertNG.Api.ExternalRulerSync.(*rulesync.ExternalRulerSyncer)
	require.True(t, ok)
	// The first sync seeds the Config singleton.
	syncer.SyncOrg(t.Context(), helper.Org1.OrgID)

	type dsResponse struct {
		Datasource struct {
			UID string `json:"uid"`
		} `json:"datasource"`
	}
	body, err := json.Marshal(map[string]string{"name": "ruler", "type": "prometheus", "access": "proxy", "url": ruler.URL})
	require.NoError(t, err)
	ds := apis.DoRequest(helper, apis.RequestParams{User: admin, Method: http.MethodPost, Path: "/api/datasources", Body: body}, &dsResponse{})
	require.Equal(t, http.StatusOK, ds.Response.StatusCode, string(ds.Body))

	configID := resource.Identifier{Namespace: apis.DefaultNamespace, Name: alertingrulesv0alpha1.ConfigSingletonName}
	cfg, err := configClient.Get(t.Context(), configID)
	require.NoError(t, err)
	cfg.Spec.ExternalRulerSync = &alertingrulesv0alpha1.ConfigV0alpha1SpecExternalRulerSync{
		DatasourceUid: new(ds.Result.Datasource.UID),
	}
	_, err = configClient.Update(t.Context(), cfg, resource.UpdateOptions{})
	require.NoError(t, err)

	sync := func(t *testing.T, rules string) {
		t.Helper()
		upstream.Store(rules)
		syncer.SyncOrg(t.Context(), helper.Org1.OrgID)
		current, err := configClient.Get(t.Context(), configID)
		require.NoError(t, err)
		require.Len(t, current.Status.Conditions, 1)
		cond := current.Status.Conditions[0]
		if cond.Message != nil {
			require.Failf(t, "sync failed", "%s: %s", cond.Reason, *cond.Message)
		}
		require.Equal(t, alertingrulesv0alpha1.ConfigConditionStatusTrue, cond.Status)
	}

	// Create.
	sync(t, fmt.Sprintf(group, 0))
	seqs, err := seqClient.List(t.Context(), v1.ListOptions{})
	require.NoError(t, err)
	require.Len(t, seqs.Items, 1)
	require.Len(t, seqs.Items[0].Spec.RecordingRules, 1)
	require.Len(t, seqs.Items[0].Spec.AlertingRules, 1)
	alertUID := string(seqs.Items[0].Spec.AlertingRules[0].Name)
	created, err := alertClient.Get(t.Context(), alertUID, v1.GetOptions{})
	require.NoError(t, err)

	// Update.
	sync(t, fmt.Sprintf(group, 1))
	updated, err := alertClient.Get(t.Context(), alertUID, v1.GetOptions{})
	require.NoError(t, err)
	require.NotEqual(t, created.Spec, updated.Spec)

	// Prune.
	sync(t, "{}")
	seqs, err = seqClient.List(t.Context(), v1.ListOptions{})
	require.NoError(t, err)
	require.Empty(t, seqs.Items)
	alerts, err := alertClient.List(t.Context(), v1.ListOptions{})
	require.NoError(t, err)
	require.Empty(t, alerts.Items)
	recordings, err := recClient.List(t.Context(), v1.ListOptions{})
	require.NoError(t, err)
	require.Empty(t, recordings.Items)
}
