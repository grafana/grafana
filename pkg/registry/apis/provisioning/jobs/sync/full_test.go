package sync

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8testing "k8s.io/client-go/testing"

	dashboard "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/quotas"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
)

// matchesResult builds a testify matcher that compares a recorded
// JobResourceResult against want on every identity field, ignoring the
// non-deterministic operation duration set by the sync workers.
func matchesResult(want jobs.JobResourceResult) interface{} {
	errMsg := func(err error) string {
		if err == nil {
			return ""
		}
		return err.Error()
	}
	return mock.MatchedBy(func(got jobs.JobResourceResult) bool {
		return got.Name() == want.Name() &&
			got.Group() == want.Group() &&
			got.Kind() == want.Kind() &&
			got.Path() == want.Path() &&
			got.PreviousPath() == want.PreviousPath() &&
			got.Action() == want.Action() &&
			got.Reason() == want.Reason() &&
			errMsg(got.Error()) == errMsg(want.Error()) &&
			errMsg(got.Warning()) == errMsg(want.Warning())
	})
}

func TestFullSync_ContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	repo := repository.NewMockRepository(t)
	repoResources := resources.NewMockRepositoryResources(t)
	clients := resources.NewMockResourceClients(t)
	progress := jobs.NewMockJobProgressRecorder(t)
	compareFn := NewMockCompareFn(t)

	repo.On("Config").Return(&provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-repo",
		},
		Spec: provisioning.RepositorySpec{
			Title: "Test Repo",
		},
	})

	compareFn.On("Execute", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return([]ResourceFileChange{{}}, nil, nil, nil)
	progress.On("SetTotal", mock.Anything, 1).Return()

	err := FullSync(ctx, repo, compareFn.Execute, clients, "current-ref", repoResources, progress, tracing.NewNoopTracerService(), 10, jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry()), quotas.NewInMemoryQuotaTracker(0, 0), 0)
	require.EqualError(t, err, "context canceled")
}

func TestFullSync_Error(t *testing.T) {
	repo := repository.NewMockRepository(t)
	repoResources := resources.NewMockRepositoryResources(t)
	clients := resources.NewMockResourceClients(t)
	progress := jobs.NewMockJobProgressRecorder(t)
	compareFn := NewMockCompareFn(t)

	repo.On("Config").Return(&provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-repo",
		},
	})

	compareFn.On("Execute", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil, nil, fmt.Errorf("some error"))

	err := FullSync(t.Context(), repo, compareFn.Execute, clients, "current-ref", repoResources, progress, tracing.NewNoopTracerService(), 10, jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry()), quotas.NewInMemoryQuotaTracker(0, 0), 0)
	require.EqualError(t, err, "compare changes: some error")
}

func TestFullSync_NoChanges(t *testing.T) {
	repo := repository.NewMockRepository(t)
	repoResources := resources.NewMockRepositoryResources(t)
	clients := resources.NewMockResourceClients(t)
	progress := jobs.NewMockJobProgressRecorder(t)
	compareFn := NewMockCompareFn(t)

	repo.On("Config").Return(&provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-repo",
		},
	})

	compareFn.On("Execute", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return([]ResourceFileChange{}, nil, nil, nil)
	progress.On("SetFinalMessage", mock.Anything, "no changes to sync").Return()

	err := FullSync(t.Context(), repo, compareFn.Execute, clients, "current-ref", repoResources, progress, tracing.NewNoopTracerService(), 10, jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry()), quotas.NewInMemoryQuotaTracker(0, 0), 0)
	require.NoError(t, err)
}

func TestFullSync_SuccessfulFolderCreation(t *testing.T) {
	repo := repository.NewMockRepository(t)
	repoResources := resources.NewMockRepositoryResources(t)
	clients := resources.NewMockResourceClients(t)
	progress := jobs.NewMockJobProgressRecorder(t)
	compareFn := NewMockCompareFn(t)

	repo.On("Config").Return(&provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-repo",
		},
		Spec: provisioning.RepositorySpec{
			Title: "Test Repo",
			Sync: provisioning.SyncOptions{
				Target: provisioning.SyncTargetTypeFolder,
			},
		},
	})

	compareFn.On("Execute", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return([]ResourceFileChange{}, nil, nil, nil)
	progress.On("SetFinalMessage", mock.Anything, "no changes to sync").Return()
	repoResources.On("EnsureFolderExists", mock.Anything, resources.Folder{
		ID:    "test-repo",
		Title: "Test Repo",
		Path:  "",
	}, "").Return(nil)

	err := FullSync(t.Context(), repo, compareFn.Execute, clients, "current-ref", repoResources, progress, tracing.NewNoopTracerService(), 10, jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry()), quotas.NewInMemoryQuotaTracker(0, 0), 0)
	require.NoError(t, err)
}

func TestFullSync_FolderCreationFailed(t *testing.T) {
	repo := repository.NewMockRepository(t)
	repoResources := resources.NewMockRepositoryResources(t)
	clients := resources.NewMockResourceClients(t)
	progress := jobs.NewMockJobProgressRecorder(t)
	compareFn := NewMockCompareFn(t)

	repo.On("Config").Return(&provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-repo",
		},
		Spec: provisioning.RepositorySpec{
			Title: "Test Repo",
			Sync: provisioning.SyncOptions{
				Target: provisioning.SyncTargetTypeFolder,
			},
		},
	})

	repoResources.On("EnsureFolderExists", mock.Anything, resources.Folder{
		ID:    "test-repo",
		Title: "Test Repo",
		Path:  "",
	}, "").Return(fmt.Errorf("folder creation failed"))

	err := FullSync(t.Context(), repo, compareFn.Execute, clients, "current-ref", repoResources, progress, tracing.NewNoopTracerService(), 10, jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry()), quotas.NewInMemoryQuotaTracker(0, 0), 0)
	require.Error(t, err)
	require.Contains(t, err.Error(), "create root folder: folder creation failed")
}

// Unmanaged-root collisions happen when a previous repository with the same
// name was deleted via "Delete and keep resources" and a new repository is
// created with the same name. The orphaned root folder blocks the sync. We
// surface this as a per-resource validation warning in the pull job rather
// than failing the whole job, so operators can see the actual cause.
func TestFullSync_FolderCreationFailed_UnmanagedConflictBecomesWarning(t *testing.T) {
	repo := repository.NewMockRepository(t)
	repoResources := resources.NewMockRepositoryResources(t)
	clients := resources.NewMockResourceClients(t)
	progress := jobs.NewMockJobProgressRecorder(t)
	compareFn := NewMockCompareFn(t)

	repo.On("Config").Return(&provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-repo",
		},
		Spec: provisioning.RepositorySpec{
			Title: "Test Repo",
			Sync: provisioning.SyncOptions{
				Target: provisioning.SyncTargetTypeFolder,
			},
		},
	})

	conflictErr := resources.NewResourceUnmanagedConflictError("test-repo", utils.ManagerProperties{
		Kind:     utils.ManagerKindRepo,
		Identity: "test-repo",
	})
	repoResources.On("EnsureFolderExists", mock.Anything, resources.Folder{
		ID:    "test-repo",
		Title: "Test Repo",
		Path:  "",
	}, "").Return(conflictErr)

	var recorded jobs.JobResourceResult
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		recorded = r
		return r.Name() == "test-repo"
	})).Return()
	progress.On("SetFinalMessage", mock.Anything, "root folder cannot be claimed by this repository").Return()

	err := FullSync(t.Context(), repo, compareFn.Execute, clients, "current-ref", repoResources, progress, tracing.NewNoopTracerService(), 10, jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry()), quotas.NewInMemoryQuotaTracker(0, 0), 0)
	require.NoError(t, err, "unmanaged-root conflict should not fail the whole job")

	require.Nil(t, recorded.Error(), "conflict should be stored as warning, not error")
	require.NotNil(t, recorded.Warning(), "conflict should be stored as warning")
	require.Equal(t, provisioning.ReasonResourceInvalid, recorded.WarningReason())
}

func TestFullSync_FolderCreationFailedWithInstanceTarget(t *testing.T) {
	repo := repository.NewMockRepository(t)
	repoResources := resources.NewMockRepositoryResources(t)
	clients := resources.NewMockResourceClients(t)
	progress := jobs.NewMockJobProgressRecorder(t)
	compareFn := NewMockCompareFn(t)

	repo.On("Config").Return(&provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-repo",
		},
		Spec: provisioning.RepositorySpec{
			Title: "Test Repo",
			Sync: provisioning.SyncOptions{
				Target: provisioning.SyncTargetTypeInstance,
			},
		},
	})

	// No folder creation should be attempted with instance target
	// But we should still test the error path for completeness
	compareFn.On("Execute", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(nil, nil, nil, fmt.Errorf("compare error"))

	err := FullSync(t.Context(), repo, compareFn.Execute, clients, "current-ref", repoResources, progress, tracing.NewNoopTracerService(), 10, jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry()), quotas.NewInMemoryQuotaTracker(0, 0), 0)
	require.Error(t, err)
	require.Contains(t, err.Error(), "compare changes: compare error")
}

