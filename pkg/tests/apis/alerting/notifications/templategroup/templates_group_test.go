package templateGroup

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/api/errors"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/grafana/alerting/templates"
	"github.com/grafana/grafana-app-sdk/resource"

	"github.com/grafana/grafana/apps/alerting/notifications/pkg/apis/alertingnotifications/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/ngalert/api/tooling/definitions"
	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
	v1model "github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1"
	"github.com/grafana/grafana/pkg/services/ngalert/store/provenance"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/tests/api/alerting"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/apis/alerting/notifications/common"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/tests/testsuite"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestMain(m *testing.M) {
	testsuite.Run(m)
}

func getTestHelper(t *testing.T) *apis.K8sTestHelper {
	return apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{})
}

func TestIntegrationResourceIdentifier(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	ctx := t.Context()
	helper := getTestHelper(t)
	client, err := v1beta1.NewTemplateGroupClientFromGenerator(helper.Org1.Admin.GetClientRegistry())
	require.NoError(t, err)

	newTemplate := &v1beta1.TemplateGroup{
		ObjectMeta: v1.ObjectMeta{
			Namespace: "default",
		},
		Spec: v1beta1.TemplateGroupSpec{
			Title:   "templateGroup",
			Content: `{{ define "test" }} test {{ end }}`,
			Kind:    v1beta1.TemplateGroupTemplateKindGrafana,
		},
	}

	t.Run("create should fail if object name is not a valid UID", func(t *testing.T) {
		for _, name := range []string{"Upper_Case", "with:colon", strings.Repeat("a", 41)} {
			template := newTemplate.Copy().(*v1beta1.TemplateGroup)
			template.Name = name
			_, err := client.Create(ctx, template, resource.CreateOptions{})
			assert.Error(t, err, name)
			require.Truef(t, errors.IsBadRequest(err), "Expected BadRequest for %q but got %s", name, err)
		}
	})

	t.Run("create should fail if object name is the name of the default template", func(t *testing.T) {
		template := newTemplate.Copy().(*v1beta1.TemplateGroup)
		template.Name = templates.DefaultTemplateName
		_, err := client.Create(ctx, template, resource.CreateOptions{})
		assert.Error(t, err)
		require.Truef(t, errors.IsBadRequest(err), "Expected BadRequest but got %s", err)
	})

	t.Run("create should use the object name that is specified", func(t *testing.T) {
		template := newTemplate.Copy().(*v1beta1.TemplateGroup)
		template.Name = "chosen-name"
		template.Spec.Title = "chosenTemplateGroup"
		actual, err := client.Create(ctx, template, resource.CreateOptions{})
		require.NoError(t, err)
		require.Equal(t, "chosen-name", actual.Name)

		t.Run("and fail if it is used by another template", func(t *testing.T) {
			duplicate := newTemplate.Copy().(*v1beta1.TemplateGroup)
			duplicate.Name = "chosen-name"
			duplicate.Spec.Title = "anotherTemplateGroup"
			_, err := client.Create(ctx, duplicate, resource.CreateOptions{})
			require.Error(t, err)
			require.Truef(t, errors.IsConflict(err), "Expected Conflict but got %s", err)
		})
	})

	var resourceID resource.Identifier
	t.Run("create should succeed and provide resource name", func(t *testing.T) {
		actual, err := client.Create(ctx, newTemplate, resource.CreateOptions{})
		require.NoError(t, err)
		require.NotEmptyf(t, actual.Name, "Resource name should not be empty")
		require.NotEmptyf(t, actual.UID, "Resource UID should not be empty")
		resourceID = actual.GetStaticMetadata().Identifier()
	})

	var existingTemplateGroup *v1beta1.TemplateGroup
	t.Run("resource should be available by the identifier", func(t *testing.T) {
		actual, err := client.Get(ctx, resourceID)
		require.NoError(t, err)
		require.NotEmptyf(t, actual.Name, "Resource name should not be empty")
		require.Equal(t, newTemplate.Spec, actual.Spec)
		existingTemplateGroup = actual
	})

	t.Run("update should rename template and keep its name if the title in the specification changes", func(t *testing.T) {
		if existingTemplateGroup == nil {
			t.Skip()
		}
		updated := existingTemplateGroup.Copy().(*v1beta1.TemplateGroup)
		updated.Spec.Title = "another-templateGroup"
		actual, err := client.Update(ctx, updated, resource.UpdateOptions{})
		require.NoError(t, err)
		require.Equal(t, updated.Spec, actual.Spec)
		require.Equalf(t, updated.Name, actual.Name, "Update should keep the resource name but it changed")

		resource, err := client.Get(ctx, actual.GetStaticMetadata().Identifier())
		require.NoError(t, err)
		require.Equal(t, actual, resource)

		existingTemplateGroup = actual
	})

	t.Run("update should fail if the title in the specification is the title of another template", func(t *testing.T) {
		if existingTemplateGroup == nil {
			t.Skip()
		}
		updated := existingTemplateGroup.Copy().(*v1beta1.TemplateGroup)
		updated.Spec.Title = "chosenTemplateGroup"
		_, err := client.Update(ctx, updated, resource.UpdateOptions{})
		require.Error(t, err)
		require.Truef(t, errors.IsBadRequest(err), "expected bad request but got %s", err)

		actual, err := client.Get(ctx, existingTemplateGroup.GetStaticMetadata().Identifier())
		require.NoError(t, err)
		require.Equal(t, existingTemplateGroup.Spec, actual.Spec, "the template must not be changed")
	})

	var defaultTemplateGroup *v1beta1.TemplateGroup
	t.Run("default template should be available by the identifier", func(t *testing.T) {
		actual, err := client.Get(ctx, resource.Identifier{Namespace: apis.DefaultNamespace, Name: templates.DefaultTemplateName})
		require.NoError(t, err)
		require.NotEmptyf(t, actual.Name, "Resource name should not be empty")

		defaultDefn, err := templates.DefaultTemplate(templates.DefaultTemplatesToOmit)
		require.NoError(t, err)
		require.Equal(t, v1beta1.TemplateGroupSpec{
			Title:   v1beta1.DefaultTemplateTitle,
			Content: defaultDefn.Template,
			Kind:    v1beta1.TemplateGroupTemplateKindGrafana,
		}, actual.Spec)
		require.Equal(t, "system", actual.GetProvenanceStatus())
		defaultTemplateGroup = actual
	})

	var newTemplateWithOverlappingName *v1beta1.TemplateGroup
	t.Run("create with reserved default title should work", func(t *testing.T) {
		template := newTemplate.Copy().(*v1beta1.TemplateGroup)
		template.Spec.Title = defaultTemplateGroup.Spec.Title
		actual, err := client.Create(ctx, template, resource.CreateOptions{})
		require.NoError(t, err)
		require.NotEmptyf(t, actual.Name, "Resource name should not be empty")
		require.NotEmptyf(t, actual.UID, "Resource UID should not be empty")
		newTemplateWithOverlappingName = actual
	})

	t.Run("default template should not be available by calculated UID", func(t *testing.T) {
		actual, err := client.Get(ctx, newTemplateWithOverlappingName.GetStaticMetadata().Identifier())
		require.NoError(t, err)
		require.NotEmptyf(t, actual.Name, "Resource name should not be empty")

		require.Equal(t, newTemplateWithOverlappingName.Spec, actual.Spec) // This is the new template, not the default one.
	})

	t.Run("resource is addressed by its name and not by the title of another", func(t *testing.T) {
		target, err := client.Create(ctx, newTemplate.Copy().(*v1beta1.TemplateGroup), resource.CreateOptions{})
		require.NoError(t, err)

		// A template that is titled with the name of the first one.
		decoy := newTemplate.Copy().(*v1beta1.TemplateGroup)
		decoy.Spec.Title = target.Name
		decoy, err = client.Create(ctx, decoy, resource.CreateOptions{})
		require.NoError(t, err)

		actual, err := client.Get(ctx, target.GetStaticMetadata().Identifier())
		require.NoError(t, err)
		require.Equal(t, target.Name, actual.Name)
		require.Equal(t, target.Spec.Title, actual.Spec.Title)

		require.NoError(t, client.Delete(ctx, target.GetStaticMetadata().Identifier(), resource.DeleteOptions{}))

		_, err = client.Get(ctx, target.GetStaticMetadata().Identifier())
		require.Truef(t, errors.IsNotFound(err), "Expected NotFound but got %s", err)
		actual, err = client.Get(ctx, decoy.GetStaticMetadata().Identifier())
		require.NoError(t, err)
		require.Equal(t, decoy.Spec.Title, actual.Spec.Title)
	})
}

