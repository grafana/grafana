package alertrule

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"

	"github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/datasources"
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

	for _, mode := range []grafanarest.DualWriterMode{grafanarest.Mode0, grafanarest.Mode1, grafanarest.Mode2, grafanarest.Mode3, grafanarest.Mode4, grafanarest.Mode5} {
		t.Run(fmt.Sprintf("dualWriterMode=%d", mode), func(t *testing.T) {
			// Provenance and its permissions are enforced by the legacy rule service, which writes in modes 0-3.
			// Rules served only from unified storage keep just the manager annotations, by design of the migration.
			provenanceEnforced := mode <= grafanarest.Mode3
			legacyOnly := func(t *testing.T) {
				t.Helper()
				if !provenanceEnforced {
					t.Skip("provenance is not enforced when rules are served only from unified storage")
				}
			}
			helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
				UnifiedStorageConfig: map[string]setting.UnifiedStorageConfig{
					"alertrules.rules.alerting.grafana.app":     {DualWriterMode: mode},
					"recordingrules.rules.alerting.grafana.app": {DualWriterMode: mode},
				},
				UnifiedAlertingDisableExecuteAlerts: true,
			})
			common.CreateTestFolder(t, helper, "test-folder")
			ruleWriterPermissions := []resourcepermissions.SetResourcePermissionCommand{
				{
					Actions:  []string{accesscontrol.ActionAlertingRuleRead, accesscontrol.ActionAlertingRuleUpdate, folder.ActionFoldersRead},
					Resource: folder.ScopeFoldersRoot, ResourceAttribute: "uid", ResourceID: "test-folder",
				},
				{
					Actions:  []string{accesscontrol.ActionAlertingReceiversRead},
					Resource: ngmodels.ScopeReceiversRoot, ResourceAttribute: "uid", ResourceID: "*",
				},
				{
					Actions:  []string{datasources.ActionQuery},
					Resource: datasources.ScopeRoot, ResourceAttribute: "uid", ResourceID: "*",
				},
			}
			// Can update rules in the folder, but has no provisioning permissions.
			ruleWriter := helper.CreateUser("rule-writer", apis.Org1, org.RoleNone, ruleWriterPermissions)
			// Same as ruleWriter, plus permission to set the provisioning status. Unlike an admin, this user goes
			// through the per-rule authorization of an update that changes nothing but the manager.
			statusSetter := helper.CreateUser("status-setter", apis.Org1, org.RoleNone, slices.Concat(ruleWriterPermissions,
				[]resourcepermissions.SetResourcePermissionCommand{{Actions: []string{accesscontrol.ActionAlertingProvisioningSetStatus}}},
			))
			gv := v1beta1.GroupVersion
			admin := versionClient{rc: helper.Org1.Admin.RESTClient(t, &gv), gv: gv}
			writer := versionClient{rc: ruleWriter.RESTClient(t, &gv), gv: gv}
			setter := versionClient{rc: statusSetter.RESTClient(t, &gv), gv: gv}

			for _, resource := range []struct {
				name string
				body func(*testing.T) map[string]any
			}{
				{"alertrules", alertRuleBody},
				{"recordingrules", recordingRuleBody},
			} {
				t.Run(resource.name, func(t *testing.T) {
					createManaged := func(t *testing.T, kind utils.ManagerKind) string {
						t.Helper()
						body := resource.body(t)
						annotations := field(t, body, "metadata", "annotations").(map[string]any)
						annotations[utils.AnnoKeyManagerKind] = string(kind)
						annotations[utils.AnnoKeyManagerIdentity] = "manager-id"
						created, err := admin.create(t.Context(), resource.name, body)
						require.NoError(t, err)
						name := field(t, created, "metadata", "name").(string)
						t.Cleanup(func() { _ = admin.delete(context.WithoutCancel(t.Context()), resource.name, name) })
						return name
					}
					annotationsOf := func(t *testing.T, name string) map[string]any {
						t.Helper()
						obj, err := admin.get(t.Context(), resource.name, name)
						require.NoError(t, err)
						return field(t, obj, "metadata", "annotations").(map[string]any)
					}
					requireManagedBy := func(t *testing.T, name string, kind utils.ManagerKind) {
						t.Helper()
						annotations := annotationsOf(t, name)
						require.Equal(t, string(kind), annotations[utils.AnnoKeyManagerKind])
						require.Equal(t, "manager-id", annotations[utils.AnnoKeyManagerIdentity])
						if provenanceEnforced {
							require.NotEmpty(t, annotations[v1beta1.ProvenanceStatusAnnotationKey])
						}
					}
					requireUnmanaged := func(t *testing.T, name string) {
						t.Helper()
						annotations := annotationsOf(t, name)
						require.NotContains(t, annotations, utils.AnnoKeyManagerKind)
						require.NotContains(t, annotations, utils.AnnoKeyManagerIdentity)
						require.Empty(t, annotations[v1beta1.ProvenanceStatusAnnotationKey])
					}
					// putWith reads the rule as client, lets edit change its annotations, and writes it back.
					putWith := func(t *testing.T, client versionClient, name string, edit func(annotations map[string]any)) error {
						t.Helper()
						obj, err := client.get(t.Context(), resource.name, name)
						require.NoError(t, err)
						edit(field(t, obj, "metadata", "annotations").(map[string]any))
						_, err = client.update(t.Context(), resource.name, obj)
						return err
					}
					release := func(annotations map[string]any) {
						delete(annotations, utils.AnnoKeyManagerKind)
						delete(annotations, utils.AnnoKeyManagerIdentity)
						annotations[v1beta1.ProvenanceStatusAnnotationKey] = ""
					}

					t.Run("PUT with the manager removed and an empty provenance releases the rule", func(t *testing.T) {
						name := createManaged(t, utils.ManagerKindTerraform)
						require.NoError(t, putWith(t, admin, name, release))
						requireUnmanaged(t, name)

						// The released rule can then be edited without any provenance annotation, as from the UI.
						require.NoError(t, putWith(t, writer, name, func(annotations map[string]any) {
							delete(annotations, v1beta1.ProvenanceStatusAnnotationKey)
						}))
						requireUnmanaged(t, name)
					})

					t.Run("merge patch releases the rule", func(t *testing.T) {
						name := createManaged(t, utils.ManagerKindKubectl)
						patch, err := json.Marshal(map[string]any{"metadata": map[string]any{"annotations": map[string]any{
							utils.AnnoKeyManagerKind:              nil,
							utils.AnnoKeyManagerIdentity:          nil,
							v1beta1.ProvenanceStatusAnnotationKey: "",
						}}})
						require.NoError(t, err)
						err = admin.rc.Patch(types.MergePatchType).AbsPath(admin.path(resource.name, name)...).Body(patch).Do(t.Context()).Error()
						require.NoError(t, err)
						requireUnmanaged(t, name)
					})

					t.Run("a user with rule update and provisioning status permissions can release the rule", func(t *testing.T) {
						name := createManaged(t, utils.ManagerKindTerraform)
						require.NoError(t, putWith(t, setter, name, release))
						requireUnmanaged(t, name)
					})

					t.Run("a user who cannot set the provisioning status cannot release the rule", func(t *testing.T) {
						legacyOnly(t)
						name := createManaged(t, utils.ManagerKindTerraform)
						err := putWith(t, writer, name, release)
						require.True(t, apierrors.IsForbidden(err), "%v", err)
						require.ErrorContains(t, err, "cannot be changed to 'none'")
						requireManagedBy(t, name, utils.ManagerKindTerraform)
					})

					t.Run("a rule managed by a repository cannot be released", func(t *testing.T) {
						legacyOnly(t)
						name := createManaged(t, utils.ManagerKindRepo)
						err := putWith(t, admin, name, release)
						require.True(t, apierrors.IsConflict(err), "%v", err)
						require.ErrorContains(t, err, "cannot remove provenance from a rule managed by 'repo'")
						requireManagedBy(t, name, utils.ManagerKindRepo)
					})

					t.Run("PUT without the management annotations is refused and keeps the manager", func(t *testing.T) {
						legacyOnly(t)
						name := createManaged(t, utils.ManagerKindTerraform)
						obj, err := admin.get(t.Context(), resource.name, name)
						require.NoError(t, err)
						annotations := field(t, obj, "metadata", "annotations").(map[string]any)
						delete(annotations, utils.AnnoKeyManagerKind)
						delete(annotations, utils.AnnoKeyManagerIdentity)
						delete(annotations, v1beta1.ProvenanceStatusAnnotationKey)
						obj["spec"].(map[string]any)["title"] = "changed"
						_, err = admin.update(t.Context(), resource.name, obj)
						require.True(t, apierrors.IsConflict(err), "%v", err)
						require.ErrorContains(t, err, "(manager 'terraform')")
						requireManagedBy(t, name, utils.ManagerKindTerraform)
					})

					t.Run("PUT that only empties the provenance keeps the manager", func(t *testing.T) {
						name := createManaged(t, utils.ManagerKindTerraform)
						require.NoError(t, putWith(t, admin, name, func(annotations map[string]any) {
							annotations[v1beta1.ProvenanceStatusAnnotationKey] = ""
						}))
						requireManagedBy(t, name, utils.ManagerKindTerraform)
					})
				})
			}
		})
	}
}