func TestFullSync_ApplyChanges(t *testing.T) { //nolint:gocyclo
	tests := []struct {
		name            string
		setupMocks      func(*repository.MockRepository, *resources.MockRepositoryResources, *resources.MockResourceClients, *jobs.MockJobProgressRecorder, *MockCompareFn)
		verifyMocks     func(*testing.T, *resources.MockRepositoryResources)
		changes         []ResourceFileChange
		expectedError   string
		description     string
		resourceTimeout time.Duration
	}{
		{
			name:        "too many errors",
			description: "Should return an error when too many errors occur",
			changes: []ResourceFileChange{
				{
					Action: repository.FileActionCreated,
					Path:   "dashboards/one.json",
				},
				{
					Action: repository.FileActionCreated,
					Path:   "dashboards/two.json",
				},
				{
					Action: repository.FileActionCreated,
					Path:   "dashboards/three.json",
				},
			},
			setupMocks: func(repo *repository.MockRepository, repoResources *resources.MockRepositoryResources, clients *resources.MockResourceClients, progress *jobs.MockJobProgressRecorder, compareFn *MockCompareFn) {
				var callCount int64 = 0
				progress.On("TooManyErrors").Return(func() error {
					if atomic.AddInt64(&callCount, 1) > 1 {
						return fmt.Errorf("too many errors")
					}
					return nil
				})

				progress.On("HasDirPathFailedCreation", mock.MatchedBy(func(path string) bool {
					return path == "dashboards/one.json" || path == "dashboards/two.json" || path == "dashboards/three.json"
				})).Return(false).Maybe()

				repoResources.On("WriteResourceFromFile", mock.Anything, mock.MatchedBy(func(path string) bool {
					return path == "dashboards/one.json" || path == "dashboards/two.json" || path == "dashboards/three.json"
				}), "current-ref").Return("test-dashboard", schema.GroupVersionKind{Kind: "Dashboard", Group: "dashboards"}, 0, nil).Maybe()

				progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
					return result.Action() == repository.FileActionCreated &&
						(result.Path() == "dashboards/one.json" || result.Path() == "dashboards/two.json" || result.Path() == "dashboards/three.json")
				})).Return().Maybe()
			},
			expectedError: "too many errors",
		},
		{
			name:        "successful apply with file creation",
			description: "Should successfully apply changes when creating a new file",
			changes: []ResourceFileChange{
				{
					Action: repository.FileActionCreated,
					Path:   "dashboards/test.json",
				},
			},
			setupMocks: func(repo *repository.MockRepository, repoResources *resources.MockRepositoryResources, clients *resources.MockResourceClients, progress *jobs.MockJobProgressRecorder, compareFn *MockCompareFn) {
				progress.On("TooManyErrors").Return(nil)
				progress.On("HasDirPathFailedCreation", "dashboards/test.json").Return(false)

				repoResources.On("WriteResourceFromFile", mock.Anything, "dashboards/test.json", "current-ref").
					Return("test-dashboard", schema.GroupVersionKind{Kind: "Dashboard", Group: "dashboards"}, 0, nil)

				progress.On("Record", mock.Anything, matchesResult(jobs.NewGroupKindResult(
					"test-dashboard", "dashboards", "Dashboard").WithAction(repository.FileActionCreated).WithPath("dashboards/test.json").Build())).Return()
			},
		},
		{
			name:        "failed apply with file creation",
			description: "Should record an error when creating a new file",
			changes: []ResourceFileChange{
				{
					Action: repository.FileActionCreated,
					Path:   "dashboards/test.json",
				},
			},
			setupMocks: func(repo *repository.MockRepository, repoResources *resources.MockRepositoryResources, clients *resources.MockResourceClients, progress *jobs.MockJobProgressRecorder, compareFn *MockCompareFn) {
				progress.On("TooManyErrors").Return(nil)
				progress.On("HasDirPathFailedCreation", "dashboards/test.json").Return(false)

				repoResources.On("WriteResourceFromFile", mock.Anything, "dashboards/test.json", "current-ref").
					Return("test-dashboard", schema.GroupVersionKind{Kind: "Dashboard", Group: "dashboards"}, 0, fmt.Errorf("write error"))

				progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
					return result.Action() == repository.FileActionCreated &&
						result.Path() == "dashboards/test.json" &&
						result.Name() == "test-dashboard" &&
						result.Kind() == "Dashboard" &&
						result.Group() == "dashboards" &&
						result.Error() != nil &&
						result.Error().Error() == "writing resource from file dashboards/test.json: write error"
				})).Return()
			},
		},
		{
			name:        "successful apply with file update",
			description: "Should successfully apply changes when updating an existing file",
			changes: []ResourceFileChange{
				{
					Action: repository.FileActionUpdated,
					Path:   "dashboards/test.json",
				},
			},
			setupMocks: func(repo *repository.MockRepository, repoResources *resources.MockRepositoryResources, clients *resources.MockResourceClients, progress *jobs.MockJobProgressRecorder, compareFn *MockCompareFn) {
				progress.On("TooManyErrors").Return(nil)
				progress.On("HasDirPathFailedCreation", "dashboards/test.json").Return(false)

				repoResources.On("WriteResourceFromFile", mock.Anything, "dashboards/test.json", "current-ref").
					Return("test-dashboard", schema.GroupVersionKind{Kind: "Dashboard", Group: "dashboards"}, 0, nil)

				progress.On("Record", mock.Anything, matchesResult(jobs.NewGroupKindResult(
					"test-dashboard",
					"dashboards",
					"Dashboard",
				).WithPath("dashboards/test.json").
					WithAction(repository.FileActionUpdated).
					Build())).Return()
			},
		},
		{
			name:        "failed apply with file update",
			description: "Should record an error when updating a file",
			changes: []ResourceFileChange{
				{
					Action: repository.FileActionUpdated,
					Path:   "dashboards/test.json",
				},
			},
			setupMocks: func(repo *repository.MockRepository, repoResources *resources.MockRepositoryResources, clients *resources.MockResourceClients, progress *jobs.MockJobProgressRecorder, compareFn *MockCompareFn) {
				progress.On("TooManyErrors").Return(nil)
				progress.On("HasDirPathFailedCreation", "dashboards/test.json").Return(false)

				repoResources.On("WriteResourceFromFile", mock.Anything, "dashboards/test.json", "current-ref").
					Return("test-dashboard", schema.GroupVersionKind{Kind: "Dashboard", Group: "dashboards"}, 0, fmt.Errorf("write error"))

				progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
					return result.Action() == repository.FileActionUpdated &&
						result.Path() == "dashboards/test.json" &&
						result.Name() == "test-dashboard" &&
						result.Kind() == "Dashboard" &&
						result.Group() == "dashboards" &&
						result.Error() != nil &&
						result.Error().Error() == "writing resource from file dashboards/test.json: write error"
				})).Return()
			},
		},
		{
			name:        "successful apply with folder creation",
			description: "Should successfully apply changes when creating a new folder",
			changes: []ResourceFileChange{
				{
					Action: repository.FileActionCreated,
					Path:   "one/two/three/",
				},
			},
			setupMocks: func(repo *repository.MockRepository, repoResources *resources.MockRepositoryResources, clients *resources.MockResourceClients, progress *jobs.MockJobProgressRecorder, compareFn *MockCompareFn) {
				progress.On("TooManyErrors").Return(nil)
				progress.On("HasDirPathFailedCreation", "one/two/three/").Return(false)

				repoResources.On("EnsureFolderPathExist", mock.Anything, "one/two/three/", "current-ref").Return("some-folder", nil)
				progress.On("Record", mock.Anything, matchesResult(jobs.NewGroupKindResult(
					"some-folder",
					"folder.grafana.app",
					"Folder",
				).WithPath("one/two/three/").
					WithAction(repository.FileActionCreated).
					Build())).Return()
			},
		},
		{
			name:        "failed apply folder creation",
			description: "Should record an error when creating a new folder",
			changes: []ResourceFileChange{
				{
					Action: repository.FileActionCreated,
					Path:   "one/two/three/",
				},
			},
			setupMocks: func(repo *repository.MockRepository, repoResources *resources.MockRepositoryResources, clients *resources.MockResourceClients, progress *jobs.MockJobProgressRecorder, compareFn *MockCompareFn) {
				progress.On("TooManyErrors").Return(nil)
				progress.On("HasDirPathFailedCreation", "one/two/three/").Return(false)

				repoResources.On(
					"EnsureFolderPathExist",
					mock.Anything,
					"one/two/three/",
					"current-ref",
				).Return("some-folder", errors.New("folder creation error"))
				progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
					return result.Action() == repository.FileActionCreated &&
						result.Path() == "one/two/three/" &&
						result.Name() == "" &&
						result.Kind() == "Folder" &&
						result.Group() == "folder.grafana.app" &&
						result.Error() != nil &&
						result.Error().Error() == "ensuring folder exists at path one/two/three/: folder creation error"
				})).Return()
			},
		},
		{
			name:        "successful apply with file deletion",
			description: "Should successfully apply changes when deleting an existing file",
			changes: []ResourceFileChange{
				{
					Action: repository.FileActionDeleted,
					Path:   "dashboards/test.json",
					Existing: &provisioning.ResourceListItem{
						Name:     "test-dashboard",
						Resource: "dashboards",
						Group:    "dashboards",
					},
				},
			},
			setupMocks: func(repo *repository.MockRepository, repoResources *resources.MockRepositoryResources, clients *resources.MockResourceClients, progress *jobs.MockJobProgressRecorder, compareFn *MockCompareFn) {
				progress.On("TooManyErrors").Return(nil)

				scheme := runtime.NewScheme()
				require.NoError(t, metav1.AddMetaToScheme(scheme))
				listGVK := schema.GroupVersionKind{
					Group:   resources.DashboardResource.Group,
					Version: resources.DashboardResource.Version,
					Kind:    "DashboardList",
				}

				scheme.AddKnownTypeWithName(listGVK, &metav1.PartialObjectMetadataList{})
				scheme.AddKnownTypeWithName(schema.GroupVersionKind{
					Group:   resources.DashboardResource.Group,
					Version: resources.DashboardResource.Version,
					Kind:    resources.DashboardResource.Resource,
				}, &metav1.PartialObjectMetadata{})

				fakeDynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(scheme, map[schema.GroupVersionResource]string{
					resources.DashboardResource: listGVK.Kind,
				})

				fakeDynamicClient.PrependReactor("delete", "dashboards", func(action k8testing.Action) (bool, runtime.Object, error) {
					return true, nil, nil
				})

				clients.On("ForResource", mock.Anything, schema.GroupVersionResource{
					Group:    "dashboards",
					Resource: "dashboards",
				}).Return(fakeDynamicClient.Resource(resources.DashboardResource), schema.GroupVersionKind{
					Kind:    "Dashboard",
					Group:   "dashboards",
					Version: "v1",
				}, nil)

				progress.On("Record", mock.Anything, matchesResult(jobs.NewGroupKindResult(
					"test-dashboard",
					"dashboards",
					"Dashboard",
				).WithPath("dashboards/test.json").
					WithAction(repository.FileActionDeleted).
					Build())).Return()
			},
		},
		{
			name:        "unsupported path with nothing to remove is reported as a warning",
			description: "Should record a warning for a file that cannot be synced and write nothing",
			changes: []ResourceFileChange{
				{
					Action: repository.FileActionIgnored,
					Path:   "dashboards/Bad & Name.json",
					Warning: &resources.UnsupportedPathError{
						Path: "dashboards/Bad & Name.json", Err: errors.New("path contains invalid characters"),
					},
				},
			},
			setupMocks: func(repo *repository.MockRepository, repoResources *resources.MockRepositoryResources, clients *resources.MockResourceClients, progress *jobs.MockJobProgressRecorder, compareFn *MockCompareFn) {
				progress.On("TooManyErrors").Return(nil)
				progress.On("HasDirPathFailedCreation", "dashboards/Bad & Name.json").Return(false)

				// no WriteResourceFromFile expectation: writing it would fail the test
				progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
					var unsupported *resources.UnsupportedPathError
					return result.Path() == "dashboards/Bad & Name.json" &&
						result.Action() == repository.FileActionIgnored &&
						result.Error() == nil &&
						errors.As(result.Warning(), &unsupported) &&
						unsupported.Path == "dashboards/Bad & Name.json"
				})).Return()
			},
		},
		{
			name:        "a deletion that carries the unsupported-path warning reports it with the removal",
			description: "Should delete the resource whose file moved to a path that cannot sync, in one result",
			changes: []ResourceFileChange{
				{
					Action: repository.FileActionDeleted,
					Path:   "dashboards/test.json",
					Existing: &provisioning.ResourceListItem{
						Name:     "test-dashboard",
						Resource: "dashboards",
						Group:    "dashboards",
						Path:     "dashboards/test.json",
					},
					Warning: &resources.UnsupportedPathError{
						Path: "dashboards/Bad & Name.json", Err: errors.New("path contains invalid characters"),
					},
				},
			},
			setupMocks: func(repo *repository.MockRepository, repoResources *resources.MockRepositoryResources, clients *resources.MockResourceClients, progress *jobs.MockJobProgressRecorder, compareFn *MockCompareFn) {
				progress.On("TooManyErrors").Return(nil)

				scheme := runtime.NewScheme()
				require.NoError(t, metav1.AddMetaToScheme(scheme))
				listGVK := schema.GroupVersionKind{
					Group:   resources.DashboardResource.Group,
					Version: resources.DashboardResource.Version,
					Kind:    "DashboardList",
				}
				scheme.AddKnownTypeWithName(listGVK, &metav1.PartialObjectMetadataList{})
				scheme.AddKnownTypeWithName(schema.GroupVersionKind{
					Group:   resources.DashboardResource.Group,
					Version: resources.DashboardResource.Version,
					Kind:    resources.DashboardResource.Resource,
				}, &metav1.PartialObjectMetadata{})
				fakeDynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(scheme, map[schema.GroupVersionResource]string{
					resources.DashboardResource: listGVK.Kind,
				})
				fakeDynamicClient.PrependReactor("delete", "dashboards", func(action k8testing.Action) (bool, runtime.Object, error) {
					return true, nil, nil
				})
				clients.On("ForResource", mock.Anything, schema.GroupVersionResource{
					Group:    "dashboards",
					Resource: "dashboards",
				}).Return(fakeDynamicClient.Resource(resources.DashboardResource), schema.GroupVersionKind{
					Kind:    "Dashboard",
					Group:   "dashboards",
					Version: "v1",
				}, nil)

				// exactly one result: the removal of the old path, carrying the warning
				progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
					var unsupported *resources.UnsupportedPathError
					return result.Path() == "dashboards/test.json" &&
						result.Name() == "test-dashboard" &&
						result.Action() == repository.FileActionDeleted &&
						result.Error() == nil &&
						errors.As(result.Warning(), &unsupported) &&
						unsupported.Path == "dashboards/Bad & Name.json"
				})).Return().Once()
			},
		},
		{
			name:        "file delete error",
			description: "Should return an error when deleting a file",
			changes: []ResourceFileChange{
				{
					Action: repository.FileActionDeleted,
					Path:   "dashboards/test.json",
					Existing: &provisioning.ResourceListItem{
						Name:     "test-dashboard",
						Resource: "dashboards",
						Group:    "dashboards",
					},
				},
			},
			setupMocks: func(repo *repository.MockRepository, repoResources *resources.MockRepositoryResources, clients *resources.MockResourceClients, progress *jobs.MockJobProgressRecorder, compareFn *MockCompareFn) {
				progress.On("TooManyErrors").Return(nil)

				scheme := runtime.NewScheme()
				require.NoError(t, metav1.AddMetaToScheme(scheme))
				listGVK := schema.GroupVersionKind{
					Group:   resources.DashboardResource.Group,
					Version: resources.DashboardResource.Version,
					Kind:    "DashboardList",
				}

				scheme.AddKnownTypeWithName(listGVK, &metav1.PartialObjectMetadataList{})
				scheme.AddKnownTypeWithName(schema.GroupVersionKind{
					Group:   resources.DashboardResource.Group,
					Version: resources.DashboardResource.Version,
					Kind:    resources.DashboardResource.Resource,
				}, &metav1.PartialObjectMetadata{})

				fakeDynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(scheme, map[schema.GroupVersionResource]string{
					resources.DashboardResource: listGVK.Kind,
				})

				fakeDynamicClient.PrependReactor("delete", "dashboards", func(action k8testing.Action) (bool, runtime.Object, error) {
					return true, nil, fmt.Errorf("delete failed")
				})

				clients.On("ForResource", mock.Anything, schema.GroupVersionResource{
					Group:    "dashboards",
					Resource: "dashboards",
				}).Return(fakeDynamicClient.Resource(resources.DashboardResource), schema.GroupVersionKind{
					Kind:    "Dashboard",
					Group:   "dashboards",
					Version: "v1",
				}, nil)

				progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
					return result.Action() == repository.FileActionDeleted &&
						result.Path() == "dashboards/test.json" &&
						result.Name() == "test-dashboard" &&
						result.Kind() == "Dashboard" &&
						result.Group() == "dashboards" &&
						result.Error() != nil &&
						result.Error().Error() == "deleting resource dashboards/Dashboard test-dashboard: delete failed"
				})).Return()
			},
		},
		{
			name:        "without existing for delete",
			description: "Should record an error when deleting a file",
			changes: []ResourceFileChange{
				{
					Action:   repository.FileActionDeleted,
					Path:     "dashboards/test.json",
					Existing: nil,
				},
			},
			setupMocks: func(repo *repository.MockRepository, repoResources *resources.MockRepositoryResources, clients *resources.MockResourceClients, progress *jobs.MockJobProgressRecorder, compareFn *MockCompareFn) {
				progress.On("TooManyErrors").Return(nil)
				progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
					return result.Action() == repository.FileActionDeleted &&
						result.Path() == "dashboards/test.json" &&
						result.Error() != nil &&
						result.Error().Error() == "processing deletion for file dashboards/test.json: missing existing reference"
				})).Return()
			},
		},
		{
			name:        "without existing name for delete",
			description: "Should record an error when deleting a file",
			changes: []ResourceFileChange{
				{
					Action:   repository.FileActionDeleted,
					Path:     "dashboards/test.json",
					Existing: &provisioning.ResourceListItem{},
				},
			},
			setupMocks: func(repo *repository.MockRepository, repoResources *resources.MockRepositoryResources, clients *resources.MockResourceClients, progress *jobs.MockJobProgressRecorder, compareFn *MockCompareFn) {
				progress.On("TooManyErrors").Return(nil)
				progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
					return result.Action() == repository.FileActionDeleted &&
						result.Path() == "dashboards/test.json" &&
						result.Error() != nil &&
						result.Error().Error() == "processing deletion for file dashboards/test.json: missing existing reference"
				})).Return()
			},
		},
		{
			name:        "error finding client for delete",
			description: "Should record an error when deleting a file",
			changes: []ResourceFileChange{
				{
					Action: repository.FileActionDeleted,
					Path:   "dashboards/test.json",
					Existing: &provisioning.ResourceListItem{
						Name:     "test-dashboard",
						Group:    "dashboards",
						Resource: "dashboards",
					},
				},
			},
			setupMocks: func(repo *repository.MockRepository, repoResources *resources.MockRepositoryResources, clients *resources.MockResourceClients, progress *jobs.MockJobProgressRecorder, compareFn *MockCompareFn) {
				progress.On("TooManyErrors").Return(nil)

				clients.On("ForResource", mock.Anything, schema.GroupVersionResource{
					Group:    "dashboards",
					Resource: "dashboards",
				}).Return(nil, schema.GroupVersionKind{}, errors.New("didn't work"))

				progress.On("Record", mock.Anything, matchesResult(jobs.NewGroupKindResult(
					"test-dashboard",
					"dashboards",
					"dashboards", // could not find a real kind
				).WithPath("dashboards/test.json").
					WithAction(repository.FileActionDeleted).
					WithError(fmt.Errorf("get client for deleted object: %w", errors.New("didn't work"))).
					Build())).Return()
			},
		},
		{
			name:        "successful apply with folder deletion",
			description: "Should successfully apply changes when deleting an existing folder",
			changes: []ResourceFileChange{
				{
					Action: repository.FileActionDeleted,
					Path:   "to-be-deleted/",
					Existing: &provisioning.ResourceListItem{
						Name:     "test-folder",
						Resource: "Folder",
						Group:    "folders",
					},
				},
			},
			setupMocks: func(repo *repository.MockRepository, repoResources *resources.MockRepositoryResources, clients *resources.MockResourceClients, progress *jobs.MockJobProgressRecorder, compareFn *MockCompareFn) {
				progress.On("TooManyErrors").Return(nil)
				progress.On("HasDirPathFailedDeletion", "to-be-deleted/").Return(false)

				scheme := runtime.NewScheme()
				require.NoError(t, metav1.AddMetaToScheme(scheme))
				listGVK := schema.GroupVersionKind{
					Group:   resources.FolderResource.Group,
					Version: resources.FolderResource.Version,
					Kind:    "FolderList",
				}

				scheme.AddKnownTypeWithName(listGVK, &metav1.PartialObjectMetadataList{})
				scheme.AddKnownTypeWithName(schema.GroupVersionKind{
					Group:   resources.FolderResource.Group,
					Version: resources.FolderResource.Version,
					Kind:    resources.FolderResource.Resource,
				}, &metav1.PartialObjectMetadata{})

				fakeDynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(scheme, map[schema.GroupVersionResource]string{
					resources.FolderResource: listGVK.Kind,
				})

				fakeDynamicClient.PrependReactor("delete", "folders", func(action k8testing.Action) (bool, runtime.Object, error) {
					return true, nil, nil
				})

				clients.On("ForResource", mock.Anything, schema.GroupVersionResource{
					Group:    "folders",
					Resource: "Folder",
				}).Return(fakeDynamicClient.Resource(resources.FolderResource), schema.GroupVersionKind{
					Kind:    "Folder",
					Group:   "folders",
					Version: "v1",
				}, nil)

				repoResources.On("RemoveFolderFromTree", "test-folder").Return()

				progress.On("Record", mock.Anything, matchesResult(jobs.NewGroupKindResult(
					"test-folder",
					"folders",
					"Folder",
				).WithPath("to-be-deleted/").
					WithAction(repository.FileActionDeleted).
					Build())).Return()
			},
		},
		{
			name:        "failed to apply with folder deletion",
			description: "Should record an error when deleting a folder",
			changes: []ResourceFileChange{
				{
					Action: repository.FileActionDeleted,
					Path:   "to-be-deleted/",
					Existing: &provisioning.ResourceListItem{
						Name:     "test-folder",
						Resource: "Folder",
						Group:    "folders",
					},
				},
			},
			setupMocks: func(repo *repository.MockRepository, repoResources *resources.MockRepositoryResources, clients *resources.MockResourceClients, progress *jobs.MockJobProgressRecorder, compareFn *MockCompareFn) {
				progress.On("TooManyErrors").Return(nil)
				progress.On("HasDirPathFailedDeletion", "to-be-deleted/").Return(false)

				scheme := runtime.NewScheme()
				require.NoError(t, metav1.AddMetaToScheme(scheme))
				listGVK := schema.GroupVersionKind{
					Group:   resources.FolderResource.Group,
					Version: resources.FolderResource.Version,
					Kind:    "FolderList",
				}

				scheme.AddKnownTypeWithName(listGVK, &metav1.PartialObjectMetadataList{})
				scheme.AddKnownTypeWithName(schema.GroupVersionKind{
					Group:   resources.FolderResource.Group,
					Version: resources.FolderResource.Version,
					Kind:    resources.FolderResource.Resource,
				}, &metav1.PartialObjectMetadata{})

				fakeDynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(scheme, map[schema.GroupVersionResource]string{
					resources.FolderResource: listGVK.Kind,
				})

				fakeDynamicClient.PrependReactor("delete", "folders", func(action k8testing.Action) (bool, runtime.Object, error) {
					return true, nil, fmt.Errorf("delete failed")
				})

				clients.On("ForResource", mock.Anything, schema.GroupVersionResource{
					Group:    "folders",
					Resource: "Folder",
				}).Return(fakeDynamicClient.Resource(resources.FolderResource), schema.GroupVersionKind{
					Kind:    "Folder",
					Group:   "folders",
					Version: "v1",
				}, nil)

				progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
					return result.Action() == repository.FileActionDeleted &&
						result.Path() == "to-be-deleted/" &&
						result.Name() == "test-folder" &&
						result.Kind() == "Folder" &&
						result.Group() == "folders" &&
						result.Error() != nil &&
						result.Error().Error() == "deleting resource folders/Folder test-folder: delete failed"
				})).Return()
			},
			verifyMocks: func(t *testing.T, repoResources *resources.MockRepositoryResources) {
				repoResources.AssertNotCalled(t, "RemoveFolderFromTree", "test-folder")
			},
		},
		{
			name:            "operation timeout after 15 seconds",
			description:     "Should record timeout error when operation takes longer than 15 seconds",
			resourceTimeout: 15 * time.Second,
			changes: []ResourceFileChange{
				{
					Action: repository.FileActionCreated,
					Path:   "dashboards/slow.json",
				},
			},
			setupMocks: func(repo *repository.MockRepository, repoResources *resources.MockRepositoryResources, clients *resources.MockResourceClients, progress *jobs.MockJobProgressRecorder, compareFn *MockCompareFn) {
				progress.On("TooManyErrors").Return(nil)
				progress.On("HasDirPathFailedCreation", "dashboards/slow.json").Return(false)

				repoResources.On("WriteResourceFromFile", mock.Anything, "dashboards/slow.json", "current-ref").
					Return(func(ctx context.Context, _, _ string, _ ...resources.WriteResourceOption) (string, schema.GroupVersionKind, int, error) {
						<-ctx.Done()
						return "", schema.GroupVersionKind{}, 0, ctx.Err()
					})

				// applyChange records the error from WriteResourceFromFile
				progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
					return result.Action() == repository.FileActionCreated &&
						result.Path() == "dashboards/slow.json" &&
						result.Error() != nil &&
						result.Error().Error() == "writing resource from file dashboards/slow.json: context deadline exceeded"
				})).Return().Once()
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				repo := repository.NewMockRepository(t)
				repoResources := resources.NewMockRepositoryResources(t)
				clients := resources.NewMockResourceClients(t)
				progress := jobs.NewMockJobProgressRecorder(t)
				compareFn := NewMockCompareFn(t)

				tt.setupMocks(repo, repoResources, clients, progress, compareFn)
				compareFn.On("Execute", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(tt.changes, nil, nil, nil)
				repo.On("Config").Return(&provisioning.Repository{
					ObjectMeta: metav1.ObjectMeta{
						Name: "test-repo",
					},
					Spec: provisioning.RepositorySpec{
						Title: "Test Repo",
					},
				})

				progress.On("SetTotal", mock.Anything, len(tt.changes)).Return()
				err := FullSync(t.Context(), repo, compareFn.Execute, clients, "current-ref", repoResources, progress, tracing.NewNoopTracerService(), 10, jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry()), quotas.NewInMemoryQuotaTracker(0, 0), tt.resourceTimeout)
				if tt.expectedError != "" {
					require.EqualError(t, err, tt.expectedError, tt.description)
				} else {
					require.NoError(t, err, tt.description)
				}
				if tt.verifyMocks != nil {
					tt.verifyMocks(t, repoResources)
				}
			})
		})
	}
}