func TestIntegrationAccessControl(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	ctx := t.Context()
	helper := getTestHelper(t)

	org1 := helper.Org1

	type testCase struct {
		user      apis.User
		canRead   bool
		canUpdate bool
		canCreate bool
		canDelete bool
	}

	reader := helper.CreateUser("TemplatesReader", apis.Org1, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
		{
			Actions: []string{
				accesscontrol.ActionAlertingNotificationsTemplatesRead,
			},
		},
	})
	writer := helper.CreateUser("TemplatesWriter", "Org1", org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
		{
			Actions: []string{
				accesscontrol.ActionAlertingNotificationsTemplatesRead,
				accesscontrol.ActionAlertingNotificationsTemplatesWrite,
			},
		},
	})

	deleter := helper.CreateUser("TemplatesDeleter", apis.Org1, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
		{
			Actions: []string{
				accesscontrol.ActionAlertingNotificationsTemplatesRead,
				accesscontrol.ActionAlertingNotificationsTemplatesDelete,
			},
		},
	})

	testCases := []testCase{
		{
			user:      org1.Admin,
			canRead:   true,
			canUpdate: true,
			canCreate: true,
			canDelete: true,
		},
		{
			user:      org1.Editor,
			canRead:   true,
			canUpdate: true,
			canCreate: true,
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
			canCreate: true,
			canUpdate: true,
		},
		{
			user:      deleter,
			canRead:   true,
			canDelete: true,
		},
	}

	adminClient, err := v1beta1.NewTemplateGroupClientFromGenerator(org1.Admin.GetClientRegistry())
	require.NoError(t, err)

	for _, tc := range testCases {
		t.Run(fmt.Sprintf("user '%s'", tc.user.Identity.GetLogin()), func(t *testing.T) {
			client, err := v1beta1.NewTemplateGroupClientFromGenerator(tc.user.GetClientRegistry())
			require.NoError(t, err)

			var expected = &v1beta1.TemplateGroup{
				ObjectMeta: v1.ObjectMeta{
					Namespace: "default",
				},
				Spec: v1beta1.TemplateGroupSpec{
					Title:   fmt.Sprintf("template-group-1-%s", tc.user.Identity.GetLogin()),
					Content: `{{ define "test" }} test {{ end }}`,
					Kind:    v1beta1.TemplateGroupTemplateKindGrafana,
				},
			}
			expected.SetProvenanceStatus("")
			d, err := json.Marshal(expected)
			require.NoError(t, err)

			if tc.canCreate {
				t.Run("should be able to create template group", func(t *testing.T) {
					actual, err := client.Create(ctx, expected, resource.CreateOptions{})
					require.NoErrorf(t, err, "Payload %s", string(d))
					require.Equal(t, expected.Spec, actual.Spec)

					t.Run("should fail if already exists", func(t *testing.T) {
						_, err := client.Create(ctx, actual, resource.CreateOptions{})
						require.Truef(t, errors.IsBadRequest(err), "expected bad request but got %s", err)
					})

					expected = actual
				})
			} else {
				t.Run("should be forbidden to create", func(t *testing.T) {
					_, err := client.Create(ctx, expected, resource.CreateOptions{})
					require.Truef(t, errors.IsForbidden(err), "Payload %s", string(d))
				})

				// create resource to proceed with other tests
				expected, err = adminClient.Create(ctx, expected, resource.CreateOptions{})
				require.NoErrorf(t, err, "Payload %s", string(d))
				require.NotNil(t, expected)
			}

			if tc.canRead {
				t.Run("should be able to list template groups", func(t *testing.T) {
					list, err := client.List(ctx, apis.DefaultNamespace, resource.ListOptions{})
					require.NoError(t, err)
					require.Len(t, list.Items, 2) // Includes default template.
				})

				t.Run("should be able to read template group by resource identifier", func(t *testing.T) {
					got, err := client.Get(ctx, expected.GetStaticMetadata().Identifier())
					require.NoError(t, err)
					require.Equal(t, expected.Spec, got.Spec)

					t.Run("should get NotFound if resource does not exist", func(t *testing.T) {
						_, err := client.Get(ctx, resource.Identifier{Namespace: apis.DefaultNamespace, Name: "Notfound"})
						require.Truef(t, errors.IsNotFound(err), "Should get NotFound error but got: %s", err)
					})
				})
			} else {
				t.Run("should be forbidden to list template groups", func(t *testing.T) {
					_, err := client.List(ctx, apis.DefaultNamespace, resource.ListOptions{})
					require.Truef(t, errors.IsForbidden(err), "should get Forbidden error but got %s", err)
				})

				t.Run("should be forbidden to read template group by name", func(t *testing.T) {
					_, err := client.Get(ctx, expected.GetStaticMetadata().Identifier())
					require.Truef(t, errors.IsForbidden(err), "should get Forbidden error but got %s", err)

					t.Run("should get forbidden even if name does not exist", func(t *testing.T) {
						_, err := client.Get(ctx, resource.Identifier{Namespace: apis.DefaultNamespace, Name: "Notfound"})
						require.Truef(t, errors.IsForbidden(err), "should get Forbidden error but got %s", err)
					})
				})
			}

			updatedExpected := expected.Copy().(*v1beta1.TemplateGroup)
			updatedExpected.Spec.Content = `{{ define "another-test" }} test {{ end }}`

			d, err = json.Marshal(updatedExpected)
			require.NoError(t, err)

			if tc.canUpdate {
				t.Run("should be able to update template group", func(t *testing.T) {
					updated, err := client.Update(ctx, updatedExpected, resource.UpdateOptions{})
					require.NoErrorf(t, err, "Payload %s", string(d))

					expected = updated

					t.Run("should get NotFound if name does not exist", func(t *testing.T) {
						up := updatedExpected.Copy().(*v1beta1.TemplateGroup)
						up.Name = "notFound"
						_, err := client.Update(ctx, up, resource.UpdateOptions{})
						require.Truef(t, errors.IsNotFound(err), "Should get NotFound error but got: %s", err)
					})
				})
			} else {
				t.Run("should be forbidden to update template group", func(t *testing.T) {
					_, err := client.Update(ctx, updatedExpected, resource.UpdateOptions{})
					require.Truef(t, errors.IsForbidden(err), "should get Forbidden error but got %s", err)

					t.Run("should get forbidden even if resource does not exist", func(t *testing.T) {
						up := updatedExpected.Copy().(*v1beta1.TemplateGroup)
						up.Name = "notFound"
						_, err := client.Update(ctx, up, resource.UpdateOptions{
							ResourceVersion: up.ResourceVersion,
						})
						require.Truef(t, errors.IsForbidden(err), "should get Forbidden error but got %s", err)
					})
				})
			}

			deleteOptions := v1.DeleteOptions{Preconditions: &v1.Preconditions{ResourceVersion: new(expected.ResourceVersion)}}
			oldClient := common.NewTemplateGroupClient(t, tc.user) // TODO replace with normal client once delete is fixed
			if tc.canDelete {
				t.Run("should be able to delete template group", func(t *testing.T) {
					err := oldClient.Delete(ctx, expected.GetStaticMetadata().Identifier().Name, deleteOptions)
					require.NoError(t, err)

					t.Run("should get NotFound if name does not exist", func(t *testing.T) {
						err := oldClient.Delete(ctx, "notfound", v1.DeleteOptions{})
						require.Truef(t, errors.IsNotFound(err), "Should get NotFound error but got: %s", err)
					})
				})
			} else {
				t.Run("should be forbidden to delete template group", func(t *testing.T) {
					err := oldClient.Delete(ctx, expected.GetStaticMetadata().Identifier().Name, deleteOptions)
					require.Truef(t, errors.IsForbidden(err), "should get Forbidden error but got %s", err)

					t.Run("should be forbidden even if resource does not exist", func(t *testing.T) {
						err := oldClient.Delete(ctx, "notfound", v1.DeleteOptions{})
						require.Truef(t, errors.IsForbidden(err), "should get Forbidden error but got %s", err)
					})
				})
				require.NoError(t, adminClient.Delete(ctx, expected.GetStaticMetadata().Identifier(), resource.DeleteOptions{}))
			}

			if tc.canRead {
				t.Run("should get list with just default template if no template groups", func(t *testing.T) {
					list, err := client.List(ctx, apis.DefaultNamespace, resource.ListOptions{})
					require.NoError(t, err)
					require.Len(t, list.Items, 1)
					require.Equal(t, templates.DefaultTemplateName, list.Items[0].Name)
				})
			}
		})
	}
}

