package export

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	v0alpha1 "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
	mock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8testing "k8s.io/client-go/testing"
)

func TestExportFolders(t *testing.T) {
	tests := []struct {
		name           string
		reactorFunc    func(action k8testing.Action) (bool, runtime.Object, error)
		expectedError  string
		setupProgress  func(progress *jobs.MockJobProgressRecorder)
		setupResources func(repoResources *resources.MockRepositoryResources)
	}{
		{
			name: "list folders error",
			reactorFunc: func(action k8testing.Action) (bool, runtime.Object, error) {
				return true, nil, fmt.Errorf("failed to list folders")
			},
			expectedError: "load folder tree: error executing list: failed to list folders",
			setupProgress: func(progress *jobs.MockJobProgressRecorder) {
				progress.On("SetMessage", mock.Anything, mock.Anything).Return()
			},
			setupResources: func(repoResources *resources.MockRepositoryResources) {
			},
		},
		{
			name: "too many folders",
			reactorFunc: func(action k8testing.Action) (bool, runtime.Object, error) {
				list := &metav1.PartialObjectMetadataList{
					TypeMeta: metav1.TypeMeta{
						APIVersion: resources.FolderResource.GroupVersion().String(),
						Kind:       "FolderList",
					},
					Items: make([]metav1.PartialObjectMetadata, resources.MaxNumberOfFolders+1),
				}
				for i := 0; i <= resources.MaxNumberOfFolders; i++ {
					list.Items[i] = metav1.PartialObjectMetadata{
						TypeMeta: metav1.TypeMeta{
							APIVersion: resources.FolderResource.GroupVersion().String(),
							Kind:       "Folder",
						},
						ObjectMeta: metav1.ObjectMeta{
							Name: fmt.Sprintf("folder-%d", i),
						},
					}
				}
				return true, list, nil
			},
			expectedError: "load folder tree: too many folders",
			setupProgress: func(progress *jobs.MockJobProgressRecorder) {
				progress.On("SetMessage", mock.Anything, mock.Anything).Return()
			},
			setupResources: func(repoResources *resources.MockRepositoryResources) {
			},
		},
		{
			name: "ensure folder tree error",
			reactorFunc: func(action k8testing.Action) (bool, runtime.Object, error) {
				// Return empty list to get past the folder loading
				return true, &metav1.PartialObjectMetadataList{}, nil
			},
			expectedError: "write folders to repository: failed to ensure folder tree",
			setupProgress: func(progress *jobs.MockJobProgressRecorder) {
				progress.On("SetMessage", mock.Anything, mock.Anything).Return()
			},
			setupResources: func(repoResources *resources.MockRepositoryResources) {
				repoResources.On("EnsureFolderTreeExists", mock.Anything, mock.Anything, mock.MatchedBy(func(opts resources.EnsureFolderTreeExistsOptions) bool {
					return opts.Ref == "feature/branch" && opts.Path == "grafana"
				})).Return(fmt.Errorf("failed to ensure folder tree"))
			},
		},
		{
			name: "successful folder migration",
			reactorFunc: func(action k8testing.Action) (bool, runtime.Object, error) {
				list := &metav1.PartialObjectMetadataList{
					TypeMeta: metav1.TypeMeta{
						APIVersion: resources.FolderResource.GroupVersion().String(),
						Kind:       "FolderList",
					},
					Items: []metav1.PartialObjectMetadata{
						{
							TypeMeta: metav1.TypeMeta{
								APIVersion: resources.FolderResource.GroupVersion().String(),
								Kind:       "Folder",
							},
							ObjectMeta: metav1.ObjectMeta{
								Name: "folder-1",
								Annotations: map[string]string{
									"folder.grafana.app/uid": "folder-1-uid",
								},
							},
						},
						{
							TypeMeta: metav1.TypeMeta{
								APIVersion: resources.FolderResource.GroupVersion().String(),
								Kind:       "Folder",
							},
							ObjectMeta: metav1.ObjectMeta{
								Name: "folder-2",
								Annotations: map[string]string{
									"folder.grafana.app/uid": "folder-2-uid",
								},
							},
						},
					},
				}
				return true, list, nil
			},
			expectedError: "",
			setupProgress: func(progress *jobs.MockJobProgressRecorder) {
				progress.On("SetMessage", mock.Anything, "read folder tree from API server").Return()
				progress.On("SetMessage", mock.Anything, "write folders to repository").Return()
				progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
					return result.Name() == "folder-1-uid" && result.Action() == repository.FileActionCreated
				})).Return()
				progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
					return result.Name() == "folder-2-uid" && result.Action() == repository.FileActionCreated
				})).Return()
				progress.On("TooManyErrors").Return(nil)
				progress.On("TooManyErrors").Return(nil)
			},
			setupResources: func(repoResources *resources.MockRepositoryResources) {
				repoResources.On("EnsureFolderTreeExists", mock.Anything, mock.MatchedBy(func(tree resources.FolderTree) bool {
					return tree.Count() == 2
				}), mock.MatchedBy(func(opts resources.EnsureFolderTreeExistsOptions) bool {
					require.Equal(t, "feature/branch", opts.Ref)
					require.Equal(t, "grafana", opts.Path)
					require.NoError(t, opts.OnFolder(resources.Folder{ID: "folder-1-uid", Path: "grafana/folder-1"}, true, time.Time{}, nil))
					require.NoError(t, opts.OnFolder(resources.Folder{ID: "folder-2-uid", Path: "grafana/folder-2"}, true, time.Time{}, nil))

					return true
				})).Return(nil)
			},
		},
		{
			name: "folder that the repository already holds is recorded as already in the repository",
			reactorFunc: func(action k8testing.Action) (bool, runtime.Object, error) {
				list := &metav1.PartialObjectMetadataList{
					TypeMeta: metav1.TypeMeta{
						APIVersion: resources.FolderResource.GroupVersion().String(),
						Kind:       "FolderList",
					},
					Items: []metav1.PartialObjectMetadata{
						{
							TypeMeta: metav1.TypeMeta{
								APIVersion: resources.FolderResource.GroupVersion().String(),
								Kind:       "Folder",
							},
							ObjectMeta: metav1.ObjectMeta{
								Name: "folder-1",
								Annotations: map[string]string{
									"folder.grafana.app/uid": "folder-1-uid",
								},
							},
						},
					},
				}
				return true, list, nil
			},
			expectedError: "",
			setupProgress: func(progress *jobs.MockJobProgressRecorder) {
				progress.On("SetMessage", mock.Anything, "read folder tree from API server").Return()
				progress.On("SetMessage", mock.Anything, "write folders to repository").Return()
				progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
					return result.Name() == "folder-1-uid" && result.Action() == repository.FileActionIgnored && result.Reason() == v0alpha1.ReasonAlreadyInRepository
				})).Return()
				progress.On("TooManyErrors").Return(nil)
			},
			setupResources: func(repoResources *resources.MockRepositoryResources) {
				repoResources.On("EnsureFolderTreeExists", mock.Anything, mock.Anything, mock.MatchedBy(func(opts resources.EnsureFolderTreeExistsOptions) bool {
					require.NoError(t, opts.OnFolder(resources.Folder{ID: "folder-1-uid", Path: "grafana/folder-1"}, false, time.Time{}, nil))
					return true
				})).Return(nil)
			},
		},
		{
			name: "successful folder migration with resource export errors",
			reactorFunc: func(action k8testing.Action) (bool, runtime.Object, error) {
				list := &metav1.PartialObjectMetadataList{
					TypeMeta: metav1.TypeMeta{
						APIVersion: resources.FolderResource.GroupVersion().String(),
						Kind:       "FolderList",
					},
					Items: []metav1.PartialObjectMetadata{
						{
							TypeMeta: metav1.TypeMeta{
								APIVersion: resources.FolderResource.GroupVersion().String(),
								Kind:       "Folder",
							},
							ObjectMeta: metav1.ObjectMeta{
								Name: "folder-1",
								Annotations: map[string]string{
									"folder.grafana.app/uid": "folder-1-uid",
								},
							},
						},
						{
							TypeMeta: metav1.TypeMeta{
								APIVersion: resources.FolderResource.GroupVersion().String(),
								Kind:       "Folder",
							},
							ObjectMeta: metav1.ObjectMeta{
								Name: "folder-2",
								Annotations: map[string]string{
									"folder.grafana.app/uid": "folder-2-uid",
								},
							},
						},
					},
				}
				return true, list, nil
			},
			expectedError: "",
			setupProgress: func(progress *jobs.MockJobProgressRecorder) {
				progress.On("SetMessage", mock.Anything, "read folder tree from API server").Return()
				progress.On("SetMessage", mock.Anything, "write folders to repository").Return()
				progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
					return result.Name() == "folder-1-uid" && result.Action() == repository.FileActionCreated && result.Error() != nil && result.Error().Error() == "creating folder folder-1-uid at path grafana/folder-1: didn't work"
				})).Return()
				progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
					return result.Name() == "folder-2-uid" && result.Action() == repository.FileActionCreated
				})).Return()
				progress.On("TooManyErrors").Return(nil)
				progress.On("TooManyErrors").Return(nil)
			},
			setupResources: func(repoResources *resources.MockRepositoryResources) {
				repoResources.On("EnsureFolderTreeExists", mock.Anything, mock.MatchedBy(func(tree resources.FolderTree) bool {
					return tree.Count() == 2
				}), mock.MatchedBy(func(opts resources.EnsureFolderTreeExistsOptions) bool {
					require.Equal(t, "feature/branch", opts.Ref)
					require.Equal(t, "grafana", opts.Path)
					require.NoError(t, opts.OnFolder(resources.Folder{ID: "folder-1-uid", Path: "grafana/folder-1"}, false, time.Time{}, errors.New("didn't work")))
					require.NoError(t, opts.OnFolder(resources.Folder{ID: "folder-2-uid", Path: "grafana/folder-2"}, true, time.Time{}, nil))

					return true
				})).Return(nil)
			},
		},
		{
			name: "too many errors",
			reactorFunc: func(action k8testing.Action) (bool, runtime.Object, error) {
				list := &metav1.PartialObjectMetadataList{
					TypeMeta: metav1.TypeMeta{
						APIVersion: resources.FolderResource.GroupVersion().String(),
						Kind:       "FolderList",
					},
					Items: []metav1.PartialObjectMetadata{
						{
							TypeMeta: metav1.TypeMeta{
								APIVersion: resources.FolderResource.GroupVersion().String(),
								Kind:       "Folder",
							},
							ObjectMeta: metav1.ObjectMeta{
								Name: "folder-1",
								Annotations: map[string]string{
									"folder.grafana.app/uid": "folder-1-uid",
								},
							},
						},
					},
				}
				return true, list, nil
			},
			expectedError: "write folders to repository: too many errors encountered",
			setupProgress: func(progress *jobs.MockJobProgressRecorder) {
				progress.On("SetMessage", mock.Anything, "read folder tree from API server").Return()
				progress.On("SetMessage", mock.Anything, "write folders to repository").Return()
				progress.On("Record", mock.Anything, mock.Anything).Return()
				progress.On("TooManyErrors").Return(fmt.Errorf("too many errors encountered"))
			},
			setupResources: func(repoResources *resources.MockRepositoryResources) {
				repoResources.On("EnsureFolderTreeExists", mock.Anything, mock.MatchedBy(func(tree resources.FolderTree) bool {
					return tree.Count() == 1
				}), mock.MatchedBy(func(opts resources.EnsureFolderTreeExistsOptions) bool {
					require.Equal(t, "feature/branch", opts.Ref)
					require.Equal(t, "grafana", opts.Path)
					require.Error(t, opts.OnFolder(resources.Folder{ID: "folder-1-uid", Path: "grafana/folder-1"}, true, time.Time{}, nil), "too many errors encountered")
					return true
				})).Return(fmt.Errorf("too many errors encountered"))
			},
		},
		{
			name: "successful nested folder migration",
			reactorFunc: func(action k8testing.Action) (bool, runtime.Object, error) {
				if action.GetResource() == resources.DashboardResource {
					// Return empty dashboard list
					return true, &metav1.PartialObjectMetadataList{
						TypeMeta: metav1.TypeMeta{
							APIVersion: resources.DashboardResource.GroupVersion().String(),
							Kind:       "FolderList",
						},
					}, nil
				}

				list := &metav1.PartialObjectMetadataList{
					TypeMeta: metav1.TypeMeta{
						APIVersion: resources.FolderResource.GroupVersion().String(),
						Kind:       "FolderList",
					},
					Items: []metav1.PartialObjectMetadata{
						{
							TypeMeta: metav1.TypeMeta{
								APIVersion: resources.FolderResource.GroupVersion().String(),
								Kind:       "Folder",
							},
							ObjectMeta: metav1.ObjectMeta{
								Name: "parent-folder",
							},
						},
						{
							TypeMeta: metav1.TypeMeta{
								APIVersion: resources.FolderResource.GroupVersion().String(),
								Kind:       "Folder",
							},
							ObjectMeta: metav1.ObjectMeta{
								Name: "child-folder",
								Annotations: map[string]string{
									"grafana.app/folder": "parent-folder",
								},
							},
						},
					},
				}
				return true, list, nil
			},
			expectedError: "",
			setupProgress: func(progress *jobs.MockJobProgressRecorder) {
				progress.On("SetMessage", mock.Anything, "read folder tree from API server").Return()
				progress.On("SetMessage", mock.Anything, "write folders to repository").Return()
				progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
					return result.Name() == "parent-folder" && result.Action() == repository.FileActionCreated
				})).Return()
				progress.On("Record", mock.Anything, mock.MatchedBy(func(result jobs.JobResourceResult) bool {
					return result.Name() == "child-folder" && result.Action() == repository.FileActionCreated
				})).Return()
				progress.On("TooManyErrors").Return(nil)
				progress.On("TooManyErrors").Return(nil)
			},
			setupResources: func(repoResources *resources.MockRepositoryResources) {
				repoResources.On("EnsureFolderTreeExists", mock.Anything, mock.MatchedBy(func(tree resources.FolderTree) bool {
					return tree.Count() == 2
				}), mock.MatchedBy(func(opts resources.EnsureFolderTreeExistsOptions) bool {
					require.Equal(t, "feature/branch", opts.Ref)
					require.Equal(t, "grafana", opts.Path)
					require.NoError(t, opts.OnFolder(resources.Folder{ID: "parent-folder", Path: "grafana/parent-folder"}, true, time.Time{}, nil))
					require.NoError(t, opts.OnFolder(resources.Folder{ID: "child-folder", Path: "grafana/parent-folder/child-folder"}, true, time.Time{}, nil))

					return true
				})).Return(nil)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scheme := runtime.NewScheme()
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
			fakeFolderClient := fakeDynamicClient.Resource(resources.FolderResource)
			fakeDynamicClient.PrependReactor("list", "folders", tt.reactorFunc)
			mockProgress := jobs.NewMockJobProgressRecorder(t)
			tt.setupProgress(mockProgress)

			repoResources := resources.NewMockRepositoryResources(t)
			tt.setupResources(repoResources)

			err := ExportFolders(t.Context(), v0alpha1.ExportJobOptions{
				Path:   "grafana",
				Branch: "feature/branch",
			}, fakeFolderClient, repoResources, mockProgress)

			if tt.expectedError != "" {
				require.EqualError(t, err, tt.expectedError)
			} else {
				require.NoError(t, err)
			}

			repoResources.AssertExpectations(t)
			mockProgress.AssertExpectations(t)
		})
	}
}

