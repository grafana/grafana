package alertrule

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"

	"github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/folder"
	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/apis/alerting/rules/common"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/util/testutil"
)

// A rule written by an API-sourced manager becomes unmanaged only when the update removes the manager annotations
// and sets an empty provenance, and only for users who may set the provisioning status.
func TestIntegrationReleaseManagerOnUpdate(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	for _, mode := range []grafanarest.DualWriterMode{grafanarest.Mode0, grafanarest.Mode2} {
		t.Run(fmt.Sprintf("dualWriterMode=%d", mode), func(t *testing.T) {
			helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
				UnifiedStorageConfig: map[string]setting.UnifiedStorageConfig{
					"alertrules.rules.alerting.grafana.app":     {DualWriterMode: mode},
					"recordingrules.rules.alerting.grafana.app": {DualWriterMode: mode},
				},
				UnifiedAlertingDisableExecuteAlerts: true,
			})
			common.CreateTestFolder(t, helper, "test-folder")
			// Can update rules in the folder, but has no provisioning permissions.
			ruleWriter := helper.CreateUser("rule-writer", apis.Org1, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
				{
					Actions:  []string{accesscontrol.ActionAlertingRuleRead, accesscontrol.ActionAlertingRuleUpdate, folder.ActionFoldersRead},
					Resource: folder.ScopeFoldersRoot, ResourceAttribute: "uid", ResourceID: "test-folder",
				},
				{
					Actions:  []string{accesscontrol.ActionAlertingReceiversRead},
					Resource: ngmodels.ScopeReceiversRoot, ResourceAttribute: "uid", ResourceID: "*",
				},
			})
			gv := v1beta1.GroupVersion
			admin := versionClient{rc: helper.Org1.Admin.RESTClient(t, &gv), gv: gv}
			writer := versionClient{rc: ruleWriter.RESTClient(t, &gv), gv: gv}
			const alertRules = "alertrules"

			createManaged := func(t *testing.T) string {
				t.Helper()
				body := alertRuleBody(t)
				annotations := field(t, body, "metadata", "annotations").(map[string]any)
				annotations[utils.AnnoKeyManagerKind] = string(utils.ManagerKindTerraform)
				annotations[utils.AnnoKeyManagerIdentity] = "tf-workspace"
				created, err := admin.create(t.Context(), alertRules, body)
				require.NoError(t, err)
				name := field(t, created, "metadata", "name").(string)
				t.Cleanup(func() { _ = admin.delete(context.WithoutCancel(t.Context()), alertRules, name) })
				return name
			}
			annotationsOf := func(t *testing.T, name string) map[string]any {
				t.Helper()
				obj, err := admin.get(t.Context(), alertRules, name)
				require.NoError(t, err)
				return field(t, obj, "metadata", "annotations").(map[string]any)
			}
			requireManaged := func(t *testing.T, name string) {
				t.Helper()
				annotations := annotationsOf(t, name)
				require.Equal(t, string(utils.ManagerKindTerraform), annotations[utils.AnnoKeyManagerKind])
				require.Equal(t, string(ngmodels.ProvenanceAPI), annotations[v1beta1.ProvenanceStatusAnnotationKey])
			}
			requireUnmanaged := func(t *testing.T, name string) {
				t.Helper()
				annotations := annotationsOf(t, name)
				require.NotContains(t, annotations, utils.AnnoKeyManagerKind)
				require.NotContains(t, annotations, utils.AnnoKeyManagerIdentity)
				require.Empty(t, annotations[v1beta1.ProvenanceStatusAnnotationKey])
			}
			release := func(t *testing.T, client versionClient, name string) error {
				t.Helper()
				obj, err := client.get(t.Context(), alertRules, name)
				require.NoError(t, err)
				annotations := field(t, obj, "metadata", "annotations").(map[string]any)
				delete(annotations, utils.AnnoKeyManagerKind)
				delete(annotations, utils.AnnoKeyManagerIdentity)
				annotations[v1beta1.ProvenanceStatusAnnotationKey] = ""
				_, err = client.update(t.Context(), alertRules, obj)
				return err
			}

			t.Run("PUT with the manager removed and an empty provenance releases the rule", func(t *testing.T) {
				name := createManaged(t)
				require.NoError(t, release(t, admin, name))
				requireUnmanaged(t, name)
			})

			t.Run("merge patch releases the rule", func(t *testing.T) {
				name := createManaged(t)
				patch, err := json.Marshal(map[string]any{"metadata": map[string]any{"annotations": map[string]any{
					utils.AnnoKeyManagerKind:              nil,
					utils.AnnoKeyManagerIdentity:          nil,
					v1beta1.ProvenanceStatusAnnotationKey: "",
				}}})
				require.NoError(t, err)
				err = admin.rc.Patch(types.MergePatchType).AbsPath(admin.path(alertRules, name)...).Body(patch).Do(t.Context()).Error()
				require.NoError(t, err)
				requireUnmanaged(t, name)
			})

			t.Run("a user who cannot set the provisioning status cannot release the rule", func(t *testing.T) {
				name := createManaged(t)
				err := release(t, writer, name)
				require.True(t, apierrors.IsForbidden(err), "%v", err)
				require.ErrorContains(t, err, "cannot be changed to 'none'")
				requireManaged(t, name)
			})

			t.Run("PUT without the management annotations is refused and keeps the manager", func(t *testing.T) {
				name := createManaged(t)
				obj, err := admin.get(t.Context(), alertRules, name)
				require.NoError(t, err)
				annotations := field(t, obj, "metadata", "annotations").(map[string]any)
				delete(annotations, utils.AnnoKeyManagerKind)
				delete(annotations, utils.AnnoKeyManagerIdentity)
				delete(annotations, v1beta1.ProvenanceStatusAnnotationKey)
				obj["spec"].(map[string]any)["title"] = "changed"
				_, err = admin.update(t.Context(), alertRules, obj)
				require.True(t, apierrors.IsConflict(err), "%v", err)
				require.ErrorContains(t, err, "(manager 'terraform')")
				requireManaged(t, name)
			})
		})
	}
}
