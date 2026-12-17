package controller

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	mock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic"

	folders "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1beta1"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
	metricutils "github.com/grafana/grafana/pkg/registry/apis/provisioning/utils"
)

var (
	_ dynamic.ResourceInterface    = (*mockDynamicClient)(nil)
	_ repository.Repository        = (*mockRepo)(nil)
	_ repository.WebhookRepository = (*mockRepo)(nil)
)

type mockDynamicClient struct {
	deleteFunc func(ctx context.Context, name string, options metav1.DeleteOptions, subresources ...string) error
	patchFunc  func(ctx context.Context, name string, pt types.PatchType, data []byte, options metav1.PatchOptions, subresources ...string) (*unstructured.Unstructured, error)
}

func (m mockDynamicClient) Create(ctx context.Context, obj *unstructured.Unstructured, options metav1.CreateOptions, subresources ...string) (*unstructured.Unstructured, error) {
	panic("not needed for testing")
}

func (m mockDynamicClient) Update(ctx context.Context, obj *unstructured.Unstructured, options metav1.UpdateOptions, subresources ...string) (*unstructured.Unstructured, error) {
	panic("not needed for testing")
}

func (m mockDynamicClient) UpdateStatus(ctx context.Context, obj *unstructured.Unstructured, options metav1.UpdateOptions) (*unstructured.Unstructured, error) {
	panic("not needed for testing")
}

func (m mockDynamicClient) Delete(ctx context.Context, name string, options metav1.DeleteOptions, subresources ...string) error {
	if m.deleteFunc != nil {
		return m.deleteFunc(ctx, name, options, subresources...)
	}
	return nil
}

func (m mockDynamicClient) DeleteCollection(ctx context.Context, options metav1.DeleteOptions, listOptions metav1.ListOptions) error {
	panic("not needed for testing")
}

func (m mockDynamicClient) Get(ctx context.Context, name string, options metav1.GetOptions, subresources ...string) (*unstructured.Unstructured, error) {
	panic("not needed for testing")
}

func (m mockDynamicClient) List(ctx context.Context, opts metav1.ListOptions) (*unstructured.UnstructuredList, error) {
	panic("not needed for testing")
}

func (m mockDynamicClient) Watch(ctx context.Context, opts metav1.ListOptions) (watch.Interface, error) {
	panic("not needed for testing")
}

func (m mockDynamicClient) Patch(ctx context.Context, name string, pt types.PatchType, data []byte, options metav1.PatchOptions, subresources ...string) (*unstructured.Unstructured, error) {
	if m.patchFunc != nil {
		return m.patchFunc(ctx, name, pt, data, options, subresources...)
	}
	return nil, nil
}

func (m mockDynamicClient) Apply(ctx context.Context, name string, obj *unstructured.Unstructured, options metav1.ApplyOptions, subresources ...string) (*unstructured.Unstructured, error) {
	panic("not needed for testing")
}

func (m mockDynamicClient) ApplyStatus(ctx context.Context, name string, obj *unstructured.Unstructured, options metav1.ApplyOptions) (*unstructured.Unstructured, error) {
	panic("not needed for testing")
}

type mockRepo struct {
	name         string
	namespace    string
	onDeleteFunc func(ctx context.Context) error
}

func (m mockRepo) Config() *provisioning.Repository {
	return &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:      m.name,
			Namespace: m.namespace,
		},
		Status: provisioning.RepositoryStatus{
			Webhook: &provisioning.WebhookStatus{ID: 1},
		},
	}
}

func (m mockRepo) Validate() field.ErrorList {
	panic("not needed for testing")
}

func (m mockRepo) Test(ctx context.Context) (*provisioning.TestResults, error) {
	panic("not needed for testing")
}

func (m mockRepo) Slug() string { return "" }

func (m mockRepo) VerifyRequest(*http.Request) (*repository.VerifiedWebhookRequest, error) {
	panic("not needed for testing")
}

func (m mockRepo) ProcessRequest(context.Context, *repository.VerifiedWebhookRequest) (repository.WebhookEvent, error) {
	panic("not needed for testing")
}

func (m mockRepo) WebhookClient() repository.WebhookClient {
	return mockWebhookClient{onDeleteFunc: m.onDeleteFunc}
}

func (m mockRepo) WebhookURL() string { return "" }

func (m mockRepo) SubscribedEvents() []string { return nil }

// mockWebhookClient routes DeleteWebhook to the repo's onDeleteFunc so the
// cleanup finalizer's deletion path can be exercised.
type mockWebhookClient struct {
	onDeleteFunc func(ctx context.Context) error
}

func (m mockWebhookClient) CreateWebhook(context.Context, string, []string, string) (repository.WebhookConfig, error) {
	panic("not needed for testing")
}

func (m mockWebhookClient) GetWebhook(context.Context, repository.WebhookID) (repository.WebhookConfig, error) {
	panic("not needed for testing")
}

func (m mockWebhookClient) EditWebhook(context.Context, repository.WebhookConfig) error {
	panic("not needed for testing")
}

func (m mockWebhookClient) DeleteWebhook(ctx context.Context, _ repository.WebhookID) error {
	if m.onDeleteFunc != nil {
		return m.onDeleteFunc(ctx)
	}
	return nil
}

