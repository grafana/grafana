package provisioning

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	authlib "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/client-go/dynamic"

	"github.com/grafana/grafana/apps/provisioning/pkg/apis/auth"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
)

// newJobAuthClients returns a ClientFactory whose ResourceClients exposes the static
// supported set, for tests exercising the job authorizer (which resolves supported
// resources through the clients). Expectations are Maybe() so it is safe even for
// tests that never reach the authorizer (e.g. non-reader repositories).
func newJobAuthClients(t *testing.T) *resources.MockClientFactory {
	rc := resources.NewMockResourceClients(t)
	rc.EXPECT().Folder(mock.Anything).Return(&mockDynamic{}, resources.FolderKind, nil).Maybe()
	rc.EXPECT().SupportedResources().Return(resources.SupportedProvisioningResources).Maybe()
	rc.EXPECT().ForKind(mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, gvk schema.GroupVersionKind) (dynamic.ResourceInterface, schema.GroupVersionResource, error) {
			switch gvk.GroupKind() {
			case resources.DashboardKind.GroupKind():
				return nil, resources.DashboardResource, nil
			case resources.FolderKind.GroupKind():
				return nil, resources.FolderResource, nil
			default:
				return nil, schema.GroupVersionResource{}, fmt.Errorf("unexpected kind %v", gvk)
			}
		}).Maybe()
	cf := resources.NewMockClientFactory(t)
	cf.EXPECT().Clients(mock.Anything, mock.Anything).Return(rc, nil).Maybe()
	return cf
}

// testDashboardFileInfo returns a FileInfo containing a classic dashboard JSON
// that ParseFileResource recognises as a dashboard resource.
func testDashboardFileInfo() *repository.FileInfo {
	return &repository.FileInfo{
		Data: []byte(`{"uid":"test","schemaVersion":7,"panels":[],"tags":[]}`),
	}
}

func newTestRepo(name, namespace string) *provisioning.Repository {
	return &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Spec: provisioning.RepositorySpec{
			Sync: provisioning.SyncOptions{
				Target: provisioning.SyncTargetTypeFolder,
			},
		},
	}
}

func TestNewJobAuthorizer(t *testing.T) {
	ctx := t.Context()
	cfg := newTestRepo("my-repo", "default")

	t.Run("reader-only repository returns bad request", func(t *testing.T) {
		c := &jobsConnector{}
		authorizer, err := c.newJobAuthorizer(ctx, repository.NewMockReader(t), cfg)
		require.True(t, apierrors.IsBadRequest(err))
		require.ErrorContains(t, err, "repository does not support reading and writing")
		require.Nil(t, authorizer)
	})

	t.Run("client factory error is preserved", func(t *testing.T) {
		clients := resources.NewMockClientFactory(t)
		clients.EXPECT().Clients(ctx, cfg.Namespace).Return(nil, assert.AnError).Once()
		c := &jobsConnector{clients: clients}
		authorizer, err := c.newJobAuthorizer(ctx, repository.NewMockReaderWriter(t), cfg)
		require.ErrorIs(t, err, assert.AnError)
		require.Nil(t, authorizer)
	})

	t.Run("folder client error is preserved", func(t *testing.T) {
		resourceClients := resources.NewMockResourceClients(t)
		resourceClients.EXPECT().Folder(ctx).Return(nil, schema.GroupVersionKind{}, assert.AnError).Once()
		clients := resources.NewMockClientFactory(t)
		clients.EXPECT().Clients(ctx, cfg.Namespace).Return(resourceClients, nil).Once()
		c := &jobsConnector{clients: clients}
		authorizer, err := c.newJobAuthorizer(ctx, repository.NewMockReaderWriter(t), cfg)
		require.ErrorIs(t, err, assert.AnError)
		require.ErrorContains(t, err, "get folder client for authorization")
		require.Nil(t, authorizer)
	})

	t.Run("folder manager resolves configured metadata for previews", func(t *testing.T) {
		rw := repository.NewMockReaderWriter(t)
		rw.EXPECT().Config().Return(cfg)
		rw.EXPECT().Read(mock.Anything, "team/_folder.json", "").Return(&repository.FileInfo{
			Data: []byte(`{"metadata":{"name":"configured-team"}}`),
		}, nil).Once()
		folder := makeUnstructured("configured-team", cfg.Name)
		folderMeta, err := utils.MetaAccessor(folder)
		require.NoError(t, err)
		folderMeta.SetManagerProperties(utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: cfg.Name})
		folderMeta.SetSourceProperties(utils.SourceProperties{Path: "team/"})
		folderClient := &mockDynamic{}
		folderClient.On("Get", mock.Anything, "configured-team", metav1.GetOptions{}, []string(nil)).Return(folder, nil).Once()
		t.Cleanup(func() { folderClient.AssertExpectations(t) })
		resourceClients := resources.NewMockResourceClients(t)
		resourceClients.EXPECT().Folder(ctx).Return(folderClient, resources.FolderKind, nil).Once()
		clients := resources.NewMockClientFactory(t)
		clients.EXPECT().Clients(ctx, cfg.Namespace).Return(resourceClients, nil).Once()
		access := auth.NewMockAccessChecker(t)
		access.EXPECT().Check(ctx, authlib.CheckRequest{
			Group: resources.DashboardResource.Group, Resource: resources.DashboardResource.Resource,
			Name: "test-dashboard", Verb: utils.VerbGet,
		}, "configured-team").Return(nil).Once()
		c := &jobsConnector{clients: clients, access: access}
		authorizer, err := c.newJobAuthorizer(ctx, rw, cfg)
		require.NoError(t, err)
		obj := makeUnstructured("test-dashboard", "pr-folder")
		meta, err := utils.MetaAccessor(obj)
		require.NoError(t, err)
		err = authorizer.AuthorizeResourcePreview(ctx, &resources.ParsedResource{
			Info: &repository.FileInfo{Path: "team/dashboard.json", Ref: "feature"},
			Obj:  obj, Meta: meta, GVR: resources.DashboardResource, FolderScoped: true,
		})
		require.NoError(t, err)
	})
}

func TestPullRequestJobRejected(t *testing.T) {
	cfg := newTestRepo("my-repo", "default")
	c := &jobsConnector{}

	t.Run("PullRequest action returns bad request", func(t *testing.T) {
		spec := provisioning.JobSpec{
			Action: provisioning.JobActionPullRequest,
			PullRequest: &provisioning.PullRequestJobOptions{
				PR:  123,
				Ref: "test-ref",
			},
		}

		err := c.authorizeJob(t.Context(), nil, cfg, spec)
		require.Error(t, err)
		assert.True(t, apierrors.IsBadRequest(err))
		assert.Contains(t, err.Error(), "pull request jobs cannot be created via the API")
	})

	t.Run("Pull action is not rejected", func(t *testing.T) {
		spec := provisioning.JobSpec{
			Action: provisioning.JobActionPull,
			Pull:   &provisioning.SyncJobOptions{},
		}

		err := c.authorizeJob(t.Context(), nil, cfg, spec)
		require.NoError(t, err)
	})
}

func TestFixFolderMetadataJobAllowed(t *testing.T) {
	cfg := newTestRepo("my-repo", "default")

	t.Run("allowed without feature configuration", func(t *testing.T) {
		c := &jobsConnector{}
		spec := provisioning.JobSpec{
			Action: provisioning.JobActionFixFolderMetadata,
		}

		err := c.authorizeJob(t.Context(), nil, cfg, spec)
		require.NoError(t, err)
	})
}