func TestIntegrationProvisioning(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	ctx := t.Context()
	helper := getTestHelper(t)

	// writer has resource write actions but NO provenance set-status permission.
	writer := helper.CreateUser("TemplatesWriter", apis.Org1, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
		{
			Actions: []string{
				accesscontrol.ActionAlertingNotificationsTemplatesRead,
				accesscontrol.ActionAlertingNotificationsTemplatesWrite,
				accesscontrol.ActionAlertingNotificationsTemplatesDelete,
			},
		},
	})
	writerClient, err := v1beta1.NewTemplateGroupClientFromGenerator(writer.GetClientRegistry())
	require.NoError(t, err)

	// provisioner has the same write actions PLUS provenance set-status permission.
	provisioner := helper.CreateUser("TemplatesProvisioner", apis.Org1, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
		{
			Actions: []string{
				accesscontrol.ActionAlertingNotificationsTemplatesRead,
				accesscontrol.ActionAlertingNotificationsTemplatesWrite,
				accesscontrol.ActionAlertingNotificationsTemplatesDelete,
				accesscontrol.ActionAlertingProvisioningSetStatus,
			},
		},
	})
	provisionerClient, err := v1beta1.NewTemplateGroupClientFromGenerator(provisioner.GetClientRegistry())
	require.NoError(t, err)

	newTemplate := func(title string) *v1beta1.TemplateGroup {
		return &v1beta1.TemplateGroup{
			ObjectMeta: v1.ObjectMeta{
				Namespace: "default",
			},
			Spec: v1beta1.TemplateGroupSpec{
				Title:   title,
				Content: `{{ define "` + title + `" }} test {{ end }}`,
				Kind:    v1beta1.TemplateGroupTemplateKindGrafana,
			},
		}
	}

	t.Run("create", func(t *testing.T) {
		t.Run("writer can create without provenance", func(t *testing.T) {
			created, err := writerClient.Create(ctx, newTemplate("writer-create-no-prov"), resource.CreateOptions{})
			require.NoError(t, err)
			require.Empty(t, created.GetProvenanceStatus())
			require.NoError(t, writerClient.Delete(ctx, created.GetStaticMetadata().Identifier(), resource.DeleteOptions{}))
		})

		t.Run("writer cannot create with provenance set", func(t *testing.T) {
			tmpl := newTemplate("writer-create-with-prov")
			tmpl.SetProvenanceStatus(string(ngmodels.ProvenanceAPI))
			_, err := writerClient.Create(ctx, tmpl, resource.CreateOptions{})
			require.Truef(t, errors.IsForbidden(err), "should get Forbidden error but got %s", err)
		})

		t.Run("provisioner can create with provenance", func(t *testing.T) {
			tmpl := newTemplate("provisioner-create-with-prov")
			tmpl.SetProvenanceStatus(string(ngmodels.ProvenanceAPI))
			created, err := provisionerClient.Create(ctx, tmpl, resource.CreateOptions{})
			require.NoError(t, err)
			require.Equal(t, string(ngmodels.ProvenanceAPI), created.GetProvenanceStatus())
			require.NoError(t, provisionerClient.Delete(ctx, created.GetStaticMetadata().Identifier(), resource.DeleteOptions{}))
		})
	})

	t.Run("update", func(t *testing.T) {
		// Setup: one unprovisioned and one provisioned resource.
		unprov, err := writerClient.Create(ctx, newTemplate("update-unprov"), resource.CreateOptions{})
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = provisionerClient.Delete(context.WithoutCancel(ctx), unprov.GetStaticMetadata().Identifier(), resource.DeleteOptions{})
		})

		provTmpl := newTemplate("update-prov")
		provTmpl.SetProvenanceStatus(string(ngmodels.ProvenanceAPI))
		prov, err := provisionerClient.Create(ctx, provTmpl, resource.CreateOptions{})
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = provisionerClient.Delete(context.WithoutCancel(ctx), prov.GetStaticMetadata().Identifier(), resource.DeleteOptions{})
		})

		t.Run("writer can update resource without provenance", func(t *testing.T) {
			current, err := writerClient.Get(ctx, unprov.GetStaticMetadata().Identifier())
			require.NoError(t, err)
			updated := current.Copy().(*v1beta1.TemplateGroup)
			updated.Spec.Content = `{{ define "update-unprov-v2" }} updated {{ end }}`
			_, err = writerClient.Update(ctx, updated, resource.UpdateOptions{})
			require.NoError(t, err)
		})

		t.Run("writer cannot set provenance on existing resource", func(t *testing.T) {
			current, err := writerClient.Get(ctx, unprov.GetStaticMetadata().Identifier())
			require.NoError(t, err)
			updated := current.Copy().(*v1beta1.TemplateGroup)
			updated.SetProvenanceStatus(string(ngmodels.ProvenanceAPI))
			_, err = writerClient.Update(ctx, updated, resource.UpdateOptions{})
			require.Truef(t, errors.IsForbidden(err), "should get Forbidden error but got %s", err)
		})

		t.Run("writer cannot update provisioned resource", func(t *testing.T) {
			current, err := provisionerClient.Get(ctx, prov.GetStaticMetadata().Identifier())
			require.NoError(t, err)
			updated := current.Copy().(*v1beta1.TemplateGroup)
			updated.Spec.Content = `{{ define "update-prov-v2" }} updated {{ end }}`
			_, err = writerClient.Update(ctx, updated, resource.UpdateOptions{})
			require.Truef(t, errors.IsForbidden(err), "should get Forbidden error but got %s", err)
		})

		t.Run("provisioner can set provenance on existing resource", func(t *testing.T) {
			current, err := provisionerClient.Get(ctx, unprov.GetStaticMetadata().Identifier())
			require.NoError(t, err)
			updated := current.Copy().(*v1beta1.TemplateGroup)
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
			updated := current.Copy().(*v1beta1.TemplateGroup)
			updated.Spec.Content = `{{ define "update-prov-v3" }} updated {{ end }}`
			_, err = provisionerClient.Update(ctx, updated, resource.UpdateOptions{})
			require.NoError(t, err)
		})
	})

	t.Run("delete", func(t *testing.T) {
		t.Run("writer can delete resource without provenance", func(t *testing.T) {
			created, err := writerClient.Create(ctx, newTemplate("delete-unprov"), resource.CreateOptions{})
			require.NoError(t, err)
			err = writerClient.Delete(ctx, created.GetStaticMetadata().Identifier(), resource.DeleteOptions{})
			require.NoError(t, err)
		})

		t.Run("writer cannot delete provisioned resource", func(t *testing.T) {
			tmpl := newTemplate("delete-prov-forbidden")
			tmpl.SetProvenanceStatus(string(ngmodels.ProvenanceAPI))
			created, err := provisionerClient.Create(ctx, tmpl, resource.CreateOptions{})
			require.NoError(t, err)
			t.Cleanup(func() {
				_ = provisionerClient.Delete(context.WithoutCancel(ctx), created.GetStaticMetadata().Identifier(), resource.DeleteOptions{})
			})
			err = writerClient.Delete(ctx, created.GetStaticMetadata().Identifier(), resource.DeleteOptions{})
			require.Truef(t, errors.IsForbidden(err), "should get Forbidden error but got %s", err)
		})

		t.Run("provisioner can delete provisioned resource", func(t *testing.T) {
			tmpl := newTemplate("delete-prov-ok")
			tmpl.SetProvenanceStatus(string(ngmodels.ProvenanceAPI))
			created, err := provisionerClient.Create(ctx, tmpl, resource.CreateOptions{})
			require.NoError(t, err)
			err = provisionerClient.Delete(ctx, created.GetStaticMetadata().Identifier(), resource.DeleteOptions{})
			require.NoError(t, err)
		})
	})
}