func TestFinalizer_process(t *testing.T) {
	testCases := []struct {
		name          string
		lister        resources.ResourceLister
		clientFactory resources.ClientFactory
		repo          repository.Repository
		finalizers    []string
		expectedErr   string
	}{
		{
			name:          "No finalizers",
			lister:        nil,
			clientFactory: nil,
			repo:          nil,
			finalizers:    []string{},
		},
		{
			name: "Successfully releases resources and cleanup hooks",
			lister: func() resources.ResourceLister {
				resourceLister := resources.NewMockResourceLister(t)

				resourceLister.
					On("List", mock.Anything, "default", "my-repo", resources.ListOptions{}).
					Once().
					Return(&provisioning.ResourceList{
						Items: []provisioning.ResourceListItem{
							{
								Group:    "dashboard.grafana.app",
								Resource: "dashboards",
								Name:     "my-dashboard",
							},
						},
					}, nil)

				return resourceLister
			}(),
			clientFactory: func() resources.ClientFactory {
				clientFactory := resources.NewMockClientFactory(t)
				clients := resources.NewMockResourceClients(t)
				client := &mockDynamicClient{
					patchFunc: func(ctx context.Context, name string, pt types.PatchType, data []byte, options metav1.PatchOptions, subresources ...string) (*unstructured.Unstructured, error) {
						return &unstructured.Unstructured{}, nil
					},
				}

				clientFactory.
					On("Clients", mock.Anything, "default").
					Once().
					Return(clients, nil)

				clients.
					On("ForResource", mock.Anything, schema.GroupVersionResource{
						Group:    "dashboard.grafana.app",
						Resource: "dashboards",
					}).
					Once().
					Return(client, schema.GroupVersionKind{}, nil)

				return clientFactory
			}(),
			repo: mockRepo{
				name:      "my-repo",
				namespace: "default",
				onDeleteFunc: func(ctx context.Context) error {
					return nil
				},
			},
			finalizers: []string{
				repository.ReleaseOrphanResourcesFinalizer,
				repository.CleanFinalizer,
			},
		},
		{
			name: "Successfully removes resources and cleanup hooks",
			lister: func() resources.ResourceLister {
				resourceLister := resources.NewMockResourceLister(t)

				resourceLister.
					On("List", mock.Anything, "default", "my-repo", resources.ListOptions{}).
					Once().
					Return(&provisioning.ResourceList{
						Items: []provisioning.ResourceListItem{
							{
								Group:    "dashboard.grafana.app",
								Resource: "dashboards",
								Name:     "my-dashboard",
							},
						},
					}, nil)

				return resourceLister
			}(),
			clientFactory: func() resources.ClientFactory {
				clientFactory := resources.NewMockClientFactory(t)
				clients := resources.NewMockResourceClients(t)
				client := &mockDynamicClient{
					deleteFunc: func(ctx context.Context, name string, options metav1.DeleteOptions, subresources ...string) error {
						return nil
					},
				}

				clientFactory.
					On("Clients", mock.Anything, "default").
					Once().
					Return(clients, nil)

				clients.
					On("ForResource", mock.Anything, schema.GroupVersionResource{
						Group:    "dashboard.grafana.app",
						Resource: "dashboards",
					}).
					Once().
					Return(client, schema.GroupVersionKind{}, nil)

				return clientFactory
			}(),
			repo: mockRepo{
				name:      "my-repo",
				namespace: "default",
				onDeleteFunc: func(ctx context.Context) error {
					return nil
				},
			},
			finalizers: []string{
				repository.RemoveOrphanResourcesFinalizer,
				repository.CleanFinalizer,
			},
		},
		{
			name:   "Issue getting the namespace clients",
			lister: nil,
			clientFactory: func() resources.ClientFactory {
				clientFactory := resources.NewMockClientFactory(t)

				clientFactory.
					On("Clients", mock.Anything, "default").
					Once().
					Return(nil, assert.AnError)

				return clientFactory
			}(),
			repo: mockRepo{
				name:      "my-repo",
				namespace: "default",
			},
			finalizers: []string{
				repository.RemoveOrphanResourcesFinalizer,
				repository.CleanFinalizer,
			},
			expectedErr: "remove resources: " + assert.AnError.Error(),
		},
		{
			name: "Issue listing items",
			lister: func() resources.ResourceLister {
				resourceLister := resources.NewMockResourceLister(t)

				resourceLister.
					On("List", mock.Anything, "default", "my-repo", resources.ListOptions{}).
					Once().
					Return(nil, assert.AnError)

				return resourceLister
			}(),
			clientFactory: func() resources.ClientFactory {
				clientFactory := resources.NewMockClientFactory(t)
				clients := resources.NewMockResourceClients(t)

				clientFactory.
					On("Clients", mock.Anything, "default").
					Once().
					Return(clients, nil)

				return clientFactory
			}(),
			repo: mockRepo{
				name:      "my-repo",
				namespace: "default",
			},
			finalizers: []string{
				repository.RemoveOrphanResourcesFinalizer,
				repository.CleanFinalizer,
			},
			expectedErr: "remove resources: " + assert.AnError.Error(),
		},
		{
			name: "Issue getting client for resource",
			lister: func() resources.ResourceLister {
				resourceLister := resources.NewMockResourceLister(t)

				resourceLister.
					On("List", mock.Anything, "default", "my-repo", resources.ListOptions{}).
					Once().
					Return(&provisioning.ResourceList{
						Items: []provisioning.ResourceListItem{
							{
								Group:    "dashboard.grafana.app",
								Resource: "dashboards",
								Name:     "my-dashboard",
							},
						},
					}, nil)

				return resourceLister
			}(),
			clientFactory: func() resources.ClientFactory {
				clientFactory := resources.NewMockClientFactory(t)
				clients := resources.NewMockResourceClients(t)

				clientFactory.
					On("Clients", mock.Anything, "default").
					Once().
					Return(clients, nil)

				clients.
					On("ForResource", mock.Anything, schema.GroupVersionResource{
						Group:    "dashboard.grafana.app",
						Resource: "dashboards",
					}).
					Once().
					Return(nil, schema.GroupVersionKind{}, assert.AnError)

				return clientFactory
			}(),
			repo: mockRepo{
				name:      "my-repo",
				namespace: "default",
			},
			finalizers: []string{
				repository.RemoveOrphanResourcesFinalizer,
				repository.CleanFinalizer,
			},
			expectedErr: "remove resources: " + assert.AnError.Error(),
		},
		{
			name: "Error deleting items",
			lister: func() resources.ResourceLister {
				resourceLister := resources.NewMockResourceLister(t)

				resourceLister.
					On("List", mock.Anything, "default", "my-repo", resources.ListOptions{}).
					Once().
					Return(&provisioning.ResourceList{
						Items: []provisioning.ResourceListItem{
							{
								Group:    "dashboard.grafana.app",
								Resource: "dashboards",
								Name:     "my-dashboard",
							},
						},
					}, nil)

				return resourceLister
			}(),
			clientFactory: func() resources.ClientFactory {
				clientFactory := resources.NewMockClientFactory(t)
				clients := resources.NewMockResourceClients(t)
				client := &mockDynamicClient{
					deleteFunc: func(ctx context.Context, name string, options metav1.DeleteOptions, subresources ...string) error {
						return assert.AnError
					},
				}

				clientFactory.
					On("Clients", mock.Anything, "default").
					Once().
					Return(clients, nil)

				clients.
					On("ForResource", mock.Anything, schema.GroupVersionResource{
						Group:    "dashboard.grafana.app",
						Resource: "dashboards",
					}).
					Once().
					Return(client, schema.GroupVersionKind{}, nil)

				return clientFactory
			}(),
			repo: mockRepo{
				name:      "my-repo",
				namespace: "default",
				onDeleteFunc: func(ctx context.Context) error {
					return nil
				},
			},
			finalizers: []string{
				repository.RemoveOrphanResourcesFinalizer,
				repository.CleanFinalizer,
			},
			expectedErr: "remove resources",
		},
		{
			name: "Error releasing items",
			lister: func() resources.ResourceLister {
				resourceLister := resources.NewMockResourceLister(t)

				resourceLister.
					On("List", mock.Anything, "default", "my-repo", resources.ListOptions{}).
					Once().
					Return(&provisioning.ResourceList{
						Items: []provisioning.ResourceListItem{
							{
								Group:    "dashboard.grafana.app",
								Resource: "dashboards",
								Name:     "my-dashboard",
							},
						},
					}, nil)

				return resourceLister
			}(),
			clientFactory: func() resources.ClientFactory {
				clientFactory := resources.NewMockClientFactory(t)
				clients := resources.NewMockResourceClients(t)
				client := &mockDynamicClient{
					patchFunc: func(ctx context.Context, name string, pt types.PatchType, data []byte, options metav1.PatchOptions, subresources ...string) (*unstructured.Unstructured, error) {
						return nil, assert.AnError
					},
				}

				clientFactory.
					On("Clients", mock.Anything, "default").
					Once().
					Return(clients, nil)

				clients.
					On("ForResource", mock.Anything, schema.GroupVersionResource{
						Group:    "dashboard.grafana.app",
						Resource: "dashboards",
					}).
					Once().
					Return(client, schema.GroupVersionKind{}, nil)

				return clientFactory
			}(),
			repo: mockRepo{
				name:      "my-repo",
				namespace: "default",
				onDeleteFunc: func(ctx context.Context) error {
					return nil
				},
			},
			finalizers: []string{
				repository.ReleaseOrphanResourcesFinalizer,
				repository.CleanFinalizer,
			},
			expectedErr: "release resources",
		},
		{
			name: "Error deleting hooks",
			repo: mockRepo{
				name:      "my-repo",
				namespace: "default",
				onDeleteFunc: func(ctx context.Context) error {
					return assert.AnError
				},
			},
			finalizers: []string{
				repository.CleanFinalizer,
			},
			expectedErr: "execute deletion hooks: delete webhook: " + assert.AnError.Error(),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			metrics := registerFinalizerMetrics(prometheus.NewRegistry())
			// The cleanup finalizer builds the repository via the factory; return
			// the case's repo so its webhook client drives the deletion hook.
			factory := repository.NewMockFactory(t)
			factory.On("Build", mock.Anything, mock.Anything).Return(tc.repo, nil).Maybe()
			jobs := NewMockJobQueueCleaner(t)
			jobs.On("CountRunning", mock.Anything, mock.Anything, mock.Anything).Return(0, nil).Maybe()
			f := &finalizer{
				lister:        tc.lister,
				clientFactory: tc.clientFactory,
				repoFactory:   factory,
				jobs:          jobs,
				metrics:       &metrics,
			}
			cfg := &provisioning.Repository{}
			if tc.repo != nil {
				cfg = tc.repo.Config()
			}
			cfg.Finalizers = tc.finalizers
			err := f.process(t.Context(), cfg)
			if tc.expectedErr == "" {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
				assert.Contains(t, err.Error(), tc.expectedErr)
			}
		})
	}
}