func TestFolderMetaAccessor(t *testing.T) {
	t.Run("should skip folders from another manager", func(t *testing.T) {
		obj := &unstructured.Unstructured{
			Object: map[string]interface{}{
				"metadata": map[string]interface{}{
					"name": "test-folder",
					"annotations": map[string]interface{}{
						"folder.grafana.app/uid": "test-folder-uid",
					},
				},
			},
		}
		meta, err := utils.MetaAccessor(obj)
		require.NoError(t, err)
		meta.SetManagerProperties(utils.ManagerProperties{
			Kind:        utils.ManagerKindRepo,
			Identity:    "other-manager",
			AllowsEdits: true,
			Suspended:   false,
		})
		fakeFolderClient := &mockDynamicInterface{
			items: []unstructured.Unstructured{*obj},
		}

		mockRepoResources := resources.NewMockRepositoryResources(t)
		mockRepoResources.On("EnsureFolderTreeExists", mock.Anything, mock.MatchedBy(func(tree resources.FolderTree) bool {
			return tree.Count() == 0 // Should be 0 since folder is managed by other manager
		}), mock.MatchedBy(func(opts resources.EnsureFolderTreeExistsOptions) bool {
			return opts.Ref == "feature/branch" && opts.Path == "grafana"
		})).Return(nil)

		progress := jobs.NewMockJobProgressRecorder(t)
		progress.On("SetMessage", mock.Anything, mock.Anything).Return().Twice()
		// No Record calls expected since folder should be skipped
		err = ExportFolders(t.Context(), v0alpha1.ExportJobOptions{
			Path:   "grafana",
			Branch: "feature/branch",
		}, fakeFolderClient, mockRepoResources, progress)

		require.NoError(t, err)

		mockRepoResources.AssertExpectations(t)
		progress.AssertExpectations(t)
	})
	t.Run("should skip if current repo is the manager", func(t *testing.T) {
		obj := &unstructured.Unstructured{
			Object: map[string]interface{}{
				"metadata": map[string]interface{}{
					"name": "test-folder",
					"annotations": map[string]interface{}{
						"folder.grafana.app/uid": "test-folder-uid",
					},
				},
			},
		}
		meta, err := utils.MetaAccessor(obj)
		require.NoError(t, err)
		meta.SetManagerProperties(utils.ManagerProperties{
			Kind:        utils.ManagerKindRepo,
			Identity:    "test-repo",
			AllowsEdits: true,
			Suspended:   false,
		})
		fakeFolderClient := &mockDynamicInterface{
			items: []unstructured.Unstructured{*obj},
		}

		mockRepoResources := resources.NewMockRepositoryResources(t)
		progress := jobs.NewMockJobProgressRecorder(t)
		progress.On("SetMessage", mock.Anything, mock.Anything).Return().Twice()
		mockRepoResources.On("EnsureFolderTreeExists", mock.Anything, mock.Anything, mock.MatchedBy(func(opts resources.EnsureFolderTreeExistsOptions) bool {
			return opts.Ref == "feature/branch" && opts.Path == "grafana"
		})).Return(nil)

		err = ExportFolders(t.Context(), v0alpha1.ExportJobOptions{
			Path:   "grafana",
			Branch: "feature/branch",
		}, fakeFolderClient, mockRepoResources, progress)

		require.NoError(t, err)
		mockRepoResources.AssertExpectations(t)
		progress.AssertExpectations(t)
	})
	t.Run("should fail with invalid meta accessor", func(t *testing.T) {
		t.Skip("skipping this test for now as we cannot make it invalid")

		obj := &unstructured.Unstructured{
			Object: map[string]interface{}{
				// make it invalid
			},
		}
		fakeFolderClient := &mockDynamicInterface{
			items: []unstructured.Unstructured{*obj},
		}

		mockRepoResources := resources.NewMockRepositoryResources(t)
		progress := jobs.NewMockJobProgressRecorder(t)
		progress.On("SetMessage", mock.Anything, mock.Anything).Return().Twice()
		err := ExportFolders(t.Context(), v0alpha1.ExportJobOptions{
			Path:   "grafana",
			Branch: "feature/branch",
		}, fakeFolderClient, mockRepoResources, progress)

		require.Error(t, err)
		require.Contains(t, err.Error(), "extract meta accessor")
		mockRepoResources.AssertExpectations(t)
		progress.AssertExpectations(t)
	})
	t.Run("should skip if managed by any other manager", func(t *testing.T) {
		obj := &unstructured.Unstructured{
			Object: map[string]interface{}{
				"metadata": map[string]interface{}{
					"name": "test-folder",
					"annotations": map[string]interface{}{
						"folder.grafana.app/uid": "test-folder-uid",
					},
				},
			},
		}
		meta, err := utils.MetaAccessor(obj)
		require.NoError(t, err)
		meta.SetManagerProperties(utils.ManagerProperties{
			Kind:        utils.ManagerKindTerraform,
			Identity:    "terraform-provisioning",
			AllowsEdits: false,
			Suspended:   false,
		})
		fakeFolderClient := &mockDynamicInterface{
			items: []unstructured.Unstructured{*obj},
		}

		mockRepoResources := resources.NewMockRepositoryResources(t)
		progress := jobs.NewMockJobProgressRecorder(t)
		progress.On("SetMessage", mock.Anything, mock.Anything).Return().Twice()
		mockRepoResources.On("EnsureFolderTreeExists", mock.Anything, mock.MatchedBy(func(tree resources.FolderTree) bool {
			return tree.Count() == 0 // Should be empty since folder was skipped
		}), mock.MatchedBy(func(opts resources.EnsureFolderTreeExistsOptions) bool {
			return opts.Ref == "feature/branch" && opts.Path == "grafana"
		})).Return(nil)

		err = ExportFolders(t.Context(), v0alpha1.ExportJobOptions{
			Path:   "grafana",
			Branch: "feature/branch",
		}, fakeFolderClient, mockRepoResources, progress)

		require.NoError(t, err)
		mockRepoResources.AssertExpectations(t)
		progress.AssertExpectations(t)
	})
	t.Run("should skip classic-managed folder that has no identity", func(t *testing.T) {
		// Classic shim kinds are reported as managed without an identity.
		// Such a folder must still be skipped, since it is owned elsewhere.
		obj := &unstructured.Unstructured{
			Object: map[string]interface{}{
				"metadata": map[string]interface{}{
					"name": "test-folder",
					"annotations": map[string]interface{}{
						"folder.grafana.app/uid": "test-folder-uid",
					},
				},
			},
		}
		meta, err := utils.MetaAccessor(obj)
		require.NoError(t, err)
		meta.SetManagerProperties(utils.ManagerProperties{
			Kind: utils.ManagerKindClassicAPI, //nolint:staticcheck
		})
		fakeFolderClient := &mockDynamicInterface{
			items: []unstructured.Unstructured{*obj},
		}

		mockRepoResources := resources.NewMockRepositoryResources(t)
		progress := jobs.NewMockJobProgressRecorder(t)
		progress.On("SetMessage", mock.Anything, mock.Anything).Return().Twice()
		mockRepoResources.On("EnsureFolderTreeExists", mock.Anything, mock.MatchedBy(func(tree resources.FolderTree) bool {
			return tree.Count() == 0 // Should be empty since folder was skipped
		}), mock.MatchedBy(func(opts resources.EnsureFolderTreeExistsOptions) bool {
			return opts.Ref == "feature/branch" && opts.Path == "grafana"
		})).Return(nil)

		err = ExportFolders(t.Context(), v0alpha1.ExportJobOptions{
			Path:   "grafana",
			Branch: "feature/branch",
		}, fakeFolderClient, mockRepoResources, progress)

		require.NoError(t, err)
		mockRepoResources.AssertExpectations(t)
		progress.AssertExpectations(t)
	})
}

