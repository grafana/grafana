package inhibitionrule

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/api/errors"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana/apps/alerting/notifications/pkg/apis/alertingnotifications/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/tests/apis/alerting/notifications/common"
	"github.com/grafana/grafana/pkg/tests/apiserver"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestMain(m *testing.M) {
	apiserver.Run(m)
}

func getTestHelper(t *testing.T) *common.Environment {
	return common.NewTestEnvironment(t, apiserver.Options{})
}

func TestIntegrationInhibitionRules(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	ctx := t.Context()
	helper := getTestHelper(t)
	client, err := v1beta1.NewInhibitionRuleClientFromGenerator(helper.ClientRegistry(helper.Org1.Admin))
	require.NoError(t, err)

	newRule := &v1beta1.InhibitionRule{
		ObjectMeta: v1.ObjectMeta{
			Namespace:       "default",
			Name:            "test-rule",
			ResourceVersion: "0f982c4240a504ef",
		},
		Spec: v1beta1.InhibitionRuleSpec{
			SourceMatchers: []v1beta1.InhibitionRuleMatcher{
				{
					Type:  v1beta1.InhibitionRuleMatcherTypeEqual,
					Label: "alertname",
					Value: "SourceAlert",
				},
			},
			TargetMatchers: []v1beta1.InhibitionRuleMatcher{
				{
					Type:  v1beta1.InhibitionRuleMatcherTypeEqual,
					Label: "alertname",
					Value: "TargetAlert",
				},
			},
			Equal: []string{"instance"},
		},
	}

	t.Run("create should fail if object name is missing", func(t *testing.T) {
		rule := newRule.DeepCopy()
		rule.Name = ""
		_, err := client.Create(ctx, rule, resource.CreateOptions{})
		require.Truef(t, errors.IsBadRequest(err), "Expected BadRequest but got %s", err)
	})

	t.Run("create should fail if no source matchers", func(t *testing.T) {
		rule := newRule.DeepCopy()
		rule.Spec.SourceMatchers = nil
		_, err := client.Create(ctx, rule, resource.CreateOptions{})
		require.Truef(t, errors.IsBadRequest(err), "Expected BadRequest but got %s", err)
	})

	t.Run("create should fail if no target matchers", func(t *testing.T) {
		rule := newRule.DeepCopy()
		rule.Spec.TargetMatchers = nil
		_, err := client.Create(ctx, rule, resource.CreateOptions{})
		require.Truef(t, errors.IsBadRequest(err), "Expected BadRequest but got %s", err)
	})

	var existingRule *v1beta1.InhibitionRule
	t.Run("create should succeed if inhibition rule doesn't exist", func(t *testing.T) {
		var err error
		existingRule, err = client.Create(ctx, newRule, resource.CreateOptions{})
		require.Nil(t, err)
		require.NotNil(t, existingRule)
		require.Equal(t, newRule.Spec, existingRule.Spec)
		require.Equal(t, newRule.ResourceVersion, existingRule.ResourceVersion)
	})

	t.Run("list should show created rule with generated name", func(t *testing.T) {
		list, err := client.List(ctx, "default", resource.ListOptions{})
		require.NoError(t, err)
		require.Equal(t, 1, len(list.Items))

		got := list.Items[0]
		require.Equal(t, newRule.Spec, got.Spec)
		require.Equal(t, newRule.ResourceVersion, got.ResourceVersion)
	})

	existingIdentifier := existingRule.GetStaticMetadata().Identifier()
	t.Run("get should retrieve rule by name", func(t *testing.T) {
		got, err := client.Get(ctx, existingIdentifier)
		require.NoError(t, err)
		require.Equal(t, newRule.Spec, got.Spec)
		require.Equal(t, newRule.ResourceVersion, got.ResourceVersion)
	})

	var updatedRuleIdentifier resource.Identifier
	t.Run("update should keep stable UID and change version", func(t *testing.T) {
		updated := existingRule.DeepCopy()
		updated.Spec.SourceMatchers = append(updated.Spec.SourceMatchers, v1beta1.InhibitionRuleMatcher{
			Type:  v1beta1.InhibitionRuleMatcherTypeEqual,
			Label: "severity",
			Value: "critical",
		})

		actual, err := client.Update(ctx, updated, resource.UpdateOptions{})
		require.NoError(t, err)

		updatedRuleIdentifier = actual.GetStaticMetadata().Identifier()

		// Stable UID pattern: Name stays the same, only version changes
		require.Equal(t, existingRule.Name, actual.Name, "Update should keep the same name (stable UID)")
		require.NotEqual(t, existingRule.ResourceVersion, actual.ResourceVersion, "Update should change the resource version")
		require.NotEqual(t, len(existingRule.Spec.SourceMatchers), len(actual.Spec.SourceMatchers), "SourceMatchers count should have changed")

		// Should be able to get the updated resource by same identifier
		updatedRule, err := client.Get(ctx, existingIdentifier)
		require.NoError(t, err)
		require.Equal(t, actual.Spec, updatedRule.Spec)
		require.Equal(t, actual.ResourceVersion, updatedRule.ResourceVersion)
	})

	t.Run("delete should remove rule", func(t *testing.T) {
		err := client.Delete(ctx, updatedRuleIdentifier, resource.DeleteOptions{})
		require.NoError(t, err)

		_, err = client.Get(ctx, updatedRuleIdentifier)
		require.True(t, errors.IsNotFound(err), "Resource should not exist after delete")
	})
}

