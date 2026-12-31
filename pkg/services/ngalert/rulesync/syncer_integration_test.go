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

// startRulerSync starts a server with rule sequences enabled that syncs Org1 from a ruler. The returned
// function sets the ruler's rules and syncs them through the embedded API server, so the rules and
// sequences are authorized for the sync worker's own service identity. It fails the test if the sync fails.
func startRulerSync(t *testing.T) (*apis.K8sTestHelper, func(t *testing.T, rules string)) {
	t.Helper()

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

	return helper, func(t *testing.T, rules string) {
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
}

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
	helper, sync := startRulerSync(t)
	seqClient := common.NewRuleSequenceClient(t, helper.Org1.Admin)
	alertClient := common.NewAlertRuleClient(t, helper.Org1.Admin)
	recClient := common.NewRecordingRuleClient(t, helper.Org1.Admin)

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

// TestIntegrationExternalRulerSyncMovedRule moves a rule with a pinned UID out of a group with a sequence.
func TestIntegrationExternalRulerSyncMovedRule(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	const (
		recording = `{record: "%s:recorded", expr: vector(1)}`
		pinned    = `{alert: Pinned, expr: vector(1) > 0, labels: {__grafana_alert_rule_uid__: pinned}}`
	)
	group := func(name string, rules ...string) string {
		s := fmt.Sprintf("  - name: %s\n    interval: 1m\n    rules:\n", name)
		for _, r := range rules {
			s += "      - " + r + "\n"
		}
		return s
	}
	recA, recB := fmt.Sprintf(recording, "a"), fmt.Sprintf(recording, "b")
	before := "ns1:\n" + group("a", recA, pinned)

	for name, tc := range map[string]struct {
		before, after string
		// sequences is how many sequences are left, and members how many of them contain the rule.
		sequences, members int
	}{
		"to a group with a recording rule, and its group is gone": {before, "ns1:\n" + group("b", recB, pinned), 1, 1},
		"to a group without one, and its group is gone":           {before, "ns1:\n" + group("b", pinned), 0, 0},
		"to an earlier group":                                     {before, "ns1:\n" + group("b", recB, pinned) + group("a", recA), 2, 1},
		"to a later group":                                        {before, "ns1:\n" + group("a", recA) + group("b", recB, pinned), 2, 1},
		"to another namespace, and its group is gone":             {before, "ns2:\n" + group("b", recB, pinned), 1, 1},
		"to another namespace":                                    {before, "ns1:\n" + group("a", recA) + "ns2:\n" + group("b", recB, pinned), 2, 1},
	} {
		t.Run(name, func(t *testing.T) {
			helper, sync := startRulerSync(t)
			sync(t, tc.before)
			sync(t, tc.after)

			alert, err := common.NewAlertRuleClient(t, helper.Org1.Admin).Get(t.Context(), "pinned", v1.GetOptions{})
			require.NoError(t, err)
			require.Equal(t, "b", alert.Labels[alertingrulesv0alpha1.GroupLabelKey])

			seqs, err := common.NewRuleSequenceClient(t, helper.Org1.Admin).List(t.Context(), v1.ListOptions{})
			require.NoError(t, err)
			require.Len(t, seqs.Items, tc.sequences)
			members := 0
			for _, seq := range seqs.Items {
				members += len(seq.Spec.AlertingRules)
			}
			require.Equal(t, tc.members, members)
		})
	}
}