func TestExportFeatureGate(t *testing.T) {
	ctx := t.Context()
	cfg := newTestRepo("my-repo", "default")

	t.Run("push rejected when disabled", func(t *testing.T) {
		featuremgmt.WithDisabledFlags(t, featuremgmt.FlagProvisioningExport)
		c := &jobsConnector{}
		spec := provisioning.JobSpec{Action: provisioning.JobActionPush, Push: &provisioning.ExportJobOptions{}}

		err := c.authorizeJob(ctx, nil, cfg, spec)
		require.Error(t, err)
		assert.True(t, apierrors.IsBadRequest(err))
		assert.Contains(t, err.Error(), "push jobs require the provisioningExport feature flag")
	})

	t.Run("migrate rejected when disabled", func(t *testing.T) {
		featuremgmt.WithDisabledFlags(t, featuremgmt.FlagProvisioningExport)
		c := &jobsConnector{}
		spec := provisioning.JobSpec{Action: provisioning.JobActionMigrate, Migrate: &provisioning.MigrateJobOptions{}}

		err := c.authorizeJob(ctx, nil, cfg, spec)
		require.Error(t, err)
		assert.True(t, apierrors.IsBadRequest(err))
		assert.Contains(t, err.Error(), "migrate jobs require the provisioningExport feature flag")
	})

	t.Run("migrate passes the gate when enabled", func(t *testing.T) {
		featuremgmt.WithEnabledFlags(t, featuremgmt.FlagProvisioningExport)
		c := &jobsConnector{}
		// spec.Migrate == nil short-circuits authorizeMigrateJob after the gate,
		// so this exercises the gate without needing authorization mocks.
		spec := provisioning.JobSpec{Action: provisioning.JobActionMigrate}

		err := c.authorizeJob(ctx, nil, cfg, spec)
		require.NoError(t, err)
	})

	t.Run("push passes the gate when enabled", func(t *testing.T) {
		featuremgmt.WithEnabledFlags(t, featuremgmt.FlagProvisioningExport)
		c := &jobsConnector{}
		spec := provisioning.JobSpec{Action: provisioning.JobActionPush, Push: &provisioning.ExportJobOptions{}}

		// Past the gate the push authorizer runs; with a nil repo it fails on the
		// reader check, which proves the feature gate let the request through.
		err := c.authorizeJob(ctx, nil, cfg, spec)
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "provisioningExport feature flag")
	})
}

func TestValidateWriteAccess_FixFolderMetadata(t *testing.T) {
	c := &jobsConnector{}

	t.Run("allowed with write workflow and no ref", func(t *testing.T) {
		cfg := &provisioning.Repository{
			Spec: provisioning.RepositorySpec{
				Workflows: []provisioning.Workflow{provisioning.WriteWorkflow},
			},
		}
		spec := provisioning.JobSpec{
			Action:            provisioning.JobActionFixFolderMetadata,
			FixFolderMetadata: &provisioning.FixFolderMetadataJobOptions{},
		}
		err := c.validateWriteAccess(cfg, spec)
		require.NoError(t, err)
	})

	t.Run("allowed with branch workflow and feature branch ref", func(t *testing.T) {
		cfg := &provisioning.Repository{
			Spec: provisioning.RepositorySpec{
				Type:      provisioning.GitHubRepositoryType,
				Workflows: []provisioning.Workflow{provisioning.BranchWorkflow},
				GitHub:    &provisioning.GitHubRepositoryConfig{Branch: "main"},
			},
		}
		spec := provisioning.JobSpec{
			Action: provisioning.JobActionFixFolderMetadata,
			FixFolderMetadata: &provisioning.FixFolderMetadataJobOptions{
				Ref: "add-folder-metadata",
			},
		}
		err := c.validateWriteAccess(cfg, spec)
		require.NoError(t, err)
	})

	t.Run("rejected with branch-only workflow and no ref", func(t *testing.T) {
		cfg := &provisioning.Repository{
			Spec: provisioning.RepositorySpec{
				Type:      provisioning.GitHubRepositoryType,
				Workflows: []provisioning.Workflow{provisioning.BranchWorkflow},
				GitHub:    &provisioning.GitHubRepositoryConfig{Branch: "main"},
			},
		}
		spec := provisioning.JobSpec{
			Action:            provisioning.JobActionFixFolderMetadata,
			FixFolderMetadata: &provisioning.FixFolderMetadataJobOptions{},
		}
		err := c.validateWriteAccess(cfg, spec)
		require.Error(t, err)
		assert.True(t, apierrors.IsForbidden(err))
	})

	t.Run("rejected with no workflows", func(t *testing.T) {
		cfg := &provisioning.Repository{
			Spec: provisioning.RepositorySpec{
				Workflows: []provisioning.Workflow{},
			},
		}
		spec := provisioning.JobSpec{
			Action:            provisioning.JobActionFixFolderMetadata,
			FixFolderMetadata: &provisioning.FixFolderMetadataJobOptions{},
		}
		err := c.validateWriteAccess(cfg, spec)
		require.Error(t, err)
		assert.True(t, apierrors.IsForbidden(err))
	})

	t.Run("rejected with branch-only workflow and ref matching configured branch", func(t *testing.T) {
		cfg := &provisioning.Repository{
			Spec: provisioning.RepositorySpec{
				Type:      provisioning.GitHubRepositoryType,
				Workflows: []provisioning.Workflow{provisioning.BranchWorkflow},
				GitHub:    &provisioning.GitHubRepositoryConfig{Branch: "main"},
			},
		}
		spec := provisioning.JobSpec{
			Action: provisioning.JobActionFixFolderMetadata,
			FixFolderMetadata: &provisioning.FixFolderMetadataJobOptions{
				Ref: "main",
			},
		}
		err := c.validateWriteAccess(cfg, spec)
		require.Error(t, err)
		assert.True(t, apierrors.IsForbidden(err))
	})

	t.Run("nil options treated as empty ref", func(t *testing.T) {
		cfg := &provisioning.Repository{
			Spec: provisioning.RepositorySpec{
				Workflows: []provisioning.Workflow{provisioning.WriteWorkflow},
			},
		}
		spec := provisioning.JobSpec{
			Action: provisioning.JobActionFixFolderMetadata,
		}
		err := c.validateWriteAccess(cfg, spec)
		require.NoError(t, err)
	})
}

func TestValidateWriteAccess_Migrate(t *testing.T) {
	c := &jobsConnector{}

	gitRepo := func(workflows ...provisioning.Workflow) *provisioning.Repository {
		return &provisioning.Repository{
			Spec: provisioning.RepositorySpec{
				Type:      provisioning.GitHubRepositoryType,
				Workflows: workflows,
				GitHub:    &provisioning.GitHubRepositoryConfig{Branch: "main"},
			},
		}
	}
	migrate := func(branch string) provisioning.JobSpec {
		return provisioning.JobSpec{
			Action:  provisioning.JobActionMigrate,
			Migrate: &provisioning.MigrateJobOptions{Branch: branch},
		}
	}

	t.Run("empty branch is a direct write, allowed with write workflow", func(t *testing.T) {
		err := c.validateWriteAccess(gitRepo(provisioning.WriteWorkflow), migrate(""))
		require.NoError(t, err)
	})

	// The configured branch is a direct write (takeover), not a pull request, so
	// it must be allowed with the write workflow — matching the migrator and the
	// OpenAPI description rather than being rejected as a branch migration.
	t.Run("branch equal to configured branch is a direct write, allowed with write workflow", func(t *testing.T) {
		err := c.validateWriteAccess(gitRepo(provisioning.WriteWorkflow), migrate("main"))
		require.NoError(t, err)
	})

	t.Run("branch equal to configured branch is not a branch workflow, rejected with branch-only", func(t *testing.T) {
		err := c.validateWriteAccess(gitRepo(provisioning.BranchWorkflow), migrate("main"))
		require.Error(t, err)
		assert.True(t, apierrors.IsForbidden(err))
	})

	t.Run("different branch is the branch workflow, allowed with branch workflow", func(t *testing.T) {
		err := c.validateWriteAccess(gitRepo(provisioning.BranchWorkflow), migrate("feature"))
		require.NoError(t, err)
	})

	t.Run("different branch rejected when only write workflow is allowed", func(t *testing.T) {
		err := c.validateWriteAccess(gitRepo(provisioning.WriteWorkflow), migrate("feature"))
		require.Error(t, err)
		assert.True(t, apierrors.IsForbidden(err))
	})

	t.Run("rejected with no workflows", func(t *testing.T) {
		err := c.validateWriteAccess(gitRepo(), migrate(""))
		require.Error(t, err)
		assert.True(t, apierrors.IsForbidden(err))
	})
}

