package repository

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-github/v82/github"
	ghmock "github.com/migueleliasweb/go-github-mock/src/mock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	dashboardV1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	folder "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	clientset "github.com/grafana/grafana/apps/provisioning/pkg/generated/clientset/versioned"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/infra/usagestats"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/apis/provisioning/common"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/util/testutil"
)

//nolint:gosec // Test RSA private key (generated for testing purposes only)
const testPrivateKeyPEM = "-----BEGIN RSA PRIVATE KEY-----\n" + // trufflehog:ignore
	`MIIEoQIBAAKCAQBn1MuM5hIfH6d3TNStI1ofWv/gcjQ4joi9cFijEwVLuPYkF1nD
KkSbaMGFUWiOTaB/H9fxmd/V2u04NlBY3av6m5T/sHfVSiEWAEUblh3cA34HVCmD
cqyyVty5HLGJJlSs2C7W2x7yUc9ImzyDBsyjpKOXuojJ9wN9a17D2cYU5WkXjoDC
4BHid61jn9WBTtPZXSgOdirwahNzxZQSIP7DA9T8yiZwIWPp5YesgsAPyQLCFPgM
s77xz/CEUnEYQ35zI/k/mQrwKdQ/ZP8xLwQohUID0BIxE7G5quL069RuuCZWZkoF
oPiZbp7HSryz1+19jD3rFT7eHGUYvAyCnXmXAgMBAAECggEADSs4Bc7ITZo+Kytb
bfol3AQ2n8jcRrANN7mgBE7NRSVYUouDnvUlbnCC2t3QXPwLdxQa11GkygLSQ2bg
GeVDgq1o4GUJTcvxFlFCcpU/hEANI/DQsxNAQ/4wUGoLOlHaO3HPvwBblHA70gGe
Ux/xpG+lMAFAiB0EHEwZ4M0mClBEOQv3NzaFTWuBHtIMS8eid7M1q5qz9+rCgZSL
KBBHo0OvUbajG4CWl8SM6LUYapASGg+U17E+4xA3npwpIdsk+CbtX+vvX324n4kn
0EkrJqCjv8M1KiCKAP+UxwP00ywxOg4PN+x+dHI/I7xBvEKe/x6BltVSdGA+PlUK
02wagQKBgQDF7gdQLFIagPH7X7dBP6qEGxj/Ck9Qdz3S1gotPkVeq+1/UtQijYZ1
j44up/0yB2B9P4kW091n+iWcyfoU5UwBua9dHvCZP3QH05LR1ZscUHxLGjDPBASt
l2xSq0hqqNWBspb1M0eCY0Yxi65iDkj3xsI2iN35BEb1FlWdR5KGvwKBgQCGS0ce
wASWbZIPU2UoKGOQkIJU6QmLy0KZbfYkpyfE8IxGttYVEQ8puNvDDNZWHNf+LP85
c8iV6SfnWiLmu1XkG2YmJFBCCAWgJ8Mq2XQD8E+a/xcaW3NqlcC5+I2czX367j3r
69wZSxRbzR+DCfOiIkrekJImwN183ZYy2cBbKQKBgFj86IrSMmO6H5Ft+j06u5ZD
fJyF7Rz3T3NwSgkHWzbyQ4ggHEIgsRg/36P4YSzSBj6phyAdRwkNfUWdxXMJmH+a
FU7frzqnPaqbJAJ1cBRt10QI1XLtkpDdaJVObvONTtjOC3LYiEkGCzQRYeiyFXpZ
AU51gJ8JnkFotjtNR4KPAoGAehVREDlLcl0lnN0ZZspgyPk2Im6/iOA9KTH3xBZZ
ZwWu4FIyiHA7spgk4Ep5R0ttZ9oMI3SIcw/EgONGOy8uw/HMiPwWIhEc3B2JpRiO
CU6bb7JalFFyuQBudiHoyxVcY5PVovWF31CLr3DoJr4TR9+Y5H/U/XnzYCIo+w1N
exECgYBFAGKYTIeGAvhIvD5TphLpbCyeVLBIq5hRyrdRY+6Iwqdr5PGvLPKwin5+
+4CDhWPW4spq8MYPCRiMrvRSctKt/7FhVGL2vE/0VY3TcLk14qLC+2+0lnPVgnYn
u5/wOyuHp1cIBnjeN41/pluOWFBHI9xLW3ExLtmYMiecJ8VdRA==
-----END RSA PRIVATE KEY-----`

func TestIntegrationProvisioning_CreatingAndGetting(t *testing.T) {
	helper := sharedHelper(t)
	createOptions := metav1.CreateOptions{FieldValidation: "Strict"}
	remote, local := common.StartPublicGitRemote(t, "creating-and-getting")
	githubURL := strings.TrimSuffix(remote.URL, ".git")
	head, err := local.Git("rev-parse", "HEAD")
	require.NoError(t, err)

	inputFiles := []struct {
		path   string
		values map[string]any
	}{
		{path: common.TestdataPath("github.json.tmpl"), values: map[string]any{"URL": githubURL, "Branch": "main", "Path": "grafana/", "WorkflowsJSON": `[]`}},
		{path: common.TestdataPath("local.json.tmpl"), values: map[string]any{"Path": helper.ProvisioningPath, "WorkflowsJSON": `[]`}},
	}

	for _, inputFile := range inputFiles {
		t.Run(inputFile.path, func(t *testing.T) {
			input := helper.RenderObject(t, inputFile.path, inputFile.values)
			name := common.MustNestedString(input.Object, "metadata", "name")

			_, err := helper.Repositories.Resource.Create(t.Context(), input, createOptions)
			require.NoError(t, err, "failed to create resource")

			output, err := helper.Repositories.Resource.Get(t.Context(), name, metav1.GetOptions{})
			require.NoError(t, err, "failed to read back resource")

			// Move encrypted token mutation
			token, found, err := unstructured.NestedString(output.Object, "secure", "token", "name")
			require.NoError(t, err, "secure token name is not a string")
			if found {
				require.True(t, strings.HasPrefix("inline-", token)) // name created automatically
				err = unstructured.SetNestedField(input.Object, token, "secure", "token", "name")
				require.NoError(t, err, "unable to copy secure token")
			}

			// Marshal as real objects to ",omitempty" values are tested properly
			expectedRepo := common.MustFromUnstructured[provisioning.Repository](t, input)
			returnedRepo := common.MustFromUnstructured[provisioning.Repository](t, output)
			require.Equal(t, expectedRepo.Spec, returnedRepo.Spec)

			// A viewer should be able to read the repository
			var statusCode int
			rsp := helper.ViewerREST.Get().
				Namespace("default").
				Resource("repositories").
				Name(name).
				Do(t.Context())
			require.NoError(t, rsp.Error(), "viewer should be able to read repository")
			rsp.StatusCode(&statusCode)
			require.Equal(t, http.StatusOK, statusCode)

			viewerOutput, err := rsp.Get()
			require.NoError(t, err, "should get repository object")
			viewerUnstruct, ok := viewerOutput.(*unstructured.Unstructured)
			require.True(t, ok, "expecting unstructured object")

			// Verify viewer gets the same repository data
			viewerRepo := common.MustFromUnstructured[provisioning.Repository](t, viewerUnstruct)
			require.Equal(t, expectedRepo.Spec, viewerRepo.Spec, "viewer should see same repository spec")

			// Viewer can see file listing
			rsp = helper.AdminREST.Get().
				Namespace("default").
				Resource("repositories").
				Name(name).
				Suffix("files/").
				Do(t.Context())
			require.NoError(t, rsp.Error())

			// Verify that we can list refs
			rsp = helper.AdminREST.Get().
				Namespace("default").
				Resource("repositories").
				Name(name).
				Suffix("refs").
				Do(t.Context())

			if expectedRepo.Spec.Type == provisioning.LocalRepositoryType {
				require.ErrorContains(t, rsp.Error(), "does not support versioned operations")
			} else {
				require.NoError(t, rsp.Error())
				refs := &provisioning.RefList{}
				err = rsp.Into(refs)
				require.NoError(t, err)
				require.True(t, len(refs.Items) >= 1, "should have at least one ref")

				var foundBranch bool
				for _, ref := range refs.Items {
					// FIXME: this assertion should be improved for all git types and take things from config
					if ref.Name == "main" {
						require.Equal(t, strings.TrimSpace(head), ref.Hash)
						require.Equal(t, githubURL+"/tree/main", ref.RefURL)
						foundBranch = true
					}
				}

				require.True(t, foundBranch, "branch should be found")
			}
		})
	}

	// Viewer can see settings listing
	t.Run("viewer has access to list", func(t *testing.T) {
		require.EventuallyWithT(t, func(collect *assert.CollectT) {
			settings := &provisioning.RepositoryViewList{}
			rsp := helper.ViewerREST.Get().
				Namespace("default").
				Suffix("settings").
				Do(t.Context())
			if !assert.NoError(collect, rsp.Error()) {
				return
			}

			err := rsp.Into(settings)
			if !assert.NoError(collect, err) {
				return
			}
			if !assert.Len(collect, settings.Items, len(inputFiles)) {
				return
			}

			for _, i := range settings.Items {
				switch i.Type {
				case provisioning.LocalRepositoryType:
					assert.Equal(collect, i.Path, helper.ProvisioningPath)
				case provisioning.GitHubRepositoryType:
					assert.Equal(collect, i.URL, githubURL)
					assert.Equal(collect, i.Path, "grafana/")
				default:
					assert.NotEmpty(collect, i.Path)
					assert.NotEmpty(collect, i.URL)
				}
			}

			// Verify default values
			if testinfra.IsEnterprise(t) {
				assert.ElementsMatch(collect, []provisioning.RepositoryType{
					provisioning.LocalRepositoryType,
					provisioning.GitRepositoryType,
					provisioning.GitHubRepositoryType,
					provisioning.BitbucketRepositoryType,
					provisioning.GitLabRepositoryType,
					provisioning.GitHubEnterpriseRepositoryType,
				}, settings.AvailableRepositoryTypes)
			} else {
				assert.ElementsMatch(collect, []provisioning.RepositoryType{
					provisioning.LocalRepositoryType,
					provisioning.GitRepositoryType,
					provisioning.GitHubRepositoryType,
				}, settings.AvailableRepositoryTypes)
			}
		}, time.Second*10, time.Millisecond*100, "Expected settings to match")
	})

	// Viewer can list repositories
	t.Run("viewer can list repositories", func(t *testing.T) {
		require.EventuallyWithT(t, func(collect *assert.CollectT) {
			rsp := helper.ViewerREST.Get().
				Namespace("default").
				Resource("repositories").
				Do(t.Context())
			if !assert.NoError(collect, rsp.Error(), "viewer should be able to list repositories") {
				return
			}

			repos := &unstructured.UnstructuredList{}
			err := rsp.Into(repos)
			if !assert.NoError(collect, err, "should parse repository list") {
				return
			}

			// Should see the repositories created in this test
			assert.Len(collect, repos.Items, len(inputFiles), "viewer should see all repositories")

			// Verify each repository has expected data
			for _, repo := range repos.Items {
				name := repo.GetName()
				assert.NotEmpty(collect, name, "repository should have a name")

				spec, found, err := unstructured.NestedMap(repo.Object, "spec")
				assert.NoError(collect, err, "should have spec")
				assert.True(collect, found, "spec should be found")
				assert.NotEmpty(collect, spec, "spec should not be empty")
			}
		}, time.Second*10, time.Millisecond*100, "Expected viewer to list repositories")
	})

	t.Run("Repositories are reported in stats", func(t *testing.T) {
		require.EventuallyWithT(t, func(collect *assert.CollectT) {
			report := apis.DoRequest(helper.K8sTestHelper, apis.RequestParams{
				Method: http.MethodGet,
				Path:   "/api/admin/usage-report-preview",
				User:   helper.Org1.Admin,
			}, &usagestats.Report{})

			stats := map[string]any{}
			for k, v := range report.Result.Metrics {
				if strings.HasPrefix(k, "stats.repository.") {
					stats[k] = v
				}
			}
			// Two read-only repositories (github + local), neither syncing, both
			// healthy. The github repo has no token, so it authenticates
			// anonymously; the local repo needs no auth.
			assert.Equal(collect, map[string]any{
				"stats.repository.count":                        2.0,
				"stats.repository.github.count":                 1.0,
				"stats.repository.local.count":                  1.0,
				"stats.repository.healthy.count":                2.0,
				"stats.repository.unhealthy.count":              0.0,
				"stats.repository.sync_enabled.count":           0.0,
				"stats.repository.read_only.count":              2.0,
				"stats.repository.webhook_disabled.count":       0.0,
				"stats.repository.workflow.write.count":         0.0,
				"stats.repository.workflow.branch.count":        0.0,
				"stats.repository.sync_target.folder.count":     2.0,
				"stats.repository.auth_method.anonymous.count":  1.0,
				"stats.repository.auth_method.none.count":       1.0,
				"stats.repository.ready_reason.available.count": 2.0,
			}, stats)
		}, time.Second*10, time.Millisecond*100, "Expected stats to match")
	})
}

func TestIntegrationProvisioning_ViewerSettings_CustomRepositoryTypes(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	var helper *common.ProvisioningTestHelper
	// Changing the repository types to check if users can override the default values
	if !testinfra.IsEnterprise(t) {
		helper = common.RunGrafana(t, common.WithRepositoryTypes([]string{"local", "github"}))
	} else {
		helper = common.RunGrafana(t, common.WithRepositoryTypes([]string{"local", "git", "github", "bitbucket", "githubEnterprise"}))
	}

	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		settings := &provisioning.RepositoryViewList{}
		rsp := helper.ViewerREST.Get().
			Namespace("default").
			Suffix("settings").
			Do(t.Context())
		if !assert.NoError(collect, rsp.Error()) {
			return
		}

		err := rsp.Into(settings)
		if !assert.NoError(collect, err) {
			return
		}

		// Verify default values
		if testinfra.IsEnterprise(t) {
			assert.ElementsMatch(collect, []provisioning.RepositoryType{
				provisioning.LocalRepositoryType,
				provisioning.GitRepositoryType,
				provisioning.GitHubRepositoryType,
				provisioning.BitbucketRepositoryType,
				provisioning.GitHubEnterpriseRepositoryType,
			}, settings.AvailableRepositoryTypes)
		} else {
			assert.ElementsMatch(collect, []provisioning.RepositoryType{
				provisioning.LocalRepositoryType,
				provisioning.GitHubRepositoryType,
			}, settings.AvailableRepositoryTypes)
		}
	}, time.Second*10, time.Millisecond*100, "Expected settings to match")
}

