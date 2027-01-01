package compat

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v0alpha1"
	"github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v1beta1"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder"
	apimodels "github.com/grafana/grafana/pkg/services/ngalert/api/tooling/definitions"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/tests/api/alerting"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/apis/alerting/rules/common"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/util/testutil"
)

// permissionOp is an operation of the conversion API, run by the user under test on a group that the
// admin imported first, unless it is a create.
type permissionOp string

const (
	opCreate      permissionOp = "create"
	opIdentical   permissionOp = "identical re-import"
	opUpdate      permissionOp = "re-import that changes a rule"
	opDropRule    permissionOp = "re-import that drops a rule"
	opPause       permissionOp = "re-import that pauses the rules"
	opDeleteGroup permissionOp = "delete group"
)

var permissionOps = []permissionOp{opCreate, opIdentical, opUpdate, opDropRule, opPause, opDeleteGroup}

// statuses is the expected status of an operation when groups are written through the provisioning
// service and when they are written through the rules API.
type statuses struct{ provisioning, rulesAPI int }

func same(status int) statuses { return statuses{status, status} }

// TestIntegrationConvertPrometheusPermissions checks that the conversion API allows and refuses the same
// operations, with the same result, whether it writes groups through the provisioning service or through
// the rules API.
func TestIntegrationConvertPrometheusPermissions(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	const folderUID = "permissions-folder"
	ruleActions := func(actions ...string) []string {
		return append([]string{folder.ActionFoldersRead, accesscontrol.ActionAlertingProvisioningSetStatus}, actions...)
	}
	cases := []struct {
		name string
		role org.RoleType
		// folderActions are granted on the folder the groups are imported into.
		folderActions []string
		// orgActions are granted on every folder.
		orgActions   []string
		noDatasource bool
		expected     map[permissionOp]statuses
	}{
		{
			name: "editor",
			role: org.RoleEditor,
			expected: map[permissionOp]statuses{
				opCreate: same(202), opIdentical: same(202), opUpdate: same(202), opDropRule: same(202), opPause: same(202), opDeleteGroup: same(202),
			},
		},
		{
			name:          "all rule permissions on the folder",
			folderActions: ruleActions(accesscontrol.ActionAlertingRuleRead, accesscontrol.ActionAlertingRuleCreate, accesscontrol.ActionAlertingRuleUpdate, accesscontrol.ActionAlertingRuleDelete),
			expected: map[permissionOp]statuses{
				opCreate: same(202), opIdentical: same(202), opUpdate: same(202), opDropRule: same(202), opPause: same(202), opDeleteGroup: same(202),
			},
		},
		{
			name:          "no rule read",
			folderActions: ruleActions(accesscontrol.ActionAlertingRuleCreate, accesscontrol.ActionAlertingRuleUpdate, accesscontrol.ActionAlertingRuleDelete),
			expected: map[permissionOp]statuses{
				opCreate: same(403), opIdentical: same(403), opUpdate: same(403), opDropRule: same(403), opPause: same(403), opDeleteGroup: same(403),
			},
		},
		{
			name:          "no rule delete",
			folderActions: ruleActions(accesscontrol.ActionAlertingRuleRead, accesscontrol.ActionAlertingRuleCreate, accesscontrol.ActionAlertingRuleUpdate),
			expected: map[permissionOp]statuses{
				opCreate: same(202), opIdentical: same(202), opUpdate: same(202), opDropRule: same(403), opPause: same(202), opDeleteGroup: same(403),
			},
		},
		{
			// The provisioning service authorizes the group's changes as a whole, and counts a
			// re-import that leaves the rules as they are as an update. The rules API writes only
			// the rules that change, so it needs update permission only for those.
			name:          "no rule update",
			folderActions: ruleActions(accesscontrol.ActionAlertingRuleRead, accesscontrol.ActionAlertingRuleCreate, accesscontrol.ActionAlertingRuleDelete),
			expected: map[permissionOp]statuses{
				opCreate: same(202), opIdentical: {403, 202}, opUpdate: same(403), opDropRule: {403, 202}, opPause: same(403), opDeleteGroup: same(202),
			},
		},
		{
			name:          "no datasource access",
			folderActions: ruleActions(accesscontrol.ActionAlertingRuleRead, accesscontrol.ActionAlertingRuleCreate, accesscontrol.ActionAlertingRuleUpdate, accesscontrol.ActionAlertingRuleDelete),
			noDatasource:  true,
			expected: map[permissionOp]statuses{
				opCreate: same(403), opIdentical: same(202), opUpdate: same(403), opDropRule: same(202), opPause: same(202), opDeleteGroup: same(202),
			},
		},
		{
			name:          "provisioning write without rule read",
			folderActions: ruleActions(accesscontrol.ActionAlertingRuleCreate),
			orgActions:    []string{accesscontrol.ActionAlertingProvisioningWrite, accesscontrol.ActionAlertingProvisioningRead},
			expected: map[permissionOp]statuses{
				opCreate: same(403), opIdentical: same(403), opUpdate: same(403), opDropRule: same(403), opPause: same(403), opDeleteGroup: same(403),
			},
		},
		{
			name:          "provisioning write with rule read",
			folderActions: ruleActions(accesscontrol.ActionAlertingRuleRead, accesscontrol.ActionAlertingRuleCreate),
			orgActions:    []string{accesscontrol.ActionAlertingProvisioningWrite},
			expected: map[permissionOp]statuses{
				opCreate: same(202), opIdentical: same(202), opUpdate: same(202), opDropRule: same(202), opPause: same(202), opDeleteGroup: same(403),
			},
		},
	}

	type result struct {
		status int
		body   string
		rules  string
	}
	results := map[bool]map[string]result{}
	for _, rulesAPI := range []bool{false, true} {
		opts := testinfra.GrafanaOpts{EnableRecordingRules: true}
		if rulesAPI {
			opts.EnableFeatureToggles = []string{featuremgmt.FlagAlertingPrometheusConversionRuleSequences}
		}
		helper := apis.NewK8sTestHelper(t, opts)
		admin := alerting.NewAlertingLegacyAPIClient(helper.GetListenerAddress(), "admin", "admin")
		common.CreateTestFolder(t, helper, folderUID)
		dsUID := admin.CreateDatasource(t, "prometheus").Body.Datasource.UID
		alertClient := common.NewAlertRuleClient(t, helper.Org1.Admin)
		recClient := common.NewRecordingRuleClient(t, helper.Org1.Admin)

		results[rulesAPI] = map[string]result{}
		for i, tc := range cases {
			var grants []resourcepermissions.SetResourcePermissionCommand
			if tc.folderActions != nil {
				grants = append(grants, resourcepermissions.SetResourcePermissionCommand{
					Actions: tc.folderActions, Resource: folder.ScopeFoldersRoot, ResourceAttribute: "uid", ResourceID: folderUID,
				})
			}
			if tc.orgActions != nil {
				grants = append(grants, resourcepermissions.SetResourcePermissionCommand{
					Actions: tc.orgActions, Resource: folder.ScopeFoldersRoot, ResourceAttribute: "uid", ResourceID: "*",
				})
			}
			if tc.folderActions != nil && !tc.noDatasource {
				grants = append(grants, resourcepermissions.SetResourcePermissionCommand{
					Actions: []string{"datasources:query", "datasources:read"}, Resource: "datasources", ResourceAttribute: "uid", ResourceID: "*",
				})
			}
			role := tc.role
			if role == "" {
				role = org.RoleNone
			}
			login := fmt.Sprintf("user-%d", i)
			helper.CreateUser(login, apis.Org1, role, grants)
			user := alerting.NewAlertingLegacyAPIClient(helper.GetListenerAddress(), login, login)

			for j, op := range permissionOps {
				group := fmt.Sprintf("group-%d-%d", i, j)
				if op != opCreate {
					_, status, body := admin.RawConvertPrometheusPostRuleGroup(t, "Test Folder", dsUID, permissionsGroup(group), nil)
					require.Equalf(t, http.StatusAccepted, status, "importing %s as admin: %s", group, body)
				}
				g, headers := permissionsGroup(group), map[string]string(nil)
				var status int
				var body string
				switch op {
				case opDeleteGroup:
					_, status, body = user.RawConvertPrometheusDeleteRuleGroup(t, "Test Folder", group, nil)
				case opCreate, opIdentical:
					_, status, body = user.RawConvertPrometheusPostRuleGroup(t, "Test Folder", dsUID, g, headers)
				case opUpdate:
					g.Rules[1].Expr = "recorded > 5"
					_, status, body = user.RawConvertPrometheusPostRuleGroup(t, "Test Folder", dsUID, g, headers)
				case opDropRule:
					g.Rules = g.Rules[:2]
					_, status, body = user.RawConvertPrometheusPostRuleGroup(t, "Test Folder", dsUID, g, headers)
				case opPause:
					headers = map[string]string{"X-Grafana-Alerting-Alert-Rules-Paused": "true"}
					_, status, body = user.RawConvertPrometheusPostRuleGroup(t, "Test Folder", dsUID, g, headers)
				}
				results[rulesAPI][tc.name+"/"+string(op)] = result{status: status, body: body, rules: describeRules(t, alertClient, recClient, group)}
			}
		}
	}

	for _, tc := range cases {
		for _, op := range permissionOps {
			t.Run(tc.name+"/"+string(op), func(t *testing.T) {
				key := tc.name + "/" + string(op)
				provisioning, rulesAPI := results[false][key], results[true][key]
				expected := tc.expected[op]
				require.Equalf(t, expected.provisioning, provisioning.status, "through the provisioning service: %s", provisioning.body)
				require.Equalf(t, expected.rulesAPI, rulesAPI.status, "through the rules API: %s", rulesAPI.body)
				if expected.provisioning == expected.rulesAPI {
					require.Equal(t, provisioning.rules, rulesAPI.rules, "both write the same rules")
				}
			})
		}
	}
}