func TestAuthorizeResourceJob(t *testing.T) {
	ctx := t.Context()
	cfg := newTestRepo("my-repo", "default")

	t.Run("migrate - authorized", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		accessMock.EXPECT().Check(mock.Anything, mock.Anything, mock.Anything).Return(nil)

		mockReader := repository.NewMockReaderWriter(t)

		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}
		spec := provisioning.JobSpec{
			Action:  provisioning.JobActionMigrate,
			Migrate: &provisioning.MigrateJobOptions{},
		}

		err := c.authorizeResourceJob(ctx, mockReader, cfg, spec)
		require.NoError(t, err)
	})

	t.Run("unauthorized on dashboards read at root", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
			return req.Resource == resources.FolderResource.Resource && req.Verb == utils.VerbGet
		}), "").Return(nil)
		accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
			return req.Resource == resources.DashboardResource.Resource && req.Verb == utils.VerbGet
		}), "").Return(apierrors.NewForbidden(schema.GroupResource{}, "", nil))

		mockReader := repository.NewMockReaderWriter(t)

		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}
		spec := provisioning.JobSpec{
			Action:  provisioning.JobActionMigrate,
			Migrate: &provisioning.MigrateJobOptions{},
		}

		err := c.authorizeResourceJob(ctx, mockReader, cfg, spec)
		require.Error(t, err)
		assert.True(t, apierrors.IsForbidden(err))
	})

	t.Run("unauthorized on target folder create", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		rootFolder := resources.RootFolder(cfg)

		accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
			return req.Verb == utils.VerbGet
		}), "").Return(nil)
		accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
			return req.Verb == utils.VerbCreate
		}), rootFolder).Return(apierrors.NewForbidden(schema.GroupResource{}, "", nil)).Once()

		mockReader := repository.NewMockReaderWriter(t)

		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}
		spec := provisioning.JobSpec{
			Action:  provisioning.JobActionMigrate,
			Migrate: &provisioning.MigrateJobOptions{},
		}

		err := c.authorizeResourceJob(ctx, mockReader, cfg, spec)
		require.Error(t, err)
		assert.True(t, apierrors.IsForbidden(err))
	})

	t.Run("checks all supported resource types for read and create", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		rootFolder := resources.RootFolder(cfg)

		for _, kind := range []schema.GroupVersionResource{resources.DashboardResource, resources.FolderResource} {
			accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
				return req.Group == kind.Group &&
					req.Resource == kind.Resource &&
					req.Verb == utils.VerbGet
			}), "").Return(nil).Once()
		}
		for _, kind := range []schema.GroupVersionResource{resources.DashboardResource, resources.FolderResource} {
			accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
				return req.Group == kind.Group &&
					req.Resource == kind.Resource &&
					req.Verb == utils.VerbCreate
			}), rootFolder).Return(nil).Once()
		}

		mockReader := repository.NewMockReaderWriter(t)

		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}
		spec := provisioning.JobSpec{
			Action:  provisioning.JobActionMigrate,
			Migrate: &provisioning.MigrateJobOptions{},
		}

		err := c.authorizeResourceJob(ctx, mockReader, cfg, spec)
		require.NoError(t, err)
		accessMock.AssertExpectations(t)
	})

	t.Run("instance sync target checks create at root", func(t *testing.T) {
		instanceCfg := &provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "my-repo",
				Namespace: "default",
			},
			Spec: provisioning.RepositorySpec{
				Sync: provisioning.SyncOptions{
					Target: provisioning.SyncTargetTypeInstance,
				},
			},
		}
		accessMock := auth.NewMockAccessChecker(t)
		for range resources.SupportedProvisioningResources {
			accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
				return req.Verb == utils.VerbGet
			}), "").Return(nil).Once()
		}
		for range resources.SupportedProvisioningResources {
			accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
				return req.Verb == utils.VerbCreate
			}), "").Return(nil).Once()
		}

		mockReader := repository.NewMockReaderWriter(t)

		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}
		spec := provisioning.JobSpec{
			Action:  provisioning.JobActionMigrate,
			Migrate: &provisioning.MigrateJobOptions{},
		}

		err := c.authorizeResourceJob(ctx, mockReader, instanceCfg, spec)
		require.NoError(t, err)
		accessMock.AssertExpectations(t)
	})

	t.Run("non-reader repo returns bad request", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		mockRepo := repository.NewMockConfigRepository(t)

		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}
		spec := provisioning.JobSpec{
			Action:  provisioning.JobActionMigrate,
			Migrate: &provisioning.MigrateJobOptions{},
		}

		err := c.authorizeResourceJob(ctx, mockRepo, cfg, spec)
		require.Error(t, err)
		assert.True(t, apierrors.IsBadRequest(err))
	})
}

func TestAuthorizePushJob(t *testing.T) {
	ctx := t.Context()
	cfg := newTestRepo("my-repo", "default")

	// A push job only exports (reads) resources, so it checks read on all
	// supported types and never a create — a create check would be an unexpected
	// call and fail the mock.
	t.Run("authorized with read permission only", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
			return req.Verb == utils.VerbGet
		}), "").Return(nil)

		mockReader := repository.NewMockReaderWriter(t)

		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}

		err := c.authorizePushJob(ctx, mockReader, cfg)
		require.NoError(t, err)
	})

	t.Run("unauthorized on read returns forbidden", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
			return req.Verb == utils.VerbGet
		}), "").Return(apierrors.NewForbidden(schema.GroupResource{}, "", nil))

		mockReader := repository.NewMockReaderWriter(t)

		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}

		err := c.authorizePushJob(ctx, mockReader, cfg)
		require.Error(t, err)
		assert.True(t, apierrors.IsForbidden(err))
	})

	t.Run("non-reader repo returns bad request", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		mockRepo := repository.NewMockConfigRepository(t)

		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}

		err := c.authorizePushJob(ctx, mockRepo, cfg)
		require.Error(t, err)
		assert.True(t, apierrors.IsBadRequest(err))
	})
}

