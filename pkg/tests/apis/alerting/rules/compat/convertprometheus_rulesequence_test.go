package compat

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	prom_model "github.com/prometheus/common/model"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v0alpha1"
	"github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/expr"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder"
	apimodels "github.com/grafana/grafana/pkg/services/ngalert/api/tooling/definitions"
	"github.com/grafana/grafana/pkg/services/ngalert/prom/groupwriter"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/tests/api/alerting"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/apis/alerting/rules/common"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/util/testutil"
)

const disableProvenanceHeader = "X-Disable-Provenance"

// TestIntegrationConvertPrometheusRuleSequence verifies that the conversion API writes its rules with
// their group through the rules API, keeps a rule sequence for each imported group with a recording
// rule, and that both follow re-imports and deletes. The skipped tests describe behaviour that isn't in
// place yet, and say why.
func TestIntegrationConvertPrometheusRuleSequence(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
		EnableRecordingRules: true,
		EnableFeatureToggles: []string{featuremgmt.FlagAlertingPrometheusConversionRuleSequences},
	})
	seqClient := common.NewRuleSequenceClient(t, helper.Org1.Admin)
	recClient := common.NewRecordingRuleClient(t, helper.Org1.Admin)
	alertClient := common.NewAlertRuleClient(t, helper.Org1.Admin)
	legacyClient := alerting.NewAlertingLegacyAPIClient(helper.GetListenerAddress(), "admin", "admin")

	folderUID := "test-folder-sequence"
	common.CreateTestFolder(t, helper, folderUID)
	ds := legacyClient.CreateDatasource(t, "prometheus")
	dsUID := ds.Body.Datasource.UID

	// A group name doesn't have to be a valid label value.
	group := apimodels.PrometheusRuleGroup{
		Name:     "Node Exporter disks",
		Interval: prom_model.Duration(time.Minute),
		Rules: []apimodels.PrometheusRule{
			{Record: "recorded", Expr: "vector(1)"},
			{Alert: "UsesRecorded", Expr: "recorded > 0"},
		},
	}
	seqName := groupwriter.SequenceUID(helper.Org1.OrgID, folderUID, group.Name)

	resp := legacyClient.ConvertPrometheusPostRuleGroup(t, "Test Folder", dsUID, group, nil)
	require.Equal(t, "success", resp.Status)

	seq, err := seqClient.Get(t.Context(), seqName, v1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, folderUID, seq.Annotations[v1beta1.FolderAnnotationKey])
	require.Equal(t, v1beta1.ProvenanceStatusConvertedPrometheus, seq.GetProvenanceStatus())
	require.Len(t, seq.Spec.RecordingRules, 1)
	require.Len(t, seq.Spec.AlertingRules, 1)
	recordingUID := string(seq.Spec.RecordingRules[0].Name)

	recorded, err := recClient.Get(t.Context(), recordingUID, v1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, group.Name, recorded.Labels[v1beta1.GroupLabelKey])

	t.Run("an identical re-import writes nothing", func(t *testing.T) {
		resp := legacyClient.ConvertPrometheusPostRuleGroup(t, "Test Folder", dsUID, group, nil)
		require.Equal(t, "success", resp.Status)

		again, err := recClient.Get(t.Context(), recordingUID, v1.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, recorded.ResourceVersion, again.ResourceVersion)
	})

	t.Run("the version message is stored in the rule's history", func(t *testing.T) {
		changed := group
		changed.Interval = prom_model.Duration(2 * time.Minute)
		resp := legacyClient.ConvertPrometheusPostRuleGroup(t, "Test Folder", dsUID, changed, map[string]string{"X-Grafana-Alerting-Version-Message": "slower"})
		require.Equal(t, "success", resp.Status)

		history, err := recClient.List(t.Context(), v1.ListOptions{
			LabelSelector: utils.LabelKeyGetHistory + "=true",
			FieldSelector: "metadata.name=" + recordingUID,
		})
		require.NoError(t, err)
		messages := make([]string, 0, len(history.Items))
		for _, item := range history.Items {
			messages = append(messages, item.Annotations[utils.AnnoKeyMessage])
		}
		require.Contains(t, messages, "slower")
	})

	t.Run("a member cannot be deleted through the rules API", func(t *testing.T) {
		// The membership that admission checks is updated asynchronously after the import. A dry run
		// keeps an attempt made before the update from deleting the rule.
		require.Eventually(t, func() bool {
			return v1beta1.IsRuleSequenceMemberError(recClient.Delete(t.Context(), recordingUID, v1.DeleteOptions{DryRun: []string{v1.DryRunAll}}))
		}, 10*time.Second, 100*time.Millisecond)
	})

	t.Run("a re-import that drops a rule removes it from the sequence", func(t *testing.T) {
		withoutAlert := group
		withoutAlert.Rules = group.Rules[:1]
		resp := legacyClient.ConvertPrometheusPostRuleGroup(t, "Test Folder", dsUID, withoutAlert, nil)
		require.Equal(t, "success", resp.Status)

		seq, err := seqClient.Get(t.Context(), seqName, v1.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, recordingUID, string(seq.Spec.RecordingRules[0].Name))
		require.Empty(t, seq.Spec.AlertingRules)
	})

	t.Run("a group without recording rules keeps its interval", func(t *testing.T) {
		alertsOnly := apimodels.PrometheusRuleGroup{
			Name:     "alerts-only",
			Interval: prom_model.Duration(5 * time.Minute),
			Rules:    []apimodels.PrometheusRule{{Alert: "Up", Expr: "up == 0"}},
		}
		resp := legacyClient.ConvertPrometheusPostRuleGroup(t, "Test Folder", dsUID, alertsOnly, nil)
		require.Equal(t, "success", resp.Status)

		rules := groupRules(t, alertClient, alertsOnly.Name)
		require.Len(t, rules, 1)
		require.Equal(t, "5m", string(rules[0].Spec.Trigger.Interval))
		_, err := seqClient.Get(t.Context(), groupwriter.SequenceUID(helper.Org1.OrgID, folderUID, alertsOnly.Name), v1.GetOptions{})
		require.True(t, apierrors.IsNotFound(err))
	})

	t.Run("a rule with an explicit UID moves between groups", func(t *testing.T) {
		pinned := apimodels.PrometheusRule{Alert: "Pinned", Expr: "up == 0", Labels: map[string]string{"__grafana_alert_rule_uid__": "pinned-rule"}}
		for _, name := range []string{"pinned-a", "pinned-b"} {
			resp := legacyClient.ConvertPrometheusPostRuleGroup(t, "Test Folder", dsUID, apimodels.PrometheusRuleGroup{Name: name, Rules: []apimodels.PrometheusRule{pinned}}, nil)
			require.Equal(t, "success", resp.Status)
		}

		moved, err := alertClient.Get(t.Context(), "pinned-rule", v1.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, "pinned-b", moved.Labels[v1beta1.GroupLabelKey])
	})

	t.Run("deleting the group deletes the sequence", func(t *testing.T) {
		legacyClient.ConvertPrometheusDeleteRuleGroup(t, "Test Folder", group.Name, nil)

		// The rules app removes the sequence's finalizer once it has processed the deletion.
		require.Eventually(t, func() bool {
			_, err := seqClient.Get(t.Context(), seqName, v1.GetOptions{})
			return apierrors.IsNotFound(err)
		}, 10*time.Second, 100*time.Millisecond)
		_, err := recClient.Get(t.Context(), recordingUID, v1.GetOptions{})
		require.True(t, apierrors.IsNotFound(err))
	})

	// A user who can write the folder's rules but not delete them.
	helper.CreateUser("folder-writer", apis.Org1, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
		{
			Actions: []string{
				accesscontrol.ActionAlertingRuleRead,
				accesscontrol.ActionAlertingRuleCreate,
				accesscontrol.ActionAlertingRuleUpdate,
				accesscontrol.ActionAlertingProvisioningSetStatus,
				folder.ActionFoldersRead,
			},
			Resource:          folder.ScopeFoldersRoot,
			ResourceAttribute: "uid",
			ResourceID:        folderUID,
		},
		{Actions: []string{"datasources:query", "datasources:read"}, Resource: "datasources", ResourceAttribute: "uid", ResourceID: "*"},
	})
	folderWriter := alerting.NewAlertingLegacyAPIClient(helper.GetListenerAddress(), "folder-writer", "folder-writer")

	recordAndAlert := func(name string) apimodels.PrometheusRuleGroup {
		return apimodels.PrometheusRuleGroup{
			Name:     name,
			Interval: prom_model.Duration(time.Minute),
			Rules: []apimodels.PrometheusRule{
				{Record: "recorded", Expr: "vector(1)"},
				{Alert: "UsesRecorded", Expr: "recorded > 0"},
			},
		}
	}
	importGroup := func(t *testing.T, client alerting.LegacyApiClient, group apimodels.PrometheusRuleGroup, headers map[string]string) int {
		t.Helper()
		_, status, body := client.RawConvertPrometheusPostRuleGroup(t, "Test Folder", dsUID, group, headers)
		t.Logf("import of group %q: %d %s", group.Name, status, body)
		return status
	}
	sequenceOf := func(t *testing.T, group string) *v0alpha1.RuleSequence {
		t.Helper()
		seq, err := seqClient.Get(t.Context(), groupwriter.SequenceUID(helper.Org1.OrgID, folderUID, group), v1.GetOptions{})
		require.NoError(t, err)
		return seq
	}
	alertsIn := func(t *testing.T, group string) []v0alpha1.AlertRule {
		t.Helper()
		return groupRules(t, alertClient, group)
	}
	recordingIn := func(t *testing.T, group string) []v0alpha1.RecordingRule {
		t.Helper()
		list, err := recClient.List(t.Context(), v1.ListOptions{})
		require.NoError(t, err)
		var result []v0alpha1.RecordingRule
		for _, r := range list.Items {
			if r.Labels[v1beta1.GroupLabelKey] == group {
				result = append(result, r)
			}
		}
		return result
	}
	// fromRulerAPI reads the group the way the UI does, with its queries moved to server-side
	// expressions, because the test server has no Prometheus plugin to validate them against.
	fromRulerAPI := func(t *testing.T, group string) apimodels.PostableRuleGroupConfig {
		t.Helper()
		got, status := legacyClient.GetRulesGroup(t, folderUID, group)
		require.Equal(t, http.StatusAccepted, status)
		postable := alerting.ConvertGettableRuleGroupToPostable(got.GettableRuleGroupConfig)
		for _, r := range postable.Rules {
			rule := r.GrafanaManagedAlert
			rule.Data = []apimodels.AlertQuery{{
				RefID:             "A",
				RelativeTimeRange: apimodels.RelativeTimeRange{From: apimodels.Duration(10 * time.Minute)},
				DatasourceUID:     expr.DatasourceUID,
				Model:             json.RawMessage(`{"type": "math", "expression": "1"}`),
			}}
			if rule.Record != nil {
				rule.Record.From = "A"
				rule.Record.TargetDatasourceUID = ""
			} else {
				rule.Condition = "A"
			}
		}
		return postable
	}
	// requireInSync checks that the group's sequence holds every rule in the group, at the rules' interval.
	requireInSync := func(t *testing.T, group string) {
		t.Helper()
		seq := sequenceOf(t, group)
		members := map[string]bool{}
		for _, ref := range append(seq.Spec.RecordingRules, seq.Spec.AlertingRules...) {
			members[string(ref.Name)] = true
		}
		for _, r := range alertsIn(t, group) {
			require.True(t, members[r.Name], "alert rule %q is in group %q but not in its sequence", r.Name, group)
			require.Equal(t, string(seq.Spec.Trigger.Interval), string(r.Spec.Trigger.Interval), "alert rule %q", r.Name)
		}
		for _, r := range recordingIn(t, group) {
			require.True(t, members[r.Name], "recording rule %q is in group %q but not in its sequence", r.Name, group)
			require.Equal(t, string(seq.Spec.Trigger.Interval), string(r.Spec.Trigger.Interval), "recording rule %q", r.Name)
		}
	}

	t.Run("an import that fails validation writes nothing", func(t *testing.T) {
		group := recordAndAlert("invalid-import")
		group.Rules = append(group.Rules, apimodels.PrometheusRule{Alert: "Dropped", Expr: "up == 0"})
		require.Equal(t, http.StatusAccepted, importGroup(t, legacyClient, group, nil))
		before := map[string]string{}
		for _, r := range alertsIn(t, group.Name) {
			before[r.Name] = r.ResourceVersion
		}
		require.Len(t, before, 2)

		// The re-import drops an alert rule and changes the other, but the receiver doesn't exist, so the
		// changed rule fails validation.
		changed := group
		changed.Rules = []apimodels.PrometheusRule{group.Rules[0], {Alert: "UsesRecorded", Expr: "recorded > 1"}}
		status := importGroup(t, legacyClient, changed, map[string]string{"X-Grafana-Alerting-Notification-Settings": `{"receiver":"does-not-exist"}`})
		require.GreaterOrEqual(t, status, http.StatusBadRequest)

		after := map[string]string{}
		for _, r := range alertsIn(t, group.Name) {
			after[r.Name] = r.ResourceVersion
		}
		require.Equal(t, before, after, "the alert rules are unchanged, including the dropped one")
		require.Len(t, sequenceOf(t, group.Name).Spec.AlertingRules, 2)
	})

	t.Run("a user who can't write all rules can pause and unpause imported rules", func(t *testing.T) {
		group := apimodels.PrometheusRuleGroup{Name: "pause", Rules: []apimodels.PrometheusRule{{Alert: "Pause", Expr: "up == 0"}}}
		require.Equal(t, http.StatusAccepted, importGroup(t, folderWriter, group, nil))

		for _, paused := range []bool{true, false} {
			headers := map[string]string{"X-Grafana-Alerting-Alert-Rules-Paused": "false"}
			if paused {
				headers["X-Grafana-Alerting-Alert-Rules-Paused"] = "true"
			}
			require.Equal(t, http.StatusAccepted, importGroup(t, folderWriter, group, headers))
			rules := alertsIn(t, group.Name)
			require.Len(t, rules, 1)
			require.Equal(t, paused, rules[0].Spec.Paused != nil && *rules[0].Spec.Paused)
		}
	})

	t.Run("a user who can't delete rules can import a group without recording rules", func(t *testing.T) {
		// A group without recording rules has no sequence, and the import deletes any it had.
		group := apimodels.PrometheusRuleGroup{Name: "no-delete", Rules: []apimodels.PrometheusRule{{Alert: "A", Expr: "up == 0"}}}
		require.Equal(t, http.StatusAccepted, importGroup(t, folderWriter, group, nil))
		require.Len(t, alertsIn(t, group.Name), 1)
	})

	t.Run("a rule with an explicit UID moves between groups that both have a sequence", func(t *testing.T) {
		pinned := apimodels.PrometheusRule{Record: "pinned", Expr: "vector(1)", Labels: map[string]string{"__grafana_alert_rule_uid__": "pinned-recording"}}
		other := apimodels.PrometheusRule{Record: "other", Expr: "vector(2)"}
		source := apimodels.PrometheusRuleGroup{Name: "move-source", Rules: []apimodels.PrometheusRule{pinned, other}}
		destination := apimodels.PrometheusRuleGroup{Name: "move-destination", Rules: []apimodels.PrometheusRule{pinned, other}}
		require.Equal(t, http.StatusAccepted, importGroup(t, legacyClient, source, nil))

		// Importing the destination first fails while the source's sequence still holds the rule. Once
		// the source no longer has it, the destination imports.
		_ = importGroup(t, legacyClient, destination, nil)
		source.Rules = []apimodels.PrometheusRule{other}
		require.Equal(t, http.StatusAccepted, importGroup(t, legacyClient, source, nil))
		require.Equal(t, http.StatusAccepted, importGroup(t, legacyClient, destination, nil))

		moved, err := recClient.Get(t.Context(), "pinned-recording", v1.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, destination.Name, moved.Labels[v1beta1.GroupLabelKey])
		requireInSync(t, destination.Name)
		requireInSync(t, source.Name)
	})

	t.Run("a sequence whose rules were deleted outside the rules API can be deleted", func(t *testing.T) {
		group := recordAndAlert("deleted-members")
		require.Equal(t, http.StatusAccepted, importGroup(t, legacyClient, group, map[string]string{disableProvenanceHeader: "true"}))
		seq := sequenceOf(t, group.Name)

		// The ruler API doesn't check sequence membership.
		status, body := legacyClient.DeleteRulesGroup(t, folderUID, group.Name, true)
		require.Equalf(t, http.StatusAccepted, status, body)

		require.NoError(t, seqClient.Delete(t.Context(), seq.Name, v1.DeleteOptions{}))
		require.Eventually(t, func() bool {
			_, err := seqClient.Get(t.Context(), seq.Name, v1.GetOptions{})
			return apierrors.IsNotFound(err)
		}, 10*time.Second, 100*time.Millisecond)
	})

	t.Run("a managed group can be imported again as editable", func(t *testing.T) {
		t.Skip("The rules API rejects resetting a rule's manager to none, which provisioning allows. That is being fixed separately.")

		group := recordAndAlert("managed-to-editable")
		require.Equal(t, http.StatusAccepted, importGroup(t, legacyClient, group, nil))
		require.Equal(t, http.StatusAccepted, importGroup(t, legacyClient, group, map[string]string{disableProvenanceHeader: "true"}))
		for _, r := range alertsIn(t, group.Name) {
			require.Empty(t, r.GetProvenanceStatus())
		}
	})

	t.Run("an interval change to an editable group in the ruler API is kept in its sequence", func(t *testing.T) {
		t.Skip("The ruler API changes the rules' interval but not the sequence's, and the scheduler evaluates sequence members at the sequence's interval.")

		group := recordAndAlert("editable-interval")
		require.Equal(t, http.StatusAccepted, importGroup(t, legacyClient, group, map[string]string{disableProvenanceHeader: "true"}))

		postable := fromRulerAPI(t, group.Name)
		postable.Interval = prom_model.Duration(5 * time.Minute)
		legacyClient.PostRulesGroup(t, folderUID, &postable, false)

		requireInSync(t, group.Name)
	})

	t.Run("a rule added to an editable group in the ruler API joins its sequence", func(t *testing.T) {
		t.Skip("The ruler API doesn't add a rule to its group's sequence, so the rule isn't evaluated in order with the group.")

		group := recordAndAlert("editable-added-rule")
		require.Equal(t, http.StatusAccepted, importGroup(t, legacyClient, group, map[string]string{disableProvenanceHeader: "true"}))

		postable := fromRulerAPI(t, group.Name)
		added := postable.Rules[len(postable.Rules)-1]
		added.GrafanaManagedAlert = new(*added.GrafanaManagedAlert)
		added.GrafanaManagedAlert.UID = ""
		added.GrafanaManagedAlert.Title = "Added in the ruler API"
		added.GrafanaManagedAlert.Metadata = nil
		postable.Rules = append(postable.Rules, added)
		legacyClient.PostRulesGroup(t, folderUID, &postable, false)

		requireInSync(t, group.Name)
	})

	t.Run("an interval change to a sequence member in the rules API is kept in its sequence", func(t *testing.T) {
		t.Skip("The rules API keeps a grouped rule's stored interval on update, so the change doesn't apply yet. It will once grouped rules can keep their own interval.")

		group := recordAndAlert("rules-api-interval")
		require.Equal(t, http.StatusAccepted, importGroup(t, legacyClient, group, map[string]string{disableProvenanceHeader: "true"}))

		rules := alertsIn(t, group.Name)
		require.Len(t, rules, 1)
		rule := rules[0]
		rule.Spec.Trigger.Interval = v0alpha1.AlertRulePromDuration("5m")
		// The change can be rejected, but if it's accepted the rule and its sequence have to agree on it.
		if _, err := alertClient.Update(t.Context(), &rule, v1.UpdateOptions{}); err == nil {
			require.Equal(t, "5m", string(alertsIn(t, group.Name)[0].Spec.Trigger.Interval))
			requireInSync(t, group.Name)
		}
	})

	t.Run("deleting the namespace deletes its converted rules", func(t *testing.T) {
		legacyClient.ConvertPrometheusDeleteNamespace(t, "Test Folder", nil)
		require.Empty(t, groupRules(t, alertClient, "alerts-only"))
		require.Empty(t, groupRules(t, alertClient, "pinned-b"))
	})
}

func groupRules(t *testing.T, client *apis.TypedClient[v0alpha1.AlertRule, v0alpha1.AlertRuleList], group string) []v0alpha1.AlertRule {
	t.Helper()
	list, err := client.List(t.Context(), v1.ListOptions{})
	require.NoError(t, err)
	var result []v0alpha1.AlertRule
	for _, r := range list.Items {
		if r.Labels[v1beta1.GroupLabelKey] == group {
			result = append(result, r)
		}
	}
	return result
}