func TestIntegrationOptimisticConcurrency(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	ctx := t.Context()
	helper := getTestHelper(t)

	adminClient, err := v1beta1.NewTemplateGroupClientFromGenerator(helper.Org1.Admin.GetClientRegistry())
	require.NoError(t, err)
	oldClient := common.NewTemplateGroupClient(t, helper.Org1.Admin)
	template := v1beta1.TemplateGroup{
		ObjectMeta: v1.ObjectMeta{
			Namespace: "default",
		},
		Spec: v1beta1.TemplateGroupSpec{
			Title:   "template-group-1",
			Content: `{{ define "test" }} test {{ end }}`,
			Kind:    v1beta1.TemplateGroupTemplateKindGrafana,
		},
	}

	created, err := adminClient.Create(ctx, &template, resource.CreateOptions{})
	require.NoError(t, err)
	require.NotNil(t, created)
	require.NotEmpty(t, created.ResourceVersion)

	t.Run("should forbid if version does not match", func(t *testing.T) {
		updated := created.Copy().(*v1beta1.TemplateGroup)
		_, err := adminClient.Update(ctx, updated, resource.UpdateOptions{
			ResourceVersion: "test",
		})
		require.Truef(t, errors.IsConflict(err), "should get Forbidden error but got %s", err)
	})
	t.Run("should update if version matches", func(t *testing.T) {
		updated := created.Copy().(*v1beta1.TemplateGroup)
		updated.Spec.Content = `{{ define "test-another" }} test {{ end }}`
		actualUpdated, err := adminClient.Update(ctx, updated, resource.UpdateOptions{})
		require.NoError(t, err)
		require.EqualValues(t, updated.Spec, actualUpdated.Spec)
		require.NotEqual(t, updated.ResourceVersion, actualUpdated.ResourceVersion)
	})
	t.Run("should update if version is empty", func(t *testing.T) {
		updated := created.Copy().(*v1beta1.TemplateGroup)
		updated.ResourceVersion = ""
		updated.Spec.Content = `{{ define "test-another-2" }} test {{ end }}`

		actualUpdated, err := adminClient.Update(ctx, updated, resource.UpdateOptions{})
		require.NoError(t, err)
		require.EqualValues(t, updated.Spec, actualUpdated.Spec)
		require.NotEqual(t, created.ResourceVersion, actualUpdated.ResourceVersion)
	})
	t.Run("should fail to delete if version does not match", func(t *testing.T) {
		actual, err := adminClient.Get(ctx, created.GetStaticMetadata().Identifier())
		require.NoError(t, err)

		err = oldClient.Delete(ctx, actual.GetStaticMetadata().Identifier().Name, v1.DeleteOptions{
			Preconditions: &v1.Preconditions{
				ResourceVersion: new("something"),
			},
		})
		require.Truef(t, errors.IsConflict(err), "should get Forbidden error but got %s", err)
	})
	t.Run("should succeed if version matches", func(t *testing.T) {
		actual, err := adminClient.Get(ctx, created.GetStaticMetadata().Identifier())
		require.NoError(t, err)

		err = oldClient.Delete(ctx, actual.GetStaticMetadata().Identifier().Name, v1.DeleteOptions{
			Preconditions: &v1.Preconditions{
				ResourceVersion: new(actual.ResourceVersion),
			},
		})
		require.NoError(t, err)
	})
	t.Run("should succeed if version is empty", func(t *testing.T) {
		actual, err := adminClient.Create(ctx, &template, resource.CreateOptions{})
		require.NoError(t, err)

		err = oldClient.Delete(ctx, actual.GetStaticMetadata().Identifier().Name, v1.DeleteOptions{
			Preconditions: &v1.Preconditions{
				ResourceVersion: new(actual.ResourceVersion),
			},
		})
		require.NoError(t, err)
	})
}