func TestIntegrationProvisioning_RepositoryValidation(t *testing.T) {
	helper := sharedHelper(t)

	for _, testCase := range []struct {
		name        string
		repo        *unstructured.Unstructured
		expectedErr string
	}{
		{
			name: "should succeed with valid local repository",
			repo: func() *unstructured.Unstructured {
				return helper.RenderObject(t, common.TestdataPath("local.json.tmpl"), map[string]any{
					"Name":          "valid-repo",
					"SyncEnabled":   true,
					"Path":          helper.ProvisioningPath,
					"WorkflowsJSON": `[]`,
				})
			}(),
		},
		{
			name: "should error if mutually exclusive finalizers are set",
			repo: func() *unstructured.Unstructured {
				localTmp := helper.RenderObject(t, common.TestdataPath("local.json.tmpl"), map[string]any{
					"Name":          "repo-with-invalid-finalizers",
					"SyncEnabled":   true,
					"Path":          helper.ProvisioningPath,
					"WorkflowsJSON": `[]`,
				})

				// Setting finalizers to trigger a failure
				localTmp.SetFinalizers([]string{
					repository.CleanFinalizer,
					repository.ReleaseOrphanResourcesFinalizer,
					repository.RemoveOrphanResourcesFinalizer,
				})

				return localTmp
			}(),
			expectedErr: "cannot have both remove and release orphan resources finalizers",
		},
		{
			name: "should error if branch options are set on a local repository",
			repo: &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": "provisioning.grafana.app/v0alpha1",
				"kind":       "Repository",
				"metadata": map[string]any{
					"name":      "local-repo-with-branch-options",
					"namespace": "default",
				},
				"spec": map[string]any{
					"title": "Local Repo With Branch Options",
					"type":  string(provisioning.LocalRepositoryType),
					"sync": map[string]any{
						"enabled": false,
						"target":  "folder",
					},
					"local": map[string]any{
						"path": helper.ProvisioningPath,
					},
					"branch": map[string]any{
						"nameTemplate": "{{title}}",
					},
					"workflows": []string{},
				},
			}},
			expectedErr: "branch options are not supported on local repositories",
		},
		{
			name: "should error if commit options are set on a local repository",
			repo: &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": "provisioning.grafana.app/v0alpha1",
				"kind":       "Repository",
				"metadata": map[string]any{
					"name":      "local-repo-with-commit-options",
					"namespace": "default",
				},
				"spec": map[string]any{
					"title": "Local Repo With Commit Options",
					"type":  string(provisioning.LocalRepositoryType),
					"sync": map[string]any{
						"enabled": false,
						"target":  "folder",
					},
					"local": map[string]any{
						"path": helper.ProvisioningPath,
					},
					"commit": map[string]any{
						"singleResourceMessageTemplate": "{{title}}",
					},
					"workflows": []string{},
				},
			}},
			expectedErr: "commit options are not supported on local repositories",
		},
		{
			name: "should error if pull request options are set on a local repository",
			repo: &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": "provisioning.grafana.app/v0alpha1",
				"kind":       "Repository",
				"metadata": map[string]any{
					"name":      "local-repo-with-pull-request-options",
					"namespace": "default",
				},
				"spec": map[string]any{
					"title": "Local Repo With Pull Request Options",
					"type":  string(provisioning.LocalRepositoryType),
					"sync": map[string]any{
						"enabled": false,
						"target":  "folder",
					},
					"local": map[string]any{
						"path": helper.ProvisioningPath,
					},
					"pullRequest": map[string]any{
						"titleTemplate": "{{title}}",
					},
					"workflows": []string{},
				},
			}},
			expectedErr: "pull request options are not supported on local repositories",
		},
		{
			name: "should error if pull request options are set on a git repository",
			repo: &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": "provisioning.grafana.app/v0alpha1",
				"kind":       "Repository",
				"metadata": map[string]any{
					"name":      "git-repo-with-pull-request-options",
					"namespace": "default",
				},
				"spec": map[string]any{
					"title": "Git Repo With Pull Request Options",
					"type":  string(provisioning.GitRepositoryType),
					"sync": map[string]any{
						"enabled": false,
						"target":  "folder",
					},
					"git": map[string]any{
						"url":    "https://github.com/grafana/grafana-git-sync-demo.git",
						"branch": "main",
					},
					"pullRequest": map[string]any{
						"titleTemplate": "{{title}}",
					},
					// Empty workflows to avoid the token/connection requirement
					"workflows": []string{},
				},
			}},
			expectedErr: "pull request options are not supported on git repositories",
		},
		{
			name: "should error if unknown finalizer is set",
			repo: func() *unstructured.Unstructured {
				localTmp := helper.RenderObject(t, common.TestdataPath("local.json.tmpl"), map[string]any{
					"Name":          "repo-with-unknown-finalizer",
					"SyncEnabled":   true,
					"Path":          helper.ProvisioningPath,
					"WorkflowsJSON": `[]`,
				})

				// Setting an unknown finalizer
				localTmp.SetFinalizers([]string{
					repository.CleanFinalizer,
					"unknown.finalizer.example.com",
				})

				return localTmp
			}(),
			expectedErr: "unknown finalizer: unknown.finalizer.example.com",
		},
		{
			name: "should succeed with repository with no token but referencing Connection",
			repo: &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": "provisioning.grafana.app/v0alpha1",
				"kind":       "Repository",
				"metadata": map[string]any{
					"name":      "repo-with-connection",
					"namespace": "default",
				},
				"spec": map[string]any{
					"title": "Repo With Connection",
					"type":  "github",
					"sync": map[string]any{
						"enabled": false,
						"target":  "folder",
					},
					"github": map[string]any{
						"url":    "https://github.com/grafana/grafana-git-sync-demo.git",
						"branch": "integration-test",
					},
					"connection": map[string]any{
						"name": "a-connection",
					},
					// Having workflows would normally trigger a secure.token check
					// But we should not do that as a connection is referenced
					"workflows": []string{
						string(provisioning.WriteWorkflow),
						string(provisioning.BranchWorkflow),
					},
				},
				// Missing secure.token
			}},
		},
		{
			name: "should accept a GH repo with empty branch",
			repo: &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": "provisioning.grafana.app/v0alpha1",
				"kind":       "Repository",
				"metadata": map[string]any{
					"name":      "repo-with-empty-branch",
					"namespace": "default",
				},
				"spec": map[string]any{
					"title": "Repo With Connection",
					"type":  "github",
					"sync": map[string]any{
						"enabled": false,
						"target":  "folder",
					},
					"github": map[string]any{
						"url": "https://github.com/a/path",
						// Empty branch!
						"branch": "",
					},
					// Empty workflows to not trigger a token check
					"workflows": []string{},
				},
				"secure": map[string]any{
					"token": map[string]any{
						"create": "someToken",
					},
				},
			}},
		},
		{
			name: "should accept GitHub Enterprise URL",
			repo: &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": "provisioning.grafana.app/v0alpha1",
				"kind":       "Repository",
				"metadata": map[string]any{
					"name":      "repo-github-enterprise",
					"namespace": "default",
				},
				"spec": map[string]any{
					"title": "GitHub Enterprise Repository",
					"type":  "github",
					"sync": map[string]any{
						"enabled": false,
						"target":  "folder",
					},
					"github": map[string]any{
						"url":    "https://github.enterprise.example.com/org/repo",
						"branch": "main",
					},
					"workflows": []string{},
				},
				"secure": map[string]any{
					"token": map[string]any{
						"create": "someToken",
					},
				},
			}},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := helper.Repositories.Resource.Create(t.Context(), testCase.repo, metav1.CreateOptions{})
			if testCase.expectedErr == "" {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
				assert.ErrorContains(t, err, testCase.expectedErr)
			}
		})
	}

	// Test Git repository path validation - repositories with duplicate or overlapping paths
	// can all be created successfully; nothing checks for path duplication.
	t.Run("Git repository path validation with sync enabled", func(t *testing.T) {
		baseURL := "https://github.com/grafana/test-repo-path-validation"

		pathTests := []struct {
			name string
			path string
		}{
			{name: "first repo with path 'demo/nested'", path: "demo/nested"},
			{name: "second repo with child path 'demo/nested/again'", path: "demo/nested/again"},
			{name: "third repo with parent path 'demo'", path: "demo"},
			{name: "fourth repo with nested child path 'demo/nested/again/two'", path: "demo/nested/again/two"},
			{name: "fifth repo with duplicate path 'demo/nested'", path: "demo/nested"},
		}

		for i, test := range pathTests {
			t.Run(test.name, func(t *testing.T) {
				repoName := fmt.Sprintf("git-path-test-%d", i+1)
				gitRepo := helper.RenderObject(t, common.TestdataPath("github.json.tmpl"), map[string]any{
					"Name":          repoName,
					"URL":           baseURL,
					"Path":          test.path,
					"SyncEnabled":   true,
					"SyncTarget":    "folder",
					"WorkflowsJSON": `[]`,
				})

				_, err := helper.Repositories.Resource.Create(t.Context(), gitRepo, metav1.CreateOptions{FieldValidation: "Strict"})
				require.NoError(t, err, "Expected success for repository with path: %s", test.path)
			})
		}
	})

	// Test that path conflicts are skipped when sync is disabled (wizard onboarding flow).
	// The wizard creates repositories without sync first, then the user configures the path
	// and enables sync in a later step. Conflict checks should only fire when sync is enabled.
	t.Run("Git repository path validation allows conflicting paths when sync is disabled", func(t *testing.T) {
		baseURL := "https://github.com/grafana/test-repo-path-sync-disabled"

		// Create an initial repo with sync disabled and a specific path
		firstRepo := helper.RenderObject(t, common.TestdataPath("github.json.tmpl"), map[string]any{
			"Name":          "git-sync-disabled-1",
			"URL":           baseURL,
			"Path":          "demo/nested",
			"SyncEnabled":   false,
			"SyncTarget":    "folder",
			"WorkflowsJSON": `[]`,
		})
		_, err := helper.Repositories.Resource.Create(t.Context(), firstRepo, metav1.CreateOptions{FieldValidation: "Strict"})
		require.NoError(t, err, "First repository should be created successfully")

		// Create a second repo pointing to same URL with a child path and sync disabled.
		// This simulates the wizard onboarding flow where sync is not yet enabled.
		secondRepo := helper.RenderObject(t, common.TestdataPath("github.json.tmpl"), map[string]any{
			"Name":          "git-sync-disabled-2",
			"URL":           baseURL,
			"Path":          "demo/nested/child",
			"SyncEnabled":   false,
			"SyncTarget":    "folder",
			"WorkflowsJSON": `[]`,
		})
		_, err = helper.Repositories.Resource.Create(t.Context(), secondRepo, metav1.CreateOptions{FieldValidation: "Strict"})
		require.NoError(t, err, "Second repository with child path should succeed when sync is disabled")

		// Create a third repo with the same path (duplicate) and sync disabled
		thirdRepo := helper.RenderObject(t, common.TestdataPath("github.json.tmpl"), map[string]any{
			"Name":          "git-sync-disabled-3",
			"URL":           baseURL,
			"Path":          "demo/nested",
			"SyncEnabled":   false,
			"SyncTarget":    "folder",
			"WorkflowsJSON": `[]`,
		})
		_, err = helper.Repositories.Resource.Create(t.Context(), thirdRepo, metav1.CreateOptions{FieldValidation: "Strict"})
		require.NoError(t, err, "Third repository with duplicate path should succeed when sync is disabled")

		// Create a fourth repo with empty path (root) and sync disabled - wizard step 1 scenario
		fourthRepo := helper.RenderObject(t, common.TestdataPath("github.json.tmpl"), map[string]any{
			"Name":          "git-sync-disabled-4",
			"URL":           baseURL,
			"Path":          "",
			"SyncEnabled":   false,
			"SyncTarget":    "folder",
			"WorkflowsJSON": `[]`,
		})
		_, err = helper.Repositories.Resource.Create(t.Context(), fourthRepo, metav1.CreateOptions{FieldValidation: "Strict"})
		require.NoError(t, err, "Fourth repository with empty path should succeed when sync is disabled")
	})

	t.Run("Git repository branch-scoped path validation with sync enabled", func(t *testing.T) {
		baseURL := "https://github.com/grafana/test-repo-branch-validation"

		branchTests := []struct {
			name   string
			branch string
			path   string
		}{
			{name: "first repo with branch main and path grafana", branch: "main", path: "grafana/"},
			{name: "second repo with branch develop and same path grafana", branch: "develop", path: "grafana/"},
			{name: "third repo with branch main and duplicate path grafana", branch: "main", path: "grafana/"},
			{name: "fourth repo with branch develop and child path", branch: "develop", path: "grafana/dashboards/"},
			{name: "fifth repo with branch main and child path", branch: "main", path: "grafana/dashboards/"},
		}

		for i, test := range branchTests {
			t.Run(test.name, func(t *testing.T) {
				repoName := fmt.Sprintf("git-branch-test-%d", i+1)
				gitRepo := helper.RenderObject(t, common.TestdataPath("github.json.tmpl"), map[string]any{
					"Name":          repoName,
					"URL":           baseURL,
					"Branch":        test.branch,
					"Path":          test.path,
					"SyncEnabled":   true,
					"SyncTarget":    "folder",
					"WorkflowsJSON": `[]`,
				})

				_, err := helper.Repositories.Resource.Create(t.Context(), gitRepo, metav1.CreateOptions{FieldValidation: "Strict"})
				require.NoError(t, err, "Expected success for repo branch=%s path=%s", test.branch, test.path)
			})
		}
	})

	t.Run("Git repository allows duplicate empty paths on same branch when sync is enabled", func(t *testing.T) {
		baseURL := "https://github.com/grafana/test-repo-empty-path-branch"

		firstRepo := helper.RenderObject(t, common.TestdataPath("github.json.tmpl"), map[string]any{
			"Name":          "git-empty-branch-1",
			"URL":           baseURL,
			"Branch":        "main",
			"Path":          "",
			"SyncEnabled":   true,
			"SyncTarget":    "folder",
			"WorkflowsJSON": `[]`,
		})
		_, err := helper.Repositories.Resource.Create(t.Context(), firstRepo, metav1.CreateOptions{FieldValidation: "Strict"})
		require.NoError(t, err, "First repository with empty path should succeed")

		secondRepo := helper.RenderObject(t, common.TestdataPath("github.json.tmpl"), map[string]any{
			"Name":          "git-empty-branch-2",
			"URL":           baseURL,
			"Branch":        "main",
			"Path":          "",
			"SyncEnabled":   true,
			"SyncTarget":    "folder",
			"WorkflowsJSON": `[]`,
		})
		_, err = helper.Repositories.Resource.Create(t.Context(), secondRepo, metav1.CreateOptions{FieldValidation: "Strict"})
		require.NoError(t, err, "Second repository with same URL, branch, and empty path should also succeed")

		thirdRepo := helper.RenderObject(t, common.TestdataPath("github.json.tmpl"), map[string]any{
			"Name":          "git-empty-branch-3",
			"URL":           baseURL,
			"Branch":        "develop",
			"Path":          "",
			"SyncEnabled":   true,
			"SyncTarget":    "folder",
			"WorkflowsJSON": `[]`,
		})
		_, err = helper.Repositories.Resource.Create(t.Context(), thirdRepo, metav1.CreateOptions{FieldValidation: "Strict"})
		require.NoError(t, err, "Third repository with different branch and empty path should succeed")
	})

	t.Run("Git repository allows conflicting paths when sync is disabled", func(t *testing.T) {
		baseURL := "https://github.com/grafana/test-repo-branch-sync-disabled"

		firstRepo := helper.RenderObject(t, common.TestdataPath("github.json.tmpl"), map[string]any{
			"Name":          "git-branch-disabled-1",
			"URL":           baseURL,
			"Branch":        "main",
			"Path":          "demo/",
			"SyncEnabled":   false,
			"SyncTarget":    "folder",
			"WorkflowsJSON": `[]`,
		})
		_, err := helper.Repositories.Resource.Create(t.Context(), firstRepo, metav1.CreateOptions{FieldValidation: "Strict"})
		require.NoError(t, err, "First repository with sync disabled should succeed")

		secondRepo := helper.RenderObject(t, common.TestdataPath("github.json.tmpl"), map[string]any{
			"Name":          "git-branch-disabled-2",
			"URL":           baseURL,
			"Branch":        "main",
			"Path":          "demo/",
			"SyncEnabled":   false,
			"SyncTarget":    "folder",
			"WorkflowsJSON": `[]`,
		})
		_, err = helper.Repositories.Resource.Create(t.Context(), secondRepo, metav1.CreateOptions{FieldValidation: "Strict"})
		require.NoError(t, err, "Second repository with duplicate path should succeed when sync is disabled")

		thirdRepo := helper.RenderObject(t, common.TestdataPath("github.json.tmpl"), map[string]any{
			"Name":          "git-branch-disabled-3",
			"URL":           baseURL,
			"Branch":        "develop",
			"Path":          "demo/",
			"SyncEnabled":   false,
			"SyncTarget":    "folder",
			"WorkflowsJSON": `[]`,
		})
		_, err = helper.Repositories.Resource.Create(t.Context(), thirdRepo, metav1.CreateOptions{FieldValidation: "Strict"})
		require.NoError(t, err, "Third repository with different branch should succeed when sync is disabled")

		fourthRepo := helper.RenderObject(t, common.TestdataPath("github.json.tmpl"), map[string]any{
			"Name":          "git-branch-disabled-4",
			"URL":           baseURL,
			"Branch":        "main",
			"Path":          "demo/dashboards/",
			"SyncEnabled":   false,
			"SyncTarget":    "folder",
			"WorkflowsJSON": `[]`,
		})
		_, err = helper.Repositories.Resource.Create(t.Context(), fourthRepo, metav1.CreateOptions{FieldValidation: "Strict"})
		require.NoError(t, err, "Fourth repository with parent-child path should succeed when sync is disabled")
	})

	t.Run("should update sync interval", func(t *testing.T) {
		r := helper.RenderObject(t, common.TestdataPath("local.json.tmpl"), map[string]any{
			"Name":                "valid-repo-testinterval",
			"SyncEnabled":         true,
			"SyncIntervalSeconds": 5,
			"Path":                helper.ProvisioningPath,
			"WorkflowsJSON":       `[]`,
		})
		created, err := helper.Repositories.Resource.Create(t.Context(), r, metav1.CreateOptions{})
		require.NoError(t, err)

		createdRepo := common.MustFromUnstructured[provisioning.Repository](t, created)
		require.Equal(t, int64(10), createdRepo.Spec.Sync.IntervalSeconds, "interval should be updated with default value")
	})

	t.Run("should automatically add finalizers during creation", func(t *testing.T) {
		r := helper.RenderObject(t, common.TestdataPath("local.json.tmpl"), map[string]any{
			"Name":          "repo-auto-finalizers",
			"SyncEnabled":   false,
			"Path":          helper.ProvisioningPath,
			"WorkflowsJSON": `[]`,
		})

		// Verify the template doesn't have finalizers set (or set them explicitly to nil)
		r.SetFinalizers(nil)

		created, err := helper.Repositories.Resource.Create(t.Context(), r, metav1.CreateOptions{})
		require.NoError(t, err, "repository creation should succeed")

		// Verify finalizers were automatically added by the mutator
		createdRepo := common.MustFromUnstructured[provisioning.Repository](t, created)
		require.NotEmpty(t, createdRepo.Finalizers, "finalizers should be automatically added")
		require.Contains(t, createdRepo.Finalizers, repository.RemoveOrphanResourcesFinalizer, "should contain RemoveOrphanResourcesFinalizer")
		require.Contains(t, createdRepo.Finalizers, repository.RemovePendingJobsFinalizer, "should contain RemovePendingJobsFinalizer")
		require.Contains(t, createdRepo.Finalizers, repository.CleanFinalizer, "should contain CleanFinalizer")
	})

	t.Run("should re-add finalizers when removed during update", func(t *testing.T) {
		// Create a repository with finalizers
		r := helper.RenderObject(t, common.TestdataPath("local.json.tmpl"), map[string]any{
			"Name":          "repo-update-finalizers",
			"SyncEnabled":   false,
			"Path":          helper.ProvisioningPath,
			"WorkflowsJSON": `[]`,
		})

		created, err := helper.Repositories.Resource.Create(t.Context(), r, metav1.CreateOptions{})
		require.NoError(t, err, "repository creation should succeed")

		createdRepo := common.MustFromUnstructured[provisioning.Repository](t, created)
		require.NotEmpty(t, createdRepo.Finalizers, "finalizers should be present after creation")
		require.Contains(t, createdRepo.Finalizers, repository.RemoveOrphanResourcesFinalizer, "should contain RemoveOrphanResourcesFinalizer")
		require.Contains(t, createdRepo.Finalizers, repository.RemovePendingJobsFinalizer, "should contain RemovePendingJobsFinalizer")
		require.Contains(t, createdRepo.Finalizers, repository.CleanFinalizer, "should contain CleanFinalizer")

		require.EventuallyWithT(t, func(collect *assert.CollectT) {
			storedRepo, err := helper.Repositories.Resource.Get(t.Context(), "repo-update-finalizers", metav1.GetOptions{})
			require.NoError(t, err, "repository retrieve should succeed")

			// Update the repository and try to remove finalizers
			storedRepo.SetFinalizers([]string{})
			updated, err := helper.Repositories.Resource.Update(t.Context(), storedRepo, metav1.UpdateOptions{})
			require.NoError(collect, err, "repository update should succeed")

			// Verify finalizers were re-added by the mutator
			updatedRepo := common.MustFromUnstructured[provisioning.Repository](t, updated)
			require.NotEmpty(collect, updatedRepo.Finalizers, "finalizers should be re-added after update")
			require.Contains(collect, updatedRepo.Finalizers, repository.RemoveOrphanResourcesFinalizer, "should contain RemoveOrphanResourcesFinalizer")
			require.Contains(collect, updatedRepo.Finalizers, repository.CleanFinalizer, "should contain CleanFinalizer")
		}, common.WaitTimeoutDefault, common.WaitIntervalDefault)
	})
}