// unsupportedFiles are files whose path cannot be synced, as Compare returns them.
func unsupportedFiles(n int) []ResourceFileChange {
	changes := createdChanges(n)
	for i := range changes {
		changes[i].Action = repository.FileActionIgnored
		changes[i].Warning = &resources.UnsupportedPathError{Path: changes[i].Path, Err: resources.ErrUnsupportedFileExtension}
	}
	return changes
}

// atQuota is a repository whose quota is exceeded with room for 1 more resource.
func atQuota() *provisioning.Repository {
	return &provisioning.Repository{
		Status: provisioning.RepositoryStatus{
			Conditions: []metav1.Condition{
				{Type: provisioning.ConditionTypeResourceQuota, Status: metav1.ConditionFalse, Reason: provisioning.ReasonQuotaExceeded},
			},
			Quota: provisioning.QuotaStatus{MaxResourcesPerRepository: 100},
			Stats: []provisioning.ResourceCount{{Group: "dashboard.grafana.app", Resource: "dashboards", Count: 99}},
		},
	}
}

func createdChanges(n int) []ResourceFileChange {
	changes := make([]ResourceFileChange, n)
	for i := range changes {
		changes[i] = ResourceFileChange{
			Path:   fmt.Sprintf("file-%d.json", i),
			Action: repository.FileActionCreated,
		}
	}
	return changes
}

func deletedChanges(n int) []ResourceFileChange {
	changes := make([]ResourceFileChange, n)
	for i := range changes {
		changes[i] = ResourceFileChange{
			Path:   fmt.Sprintf("file-%d.json", i),
			Action: repository.FileActionDeleted,
		}
	}
	return changes
}

func TestCheckQuotaBeforeSync(t *testing.T) {
	tracer := tracing.NewNoopTracerService()

	tests := []struct {
		name      string
		changes   []ResourceFileChange
		config    *provisioning.Repository
		expectErr bool
	}{
		{
			name:    "no resource quota condition - proceeds",
			changes: createdChanges(10),
			config: &provisioning.Repository{
				Status: provisioning.RepositoryStatus{
					Conditions: []metav1.Condition{},
				},
			},
			expectErr: false,
		},
		{
			name:    "resource quota condition with status True - proceeds",
			changes: createdChanges(10),
			config: &provisioning.Repository{
				Status: provisioning.RepositoryStatus{
					Conditions: []metav1.Condition{
						{
							Type:   provisioning.ConditionTypeResourceQuota,
							Status: metav1.ConditionTrue,
							Reason: "WithinLimit",
						},
					},
				},
			},
			expectErr: false,
		},
		{
			name:    "resource quota exceeded but quota limit is zero (unlimited) - proceeds",
			changes: createdChanges(10),
			config: &provisioning.Repository{
				Status: provisioning.RepositoryStatus{
					Conditions: []metav1.Condition{
						{
							Type:   provisioning.ConditionTypeResourceQuota,
							Status: metav1.ConditionFalse,
							Reason: provisioning.ReasonQuotaExceeded,
						},
					},
					Quota: provisioning.QuotaStatus{
						MaxResourcesPerRepository: 0,
					},
				},
			},
			expectErr: false,
		},
		{
			name:    "final count within quota - proceeds",
			changes: createdChanges(5),
			config: &provisioning.Repository{
				Status: provisioning.RepositoryStatus{
					Conditions: []metav1.Condition{
						{
							Type:   provisioning.ConditionTypeResourceQuota,
							Status: metav1.ConditionFalse,
							Reason: provisioning.ReasonQuotaExceeded,
						},
					},
					Quota: provisioning.QuotaStatus{
						MaxResourcesPerRepository: 100,
					},
					Stats: []provisioning.ResourceCount{
						{Group: "dashboard.grafana.app", Resource: "dashboards", Count: 50},
						{Group: "alerting.grafana.app", Resource: "rules", Count: 40},
					},
				},
			},
			expectErr: false,
		},
		{
			name:    "final count exactly at quota limit - proceeds",
			changes: createdChanges(10),
			config: &provisioning.Repository{
				Status: provisioning.RepositoryStatus{
					Conditions: []metav1.Condition{
						{
							Type:   provisioning.ConditionTypeResourceQuota,
							Status: metav1.ConditionFalse,
							Reason: provisioning.ReasonQuotaExceeded,
						},
					},
					Quota: provisioning.QuotaStatus{
						MaxResourcesPerRepository: 100,
					},
					Stats: []provisioning.ResourceCount{
						{Group: "dashboard.grafana.app", Resource: "dashboards", Count: 90},
					},
				},
			},
			expectErr: false,
		},
		{
			name:    "final count exceeds quota - returns QuotaExceededError",
			changes: createdChanges(20),
			config: &provisioning.Repository{
				Status: provisioning.RepositoryStatus{
					Conditions: []metav1.Condition{
						{
							Type:   provisioning.ConditionTypeResourceQuota,
							Status: metav1.ConditionFalse,
							Reason: provisioning.ReasonQuotaExceeded,
						},
					},
					Quota: provisioning.QuotaStatus{
						MaxResourcesPerRepository: 100,
					},
					Stats: []provisioning.ResourceCount{
						{Group: "dashboard.grafana.app", Resource: "dashboards", Count: 90},
					},
				},
			},
			expectErr: true,
		},
		{
			name:    "negative net change brings count below quota - proceeds",
			changes: deletedChanges(10),
			config: &provisioning.Repository{
				Status: provisioning.RepositoryStatus{
					Conditions: []metav1.Condition{
						{
							Type:   provisioning.ConditionTypeResourceQuota,
							Status: metav1.ConditionFalse,
							Reason: provisioning.ReasonQuotaExceeded,
						},
					},
					Quota: provisioning.QuotaStatus{
						MaxResourcesPerRepository: 100,
					},
					Stats: []provisioning.ResourceCount{
						{Group: "dashboard.grafana.app", Resource: "dashboards", Count: 110},
					},
				},
			},
			expectErr: false,
		},
		{
			name:    "delete-only pull still over quota - proceeds since all changes are deletions",
			changes: deletedChanges(5),
			config: &provisioning.Repository{
				Status: provisioning.RepositoryStatus{
					Conditions: []metav1.Condition{
						{
							Type:   provisioning.ConditionTypeResourceQuota,
							Status: metav1.ConditionFalse,
							Reason: provisioning.ReasonQuotaExceeded,
						},
					},
					Quota: provisioning.QuotaStatus{
						MaxResourcesPerRepository: 100,
					},
					Stats: []provisioning.ResourceCount{
						{Group: "dashboard.grafana.app", Resource: "dashboards", Count: 120},
					},
				},
			},
			expectErr: false,
		},
		{
			name:    "mixed deletions and creations with net negative changes - blocked",
			changes: append(deletedChanges(10), createdChanges(3)...),
			config: &provisioning.Repository{
				Status: provisioning.RepositoryStatus{
					Conditions: []metav1.Condition{
						{
							Type:   provisioning.ConditionTypeResourceQuota,
							Status: metav1.ConditionFalse,
							Reason: provisioning.ReasonQuotaExceeded,
						},
					},
					Quota: provisioning.QuotaStatus{
						MaxResourcesPerRepository: 100,
					},
					Stats: []provisioning.ResourceCount{
						{Group: "dashboard.grafana.app", Resource: "dashboards", Count: 110},
					},
				},
			},
			expectErr: true,
		},
		{
			name:    "multiple resource types - counts summed exceeds quota",
			changes: createdChanges(5),
			config: &provisioning.Repository{
				Status: provisioning.RepositoryStatus{
					Conditions: []metav1.Condition{
						{
							Type:   provisioning.ConditionTypeResourceQuota,
							Status: metav1.ConditionFalse,
							Reason: provisioning.ReasonQuotaExceeded,
						},
					},
					Quota: provisioning.QuotaStatus{
						MaxResourcesPerRepository: 100,
					},
					Stats: []provisioning.ResourceCount{
						{Group: "dashboard.grafana.app", Resource: "dashboards", Count: 40},
						{Group: "folder.grafana.app", Resource: "folders", Count: 56},
					},
				},
			},
			expectErr: true,
		},
		{
			name:    "files that cannot be synced are not counted against the quota",
			changes: unsupportedFiles(5),
			config:  atQuota(),
		},
		{
			name:      "the same files, if they could be synced, would exceed it",
			changes:   createdChanges(5),
			config:    atQuota(),
			expectErr: true,
		},
		{
			name:    "condition reason is not QuotaExceeded - proceeds",
			changes: createdChanges(1000),
			config: &provisioning.Repository{
				Status: provisioning.RepositoryStatus{
					Conditions: []metav1.Condition{
						{
							Type:   provisioning.ConditionTypeResourceQuota,
							Status: metav1.ConditionFalse,
							Reason: "SomeOtherReason",
						},
					},
				},
			},
			expectErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := repository.NewMockConfigRepository(t)
			repo.EXPECT().Config().Return(tt.config)

			err := checkQuotaBeforeSync(t.Context(), repo, tt.changes, tracer)
			if tt.expectErr {
				var quotaErr *quotas.QuotaExceededError
				require.ErrorAs(t, err, &quotaErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestFullSync_QuotaTrackerSkipsCreationsAtLimit(t *testing.T) {
	repo := repository.NewMockRepository(t)
	repoResources := resources.NewMockRepositoryResources(t)
	clients := resources.NewMockResourceClients(t)
	progress := jobs.NewMockJobProgressRecorder(t)
	compareFn := NewMockCompareFn(t)

	repo.On("Config").Return(&provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{Name: "test-repo"},
		Spec:       provisioning.RepositorySpec{Title: "Test Repo"},
	})

	changes := []ResourceFileChange{
		{Action: repository.FileActionCreated, Path: "dashboards/a.json"},
		{Action: repository.FileActionCreated, Path: "dashboards/b.json"},
		{Action: repository.FileActionCreated, Path: "dashboards/c.json"},
	}

	compareFn.On("Execute", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(changes, nil, nil, nil)
	progress.On("SetTotal", mock.Anything, 3).Return()
	progress.On("TooManyErrors").Return(nil)

	// First file: allowed, write succeeds
	progress.On("HasDirPathFailedCreation", "dashboards/a.json").Return(false)
	repoResources.On("WriteResourceFromFile", mock.Anything, "dashboards/a.json", "ref").
		Return("dash-a", schema.GroupVersionKind{Kind: "Dashboard", Group: "dashboards"}, 0, nil)
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Path() == "dashboards/a.json" && r.Action() == repository.FileActionCreated && r.Error() == nil
	})).Return().Once()

	// Second and third files: quota exceeded, skipped
	progress.On("HasDirPathFailedCreation", "dashboards/b.json").Return(false).Maybe()
	progress.On("HasDirPathFailedCreation", "dashboards/c.json").Return(false).Maybe()
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return (r.Path() == "dashboards/b.json" || r.Path() == "dashboards/c.json") &&
			r.Warning() != nil && r.Error() == nil
	})).Return().Maybe()

	// Tracker: 9 out of 10, so only 1 creation allowed
	tracker := quotas.NewInMemoryQuotaTracker(9, 10)

	err := FullSync(t.Context(), repo, compareFn.Execute, clients, "ref", repoResources, progress, tracing.NewNoopTracerService(), 1, jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry()), tracker, 0)
	require.NoError(t, err)

	// WriteResourceFromFile should have been called only once (for "a.json")
	repoResources.AssertNumberOfCalls(t, "WriteResourceFromFile", 1)
}