func TestIntegrationPatch(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	ctx := t.Context()
	helper := getTestHelper(t)

	adminClient, err := v1beta1.NewTemplateGroupClientFromGenerator(helper.Org1.Admin.GetClientRegistry())
	require.NoError(t, err)

	template := v1beta1.TemplateGroup{
		ObjectMeta: v1.ObjectMeta{
			Namespace: "default",
		},
		Spec: v1beta1.TemplateGroupSpec{
			Title:   "template-group",
			Content: `{{ define "test" }} test {{ end }}`,
			Kind:    v1beta1.TemplateGroupTemplateKindGrafana,
		},
	}

	current, err := adminClient.Create(ctx, &template, resource.CreateOptions{})
	require.NoError(t, err)
	oldClient := common.NewTemplateGroupClient(t, helper.Org1.Admin)

	require.NotNil(t, current)
	require.NotEmpty(t, current.ResourceVersion)

	t.Run("should patch with merge patch", func(t *testing.T) {
		patch := `{
             "spec": {
                 "content" : "{{ define \"test-another\" }} test {{ end }}"
             }
		 }`

		result, err := oldClient.Patch(ctx, current.GetStaticMetadata().Identifier().Name, types.MergePatchType, []byte(patch), v1.PatchOptions{})
		require.NoError(t, err)
		require.Equal(t, `{{ define "test-another" }} test {{ end }}`, result.Spec.Content)
		current = result
	})

	t.Run("should patch with json patch", func(t *testing.T) {
		expected := `{{ define "test-json-patch" }} test {{ end }}`

		patch := []resource.PatchOperation{
			{
				Operation: "replace",
				Path:      "/spec/content",
				Value:     expected,
			},
		}

		result, err := adminClient.Patch(ctx, current.GetStaticMetadata().Identifier(), resource.PatchRequest{Operations: patch}, resource.PatchOptions{})
		require.NoError(t, err)
		expectedSpec := current.Spec
		expectedSpec.Content = expected
		require.EqualValues(t, expectedSpec, result.Spec)
		current = result
	})
}