// mockDynamicInterface implements a simplified version of the dynamic.ResourceInterface
type mockDynamicInterface struct {
	dynamic.ResourceInterface
	items       []unstructured.Unstructured
	deleteError error
}

func (m *mockDynamicInterface) List(ctx context.Context, opts metav1.ListOptions) (*unstructured.UnstructuredList, error) {
	return &unstructured.UnstructuredList{
		Items: m.items,
	}, nil
}

func (m *mockDynamicInterface) Delete(ctx context.Context, name string, opts metav1.DeleteOptions, subresources ...string) error {
	return m.deleteError
}

func (m *mockDynamicInterface) Get(ctx context.Context, name string, opts metav1.GetOptions, subresources ...string) (*unstructured.Unstructured, error) {
	if len(m.items) == 0 {
		return nil, fmt.Errorf("no items found")
	}
	return &m.items[0], nil
}

// TestWriteFolderTree_PathCollisionFails verifies that two distinct folders whose
// titles normalize to the same repository path fail the export loudly, instead of
// silently letting one folder's _folder.json represent the wrong UID/title.
func TestWriteFolderTree_PathCollisionFails(t *testing.T) {
	tree := resources.NewEmptyFolderTree()
	// Two distinct root folders whose titles both sanitize to "Reports".
	tree.Add(resources.Folder{ID: "uid-a", Title: "» Reports"}, "")
	tree.Add(resources.Folder{ID: "uid-b", Title: "Reports"}, "")

	// Leaving both mocks without expectations asserts EnsureFolderTreeExists (and
	// therefore any per-folder Record) is never reached once a collision is found.
	repoResources := resources.NewMockRepositoryResources(t)
	progress := jobs.NewMockJobProgressRecorder(t)

	err := writeFolderTree(t.Context(), v0alpha1.ExportJobOptions{}, repoResources, tree, progress, nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "both export to path")
}