func TestSortResourceListForDeletion(t *testing.T) {
	testCases := []struct {
		name     string
		input    provisioning.ResourceList
		expected provisioning.ResourceList
	}{
		{
			name: "Non-folder items first, folders sorted by depth",
			input: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "dashboard.grafana.app", Path: "dashboard1.json"},
					{Group: "folder.grafana.app", Path: "folder1"},
					{Group: "folder.grafana.app", Path: "folder1/subfolder1/subfolder2", Folder: "subfolder1"},
					{Group: "dashboard.grafana.app", Path: "dashboard2.json"},
					{Group: "folder.grafana.app", Path: "folder2"},
					{Group: "folder.grafana.app", Path: "folder1/subfolder1", Folder: "folder1"},
				},
			},
			expected: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "dashboard.grafana.app", Path: "dashboard1.json"},
					{Group: "dashboard.grafana.app", Path: "dashboard2.json"},
					{Group: "folder.grafana.app", Path: "folder1/subfolder1/subfolder2", Folder: "subfolder1"},
					{Group: "folder.grafana.app", Path: "folder1/subfolder1", Folder: "folder1"},
					{Group: "folder.grafana.app", Path: "folder1"},
					{Group: "folder.grafana.app", Path: "folder2"},
				},
			},
		},
		{
			name: "Folders without parent should be last",
			input: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "folder.grafana.app", Path: "folder1"},
					{Group: "folder.grafana.app", Path: "folder2", Folder: "folder1"}, // if a repo is created with a folder in grafana (here folder1), the path will not have /, but the folder will be set
					{Group: "folder.grafana.app", Path: "folder2/subfolder1", Folder: "folder2"},
					{Group: "folder.grafana.app", Path: "folder3", Folder: "folder1"},
				},
			},
			expected: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "folder.grafana.app", Path: "folder2/subfolder1", Folder: "folder2"},
					{Group: "folder.grafana.app", Path: "folder2", Folder: "folder1"},
					{Group: "folder.grafana.app", Path: "folder3", Folder: "folder1"},
					{Group: "folder.grafana.app", Path: "folder1"},
				},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			resources.SortResourceListForDeletion(&tc.input)
			assert.Equal(t, tc.expected, tc.input)
		})
	}
}

func TestSortResourceListForRelease(t *testing.T) {
	testCases := []struct {
		name     string
		input    provisioning.ResourceList
		expected provisioning.ResourceList
	}{
		{
			name: "Top-down by depth, folders before resources at same depth",
			input: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "dashboard.grafana.app", Path: "dashboard1.json"},
					{Group: "folder.grafana.app", Path: "folder1"},
					{Group: "folder.grafana.app", Path: "folder1/subfolder1/subfolder2", Folder: "subfolder1"},
					{Group: "dashboard.grafana.app", Path: "folder1/dashboard2.json"},
					{Group: "folder.grafana.app", Path: "folder2"},
					{Group: "folder.grafana.app", Path: "folder1/subfolder1", Folder: "folder1"},
				},
			},
			expected: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "folder.grafana.app", Path: "folder1"},
					{Group: "folder.grafana.app", Path: "folder2"},
					{Group: "dashboard.grafana.app", Path: "dashboard1.json"},
					{Group: "folder.grafana.app", Path: "folder1/subfolder1", Folder: "folder1"},
					{Group: "dashboard.grafana.app", Path: "folder1/dashboard2.json"},
					{Group: "folder.grafana.app", Path: "folder1/subfolder1/subfolder2", Folder: "subfolder1"},
				},
			},
		},
		{
			name: "Root folders come before nested folders",
			input: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "folder.grafana.app", Path: "folder2/subfolder1", Folder: "folder2"},
					{Group: "folder.grafana.app", Path: "folder1"},
					{Group: "folder.grafana.app", Path: "folder2", Folder: "folder1"},
					{Group: "folder.grafana.app", Path: "folder3", Folder: "folder1"},
				},
			},
			expected: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "folder.grafana.app", Path: "folder1"},
					{Group: "folder.grafana.app", Path: "folder2", Folder: "folder1"},
					{Group: "folder.grafana.app", Path: "folder3", Folder: "folder1"},
					{Group: "folder.grafana.app", Path: "folder2/subfolder1", Folder: "folder2"},
				},
			},
		},
		{
			name: "Only non-folder items preserves relative order",
			input: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "dashboard.grafana.app", Path: "b.json"},
					{Group: "dashboard.grafana.app", Path: "a.json"},
				},
			},
			expected: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "dashboard.grafana.app", Path: "b.json"},
					{Group: "dashboard.grafana.app", Path: "a.json"},
				},
			},
		},
		{
			name:     "Empty list",
			input:    provisioning.ResourceList{Items: []provisioning.ResourceListItem{}},
			expected: provisioning.ResourceList{Items: []provisioning.ResourceListItem{}},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			resources.SortResourceListForRelease(&tc.input)
			assert.Equal(t, tc.expected, tc.input)
		})
	}
}