func TestAuthorizeMigrateJob(t *testing.T) {
	ctx := t.Context()
	dashGVR := resources.DashboardResource
	forbidden := apierrors.NewForbidden(schema.GroupResource{}, "", nil)

	instanceRepo := func() *provisioning.Repository {
		return &provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{Name: "my-repo", Namespace: "default"},
			Spec:       provisioning.RepositorySpec{Sync: provisioning.SyncOptions{Target: provisioning.SyncTargetTypeInstance}},
		}
	}
	folderRepo := func() *provisioning.Repository {
		return &provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{Name: "my-repo", Namespace: "default"},
			Spec: provisioning.RepositorySpec{
				Type:   provisioning.GitHubRepositoryType,
				GitHub: &provisioning.GitHubRepositoryConfig{Branch: "main"},
				Sync:   provisioning.SyncOptions{Target: provisioning.SyncTargetTypeFolder},
			},
		}
	}

	// An instance migration always wipes the namespace, so it requires delete
	// permission on every supported resource type.
	t.Run("instance migration requires delete on all supported resources", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		accessMock.EXPECT().Check(mock.Anything, mock.Anything, mock.Anything).Return(nil)

		mockReader := repository.NewMockReaderWriter(t)
		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}
		spec := provisioning.JobSpec{Action: provisioning.JobActionMigrate, Migrate: &provisioning.MigrateJobOptions{}}

		err := c.authorizeMigrateJob(ctx, mockReader, instanceRepo(), spec)
		require.NoError(t, err)
	})

	t.Run("instance migration with SkipResourceDeletion requires no delete permission", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
			return req.Verb == utils.VerbGet || req.Verb == utils.VerbCreate
		}), mock.Anything).Return(nil)

		mockReader := repository.NewMockReaderWriter(t)
		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}
		spec := provisioning.JobSpec{Action: provisioning.JobActionMigrate, Migrate: &provisioning.MigrateJobOptions{SkipResourceDeletion: true}}

		err := c.authorizeMigrateJob(ctx, mockReader, instanceRepo(), spec)
		require.NoError(t, err)
	})

	t.Run("instance migration forbidden when delete is denied", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
			return req.Verb == utils.VerbGet || req.Verb == utils.VerbCreate
		}), mock.Anything).Return(nil)
		accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
			return req.Verb == utils.VerbDelete
		}), mock.Anything).Return(forbidden)

		mockReader := repository.NewMockReaderWriter(t)
		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}
		spec := provisioning.JobSpec{Action: provisioning.JobActionMigrate, Migrate: &provisioning.MigrateJobOptions{}}

		err := c.authorizeMigrateJob(ctx, mockReader, instanceRepo(), spec)
		require.Error(t, err)
		assert.True(t, apierrors.IsForbidden(err))
	})

	// Folder/folderless repos on the configured branch only export and pull (they
	// never delete instance resources), so no delete permission is required — a
	// delete check would be an unexpected call and fail the mock.
	t.Run("folder migration on the configured branch requires no delete permission", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
			return req.Verb == utils.VerbGet || req.Verb == utils.VerbCreate
		}), mock.Anything).Return(nil)

		mockReader := repository.NewMockReaderWriter(t)
		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}
		spec := provisioning.JobSpec{Action: provisioning.JobActionMigrate, Migrate: &provisioning.MigrateJobOptions{}}

		err := c.authorizeMigrateJob(ctx, mockReader, folderRepo(), spec)
		require.NoError(t, err)
	})

	// A full branch migration on a folder repo deletes every exported resource, so
	// it requires delete on all supported types.
	t.Run("full branch migration on a folder repo requires delete permission", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
			return req.Verb == utils.VerbGet || req.Verb == utils.VerbCreate
		}), mock.Anything).Return(nil)
		accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
			return req.Verb == utils.VerbDelete
		}), mock.Anything).Return(forbidden)

		mockReader := repository.NewMockReaderWriter(t)
		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}
		spec := provisioning.JobSpec{Action: provisioning.JobActionMigrate, Migrate: &provisioning.MigrateJobOptions{Branch: "feature-x"}}

		err := c.authorizeMigrateJob(ctx, mockReader, folderRepo(), spec)
		require.Error(t, err)
		assert.True(t, apierrors.IsForbidden(err))
	})

	// A selective branch migration only deletes the chosen resources, so the delete
	// check is scoped to those resources' folders rather than a delete-all.
	t.Run("selective branch migration on a folder repo checks delete only on the chosen resources", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
			return req.Verb == utils.VerbGet || req.Verb == utils.VerbCreate
		}), mock.Anything).Return(nil)
		// Delete is checked against the chosen dashboard's actual folder, proving
		// the selective (subset) path runs instead of a delete-all.
		accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
			return req.Group == dashGVR.Group && req.Resource == dashGVR.Resource && req.Verb == utils.VerbDelete
		}), "folder-abc").Return(nil)

		dynClient := &mockDynamic{}
		dynClient.On("Get", mock.Anything, "my-dash", metav1.GetOptions{}, []string(nil)).
			Return(makeUnstructured("my-dash", "folder-abc"), nil)

		rc := resources.NewMockResourceClients(t)
		rc.EXPECT().Folder(mock.Anything).Return(&mockDynamic{}, resources.FolderKind, nil).Maybe()
		rc.EXPECT().SupportedResources().Return(resources.SupportedProvisioningResources).Maybe()
		rc.EXPECT().ForKind(mock.Anything, mock.Anything).RunAndReturn(
			func(_ context.Context, gvk schema.GroupVersionKind) (dynamic.ResourceInterface, schema.GroupVersionResource, error) {
				switch gvk.GroupKind() {
				case resources.DashboardKind.GroupKind():
					return dynClient, resources.DashboardResource, nil
				case resources.FolderKind.GroupKind():
					return nil, resources.FolderResource, nil
				default:
					return nil, schema.GroupVersionResource{}, fmt.Errorf("unexpected kind %v", gvk)
				}
			}).Maybe()
		clientsMock := resources.NewMockClientFactory(t)
		clientsMock.EXPECT().Clients(mock.Anything, mock.Anything).Return(rc, nil).Maybe()

		mockReader := repository.NewMockReaderWriter(t)
		c := &jobsConnector{access: accessMock, clients: clientsMock}
		spec := provisioning.JobSpec{
			Action: provisioning.JobActionMigrate,
			Migrate: &provisioning.MigrateJobOptions{
				Branch: "feature-x",
				Resources: []provisioning.ResourceRef{
					{Name: "my-dash", Kind: "Dashboard", Group: "dashboard.grafana.app"},
				},
			},
		}

		err := c.authorizeMigrateJob(ctx, mockReader, folderRepo(), spec)
		require.NoError(t, err)
	})
}

