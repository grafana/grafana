package migrate

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana-app-sdk/app"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
)

func TestMigrationWorker_Migrate(t *testing.T) {
	tests := []struct {
		name          string
		setupMocks    func(*MockNamespaceCleaner, *jobs.MockWorker, *jobs.MockWorker, *jobs.MockJobProgressRecorder, *repository.MockRepository)
		expectedError string
	}{
		{
			name: "should fail when export job fails",
			setupMocks: func(nc *MockNamespaceCleaner, ew *jobs.MockWorker, sw *jobs.MockWorker, pr *jobs.MockJobProgressRecorder, rw *repository.MockRepository) {
				rw.On("Config").Return(&provisioning.Repository{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-repo",
						Namespace: "test-namespace",
					},
					Spec: provisioning.RepositorySpec{
						Sync: provisioning.SyncOptions{
							Target: provisioning.SyncTargetTypeInstance,
						},
					},
				})
				pr.On("SetMessage", mock.Anything, "export resources").Return()
				pr.On("StrictMaxErrors", 1).Return()
				ew.On("Process", mock.Anything, rw, mock.MatchedBy(func(job provisioning.Job) bool {
					return job.Spec.Push != nil
				}), mock.Anything).Return(errors.New("export failed"))
			},
			expectedError: "export resources: export failed",
		},
		{
			name: "should fail when sync job fails",
			setupMocks: func(nc *MockNamespaceCleaner, ew *jobs.MockWorker, sw *jobs.MockWorker, pr *jobs.MockJobProgressRecorder, rw *repository.MockRepository) {
				rw.On("Config").Return(&provisioning.Repository{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-repo",
						Namespace: "test-namespace",
					},
					Spec: provisioning.RepositorySpec{
						Sync: provisioning.SyncOptions{
							Target: provisioning.SyncTargetTypeInstance,
						},
					},
				})
				pr.On("SetMessage", mock.Anything, "export resources").Return()
				pr.On("StrictMaxErrors", 1).Return()
				ew.On("Process", mock.Anything, rw, mock.MatchedBy(func(job provisioning.Job) bool {
					return job.Spec.Push != nil
				}), mock.Anything).Return(nil)
				pr.On("WarningSummaries").Return(nil)
				pr.On("ResetResults", false).Return()
				pr.On("RestoreWarnings", mock.Anything).Return()
				pr.On("SetMessage", mock.Anything, "pull resources").Return()
				sw.On("Process", mock.Anything, rw, mock.MatchedBy(func(job provisioning.Job) bool {
					return job.Spec.Pull != nil && !job.Spec.Pull.Incremental
				}), pr).Return(errors.New("sync failed"))
			},
			expectedError: "pull resources: sync failed",
		},
		{
			name: "should fail when resource cleanup fails",
			setupMocks: func(nc *MockNamespaceCleaner, ew *jobs.MockWorker, sw *jobs.MockWorker, pr *jobs.MockJobProgressRecorder, rw *repository.MockRepository) {
				rw.On("Config").Return(&provisioning.Repository{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-repo",
						Namespace: "test-namespace",
					},
					Spec: provisioning.RepositorySpec{
						Sync: provisioning.SyncOptions{
							Target: provisioning.SyncTargetTypeInstance,
						},
					},
				})
				pr.On("SetMessage", mock.Anything, "export resources").Return()
				pr.On("StrictMaxErrors", 1).Return()
				nc.On("Clean", mock.Anything, "test-namespace", pr).Return(errors.New("clean failed"))

				// Export and sync jobs succeed
				ew.On("Process", mock.Anything, rw, mock.MatchedBy(func(job provisioning.Job) bool {
					return job.Spec.Push != nil
				}), mock.Anything).Return(nil)
				pr.On("WarningSummaries").Return(nil)
				pr.On("ResetResults", false).Return()
				pr.On("RestoreWarnings", mock.Anything).Return()
				pr.On("SetMessage", mock.Anything, "pull resources").Return()
				sw.On("Process", mock.Anything, rw, mock.MatchedBy(func(job provisioning.Job) bool {
					return job.Spec.Pull != nil && !job.Spec.Pull.Incremental
				}), pr).Return(nil)
				pr.On("SetMessage", mock.Anything, "clean namespace").Return()
			},
			expectedError: "clean namespace: clean failed",
		},
		{
			name: "should succeed with complete workflow",
			setupMocks: func(nc *MockNamespaceCleaner, ew *jobs.MockWorker, sw *jobs.MockWorker, pr *jobs.MockJobProgressRecorder, rw *repository.MockRepository) {
				rw.On("Config").Return(&provisioning.Repository{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-repo",
						Namespace: "test-namespace",
					},
					Spec: provisioning.RepositorySpec{
						Sync: provisioning.SyncOptions{
							Target: provisioning.SyncTargetTypeInstance,
						},
					},
				})
				pr.On("SetMessage", mock.Anything, "export resources").Return()
				pr.On("StrictMaxErrors", 1).Return()
				// Export job succeeds
				ew.On("Process", mock.Anything, rw, mock.MatchedBy(func(job provisioning.Job) bool {
					return job.Spec.Push != nil
				}), mock.Anything).Return(nil)

				nc.On("Clean", mock.Anything, "test-namespace", pr).Return(nil)
				// Reset progress and sync job succeeds
				pr.On("WarningSummaries").Return(nil)
				pr.On("ResetResults", false).Return()
				pr.On("RestoreWarnings", mock.Anything).Return()
				pr.On("SetMessage", mock.Anything, "pull resources").Return()
				sw.On("Process", mock.Anything, rw, mock.MatchedBy(func(job provisioning.Job) bool {
					return job.Spec.Pull != nil && !job.Spec.Pull.Incremental
				}), pr).Return(nil)

				pr.On("SetMessage", mock.Anything, "clean namespace").Return()
			},
			expectedError: "",
		},
		{
			name: "should run export and sync for folder-type repositories",
			setupMocks: func(nc *MockNamespaceCleaner, ew *jobs.MockWorker, sw *jobs.MockWorker, pr *jobs.MockJobProgressRecorder, rw *repository.MockRepository) {
				rw.On("Config").Return(&provisioning.Repository{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-repo",
						Namespace: "test-namespace",
					},
					Spec: provisioning.RepositorySpec{
						Sync: provisioning.SyncOptions{
							Target: provisioning.SyncTargetTypeFolder,
						},
					},
				})
				// Export should run for folder-type repositories
				pr.On("SetMessage", mock.Anything, "export resources").Return()
				pr.On("StrictMaxErrors", 1).Return()
				ew.On("Process", mock.Anything, rw, mock.MatchedBy(func(job provisioning.Job) bool {
					return job.Spec.Push != nil
				}), mock.Anything).Return(nil)
				pr.On("WarningSummaries").Return(nil)
				pr.On("ResetResults", false).Return()
				pr.On("RestoreWarnings", mock.Anything).Return()
				// Cleaner should be skipped - no cleaner-related mocks
				// Sync job should run
				pr.On("SetMessage", mock.Anything, "pull resources").Return()
				sw.On("Process", mock.Anything, rw, mock.MatchedBy(func(job provisioning.Job) bool {
					return job.Spec.Pull != nil && !job.Spec.Pull.Incremental
				}), pr).Return(nil)
			},
			expectedError: "",
		},
		{
			name: "should skip namespace cleanup for folderless-type repositories",
			setupMocks: func(nc *MockNamespaceCleaner, ew *jobs.MockWorker, sw *jobs.MockWorker, pr *jobs.MockJobProgressRecorder, rw *repository.MockRepository) {
				rw.On("Config").Return(&provisioning.Repository{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-repo",
						Namespace: "test-namespace",
					},
					Spec: provisioning.RepositorySpec{
						Sync: provisioning.SyncOptions{
							Target: provisioning.SyncTargetTypeFolderless,
						},
					},
				})
				// Export should run for folderless-type repositories
				pr.On("SetMessage", mock.Anything, "export resources").Return()
				pr.On("StrictMaxErrors", 1).Return()
				ew.On("Process", mock.Anything, rw, mock.MatchedBy(func(job provisioning.Job) bool {
					return job.Spec.Push != nil
				}), mock.Anything).Return(nil)
				pr.On("WarningSummaries").Return(nil)
				pr.On("ResetResults", false).Return()
				pr.On("RestoreWarnings", mock.Anything).Return()
				// Cleaner should be skipped - folderless coexists with unmanaged resources
				pr.On("SetMessage", mock.Anything, "pull resources").Return()
				sw.On("Process", mock.Anything, rw, mock.MatchedBy(func(job provisioning.Job) bool {
					return job.Spec.Pull != nil && !job.Spec.Pull.Incremental
				}), pr).Return(nil)
			},
			expectedError: "",
		},
		{
			name: "should fail when sync job fails for folder-type repositories",
			setupMocks: func(nc *MockNamespaceCleaner, ew *jobs.MockWorker, sw *jobs.MockWorker, pr *jobs.MockJobProgressRecorder, rw *repository.MockRepository) {
				rw.On("Config").Return(&provisioning.Repository{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-repo",
						Namespace: "test-namespace",
					},
					Spec: provisioning.RepositorySpec{
						Sync: provisioning.SyncOptions{
							Target: provisioning.SyncTargetTypeFolder,
						},
					},
				})
				// Export should run first
				pr.On("SetMessage", mock.Anything, "export resources").Return()
				pr.On("StrictMaxErrors", 1).Return()
				ew.On("Process", mock.Anything, rw, mock.MatchedBy(func(job provisioning.Job) bool {
					return job.Spec.Push != nil
				}), mock.Anything).Return(nil)
				pr.On("WarningSummaries").Return(nil)
				pr.On("ResetResults", false).Return()
				pr.On("RestoreWarnings", mock.Anything).Return()
				// Sync job should run and fail
				pr.On("SetMessage", mock.Anything, "pull resources").Return()
				sw.On("Process", mock.Anything, rw, mock.MatchedBy(func(job provisioning.Job) bool {
					return job.Spec.Pull != nil && !job.Spec.Pull.Incremental
				}), pr).Return(errors.New("folder sync failed"))
			},
			expectedError: "pull resources: folder sync failed",
		},
		{
			name: "should run complete workflow for instance-type repositories",
			setupMocks: func(nc *MockNamespaceCleaner, ew *jobs.MockWorker, sw *jobs.MockWorker, pr *jobs.MockJobProgressRecorder, rw *repository.MockRepository) {
				rw.On("Config").Return(&provisioning.Repository{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-repo",
						Namespace: "test-namespace",
					},
					Spec: provisioning.RepositorySpec{
						Sync: provisioning.SyncOptions{
							Target: provisioning.SyncTargetTypeInstance,
						},
					},
				})
				// Export should run for instance repositories
				pr.On("SetMessage", mock.Anything, "export resources").Return()
				pr.On("StrictMaxErrors", 1).Return()
				ew.On("Process", mock.Anything, rw, mock.MatchedBy(func(job provisioning.Job) bool {
					return job.Spec.Push != nil
				}), mock.Anything).Return(nil)
				pr.On("WarningSummaries").Return(nil)
				pr.On("ResetResults", false).Return()
				pr.On("RestoreWarnings", mock.Anything).Return()

				// Sync job and cleanup should also run
				pr.On("SetMessage", mock.Anything, "pull resources").Return()
				sw.On("Process", mock.Anything, rw, mock.MatchedBy(func(job provisioning.Job) bool {
					return job.Spec.Pull != nil && !job.Spec.Pull.Incremental
				}), pr).Return(nil)
				pr.On("SetMessage", mock.Anything, "clean namespace").Return()
				nc.On("Clean", mock.Anything, "test-namespace", pr).Return(nil)
			},
			expectedError: "",
		},
		{
			name: "should handle empty target type as instance",
			setupMocks: func(nc *MockNamespaceCleaner, ew *jobs.MockWorker, sw *jobs.MockWorker, pr *jobs.MockJobProgressRecorder, rw *repository.MockRepository) {
				rw.On("Config").Return(&provisioning.Repository{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-repo",
						Namespace: "test-namespace",
					},
					Spec: provisioning.RepositorySpec{
						Sync: provisioning.SyncOptions{
							Target: "", // Empty target should default to instance behavior
						},
					},
				})
				// Should run full workflow like instance type
				pr.On("SetMessage", mock.Anything, "export resources").Return()
				pr.On("StrictMaxErrors", 1).Return()
				ew.On("Process", mock.Anything, rw, mock.MatchedBy(func(job provisioning.Job) bool {
					return job.Spec.Push != nil
				}), mock.Anything).Return(nil)
				pr.On("WarningSummaries").Return(nil)
				pr.On("ResetResults", false).Return()
				pr.On("RestoreWarnings", mock.Anything).Return()
				pr.On("SetMessage", mock.Anything, "pull resources").Return()
				sw.On("Process", mock.Anything, rw, mock.MatchedBy(func(job provisioning.Job) bool {
					return job.Spec.Pull != nil && !job.Spec.Pull.Incremental
				}), pr).Return(nil)
				pr.On("SetMessage", mock.Anything, "clean namespace").Return()
				nc.On("Clean", mock.Anything, "test-namespace", pr).Return(nil)
			},
			expectedError: "",
		},
		{
			name: "should pass migrate options to export job",
			setupMocks: func(nc *MockNamespaceCleaner, ew *jobs.MockWorker, sw *jobs.MockWorker, pr *jobs.MockJobProgressRecorder, rw *repository.MockRepository) {
				rw.On("Config").Return(&provisioning.Repository{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-repo",
						Namespace: "test-namespace",
					},
					Spec: provisioning.RepositorySpec{
						Sync: provisioning.SyncOptions{
							Target: provisioning.SyncTargetTypeInstance,
						},
					},
				})
				pr.On("SetMessage", mock.Anything, "export resources").Return()
				pr.On("StrictMaxErrors", 1).Return()
				// Verify that the export job receives the migrate message
				ew.On("Process", mock.Anything, rw, mock.MatchedBy(func(job provisioning.Job) bool {
					return job.Spec.Push != nil && job.Spec.Push.Message == "test migration message"
				}), mock.Anything).Return(nil)
				pr.On("WarningSummaries").Return(nil)
				pr.On("ResetResults", false).Return()
				pr.On("RestoreWarnings", mock.Anything).Return()
				pr.On("SetMessage", mock.Anything, "pull resources").Return()
				sw.On("Process", mock.Anything, rw, mock.MatchedBy(func(job provisioning.Job) bool {
					return job.Spec.Pull != nil && !job.Spec.Pull.Incremental
				}), pr).Return(nil)
				pr.On("SetMessage", mock.Anything, "clean namespace").Return()
				nc.On("Clean", mock.Anything, "test-namespace", pr).Return(nil)
			},
			expectedError: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exportWorker := jobs.NewMockWorker(t)
			syncWorker := jobs.NewMockWorker(t)
			progressRecorder := jobs.NewMockJobProgressRecorder(t)
			readerWriter := repository.NewMockRepository(t)
			mockNamespaceCleaner := NewMockNamespaceCleaner(t)

			if tt.setupMocks != nil {
				tt.setupMocks(mockNamespaceCleaner, exportWorker, syncWorker, progressRecorder, readerWriter)
			}

			migrator := NewMigrationWorker(mockNamespaceCleaner, &fakeTakeoverMarker{}, exportWorker, syncWorker)

			var migrateOptions provisioning.MigrateJobOptions
			if tt.name == "should pass migrate options to export job" {
				migrateOptions = provisioning.MigrateJobOptions{
					Message: "test migration message",
				}
			}

			migrateJob := provisioning.Job{
				Spec: provisioning.JobSpec{
					Migrate: &migrateOptions,
				},
			}
			err := migrator.migrate(t.Context(), readerWriter, migrateJob, progressRecorder)

			if tt.expectedError != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), tt.expectedError)
			} else {
				require.NoError(t, err)
			}

			mock.AssertExpectationsForObjects(t, mockNamespaceCleaner, exportWorker, syncWorker, progressRecorder, readerWriter)
		})
	}
}