func TestIntegrationProvisioning_FailInvalidSchema(t *testing.T) {
	t.Skip("Reenable this test once we enforce schema validation for provisioning")

	helper := sharedHelper(t)

	const repo = "invalid-schema-tmp"
	// Set up the repository and the file to import.
	helper.CopyToProvisioningPath(t, "../testdata/invalid-dashboard-schema.json", "invalid-dashboard-schema.json")

	localTmp := helper.RenderObject(t, common.TestdataPath("local.json.tmpl"), map[string]any{
		"Name":          repo,
		"SyncEnabled":   true,
		"Path":          helper.ProvisioningPath,
		"WorkflowsJSON": `["write"]`,
	})
	_, err := helper.Repositories.Resource.Create(t.Context(), localTmp, metav1.CreateOptions{})
	require.NoError(t, err)

	// Make sure the repo can read and validate the file
	_, err = helper.Repositories.Resource.Get(t.Context(), repo, metav1.GetOptions{}, "files", "invalid-dashboard-schema.json")
	status := helper.RequireApiErrorStatus(err, metav1.StatusReasonBadRequest, http.StatusBadRequest)
	require.Equal(t, status.Message, "Dry run failed: Dashboard.dashboard.grafana.app \"invalid-schema-uid\" is invalid: [spec.panels.0.repeatDirection: Invalid value: conflicting values \"h\" and \"this is not an allowed value\", spec.panels.0.repeatDirection: Invalid value: conflicting values \"v\" and \"this is not an allowed value\"]")

	const invalidSchemaUid = "invalid-schema-uid"
	helper.RequireDashboardsNotFound(t, invalidSchemaUid)

	helper.DebugState(t, repo, "BEFORE PULL JOB WITH INVALID SCHEMA")

	spec := provisioning.JobSpec{
		Action: provisioning.JobActionPull,
		Pull:   &provisioning.SyncJobOptions{},
	}

	result := helper.TriggerJobAndWaitForComplete(t, repo, spec)
	job := &provisioning.Job{}
	err = runtime.DefaultUnstructuredConverter.FromUnstructured(result.Object, job)
	require.NoError(t, err, "should convert to Job object")

	assert.Equal(t, provisioning.JobStateError, job.Status.State)
	assert.Equal(t, job.Status.Message, "completed with errors")
	assert.Equal(t, job.Status.Errors[0], "Dashboard.dashboard.grafana.app \"invalid-schema-uid\" is invalid: [spec.panels.0.repeatDirection: Invalid value: conflicting values \"h\" and \"this is not an allowed value\", spec.panels.0.repeatDirection: Invalid value: conflicting values \"v\" and \"this is not an allowed value\"]")

	helper.RequireDashboardsNotFound(t, invalidSchemaUid)

	err = helper.Repositories.Resource.Delete(t.Context(), repo, metav1.DeleteOptions{}, "files", "invalid-dashboard-schema.json")
	require.NoError(t, err, "should delete the resource file")
}

// TestIntegrationProvisioning_DashboardStrictValidationExempted verifies the
// strict-validation exemption end to end. The v1 dashboard is written with
// FieldValidation=Ignore (see resources.skipsStrictValidation), so a v1 dashboard
// file carrying an unknown field must still provision successfully — the unknown
// field is dropped rather than rejected. Under FieldValidation=Strict the same
// file is rejected with a "strict decoding error: unknown field" from the
// apiserver, so removing the v1 dashboard GVR from the exemption list would make
// both the dry run and the sync below fail. That makes this test a regression
// guard for the exemption, not just a happy-path check.
func TestIntegrationProvisioning_DashboardStrictValidationExempted(t *testing.T) {
	helper := sharedHelper(t)

	const repo = "dashboard-strict-exempt"
	helper.CreateLocalRepo(t, common.TestRepo{
		Name:       repo,
		SyncTarget: "instance",
		Workflows:  []string{"write"},
		Copies: map[string]string{
			"../testdata/dashboard-unknown-field.json": "dashboard-unknown-field.json",
		},
	})

	helper.RequireRepoDashboardCount(t, repo, 1)
	helper.RequireRepoFolderCount(t, repo, 0)

	// The dry run through the files endpoint must succeed despite the unknown
	// field, because dashboards are exempt from strict validation.
	helper.RequireRepoFileExists(t, repo, "dashboard-unknown-field.json")

	// The dashboard must exist in Grafana after sync.
	const dashboardUID = "dashboard-unknown-field"
	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		_, err := helper.DashboardsV1.Resource.Get(t.Context(), dashboardUID, metav1.GetOptions{})
		assert.NoError(collect, err, "dashboard with an unknown field should have been created via the strict-validation exemption")
	}, common.WaitTimeoutDefault, common.WaitIntervalDefault, "dashboard with an unknown field should exist after sync")
}

func TestIntegrationProvisioning_CreatingGitHubRepository(t *testing.T) {
	t.Skip("Disabled: provisioning sync jobs time out in CI")

	helper := sharedHelper(t)

	// FIXME: instead of using an existing GitHub repository, we should create a new one for the tests and a branch
	// This was the previous structure
	// ghmock.WithRequestMatchHandler(ghmock.GetReposGitTreesByOwnerByRepoByTreeSha,
	// 	ghHandleTree(t, map[string][]*gh.TreeEntry{
	// 		"deadbeef": {
	// 			treeEntryDir("grafana", "subtree"),
	// 		},
	// 		"subtree": {
	// 			treeEntry("dashboard.json", helper.LoadFile("../testdata/all-panels.json")),
	// 			treeEntryDir("subdir", "subtree2"),
	// 			treeEntry("subdir/dashboard2.yaml", helper.LoadFile("../testdata/text-options.json")),
	// 		},
	// 	})),

	// FIXME: uncomment these to implement webhook integration tests.
	// helper.GetEnv().GitHubFactory.Client = ghmock.NewMockedHTTPClient(
	// 	ghmock.WithRequestMatchHandler(ghmock.GetReposHooksByOwnerByRepo, ghAlwaysWrite(t, []*gh.Hook{})),
	// 	ghmock.WithRequestMatchHandler(ghmock.PostReposHooksByOwnerByRepo, ghAlwaysWrite(t, &gh.Hook{ID: gh.Ptr(int64(123))})),
	// )

	const repo = "github-create-test"
	testRepo := common.TestRepo{
		Name:       repo,
		Template:   common.TestdataPath("github.json.tmpl"),
		SyncTarget: "folder",
		Path:       "grafana/",
		Workflows:  []string{},
	}

	helper.CreateLocalRepo(t, testRepo)

	dashboards := helper.RequireRepoDashboardCount(t, repo, 3)
	helper.RequireRepoFolderCount(t, repo, 3)

	// By now, we should have synced, meaning we have data to read in the local Grafana instance!

	names := make([]string, 0, len(dashboards))
	for _, d := range dashboards {
		names = append(names, d.GetName())
	}
	require.ElementsMatch(t, []string{"adg5vbj", "admfz74", "adn5mxb"}, names)

	err := helper.Repositories.Resource.Delete(t.Context(), repo, metav1.DeleteOptions{})
	require.NoError(t, err, "should delete values")

	common.WaitForResourcesDeleted(t, helper.DashboardsV1.Resource, "dashboards")
	helper.WaitForRepositoryDeleted(t, repo)

	t.Run("github url cleanup", func(t *testing.T) {
		tests := []struct {
			name   string
			input  string
			output string
		}{
			{
				name:   "simple-url",
				input:  "https://github.com/dprokop/grafana-git-sync-test",
				output: "https://github.com/dprokop/grafana-git-sync-test",
			},
			{
				name:   "trim-dot-git",
				input:  "https://github.com/dprokop/grafana-git-sync-test.git",
				output: "https://github.com/dprokop/grafana-git-sync-test",
			},
			{
				name:   "trim-slash",
				input:  "https://github.com/dprokop/grafana-git-sync-test/",
				output: "https://github.com/dprokop/grafana-git-sync-test",
			},
		}

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				// Create repository directly without health checks since we're only testing URL cleanup
				input := helper.RenderObject(t, common.TestdataPath("github.json.tmpl"), map[string]any{
					"Name":          test.name,
					"URL":           test.input,
					"SyncTarget":    "folder",
					"SyncEnabled":   false,
					"Path":          fmt.Sprintf("grafana-%s/", test.name),
					"WorkflowsJSON": `[]`,
				})

				_, err := helper.Repositories.Resource.Create(t.Context(), input, metav1.CreateOptions{})
				require.NoError(t, err, "failed to create resource")

				obj, err := helper.Repositories.Resource.Get(t.Context(), test.name, metav1.GetOptions{})
				require.NoError(t, err, "failed to read back resource")

				url, _, err := unstructured.NestedString(obj.Object, "spec", "github", "url")
				require.NoError(t, err, "failed to read URL")
				require.Equal(t, test.output, url)
			})
		}
	})
}

func TestIntegrationProvisioning_ReadOnlyRepositoryNoWebhook(t *testing.T) {
	helper := sharedHelper(t)

	t.Run("repository with no workflows should not create a webhook", func(t *testing.T) {
		repoName := "readonly-no-webhook"
		remote, _ := common.StartPublicGitRemote(t, repoName)
		input := helper.RenderObject(t, common.TestdataPath("github.json.tmpl"), map[string]any{
			"Name":          repoName,
			"URL":           strings.TrimSuffix(remote.URL, ".git"),
			"Branch":        "main",
			"SyncEnabled":   false,
			"WorkflowsJSON": `[]`,
		})

		_, err := helper.Repositories.Resource.Create(t.Context(), input, metav1.CreateOptions{})
		require.NoError(t, err, "failed to create read-only repository")

		helper.WaitForHealthyRepository(t, repoName)

		repoObj, err := helper.Repositories.Resource.Get(t.Context(), repoName, metav1.GetOptions{})
		require.NoError(t, err, "failed to get repository")

		repo := common.MustFromUnstructured[provisioning.Repository](t, repoObj)
		require.Empty(t, repo.Spec.Workflows, "repository should have no workflows (read-only)")
		require.Nil(t, repo.Status.Webhook, "read-only repository should not have a webhook")
	})
}

func TestIntegrationProvisioning_WebhookConfig(t *testing.T) {
	helper := sharedHelper(t)

	t.Run("create repository with HTTPS webhook base URL", func(t *testing.T) {
		repo := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "provisioning.grafana.app/v0alpha1",
			"kind":       "Repository",
			"metadata": map[string]any{
				"name":      "repo-with-webhook",
				"namespace": "default",
			},
			"spec": map[string]any{
				"title": "Repo With Webhook Config",
				"type":  "github",
				"sync": map[string]any{
					"enabled": false,
					"target":  "folder",
				},
				"github": map[string]any{
					"url":    "https://github.com/grafana/grafana-git-sync-demo",
					"branch": "main",
				},
				"webhook": map[string]any{
					"baseUrl": "https://grafana.example.com/",
				},
				"workflows": []string{},
			},
			"secure": map[string]any{
				"token": map[string]any{"create": "test-token"},
			},
		}}

		created, err := helper.Repositories.Resource.Create(t.Context(), repo, metav1.CreateOptions{})
		require.NoError(t, err, "should create repository with webhook config")

		createdRepo := common.MustFromUnstructured[provisioning.Repository](t, created)
		require.NotNil(t, createdRepo.Spec.Webhook, "webhook config should be persisted")
		require.Equal(t, "https://grafana.example.com", createdRepo.Spec.Webhook.BaseURL, "trailing slash should be trimmed by mutator")
	})

	t.Run("create repository with HTTP webhook base URL", func(t *testing.T) {
		repo := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "provisioning.grafana.app/v0alpha1",
			"kind":       "Repository",
			"metadata": map[string]any{
				"name":      "repo-http-webhook",
				"namespace": "default",
			},
			"spec": map[string]any{
				"title": "Repo With HTTP Webhook",
				"type":  "github",
				"sync": map[string]any{
					"enabled": false,
					"target":  "folder",
				},
				"github": map[string]any{
					"url":    "https://github.com/grafana/grafana-git-sync-demo",
					"branch": "main",
				},
				"webhook": map[string]any{
					"baseUrl": "http://internal-proxy.example.com/",
				},
				"workflows": []string{},
			},
			"secure": map[string]any{
				"token": map[string]any{"create": "test-token"},
			},
		}}

		created, err := helper.Repositories.Resource.Create(t.Context(), repo, metav1.CreateOptions{})
		require.NoError(t, err, "should accept HTTP webhook base URL")

		createdRepo := common.MustFromUnstructured[provisioning.Repository](t, created)
		require.NotNil(t, createdRepo.Spec.Webhook)
		require.Equal(t, "http://internal-proxy.example.com", createdRepo.Spec.Webhook.BaseURL, "trailing slash should be trimmed by mutator")
	})

	t.Run("read back webhook config", func(t *testing.T) {
		obj, err := helper.Repositories.Resource.Get(t.Context(), "repo-with-webhook", metav1.GetOptions{})
		require.NoError(t, err, "should read back repository")

		repo := common.MustFromUnstructured[provisioning.Repository](t, obj)
		require.NotNil(t, repo.Spec.Webhook, "webhook config should be present on read")
		require.Equal(t, "https://grafana.example.com", repo.Spec.Webhook.BaseURL)
	})

	t.Run("update repository to change webhook base URL", func(t *testing.T) {
		require.EventuallyWithT(t, func(collect *assert.CollectT) {
			obj, err := helper.Repositories.Resource.Get(t.Context(), "repo-with-webhook", metav1.GetOptions{})
			require.NoError(t, err)

			repo := common.MustFromUnstructured[provisioning.Repository](t, obj)
			repo.Spec.Webhook.BaseURL = "https://new-proxy.example.com/"
			updated := common.MustToUnstructured(t, repo)

			result, err := helper.Repositories.Resource.Update(t.Context(), updated, metav1.UpdateOptions{})
			require.NoError(collect, err, "should update webhook base URL")

			updatedRepo := common.MustFromUnstructured[provisioning.Repository](t, result)
			require.NotNil(collect, updatedRepo.Spec.Webhook)
			assert.Equal(collect, "https://new-proxy.example.com", updatedRepo.Spec.Webhook.BaseURL, "trailing slash should be trimmed by mutator")
		}, common.WaitTimeoutDefault, common.WaitIntervalDefault)
	})

	t.Run("update repository to remove webhook config", func(t *testing.T) {
		require.EventuallyWithT(t, func(collect *assert.CollectT) {
			obj, err := helper.Repositories.Resource.Get(t.Context(), "repo-with-webhook", metav1.GetOptions{})
			require.NoError(t, err)

			repo := common.MustFromUnstructured[provisioning.Repository](t, obj)
			repo.Spec.Webhook = nil
			updated := common.MustToUnstructured(t, repo)

			result, err := helper.Repositories.Resource.Update(t.Context(), updated, metav1.UpdateOptions{})
			require.NoError(collect, err, "should clear webhook config")

			updatedRepo := common.MustFromUnstructured[provisioning.Repository](t, result)
			assert.Nil(collect, updatedRepo.Spec.Webhook, "webhook config should be nil after removal")
		}, common.WaitTimeoutDefault, common.WaitIntervalDefault)
	})

	t.Run("reject unsupported scheme in webhook base URL", func(t *testing.T) {
		repo := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "provisioning.grafana.app/v0alpha1",
			"kind":       "Repository",
			"metadata": map[string]any{
				"name":      "repo-ftp-webhook",
				"namespace": "default",
			},
			"spec": map[string]any{
				"title": "Repo With FTP Webhook",
				"type":  "github",
				"sync": map[string]any{
					"enabled": false,
					"target":  "folder",
				},
				"github": map[string]any{
					"url":    "https://github.com/grafana/grafana-git-sync-demo",
					"branch": "main",
				},
				"webhook": map[string]any{
					"baseUrl": "ftp://files.example.com/",
				},
				"workflows": []string{},
			},
			"secure": map[string]any{
				"token": map[string]any{"create": "test-token"},
			},
		}}

		_, err := helper.Repositories.Resource.Create(t.Context(), repo, metav1.CreateOptions{})
		require.Error(t, err, "should reject unsupported scheme")
		assert.ErrorContains(t, err, "must use HTTP or HTTPS scheme")
	})

	t.Run("reject webhook base URL without host", func(t *testing.T) {
		repo := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "provisioning.grafana.app/v0alpha1",
			"kind":       "Repository",
			"metadata": map[string]any{
				"name":      "repo-nohost-webhook",
				"namespace": "default",
			},
			"spec": map[string]any{
				"title": "Repo Without Webhook Host",
				"type":  "github",
				"sync": map[string]any{
					"enabled": false,
					"target":  "folder",
				},
				"github": map[string]any{
					"url":    "https://github.com/grafana/grafana-git-sync-demo",
					"branch": "main",
				},
				"webhook": map[string]any{
					"baseUrl": "https://",
				},
				"workflows": []string{},
			},
			"secure": map[string]any{
				"token": map[string]any{"create": "test-token"},
			},
		}}

		_, err := helper.Repositories.Resource.Create(t.Context(), repo, metav1.CreateOptions{})
		require.Error(t, err, "should reject webhook URL without host")
		assert.ErrorContains(t, err, "must include a host")
	})
}