func TestAuthorizeDeleteJob(t *testing.T) {
	ctx := t.Context()
	cfg := newTestRepo("my-repo", "default")
	dashGVR := resources.DashboardResource
	forbidden := apierrors.NewForbidden(schema.GroupResource{Group: "test", Resource: "test"}, "test", fmt.Errorf("forbidden"))

	t.Run("empty targets succeeds", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		mockReader := repository.NewMockReaderWriter(t)
		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}
		err := c.authorizeDeleteJob(ctx, mockReader, cfg, nil, nil)
		require.NoError(t, err)
	})

	t.Run("authorized file path", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
			return req.Group == dashGVR.Group && req.Resource == dashGVR.Resource && req.Verb == utils.VerbDelete
		}), mock.AnythingOfType("string")).Return(nil)

		mockReader := repository.NewMockReaderWriter(t)
		mockReader.On("Config").Return(cfg).Maybe()
		mockReader.On("Read", mock.Anything, "team-a/dashboard.json", "").Return(testDashboardFileInfo(), nil)
		mockReader.On("Read", mock.Anything, mock.Anything, mock.Anything).Return(nil, repository.ErrFileNotFound).Maybe()
		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}
		err := c.authorizeDeleteJob(ctx, mockReader, cfg, []string{"team-a/dashboard.json"}, nil)
		require.NoError(t, err)
	})

	t.Run("unauthorized file path returns forbidden", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		accessMock.EXPECT().Check(mock.Anything, mock.Anything, mock.Anything).Return(forbidden)

		mockReader := repository.NewMockReaderWriter(t)
		mockReader.On("Config").Return(cfg).Maybe()
		mockReader.On("Read", mock.Anything, "restricted/dashboard.json", "").Return(testDashboardFileInfo(), nil)
		mockReader.On("Read", mock.Anything, mock.Anything, mock.Anything).Return(nil, repository.ErrFileNotFound).Maybe()
		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}
		err := c.authorizeDeleteJob(ctx, mockReader, cfg, []string{"restricted/dashboard.json"}, nil)
		require.Error(t, err)
		require.ErrorContains(t, err, "authorize delete")
	})

	t.Run("authorized directory path checks folder delete", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
			return req.Group == resources.FolderResource.Group &&
				req.Resource == resources.FolderResource.Resource &&
				req.Verb == utils.VerbDelete
		}), mock.AnythingOfType("string")).Return(nil)

		mockReader := repository.NewMockReaderWriter(t)
		mockReader.On("Config").Return(cfg).Maybe()
		mockReader.On("Read", mock.Anything, mock.Anything, mock.Anything).Return(nil, repository.ErrFileNotFound).Maybe()
		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}
		err := c.authorizeDeleteJob(ctx, mockReader, cfg, []string{"team-a/"}, nil)
		require.NoError(t, err)
	})

	t.Run("authorized ResourceRef", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
			return req.Group == dashGVR.Group && req.Resource == dashGVR.Resource && req.Verb == utils.VerbDelete
		}), "folder-abc").Return(nil)

		mockReader := repository.NewMockReaderWriter(t)
		clientsMock := resources.NewMockClientFactory(t)

		dynClient := &mockDynamic{}
		dynClient.On("Get", mock.Anything, "my-dash", metav1.GetOptions{}, []string(nil)).
			Return(makeUnstructured("my-dash", "folder-abc"), nil)

		clients := resources.NewMockResourceClients(t)
		clients.EXPECT().Folder(mock.Anything).Return(&mockDynamic{}, resources.FolderKind, nil).Once()
		clients.EXPECT().SupportedResources().Return(resources.SupportedProvisioningResources).Maybe()
		clients.EXPECT().ForKind(mock.Anything, schema.GroupVersionKind{
			Group: "dashboard.grafana.app", Kind: "Dashboard",
		}).Return(dynClient, dashGVR, nil)
		clientsMock.EXPECT().Clients(mock.Anything, "default").Return(clients, nil)

		c := &jobsConnector{access: accessMock, clients: clientsMock}
		err := c.authorizeDeleteJob(ctx, mockReader, cfg, nil, []provisioning.ResourceRef{
			{Name: "my-dash", Kind: "Dashboard", Group: "dashboard.grafana.app"},
		})
		require.NoError(t, err)
	})

	t.Run("ResourceRef not found is skipped", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		mockReader := repository.NewMockReaderWriter(t)
		clientsMock := resources.NewMockClientFactory(t)

		notFound := apierrors.NewNotFound(schema.GroupResource{}, "missing-dash")
		dynClient := &mockDynamic{}
		dynClient.On("Get", mock.Anything, "missing-dash", metav1.GetOptions{}, []string(nil)).Return(nil, notFound)

		clients := resources.NewMockResourceClients(t)
		clients.EXPECT().Folder(mock.Anything).Return(&mockDynamic{}, resources.FolderKind, nil).Once()
		clients.EXPECT().SupportedResources().Return(resources.SupportedProvisioningResources).Maybe()
		clients.EXPECT().ForKind(mock.Anything, mock.Anything).Return(dynClient, dashGVR, nil)
		clientsMock.EXPECT().Clients(mock.Anything, "default").Return(clients, nil)

		c := &jobsConnector{access: accessMock, clients: clientsMock}
		err := c.authorizeDeleteJob(ctx, mockReader, cfg, nil, []provisioning.ResourceRef{
			{Name: "missing-dash", Kind: "Dashboard", Group: "dashboard.grafana.app"},
		})
		require.NoError(t, err)
	})

	t.Run("fails fast on first unauthorized path", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		accessMock.EXPECT().Check(mock.Anything, mock.Anything, mock.Anything).Return(forbidden).Once()

		mockReader := repository.NewMockReaderWriter(t)
		mockReader.On("Config").Return(cfg).Maybe()
		mockReader.On("Read", mock.Anything, "team-a/dash1.json", "").Return(testDashboardFileInfo(), nil)
		mockReader.On("Read", mock.Anything, "team-b/dash2.json", "").Return(testDashboardFileInfo(), nil).Maybe()
		mockReader.On("Read", mock.Anything, mock.Anything, mock.Anything).Return(nil, repository.ErrFileNotFound).Maybe()
		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}
		err := c.authorizeDeleteJob(ctx, mockReader, cfg, []string{"team-a/dash1.json", "team-b/dash2.json"}, nil)
		require.Error(t, err)
	})

	t.Run("non-reader repo returns bad request", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		mockRepo := repository.NewMockConfigRepository(t)
		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}
		err := c.authorizeDeleteJob(ctx, mockRepo, cfg, []string{"dashboard.json"}, nil)
		require.Error(t, err)
		assert.True(t, apierrors.IsBadRequest(err))
	})
}

func TestAuthorizeMoveJob(t *testing.T) {
	ctx := t.Context()
	cfg := newTestRepo("my-repo", "default")
	dashGVR := resources.DashboardResource
	forbidden := apierrors.NewForbidden(schema.GroupResource{Group: "test", Resource: "test"}, "test", fmt.Errorf("forbidden"))

	t.Run("empty targets succeeds", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		mockReader := repository.NewMockReaderWriter(t)
		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}
		err := c.authorizeMoveJob(ctx, mockReader, cfg, &provisioning.MoveJobOptions{
			TargetPath: "dest/",
		})
		require.NoError(t, err)
	})

	t.Run("authorized file path", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
			return req.Verb == utils.VerbUpdate
		}), mock.AnythingOfType("string")).Return(nil).Once()
		accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
			return req.Verb == utils.VerbCreate
		}), mock.AnythingOfType("string")).Return(nil).Once()

		mockReader := repository.NewMockReaderWriter(t)
		mockReader.On("Config").Return(cfg).Maybe()
		mockReader.On("Read", mock.Anything, "src/dashboard.json", "").Return(testDashboardFileInfo(), nil)
		mockReader.On("Read", mock.Anything, mock.Anything, mock.Anything).Return(nil, repository.ErrFileNotFound).Maybe()
		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}
		err := c.authorizeMoveJob(ctx, mockReader, cfg, &provisioning.MoveJobOptions{
			Paths:      []string{"src/dashboard.json"},
			TargetPath: "dest/",
		})
		require.NoError(t, err)
	})

	t.Run("unauthorized source returns error", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		accessMock.EXPECT().Check(mock.Anything, mock.Anything, mock.Anything).Return(forbidden).Once()

		mockReader := repository.NewMockReaderWriter(t)
		mockReader.On("Config").Return(cfg).Maybe()
		mockReader.On("Read", mock.Anything, "restricted/dashboard.json", "").Return(testDashboardFileInfo(), nil)
		mockReader.On("Read", mock.Anything, mock.Anything, mock.Anything).Return(nil, repository.ErrFileNotFound).Maybe()
		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}
		err := c.authorizeMoveJob(ctx, mockReader, cfg, &provisioning.MoveJobOptions{
			Paths:      []string{"restricted/dashboard.json"},
			TargetPath: "dest/",
		})
		require.Error(t, err)
		require.ErrorContains(t, err, "authorize move")
	})

	t.Run("authorized ResourceRef checks update", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		accessMock.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
			return req.Group == dashGVR.Group && req.Resource == dashGVR.Resource && req.Verb == utils.VerbUpdate
		}), "folder-abc").Return(nil)

		mockReader := repository.NewMockReaderWriter(t)
		clientsMock := resources.NewMockClientFactory(t)

		dynClient := &mockDynamic{}
		dynClient.On("Get", mock.Anything, "my-dash", metav1.GetOptions{}, []string(nil)).
			Return(makeUnstructured("my-dash", "folder-abc"), nil)

		clients := resources.NewMockResourceClients(t)
		clients.EXPECT().Folder(mock.Anything).Return(&mockDynamic{}, resources.FolderKind, nil).Once()
		clients.EXPECT().SupportedResources().Return(resources.SupportedProvisioningResources).Maybe()
		clients.EXPECT().ForKind(mock.Anything, schema.GroupVersionKind{
			Group: "dashboard.grafana.app", Kind: "Dashboard",
		}).Return(dynClient, dashGVR, nil)
		clientsMock.EXPECT().Clients(mock.Anything, "default").Return(clients, nil)

		c := &jobsConnector{access: accessMock, clients: clientsMock}
		err := c.authorizeMoveJob(ctx, mockReader, cfg, &provisioning.MoveJobOptions{
			Resources: []provisioning.ResourceRef{
				{Name: "my-dash", Kind: "Dashboard", Group: "dashboard.grafana.app"},
			},
			TargetPath: "dest/",
		})
		require.NoError(t, err)
	})

	t.Run("non-reader repo returns bad request", func(t *testing.T) {
		accessMock := auth.NewMockAccessChecker(t)
		mockRepo := repository.NewMockConfigRepository(t)
		c := &jobsConnector{access: accessMock, clients: newJobAuthClients(t)}
		err := c.authorizeMoveJob(ctx, mockRepo, cfg, &provisioning.MoveJobOptions{
			Paths:      []string{"dashboard.json"},
			TargetPath: "dest/",
		})
		require.Error(t, err)
		assert.True(t, apierrors.IsBadRequest(err))
	})
}