func TestFullSync_QuotaTrackerAllowsUpdatesRegardlessOfQuota(t *testing.T) {
	repo := repository.NewMockRepository(t)
	repoResources := resources.NewMockRepositoryResources(t)
	clients := resources.NewMockResourceClients(t)
	progress := jobs.NewMockJobProgressRecorder(t)
	compareFn := NewMockCompareFn(t)

	repo.On("Config").Return(&provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{Name: "test-repo"},
		Spec:       provisioning.RepositorySpec{Title: "Test Repo"},
	})

	changes := []ResourceFileChange{
		{Action: repository.FileActionUpdated, Path: "dashboards/existing.json"},
	}

	compareFn.On("Execute", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(changes, nil, nil, nil)
	progress.On("SetTotal", mock.Anything, 1).Return()
	progress.On("TooManyErrors").Return(nil)
	progress.On("HasDirPathFailedCreation", "dashboards/existing.json").Return(false)

	repoResources.On("WriteResourceFromFile", mock.Anything, "dashboards/existing.json", "ref").
		Return("dash-existing", schema.GroupVersionKind{Kind: "Dashboard", Group: "dashboards"}, 0, nil)
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Path() == "dashboards/existing.json" && r.Action() == repository.FileActionUpdated && r.Error() == nil
	})).Return()

	// Tracker already at limit — but updates should still proceed
	tracker := quotas.NewInMemoryQuotaTracker(10, 10)

	err := FullSync(t.Context(), repo, compareFn.Execute, clients, "ref", repoResources, progress, tracing.NewNoopTracerService(), 1, jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry()), tracker, 0)
	require.NoError(t, err)

	repoResources.AssertCalled(t, "WriteResourceFromFile", mock.Anything, "dashboards/existing.json", "ref")
}

func TestFullSync_MissingFolderMetadata(t *testing.T) {
	repo := repository.NewMockRepository(t)
	repoResources := resources.NewMockRepositoryResources(t)
	clients := resources.NewMockResourceClients(t)
	progress := jobs.NewMockJobProgressRecorder(t)
	compareFn := NewMockCompareFn(t)

	repo.On("Config").Return(&provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{Name: "test-repo"},
	})

	// A real change so FullSync doesn't exit early, with a folder that has a matching change
	changes := []ResourceFileChange{
		{Action: repository.FileActionCreated, Path: "myfolder/"},
		{Action: repository.FileActionCreated, Path: "myfolder/dashboard.json"},
	}
	// Compare returns the missing folder metadata list directly
	compareFn.On("Execute", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(changes, []string{"myfolder/"}, nil, nil)

	// Expect a warning record for the missing folder metadata with action derived from changes
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Path() == "myfolder/" &&
			r.Action() == repository.FileActionCreated &&
			r.Warning() != nil
	})).Return()

	progress.On("SetTotal", mock.Anything, 2).Return()
	progress.On("TooManyErrors").Return(nil)
	progress.On("HasDirPathFailedCreation", mock.Anything).Return(false)

	repoResources.On("EnsureFolderPathExist", mock.Anything, "myfolder/", "ref").
		Return("myfolder-uid", nil)
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Path() == "myfolder/" && r.Warning() == nil
	})).Return()

	repoResources.On("WriteResourceFromFile", mock.Anything, "myfolder/dashboard.json", "ref").
		Return("dash1", schema.GroupVersionKind{Kind: "Dashboard"}, 0, nil)
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Path() == "myfolder/dashboard.json"
	})).Return()

	err := FullSync(t.Context(), repo, compareFn.Execute, clients, "ref", repoResources, progress, tracing.NewNoopTracerService(), 1, jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry()), quotas.NewInMemoryQuotaTracker(0, 0), 0)
	require.NoError(t, err)
}

func TestFullSync_InvalidFolderMetadataWarning(t *testing.T) {
	repo := repository.NewMockRepository(t)
	repoResources := resources.NewMockRepositoryResources(t)
	clients := resources.NewMockResourceClients(t)
	progress := jobs.NewMockJobProgressRecorder(t)
	compareFn := NewMockCompareFn(t)

	repo.On("Config").Return(&provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{Name: "test-repo"},
	})

	invalidWarning := resources.NewInvalidFolderMetadata("myfolder/", errors.New("missing metadata.name"))
	compareFn.On("Execute", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return([]ResourceFileChange{}, nil, []*resources.InvalidFolderMetadata{invalidWarning}, nil)

	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Path() == "myfolder/" &&
			r.Action() == repository.FileActionIgnored &&
			r.Warning() != nil &&
			errors.Is(r.Warning(), resources.ErrInvalidFolderMetadata)
	})).Return()
	progress.On("SetFinalMessage", mock.Anything, "no changes to sync").Return()

	err := FullSync(t.Context(), repo, compareFn.Execute, clients, "ref", repoResources, progress, tracing.NewNoopTracerService(), 1, jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry()), quotas.NewInMemoryQuotaTracker(0, 0), 0)
	require.NoError(t, err)
}

func TestFullSync_InvalidFolderMetadataWarning_ActionAware(t *testing.T) {
	tests := []struct {
		name         string
		action       repository.FileAction
		resultAction repository.FileAction
	}{
		{
			name:         "created folder metadata keeps created action",
			action:       repository.FileActionCreated,
			resultAction: repository.FileActionCreated,
		},
		{
			name:         "updated folder metadata keeps updated action",
			action:       repository.FileActionUpdated,
			resultAction: repository.FileActionUpdated,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := repository.NewMockRepository(t)
			repoResources := resources.NewMockRepositoryResources(t)
			clients := resources.NewMockResourceClients(t)
			progress := jobs.NewMockJobProgressRecorder(t)
			compareFn := NewMockCompareFn(t)

			repo.On("Config").Return(&provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{Name: "test-repo"},
			})

			invalidWarning := resources.NewInvalidFolderMetadata("myfolder/", errors.New("missing metadata.name")).WithAction(tt.action)
			compareFn.On("Execute", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
				Return([]ResourceFileChange{}, nil, []*resources.InvalidFolderMetadata{invalidWarning}, nil)

			progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
				return r.Path() == "myfolder/" &&
					r.Action() == tt.resultAction &&
					r.Warning() != nil &&
					errors.Is(r.Warning(), resources.ErrInvalidFolderMetadata)
			})).Return()
			progress.On("SetFinalMessage", mock.Anything, "no changes to sync").Return()

			err := FullSync(t.Context(), repo, compareFn.Execute, clients, "ref", repoResources, progress, tracing.NewNoopTracerService(), 1, jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry()), quotas.NewInMemoryQuotaTracker(0, 0), 0)
			require.NoError(t, err)
		})
	}
}

func TestFullSync_DeletedFolderMetadataWithUnchangedFallbackUID(t *testing.T) {
	fallbackUID := resources.ParseFolder("team/", "test-repo").ID
	teamFolder := provisioning.ResourceListItem{
		Path: "team/", Hash: "old-meta-hash", Name: fallbackUID,
		Group: resources.FolderResource.Group, Resource: resources.FolderResource.Resource,
	}

	tests := []struct {
		name   string
		source []repository.FileTreeEntry
		target []provisioning.ResourceListItem
	}{
		{
			name: "empty folder kept by .keep",
			source: []repository.FileTreeEntry{
				{Path: "team", Blob: false},
				{Path: "team/.keep", Hash: "keep-hash", Blob: true},
			},
			target: []provisioning.ResourceListItem{teamFolder},
		},
		{
			name: "folder with dashboard and child folder",
			source: []repository.FileTreeEntry{
				{Path: "team", Blob: false},
				{Path: "team/dashboard.json", Hash: "dash-hash", Blob: true},
				{Path: "team/child", Blob: false},
				{Path: "team/child/_folder.json", Hash: "child-meta-hash", Blob: true},
			},
			target: []provisioning.ResourceListItem{
				teamFolder,
				{
					Path: "team/dashboard.json", Hash: "dash-hash", Name: "dash-1", Folder: fallbackUID,
					Group: "dashboard.grafana.app", Resource: "dashboards",
				},
				{
					Path: "team/child/", Hash: "child-meta-hash", Name: "child-uid", Folder: fallbackUID,
					Group: resources.FolderResource.Group, Resource: resources.FolderResource.Resource,
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := repository.NewMockRepository(t)
			repoResources := resources.NewMockRepositoryResources(t)
			clients := resources.NewMockResourceClients(t)
			progress := jobs.NewMockJobProgressRecorder(t)
			// No expectations: the folder is not renamed, so no quota is lifted for it.
			quotaTracker := quotas.NewMockQuotaTracker(t)

			repo.On("Config").Return(&provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{Name: "test-repo"},
			})
			// No Read expectation: the folder has no _folder.json left to read.
			repo.On("ReadTree", mock.Anything, "ref").Return(tt.source, nil)
			repoResources.On("List", mock.Anything).Return(&provisioning.ResourceList{Items: tt.target}, nil)
			repoResources.On("SetTree", mock.Anything).Return().Once()

			progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
				return r.Path() == "team/" &&
					r.Action() == repository.FileActionUpdated &&
					r.Warning() != nil
			})).Return().Once()

			progress.On("SetTotal", mock.Anything, 1).Return()
			progress.On("TooManyErrors").Return(nil)
			progress.On("HasDirPathFailedCreation", "team/").Return(false)

			// The single variadic option must be WithForceWalk, the only option a
			// same-path folder update receives. mock.Anything also matches a
			// missing argument, so the argument count is checked explicitly.
			repoResources.On("EnsureFolderPathExist", mock.Anything, "team/", "ref", mock.Anything).
				Run(func(args mock.Arguments) { require.Len(t, args, 4) }).
				Return(fallbackUID, nil).Once()
			progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
				return r.Path() == "team/" &&
					r.Action() == repository.FileActionUpdated &&
					r.Name() == fallbackUID &&
					r.Warning() == nil &&
					r.Error() == nil
			})).Return().Once()

			err := FullSync(t.Context(), repo, Compare, clients, "ref", repoResources, progress, tracing.NewNoopTracerService(), 1, jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry()), quotaTracker, 0)
			require.NoError(t, err)
			repoResources.AssertNotCalled(t, "RemoveFolder", mock.Anything, mock.Anything)
		})
	}
}