func TestDeleteExistingItems_ResourcesBeforeFolders(t *testing.T) {
	var order []string
	var mu sync.Mutex

	items := provisioning.ResourceList{
		Items: []provisioning.ResourceListItem{
			{Group: folders.GroupVersion.Group, Resource: "folders", Name: "folder-root", Path: "root"},
			{Group: "dashboard.grafana.app", Resource: "dashboards", Name: "dash-1", Path: "root/dash.json"},
			{Group: folders.GroupVersion.Group, Resource: "folders", Name: "folder-nested", Path: "root/nested", Folder: "folder-root"},
			{Group: "dashboard.grafana.app", Resource: "dashboards", Name: "dash-2", Path: "other.json"},
		},
	}

	resourceLister := resources.NewMockResourceLister(t)
	resourceLister.On("List", mock.Anything, "default", "my-repo", resources.ListOptions{}).Return(&items, nil)

	clientFactory := resources.NewMockClientFactory(t)
	clients := resources.NewMockResourceClients(t)
	clientFactory.On("Clients", mock.Anything, "default").Return(clients, nil)

	client := &mockDynamicClient{
		deleteFunc: func(ctx context.Context, name string, options metav1.DeleteOptions, subresources ...string) error {
			mu.Lock()
			order = append(order, name)
			mu.Unlock()
			return nil
		},
	}
	clients.On("ForResource", mock.Anything, schema.GroupVersionResource{
		Group:    "dashboard.grafana.app",
		Resource: "dashboards",
	}).Return(client, schema.GroupVersionKind{}, nil).Twice()
	clients.On("ForResource", mock.Anything, schema.GroupVersionResource{
		Group:    "folder.grafana.app",
		Resource: "folders",
	}).Return(client, schema.GroupVersionKind{}, nil).Twice()

	f := &finalizer{
		lister:        resourceLister,
		clientFactory: clientFactory,
		metrics:       func() *finalizerMetrics { m := registerFinalizerMetrics(prometheus.NewRegistry()); return &m }(),
		maxWorkers:    1,
	}

	repo := &provisioning.Repository{ObjectMeta: metav1.ObjectMeta{Name: "my-repo", Namespace: "default"}}
	count, err := f.deleteExistingItems(t.Context(), repo)
	assert.NoError(t, err)
	assert.Equal(t, 4, count)

	// With maxWorkers=1, resources are processed sequentially but still before
	// folders. The two dashboards should come first, then folders deepest-first.
	assert.Equal(t, []string{"dash-1", "dash-2"}, order[:2], "non-folder resources should be deleted first")
	assert.Equal(t, []string{"folder-nested", "folder-root"}, order[2:], "folders should be deleted deepest first")
}

func TestDeleteExistingItems_ReportsFirstNonEmptyFolder(t *testing.T) {
	items := provisioning.ResourceList{Items: []provisioning.ResourceListItem{
		{Group: folders.GroupVersion.Group, Resource: "folders", Name: "shared-folder", Title: "Shared folder", Path: "shared"},
		{Group: folders.GroupVersion.Group, Resource: "folders", Name: "nested-folder", Title: "Nested folder", Path: "shared/nested", Folder: "shared-folder"},
		{Group: "dashboard.grafana.app", Resource: "dashboards", Name: "managed-dashboard", Path: "shared/nested/dashboard.json", Folder: "nested-folder"},
	}}
	resourceLister := resources.NewMockResourceLister(t)
	resourceLister.On("List", mock.Anything, "default", "my-repo", resources.ListOptions{}).Return(&items, nil)

	clientFactory := resources.NewMockClientFactory(t)
	clients := resources.NewMockResourceClients(t)
	clientFactory.On("Clients", mock.Anything, "default").Return(clients, nil)

	var deleted []string
	client := &mockDynamicClient{
		deleteFunc: func(_ context.Context, name string, _ metav1.DeleteOptions, _ ...string) error {
			deleted = append(deleted, name)
			if name == "managed-dashboard" {
				return nil
			}
			return &apierrors.StatusError{ErrStatus: metav1.Status{
				Code: http.StatusBadRequest, Details: &metav1.StatusDetails{UID: "folder.not-empty"},
			}}
		},
	}
	clients.On("ForResource", mock.Anything, schema.GroupVersionResource{
		Group: folders.GroupVersion.Group, Resource: "folders",
	}).Return(client, schema.GroupVersionKind{}, nil).Twice()
	clients.On("ForResource", mock.Anything, schema.GroupVersionResource{
		Group: "dashboard.grafana.app", Resource: "dashboards",
	}).Return(client, schema.GroupVersionKind{}, nil).Once()

	f := &finalizer{
		lister: resourceLister, clientFactory: clientFactory,
		metrics:    func() *finalizerMetrics { m := registerFinalizerMetrics(prometheus.NewRegistry()); return &m }(),
		maxWorkers: 1,
	}
	count, err := f.deleteExistingItems(t.Context(), &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{Name: "my-repo", Namespace: "default"},
	})

	require.Error(t, err)
	assert.Equal(t, 1, count)
	assert.Equal(t, []string{"managed-dashboard", "nested-folder", "shared-folder"}, deleted)
	assert.ErrorContains(t, err, `"Nested folder" (UID: nested-folder)`)
	assert.NotContains(t, err.Error(), "shared-folder")
	assert.ErrorContains(t, err, "Grafana will retry automatically")
}

func TestReleaseExistingItems_FoldersBeforeResources(t *testing.T) {
	var order []string
	var mu sync.Mutex

	items := provisioning.ResourceList{
		Items: []provisioning.ResourceListItem{
			{Group: "dashboard.grafana.app", Resource: "dashboards", Name: "dash-1", Path: "root/dash.json"},
			{Group: folders.GroupVersion.Group, Resource: "folders", Name: "folder-root", Path: "root"},
			{Group: "dashboard.grafana.app", Resource: "dashboards", Name: "dash-2", Path: "other.json"},
			{Group: folders.GroupVersion.Group, Resource: "folders", Name: "folder-nested", Path: "root/nested", Folder: "folder-root"},
		},
	}

	resourceLister := resources.NewMockResourceLister(t)
	resourceLister.On("List", mock.Anything, "default", "my-repo", resources.ListOptions{}).Return(&items, nil)

	clientFactory := resources.NewMockClientFactory(t)
	clients := resources.NewMockResourceClients(t)
	clientFactory.On("Clients", mock.Anything, "default").Return(clients, nil)

	client := &mockDynamicClient{
		patchFunc: func(ctx context.Context, name string, pt types.PatchType, data []byte, options metav1.PatchOptions, subresources ...string) (*unstructured.Unstructured, error) {
			mu.Lock()
			order = append(order, name)
			mu.Unlock()
			return nil, nil
		},
	}
	clients.On("ForResource", mock.Anything, schema.GroupVersionResource{
		Group:    "dashboard.grafana.app",
		Resource: "dashboards",
	}).Return(client, schema.GroupVersionKind{}, nil).Twice()
	clients.On("ForResource", mock.Anything, schema.GroupVersionResource{
		Group:    "folder.grafana.app",
		Resource: "folders",
	}).Return(client, schema.GroupVersionKind{}, nil).Twice()

	f := &finalizer{
		lister:        resourceLister,
		clientFactory: clientFactory,
		metrics:       func() *finalizerMetrics { m := registerFinalizerMetrics(prometheus.NewRegistry()); return &m }(),
		maxWorkers:    1,
	}

	repo := &provisioning.Repository{ObjectMeta: metav1.ObjectMeta{Name: "my-repo", Namespace: "default"}}
	count, err := f.releaseExistingItems(t.Context(), repo)
	assert.NoError(t, err)
	assert.Equal(t, 4, count)

	// Folders should be released shallowest-first, before any non-folder resources.
	assert.Equal(t, []string{"folder-root", "folder-nested"}, order[:2], "folders should be released shallowest first")
	assert.Equal(t, []string{"dash-2", "dash-1"}, order[2:], "non-folder resources should be released after folders")
}