func makeUnstructured(name, folder string) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{
		Object: map[string]interface{}{
			"apiVersion": "dashboard.grafana.app/v1",
			"kind":       "Dashboard",
			"metadata": map[string]interface{}{
				"name":      name,
				"namespace": "default",
			},
		},
	}
	if folder != "" {
		obj.SetAnnotations(map[string]string{utils.AnnoKeyFolder: folder})
	}
	return obj
}

type mockDynamic struct{ mock.Mock }

var _ dynamic.ResourceInterface = (*mockDynamic)(nil)

func (m *mockDynamic) Get(ctx context.Context, name string, options metav1.GetOptions, subresources ...string) (*unstructured.Unstructured, error) {
	args := m.Called(ctx, name, options, subresources)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*unstructured.Unstructured), args.Error(1)
}

func (m *mockDynamic) Create(context.Context, *unstructured.Unstructured, metav1.CreateOptions, ...string) (*unstructured.Unstructured, error) {
	return nil, nil
}
func (m *mockDynamic) Update(context.Context, *unstructured.Unstructured, metav1.UpdateOptions, ...string) (*unstructured.Unstructured, error) {
	return nil, nil
}
func (m *mockDynamic) UpdateStatus(context.Context, *unstructured.Unstructured, metav1.UpdateOptions) (*unstructured.Unstructured, error) {
	return nil, nil
}
func (m *mockDynamic) Delete(context.Context, string, metav1.DeleteOptions, ...string) error {
	return nil
}
func (m *mockDynamic) DeleteCollection(context.Context, metav1.DeleteOptions, metav1.ListOptions) error {
	return nil
}
func (m *mockDynamic) List(context.Context, metav1.ListOptions) (*unstructured.UnstructuredList, error) {
	return nil, nil
}
func (m *mockDynamic) Watch(context.Context, metav1.ListOptions) (watch.Interface, error) {
	return nil, nil
}
func (m *mockDynamic) Patch(context.Context, string, types.PatchType, []byte, metav1.PatchOptions, ...string) (*unstructured.Unstructured, error) {
	return nil, nil
}
func (m *mockDynamic) Apply(context.Context, string, *unstructured.Unstructured, metav1.ApplyOptions, ...string) (*unstructured.Unstructured, error) {
	return nil, nil
}
func (m *mockDynamic) ApplyStatus(context.Context, string, *unstructured.Unstructured, metav1.ApplyOptions) (*unstructured.Unstructured, error) {
	return nil, nil
}

// --- handleOrphanCleanupJob tests ---

// fakeResponder captures the result of rest.Responder calls.
type fakeResponder struct {
	statusCode int
	object     runtime.Object
	err        error
}

func (r *fakeResponder) Object(statusCode int, obj runtime.Object) {
	r.statusCode = statusCode
	r.object = obj
}

func (r *fakeResponder) Error(err error) {
	r.err = err
}

// fakeRepoGetter implements the provisioning-level RepoGetter interface.
type fakeRepoGetter struct {
	repo repository.Repository
	err  error
}

func (f *fakeRepoGetter) GetRepository(_ context.Context, _ string) (repository.Repository, error) {
	return f.repo, f.err
}

func (f *fakeRepoGetter) GetHealthyRepository(_ context.Context, _ string) (repository.Repository, error) {
	return f.repo, f.err
}

// fakeJobQueueGetter wraps a jobs.Queue to satisfy JobQueueGetter.
type fakeJobQueueGetter struct {
	queue jobs.Queue
}

func (f *fakeJobQueueGetter) GetJobQueue() jobs.Queue {
	return f.queue
}

func TestHandleOrphanCleanupJob_RepoNotFound_AdminAllowed(t *testing.T) {
	for _, action := range []provisioning.JobAction{
		provisioning.JobActionReleaseResources,
		provisioning.JobActionDeleteResources,
	} {
		t.Run(string(action), func(t *testing.T) {
			ctx := request.WithNamespace(t.Context(), "default")

			notFound := apierrors.NewNotFound(
				schema.GroupResource{Group: provisioning.GROUP, Resource: "repositories"},
				"gone-repo",
			)
			repoGetter := &fakeRepoGetter{err: notFound}

			adminChecker := auth.NewMockAccessChecker(t)
			adminChecker.EXPECT().Check(mock.Anything, mock.Anything, "").Return(nil)
			accessMock := auth.NewMockAccessChecker(t)
			accessMock.EXPECT().WithFallbackRole(authlib.RoleAdmin).Return(adminChecker)

			queueMock := &jobs.MockQueue{}
			createdJob := &provisioning.Job{
				ObjectMeta: metav1.ObjectMeta{Name: "job-1", Namespace: "default"},
				Spec:       provisioning.JobSpec{Action: action, Repository: "gone-repo"},
			}
			queueMock.EXPECT().Insert(mock.Anything, "default", mock.Anything).Return(createdJob, nil)

			c := &jobsConnector{
				repoGetter: repoGetter,
				access:     accessMock,
				jobs:       &fakeJobQueueGetter{queue: queueMock},
			}

			responder := &fakeResponder{}
			r, _ := http.NewRequest(http.MethodPost, "/", nil)
			r = r.WithContext(ctx)

			spec := provisioning.JobSpec{Action: action, Repository: "gone-repo"}
			c.handleOrphanCleanupJob(ctx, r, "gone-repo", spec, responder)

			require.NoError(t, responder.err)
			assert.Equal(t, http.StatusAccepted, responder.statusCode)
			assert.Equal(t, createdJob, responder.object)
		})
	}
}