func TestApplyChanges_DefersOldFolderDeletion(t *testing.T) {
	// Verify that old folder UIDs are deleted AFTER folder creations and file creations.
	// The ordering must be: folder phase -> file phase -> old folder deletion.
	repoResources := resources.NewMockRepositoryResources(t)
	clients := resources.NewMockResourceClients(t)
	progress := jobs.NewMockJobProgressRecorder(t)
	tracer := tracing.NewNoopTracerService()
	metrics := jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry())

	// Track call ordering. With maxSyncWorkers=1 all phases are sequential,
	// so no mutex is needed.
	var callOrder []string
	recordCall := func(name string) {
		callOrder = append(callOrder, name)
	}

	changes := []ResourceFileChange{
		{
			// Folder creation with OldFolderUID — triggers deferred deletion
			Action:        repository.FileActionUpdated,
			Path:          "myfolder/",
			FolderRenamed: true,
			Existing:      &provisioning.ResourceListItem{Name: "old-uid-123"},
		},
		{
			// A file creation that needs to happen before old folder cleanup
			Action: repository.FileActionCreated,
			Path:   "myfolder/dashboard.json",
		},
	}

	progress.On("SetTotal", mock.Anything, 2).Return()
	progress.On("TooManyErrors").Return(nil)
	progress.On("HasDirPathFailedCreation", mock.Anything).Return(false)
	progress.On("HasDirPathFailedDeletion", mock.Anything).Return(false)
	progress.On("HasChildPathFailedCreation", mock.Anything).Return(false)
	progress.On("HasChildPathFailedUpdate", mock.Anything).Return(false)

	// Folder phase: updated folder passes ForceWalk + relocating UID via variadic opts
	repoResources.On("EnsureFolderPathExist", mock.Anything, "myfolder/", "test-ref", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		recordCall("EnsureFolderPathExist")
	}).Return("new-uid-456", nil)

	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Path() == "myfolder/" && r.Action() == repository.FileActionUpdated
	})).Return()

	// File phase: dashboard creation
	repoResources.On("WriteResourceFromFile", mock.Anything, "myfolder/dashboard.json", "test-ref").Run(func(args mock.Arguments) {
		recordCall("WriteResourceFromFile")
	}).Return("dash-1", schema.GroupVersionKind{Kind: "Dashboard", Group: "dashboards"}, 0, nil)

	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Path() == "myfolder/dashboard.json"
	})).Return()

	// Old folder deletion phase
	repoResources.On("RemoveFolder", mock.Anything, "old-uid-123").Run(func(args mock.Arguments) {
		recordCall("RemoveFolder")
	}).Return(nil)

	// Successful old folder deletion also records progress
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Path() == "myfolder/" &&
			r.Action() == repository.FileActionDeleted &&
			r.Name() == "old-uid-123" &&
			r.Error() == nil
	})).Return()

	err := applyChanges(
		t.Context(), changes, clients, "test-ref", repoResources, progress, tracer, 1, metrics,
		quotas.NewInMemoryQuotaTracker(0, 0),
		0,
	)
	require.NoError(t, err)

	// Verify ordering: folder phase -> file phase -> old folder deletion
	require.Equal(t, []string{
		"EnsureFolderPathExist", // folder phase: create/update folder (with relocating UID)
		"WriteResourceFromFile", // file phase: create dashboard
		"RemoveFolder",          // deferred: delete old folder after re-parenting
	}, callOrder)
}

func TestApplyChanges_DefersOrphanFolderDeletion(t *testing.T) {
	repoResources := resources.NewMockRepositoryResources(t)
	clients := resources.NewMockResourceClients(t)
	progress := jobs.NewMockJobProgressRecorder(t)
	tracer := tracing.NewNoopTracerService()
	metrics := jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry())

	var callOrder []string
	recordCall := func(name string) {
		callOrder = append(callOrder, name)
	}

	changes := []ResourceFileChange{
		{
			Action:        repository.FileActionDeleted,
			Path:          "myfolder/",
			Existing:      &provisioning.ResourceListItem{Name: "orphan-uid"},
			OrphanCleanup: true,
		},
		{
			Action: repository.FileActionUpdated,
			Path:   "myfolder/dashboard.json",
			Existing: &provisioning.ResourceListItem{
				Name:     "dash-uid",
				Group:    "dashboard.grafana.app",
				Resource: "dashboards",
			},
		},
	}

	progress.On("SetTotal", mock.Anything, 2).Return()
	progress.On("TooManyErrors").Return(nil)
	progress.On("HasDirPathFailedCreation", mock.Anything).Return(false)
	progress.On("HasDirPathFailedDeletion", mock.Anything).Return(false)
	progress.On("HasChildPathFailedCreation", mock.Anything).Return(false)
	progress.On("HasChildPathFailedUpdate", mock.Anything).Return(false)

	repoResources.On("ReplaceResourceFromFile", mock.Anything, "myfolder/dashboard.json", "test-ref", "dash-uid", schema.GroupVersionResource{
		Group:    "dashboard.grafana.app",
		Resource: "dashboards",
	}).Run(func(args mock.Arguments) {
		recordCall("ReplaceResourceFromFile")
	}).Return("dash-uid", schema.GroupVersionKind{Group: "dashboard.grafana.app", Kind: "Dashboard"}, 0, nil)

	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Path() == "myfolder/dashboard.json" &&
			r.Action() == repository.FileActionUpdated &&
			r.Error() == nil
	})).Return()

	repoResources.On("RemoveFolder", mock.Anything, "orphan-uid").Run(func(args mock.Arguments) {
		recordCall("RemoveFolder")
	}).Return(nil)

	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Path() == "myfolder/" &&
			r.Action() == repository.FileActionDeleted &&
			r.Name() == "orphan-uid" &&
			r.Error() == nil
	})).Return()

	err := applyChanges(
		t.Context(), changes, clients, "test-ref", repoResources, progress, tracer, 1, metrics,
		quotas.NewInMemoryQuotaTracker(0, 0),
		0,
	)
	require.NoError(t, err)
	require.Equal(t, []string{
		"ReplaceResourceFromFile",
		"RemoveFolder",
	}, callOrder)
}

func TestApplyChanges_SkipsDeferredFolderDeletionPerGuardCondition(t *testing.T) {
	tests := []struct {
		name                       string
		hasDirPathFailedCreation   bool
		hasDirPathFailedDeletion   bool
		hasChildPathFailedCreation bool
		hasChildPathFailedUpdate   bool
	}{
		{
			name:                     "dir path failed creation",
			hasDirPathFailedCreation: true,
		},
		{
			name:                     "dir path failed deletion",
			hasDirPathFailedDeletion: true,
		},
		{
			name:                       "child path failed creation",
			hasChildPathFailedCreation: true,
		},
		{
			name:                     "child path failed update",
			hasChildPathFailedUpdate: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repoResources := resources.NewMockRepositoryResources(t)
			clients := resources.NewMockResourceClients(t)
			progress := jobs.NewMockJobProgressRecorder(t)
			tracer := tracing.NewNoopTracerService()
			metrics := jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry())

			changes := []ResourceFileChange{
				{
					Action:        repository.FileActionDeleted,
					Path:          "myfolder/",
					Existing:      &provisioning.ResourceListItem{Name: "orphan-uid"},
					OrphanCleanup: true,
				},
			}

			progress.On("SetTotal", mock.Anything, 1).Return()
			progress.On("TooManyErrors").Return(nil)
			progress.On("HasDirPathFailedCreation", "myfolder/").Return(tc.hasDirPathFailedCreation)
			progress.On("HasDirPathFailedDeletion", "myfolder/").Return(tc.hasDirPathFailedDeletion).Maybe()
			progress.On("HasChildPathFailedCreation", "myfolder/").Return(tc.hasChildPathFailedCreation).Maybe()
			progress.On("HasChildPathFailedUpdate", "myfolder/").Return(tc.hasChildPathFailedUpdate).Maybe()
			progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
				return r.Path() == "myfolder/" &&
					r.Action() == repository.FileActionIgnored &&
					r.Name() == "orphan-uid" &&
					r.Warning() != nil &&
					r.Warning().Error() == "folder was not deleted because dependent path changes failed"
			})).Return()

			err := applyChanges(
				t.Context(), changes, clients, "test-ref", repoResources, progress, tracer, 1, metrics,
				quotas.NewInMemoryQuotaTracker(0, 0),
				0,
			)
			require.NoError(t, err)
			repoResources.AssertNotCalled(t, "RemoveFolder", mock.Anything, "orphan-uid")
		})
	}
}

func TestApplyChanges_DefersBothRenamedAndOrphanFolderDeletion(t *testing.T) {
	repoResources := resources.NewMockRepositoryResources(t)
	clients := resources.NewMockResourceClients(t)
	progress := jobs.NewMockJobProgressRecorder(t)
	tracer := tracing.NewNoopTracerService()
	metrics := jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry())

	var callOrder []string
	recordCall := func(name string) {
		callOrder = append(callOrder, name)
	}

	changes := []ResourceFileChange{
		{
			Action:        repository.FileActionUpdated,
			Path:          "myfolder/",
			FolderRenamed: true,
			Existing:      &provisioning.ResourceListItem{Name: "old-uid"},
			Reason:        provisioning.ReasonFolderMetadataUpdated,
		},
		{
			Action:        repository.FileActionDeleted,
			Path:          "myfolder/",
			Existing:      &provisioning.ResourceListItem{Name: "orphan-uid"},
			OrphanCleanup: true,
			Reason:        provisioning.ReasonFolderMetadataUpdated,
		},
		{
			Action: repository.FileActionUpdated,
			Path:   "myfolder/dashboard.json",
			Existing: &provisioning.ResourceListItem{
				Name:     "dash-uid",
				Group:    "dashboard.grafana.app",
				Resource: "dashboards",
			},
		},
	}

	progress.On("SetTotal", mock.Anything, 3).Return()
	progress.On("TooManyErrors").Return(nil)
	progress.On("HasDirPathFailedCreation", mock.Anything).Return(false)
	progress.On("HasDirPathFailedDeletion", mock.Anything).Return(false)
	progress.On("HasChildPathFailedCreation", mock.Anything).Return(false)
	progress.On("HasChildPathFailedUpdate", mock.Anything).Return(false)

	repoResources.On("EnsureFolderPathExist", mock.Anything, "myfolder/", "test-ref", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		recordCall("EnsureFolderPathExist")
	}).Return("new-uid", nil)

	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Path() == "myfolder/" && r.Action() == repository.FileActionUpdated
	})).Return()

	repoResources.On("ReplaceResourceFromFile", mock.Anything, "myfolder/dashboard.json", "test-ref", "dash-uid", schema.GroupVersionResource{
		Group:    "dashboard.grafana.app",
		Resource: "dashboards",
	}).Run(func(args mock.Arguments) {
		recordCall("ReplaceResourceFromFile")
	}).Return("dash-uid", schema.GroupVersionKind{Group: "dashboard.grafana.app", Kind: "Dashboard"}, 0, nil)

	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Path() == "myfolder/dashboard.json"
	})).Return()

	repoResources.On("RemoveFolder", mock.Anything, mock.MatchedBy(func(uid string) bool {
		return uid == "old-uid" || uid == "orphan-uid"
	})).Run(func(args mock.Arguments) {
		recordCall("RemoveFolder:" + args.Get(1).(string))
	}).Return(nil)

	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Path() == "myfolder/" &&
			r.Action() == repository.FileActionDeleted &&
			r.Error() == nil
	})).Return()

	err := applyChanges(
		t.Context(), changes, clients, "test-ref", repoResources, progress, tracer, 1, metrics,
		quotas.NewInMemoryQuotaTracker(0, 0),
		0,
	)
	require.NoError(t, err)
	require.Equal(t, []string{
		"EnsureFolderPathExist",
		"ReplaceResourceFromFile",
		"RemoveFolder:old-uid",
		"RemoveFolder:orphan-uid",
	}, callOrder)
}

func TestApplyChanges_ExistingHashPassedToWrite(t *testing.T) {
	t.Run("existing hash from change.Existing is passed as WriteResourceOption", func(t *testing.T) {
		repoResources := resources.NewMockRepositoryResources(t)
		clients := resources.NewMockResourceClients(t)
		progress := jobs.NewMockJobProgressRecorder(t)
		tracer := tracing.NewNoopTracerService()
		metrics := jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry())

		changes := []ResourceFileChange{
			{
				Action: repository.FileActionUpdated,
				Path:   "myfolder/dashboard.json",
				Existing: &provisioning.ResourceListItem{
					Name:     "dash-uid",
					Group:    "dashboard.grafana.app",
					Resource: "dashboards",
					Hash:     "existing-hash",
				},
			},
		}

		progress.On("SetTotal", mock.Anything, 1).Return()
		progress.On("TooManyErrors").Return(nil)
		progress.On("HasDirPathFailedCreation", mock.Anything).Return(false)

		repoResources.On("ReplaceResourceFromFile",
			mock.Anything, "myfolder/dashboard.json", "test-ref", "dash-uid",
			schema.GroupVersionResource{Group: "dashboard.grafana.app", Resource: "dashboards"},
			mock.MatchedBy(func(opt resources.WriteResourceOption) bool { return opt != nil }),
		).Return("dash-uid", schema.GroupVersionKind{Group: "dashboard.grafana.app", Kind: "Dashboard"}, 0, nil)

		progress.On("Record", mock.Anything, mock.Anything).Return()

		err := applyChanges(
			t.Context(), changes, clients, "test-ref", repoResources, progress, tracer, 1, metrics,
			quotas.NewInMemoryQuotaTracker(0, 0),
			0,
		)
		require.NoError(t, err)
	})

	t.Run("no option passed when existing has no hash", func(t *testing.T) {
		repoResources := resources.NewMockRepositoryResources(t)
		clients := resources.NewMockResourceClients(t)
		progress := jobs.NewMockJobProgressRecorder(t)
		tracer := tracing.NewNoopTracerService()
		metrics := jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry())

		changes := []ResourceFileChange{
			{
				Action: repository.FileActionUpdated,
				Path:   "myfolder/dashboard.json",
				Existing: &provisioning.ResourceListItem{
					Name:     "dash-uid",
					Group:    "dashboard.grafana.app",
					Resource: "dashboards",
					Hash:     "",
				},
			},
		}

		progress.On("SetTotal", mock.Anything, 1).Return()
		progress.On("TooManyErrors").Return(nil)
		progress.On("HasDirPathFailedCreation", mock.Anything).Return(false)

		repoResources.On("ReplaceResourceFromFile",
			mock.Anything, "myfolder/dashboard.json", "test-ref", "dash-uid",
			schema.GroupVersionResource{Group: "dashboard.grafana.app", Resource: "dashboards"},
		).Return("dash-uid", schema.GroupVersionKind{Group: "dashboard.grafana.app", Kind: "Dashboard"}, 0, nil)

		progress.On("Record", mock.Anything, mock.Anything).Return()

		err := applyChanges(
			t.Context(), changes, clients, "test-ref", repoResources, progress, tracer, 1, metrics,
			quotas.NewInMemoryQuotaTracker(0, 0),
			0,
		)
		require.NoError(t, err)
	})
}