func TestIntegrationAccessControl(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	ctx := t.Context()
	helper := getTestHelper(t)

	org1 := helper.Org1

	type testCase struct {
		user      apiserver.User
		canRead   bool
		canUpdate bool
		canDelete bool
	}

	reader := helper.CreateUser(t, "InhibitionRulesReader", helper.Org1.OrgID, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
		createWildcardPermission(accesscontrol.ActionAlertingNotificationsInhibitionRulesRead),
	})
	writer := helper.CreateUser(t, "InhibitionRulesWriter", helper.Org1.OrgID, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
		createWildcardPermission(
			accesscontrol.ActionAlertingNotificationsInhibitionRulesRead,
			accesscontrol.ActionAlertingNotificationsInhibitionRulesWrite,
		),
	})

	deleter := helper.CreateUser(t, "InhibitionRulesDeleter", helper.Org1.OrgID, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
		createWildcardPermission(
			accesscontrol.ActionAlertingNotificationsInhibitionRulesRead,
			accesscontrol.ActionAlertingNotificationsInhibitionRulesDelete,
		),
	})

	testCases := []testCase{
		{
			user:      org1.Admin,
			canRead:   true,
			canUpdate: true,
			canDelete: true,
		},
		{
			user:      org1.Editor,
			canRead:   true,
			canUpdate: true,
			canDelete: true,
		},
		{
			user:    org1.Viewer,
			canRead: true,
		},
		{
			user:    reader,
			canRead: true,
		},
		{
			user:      writer,
			canRead:   true,
			canUpdate: true,
		},
		{
			user:      deleter,
			canRead:   true,
			canDelete: true,
		},
	}

	// Create a test rule via admin
	adminClient, err := v1beta1.NewInhibitionRuleClientFromGenerator(helper.ClientRegistry(helper.Org1.Admin))
	require.NoError(t, err)

	testRule := &v1beta1.InhibitionRule{
		ObjectMeta: v1.ObjectMeta{
			Namespace: "default",
			Name:      "test-permission-rule",
		},
		Spec: v1beta1.InhibitionRuleSpec{
			SourceMatchers: []v1beta1.InhibitionRuleMatcher{
				{
					Type:  v1beta1.InhibitionRuleMatcherTypeEqual,
					Label: "alertname",
					Value: "SourceAlert",
				},
			},
			TargetMatchers: []v1beta1.InhibitionRuleMatcher{
				{
					Type:  v1beta1.InhibitionRuleMatcherTypeEqual,
					Label: "alertname",
					Value: "TargetAlert",
				},
			},
			Equal: []string{"instance"},
		},
	}
	_, err = adminClient.Create(ctx, testRule, resource.CreateOptions{})
	require.NoError(t, err)

	adminList, err := adminClient.List(ctx, "default", resource.ListOptions{})
	require.NoError(t, err)

	for _, tc := range testCases {
		t.Run(fmt.Sprintf("user '%s'", tc.user.Identity.GetLogin()), func(t *testing.T) {
			client, err := v1beta1.NewInhibitionRuleClientFromGenerator(helper.ClientRegistry(tc.user))
			require.NoError(t, err)

			t.Run("list", func(t *testing.T) {
				_, err := client.List(ctx, "default", resource.ListOptions{})
				if tc.canRead {
					require.NoError(t, err)
				} else {
					require.True(t, errors.IsForbidden(err), "Expected Forbidden but got %v", err)
				}
			})

			if len(adminList.Items) == 0 {
				t.Skip("No rules available for permission testing")
			}

			testRule := adminList.Items[0]
			identifier := testRule.GetStaticMetadata().Identifier()

			t.Run("get", func(t *testing.T) {
				_, err := client.Get(ctx, identifier)
				if tc.canRead {
					require.NoError(t, err)
				} else {
					require.True(t, errors.IsForbidden(err), "Expected Forbidden but got %v", err)
				}
			})

			t.Run("update", func(t *testing.T) {
				if !tc.canRead {
					t.Skip("Cannot read resource to update")
				}

				rule, err := client.Get(ctx, identifier)
				require.NoError(t, err)

				updated := rule.DeepCopy()
				updated.Spec.Equal = append(updated.Spec.Equal, "cluster")

				_, err = client.Update(ctx, updated, resource.UpdateOptions{})
				if tc.canUpdate {
					require.NoError(t, err)
				} else {
					require.True(t, errors.IsForbidden(err), "Expected Forbidden but got %v", err)
				}
			})

			t.Run("delete", func(t *testing.T) {
				if !tc.canDelete {
					err := client.Delete(ctx, identifier, resource.DeleteOptions{})
					require.True(t, errors.IsForbidden(err), "Expected Forbidden but got %v", err)
				}
				// Note: Don't actually delete in the canDelete case to preserve test data
			})
		})
	}
}