func TestHandleOrphanCleanupJob_RepoTerminating_Allowed(t *testing.T) {
	ctx := request.WithNamespace(t.Context(), "default")

	now := metav1.Now()
	repoCfg := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "dying-repo",
			Namespace:         "default",
			DeletionTimestamp: &now,
		},
	}
	mockRepo := &repository.MockRepository{}
	mockRepo.On("Config").Return(repoCfg)
	repoGetter := &fakeRepoGetter{repo: mockRepo}

	adminChecker := auth.NewMockAccessChecker(t)
	adminChecker.EXPECT().Check(mock.Anything, mock.Anything, "").Return(nil)
	accessMock := auth.NewMockAccessChecker(t)
	accessMock.EXPECT().WithFallbackRole(authlib.RoleAdmin).Return(adminChecker)

	queueMock := &jobs.MockQueue{}
	createdJob := &provisioning.Job{
		ObjectMeta: metav1.ObjectMeta{Name: "job-1", Namespace: "default"},
		Spec:       provisioning.JobSpec{Action: provisioning.JobActionReleaseResources, Repository: "dying-repo"},
	}
	queueMock.EXPECT().Insert(mock.Anything, "default", mock.Anything).Return(createdJob, nil)

	c := &jobsConnector{
		repoGetter: repoGetter,
		access:     accessMock,
		jobs:       &fakeJobQueueGetter{queue: queueMock},
	}

	responder := &fakeResponder{}
	r, _ := http.NewRequest(http.MethodPost, "/", nil)
	r = r.WithContext(ctx)

	spec := provisioning.JobSpec{Action: provisioning.JobActionReleaseResources, Repository: "dying-repo"}
	c.handleOrphanCleanupJob(ctx, r, "dying-repo", spec, responder)

	require.NoError(t, responder.err)
	assert.Equal(t, http.StatusAccepted, responder.statusCode)
}

func TestHandleOrphanCleanupJob_HealthyRepo_Rejected(t *testing.T) {
	ctx := request.WithNamespace(t.Context(), "default")

	repoCfg := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "healthy-repo",
			Namespace: "default",
		},
	}
	mockRepo := &repository.MockRepository{}
	mockRepo.On("Config").Return(repoCfg)
	repoGetter := &fakeRepoGetter{repo: mockRepo}

	c := &jobsConnector{repoGetter: repoGetter}

	responder := &fakeResponder{}
	r, _ := http.NewRequest(http.MethodPost, "/", nil)
	r = r.WithContext(ctx)

	spec := provisioning.JobSpec{Action: provisioning.JobActionReleaseResources, Repository: "healthy-repo"}
	c.handleOrphanCleanupJob(ctx, r, "healthy-repo", spec, responder)

	require.Error(t, responder.err)
	assert.True(t, apierrors.IsConflict(responder.err))
	assert.Contains(t, responder.err.Error(), "repository exists and is not being deleted")
}

func TestHandleOrphanCleanupJob_NonAdminForbidden(t *testing.T) {
	ctx := request.WithNamespace(t.Context(), "default")

	notFound := apierrors.NewNotFound(
		schema.GroupResource{Group: provisioning.GROUP, Resource: "repositories"},
		"gone-repo",
	)
	repoGetter := &fakeRepoGetter{err: notFound}

	forbidden := apierrors.NewForbidden(schema.GroupResource{}, "", fmt.Errorf("admin role is required"))
	adminChecker := auth.NewMockAccessChecker(t)
	adminChecker.EXPECT().Check(mock.Anything, mock.Anything, "").Return(forbidden)
	accessMock := auth.NewMockAccessChecker(t)
	accessMock.EXPECT().WithFallbackRole(authlib.RoleAdmin).Return(adminChecker)

	c := &jobsConnector{
		repoGetter: repoGetter,
		access:     accessMock,
	}

	responder := &fakeResponder{}
	r, _ := http.NewRequest(http.MethodPost, "/", nil)
	r = r.WithContext(ctx)

	spec := provisioning.JobSpec{Action: provisioning.JobActionReleaseResources, Repository: "gone-repo"}
	c.handleOrphanCleanupJob(ctx, r, "gone-repo", spec, responder)

	require.Error(t, responder.err)
	assert.True(t, apierrors.IsForbidden(responder.err))
}

func TestHandleOrphanCleanupJob_MissingNamespace(t *testing.T) {
	ctx := t.Context() // no namespace

	c := &jobsConnector{}

	responder := &fakeResponder{}
	r, _ := http.NewRequest(http.MethodPost, "/", nil)
	r = r.WithContext(ctx)

	spec := provisioning.JobSpec{Action: provisioning.JobActionReleaseResources}
	c.handleOrphanCleanupJob(ctx, r, "some-repo", spec, responder)

	require.Error(t, responder.err)
	assert.True(t, apierrors.IsBadRequest(responder.err))
	assert.Contains(t, responder.err.Error(), "missing namespace")
}

func TestHandleOrphanCleanupJob_GetRepoUnexpectedError(t *testing.T) {
	ctx := request.WithNamespace(t.Context(), "default")

	repoGetter := &fakeRepoGetter{err: fmt.Errorf("database connection lost")}

	c := &jobsConnector{repoGetter: repoGetter}

	responder := &fakeResponder{}
	r, _ := http.NewRequest(http.MethodPost, "/", nil)
	r = r.WithContext(ctx)

	spec := provisioning.JobSpec{Action: provisioning.JobActionDeleteResources}
	c.handleOrphanCleanupJob(ctx, r, "some-repo", spec, responder)

	require.Error(t, responder.err)
	assert.Contains(t, responder.err.Error(), "database connection lost")
}

func TestHandleOrphanCleanupJob_InsertError(t *testing.T) {
	ctx := request.WithNamespace(t.Context(), "default")

	notFound := apierrors.NewNotFound(
		schema.GroupResource{Group: provisioning.GROUP, Resource: "repositories"},
		"gone-repo",
	)
	repoGetter := &fakeRepoGetter{err: notFound}

	adminChecker := auth.NewMockAccessChecker(t)
	adminChecker.EXPECT().Check(mock.Anything, mock.Anything, "").Return(nil)
	accessMock := auth.NewMockAccessChecker(t)
	accessMock.EXPECT().WithFallbackRole(authlib.RoleAdmin).Return(adminChecker)

	queueMock := &jobs.MockQueue{}
	queueMock.EXPECT().Insert(mock.Anything, "default", mock.Anything).
		Return(nil, fmt.Errorf("queue full"))

	c := &jobsConnector{
		repoGetter: repoGetter,
		access:     accessMock,
		jobs:       &fakeJobQueueGetter{queue: queueMock},
	}

	responder := &fakeResponder{}
	r, _ := http.NewRequest(http.MethodPost, "/", nil)
	r = r.WithContext(ctx)

	spec := provisioning.JobSpec{Action: provisioning.JobActionReleaseResources, Repository: "gone-repo"}
	c.handleOrphanCleanupJob(ctx, r, "gone-repo", spec, responder)

	require.Error(t, responder.err)
	assert.Contains(t, responder.err.Error(), "queue full")
}