func TestApplyChanges_SortsFolderUpdatesShallowestFirst(t *testing.T) {
	repoResources := resources.NewMockRepositoryResources(t)
	clients := resources.NewMockResourceClients(t)
	progress := jobs.NewMockJobProgressRecorder(t)
	tracer := tracing.NewNoopTracerService()
	metrics := jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry())

	var callOrder []string
	recordCall := func(name string) {
		callOrder = append(callOrder, name)
	}

	changes := []ResourceFileChange{
		{
			Action:   repository.FileActionUpdated,
			Path:     "parent/child/",
			Existing: &provisioning.ResourceListItem{Name: "child-uid"},
		},
		{
			Action:   repository.FileActionUpdated,
			Path:     "parent/",
			Existing: &provisioning.ResourceListItem{Name: "parent-uid"},
		},
	}

	progress.On("SetTotal", mock.Anything, 2).Return()
	progress.On("TooManyErrors").Return(nil)
	progress.On("HasDirPathFailedCreation", mock.Anything).Return(false)
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Action() == repository.FileActionUpdated &&
			(r.Path() == "parent/" || r.Path() == "parent/child/")
	})).Return()

	repoResources.On("EnsureFolderPathExist", mock.Anything, "parent/", "test-ref", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		recordCall("ensure parent")
	}).Return("parent-uid", nil)

	repoResources.On("EnsureFolderPathExist", mock.Anything, "parent/child/", "test-ref", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		recordCall("ensure child")
	}).Return("child-uid", nil)

	err := applyChanges(
		t.Context(), changes, clients, "test-ref", repoResources, progress, tracer, 1, metrics,
		quotas.NewInMemoryQuotaTracker(0, 0),
		0,
	)
	require.NoError(t, err)
	require.Equal(t, []string{
		"ensure parent",
		"ensure child",
	}, callOrder)
}

// TestCollectFolderMoves verifies that only moves preserving an existing UID
// receive a relocation exemption. Updates at the same path, UID replacements,
// and changes without a known previous location must not bypass UID validation.
func TestCollectFolderMoves(t *testing.T) {
	changes := []ResourceFileChange{
		// Real stable-UID moves: the old path (Existing.Path) differs from the new
		// path (Path). augmentChangesForFolderMoves produces these.
		{Action: repository.FileActionUpdated, Path: "new-parent/", Existing: &provisioning.ResourceListItem{Name: "parent-uid", Path: "old-parent/"}},
		{Action: repository.FileActionUpdated, Path: "new-parent/new-child/", Existing: &provisioning.ResourceListItem{Name: "child-uid", Path: "old-parent/old-child/"}},
		// Same-path metadata update (title/hash change or child reparenting) —
		// excluded: it still needs WithForceWalk but is not a relocation.
		{Action: repository.FileActionUpdated, Path: "same/", Existing: &provisioning.ResourceListItem{Name: "same-uid", Path: "same/"}},
		// Same path modulo a trailing slash — excluded after normalization.
		{Action: repository.FileActionUpdated, Path: "sibling/", Existing: &provisioning.ResourceListItem{Name: "sibling-uid", Path: "sibling"}},
		// Update without an old path — excluded: cannot prove a move.
		{Action: repository.FileActionUpdated, Path: "no-old-path/", Existing: &provisioning.ResourceListItem{Name: "no-old-path-uid", Path: ""}},
		// FolderRenamed (the UID itself changed) — excluded: the old UID is not relocating.
		{Action: repository.FileActionUpdated, Path: "renamed/", FolderRenamed: true, Existing: &provisioning.ResourceListItem{Name: "old-renamed-uid", Path: "old-renamed/"}},
		// A plain created folder — excluded.
		{Action: repository.FileActionCreated, Path: "created/", Existing: &provisioning.ResourceListItem{Name: "created-uid", Path: "old-created/"}},
		// Update without an existing name — excluded.
		{Action: repository.FileActionUpdated, Path: "noname/", Existing: &provisioning.ResourceListItem{Name: "", Path: "old-noname/"}},
	}

	moves := collectFolderMoves(changes)
	require.ElementsMatch(t, []folderMove{
		{Path: "new-parent/", UID: "parent-uid"},
		{Path: "new-parent/new-child/", UID: "child-uid"},
	}, moves)
}

// TestCollectFolderMoves_NestedSubtrees covers a batch that renames several levels
// of a folder tree and a separate subtree alongside file and metadata changes.
// Every moving folder must be collected regardless of input order, while the
// other changes must not gain relocation exemptions.
func TestCollectFolderMoves_NestedSubtrees(t *testing.T) {
	changes := []ResourceFileChange{
		{Action: repository.FileActionUpdated, Path: "RD/Grafana/Backend/As Code/", Existing: &provisioning.ResourceListItem{Name: "as-code-uid", Path: "RnD/Grafana/Grafana Backend/As Code/"}},
		{Action: repository.FileActionUpdated, Path: "RD/Grafana/Frontend/", Existing: &provisioning.ResourceListItem{Name: "frontend-uid", Path: "RnD/Grafana/UI/"}},
		{Action: repository.FileActionUpdated, Path: "Operations/Services/", Existing: &provisioning.ResourceListItem{Name: "services-uid", Path: "Ops/Services/"}},
		{Action: repository.FileActionUpdated, Path: "RD/Grafana/Backend/", Existing: &provisioning.ResourceListItem{Name: "backend-uid", Path: "RnD/Grafana/Grafana Backend/"}},
		{Action: repository.FileActionUpdated, Path: "Operations/", Existing: &provisioning.ResourceListItem{Name: "ops-uid", Path: "Ops/"}},
		{Action: repository.FileActionUpdated, Path: "RD/Grafana/", Existing: &provisioning.ResourceListItem{Name: "grafana-uid", Path: "RnD/Grafana/"}},
		{Action: repository.FileActionUpdated, Path: "RD/", Existing: &provisioning.ResourceListItem{Name: "rd-uid", Path: "RnD/"}},
		{Action: repository.FileActionUpdated, Path: "RD/Grafana/Backend/As Code/dashboard.json", Existing: &provisioning.ResourceListItem{Name: "dashboard-uid", Path: "RnD/Grafana/Grafana Backend/As Code/dashboard.json"}},
		{Action: repository.FileActionCreated, Path: "RD/Grafana/New/"},
		{Action: repository.FileActionDeleted, Path: "retired/", Existing: &provisioning.ResourceListItem{Name: "retired-uid", Path: "retired/"}},
		{Action: repository.FileActionUpdated, Path: "metadata-update/", Existing: &provisioning.ResourceListItem{Name: "metadata-uid", Path: "metadata-update/"}},
		{Action: repository.FileActionUpdated, Path: "uid-change/", FolderRenamed: true, Existing: &provisioning.ResourceListItem{Name: "old-uid", Path: "uid-change/"}},
	}

	buckets := categorizeChanges(changes)
	require.ElementsMatch(t, []folderMove{
		{Path: "RD/", UID: "rd-uid"},
		{Path: "RD/Grafana/", UID: "grafana-uid"},
		{Path: "RD/Grafana/Backend/", UID: "backend-uid"},
		{Path: "RD/Grafana/Backend/As Code/", UID: "as-code-uid"},
		{Path: "RD/Grafana/Frontend/", UID: "frontend-uid"},
		{Path: "Operations/", UID: "ops-uid"},
		{Path: "Operations/Services/", UID: "services-uid"},
	}, collectFolderMoves(buckets.folderCreations))
}

// TestRelocatingFoldersForPath restricts a folder's relocation exemptions to its
// own destination and moving ancestors, keeping the destination attached to each UID.
// Deep branches, independent trees, similar path prefixes, and trailing slashes
// exercise the boundaries that keep unrelated UID conflicts visible.
func TestRelocatingFoldersForPath(t *testing.T) {
	moves := []folderMove{
		{Path: "RD/Grafana/Backend/As Code/", UID: "as-code-uid"},
		{Path: "Operations/Services/", UID: "services-uid"},
		{Path: "RD/Grafana/Frontend/", UID: "frontend-uid"},
		{Path: "RD/", UID: "rd-uid"},
		{Path: "RD/Grafana/Backend/", UID: "backend-uid"},
		{Path: "Operations/", UID: "ops-uid"},
		{Path: "RD/Grafana/", UID: "grafana-uid"},
	}

	for _, tt := range []struct {
		name string
		path string
		want []folderMove
	}{
		{
			name: "deeply nested folder receives every relocating ancestor",
			path: "RD/Grafana/Backend/As Code/",
			want: []folderMove{
				{Path: "RD/", UID: "rd-uid"},
				{Path: "RD/Grafana/", UID: "grafana-uid"},
				{Path: "RD/Grafana/Backend/", UID: "backend-uid"},
				{Path: "RD/Grafana/Backend/As Code/", UID: "as-code-uid"},
			},
		},
		{
			name: "ancestor excludes its relocating descendants",
			path: "RD/Grafana/",
			want: []folderMove{
				{Path: "RD/", UID: "rd-uid"},
				{Path: "RD/Grafana/", UID: "grafana-uid"},
			},
		},
		{
			name: "new descendant receives only its own branch of relocations",
			path: "RD/Grafana/Frontend/New/Nested/",
			want: []folderMove{
				{Path: "RD/", UID: "rd-uid"},
				{Path: "RD/Grafana/", UID: "grafana-uid"},
				{Path: "RD/Grafana/Frontend/", UID: "frontend-uid"},
			},
		},
		{
			name: "independent subtree receives its own relocations",
			path: "Operations/Services/",
			want: []folderMove{
				{Path: "Operations/", UID: "ops-uid"},
				{Path: "Operations/Services/", UID: "services-uid"},
			},
		},
		{
			name: "similar folder names do not share relocation exemptions",
			path: "RD/Grafana/Backend-old/",
			want: []folderMove{
				{Path: "RD/", UID: "rd-uid"},
				{Path: "RD/Grafana/", UID: "grafana-uid"},
			},
		},
		{
			name: "query without trailing slash still matches all ancestors",
			path: "RD/Grafana/Backend/As Code",
			want: []folderMove{
				{Path: "RD/", UID: "rd-uid"},
				{Path: "RD/Grafana/", UID: "grafana-uid"},
				{Path: "RD/Grafana/Backend/", UID: "backend-uid"},
				{Path: "RD/Grafana/Backend/As Code/", UID: "as-code-uid"},
			},
		},
		{name: "similar root name is unrelated", path: "RD-old/Grafana/"},
		{name: "unrelated path has no relocations", path: "unrelated/"},
		{name: "root has no relocating ancestors", path: ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.ElementsMatch(t, tt.want, relocatingFoldersForPath(tt.path, moves))
		})
	}
}

func TestApplyChanges_OldFolderDeletion_DeepestFirst(t *testing.T) {
	// When multiple folders have OldFolderUID, deeper paths must be deleted first.
	repoResources := resources.NewMockRepositoryResources(t)
	clients := resources.NewMockResourceClients(t)
	progress := jobs.NewMockJobProgressRecorder(t)
	tracer := tracing.NewNoopTracerService()
	metrics := jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry())

	// Track deletion order. Old folder deletion is sequential, so no mutex needed.
	var deletionOrder []string

	changes := []ResourceFileChange{
		{
			Action:        repository.FileActionUpdated,
			Path:          "parent/",
			FolderRenamed: true,
			Existing:      &provisioning.ResourceListItem{Name: "old-parent-uid"},
		},
		{
			Action:        repository.FileActionUpdated,
			Path:          "parent/child/",
			FolderRenamed: true,
			Existing:      &provisioning.ResourceListItem{Name: "old-child-uid"},
		},
	}

	progress.On("SetTotal", mock.Anything, 2).Return()
	progress.On("TooManyErrors").Return(nil)
	progress.On("HasDirPathFailedCreation", mock.Anything).Return(false)
	progress.On("HasDirPathFailedDeletion", mock.Anything).Return(false)
	progress.On("HasChildPathFailedCreation", mock.Anything).Return(false)
	progress.On("HasChildPathFailedUpdate", mock.Anything).Return(false)

	// Folder phase mocks (ForceWalk + relocating UID passed via variadic opts)
	repoResources.On("EnsureFolderPathExist", mock.Anything, mock.Anything, "test-ref", mock.Anything, mock.Anything).Return("new-uid", nil)
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Action() == repository.FileActionUpdated
	})).Return()

	// Old folder deletion mocks — record the order
	repoResources.On("RemoveFolder", mock.Anything, mock.MatchedBy(func(uid string) bool {
		return uid == "old-parent-uid" || uid == "old-child-uid"
	})).Run(func(args mock.Arguments) {
		deletionOrder = append(deletionOrder, args.Get(1).(string))
	}).Return(nil)

	// Successful old folder deletions also record progress
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Action() == repository.FileActionDeleted && r.Error() == nil
	})).Return()

	err := applyChanges(
		t.Context(), changes, clients, "test-ref", repoResources, progress, tracer, 1, metrics,
		quotas.NewInMemoryQuotaTracker(0, 0),
		0,
	)
	require.NoError(t, err)

	// Deeper path ("parent/child/") must be deleted before shallower ("parent/")
	require.Equal(t, []string{"old-child-uid", "old-parent-uid"}, deletionOrder)
}

func TestApplyChanges_OldFolderDeletion_ErrorContinues(t *testing.T) {
	// When RemoveFolder fails, the error is recorded in progress but applyChanges does NOT fail.
	repoResources := resources.NewMockRepositoryResources(t)
	clients := resources.NewMockResourceClients(t)
	progress := jobs.NewMockJobProgressRecorder(t)
	tracer := tracing.NewNoopTracerService()
	metrics := jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry())

	changes := []ResourceFileChange{
		{
			Action:        repository.FileActionUpdated,
			Path:          "broken/",
			FolderRenamed: true,
			Existing:      &provisioning.ResourceListItem{Name: "old-broken-uid"},
		},
	}

	progress.On("SetTotal", mock.Anything, 1).Return()
	progress.On("TooManyErrors").Return(nil)
	progress.On("HasDirPathFailedCreation", mock.Anything).Return(false)
	progress.On("HasDirPathFailedDeletion", mock.Anything).Return(false)
	progress.On("HasChildPathFailedCreation", mock.Anything).Return(false)
	progress.On("HasChildPathFailedUpdate", mock.Anything).Return(false)

	// Folder phase (ForceWalk + relocating UID passed via variadic opts)
	repoResources.On("EnsureFolderPathExist", mock.Anything, "broken/", "test-ref", mock.Anything, mock.Anything).Return("new-broken-uid", nil)
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Path() == "broken/" && r.Action() == repository.FileActionUpdated && r.Error() == nil
	})).Return()

	// RemoveFolder fails
	repoResources.On("RemoveFolder", mock.Anything, "old-broken-uid").Return(errors.New("folder in use"))

	// Expect progress records the error for the old folder deletion
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Path() == "broken/" &&
			r.Action() == repository.FileActionDeleted &&
			r.Name() == "old-broken-uid" &&
			r.Error() != nil &&
			r.Error().Error() == "delete old folder old-broken-uid after UID change: folder in use"
	})).Return()

	err := applyChanges(
		t.Context(), changes, clients, "test-ref", repoResources, progress, tracer, 1, metrics,
		quotas.NewInMemoryQuotaTracker(0, 0),
		0,
	)

	// applyChanges must NOT return an error even though RemoveFolder failed
	require.NoError(t, err)

	// Verify RemoveFolder was actually called
	repoResources.AssertCalled(t, "RemoveFolder", mock.Anything, "old-broken-uid")
}