func TestMigrationWorker_BranchMigration(t *testing.T) {
	gitInstanceRepo := func(branch string) *provisioning.Repository {
		return &provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "test-ns"},
			Spec: provisioning.RepositorySpec{
				Type: provisioning.GitRepositoryType,
				Git:  &provisioning.GitRepositoryConfig{Branch: branch},
				Sync: provisioning.SyncOptions{Target: provisioning.SyncTargetTypeInstance},
			},
		}
	}

	t.Run("migrating to a non-default branch exports to that branch, skips pull, and deletes migrated resources", func(t *testing.T) {
		exportWorker := jobs.NewMockWorker(t)
		syncWorker := jobs.NewMockWorker(t)
		pr := jobs.NewMockJobProgressRecorder(t)
		repo := repository.NewMockRepository(t)
		nc := NewMockNamespaceCleaner(t)

		repo.On("Config").Return(gitInstanceRepo("main"))
		pr.On("SetMessage", mock.Anything, mock.Anything).Return()
		pr.On("StrictMaxErrors", 1).Return()

		// Export must target the feature branch.
		exportWorker.On("Process", mock.Anything, repo, mock.MatchedBy(func(job provisioning.Job) bool {
			return job.Spec.Push != nil && job.Spec.Push.Branch == "feature-x"
		}), mock.Anything).Return(nil)

		// The migrated resources are deleted from the instance.
		nc.On("Clean", mock.Anything, "test-ns", pr).Return(nil)

		// syncWorker.Process must NOT be called: mockery fails the test on any
		// unexpected call, so the absence of an expectation asserts the pull is skipped.

		migrator := NewMigrationWorker(nc, &fakeTakeoverMarker{}, exportWorker, syncWorker)
		err := migrator.migrate(t.Context(), repo, provisioning.Job{Spec: provisioning.JobSpec{
			Migrate: &provisioning.MigrateJobOptions{Branch: "feature-x"},
		}}, pr)
		require.NoError(t, err)

		syncWorker.AssertNotCalled(t, "Process", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("selective branch migration on a folder repo deletes only the migrated resources", func(t *testing.T) {
		exportWorker := jobs.NewMockWorker(t)
		syncWorker := jobs.NewMockWorker(t)
		pr := jobs.NewMockJobProgressRecorder(t)
		repo := repository.NewMockRepository(t)
		nc := NewMockNamespaceCleaner(t)

		// Selective migration is only valid on folder/folderless targets (instance
		// requires migrating everything).
		repo.On("Config").Return(&provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "test-ns"},
			Spec: provisioning.RepositorySpec{
				Type: provisioning.GitRepositoryType,
				Git:  &provisioning.GitRepositoryConfig{Branch: "main"},
				Sync: provisioning.SyncOptions{Target: provisioning.SyncTargetTypeFolder},
			},
		})
		pr.On("SetMessage", mock.Anything, mock.Anything).Return()
		pr.On("StrictMaxErrors", 1).Return()
		pr.On("Record", mock.Anything, mock.Anything).Return()

		dashGVK := schema.GroupVersionKind{Group: "dashboard.grafana.app", Version: "v1", Kind: "Dashboard"}
		folderGVK := resources.FolderKind

		exportWorker.On("Process", mock.Anything, repo, mock.MatchedBy(func(job provisioning.Job) bool {
			return job.Spec.Push != nil && job.Spec.Push.Branch == "feature-x" && len(job.Spec.Push.Resources) == 2
		}), mock.Anything).Run(func(args mock.Arguments) {
			collector := args.Get(3).(jobs.JobProgressRecorder)
			ctx := args.Get(0).(context.Context)
			collector.Record(ctx, jobs.NewGVKResult("dash-1", dashGVK).WithAction(repository.FileActionCreated).Build())
			collector.Record(ctx, jobs.NewGVKResult("dash-2", dashGVK).WithAction(repository.FileActionCreated).Build())
			// A folder emitted for path scaffolding must NOT be deleted.
			collector.Record(ctx, jobs.NewGVKResult("folder-1", folderGVK).WithAction(repository.FileActionCreated).Build())
		}).Return(nil)

		// Only the two migrated dashboards are deleted; the folder is excluded and
		// the full namespace clean is never used.
		nc.On("CleanResources", mock.Anything, "test-ns", mock.MatchedBy(func(refs []provisioning.ResourceRef) bool {
			if len(refs) != 2 {
				return false
			}
			names := map[string]bool{}
			for _, r := range refs {
				names[r.Name] = true
			}
			return names["dash-1"] && names["dash-2"]
		}), pr).Return(nil)

		migrator := NewMigrationWorker(nc, &fakeTakeoverMarker{}, exportWorker, syncWorker)
		err := migrator.migrate(t.Context(), repo, provisioning.Job{Spec: provisioning.JobSpec{
			Migrate: &provisioning.MigrateJobOptions{
				Branch: "feature-x",
				Resources: []provisioning.ResourceRef{
					{Name: "dash-1", Kind: "Dashboard", Group: "dashboard.grafana.app"},
					{Name: "dash-2", Kind: "Dashboard", Group: "dashboard.grafana.app"},
				},
			},
		}}, pr)
		require.NoError(t, err)

		syncWorker.AssertNotCalled(t, "Process", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
		nc.AssertNotCalled(t, "Clean", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("full branch migration on a folder repo deletes the migrated resources without a namespace clean", func(t *testing.T) {
		exportWorker := jobs.NewMockWorker(t)
		syncWorker := jobs.NewMockWorker(t)
		pr := jobs.NewMockJobProgressRecorder(t)
		repo := repository.NewMockRepository(t)
		nc := NewMockNamespaceCleaner(t)

		repo.On("Config").Return(&provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "test-ns"},
			Spec: provisioning.RepositorySpec{
				Type: provisioning.GitRepositoryType,
				Git:  &provisioning.GitRepositoryConfig{Branch: "main"},
				Sync: provisioning.SyncOptions{Target: provisioning.SyncTargetTypeFolder},
			},
		})
		pr.On("SetMessage", mock.Anything, mock.Anything).Return()
		pr.On("StrictMaxErrors", 1).Return()
		pr.On("Record", mock.Anything, mock.Anything).Return()

		dashGVK := schema.GroupVersionKind{Group: "dashboard.grafana.app", Version: "v1", Kind: "Dashboard"}
		folderGVK := resources.FolderKind

		// Full migration: no explicit resource list, so everything unmanaged is exported.
		exportWorker.On("Process", mock.Anything, repo, mock.MatchedBy(func(job provisioning.Job) bool {
			return job.Spec.Push != nil && job.Spec.Push.Branch == "feature-x" && len(job.Spec.Push.Resources) == 0
		}), mock.Anything).Run(func(args mock.Arguments) {
			collector := args.Get(3).(jobs.JobProgressRecorder)
			ctx := args.Get(0).(context.Context)
			collector.Record(ctx, jobs.NewGVKResult("dash-1", dashGVK).WithAction(repository.FileActionCreated).Build())
			collector.Record(ctx, jobs.NewGVKResult("folder-1", folderGVK).WithAction(repository.FileActionCreated).Build())
		}).Return(nil)

		// The exported (non-folder) resources are deleted so they return as managed
		// on merge; the folder is excluded and the full namespace clean is not used.
		nc.On("CleanResources", mock.Anything, "test-ns", mock.MatchedBy(func(refs []provisioning.ResourceRef) bool {
			return len(refs) == 1 && refs[0].Name == "dash-1"
		}), pr).Return(nil)

		migrator := NewMigrationWorker(nc, &fakeTakeoverMarker{}, exportWorker, syncWorker)
		err := migrator.migrate(t.Context(), repo, provisioning.Job{Spec: provisioning.JobSpec{
			Migrate: &provisioning.MigrateJobOptions{Branch: "feature-x"},
		}}, pr)
		require.NoError(t, err)

		syncWorker.AssertNotCalled(t, "Process", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
		nc.AssertNotCalled(t, "Clean", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("full branch migration on a folderless repo deletes the migrated resources without a namespace clean", func(t *testing.T) {
		exportWorker := jobs.NewMockWorker(t)
		syncWorker := jobs.NewMockWorker(t)
		pr := jobs.NewMockJobProgressRecorder(t)
		repo := repository.NewMockRepository(t)
		nc := NewMockNamespaceCleaner(t)

		repo.On("Config").Return(&provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "test-ns"},
			Spec: provisioning.RepositorySpec{
				Type: provisioning.GitRepositoryType,
				Git:  &provisioning.GitRepositoryConfig{Branch: "main"},
				Sync: provisioning.SyncOptions{Target: provisioning.SyncTargetTypeFolderless},
			},
		})
		pr.On("SetMessage", mock.Anything, mock.Anything).Return()
		pr.On("StrictMaxErrors", 1).Return()
		pr.On("Record", mock.Anything, mock.Anything).Return()

		dashGVK := schema.GroupVersionKind{Group: "dashboard.grafana.app", Version: "v1", Kind: "Dashboard"}
		folderGVK := resources.FolderKind

		// Full migration: no explicit resource list, so everything unmanaged is exported.
		exportWorker.On("Process", mock.Anything, repo, mock.MatchedBy(func(job provisioning.Job) bool {
			return job.Spec.Push != nil && job.Spec.Push.Branch == "feature-x" && len(job.Spec.Push.Resources) == 0
		}), mock.Anything).Run(func(args mock.Arguments) {
			collector := args.Get(3).(jobs.JobProgressRecorder)
			ctx := args.Get(0).(context.Context)
			collector.Record(ctx, jobs.NewGVKResult("dash-1", dashGVK).WithAction(repository.FileActionCreated).Build())
			collector.Record(ctx, jobs.NewGVKResult("folder-1", folderGVK).WithAction(repository.FileActionCreated).Build())
		}).Return(nil)

		// The exported (non-folder) resources are deleted so they return as managed
		// on merge; the folder is excluded and the full namespace clean is not used.
		nc.On("CleanResources", mock.Anything, "test-ns", mock.MatchedBy(func(refs []provisioning.ResourceRef) bool {
			return len(refs) == 1 && refs[0].Name == "dash-1"
		}), pr).Return(nil)

		migrator := NewMigrationWorker(nc, &fakeTakeoverMarker{}, exportWorker, syncWorker)
		err := migrator.migrate(t.Context(), repo, provisioning.Job{Spec: provisioning.JobSpec{
			Migrate: &provisioning.MigrateJobOptions{Branch: "feature-x"},
		}}, pr)
		require.NoError(t, err)

		syncWorker.AssertNotCalled(t, "Process", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
		nc.AssertNotCalled(t, "Clean", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("migrating to the configured branch keeps the pull/takeover flow", func(t *testing.T) {
		exportWorker := jobs.NewMockWorker(t)
		syncWorker := jobs.NewMockWorker(t)
		pr := jobs.NewMockJobProgressRecorder(t)
		repo := repository.NewMockRepository(t)
		nc := NewMockNamespaceCleaner(t)

		repo.On("Config").Return(gitInstanceRepo("main"))
		pr.On("SetMessage", mock.Anything, mock.Anything).Return()
		pr.On("StrictMaxErrors", 1).Return()
		pr.On("WarningSummaries").Return(nil)
		pr.On("ResetResults", false).Return()
		pr.On("RestoreWarnings", mock.Anything).Return()

		exportWorker.On("Process", mock.Anything, repo, mock.MatchedBy(func(job provisioning.Job) bool {
			return job.Spec.Push != nil && job.Spec.Push.Branch == "main"
		}), mock.Anything).Return(nil)
		syncWorker.On("Process", mock.Anything, repo, mock.MatchedBy(func(job provisioning.Job) bool {
			return job.Spec.Pull != nil && !job.Spec.Pull.Incremental
		}), pr).Return(nil)
		nc.On("Clean", mock.Anything, "test-ns", pr).Return(nil)

		migrator := NewMigrationWorker(nc, &fakeTakeoverMarker{}, exportWorker, syncWorker)
		err := migrator.migrate(t.Context(), repo, provisioning.Job{Spec: provisioning.JobSpec{
			Migrate: &provisioning.MigrateJobOptions{Branch: "main"},
		}}, pr)
		require.NoError(t, err)
	})
}

func TestMigrationWorker_SkipResourceDeletion(t *testing.T) {
	instanceRepo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "test-ns"},
		Spec: provisioning.RepositorySpec{
			Type: provisioning.GitRepositoryType,
			Git:  &provisioning.GitRepositoryConfig{Branch: "main"},
			Sync: provisioning.SyncOptions{Target: provisioning.SyncTargetTypeInstance},
		},
	}
	folderRepo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "test-ns"},
		Spec: provisioning.RepositorySpec{
			Type: provisioning.GitRepositoryType,
			Git:  &provisioning.GitRepositoryConfig{Branch: "main"},
			Sync: provisioning.SyncOptions{Target: provisioning.SyncTargetTypeFolder},
		},
	}

	t.Run("instance migration with SkipResourceDeletion does not delete the migrated resources", func(t *testing.T) {
		exportWorker := jobs.NewMockWorker(t)
		syncWorker := jobs.NewMockWorker(t)
		pr := jobs.NewMockJobProgressRecorder(t)
		repo := repository.NewMockRepository(t)
		nc := NewMockNamespaceCleaner(t)

		repo.On("Config").Return(instanceRepo)
		pr.On("SetMessage", mock.Anything, mock.Anything).Return()
		pr.On("StrictMaxErrors", 1).Return()
		pr.On("WarningSummaries").Return(nil)
		pr.On("ResetResults", false).Return()
		pr.On("RestoreWarnings", mock.Anything).Return()

		exportWorker.On("Process", mock.Anything, repo, mock.MatchedBy(func(job provisioning.Job) bool {
			return job.Spec.Push != nil
		}), mock.Anything).Return(nil)
		syncWorker.On("Process", mock.Anything, repo, mock.MatchedBy(func(job provisioning.Job) bool {
			return job.Spec.Pull != nil
		}), pr).Return(nil)

		migrator := NewMigrationWorker(nc, &fakeTakeoverMarker{}, exportWorker, syncWorker)
		err := migrator.migrate(t.Context(), repo, provisioning.Job{Spec: provisioning.JobSpec{
			Migrate: &provisioning.MigrateJobOptions{SkipResourceDeletion: true},
		}}, pr)
		require.NoError(t, err)
		nc.AssertNotCalled(t, "Clean", mock.Anything, mock.Anything, mock.Anything)
	})

	// A folder branch migration normally deletes the exported resources; with
	// SkipResourceDeletion it exports to the branch but deletes nothing.
	t.Run("folder branch migration with SkipResourceDeletion does not delete exported resources", func(t *testing.T) {
		exportWorker := jobs.NewMockWorker(t)
		syncWorker := jobs.NewMockWorker(t)
		pr := jobs.NewMockJobProgressRecorder(t)
		repo := repository.NewMockRepository(t)
		nc := NewMockNamespaceCleaner(t)

		repo.On("Config").Return(folderRepo)
		pr.On("SetMessage", mock.Anything, mock.Anything).Return()
		pr.On("StrictMaxErrors", 1).Return()

		exportWorker.On("Process", mock.Anything, repo, mock.MatchedBy(func(job provisioning.Job) bool {
			return job.Spec.Push != nil && job.Spec.Push.Branch == "feature-x"
		}), mock.Anything).Return(nil)

		migrator := NewMigrationWorker(nc, &fakeTakeoverMarker{}, exportWorker, syncWorker)
		err := migrator.migrate(t.Context(), repo, provisioning.Job{Spec: provisioning.JobSpec{
			Migrate: &provisioning.MigrateJobOptions{Branch: "feature-x", SkipResourceDeletion: true},
		}}, pr)
		require.NoError(t, err)
		syncWorker.AssertNotCalled(t, "Process", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
		nc.AssertNotCalled(t, "CleanResources", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	})
}

func TestMigrationWorker_CommitMessagePrecedence(t *testing.T) {
	tests := []struct {
		name        string
		specMessage string
		optsMessage string
		wantSpec    string
		wantOpts    string
	}{
		{
			name:        "JobSpec.Message propagated to inner export job",
			specMessage: "from job spec",
			optsMessage: "from options",
			wantSpec:    "from job spec",
			wantOpts:    "from options",
		},
		{
			name:        "options message preserved when JobSpec.Message empty",
			specMessage: "",
			optsMessage: "from options",
			wantSpec:    "",
			wantOpts:    "from options",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exportWorker := jobs.NewMockWorker(t)
			syncWorker := jobs.NewMockWorker(t)
			pr := jobs.NewMockJobProgressRecorder(t)
			repo := repository.NewMockRepository(t)
			nc := NewMockNamespaceCleaner(t)

			repo.On("Config").Return(&provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "test-ns"},
				Spec:       provisioning.RepositorySpec{Sync: provisioning.SyncOptions{Target: provisioning.SyncTargetTypeInstance}},
			})
			pr.On("SetMessage", mock.Anything, mock.Anything).Return()
			pr.On("StrictMaxErrors", 1).Return()
			pr.On("WarningSummaries").Return(nil)
			pr.On("ResetResults", false).Return()
			pr.On("RestoreWarnings", mock.Anything).Return()

			exportWorker.On("Process", mock.Anything, repo, mock.MatchedBy(func(job provisioning.Job) bool {
				return job.Spec.Message == tt.wantSpec &&
					job.Spec.Push != nil &&
					job.Spec.Push.Message == tt.wantOpts
			}), mock.Anything).Return(nil)
			syncWorker.On("Process", mock.Anything, repo, mock.Anything, pr).Return(nil)
			nc.On("Clean", mock.Anything, "test-ns", pr).Return(nil)

			migrator := NewMigrationWorker(nc, &fakeTakeoverMarker{}, exportWorker, syncWorker)
			job := provisioning.Job{
				Spec: provisioning.JobSpec{
					Message: tt.specMessage,
					Migrate: &provisioning.MigrateJobOptions{Message: tt.optsMessage},
				},
			}
			err := migrator.migrate(t.Context(), repo, job, pr)
			require.NoError(t, err)
		})
	}
}

func TestMigrationWorker_TakeoverAllowlist(t *testing.T) {
	testGVK := schema.GroupVersionKind{Group: "dashboard.grafana.app", Version: "v1", Kind: "Dashboard"}

	t.Run("export wraps progress recorder with collector that populates allowlist", func(t *testing.T) {
		exportWorker := jobs.NewMockWorker(t)
		syncWorker := jobs.NewMockWorker(t)
		pr := jobs.NewMockJobProgressRecorder(t)
		repo := repository.NewMockRepository(t)
		nc := NewMockNamespaceCleaner(t)

		repo.On("Config").Return(&provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "test-ns"},
			Spec:       provisioning.RepositorySpec{Sync: provisioning.SyncOptions{Target: provisioning.SyncTargetTypeInstance}},
		})
		pr.On("SetMessage", mock.Anything, mock.Anything).Return()
		pr.On("StrictMaxErrors", 1).Return()
		pr.On("WarningSummaries").Return(nil)
		pr.On("ResetResults", false).Return()
		pr.On("RestoreWarnings", mock.Anything).Return()

		pr.On("Record", mock.Anything, mock.Anything).Return()

		exportWorker.On("Process", mock.Anything, repo, mock.MatchedBy(func(job provisioning.Job) bool {
			return job.Spec.Push != nil
		}), mock.Anything).Run(func(args mock.Arguments) {
			collector, ok := args.Get(3).(jobs.JobProgressRecorder)
			require.True(t, ok, "export should receive a JobProgressRecorder (collector wrapper)")

			collector.Record(args.Get(0).(context.Context), jobs.NewGVKResult("dash-1", testGVK).
				WithAction(repository.FileActionCreated).Build())
			collector.Record(args.Get(0).(context.Context), jobs.NewGVKResult("dash-2", testGVK).
				WithAction(repository.FileActionCreated).Build())
		}).Return(nil)

		syncWorker.On("Process", mock.MatchedBy(func(ctx context.Context) bool {
			al := resources.TakeoverAllowlistFromContext(ctx)
			if al == nil {
				return false
			}
			return al.Contains(resources.ResourceIdentifier{Name: "dash-1", Group: "dashboard.grafana.app", Kind: "Dashboard"}) &&
				al.Contains(resources.ResourceIdentifier{Name: "dash-2", Group: "dashboard.grafana.app", Kind: "Dashboard"})
		}), repo, mock.MatchedBy(func(job provisioning.Job) bool {
			return job.Spec.Pull != nil
		}), pr).Return(nil)

		nc.On("Clean", mock.Anything, "test-ns", pr).Return(nil)

		migrator := NewMigrationWorker(nc, &fakeTakeoverMarker{}, exportWorker, syncWorker)
		err := migrator.migrate(t.Context(), repo, provisioning.Job{Spec: provisioning.JobSpec{Migrate: &provisioning.MigrateJobOptions{}}}, pr)
		require.NoError(t, err)
	})

	t.Run("allowlist is empty when export records no successful resources", func(t *testing.T) {
		exportWorker := jobs.NewMockWorker(t)
		syncWorker := jobs.NewMockWorker(t)
		pr := jobs.NewMockJobProgressRecorder(t)
		repo := repository.NewMockRepository(t)
		nc := NewMockNamespaceCleaner(t)

		repo.On("Config").Return(&provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "test-ns"},
			Spec:       provisioning.RepositorySpec{Sync: provisioning.SyncOptions{Target: provisioning.SyncTargetTypeInstance}},
		})
		pr.On("SetMessage", mock.Anything, mock.Anything).Return()
		pr.On("StrictMaxErrors", 1).Return()
		pr.On("WarningSummaries").Return(nil)
		pr.On("ResetResults", false).Return()
		pr.On("RestoreWarnings", mock.Anything).Return()

		exportWorker.On("Process", mock.Anything, repo, mock.MatchedBy(func(job provisioning.Job) bool {
			return job.Spec.Push != nil
		}), mock.Anything).Return(nil)

		syncWorker.On("Process", mock.MatchedBy(func(ctx context.Context) bool {
			al := resources.TakeoverAllowlistFromContext(ctx)
			return al != nil && !al.Contains(resources.ResourceIdentifier{Name: "any", Group: "any", Kind: "any"})
		}), repo, mock.MatchedBy(func(job provisioning.Job) bool {
			return job.Spec.Pull != nil
		}), pr).Return(nil)

		nc.On("Clean", mock.Anything, "test-ns", pr).Return(nil)

		migrator := NewMigrationWorker(nc, &fakeTakeoverMarker{}, exportWorker, syncWorker)
		err := migrator.migrate(t.Context(), repo, provisioning.Job{Spec: provisioning.JobSpec{Migrate: &provisioning.MigrateJobOptions{}}}, pr)
		require.NoError(t, err)
	})

	t.Run("only successfully exported resources appear in allowlist", func(t *testing.T) {
		exportWorker := jobs.NewMockWorker(t)
		syncWorker := jobs.NewMockWorker(t)
		pr := jobs.NewMockJobProgressRecorder(t)
		repo := repository.NewMockRepository(t)
		nc := NewMockNamespaceCleaner(t)

		repo.On("Config").Return(&provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "test-ns"},
			Spec:       provisioning.RepositorySpec{Sync: provisioning.SyncOptions{Target: provisioning.SyncTargetTypeInstance}},
		})
		pr.On("SetMessage", mock.Anything, mock.Anything).Return()
		pr.On("StrictMaxErrors", 1).Return()
		pr.On("WarningSummaries").Return(nil)
		pr.On("ResetResults", false).Return()
		pr.On("RestoreWarnings", mock.Anything).Return()

		pr.On("Record", mock.Anything, mock.Anything).Return()

		exportWorker.On("Process", mock.Anything, repo, mock.MatchedBy(func(job provisioning.Job) bool {
			return job.Spec.Push != nil
		}), mock.Anything).Run(func(args mock.Arguments) {
			collector := args.Get(3).(jobs.JobProgressRecorder)
			ctx := args.Get(0).(context.Context)

			collector.Record(ctx, jobs.NewGVKResult("dash-ok", testGVK).
				WithAction(repository.FileActionCreated).Build())
			collector.Record(ctx, jobs.NewGVKResult("dash-fail", testGVK).
				WithAction(repository.FileActionIgnored).
				WithError(errors.New("export failed")).Build())
		}).Return(nil)

		syncWorker.On("Process", mock.MatchedBy(func(ctx context.Context) bool {
			al := resources.TakeoverAllowlistFromContext(ctx)
			if al == nil {
				return false
			}
			hasOk := al.Contains(resources.ResourceIdentifier{Name: "dash-ok", Group: "dashboard.grafana.app", Kind: "Dashboard"})
			hasFail := al.Contains(resources.ResourceIdentifier{Name: "dash-fail", Group: "dashboard.grafana.app", Kind: "Dashboard"})
			return hasOk && !hasFail
		}), repo, mock.MatchedBy(func(job provisioning.Job) bool {
			return job.Spec.Pull != nil
		}), pr).Return(nil)

		nc.On("Clean", mock.Anything, "test-ns", pr).Return(nil)

		migrator := NewMigrationWorker(nc, &fakeTakeoverMarker{}, exportWorker, syncWorker)
		err := migrator.migrate(t.Context(), repo, provisioning.Job{Spec: provisioning.JobSpec{Migrate: &provisioning.MigrateJobOptions{}}}, pr)
		require.NoError(t, err)
	})
}