func TestIntegrationProvisioning_WebhookRejectedForUnhealthyRepository(t *testing.T) {
	helper := sharedHelper(t)

	repoName := "webhook-unhealthy-test"
	repoPath := filepath.Join(helper.ProvisioningPath, repoName)
	require.NoError(t, os.MkdirAll(repoPath, 0o750))

	helper.CreateLocalRepo(t, common.TestRepo{
		Name:       repoName,
		LocalPath:  repoPath,
		SyncTarget: "folder",
	})
	helper.WaitForHealthyRepository(t, repoName)

	// Make the repository unhealthy by removing its backing directory.
	require.NoError(t, os.RemoveAll(repoPath))

	// Trigger reconciliation so the controller detects the missing directory.
	latestObj, err := helper.Repositories.Resource.Get(t.Context(), repoName, metav1.GetOptions{})
	require.NoError(t, err)
	updated := latestObj.DeepCopy()
	updated.Object["spec"].(map[string]any)["title"] = "Webhook Unhealthy Test (updated)"
	_, err = helper.Repositories.Resource.Update(t.Context(), updated, metav1.UpdateOptions{})
	require.NoError(t, err)

	// Wait for the controller to mark the repository unhealthy.
	restConfig := helper.Org1.Admin.NewRestConfig()
	provisioningClient, err := clientset.NewForConfig(restConfig)
	require.NoError(t, err)
	repoClient := provisioningClient.ProvisioningV0alpha1().Repositories("default")

	require.Eventually(t, func() bool {
		repo, err := repoClient.Get(t.Context(), repoName, metav1.GetOptions{})
		if err != nil {
			return false
		}
		return repo.Status.ObservedGeneration == repo.Generation &&
			repo.Status.Health.Checked > 0 &&
			!repo.Status.Health.Healthy
	}, 15*time.Second, 500*time.Millisecond, "repository should be reconciled and marked unhealthy")

	// POST to the webhook subresource — should return 424 because the repository is unhealthy.
	var statusCode int
	result := helper.AdminREST.Post().
		Namespace("default").
		Resource("repositories").
		Name(repoName).
		SubResource("webhook").
		SetHeader("Content-Type", "application/json").
		Do(t.Context()).StatusCode(&statusCode)

	require.Error(t, result.Error(), "webhook request should be rejected for unhealthy repository")
	require.Equal(t, http.StatusFailedDependency, statusCode, "should return 424 Failed Dependency for unhealthy repository")
}

func TestIntegrationProvisioning_RunLocalRepository(t *testing.T) {
	helper := sharedHelper(t)

	const allPanels = "n1jR8vnnz"
	const repo = "local-local-examples"
	const targetPath = "all-panels.json"

	// Set up the repository.
	helper.CreateLocalRepo(t, common.TestRepo{
		Name:       repo,
		SyncTarget: "folder",
		Workflows:  []string{"write"},
	})

	helper.RequireRepoDashboardCount(t, repo, 0)
	helper.RequireRepoFolderCount(t, repo, 1)

	// Write a file -- this will create it *both* in the local file system, and in grafana
	t.Run("write all panels", func(t *testing.T) {
		code := 0

		// Check that we can not (yet) UPDATE the target path
		result := helper.AdminREST.Put().
			Namespace("default").
			Resource("repositories").
			Name(repo).
			SubResource("files", targetPath).
			Body(helper.LoadFile("../testdata/all-panels-classic.json")).
			SetHeader("Content-Type", "application/json").
			Do(t.Context()).StatusCode(&code)
		require.Equal(t, http.StatusNotFound, code)
		require.True(t, apierrors.IsNotFound(result.Error()))

		// Now try again with POST (as an editor)
		result = helper.EditorREST.Post().
			Namespace("default").
			Resource("repositories").
			Name(repo).
			SubResource("files", targetPath).
			Body(helper.LoadFile("../testdata/all-panels-classic.json")).
			SetHeader("Content-Type", "application/json").
			Do(t.Context()).StatusCode(&code)
		require.NoError(t, result.Error(), "expecting to be able to create file")
		wrapper := &provisioning.ResourceWrapper{}
		raw, err := result.Raw()
		require.NoError(t, err)
		err = json.Unmarshal(raw, wrapper)
		require.NoError(t, err)
		require.Equal(t, 200, code, "expected 200 response")
		require.Equal(t, provisioning.ClassicDashboard, wrapper.Resource.Type.Classic)
		name, _, _ := unstructured.NestedString(wrapper.Resource.File.Object, "metadata", "name")
		require.Equal(t, allPanels, name, "name from classic UID")
		name, _, _ = unstructured.NestedString(wrapper.Resource.Upsert.Object, "metadata", "name")
		require.Equal(t, allPanels, name, "save the name from the request")

		// Get the file from the grafana database
		obj, err := helper.DashboardsV1.Resource.Get(t.Context(), allPanels, metav1.GetOptions{})
		require.NoError(t, err, "the value should be saved in grafana")
		val, _, _ := unstructured.NestedString(obj.Object, "metadata", "annotations", utils.AnnoKeyManagerKind)
		require.Equal(t, string(utils.ManagerKindRepo), val, "should have repo annotations")
		val, _, _ = unstructured.NestedString(obj.Object, "metadata", "annotations", utils.AnnoKeyManagerIdentity)
		require.Equal(t, repo, val, "should have repo annotations")

		// Read the file we wrote
		wrapObj, err := helper.Repositories.Resource.Get(t.Context(), repo, metav1.GetOptions{}, "files", targetPath)
		require.NoError(t, err, "read value")

		wrap := &unstructured.Unstructured{}
		wrap.Object, _, err = unstructured.NestedMap(wrapObj.Object, "resource", "dryRun")
		require.NoError(t, err)
		meta, err := utils.MetaAccessor(wrap)
		require.NoError(t, err)
		require.Equal(t, allPanels, meta.GetName(), "read the name out of the saved file")

		// Check that an admin can update
		meta.SetAnnotation("test", "from-provisioning")
		body, err := json.Marshal(wrap.Object)
		require.NoError(t, err)
		result = helper.AdminREST.Put().
			Namespace("default").
			Resource("repositories").
			Name(repo).
			SubResource("files", targetPath).
			Body(body).
			SetHeader("Content-Type", "application/json").
			Do(t.Context()).StatusCode(&code)
		require.Equal(t, 200, code)
		require.NoError(t, result.Error(), "update as admin value")
		raw, err = result.Raw()
		require.NoError(t, err)
		err = json.Unmarshal(raw, wrapper)
		require.NoError(t, err)
		anno, _, _ := unstructured.NestedString(wrapper.Resource.File.Object, "metadata", "annotations", "test")
		require.Equal(t, "from-provisioning", anno, "should set the annotation")

		// But a viewer can not
		result = helper.ViewerREST.Put().
			Namespace("default").
			Resource("repositories").
			Name(repo).
			SubResource("files", targetPath).
			Body(body).
			SetHeader("Content-Type", "application/json").
			Do(t.Context()).StatusCode(&code)
		require.Equal(t, 403, code)
		require.True(t, apierrors.IsForbidden(result.Error()), code)
	})

	t.Run("fail using invalid paths", func(t *testing.T) {
		result := helper.AdminREST.Post().
			Namespace("default").
			Resource("repositories").
			Name(repo).
			SubResource("files", "test", "..", "..", "all-panels.json"). // UNSAFE PATH
			Body(helper.LoadFile("../testdata/all-panels.json")).
			SetHeader("Content-Type", "application/json").
			Do(t.Context())
		require.Error(t, result.Error(), "invalid path should return error")

		// Read a file with a bad path
		_, err := helper.Repositories.Resource.Get(t.Context(), repo, metav1.GetOptions{}, "files", "../../all-panels.json")
		require.Error(t, err, "invalid path should error")
	})

	t.Run("require name or generateName", func(t *testing.T) {
		code := 0
		result := helper.AdminREST.Post().
			Namespace("default").
			Resource("repositories").
			Name(repo).
			SubResource("files", "example.json").
			Body([]byte(`apiVersion: dashboard.grafana.app/v0alpha1
kind: Dashboard
spec:
  title: Test dashboard
`)).Do(t.Context()).StatusCode(&code)
		require.Error(t, result.Error(), "missing name")

		result = helper.AdminREST.Post().
			Namespace("default").
			Resource("repositories").
			Name(repo).
			SubResource("files", "example.json").
			Body([]byte(`apiVersion: dashboard.grafana.app/v0alpha1
kind: Dashboard
metadata:
  generateName: prefix-
spec:
  title: Test dashboard
`)).Do(t.Context()).StatusCode(&code)
		require.NoError(t, result.Error(), "should create name")
		require.Equal(t, 200, code, "expect OK result")

		raw, err := result.Raw()
		require.NoError(t, err)

		obj := &unstructured.Unstructured{}
		err = json.Unmarshal(raw, obj)
		require.NoError(t, err)

		name, _, _ := unstructured.NestedString(obj.Object, "resource", "upsert", "metadata", "name")
		require.True(t, strings.HasPrefix(name, "prefix-"), "should generate name")
	})

	t.Run("folder not allowed", func(t *testing.T) {
		code := 0

		result := helper.AdminREST.Post().
			Namespace("default").
			Resource("repositories").
			Name(repo).
			SubResource("files", "folder.json").
			Body([]byte(`apiVersion: folder.grafana.app/v1
kind: Folder
metadata:
  name: someFolder
spec:
  title: Test Folder
`)).Do(t.Context()).StatusCode(&code)
		require.Error(t, result.Error(), "should return error")
		require.Contains(t, result.Error().Error(), "cannot declare folders through files")
		require.Equal(t, http.StatusBadRequest, code, "expect bad request result")
	})
}

func TestIntegrationProvisioning_ImportAllPanelsFromLocalRepository(t *testing.T) {
	helper := sharedHelper(t)

	// The dashboard shouldn't exist yet
	const allPanels = "n1jR8vnnz"
	helper.RequireDashboardsNotFound(t, allPanels)

	const repo = "local-tmp"
	// Set up the repository and the file to import.
	testRepo := common.TestRepo{
		Name:       repo,
		SyncTarget: "folder",
		Workflows:  []string{"write"},
		Copies:     map[string]string{"../testdata/all-panels.json": "all-panels.json"},
	}
	// We create the repository
	helper.CreateLocalRepo(t, testRepo)

	helper.RequireRepoDashboardCount(t, repo, 1)
	helper.RequireRepoFolderCount(t, repo, 1)

	// Now, we import it, such that it may exist
	// The sync may not be necessary as the sync may have happened automatically at this point
	helper.SyncAndWait(t, repo, nil)

	// Make sure the repo can read and validate the file
	obj, err := helper.Repositories.Resource.Get(t.Context(), repo, metav1.GetOptions{}, "files", "all-panels.json")
	require.NoError(t, err, "valid path should be fine")

	resource, _, err := unstructured.NestedMap(obj.Object, "resource")
	require.NoError(t, err, "missing resource")
	require.NoError(t, err, "invalid action")
	require.NotNil(t, resource["file"], "the raw file")
	require.NotNil(t, resource["dryRun"], "dryRun result")

	action, _, err := unstructured.NestedString(resource, "action")
	require.NoError(t, err, "invalid action")
	// FIXME: there is no point in in returning action for a read / get request.
	require.Equal(t, "update", action)

	_, err = helper.DashboardsV1.Resource.List(t.Context(), metav1.ListOptions{})
	require.NoError(t, err, "can list values")

	obj, err = helper.DashboardsV1.Resource.Get(t.Context(), allPanels, metav1.GetOptions{})
	require.NoError(t, err, "all-panels dashboard should exist")
	require.Equal(t, repo, obj.GetAnnotations()[utils.AnnoKeyManagerIdentity])

	// Try writing the value directly
	err = unstructured.SetNestedField(obj.Object, []any{"aaa", "bbb"}, "spec", "tags")
	require.NoError(t, err, "set tags")
	obj, err = helper.DashboardsV1.Resource.Update(t.Context(), obj, metav1.UpdateOptions{})
	require.NoError(t, err)
	v, _, _ := unstructured.NestedString(obj.Object, "metadata", "annotations", utils.AnnoKeyUpdatedBy)
	require.Equal(t, "access-policy:provisioning", v)

	// Should be able to directly delete the managed resource
	err = helper.DashboardsV1.Resource.Delete(t.Context(), allPanels, metav1.DeleteOptions{})
	require.NoError(t, err, "user can delete")

	helper.RequireDashboardsNotFound(t, allPanels)
}

func TestIntegrationProvisioning_DeleteRepositoryAndReleaseResources(t *testing.T) {
	t.Skip("Disabled: provisioning sync jobs time out in CI")

	helper := sharedHelper(t)

	const repo = "gh-repo"
	testRepo := common.TestRepo{
		Name:       repo,
		Template:   common.TestdataPath("github.json.tmpl"),
		SyncTarget: "folder",
		Path:       "grafana/",
		Workflows:  []string{},
	}
	helper.CreateLocalRepo(t, testRepo)

	helper.RequireRepoDashboardCount(t, repo, 3)
	helper.RequireRepoFolderCount(t, repo, 3)

	// Checking resources are there and are managed
	foundFolders, err := helper.Folders.Resource.List(t.Context(), metav1.ListOptions{})
	require.NoError(t, err, "can list folders")
	for _, v := range foundFolders.Items {
		assert.Contains(t, v.GetAnnotations(), utils.AnnoKeyManagerKind)
		assert.Contains(t, v.GetAnnotations(), utils.AnnoKeyManagerIdentity)
	}

	foundDashboards, err := helper.DashboardsV1.Resource.List(t.Context(), metav1.ListOptions{})
	require.NoError(t, err, "can list dashboards")
	for _, v := range foundDashboards.Items {
		assert.Contains(t, v.GetAnnotations(), utils.AnnoKeyManagerKind)
		assert.Contains(t, v.GetAnnotations(), utils.AnnoKeyManagerIdentity)
		assert.Contains(t, v.GetAnnotations(), utils.AnnoKeySourcePath)
		assert.Contains(t, v.GetAnnotations(), utils.AnnoKeySourceChecksum)
	}

	helper.ReleaseAndDeleteRepository(t, repo)
	common.WaitForResourcesReleased(t, helper.DashboardsV1.Resource, "dashboards")
	common.WaitForResourcesReleased(t, helper.Folders.Resource, "folders")
}