func TestIntegrationListSelector(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	ctx := t.Context()
	helper := getTestHelper(t)
	adminClient, err := v1beta1.NewTemplateGroupClientFromGenerator(helper.Org1.Admin.GetClientRegistry())
	require.NoError(t, err)

	template1 := &v1beta1.TemplateGroup{
		ObjectMeta: v1.ObjectMeta{
			Namespace: "default",
		},
		Spec: v1beta1.TemplateGroupSpec{
			Title:   "test1",
			Content: `{{ define "test1" }} test {{ end }}`,
			Kind:    v1beta1.TemplateGroupTemplateKindGrafana,
		},
	}
	template1, err = adminClient.Create(ctx, template1, resource.CreateOptions{})
	require.NoError(t, err)

	template2 := &v1beta1.TemplateGroup{
		ObjectMeta: v1.ObjectMeta{
			Namespace: "default",
		},
		Spec: v1beta1.TemplateGroupSpec{
			Title:   "test2",
			Content: `{{ define "test2" }} test {{ end }}`,
			Kind:    v1beta1.TemplateGroupTemplateKindGrafana,
		},
	}
	template2, err = adminClient.Create(ctx, template2, resource.CreateOptions{})
	require.NoError(t, err)
	env := helper.GetEnv()
	db := provenance.ProvideProvenanceStore(env.FeatureToggles, env.SQLStore)
	require.NoError(t, db.SetProvenance(ctx, &v1model.TemplateGroup{
		Title: template2.Spec.Title,
	}, helper.Org1.Admin.Identity.GetOrgID(), "API"))
	template2, err = adminClient.Get(ctx, template2.GetStaticMetadata().Identifier())

	require.NoError(t, err)

	tmpls, err := adminClient.List(ctx, apis.DefaultNamespace, resource.ListOptions{})
	require.NoError(t, err)
	require.Len(t, tmpls.Items, 3) // Includes default template.

	t.Run("should filter by template name", func(t *testing.T) {
		t.Skip("disabled until app installer supports it") // TODO revisit when custom field selectors are supported
		list, err := adminClient.List(ctx, apis.DefaultNamespace, resource.ListOptions{
			FieldSelectors: []string{"spec.title=" + template1.Spec.Title},
		})
		require.NoError(t, err)
		require.Len(t, list.Items, 1)
		require.Equal(t, template1.Name, list.Items[0].Name)
	})

	t.Run("should filter by template metadata name", func(t *testing.T) {
		list, err := adminClient.List(ctx, apis.DefaultNamespace, resource.ListOptions{
			FieldSelectors: []string{"metadata.name=" + template2.Name},
		})
		require.NoError(t, err)
		require.Len(t, list.Items, 1)
		require.Equal(t, template2.Name, list.Items[0].Name)
	})

	t.Run("should filter by multiple filters", func(t *testing.T) {
		t.Skip("disabled until app installer supports it") // TODO revisit when custom field selectors are supported
		list, err := adminClient.List(ctx, apis.DefaultNamespace, resource.ListOptions{
			FieldSelectors: []string{fmt.Sprintf("metadata.name=%s,spec.title=%s", template2.Name, template2.Spec.Title)},
		})
		require.NoError(t, err)
		require.Len(t, list.Items, 1)
		require.Equal(t, template2.Name, list.Items[0].Name)
	})

	t.Run("should be empty when filter does not match", func(t *testing.T) {
		list, err := adminClient.List(ctx, apis.DefaultNamespace, resource.ListOptions{
			FieldSelectors: []string{fmt.Sprintf("metadata.name=%s", "unknown")},
		})
		require.NoError(t, err)
		require.Empty(t, list.Items)
	})

	t.Run("should filter by default template name", func(t *testing.T) {
		t.Skip("disabled until app installer supports it") // TODO revisit when custom field selectors are supported
		list, err := adminClient.List(ctx, apis.DefaultNamespace, resource.ListOptions{
			FieldSelectors: []string{"spec.title=" + v1beta1.DefaultTemplateTitle},
		})
		require.NoError(t, err)
		require.Len(t, list.Items, 1)
		require.Equal(t, templates.DefaultTemplateName, list.Items[0].Name)

		// Now just non-default templates
		list, err = adminClient.List(ctx, apis.DefaultNamespace, resource.ListOptions{
			FieldSelectors: []string{"spec.title!=" + v1beta1.DefaultTemplateTitle}},
		)
		require.NoError(t, err)
		require.Len(t, list.Items, 2)
		require.NotEqualf(t, templates.DefaultTemplateName, list.Items[0].Name, "Expected non-default template but got %s", list.Items[0].Name)
		require.NotEqualf(t, templates.DefaultTemplateName, list.Items[1].Name, "Expected non-default template but got %s", list.Items[1].Name)
	})
}