func TestMigrationWorker_SelectiveResources(t *testing.T) {
	selected := []provisioning.ResourceRef{
		{Name: "dash-1", Kind: "Dashboard", Group: "dashboard.grafana.app"},
		{Name: "dash-2", Kind: "Dashboard", Group: "dashboard.grafana.app"},
	}

	t.Run("forwards Resources to the inner export job", func(t *testing.T) {
		exportWorker := jobs.NewMockWorker(t)
		syncWorker := jobs.NewMockWorker(t)
		pr := jobs.NewMockJobProgressRecorder(t)
		repo := repository.NewMockRepository(t)
		nc := NewMockNamespaceCleaner(t)

		repo.On("Config").Return(&provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "test-ns"},
			Spec:       provisioning.RepositorySpec{Sync: provisioning.SyncOptions{Target: provisioning.SyncTargetTypeFolder}},
		})
		pr.On("SetMessage", mock.Anything, mock.Anything).Return()
		pr.On("StrictMaxErrors", 1).Return()
		pr.On("WarningSummaries").Return(nil)
		pr.On("ResetResults", false).Return()
		pr.On("RestoreWarnings", mock.Anything).Return()

		exportWorker.On("Process", mock.Anything, repo, mock.MatchedBy(func(job provisioning.Job) bool {
			if job.Spec.Push == nil {
				return false
			}
			if len(job.Spec.Push.Resources) != len(selected) {
				return false
			}
			for i := range selected {
				if job.Spec.Push.Resources[i] != selected[i] {
					return false
				}
			}
			return true
		}), mock.Anything).Return(nil)

		syncWorker.On("Process", mock.Anything, repo, mock.MatchedBy(func(job provisioning.Job) bool {
			return job.Spec.Pull != nil
		}), pr).Return(nil)

		migrator := NewMigrationWorker(nc, &fakeTakeoverMarker{}, exportWorker, syncWorker)
		err := migrator.migrate(t.Context(), repo, provisioning.Job{Spec: provisioning.JobSpec{Migrate: &provisioning.MigrateJobOptions{Resources: selected}}}, pr)
		require.NoError(t, err)
	})

	t.Run("rejects a selective migration on instance-target repos before doing any work", func(t *testing.T) {
		exportWorker := jobs.NewMockWorker(t)
		syncWorker := jobs.NewMockWorker(t)
		pr := jobs.NewMockJobProgressRecorder(t)
		repo := repository.NewMockRepository(t)
		nc := NewMockNamespaceCleaner(t)

		repo.On("Config").Return(&provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "test-ns"},
			Spec:       provisioning.RepositorySpec{Sync: provisioning.SyncOptions{Target: provisioning.SyncTargetTypeInstance}},
		})

		// The migration is rejected up front, so nothing runs: no export, pull, or
		// cleanup. mockery fails the test if any of those are called, since no
		// expectations are registered for them.
		migrator := NewMigrationWorker(nc, &fakeTakeoverMarker{}, exportWorker, syncWorker)
		err := migrator.migrate(t.Context(), repo, provisioning.Job{Spec: provisioning.JobSpec{Migrate: &provisioning.MigrateJobOptions{Resources: selected}}}, pr)
		require.Error(t, err)
		require.ErrorContains(t, err, "Instance repositories should only migrate all resources")
	})
}