func TestIntegrationProvisioning_DeleteRepositoryAndCleanupClassicDashboards(t *testing.T) {
	helper := sharedHelper(t)

	t.Run("remove-orphan-resources finalizer deletes classic dashboards", func(t *testing.T) {
		const repo = "finalizer-remove-classic"
		repoPath := filepath.Join(helper.ProvisioningPath, repo)

		classicDashboard := []byte(`{
			"uid": "finalizer-remove-classic-uid",
			"title": "Classic Dashboard for Remove Finalizer",
			"schemaVersion": 39,
			"panels": [],
			"tags": []
		}`)

		require.NoError(t, os.MkdirAll(repoPath, 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(repoPath, "classic.json"), classicDashboard, 0o600))

		helper.CreateLocalRepo(t, common.TestRepo{
			Name:       repo,
			LocalPath:  repoPath,
			SyncTarget: "folder",
		})

		helper.RequireRepoDashboardCount(t, repo, 1)

		dashboard, err := helper.DashboardsV1.Resource.Get(t.Context(), "finalizer-remove-classic-uid", metav1.GetOptions{})
		require.NoError(t, err, "classic dashboard should exist after initial sync")
		require.Contains(t, dashboard.GetAnnotations(), utils.AnnoKeyManagerKind)
		require.Contains(t, dashboard.GetAnnotations(), utils.AnnoKeyManagerIdentity)

		err = helper.Repositories.Resource.Delete(t.Context(), repo, metav1.DeleteOptions{})
		require.NoError(t, err, "should delete repository")

		helper.WaitForRepositoryDeleted(t, repo)

		helper.RequireDashboardsNotFound(t, "finalizer-remove-classic-uid")
	})

	t.Run("release-orphan-resources finalizer releases classic dashboards", func(t *testing.T) {
		const repo = "finalizer-release-classic"
		repoPath := filepath.Join(helper.ProvisioningPath, repo)

		classicDashboard := []byte(`{
			"uid": "finalizer-release-classic-uid",
			"title": "Classic Dashboard for Release Finalizer",
			"schemaVersion": 39,
			"panels": [],
			"tags": []
		}`)

		require.NoError(t, os.MkdirAll(repoPath, 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(repoPath, "classic.json"), classicDashboard, 0o600))

		helper.CreateLocalRepo(t, common.TestRepo{
			Name:       repo,
			LocalPath:  repoPath,
			SyncTarget: "folder",
		})

		helper.RequireRepoDashboardCount(t, repo, 1)

		dashboard, err := helper.DashboardsV1.Resource.Get(t.Context(), "finalizer-release-classic-uid", metav1.GetOptions{})
		require.NoError(t, err, "classic dashboard should exist after initial sync")
		require.Contains(t, dashboard.GetAnnotations(), utils.AnnoKeyManagerKind)
		require.Contains(t, dashboard.GetAnnotations(), utils.AnnoKeyManagerIdentity)

		helper.ReleaseAndDeleteRepository(t, repo)

		dashboard, err = helper.DashboardsV1.Resource.Get(t.Context(), "finalizer-release-classic-uid", metav1.GetOptions{})
		require.NoError(t, err, "classic dashboard should still exist after release")

		annotations := dashboard.GetAnnotations()
		require.NotContains(t, annotations, utils.AnnoKeyManagerKind, "managedBy annotation should be removed")
		require.NotContains(t, annotations, utils.AnnoKeyManagerIdentity, "managerId annotation should be removed")
		require.NotContains(t, annotations, utils.AnnoKeySourcePath, "sourcePath annotation should be removed")
		require.NotContains(t, annotations, utils.AnnoKeySourceChecksum, "sourceChecksum annotation should be removed")
	})
}

// TestIntegrationProvisioning_ReleaseRootFolderBeforeTopLevelFolders guards the release
// order for a folder-target repository: the resources lister sorts by name, so a top-level
// folder whose name sorts before the repository's root folder must still be released after it.
// Otherwise unified storage rejects the child because its parent is still repo-managed.
func TestIntegrationProvisioning_ReleaseRootFolderBeforeTopLevelFolders(t *testing.T) {
	helper := sharedHelper(t)

	// The root folder takes the repository name; "aaa-<hash>" sorts before it.
	const repo = "zzz-release-order"
	const dashboardUID = "release-order-dashboard"
	repoPath := filepath.Join(helper.ProvisioningPath, repo)

	dashboard := []byte(`{
		"uid": "` + dashboardUID + `",
		"title": "Release Order Dashboard",
		"schemaVersion": 39,
		"panels": [],
		"tags": []
	}`)
	require.NoError(t, os.MkdirAll(filepath.Join(repoPath, "aaa"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(repoPath, "aaa", "dashboard.json"), dashboard, 0o600))

	helper.CreateLocalRepo(t, common.TestRepo{
		Name:       repo,
		LocalPath:  repoPath,
		SyncTarget: "folder",
	})

	helper.RequireRepoDashboardCount(t, repo, 1)
	managedFolders := helper.RequireRepoFolderCount(t, repo, 2)

	folderNames := make([]string, 0, len(managedFolders))
	for _, f := range managedFolders {
		folderNames = append(folderNames, f.GetName())
	}
	require.Contains(t, folderNames, repo, "the root folder should be named after the repository")
	var childFolder string
	for _, name := range folderNames {
		if name != repo {
			childFolder = name
		}
	}
	require.Less(t, childFolder, repo, "the top-level folder must sort before the root folder for this test to be meaningful")

	helper.ReleaseAndDeleteRepository(t, repo)

	requireReleased := func(client *apis.K8sResourceClient, name string) {
		t.Helper()
		obj, err := client.Resource.Get(t.Context(), name, metav1.GetOptions{})
		require.NoError(t, err, "%s should still exist after release", name)
		annotations := obj.GetAnnotations()
		require.NotContains(t, annotations, utils.AnnoKeyManagerKind, "%s should have no manager kind", name)
		require.NotContains(t, annotations, utils.AnnoKeyManagerIdentity, "%s should have no manager identity", name)
	}
	requireReleased(helper.Folders, repo)
	requireReleased(helper.Folders, childFolder)
	requireReleased(helper.DashboardsV1, dashboardUID)
}

// TestIntegrationProvisioning_DeleteRepositoryClearsJobQueue verifies that a
// repository carrying the remove-pending-jobs finalizer can be deleted while
// jobs are queued against it, and that no jobs linger afterwards.
//
// Note: the environment runs a live job driver that also drains pending jobs,
// so this test cannot deterministically attribute a specific deletion to the
// finalizer — that behaviour (delete pending, preserve executing/orphan-cleanup
// jobs) is covered by the CleanupQueue unit tests. What it does guarantee is the
// end-to-end wiring: the finalizer is present and runs to completion (otherwise
// the repository would stay Terminating and WaitForRepositoryDeleted would time
// out), and the queue is empty once the repository is gone.
func TestIntegrationProvisioning_DeleteRepositoryClearsJobQueue(t *testing.T) {
	helper := sharedHelper(t)

	const repo = "finalizer-clear-queue"

	// Sync disabled so the repository controller does not enqueue its own sync job.
	helper.CreateLocalRepo(t, common.TestRepo{
		Name:       repo,
		SyncTarget: "folder",
		SkipSync:   true,
		Workflows:  []string{"write"},
	})

	// The remove-pending-jobs finalizer must be present for the queue to be cleared.
	createdRepo, err := helper.Repositories.Resource.Get(t.Context(), repo, metav1.GetOptions{})
	require.NoError(t, err)
	require.Contains(t, createdRepo.GetFinalizers(), repository.RemovePendingJobsFinalizer,
		"repository should carry the remove-pending-jobs finalizer")

	// countJobsForRepo counts the active jobs queued for the repository. It uses
	// assert (not require) so it is safe to call inside an EventuallyWithT loop.
	ctx := t.Context()
	countJobsForRepo := func(t assert.TestingT) int {
		list, err := helper.Jobs.Resource.List(ctx, metav1.ListOptions{})
		if !assert.NoError(t, err, "failed to list jobs") {
			return 0
		}
		var total int
		for _, job := range list.Items {
			if job.GetLabels()[jobs.LabelRepository] == repo {
				total++
			}
		}
		return total
	}

	// Delete and move jobs are authorized against the file they change, so it must exist.
	// The live job driver may run a job before the next one is created, so each job has its own file.
	helper.WriteToProvisioningPath(t, "queued-delete.json", common.DashboardJSON("queued-delete", "Queued delete", 1))
	helper.WriteToProvisioningPath(t, "queued-move.json", common.DashboardJSON("queued-move", "Queued move", 1))

	// Enqueue several kinds of job against the repository so the finalizer has queued work
	// to clear when the repository is deleted. A repository can queue only one job of each
	// kind, so the jobs differ by action.
	for _, spec := range []provisioning.JobSpec{
		{Action: provisioning.JobActionPull, Pull: &provisioning.SyncJobOptions{}},
		{Action: provisioning.JobActionDelete, Delete: &provisioning.DeleteJobOptions{Paths: []string{"queued-delete.json"}}},
		{Action: provisioning.JobActionMove, Move: &provisioning.MoveJobOptions{Paths: []string{"queued-move.json"}, TargetPath: "moved/"}},
		{Action: provisioning.JobActionFixFolderMetadata},
	} {
		spec.Repository = repo
		helper.CreateJob(t, spec)
	}

	// Deleting the repository must run the finalizer to completion (proven by the
	// repository actually being removed) and leave no jobs behind for it.
	require.NoError(t, helper.Repositories.Resource.Delete(t.Context(), repo, metav1.DeleteOptions{}),
		"should delete repository")
	helper.WaitForRepositoryDeleted(t, repo)

	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		assert.Zero(collect, countJobsForRepo(collect), "no jobs should remain queued for the deleted repository")
	}, common.WaitTimeoutDefault, common.WaitIntervalDefault, "queue should be cleared for the deleted repository")
}

// TestIntegrationProvisioning_ForceDeleteOrphanedManagedResources verifies that
// resources outliving their repository can be force-deleted by an admin, while the root
// folder of a live repository still cannot. The repository root folder carries a manager
// but no source path, so it used to fail with "managed resource is missing source path
// annotation" forever. A force delete stamps the folder terminating label first, so this
// also covers the metadata-only update of an orphan.
func TestIntegrationProvisioning_ForceDeleteOrphanedManagedResources(t *testing.T) {
	helper := sharedHelper(t)

	const repo = "orphaned-resources"
	helper.CreateLocalRepo(t, common.TestRepo{
		Name:       repo,
		Template:   common.TestdataPath("github.json.tmpl"),
		SyncTarget: "folder",
		Workflows:  []string{},
	})

	dashboards := helper.RequireRepoDashboardCount(t, repo, 3)
	helper.RequireRepoFolderCount(t, repo, 6)

	rootFolder, err := helper.Folders.Resource.Get(t.Context(), repo, metav1.GetOptions{})
	require.NoError(t, err)
	require.NotContains(t, rootFolder.GetAnnotations(), utils.AnnoKeySourcePath,
		"the repository root folder has no source path")

	forceDelete := metav1.DeleteOptions{GracePeriodSeconds: new(int64)}

	t.Run("resources of a live repository are still routed to the repository", func(t *testing.T) {
		err := helper.Folders.Resource.Delete(t.Context(), repo, forceDelete)
		require.Error(t, err, "root folder of a live repository must not be deletable directly")

		_, err = helper.Folders.Resource.Get(t.Context(), repo, metav1.GetOptions{})
		require.NoError(t, err, "root folder should still exist")
	})

	deleteRepositoryKeepResources(t, helper, repo)

	t.Run("orphaned resource with a source path can be deleted", func(t *testing.T) {
		dash := dashboards[0]
		require.Contains(t, dash.GetAnnotations(), utils.AnnoKeySourcePath)

		require.NoError(t, helper.DashboardsV1.Resource.Delete(t.Context(), dash.GetName(), metav1.DeleteOptions{}))
		_, err := helper.DashboardsV1.Resource.Get(t.Context(), dash.GetName(), metav1.GetOptions{})
		require.True(t, apierrors.IsNotFound(err), "dashboard should be deleted, got: %v", err)
	})

	t.Run("orphaned resource without a source path can be deleted", func(t *testing.T) {
		require.NoError(t, helper.Folders.Resource.Delete(t.Context(), repo, forceDelete))
		_, err := helper.Folders.Resource.Get(t.Context(), repo, metav1.GetOptions{})
		require.True(t, apierrors.IsNotFound(err), "root folder should be deleted, got: %v", err)
	})
}

func TestIntegrationProvisioning_JobPermissions(t *testing.T) {
	helper := sharedHelper(t)

	const repo = "job-permissions-test"
	testRepo := common.TestRepo{
		Name:       repo,
		SyncTarget: "folder",
		Workflows:  []string{"write"},
		Copies:     map[string]string{}, // No files needed for this test
	}
	helper.CreateLocalRepo(t, testRepo)

	helper.RequireRepoDashboardCount(t, repo, 0)
	helper.RequireRepoFolderCount(t, repo, 1)

	adminJobBody := common.AsJSON(provisioning.JobSpec{
		Action: provisioning.JobActionPull,
		Pull:   &provisioning.SyncJobOptions{},
	})

	editorJobBody := common.AsJSON(provisioning.JobSpec{
		Action: provisioning.JobActionFixFolderMetadata,
	})

	t.Run("editor can POST jobs", func(t *testing.T) {
		var statusCode int
		result := helper.EditorREST.Post().
			Namespace("default").
			Resource("repositories").
			Name(repo).
			SubResource("jobs").
			Body(editorJobBody).
			SetHeader("Content-Type", "application/json").
			Do(t.Context()).StatusCode(&statusCode)

		require.NoError(t, result.Error(), "editor should be able to POST jobs")
		require.Equal(t, http.StatusAccepted, statusCode, "should return 202 Accepted")

		// Verify the job was created
		obj, err := result.Get()
		require.NoError(t, err, "should get job object")
		unstruct, ok := obj.(*unstructured.Unstructured)
		require.True(t, ok, "expecting unstructured object")
		require.NotEmpty(t, unstruct.GetName(), "job should have a name")
	})

	t.Run("viewer cannot POST jobs", func(t *testing.T) {
		var statusCode int
		result := helper.ViewerREST.Post().
			Namespace("default").
			Resource("repositories").
			Name(repo).
			SubResource("jobs").
			Body(editorJobBody).
			SetHeader("Content-Type", "application/json").
			Do(t.Context()).StatusCode(&statusCode)

		require.Error(t, result.Error(), "viewer should not be able to POST jobs")
		require.Equal(t, http.StatusForbidden, statusCode, "should return 403 Forbidden")
		require.True(t, apierrors.IsForbidden(result.Error()), "error should be forbidden")
	})

	t.Run("admin can POST jobs", func(t *testing.T) {
		var statusCode int
		result := helper.AdminREST.Post().
			Namespace("default").
			Resource("repositories").
			Name(repo).
			SubResource("jobs").
			Body(adminJobBody).
			SetHeader("Content-Type", "application/json").
			Do(t.Context()).StatusCode(&statusCode)

		// Job might already exist from previous test, which is acceptable
		if apierrors.IsAlreadyExists(result.Error()) {
			// Wait for the existing job to complete
			helper.AwaitJobs(t, repo)
			return
		}

		require.NoError(t, result.Error(), "admin should be able to POST jobs")
		require.Equal(t, http.StatusAccepted, statusCode, "should return 202 Accepted")
	})
}