// TestWriteFolderTree_NoCollisionProceeds verifies that folders with distinct
// normalized paths pass the collision check and reach EnsureFolderTreeExists.
func TestWriteFolderTree_NoCollisionProceeds(t *testing.T) {
	tree := resources.NewEmptyFolderTree()
	tree.Add(resources.Folder{ID: "uid-a", Title: "Reports"}, "")
	tree.Add(resources.Folder{ID: "uid-b", Title: "Metrics"}, "")

	repoResources := resources.NewMockRepositoryResources(t)
	repoResources.On("EnsureFolderTreeExists", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	progress := jobs.NewMockJobProgressRecorder(t)

	err := writeFolderTree(t.Context(), v0alpha1.ExportJobOptions{}, repoResources, tree, progress, nil)
	require.NoError(t, err)
}

func managedFolderObject(name, parentUID, managerKind string) *unstructured.Unstructured {
	obj := folderObject(name, parentUID)
	metadata := obj.Object["metadata"].(map[string]any)
	annotations, _ := metadata["annotations"].(map[string]any)
	if annotations == nil {
		annotations = map[string]any{}
	}
	annotations["grafana.app/managedBy"] = managerKind
	annotations["grafana.app/managerId"] = "manager-id"
	metadata["annotations"] = annotations
	return obj
}

func folderListClient(t *testing.T, items ...*unstructured.Unstructured) *resources.MockDynamicResourceInterface {
	list := &unstructured.UnstructuredList{}
	for _, item := range items {
		list.Items = append(list.Items, *item)
	}
	client := resources.NewMockDynamicResourceInterface(t)
	client.EXPECT().List(mock.Anything, mock.Anything).Return(list, nil)
	return client
}

// In the folder trees of the cases, * marks a folder the caller named. A name in
// parentheses after a folder shows who owns it.
func TestListSubfolders(t *testing.T) {
	tests := []struct {
		name  string
		items []*unstructured.Unstructured
		named []string

		wantDescendants            []string
		wantDetached               []string
		wantManagedNamed           []string
		wantManagedSubfolderOwners map[string]string
	}{
		{
			// a*
			// other
			name:         "named folder without subfolders",
			items:        []*unstructured.Unstructured{folderObject("a", ""), folderObject("other", "")},
			named:        []string{"a"},
			wantDetached: []string{"a"},
		},
		{
			// a
			//   b
			name:  "nothing named",
			items: []*unstructured.Unstructured{folderObject("a", ""), folderObject("b", "a")},
		},
		{
			// a*
			//   b
			//     c
			//       d
			//   sibling
			name: "subfolders at any depth",
			items: []*unstructured.Unstructured{
				folderObject("a", ""), folderObject("b", "a"), folderObject("c", "b"), folderObject("d", "c"), folderObject("sibling", "a"),
			},
			named:           []string{"a"},
			wantDescendants: []string{"b", "c", "d", "sibling"},
			wantDetached:    []string{"a"},
		},
		{
			// a*
			//   a-child
			// b
			//   b-child
			name: "folders outside the selection are not listed",
			items: []*unstructured.Unstructured{
				folderObject("a", ""), folderObject("a-child", "a"), folderObject("b", ""), folderObject("b-child", "b"),
			},
			named:           []string{"a"},
			wantDescendants: []string{"a-child"},
			wantDetached:    []string{"a"},
		},
		{
			// a*
			//   a-child
			// b*
			//   b-child
			name: "two named folders at the top are both detached",
			items: []*unstructured.Unstructured{
				folderObject("a", ""), folderObject("a-child", "a"), folderObject("b", ""), folderObject("b-child", "b"),
			},
			named:           []string{"a", "b"},
			wantDescendants: []string{"a-child", "b-child"},
			wantDetached:    []string{"a", "b"},
		},
		{
			// a*
			//   b
			//     c*
			name: "named folder below another named folder keeps its parent",
			items: []*unstructured.Unstructured{
				folderObject("a", ""), folderObject("b", "a"), folderObject("c", "b"),
			},
			named:           []string{"a", "c"},
			wantDescendants: []string{"b", "c"},
			wantDetached:    []string{"a"},
		},
		{
			// a* (terraform)
			//   a-child
			// b*
			name: "named folder owned by another manager is reported and not walked",
			items: []*unstructured.Unstructured{
				managedFolderObject("a", "", "terraform"), folderObject("a-child", "a"), folderObject("b", ""),
			},
			named:            []string{"a", "b"},
			wantDetached:     []string{"b"},
			wantManagedNamed: []string{"a"},
		},
		{
			// slo-a* (another app)
			//   a-child
			name: "named folder generated by another app is reported and not walked",
			items: []*unstructured.Unstructured{
				folderObject(sloAppResourcePrefix+"a", ""), folderObject("a-child", sloAppResourcePrefix+"a"),
			},
			named:            []string{sloAppResourcePrefix + "a"},
			wantManagedNamed: []string{sloAppResourcePrefix + "a"},
		},
		{
			// a*
			//   b
			//   d (terraform)
			//     e
			name: "subfolder owned by another manager is skipped with everything below it",
			items: []*unstructured.Unstructured{
				folderObject("a", ""), folderObject("b", "a"), managedFolderObject("d", "a", "terraform"), folderObject("e", "d"),
			},
			named:                      []string{"a"},
			wantDescendants:            []string{"b"},
			wantDetached:               []string{"a"},
			wantManagedSubfolderOwners: map[string]string{"d": "terraform"},
		},
		{
			// a*
			//   slo-d (another app)
			//     e
			name: "subfolder generated by another app is skipped with everything below it",
			items: []*unstructured.Unstructured{
				folderObject("a", ""), folderObject(sloAppResourcePrefix+"d", "a"), folderObject("e", sloAppResourcePrefix+"d"),
			},
			named:                      []string{"a"},
			wantDetached:               []string{"a"},
			wantManagedSubfolderOwners: map[string]string{sloAppResourcePrefix + "d": "another app"},
		},
		{
			// a*
			//   d (terraform)
			//     e*
			name: "named folder below a managed folder is detached from the named folder above",
			items: []*unstructured.Unstructured{
				folderObject("a", ""), managedFolderObject("d", "a", "terraform"), folderObject("e", "d"),
			},
			named:                      []string{"a", "e"},
			wantDetached:               []string{"a", "e"},
			wantManagedSubfolderOwners: map[string]string{"d": "terraform"},
		},
		{
			// a*
			//   d* (terraform)
			name: "named managed folder below a named folder is not reported as a skipped subfolder",
			items: []*unstructured.Unstructured{
				folderObject("a", ""), managedFolderObject("d", "a", "terraform"),
			},
			named:            []string{"a", "d"},
			wantDetached:     []string{"a"},
			wantManagedNamed: []string{"d"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			listing, err := listSubfolders(t.Context(), folderListClient(t, tt.items...), sets.New(tt.named...))
			require.NoError(t, err)

			descendants := make([]string, 0, len(listing.descendants))
			for _, d := range listing.descendants {
				descendants = append(descendants, d.ID)
			}
			require.ElementsMatch(t, tt.wantDescendants, descendants)
			require.ElementsMatch(t, tt.wantDetached, sets.List(listing.detachedFolderUIDs))
			require.ElementsMatch(t, tt.wantManagedNamed, sets.List(listing.managedNamedFolderUIDs))
			if tt.wantManagedSubfolderOwners == nil {
				tt.wantManagedSubfolderOwners = map[string]string{}
			}
			require.Equal(t, tt.wantManagedSubfolderOwners, listing.managedSubfolderOwnerByUID)
		})
	}
}

func TestListSubfolders_DescendantsKeepTheirParentAndTitle(t *testing.T) {
	child := folderObject("child-uid", "root-uid")
	child.Object["spec"] = map[string]any{"title": "Child title"}
	client := folderListClient(t, folderObject("root-uid", ""), child)

	listing, err := listSubfolders(t.Context(), client, sets.New("root-uid"))
	require.NoError(t, err)
	require.Equal(t, []resources.Folder{{ID: "child-uid", Title: "Child title", ParentID: "root-uid"}}, listing.descendants)
}

func TestListSubfolders_ListErrorFails(t *testing.T) {
	client := resources.NewMockDynamicResourceInterface(t)
	client.EXPECT().List(mock.Anything, mock.Anything).Return(nil, errors.New("boom"))

	_, err := listSubfolders(t.Context(), client, sets.New("a"))
	require.ErrorContains(t, err, "list folders")
	require.ErrorContains(t, err, "boom")
}

func TestListSubfolders_FolderLimit(t *testing.T) {
	// The selected folder counts toward the limit, so the limit holds when it has MaxNumberOfFolders-1 subfolders.
	build := func(t *testing.T, subfolders int, parent string) *resources.MockDynamicResourceInterface {
		items := make([]*unstructured.Unstructured, 0, 1+subfolders)
		items = append(items, folderObject("team", ""))
		for i := range subfolders {
			items = append(items, folderObject(fmt.Sprintf("sub-%d", i), parent))
		}
		return folderListClient(t, items...)
	}

	t.Run("selected folders at the limit pass", func(t *testing.T) {
		_, err := listSubfolders(t.Context(), build(t, resources.MaxNumberOfFolders-1, "team"), sets.New("team"))
		require.NoError(t, err)
	})

	t.Run("selected folders over the limit fail", func(t *testing.T) {
		_, err := listSubfolders(t.Context(), build(t, resources.MaxNumberOfFolders, "team"), sets.New("team"))
		require.EqualError(t, err, fmt.Sprintf("the selected folders contain %d folders, but at most %d folders can be exported",
			resources.MaxNumberOfFolders+1, resources.MaxNumberOfFolders))
	})

	t.Run("folders outside the selection do not count", func(t *testing.T) {
		listing, err := listSubfolders(t.Context(), build(t, resources.MaxNumberOfFolders+1, ""), sets.New("team"))
		require.NoError(t, err)
		require.Empty(t, listing.descendants)
	})
}