func TestJobsConnector_BodySizeLimit(t *testing.T) {
	// A body that decodes reaches the repository lookup, which fails with this error.
	errLookup := fmt.Errorf("repository lookup reached")

	const limit = 2048

	post := func(t *testing.T, action string, size int) error {
		t.Helper()
		c := NewJobsConnector(&fakeRepoGetter{err: errLookup}, nil, nil, nil, nil, nil, nil)
		c.SetMaxBodySize(limit)
		responder := &fakeResponder{}
		h, err := c.Connect(t.Context(), "my-repo", nil, responder)
		require.NoError(t, err)

		// Spaces inside the object keep the body valid JSON and count toward its size.
		body := `{"action":"` + action + `"` + strings.Repeat(" ", size) + `}`
		r := httptest.NewRequest(http.MethodPost, "/my-repo/jobs", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		h.ServeHTTP(httptest.NewRecorder(), r)
		return responder.err
	}

	for _, action := range []string{"migrate", "pull"} {
		t.Run(action+" job under the limit is accepted", func(t *testing.T) {
			err := post(t, action, limit/2)
			assert.ErrorIs(t, err, errLookup)
		})

		t.Run(action+" job over the limit is a 413", func(t *testing.T) {
			err := post(t, action, limit)
			assert.True(t, apierrors.IsRequestEntityTooLargeError(err), "got %v", err)
			assert.Contains(t, err.Error(), fmt.Sprintf("max size %d bytes", limit))
		})
	}

	t.Run("the default limit is used without calling the setter", func(t *testing.T) {
		c := NewJobsConnector(nil, nil, nil, nil, nil, nil, nil)
		assert.Equal(t, setting.ProvisioningMaxJobBodySizeDefault, c.maxBodySize)
	})

	t.Run("a non-positive limit falls back to the default", func(t *testing.T) {
		for _, configured := range []int64{0, -1} {
			c := NewJobsConnector(nil, nil, nil, nil, nil, nil, nil)
			c.SetMaxBodySize(limit)
			c.SetMaxBodySize(configured)
			assert.Equal(t, setting.ProvisioningMaxJobBodySizeDefault, c.maxBodySize)
		}
	})
}

func TestAuthorizeAdminJob(t *testing.T) {
	ctx := t.Context()
	cfg := newTestRepo("my-repo", "default")

	t.Run("admin is authorized", func(t *testing.T) {
		adminChecker := auth.NewMockAccessChecker(t)
		adminChecker.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
			return req.Verb == utils.VerbUpdate &&
				req.Group == provisioning.GROUP &&
				req.Resource == provisioning.RepositoryResourceInfo.GetName() &&
				req.Namespace == cfg.Namespace
		}), "").Return(nil)

		accessMock := auth.NewMockAccessChecker(t)
		accessMock.EXPECT().WithFallbackRole(authlib.RoleAdmin).Return(adminChecker)

		c := &jobsConnector{access: accessMock}
		err := c.authorizeAdminJob(ctx, cfg)
		require.NoError(t, err)
	})

	t.Run("non-admin is forbidden", func(t *testing.T) {
		adminChecker := auth.NewMockAccessChecker(t)
		adminChecker.EXPECT().Check(mock.Anything, mock.MatchedBy(func(req authlib.CheckRequest) bool {
			return req.Verb == utils.VerbUpdate &&
				req.Group == provisioning.GROUP &&
				req.Resource == provisioning.RepositoryResourceInfo.GetName()
		}), "").Return(apierrors.NewForbidden(schema.GroupResource{}, "", fmt.Errorf("admin role is required")))

		accessMock := auth.NewMockAccessChecker(t)
		accessMock.EXPECT().WithFallbackRole(authlib.RoleAdmin).Return(adminChecker)

		c := &jobsConnector{access: accessMock}
		err := c.authorizeAdminJob(ctx, cfg)
		require.Error(t, err)
		assert.True(t, apierrors.IsForbidden(err))
	})
}

func TestJobsConnector_AuthorizeJobCreate(t *testing.T) {
	ctx := t.Context()
	cfg := newTestRepo("my-repo", "default")
	job := &provisioning.Job{
		ObjectMeta: metav1.ObjectMeta{Name: "job-1", Namespace: "default"},
		Spec: provisioning.JobSpec{
			Action:     provisioning.JobActionPull,
			Repository: "my-repo",
			Pull:       &provisioning.SyncJobOptions{},
		},
	}
	forbidden := apierrors.NewForbidden(provisioning.RepositoryResourceInfo.GroupResource(), "my-repo", nil)

	newAccess := func(t *testing.T, err error) *auth.MockAccessChecker {
		adminChecker := auth.NewMockAccessChecker(t)
		adminChecker.EXPECT().Check(mock.Anything, mock.Anything, "").Return(err)
		access := auth.NewMockAccessChecker(t)
		access.EXPECT().WithFallbackRole(authlib.RoleAdmin).Return(adminChecker)
		return access
	}

	t.Run("non-admin cannot create a pull job", func(t *testing.T) {
		repo := repository.NewMockReaderWriter(t)
		repo.EXPECT().Config().Return(cfg)
		c := &jobsConnector{repoGetter: &fakeRepoGetter{repo: repo}, access: newAccess(t, forbidden)}

		err := c.AuthorizeJobCreate(ctx, job)
		require.True(t, apierrors.IsForbidden(err))
	})

	t.Run("admin can create a pull job", func(t *testing.T) {
		repo := repository.NewMockReaderWriter(t)
		repo.EXPECT().Config().Return(cfg)
		c := &jobsConnector{repoGetter: &fakeRepoGetter{repo: repo}, access: newAccess(t, nil)}

		require.NoError(t, c.AuthorizeJobCreate(ctx, job))
	})

	for _, action := range []provisioning.JobAction{provisioning.JobActionPush, provisioning.JobActionMigrate} {
		exportJob := job.DeepCopy()
		exportJob.Spec.Action = action
		exportJob.Spec.Pull = nil
		exportJob.Spec.Push = &provisioning.ExportJobOptions{}
		exportJob.Spec.Migrate = &provisioning.MigrateJobOptions{}

		t.Run("non-admin cannot create a "+string(action)+" job", func(t *testing.T) {
			repo := repository.NewMockReaderWriter(t)
			repo.EXPECT().Config().Return(cfg)
			c := &jobsConnector{repoGetter: &fakeRepoGetter{repo: repo}, access: newAccess(t, forbidden)}

			err := c.AuthorizeJobCreate(ctx, exportJob)
			require.True(t, apierrors.IsForbidden(err))
		})

		t.Run("admin passes the admin check for a "+string(action)+" job", func(t *testing.T) {
			writableCfg := cfg.DeepCopy()
			writableCfg.Spec.Workflows = []provisioning.Workflow{provisioning.WriteWorkflow}
			repo := repository.NewMockReaderWriter(t)
			repo.EXPECT().Config().Return(writableCfg)
			c := &jobsConnector{repoGetter: &fakeRepoGetter{repo: repo}, access: newAccess(t, nil)}

			// Later checks can still reject the job, for example when a feature flag is off.
			err := c.AuthorizeJobCreate(ctx, exportJob)
			require.False(t, apierrors.IsForbidden(err))
		})
	}

	t.Run("missing repository requires admin", func(t *testing.T) {
		notFound := apierrors.NewNotFound(provisioning.RepositoryResourceInfo.GroupResource(), "my-repo")
		c := &jobsConnector{repoGetter: &fakeRepoGetter{err: notFound}, access: newAccess(t, forbidden)}

		err := c.AuthorizeJobCreate(ctx, job)
		require.True(t, apierrors.IsForbidden(err))
	})

	t.Run("orphan cleanup requires admin", func(t *testing.T) {
		orphan := job.DeepCopy()
		orphan.Spec.Action = provisioning.JobActionReleaseResources
		c := &jobsConnector{access: newAccess(t, forbidden)}

		err := c.AuthorizeJobCreate(ctx, orphan)
		require.True(t, apierrors.IsForbidden(err))
	})
}