func TestIntegrationProvisioning_RefsPermissions(t *testing.T) {
	t.Skip("Disabled: provisioning sync jobs time out in CI")

	helper := sharedHelper(t)

	const repo = "refs-permissions-test"
	testRepo := common.TestRepo{
		Name:       repo,
		Template:   common.TestdataPath("github.json.tmpl"),
		SyncTarget: "folder",
		Path:       "grafana/",
		Workflows:  []string{},
	}
	helper.CreateLocalRepo(t, testRepo)

	helper.RequireRepoDashboardCount(t, repo, 3)
	helper.RequireRepoFolderCount(t, repo, 3)

	t.Run("editor can GET refs", func(t *testing.T) {
		var statusCode int
		result := helper.EditorREST.Get().
			Namespace("default").
			Resource("repositories").
			Name(repo).
			SubResource("refs").
			Do(t.Context()).StatusCode(&statusCode)

		require.NoError(t, result.Error(), "editor should be able to GET refs")
		require.Equal(t, http.StatusOK, statusCode, "should return 200 OK")

		// Verify we can parse the refs and it contains at least main branch
		refs := &provisioning.RefList{}
		err := result.Into(refs)
		require.NoError(t, err, "should parse refs response")
		require.NotEmpty(t, refs.Items, "should have at least one ref")
	})

	t.Run("viewer cannot GET refs", func(t *testing.T) {
		var statusCode int
		result := helper.ViewerREST.Get().
			Namespace("default").
			Resource("repositories").
			Name(repo).
			SubResource("refs").
			Do(t.Context()).StatusCode(&statusCode)

		require.Error(t, result.Error(), "viewer should not be able to GET refs")
		require.Equal(t, http.StatusForbidden, statusCode, "should return 403 Forbidden")
		require.True(t, apierrors.IsForbidden(result.Error()), "error should be forbidden")
	})

	t.Run("admin can GET refs", func(t *testing.T) {
		var statusCode int
		result := helper.AdminREST.Get().
			Namespace("default").
			Resource("repositories").
			Name(repo).
			SubResource("refs").
			Do(t.Context()).StatusCode(&statusCode)

		require.NoError(t, result.Error(), "admin should be able to GET refs")
		require.Equal(t, http.StatusOK, statusCode, "should return 200 OK")
	})
}

func TestIntegrationProvisioning_EmptyPath(t *testing.T) {
	helper := sharedHelper(t)

	t.Run("repository with empty path syncs from root", func(t *testing.T) {
		const repo = "empty-path-test"
		testRepo := common.TestRepo{
			Name:       repo,
			Template:   common.TestdataPath("github.json.tmpl"),
			SyncTarget: "folder",
			Workflows:  []string{},
		}
		helper.CreateLocalRepo(t, testRepo)

		helper.RequireRepoDashboardCount(t, repo, 3)
		helper.RequireRepoFolderCount(t, repo, 6)

		// Verify the repository has empty path
		repoObj, err := helper.Repositories.Resource.Get(t.Context(), repo, metav1.GetOptions{})
		require.NoError(t, err)
		path, _, _ := unstructured.NestedString(repoObj.Object, "spec", "github", "path")
		require.Equal(t, "", path, "repository should have empty path")

		// Clean up
		err = helper.Repositories.Resource.Delete(t.Context(), repo, metav1.DeleteOptions{})
		require.NoError(t, err)
		helper.WaitForRepositoryDeleted(t, repo)
	})

	t.Run("multiple repositories with empty path - duplicate root path is allowed", func(t *testing.T) {
		const repo1 = "empty-path-repo-1"
		const repo2 = "empty-path-repo-2"

		// Step 1: Create first repository with empty path - syncs successfully
		testRepo1 := common.TestRepo{
			Name:       repo1,
			Template:   common.TestdataPath("github.json.tmpl"),
			SyncTarget: "folder",
			Workflows:  []string{},
		}
		helper.CreateLocalRepo(t, testRepo1)

		helper.RequireRepoDashboardCount(t, repo1, 3)
		helper.RequireRepoFolderCount(t, repo1, 6)

		// Step 2: Create second repository with same URL, branch, and empty path. Sync stays
		// disabled so it doesn't race with repo1 over the same root tree; this only checks that
		// the duplicate path itself is no longer rejected at creation time.
		secondRepo := helper.RenderObject(t, common.TestdataPath("github.json.tmpl"), map[string]any{
			"Name":          repo2,
			"SyncEnabled":   false,
			"SyncTarget":    "folder",
			"WorkflowsJSON": `[]`,
		})
		_, err := helper.Repositories.Resource.Create(t.Context(), secondRepo, metav1.CreateOptions{})
		require.NoError(t, err, "Second repository with same URL, branch, and empty path should succeed")

		// Verify first repository has empty path
		repo1Obj, err := helper.Repositories.Resource.Get(t.Context(), repo1, metav1.GetOptions{})
		require.NoError(t, err)
		path1, _, _ := unstructured.NestedString(repo1Obj.Object, "spec", "github", "path")
		require.Equal(t, "", path1, "repo1 should have empty path")

		// Clean up
		err = helper.Repositories.Resource.Delete(t.Context(), repo2, metav1.DeleteOptions{})
		require.NoError(t, err)
		helper.WaitForRepositoryDeleted(t, repo2)

		err = helper.Repositories.Resource.Delete(t.Context(), repo1, metav1.DeleteOptions{})
		require.NoError(t, err)
		helper.WaitForRepositoryDeleted(t, repo1)
	})
}

func TestIntegrationProvisioning_RepositoryConnection(t *testing.T) {
	helper := sharedHelper(t)

	createOptions := metav1.CreateOptions{FieldValidation: "Strict"}
	privateKeyBase64 := base64.StdEncoding.EncodeToString([]byte(testPrivateKeyPEM))

	decryptService := helper.GetEnv().DecryptService
	require.NotNil(t, decryptService, "decrypt service not wired properly")

	// Create a connection first
	connection := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "provisioning.grafana.app/v0alpha1",
		"kind":       "Connection",
		"metadata": map[string]any{
			"name":      "test-connection",
			"namespace": "default",
		},
		"spec": map[string]any{
			"title": "Test Connection",
			"type":  "github",
			"github": map[string]any{
				"appID":          "123456",
				"installationID": "789012",
			},
		},
		"secure": map[string]any{
			"privateKey": map[string]any{
				"create": privateKeyBase64,
			},
		},
	}}

	c, err := helper.CreateGithubConnection(t, connection)
	require.NoError(t, err, "failed to create connection")

	connectionName := c.GetName()

	require.EventuallyWithT(t, func(collectT *assert.CollectT) {
		c, err := helper.Connections.Resource.Get(t.Context(), connectionName, metav1.GetOptions{})
		require.NoError(collectT, err, "can list values")
		conn := common.MustFromUnstructured[provisioning.Connection](t, c)
		require.NotEqual(collectT, 0, conn.Status.ObservedGeneration, "resource should be reconciled at least once")
		require.Equal(collectT, conn.Status.ObservedGeneration, conn.Generation, "resource should be reconciled")
		// Token should be there
		require.False(collectT, conn.Secure.Token.IsZero())
	}, time.Second*10, time.Second, "Expected connection to be reconciled")

	// Create a repository WITH the connection
	repoWithConnection := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "provisioning.grafana.app/v0alpha1",
		"kind":       "Repository",
		"metadata": map[string]any{
			"name":      "repo-with-connection",
			"namespace": "default",
		},
		"spec": map[string]any{
			"title": "Repo With Connection",
			"type":  "github",
			"sync": map[string]any{
				"enabled": false,
				"target":  "folder",
			},
			"github": map[string]any{
				"url":    "https://github.com/some/url",
				"branch": "main",
			},
			"connection": map[string]any{
				"name": connectionName,
			},
		},
	}}

	_, err = helper.Repositories.Resource.Create(t.Context(), repoWithConnection, createOptions)
	require.NoError(t, err, "failed to create repository with connection")

	require.EventuallyWithT(t, func(collectT *assert.CollectT) {
		repo, err := helper.Repositories.Resource.Get(t.Context(), "repo-with-connection", metav1.GetOptions{})
		require.NoError(collectT, err, "can get repository")
		r := common.MustFromUnstructured[provisioning.Repository](t, repo)
		require.NotEqual(collectT, 0, r.Status.ObservedGeneration, "resource should be reconciled at least once")
		require.Equal(collectT, r.Status.ObservedGeneration, r.Generation, "resource should be reconciled")
		// Token should be there
		require.False(collectT, r.Secure.Token.IsZero())
		// Verify fieldErrors field exists (may be empty or contain validation warnings)
		// fieldErrors are populated from testResults and may contain warnings even when healthy
		require.NotNil(collectT, r.Status.FieldErrors, "fieldErrors field should exist in status")

		decrypted, err := decryptService.Decrypt(t.Context(), "provisioning.grafana.app", r.GetNamespace(), r.Secure.Token.Name)
		require.NoError(collectT, err, "decryption error")
		require.Len(collectT, decrypted, 1)

		val := decrypted[r.Secure.Token.Name].Value()
		require.NotNil(collectT, val)
		require.Equal(collectT, "someToken", val.DangerouslyExposeAndConsumeValue())
	}, time.Second*10, time.Second, "Expected repo to be reconciled")

	// Setting up main triggering conditions to verify token is re-generated when
	// needed, even if all other conditions are not triggered.
	// Retries on conflict errors caused by optimistic locking.
	// TODO: extract this to a helper function
	var firstReconciledRepo *provisioning.Repository
	const maxStatusRetries = 5
	for attempt := range maxStatusRetries {
		repoUnstructured, err := helper.Repositories.Resource.Get(t.Context(), "repo-with-connection", metav1.GetOptions{})
		require.NoError(t, err, "can get repository")
		firstReconciledRepo = common.MustFromUnstructured[provisioning.Repository](t, repoUnstructured)

		now := time.Now()
		firstReconciledRepo.Status.ObservedGeneration = firstReconciledRepo.Generation
		firstReconciledRepo.Status.Sync = provisioning.SyncStatus{
			State:     provisioning.JobStateSuccess,
			JobID:     firstReconciledRepo.Status.Sync.JobID,
			Started:   now.UnixMilli(),
			Finished:  now.UnixMilli(),
			Scheduled: now.UnixMilli(),
			LastRef:   firstReconciledRepo.Status.Sync.LastRef,
		}
		firstReconciledRepo.Status.Health = provisioning.RepositoryHealthStatus{
			Healthy: true,
			Checked: now.UnixMilli(),
		}
		firstReconciledRepo.Status.Token = provisioning.RepositoryTokenStatus{
			LastUpdated: now.Add(-2 * time.Minute).UnixMilli(),
			Expiration:  now.Add(-time.Minute).UnixMilli(),
		}
		firstReconciledRepo.Status.FieldErrors = []provisioning.ErrorDetails{}
		firstReconciledRepo.Status.Conditions = []metav1.Condition{
			{
				Type:               provisioning.ConditionTypeReady,
				Status:             metav1.ConditionTrue,
				ObservedGeneration: firstReconciledRepo.Generation,
				LastTransitionTime: metav1.Time{Time: now},
				Reason:             provisioning.ReasonAvailable,
			},
		}
		updatedRepo := common.MustToUnstructured(t, firstReconciledRepo)
		// This should also trigger a reconciliation loop
		_, err = helper.Repositories.Resource.UpdateStatus(t.Context(), updatedRepo, metav1.UpdateOptions{})
		if err == nil {
			break
		}
		if apierrors.IsConflict(err) && attempt < maxStatusRetries-1 {
			continue
		}
		require.NoError(t, err, "failed to update status")
	}

	require.EventuallyWithT(t, func(collectT *assert.CollectT) {
		repo, err := helper.Repositories.Resource.Get(t.Context(), "repo-with-connection", metav1.GetOptions{})
		require.NoError(collectT, err, "can get repository")
		r := common.MustFromUnstructured[provisioning.Repository](t, repo)
		// Token should be there
		require.False(collectT, r.Secure.Token.IsZero())
		// and different from the previous one
		require.NotEqual(collectT,
			firstReconciledRepo.Secure.Token.Name,
			r.Secure.Token.Name,
			"token should be updated",
		)

		// Just checking the token is what is going to be returned by the mock GH API
		decrypted, err := decryptService.Decrypt(t.Context(), "provisioning.grafana.app", r.GetNamespace(), r.Secure.Token.Name)
		require.NoError(collectT, err, "decryption error")
		require.Len(collectT, decrypted, 1)

		val := decrypted[r.Secure.Token.Name].Value()
		require.NotNil(collectT, val)
		require.Equal(collectT, "someToken", val.DangerouslyExposeAndConsumeValue())
	}, time.Second*10, time.Second, "Expected repo token to be regenerated")
}

func TestIntegrationProvisioning_RepositoryUnhealthyWithValidationErrors(t *testing.T) {
	helper := sharedHelper(t)

	namespace := "default"

	// Create typed client from REST config
	restConfig := helper.Org1.Admin.NewRestConfig()
	provisioningClient, err := clientset.NewForConfig(restConfig)
	require.NoError(t, err)
	repoClient := provisioningClient.ProvisioningV0alpha1().Repositories(namespace)
	privateKeyBase64 := base64.StdEncoding.EncodeToString([]byte(testPrivateKeyPEM))

	// Create a connection first
	connection := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "provisioning.grafana.app/v0alpha1",
		"kind":       "Connection",
		"metadata": map[string]any{
			"name":      "test-connection-invalid-repo",
			"namespace": namespace,
		},
		"spec": map[string]any{
			"title": "Test Connection",
			"type":  "github",
			"github": map[string]any{
				"appID":          "123456",
				"installationID": "789012",
			},
		},
		"secure": map[string]any{
			"privateKey": map[string]any{
				"create": privateKeyBase64,
			},
		},
	}}

	c, err := helper.CreateGithubConnection(t, connection)
	require.NoError(t, err, "failed to create connection")

	connectionName := c.GetName()

	t.Cleanup(func() {
		cleanupCtx := context.WithoutCancel(t.Context())
		_ = helper.Connections.Resource.Delete(cleanupCtx, connectionName, metav1.DeleteOptions{})
	})

	t.Run("repository with non-existent branch becomes unhealthy with fieldErrors", func(t *testing.T) {
		// Create a repository with a non-existent branch
		repoUnstructured := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "provisioning.grafana.app/v0alpha1",
			"kind":       "Repository",
			"metadata": map[string]any{
				"name":      "test-repo-invalid-branch",
				"namespace": namespace,
			},
			"spec": map[string]any{
				"title": "Repo With Invalid Branch",
				"type":  "github",
				"sync": map[string]any{
					"enabled": false,
					"target":  "folder",
				},
				"github": map[string]any{
					"url":    "https://github.com/grafana/grafana-git-sync-demo",
					"branch": "non-existent-branch-12345", // This branch doesn't exist
				},
				"connection": map[string]any{
					"name": connectionName,
				},
			},
		}}

		createdUnstructured, err := helper.Repositories.Resource.Create(t.Context(), repoUnstructured, metav1.CreateOptions{})
		require.NoError(t, err)
		require.NotNil(t, createdUnstructured)

		repoName := createdUnstructured.GetName()

		t.Cleanup(func() {
			cleanupCtx := context.WithoutCancel(t.Context())
			_ = helper.Repositories.Resource.Delete(cleanupCtx, repoName, metav1.DeleteOptions{})
		})

		// Wait for reconciliation - repository should become unhealthy due to invalid branch
		require.Eventually(t, func() bool {
			repo, err := repoClient.Get(t.Context(), repoName, metav1.GetOptions{})
			if err != nil {
				return false
			}
			// Repository should be reconciled and marked unhealthy
			return repo.Status.ObservedGeneration == repo.Generation &&
				repo.Status.Health.Checked > 0 &&
				!repo.Status.Health.Healthy
		}, 15*time.Second, 500*time.Millisecond, "repository should be reconciled and marked unhealthy")

		// Verify the repository is unhealthy and has fieldErrors
		repo, err := repoClient.Get(t.Context(), repoName, metav1.GetOptions{})
		require.NoError(t, err)
		assert.False(t, repo.Status.Health.Healthy, "repository should be unhealthy")
		assert.Equal(t, repo.Generation, repo.Status.ObservedGeneration, "repository should be reconciled")
		assert.Greater(t, repo.Status.Health.Checked, int64(0), "health check timestamp should be set")

		// Verify fieldErrors are populated with validation errors - be strict and explicit
		require.Len(t, repo.Status.FieldErrors, 1, "fieldErrors should contain exactly one error")

		tokenError := repo.Status.FieldErrors[0]

		assert.Equal(t, metav1.CauseTypeFieldValueInvalid, tokenError.Type, "Type must be FieldValueInvalid")
		assert.Equal(t, "secure.token", tokenError.Field, "Field must be secure.token")
		assert.Equal(t, "authentication failed: the Git server returned HTTP 401 Unauthorized", tokenError.Detail, "Detail must name the 401 the Git server returned")
		assert.Empty(t, tokenError.Origin, "Origin must be empty")

		t.Logf("Verified token fieldError: Type=%s, Field=%s, Detail=%s, Origin=%s",
			tokenError.Type, tokenError.Field, tokenError.Detail, tokenError.Origin)
	})

	t.Run("repository with non-existent repository URL becomes unhealthy with fieldErrors", func(t *testing.T) {
		// Create a repository with a non-existent repository URL
		repoUnstructured := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "provisioning.grafana.app/v0alpha1",
			"kind":       "Repository",
			"metadata": map[string]any{
				"name":      "test-repo-invalid-url",
				"namespace": namespace,
			},
			"spec": map[string]any{
				"title": "Repo With Invalid URL",
				"type":  "github",
				"sync": map[string]any{
					"enabled": false,
					"target":  "folder",
				},
				"github": map[string]any{
					"url":    "https://github.com/non-existent-org/non-existent-repo-12345",
					"branch": "main",
				},
				"connection": map[string]any{
					"name": connectionName,
				},
			},
		}}

		createdUnstructured, err := helper.Repositories.Resource.Create(t.Context(), repoUnstructured, metav1.CreateOptions{})
		require.NoError(t, err)
		require.NotNil(t, createdUnstructured)

		repoName := createdUnstructured.GetName()

		t.Cleanup(func() {
			cleanupCtx := context.WithoutCancel(t.Context())
			_ = helper.Repositories.Resource.Delete(cleanupCtx, repoName, metav1.DeleteOptions{})
		})

		// Wait for reconciliation - repository should become unhealthy due to invalid repository URL
		require.Eventually(t, func() bool {
			repo, err := repoClient.Get(t.Context(), repoName, metav1.GetOptions{})
			if err != nil {
				return false
			}
			// Repository should be reconciled and marked unhealthy
			return repo.Status.ObservedGeneration == repo.Generation &&
				repo.Status.Health.Checked > 0 &&
				!repo.Status.Health.Healthy
		}, 15*time.Second, 500*time.Millisecond, "repository should be reconciled and marked unhealthy")

		// Verify the repository is unhealthy and has fieldErrors
		repo, err := repoClient.Get(t.Context(), repoName, metav1.GetOptions{})
		require.NoError(t, err)
		assert.False(t, repo.Status.Health.Healthy, "repository should be unhealthy")
		assert.Equal(t, repo.Generation, repo.Status.ObservedGeneration, "repository should be reconciled")
		assert.Greater(t, repo.Status.Health.Checked, int64(0), "health check timestamp should be set")

		// Verify fieldErrors are populated with validation errors - be strict and explicit
		require.Len(t, repo.Status.FieldErrors, 1, "fieldErrors should contain exactly one error")

		tokenError := repo.Status.FieldErrors[0]

		// Verify all fields explicitly - authorization check fails first before URL check
		assert.Equal(t, metav1.CauseTypeFieldValueInvalid, tokenError.Type, "Type must be FieldValueInvalid")
		assert.Equal(t, "secure.token", tokenError.Field, "Field must be secure.token")
		assert.Equal(t, "authentication failed: the Git server returned HTTP 401 Unauthorized", tokenError.Detail, "Detail must name the 401 the Git server returned")
		assert.Empty(t, tokenError.Origin, "Origin must be empty")

		t.Logf("Verified token fieldError: Type=%s, Field=%s, Detail=%s, Origin=%s",
			tokenError.Type, tokenError.Field, tokenError.Detail, tokenError.Origin)
	})
}