func TestWrapWithTimeout(t *testing.T) {
	t.Run("uses the provided timeout as the context deadline", func(t *testing.T) {
		wrapWithTimeout(t.Context(), 5*time.Minute, func(timeoutCtx context.Context) {
			deadline, ok := timeoutCtx.Deadline()
			require.True(t, ok, "expected a deadline to be set")
			// Allow slack for execution time; it must be well above the default fallback.
			require.Greater(t, time.Until(deadline), defaultResourceTimeout)
		})
	})

	t.Run("falls back to the default timeout when non-positive", func(t *testing.T) {
		for _, timeout := range []time.Duration{0, -time.Second} {
			wrapWithTimeout(t.Context(), timeout, func(timeoutCtx context.Context) {
				deadline, ok := timeoutCtx.Deadline()
				require.True(t, ok, "expected a deadline to be set")
				// The fallback deadline should be close to defaultResourceTimeout from now.
				require.Greater(t, time.Until(deadline), defaultResourceTimeout-time.Second)
			})
		}
	})
}

func TestFullSync_ManagerKindConflictQuota(t *testing.T) {
	testManagerKindConflictQuota(t, "full")
}

func TestFullSync_QuotaBlockedCreateDoesNotAccessResource(t *testing.T) {
	testQuotaBlockedCreateDoesNotAccessResource(t, "full")
}

func TestFullSync_DeferredCreates(t *testing.T) {
	conflict := utils.NewForbiddenManagerKindChangeError(
		utils.ManagerProperties{Kind: utils.ManagerKindTerraform},
		utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "test-repo"},
	)
	for _, tt := range []struct {
		name    string
		stopErr error
	}{
		{name: "deferred conflict frees quota for the next create"},
		{name: "cancellation stops deferred creates", stopErr: context.Canceled},
		{name: "too many errors stops deferred creates", stopErr: fmt.Errorf("too many resource errors")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			firstStarted := make(chan struct{})
			allBlocked := make(chan struct{})
			var blockedCount atomic.Int32
			var stopped atomic.Bool
			tracker := quotas.NewInMemoryQuotaTracker(9, 10)
			observedQuota := quotas.NewMockQuotaTracker(t)
			observedQuota.On("TryAcquire").Return(func() bool {
				acquired := tracker.TryAcquire()
				if !acquired && blockedCount.Add(1) == 2 {
					close(allBlocked)
				}
				return acquired
			})
			observedQuota.On("Release").Run(func(mock.Arguments) { tracker.Release() })
			progress := jobs.NewMockJobProgressRecorder(t)
			progress.On("TooManyErrors").Return(func() error {
				if stopped.Load() {
					return tt.stopErr
				}
				return nil
			})
			progress.On("HasDirPathFailedCreation", "first.json").Return(false)
			for _, path := range []string{"second.json", "valid.json"} {
				progress.On("HasDirPathFailedCreation", path).Run(func(mock.Arguments) {
					select {
					case <-firstStarted:
					case <-ctx.Done():
						t.Error("first write did not start")
					}
				}).Return(false)
			}
			var resultsMu sync.Mutex
			var results []jobs.JobResourceResult
			progress.On("Record", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
				resultsMu.Lock()
				defer resultsMu.Unlock()
				results = append(results, args.Get(1).(jobs.JobResourceResult))
			}).Return()
			repoResources := resources.NewMockRepositoryResources(t)
			gvk := schema.GroupVersionKind{Group: "dashboard.grafana.app", Kind: "Dashboard"}
			repoResources.On("WriteResourceFromFile", mock.Anything, "first.json", "ref").Run(func(mock.Arguments) {
				close(firstStarted)
				select {
				case <-allBlocked:
				case <-ctx.Done():
					t.Error("concurrent creates did not exhaust quota")
				}
				if errors.Is(tt.stopErr, context.Canceled) {
					cancel()
				} else if tt.stopErr != nil {
					stopped.Store(true)
				}
			}).Return("first", gvk, 0, conflict).Once()
			if tt.stopErr == nil {
				repoResources.On("WriteResourceFromFile", mock.Anything, "second.json", "ref").Return("second", gvk, 0, conflict).Once()
				repoResources.On("WriteResourceFromFile", mock.Anything, "valid.json", "ref").Return("valid", gvk, 0, nil).Once()
			}
			err := applyResourcesInParallel(ctx, []ResourceFileChange{
				{Path: "first.json", Action: repository.FileActionCreated},
				{Path: "second.json", Action: repository.FileActionCreated},
				{Path: "valid.json", Action: repository.FileActionCreated},
			}, resources.NewMockResourceClients(t), "ref", repoResources, progress, tracing.NewNoopTracerService(), 10, observedQuota, 0, nil)
			require.ErrorIs(t, err, tt.stopErr)
			if tt.stopErr != nil {
				require.Len(t, results, 1)
				require.True(t, tracker.TryAcquire(), "stopped creates must not reserve quota")
				return
			}
			require.Len(t, results, 3)
			for i, path := range []string{"first.json", "second.json", "valid.json"} {
				require.Equal(t, path, results[i].Path())
				require.NoError(t, results[i].Error())
				if path == "valid.json" {
					require.NoError(t, results[i].Warning())
				} else {
					require.ErrorIs(t, results[i].Warning(), conflict)
				}
			}
			require.False(t, tracker.TryAcquire())
		})
	}
}

func TestFullSync_QuotaBlockedCreatesDoNotAccessResources(t *testing.T) {
	const files, limit, workers = 128, 8, 4
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	repo := repository.NewMockRepository(t)
	repo.On("Config").Return(&provisioning.Repository{})
	changes := make([]ResourceFileChange, files)
	for i := range changes {
		changes[i] = ResourceFileChange{Path: fmt.Sprintf("dashboard-%d.json", i), Action: repository.FileActionCreated}
	}
	repoResources := resources.NewMockRepositoryResources(t)
	compare := NewMockCompareFn(t)
	compare.On("Execute", mock.Anything, repo, repoResources, "ref").Return(changes, nil, nil, nil)
	progress := jobs.NewMockJobProgressRecorder(t)
	progress.On("SetTotal", mock.Anything, files).Return()
	progress.On("TooManyErrors").Return(nil)
	progress.On("HasDirPathFailedCreation", mock.Anything).Return(false)
	gvk := schema.GroupVersionKind{Group: "dashboard.grafana.app", Kind: "Dashboard"}
	repoResources.On("WriteResourceFromFile", mock.Anything, mock.Anything, "ref").Return("dashboard", gvk, 0, nil).Times(limit)
	var mu sync.Mutex
	results := make(map[string]jobs.JobResourceResult)
	progress.On("Record", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		mu.Lock()
		defer mu.Unlock()
		result := args.Get(1).(jobs.JobResourceResult)
		results[result.Path()] = result
	}).Return().Times(files)
	tracker := quotas.NewInMemoryQuotaTracker(0, limit)
	metrics := jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry())
	clients := resources.NewMockResourceClients(t)
	err := FullSync(ctx, repo, compare.Execute, clients, "ref", repoResources, progress, tracing.NewNoopTracerService(), workers, metrics, tracker, time.Second)
	require.NoError(t, err)
	require.Len(t, results, files)
	created, skipped := 0, 0
	for _, result := range results {
		require.NoError(t, result.Error())
		if result.Action() == repository.FileActionCreated {
			created++
			require.NoError(t, result.Warning())
		} else {
			skipped++
			require.Equal(t, repository.FileActionIgnored, result.Action())
			require.Equal(t, provisioning.ReasonQuotaExceeded, result.WarningReason())
		}
	}
	require.Equal(t, limit, created)
	require.Equal(t, files-limit, skipped)
	require.False(t, tracker.TryAcquire())
}

func TestApplyChanges_LibraryPanelDeletions(t *testing.T) {
	for _, tc := range []struct {
		count           int
		stillReferenced bool
	}{{19, false}, {20, false}, {21, false}, {1, true}, {21, true}} {
		t.Run(fmt.Sprintf("panels=%d/stillReferenced=%t", tc.count, tc.stillReferenced), func(t *testing.T) {
			repo := resources.NewMockRepositoryResources(t)
			clients := resources.NewMockResourceClients(t)
			progress := jobs.NewJobProgressRecorder(func(context.Context, provisioning.JobStatus) error { return nil }, nil, provisioning.JobActionPull)
			progress.StrictMaxErrors(20)
			metrics := jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry())
			panel := dashboard.LibraryPanelResourceInfo.GroupVersionResource()
			fake := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
			register := func(gvr schema.GroupVersionResource, gvk schema.GroupVersionKind) {
				clients.On("ForResource", mock.Anything, gvr.GroupResource().WithVersion("")).Return(fake.Resource(gvr), gvk, nil)
			}
			register(panel, dashboard.LibraryPanelResourceInfo.GroupVersionKind())
			register(resources.DashboardResource, resources.DashboardKind)
			var deletedDashboard, updatedDashboard bool
			var panels int
			var folders []string
			fake.PrependReactor("delete", "*", func(action k8testing.Action) (bool, runtime.Object, error) {
				switch action.GetResource() {
				case resources.DashboardResource:
					deletedDashboard = true
				case panel:
					panels++
					if !updatedDashboard || !deletedDashboard || tc.stillReferenced {
						return true, nil, errors.New("the library element has connections")
					}
				case resources.FolderResource:
					if panels != tc.count {
						return true, nil, errors.New("folder still contains panels")
					}
					folders = append(folders, action.(k8testing.DeleteAction).GetName())
				}
				return true, nil, nil
			})
			repo.On("ReplaceResourceFromFile", mock.Anything, "keep.json", "ref", "keep", resources.DashboardResource.GroupResource().WithVersion("")).Run(func(mock.Arguments) {
				updatedDashboard = true
			}).Return("keep", resources.DashboardKind, 0, nil).Once()
			if !tc.stillReferenced {
				register(resources.FolderResource, resources.FolderKind)
				repo.On("RemoveFolderFromTree", "child").Return().Once()
				repo.On("RemoveFolderFromTree", "parent").Return().Once()
			}
			deletion := func(path, name string, gvr schema.GroupVersionResource) ResourceFileChange {
				return ResourceFileChange{Path: path, Action: repository.FileActionDeleted, Existing: &provisioning.ResourceListItem{Name: name, Group: gvr.Group, Resource: gvr.Resource}}
			}
			var changes []ResourceFileChange
			for i := range tc.count {
				uid := fmt.Sprintf("panel-%d", i)
				changes = append(changes, deletion("parent/child/"+uid+".json", uid, panel))
			}
			changes = append(changes,
				deletion("parent/child/", "child", resources.FolderResource),
				deletion("parent/", "parent", resources.FolderResource),
				deletion("remove.json", "remove", resources.DashboardResource),
				ResourceFileChange{Path: "keep.json", Action: repository.FileActionUpdated, Existing: &provisioning.ResourceListItem{Name: "keep", Group: resources.DashboardResource.Group, Resource: resources.DashboardResource.Resource}},
			)
			// A single worker makes the exact cutoff deterministic.
			err := applyChanges(t.Context(), changes, clients, "ref", repo, progress, tracing.NewNoopTracerService(), 1, metrics, quotas.NewInMemoryQuotaTracker(0, 0), 0)
			if tc.stillReferenced && tc.count >= 20 {
				require.EqualError(t, err, "too many errors: 20")
				require.Equal(t, 20, panels)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.count, panels)
			}
			require.Equal(t, tc.stillReferenced, progress.HasDirPathFailedDeletion("parent/"))
			if tc.stillReferenced {
				require.Empty(t, folders)
			} else {
				require.Equal(t, []string{"child", "parent"}, folders)
			}
		})
	}
}

func TestDeferredPanelWithCapacity(t *testing.T) {
	for _, scenario := range []string{"old", "replacement", "move at limit"} {
		t.Run(scenario, func(t *testing.T) {
			name := scenario
			if scenario == "move at limit" {
				name = "old"
			}
			repo := resources.NewMockRepositoryResources(t)
			clients := resources.NewMockResourceClients(t)
			progress := jobs.NewJobProgressRecorder(func(context.Context, provisioning.JobStatus) error { return nil }, nil, provisioning.JobActionPull)
			metrics := jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry())
			panel := dashboard.LibraryPanelResourceInfo.GroupVersionResource()
			kind := dashboard.LibraryPanelResourceInfo.GroupVersionKind()
			fake := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
			if name != "old" {
				clients.On("ForResource", mock.Anything, panel.GroupResource().WithVersion("")).Return(fake.Resource(panel), kind, nil).Once()
				fake.PrependReactor("delete", "*", func(action k8testing.Action) (bool, runtime.Object, error) {
					return true, nil, nil
				})
			}
			// Both the old folder and panel still occupy quota when the new folder is ensured.
			tracker := quotas.NewInMemoryQuotaTracker(2, 4)
			var reader resources.RepositoryResources = repo
			if scenario == "move at limit" {
				tracker = quotas.NewInMemoryQuotaTracker(2, 2)
				obj := &unstructured.Unstructured{}
				obj.SetName(name)
				reader = inspectingRepo{parsed: &resources.ParsedResource{Obj: obj, GVK: kind}, RepositoryResources: repo}
				repo.On("EnsureFolderPathExist", mock.Anything, "new/", "ref").Return("", quotas.NewQuotaExceededError(errors.New("full"))).Once()
			}
			repo.On("EnsureFolderPathExist", mock.Anything, "new/", "ref").Run(func(mock.Arguments) {
				require.True(t, tracker.TryAcquire())
			}).Return("new-folder", nil).Once()
			clients.On("ForResource", mock.Anything, resources.FolderResource.GroupResource().WithVersion("")).
				Return(fake.Resource(resources.FolderResource), resources.FolderKind, nil).Once()
			fake.PrependReactor("delete", resources.FolderResource.Resource, func(k8testing.Action) (bool, runtime.Object, error) {
				return true, nil, nil
			})
			repo.On("RemoveFolderFromTree", "old-folder").Return().Once()
			repo.On("WriteResourceFromFile", mock.Anything, "new/panel.json", "ref").Return(name, kind, 0, nil).Once()
			changes := []ResourceFileChange{
				{Path: "old/panel.json", Action: repository.FileActionDeleted, Existing: &provisioning.ResourceListItem{Name: "old", Group: panel.Group, Resource: panel.Resource}},
				{Path: "old/", Action: repository.FileActionDeleted, Existing: &provisioning.ResourceListItem{Name: "old-folder", Group: resources.FolderResource.Group, Resource: resources.FolderResource.Resource}},
				{Path: "new/", Action: repository.FileActionCreated},
				{Path: "new/panel.json", Action: repository.FileActionCreated},
			}
			require.NoError(t, applyChanges(t.Context(), changes, clients, "ref", reader, progress, tracing.NewNoopTracerService(), 2, metrics, tracker, 0))
			if name == "old" {
				require.Len(t, fake.Actions(), 1)
				if scenario != "move at limit" {
					require.True(t, tracker.TryAcquire())
					require.True(t, tracker.TryAcquire())
				}
				require.False(t, tracker.TryAcquire())
			} else {
				require.Len(t, fake.Actions(), 2)
				require.Equal(t, "old", fake.Actions()[0].(k8testing.DeleteAction).GetName())
			}
			require.Equal(t, "old-folder", fake.Actions()[len(fake.Actions())-1].(k8testing.DeleteAction).GetName())
		})
	}
}