func TestIntegrationInhibitionRuleProvisioning(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	ctx := t.Context()
	helper := getTestHelper(t)

	// writer has resource write actions but NO provenance set-status permission.
	writer := helper.CreateUser(t, "InhibitionRulesWriter", helper.Org1.OrgID, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
		createWildcardPermission(
			accesscontrol.ActionAlertingNotificationsInhibitionRulesRead,
			accesscontrol.ActionAlertingNotificationsInhibitionRulesWrite,
			accesscontrol.ActionAlertingNotificationsInhibitionRulesDelete,
		),
	})
	writerClient, err := v1beta1.NewInhibitionRuleClientFromGenerator(helper.ClientRegistry(writer))
	require.NoError(t, err)

	// provisioner has the same write actions PLUS provenance set-status permission.
	provisioner := helper.CreateUser(t, "InhibitionRulesProvisioner", helper.Org1.OrgID, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
		createWildcardPermission(
			accesscontrol.ActionAlertingNotificationsInhibitionRulesRead,
			accesscontrol.ActionAlertingNotificationsInhibitionRulesWrite,
			accesscontrol.ActionAlertingNotificationsInhibitionRulesDelete,
			accesscontrol.ActionAlertingProvisioningSetStatus,
		),
	})
	provisionerClient, err := v1beta1.NewInhibitionRuleClientFromGenerator(helper.ClientRegistry(provisioner))
	require.NoError(t, err)

	newRule := func(name string) *v1beta1.InhibitionRule {
		return &v1beta1.InhibitionRule{
			ObjectMeta: v1.ObjectMeta{
				Namespace: "default",
				Name:      name,
			},
			Spec: v1beta1.InhibitionRuleSpec{
				SourceMatchers: []v1beta1.InhibitionRuleMatcher{
					{
						Type:  v1beta1.InhibitionRuleMatcherTypeEqual,
						Label: "alertname",
						Value: "SourceAlert",
					},
				},
				TargetMatchers: []v1beta1.InhibitionRuleMatcher{
					{
						Type:  v1beta1.InhibitionRuleMatcherTypeEqual,
						Label: "alertname",
						Value: "TargetAlert",
					},
				},
				Equal: []string{"instance"},
			},
		}
	}

	t.Run("create", func(t *testing.T) {
		t.Run("writer can create without provenance", func(t *testing.T) {
			created, err := writerClient.Create(ctx, newRule("writer-create-no-prov"), resource.CreateOptions{})
			require.NoError(t, err)
			require.Empty(t, created.GetProvenanceStatus())
			require.NoError(t, writerClient.Delete(ctx, created.GetStaticMetadata().Identifier(), resource.DeleteOptions{}))
		})

		t.Run("writer cannot create with provenance set", func(t *testing.T) {
			rule := newRule("writer-create-with-prov")
			rule.SetProvenanceStatus(string(ngmodels.ProvenanceAPI))
			_, err := writerClient.Create(ctx, rule, resource.CreateOptions{})
			require.Truef(t, errors.IsForbidden(err), "should get Forbidden error but got %s", err)
		})

		t.Run("provisioner can create with provenance", func(t *testing.T) {
			rule := newRule("provisioner-create-with-prov")
			rule.SetProvenanceStatus(string(ngmodels.ProvenanceAPI))
			created, err := provisionerClient.Create(ctx, rule, resource.CreateOptions{})
			require.NoError(t, err)
			require.Equal(t, string(ngmodels.ProvenanceAPI), created.GetProvenanceStatus())
			require.NoError(t, provisionerClient.Delete(ctx, created.GetStaticMetadata().Identifier(), resource.DeleteOptions{}))
		})
	})

	t.Run("update", func(t *testing.T) {
		// Setup: one unprovisioned and one provisioned resource.
		unprov, err := writerClient.Create(ctx, newRule("update-unprov"), resource.CreateOptions{})
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = provisionerClient.Delete(context.WithoutCancel(ctx), unprov.GetStaticMetadata().Identifier(), resource.DeleteOptions{})
		})

		provRule := newRule("update-prov")
		provRule.SetProvenanceStatus(string(ngmodels.ProvenanceAPI))
		prov, err := provisionerClient.Create(ctx, provRule, resource.CreateOptions{})
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = provisionerClient.Delete(context.WithoutCancel(ctx), prov.GetStaticMetadata().Identifier(), resource.DeleteOptions{})
		})

		t.Run("writer can update resource without provenance", func(t *testing.T) {
			current, err := writerClient.Get(ctx, unprov.GetStaticMetadata().Identifier())
			require.NoError(t, err)
			updated := current.DeepCopy()
			updated.Spec.Equal = append(updated.Spec.Equal, "cluster")
			_, err = writerClient.Update(ctx, updated, resource.UpdateOptions{})
			require.NoError(t, err)
		})

		t.Run("writer cannot set provenance on existing resource", func(t *testing.T) {
			current, err := writerClient.Get(ctx, unprov.GetStaticMetadata().Identifier())
			require.NoError(t, err)
			updated := current.DeepCopy()
			updated.SetProvenanceStatus(string(ngmodels.ProvenanceAPI))
			_, err = writerClient.Update(ctx, updated, resource.UpdateOptions{})
			require.Truef(t, errors.IsForbidden(err), "should get Forbidden error but got %s", err)
		})

		t.Run("writer cannot update provisioned resource", func(t *testing.T) {
			current, err := provisionerClient.Get(ctx, prov.GetStaticMetadata().Identifier())
			require.NoError(t, err)
			updated := current.DeepCopy()
			updated.Spec.Equal = append(updated.Spec.Equal, "cluster")
			_, err = writerClient.Update(ctx, updated, resource.UpdateOptions{})
			require.Truef(t, errors.IsForbidden(err), "should get Forbidden error but got %s", err)
		})

		t.Run("provisioner can set provenance on existing resource", func(t *testing.T) {
			current, err := provisionerClient.Get(ctx, unprov.GetStaticMetadata().Identifier())
			require.NoError(t, err)
			updated := current.DeepCopy()
			updated.SetProvenanceStatus(string(ngmodels.ProvenanceAPI))
			got, err := provisionerClient.Update(ctx, updated, resource.UpdateOptions{})
			require.NoError(t, err)
			require.Equal(t, string(ngmodels.ProvenanceAPI), got.GetProvenanceStatus())
			// Reset provenance for subsequent subtests.
			got.SetProvenanceStatus("")
			_, err = provisionerClient.Update(ctx, got, resource.UpdateOptions{})
			require.NoError(t, err)
		})

		t.Run("provisioner can update provisioned resource", func(t *testing.T) {
			current, err := provisionerClient.Get(ctx, prov.GetStaticMetadata().Identifier())
			require.NoError(t, err)
			updated := current.DeepCopy()
			updated.Spec.Equal = append(updated.Spec.Equal, "region")
			_, err = provisionerClient.Update(ctx, updated, resource.UpdateOptions{})
			require.NoError(t, err)
		})
	})

	t.Run("delete", func(t *testing.T) {
		t.Run("writer can delete resource without provenance", func(t *testing.T) {
			created, err := writerClient.Create(ctx, newRule("delete-unprov"), resource.CreateOptions{})
			require.NoError(t, err)
			err = writerClient.Delete(ctx, created.GetStaticMetadata().Identifier(), resource.DeleteOptions{})
			require.NoError(t, err)
		})

		t.Run("writer cannot delete provisioned resource", func(t *testing.T) {
			rule := newRule("delete-prov-forbidden")
			rule.SetProvenanceStatus(string(ngmodels.ProvenanceAPI))
			created, err := provisionerClient.Create(ctx, rule, resource.CreateOptions{})
			require.NoError(t, err)
			t.Cleanup(func() {
				_ = provisionerClient.Delete(context.WithoutCancel(ctx), created.GetStaticMetadata().Identifier(), resource.DeleteOptions{})
			})
			err = writerClient.Delete(ctx, created.GetStaticMetadata().Identifier(), resource.DeleteOptions{})
			require.Truef(t, errors.IsForbidden(err), "should get Forbidden error but got %s", err)
		})

		t.Run("provisioner can delete provisioned resource", func(t *testing.T) {
			rule := newRule("delete-prov-ok")
			rule.SetProvenanceStatus(string(ngmodels.ProvenanceAPI))
			created, err := provisionerClient.Create(ctx, rule, resource.CreateOptions{})
			require.NoError(t, err)
			err = provisionerClient.Delete(ctx, created.GetStaticMetadata().Identifier(), resource.DeleteOptions{})
			require.NoError(t, err)
		})
	})
}