func TestIntegrationRepositoryController_FieldErrorsCleared(t *testing.T) {
	helper := sharedHelper(t)

	namespace := "default"

	// Create typed client from REST config
	restConfig := helper.Org1.Admin.NewRestConfig()
	provisioningClient, err := clientset.NewForConfig(restConfig)
	require.NoError(t, err)
	repoClient := provisioningClient.ProvisioningV0alpha1().Repositories(namespace)

	t.Run("repository fieldErrors are cleared when repository becomes healthy", func(t *testing.T) {
		// Create a local repository that will be healthy
		repoPath := helper.ProvisioningPath
		repoName := "test-repo-field-errors-cleared"

		// Create repository directory
		err := os.MkdirAll(repoPath, 0o750)
		require.NoError(t, err)

		// Create a repository that will be healthy initially
		repoUnstructured := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "provisioning.grafana.app/v0alpha1",
			"kind":       "Repository",
			"metadata": map[string]any{
				"name":      repoName,
				"namespace": namespace,
			},
			"spec": map[string]any{
				"title": "Repo Field Errors Cleared Test",
				"type":  "local",
				"sync": map[string]any{
					"enabled": false,
					"target":  "folder",
				},
				"local": map[string]any{
					"path": repoPath,
				},
			},
		}}

		createdUnstructured, err := helper.Repositories.Resource.Create(t.Context(), repoUnstructured, metav1.CreateOptions{})
		require.NoError(t, err)
		require.NotNil(t, createdUnstructured)

		t.Cleanup(func() {
			cleanupCtx := context.WithoutCancel(t.Context())
			_ = helper.Repositories.Resource.Delete(cleanupCtx, repoName, metav1.DeleteOptions{})
		})

		// Wait for repository to become healthy
		require.Eventually(t, func() bool {
			repo, err := repoClient.Get(t.Context(), repoName, metav1.GetOptions{})
			if err != nil {
				return false
			}
			return repo.Status.ObservedGeneration == repo.Generation &&
				repo.Status.Health.Checked > 0 &&
				repo.Status.Health.Healthy &&
				len(repo.Status.FieldErrors) == 0
		}, 15*time.Second, 500*time.Millisecond, "repository should be healthy")

		// Verify repository is healthy with no fieldErrors
		repoHealthy, err := repoClient.Get(t.Context(), repoName, metav1.GetOptions{})
		require.NoError(t, err)
		assert.True(t, repoHealthy.Status.Health.Healthy, "repository should be healthy")
		assert.Empty(t, repoHealthy.Status.FieldErrors, "fieldErrors should be empty when healthy")

		// Remove the repository directory to make it unhealthy
		err = os.RemoveAll(repoPath)
		require.NoError(t, err)

		// Trigger health check by updating the repository spec
		latestUnstructured, err := helper.Repositories.Resource.Get(t.Context(), repoName, metav1.GetOptions{})
		require.NoError(t, err)
		updatedUnstructured := latestUnstructured.DeepCopy()
		// Update title to trigger reconciliation
		updatedUnstructured.Object["spec"].(map[string]any)["title"] = "Updated Title"
		_, err = helper.Repositories.Resource.Update(t.Context(), updatedUnstructured, metav1.UpdateOptions{})
		require.NoError(t, err)

		// Wait for repository to become unhealthy with fieldErrors
		require.Eventually(t, func() bool {
			repo, err := repoClient.Get(t.Context(), repoName, metav1.GetOptions{})
			if err != nil {
				return false
			}
			return repo.Status.ObservedGeneration == repo.Generation &&
				repo.Status.Health.Checked > 0 &&
				!repo.Status.Health.Healthy &&
				len(repo.Status.FieldErrors) > 0
		}, 15*time.Second, 500*time.Millisecond, "repository should be unhealthy with fieldErrors")

		// Verify fieldErrors are present
		repoWithErrors, err := repoClient.Get(t.Context(), repoName, metav1.GetOptions{})
		require.NoError(t, err)
		require.Greater(t, len(repoWithErrors.Status.FieldErrors), 0, "fieldErrors should be present when unhealthy")

		// Recreate the repository directory to make it healthy again
		err = os.MkdirAll(repoPath, 0o750)
		require.NoError(t, err)

		// Trigger health check by updating the repository spec again
		latestUnstructured2, err := helper.Repositories.Resource.Get(t.Context(), repoName, metav1.GetOptions{})
		require.NoError(t, err)
		updatedUnstructured2 := latestUnstructured2.DeepCopy()
		// Update title again to trigger reconciliation
		updatedUnstructured2.Object["spec"].(map[string]any)["title"] = "Final Title"
		_, err = helper.Repositories.Resource.Update(t.Context(), updatedUnstructured2, metav1.UpdateOptions{})
		require.NoError(t, err)

		// Wait for reconciliation - repository should become healthy and fieldErrors should be cleared
		require.Eventually(t, func() bool {
			repo, err := repoClient.Get(t.Context(), repoName, metav1.GetOptions{})
			if err != nil {
				return false
			}
			// First ensure it's reconciled
			if repo.Status.ObservedGeneration != repo.Generation {
				return false
			}
			// Then check health
			if repo.Status.Health.Checked == 0 || !repo.Status.Health.Healthy {
				return false
			}
			// Finally check fieldErrors are cleared
			return len(repo.Status.FieldErrors) == 0
		}, 30*time.Second, 1*time.Second, "repository should be healthy with fieldErrors cleared")

		// Verify fieldErrors are cleared
		repoHealthyAgain, err := repoClient.Get(t.Context(), repoName, metav1.GetOptions{})
		require.NoError(t, err)
		assert.True(t, repoHealthyAgain.Status.Health.Healthy, "repository should be healthy")
		assert.Empty(t, repoHealthyAgain.Status.FieldErrors, "fieldErrors should be cleared when repository becomes healthy")
	})
}

func TestIntegrationRepositoryController_DefaultBranch(t *testing.T) {
	helper := sharedHelper(t)

	namespace := "default"
	defaultBranchName := "defaultBranchName"

	repoFactory := helper.GetEnv().GithubRepoFactory
	repoFactory.Client = ghmock.NewMockedHTTPClient(
		ghmock.WithRequestMatchHandler(
			ghmock.GetReposByOwnerByRepo,
			http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
				repo := &github.Repository{
					ID:            new(int64(12345)),
					Name:          new("name"),
					DefaultBranch: &defaultBranchName,
				}
				_, _ = w.Write(ghmock.MustMarshal(repo))
			}),
		),
	)
	helper.SetGithubRepositoryFactory(repoFactory)

	// Create typed client from REST config
	restConfig := helper.Org1.Admin.NewRestConfig()
	provisioningClient, err := clientset.NewForConfig(restConfig)
	require.NoError(t, err)
	repoClient := provisioningClient.ProvisioningV0alpha1().Repositories(namespace)

	t.Run("default branch gets retrieved for repository", func(t *testing.T) {
		repoName := "repo-with-empty-branch"

		// Create a repository that will be healthy initially
		repoUnstructured := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "provisioning.grafana.app/v0alpha1",
			"kind":       "Repository",
			"metadata": map[string]any{
				"name":      "repo-with-empty-branch",
				"namespace": "default",
			},
			"spec": map[string]any{
				"title": "Repo With Connection",
				"type":  "github",
				"sync": map[string]any{
					"enabled": false,
					"target":  "folder",
				},
				"github": map[string]any{
					"url": "https://github.com/a/path",
					// Empty branch!
					"branch": "",
				},
				// Empty workflows to not trigger a token check
				"workflows": []string{},
			},
			"secure": map[string]any{
				"token": map[string]any{
					"create": "someToken",
				},
			},
		}}

		createdUnstructured, err := helper.Repositories.Resource.Create(t.Context(), repoUnstructured, metav1.CreateOptions{})
		require.NoError(t, err)
		require.NotNil(t, createdUnstructured)

		t.Cleanup(func() {
			cleanupCtx := context.WithoutCancel(t.Context())
			_ = helper.Repositories.Resource.Delete(cleanupCtx, repoName, metav1.DeleteOptions{})
		})

		// Wait for reconciliation - repository should have branch name
		require.EventuallyWithT(t, func(collect *assert.CollectT) {
			repo, err := repoClient.Get(t.Context(), repoName, metav1.GetOptions{})
			require.NoError(collect, err, "issue getting repo")
			require.Equal(collect, repo.Generation, repo.Status.ObservedGeneration, "repo should be reconciled")
			require.Equal(collect, defaultBranchName, repo.Spec.GitHub.Branch, "default branch should be set")
		}, 30*time.Second, 1*time.Second, "repository should have default branch")
	})
}

func TestIntegrationRepositoryController_DefaultBranchUnavailable(t *testing.T) {
	for _, statusCode := range []int{http.StatusServiceUnavailable, http.StatusGatewayTimeout} {
		t.Run(http.StatusText(statusCode), func(t *testing.T) {
			helper := sharedHelper(t)
			helper.GetEnv().GithubRepoFactory.Client = ghmock.NewMockedHTTPClient(
				ghmock.WithRequestMatchHandler(
					ghmock.GetReposByOwnerByRepo,
					http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(statusCode)
						_ = json.NewEncoder(w).Encode(map[string]string{"message": http.StatusText(statusCode)})
					}),
				),
			)

			provisioningClient, err := clientset.NewForConfig(helper.Org1.Admin.NewRestConfig())
			require.NoError(t, err)
			repoClient := provisioningClient.ProvisioningV0alpha1().Repositories("default")
			repoName := fmt.Sprintf("repo-default-branch-%d", statusCode)
			input := helper.RenderObject(t, common.TestdataPath("github.json.tmpl"), map[string]any{
				"Name":            repoName,
				"URL":             "https://github.com/a/path",
				"Token":           "someToken",
				"SyncEnabled":     false,
				"WorkflowsJSON":   `[]`,
				"WebhookDisabled": true,
			})
			require.NoError(t, unstructured.SetNestedField(input.Object, "", "spec", "github", "branch"))
			_, err = helper.Repositories.Resource.Create(t.Context(), input, metav1.CreateOptions{})
			require.NoError(t, err)
			t.Cleanup(func() {
				assert.NoError(t, repoClient.Delete(context.WithoutCancel(t.Context()), repoName, metav1.DeleteOptions{}))
			})

			require.EventuallyWithT(t, func(collect *assert.CollectT) {
				repo, err := repoClient.Get(t.Context(), repoName, metav1.GetOptions{})
				if !assert.NoError(collect, err) {
					return
				}
				assert.Empty(collect, repo.Spec.GitHub.Branch)
				assert.Less(collect, repo.Status.ObservedGeneration, repo.Generation)
				assert.False(collect, repo.Status.Health.Healthy)
				assert.Positive(collect, repo.Status.Health.Checked)
				assert.Equal(collect, provisioning.HealthFailureHealth, repo.Status.Health.Error)
				wantMessage := "failed to get repository metadata: " + repository.ErrServerUnavailable.Error()
				assert.Equal(collect, []string{wantMessage}, repo.Status.Health.Message)

				ready := common.FindCondition(repo.Status.Conditions, provisioning.ConditionTypeReady)
				if !assert.NotNil(collect, ready) {
					return
				}
				assert.Equal(collect, metav1.ConditionFalse, ready.Status)
				assert.Equal(collect, provisioning.ReasonServiceUnavailable, ready.Reason)
				assert.Equal(collect, repo.Generation, ready.ObservedGeneration)
				assert.Equal(collect, wantMessage, ready.Message)
			}, common.WaitTimeoutDefault, common.WaitIntervalDefault,
				"a GitHub default-branch outage should be persisted as unhealthy")
		})
	}
}

// TestIntegrationProvisioning_ConcurrentRepositoryCreation tests creating multiple repositories
// concurrently with secure tokens, which triggers secret storage operations.
// This simulates what happens with 'grafanactl resources push' when pushing multiple
// repository definitions at once.
//
// Before PR #118820, this would frequently fail with:
//
//	Error: migration failed (id = add lease_created index to secret_secure_value):
//	database is locked (5) (SQLITE_BUSY)
func TestIntegrationProvisioning_ConcurrentRepositoryCreation(t *testing.T) {
	helper := sharedHelper(t)

	// Number of repositories to create concurrently
	// This simulates what happens with 'grafanactl resources push' when pushing
	// multiple repository definitions at once
	const numRepos = 10

	// Use sync.WaitGroup to ensure all goroutines complete
	var wg sync.WaitGroup
	type result struct {
		name string
		err  error
	}
	results := make(chan result, numRepos)

	// Create repositories concurrently
	for i := range numRepos {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			repoName := fmt.Sprintf("concurrent-repo-%d", idx)

			// Create repository with secure token (this triggers secret storage migrations)
			repo := &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "provisioning.grafana.app/v0alpha1",
					"kind":       "Repository",
					"metadata": map[string]any{
						"name":      repoName,
						"namespace": "default",
					},
					"spec": map[string]any{
						"title":       fmt.Sprintf("Concurrent Test Repo %d", idx),
						"description": fmt.Sprintf("Test repository for concurrent creation stress test %d", idx),
						"type":        "github",
						"github": map[string]any{
							"url":    "https://github.com/grafana/grafana-git-sync-demo",
							"branch": "integration-test",
							"path":   "grafana/",
						},
						"sync": map[string]any{
							"enabled": false,
						},
					},
					"secure": map[string]any{
						// Include a secure token to trigger secret storage operations
						"token": map[string]any{
							"create": fmt.Sprintf("test-token-%d", idx),
						},
					},
				},
			}

			_, err := helper.Repositories.Resource.Create(t.Context(), repo, metav1.CreateOptions{})
			results <- result{name: repoName, err: err}
		}(i)
	}

	// Close the results channel once all goroutines complete
	go func() {
		wg.Wait()
		close(results)
	}()

	// Collect all results
	var errors []error
	successCount := 0
	for res := range results {
		if res.err != nil {
			errors = append(errors, fmt.Errorf("%s: %w", res.name, res.err))
		} else {
			successCount++
		}
	}

	// All repositories should be created successfully without SQLITE_BUSY errors
	if len(errors) > 0 {
		t.Errorf("Failed to create %d/%d repositories concurrently:", len(errors), numRepos)
		for _, err := range errors {
			t.Logf("  - %v", err)
			// Check specifically for SQLITE_BUSY errors
			if strings.Contains(err.Error(), "SQLITE_BUSY") || strings.Contains(err.Error(), "database is locked") {
				t.Errorf("SQLITE_BUSY deadlock detected! PR #118820 may not have fully resolved the issue.")
			}
		}
		t.FailNow()
	}

	require.Equal(t, numRepos, successCount, "All repositories should be created successfully")

	// Verify all repositories exist and have their secure tokens
	for i := range numRepos {
		repoName := fmt.Sprintf("concurrent-repo-%d", i)
		repo, err := helper.Repositories.Resource.Get(t.Context(), repoName, metav1.GetOptions{})
		require.NoError(t, err, "Repository %s should exist", repoName)

		// Verify the secure token was created
		tokenName, found, err := unstructured.NestedString(repo.Object, "secure", "token", "name")
		require.NoError(t, err, "Should be able to read secure token name")
		require.True(t, found, "Repository %s should have a secure token", repoName)
		require.NotEmpty(t, tokenName, "Secure token name should not be empty")
	}

	t.Logf("Successfully created %d repositories concurrently without deadlocks", numRepos)
}