func TestConcurrentPanelReuse(t *testing.T) {
	repo := resources.NewMockRepositoryResources(t)
	clients := resources.NewMockResourceClients(t)
	progress := jobs.NewJobProgressRecorder(func(context.Context, provisioning.JobStatus) error { return nil }, nil, provisioning.JobActionPull)
	metrics := jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry())
	panel := dashboard.LibraryPanelResourceInfo.GroupResource()
	tracker := quotas.NewInMemoryQuotaTracker(1, 3)
	changes := []ResourceFileChange{
		{Path: "old.json", Action: repository.FileActionDeleted, Existing: &provisioning.ResourceListItem{Name: "shared", Group: panel.Group, Resource: panel.Resource}},
	}
	for _, path := range []string{"first.json", "second.json"} {
		repo.On("WriteResourceFromFile", mock.Anything, path, "ref").Return("shared", dashboard.LibraryPanelResourceInfo.GroupVersionKind(), 0, nil).Once()
		changes = append(changes, ResourceFileChange{Path: path, Action: repository.FileActionCreated})
	}

	require.NoError(t, applyChanges(t.Context(), changes, clients, "ref", repo, progress, tracing.NewNoopTracerService(), 2, metrics, tracker, 0))
	clients.AssertNotCalled(t, "ForResource", mock.Anything, mock.Anything)
	require.True(t, tracker.TryAcquire())
	require.True(t, tracker.TryAcquire())
	require.False(t, tracker.TryAcquire())
}

func TestDeferredPanelAdoptedBySurvivingFile(t *testing.T) {
	for _, warning := range []error{nil, fmt.Errorf("persisted: %w", resources.ErrInvalidAnnotations), fmt.Errorf("persisted: %w", resources.ErrResourceManagedByOtherFile), errors.New("failed to delete previous panel")} {
		t.Run(fmt.Sprint(warning), func(t *testing.T) {
			repo := resources.NewMockRepositoryResources(t)
			clients := resources.NewMockResourceClients(t)
			progress := jobs.NewJobProgressRecorder(func(context.Context, provisioning.JobStatus) error { return nil }, nil, provisioning.JobActionPull)
			metrics := jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry())
			panel := dashboard.LibraryPanelResourceInfo.GroupResource()
			existing := func(uid string) *provisioning.ResourceListItem {
				return &provisioning.ResourceListItem{Name: uid, Group: panel.Group, Resource: panel.Resource}
			}
			repo.On("ReplaceResourceFromFile", mock.Anything, "keep.json", "ref", "previous", panel.WithVersion("")).
				Return("adopted", dashboard.LibraryPanelResourceInfo.GroupVersionKind(), 0, warning).Once()
			changes := []ResourceFileChange{
				{Path: "keep.json", Action: repository.FileActionDeleted, Existing: existing("adopted"), OrphanCleanup: true},
				{Path: "keep.json", Action: repository.FileActionUpdated, Existing: existing("previous")},
			}
			require.NoError(t, applyChanges(t.Context(), changes, clients, "ref", repo, progress, tracing.NewNoopTracerService(), 2, metrics, quotas.NewInMemoryQuotaTracker(2, 2), 0))
			clients.AssertNotCalled(t, "ForResource", mock.Anything, mock.Anything)
		})
	}
}

func TestDeferredPanelQuotaStopsBeforeCleanup(t *testing.T) {
	for _, folder := range []bool{false, true} {
		t.Run(fmt.Sprintf("folder=%t", folder), func(t *testing.T) {
			repo := resources.NewMockRepositoryResources(t)
			clients := resources.NewMockResourceClients(t)
			progress := jobs.NewJobProgressRecorder(func(context.Context, provisioning.JobStatus) error { return nil }, nil, provisioning.JobActionPull)
			metrics := jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry())
			panel := dashboard.LibraryPanelResourceInfo.GroupResource()
			changes := []ResourceFileChange{
				{Path: "old.json", Action: repository.FileActionDeleted, Existing: &provisioning.ResourceListItem{Name: "old", Group: panel.Group, Resource: panel.Resource}},
				{Path: "new/panel.json", Action: repository.FileActionCreated},
			}
			if folder {
				repo.On("EnsureFolderPathExist", mock.Anything, "new/", "ref").Return("", quotas.NewQuotaExceededError(errors.New("full"))).Once()
				changes = append(changes, ResourceFileChange{Path: "new/", Action: repository.FileActionCreated}, ResourceFileChange{Path: "new/dashboard.json", Action: repository.FileActionUpdated})
			}
			tracker := quotas.NewInMemoryQuotaTracker(1, 1)
			err := applyChanges(t.Context(), changes, clients, "ref", repo, progress, tracing.NewNoopTracerService(), 2, metrics, tracker, 0)
			var denied *quotas.QuotaExceededError
			require.ErrorAs(t, err, &denied)
			require.False(t, tracker.TryAcquire())
			clients.AssertNotCalled(t, "ForResource", mock.Anything, mock.Anything)
		})
	}
}

type inspectingRepo struct {
	resources.RepositoryResources
	parsed *resources.ParsedResource
	err    error
}

func (r inspectingRepo) InspectResourceFile(context.Context, string, string) (*resources.ParsedResource, error) {
	return r.parsed, r.err
}

func TestDeferredPanelAtLimit(t *testing.T) {
	for _, tc := range []string{"move", "failed move", "replace", "failed delete", "unreadable", "reference", "folder", "folder after update", "mixed"} {
		t.Run(tc, func(t *testing.T) {
			repo := resources.NewMockRepositoryResources(t)
			clients := resources.NewMockResourceClients(t)
			progress := jobs.NewJobProgressRecorder(func(context.Context, provisioning.JobStatus) error { return nil }, nil, provisioning.JobActionPull)
			metrics := jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry())
			panel := dashboard.LibraryPanelResourceInfo.GroupVersionResource()
			kind := dashboard.LibraryPanelResourceInfo.GroupVersionKind()
			tracker := quotas.NewInMemoryQuotaTracker(1, 1)
			name := "new"
			if tc == "move" || tc == "failed move" {
				name = "old"
			}
			obj := &unstructured.Unstructured{}
			obj.SetName(name)
			reader := inspectingRepo{parsed: &resources.ParsedResource{Obj: obj, GVK: kind}, RepositoryResources: repo}
			if tc == "mixed" {
				tracker = quotas.NewInMemoryQuotaTracker(2, 2)
				obj.Object["spec"] = map[string]any{"uid": "keep"}
			}
			if tc == "reference" {
				obj.Object["spec"] = map[string]any{"panels": []any{map[string]any{"uid": "old"}}}
			}
			if tc == "unreadable" {
				reader.err = errors.New("cannot read revision")
			}
			changes := []ResourceFileChange{
				{Path: "old.json", Action: repository.FileActionDeleted, Existing: &provisioning.ResourceListItem{Name: "old", Group: panel.Group, Resource: panel.Resource}},
				{Path: "new.json", Action: repository.FileActionCreated},
			}
			var updated atomic.Bool
			if tc == "mixed" {
				changes = append(changes, ResourceFileChange{Path: "keep.json", Action: repository.FileActionDeleted, Existing: &provisioning.ResourceListItem{Name: "keep", Group: panel.Group, Resource: panel.Resource}})
			}
			if tc == "folder after update" {
				changes = append(changes, ResourceFileChange{Path: "keep.json", Action: repository.FileActionUpdated, Existing: &provisioning.ResourceListItem{Path: "keep.json", Name: "keep", Group: resources.DashboardResource.Group, Resource: resources.DashboardResource.Resource}})
				repo.On("ReplaceResourceFromFile", mock.Anything, "keep.json", "ref", "keep", resources.DashboardResource.GroupResource().WithVersion("")).Run(func(mock.Arguments) { updated.Store(true) }).Return("keep", resources.DashboardKind, 0, nil).Once()
			}
			if tc == "replace" || tc == "failed delete" || tc == "folder" || tc == "folder after update" || tc == "mixed" {
				fake := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
				calls := 1
				if tc == "mixed" {
					calls = 2
				}
				clients.On("ForResource", mock.Anything, panel.GroupResource().WithVersion("")).Return(fake.Resource(panel), kind, nil).Times(calls)
				fake.PrependReactor("delete", "*", func(action k8testing.Action) (bool, runtime.Object, error) {
					if tc == "folder after update" && !updated.Load() {
						t.Error("deleted before dashboard update")
					}
					if tc == "mixed" && (action.(k8testing.DeleteAction).GetName() == "keep") != updated.Load() {
						t.Error("unexpected cleanup order")
					}
					if tc == "failed delete" {
						return true, nil, errors.New("connected")
					}
					return true, nil, nil
				})
			}
			if tc == "failed move" {
				repo.On("WriteResourceFromFile", mock.Anything, "new.json", "ref").Return("", kind, 0, errors.New("move failed")).Once()
			}
			if tc == "move" || tc == "replace" {
				repo.On("WriteResourceFromFile", mock.Anything, "new.json", "ref").Return(name, kind, 0, nil).Once()
			}
			if tc == "mixed" {
				repo.On("WriteResourceFromFile", mock.Anything, "new.json", "ref").Run(func(mock.Arguments) { updated.Store(true) }).Return(name, kind, 0, nil).Once()
			}
			if tc == "folder" || tc == "folder after update" {
				changes[1] = ResourceFileChange{Path: "new/", Action: repository.FileActionCreated}
				repo.On("EnsureFolderPathExist", mock.Anything, "new/", "ref").Return("", quotas.NewQuotaExceededError(errors.New("full"))).Once()
				repo.On("EnsureFolderPathExist", mock.Anything, "new/", "ref").Run(func(mock.Arguments) { require.True(t, tracker.TryAcquire()) }).Return("new", nil).Once()
			}
			err := applyChanges(t.Context(), changes, clients, "ref", reader, progress, tracing.NewNoopTracerService(), 2, metrics, tracker, 0)
			switch tc {
			case "reference", "failed delete":
				var denied *quotas.QuotaExceededError
				require.ErrorAs(t, err, &denied)
			case "unreadable":
				require.ErrorIs(t, err, reader.err)
			default:
				require.NoError(t, err)
			}
			if tc == "mixed" {
				require.True(t, tracker.TryAcquire())
			}
			require.False(t, tracker.TryAcquire())
			tracker.Release()
			require.True(t, tracker.TryAcquire())
		})
	}
}

func TestPanelQuotaDependencies(t *testing.T) {
	var panels sync.Map
	for _, uid := range []string{"a", "b", "unrelated"} {
		panels.Store(uid, false)
	}
	protected := map[string]bool{}
	collectPanelReferences([]any{"a", map[string]any{"uid": "b"}, "other"}, &panels, protected)
	require.Equal(t, map[string]bool{"a": true, "b": true}, protected)
	files := []ResourceFileChange{
		{Path: "new/d.json", Action: repository.FileActionCreated},
		{Path: "d.json", Action: repository.FileActionUpdated, Existing: &provisioning.ResourceListItem{Path: "d.json"}},
		{Path: "new/m.json", Action: repository.FileActionUpdated, Existing: &provisioning.ResourceListItem{Path: "m.json"}},
	}
	files = append(files, ResourceFileChange{Path: "new/sub/child.json", Action: repository.FileActionUpdated, Existing: &provisioning.ResourceListItem{Path: "new/sub/child.json"}})
	updates, remaining := splitInPlaceUpdates(files, []ResourceFileChange{{Path: "new/"}})
	require.Equal(t, files[1:2], updates)
	require.Equal(t, []ResourceFileChange{files[0], files[2], files[3]}, remaining)
}

func TestPendingMoveAncestors(t *testing.T) {
	files := []ResourceFileChange{
		{Action: repository.FileActionRenamed, Path: "new/a.json", Existing: &provisioning.ResourceListItem{Path: "old/sub/a.json"}},
		{Action: repository.FileActionUpdated, Path: "new/b.json", Existing: &provisioning.ResourceListItem{Path: "other/b.json"}},
		{Action: repository.FileActionUpdated, Path: "same/c.json", Existing: &provisioning.ResourceListItem{Path: "same/c.json"}},
		{Action: repository.FileActionCreated, Path: "new/d.json"},
	}
	require.Equal(t, map[string]bool{"old/": true, "old/sub/": true, "other/": true}, pendingMoveAncestors(files))
}

func TestPanelFolderReplacements(t *testing.T) {
	targets := map[string]string{"a": "first/a.json", "b": "second/b.json"}
	panels := []ResourceFileChange{
		{Path: "old/a.json", Existing: &provisioning.ResourceListItem{Name: "a"}},
		{Path: "old/b.json", Existing: &provisioning.ResourceListItem{Name: "b"}},
	}
	sources := []ResourceFileChange{{Path: "old/", Action: repository.FileActionDeleted}}
	pending := []ResourceFileChange{
		{Path: "other/", Action: repository.FileActionCreated},
		{Path: "first/", Action: repository.FileActionCreated},
		{Path: "second/", Action: repository.FileActionCreated},
	}
	require.Equal(t, map[string]bool{"second/": true}, panelFolderReplacements(targets, panels, sources, pending))
	pending[1], pending[2] = pending[2], pending[1]
	require.Equal(t, map[string]bool{"first/": true}, panelFolderReplacements(targets, panels, sources, pending))
	pending[2].FolderRenamed = true
	require.Equal(t, map[string]bool{"second/": true}, panelFolderReplacements(targets, panels, sources, pending))
	require.Empty(t, panelFolderReplacements(targets, panels, nil, pending))

	panels = append(panels, ResourceFileChange{Path: "extra/c.json", Existing: &provisioning.ResourceListItem{Name: "c"}})
	targets["c"] = "first/c.json"
	sources = append(sources, ResourceFileChange{Path: "extra/", Action: repository.FileActionDeleted})
	pending[2].FolderRenamed = false
	require.Equal(t, map[string]bool{"first/": true, "second/": true}, panelFolderReplacements(targets, panels, sources, pending))
}