// A kind that a manifest adds after the export has no copy in the repository, so the cleanup
// must not see it.
func TestMigrationWorker_CleanupSeesTheKindsOfTheExport(t *testing.T) {
	supportedResourceProvider := resources.NewSupportedResourceProvider(nil)
	factory := resources.NewClientFactory(nil, supportedResourceProvider)
	supported := func(ctx context.Context) []resources.SupportedResource {
		clients, err := factory.Clients(ctx, "test-ns")
		require.NoError(t, err)
		return clients.SupportedResources()
	}
	enabled := true
	widgetManifest := []*app.ManifestData{{Group: "example.ext.grafana.app", Versions: []app.ManifestVersion{{
		Name: "v1", Served: true,
		Kinds: []app.ManifestVersionKind{{
			Kind: "Widget", Scope: "Namespaced",
			Extensions: &app.ManifestVersionKindExtensions{Provisioning: &app.ManifestVersionKindProvisioning{Enabled: &enabled}},
		}},
	}}}}

	exportWorker := jobs.NewMockWorker(t)
	pr := jobs.NewMockJobProgressRecorder(t)
	repo := repository.NewMockRepository(t)
	nc := NewMockNamespaceCleaner(t)

	repo.On("Config").Return(&provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "test-ns"},
		Spec: provisioning.RepositorySpec{
			Type: provisioning.GitRepositoryType,
			Git:  &provisioning.GitRepositoryConfig{Branch: "main"},
			Sync: provisioning.SyncOptions{Target: provisioning.SyncTargetTypeInstance},
		},
	})
	pr.On("SetMessage", mock.Anything, mock.Anything).Return()
	pr.On("StrictMaxErrors", 1).Return()

	var exported, cleaned []resources.SupportedResource
	exportWorker.On("Process", mock.Anything, repo, mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		exported = supported(args.Get(0).(context.Context))
		supportedResourceProvider.Update(widgetManifest)
	}).Return(nil)
	nc.On("Clean", mock.Anything, "test-ns", pr).Run(func(args mock.Arguments) {
		cleaned = supported(args.Get(0).(context.Context))
	}).Return(nil)

	migrator := NewMigrationWorker(nc, &fakeTakeoverMarker{}, exportWorker, jobs.NewMockWorker(t))
	err := migrator.migrate(t.Context(), repo, provisioning.Job{Spec: provisioning.JobSpec{
		Migrate: &provisioning.MigrateJobOptions{Branch: "feature-x"},
	}}, pr)
	require.NoError(t, err)

	require.Equal(t, exported, cleaned)
	require.Len(t, supportedResourceProvider.Get(), len(exported)+1, "the provider did get the new kind")
}