func TestIntegrationProvisioning_FolderTitleUpdatesOnSync(t *testing.T) {
	helper := sharedHelper(t)

	const repoName = "folder-title-update-test"
	const initialTitle = "Initial Folder Title"
	const updatedTitle = "Updated Folder Title"

	helper.CreateLocalRepo(t, common.TestRepo{
		Name:       repoName,
		SyncTarget: "folder",
		Copies:     map[string]string{"../testdata/all-panels.json": "all-panels.json"},
		Title:      initialTitle,
	})

	helper.RequireRepoDashboardCount(t, repoName, 1)
	helper.RequireRepoFolderCount(t, repoName, 1)

	// Verify the root folder has the initial title.
	// The root folder for a folder-sync repo has the same name as the repository.
	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		folderObj, err := helper.Folders.Resource.Get(t.Context(), repoName, metav1.GetOptions{})
		if !assert.NoError(collect, err, "should be able to get the root folder") {
			return
		}
		title, _, _ := unstructured.NestedString(folderObj.Object, "spec", "title")
		assert.Equal(collect, initialTitle, title, "folder should have the initial title")
	}, common.WaitTimeoutDefault, common.WaitIntervalDefault, "root folder should have initial title")

	// Update the repository spec.title to a new value.
	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		repoObj, err := helper.Repositories.Resource.Get(t.Context(), repoName, metav1.GetOptions{})
		if !assert.NoError(collect, err, "should be able to get repository") {
			return
		}
		err = unstructured.SetNestedField(repoObj.Object, updatedTitle, "spec", "title")
		require.NoError(t, err, "should be able to set new title")

		_, err = helper.Repositories.Resource.Update(t.Context(), repoObj, metav1.UpdateOptions{})
		assert.NoError(collect, err, "should be able to update repository title")
	}, common.WaitTimeoutDefault, common.WaitIntervalDefault, "should update repository title")

	// Trigger a sync, which calls EnsureFolderExists for the root folder.
	helper.SyncAndWait(t, repoName, nil)

	// Verify the root folder title was updated.
	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		folderObj, err := helper.Folders.Resource.Get(t.Context(), repoName, metav1.GetOptions{})
		if !assert.NoError(collect, err, "should be able to get the root folder") {
			return
		}
		title, _, _ := unstructured.NestedString(folderObj.Object, "spec", "title")
		assert.Equal(collect, updatedTitle, title, "folder title should be updated after sync")
	}, common.WaitTimeoutDefault, common.WaitIntervalDefault, "root folder title should be updated after sync")
}

// filesStatus issues a raw request to the repository files endpoint and returns the HTTP status
// code with the API error, so the response's own shape can be asserted.
func filesStatus(t *testing.T, helper *common.ProvisioningTestHelper, verb, repo, path string) (int, error) {
	t.Helper()
	req := helper.AdminREST.Get()
	if verb == http.MethodDelete {
		req = helper.AdminREST.Delete()
	}
	var statusCode int
	result := req.
		Namespace("default").
		Resource("repositories").
		Name(repo).
		Suffix("files", path).
		Do(t.Context()).
		StatusCode(&statusCode)
	return statusCode, result.Error()
}

// requireRepositoryNotFound asserts the response identifies the repository in the request path as
// the missing thing. Routing a managed write relies on these details to tell a deleted repository
// apart from a missing file inside a live one.
func requireRepositoryNotFound(t *testing.T, repo string, code int, err error) {
	t.Helper()
	require.Equal(t, http.StatusNotFound, code)
	require.True(t, apierrors.IsNotFound(err), "got: %v", err)

	status, ok := errors.AsType[*apierrors.StatusError](err)
	require.True(t, ok, "got %T: %v", err, err)
	require.Equal(t, metav1.StatusReasonNotFound, status.ErrStatus.Reason)
	require.NotNil(t, status.ErrStatus.Details, "the response must name what was not found")
	require.Equal(t, provisioning.GROUP, status.ErrStatus.Details.Group)
	require.Equal(t, "repositories", status.ErrStatus.Details.Kind)
	require.Equal(t, repo, status.ErrStatus.Details.Name)
}

// detailsKind reads the details kind of an API error, empty when it names nothing.
func detailsKind(err error) string {
	status, ok := errors.AsType[*apierrors.StatusError](err)
	if !ok || status.ErrStatus.Details == nil {
		return ""
	}
	return status.ErrStatus.Details.Kind
}

// dashboardCopyForRepo writes a copy of a test dashboard with the repository name added to its name.
// Orphaned dashboards stay managed by their deleted repository, so a second repository in the same
// test cannot sync the same dashboard name.
func dashboardCopyForRepo(t *testing.T, from, repo string) string {
	t.Helper()
	raw, err := os.ReadFile(from) //nolint:gosec
	require.NoError(t, err)
	var dashboard map[string]any
	require.NoError(t, json.Unmarshal(raw, &dashboard))
	metadata, ok := dashboard["metadata"].(map[string]any)
	require.True(t, ok, "%s has no metadata", from)
	metadata["name"] = fmt.Sprintf("%s-%s", metadata["name"], repo)

	out, err := json.Marshal(dashboard)
	require.NoError(t, err)
	copyPath := filepath.Join(t.TempDir(), filepath.Base(from))
	require.NoError(t, os.WriteFile(copyPath, out, 0o600))
	return copyPath
}

// orphanedRepoResources syncs a folder-target repository with a nested directory, then deletes the
// repository while keeping only the cleanup finalizer so its resources are left behind. It returns
// the names of the resources that outlived it.
func orphanedRepoResources(t *testing.T, helper *common.ProvisioningTestHelper, repo string) (rootDashboard, nestedDashboard, nestedFolder string) {
	t.Helper()

	helper.CreateLocalRepo(t, common.TestRepo{
		Name:       repo,
		SyncTarget: "folder",
		Copies: map[string]string{
			dashboardCopyForRepo(t, "../testdata/all-panels.json", repo):   "dashboard.json",
			dashboardCopyForRepo(t, "../testdata/text-options.json", repo): "nested/nested-dashboard.json",
		},
	})

	bySourcePath := map[string]string{}
	for _, d := range helper.RequireRepoDashboardCount(t, repo, 2) {
		bySourcePath[d.GetAnnotations()[utils.AnnoKeySourcePath]] = d.GetName()
	}
	rootDashboard = bySourcePath["dashboard.json"]
	nestedDashboard = bySourcePath["nested/nested-dashboard.json"]
	require.NotEmpty(t, rootDashboard, "source paths: %v", bySourcePath)
	require.NotEmpty(t, nestedDashboard, "source paths: %v", bySourcePath)

	for _, f := range helper.RequireRepoFolderCount(t, repo, 2) {
		if f.GetName() != repo {
			nestedFolder = f.GetName()
		}
	}
	require.NotEmpty(t, nestedFolder, "the nested directory should have produced a folder")

	rootFolder, err := helper.Folders.Resource.Get(t.Context(), repo, metav1.GetOptions{})
	require.NoError(t, err)
	require.NotContains(t, rootFolder.GetAnnotations(), utils.AnnoKeySourcePath,
		"the root folder represents the repository, not a file")

	deleteRepositoryKeepResources(t, helper, repo)

	_, err = helper.Folders.Resource.Get(t.Context(), repo, metav1.GetOptions{})
	require.NoError(t, err, "the root folder should have outlived its repository")

	return rootDashboard, nestedDashboard, nestedFolder
}

// TestIntegrationProvisioning_DeleteOrphanedManagedResources covers deleting resources that outlive
// the repository managing them, and the files-endpoint responses the routing relies on to tell a
// deleted repository apart from a missing file.
func TestIntegrationProvisioning_DeleteOrphanedManagedResources(t *testing.T) {
	helper := sharedHelper(t)

	const repo = "orphan-delete-test"

	t.Run("a missing file in a live repository is not reported as a missing repository", func(t *testing.T) {
		helper.CreateLocalRepo(t, common.TestRepo{Name: repo + "-live", SyncTarget: "folder", SkipSync: true})

		code, err := filesStatus(t, helper, http.MethodGet, repo+"-live", "no-such-file.json")

		require.Equal(t, http.StatusNotFound, code)
		require.True(t, apierrors.IsNotFound(err), "got: %v", err)
		require.NotEqual(t, "repositories", detailsKind(err),
			"a missing file must not look like a missing repository: %v", err)
	})

	rootDashboard, nestedDashboard, nestedFolder := orphanedRepoResources(t, helper, repo)

	t.Run("the files endpoint names the repository as the missing thing", func(t *testing.T) {
		t.Run("GET", func(t *testing.T) {
			code, err := filesStatus(t, helper, http.MethodGet, repo, "dashboard.json")
			requireRepositoryNotFound(t, repo, code, err)
		})

		t.Run("DELETE", func(t *testing.T) {
			code, err := filesStatus(t, helper, http.MethodDelete, repo, "dashboard.json")
			requireRepositoryNotFound(t, repo, code, err)
		})
	})

	// Deleted bottom-up: a dashboard and a nested folder both have a source path, so their deletes
	// are routed and recover from the repository not-found; the root folder has none to route with.
	t.Run("an orphaned dashboard can be deleted", func(t *testing.T) {
		require.NoError(t, helper.DashboardsV1.Resource.Delete(t.Context(), nestedDashboard, metav1.DeleteOptions{}))
		helper.RequireDashboardsNotFound(t, nestedDashboard)
	})

	t.Run("an orphaned nested folder can be deleted", func(t *testing.T) {
		require.NoError(t, helper.Folders.Resource.Delete(t.Context(), nestedFolder, metav1.DeleteOptions{}))
		helper.RequireFoldersNotFound(t, nestedFolder)
	})

	t.Run("an orphaned root folder can be deleted", func(t *testing.T) {
		require.NoError(t, helper.DashboardsV1.Resource.Delete(t.Context(), rootDashboard, metav1.DeleteOptions{}))
		helper.RequireDashboardsNotFound(t, rootDashboard)

		require.NoError(t, helper.Folders.Resource.Delete(t.Context(), repo, metav1.DeleteOptions{}))
		helper.RequireFoldersNotFound(t, repo)
	})
}

// TestIntegrationProvisioning_ReleaseOrphanedManagedResources covers detaching resources whose
// repository is gone. With the repository gone, the caller needs no admin role, only the permission
// to update the resource.
func TestIntegrationProvisioning_ReleaseOrphanedManagedResources(t *testing.T) {
	helper := sharedHelper(t)

	release := func(t *testing.T, client *apis.K8sResourceClient, name string) error {
		t.Helper()
		fresh, err := client.Resource.Get(t.Context(), name, metav1.GetOptions{})
		require.NoError(t, err)

		annotations := fresh.GetAnnotations()
		for _, key := range []string{
			utils.AnnoKeyManagerKind, utils.AnnoKeyManagerIdentity,
			utils.AnnoKeySourcePath, utils.AnnoKeySourceChecksum,
		} {
			delete(annotations, key)
		}
		fresh.SetAnnotations(annotations)

		_, err = client.Resource.Update(t.Context(), fresh, metav1.UpdateOptions{})
		return err
	}

	for _, caller := range []struct {
		role    string
		user    apis.User
		allowed bool
	}{
		{role: "viewer", user: helper.Org1.Viewer, allowed: false},
		{role: "editor", user: helper.Org1.Editor, allowed: true},
		{role: "admin", user: helper.Org1.Admin, allowed: true},
	} {
		t.Run(caller.role, func(t *testing.T) {
			repo := "orphan-release-" + caller.role
			rootDashboard, _, nestedFolder := orphanedRepoResources(t, helper, repo)

			// ensureSameRepoManager rejects an unmanaged resource inside a folder that is still
			// repo-managed. Release the root folder first, so only the caller's permissions decide
			// the releases below.
			require.NoError(t, release(t, helper.Folders, repo))

			for _, resource := range []struct {
				kind  string
				gvr   schema.GroupVersionResource
				admin *apis.K8sResourceClient
				name  string
			}{
				{kind: "folder", gvr: folder.FolderResourceInfo.GroupVersionResource(), admin: helper.Folders, name: nestedFolder},
				{kind: "dashboard", gvr: dashboardV1.DashboardResourceInfo.GroupVersionResource(), admin: helper.DashboardsV1, name: rootDashboard},
			} {
				t.Run(resource.kind, func(t *testing.T) {
					client := helper.GetResourceClient(apis.ResourceClientArgs{
						User:      caller.user,
						Namespace: "default",
						GVR:       resource.gvr,
					})

					err := release(t, client, resource.name)

					stored, getErr := resource.admin.Resource.Get(t.Context(), resource.name, metav1.GetOptions{})
					require.NoError(t, getErr)
					if caller.allowed {
						require.NoError(t, err)
						require.NotContains(t, stored.GetAnnotations(), utils.AnnoKeyManagerKind)
						require.NotContains(t, stored.GetAnnotations(), utils.AnnoKeyManagerIdentity)
						require.NotContains(t, stored.GetAnnotations(), utils.AnnoKeySourcePath)
						return
					}
					require.True(t, apierrors.IsForbidden(err), "a %s without update permission must not release: %v", caller.role, err)
					require.Equal(t, repo, stored.GetAnnotations()[utils.AnnoKeyManagerIdentity], "the resource must stay managed")
				})
			}
		})
	}
}

// TestIntegrationProvisioning_DeleteOrphanedManagedResourcesByRole covers who may delete a resource
// whose repository is gone. The caller needs no admin role, only the permission to delete the resource.
func TestIntegrationProvisioning_DeleteOrphanedManagedResourcesByRole(t *testing.T) {
	helper := sharedHelper(t)

	for _, caller := range []struct {
		role    string
		user    apis.User
		allowed bool
	}{
		// viewer does not have folders:delete permission
		{role: "viewer", user: helper.Org1.Viewer, allowed: false},
		{role: "editor", user: helper.Org1.Editor, allowed: true},
		{role: "admin", user: helper.Org1.Admin, allowed: true},
	} {
		t.Run(caller.role, func(t *testing.T) {
			repo := "orphan-delete-" + caller.role
			_, nestedDashboard, nestedFolder := orphanedRepoResources(t, helper, repo)

			// The dashboard goes first: a folder is deleted once it is empty.
			for _, resource := range []struct {
				kind  string
				gvr   schema.GroupVersionResource
				admin *apis.K8sResourceClient
				name  string
			}{
				{kind: "dashboard", gvr: dashboardV1.DashboardResourceInfo.GroupVersionResource(), admin: helper.DashboardsV1, name: nestedDashboard},
				{kind: "folder", gvr: folder.FolderResourceInfo.GroupVersionResource(), admin: helper.Folders, name: nestedFolder},
			} {
				t.Run(resource.kind, func(t *testing.T) {
					if resource.kind == "folder" {
						// A caller who cannot delete the dashboard leaves it in the folder, and a folder that is
						// not empty is refused whatever the caller's permissions. Empty it as an admin, so the
						// result depends on the permissions of the caller only.
						err := helper.DashboardsV1.Resource.Delete(t.Context(), nestedDashboard, metav1.DeleteOptions{})
						if err != nil {
							require.True(t, apierrors.IsNotFound(err), "empty the folder: %v", err)
						}
					}
					client := helper.GetResourceClient(apis.ResourceClientArgs{
						User:      caller.user,
						Namespace: "default",
						GVR:       resource.gvr,
					})

					err := client.Resource.Delete(t.Context(), resource.name, metav1.DeleteOptions{})

					_, getErr := resource.admin.Resource.Get(t.Context(), resource.name, metav1.GetOptions{})
					if caller.allowed {
						require.NoError(t, err)
						require.True(t, apierrors.IsNotFound(getErr), "the %s should be deleted, got: %v", resource.kind, getErr)
						return
					}
					require.True(t, apierrors.IsForbidden(err), "a %s without delete permission must not delete: %v", caller.role, err)
					require.NoError(t, getErr, "the %s must still exist", resource.kind)
				})
			}
		})
	}
}