func TestFinalizer_RoutesItemsToVersionlessClient(t *testing.T) {
	// The finalizer no longer pins a folder version: every item (folders included)
	// is resolved with an empty version so the client picks the server's preferred
	// version via discovery.
	t.Run("release path", func(t *testing.T) {
		items := provisioning.ResourceList{
			Items: []provisioning.ResourceListItem{
				{Group: folders.GroupVersion.Group, Resource: "folders", Name: "folder-a", Path: "a"},
				{Group: "dashboard.grafana.app", Resource: "dashboards", Name: "dash-a", Path: "dash.json"},
			},
		}

		resourceLister := resources.NewMockResourceLister(t)
		resourceLister.On("List", mock.Anything, "default", "my-repo", resources.ListOptions{}).Return(&items, nil)

		clientFactory := resources.NewMockClientFactory(t)
		clients := resources.NewMockResourceClients(t)
		clientFactory.On("Clients", mock.Anything, "default").Return(clients, nil)

		folderClient := &mockDynamicClient{
			patchFunc: func(ctx context.Context, name string, pt types.PatchType, data []byte, options metav1.PatchOptions, subresources ...string) (*unstructured.Unstructured, error) {
				return nil, nil
			},
		}
		dashboardClient := &mockDynamicClient{
			patchFunc: func(ctx context.Context, name string, pt types.PatchType, data []byte, options metav1.PatchOptions, subresources ...string) (*unstructured.Unstructured, error) {
				return nil, nil
			},
		}

		clients.On("ForResource", mock.Anything, schema.GroupVersionResource{
			Group:    "folder.grafana.app",
			Resource: "folders",
		}).Return(folderClient, schema.GroupVersionKind{}, nil).Once()
		clients.On("ForResource", mock.Anything, schema.GroupVersionResource{
			Group:    "dashboard.grafana.app",
			Resource: "dashboards",
		}).Return(dashboardClient, schema.GroupVersionKind{}, nil).Once()

		f := &finalizer{
			lister:        resourceLister,
			clientFactory: clientFactory,
			metrics:       func() *finalizerMetrics { m := registerFinalizerMetrics(prometheus.NewRegistry()); return &m }(),
			maxWorkers:    1,
		}

		repo := &provisioning.Repository{ObjectMeta: metav1.ObjectMeta{Name: "my-repo", Namespace: "default"}}
		count, err := f.releaseExistingItems(t.Context(), repo)
		assert.NoError(t, err)
		assert.Equal(t, 2, count)
		clients.AssertExpectations(t)
	})

	t.Run("delete path", func(t *testing.T) {
		items := provisioning.ResourceList{
			Items: []provisioning.ResourceListItem{
				{Group: folders.GroupVersion.Group, Resource: "folders", Name: "folder-a", Path: "a"},
				{Group: "dashboard.grafana.app", Resource: "dashboards", Name: "dash-a", Path: "dash.json"},
			},
		}

		resourceLister := resources.NewMockResourceLister(t)
		resourceLister.On("List", mock.Anything, "default", "my-repo", resources.ListOptions{}).Return(&items, nil)

		clientFactory := resources.NewMockClientFactory(t)
		clients := resources.NewMockResourceClients(t)
		clientFactory.On("Clients", mock.Anything, "default").Return(clients, nil)

		folderClient := &mockDynamicClient{
			deleteFunc: func(ctx context.Context, name string, options metav1.DeleteOptions, subresources ...string) error {
				return nil
			},
		}
		dashboardClient := &mockDynamicClient{
			deleteFunc: func(ctx context.Context, name string, options metav1.DeleteOptions, subresources ...string) error {
				return nil
			},
		}

		clients.On("ForResource", mock.Anything, schema.GroupVersionResource{
			Group:    "folder.grafana.app",
			Resource: "folders",
		}).Return(folderClient, schema.GroupVersionKind{}, nil).Once()
		clients.On("ForResource", mock.Anything, schema.GroupVersionResource{
			Group:    "dashboard.grafana.app",
			Resource: "dashboards",
		}).Return(dashboardClient, schema.GroupVersionKind{}, nil).Once()

		f := &finalizer{
			lister:        resourceLister,
			clientFactory: clientFactory,
			metrics:       func() *finalizerMetrics { m := registerFinalizerMetrics(prometheus.NewRegistry()); return &m }(),
			maxWorkers:    1,
		}

		repo := &provisioning.Repository{ObjectMeta: metav1.ObjectMeta{Name: "my-repo", Namespace: "default"}}
		count, err := f.deleteExistingItems(t.Context(), repo)
		assert.NoError(t, err)
		assert.Equal(t, 2, count)
		clients.AssertExpectations(t)
	})
}

func TestReleaseExistingItems_ResourcesConcurrent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var (
			concurrentCount atomic.Int64
			maxConcurrent   int64
			mu              sync.Mutex
		)

		items := provisioning.ResourceList{Items: []provisioning.ResourceListItem{}}
		for i := range 10 {
			items.Items = append(items.Items, provisioning.ResourceListItem{
				Group:    "dashboard.grafana.app",
				Resource: "dashboards",
				Name:     fmt.Sprintf("dashboard-%d", i),
				Path:     fmt.Sprintf("dash-%d.json", i),
			})
		}

		resourceLister := resources.NewMockResourceLister(t)
		resourceLister.On("List", mock.Anything, "default", "my-repo", resources.ListOptions{}).Return(&items, nil)

		clientFactory := resources.NewMockClientFactory(t)
		clients := resources.NewMockResourceClients(t)
		clientFactory.On("Clients", mock.Anything, "default").Return(clients, nil)

		client := &mockDynamicClient{
			patchFunc: func(ctx context.Context, name string, pt types.PatchType, data []byte, options metav1.PatchOptions, subresources ...string) (*unstructured.Unstructured, error) {
				current := concurrentCount.Add(1)
				defer concurrentCount.Add(-1)
				mu.Lock()
				if current > maxConcurrent {
					maxConcurrent = current
				}
				mu.Unlock()
				time.Sleep(1 * time.Second)
				return nil, nil
			},
		}
		clients.On("ForResource", mock.Anything, mock.Anything).Return(client, schema.GroupVersionKind{}, nil)

		f := &finalizer{
			lister:        resourceLister,
			clientFactory: clientFactory,
			metrics:       func() *finalizerMetrics { m := registerFinalizerMetrics(prometheus.NewRegistry()); return &m }(),
			maxWorkers:    5,
		}

		repo := &provisioning.Repository{ObjectMeta: metav1.ObjectMeta{Name: "my-repo", Namespace: "default"}}
		count, err := f.releaseExistingItems(t.Context(), repo)
		assert.NoError(t, err)
		assert.Equal(t, 10, count)
		assert.Greater(t, maxConcurrent, int64(1), "resources should be released concurrently")
		assert.LessOrEqual(t, maxConcurrent, int64(5), "should not exceed maxWorkers")
	})
}