// TestIntegrationInhibitionRuleManagerPropertiesRoundTrip verifies that ManagerProperties set via the
// k8s API survive a round-trip through the stored Alertmanager configuration, and that rules that only
// carry a provenance are exposed with the classic manager derived from it.
func TestIntegrationInhibitionRuleManagerPropertiesRoundTrip(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	ctx := t.Context()
	helper := getTestHelper(t)
	client, err := v1beta1.NewInhibitionRuleClientFromGenerator(helper.ClientRegistry(helper.Org1.Admin))
	require.NoError(t, err)

	newRule := func(name string, annotations map[string]string) *v1beta1.InhibitionRule {
		return &v1beta1.InhibitionRule{
			ObjectMeta: v1.ObjectMeta{
				Namespace:   "default",
				Name:        name,
				Annotations: annotations,
			},
			Spec: v1beta1.InhibitionRuleSpec{
				SourceMatchers: []v1beta1.InhibitionRuleMatcher{
					{Type: v1beta1.InhibitionRuleMatcherTypeEqual, Label: "alertname", Value: "SourceAlert"},
				},
				TargetMatchers: []v1beta1.InhibitionRuleMatcher{
					{Type: v1beta1.InhibitionRuleMatcherTypeEqual, Label: "alertname", Value: "TargetAlert"},
				},
				Equal: []string{"instance"},
			},
		}
	}
	requireTerraform := func(t *testing.T, rule *v1beta1.InhibitionRule, msg string) {
		t.Helper()
		require.Equal(t, string(ngmodels.ProvenanceAPI), rule.GetProvenanceStatus(), msg)
		require.Equal(t, string(utils.ManagerKindTerraform), rule.Annotations[utils.AnnoKeyManagerKind], msg)
		require.Equal(t, "my-terraform-workspace", rule.Annotations[utils.AnnoKeyManagerIdentity], msg)
	}

	t.Run("k8s ManagerKindTerraform survives round-trip through the stored config", func(t *testing.T) {
		created, err := client.Create(ctx, newRule("mp-terraform", map[string]string{
			utils.AnnoKeyManagerKind:     string(utils.ManagerKindTerraform),
			utils.AnnoKeyManagerIdentity: "my-terraform-workspace",
		}), resource.CreateOptions{})
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = client.Delete(ctx, created.GetStaticMetadata().Identifier(), resource.DeleteOptions{})
		})
		requireTerraform(t, created, "create response should carry the terraform manager")

		retrieved, err := client.Get(ctx, created.GetStaticMetadata().Identifier())
		require.NoError(t, err)
		requireTerraform(t, retrieved, "the terraform manager should survive a fresh read")

		list, err := client.List(ctx, "default", resource.ListOptions{})
		require.NoError(t, err)
		idx := slices.IndexFunc(list.Items, func(r v1beta1.InhibitionRule) bool { return r.Name == created.Name })
		require.GreaterOrEqual(t, idx, 0)
		requireTerraform(t, &list.Items[idx], "the terraform manager should be listed")

		retrieved.Spec.Equal = []string{"instance", "job"}
		updated, err := client.Update(ctx, retrieved, resource.UpdateOptions{})
		require.NoError(t, err)
		requireTerraform(t, updated, "update response should keep the terraform manager")

		retrieved, err = client.Get(ctx, created.GetStaticMetadata().Identifier())
		require.NoError(t, err)
		requireTerraform(t, retrieved, "the terraform manager should survive an update")
		require.Equal(t, []string{"instance", "job"}, retrieved.Spec.Equal)
	})

	t.Run("provenance-only rule reads back with the classic manager", func(t *testing.T) {
		rule := newRule("mp-provenance-only", nil)
		rule.SetProvenanceStatus(string(ngmodels.ProvenanceAPI))
		created, err := client.Create(ctx, rule, resource.CreateOptions{})
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = client.Delete(ctx, created.GetStaticMetadata().Identifier(), resource.DeleteOptions{})
		})

		retrieved, err := client.Get(ctx, created.GetStaticMetadata().Identifier())
		require.NoError(t, err)
		require.Equal(t, string(ngmodels.ProvenanceAPI), retrieved.GetProvenanceStatus())
		require.Equal(t, string(utils.ManagerKindClassicAPI), retrieved.Annotations[utils.AnnoKeyManagerKind]) //nolint:staticcheck
		require.Empty(t, retrieved.Annotations[utils.AnnoKeyManagerIdentity])
	})
}

func createWildcardPermission(actions ...string) resourcepermissions.SetResourcePermissionCommand {
	return resourcepermissions.SetResourcePermissionCommand{
		Actions:           actions,
		Resource:          "inhibition-rules",
		ResourceAttribute: "uid",
		ResourceID:        "*",
	}
}