func TestIntegrationKinds(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	ctx := t.Context()
	helper := getTestHelper(t)
	client, err := v1beta1.NewTemplateGroupClientFromGenerator(helper.Org1.Admin.GetClientRegistry())
	require.NoError(t, err)

	newTemplate := &v1beta1.TemplateGroup{
		ObjectMeta: v1.ObjectMeta{
			Namespace: "default",
		},
		Spec: v1beta1.TemplateGroupSpec{
			Title:   "templateGroup",
			Content: `{{ define "test" }} test {{ end }}`,
			Kind:    v1beta1.TemplateGroupTemplateKindMimir,
		},
	}

	t.Run("should not let create Mimir template", func(t *testing.T) {
		_, err := client.Create(ctx, newTemplate, resource.CreateOptions{})
		require.Truef(t, errors.IsBadRequest(err), "expected bad request but got %s", err)
	})

	t.Run("should not let change kind", func(t *testing.T) {
		newTemplate.Spec.Kind = v1beta1.TemplateGroupTemplateKindGrafana
		created, err := client.Create(ctx, newTemplate, resource.CreateOptions{})
		require.NoError(t, err)

		created.Spec.Kind = v1beta1.TemplateGroupTemplateKindMimir
		_, err = client.Update(ctx, created, resource.UpdateOptions{})
		require.Truef(t, errors.IsBadRequest(err), "expected bad request but got %s", err)
	})
}