func TestFinalizer_processExistingItems_Concurrency(t *testing.T) {
	testCases := []struct {
		name                string
		dashboardCount      int
		folderCount         int
		maxWorkers          int
		expectedConcurrency bool
	}{
		{
			name:                "Multiple dashboards processed concurrently",
			dashboardCount:      10,
			folderCount:         0,
			maxWorkers:          5,
			expectedConcurrency: true,
		},
		{
			name:                "Single worker processes dashboards sequentially",
			dashboardCount:      5,
			folderCount:         0,
			maxWorkers:          1,
			expectedConcurrency: false,
		},
		{
			name:                "Folders processed sequentially regardless of maxWorkers",
			dashboardCount:      0,
			folderCount:         5,
			maxWorkers:          10,
			expectedConcurrency: false,
		},
		{
			name:                "Mixed dashboards and folders - dashboards concurrent, folders sequential",
			dashboardCount:      10,
			folderCount:         3,
			maxWorkers:          5,
			expectedConcurrency: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// Will be used to track concurrent executions
				var (
					concurrentCount atomic.Int64
					maxConcurrent   int64
					mu              sync.Mutex
				)

				items := provisioning.ResourceList{Items: []provisioning.ResourceListItem{}}

				for i := range tc.dashboardCount {
					items.Items = append(items.Items, provisioning.ResourceListItem{
						Group:    "dashboard.grafana.app",
						Resource: "dashboards",
						Name:     fmt.Sprintf("dashboard-%d", i),
					})
				}

				for i := range tc.folderCount {
					items.Items = append(items.Items, provisioning.ResourceListItem{
						Group:    folders.GroupVersion.Group,
						Resource: "folders",
						Name:     fmt.Sprintf("folder-%d", i),
					})
				}

				resourceLister := resources.NewMockResourceLister(t)
				resourceLister.
					On("List", mock.Anything, "default", "my-repo", resources.ListOptions{}).
					Return(&items, nil)

				clientFactory := resources.NewMockClientFactory(t)
				clients := resources.NewMockResourceClients(t)

				client := &mockDynamicClient{
					deleteFunc: func(ctx context.Context, name string, options metav1.DeleteOptions, subresources ...string) error {
						// Track concurrent executions
						current := concurrentCount.Add(1)
						defer concurrentCount.Add(-1)

						mu.Lock()
						if current > maxConcurrent {
							maxConcurrent = current
						}
						mu.Unlock()

						// Simulate slow client to allow concurrency to build up
						time.Sleep(1 * time.Second)

						return nil
					},
				}

				clientFactory.
					On("Clients", mock.Anything, "default").
					Return(clients, nil)

				clients.
					On("ForResource", mock.Anything, mock.Anything).
					Return(client, schema.GroupVersionKind{}, nil).
					Maybe()

				metrics := registerFinalizerMetrics(prometheus.NewRegistry())
				f := &finalizer{
					lister:        resourceLister,
					clientFactory: clientFactory,
					metrics:       &metrics,
					maxWorkers:    tc.maxWorkers,
				}

				repo := &provisioning.Repository{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "my-repo",
						Namespace: "default",
					},
				}

				count, err := f.deleteExistingItems(
					t.Context(),
					repo,
				)

				assert.NoError(t, err)
				assert.Equal(t, tc.dashboardCount+tc.folderCount, count)

				if tc.expectedConcurrency {
					// When concurrent, max concurrent should be > 1
					assert.Greater(t, maxConcurrent, int64(1),
						"Expected concurrent execution but maxConcurrent was %d", maxConcurrent)
					// Should not exceed maxWorkers
					assert.LessOrEqual(t, maxConcurrent, int64(tc.maxWorkers))
				} else {
					// When sequential, max concurrent should be 1
					assert.Equal(t, int64(1), maxConcurrent,
						"Expected sequential execution but maxConcurrent was %d", maxConcurrent)
				}
			})
		})
	}
}

// TestReleaseExistingItems_RetriesOnConflict verifies that a transient
// ResourceVersion conflict from the storage backend is retried rather than
// failing the finalizer run.
func TestReleaseExistingItems_RetriesOnConflict(t *testing.T) {
	items := provisioning.ResourceList{
		Items: []provisioning.ResourceListItem{
			{Group: folders.GroupVersion.Group, Resource: "folders", Name: "folder-a", Path: "a"},
		},
	}

	resourceLister := resources.NewMockResourceLister(t)
	resourceLister.On("List", mock.Anything, "default", "my-repo", resources.ListOptions{}).Return(&items, nil)

	clientFactory := resources.NewMockClientFactory(t)
	clients := resources.NewMockResourceClients(t)
	clientFactory.On("Clients", mock.Anything, "default").Return(clients, nil)

	var calls atomic.Int32
	client := &mockDynamicClient{
		patchFunc: func(ctx context.Context, name string, pt types.PatchType, data []byte, options metav1.PatchOptions, subresources ...string) (*unstructured.Unstructured, error) {
			n := calls.Add(1)
			if n == 1 {
				// Mirror the error returned by the unified storage backend when
				// a Write is rejected because of RV mismatch.
				return nil, apierrors.NewConflict(
					schema.GroupResource{Group: folders.GroupVersion.Group, Resource: "folders"},
					name,
					fmt.Errorf("requested RV does not match current RV"),
				)
			}
			return nil, nil
		},
	}
	clients.On("ForResource", mock.Anything, mock.Anything).Return(client, schema.GroupVersionKind{}, nil)

	f := &finalizer{
		lister:        resourceLister,
		clientFactory: clientFactory,
		metrics:       func() *finalizerMetrics { m := registerFinalizerMetrics(prometheus.NewRegistry()); return &m }(),
		maxWorkers:    1,
	}

	repo := &provisioning.Repository{ObjectMeta: metav1.ObjectMeta{Name: "my-repo", Namespace: "default"}}
	count, err := f.releaseExistingItems(t.Context(), repo)
	assert.NoError(t, err)
	assert.Equal(t, 1, count)
	assert.Equal(t, int32(2), calls.Load(), "patch should have been retried once after the initial conflict")
}