func permissionsGroup(name string) apimodels.PrometheusRuleGroup {
	return apimodels.PrometheusRuleGroup{
		Name: name,
		Rules: []apimodels.PrometheusRule{
			{Record: "recorded", Expr: "vector(1)"},
			{Alert: "First", Expr: "recorded > 0"},
			{Alert: "Second", Expr: "recorded > 1"},
		},
	}
}

// describeRules describes the group's rules by what an import sets, so that groups written by
// different servers can be compared.
func describeRules(t *testing.T, alertClient *apis.TypedClient[v0alpha1.AlertRule, v0alpha1.AlertRuleList], recClient *apis.TypedClient[v0alpha1.RecordingRule, v0alpha1.RecordingRuleList], group string) string {
	t.Helper()
	var rules []string
	alerts, err := alertClient.List(t.Context(), v1.ListOptions{})
	require.NoError(t, err)
	for _, r := range alerts.Items {
		if r.Labels[v1beta1.GroupLabelKey] != group {
			continue
		}
		var exprs []string
		for _, e := range r.Spec.Expressions {
			exprs = append(exprs, promQL(e.Model))
		}
		rules = append(rules, fmt.Sprintf("alert %s paused=%t %v", r.Spec.Title, r.Spec.Paused != nil && *r.Spec.Paused, sorted(exprs)))
	}
	recordings, err := recClient.List(t.Context(), v1.ListOptions{})
	require.NoError(t, err)
	for _, r := range recordings.Items {
		if r.Labels[v1beta1.GroupLabelKey] != group {
			continue
		}
		var exprs []string
		for _, e := range r.Spec.Expressions {
			exprs = append(exprs, promQL(e.Model))
		}
		rules = append(rules, fmt.Sprintf("recording %s %v", r.Spec.Title, sorted(exprs)))
	}
	return strings.Join(sorted(rules), "; ")
}

func promQL(model any) string {
	if m, ok := model.(map[string]any); ok {
		if expr, ok := m["expr"]; ok {
			return fmt.Sprint(expr)
		}
	}
	return ""
}

func sorted(values []string) []string {
	sort.Strings(values)
	return values
}