// TestIntegrationTemplateGroupManagerPropertiesRoundTrip verifies that ManagerProperties set via the
// k8s API survive a round-trip through legacy storage, and that templates provisioned through the
// legacy API keep their provenance and are exposed via k8s with the classic-API manager shim.
func TestIntegrationTemplateGroupManagerPropertiesRoundTrip(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	ctx := context.Background()
	helper := getTestHelper(t)

	adminClient, err := v1beta1.NewTemplateGroupClientFromGenerator(helper.Org1.Admin.GetClientRegistry())
	require.NoError(t, err)
	cliCfg := helper.Org1.Admin.NewRestConfig()
	legacyCli := alerting.NewAlertingLegacyAPIClient(helper.GetEnv().Server.HTTPServer.Listener.Addr().String(), cliCfg.Username, cliCfg.Password)

	t.Run("k8s ManagerKindTerraform survives round-trip through legacy storage", func(t *testing.T) {
		tmpl := &v1beta1.TemplateGroup{
			ObjectMeta: v1.ObjectMeta{
				Namespace: "default",
				Annotations: map[string]string{
					utils.AnnoKeyManagerKind:     string(utils.ManagerKindTerraform),
					utils.AnnoKeyManagerIdentity: "my-terraform-workspace",
				},
			},
			Spec: v1beta1.TemplateGroupSpec{
				Title:   "mp-terraform",
				Content: `{{ define "mp-terraform" }} test {{ end }}`,
				Kind:    v1beta1.TemplateGroupTemplateKindGrafana,
			},
		}
		created, err := adminClient.Create(ctx, tmpl, resource.CreateOptions{})
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = adminClient.Delete(ctx, created.GetStaticMetadata().Identifier(), resource.DeleteOptions{})
		})

		require.Equal(t, string(ngmodels.ProvenanceAPI), created.GetProvenanceStatus(), "create response provenance should reflect terraform->api mapping")
		require.Equal(t, string(utils.ManagerKindTerraform), created.Annotations[utils.AnnoKeyManagerKind])
		require.Equal(t, "my-terraform-workspace", created.Annotations[utils.AnnoKeyManagerIdentity])

		legacy, status, body := legacyCli.GetTemplateByNameWithStatus(t, created.Spec.Title)
		require.Equalf(t, http.StatusOK, status, body)
		require.Equal(t, definitions.Provenance(ngmodels.ProvenanceAPI), legacy.Provenance, "terraform manager should map to ProvenanceAPI in legacy API")

		retrieved, err := adminClient.Get(ctx, created.GetStaticMetadata().Identifier())
		require.NoError(t, err)
		require.Equal(t, string(utils.ManagerKindTerraform), retrieved.Annotations[utils.AnnoKeyManagerKind], "ManagerKindTerraform should survive a fresh read")
		require.Equal(t, "my-terraform-workspace", retrieved.Annotations[utils.AnnoKeyManagerIdentity], "manager identity should survive a fresh read")

		list, err := adminClient.List(ctx, "default", resource.ListOptions{})
		require.NoError(t, err)
		idx := slices.IndexFunc(list.Items, func(i v1beta1.TemplateGroup) bool { return i.Spec.Title == created.Spec.Title })
		require.GreaterOrEqual(t, idx, 0)
		require.Equal(t, string(utils.ManagerKindTerraform), list.Items[idx].Annotations[utils.AnnoKeyManagerKind], "ManagerKindTerraform should be present in list results")
	})

	t.Run("legacy ProvenanceAPI is persisted and maps to ManagerKindClassicAPI when read via k8s", func(t *testing.T) {
		const name = "mp-legacy-api"
		created, status, body := legacyCli.PutTemplateWithStatus(t, name, definitions.NotificationTemplateContent{
			Template: `{{ define "mp-legacy-api" }} test {{ end }}`,
		})
		require.Equalf(t, http.StatusAccepted, status, body)
		require.Equal(t, definitions.Provenance(ngmodels.ProvenanceAPI), created.Provenance)

		legacy, status, body := legacyCli.GetTemplateByNameWithStatus(t, name)
		require.Equalf(t, http.StatusOK, status, body)
		require.Equal(t, definitions.Provenance(ngmodels.ProvenanceAPI), legacy.Provenance, "legacy upsert should persist ProvenanceAPI")

		list, err := adminClient.List(ctx, "default", resource.ListOptions{})
		require.NoError(t, err)
		idx := slices.IndexFunc(list.Items, func(i v1beta1.TemplateGroup) bool { return i.Spec.Title == name })
		require.GreaterOrEqual(t, idx, 0, "legacy-created template should be listed via k8s")
		listed := list.Items[idx]
		t.Cleanup(func() {
			_ = adminClient.Delete(ctx, listed.GetStaticMetadata().Identifier(), resource.DeleteOptions{})
		})
		require.Equal(t, string(ngmodels.ProvenanceAPI), listed.GetProvenanceStatus())
		require.Equal(t, string(utils.ManagerKindClassicAPI), listed.Annotations[utils.AnnoKeyManagerKind]) //nolint:staticcheck

		got, err := adminClient.Get(ctx, listed.GetStaticMetadata().Identifier())
		require.NoError(t, err)
		require.Equal(t, string(utils.ManagerKindClassicAPI), got.Annotations[utils.AnnoKeyManagerKind]) //nolint:staticcheck
	})
}