// TestDeleteExistingItems_RetriesOnConflict mirrors the release-path test for
// the delete path so both cb invocations are covered by retry.
func TestDeleteExistingItems_RetriesOnConflict(t *testing.T) {
	items := provisioning.ResourceList{
		Items: []provisioning.ResourceListItem{
			{Group: folders.GroupVersion.Group, Resource: "folders", Name: "folder-a", Path: "a"},
		},
	}

	resourceLister := resources.NewMockResourceLister(t)
	resourceLister.On("List", mock.Anything, "default", "my-repo", resources.ListOptions{}).Return(&items, nil)

	clientFactory := resources.NewMockClientFactory(t)
	clients := resources.NewMockResourceClients(t)
	clientFactory.On("Clients", mock.Anything, "default").Return(clients, nil)

	var calls atomic.Int32
	client := &mockDynamicClient{
		deleteFunc: func(ctx context.Context, name string, options metav1.DeleteOptions, subresources ...string) error {
			n := calls.Add(1)
			if n == 1 {
				return apierrors.NewConflict(
					schema.GroupResource{Group: folders.GroupVersion.Group, Resource: "folders"},
					name,
					fmt.Errorf("requested RV does not match current RV"),
				)
			}
			return nil
		},
	}
	clients.On("ForResource", mock.Anything, mock.Anything).Return(client, schema.GroupVersionKind{}, nil)

	f := &finalizer{
		lister:        resourceLister,
		clientFactory: clientFactory,
		metrics:       func() *finalizerMetrics { m := registerFinalizerMetrics(prometheus.NewRegistry()); return &m }(),
		maxWorkers:    1,
	}

	repo := &provisioning.Repository{ObjectMeta: metav1.ObjectMeta{Name: "my-repo", Namespace: "default"}}
	count, err := f.deleteExistingItems(t.Context(), repo)
	assert.NoError(t, err)
	assert.Equal(t, 1, count)
	assert.Equal(t, int32(2), calls.Load(), "delete should have been retried once after the initial conflict")
}

// TestReleaseExistingItems_ReturnsErrorWhenConflictPersists ensures the retry
// budget is bounded: if every attempt returns Conflict, the finalizer surfaces
// the error rather than looping forever.
func TestReleaseExistingItems_ReturnsErrorWhenConflictPersists(t *testing.T) {
	items := provisioning.ResourceList{
		Items: []provisioning.ResourceListItem{
			{Group: folders.GroupVersion.Group, Resource: "folders", Name: "folder-a", Path: "a"},
		},
	}

	resourceLister := resources.NewMockResourceLister(t)
	resourceLister.On("List", mock.Anything, "default", "my-repo", resources.ListOptions{}).Return(&items, nil)

	clientFactory := resources.NewMockClientFactory(t)
	clients := resources.NewMockResourceClients(t)
	clientFactory.On("Clients", mock.Anything, "default").Return(clients, nil)

	var calls atomic.Int32
	client := &mockDynamicClient{
		patchFunc: func(ctx context.Context, name string, pt types.PatchType, data []byte, options metav1.PatchOptions, subresources ...string) (*unstructured.Unstructured, error) {
			calls.Add(1)
			return nil, apierrors.NewConflict(
				schema.GroupResource{Group: folders.GroupVersion.Group, Resource: "folders"},
				name,
				fmt.Errorf("requested RV does not match current RV"),
			)
		},
	}
	clients.On("ForResource", mock.Anything, mock.Anything).Return(client, schema.GroupVersionKind{}, nil)

	f := &finalizer{
		lister:        resourceLister,
		clientFactory: clientFactory,
		metrics:       func() *finalizerMetrics { m := registerFinalizerMetrics(prometheus.NewRegistry()); return &m }(),
		maxWorkers:    1,
	}

	repo := &provisioning.Repository{ObjectMeta: metav1.ObjectMeta{Name: "my-repo", Namespace: "default"}}
	_, err := f.releaseExistingItems(t.Context(), repo)
	assert.Error(t, err)
	assert.Greater(t, calls.Load(), int32(1), "finalizer should have retried at least once before giving up")
}

// TestProcess_RemovePendingJobsFinalizer verifies that the remove-pending-jobs finalizer clears
// the repository's job queue via the job queue cleaner.
func TestProcess_RemovePendingJobsFinalizer(t *testing.T) {
	jobs := NewMockJobQueueCleaner(t)
	jobs.On("CleanupQueue", mock.Anything, "default", "my-repo").Once().Return(3, nil)

	metrics := registerFinalizerMetrics(prometheus.NewRegistry())
	f := &finalizer{
		jobs:    jobs,
		metrics: &metrics,
	}

	repo := mockRepo{name: "my-repo", namespace: "default"}
	cfg := repo.Config()
	cfg.Finalizers = []string{repository.RemovePendingJobsFinalizer}
	err := f.process(t.Context(), cfg)
	assert.NoError(t, err)
}

// TestProcess_RemovePendingJobsFinalizer_Error verifies that a failure clearing the
// queue is surfaced as a finalizer error.
func TestProcess_RemovePendingJobsFinalizer_Error(t *testing.T) {
	jobs := NewMockJobQueueCleaner(t)
	jobs.On("CleanupQueue", mock.Anything, "default", "my-repo").Once().Return(0, assert.AnError)

	metrics := registerFinalizerMetrics(prometheus.NewRegistry())
	f := &finalizer{
		jobs:    jobs,
		metrics: &metrics,
	}

	repo := mockRepo{name: "my-repo", namespace: "default"}
	cfg := repo.Config()
	cfg.Finalizers = []string{repository.RemovePendingJobsFinalizer}
	err := f.process(t.Context(), cfg)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "clear job queue")
}

func TestProcess_OrphanFinalizers_WaitForRunningJobs(t *testing.T) {
	testCases := []struct {
		name              string
		finalizers        []string
		countErr          error
		blockingFinalizer string
	}{
		{name: "release orphan waits for running jobs", finalizers: []string{repository.ReleaseOrphanResourcesFinalizer}},
		{name: "remove orphan waits for running jobs", finalizers: []string{repository.RemoveOrphanResourcesFinalizer}},
		{
			name: "waits after clearing the queue and before the cleanup finalizer",
			finalizers: []string{
				repository.RemovePendingJobsFinalizer,
				repository.CleanFinalizer,
				repository.RemoveOrphanResourcesFinalizer,
			},
		},
		{
			name:              "count error blames release orphan when both orphan finalizers are set",
			finalizers:        []string{repository.ReleaseOrphanResourcesFinalizer, repository.RemoveOrphanResourcesFinalizer},
			countErr:          assert.AnError,
			blockingFinalizer: repository.ReleaseOrphanResourcesFinalizer,
		},
		{
			name:              "count error blames remove orphan",
			finalizers:        []string{repository.RemoveOrphanResourcesFinalizer},
			countErr:          assert.AnError,
			blockingFinalizer: repository.RemoveOrphanResourcesFinalizer,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			jobs := NewMockJobQueueCleaner(t)
			if slices.Contains(tc.finalizers, repository.RemovePendingJobsFinalizer) {
				jobs.On("CleanupQueue", mock.Anything, "default", "my-repo").Once().Return(0, nil)
			}
			jobs.On("CountRunning", mock.Anything, "default", "my-repo").Once().Return(1, tc.countErr)

			metrics := registerFinalizerMetrics(prometheus.NewRegistry())
			f := &finalizer{
				jobs:        jobs,
				lister:      resources.NewMockResourceLister(t),
				repoFactory: repository.NewMockFactory(t),
				metrics:     &metrics,
			}

			repo := mockRepo{name: "my-repo", namespace: "default"}
			cfg := repo.Config()
			cfg.Finalizers = tc.finalizers
			err := f.process(t.Context(), cfg)

			if tc.blockingFinalizer == "" {
				assert.ErrorIs(t, err, errJobsRunning)
				return
			}
			var fe *finalizerError
			require.ErrorAs(t, err, &fe)
			assert.Equal(t, tc.blockingFinalizer, fe.finalizer)
			assert.ErrorContains(t, err, "count running jobs")
		})
	}
}