func TestMigrationWorker_ExportWarningsAreRestoredAfterThePull(t *testing.T) {
	for _, tt := range []struct {
		name    string
		pullErr error
	}{
		{name: "pull succeeds"},
		{name: "pull fails", pullErr: errors.New("sync failed")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			exportWorker := jobs.NewMockWorker(t)
			syncWorker := jobs.NewMockWorker(t)
			pr := jobs.NewMockJobProgressRecorder(t)
			repo := repository.NewMockRepository(t)
			nc := NewMockNamespaceCleaner(t)

			repo.On("Config").Return(&provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "test-ns"},
				Spec:       provisioning.RepositorySpec{Sync: provisioning.SyncOptions{Target: provisioning.SyncTargetTypeFolder}},
			})

			exportWarnings := []provisioning.JobResourceSummary{{Group: "folder.grafana.app", Kind: "Folder", Warning: 1, Warnings: []string{"skipped"}}}
			var calls []string
			pr.On("SetMessage", mock.Anything, mock.Anything).Return()
			pr.On("StrictMaxErrors", 1).Return()
			pr.On("WarningSummaries").Run(func(mock.Arguments) { calls = append(calls, "warnings") }).Return(exportWarnings)
			pr.On("ResetResults", false).Run(func(mock.Arguments) { calls = append(calls, "reset") }).Return()
			pr.On("RestoreWarnings", exportWarnings).Run(func(mock.Arguments) { calls = append(calls, "restore") }).Return()

			exportWorker.On("Process", mock.Anything, repo, mock.Anything, mock.Anything).Return(nil)
			syncWorker.On("Process", mock.Anything, repo, mock.Anything, pr).
				Run(func(mock.Arguments) { calls = append(calls, "pull") }).Return(tt.pullErr)

			migrator := NewMigrationWorker(nc, &fakeTakeoverMarker{}, exportWorker, syncWorker)
			job := provisioning.Job{Spec: provisioning.JobSpec{Migrate: &provisioning.MigrateJobOptions{}}}
			err := migrator.migrate(t.Context(), repo, job, pr)
			if tt.pullErr != nil {
				require.ErrorIs(t, err, tt.pullErr)
			} else {
				require.NoError(t, err)
			}

			// The pull sets the repository status from the same recorder, so it must run
			// without the export warnings.
			require.Equal(t, []string{"warnings", "reset", "pull", "restore"}, calls)
		})
	}
}