// TestProcess_CleanFinalizer_BuildFailureBlocks verifies that when the cleanup
// finalizer can't build the repository (e.g. expired credentials), process fails
// so deletion is blocked — forcing it is done by removing the cleanup finalizer.
func TestProcess_CleanFinalizer_BuildFailureBlocks(t *testing.T) {
	factory := repository.NewMockFactory(t)
	factory.EXPECT().Build(mock.Anything, mock.Anything).Return(nil, assert.AnError)

	metrics := registerFinalizerMetrics(prometheus.NewRegistry())
	f := &finalizer{repoFactory: factory, metrics: &metrics}

	cfg := &provisioning.Repository{ObjectMeta: metav1.ObjectMeta{Name: "my-repo", Namespace: "default", Finalizers: []string{repository.CleanFinalizer}}}

	err := f.process(t.Context(), cfg)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "create repository from configuration")

	// The failure names the blocked finalizer so status.deletion can point the
	// user at the finalizer to force-remove.
	var fe *finalizerError
	if assert.ErrorAs(t, err, &fe) {
		assert.Equal(t, repository.CleanFinalizer, fe.finalizer)
	}
}

// TestProcess_CleanFinalizer_SkipsWebhookWhenNotWebhookCapable verifies the
// cleanup finalizer is a no-op when the built repository has no webhook client.
func TestProcess_CleanFinalizer_SkipsWebhookWhenNotWebhookCapable(t *testing.T) {
	cfg := &provisioning.Repository{ObjectMeta: metav1.ObjectMeta{Name: "my-repo", Namespace: "default", Finalizers: []string{repository.CleanFinalizer}}}

	factory := repository.NewMockFactory(t)
	factory.EXPECT().Build(mock.Anything, mock.Anything).Return(nonWebhookRepo{cfg: cfg}, nil)

	metrics := registerFinalizerMetrics(prometheus.NewRegistry())
	f := &finalizer{repoFactory: factory, metrics: &metrics}

	err := f.process(t.Context(), cfg)
	assert.NoError(t, err)
}

// TestProcess_CleanFinalizer_RecordsErrorCause verifies that a webhook-deletion
// failure is classified into the finalizer metric's cause label the same way
// as the reconcile-error metric, so SLOs can filter out user-caused failures
// (e.g. revoked credentials) here too.
func TestProcess_CleanFinalizer_RecordsErrorCause(t *testing.T) {
	testCases := []struct {
		name        string
		deleteErr   error
		expectCause string
	}{
		{
			name:        "permission denied classifies as user",
			deleteErr:   repository.ErrPermissionDenied,
			expectCause: reconcileCauseUser,
		},
		{
			name:        "generic failure classifies as system",
			deleteErr:   assert.AnError,
			expectCause: reconcileCauseSystem,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			repo := mockRepo{
				name:      "my-repo",
				namespace: "default",
				onDeleteFunc: func(ctx context.Context) error {
					return tc.deleteErr
				},
			}
			factory := repository.NewMockFactory(t)
			factory.EXPECT().Build(mock.Anything, mock.Anything).Return(repo, nil)

			metrics := registerFinalizerMetrics(prometheus.NewRegistry())
			f := &finalizer{repoFactory: factory, metrics: &metrics}

			cfg := repo.Config()
			cfg.Finalizers = []string{repository.CleanFinalizer}
			err := f.process(t.Context(), cfg)
			assert.Error(t, err)

			assert.Equal(t, float64(1), testutil.ToFloat64(
				metrics.finalizerProcessedTotal.WithLabelValues(repository.CleanFinalizer, metricutils.ErrorOutcome, tc.expectCause),
			))
		})
	}
}

// TestProcess_RemoveOrphanResourcesFinalizer_NonEmptyFolderRecordsUserCause
// verifies that a deletion blocked by unmanaged resources in a repository folder
// is counted as user-caused, matching status.deletion, so it does not burn the
// finalizer SLO while waiting for the user to move or remove those resources.
func TestProcess_RemoveOrphanResourcesFinalizer_NonEmptyFolderRecordsUserCause(t *testing.T) {
	items := provisioning.ResourceList{Items: []provisioning.ResourceListItem{
		{Group: folders.GroupVersion.Group, Resource: "folders", Name: "shared-folder", Title: "Shared folder", Path: "shared"},
	}}
	resourceLister := resources.NewMockResourceLister(t)
	resourceLister.On("List", mock.Anything, "default", "my-repo", resources.ListOptions{}).Return(&items, nil)

	clientFactory := resources.NewMockClientFactory(t)
	clients := resources.NewMockResourceClients(t)
	clientFactory.On("Clients", mock.Anything, "default").Return(clients, nil)

	client := &mockDynamicClient{
		deleteFunc: func(_ context.Context, _ string, _ metav1.DeleteOptions, _ ...string) error {
			return &apierrors.StatusError{ErrStatus: metav1.Status{
				Code: http.StatusBadRequest, Details: &metav1.StatusDetails{UID: "folder.not-empty"},
			}}
		},
	}
	clients.On("ForResource", mock.Anything, schema.GroupVersionResource{
		Group: folders.GroupVersion.Group, Resource: "folders",
	}).Return(client, schema.GroupVersionKind{}, nil).Once()

	metrics := registerFinalizerMetrics(prometheus.NewRegistry())
	jobs := NewMockJobQueueCleaner(t)
	jobs.On("CountRunning", mock.Anything, "default", "my-repo").Return(0, nil)
	f := &finalizer{lister: resourceLister, clientFactory: clientFactory, jobs: jobs, metrics: &metrics, maxWorkers: 1}

	err := f.process(t.Context(), &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "my-repo",
			Namespace:  "default",
			Finalizers: []string{repository.RemoveOrphanResourcesFinalizer},
		},
	})
	require.Error(t, err)

	assert.Equal(t, float64(1), testutil.ToFloat64(
		metrics.finalizerProcessedTotal.WithLabelValues(repository.RemoveOrphanResourcesFinalizer, metricutils.ErrorOutcome, reconcileCauseUser),
	))
	assert.Equal(t, float64(0), testutil.ToFloat64(
		metrics.finalizerProcessedTotal.WithLabelValues(repository.RemoveOrphanResourcesFinalizer, metricutils.ErrorOutcome, reconcileCauseSystem),
	))
}

// nonWebhookRepo implements only repository.Repository (not WebhookRepository),
// standing in for a built repository that isn't webhook-capable.
type nonWebhookRepo struct {
	cfg *provisioning.Repository
}

func (r nonWebhookRepo) Config() *provisioning.Repository { return r.cfg }
func (r nonWebhookRepo) Test(context.Context) (*provisioning.TestResults, error) {
	panic("not needed for testing")
}

func (m mockDynamicClient) DeleteWithResult(ctx context.Context, name string, options metav1.DeleteOptions, subresources ...string) (metav1.APIResult, error) {
	return nil, m.Delete(ctx, name, options, subresources...)
}
