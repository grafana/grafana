package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/trace/noop"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"

	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/controller/mocks"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/informer"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	usinformer "github.com/grafana/grafana/pkg/storage/unified/informer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana-app-sdk/resource"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/connection"
	provisioningv0alpha1 "github.com/grafana/grafana/apps/provisioning/pkg/generated/applyconfiguration/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/generated/clientset/versioned/fake"
	client "github.com/grafana/grafana/apps/provisioning/pkg/generated/clientset/versioned/typed/provisioning/v0alpha1"
	listers "github.com/grafana/grafana/apps/provisioning/pkg/generated/listers/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/quotas"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository/git"
)

type mockProvisioningV0alpha1Interface struct {
	repositoriesFunc func(namespace string) client.RepositoryInterface
	connectionsFunc  func(namespace string) client.ConnectionInterface
}

func (m mockProvisioningV0alpha1Interface) RESTClient() rest.Interface {
	panic("not needed for testing")
}

func (m mockProvisioningV0alpha1Interface) HistoricJobs(namespace string) client.HistoricJobInterface {
	panic("not needed for testing")
}

func (m mockProvisioningV0alpha1Interface) Jobs(namespace string) client.JobInterface {
	panic("not needed for testing")
}

func (m mockProvisioningV0alpha1Interface) Connections(namespace string) client.ConnectionInterface {
	if m.connectionsFunc != nil {
		return m.connectionsFunc(namespace)
	}
	panic("not needed for testing")
}

func (m mockProvisioningV0alpha1Interface) Repositories(namespace string) client.RepositoryInterface {
	if m.repositoriesFunc != nil {
		return m.repositoriesFunc(namespace)
	}
	return nil
}

type mockRepoInterface struct {
	patchFunc func(ctx context.Context, name string, pt types.PatchType, data []byte, opts metav1.PatchOptions, subresources ...string) (result *provisioning.Repository, err error)
	getFunc   func(ctx context.Context, name string, opts metav1.GetOptions) (*provisioning.Repository, error)
}

func (m mockRepoInterface) Create(ctx context.Context, repository *provisioning.Repository, opts metav1.CreateOptions) (*provisioning.Repository, error) {
	panic("not needed for testing")
}

func (m mockRepoInterface) Update(ctx context.Context, repository *provisioning.Repository, opts metav1.UpdateOptions) (*provisioning.Repository, error) {
	panic("not needed for testing")
}

func (m mockRepoInterface) UpdateStatus(ctx context.Context, repository *provisioning.Repository, opts metav1.UpdateOptions) (*provisioning.Repository, error) {
	panic("not needed for testing")
}

func (m mockRepoInterface) Delete(ctx context.Context, name string, opts metav1.DeleteOptions) error {
	panic("not needed for testing")
}

func (m mockRepoInterface) DeleteCollection(ctx context.Context, opts metav1.DeleteOptions, listOpts metav1.ListOptions) error {
	panic("not needed for testing")
}

func (m mockRepoInterface) Get(ctx context.Context, name string, opts metav1.GetOptions) (*provisioning.Repository, error) {
	if m.getFunc != nil {
		return m.getFunc(ctx, name, opts)
	}
	panic("not needed for testing")
}

func repoClientWith(repoClient mockRepoInterface) *mockProvisioningV0alpha1Interface {
	return &mockProvisioningV0alpha1Interface{
		repositoriesFunc: func(string) client.RepositoryInterface { return repoClient },
	}
}

func (m mockRepoInterface) List(ctx context.Context, opts metav1.ListOptions) (*provisioning.RepositoryList, error) {
	panic("not needed for testing")
}

func (m mockRepoInterface) Watch(ctx context.Context, opts metav1.ListOptions) (watch.Interface, error) {
	panic("not needed for testing")
}

func (m mockRepoInterface) Patch(ctx context.Context, name string, pt types.PatchType, data []byte, opts metav1.PatchOptions, subresources ...string) (result *provisioning.Repository, err error) {
	if m.patchFunc != nil {
		return m.patchFunc(ctx, name, pt, data, opts, subresources...)
	}
	return nil, nil
}

func (m mockRepoInterface) Apply(ctx context.Context, repository *provisioningv0alpha1.RepositoryApplyConfiguration, opts metav1.ApplyOptions) (result *provisioning.Repository, err error) {
	panic("not needed for testing")
}

func (m mockRepoInterface) ApplyStatus(ctx context.Context, repository *provisioningv0alpha1.RepositoryApplyConfiguration, opts metav1.ApplyOptions) (result *provisioning.Repository, err error) {
	panic("not needed for testing")
}

type mockConnectionInterface struct {
	getFunc func(ctx context.Context, name string, opts metav1.GetOptions) (*provisioning.Connection, error)
}

func (m mockConnectionInterface) Create(_ context.Context, _ *provisioning.Connection, _ metav1.CreateOptions) (*provisioning.Connection, error) {
	panic("not needed for testing")
}

func (m mockConnectionInterface) Update(_ context.Context, _ *provisioning.Connection, _ metav1.UpdateOptions) (*provisioning.Connection, error) {
	panic("not needed for testing")
}

func (m mockConnectionInterface) UpdateStatus(_ context.Context, _ *provisioning.Connection, _ metav1.UpdateOptions) (*provisioning.Connection, error) {
	panic("not needed for testing")
}

func (m mockConnectionInterface) Delete(_ context.Context, _ string, _ metav1.DeleteOptions) error {
	panic("not needed for testing")
}

func (m mockConnectionInterface) DeleteCollection(_ context.Context, _ metav1.DeleteOptions, _ metav1.ListOptions) error {
	panic("not needed for testing")
}

func (m mockConnectionInterface) Get(ctx context.Context, name string, opts metav1.GetOptions) (*provisioning.Connection, error) {
	if m.getFunc != nil {
		return m.getFunc(ctx, name, opts)
	}
	panic("not needed for testing")
}

func (m mockConnectionInterface) List(_ context.Context, _ metav1.ListOptions) (*provisioning.ConnectionList, error) {
	panic("not needed for testing")
}

func (m mockConnectionInterface) Watch(_ context.Context, _ metav1.ListOptions) (watch.Interface, error) {
	panic("not needed for testing")
}

func (m mockConnectionInterface) Patch(_ context.Context, _ string, _ types.PatchType, _ []byte, _ metav1.PatchOptions, _ ...string) (*provisioning.Connection, error) {
	panic("not needed for testing")
}

func (m mockConnectionInterface) Apply(_ context.Context, _ *provisioningv0alpha1.ConnectionApplyConfiguration, _ metav1.ApplyOptions) (*provisioning.Connection, error) {
	panic("not needed for testing")
}

func (m mockConnectionInterface) ApplyStatus(_ context.Context, _ *provisioningv0alpha1.ConnectionApplyConfiguration, _ metav1.ApplyOptions) (*provisioning.Connection, error) {
	panic("not needed for testing")
}

var (
	_ client.ProvisioningV0alpha1Interface = (*mockProvisioningV0alpha1Interface)(nil)
	_ client.RepositoryInterface           = (*mockRepoInterface)(nil)
	_ client.ConnectionInterface           = (*mockConnectionInterface)(nil)
)

func TestRepositoryController_handleDelete(t *testing.T) {
	testCases := []struct {
		name          string
		finalizer     finalizerProcessor
		client        client.ProvisioningV0alpha1Interface
		statusPatcher StatusPatcher
		repo          *provisioning.Repository
		expectedErr   string
		expectedIs    error
	}{
		{
			name:          "No finalizers",
			finalizer:     nil,
			client:        nil,
			statusPatcher: nil,
			repo: &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{
					Finalizers: []string{},
				},
			},
		},
		{
			name: "Finalizers processed successfully",
			finalizer: func() finalizerProcessor {
				f := NewMockFinalizerProcessor(t)

				f.
					On("process", mock.Anything, mock.Anything).
					Once().
					Return(nil)

				return f
			}(),
			client: func() client.ProvisioningV0alpha1Interface {
				repo := &mockRepoInterface{
					patchFunc: func(ctx context.Context, name string, pt types.PatchType, data []byte, opts metav1.PatchOptions, subresources ...string) (result *provisioning.Repository, err error) {
						return &provisioning.Repository{}, nil
					},
				}
				c := &mockProvisioningV0alpha1Interface{
					repositoriesFunc: func(namespace string) client.RepositoryInterface {
						return repo
					},
				}

				return c
			}(),
			statusPatcher: nil,
			repo: &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{
					Finalizers: []string{
						repository.CleanFinalizer,
					},
				},
			},
		},
		{
			name: "Error when processing finalizer",
			finalizer: func() finalizerProcessor {
				f := NewMockFinalizerProcessor(t)

				f.
					On("process", mock.Anything, mock.Anything).
					Once().
					Return(assert.AnError)

				return f
			}(),
			statusPatcher: func() StatusPatcher {
				s := mocks.NewStatusPatcher(t)

				s.
					On("Patch", mock.Anything, mock.AnythingOfType("*v0alpha1.Repository"), mock.AnythingOfType("map[string]interface {}"), mock.AnythingOfType("map[string]interface {}")).
					Once().
					Return(nil) // Return nil error for the status patch

				return s
			}(),
			client: nil,
			repo: &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{
					Finalizers: []string{
						repository.CleanFinalizer,
					},
				},
			},
			expectedErr: "process finalizers: " + assert.AnError.Error(),
		},
		{
			name: "Running jobs do not record a delete error",
			finalizer: func() finalizerProcessor {
				f := NewMockFinalizerProcessor(t)
				f.On("process", mock.Anything, mock.Anything).Once().Return(errJobsRunning)
				return f
			}(),
			statusPatcher: mocks.NewStatusPatcher(t),
			repo: &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{
					Finalizers: []string{
						repository.RemovePendingJobsFinalizer,
					},
				},
			},
			expectedIs: errJobsRunning,
		},
		{
			name: "Error when patching finalizers",
			finalizer: func() finalizerProcessor {
				f := NewMockFinalizerProcessor(t)

				f.
					On("process", mock.Anything, mock.Anything).
					Once().
					Return(nil)

				return f
			}(),
			client: func() client.ProvisioningV0alpha1Interface {
				repo := &mockRepoInterface{
					patchFunc: func(ctx context.Context, name string, pt types.PatchType, data []byte, opts metav1.PatchOptions, subresources ...string) (result *provisioning.Repository, err error) {
						return &provisioning.Repository{}, assert.AnError
					},
				}
				c := &mockProvisioningV0alpha1Interface{
					repositoriesFunc: func(namespace string) client.RepositoryInterface {
						return repo
					},
				}

				return c
			}(),
			statusPatcher: func() StatusPatcher {
				// The removal-patch failure records status.deleteError too, so a
				// patcher must be present.
				s := mocks.NewStatusPatcher(t)
				s.
					On("Patch", mock.Anything, mock.AnythingOfType("*v0alpha1.Repository"), mock.AnythingOfType("map[string]interface {}"), mock.AnythingOfType("map[string]interface {}")).
					Once().
					Return(nil)
				return s
			}(),
			repo: &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{
					Finalizers: []string{
						repository.CleanFinalizer,
					},
				},
			},
			expectedErr: "remove finalizers: " + assert.AnError.Error(),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := &RepositoryController{
				finalizer:     tc.finalizer,
				client:        tc.client,
				statusPatcher: tc.statusPatcher,
				tracer:        tracing.InitializeTracerForTest(),
			}

			err := c.handleDelete(t.Context(), tc.repo)
			switch {
			case tc.expectedIs != nil:
				assert.Same(t, tc.expectedIs, err)
			case tc.expectedErr != "":
				assert.Error(t, err)
				assert.ErrorContains(t, err, tc.expectedErr)
			default:
				assert.NoError(t, err)
			}
		})
	}
}

// TestRepositoryController_handleDelete_RetriesOnConflict verifies that a
// transient RV conflict from the unified storage backend when removing
// finalizers is retried rather than failing the deletion flow. The apiserver
// translates this JSON Patch into a read-modify-write with PreviousRV set, so
// concurrent writes on the same Repository object legitimately race with it.
func TestRepositoryController_handleDelete_RetriesOnConflict(t *testing.T) {
	finalizer := NewMockFinalizerProcessor(t)
	finalizer.
		On("process", mock.Anything, mock.Anything).
		Once().
		Return(nil)

	var calls atomic.Int32
	repoClient := &mockRepoInterface{
		patchFunc: func(ctx context.Context, name string, pt types.PatchType, data []byte, opts metav1.PatchOptions, subresources ...string) (*provisioning.Repository, error) {
			n := calls.Add(1)
			if n == 1 {
				return nil, apierrors.NewConflict(
					schema.GroupResource{Group: provisioning.GROUP, Resource: "repositories"},
					name,
					errors.New("requested RV does not match current RV"),
				)
			}
			return &provisioning.Repository{}, nil
		},
	}

	c := &RepositoryController{
		finalizer: finalizer,
		tracer:    tracing.InitializeTracerForTest(),
		client: &mockProvisioningV0alpha1Interface{
			repositoriesFunc: func(string) client.RepositoryInterface { return repoClient },
		},
	}

	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Finalizers: []string{repository.CleanFinalizer},
		},
	}
	err := c.handleDelete(t.Context(), repo)
	require.NoError(t, err)
	require.Equal(t, int32(2), calls.Load(), "finalizer-removal patch should retry once after a conflict")
}

// TestRepositoryController_handleDelete_FinalizerNotFound verifies that a NotFound
// from the finalizers sends handleDelete to the live repository. The reconcile
// read can be behind the API server, so another reconcile may have finished the
// deletion already.
func TestRepositoryController_handleDelete_FinalizerNotFound(t *testing.T) {
	now := metav1.Now()
	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "my-repo",
			UID:               "uid-1",
			DeletionTimestamp: &now,
			Finalizers:        []string{repository.CleanFinalizer},
		},
	}
	gr := schema.GroupResource{Group: provisioning.GROUP, Resource: "repositories"}
	notFound := apierrors.NewNotFound(gr, "my-repo")

	finished := []struct {
		name string
		live *provisioning.Repository
		err  error
	}{
		{name: "repository is gone", err: notFound},
		{
			name: "repository has no finalizers left",
			live: &provisioning.Repository{ObjectMeta: metav1.ObjectMeta{Name: "my-repo", UID: "uid-1", DeletionTimestamp: &now}},
		},
		{
			name: "a new repository has the same name",
			live: &provisioning.Repository{ObjectMeta: metav1.ObjectMeta{Name: "my-repo", UID: "uid-2", Finalizers: []string{repository.CleanFinalizer}}},
		},
	}
	for _, tc := range finished {
		t.Run(tc.name, func(t *testing.T) {
			finalizer := NewMockFinalizerProcessor(t)
			finalizer.On("process", mock.Anything, mock.Anything).Once().Return(notFound)
			repoClient := mockRepoInterface{
				getFunc: func(context.Context, string, metav1.GetOptions) (*provisioning.Repository, error) {
					return tc.live, tc.err
				},
				patchFunc: func(context.Context, string, types.PatchType, []byte, metav1.PatchOptions, ...string) (*provisioning.Repository, error) {
					t.Error("the finalizers must not be patched")
					return nil, nil
				},
			}
			c := &RepositoryController{
				finalizer: finalizer,
				tracer:    tracing.InitializeTracerForTest(),
				client:    repoClientWith(repoClient),
			}

			require.NoError(t, c.handleDelete(t.Context(), repo))
		})
	}

	failed := []struct {
		name string
		live *provisioning.Repository
		err  error
	}{
		{name: "repository still waits for its finalizers", live: repo},
		{name: "live repository cannot be read", err: assert.AnError},
	}
	for _, tc := range failed {
		t.Run(tc.name, func(t *testing.T) {
			finalizer := NewMockFinalizerProcessor(t)
			finalizer.On("process", mock.Anything, mock.Anything).Once().Return(notFound)
			statusPatcher := mocks.NewStatusPatcher(t)
			statusPatcher.
				On("Patch", mock.Anything, mock.AnythingOfType("*v0alpha1.Repository"), mock.Anything, mock.Anything).
				Once().
				Return(nil)
			repoClient := mockRepoInterface{
				getFunc: func(context.Context, string, metav1.GetOptions) (*provisioning.Repository, error) {
					return tc.live, tc.err
				},
			}
			c := &RepositoryController{
				finalizer:       finalizer,
				statusPatcher:   statusPatcher,
				tracer:          tracing.InitializeTracerForTest(),
				deletionMetrics: registerRepositoryDeletionMetrics(prometheus.NewPedanticRegistry()),
				client:          repoClientWith(repoClient),
			}

			err := c.handleDelete(t.Context(), repo)
			require.ErrorIs(t, err, notFound)
			require.ErrorContains(t, err, "process finalizers")
		})
	}

	t.Run("other finalizer errors do not read the live repository", func(t *testing.T) {
		finalizer := NewMockFinalizerProcessor(t)
		finalizer.On("process", mock.Anything, mock.Anything).Once().Return(assert.AnError)
		statusPatcher := mocks.NewStatusPatcher(t)
		statusPatcher.
			On("Patch", mock.Anything, mock.AnythingOfType("*v0alpha1.Repository"), mock.Anything, mock.Anything).
			Once().
			Return(nil)
		repoClient := mockRepoInterface{
			getFunc: func(context.Context, string, metav1.GetOptions) (*provisioning.Repository, error) {
				t.Error("the live repository must not be read")
				return nil, nil
			},
		}
		c := &RepositoryController{
			finalizer:       finalizer,
			statusPatcher:   statusPatcher,
			tracer:          tracing.InitializeTracerForTest(),
			deletionMetrics: registerRepositoryDeletionMetrics(prometheus.NewPedanticRegistry()),
			client:          repoClientWith(repoClient),
		}

		require.ErrorIs(t, c.handleDelete(t.Context(), repo), assert.AnError)
	})
}

// TestRepositoryController_handleDelete_RepositoryAlreadyDeleted verifies that a
// NotFound from the finalizer-removal patch ends the deletion without an error.
// Another reconcile removed the finalizers first, and that reconcile counted the
// deletion.
func TestRepositoryController_handleDelete_RepositoryAlreadyDeleted(t *testing.T) {
	finalizer := NewMockFinalizerProcessor(t)
	finalizer.
		On("process", mock.Anything, mock.Anything).
		Once().
		Return(nil)

	repoClient := &mockRepoInterface{
		patchFunc: func(ctx context.Context, name string, pt types.PatchType, data []byte, opts metav1.PatchOptions, subresources ...string) (*provisioning.Repository, error) {
			return nil, apierrors.NewNotFound(schema.GroupResource{Group: provisioning.GROUP, Resource: "repositories"}, name)
		},
	}

	reg := prometheus.NewPedanticRegistry()
	c := &RepositoryController{
		finalizer:       finalizer,
		tracer:          tracing.InitializeTracerForTest(),
		deletionMetrics: registerRepositoryDeletionMetrics(reg),
		client: &mockProvisioningV0alpha1Interface{
			repositoriesFunc: func(string) client.RepositoryInterface { return repoClient },
		},
	}

	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Finalizers: []string{repository.CleanFinalizer},
		},
	}
	require.NoError(t, c.handleDelete(t.Context(), repo))
	assert.Equal(t, 0.0, counterValue(t, reg, repositoryDeletionsMetric), "the reconcile that finished the deletion counts it")
}

func TestRepositoryController_handleDelete_ReturnsErrorWhenConflictPersists(t *testing.T) {
	finalizer := NewMockFinalizerProcessor(t)
	finalizer.
		On("process", mock.Anything, mock.Anything).
		Once().
		Return(nil)

	var calls atomic.Int32
	repoClient := &mockRepoInterface{
		patchFunc: func(ctx context.Context, name string, pt types.PatchType, data []byte, opts metav1.PatchOptions, subresources ...string) (*provisioning.Repository, error) {
			calls.Add(1)
			return nil, apierrors.NewConflict(
				schema.GroupResource{Group: provisioning.GROUP, Resource: "repositories"},
				name,
				errors.New("requested RV does not match current RV"),
			)
		},
	}

	// The removal-patch failure is a blind spot for the finalizer SLO, so it must
	// be metered and recorded on status (deleteError + the structured deletion)
	// instead.
	statusPatcher := mocks.NewStatusPatcher(t)
	statusPatcher.
		On("Patch", mock.Anything, mock.AnythingOfType("*v0alpha1.Repository"),
			mock.AnythingOfType("map[string]interface {}"),
			mock.MatchedBy(func(op map[string]interface{}) bool {
				deletion, ok := op["value"].(*provisioning.DeletionStatus)
				return ok && deletion.Cause == provisioning.DeletionCauseSystem
			})).
		Once().
		Return(nil)

	reg := prometheus.NewPedanticRegistry()
	c := &RepositoryController{
		finalizer:       finalizer,
		tracer:          tracing.InitializeTracerForTest(),
		statusPatcher:   statusPatcher,
		deletionMetrics: registerRepositoryDeletionMetrics(reg),
		client: &mockProvisioningV0alpha1Interface{
			repositoriesFunc: func(string) client.RepositoryInterface { return repoClient },
		},
	}

	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Finalizers: []string{repository.CleanFinalizer},
		},
	}
	err := c.handleDelete(t.Context(), repo)
	require.Error(t, err)
	require.ErrorContains(t, err, "remove finalizers")
	require.Greater(t, calls.Load(), int32(1), "should retry at least once before giving up")
	assert.Equal(t, 1.0, deletionErrorsByStage(t, reg, deletionStageRemoveFinalizers))
}

// TestRepositoryController_handleDelete_ObservesPendingAge verifies the wiring
// from handleDelete to the pending-age histogram and the completion counter: a
// terminating repository observes its age, and the deletion is counted once when
// its finalizers are removed.
func TestRepositoryController_handleDelete_ObservesPendingAge(t *testing.T) {
	finalizer := NewMockFinalizerProcessor(t)
	finalizer.
		On("process", mock.Anything, mock.Anything).
		Once().
		Return(nil)

	repoClient := &mockRepoInterface{
		patchFunc: func(ctx context.Context, name string, pt types.PatchType, data []byte, opts metav1.PatchOptions, subresources ...string) (*provisioning.Repository, error) {
			return &provisioning.Repository{}, nil
		},
	}

	reg := prometheus.NewPedanticRegistry()
	c := &RepositoryController{
		finalizer:       finalizer,
		tracer:          tracing.InitializeTracerForTest(),
		deletionMetrics: registerRepositoryDeletionMetrics(reg),
		client: &mockProvisioningV0alpha1Interface{
			repositoriesFunc: func(string) client.RepositoryInterface { return repoClient },
		},
	}

	deletion := metav1.NewTime(time.Now().Add(-30 * time.Minute))
	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			DeletionTimestamp: &deletion,
			Finalizers:        []string{repository.CleanFinalizer},
		},
	}
	err := c.handleDelete(t.Context(), repo)
	require.NoError(t, err)
	assert.Equal(t, uint64(1), histogramCount(t, reg, repositoryDeletionPendingMetric))
	assert.Equal(t, 1.0, counterValue(t, reg, repositoryDeletionsMetric))
}

func TestRepositoryController_handleDelete_ObservesPendingCauseBeforeFinalizers(t *testing.T) {
	tests := []struct {
		name   string
		status provisioning.RepositoryStatus
		cause  string
	}{
		{name: "no recorded failure", cause: ""},
		{
			name: "user cause takes precedence over legacy error",
			status: provisioning.RepositoryStatus{
				DeleteError: "connection refused",
				Deletion:    &provisioning.DeletionStatus{Cause: provisioning.DeletionCauseUser, Message: "provider rejected deletion"},
			},
			cause: reconcileCauseUser,
		},
		{
			name: "message does not override system cause",
			status: provisioning.RepositoryStatus{
				Deletion: &provisioning.DeletionStatus{Cause: provisioning.DeletionCauseSystem, Message: "permission denied"},
			},
			cause: reconcileCauseSystem,
		},
		{
			name: "structured failure without cause",
			status: provisioning.RepositoryStatus{
				Deletion: &provisioning.DeletionStatus{State: provisioning.DeletionStateBlocked, Message: "permission denied"},
			},
			cause: reconcileCauseSystem,
		},
		{
			name: "unknown cause stays bounded",
			status: provisioning.RepositoryStatus{
				Deletion: &provisioning.DeletionStatus{Cause: "unexpected-cause"},
			},
			cause: reconcileCauseSystem,
		},
		{
			name:   "legacy failure without structured status",
			status: provisioning.RepositoryStatus{DeleteError: "permission denied"},
			cause:  reconcileCauseSystem,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reg := prometheus.NewPedanticRegistry()
			finalizer := NewMockFinalizerProcessor(t)
			finalizer.On("process", mock.Anything, mock.Anything).Once().Run(func(mock.Arguments) {
				assert.Equal(t, uint64(1), histogramCountWithLabel(t, reg, repositoryDeletionPendingMetric, "cause", tc.cause))
			}).Return(nil)
			repoClient := &mockRepoInterface{
				patchFunc: func(ctx context.Context, name string, pt types.PatchType, data []byte, opts metav1.PatchOptions, subresources ...string) (*provisioning.Repository, error) {
					return &provisioning.Repository{}, nil
				},
			}
			c := &RepositoryController{
				finalizer:       finalizer,
				tracer:          tracing.InitializeTracerForTest(),
				deletionMetrics: registerRepositoryDeletionMetrics(reg),
				client: &mockProvisioningV0alpha1Interface{
					repositoriesFunc: func(string) client.RepositoryInterface { return repoClient },
				},
			}
			deletion := metav1.NewTime(time.Now().Add(-30 * time.Minute))
			repo := &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{
					DeletionTimestamp: &deletion,
					Finalizers:        []string{repository.CleanFinalizer},
				},
				Status: tc.status,
			}
			require.NoError(t, c.handleDelete(t.Context(), repo))
			family := gatherMetrics(t, reg)[repositoryDeletionPendingMetric]
			require.NotNil(t, family)
			require.Len(t, family.GetMetric(), 1)
			assert.Equal(t, uint64(1), histogramCountWithLabel(t, reg, repositoryDeletionPendingMetric, "cause", tc.cause))
		})
	}
}

func TestRepositoryController_handleDelete_RecordsCauseForNextReconcile(t *testing.T) {
	tests := []struct {
		name  string
		err   error
		cause provisioning.DeletionCause
	}{
		{name: "repository unauthorized", err: repository.ErrUnauthorized, cause: provisioning.DeletionCauseUser},
		{name: "repository permission denied", err: repository.ErrPermissionDenied, cause: provisioning.DeletionCauseUser},
		{name: "connection authentication", err: connection.ErrAuthentication, cause: provisioning.DeletionCauseUser},
		{name: "connection not found", err: connection.ErrNotFound, cause: provisioning.DeletionCauseUser},
		{name: "connection repository access", err: connection.ErrRepositoryAccess, cause: provisioning.DeletionCauseUser},
		{name: "infrastructure failure", err: errors.New("connection reset by peer"), cause: provisioning.DeletionCauseSystem},
		{name: "misleading message", err: errors.New("permission denied"), cause: provisioning.DeletionCauseSystem},
		{
			name: "non-empty folder",
			err: &nonEmptyFolderError{
				folder: &provisioning.ResourceListItem{Name: "folder-1", Title: "Folder one"},
			},
			cause: provisioning.DeletionCauseUser,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			finalizer := NewMockFinalizerProcessor(t)
			finalizer.On("process", mock.Anything, mock.Anything).Twice().Return(&finalizerError{
				finalizer: repository.CleanFinalizer,
				err:       fmt.Errorf("delete webhook: %w", tc.err),
			})
			patcher := &capturePatcher{}
			reg := prometheus.NewPedanticRegistry()
			deletion := metav1.NewTime(time.Now().Add(-30 * time.Minute))
			repo := &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{
					DeletionTimestamp: &deletion,
					Finalizers:        []string{repository.CleanFinalizer},
				},
			}
			c := &RepositoryController{
				finalizer:       finalizer,
				statusPatcher:   patcher,
				tracer:          tracing.InitializeTracerForTest(),
				deletionMetrics: registerRepositoryDeletionMetrics(reg),
			}

			require.ErrorIs(t, c.handleDelete(t.Context(), repo), tc.err)
			require.Len(t, patcher.ops, 2)
			recorded := patcher.ops[1]["value"].(*provisioning.DeletionStatus)
			assert.Equal(t, tc.cause, recorded.Cause)
			assert.Equal(t, repository.CleanFinalizer, recorded.Finalizer)
			assert.Equal(t, uint64(1), histogramCountWithLabel(t, reg, repositoryDeletionPendingMetric, "cause", ""))

			data, err := json.Marshal(recorded)
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(data, &repo.Status.Deletion))
			repo.Status.DeleteError = recorded.Message
			require.ErrorIs(t, c.handleDelete(t.Context(), repo), tc.err)
			assert.Equal(t, uint64(1), histogramCountWithLabel(t, reg, repositoryDeletionPendingMetric, "cause", string(tc.cause)))
			assert.Len(t, patcher.ops, 2, "unchanged status must not trigger another patch")
		})
	}
}

// TestRepositoryController_handleDelete_EmptyFinalizersDoesNotCount verifies that
// re-observing a terminating repository whose finalizers are already gone (an
// informer re-enqueue before GC, or a resync while it lingers) does not
// re-increment the completion counter -- it would otherwise double-count the same
// deletion.
func TestRepositoryController_handleDelete_EmptyFinalizersDoesNotCount(t *testing.T) {
	reg := prometheus.NewPedanticRegistry()
	c := &RepositoryController{
		tracer:          tracing.InitializeTracerForTest(),
		deletionMetrics: registerRepositoryDeletionMetrics(reg),
	}

	deletion := metav1.NewTime(time.Now().Add(-30 * time.Minute))
	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			DeletionTimestamp: &deletion,
		},
	}
	err := c.handleDelete(t.Context(), repo)
	require.NoError(t, err)
	// Age is still observed, but the deletion is not (re-)counted.
	assert.Equal(t, uint64(1), histogramCount(t, reg, repositoryDeletionPendingMetric))
	assert.Equal(t, 0.0, counterValue(t, reg, repositoryDeletionsMetric))
}

// TestRepositoryController_updateDeleteStatus_SkipsWhenUnchanged guards against a
// hot-loop: re-writing the same status bumps the resourceVersion, which the
// informer turns back into a re-enqueue, so an unchanged status must not be
// patched. Both the legacy string and the structured status already match here,
// so nothing is written. A patcher with no expectations fails the test if Patch
// is called.
func TestRepositoryController_updateDeleteStatus_SkipsWhenUnchanged(t *testing.T) {
	c := &RepositoryController{statusPatcher: mocks.NewStatusPatcher(t)}
	repo := &provisioning.Repository{
		Status: provisioning.RepositoryStatus{
			DeleteError: "boom",
			Deletion: &provisioning.DeletionStatus{
				State:   provisioning.DeletionStateBlocked,
				Message: "boom",
				Cause:   provisioning.DeletionCauseSystem,
			},
		},
	}
	err := c.updateDeleteStatus(t.Context(), repo, errors.New("boom"))
	require.NoError(t, err)
}

func TestRepositoryController_updateDeleteStatus_BackfillsCause(t *testing.T) {
	for _, previousCause := range []provisioning.DeletionCause{"", provisioning.DeletionCauseSystem} {
		t.Run("previous cause="+string(previousCause), func(t *testing.T) {
			patcher := &capturePatcher{}
			c := &RepositoryController{statusPatcher: patcher}
			err := fmt.Errorf("remove finalizers: %w", repository.ErrPermissionDenied)
			repo := &provisioning.Repository{
				Status: provisioning.RepositoryStatus{
					DeleteError: err.Error(),
					Deletion: &provisioning.DeletionStatus{
						State:   provisioning.DeletionStateBlocked,
						Message: err.Error(),
						Cause:   previousCause,
					},
				},
			}
			require.NoError(t, c.updateDeleteStatus(t.Context(), repo, err))
			require.Len(t, patcher.ops, 2)
			deletion := patcher.ops[1]["value"].(*provisioning.DeletionStatus)
			assert.Equal(t, provisioning.DeletionCauseUser, deletion.Cause)
		})
	}
}

// TestRepositoryController_updateDeleteStatus_BackfillsMissingStructuredStatus
// verifies a repository wedged before status.deletion existed - the legacy
// deleteError already matches but the structured status is absent - is still
// patched so the blocking finalizer gets backfilled rather than skipped forever.
func TestRepositoryController_updateDeleteStatus_BackfillsMissingStructuredStatus(t *testing.T) {
	patcher := mocks.NewStatusPatcher(t)
	patcher.
		On("Patch", mock.Anything, mock.AnythingOfType("*v0alpha1.Repository"),
			mock.MatchedBy(func(op map[string]interface{}) bool {
				return op["path"] == "/status/deleteError"
			}),
			mock.MatchedBy(func(op map[string]interface{}) bool {
				ds, ok := op["value"].(*provisioning.DeletionStatus)
				return ok && ds.Finalizer == repository.CleanFinalizer
			}),
		).
		Once().
		Return(nil)
	c := &RepositoryController{statusPatcher: patcher}
	wrapped := fmt.Errorf("remove finalizers: %w", &finalizerError{
		finalizer: repository.CleanFinalizer,
		err:       errors.New("boom"),
	})
	// deleteError already equals the error, but status.deletion is nil (pre-upgrade).
	repo := &provisioning.Repository{
		Status: provisioning.RepositoryStatus{DeleteError: wrapped.Error()},
	}
	err := c.updateDeleteStatus(t.Context(), repo, wrapped)
	require.NoError(t, err)
}

// TestRepositoryController_updateDeleteStatus_UsesAddOp verifies the patch uses
// "add" (not "replace") so it creates the omitempty deleteError/deletion fields
// on the first failure, and only patches when the error actually changed. It
// writes both the legacy deleteError string and the structured deletion field.
func TestRepositoryController_updateDeleteStatus_UsesAddOp(t *testing.T) {
	patcher := mocks.NewStatusPatcher(t)
	patcher.
		On("Patch", mock.Anything, mock.AnythingOfType("*v0alpha1.Repository"),
			mock.MatchedBy(func(op map[string]interface{}) bool {
				return op["op"] == "add" && op["path"] == "/status/deleteError" && op["value"] == "new"
			}),
			mock.MatchedBy(func(op map[string]interface{}) bool {
				if op["op"] != "add" || op["path"] != "/status/deletion" {
					return false
				}
				ds, ok := op["value"].(*provisioning.DeletionStatus)
				return ok && ds.State == provisioning.DeletionStateBlocked && ds.Message == "new"
			}),
		).
		Once().
		Return(nil)
	c := &RepositoryController{statusPatcher: patcher}
	repo := &provisioning.Repository{
		Status: provisioning.RepositoryStatus{DeleteError: "old"},
	}
	err := c.updateDeleteStatus(t.Context(), repo, errors.New("new"))
	require.NoError(t, err)
}

// TestRepositoryController_updateDeleteStatus_NamesBlockingFinalizer verifies a
// finalizerError is unwrapped so status.deletion names the blocking finalizer,
// even when the error is wrapped by the caller.
func TestRepositoryController_updateDeleteStatus_NamesBlockingFinalizer(t *testing.T) {
	patcher := mocks.NewStatusPatcher(t)
	patcher.
		On("Patch", mock.Anything, mock.AnythingOfType("*v0alpha1.Repository"),
			mock.MatchedBy(func(op map[string]interface{}) bool {
				return op["path"] == "/status/deleteError"
			}),
			mock.MatchedBy(func(op map[string]interface{}) bool {
				ds, ok := op["value"].(*provisioning.DeletionStatus)
				return ok && ds.State == provisioning.DeletionStateBlocked &&
					ds.Finalizer == repository.CleanFinalizer
			}),
		).
		Once().
		Return(nil)
	c := &RepositoryController{statusPatcher: patcher}
	repo := &provisioning.Repository{}
	wrapped := fmt.Errorf("remove finalizers: %w", &finalizerError{
		finalizer: repository.CleanFinalizer,
		err:       errors.New("boom"),
	})
	err := c.updateDeleteStatus(t.Context(), repo, wrapped)
	require.NoError(t, err)
}

func TestRepositoryController_updateDeleteStatus_UsesNonEmptyFolderError(t *testing.T) {
	folderErr := &nonEmptyFolderError{
		folder: &provisioning.ResourceListItem{Name: "folder-1", Title: "Folder one"},
	}
	patcher := mocks.NewStatusPatcher(t)
	patcher.
		On("Patch", mock.Anything, mock.AnythingOfType("*v0alpha1.Repository"),
			mock.MatchedBy(func(op map[string]interface{}) bool {
				return op["path"] == "/status/deleteError" && op["value"] == folderErr.Error()
			}),
			mock.MatchedBy(func(op map[string]interface{}) bool {
				ds, ok := op["value"].(*provisioning.DeletionStatus)
				return ok && ds.Finalizer == repository.RemoveOrphanResourcesFinalizer &&
					ds.Message == folderErr.Error() && ds.Cause == provisioning.DeletionCauseUser
			}),
		).
		Once().
		Return(nil)

	c := &RepositoryController{statusPatcher: patcher}
	wrapped := fmt.Errorf("remove finalizers: %w", &finalizerError{finalizer: repository.RemoveOrphanResourcesFinalizer, err: folderErr})
	err := c.updateDeleteStatus(t.Context(), &provisioning.Repository{}, wrapped)
	require.NoError(t, err)
}

func TestShouldUseIncrementalSync(t *testing.T) {
	versioned := repository.NewMockVersioned(t)
	obj := &provisioning.Repository{
		Status: provisioning.RepositoryStatus{
			Sync: provisioning.SyncStatus{
				LastRef: "123",
			},
		},
	}
	latestRef := "456"

	largePolicy := repository.NewIncrementalSyncPolicy(1000)

	t.Run("should use incremental sync", func(t *testing.T) {
		versioned.On("CompareFiles", t.Context(), obj.Status.Sync.LastRef, latestRef).Return([]repository.VersionedFileChange{
			{
				Action: repository.FileActionDeleted,
				Path:   "test.json",
			},
		}, nil).Once()
		got, err := shouldUseIncrementalSync(t.Context(), versioned, obj, latestRef, largePolicy)
		assert.NoError(t, err)
		assert.True(t, got)
	})

	t.Run("should not use incremental sync when folder-only metadata is deleted", func(t *testing.T) {
		versioned.On("CompareFiles", t.Context(), obj.Status.Sync.LastRef, latestRef).Return([]repository.VersionedFileChange{
			{
				Action: repository.FileActionDeleted,
				Path:   "test/.keep",
			},
		}, nil).Once()
		got, err := shouldUseIncrementalSync(t.Context(), versioned, obj, latestRef, largePolicy)
		assert.NoError(t, err)
		assert.False(t, got)
	})

	t.Run("should use incremental sync when diff is one under the max size", func(t *testing.T) {
		policy := repository.NewIncrementalSyncPolicy(100)
		changes := make([]repository.VersionedFileChange, 99)
		for i := range changes {
			changes[i] = repository.VersionedFileChange{Action: repository.FileActionCreated, Path: "dashboards/d.json"}
		}
		versioned.On("CompareFiles", t.Context(), obj.Status.Sync.LastRef, latestRef).Return(changes, nil).Once()
		got, err := shouldUseIncrementalSync(t.Context(), versioned, obj, latestRef, policy)
		assert.NoError(t, err)
		assert.True(t, got, "diff one under threshold must stay incremental")
	})

	t.Run("should use incremental sync when diff is at the max size", func(t *testing.T) {
		policy := repository.NewIncrementalSyncPolicy(100)
		changes := make([]repository.VersionedFileChange, 100)
		for i := range changes {
			changes[i] = repository.VersionedFileChange{Action: repository.FileActionCreated, Path: "dashboards/d.json"}
		}
		versioned.On("CompareFiles", t.Context(), obj.Status.Sync.LastRef, latestRef).Return(changes, nil).Once()
		got, err := shouldUseIncrementalSync(t.Context(), versioned, obj, latestRef, policy)
		assert.NoError(t, err)
		assert.True(t, got, "diff at threshold must stay incremental (strict >)")
	})

	t.Run("should not use incremental sync when diff exceeds max size", func(t *testing.T) {
		policy := repository.NewIncrementalSyncPolicy(100)
		changes := make([]repository.VersionedFileChange, 101)
		for i := range changes {
			changes[i] = repository.VersionedFileChange{Action: repository.FileActionCreated, Path: "dashboards/d.json"}
		}
		versioned.On("CompareFiles", t.Context(), obj.Status.Sync.LastRef, latestRef).Return(changes, nil).Once()
		got, err := shouldUseIncrementalSync(t.Context(), versioned, obj, latestRef, policy)
		assert.NoError(t, err)
		assert.False(t, got, "diff above threshold must force a full sync")
	})

	t.Run("should use incremental sync when max is zero (unlimited)", func(t *testing.T) {
		policy := repository.NewIncrementalSyncPolicy(0)
		changes := make([]repository.VersionedFileChange, 1000)
		for i := range changes {
			changes[i] = repository.VersionedFileChange{Action: repository.FileActionCreated, Path: "dashboards/d.json"}
		}
		versioned.On("CompareFiles", t.Context(), obj.Status.Sync.LastRef, latestRef).Return(changes, nil).Once()
		got, err := shouldUseIncrementalSync(t.Context(), versioned, obj, latestRef, policy)
		assert.NoError(t, err)
		assert.True(t, got, "max_incremental_changes=0 disables the size check (unlimited)")
	})

	t.Run("propagates CompareFiles error without deciding", func(t *testing.T) {
		versioned.On("CompareFiles", t.Context(), obj.Status.Sync.LastRef, latestRef).Return(nil, assert.AnError).Once()
		got, err := shouldUseIncrementalSync(t.Context(), versioned, obj, latestRef, largePolicy)
		assert.Error(t, err)
		assert.False(t, got, "on CompareFiles error the decision defaults to full sync (returned as false)")
	})
}

// mockJobsQueueStore implements both jobs.Queue and jobs.Store for testing
type mockJobsQueueStore struct {
	*jobs.MockQueue
	*jobs.MockStore
}

func TestRepositoryController_process_UnhealthyRepositoryStatusUpdate(t *testing.T) {
	testCases := []struct {
		name                     string
		repo                     *provisioning.Repository
		healthStatus             provisioning.RepositoryHealthStatus
		hasHealthStatusChanged   bool
		expectedUnhealthyMessage bool
		description              string
	}{
		{
			name: "unhealthy repository should set unhealthy message in sync status",
			repo: &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "test-repo",
					Namespace:  "default",
					Generation: 1,
				},
				Spec: provisioning.RepositorySpec{
					Sync: provisioning.SyncOptions{
						Enabled:         true,
						IntervalSeconds: 300,
					},
				},
				Status: provisioning.RepositoryStatus{
					ObservedGeneration: 1,
					Health: provisioning.RepositoryHealthStatus{
						Healthy: true,
						Checked: time.Now().Add(-10 * time.Minute).UnixMilli(),
					},
					Sync: provisioning.SyncStatus{
						State:    provisioning.JobStateSuccess,
						Finished: time.Now().Add(-1 * time.Minute).UnixMilli(),
						Message:  []string{},
					},
				},
			},
			healthStatus: provisioning.RepositoryHealthStatus{
				Healthy: false,
				Error:   provisioning.HealthFailureHealth,
				Checked: time.Now().UnixMilli(),
				Message: []string{"connection failed"},
			},
			hasHealthStatusChanged:   true,
			expectedUnhealthyMessage: true,
			description:              "should set unhealthy message when repository becomes unhealthy",
		},
		{
			name: "unhealthy repository should not duplicate unhealthy message",
			repo: &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "test-repo",
					Namespace:  "default",
					Generation: 1,
				},
				Spec: provisioning.RepositorySpec{
					Sync: provisioning.SyncOptions{
						Enabled:         true,
						IntervalSeconds: 300,
					},
				},
				Status: provisioning.RepositoryStatus{
					ObservedGeneration: 1,
					Health: provisioning.RepositoryHealthStatus{
						Healthy: false,
						Checked: time.Now().Add(-2 * time.Minute).UnixMilli(),
					},
					Sync: provisioning.SyncStatus{
						State:    provisioning.JobStateError,
						Finished: time.Now().Add(-1 * time.Minute).UnixMilli(),
						Message:  []string{"Repository is unhealthy"},
					},
				},
			},
			healthStatus: provisioning.RepositoryHealthStatus{
				Healthy: false,
				Error:   provisioning.HealthFailureHealth,
				Checked: time.Now().UnixMilli(),
				Message: []string{"connection failed"},
			},
			hasHealthStatusChanged:   false,
			expectedUnhealthyMessage: false,
			description:              "should not set unhealthy message when it already exists",
		},
		{
			name: "healthy repository should clear unhealthy message",
			repo: &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "test-repo",
					Namespace:  "default",
					Generation: 1,
				},
				Spec: provisioning.RepositorySpec{
					Sync: provisioning.SyncOptions{
						Enabled:         true,
						IntervalSeconds: 300,
					},
				},
				Status: provisioning.RepositoryStatus{
					ObservedGeneration: 1,
					Health: provisioning.RepositoryHealthStatus{
						Healthy: false,
						Checked: time.Now().Add(-2 * time.Minute).UnixMilli(),
					},
					Sync: provisioning.SyncStatus{
						State:    provisioning.JobStateError,
						Finished: time.Now().Add(-1 * time.Minute).UnixMilli(),
						Message:  []string{"Repository is unhealthy"},
					},
				},
			},
			healthStatus: provisioning.RepositoryHealthStatus{
				Healthy: true,
				Checked: time.Now().UnixMilli(),
				Message: []string{},
			},
			hasHealthStatusChanged:   true,
			expectedUnhealthyMessage: false,
			description:              "should clear unhealthy message when repository becomes healthy",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			// Create controller
			rc := &RepositoryController{}

			// Determine sync status ops (this is a pure function, no mocks needed)
			syncOps := rc.determineSyncStatusOps(tc.repo, nil, tc.healthStatus, false)

			// Verify expectations
			hasUnhealthyOp := false
			hasClearUnhealthyOp := false
			for _, op := range syncOps {
				if path, ok := op["path"].(string); ok {
					if path == "/status/sync/message" {
						if messages, ok := op["value"].([]string); ok {
							if len(messages) > 0 && messages[0] == "Repository is unhealthy" {
								hasUnhealthyOp = true
							} else if len(messages) == 0 {
								hasClearUnhealthyOp = true
							}
						}
					}
				}
			}

			if tc.expectedUnhealthyMessage {
				assert.True(t, hasUnhealthyOp, tc.description+": expected unhealthy message operation")
			} else if len(tc.repo.Status.Sync.Message) > 0 && tc.healthStatus.Healthy {
				assert.True(t, hasClearUnhealthyOp, tc.description+": expected clear unhealthy message operation")
			}
		})
	}
}

func TestRepositoryController_shouldResync_StaleSyncStatus(t *testing.T) {
	testCases := []struct {
		name           string
		repo           *provisioning.Repository
		jobGetError    error
		expectedResync bool
		description    string
	}{
		{
			name: "stale sync status with Pending state - job not found",
			repo: &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-repo",
					Namespace: "default",
				},
				Spec: provisioning.RepositorySpec{
					Sync: provisioning.SyncOptions{
						Enabled:         true,
						IntervalSeconds: 300,
					},
				},
				Status: provisioning.RepositoryStatus{
					Sync: provisioning.SyncStatus{
						State:    provisioning.JobStatePending,
						JobID:    "test-job-123",
						Started:  time.Now().Add(-10 * time.Minute).UnixMilli(),
						Finished: time.Now().Add(-10 * time.Minute).UnixMilli(),
					},
				},
			},
			jobGetError:    apierrors.NewNotFound(schema.GroupResource{Resource: "jobs"}, "test-job-123"),
			expectedResync: true,
			description:    "should return true to trigger resync when job is not found",
		},
		{
			name: "stale sync status with Working state - job not found",
			repo: &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-repo",
					Namespace: "default",
				},
				Spec: provisioning.RepositorySpec{
					Sync: provisioning.SyncOptions{
						Enabled:         true,
						IntervalSeconds: 300,
					},
				},
				Status: provisioning.RepositoryStatus{
					Sync: provisioning.SyncStatus{
						State:    provisioning.JobStateWorking,
						JobID:    "test-job-456",
						Started:  time.Now().Add(-5 * time.Minute).UnixMilli(),
						Finished: time.Now().Add(-5 * time.Minute).UnixMilli(),
					},
				},
			},
			jobGetError:    apierrors.NewNotFound(schema.GroupResource{Resource: "jobs"}, "test-job-456"),
			expectedResync: true,
			description:    "should return true to trigger resync when working job is not found",
		},
		{
			name: "non-stale sync status - job exists",
			repo: &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-repo",
					Namespace: "default",
				},
				Spec: provisioning.RepositorySpec{
					Sync: provisioning.SyncOptions{
						Enabled:         true,
						IntervalSeconds: 300,
					},
				},
				Status: provisioning.RepositoryStatus{
					Sync: provisioning.SyncStatus{
						State:    provisioning.JobStatePending,
						JobID:    "test-job-789",
						Started:  time.Now().Add(-2 * time.Minute).UnixMilli(),
						Finished: time.Now().Add(-2 * time.Minute).UnixMilli(),
					},
				},
			},
			jobGetError:    nil,   // Job exists
			expectedResync: false, // Should continue with normal logic
			description:    "should continue with normal logic when job exists",
		},
		{
			name: "non-stale sync status - no JobID",
			repo: &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-repo",
					Namespace: "default",
				},
				Spec: provisioning.RepositorySpec{
					Sync: provisioning.SyncOptions{
						Enabled:         true,
						IntervalSeconds: 300,
					},
				},
				Status: provisioning.RepositoryStatus{
					Sync: provisioning.SyncStatus{
						State:    provisioning.JobStatePending,
						JobID:    "",
						Started:  time.Now().Add(-2 * time.Minute).UnixMilli(),
						Finished: time.Now().Add(-2 * time.Minute).UnixMilli(),
					},
				},
			},
			jobGetError:    nil,
			expectedResync: false,
			description:    "should not check when JobID is empty",
		},
		{
			name: "non-stale sync status - already finished",
			repo: &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-repo",
					Namespace: "default",
				},
				Spec: provisioning.RepositorySpec{
					Sync: provisioning.SyncOptions{
						Enabled:         true,
						IntervalSeconds: 300,
					},
				},
				Status: provisioning.RepositoryStatus{
					Sync: provisioning.SyncStatus{
						State:    provisioning.JobStateSuccess,
						JobID:    "test-job-999",
						Finished: time.Now().Add(-1 * time.Minute).UnixMilli(),
					},
				},
			},
			jobGetError:    nil,
			expectedResync: false,
			description:    "should not check when sync status is already finished",
		},
		{
			name: "stale sync status - job lookup error (non-NotFound)",
			repo: &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-repo",
					Namespace: "default",
				},
				Spec: provisioning.RepositorySpec{
					Sync: provisioning.SyncOptions{
						Enabled:         true,
						IntervalSeconds: 300,
					},
				},
				Status: provisioning.RepositoryStatus{
					Sync: provisioning.SyncStatus{
						State:    provisioning.JobStatePending,
						JobID:    "test-job-error",
						Started:  time.Now().Add(-2 * time.Minute).UnixMilli(),
						Finished: time.Now().Add(-2 * time.Minute).UnixMilli(),
					},
				},
			},
			jobGetError:    assert.AnError, // Non-NotFound error
			expectedResync: false,          // Should continue with normal logic
			description:    "should handle non-NotFound errors gracefully and continue with normal logic",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			// Create mocks
			mockQueue := jobs.NewMockQueue(t)
			mockStore := jobs.NewMockStore(t)
			mockJobs := &mockJobsQueueStore{
				MockQueue: mockQueue,
				MockStore: mockStore,
			}

			// Set up job Get mock
			if tc.repo.Status.Sync.JobID != "" && (tc.repo.Status.Sync.State == provisioning.JobStatePending || tc.repo.Status.Sync.State == provisioning.JobStateWorking) {
				mockStore.On("Get", mock.Anything, tc.repo.Namespace, tc.repo.Status.Sync.JobID).Return(nil, tc.jobGetError).Once()
			}

			// Create controller
			rc := &RepositoryController{
				jobs: mockJobs,
			}

			// Test shouldResync
			ctx := t.Context()
			result := rc.shouldResync(ctx, tc.repo)

			// Verify
			assert.Equal(t, tc.expectedResync, result, tc.description)
		})
	}
}

type intervalRepository struct {
	repository.Repository
	*repository.MockVersioned
}

var _ repository.Versioned = (*intervalRepository)(nil)

func newIntervalController(t *testing.T, state provisioning.JobState) (*RepositoryController, *provisioning.Repository, *intervalRepository, cache.Indexer, *capturePatcher) {
	t.Helper()
	obj := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{Name: "repo", Namespace: "default", Generation: 1},
		Spec: provisioning.RepositorySpec{
			Type: provisioning.GitRepositoryType,
			Sync: provisioning.SyncOptions{Enabled: true, IntervalSeconds: 300},
		},
		Status: provisioning.RepositoryStatus{
			ObservedGeneration: 1,
			Health:             provisioning.RepositoryHealthStatus{Healthy: true, Checked: time.Now().UnixMilli()},
			Sync: provisioning.SyncStatus{
				State: state, JobID: "previous-job", LastRef: "same-ref",
				Started:  time.Now().Add(-11 * time.Minute).UnixMilli(),
				Finished: time.Now().Add(-10 * time.Minute).UnixMilli(),
			},
		},
	}
	if state == provisioning.JobStateWarning {
		obj.Status.Sync.Message = []string{"dashboard is managed by another repository"}
	}
	indexer := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc})
	require.NoError(t, indexer.Add(obj))
	getter := informer.NewCachedRepositoryGetter(listers.NewRepositoryLister(indexer))
	patcher := &capturePatcher{}
	baseRepo := repository.NewMockRepository(t)
	baseRepo.On("Config").Return(obj)
	baseRepo.On("Test", mock.Anything).Return(&provisioning.TestResults{Success: true, Code: http.StatusOK}, nil)
	repo := &intervalRepository{baseRepo, repository.NewMockVersioned(t)}
	factory := repository.NewMockFactory(t)
	factory.On("Build", mock.Anything, mock.Anything).Return(repo, nil)
	healthMetrics := NewMockHealthMetricsRecorder(t)
	healthMetrics.On("RecordHealthCheck", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return()
	rc := &RepositoryController{
		repos:             getter,
		quotaGetter:       quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{}),
		quotaChecker:      NewRepositoryQuotaChecker(getter),
		healthChecker:     NewRepositoryHealthChecker(patcher, repository.NewTester(), healthMetrics),
		statusPatcher:     patcher,
		repoFactory:       factory,
		jobs:              &mockJobsQueueStore{MockQueue: jobs.NewMockQueue(t), MockStore: jobs.NewMockStore(t)},
		logger:            logging.DefaultLogger,
		tracer:            tracing.InitializeTracerForTest(),
		incrementalPolicy: repository.NewIncrementalSyncPolicy(1000),
	}
	return rc, obj, repo, indexer, patcher
}

func TestRepositoryController_process_IntervalNoop(t *testing.T) {
	for _, state := range []provisioning.JobState{provisioning.JobStateSuccess, provisioning.JobStateWarning} {
		t.Run(string(state), func(t *testing.T) {
			rc, obj, repo, indexer, patcher := newIntervalController(t, state)
			original := obj.DeepCopy()
			repo.MockVersioned.On("LatestRef", mock.Anything).Return(obj.Status.Sync.LastRef, nil).Once()
			before := time.Now().UnixMilli()

			_, err := rc.process("default/repo")
			require.NoError(t, err)
			op, found := patcher.findPatchOp("/status/sync/lastChecked")
			require.True(t, found, "an unchanged ref must reset the sync interval")
			require.Equal(t, "add", op["op"])
			lastChecked, ok := op["value"].(int64)
			require.True(t, ok)
			assert.GreaterOrEqual(t, lastChecked, before)
			assert.LessOrEqual(t, lastChecked, time.Now().UnixMilli())
			for _, op := range patcher.ops {
				if strings.HasPrefix(op["path"].(string), "/status/sync") {
					assert.Equal(t, "/status/sync/lastChecked", op["path"], "preserve the previous job's status and warnings")
				}
			}
			assert.Equal(t, original, obj, "the cached repository must not be mutated")

			updated := obj.DeepCopy()
			updated.Status.Sync.LastChecked = lastChecked
			require.NoError(t, indexer.Update(updated))
			assert.False(t, rc.shouldResync(t.Context(), updated))
			patcher.ops = nil
			_, err = rc.process("default/repo")
			require.NoError(t, err)
			assert.Empty(t, patcher.ops)
			repo.AssertNumberOfCalls(t, "LatestRef", 1)

			updated = updated.DeepCopy()
			updated.Status.Sync.LastChecked = time.Now().Add(-10 * time.Minute).UnixMilli()
			require.NoError(t, indexer.Update(updated))
			assert.True(t, rc.shouldResync(t.Context(), updated))
			repo.MockVersioned.On("LatestRef", mock.Anything).Return(obj.Status.Sync.LastRef, nil).Once()
			_, err = rc.process("default/repo")
			require.NoError(t, err)
			repo.AssertNumberOfCalls(t, "LatestRef", 2)
			_, found = patcher.findPatchOp("/status/sync/lastChecked")
			assert.True(t, found)
		})
	}
}

func TestRepositoryController_process_IntervalNoopPatchFailure(t *testing.T) {
	rc, obj, repo, _, patcher := newIntervalController(t, provisioning.JobStateSuccess)
	original := obj.DeepCopy()
	repo.MockVersioned.On("LatestRef", mock.Anything).Return(obj.Status.Sync.LastRef, nil).Once()
	patcher.err = assert.AnError

	_, err := rc.process("default/repo")
	require.ErrorIs(t, err, assert.AnError)
	_, found := patcher.findPatchOp("/status/sync/lastChecked")
	assert.True(t, found)
	assert.Equal(t, original, obj)
	assert.True(t, rc.shouldResync(t.Context(), obj), "a failed patch must leave the interval eligible for retry")
}

func TestRepositoryController_shouldResync_LastChecked(t *testing.T) {
	old := time.Now().Add(-10 * time.Minute).UnixMilli()
	recent := time.Now().Add(-time.Minute).UnixMilli()
	for _, tt := range []struct {
		name        string
		sync        provisioning.SyncStatus
		disabled    bool
		minInterval time.Duration
		want        bool
	}{
		{
			name: "missing lastChecked uses finished",
			sync: provisioning.SyncStatus{State: provisioning.JobStateSuccess, Finished: old},
			want: true,
		},
		{
			name: "recent finished without lastChecked",
			sync: provisioning.SyncStatus{State: provisioning.JobStateSuccess, Finished: recent},
		},
		{
			name: "recent unchanged ref check",
			sync: provisioning.SyncStatus{State: provisioning.JobStateSuccess, Finished: old, LastChecked: recent},
		},
		{
			name: "sync completed after the last check",
			sync: provisioning.SyncStatus{State: provisioning.JobStateSuccess, Finished: recent, LastChecked: old},
		},
		{
			name: "interval expired since both timestamps",
			sync: provisioning.SyncStatus{State: provisioning.JobStateSuccess, Finished: old, LastChecked: old},
			want: true,
		},
		{
			name: "warning uses the same interval",
			sync: provisioning.SyncStatus{State: provisioning.JobStateWarning, Finished: old, LastChecked: recent},
		},
		{
			name:        "system minimum interval still applies",
			sync:        provisioning.SyncStatus{State: provisioning.JobStateSuccess, Finished: old, LastChecked: old},
			minInterval: time.Hour,
		},
		{
			name:     "disabled sync stays disabled",
			sync:     provisioning.SyncStatus{State: provisioning.JobStateSuccess, Finished: old, LastChecked: old},
			disabled: true,
		},
		{
			name: "working job prevents resync",
			sync: provisioning.SyncStatus{State: provisioning.JobStateWorking, Finished: old, LastChecked: old},
		},
		{
			name: "long pending job prevents resync",
			sync: provisioning.SyncStatus{State: provisioning.JobStatePending, Finished: old, LastChecked: old},
		},
		{
			name: "lastChecked does not replace an initial sync",
			sync: provisioning.SyncStatus{LastChecked: old},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rc := &RepositoryController{minSyncInterval: tt.minInterval}
			obj := &provisioning.Repository{
				Spec: provisioning.RepositorySpec{Sync: provisioning.SyncOptions{
					Enabled: !tt.disabled, IntervalSeconds: 300,
				}},
				Status: provisioning.RepositoryStatus{Sync: tt.sync},
			}
			assert.Equal(t, tt.want, rc.shouldResync(t.Context(), obj))
		})
	}
}

func TestRepositoryController_shouldResync_MissingJobUsesFinished(t *testing.T) {
	for _, state := range []provisioning.JobState{provisioning.JobStatePending, provisioning.JobStateWorking} {
		t.Run(string(state), func(t *testing.T) {
			store := jobs.NewMockStore(t)
			store.On("Get", mock.Anything, "default", "missing-job").
				Return(nil, apierrors.NewNotFound(schema.GroupResource{Resource: "jobs"}, "missing-job")).Twice()
			rc := &RepositoryController{jobs: &mockJobsQueueStore{MockStore: store}}
			obj := &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{Namespace: "default"},
				Spec:       provisioning.RepositorySpec{Sync: provisioning.SyncOptions{Enabled: true, IntervalSeconds: 300}},
				Status: provisioning.RepositoryStatus{Sync: provisioning.SyncStatus{
					State: state, JobID: "missing-job",
					Finished:    time.Now().Add(-time.Hour).UnixMilli(),
					LastChecked: time.Now().UnixMilli(),
				}},
			}

			assert.True(t, rc.shouldResync(t.Context(), obj), "a recent interval check must not delay missing-job recovery")
			obj.Status.Sync.Finished = time.Now().UnixMilli()
			assert.False(t, rc.shouldResync(t.Context(), obj), "missing-job recovery must respect the interval since the last completed sync")
		})
	}
}

func TestRepositoryController_process_IntervalSyncJob(t *testing.T) {
	for _, tt := range []struct {
		name        string
		latestErr   error
		compareErr  error
		incremental bool
	}{
		{name: "changed ref", incremental: true},
		{name: "latest ref unavailable", latestErr: assert.AnError, incremental: true},
		{name: "comparison unavailable", compareErr: assert.AnError},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rc, obj, repo, _, patcher := newIntervalController(t, provisioning.JobStateSuccess)
			repo.MockVersioned.On("LatestRef", mock.Anything).Return("new-ref", tt.latestErr).Once()
			if tt.latestErr == nil {
				repo.MockVersioned.On("CompareFiles", mock.Anything, obj.Status.Sync.LastRef, "new-ref").
					Return([]repository.VersionedFileChange{{Action: repository.FileActionUpdated, Path: "dashboard.json"}}, tt.compareErr).Once()
			}
			rc.jobs.(*mockJobsQueueStore).MockQueue.On("Insert", mock.Anything, obj.Namespace, provisioning.JobSpec{
				Repository: obj.Name,
				Action:     provisioning.JobActionPull,
				Pull:       &provisioning.SyncJobOptions{Incremental: tt.incremental},
			}).Return(&provisioning.Job{ObjectMeta: metav1.ObjectMeta{Name: "new-job"}}, nil).Once()

			_, err := rc.process("default/repo")
			require.NoError(t, err)
			checkOp, found := patcher.findPatchOp("/status/sync/lastChecked")
			require.True(t, found, "every eligible interval check must refresh the timestamp, including failed ref lookups")
			assert.Equal(t, "add", checkOp["op"])
			assert.Greater(t, checkOp["value"].(int64), obj.Status.Sync.Finished)
			op, found := patcher.findPatchOp("/status/sync/state")
			require.True(t, found)
			assert.Equal(t, provisioning.JobStatePending, op["value"])
		})
	}
}

func TestRepositoryController_process_IntervalSyncJobCreationFailure(t *testing.T) {
	rc, obj, repo, indexer, patcher := newIntervalController(t, provisioning.JobStateSuccess)
	repo.MockVersioned.On("LatestRef", mock.Anything).Return("new-ref", nil).Twice()
	repo.MockVersioned.On("CompareFiles", mock.Anything, obj.Status.Sync.LastRef, "new-ref").
		Return([]repository.VersionedFileChange{{Action: repository.FileActionUpdated, Path: "dashboard.json"}}, nil).Twice()
	jobStore := rc.jobs.(*mockJobsQueueStore)
	jobSpec := provisioning.JobSpec{
		Repository: obj.Name,
		Action:     provisioning.JobActionPull,
		Pull:       &provisioning.SyncJobOptions{Incremental: true},
	}
	jobStore.MockQueue.On("Insert", mock.Anything, obj.Namespace, jobSpec).
		Return(nil, assert.AnError).Once()
	jobStore.MockQueue.On("Insert", mock.Anything, obj.Namespace, jobSpec).
		Return(&provisioning.Job{ObjectMeta: metav1.ObjectMeta{Name: "new-job"}}, nil).Once()
	jobStore.MockStore.On("Get", mock.Anything, obj.Namespace, obj.Status.Sync.JobID).
		Return(nil, apierrors.NewNotFound(schema.GroupResource{Resource: "jobs"}, obj.Status.Sync.JobID)).Once()

	_, err := rc.process("default/repo")
	require.ErrorIs(t, err, assert.AnError)
	checkOp, found := patcher.findPatchOp("/status/sync/lastChecked")
	require.True(t, found, "the interval check attempt is recorded even if job creation fails")
	stateOp, found := patcher.findPatchOp("/status/sync/state")
	require.True(t, found)
	startedOp, found := patcher.findPatchOp("/status/sync/started")
	require.True(t, found)

	updated := obj.DeepCopy()
	updated.Status.Sync.LastChecked = checkOp["value"].(int64)
	updated.Status.Sync.State = stateOp["value"].(provisioning.JobState)
	updated.Status.Sync.Started = startedOp["value"].(int64)
	require.NoError(t, indexer.Update(updated))
	patcher.ops = nil

	_, err = rc.process("default/repo")
	require.NoError(t, err)
	repo.AssertNumberOfCalls(t, "LatestRef", 2)
	jobStore.MockQueue.AssertNumberOfCalls(t, "Insert", 2)
}

func TestRepositoryController_FullSyncLastChecked(t *testing.T) {
	for _, tt := range []struct {
		name        string
		initial     bool
		specChanged bool
		recovered   bool
		unversioned bool
		interval    bool
	}{
		{name: "initial sync", initial: true},
		{name: "spec changed during interval", specChanged: true, interval: true},
		{name: "health recovered during interval", recovered: true, interval: true},
		{name: "unversioned repository on interval", unversioned: true, interval: true},
		{name: "spec changed before interval", specChanged: true},
		{name: "health recovered before interval", recovered: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			obj := &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{Generation: 1},
				Spec:       provisioning.RepositorySpec{Sync: provisioning.SyncOptions{Enabled: true}},
				Status: provisioning.RepositoryStatus{
					ObservedGeneration: 1,
					Health:             provisioning.RepositoryHealthStatus{Healthy: !tt.recovered},
				},
			}
			if tt.initial {
				obj.Status.ObservedGeneration = 0
			}
			if tt.specChanged {
				obj.Generation++
			}
			var repo repository.Repository = repository.NewMockRepository(t)
			if !tt.unversioned {
				repo = &intervalRepository{repo, repository.NewMockVersioned(t)}
			}
			rc := &RepositoryController{tracer: tracing.InitializeTracerForTest()}
			health := provisioning.RepositoryHealthStatus{Healthy: true}
			before := time.Now().UnixMilli()

			opts := rc.determineSyncStrategy(t.Context(), obj, repo, tt.interval, false, health)
			require.Equal(t, &provisioning.SyncJobOptions{}, opts)
			patcher := &capturePatcher{ops: rc.determineSyncStatusOps(obj, opts, health, tt.interval)}
			op, found := patcher.findPatchOp("/status/sync/lastChecked")
			require.True(t, found, "every controller sync-job attempt should advance the timestamp")
			assert.GreaterOrEqual(t, op["value"].(int64), before)
			assert.LessOrEqual(t, op["value"].(int64), time.Now().UnixMilli())
		})
	}
}

func TestRepositoryController_determineSyncStrategy_SkippedInterval(t *testing.T) {
	for _, tt := range []struct {
		name     string
		enabled  bool
		blocked  bool
		healthy  bool
		interval bool
	}{
		{name: "disabled", healthy: true, interval: true},
		{name: "blocked", enabled: true, blocked: true, healthy: true, interval: true},
		{name: "unhealthy", enabled: true, interval: true},
		{name: "interval not due", enabled: true, healthy: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			obj := &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{Generation: 1},
				Spec:       provisioning.RepositorySpec{Sync: provisioning.SyncOptions{Enabled: tt.enabled}},
				Status: provisioning.RepositoryStatus{
					ObservedGeneration: 1,
					Health:             provisioning.RepositoryHealthStatus{Healthy: tt.healthy},
				},
			}
			repo := &intervalRepository{repository.NewMockRepository(t), repository.NewMockVersioned(t)}
			rc := &RepositoryController{tracer: tracing.InitializeTracerForTest()}
			shouldResync := tt.interval && tt.enabled
			health := obj.Status.Health
			if tt.blocked {
				health.Healthy = false
			}

			opts := rc.determineSyncStrategy(t.Context(), obj, repo, shouldResync, tt.blocked, health)
			assert.Nil(t, opts)
			ops := rc.determineSyncStatusOps(obj, opts, health, shouldResync)
			for _, op := range ops {
				assert.NotEqual(t, "/status/sync/lastChecked", op["path"], "skipping a check must not reset the sync interval")
			}
		})
	}
}

// capturePatcher captures all patch operations for inspection in tests.
type capturePatcher struct {
	ops []map[string]interface{}
	err error
}

func (c *capturePatcher) Patch(_ context.Context, _ *provisioning.Repository, patchOperations ...map[string]interface{}) error {
	c.ops = append(c.ops, patchOperations...)
	return c.err
}

// findPatchOp returns the last captured op for path, matching JSON Patch's
// sequential-apply semantics
func (c *capturePatcher) findPatchOp(path string) (map[string]interface{}, bool) {
	for _, v := range slices.Backward(c.ops) {
		if v["path"] == path {
			return v, true
		}
	}
	return nil, false
}

func TestRepositoryController_resolveQuotaStatus(t *testing.T) {
	lookupErr := errors.New("quota service failed")

	t.Run("new repository returns lookup error", func(t *testing.T) {
		reg := prometheus.NewPedanticRegistry()
		getter := quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{MaxRepositories: 10})
		getter.SetError(lookupErr)
		rc := &RepositoryController{
			quotaGetter:  getter,
			quotaMetrics: registerRepositoryQuotaMetrics(reg),
		}
		repo := &provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "repo"},
			Status:     provisioning.RepositoryStatus{ObservedGeneration: 0},
		}

		status, err := rc.resolveQuotaStatus(t.Context(), repo)
		require.ErrorIs(t, err, lookupErr)
		assert.ErrorContains(t, err, "failed to get quota status")
		assert.Equal(t, provisioning.QuotaStatus{}, status)
		assert.Equal(t, uint64(0), histogramCount(t, reg, repositoryQuotaAgeMetric))
		assert.Equal(t, 0.0, counterValue(t, reg, repositoryQuotaRefreshMetric))
		assert.Equal(t, 1.0, counterValue(t, reg, repositoryQuotaRefreshErrorsMetric))
	})

	t.Run("existing repository uses cached quota and its refresh timestamp", func(t *testing.T) {
		reg := prometheus.NewPedanticRegistry()
		getter := quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{})
		getter.SetError(lookupErr)
		rc := &RepositoryController{
			quotaGetter:  getter,
			quotaMetrics: registerRepositoryQuotaMetrics(reg),
		}
		updatedAt := time.Now().Add(-time.Minute).UnixMilli()
		repo := &provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "repo"},
			Status: provisioning.RepositoryStatus{
				ObservedGeneration: 1,
				Quota: provisioning.QuotaStatus{
					MaxRepositories:           5,
					MaxResourcesPerRepository: 100,
					UpdatedAt:                 updatedAt,
				},
			},
		}

		status, err := rc.resolveQuotaStatus(t.Context(), repo)
		require.NoError(t, err)
		assert.Equal(t, int64(5), status.MaxRepositories)
		assert.Equal(t, int64(100), status.MaxResourcesPerRepository)
		assert.Equal(t, updatedAt, status.UpdatedAt)
		assert.Equal(t, uint64(1), histogramCount(t, reg, repositoryQuotaAgeMetric))
		assert.Equal(t, 0.0, counterValue(t, reg, repositoryQuotaRefreshMetric))
		assert.Equal(t, 1.0, counterValue(t, reg, repositoryQuotaRefreshErrorsMetric))
	})

	t.Run("repeated failure preserves refresh timestamp and records increasing age", func(t *testing.T) {
		reg := prometheus.NewPedanticRegistry()
		getter := quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{})
		getter.SetError(lookupErr)
		rc := &RepositoryController{
			quotaGetter:  getter,
			quotaMetrics: registerRepositoryQuotaMetrics(reg),
		}
		updatedAt := time.Now().Add(-5 * time.Minute).UnixMilli()
		repo := &provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "repo"},
			Status: provisioning.RepositoryStatus{
				ObservedGeneration: 1,
				Quota: provisioning.QuotaStatus{
					MaxRepositories: 5,
					UpdatedAt:       updatedAt,
				},
			},
		}

		status, err := rc.resolveQuotaStatus(t.Context(), repo)
		require.NoError(t, err)
		assert.Equal(t, updatedAt, status.UpdatedAt)
		family := gatherMetrics(t, reg)[repositoryQuotaAgeMetric]
		histogram := family.GetMetric()[0].GetHistogram()
		assert.Equal(t, uint64(1), histogram.GetSampleCount())
		assert.InDelta(t, 300, histogram.GetSampleSum(), 1)
		firstAge := histogram.GetSampleSum()

		repo.Status.Quota = status
		status, err = rc.resolveQuotaStatus(t.Context(), repo)
		require.NoError(t, err)
		assert.Equal(t, updatedAt, status.UpdatedAt)
		histogram = gatherMetrics(t, reg)[repositoryQuotaAgeMetric].GetMetric()[0].GetHistogram()
		assert.Equal(t, uint64(2), histogram.GetSampleCount())
		assert.GreaterOrEqual(t, histogram.GetSampleSum()-firstAge, firstAge)
		assert.Equal(t, 0.0, counterValue(t, reg, repositoryQuotaRefreshMetric))
		assert.Equal(t, 2.0, counterValue(t, reg, repositoryQuotaRefreshErrorsMetric))
	})

	t.Run("successful refresh updates timestamp", func(t *testing.T) {
		reg := prometheus.NewPedanticRegistry()
		getter := quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{
			MaxRepositories:           8,
			MaxResourcesPerRepository: 200,
			UpdatedAt:                 time.Now().Add(-time.Hour).UnixMilli(),
		})
		rc := &RepositoryController{
			quotaGetter:  getter,
			quotaMetrics: registerRepositoryQuotaMetrics(reg),
		}
		repo := &provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "repo"},
			Status: provisioning.RepositoryStatus{
				ObservedGeneration: 1,
				Quota: provisioning.QuotaStatus{
					MaxRepositories: 5,
					UpdatedAt:       time.Now().Add(-5 * time.Minute).UnixMilli(),
				},
			},
		}
		before := time.Now().UnixMilli()

		status, err := rc.resolveQuotaStatus(t.Context(), repo)
		require.NoError(t, err)
		assert.Equal(t, int64(8), status.MaxRepositories)
		assert.Equal(t, int64(200), status.MaxResourcesPerRepository)
		assert.GreaterOrEqual(t, status.UpdatedAt, before)
		assert.LessOrEqual(t, status.UpdatedAt, time.Now().UnixMilli())
		assert.Equal(t, 0.0, counterValue(t, reg, repositoryQuotaRefreshMetric))
		assert.Equal(t, 0.0, counterValue(t, reg, repositoryQuotaRefreshErrorsMetric))
	})
}

// repoIDHandlerStub is a minimal repository.Repository that also implements
// repository.RepoIDHandler, so tests can drive the RepoID backfill branch in
// process() without needing a real gitlab/github repository.
type repoIDHandlerStub struct {
	cfg          *provisioning.Repository
	resolvedID   string
	shouldUpdate bool
}

var _ repository.Repository = (*repoIDHandlerStub)(nil)
var _ repository.RepoIDHandler = (*repoIDHandlerStub)(nil)

func (s *repoIDHandlerStub) Config() *provisioning.Repository { return s.cfg }

func (s *repoIDHandlerStub) Test(context.Context) (*provisioning.TestResults, error) {
	return &provisioning.TestResults{Success: true, Code: http.StatusOK}, nil
}

func (s *repoIDHandlerStub) ResolvedRepoID() string   { return s.resolvedID }
func (s *repoIDHandlerStub) ShouldUpdateRepoID() bool { return s.shouldUpdate }

// raceSimulatingPatcher approximates the apiserver's atomic JSON Patch
// application (see k8s.io/apiserver/pkg/endpoints/handlers/patch.go,
// jsonPatcher.applyJSPatch): all operations are evaluated against a single
// storage snapshot, and if any "test" operation fails, none of the patch's
// other operations are applied. This lets tests exercise what happens when a
// stale reconciliation's precondition no longer holds, without needing the
// real evanphx/json-patch dependency in this package.
type raceSimulatingPatcher struct {
	storage *provisioning.Repository
}

func (p *raceSimulatingPatcher) Patch(_ context.Context, _ *provisioning.Repository, patchOperations ...map[string]interface{}) error {
	for _, op := range patchOperations {
		if op["op"] != "test" {
			continue
		}
		path, _ := op["path"].(string)
		if path == "/spec/gitlab/url" {
			var currentURL string
			if p.storage.Spec.GitLab != nil {
				currentURL = p.storage.Spec.GitLab.URL
			}
			if currentURL != op["value"] {
				return apierrors.NewGenericServerResponse(
					http.StatusUnprocessableEntity, "", schema.GroupResource{}, "",
					fmt.Sprintf("test operation on %s failed", path), 0, false)
			}
		}
	}

	for _, op := range patchOperations {
		if op["op"] == "add" && op["path"] == "/spec/gitlab/repoID" && p.storage.Spec.GitLab != nil {
			p.storage.Spec.GitLab.RepoID, _ = op["value"].(string)
		}
	}

	return nil
}

// TestRepositoryController_process_RepoIDBackfillGuardsAgainstStaleURL verifies
// the fix for a reconciliation race: reconcile pass #1 reads url=A, resolves a
// RepoID against it, but a concurrent write changes the stored url to B before
// pass #1's patch lands. Without a "test" precondition on the url, the "add"
// for repoID would succeed unconditionally and silently pin the ID resolved
// for project A onto a repository that now points at project B.
func TestRepositoryController_process_RepoIDBackfillGuardsAgainstStaleURL(t *testing.T) {
	namespace := "default"
	repoName := "test-repo"
	urlA := "https://gitlab.com/group/project-a"
	urlB := "https://gitlab.com/group/project-b"

	newRepo := func(url string) *provisioning.Repository {
		return &provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{
				Name:       repoName,
				Namespace:  namespace,
				Generation: 1,
			},
			Spec: provisioning.RepositorySpec{
				Type:   provisioning.GitLabRepositoryType,
				GitLab: &provisioning.GitLabRepositoryConfig{URL: url},
			},
			Status: provisioning.RepositoryStatus{
				ObservedGeneration: 0, // Generation != ObservedGeneration triggers reconciliation.
				Health:             provisioning.RepositoryHealthStatus{Healthy: true, Checked: time.Now().UnixMilli()},
			},
		}
	}

	testCases := []struct {
		name          string
		storageURL    string
		wantErr       bool
		wantRepoIDSet bool
	}{
		{
			name:          "no concurrent change: backfill succeeds",
			storageURL:    urlA,
			wantErr:       false,
			wantRepoIDSet: true,
		},
		{
			name:          "concurrent url change: stale backfill is rejected",
			storageURL:    urlB,
			wantErr:       true,
			wantRepoIDSet: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			// What this reconcile pass observes and resolves the RepoID against.
			observed := newRepo(urlA)
			// What's actually in storage by the time the patch is applied --
			// may have diverged due to a concurrent write.
			storage := newRepo(tc.storageURL)

			indexer := cache.NewIndexer(
				cache.MetaNamespaceKeyFunc,
				cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc},
			)
			require.NoError(t, indexer.Add(observed))
			repoLister := listers.NewRepositoryLister(indexer)

			patcher := &raceSimulatingPatcher{storage: storage}

			healthMetrics := NewMockHealthMetricsRecorder(t)
			healthMetrics.EXPECT().
				RecordHealthCheck(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
				Maybe()

			tester := repository.NewTester()
			healthChecker := NewRepositoryHealthChecker(patcher, tester, healthMetrics)

			mockRepo := &repoIDHandlerStub{
				cfg:          observed,
				resolvedID:   "resolved-for-a",
				shouldUpdate: true,
			}

			repoFactory := repository.NewMockFactory(t)
			repoFactory.On("Build", mock.Anything, mock.Anything).
				Return(mockRepo, nil).Maybe()

			mockJobs := &mockJobsQueueStore{
				MockQueue: jobs.NewMockQueue(t),
				MockStore: jobs.NewMockStore(t),
			}

			repoGetter := informer.NewCachedRepositoryGetter(repoLister)
			rc := &RepositoryController{
				repos:         repoGetter,
				quotaGetter:   quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{}),
				quotaChecker:  NewRepositoryQuotaChecker(repoGetter),
				healthChecker: healthChecker,
				statusPatcher: patcher,
				repoFactory:   repoFactory,
				jobs:          mockJobs,
				logger:        logging.DefaultLogger.With("logger", loggerName),
				tracer:        tracing.InitializeTracerForTest(),
			}

			_, err := rc.process(namespace + "/" + repoName)

			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}

			if tc.wantRepoIDSet {
				assert.Equal(t, "resolved-for-a", storage.Spec.GitLab.RepoID,
					"repoID should be backfilled when the url has not changed")
			} else {
				assert.Empty(t, storage.Spec.GitLab.RepoID,
					"a stale reconciliation must not pin a repoID resolved for a different url")
			}
		})
	}
}

func TestRepositoryController_process_QuotaUpdateTriggersReconciliation(t *testing.T) {
	testCases := []struct {
		name             string
		oldQuota         provisioning.QuotaStatus
		newQuota         provisioning.QuotaStatus
		expectReconcile  bool
		expectQuotaPatch bool
		expectRefreshes  float64
	}{
		{
			name: "quota change triggers reconciliation and patches status",
			oldQuota: provisioning.QuotaStatus{
				MaxRepositories:           5,
				MaxResourcesPerRepository: 100,
			},
			newQuota: provisioning.QuotaStatus{
				MaxRepositories:           10,
				MaxResourcesPerRepository: 200,
			},
			expectReconcile:  true,
			expectQuotaPatch: true,
			expectRefreshes:  1,
		},
		{
			name: "unchanged quota skips reconciliation",
			oldQuota: provisioning.QuotaStatus{
				MaxRepositories:           5,
				MaxResourcesPerRepository: 100,
			},
			newQuota: provisioning.QuotaStatus{
				MaxRepositories:           5,
				MaxResourcesPerRepository: 100,
			},
			expectReconcile:  false,
			expectQuotaPatch: false,
			expectRefreshes:  0,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			namespace := "default"
			repoName := "test-repo"
			reg := prometheus.NewPedanticRegistry()
			quotaMetrics := registerRepositoryQuotaMetrics(reg)

			repo := &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{
					Name:       repoName,
					Namespace:  namespace,
					Generation: 1,
				},
				Spec: provisioning.RepositorySpec{
					Type: provisioning.LocalRepositoryType,
					Sync: provisioning.SyncOptions{
						Enabled: false,
					},
				},
				Status: provisioning.RepositoryStatus{
					ObservedGeneration: 1,
					Health: provisioning.RepositoryHealthStatus{
						Healthy: true,
						Checked: time.Now().UnixMilli(),
					},
					Quota: tc.oldQuota,
				},
			}

			indexer := cache.NewIndexer(
				cache.MetaNamespaceKeyFunc,
				cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc},
			)
			require.NoError(t, indexer.Add(repo))
			repoLister := listers.NewRepositoryLister(indexer)

			patcher := &capturePatcher{}

			healthMetrics := NewMockHealthMetricsRecorder(t)
			healthMetrics.EXPECT().
				RecordHealthCheck(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
				Maybe()

			tester := repository.NewTester()
			healthChecker := NewRepositoryHealthChecker(patcher, tester, healthMetrics)

			mockRepo := repository.NewMockRepository(t)
			mockRepo.On("Config").Return(repo).Maybe()
			mockRepo.On("Test", mock.Anything).
				Return(&provisioning.TestResults{Success: true}, nil).Maybe()

			repoFactory := repository.NewMockFactory(t)
			repoFactory.On("Build", mock.Anything, mock.Anything).
				Return(mockRepo, nil).Maybe()

			mockJobs := &mockJobsQueueStore{
				MockQueue: jobs.NewMockQueue(t),
				MockStore: jobs.NewMockStore(t),
			}

			repoGetter := informer.NewCachedRepositoryGetter(repoLister)
			rc := &RepositoryController{
				repos:         repoGetter,
				quotaGetter:   quotas.NewFixedQuotaGetter(tc.newQuota),
				quotaMetrics:  quotaMetrics,
				quotaChecker:  NewRepositoryQuotaChecker(repoGetter),
				healthChecker: healthChecker,
				statusPatcher: patcher,
				repoFactory:   repoFactory,
				jobs:          mockJobs,
				logger:        logging.DefaultLogger.With("logger", loggerName),
				tracer:        tracing.InitializeTracerForTest(),
			}

			_, err := rc.process(namespace + "/" + repoName)
			assert.NoError(t, err)
			assert.Equal(t, tc.expectRefreshes, counterValue(t, reg, repositoryQuotaRefreshMetric))
			assert.Equal(t, 0.0, counterValue(t, reg, repositoryQuotaRefreshErrorsMetric))

			if tc.expectReconcile {
				assert.NotEmpty(t, patcher.ops,
					"expected status patcher to be called during reconciliation")
			} else {
				assert.Empty(t, patcher.ops,
					"expected no status patch when reconciliation is skipped")
			}

			if tc.expectQuotaPatch {
				quotaOp, found := patcher.findPatchOp("/status/quota")
				assert.True(t, found, "expected /status/quota patch operation")
				if found {
					assert.Equal(t, "replace", quotaOp["op"])
					patchedQuota := quotaOp["value"].(provisioning.QuotaStatus)
					assert.Equal(t, tc.newQuota.MaxRepositories, patchedQuota.MaxRepositories)
					assert.Equal(t, tc.newQuota.MaxResourcesPerRepository, patchedQuota.MaxResourcesPerRepository)
					assert.NotZero(t, patchedQuota.UpdatedAt)
				}

				condOp, found := patcher.findPatchOp("/status/conditions")
				assert.True(t, found,
					"expected /status/conditions patch operation for quota condition update")
				if found {
					conditions, ok := condOp["value"].([]metav1.Condition)
					assert.True(t, ok, "conditions value should be []metav1.Condition")
					if ok {
						var quotaCond *metav1.Condition
						for i := range conditions {
							if conditions[i].Type == provisioning.ConditionTypeNamespaceQuota {
								quotaCond = &conditions[i]
								break
							}
						}
						assert.NotNil(t, quotaCond,
							"expected NamespaceQuota condition to be present")
					}
				}
			}
		})
	}
}

// TestRepositoryController_process_UserCausedDeleteFailure verifies that a
// deletion blocked by credentials the user has to fix reports itself on
// /status/health rather than as a controller error. The repository renders a
// "Deleting" spinner for as long as it stays stuck and status.deleteError is
// not rendered anywhere, so health is the only place the reason reaches the
// user -- and returning an error would just re-log it at ERROR every pass.
func TestRepositoryController_process_UserCausedDeleteFailure(t *testing.T) {
	now := metav1.Now()
	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "test-repo",
			Namespace:         "default",
			DeletionTimestamp: &now,
			Finalizers:        []string{repository.CleanFinalizer},
		},
		Spec: provisioning.RepositorySpec{Type: provisioning.LocalRepositoryType},
	}

	mockNamespaceLister := &MockRepositoryNamespaceLister{}
	mockNamespaceLister.On("List", mock.Anything).Return([]*provisioning.Repository{repo}, nil)
	mockNamespaceLister.On("Get", repo.Name).Return(repo, nil)
	mockLister := &MockRepositoryLister{namespaceLister: mockNamespaceLister}

	buildErr := fmt.Errorf("create gitlab client: %w", repository.ErrPermissionDenied)
	mockFactory := repository.NewMockFactory(t)
	mockFactory.EXPECT().Build(mock.Anything, mock.Anything).Return(nil, buildErr)
	finalizerMetrics := registerFinalizerMetrics(prometheus.NewRegistry())

	patcher := &capturePatcher{}
	repoGetter := informer.NewCachedRepositoryGetter(mockLister)
	rc := &RepositoryController{
		repos:         repoGetter,
		quotaGetter:   quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{}),
		quotaChecker:  NewRepositoryQuotaChecker(repoGetter),
		healthChecker: NewRepositoryHealthChecker(nil, repository.NewTester(), NewMockHealthMetricsRecorder(t)),
		finalizer:     &finalizer{repoFactory: mockFactory, metrics: &finalizerMetrics},
		statusPatcher: patcher,
		logger:        logging.DefaultLogger,
		tracer:        tracing.InitializeTracerForTest(),
	}

	assertRepositoryStatusFailurePreservesPendingQueueLag(t, rc, "default/test-repo")

	healthPatch, ok := patcher.findPatchOp("/status/health")
	require.True(t, ok, "the reason deletion is stuck must be surfaced on health")
	health, ok := healthPatch["value"].(provisioning.RepositoryHealthStatus)
	require.True(t, ok)
	assert.False(t, health.Healthy)
	assert.Equal(t, []string{"Repository deletion error"}, health.Message)

	condOp, ok := patcher.findPatchOp("/status/conditions")
	require.True(t, ok, "Ready must be patched too, or a previously-ready repo would keep reporting Ready=True while stuck deleting")
	conditions, ok := condOp["value"].([]metav1.Condition)
	require.True(t, ok, "conditions value should be []metav1.Condition")
	var readyCond *metav1.Condition
	for i := range conditions {
		if conditions[i].Type == provisioning.ConditionTypeReady {
			readyCond = &conditions[i]
			break
		}
	}
	require.NotNil(t, readyCond, "expected Ready condition to be present")
	assert.Equal(t, metav1.ConditionFalse, readyCond.Status)
	assert.Equal(t, provisioning.ReasonAuthenticationFailed, readyCond.Reason)
}

// TestRepositoryController_process_NonUserCausedDeleteFailureSurfacedOnStatus
// verifies that a deletion blocked by a non-user-caused, non-retryable error is
// still surfaced on /status/health rather than only returned. A stuck deletion
// is invisible to the user otherwise, and returning the error would re-log it at
// ERROR on every resync without making progress, so process reports it on
// health and returns nil.
func TestRepositoryController_process_NonUserCausedDeleteFailureSurfacedOnStatus(t *testing.T) {
	now := metav1.Now()
	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "test-repo",
			Namespace:         "default",
			DeletionTimestamp: &now,
			Finalizers:        []string{repository.CleanFinalizer},
		},
		Spec: provisioning.RepositorySpec{Type: provisioning.LocalRepositoryType},
	}

	mockNamespaceLister := &MockRepositoryNamespaceLister{}
	mockNamespaceLister.On("List", mock.Anything).Return([]*provisioning.Repository{repo}, nil)
	mockNamespaceLister.On("Get", repo.Name).Return(repo, nil)
	mockLister := &MockRepositoryLister{namespaceLister: mockNamespaceLister}

	// A generic build failure -- neither user-caused (auth) nor a retryable
	// ServiceUnavailable -- so it exercises the "surface on status, return nil"
	// branch.
	buildErr := errors.New("create repository from configuration: boom")
	mockFactory := repository.NewMockFactory(t)
	mockFactory.EXPECT().Build(mock.Anything, mock.Anything).Return(nil, buildErr)
	finalizerMetrics := registerFinalizerMetrics(prometheus.NewRegistry())

	patcher := &capturePatcher{}
	repoGetter := informer.NewCachedRepositoryGetter(mockLister)
	rc := &RepositoryController{
		repos:         repoGetter,
		quotaGetter:   quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{}),
		quotaChecker:  NewRepositoryQuotaChecker(repoGetter),
		healthChecker: NewRepositoryHealthChecker(nil, repository.NewTester(), NewMockHealthMetricsRecorder(t)),
		finalizer:     &finalizer{repoFactory: mockFactory, metrics: &finalizerMetrics},
		statusPatcher: patcher,
		logger:        logging.DefaultLogger,
		tracer:        tracing.InitializeTracerForTest(),
	}

	assertRepositoryStatusFailurePreservesPendingQueueLag(t, rc, "default/test-repo")

	healthPatch, ok := patcher.findPatchOp("/status/health")
	require.True(t, ok, "the reason deletion is stuck must be surfaced on health")
	health, ok := healthPatch["value"].(provisioning.RepositoryHealthStatus)
	require.True(t, ok)
	assert.False(t, health.Healthy)
	assert.Equal(t, []string{"Repository deletion error"}, health.Message)

	condOp, ok := patcher.findPatchOp("/status/conditions")
	require.True(t, ok, "Ready must be patched too, or a previously-ready repo would keep reporting Ready=True while stuck deleting")
	conditions, ok := condOp["value"].([]metav1.Condition)
	require.True(t, ok, "conditions value should be []metav1.Condition")
	var readyCond *metav1.Condition
	for i := range conditions {
		if conditions[i].Type == provisioning.ConditionTypeReady {
			readyCond = &conditions[i]
			break
		}
	}
	require.NotNil(t, readyCond, "expected Ready condition to be present")
	assert.Equal(t, metav1.ConditionFalse, readyCond.Status)
}

func TestRepositoryController_process_DeleteWaitsForRunningJobs(t *testing.T) {
	removeOp := func(path string) interface{} {
		return mock.MatchedBy(func(op map[string]interface{}) bool {
			return op["op"] == "remove" && op["path"] == path
		})
	}
	staleDeleteError := "remove finalizers: count running jobs: boom"
	staleDeletion := &provisioning.DeletionStatus{State: provisioning.DeletionStateBlocked, Message: "boom"}

	testCases := []struct {
		name         string
		status       provisioning.RepositoryStatus
		clearOps     []interface{}
		patchErr     error
		checkRequeue bool
	}{
		{
			name:         "no stale delete status is not patched",
			checkRequeue: true,
		},
		{
			name: "clears stale delete error and restores delete-error health",
			status: provisioning.RepositoryStatus{
				DeleteError: staleDeleteError,
				Deletion:    staleDeletion,
				Health: provisioning.RepositoryHealthStatus{
					Healthy: false,
					Error:   provisioning.HealthFailureHealth,
					Checked: 1234,
					Message: []string{deleteErrorHealthMessage},
				},
				Conditions: []metav1.Condition{{
					Type:    provisioning.ConditionTypeReady,
					Status:  metav1.ConditionFalse,
					Reason:  provisioning.ReasonServiceUnavailable,
					Message: deleteErrorHealthMessage,
				}},
			},
			clearOps: []interface{}{
				removeOp("/status/deleteError"),
				removeOp("/status/deletion"),
				mock.MatchedBy(func(op map[string]interface{}) bool {
					health, ok := op["value"].(provisioning.RepositoryHealthStatus)
					return op["path"] == "/status/health" && ok && health.Healthy && len(health.Message) == 0 &&
						health.Checked == 1234
				}),
				mock.MatchedBy(func(op map[string]interface{}) bool {
					ready, ok := op["value"].(metav1.Condition)
					return op["path"] == "/status/conditions/0" && ok &&
						ready.Type == provisioning.ConditionTypeReady && ready.Status == metav1.ConditionTrue && ready.Reason == provisioning.ReasonAvailable
				}),
			},
		},
		{
			name: "keeps a health failure that is not the delete error",
			status: provisioning.RepositoryStatus{
				DeleteError: staleDeleteError,
				Deletion:    staleDeletion,
				Health: provisioning.RepositoryHealthStatus{
					Healthy: false,
					Error:   provisioning.HealthFailureHealth,
					Message: []string{"authentication failed"},
				},
			},
			clearOps: []interface{}{removeOp("/status/deleteError"), removeOp("/status/deletion")},
		},
		{
			name:         "requeues when the clear patch fails",
			status:       provisioning.RepositoryStatus{DeleteError: staleDeleteError},
			clearOps:     []interface{}{removeOp("/status/deleteError")},
			patchErr:     assert.AnError,
			checkRequeue: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				now := metav1.Now()
				repo := &provisioning.Repository{
					ObjectMeta: metav1.ObjectMeta{
						Name:              "test-repo",
						Namespace:         "default",
						DeletionTimestamp: &now,
						Finalizers:        []string{repository.RemoveOrphanResourcesFinalizer},
					},
					Spec:   provisioning.RepositorySpec{Type: provisioning.LocalRepositoryType},
					Status: tc.status,
				}

				mockNamespaceLister := &MockRepositoryNamespaceLister{}
				mockNamespaceLister.On("Get", repo.Name).Return(repo, nil)
				mockLister := &MockRepositoryLister{namespaceLister: mockNamespaceLister}

				f := NewMockFinalizerProcessor(t)
				f.On("process", mock.Anything, mock.Anything).Once().Return(errJobsRunning)

				patcher := mocks.NewStatusPatcher(t)
				if tc.clearOps != nil {
					patchArgs := append([]interface{}{mock.Anything, mock.AnythingOfType("*v0alpha1.Repository")}, tc.clearOps...)
					patcher.On("Patch", patchArgs...).Once().Return(tc.patchErr)
				}
				rc := &RepositoryController{
					repos:     informer.NewCachedRepositoryGetter(mockLister),
					finalizer: f,
					queue: workqueue.NewTypedRateLimitingQueueWithConfig(
						workqueue.DefaultTypedControllerRateLimiter[string](),
						workqueue.TypedRateLimitingQueueConfig[string]{Name: "test-running-jobs"},
					),
					statusPatcher: patcher,
					logger:        logging.DefaultLogger,
					tracer:        tracing.NewNoopTracerService(),
				}
				t.Cleanup(rc.queue.ShutDown)

				_, err := rc.process("default/test-repo")
				require.NoError(t, err)

				if tc.checkRequeue {
					time.Sleep(runningJobsRetryDelay)
					synctest.Wait()
					require.Equal(t, 1, rc.queue.Len(), "repository must be requeued while jobs run")
				}
			})
		})
	}
}

func TestRepositoryController_process_RunningJobsWaitIsNotQueueLag(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := metav1.Now()
		repo := &provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "test-repo",
				Namespace:         "default",
				DeletionTimestamp: &now,
				Finalizers:        []string{repository.RemoveOrphanResourcesFinalizer},
			},
			Spec: provisioning.RepositorySpec{Type: provisioning.LocalRepositoryType},
		}

		mockNamespaceLister := &MockRepositoryNamespaceLister{}
		mockNamespaceLister.On("Get", repo.Name).Return(repo, nil)
		mockLister := &MockRepositoryLister{namespaceLister: mockNamespaceLister}

		f := NewMockFinalizerProcessor(t)
		f.On("process", mock.Anything, mock.Anything).Once().Return(errJobsRunning)

		rc := &RepositoryController{
			repos:     informer.NewCachedRepositoryGetter(mockLister),
			finalizer: f,
			logger:    logging.DefaultLogger,
			tracer:    tracing.NewNoopTracerService(),
		}
		rc.queue = newWorkerQueue(&rc.queueLag, workqueue.DefaultTypedControllerRateLimiter[string](), workqueue.TypedQueueConfig[string]{})
		t.Cleanup(rc.queue.ShutDown)
		rc.processFn = rc.process

		rc.queue.Add("default/test-repo")
		require.True(t, rc.processNextWorkItem(t.Context()))
		synctest.Wait()
		require.Zero(t, rc.queue.Len())
		assert.Zero(t, rc.queueLag.lag(), "the running-jobs wait must not count as queue lag")

		time.Sleep(runningJobsRetryDelay - time.Nanosecond)
		synctest.Wait()
		require.Zero(t, rc.queue.Len(), "the delete retry must wait for the configured delay")
		assert.Zero(t, rc.queueLag.lag(), "the running-jobs wait must not count as queue lag")

		time.Sleep(time.Nanosecond)
		synctest.Wait()
		require.Equal(t, 1, rc.queue.Len())
		_, ok := rc.queueLag.get("default/test-repo")
		assert.True(t, ok, "the requeued key must be tracked once it enters the queue")
	})
}

// TestRepositoryController_process_DeleteStatusPatchFailure verifies how a
// failed status write during delete-error handling is surfaced to the
// workqueue: the patch error is returned so the delete reason is re-attempted
// rather than the key being forgotten, but a retryable original delete error is
// preferred so it is never dropped just because the patch happened to fail with
// something non-retryable.
func TestRepositoryController_process_DeleteStatusPatchFailure(t *testing.T) {
	patchErr := errors.New("apiserver rejected the status patch")

	tests := []struct {
		name                   string
		buildErr               error
		wantServiceUnavailable bool // true => the retryable original error is preferred; false => the patch error is returned
		description            string
	}{
		{
			name:                   "non-retryable delete error returns the patch error",
			buildErr:               fmt.Errorf("create gitlab client: %w", repository.ErrPermissionDenied),
			wantServiceUnavailable: false,
			description:            "a failed status patch must be returned so the delete reason is re-attempted",
		},
		{
			name:                   "retryable delete error is preferred over the patch error",
			buildErr:               fmt.Errorf("create repository: %w", apierrors.NewServiceUnavailable("git server down")),
			wantServiceUnavailable: true,
			description:            "a retryable delete error must not be dropped when the status patch also fails",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := metav1.Now()
			repo := &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{
					Name:              "test-repo",
					Namespace:         "default",
					DeletionTimestamp: &now,
					Finalizers:        []string{repository.CleanFinalizer},
				},
				Spec: provisioning.RepositorySpec{Type: provisioning.LocalRepositoryType},
			}

			mockNamespaceLister := &MockRepositoryNamespaceLister{}
			mockNamespaceLister.On("List", mock.Anything).Return([]*provisioning.Repository{repo}, nil)
			mockNamespaceLister.On("Get", repo.Name).Return(repo, nil)
			mockLister := &MockRepositoryLister{namespaceLister: mockNamespaceLister}

			mockFactory := repository.NewMockFactory(t)
			mockFactory.EXPECT().Build(mock.Anything, mock.Anything).Return(nil, tt.buildErr)
			finalizerMetrics := registerFinalizerMetrics(prometheus.NewRegistry())

			patcher := &capturePatcher{err: patchErr}
			repoGetter := informer.NewCachedRepositoryGetter(mockLister)
			rc := &RepositoryController{
				repos:         repoGetter,
				quotaGetter:   quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{}),
				quotaChecker:  NewRepositoryQuotaChecker(repoGetter),
				healthChecker: NewRepositoryHealthChecker(nil, repository.NewTester(), NewMockHealthMetricsRecorder(t)),
				finalizer:     &finalizer{repoFactory: mockFactory, metrics: &finalizerMetrics},
				statusPatcher: patcher,
				logger:        logging.DefaultLogger,
				tracer:        tracing.InitializeTracerForTest(),
			}

			_, err := rc.process("default/test-repo")
			require.Error(t, err, tt.description)
			if tt.wantServiceUnavailable {
				assert.True(t, apierrors.IsServiceUnavailable(err), tt.description)
			} else {
				require.ErrorIs(t, err, patchErr, tt.description)
			}
		})
	}
}

// TestRepositoryController_process_DeleteDecryptFailureFastRetries verifies that a
// decrypt/KMS outage during the delete-path build (ErrSecretDecryptFailed, a plain
// sentinel that is not a Kubernetes 503 StatusError) is returned to the workqueue
// for fast retry -- not swallowed until the next informer resync -- matching how it
// is classified as ServiceUnavailable on status.
func TestRepositoryController_process_DeleteDecryptFailureFastRetries(t *testing.T) {
	now := metav1.Now()
	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "test-repo",
			Namespace:         "default",
			DeletionTimestamp: &now,
			Finalizers:        []string{repository.CleanFinalizer},
		},
		Spec: provisioning.RepositorySpec{Type: provisioning.LocalRepositoryType},
	}

	mockNamespaceLister := &MockRepositoryNamespaceLister{}
	mockNamespaceLister.On("List", mock.Anything).Return([]*provisioning.Repository{repo}, nil)
	mockNamespaceLister.On("Get", repo.Name).Return(repo, nil)
	mockLister := &MockRepositoryLister{namespaceLister: mockNamespaceLister}

	buildErr := fmt.Errorf("create gitlab client: %w", repository.ErrSecretDecryptFailed)
	mockFactory := repository.NewMockFactory(t)
	mockFactory.EXPECT().Build(mock.Anything, mock.Anything).Return(nil, buildErr)
	finalizerMetrics := registerFinalizerMetrics(prometheus.NewRegistry())

	// The status patch succeeds here, so the returned error is the delete error
	// itself -- proving decrypt failures fast-retry rather than being swallowed.
	patcher := &capturePatcher{}
	repoGetter := informer.NewCachedRepositoryGetter(mockLister)
	rc := &RepositoryController{
		repos:         repoGetter,
		quotaGetter:   quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{}),
		quotaChecker:  NewRepositoryQuotaChecker(repoGetter),
		healthChecker: NewRepositoryHealthChecker(nil, repository.NewTester(), NewMockHealthMetricsRecorder(t)),
		finalizer:     &finalizer{repoFactory: mockFactory, metrics: &finalizerMetrics},
		statusPatcher: patcher,
		logger:        logging.DefaultLogger,
		tracer:        tracing.InitializeTracerForTest(),
	}

	_, err := rc.process("default/test-repo")
	require.Error(t, err, "a decrypt outage during delete must surface for fast retry, not be swallowed")
	require.ErrorIs(t, err, repository.ErrSecretDecryptFailed)
}

// TestRepositoryController_process_UserCausedBuildFailure verifies that a Build
// failure the user has to fix (revoked credentials, missing scope) is reported
// through /status/health but not returned as a controller error. Returning one
// re-logs it at ERROR on every pass, which spams the SLIs.
func TestRepositoryController_process_UserCausedBuildFailure(t *testing.T) {
	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-repo",
			Namespace:  "default",
			Generation: 2,
		},
		Spec: provisioning.RepositorySpec{
			Type: provisioning.LocalRepositoryType,
		},
		Status: provisioning.RepositoryStatus{
			ObservedGeneration: 1,
		},
	}

	mockNamespaceLister := &MockRepositoryNamespaceLister{}
	mockNamespaceLister.On("List", mock.Anything).Return([]*provisioning.Repository{repo}, nil)
	mockNamespaceLister.On("Get", repo.Name).Return(repo, nil)
	mockLister := &MockRepositoryLister{namespaceLister: mockNamespaceLister}

	buildErr := fmt.Errorf("create gitlab client: %w", repository.ErrPermissionDenied)
	mockFactory := repository.NewMockFactory(t)
	mockFactory.EXPECT().Build(mock.Anything, mock.Anything).Return(nil, buildErr)

	patcher := &capturePatcher{}
	repoGetter := informer.NewCachedRepositoryGetter(mockLister)
	rc := &RepositoryController{
		repos:         repoGetter,
		quotaGetter:   quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{}),
		quotaChecker:  NewRepositoryQuotaChecker(repoGetter),
		healthChecker: NewRepositoryHealthChecker(nil, repository.NewTester(), NewMockHealthMetricsRecorder(t)),
		repoFactory:   mockFactory,
		statusPatcher: patcher,
		logger:        logging.DefaultLogger,
		tracer:        tracing.InitializeTracerForTest(),
	}

	assertRepositoryStatusFailurePreservesPendingQueueLag(t, rc, "default/test-repo")

	healthPatch, ok := patcher.findPatchOp("/status/health")
	require.True(t, ok, "the failure must still be surfaced on /status/health")
	health, ok := healthPatch["value"].(provisioning.RepositoryHealthStatus)
	require.True(t, ok)
	assert.False(t, health.Healthy)
	require.Len(t, health.Message, 1)
	assert.Contains(t, health.Message[0], "permission denied")

	condOp, ok := patcher.findPatchOp("/status/conditions")
	require.True(t, ok, "Ready must be patched too, or a previously-ready repo would keep reporting Ready=True alongside the new unhealthy status")
	conditions, ok := condOp["value"].([]metav1.Condition)
	require.True(t, ok, "conditions value should be []metav1.Condition")
	var readyCond *metav1.Condition
	for i := range conditions {
		if conditions[i].Type == provisioning.ConditionTypeReady {
			readyCond = &conditions[i]
			break
		}
	}
	require.NotNil(t, readyCond, "expected Ready condition to be present")
	assert.Equal(t, metav1.ConditionFalse, readyCond.Status)
	assert.Equal(t, provisioning.ReasonAuthenticationFailed, readyCond.Reason)
}

func TestRepositoryController_process_ServerUnavailableBuildFailure(t *testing.T) {
	unreachable := fmt.Errorf("%w: %w", repository.ErrServerUnavailable, context.DeadlineExceeded)
	unavailable := repository.ErrServerUnavailable
	serviceErr := apierrors.NewServiceUnavailable("secrets unavailable")
	patchErr := errors.New("status write failed")
	decryptErr := fmt.Errorf("%w: %w", repository.ErrSecretDecryptFailed, context.DeadlineExceeded)
	for _, tt := range []struct {
		name       string
		buildErr   error
		deleting   bool
		patchErr   error
		wantRetry  bool
		wantReason string
	}{
		{name: "unreachable", buildErr: unreachable, wantRetry: true, wantReason: provisioning.ReasonServiceUnavailable},
		{name: "wrapped unreachable", buildErr: fmt.Errorf("create gitlab client: %w", unreachable), wantRetry: true, wantReason: provisioning.ReasonServiceUnavailable},
		{name: "joined unreachable", buildErr: errors.Join(errors.New("resolve project failed"), unreachable), wantRetry: true, wantReason: provisioning.ReasonServiceUnavailable},
		{name: "unreachable service unavailable", buildErr: unavailable, wantRetry: true, wantReason: provisioning.ReasonServiceUnavailable},
		{name: "status write failure", buildErr: unreachable, patchErr: patchErr, wantRetry: true, wantReason: provisioning.ReasonServiceUnavailable},
		{name: "unreachable during delete", buildErr: unreachable, deleting: true, wantRetry: true, wantReason: provisioning.ReasonServiceUnavailable},
		{name: "unreachable service unavailable during delete", buildErr: unavailable, deleting: true, wantRetry: true, wantReason: provisioning.ReasonServiceUnavailable},
		{name: "delete status write failure", buildErr: unavailable, deleting: true, patchErr: patchErr, wantRetry: true, wantReason: provisioning.ReasonServiceUnavailable},
		{name: "secret decryption timeout still returns error", buildErr: decryptErr, wantRetry: true, wantReason: provisioning.ReasonServiceUnavailable},
		{name: "generic service unavailable still returns error", buildErr: serviceErr, wantRetry: true, wantReason: provisioning.ReasonServiceUnavailable},
		{name: "generic service unavailable during delete still returns error", buildErr: serviceErr, deleting: true, wantRetry: true, wantReason: provisioning.ReasonServiceUnavailable},
		{name: "build timeout", buildErr: context.DeadlineExceeded, wantRetry: true, wantReason: provisioning.ReasonServiceUnavailable},
		{name: "build timeout during delete", buildErr: context.DeadlineExceeded, deleting: true, wantRetry: true, wantReason: provisioning.ReasonServiceUnavailable},
		{name: "caller cancellation still returns error", buildErr: context.Canceled, wantReason: provisioning.ReasonInvalidSpec},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "default", Generation: 2},
				Spec:       provisioning.RepositorySpec{Type: provisioning.GitLabRepositoryType},
				Status: provisioning.RepositoryStatus{
					ObservedGeneration: 1,
					Health:             provisioning.RepositoryHealthStatus{Healthy: true, Checked: time.Now().UnixMilli()},
					Conditions: []metav1.Condition{{
						Type: provisioning.ConditionTypeReady, Status: metav1.ConditionTrue,
						Reason: provisioning.ReasonAvailable, ObservedGeneration: 1,
					}},
				},
			}
			if tt.deleting {
				now := metav1.Now()
				repo.DeletionTimestamp = &now
				repo.Finalizers = []string{repository.CleanFinalizer}
			}

			mockNamespaceLister := &MockRepositoryNamespaceLister{}
			mockNamespaceLister.On("List", mock.Anything).Return([]*provisioning.Repository{repo}, nil)
			mockNamespaceLister.On("Get", repo.Name).Return(repo, nil)
			repoGetter := informer.NewCachedRepositoryGetter(&MockRepositoryLister{namespaceLister: mockNamespaceLister})
			extra := repository.NewMockExtra(t)
			extra.EXPECT().Type().Return(repo.Spec.Type)
			extra.EXPECT().Build(mock.Anything, mock.Anything).Run(func(ctx context.Context, _ *provisioning.Repository) {
				deadline, ok := ctx.Deadline()
				require.True(t, ok)
				assert.InDelta(t, 30, time.Until(deadline).Seconds(), 1)
			}).Return(nil, tt.buildErr).Once()
			factory, err := repository.ProvideFactory(
				map[provisioning.RepositoryType]struct{}{repo.Spec.Type: {}},
				[]repository.Extra{extra}, noop.NewTracerProvider().Tracer("test"),
			)
			require.NoError(t, err)
			patcher := &capturePatcher{err: tt.patchErr}
			finalizerMetrics := registerFinalizerMetrics(prometheus.NewRegistry())
			rc := &RepositoryController{
				repos:         repoGetter,
				quotaGetter:   quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{}),
				quotaChecker:  NewRepositoryQuotaChecker(repoGetter),
				healthChecker: NewRepositoryHealthChecker(nil, repository.NewTester(), NewMockHealthMetricsRecorder(t)),
				repoFactory:   factory,
				finalizer:     &finalizer{repoFactory: factory, metrics: &finalizerMetrics},
				statusPatcher: patcher,
				logger:        logging.DefaultLogger,
				tracer:        tracing.InitializeTracerForTest(),
			}

			_, err = rc.process("default/test-repo")
			require.ErrorIs(t, err, tt.buildErr)
			assert.Equal(t, tt.wantRetry, isRetryableProcessError(err))
			if errors.Is(tt.buildErr, context.DeadlineExceeded) {
				require.ErrorIs(t, err, repository.ErrServerUnavailable)
			}
			if tt.patchErr != nil && !tt.deleting {
				require.ErrorIs(t, err, tt.patchErr)
			}

			healthOp, ok := patcher.findPatchOp("/status/health")
			require.True(t, ok)
			health, ok := healthOp["value"].(provisioning.RepositoryHealthStatus)
			require.True(t, ok)
			assert.False(t, health.Healthy)
			assert.Equal(t, provisioning.HealthFailureHealth, health.Error)
			assert.Positive(t, health.Checked)
			if tt.deleting {
				assert.Equal(t, []string{"Repository deletion error"}, health.Message)
			} else {
				require.Len(t, health.Message, 1)
				assert.Contains(t, health.Message[0], tt.buildErr.Error())
			}

			conditionOp, ok := patcher.findPatchOp("/status/conditions/0")
			require.True(t, ok)
			ready, ok := conditionOp["value"].(metav1.Condition)
			require.True(t, ok)
			assert.Equal(t, provisioning.ConditionTypeReady, ready.Type)
			assert.Equal(t, metav1.ConditionFalse, ready.Status)
			assert.Equal(t, tt.wantReason, ready.Reason)
			assert.Equal(t, repo.Generation, ready.ObservedGeneration)
		})
	}
}

func TestRepositoryController_RetriesAfterPersistedFailure(t *testing.T) {
	// Exclude the process-global wall-clock throttle from fake-time retries.
	previousHandlers := utilruntime.ErrorHandlers
	utilruntime.ErrorHandlers = previousHandlers[:1]
	t.Cleanup(func() { utilruntime.ErrorHandlers = previousHandlers })

	for _, tt := range []struct {
		name          string
		failureErr    error
		failures      int
		tokenWaits    int
		wantAttempts  int
		wantHealthy   bool
		defaultBranch bool
	}{
		{name: "build outage persists", failureErr: repository.ErrServerUnavailable, failures: maxAttempts, wantAttempts: maxAttempts},
		{name: "secret decryption fails", failureErr: repository.ErrSecretDecryptFailed, failures: maxAttempts, wantAttempts: maxAttempts},
		{name: "default branch outage persists", failureErr: repository.ErrServerUnavailable, wantAttempts: maxAttempts, defaultBranch: true},
		{name: "recovery", failureErr: repository.ErrServerUnavailable, failures: 1, wantAttempts: 2, wantHealthy: true},
		{name: "recovery after token wait", failureErr: repository.ErrServerUnavailable, failures: 1, tokenWaits: 1, wantAttempts: 3, wantHealthy: true},
		{name: "recovery after repeated token waits", failureErr: repository.ErrServerUnavailable, failures: 1, tokenWaits: 2, wantAttempts: 4, wantHealthy: true},
		{name: "non-retryable failure", failureErr: errors.New("invalid configuration"), failures: 1, wantAttempts: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				obj := &provisioning.Repository{
					ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "default", Generation: 1, ResourceVersion: "1"},
					Spec:       provisioning.RepositorySpec{Type: provisioning.GitLabRepositoryType},
					Status: provisioning.RepositoryStatus{
						ObservedGeneration: 1,
						Health: provisioning.HealthStatus{
							Healthy: true,
							Checked: time.Now().Add(-10 * time.Minute).UnixMilli(),
						},
					},
				}
				if tt.tokenWaits > 0 {
					obj.Spec.Connection = &provisioning.ConnectionInfo{Name: "test-connection"}
					obj.Secure.Token = common.InlineSecureValue{Name: "recent-token"}
					obj.Status.Token = provisioning.TokenStatus{
						LastUpdated: time.Now().UnixMilli(),
						Expiration:  time.Now().Add(time.Hour).UnixMilli(),
					}
				}
				indexer := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc})
				require.NoError(t, indexer.Add(obj))
				getter := informer.NewCachedRepositoryGetter(listers.NewRepositoryLister(indexer))
				patcher := &capturePatcher{}
				healthMetrics := NewMockHealthMetricsRecorder(t)
				built := repository.NewMockRepository(t)
				if tt.wantHealthy {
					built.On("Config").Return(func() *provisioning.Repository { return obj })
					built.On("Test", mock.Anything).Return(&provisioning.TestResults{Success: true}, nil).Once()
					healthMetrics.EXPECT().RecordHealthCheck(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Once()
				}
				var branchRepo *git.MockGitRepository
				if tt.defaultBranch {
					branchRepo = git.NewMockGitRepository(t)
					branchRepo.EXPECT().GetCurrentBranch().Return("").Times(tt.wantAttempts)
					branchRepo.EXPECT().GetDefaultBranch(mock.Anything).Return("", tt.failureErr).Times(tt.wantAttempts)
				}
				attempts := 0
				factory := repository.NewMockFactory(t)
				factory.EXPECT().Build(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *provisioning.Repository) (repository.Repository, error) {
					attempts++
					if tt.defaultBranch {
						return branchRepo, nil
					}
					if attempts <= tt.failures {
						return nil, tt.failureErr
					}
					if attempts <= tt.failures+tt.tokenWaits {
						return nil, repository.ErrTokenNotFound
					}
					return built, nil
				}).Times(tt.wantAttempts)
				rc := NewRepositoryController(
					nil, getter, factory, nil, nil, nil, nil,
					NewRepositoryHealthChecker(patcher, repository.NewTester(), healthMetrics), patcher,
					prometheus.NewPedanticRegistry(), tracing.NewNoopTracerService(),
					1, 5*time.Minute, time.Minute, time.Second,
					quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{}), NewRepositoryQuotaChecker(getter),
					repository.IncrementalSyncPolicy{}, 0, false,
				)
				queue := rc.queue
				defer queue.ShutDown()
				key := "default/test-repo"
				require.True(t, rc.healthChecker.ShouldCheckHealth(obj))
				rc.EventHandler().AddFunc(obj, true)
				require.True(t, rc.processNextWorkItem(t.Context()))
				require.Equal(t, 1, attempts)

				// Make the persisted failure visible before the retry, as an informer update would.
				healthOp, found := patcher.findPatchOp("/status/health")
				require.True(t, found)
				conditionOp, found := patcher.findPatchOp("/status/conditions")
				require.True(t, found)
				obj = obj.DeepCopy()
				obj.Status.Health = healthOp["value"].(provisioning.HealthStatus)
				obj.Status.Conditions = conditionOp["value"].([]metav1.Condition)
				require.NoError(t, indexer.Update(obj))
				require.False(t, obj.Status.Health.Healthy)
				require.Equal(t, obj.Generation, obj.Status.ObservedGeneration)
				require.False(t, rc.healthChecker.ShouldCheckHealth(obj))

				patcher.ops = nil
				for attempt := 2; attempt <= tt.wantAttempts; attempt++ {
					delay := 5 * time.Millisecond * (1 << (attempt - 2))
					if tt.tokenWaits > 0 && attempt > tt.failures+1 {
						delay = tokenWriteRetryDelay
						require.Zero(t, queue.NumRequeues(key), "token waits survive Forget independently of the failure retry count")
					} else {
						require.Equal(t, attempt-1, queue.NumRequeues(key))
					}
					requeues := queue.NumRequeues(key)
					deliverStatusUpdate := func() {
						old := obj
						obj = obj.DeepCopy()
						obj.ResourceVersion += "1"
						require.NoError(t, indexer.Update(obj))
						rc.EventHandler().UpdateFunc(old, obj)
						require.Equal(t, 1, queue.Len())
						require.True(t, rc.processNextWorkItem(t.Context()))
						require.Equal(t, attempt-1, attempts, "status deliveries must not bypass the scheduled delay")
						require.Equal(t, requeues, queue.NumRequeues(key), "early pickups must preserve the retry budget")
						synctest.Wait()
						require.Zero(t, queue.Len())
						assert.Zero(t, rc.queueLag.lag(), "backoff must not count as queue lag")
					}

					deliverStatusUpdate()
					synctest.Sleep(delay - time.Nanosecond)
					require.Zero(t, queue.Len(), "the key must wait until its deadline")
					deliverStatusUpdate()
					synctest.Sleep(time.Nanosecond)
					require.Equal(t, 1, queue.Len(), "status updates must not postpone the deadline")
					require.True(t, rc.processNextWorkItem(t.Context()))
					require.Equal(t, attempt, attempts, "a pending retry must reach Build despite the fresh failure timestamp")
				}
				assert.Zero(t, queue.NumRequeues(key), "success, exhaustion, and non-retryable failures must forget the key")
				assert.Zero(t, queue.Len())
				assert.Empty(t, rc.requeues.pending, "completed reconciles must clear their scheduled trigger")
				if tt.wantHealthy {
					healthOp, found := patcher.findPatchOp("/status/health")
					require.True(t, found)
					assert.True(t, healthOp["value"].(provisioning.HealthStatus).Healthy)
					conditionOp, found := patcher.findPatchOp("/status/conditions/0")
					require.True(t, found)
					assert.Equal(t, metav1.ConditionTrue, conditionOp["value"].(metav1.Condition).Status)
				}

				queue.Add(key)
				require.True(t, rc.processNextWorkItem(t.Context()))
				assert.Equal(t, tt.wantAttempts, attempts, "ordinary events must still respect the trigger gate")
			})
		})
	}
}

func TestRepositoryController_RepositoryChangesSupersedeRetry(t *testing.T) {
	// Exclude the process-global wall-clock throttle from fake-time retries.
	previousHandlers := utilruntime.ErrorHandlers
	utilruntime.ErrorHandlers = previousHandlers[:1]
	t.Cleanup(func() { utilruntime.ErrorHandlers = previousHandlers })

	for _, projected := range []bool{false, true} {
		for _, tt := range []struct {
			name      string
			deleting  bool
			failAgain bool
			tokenWait bool
		}{
			{name: "configuration correction"},
			{name: "new configuration failure", failAgain: true},
			{name: "deletion", deleting: true},
			{name: "deletion failure", deleting: true, failAgain: true},
			{name: "configuration correction during token wait", tokenWait: true},
			{name: "deletion during token wait", deleting: true, tokenWait: true},
		} {
			t.Run(fmt.Sprintf("%s/projected=%t", tt.name, projected), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					obj := &provisioning.Repository{
						ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "default", Generation: 2, ResourceVersion: "1"},
						Spec:       provisioning.RepositorySpec{Type: provisioning.GitLabRepositoryType},
						Status:     provisioning.RepositoryStatus{ObservedGeneration: 1},
					}
					if tt.tokenWait {
						obj.Spec.Connection = &provisioning.ConnectionInfo{Name: "test-connection"}
						obj.Secure.Token = common.InlineSecureValue{Name: "recent-token"}
						obj.Status.Token = provisioning.TokenStatus{LastUpdated: time.Now().UnixMilli()}
					}
					indexer := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc})
					require.NoError(t, indexer.Add(obj))
					getter := informer.NewCachedRepositoryGetter(listers.NewRepositoryLister(indexer))
					patcher := &capturePatcher{}
					healthMetrics := NewMockHealthMetricsRecorder(t)
					built := repository.NewMockRepository(t)
					if !tt.deleting && !tt.failAgain {
						built.On("Config").Return(func() *provisioning.Repository { return obj })
						built.On("Test", mock.Anything).Return(&provisioning.TestResults{Success: true}, nil).Once()
						healthMetrics.EXPECT().RecordHealthCheck(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Once()
					}
					builds := 0
					factory := repository.NewMockFactory(t)
					wantBuilds := 2
					if tt.deleting {
						wantBuilds = 1
					}
					factory.EXPECT().Build(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *provisioning.Repository) (repository.Repository, error) {
						builds++
						if builds == 1 && tt.tokenWait {
							return nil, repository.ErrTokenNotFound
						}
						if builds == 1 || tt.failAgain {
							return nil, repository.ErrServerUnavailable
						}
						return built, nil
					}).Times(wantBuilds)
					client := &mockProvisioningV0alpha1Interface{
						repositoriesFunc: func(string) client.RepositoryInterface {
							return mockRepoInterface{patchFunc: func(context.Context, string, types.PatchType, []byte, metav1.PatchOptions, ...string) (*provisioning.Repository, error) {
								return obj, nil
							}}
						},
					}
					reg := prometheus.NewPedanticRegistry()
					rc := NewRepositoryController(
						client, getter, factory, nil, nil, nil, nil,
						NewRepositoryHealthChecker(patcher, repository.NewTester(), healthMetrics), patcher,
						reg, tracing.NewNoopTracerService(),
						1, 5*time.Minute, time.Minute, time.Second,
						quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{}), NewRepositoryQuotaChecker(getter),
						repository.IncrementalSyncPolicy{}, 0, projected,
					)
					// Model a long shared-limiter delay without depending on its token budget.
					rc.requeues.TypedRateLimiter = workqueue.NewTypedItemExponentialFailureRateLimiter[string](time.Minute, time.Minute)
					defer rc.queue.ShutDown()
					finalized := false
					if tt.deleting {
						finalizer := NewMockFinalizerProcessor(t)
						finalizer.EXPECT().process(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *provisioning.Repository) error {
							finalized = true
							if tt.failAgain {
								return repository.ErrServerUnavailable
							}
							return nil
						}).Once()
						rc.finalizer = finalizer
					}
					delivery := func(repo *provisioning.Repository) any {
						if projected {
							return &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{
								Namespace: repo.Namespace, Name: repo.Name, ResourceVersion: repo.ResourceVersion,
							}}
						}
						return repo
					}
					update := func(old *provisioning.Repository) {
						require.NoError(t, indexer.Update(obj))
						rc.EventHandler().UpdateFunc(delivery(old), delivery(obj))
						require.Equal(t, 1, rc.queue.Len())
						require.True(t, rc.processNextWorkItem(t.Context()))
					}
					rc.EventHandler().AddFunc(delivery(obj), true)
					require.True(t, rc.processNextWorkItem(t.Context()))
					require.Equal(t, 1, builds)
					synctest.Wait()

					old := obj
					obj = obj.DeepCopy()
					obj.ResourceVersion = "2"
					if !tt.tokenWait {
						healthOp, ok := patcher.findPatchOp("/status/health")
						require.True(t, ok)
						obj.Status.Health = healthOp["value"].(provisioning.HealthStatus)
					}
					update(old)
					require.Equal(t, 1, builds, "an unobserved generation already attempted must still respect backoff")
					if tt.tokenWait {
						require.Zero(t, rc.queue.NumRequeues("default/test-repo"))
					} else {
						require.Equal(t, 1, rc.queue.NumRequeues("default/test-repo"))
					}

					old = obj
					obj = obj.DeepCopy()
					obj.ResourceVersion = "3"
					if tt.deleting {
						now := metav1.Now()
						obj.DeletionTimestamp = &now
						obj.Finalizers = []string{repository.CleanFinalizer}
					} else {
						obj.Generation++
						obj.Spec.Title = "corrected configuration"
					}
					before := time.Now()
					update(old)
					assert.Equal(t, before, time.Now(), "substantive updates must not wait for the old deadline")
					assert.Equal(t, wantBuilds, builds)
					assert.Equal(t, tt.deleting, finalized)
					if tt.failAgain {
						require.Equal(t, 1, rc.queue.NumRequeues("default/test-repo"), "changed state starts a fresh retry budget")
						update(obj)
						assert.Equal(t, wantBuilds, builds, "status updates after the new failure must retain its backoff")
					} else {
						assert.Zero(t, rc.queue.NumRequeues("default/test-repo"))
					}
					assert.Equal(t, 1.0, processedCounterValue(t, reg, "repositories", "initial"), "superseding a retry must not recount the initial delivery")
				})
			})
		}
	}
}

func TestRepositoryController_process_DefaultBranchFailure(t *testing.T) {
	wrappedErr := fmt.Errorf("get repository metadata: %w: %w", repository.ErrServerUnavailable, context.DeadlineExceeded)
	serviceErr := apierrors.NewServiceUnavailable("service unavailable")
	patchErr := errors.New("status write failed")
	for _, tt := range []struct {
		name          string
		branchErr     error
		patchErr      error
		initial       bool
		wantUnhealthy bool
		wantRetry     bool
	}{
		{name: "initial outage", branchErr: repository.ErrServerUnavailable, initial: true, wantUnhealthy: true, wantRetry: true},
		{name: "wrapped outage after healthy", branchErr: wrappedErr, wantUnhealthy: true, wantRetry: true},
		{name: "status write failure", branchErr: wrappedErr, patchErr: patchErr, wantUnhealthy: true, wantRetry: true},
		{name: "generic service unavailable still returns error", branchErr: serviceErr, wantRetry: true},
		{name: "unclassified deadline still returns error", branchErr: context.DeadlineExceeded},
		{name: "caller cancellation still returns error", branchErr: context.Canceled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "default", Generation: 2},
				Spec: provisioning.RepositorySpec{
					Type: provisioning.GitRepositoryType,
					Git:  &provisioning.GitRepositoryConfig{URL: "https://git.example.com/repo.git"},
				},
				Status: provisioning.RepositoryStatus{
					ObservedGeneration: 1,
					Health:             provisioning.RepositoryHealthStatus{Healthy: true, Checked: time.Now().UnixMilli()},
					Conditions: []metav1.Condition{{
						Type: provisioning.ConditionTypeReady, Status: metav1.ConditionTrue,
						Reason: provisioning.ReasonAvailable, ObservedGeneration: 1,
					}},
				},
			}
			if tt.initial {
				repo.Generation = 1
				repo.Status = provisioning.RepositoryStatus{}
			}

			mockNamespaceLister := &MockRepositoryNamespaceLister{}
			mockNamespaceLister.On("List", mock.Anything).Return([]*provisioning.Repository{repo}, nil)
			mockNamespaceLister.On("Get", repo.Name).Return(repo, nil)
			getter := informer.NewCachedRepositoryGetter(&MockRepositoryLister{namespaceLister: mockNamespaceLister})
			gitRepo := git.NewMockGitRepository(t)
			gitRepo.EXPECT().GetCurrentBranch().Return("").Once()
			gitRepo.EXPECT().GetDefaultBranch(mock.Anything).Return("", tt.branchErr).Once()
			factory := repository.NewMockFactory(t)
			factory.EXPECT().Build(mock.Anything, mock.Anything).Return(gitRepo, nil).Once()
			patcher := &capturePatcher{err: tt.patchErr}
			reg := prometheus.NewPedanticRegistry()
			rc := &RepositoryController{
				repos:            getter,
				quotaGetter:      quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{}),
				quotaChecker:     NewRepositoryQuotaChecker(getter),
				healthChecker:    NewRepositoryHealthChecker(nil, repository.NewTester(), NewMockHealthMetricsRecorder(t)),
				repoFactory:      factory,
				statusPatcher:    patcher,
				reconcileMetrics: registerReconcileErrorMetrics(reg),
				logger:           logging.DefaultLogger,
				tracer:           tracing.InitializeTracerForTest(),
			}

			_, err := rc.process("default/test-repo")
			require.ErrorIs(t, err, tt.branchErr)
			assert.Equal(t, tt.wantRetry, isRetryableProcessError(err))
			if tt.patchErr != nil {
				require.ErrorIs(t, err, tt.patchErr)
			}
			phase := reconcilePhaseBranch
			if tt.patchErr != nil {
				phase = reconcilePhaseStatus
			}
			assert.Equal(t, 1.0, reconcileErrorCount(t, reg, phase, reconcileCauseSystem))
			_, branchPatched := patcher.findPatchOp("/spec/git/branch")
			assert.False(t, branchPatched)
			_, generationPatched := patcher.findPatchOp("/status/observedGeneration")
			assert.False(t, generationPatched)

			healthOp, found := patcher.findPatchOp("/status/health")
			require.Equal(t, tt.wantUnhealthy, found)
			if !tt.wantUnhealthy {
				require.ErrorContains(t, err, "failed to get default branch")
				return
			}
			health, ok := healthOp["value"].(provisioning.RepositoryHealthStatus)
			require.True(t, ok)
			assert.False(t, health.Healthy)
			assert.Equal(t, provisioning.HealthFailureHealth, health.Error)
			assert.Positive(t, health.Checked)
			assert.Equal(t, []string{tt.branchErr.Error()}, health.Message)

			var ready metav1.Condition
			if tt.initial {
				conditionOp, found := patcher.findPatchOp("/status/conditions")
				require.True(t, found)
				conditions := conditionOp["value"].([]metav1.Condition)
				require.Len(t, conditions, 1)
				ready = conditions[0]
			} else {
				conditionOp, found := patcher.findPatchOp("/status/conditions/0")
				require.True(t, found)
				ready = conditionOp["value"].(metav1.Condition)
			}
			assert.Equal(t, provisioning.ConditionTypeReady, ready.Type)
			assert.Equal(t, metav1.ConditionFalse, ready.Status)
			assert.Equal(t, provisioning.ReasonServiceUnavailable, ready.Reason)
			assert.Equal(t, repo.Generation, ready.ObservedGeneration)
			assert.Equal(t, tt.branchErr.Error(), ready.Message)
		})
	}
}

// TestRepositoryController_process_RecordsReconcileErrorPhase drives process()
// to fail at a stage other than delete/build/hook (quota) and asserts the
// central recorder still counts it under the right phase -- proving the metric
// is a complete reconciliation-error signal, not just the three swallowed paths.
func TestRepositoryController_process_RecordsReconcileErrorPhase(t *testing.T) {
	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "default"},
		Spec:       provisioning.RepositorySpec{Type: provisioning.LocalRepositoryType},
	}

	mockNamespaceLister := &MockRepositoryNamespaceLister{}
	mockNamespaceLister.On("List", mock.Anything).Return([]*provisioning.Repository{repo}, nil)
	mockNamespaceLister.On("Get", repo.Name).Return(repo, nil)
	mockLister := &MockRepositoryLister{namespaceLister: mockNamespaceLister}

	// ObservedGeneration is 0, so a quota lookup failure is returned rather than
	// falling back to cached limits.
	quotaGetter := quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{})
	quotaGetter.SetError(errors.New("quota service down"))

	reg := prometheus.NewPedanticRegistry()
	repoGetter := informer.NewCachedRepositoryGetter(mockLister)
	rc := &RepositoryController{
		repos:            repoGetter,
		quotaGetter:      quotaGetter,
		quotaChecker:     NewRepositoryQuotaChecker(repoGetter),
		healthChecker:    NewRepositoryHealthChecker(nil, repository.NewTester(), NewMockHealthMetricsRecorder(t)),
		statusPatcher:    &capturePatcher{},
		reconcileMetrics: registerReconcileErrorMetrics(reg),
		logger:           logging.DefaultLogger,
		tracer:           tracing.InitializeTracerForTest(),
	}

	_, err := rc.process("default/test-repo")
	require.Error(t, err, "a quota lookup failure must be returned")
	assert.Equal(t, 1.0, reconcileErrorCount(t, reg, reconcilePhaseQuota, reconcileCauseSystem),
		"the failure must be counted under the quota phase")
}

// TestRepositoryController_process_SwallowedUserErrorThenStatusFlushFailure
// verifies the returned system error takes precedence over a swallowed
// user-caused one: a user-caused build failure is surfaced on status and returns
// nil, but when the deferred status flush then fails, that returned patch error
// must be counted as phase=status/cause=system -- not hidden behind the earlier
// user classification, or an SLO excluding cause="user" would miss it.
func TestRepositoryController_process_SwallowedUserErrorThenStatusFlushFailure(t *testing.T) {
	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "default", Generation: 2},
		Spec:       provisioning.RepositorySpec{Type: provisioning.LocalRepositoryType},
		Status:     provisioning.RepositoryStatus{ObservedGeneration: 1},
	}

	mockNamespaceLister := &MockRepositoryNamespaceLister{}
	mockNamespaceLister.On("List", mock.Anything).Return([]*provisioning.Repository{repo}, nil)
	mockNamespaceLister.On("Get", repo.Name).Return(repo, nil)
	mockLister := &MockRepositoryLister{namespaceLister: mockNamespaceLister}

	buildErr := fmt.Errorf("create gitlab client: %w", repository.ErrPermissionDenied)
	mockFactory := repository.NewMockFactory(t)
	mockFactory.EXPECT().Build(mock.Anything, mock.Anything).Return(nil, buildErr)

	reg := prometheus.NewPedanticRegistry()
	patcher := &capturePatcher{err: errors.New("apiserver unavailable")}
	repoGetter := informer.NewCachedRepositoryGetter(mockLister)
	rc := &RepositoryController{
		repos:            repoGetter,
		quotaGetter:      quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{}),
		quotaChecker:     NewRepositoryQuotaChecker(repoGetter),
		healthChecker:    NewRepositoryHealthChecker(nil, repository.NewTester(), NewMockHealthMetricsRecorder(t)),
		repoFactory:      mockFactory,
		statusPatcher:    patcher,
		reconcileMetrics: registerReconcileErrorMetrics(reg),
		logger:           logging.DefaultLogger,
		tracer:           tracing.InitializeTracerForTest(),
	}

	_, err := rc.process("default/test-repo")
	require.Error(t, err, "the deferred status flush failure must be returned to the workqueue")
	assert.Equal(t, 1.0, reconcileErrorCount(t, reg, reconcilePhaseStatus, reconcileCauseSystem),
		"the returned status-flush failure must be counted as system")
	assert.Equal(t, 0.0, reconcileErrorCount(t, reg, reconcilePhaseBuild, reconcileCauseUser),
		"the swallowed user error must not be counted once a system error is returned")
}

func TestClassifyBuildFailureReason(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		// A secret that cannot be read (decrypt service/keeper/KMS outage) is a
		// transient infra failure, not an invalid repository configuration.
		{"decrypt failure is a service issue", fmt.Errorf("build: %w", repository.ErrSecretDecryptFailed), provisioning.ReasonServiceUnavailable},
		{"unavailable repository is a service issue", repository.ErrServerUnavailable, provisioning.ReasonServiceUnavailable},
		{"wrapped unreachable repository is a service issue", fmt.Errorf("build: %w: %w", repository.ErrServerUnavailable, context.DeadlineExceeded), provisioning.ReasonServiceUnavailable},
		{"unclassified deadline is not a repository connectivity error", context.DeadlineExceeded, provisioning.ReasonInvalidSpec},
		{"auth failure still classified as auth", fmt.Errorf("build: %w", repository.ErrUnauthorized), provisioning.ReasonAuthenticationFailed},
		{"k8s 503 is a service issue", apierrors.NewServiceUnavailable("secrets down"), provisioning.ReasonServiceUnavailable},
		{"unrecognized build failure falls back to invalid spec", errors.New("bad url"), provisioning.ReasonInvalidSpec},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, classifyBuildFailureReason(tt.err))
		})
	}
}

func TestClassifyHookFailureReason(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"unauthorized", repository.ErrUnauthorized, provisioning.ReasonAuthenticationFailed},
		{"permission denied wrapped", fmt.Errorf("execute deletion hooks: %w", repository.ErrPermissionDenied), provisioning.ReasonAuthenticationFailed},
		{"repository server unavailable", repository.ErrServerUnavailable, provisioning.ReasonServiceUnavailable},
		// A Kubernetes 503 (e.g. apiserver/finalizer request) must read as a
		// service outage, not a config problem the user needs to fix.
		{"kubernetes service unavailable", apierrors.NewServiceUnavailable("apiserver down"), provisioning.ReasonServiceUnavailable},
		{"too many requests", repository.ErrTooManyRequests, provisioning.ReasonRateLimited},
		{"generic falls back to invalid spec", errors.New("boom"), provisioning.ReasonInvalidSpec},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, classifyHookFailureReason(tt.err))
		})
	}
}

// TestRepositoryController_isUserCaused covers the wrap shapes the classification
// actually has to see through in production. A provider wraps its own named
// sentinel around the translated API error with a two-verb fmt.Errorf, and Build
// plus process() each wrap that again -- so the auth error the decision rests on
// sits several levels down, on the second branch of a multi-error.
//
// The chain is rebuilt here rather than imported: the provider that produces it
// lives in an enterprise package the controller must not depend on.
func TestRepositoryController_isUserCaused(t *testing.T) {
	// Stands in for gitlab's ErrClientNotProjectScopedPermission.
	errUnscoped := errors.New("gitlab client could not resolve its immutable projectID")
	// Stands in for translateGitLabError's 401-with-expired-token shape.
	errExpired := fmt.Errorf("authentication token has expired: %w", repository.ErrUnauthorized)

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "unrelated error", err: errors.New("boom"), want: false},
		{name: "bare permission denied", err: repository.ErrPermissionDenied, want: true},
		{name: "bare unauthorized", err: repository.ErrUnauthorized, want: true},
		{
			name: "single wrap",
			err:  fmt.Errorf("create gitlab client: %w", repository.ErrPermissionDenied),
			want: true,
		},
		{
			name: "sentinel joined with permission denied",
			err:  fmt.Errorf("%w: %w", errUnscoped, repository.ErrPermissionDenied),
			want: true,
		},
		{
			// The full chain: process() -> Build -> NewClient -> translateGitLabError.
			name: "full build chain",
			err: fmt.Errorf("unable to create repository from configuration: %w",
				fmt.Errorf("create gitlab client: %w",
					fmt.Errorf("%w: %w", errUnscoped, repository.ErrPermissionDenied))),
			want: true,
		},
		{
			// Same shape but carrying a 401 instead, which is itself already
			// wrapped -- this is what the chain looks like if the provider ever
			// wraps unauthorized the way it wraps permission denied today.
			name: "sentinel joined with wrapped unauthorized",
			err: fmt.Errorf("create gitlab client: %w",
				fmt.Errorf("%w: %w", errUnscoped, errExpired)),
			want: true,
		},
		{
			// Guards the quieting logic against over-matching: the sentinel alone
			// must not classify a failure as user-caused, or an outage wrapped in
			// it would stop being reported as a controller error.
			name: "sentinel joined with a non-auth error",
			err: fmt.Errorf("create gitlab client: %w",
				fmt.Errorf("%w: %w", errUnscoped, repository.ErrServerUnavailable)),
			want: false,
		},
	}

	rc := &RepositoryController{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, rc.isUserCaused(tt.err))
		})
	}
}

// TestRepositoryController_process_UnchangedHealthNotRewritten verifies that a
// repeat of the same build failure does not rewrite /status/health. The patch
// carries a fresh Checked timestamp, so writing it bumps the resourceVersion,
// which the informer turns straight back into a reconcile -- rewriting an
// identical status would spin for as long as the failure lasts.
func TestRepositoryController_process_UnchangedHealthNotRewritten(t *testing.T) {
	buildErr := fmt.Errorf("create gitlab client: %w", repository.ErrPermissionDenied)
	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-repo",
			Namespace:  "default",
			Generation: 2,
		},
		Spec: provisioning.RepositorySpec{
			Type: provisioning.LocalRepositoryType,
		},
		Status: provisioning.RepositoryStatus{
			ObservedGeneration: 1,
			// Already reporting exactly what this pass would write.
			Health: provisioning.RepositoryHealthStatus{
				Healthy: false,
				Error:   provisioning.HealthFailureHealth,
				Checked: time.Now().UnixMilli(),
				Message: []string{buildErr.Error()},
			},
		},
	}

	mockNamespaceLister := &MockRepositoryNamespaceLister{}
	mockNamespaceLister.On("List", mock.Anything).Return([]*provisioning.Repository{repo}, nil)
	mockNamespaceLister.On("Get", repo.Name).Return(repo, nil)
	mockLister := &MockRepositoryLister{namespaceLister: mockNamespaceLister}

	mockFactory := repository.NewMockFactory(t)
	mockFactory.EXPECT().Build(mock.Anything, mock.Anything).Return(nil, buildErr)

	patcher := &capturePatcher{}
	repoGetter := informer.NewCachedRepositoryGetter(mockLister)
	rc := &RepositoryController{
		repos:         repoGetter,
		quotaGetter:   quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{}),
		quotaChecker:  NewRepositoryQuotaChecker(repoGetter),
		healthChecker: NewRepositoryHealthChecker(nil, repository.NewTester(), NewMockHealthMetricsRecorder(t)),
		repoFactory:   mockFactory,
		statusPatcher: patcher,
		logger:        logging.DefaultLogger,
		tracer:        tracing.InitializeTracerForTest(),
	}

	_, err := rc.process("default/test-repo")
	require.NoError(t, err)

	_, ok := patcher.findPatchOp("/status/health")
	assert.False(t, ok, "an unchanged health status must not be rewritten")
}

func TestRepositoryController_process_QuotaTimestampOnlyDoesNotForceStatusPatch(t *testing.T) {
	lookupErr := errors.New("quota service failed")
	errorGetter := quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{})
	errorGetter.SetError(lookupErr)
	updatedAt := time.Now().Add(-5 * time.Minute).UnixMilli()
	testCases := []struct {
		name   string
		getter quotas.QuotaGetter
	}{
		{
			name:   "failed refresh keeps cached timestamp",
			getter: errorGetter,
		},
		{
			name: "successful refresh waits for an existing reconciliation patch",
			getter: quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{
				MaxRepositories:           5,
				MaxResourcesPerRepository: 100,
			}),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "repo",
					Namespace:  "default",
					Generation: 1,
				},
				Spec: provisioning.RepositorySpec{
					Type: provisioning.LocalRepositoryType,
					Sync: provisioning.SyncOptions{Enabled: false},
				},
				Status: provisioning.RepositoryStatus{
					ObservedGeneration: 1,
					Health: provisioning.RepositoryHealthStatus{
						Healthy: true,
						Checked: time.Now().UnixMilli(),
					},
					Quota: provisioning.QuotaStatus{
						MaxRepositories:           5,
						MaxResourcesPerRepository: 100,
						UpdatedAt:                 updatedAt,
					},
				},
			}

			indexer := cache.NewIndexer(
				cache.MetaNamespaceKeyFunc,
				cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc},
			)
			require.NoError(t, indexer.Add(repo))
			repoGetter := informer.NewCachedRepositoryGetter(listers.NewRepositoryLister(indexer))

			patcher := &capturePatcher{}
			healthMetrics := NewMockHealthMetricsRecorder(t)
			healthMetrics.EXPECT().RecordHealthCheck(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Maybe()
			healthChecker := NewRepositoryHealthChecker(patcher, repository.NewTester(), healthMetrics)
			repoFactory := repository.NewMockFactory(t)

			rc := &RepositoryController{
				repos:         repoGetter,
				quotaGetter:   tc.getter,
				quotaChecker:  NewRepositoryQuotaChecker(repoGetter),
				healthChecker: healthChecker,
				statusPatcher: patcher,
				repoFactory:   repoFactory,
				logger:        logging.DefaultLogger.With("logger", loggerName),
				tracer:        tracing.InitializeTracerForTest(),
			}

			_, err := rc.process("default/repo")
			require.NoError(t, err)
			repoFactory.AssertNotCalled(t, "Build", mock.Anything, mock.Anything)
			assert.Empty(t, patcher.ops)
		})
	}
}

// TestRepositoryController_process_ConditionsNotOverwritten verifies that the reconciliation loop
// produces a final /status/conditions patch containing both the quota and ready condition.
func TestRepositoryController_process_ConditionsNotOverwritten(t *testing.T) {
	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-repo",
			Namespace:  "default",
			Generation: 2,
		},
		Spec: provisioning.RepositorySpec{
			Type: provisioning.LocalRepositoryType,
			Sync: provisioning.SyncOptions{
				Enabled: false,
			},
		},
		Status: provisioning.RepositoryStatus{
			ObservedGeneration: 1,
		},
	}

	mockNamespaceLister := &MockRepositoryNamespaceLister{}
	mockNamespaceLister.On("List", mock.Anything).Return([]*provisioning.Repository{repo}, nil)
	mockNamespaceLister.On("Get", repo.Name).Return(repo, nil)
	mockLister := &MockRepositoryLister{namespaceLister: mockNamespaceLister}

	mockMetrics := NewMockHealthMetricsRecorder(t)
	mockMetrics.EXPECT().RecordHealthCheck(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return()

	tester := repository.NewTester()
	healthChecker := NewRepositoryHealthChecker(nil, tester, mockMetrics)

	mockConfigRepo := repository.NewMockConfigRepository(t)
	mockConfigRepo.EXPECT().Config().Return(repo)
	mockConfigRepo.EXPECT().Test(mock.Anything).Return(
		&provisioning.TestResults{Success: true, Code: http.StatusOK},
		nil,
	)

	mockFactory := repository.NewMockFactory(t)
	mockFactory.EXPECT().Build(mock.Anything, mock.Anything).Return(mockConfigRepo, nil)

	patcher := &capturePatcher{}

	repoGetter := informer.NewCachedRepositoryGetter(mockLister)
	rc := &RepositoryController{
		repos:         repoGetter,
		quotaGetter:   quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{}),
		quotaChecker:  NewRepositoryQuotaChecker(repoGetter),
		healthChecker: healthChecker,
		repoFactory:   mockFactory,
		statusPatcher: patcher,
		logger:        logging.DefaultLogger,
		tracer:        tracing.InitializeTracerForTest(),
	}

	_, err := rc.process("default/test-repo")
	require.NoError(t, err)

	// Find the last /status/conditions patch operation — if there are multiple
	// replace ops on the same path, the last one wins when applied as a JSON Patch.
	var lastConditionsPatch map[string]interface{}
	for _, op := range patcher.ops {
		if path, ok := op["path"].(string); ok && path == "/status/conditions" {
			lastConditionsPatch = op
		}
	}

	require.NotNil(t, lastConditionsPatch, "expected at least one /status/conditions patch")

	conditions, ok := lastConditionsPatch["value"].([]metav1.Condition)
	require.True(t, ok, "expected conditions value to be []metav1.Condition")

	var hasQuotaCondition, hasReadyCondition bool
	for _, c := range conditions {
		switch c.Type {
		case provisioning.ConditionTypeNamespaceQuota:
			hasQuotaCondition = true
		case provisioning.ConditionTypeReady:
			hasReadyCondition = true
		}
	}

	assert.True(t, hasQuotaCondition, "expected quota condition in final /status/conditions patch")
	assert.True(t, hasReadyCondition, "expected ready condition in final /status/conditions patch")
	assert.Len(t, conditions, 2, "expected exactly 2 conditions (quota + ready)")
}

// TestRepositoryController_shouldGenerateTokenFromConnection_ExpiredCounter verifies
// that the expired counter is incremented only for an already-expired token,
// independently of whether a refresh is triggered.
func TestRepositoryController_shouldGenerateTokenFromConnection_ExpiredCounter(t *testing.T) {
	resyncInterval := 5 * time.Minute
	oldEnough := time.Now().Add(-time.Hour)

	tests := []struct {
		name        string
		expiration  int64 // epoch millis; 0 means non-expiring
		wantExpired float64
	}{
		{"expired", time.Now().Add(-time.Minute).UnixMilli(), 1},
		{"near expiry is not counted as expired", time.Now().Add(30 * time.Second).UnixMilli(), 0},
		{"valid far from expiry", time.Now().Add(2 * time.Hour).UnixMilli(), 0},
		{"non-expiring returns before classification", 0, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg := prometheus.NewPedanticRegistry()
			rc := &RepositoryController{
				tokenMetrics:   registerRepositoryTokenMetrics(reg),
				resyncInterval: resyncInterval,
			}
			obj := &provisioning.Repository{
				Status: provisioning.RepositoryStatus{
					Token: provisioning.RepositoryTokenStatus{LastUpdated: oldEnough.UnixMilli(), Expiration: tt.expiration},
				},
				Secure: provisioning.SecureValues{Token: resource.InlineSecureValue{Create: "existing-token"}},
			}

			rc.shouldGenerateTokenFromConnection(obj)

			assert.Equal(t, tt.wantExpired, counterValue(t, reg, "grafana_provisioning_repository_tokens_expired_total"))
		})
	}
}

func TestRepositoryController_shouldGenerateTokenFromConnection_RemovedToken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rc := &RepositoryController{
			tokenMetrics:   registerRepositoryTokenMetrics(prometheus.NewPedanticRegistry()),
			resyncInterval: 5 * time.Minute,
		}
		repo := &provisioning.Repository{
			Status: provisioning.RepositoryStatus{Token: provisioning.RepositoryTokenStatus{
				LastUpdated: time.Now().UnixMilli(),
				Expiration:  time.Now().Add(time.Hour).UnixMilli(),
			}},
		}
		assert.True(t, rc.shouldGenerateTokenFromConnection(repo), "a removed token must refresh even if its previous expiration is far away")
	})
}

// TestRepositoryController_process_NotFoundIsNoOp verifies that a key whose
// repository no longer exists reconciles as a no-op rather than a failure.
// There is nothing left to reconcile, and the error this used to return was
// never retryable, so it recovered nothing and only recorded a failure for the
// expected terminal state of every delete.
func TestRepositoryController_process_NotFoundIsNoOp(t *testing.T) {
	namespace := "default"
	repoName := "deleted-repo"

	mockNamespaceLister := &MockRepositoryNamespaceLister{}
	mockNamespaceLister.On("Get", repoName).
		Return(nil, apierrors.NewNotFound(provisioning.RepositoryResourceInfo.GroupResource(), repoName))
	mockLister := &MockRepositoryLister{namespaceLister: mockNamespaceLister}

	rc := &RepositoryController{
		repos:  informer.NewCachedRepositoryGetter(mockLister),
		logger: logging.DefaultLogger,
		tracer: tracing.InitializeTracerForTest(),
	}

	_, err := rc.process(namespace + "/" + repoName)
	require.NoError(t, err)
	mockNamespaceLister.AssertExpectations(t)
}

// TestRepositoryController_process_TokenRefreshedWhileOverQuota verifies that auth token
// refresh is not skipped when a repository is blocked due to namespace quota being exceeded.
func TestRepositoryController_process_TokenRefreshedWhileOverQuota(t *testing.T) {
	namespace := "default"
	repoName := "test-repo"
	connName := "my-connection"
	resyncInterval := 5 * time.Minute

	// Token was created long ago (not recently created) and expires soon (within the
	// 2*resyncInterval+10s refresh buffer), so shouldGenerateTokenFromConnection returns true.
	expiration := time.Now().Add(30 * time.Second)
	lastUpdated := time.Now().Add(-1 * time.Hour)

	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:       repoName,
			Namespace:  namespace,
			Generation: 1,
		},
		Spec: provisioning.RepositorySpec{
			Type:       provisioning.LocalRepositoryType,
			Sync:       provisioning.SyncOptions{Enabled: false},
			Connection: &provisioning.ConnectionInfo{Name: connName},
		},
		Status: provisioning.RepositoryStatus{
			// spec is already observed — no spec-change trigger
			ObservedGeneration: 1,
			Health: provisioning.RepositoryHealthStatus{
				Healthy: true,
				Checked: time.Now().UnixMilli(),
			},
			Token: provisioning.RepositoryTokenStatus{
				LastUpdated: lastUpdated.UnixMilli(),
				Expiration:  expiration.UnixMilli(),
			},
			// Repository is CURRENTLY BLOCKED by namespace quota
			Conditions: []metav1.Condition{
				{
					Type:               provisioning.ConditionTypeNamespaceQuota,
					Status:             metav1.ConditionFalse,
					Reason:             provisioning.ReasonQuotaExceeded,
					Message:            "namespace quota exceeded: 2/1 repositories",
					LastTransitionTime: metav1.Now(),
				},
			},
		},
		// Existing (non-zero) token so IsZero() == false and we exercise the expiry path
		Secure: provisioning.SecureValues{
			Token: resource.InlineSecureValue{Create: "old-expiring-token"},
		},
	}

	// A second repo in the same namespace keeps the namespace over quota (maxRepositories=1).
	repo2 := repo.DeepCopy()
	repo2.Name = "other-repo"

	indexer := cache.NewIndexer(
		cache.MetaNamespaceKeyFunc,
		cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc},
	)
	require.NoError(t, indexer.Add(repo))
	require.NoError(t, indexer.Add(repo2))
	repoLister := listers.NewRepositoryLister(indexer)

	// quotaGetter: maxRepositories=1 with 2 repos → still over quota (isOverQuota=true)
	quotaStatus := provisioning.QuotaStatus{MaxRepositories: 1}

	// Connection mock: GenerateRepositoryToken returns a fresh long-lived token
	freshToken := &connection.ExpirableSecureValue{
		Token:     "fresh-token",
		ExpiresAt: time.Now().Add(2 * time.Hour),
	}
	mockConn := connection.NewMockConnection(t)
	mockConn.EXPECT().GenerateRepositoryToken(mock.Anything, mock.Anything).Return(freshToken, nil).Once()

	mockConnFactory := connection.NewMockFactory(t)
	mockConnFactory.EXPECT().Build(mock.Anything, mock.Anything).Return(mockConn, nil).Once()

	// Client mock: Connections(namespace).Get returns the Connection object
	connObj := &provisioning.Connection{
		ObjectMeta: metav1.ObjectMeta{Name: connName, Namespace: namespace},
	}
	provClient := &mockProvisioningV0alpha1Interface{
		connectionsFunc: func(_ string) client.ConnectionInterface {
			return mockConnectionInterface{
				getFunc: func(_ context.Context, _ string, _ metav1.GetOptions) (*provisioning.Connection, error) {
					return connObj, nil
				},
			}
		},
	}

	// The repo factory and health checker are reached.
	mockRepo := repository.NewMockRepository(t)
	mockRepo.On("Config").Return(repo).Maybe()
	mockRepo.On("Test", mock.Anything).Return(&provisioning.TestResults{Success: true}, nil).Maybe()

	repoFactory := repository.NewMockFactory(t)
	repoFactory.On("Build", mock.Anything, mock.Anything).Return(mockRepo, nil).Maybe()

	healthMetrics := NewMockHealthMetricsRecorder(t)
	healthMetrics.EXPECT().RecordHealthCheck(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Maybe()

	patcher := &capturePatcher{}
	tester := repository.NewTester()
	healthChecker := NewRepositoryHealthChecker(patcher, tester, healthMetrics)

	repoGetter := informer.NewCachedRepositoryGetter(repoLister)
	rc := &RepositoryController{
		repos:             repoGetter,
		quotaGetter:       quotas.NewFixedQuotaGetter(quotaStatus),
		quotaChecker:      NewRepositoryQuotaChecker(repoGetter),
		statusPatcher:     patcher,
		connectionFactory: mockConnFactory,
		client:            provClient,
		repoFactory:       repoFactory,
		healthChecker:     healthChecker,
		resyncInterval:    resyncInterval,
		logger:            logging.DefaultLogger.With("logger", loggerName),
		tracer:            tracing.InitializeTracerForTest(),
	}

	_, err := rc.process(namespace + "/" + repoName)
	require.NoError(t, err)

	// The token patch must be present even though the repository is currently over quota.
	_, found := patcher.findPatchOp("/status/token")
	assert.True(t, found, "expected /status/token to be refreshed even when repository is quota-blocked")
}

// TestRepositoryController_process_TokenGenerationAuthFailureIsUserCaused verifies that when
// token generation fails because access was lost (e.g. the GitHub App was uninstalled or its
// permissions revoked, surfaced as connection.ErrAuthentication), the failure is classified as
// cause="user" on both the token-generation-error metric and the reconcile-error metric, is
// surfaced on /status/health and the Ready condition, and -- unlike a system-caused failure --
// is not returned to the workqueue, so an SLO/alert filtering cause!="user" does not page
// on-call for a condition only the customer can fix.
func TestRepositoryController_process_TokenGenerationAuthFailureIsUserCaused(t *testing.T) {
	namespace := "default"
	repoName := "test-repo"
	connName := "my-connection"

	// A missing token makes shouldGenerateTokenFromConnection return true, so the token phase runs.
	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{Name: repoName, Namespace: namespace, Generation: 1},
		Spec: provisioning.RepositorySpec{
			Type:       provisioning.LocalRepositoryType,
			Sync:       provisioning.SyncOptions{Enabled: false},
			Connection: &provisioning.ConnectionInfo{Name: connName},
		},
		Status: provisioning.RepositoryStatus{
			ObservedGeneration: 1,
			Health:             provisioning.RepositoryHealthStatus{Healthy: true, Checked: time.Now().UnixMilli()},
		},
	}

	indexer := cache.NewIndexer(
		cache.MetaNamespaceKeyFunc,
		cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc},
	)
	require.NoError(t, indexer.Add(repo))
	repoLister := listers.NewRepositoryLister(indexer)

	// Access lost: the connection can no longer mint a repository token.
	authErr := fmt.Errorf("unable to create token for repository: %w", connection.ErrAuthentication)
	mockConn := connection.NewMockConnection(t)
	mockConn.EXPECT().GenerateRepositoryToken(mock.Anything, mock.Anything).Return(nil, authErr).Once()

	mockConnFactory := connection.NewMockFactory(t)
	mockConnFactory.EXPECT().Build(mock.Anything, mock.Anything).Return(mockConn, nil).Once()

	connObj := &provisioning.Connection{ObjectMeta: metav1.ObjectMeta{Name: connName, Namespace: namespace}}
	provClient := &mockProvisioningV0alpha1Interface{
		connectionsFunc: func(_ string) client.ConnectionInterface {
			return mockConnectionInterface{
				getFunc: func(_ context.Context, _ string, _ metav1.GetOptions) (*provisioning.Connection, error) {
					return connObj, nil
				},
			}
		},
	}

	reg := prometheus.NewPedanticRegistry()
	patcher := &capturePatcher{}
	repoGetter := informer.NewCachedRepositoryGetter(repoLister)
	rc := &RepositoryController{
		repos:             repoGetter,
		quotaGetter:       quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{MaxRepositories: 100}),
		quotaChecker:      NewRepositoryQuotaChecker(repoGetter),
		statusPatcher:     patcher,
		connectionFactory: mockConnFactory,
		client:            provClient,
		tokenMetrics:      registerRepositoryTokenMetrics(reg),
		reconcileMetrics:  registerReconcileErrorMetrics(reg),
		resyncInterval:    5 * time.Minute,
		logger:            logging.DefaultLogger.With("logger", loggerName),
		tracer:            tracing.InitializeTracerForTest(),
	}

	assertRepositoryStatusFailurePreservesPendingQueueLag(t, rc, namespace+"/"+repoName)

	assert.Equal(t, 1.0,
		counterValueWithLabel(t, reg, "grafana_provisioning_repository_token_generation_errors_total", "cause", reconcileCauseUser),
		"token generation error must be labeled cause=user")
	assert.Equal(t, 1.0,
		reconcileErrorCount(t, reg, reconcilePhaseToken, reconcileCauseUser),
		"reconcile error must be counted under phase=token, cause=user")

	healthPatch, ok := patcher.findPatchOp("/status/health")
	require.True(t, ok, "the failure must still be surfaced on /status/health")
	health, ok := healthPatch["value"].(provisioning.RepositoryHealthStatus)
	require.True(t, ok)
	assert.False(t, health.Healthy)
	require.Len(t, health.Message, 1)
	assert.Contains(t, health.Message[0], "authentication failed")

	condOp, ok := patcher.findPatchOp("/status/conditions")
	require.True(t, ok, "Ready must be patched too, or a previously-ready repo would keep reporting Ready=True alongside the new unhealthy status")
	conditions, ok := condOp["value"].([]metav1.Condition)
	require.True(t, ok, "conditions value should be []metav1.Condition")
	var readyCond *metav1.Condition
	for i := range conditions {
		if conditions[i].Type == provisioning.ConditionTypeReady {
			readyCond = &conditions[i]
			break
		}
	}
	require.NotNil(t, readyCond, "expected Ready condition to be present")
	assert.Equal(t, metav1.ConditionFalse, readyCond.Status)
	assert.Equal(t, provisioning.ReasonAuthenticationFailed, readyCond.Reason)
}

// TestRepositoryController_process_RegeneratesTokenWhenSecretNotFound verifies that when the
// repository token references a secret that can no longer be decrypted (e.g. it was deleted),
// the controller regenerates it from the connection and rebuilds instead of failing forever.
func TestRepositoryController_process_RegeneratesTokenWhenSecretNotFound(t *testing.T) {
	for name, buildErr := range map[string]error{
		"rebuild succeeds":                nil,
		"rebuild cannot reach repository": fmt.Errorf("%w: %w", repository.ErrServerUnavailable, context.DeadlineExceeded),
		"rebuild times out":               context.DeadlineExceeded,
	} {
		t.Run(name, func(t *testing.T) {
			namespace := "default"
			repoName := "test-repo"
			connName := "my-connection"

			repo := &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{
					Name:       repoName,
					Namespace:  namespace,
					Generation: 2,
				},
				Spec: provisioning.RepositorySpec{
					Type:       provisioning.LocalRepositoryType,
					Sync:       provisioning.SyncOptions{Enabled: false},
					Connection: &provisioning.ConnectionInfo{Name: connName},
				},
				Status: provisioning.RepositoryStatus{
					// Spec change (Generation != ObservedGeneration) triggers reconcile and reaches Build.
					ObservedGeneration: 1,
					Health:             provisioning.RepositoryHealthStatus{Healthy: true, Checked: time.Now().UnixMilli()},
					// Token exists and is far from expiry, so shouldGenerateTokenFromConnection is false.
					Token: provisioning.RepositoryTokenStatus{
						LastUpdated: time.Now().Add(-1 * time.Hour).UnixMilli(),
						Expiration:  time.Now().Add(2 * time.Hour).UnixMilli(),
					},
				},
				// Orphaned reference: name is set but the secret is gone.
				Secure: provisioning.SecureValues{
					Token: resource.InlineSecureValue{Name: "orphaned-token"},
				},
			}

			indexer := cache.NewIndexer(
				cache.MetaNamespaceKeyFunc,
				cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc},
			)
			require.NoError(t, indexer.Add(repo))
			repoLister := listers.NewRepositoryLister(indexer)

			// Plenty of quota so the repository is not blocked.
			quotaStatus := provisioning.QuotaStatus{MaxRepositories: 100}

			freshToken := &connection.ExpirableSecureValue{
				Token:     "fresh-token",
				ExpiresAt: time.Now().Add(2 * time.Hour),
			}
			mockConn := connection.NewMockConnection(t)
			mockConn.EXPECT().GenerateRepositoryToken(mock.Anything, mock.Anything).Return(freshToken, nil).Once()

			mockConnFactory := connection.NewMockFactory(t)
			mockConnFactory.EXPECT().Build(mock.Anything, mock.Anything).Return(mockConn, nil).Once()

			connObj := &provisioning.Connection{ObjectMeta: metav1.ObjectMeta{Name: connName, Namespace: namespace}}
			provClient := &mockProvisioningV0alpha1Interface{
				connectionsFunc: func(_ string) client.ConnectionInterface {
					return mockConnectionInterface{
						getFunc: func(_ context.Context, _ string, _ metav1.GetOptions) (*provisioning.Connection, error) {
							return connObj, nil
						},
					}
				},
			}

			mockRepo := repository.NewMockRepository(t)
			mockRepo.On("Config").Return(repo).Maybe()
			mockRepo.On("Test", mock.Anything).Return(&provisioning.TestResults{Success: true}, nil).Maybe()

			// The first build fails because the token secret is missing, triggering regeneration.
			repoExtra := repository.NewMockExtra(t)
			repoExtra.EXPECT().Type().Return(repo.Spec.Type)
			repoExtra.On("Build", mock.Anything, mock.Anything).
				Return(nil, fmt.Errorf("error creating git repository: %w", repository.ErrTokenNotFound)).Once()
			var rebuilt repository.Repository = mockRepo
			if buildErr != nil {
				rebuilt = nil
			}
			repoExtra.On("Build", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
				deadline, ok := args.Get(0).(context.Context).Deadline()
				require.True(t, ok)
				assert.InDelta(t, 30, time.Until(deadline).Seconds(), 1)
			}).Return(rebuilt, buildErr).Once()
			repoFactory, err := repository.ProvideFactory(
				map[provisioning.RepositoryType]struct{}{repo.Spec.Type: {}},
				[]repository.Extra{repoExtra}, noop.NewTracerProvider().Tracer("test"),
			)
			require.NoError(t, err)

			healthMetrics := NewMockHealthMetricsRecorder(t)
			healthMetrics.EXPECT().RecordHealthCheck(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Maybe()

			patcher := &capturePatcher{}
			healthChecker := NewRepositoryHealthChecker(patcher, repository.NewTester(), healthMetrics)

			repoGetter := informer.NewCachedRepositoryGetter(repoLister)
			rc := &RepositoryController{
				repos:             repoGetter,
				quotaGetter:       quotas.NewFixedQuotaGetter(quotaStatus),
				quotaChecker:      NewRepositoryQuotaChecker(repoGetter),
				statusPatcher:     patcher,
				connectionFactory: mockConnFactory,
				client:            provClient,
				repoFactory:       repoFactory,
				healthChecker:     healthChecker,
				resyncInterval:    5 * time.Minute,
				logger:            logging.DefaultLogger.With("logger", loggerName),
				tracer:            tracing.InitializeTracerForTest(),
			}

			_, err = rc.process(namespace + "/" + repoName)
			if buildErr != nil {
				require.ErrorIs(t, err, buildErr)
				assert.True(t, isRetryableProcessError(err))
			} else {
				require.NoError(t, err)
			}

			// Regeneration happened: a fresh token status was written and Build was retried.
			_, found := patcher.findPatchOp("/status/token")
			assert.True(t, found, "expected /status/token to be written after regenerating the missing token")
			repoExtra.AssertExpectations(t)
			mockConn.AssertExpectations(t)
			if buildErr != nil {
				healthOp, ok := patcher.findPatchOp("/status/health")
				require.True(t, ok)
				health, ok := healthOp["value"].(provisioning.RepositoryHealthStatus)
				require.True(t, ok)
				assert.False(t, health.Healthy)
				require.Len(t, health.Message, 1)
				assert.Contains(t, health.Message[0], buildErr.Error())

				conditionOp, ok := patcher.findPatchOp("/status/conditions")
				require.True(t, ok)
				conditions, ok := conditionOp["value"].([]metav1.Condition)
				require.True(t, ok)
				ready := slices.IndexFunc(conditions, func(c metav1.Condition) bool { return c.Type == provisioning.ConditionTypeReady })
				require.NotEqual(t, -1, ready)
				assert.Equal(t, metav1.ConditionFalse, conditions[ready].Status)
				assert.Equal(t, provisioning.ReasonServiceUnavailable, conditions[ready].Reason)
			}
		})
	}
}

func TestShouldRotateWebhookSecret(t *testing.T) {
	t.Run("returns false when rotation interval is zero (disabled)", func(t *testing.T) {
		rc := &RepositoryController{webhookSecretRotationInterval: 0}
		obj := &provisioning.Repository{
			Spec: provisioning.RepositorySpec{
				Workflows: []provisioning.Workflow{provisioning.WriteWorkflow},
			},
			Status: provisioning.RepositoryStatus{
				Webhook: &provisioning.WebhookStatus{ID: 123, LastRotated: 1},
			},
		}
		require.False(t, rc.shouldRotateWebhookSecret(obj))
	})

	t.Run("returns false when no workflows", func(t *testing.T) {
		rc := &RepositoryController{webhookSecretRotationInterval: 30 * 24 * time.Hour}
		obj := &provisioning.Repository{
			Spec: provisioning.RepositorySpec{
				Workflows: []provisioning.Workflow{},
			},
			Status: provisioning.RepositoryStatus{
				Webhook: &provisioning.WebhookStatus{ID: 123, LastRotated: 1},
			},
		}
		require.False(t, rc.shouldRotateWebhookSecret(obj))
	})

	t.Run("returns false when no webhook", func(t *testing.T) {
		rc := &RepositoryController{webhookSecretRotationInterval: 30 * 24 * time.Hour}
		obj := &provisioning.Repository{
			Spec: provisioning.RepositorySpec{
				Workflows: []provisioning.Workflow{provisioning.WriteWorkflow},
			},
		}
		require.False(t, rc.shouldRotateWebhookSecret(obj))
	})

	t.Run("returns false when webhook ID is zero", func(t *testing.T) {
		rc := &RepositoryController{webhookSecretRotationInterval: 30 * 24 * time.Hour}
		obj := &provisioning.Repository{
			Spec: provisioning.RepositorySpec{
				Workflows: []provisioning.Workflow{provisioning.WriteWorkflow},
			},
			Status: provisioning.RepositoryStatus{
				Webhook: &provisioning.WebhookStatus{ID: 0},
			},
		}
		require.False(t, rc.shouldRotateWebhookSecret(obj))
	})

	t.Run("returns true when LastRotated is zero (never rotated)", func(t *testing.T) {
		rc := &RepositoryController{webhookSecretRotationInterval: 30 * 24 * time.Hour}
		obj := &provisioning.Repository{
			Spec: provisioning.RepositorySpec{
				Workflows: []provisioning.Workflow{provisioning.WriteWorkflow},
			},
			Status: provisioning.RepositoryStatus{
				Webhook: &provisioning.WebhookStatus{ID: 123, LastRotated: 0},
			},
		}
		require.True(t, rc.shouldRotateWebhookSecret(obj))
	})

	t.Run("returns true when rotation interval has elapsed", func(t *testing.T) {
		rc := &RepositoryController{webhookSecretRotationInterval: 30 * 24 * time.Hour}
		expired := time.Now().Add(-31 * 24 * time.Hour).UnixMilli()
		obj := &provisioning.Repository{
			Spec: provisioning.RepositorySpec{
				Workflows: []provisioning.Workflow{provisioning.WriteWorkflow},
			},
			Status: provisioning.RepositoryStatus{
				Webhook: &provisioning.WebhookStatus{ID: 123, LastRotated: expired},
			},
		}
		require.True(t, rc.shouldRotateWebhookSecret(obj))
	})

	t.Run("returns false when rotation interval has not elapsed", func(t *testing.T) {
		rc := &RepositoryController{webhookSecretRotationInterval: 30 * 24 * time.Hour}
		recent := time.Now().Add(-1 * 24 * time.Hour).UnixMilli()
		obj := &provisioning.Repository{
			Spec: provisioning.RepositorySpec{
				Workflows: []provisioning.Workflow{provisioning.WriteWorkflow},
			},
			Status: provisioning.RepositoryStatus{
				Webhook: &provisioning.WebhookStatus{ID: 123, LastRotated: recent},
			},
		}
		require.False(t, rc.shouldRotateWebhookSecret(obj))
	})
}

// callProcessHooks runs processHooks returning the hook ops and error, keeping
// call sites to two blank identifiers (dogsled's max) instead of four returns.
func callProcessHooks(rc *RepositoryController, repo repository.Repository, obj *provisioning.Repository, testResults *provisioning.TestResults, accessible, shouldRotate bool) ([]map[string]interface{}, error) {
	hookOps, _, _, err := rc.processHooks(context.Background(), repo, obj, testResults, accessible, shouldRotate)
	return hookOps, err
}

// TestProcessHooks_RotationOverdueCause verifies that an overdue rotation is
// counted with the cause it stayed overdue for. When the repository is
// inaccessible the cause is classified from the health result (auth -> user,
// server unavailable -> system) even though the rotation call is skipped; when
// rotation is attempted and fails it is classified from the error; and nothing is
// recorded when the secret is not due, rotation succeeds, or the repository is in
// the hook-failure cooldown.
func TestProcessHooks_RotationOverdueCause(t *testing.T) {
	overdue := &provisioning.WebhookStatus{ID: 123, LastRotated: time.Now().Add(-31 * 24 * time.Hour).UnixMilli()}
	notDue := &provisioning.WebhookStatus{ID: 123, LastRotated: time.Now().Add(-1 * 24 * time.Hour).UnixMilli()}

	tests := []struct {
		name        string
		webhook     *provisioning.WebhookStatus
		testResults *provisioning.TestResults // nil => accessible
		cooldown    bool
		hookErr     error  // nil => rotation succeeds; assert.AnError => rotation fails
		wantCause   string // "" => nothing should be recorded
	}{
		{"user when inaccessible auth failure", overdue, &provisioning.TestResults{Code: http.StatusUnauthorized}, false, nil, reconcileCauseUser},
		{"system when inaccessible server down", overdue, &provisioning.TestResults{Code: http.StatusServiceUnavailable}, false, nil, reconcileCauseSystem},
		{"system when rotation attempt fails", overdue, nil, false, assert.AnError, reconcileCauseSystem},
		{"user when rotation attempt fails with auth error", overdue, nil, false, repository.ErrUnauthorized, reconcileCauseUser},
		{"nothing when not due", notDue, nil, false, nil, ""},
		{"nothing when rotation succeeds", overdue, nil, false, nil, ""},
		{"nothing during hook-failure cooldown", overdue, nil, true, nil, ""},
		{"user when remote webhook missing (404)", overdue, nil, false, repository.ErrFileNotFound, reconcileCauseUser},
	}

	metric := "grafana_provisioning_webhook_secret_rotation_overdue_total"
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg := prometheus.NewPedanticRegistry()
			obj := &provisioning.Repository{
				ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "default", Generation: 1},
				Spec: provisioning.RepositorySpec{
					Type:      provisioning.GitHubRepositoryType,
					Workflows: []provisioning.Workflow{provisioning.WriteWorkflow},
				},
				Status: provisioning.RepositoryStatus{ObservedGeneration: 1, Webhook: tt.webhook},
			}
			if tt.cooldown {
				// A recent hook failure puts the repository in the cooldown window.
				obj.Status.Health = provisioning.RepositoryHealthStatus{
					Healthy: false,
					Error:   provisioning.HealthFailureHook,
					Checked: time.Now().UnixMilli(),
				}
			}
			// hookErrSet lets a nil hookErr mean "webhook client succeeds" so rotation
			// can complete; the default zero value would otherwise fail every call.
			stub := &hookRepoStub{cfg: obj, hookErr: tt.hookErr, hookErrSet: true}

			rc := &RepositoryController{
				healthChecker:                 NewRepositoryHealthChecker(&capturePatcher{}, repository.NewTester(), nil),
				webhookMetrics:                registerWebhookSecretMetrics(reg),
				webhookSecretRotationInterval: 30 * 24 * time.Hour,
				logger:                        logging.DefaultLogger.With("logger", loggerName),
				tracer:                        tracing.InitializeTracerForTest(),
			}

			shouldRotate := rc.shouldRotateWebhookSecret(obj)
			accessible := isRepositoryAccessible(tt.testResults)
			_, err := callProcessHooks(rc, stub, obj, tt.testResults, accessible, shouldRotate)
			require.NoError(t, err)

			if tt.wantCause == "" {
				assert.Equal(t, 0.0, counterVecSum(t, reg, metric), "no overdue observation should be recorded")
				return
			}
			assert.Equal(t, 1.0, counterValueWithLabel(t, reg, metric, "cause", tt.wantCause))
			assert.Equal(t, 1.0, counterVecSum(t, reg, metric), "exactly one overdue observation should be recorded")
		})
	}
}

// TestProcessHooks_SkipsRedundantRotationAfterHookUpdate verifies that when a
// generation change makes runHooks update the webhook (which rotates the secret
// itself), an overdue standalone rotation is not performed a second time and no
// overdue observation is recorded.
func TestProcessHooks_SkipsRedundantRotationAfterHookUpdate(t *testing.T) {
	reg := prometheus.NewPedanticRegistry()
	obj := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "default", Generation: 2},
		Spec: provisioning.RepositorySpec{
			Type:      provisioning.GitHubRepositoryType,
			Workflows: []provisioning.Workflow{provisioning.WriteWorkflow},
		},
		Status: provisioning.RepositoryStatus{
			ObservedGeneration: 1, // generation change => runHooks runs the update
			Webhook:            &provisioning.WebhookStatus{ID: 123, LastRotated: time.Now().Add(-31 * 24 * time.Hour).UnixMilli()},
		},
	}
	stub := &hookRepoStub{cfg: obj, hookErrSet: true} // nil hookErr => webhook client succeeds

	rc := &RepositoryController{
		healthChecker:                 NewRepositoryHealthChecker(&capturePatcher{}, repository.NewTester(), nil),
		webhookMetrics:                registerWebhookSecretMetrics(reg),
		webhookSecretRotationInterval: 30 * 24 * time.Hour,
		logger:                        logging.DefaultLogger.With("logger", loggerName),
		tracer:                        tracing.InitializeTracerForTest(),
	}

	shouldRotate := rc.shouldRotateWebhookSecret(obj)
	_, err := callProcessHooks(rc, stub, obj, &provisioning.TestResults{Success: true}, true, shouldRotate)
	require.NoError(t, err)

	assert.Equal(t, int32(1), stub.onUpdateCalls.Load(), "the webhook must be edited exactly once (by runHooks), not rotated again")
	assert.Equal(t, 0.0, counterVecSum(t, reg, "grafana_provisioning_webhook_secret_rotation_overdue_total"),
		"a successful hook update already rotates the secret; no overdue observation should be recorded")
}

// TestProcessHooks_RecordsOverdueOnHookFailure verifies that when a hook
// create/update fails and blocks an overdue rotation, the overdue observation is
// still classified and recorded (here system) rather than being silently dropped
// on the error return path.
func TestProcessHooks_RecordsOverdueOnHookFailure(t *testing.T) {
	reg := prometheus.NewPedanticRegistry()
	obj := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "default", Generation: 2},
		Spec: provisioning.RepositorySpec{
			Type:      provisioning.GitHubRepositoryType,
			Workflows: []provisioning.Workflow{provisioning.WriteWorkflow},
		},
		Status: provisioning.RepositoryStatus{
			ObservedGeneration: 1, // generation change => runHooks runs and fails
			Webhook:            &provisioning.WebhookStatus{ID: 123, LastRotated: time.Now().Add(-31 * 24 * time.Hour).UnixMilli()},
		},
	}
	stub := &hookRepoStub{cfg: obj} // hookErrSet false => hookResult returns assert.AnError

	rc := &RepositoryController{
		healthChecker:                 NewRepositoryHealthChecker(&capturePatcher{}, repository.NewTester(), nil),
		webhookMetrics:                registerWebhookSecretMetrics(reg),
		webhookSecretRotationInterval: 30 * 24 * time.Hour,
		logger:                        logging.DefaultLogger.With("logger", loggerName),
		tracer:                        tracing.InitializeTracerForTest(),
	}

	shouldRotate := rc.shouldRotateWebhookSecret(obj)
	_, err := callProcessHooks(rc, stub, obj, &provisioning.TestResults{Success: true}, true, shouldRotate)
	require.Error(t, err)

	assert.Equal(t, 1.0,
		counterValueWithLabel(t, reg, "grafana_provisioning_webhook_secret_rotation_overdue_total", "cause", reconcileCauseSystem),
		"a hook failure blocking an overdue rotation must be recorded, not dropped")
}

// hookRepoStub implements repository.WebhookRepository so we can observe whether
// the reconcile path attempts to run the webhook lifecycle. It doubles as its own
// repository.WebhookClient, recording create/edit calls.
//
// hookErr controls what the webhook client returns — when nil the call is
// considered successful. The default zero-value preserves the historical
// behaviour of always failing with assert.AnError.
//
// testResults overrides what Test returns; when nil, Test reports success.
type hookRepoStub struct {
	cfg           *provisioning.Repository
	testCalls     atomic.Int32
	onUpdateCalls atomic.Int32
	onCreateCalls atomic.Int32
	onDeleteCalls atomic.Int32
	hookErr       error
	hookErrSet    bool
	testResults   *provisioning.TestResults
}

var _ repository.WebhookRepository = (*hookRepoStub)(nil)

func (s *hookRepoStub) Config() *provisioning.Repository { return s.cfg }

func (s *hookRepoStub) Test(ctx context.Context) (*provisioning.TestResults, error) {
	s.testCalls.Add(1)
	if s.testResults != nil {
		return s.testResults, nil
	}
	return &provisioning.TestResults{Success: true, Code: http.StatusOK}, nil
}

func (s *hookRepoStub) Slug() string { return "" }

func (s *hookRepoStub) VerifyRequest(*http.Request) (*repository.VerifiedWebhookRequest, error) {
	return nil, nil
}

func (s *hookRepoStub) ProcessRequest(context.Context, *repository.VerifiedWebhookRequest) (repository.WebhookEvent, error) {
	return repository.WebhookEvent{}, nil
}

func (s *hookRepoStub) WebhookClient() repository.WebhookClient { return s }
func (s *hookRepoStub) WebhookURL() string                      { return "http://example.com/webhook" }
func (s *hookRepoStub) SubscribedEvents() []string              { return []string{"push"} }

func (s *hookRepoStub) hookResult() error {
	if s.hookErrSet {
		return s.hookErr
	}
	return assert.AnError
}

func (s *hookRepoStub) CreateWebhook(_ context.Context, url string, events []string, secret string) (repository.WebhookConfig, error) {
	s.onCreateCalls.Add(1)
	if err := s.hookResult(); err != nil {
		return nil, err
	}
	return &stubWebhookConfig{id: "1", url: url, events: events, secret: secret}, nil
}

// stubWebhookConfig is a minimal repository.WebhookConfig for hookRepoStub's
// success path — real callers only need a non-nil value to call SetSecret etc. on.
type stubWebhookConfig struct {
	id, url, secret string
	events          []string
}

func (c *stubWebhookConfig) GetID() string             { return c.id }
func (c *stubWebhookConfig) GetURL() string            { return c.url }
func (c *stubWebhookConfig) GetEvents() []string       { return c.events }
func (c *stubWebhookConfig) GetSecret() string         { return c.secret }
func (c *stubWebhookConfig) SetURL(url string)         { c.url = url }
func (c *stubWebhookConfig) SetEvents(events []string) { c.events = events }
func (c *stubWebhookConfig) SetSecret(secret string)   { c.secret = secret }

func (s *hookRepoStub) GetWebhook(context.Context, repository.WebhookID) (repository.WebhookConfig, error) {
	if err := s.hookResult(); err != nil {
		return nil, err
	}
	return &stubWebhookConfig{id: "1"}, nil
}

func (s *hookRepoStub) EditWebhook(context.Context, repository.WebhookConfig) error {
	s.onUpdateCalls.Add(1)
	return s.hookResult()
}

func (s *hookRepoStub) DeleteWebhook(context.Context, repository.WebhookID) error {
	s.onDeleteCalls.Add(1)
	return s.hookResult()
}

// TestRepositoryController_process_HookFailureCooldownSuppressesRetry verifies
// that while the hook-failure cooldown is still active, the reconcile loop does
// not re-run hooks and does not overwrite the recorded HealthFailureHook with
// a fresh health refresh (which would otherwise re-arm the webhook creation
// path on the very next reconcile).
func TestRepositoryController_process_HookFailureCooldownSuppressesRetry(t *testing.T) {
	namespace := "default"
	repoName := "test-repo"

	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:       repoName,
			Namespace:  namespace,
			Generation: 1,
		},
		Spec: provisioning.RepositorySpec{
			Type:      provisioning.GitHubRepositoryType,
			Workflows: []provisioning.Workflow{provisioning.WriteWorkflow},
			Sync:      provisioning.SyncOptions{Enabled: false},
		},
		Status: provisioning.RepositoryStatus{
			ObservedGeneration: 1,
			Health: provisioning.RepositoryHealthStatus{
				Healthy: false,
				Error:   provisioning.HealthFailureHook,
				Checked: time.Now().UnixMilli(),
				Message: []string{"failed to create webhook"},
			},
		},
	}

	indexer := cache.NewIndexer(
		cache.MetaNamespaceKeyFunc,
		cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc},
	)
	require.NoError(t, indexer.Add(repo))
	repoLister := listers.NewRepositoryLister(indexer)

	patcher := &capturePatcher{}

	healthMetrics := NewMockHealthMetricsRecorder(t)
	healthMetrics.EXPECT().
		RecordHealthCheck(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Maybe()

	tester := repository.NewTester()
	healthChecker := NewRepositoryHealthChecker(patcher, tester, healthMetrics)

	stub := &hookRepoStub{cfg: repo}
	repoFactory := repository.NewMockFactory(t)
	repoFactory.On("Build", mock.Anything, mock.Anything).Return(stub, nil).Maybe()

	mockJobs := &mockJobsQueueStore{
		MockQueue: jobs.NewMockQueue(t),
		MockStore: jobs.NewMockStore(t),
	}

	repoGetter := informer.NewCachedRepositoryGetter(repoLister)
	rc := &RepositoryController{
		repos:         repoGetter,
		quotaGetter:   quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{}),
		quotaChecker:  NewRepositoryQuotaChecker(repoGetter),
		healthChecker: healthChecker,
		statusPatcher: patcher,
		repoFactory:   repoFactory,
		jobs:          mockJobs,
		logger:        logging.DefaultLogger.With("logger", loggerName),
		tracer:        tracing.InitializeTracerForTest(),
	}

	_, err := rc.process(namespace + "/" + repoName)
	require.NoError(t, err)

	assert.Equal(t, int32(0), stub.onUpdateCalls.Load(),
		"hooks must not be re-run while the hook failure cooldown is active")
	assert.Equal(t, int32(0), stub.onCreateCalls.Load(),
		"hooks must not be re-run while the hook failure cooldown is active")
	assert.Equal(t, int32(0), stub.testCalls.Load(),
		"health refresh must be skipped while the hook failure cooldown is active")

	_, healthPatched := patcher.findPatchOp("/status/health")
	assert.False(t, healthPatched,
		"existing HealthFailureHook status must not be overwritten during cooldown")
}

// TestRepositoryController_process_RotationSuppressedDuringCooldown verifies
// that an overdue webhook secret rotation does not retry EditWebhook while
// the hook-failure cooldown is active, even though a skipped health check
// during cooldown makes the repository read as "healthy" (no fresh test
// result to say otherwise).
func TestRepositoryController_process_RotationSuppressedDuringCooldown(t *testing.T) {
	namespace := "default"
	repoName := "test-repo"

	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:       repoName,
			Namespace:  namespace,
			Generation: 1,
		},
		Spec: provisioning.RepositorySpec{
			Type:      provisioning.GitHubRepositoryType,
			Workflows: []provisioning.Workflow{provisioning.WriteWorkflow},
			Sync:      provisioning.SyncOptions{Enabled: false},
		},
		Status: provisioning.RepositoryStatus{
			ObservedGeneration: 1,
			Health: provisioning.RepositoryHealthStatus{
				Healthy: false,
				Error:   provisioning.HealthFailureHook,
				Checked: time.Now().UnixMilli(),
				Message: []string{"failed to create webhook"},
			},
			Webhook: &provisioning.WebhookStatus{
				ID:          123,
				LastRotated: time.Now().Add(-31 * 24 * time.Hour).UnixMilli(),
			},
		},
	}

	indexer := cache.NewIndexer(
		cache.MetaNamespaceKeyFunc,
		cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc},
	)
	require.NoError(t, indexer.Add(repo))
	repoLister := listers.NewRepositoryLister(indexer)

	patcher := &capturePatcher{}

	healthMetrics := NewMockHealthMetricsRecorder(t)
	healthMetrics.EXPECT().
		RecordHealthCheck(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Maybe()

	tester := repository.NewTester()
	healthChecker := NewRepositoryHealthChecker(patcher, tester, healthMetrics)

	// hookErrSet+nil hookErr makes GetWebhook/EditWebhook succeed, so that if the
	// cooldown guard failed to suppress rotation, EditWebhook would actually be
	// reached and onUpdateCalls would be non-zero.
	stub := &hookRepoStub{cfg: repo, hookErrSet: true}
	repoFactory := repository.NewMockFactory(t)
	repoFactory.On("Build", mock.Anything, mock.Anything).Return(stub, nil).Maybe()

	mockJobs := &mockJobsQueueStore{
		MockQueue: jobs.NewMockQueue(t),
		MockStore: jobs.NewMockStore(t),
	}

	repoGetter := informer.NewCachedRepositoryGetter(repoLister)
	rc := &RepositoryController{
		repos:                         repoGetter,
		quotaGetter:                   quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{}),
		quotaChecker:                  NewRepositoryQuotaChecker(repoGetter),
		healthChecker:                 healthChecker,
		statusPatcher:                 patcher,
		repoFactory:                   repoFactory,
		jobs:                          mockJobs,
		logger:                        logging.DefaultLogger.With("logger", loggerName),
		tracer:                        tracing.InitializeTracerForTest(),
		webhookSecretRotationInterval: 30 * 24 * time.Hour,
	}

	_, err := rc.process(namespace + "/" + repoName)
	require.NoError(t, err)

	assert.Equal(t, int32(0), stub.onUpdateCalls.Load(),
		"an overdue rotation must not call EditWebhook while the hook failure cooldown is active")
}

// TestRepositoryController_process_RotationErrorRecordsMetric verifies that when
// an overdue rotation is actually attempted (repository accessible, no cooldown)
// and fails, it is counted on the overdue metric with cause=system. Without this,
// a genuine rotation malfunction is indistinguishable from a repository that is
// merely overdue because rotation can't run (cause=user, e.g. auth broken).
func TestRepositoryController_process_RotationErrorRecordsMetric(t *testing.T) {
	namespace := "default"
	repoName := "test-repo"

	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:       repoName,
			Namespace:  namespace,
			Generation: 1,
		},
		Spec: provisioning.RepositorySpec{
			Type:      provisioning.GitHubRepositoryType,
			Workflows: []provisioning.Workflow{provisioning.WriteWorkflow},
			Sync:      provisioning.SyncOptions{Enabled: false},
		},
		Status: provisioning.RepositoryStatus{
			// Generation matches ObservedGeneration and the webhook is present, so
			// there are no hook changes to run — only the overdue rotation fires.
			ObservedGeneration: 1,
			Webhook: &provisioning.WebhookStatus{
				ID:          123,
				LastRotated: time.Now().Add(-31 * 24 * time.Hour).UnixMilli(),
			},
		},
	}

	indexer := cache.NewIndexer(
		cache.MetaNamespaceKeyFunc,
		cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc},
	)
	require.NoError(t, indexer.Add(repo))
	repoLister := listers.NewRepositoryLister(indexer)

	patcher := &capturePatcher{}

	healthMetrics := NewMockHealthMetricsRecorder(t)
	healthMetrics.EXPECT().
		RecordHealthCheck(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Maybe()

	tester := repository.NewTester()
	healthChecker := NewRepositoryHealthChecker(patcher, tester, healthMetrics)

	// hookErrSet=false makes hookResult return assert.AnError (a generic, non-user
	// error), so the health Test still reports success (repository accessible) but
	// GetWebhook fails during rotation — classified as a system-caused failure.
	stub := &hookRepoStub{cfg: repo}
	repoFactory := repository.NewMockFactory(t)
	repoFactory.On("Build", mock.Anything, mock.Anything).Return(stub, nil).Maybe()

	mockJobs := &mockJobsQueueStore{
		MockQueue: jobs.NewMockQueue(t),
		MockStore: jobs.NewMockStore(t),
	}

	reg := prometheus.NewPedanticRegistry()
	webhookMetrics := registerWebhookSecretMetrics(reg)

	repoGetter := informer.NewCachedRepositoryGetter(repoLister)
	rc := &RepositoryController{
		repos:                         repoGetter,
		quotaGetter:                   quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{}),
		quotaChecker:                  NewRepositoryQuotaChecker(repoGetter),
		healthChecker:                 healthChecker,
		statusPatcher:                 patcher,
		repoFactory:                   repoFactory,
		jobs:                          mockJobs,
		logger:                        logging.DefaultLogger.With("logger", loggerName),
		tracer:                        tracing.InitializeTracerForTest(),
		webhookMetrics:                webhookMetrics,
		webhookSecretRotationInterval: 30 * 24 * time.Hour,
	}

	_, err := rc.process(namespace + "/" + repoName)
	require.NoError(t, err, "a failed rotation must not surface as a reconcile error")

	assert.Equal(t, 1.0,
		counterValueWithLabel(t, reg, "grafana_provisioning_webhook_secret_rotation_overdue_total", "cause", reconcileCauseSystem),
		"a failed rotation must increment the overdue counter with cause=system")
}

// TestRepositoryController_process_HookFailureUnauthorizedDoesNotReturnError
// verifies that a webhook call failing with repository.ErrUnauthorized is a
// user-facing state, not a controller error: process() must return nil (no
// Error-level log, no queue retry) even though the hook attempt failed, while
// still recording the failure on /status/health so it's visible to the user.
func TestRepositoryController_process_HookFailureUnauthorizedDoesNotReturnError(t *testing.T) {
	namespace := "default"
	repoName := "test-repo"

	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:       repoName,
			Namespace:  namespace,
			Generation: 1,
		},
		Spec: provisioning.RepositorySpec{
			Type:      provisioning.GitHubRepositoryType,
			Workflows: []provisioning.Workflow{provisioning.WriteWorkflow},
			Sync:      provisioning.SyncOptions{Enabled: false},
		},
		Status: provisioning.RepositoryStatus{
			ObservedGeneration: 0, // first sync -> webhookOnCreate runs
		},
	}

	stub := &hookRepoStub{
		cfg:        repo,
		hookErr:    repository.ErrUnauthorized,
		hookErrSet: true,
	}
	rc, patcher := newRecoveryController(t, repo, stub)

	assertRepositoryStatusFailurePreservesPendingQueueLag(t, rc, namespace+"/"+repoName)

	assert.Equal(t, int32(1), stub.onCreateCalls.Load(), "the hook attempt should still have run")

	healthOp, healthPatched := patcher.findPatchOp("/status/health")
	require.True(t, healthPatched, "the failure must still be recorded on /status/health")
	healthStatus, ok := healthOp["value"].(provisioning.RepositoryHealthStatus)
	require.True(t, ok, "expected /status/health value to be HealthStatus")
	assert.False(t, healthStatus.Healthy)
	assert.Equal(t, provisioning.HealthFailureHook, healthStatus.Error)
	require.Len(t, healthStatus.Message, 1)
	assert.Contains(t, healthStatus.Message[0], repository.ErrUnauthorized.Error())
}

// TestRepositoryController_process_HookFailureNonAuthErrorStillReturnsError
// a hook failure that is
// NOT repository.ErrUnauthorized must still surface as a controller error
// (Error-level log, eligible for retry), so only the specific user-fixable
// auth case is silenced.
func TestRepositoryController_process_HookFailureNonAuthErrorStillReturnsError(t *testing.T) {
	namespace := "default"
	repoName := "test-repo"

	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:       repoName,
			Namespace:  namespace,
			Generation: 1,
		},
		Spec: provisioning.RepositorySpec{
			Type:      provisioning.GitHubRepositoryType,
			Workflows: []provisioning.Workflow{provisioning.WriteWorkflow},
			Sync:      provisioning.SyncOptions{Enabled: false},
		},
		Status: provisioning.RepositoryStatus{
			ObservedGeneration: 0, // first sync -> webhookOnCreate runs
		},
	}

	stub := &hookRepoStub{cfg: repo} // hookErrSet is false -> hookResult() returns assert.AnError
	rc, patcher := newRecoveryController(t, repo, stub)

	_, err := rc.process(namespace + "/" + repoName)
	require.Error(t, err, "a non-auth hook failure must still surface as a controller error")
	assert.ErrorIs(t, err, assert.AnError)

	assert.Equal(t, int32(1), stub.onCreateCalls.Load(), "the hook attempt should still have run")

	healthOp, healthPatched := patcher.findPatchOp("/status/health")
	require.True(t, healthPatched, "the failure must still be recorded on /status/health")
	healthStatus, ok := healthOp["value"].(provisioning.RepositoryHealthStatus)
	require.True(t, ok, "expected /status/health value to be HealthStatus")
	assert.False(t, healthStatus.Healthy)
	assert.Equal(t, provisioning.HealthFailureHook, healthStatus.Error)
}

// newRecoveryController is a small helper that wires up the minimal set of
// dependencies required to drive RepositoryController.process for the
// HealthFailureHook recovery scenarios below.
func newRecoveryController(t *testing.T, repo *provisioning.Repository, stub *hookRepoStub) (*RepositoryController, *capturePatcher) {
	t.Helper()

	indexer := cache.NewIndexer(
		cache.MetaNamespaceKeyFunc,
		cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc},
	)
	require.NoError(t, indexer.Add(repo))
	repoLister := listers.NewRepositoryLister(indexer)

	patcher := &capturePatcher{}

	healthMetrics := NewMockHealthMetricsRecorder(t)
	healthMetrics.EXPECT().
		RecordHealthCheck(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Maybe()

	tester := repository.NewTester()
	healthChecker := NewRepositoryHealthChecker(patcher, tester, healthMetrics)

	repoFactory := repository.NewMockFactory(t)
	repoFactory.On("Build", mock.Anything, mock.Anything).Return(stub, nil).Maybe()

	mockJobs := &mockJobsQueueStore{
		MockQueue: jobs.NewMockQueue(t),
		MockStore: jobs.NewMockStore(t),
	}

	repoGetter := informer.NewCachedRepositoryGetter(repoLister)
	rc := &RepositoryController{
		repos:         repoGetter,
		quotaGetter:   quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{}),
		quotaChecker:  NewRepositoryQuotaChecker(repoGetter),
		healthChecker: healthChecker,
		statusPatcher: patcher,
		repoFactory:   repoFactory,
		jobs:          mockJobs,
		logger:        logging.DefaultLogger.With("logger", loggerName),
		tracer:        tracing.InitializeTracerForTest(),
	}
	return rc, patcher
}

// TestRepositoryController_process_UnhealthyRepositorySkipsHooks verifies that
// when the repository's own health check fails (e.g. GitHub returning 403
// because the token can no longer access the repo), the controller does not
// even attempt to create/update the webhook. The health check runs before
// hooks specifically so this doomed create/update call is never made.
func TestRepositoryController_process_UnhealthyRepositorySkipsHooks(t *testing.T) {
	namespace := "default"
	repoName := "test-repo"

	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:       repoName,
			Namespace:  namespace,
			Generation: 1,
		},
		Spec: provisioning.RepositorySpec{
			Type:      provisioning.GitHubRepositoryType,
			Workflows: []provisioning.Workflow{provisioning.WriteWorkflow},
			Sync:      provisioning.SyncOptions{Enabled: false},
		},
		Status: provisioning.RepositoryStatus{
			ObservedGeneration: 0, // first sync -> would otherwise run webhookOnCreate
		},
	}

	stub := &hookRepoStub{
		cfg: repo,
		testResults: &provisioning.TestResults{
			Success: false,
			Code:    http.StatusForbidden,
			Errors: []provisioning.ErrorDetails{
				{Detail: "403 Forbidden: authentication failed"},
			},
		},
	}
	rc, patcher := newRecoveryController(t, repo, stub)

	_, err := rc.process(namespace + "/" + repoName)
	require.NoError(t, err, "an unhealthy repository must not surface as a controller error")

	assert.Equal(t, int32(1), stub.testCalls.Load(), "the health check itself should still run")
	assert.Equal(t, int32(0), stub.onCreateCalls.Load(), "hooks must not run against an unhealthy repository")
	assert.Equal(t, int32(0), stub.onUpdateCalls.Load(), "hooks must not run against an unhealthy repository")

	healthOp, healthPatched := patcher.findPatchOp("/status/health")
	require.True(t, healthPatched, "the health check failure must be recorded on /status/health")
	healthStatus, ok := healthOp["value"].(provisioning.RepositoryHealthStatus)
	require.True(t, ok, "expected /status/health value to be HealthStatus")
	assert.False(t, healthStatus.Healthy)
	assert.Equal(t, provisioning.HealthFailureHealth, healthStatus.Error)

	_, obsPatched := patcher.findPatchOp("/status/observedGeneration")
	assert.False(t, obsPatched,
		"observedGeneration must not advance while hooks are suppressed for being unreachable — "+
			"otherwise a later healthy pass has no generation mismatch left to retry the missed hook work")
}

// TestRepositoryController_process_BranchProtectionFailureStillRunsHooks
// verifies that a Test() failure unrelated to reachability (e.g. GitHub branch
// protection blocking direct pushes, reported as a plain 400) does not suppress
// hooks the way a real connectivity/auth failure (401/403/503) does — the
// repository and its webhook API are still reachable, so operations like
// webhook cleanup must still be allowed to run.
func TestRepositoryController_process_BranchProtectionFailureStillRunsHooks(t *testing.T) {
	namespace := "default"
	repoName := "test-repo"

	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:       repoName,
			Namespace:  namespace,
			Generation: 1,
		},
		Spec: provisioning.RepositorySpec{
			Type:      provisioning.GitHubRepositoryType,
			Workflows: []provisioning.Workflow{provisioning.WriteWorkflow},
			Sync:      provisioning.SyncOptions{Enabled: false},
		},
		Status: provisioning.RepositoryStatus{
			ObservedGeneration: 0, // first sync -> would otherwise run webhookOnCreate
		},
	}

	stub := &hookRepoStub{
		cfg:        repo,
		hookErrSet: true, hookErr: nil, // webhook creation succeeds
		testResults: &provisioning.TestResults{
			Success: false,
			Code:    http.StatusBadRequest,
			Errors: []provisioning.ErrorDetails{
				{Detail: `branch "main" has protection rules that prevent direct pushes`},
			},
		},
	}
	rc, patcher := newRecoveryController(t, repo, stub)

	_, err := rc.process(namespace + "/" + repoName)
	require.NoError(t, err)

	assert.Equal(t, int32(1), stub.testCalls.Load(), "the health check itself should still run")
	assert.Equal(t, int32(1), stub.onCreateCalls.Load(),
		"a non-reachability Test() failure must not suppress hooks — the repo and webhook API remain reachable")

	healthOp, healthPatched := patcher.findPatchOp("/status/health")
	require.True(t, healthPatched, "the Test() failure must still be recorded on /status/health")
	healthStatus, ok := healthOp["value"].(provisioning.RepositoryHealthStatus)
	require.True(t, ok, "expected /status/health value to be HealthStatus")
	assert.False(t, healthStatus.Healthy, "status should still report unhealthy so the user sees the branch protection error")

	_, obsPatched := patcher.findPatchOp("/status/observedGeneration")
	assert.True(t, obsPatched, "observedGeneration must advance since hooks were not suppressed")
}

func TestRepositoryController_process_WritePermissionDeniedStillRunsHooks(t *testing.T) {
	namespace := "default"
	repoName := "test-repo"

	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:       repoName,
			Namespace:  namespace,
			Generation: 1,
		},
		Spec: provisioning.RepositorySpec{
			Type:      provisioning.GitHubRepositoryType,
			Workflows: []provisioning.Workflow{provisioning.WriteWorkflow},
			Sync:      provisioning.SyncOptions{Enabled: false},
		},
		Status: provisioning.RepositoryStatus{
			ObservedGeneration: 0, // first sync -> would otherwise run webhookOnCreate
		},
	}

	stub := &hookRepoStub{
		cfg:        repo,
		hookErrSet: true, hookErr: nil, // webhook creation succeeds
		// Mirrors gitRepository.Test's CanWrite(false, nil) path exactly:
		// apps/provisioning/pkg/repository/git/repository.go's "write permission denied" branch.
		// Auth, repo-exists, and branch-read all succeeded there, so the repo (and its
		// webhook API) is reachable even though the write workflow itself is blocked.
		testResults: &provisioning.TestResults{
			Success: false,
			Code:    http.StatusForbidden,
			Errors: []provisioning.ErrorDetails{
				{Detail: repository.WritePermissionDeniedDetail},
			},
		},
	}
	rc, patcher := newRecoveryController(t, repo, stub)

	_, err := rc.process(namespace + "/" + repoName)
	require.NoError(t, err)

	assert.Equal(t, int32(1), stub.testCalls.Load(), "the health check itself should still run")
	assert.Equal(t, int32(1), stub.onCreateCalls.Load(),
		"a write-permission-denied Test() failure must not suppress hooks — the repo and webhook API remain reachable")

	healthOp, healthPatched := patcher.findPatchOp("/status/health")
	require.True(t, healthPatched, "the Test() failure must still be recorded on /status/health")
	healthStatus, ok := healthOp["value"].(provisioning.RepositoryHealthStatus)
	require.True(t, ok, "expected /status/health value to be HealthStatus")
	assert.False(t, healthStatus.Healthy, "status should still report unhealthy so the user sees the write-permission error")

	_, obsPatched := patcher.findPatchOp("/status/observedGeneration")
	assert.True(t, obsPatched, "observedGeneration must advance since hooks were not suppressed")
}

func TestRepositoryController_process_UnauthorizedTestResultSuppressesHooks(t *testing.T) {
	namespace := "default"
	repoName := "test-repo"

	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:       repoName,
			Namespace:  namespace,
			Generation: 1,
		},
		Spec: provisioning.RepositorySpec{
			Type:      provisioning.GitHubRepositoryType,
			Workflows: []provisioning.Workflow{provisioning.WriteWorkflow},
			Sync:      provisioning.SyncOptions{Enabled: false},
		},
		Status: provisioning.RepositoryStatus{
			ObservedGeneration: 0, // first sync -> would otherwise run webhookOnCreate
		},
	}

	stub := &hookRepoStub{
		cfg:        repo,
		hookErrSet: true, hookErr: nil,
		// Mirrors what gitRepository.Test returns when the Git server answers 401.
		testResults: &provisioning.TestResults{
			Success: false,
			Code:    http.StatusUnauthorized,
			Errors: []provisioning.ErrorDetails{
				{Detail: "authentication failed: the Git server returned HTTP 401 Unauthorized"},
			},
		},
	}
	rc, patcher := newRecoveryController(t, repo, stub)

	_, err := rc.process(namespace + "/" + repoName)
	require.NoError(t, err)

	assert.Equal(t, int32(1), stub.testCalls.Load(), "the health check itself should still run")
	assert.Equal(t, int32(0), stub.onCreateCalls.Load(),
		"an unauthorized repository is not reachable -- hooks must not attempt to hit its webhook API")

	healthOp, healthPatched := patcher.findPatchOp("/status/health")
	require.True(t, healthPatched, "the Test() failure must still be recorded on /status/health")
	healthStatus, ok := healthOp["value"].(provisioning.RepositoryHealthStatus)
	require.True(t, ok, "expected /status/health value to be HealthStatus")
	assert.False(t, healthStatus.Healthy, "status should report unhealthy")

	_, obsPatched := patcher.findPatchOp("/status/observedGeneration")
	assert.False(t, obsPatched, "observedGeneration must not advance while hooks are suppressed as unreachable")
}

// blockedOverQuotaRepo returns a repository fully converged on "blocked, over quota":
// every field a reconcile would compute already matches what is stored, so a
// steady-state pass has nothing to write.
func blockedOverQuotaRepo(namespace, name string, checked time.Time, syncEnabled bool) *provisioning.Repository {
	quotaMsg := "namespace quota exceeded: 2/1 repositories"
	condition := func(t, reason string) metav1.Condition {
		return metav1.Condition{
			Type:               t,
			Status:             metav1.ConditionFalse,
			Reason:             reason,
			Message:            quotaMsg,
			ObservedGeneration: 1,
			LastTransitionTime: metav1.Now(),
		}
	}

	return &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Generation: 1},
		Spec: provisioning.RepositorySpec{
			Type: provisioning.GitHubRepositoryType,
			Sync: provisioning.SyncOptions{Enabled: syncEnabled, IntervalSeconds: 60},
		},
		Status: provisioning.RepositoryStatus{
			ObservedGeneration: 1,
			Quota:              provisioning.QuotaStatus{MaxRepositories: 1},
			Health: provisioning.RepositoryHealthStatus{
				Healthy: false,
				Error:   provisioning.HealthFailureHealth,
				Checked: checked.UnixMilli(),
				Message: []string{quotaMsg},
			},
			Sync: provisioning.SyncStatus{
				State: provisioning.JobStateError,
				// A blocked repository never completes a sync, so this stays put while
				// the interval elapses: the sync goes permanently overdue.
				Finished: time.Now().Add(-time.Hour).UnixMilli(),
				Message:  []string{"Repository is unhealthy"},
			},
			Conditions: []metav1.Condition{
				condition(provisioning.ConditionTypeNamespaceQuota, provisioning.ReasonQuotaExceeded),
				condition(provisioning.ConditionTypeReady, provisioning.ReasonQuotaExceeded),
			},
		},
	}
}

// newQuotaController wires a controller whose namespace holds the given repositories
// against a limit of maxRepositories.
func newQuotaController(t *testing.T, maxRepositories int64, repos ...*provisioning.Repository) (*RepositoryController, *capturePatcher, *hookRepoStub, *repository.MockFactory) {
	t.Helper()

	indexer := cache.NewIndexer(
		cache.MetaNamespaceKeyFunc,
		cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc},
	)
	for _, r := range repos {
		require.NoError(t, indexer.Add(r))
	}

	patcher := &capturePatcher{}
	healthMetrics := NewMockHealthMetricsRecorder(t)
	healthMetrics.EXPECT().RecordHealthCheck(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Maybe()

	stub := &hookRepoStub{cfg: repos[0], hookErrSet: true, hookErr: nil}
	repoFactory := repository.NewMockFactory(t)
	repoFactory.On("Build", mock.Anything, mock.Anything).Return(stub, nil).Maybe()

	repoGetter := informer.NewCachedRepositoryGetter(listers.NewRepositoryLister(indexer))
	rc := &RepositoryController{
		repos:         repoGetter,
		quotaGetter:   quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{MaxRepositories: maxRepositories}),
		quotaChecker:  NewRepositoryQuotaChecker(repoGetter),
		healthChecker: NewRepositoryHealthChecker(patcher, repository.NewTester(), healthMetrics),
		statusPatcher: patcher,
		repoFactory:   repoFactory,
		jobs: &mockJobsQueueStore{
			MockQueue: jobs.NewMockQueue(t),
			MockStore: jobs.NewMockStore(t),
		},
		logger: logging.DefaultLogger.With("logger", loggerName),
		tracer: tracing.InitializeTracerForTest(),
	}

	return rc, patcher, stub, repoFactory
}

// Blocked and still over quota is a steady state, not a change, so it must not trigger
// a reconcile. It used to, matching on every requeue -- and because a reconcile patches
// its own status and the informer turns that into another requeue, the controller fed
// itself at ~0.9/s, calling the git provider each pass until the customer's API quota
// was exhausted. A health check that is genuinely due must still run.
func TestRepositoryController_process_BlockedOverQuotaSteadyStateIsNotATrigger(t *testing.T) {
	namespace, repoName := "default", "test-repo"

	tests := []struct {
		name              string
		checked           time.Time
		syncEnabled       bool
		expectedTestCalls int32
		// No status write means no informer update, so no self-requeue.
		expectNoStatusWrite bool
	}{
		{
			name:                "steady state does not reconcile",
			checked:             time.Now(),
			expectedTestCalls:   0,
			expectNoStatusWrite: true,
		},
		{
			// shouldResync stays true for good once blocked, so without the quota
			// condition on that case the resync trigger fires on every requeue.
			name:                "steady state with an overdue sync does not reconcile",
			checked:             time.Now(),
			syncEnabled:         true,
			expectedTestCalls:   0,
			expectNoStatusWrite: true,
		},
		{
			// Guards against a fix that just stops health-checking blocked repositories.
			name:              "stale health is still checked",
			checked:           time.Now().Add(-2 * time.Minute),
			expectedTestCalls: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := blockedOverQuotaRepo(namespace, repoName, tt.checked, tt.syncEnabled)
			// A second repository keeps the namespace over its limit of 1.
			other := blockedOverQuotaRepo(namespace, "other-repo", tt.checked, tt.syncEnabled)
			rc, patcher, stub, repoFactory := newQuotaController(t, 1, repo, other)

			_, err := rc.process(namespace + "/" + repoName)
			require.NoError(t, err)

			assert.Equal(t, tt.expectedTestCalls, stub.testCalls.Load(),
				"a steady-state requeue must not spend the customer's provider API rate limit")

			if tt.expectNoStatusWrite {
				assert.Empty(t, patcher.ops, "a status write requeues the repository, restarting the loop")
				// Stop at the switch rather than build the repository, which decrypts the token.
				repoFactory.AssertNotCalled(t, "Build", mock.Anything, mock.Anything)
			}

			// The user must still be told why their repository is not syncing.
			assert.True(t, isQuotaExceeded(repo.Status.Conditions))
		})
	}
}

// A replica whose store missed a repository must not unblock on its cached count.
func TestRepositoryController_process_BlockedRepositoryStaysBlockedWhenTheCacheLags(t *testing.T) {
	namespace, repoName := "default", "test-repo"

	repo := blockedOverQuotaRepo(namespace, repoName, time.Now(), false)
	addedElsewhere := blockedOverQuotaRepo(namespace, "added-elsewhere", time.Now(), false)
	rc, patcher, stub, _ := newQuotaController(t, 1, repo)

	getter := informer.NewClientRepositoryGetter(fake.NewClientset(repo, addedElsewhere).ProvisioningV0alpha1(), usinformer.NewStore())
	rc.repos = getter
	rc.quotaChecker = NewRepositoryQuotaChecker(getter)

	_, err := rc.process(namespace + "/" + repoName)
	require.NoError(t, err)

	assert.Empty(t, patcher.ops, "the block must not be released on a count the API contradicts")
	assert.Zero(t, stub.testCalls.Load(), "a steady-state blocked repository is not reconciled")
	assert.True(t, isQuotaExceeded(repo.Status.Conditions))
}

// The confirmation LIST runs only when unblocking.
func TestRepositoryController_process_ConfirmsOnlyToReleaseABlock(t *testing.T) {
	namespace, repoName := "default", "test-repo"

	repo := blockedOverQuotaRepo(namespace, repoName, time.Now(), false)
	other := blockedOverQuotaRepo(namespace, "other-repo", time.Now(), false)
	rc, patcher, _, _ := newQuotaController(t, 1, repo)

	store := usinformer.NewStore()
	store.Update(t.Context(), &metav1.PartialObjectMetadata{ObjectMeta: other.ObjectMeta})
	clientset := fake.NewClientset(repo, other)
	getter := informer.NewClientRepositoryGetter(clientset.ProvisioningV0alpha1(), store)
	rc.repos = getter
	rc.quotaChecker = NewRepositoryQuotaChecker(getter)

	_, err := rc.process(namespace + "/" + repoName)
	require.NoError(t, err)

	for _, action := range clientset.Actions() {
		assert.NotEqual(t, "list", action.GetVerb(), "the cached count already holds the block")
	}
	assert.Empty(t, patcher.ops, "still over quota, so the block stays as it is")
}

// Dropping the steady-state trigger must not strand a blocked repository. Quota is
// resolved before the trigger switch on every reconcile, and the informer re-lists
// every repository on the resync interval, so the next resync after the namespace
// comes back within quota re-checks health and clears the block.
func TestRepositoryController_process_BlockedRepositoryRecoversOnResync(t *testing.T) {
	namespace, repoName := "default", "test-repo"

	// Still carrying the QuotaExceeded condition, but now the only repository in the
	// namespace against a limit of 1 -- i.e. back within quota.
	repo := blockedOverQuotaRepo(namespace, repoName, time.Now(), false)
	rc, patcher, stub, _ := newQuotaController(t, 1, repo)

	_, err := rc.process(namespace + "/" + repoName)
	require.NoError(t, err)

	assert.Equal(t, int32(1), stub.testCalls.Load(),
		"health must be re-checked so the repository can be reported healthy again")

	quotaOp, quotaPatched := patcher.findPatchOp("/status/conditions/0")
	require.True(t, quotaPatched, "the quota condition must be re-evaluated and cleared")
	quotaCondition, ok := quotaOp["value"].(metav1.Condition)
	require.True(t, ok)
	assert.Equal(t, metav1.ConditionTrue, quotaCondition.Status)
	assert.NotEqual(t, provisioning.ReasonQuotaExceeded, quotaCondition.Reason)
	assert.False(t, isQuotaExceeded([]metav1.Condition{quotaCondition}), "repository must be unblocked")

	healthOp, healthPatched := patcher.findPatchOp("/status/health")
	require.True(t, healthPatched, "health must be rewritten once the quota override no longer applies")
	healthStatus, ok := healthOp["value"].(provisioning.RepositoryHealthStatus)
	require.True(t, ok)
	assert.True(t, healthStatus.Healthy)
}

// TestRepositoryController_process_QuotaBlockedButReachableStillRunsHooks
// verifies that being over the namespace quota does not suppress webhook
// hooks: quota and reachability are different concerns, and processHooks must
// be gated on whether the repository itself is actually reachable, not on the
// quota-driven health override (which exists only to report status).
func TestRepositoryController_process_QuotaBlockedButReachableStillRunsHooks(t *testing.T) {
	namespace := "default"
	repoName := "test-repo"

	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:       repoName,
			Namespace:  namespace,
			Generation: 1,
		},
		Spec: provisioning.RepositorySpec{
			Type:      provisioning.GitHubRepositoryType,
			Workflows: []provisioning.Workflow{provisioning.WriteWorkflow},
			Sync:      provisioning.SyncOptions{Enabled: false},
		},
		Status: provisioning.RepositoryStatus{
			ObservedGeneration: 0, // first sync -> would otherwise run webhookOnCreate
		},
	}
	// A second repo in the same namespace keeps the namespace over quota.
	otherRepo := repo.DeepCopy()
	otherRepo.Name = "other-repo"

	indexer := cache.NewIndexer(
		cache.MetaNamespaceKeyFunc,
		cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc},
	)
	require.NoError(t, indexer.Add(repo))
	require.NoError(t, indexer.Add(otherRepo))
	repoLister := listers.NewRepositoryLister(indexer)

	patcher := &capturePatcher{}
	healthMetrics := NewMockHealthMetricsRecorder(t)
	healthMetrics.EXPECT().RecordHealthCheck(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Maybe()
	tester := repository.NewTester()
	healthChecker := NewRepositoryHealthChecker(patcher, tester, healthMetrics)

	stub := &hookRepoStub{cfg: repo, hookErrSet: true, hookErr: nil} // webhook creation succeeds
	repoFactory := repository.NewMockFactory(t)
	repoFactory.On("Build", mock.Anything, mock.Anything).Return(stub, nil).Maybe()

	mockJobs := &mockJobsQueueStore{
		MockQueue: jobs.NewMockQueue(t),
		MockStore: jobs.NewMockStore(t),
	}

	repoGetter := informer.NewCachedRepositoryGetter(repoLister)
	rc := &RepositoryController{
		repos: repoGetter,
		// maxRepositories=1 with 2 repos in the namespace -> isOverQuota is true.
		quotaGetter:   quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{MaxRepositories: 1}),
		quotaChecker:  NewRepositoryQuotaChecker(repoGetter),
		healthChecker: healthChecker,
		statusPatcher: patcher,
		repoFactory:   repoFactory,
		jobs:          mockJobs,
		logger:        logging.DefaultLogger.With("logger", loggerName),
		tracer:        tracing.InitializeTracerForTest(),
	}

	_, err := rc.process(namespace + "/" + repoName)
	require.NoError(t, err)

	assert.Equal(t, int32(1), stub.onCreateCalls.Load(),
		"webhook creation must still be attempted for a reachable repo even when over quota")

	healthOp, healthPatched := patcher.findPatchOp("/status/health")
	require.True(t, healthPatched, "the quota block must still be reported on /status/health")
	healthStatus, ok := healthOp["value"].(provisioning.RepositoryHealthStatus)
	require.True(t, ok, "expected /status/health value to be HealthStatus")
	assert.False(t, healthStatus.Healthy, "status should report unhealthy due to quota")
	assert.Equal(t, provisioning.HealthFailureHealth, healthStatus.Error)
}

// TestRepositoryController_process_UnhealthyCleanupSkipDoesNotAdvanceObservedGeneration
// verifies that when workflows are removed (requiring webhook cleanup) while
// the repository happens to be unreachable, cleanup is skipped as designed
// (deleteWebhook could 404/401 against an unreachable repo) but
// observedGeneration is not advanced either — so once the repository becomes
// reachable again, the same generation mismatch retries the cleanup instead of
// leaving the stale webhook (local status and remote) behind forever.
func TestRepositoryController_process_UnhealthyCleanupSkipDoesNotAdvanceObservedGeneration(t *testing.T) {
	namespace := "default"
	repoName := "test-repo"

	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:       repoName,
			Namespace:  namespace,
			Generation: 2,
		},
		Spec: provisioning.RepositorySpec{
			Type: provisioning.GitHubRepositoryType,
			// Workflows removed -> webhook cleanup is now due.
			Workflows: nil,
			Sync:      provisioning.SyncOptions{Enabled: false},
		},
		Status: provisioning.RepositoryStatus{
			ObservedGeneration: 1,
			Webhook:            &provisioning.WebhookStatus{ID: 42},
		},
	}

	stub := &hookRepoStub{
		cfg: repo,
		testResults: &provisioning.TestResults{
			Success: false,
			Code:    http.StatusForbidden,
			Errors:  []provisioning.ErrorDetails{{Detail: "403 Forbidden: authentication failed"}},
		},
	}
	rc, patcher := newRecoveryController(t, repo, stub)

	_, err := rc.process(namespace + "/" + repoName)
	require.NoError(t, err, "an unhealthy repository must not surface as a controller error")

	assert.Equal(t, int32(0), stub.onDeleteCalls.Load(),
		"webhook cleanup must not run against an unreachable repository")

	_, obsPatched := patcher.findPatchOp("/status/observedGeneration")
	assert.False(t, obsPatched,
		"observedGeneration must not advance while cleanup is suppressed for being unreachable — "+
			"otherwise the stale webhook is never cleaned up once the repository becomes reachable again")
}

// TestRepositoryController_process_HookFailureRecoveryAfterWorkflowsRemoved
// verifies that updating the spec to remove the workflows that required a
// webhook bypasses the hook-failure cooldown so the repository can recover
// instead of getting stuck unhealthy indefinitely.
//
// Scenario: the repository previously failed webhook setup and is in the
// HealthFailureHook cooldown. The user edits the spec to remove all workflows
// (incrementing Generation). Without the requiresWebhook gate the cooldown
// would suppress the health refresh AND ShouldCheckHealth would permanently
// skip future checks because Health.Error stays HealthFailureHook even after
// observedGeneration catches up with Generation.
func TestRepositoryController_process_HookFailureRecoveryAfterWorkflowsRemoved(t *testing.T) {
	namespace := "default"
	repoName := "test-repo"

	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:       repoName,
			Namespace:  namespace,
			Generation: 2,
		},
		Spec: provisioning.RepositorySpec{
			Type: provisioning.GitHubRepositoryType,
			// User just removed write workflows — no webhook is required anymore.
			Workflows: nil,
			Sync:      provisioning.SyncOptions{Enabled: false},
		},
		Status: provisioning.RepositoryStatus{
			ObservedGeneration: 1,
			Health: provisioning.RepositoryHealthStatus{
				Healthy: false,
				Error:   provisioning.HealthFailureHook,
				// Recent failure — cooldown is still active.
				Checked: time.Now().UnixMilli(),
				Message: []string{"failed to create webhook"},
			},
		},
	}

	stub := &hookRepoStub{
		cfg:        repo,
		hookErr:    nil,
		hookErrSet: true,
	}
	rc, patcher := newRecoveryController(t, repo, stub)

	repoType, err := rc.process(namespace + "/" + repoName)

	require.NoError(t, err)
	assert.Equal(t, string(provisioning.GitHubRepositoryType), repoType,
		"process must return the repository type so the controller can attribute failure/retry log lines")
	assert.Equal(t, int32(1), stub.testCalls.Load(),
		"health refresh must run after workflows are removed even during the previous cooldown")

	healthOp, healthPatched := patcher.findPatchOp("/status/health")
	require.True(t, healthPatched,
		"expected /status/health to be patched once the spec no longer requires a webhook")
	healthStatus, ok := healthOp["value"].(provisioning.RepositoryHealthStatus)
	require.True(t, ok, "expected /status/health value to be HealthStatus")
	assert.True(t, healthStatus.Healthy,
		"repository must recover to healthy now that the hook-failure cooldown no longer applies")
	assert.Empty(t, healthStatus.Error,
		"recovered health status must clear HealthFailureHook")

	obsOp, obsPatched := patcher.findPatchOp("/status/observedGeneration")
	require.True(t, obsPatched, "expected observedGeneration to advance with the spec change")
	assert.EqualValues(t, repo.Generation, obsOp["value"])
}

// applyCapturedPatches mutates repo.Status in place per the captured JSON
// Patch ops, mimicking what a real apiserver round-trip would persist so a
// second rc.process() call observes the first call's writes instead of the
// same stale object. Fails the test on any path it doesn't know how to
// apply, so a future patch source can't silently go unverified here.
func applyCapturedPatches(t *testing.T, repo *provisioning.Repository, ops []map[string]interface{}) {
	t.Helper()
	for _, op := range ops {
		path, _ := op["path"].(string)
		switch {
		case path == "/status/health":
			repo.Status.Health = op["value"].(provisioning.RepositoryHealthStatus)
		case path == "/status/fieldErrors":
			repo.Status.FieldErrors = op["value"].([]provisioning.ErrorDetails)
		case path == "/status/observedGeneration":
			repo.Status.ObservedGeneration = op["value"].(int64)
		case path == "/status/quota":
			repo.Status.Quota = op["value"].(provisioning.QuotaStatus)
		case path == "/status/conditions":
			repo.Status.Conditions = op["value"].([]metav1.Condition)
		case path == "/status/conditions/-":
			repo.Status.Conditions = append(repo.Status.Conditions, op["value"].(metav1.Condition))
		case strings.HasPrefix(path, "/status/conditions/"):
			idx, err := strconv.Atoi(strings.TrimPrefix(path, "/status/conditions/"))
			require.NoError(t, err, "unexpected conditions patch path %q", path)
			repo.Status.Conditions[idx] = op["value"].(metav1.Condition)
		case path == "/status/sync/state":
			repo.Status.Sync.State = op["value"].(provisioning.JobState)
		case path == "/status/sync/started":
			repo.Status.Sync.Started = op["value"].(int64)
		case path == "/status/sync/message":
			repo.Status.Sync.Message = op["value"].([]string)
		default:
			t.Fatalf("applyCapturedPatches: unhandled patch path %q -- add a case so this test stays accurate", path)
		}
	}
}

// TestRepositoryController_process_UnreachableRepoDoesNotRewriteUnchangedStatus
// If repo is unreachable, we should write the status once but when it remains unreachable, we should not immediately re-enqueue and let the reconciler re-check based on the resync interval.
//
// The first pass legitimately writes status (a repo transitioning to unhealthy
// SHOULD record that). The real assertion is pass two: with the first pass's
// writes folded back into repo.Status (simulating what the apiserver would
// persist), a second reconcile of the exact same failure must produce zero
// patch ops at all -- not just an unchanged /status/health or /status/fieldErrors,
// but nothing from conditions or sync status either.
func TestRepositoryController_process_UnreachableRepoDoesNotRewriteUnchangedStatus(t *testing.T) {
	namespace := "default"
	repoName := "test-repo"

	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:       repoName,
			Namespace:  namespace,
			Generation: 2,
		},
		Spec: provisioning.RepositorySpec{
			Type:      provisioning.GitHubRepositoryType,
			Workflows: []provisioning.Workflow{provisioning.WriteWorkflow},
			Sync:      provisioning.SyncOptions{Enabled: false},
		},
		Status: provisioning.RepositoryStatus{
			// Stuck stale: hooks were suppressed on a previous pass because the
			// repo was unreachable, so observedGeneration never advanced.
			ObservedGeneration: 1,
		},
	}

	stub := &hookRepoStub{
		cfg:        repo,
		hookErrSet: true,
		testResults: &provisioning.TestResults{
			Success: false,
			Code:    http.StatusUnauthorized,
			Errors:  []provisioning.ErrorDetails{{Detail: "authentication failed: the Git server returned HTTP 401 Unauthorized"}},
		},
	}
	rc, patcher := newRecoveryController(t, repo, stub)

	// Pass 1: the repo is unreachable for the first time and status is updated.
	_, err := rc.process(namespace + "/" + repoName)
	require.NoError(t, err)
	require.NotEmpty(t, patcher.ops, "the first transition to unhealthy should record status")
	applyCapturedPatches(t, repo, patcher.ops)
	patcher.ops = nil

	// Pass 2: same repo, same failure, nothing has changed since pass 1.
	_, err = rc.process(namespace + "/" + repoName)
	require.NoError(t, err)
	assert.Equal(t, int32(2), stub.testCalls.Load(),
		"Test() must still run on pass 2 -- reachability can't be safely inferred from stale status")
	assert.Equal(t, int32(0), stub.onCreateCalls.Load(),
		"hooks must stay suppressed on both passes since the fresh result is still unreachable")
	assert.Empty(t, patcher.ops,
		"a second pass over the same unresolved failure must produce zero patch ops -- any op here would bump "+
			"resourceVersion and re-trigger the informer's UpdateFunc, recreating the hot loop")
}

// TestRepositoryController_process_HookFailureRecoveryAfterCooldownExpires
// verifies that ShouldCheckHealth no longer permanently skips health checks
// for HealthFailureHook once the cooldown window has elapsed. Without the fix,
// Status.Health.Error == HealthFailureHook would short-circuit ShouldCheckHealth
// forever, leaving the repository stuck unhealthy after a transient webhook
// outage even when the underlying connection has recovered.
func TestRepositoryController_process_HookFailureRecoveryAfterCooldownExpires(t *testing.T) {
	namespace := "default"
	repoName := "test-repo"

	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:       repoName,
			Namespace:  namespace,
			Generation: 1,
		},
		Spec: provisioning.RepositorySpec{
			Type: provisioning.GitHubRepositoryType,
			// Webhook is still required by the spec — the recovery here is purely
			// driven by the cooldown window expiring rather than by a spec edit.
			Workflows: []provisioning.Workflow{provisioning.WriteWorkflow},
			Sync:      provisioning.SyncOptions{Enabled: false},
		},
		Status: provisioning.RepositoryStatus{
			ObservedGeneration: 1,
			Webhook: &provisioning.WebhookStatus{
				ID: 42, // Webhook already exists — webhookMissing is false.
			},
			Health: provisioning.RepositoryHealthStatus{
				Healthy: false,
				Error:   provisioning.HealthFailureHook,
				// Older than recentUnhealthyDuration (1 minute) so the cooldown
				// is no longer active.
				Checked: time.Now().Add(-2 * time.Minute).UnixMilli(),
				Message: []string{"failed to create webhook"},
			},
		},
	}

	stub := &hookRepoStub{cfg: repo}
	rc, patcher := newRecoveryController(t, repo, stub)

	_, err := rc.process(namespace + "/" + repoName)

	require.NoError(t, err)
	assert.Equal(t, int32(0), stub.onCreateCalls.Load(),
		"hooks must not run when the spec is observed and the webhook already exists")
	assert.Equal(t, int32(0), stub.onUpdateCalls.Load(),
		"hooks must not run when the spec is observed and the webhook already exists")
	assert.Equal(t, int32(1), stub.testCalls.Load(),
		"health refresh must run once the hook-failure cooldown window has elapsed")

	healthOp, healthPatched := patcher.findPatchOp("/status/health")
	require.True(t, healthPatched,
		"expected /status/health to be patched once the cooldown expires")
	healthStatus, ok := healthOp["value"].(provisioning.RepositoryHealthStatus)
	require.True(t, ok, "expected /status/health value to be HealthStatus")
	assert.True(t, healthStatus.Healthy,
		"repository must recover after the hook-failure cooldown elapses")
	assert.Empty(t, healthStatus.Error,
		"recovered health status must clear HealthFailureHook")
}

// TestRepositoryController_process_FailedFlushDoesNotDuplicatePatches guards: the
// explicit applyPatches() call near the end of process() must clear
// patchOperations before issuing the patch, not after it succeeds. Otherwise
// a failed flush leaves the same ops in place for the deferred applyPatches()
// call to replay -- statusPatcher already retries internally, so a second
// attempt only repeats non-idempotent ops like "add /status/conditions/-",
// duplicating the entry. The mock's Once() expectation fails the test if
// Patch is called more than once.
func TestRepositoryController_process_FailedFlushDoesNotDuplicatePatches(t *testing.T) {
	namespace := "default"
	repoName := "test-repo"

	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name:       repoName,
			Namespace:  namespace,
			Generation: 1,
		},
		Spec: provisioning.RepositorySpec{
			Type: provisioning.GitHubRepositoryType,
			Sync: provisioning.SyncOptions{Enabled: false},
		},
		Status: provisioning.RepositoryStatus{
			ObservedGeneration: 0,
			// A pre-existing, unrelated condition so BuildConditionPatchOpsFromExisting
			// takes the per-condition "add /status/conditions/-" path for the new Ready
			// condition, instead of the whole-array replace it uses when Conditions is
			// still empty -- "add" is exactly the non-idempotent op a replay would duplicate.
			Conditions: []metav1.Condition{
				{
					Type:               "PlaceholderExisting",
					Status:             metav1.ConditionTrue,
					Reason:             "Placeholder",
					ObservedGeneration: 0,
				},
			},
		},
	}

	indexer := cache.NewIndexer(
		cache.MetaNamespaceKeyFunc,
		cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc},
	)
	require.NoError(t, indexer.Add(repo))
	repoLister := listers.NewRepositoryLister(indexer)

	// This repo fixture deterministically produces 5 patch ops (quota, health,
	// observedGeneration, two condition adds) on the one and only expected
	// call; fieldErrors is not patched since both sides are already empty.
	statusPatcher := mocks.NewStatusPatcher(t)
	statusPatcher.
		On(
			"Patch",
			mock.Anything, mock.AnythingOfType("*v0alpha1.Repository"),
			mock.AnythingOfType("map[string]interface {}"),
			mock.AnythingOfType("map[string]interface {}"),
			mock.AnythingOfType("map[string]interface {}"),
			mock.AnythingOfType("map[string]interface {}"),
			mock.AnythingOfType("map[string]interface {}")).
		Once().
		Return(assert.AnError)

	healthMetrics := NewMockHealthMetricsRecorder(t)
	healthMetrics.EXPECT().
		RecordHealthCheck(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Maybe()

	tester := repository.NewTester()
	healthChecker := NewRepositoryHealthChecker(statusPatcher, tester, healthMetrics)

	stub := &hookRepoStub{cfg: repo}
	repoFactory := repository.NewMockFactory(t)
	repoFactory.On("Build", mock.Anything, mock.Anything).Return(stub, nil).Maybe()

	mockJobs := &mockJobsQueueStore{
		MockQueue: jobs.NewMockQueue(t),
		MockStore: jobs.NewMockStore(t),
	}

	repoGetter := informer.NewCachedRepositoryGetter(repoLister)
	rc := &RepositoryController{
		repos:         repoGetter,
		quotaGetter:   quotas.NewFixedQuotaGetter(provisioning.QuotaStatus{}),
		quotaChecker:  NewRepositoryQuotaChecker(repoGetter),
		healthChecker: healthChecker,
		statusPatcher: statusPatcher,
		repoFactory:   repoFactory,
		jobs:          mockJobs,
		logger:        logging.DefaultLogger.With("logger", loggerName),
		tracer:        tracing.InitializeTracerForTest(),
	}

	_, err := rc.process(namespace + "/" + repoName)
	require.Error(t, err)
	require.Contains(t, err.Error(), "status patch operations failed")
}

// TestRepositoryController_DeduplicatesEnqueueWhileProcessing verifies that multiple enqueue
// calls for the same key while it is being processed result in exactly one additional processing
// round, not one per enqueue call. This guards against memory and CPU growth from status-update
// feedback loops where every reconciliation triggers a new status patch which re-enqueues the
// same key.
func TestRepositoryController_DeduplicatesEnqueueWhileProcessing(t *testing.T) {
	var processCount atomic.Int32
	firstProcessingStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	secondProcessingDone := make(chan struct{})

	rc := &RepositoryController{
		queue: workqueue.NewTypedRateLimitingQueueWithConfig(
			workqueue.DefaultTypedControllerRateLimiter[string](),
			workqueue.TypedRateLimitingQueueConfig[string]{
				Name: "test-dedup",
			},
		),
		logger:       logging.DefaultLogger.With("logger", "test"),
		drainTimeout: 5 * time.Second,
	}

	rc.processFn = func(key string) (string, error) {
		switch processCount.Add(1) {
		case 1:
			close(firstProcessingStarted)
			<-releaseFirst
		case 2:
			close(secondProcessingDone)
		}
		return "", nil
	}

	rc.queue.Add("test/repo")

	ctx, cancel := context.WithCancel(t.Context())
	runDone := make(chan struct{})
	go func() {
		rc.Run(ctx, 1, func() {}, func() {})
		close(runDone)
	}()

	// Wait for the first processing round to start, then enqueue the same key several times.
	<-firstProcessingStarted
	for range 5 {
		rc.queue.Add("test/repo")
	}
	close(releaseFirst)

	// Wait for the second round to finish, then shut down. Once Run returns no further
	// calls to processFn are possible, so the count is final.
	<-secondProcessingDone
	cancel()
	<-runDone
	assert.Equal(t, int32(2), processCount.Load(), "5 enqueues while processing must collapse to 1 additional round")
}

// TestRepositoryController_DeduplicatesEnqueueBeforeProcessing verifies that adding
// the same key multiple times before any worker picks it up results in exactly one
// processing round. This is the complement to the while-processing dedup test and
// directly tests the dirty-set no-op path in Add() (queue.go:233).
func TestRepositoryController_DeduplicatesEnqueueBeforeProcessing(t *testing.T) {
	var processCount atomic.Int32
	processingDone := make(chan struct{})

	rc := &RepositoryController{
		queue: workqueue.NewTypedRateLimitingQueueWithConfig(
			workqueue.DefaultTypedControllerRateLimiter[string](),
			workqueue.TypedRateLimitingQueueConfig[string]{
				Name: "test-dedup-before",
			},
		),
		logger:       logging.DefaultLogger.With("logger", "test"),
		drainTimeout: 5 * time.Second,
	}

	rc.processFn = func(key string) (string, error) {
		processCount.Add(1)
		close(processingDone)
		return "", nil
	}

	// Enqueue the same key several times before any worker starts.
	for range 5 {
		rc.queue.Add("test/repo")
	}

	ctx, cancel := context.WithCancel(t.Context())
	runDone := make(chan struct{})
	go func() {
		rc.Run(ctx, 1, func() {}, func() {})
		close(runDone)
	}()

	// Wait for the one expected round, then shut down. Once Run returns the count is final.
	<-processingDone
	cancel()
	<-runDone
	assert.Equal(t, int32(1), processCount.Load(), "5 enqueues before pickup must collapse to 1 processing round")
}

// TestRepositoryController_ServiceUnavailableRetriesUpToMaxAttempts verifies that a
// ServiceUnavailable error causes the key to be re-queued with backoff, and that
// processing stops after maxAttempts total attempts. This tests the NumRequeues-based
// attempt counting that replaced the old item.attempts field on queueItem.
func TestRepositoryController_ServiceUnavailableRetriesUpToMaxAttempts(t *testing.T) {
	// The process-global error backoff retains wall time from package initialization.
	// Keep error logging while excluding that unrelated throttle from fake-time retries.
	previousHandlers := utilruntime.ErrorHandlers
	utilruntime.ErrorHandlers = previousHandlers[:1]
	t.Cleanup(func() { utilruntime.ErrorHandlers = previousHandlers })

	for name, processErr := range map[string]error{
		"service unavailable":    apierrors.NewServiceUnavailable("test"),
		"repository unavailable": repository.ErrServerUnavailable,
		"wrapped timeout":        fmt.Errorf("get default branch: %w: %w", repository.ErrServerUnavailable, context.DeadlineExceeded),
		"status write failure":   errors.Join(fmt.Errorf("build: %w", repository.ErrServerUnavailable), errors.New("status write failed")),
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rc := &RepositoryController{
					queue: workqueue.NewTypedRateLimitingQueueWithConfig(
						workqueue.DefaultTypedControllerRateLimiter[string](),
						workqueue.TypedRateLimitingQueueConfig[string]{
							Name: "test-retry",
						},
					),
					logger: logging.DefaultLogger.With("logger", "test"),
				}
				t.Cleanup(rc.queue.ShutDown)
				processCount := 0

				rc.processFn = func(key string) (string, error) {
					processCount++
					return "", processErr
				}

				rc.queue.Add("test/repo")
				for attempt := range maxAttempts {
					require.True(t, rc.processNextWorkItem(t.Context()))
					if attempt == maxAttempts-1 {
						break
					}
					assert.Equal(t, attempt+1, rc.queue.NumRequeues("test/repo"))

					// Let the delaying queue register this attempt's exponential backoff timer.
					synctest.Wait()

					delay := 5 * time.Millisecond * (1 << attempt)

					// Stop just before the retry deadline to verify that backoff gates delivery.
					synctest.Sleep(delay - time.Nanosecond)

					assert.Zero(t, rc.queue.Len(), "the retry must wait for its exponential backoff")

					// Reach the retry deadline and let the delaying queue make the key available.
					synctest.Sleep(time.Nanosecond)

					require.Equal(t, 1, rc.queue.Len())
				}

				assert.Equal(t, maxAttempts, processCount, "ServiceUnavailable should retry exactly maxAttempts times then give up")
				assert.Zero(t, rc.queue.NumRequeues("test/repo"), "the final attempt must clear the retry budget")
				assert.Zero(t, rc.queue.Len())
			})
		})
	}
}

// TestRepositoryController_DecryptFailureRetriesUpToMaxAttempts verifies that a
// decrypt/KMS outage (ErrSecretDecryptFailed) is re-queued for a fast retry by the
// worker just like a Kubernetes 503, even though it is a plain sentinel rather than
// a 503 StatusError. This exercises the queue decision in processNextWorkItem, which
// the direct-call process() tests do not reach.
func TestRepositoryController_DecryptFailureRetriesUpToMaxAttempts(t *testing.T) {
	var processCount atomic.Int32
	allAttemptsDone := make(chan struct{})

	rc := &RepositoryController{
		queue: workqueue.NewTypedRateLimitingQueueWithConfig(
			workqueue.DefaultTypedControllerRateLimiter[string](),
			workqueue.TypedRateLimitingQueueConfig[string]{
				Name: "test-decrypt-retry",
			},
		),
		logger:       logging.DefaultLogger.With("logger", "test"),
		drainTimeout: 5 * time.Second,
	}

	rc.processFn = func(key string) (string, error) {
		if processCount.Add(1) == maxAttempts {
			close(allAttemptsDone)
		}
		return "", fmt.Errorf("create repository from configuration: %w", repository.ErrSecretDecryptFailed)
	}

	rc.queue.Add("test/repo")

	ctx, cancel := context.WithCancel(t.Context())
	runDone := make(chan struct{})
	go func() {
		rc.Run(ctx, 1, func() {}, func() {})
		close(runDone)
	}()

	<-allAttemptsDone
	cancel()
	<-runDone
	assert.Equal(t, int32(maxAttempts), processCount.Load(), "a decrypt outage should retry exactly maxAttempts times then give up")
}

// TestRepositoryController_NonRetryableErrorIsNotRetried verifies that errors other
// than ServiceUnavailable are dropped after a single attempt with no re-queue.
func TestRepositoryController_NonRetryableErrorIsNotRetried(t *testing.T) {
	var processCount atomic.Int32
	processingDone := make(chan struct{})

	rc := &RepositoryController{
		queue: workqueue.NewTypedRateLimitingQueueWithConfig(
			workqueue.DefaultTypedControllerRateLimiter[string](),
			workqueue.TypedRateLimitingQueueConfig[string]{
				Name: "test-no-retry",
			},
		),
		logger:       logging.DefaultLogger.With("logger", "test"),
		drainTimeout: 5 * time.Second,
	}

	rc.processFn = func(key string) (string, error) {
		processCount.Add(1)
		close(processingDone)
		return "", errors.New("some non-retryable error")
	}

	rc.queue.Add("test/repo")

	ctx, cancel := context.WithCancel(t.Context())
	runDone := make(chan struct{})
	go func() {
		rc.Run(ctx, 1, func() {}, func() {})
		close(runDone)
	}()

	// Wait for the one expected attempt, then shut down. Once Run returns the count is final.
	<-processingDone
	cancel()
	<-runDone
	assert.Equal(t, int32(1), processCount.Load(), "non-retryable errors must not be retried")
}

func TestRepositoryController_Run_DrainWaitsForInFlight(t *testing.T) {
	processCh := make(chan struct{})
	processingStarted := make(chan struct{})
	var processed atomic.Bool

	rc := &RepositoryController{
		queue: workqueue.NewTypedRateLimitingQueueWithConfig(
			workqueue.DefaultTypedControllerRateLimiter[string](),
			workqueue.TypedRateLimitingQueueConfig[string]{
				Name: "test-drain",
			},
		),
		logger:       logging.DefaultLogger.With("logger", "test"),
		drainTimeout: 5 * time.Second,
	}

	rc.processFn = func(key string) (string, error) {
		close(processingStarted)
		<-processCh
		processed.Store(true)
		return "", nil
	}

	rc.queue.Add("test/repo")

	ctx, cancel := context.WithCancel(t.Context())
	runDone := make(chan struct{})
	go func() {
		rc.Run(ctx, 1, func() {}, func() {})
		close(runDone)
	}()

	// Wait until the worker has actually picked up the item
	<-processingStarted

	// Cancel context to trigger shutdown
	cancel()

	// Run should NOT return yet because item is still being processed
	select {
	case <-runDone:
		t.Fatal("Run returned before in-flight item completed")
	case <-time.After(200 * time.Millisecond):
		// Expected: still waiting for drain
	}

	// Complete the in-flight item
	close(processCh)

	// Now Run should return
	select {
	case <-runDone:
		assert.True(t, processed.Load(), "item should have been fully processed")
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after in-flight item completed")
	}
}

func TestRepositoryController_Run_DrainTimeoutForcesShutdown(t *testing.T) {
	processingStarted := make(chan struct{})

	rc := &RepositoryController{
		queue: workqueue.NewTypedRateLimitingQueueWithConfig(
			workqueue.DefaultTypedControllerRateLimiter[string](),
			workqueue.TypedRateLimitingQueueConfig[string]{
				Name: "test-drain-timeout",
			},
		),
		logger:       logging.DefaultLogger.With("logger", "test"),
		drainTimeout: 200 * time.Millisecond,
	}

	// processFn blocks forever to simulate a stuck reconciliation
	rc.processFn = func(key string) (string, error) {
		close(processingStarted)
		select {}
	}

	rc.queue.Add("test/stuck")

	ctx, cancel := context.WithCancel(t.Context())
	runDone := make(chan struct{})
	go func() {
		rc.Run(ctx, 1, func() {}, func() {})
		close(runDone)
	}()

	// Wait until the worker has actually picked up the item
	<-processingStarted
	cancel()

	// Run should return within the drain timeout + some buffer
	select {
	case <-runDone:
		// Expected: drain timeout kicked in
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after drain timeout")
	}
}

func TestRepositoryController_Run_OnShutdownCalledBeforeDrain(t *testing.T) {
	var shutdownCalledAt time.Time
	var runReturnedAt time.Time
	processCh := make(chan struct{})
	processingStarted := make(chan struct{})
	shutdownCalled := make(chan struct{})

	rc := &RepositoryController{
		queue: workqueue.NewTypedRateLimitingQueueWithConfig(
			workqueue.DefaultTypedControllerRateLimiter[string](),
			workqueue.TypedRateLimitingQueueConfig[string]{
				Name: "test-shutdown-ordering",
			},
		),
		logger:       logging.DefaultLogger.With("logger", "test"),
		drainTimeout: 5 * time.Second,
	}

	rc.processFn = func(key string) (string, error) {
		close(processingStarted)
		<-processCh
		return "", nil
	}

	rc.queue.Add("test/ordering")

	ctx, cancel := context.WithCancel(t.Context())
	runDone := make(chan struct{})
	go func() {
		rc.Run(ctx, 1, func() {}, func() {
			shutdownCalledAt = time.Now()
			close(shutdownCalled)
		})
		runReturnedAt = time.Now()
		close(runDone)
	}()

	<-processingStarted
	cancel()

	// Wait for onShutdown to be called before releasing the drain
	<-shutdownCalled
	close(processCh)

	select {
	case <-runDone:
		require.False(t, shutdownCalledAt.IsZero(), "onShutdown should have been called")
		require.False(t, runReturnedAt.IsZero(), "Run should have returned")
		assert.True(t, shutdownCalledAt.Before(runReturnedAt),
			"onShutdown should be called before Run returns (drain completes)")
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return")
	}
}

// TestRepositoryController_RecordsProcessingByTrigger verifies the controller
// counts the start of each reconcile under resource="repositories", attributed
// to what enqueued the key.
func TestRepositoryController_RecordsProcessingByTrigger(t *testing.T) {
	repo := func(rv string) *provisioning.Repository {
		return &provisioning.Repository{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "repo", ResourceVersion: rv}}
	}
	tests := []struct {
		name        string
		natsBacked  bool
		feed        func(h cache.ResourceEventHandlerDetailedFuncs)
		wantTrigger string
	}{
		{
			name:        "apiserver live add",
			feed:        func(h cache.ResourceEventHandlerDetailedFuncs) { h.AddFunc(repo("5"), false) },
			wantTrigger: "live",
		},
		{
			name:        "initial list add",
			feed:        func(h cache.ResourceEventHandlerDetailedFuncs) { h.AddFunc(repo("5"), true) },
			wantTrigger: "initial",
		},
		{
			name:        "resync update is relist",
			feed:        func(h cache.ResourceEventHandlerDetailedFuncs) { h.UpdateFunc(repo("5"), repo("5")) },
			wantTrigger: "relist",
		},
		{
			name:        "nats relist add",
			natsBacked:  true,
			feed:        func(h cache.ResourceEventHandlerDetailedFuncs) { h.AddFunc(repo("5"), false) },
			wantTrigger: "relist",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg := prometheus.NewPedanticRegistry()
			processedDone := make(chan struct{})

			rc := &RepositoryController{
				queue: workqueue.NewTypedRateLimitingQueueWithConfig(
					workqueue.DefaultTypedControllerRateLimiter[string](),
					workqueue.TypedRateLimitingQueueConfig[string]{Name: "test-processed"},
				),
				logger:       logging.DefaultLogger.With("logger", "test"),
				drainTimeout: 5 * time.Second,
				processed:    usinformer.NewProcessedMetrics(reg, "repositories", tt.natsBacked),
				keyFunc:      repoKeyFunc,
				processFn: func(string) (string, error) {
					close(processedDone)
					return "", nil
				},
			}
			rc.enqueueRepository = rc.enqueue

			tt.feed(rc.EventHandler())

			ctx, cancel := context.WithCancel(t.Context())
			runDone := make(chan struct{})
			go func() {
				rc.Run(ctx, 1, func() {}, func() {})
				close(runDone)
			}()

			select {
			case <-processedDone:
			case <-time.After(5 * time.Second):
				t.Fatal("key was not processed")
			}
			cancel()
			<-runDone

			assertOnlyProcessedTrigger(t, reg, "repositories", tt.wantTrigger)
		})
	}
}

// TestRepositoryController_DirtyRedeliveryKeepsLiveTrigger reproduces the race a
// live event (e.g. a status update the reconcile itself produces) that arrives
// while the key is in flight: it marks the key dirty and records a fresh live
// attribution, which the completing reconcile's queue.Forget must not clobber.
// So the redelivery is counted as live, not misattributed to relist.
func TestRepositoryController_DirtyRedeliveryKeepsLiveTrigger(t *testing.T) {
	reg := prometheus.NewPedanticRegistry()

	rc := &RepositoryController{
		queue: workqueue.NewTypedRateLimitingQueueWithConfig(
			workqueue.DefaultTypedControllerRateLimiter[string](),
			workqueue.TypedRateLimitingQueueConfig[string]{Name: "test-dirty"},
		),
		logger:    logging.DefaultLogger.With("logger", "test"),
		processed: usinformer.NewProcessedMetrics(reg, "repositories", false),
		keyFunc:   repoKeyFunc,
	}
	rc.enqueueRepository = rc.enqueue

	var enqueuedDuringFlight atomic.Bool
	rc.processFn = func(string) (string, error) {
		// On the first reconcile, a live update (bumped RV) arrives while the key
		// is in flight — the classic self-induced status update — marking it dirty.
		if enqueuedDuringFlight.CompareAndSwap(false, true) {
			rc.EventHandler().UpdateFunc(
				&provisioning.Repository{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "repo", ResourceVersion: "5"}},
				&provisioning.Repository{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "repo", ResourceVersion: "6"}},
			)
		}
		return "", nil
	}

	// Initial live add (apiserver watch, full RV, non-initial).
	rc.EventHandler().AddFunc(&provisioning.Repository{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "repo", ResourceVersion: "5"}}, false)

	ctx := t.Context()
	require.True(t, rc.processNextWorkItem(ctx)) // first pickup: live; enqueues the dirty live update
	require.True(t, rc.processNextWorkItem(ctx)) // dirty redelivery: must stay live

	assert.Equal(t, 2.0, processedCounterValue(t, reg, "repositories", "live"), "both pickups are live")
	assert.Equal(t, 0.0, processedCounterValue(t, reg, "repositories", "relist"), "no pickup falls back to relist")
}

// TestRepositoryController_InternalRescheduleNotCounted verifies that a pickup
// with no informer-set attribution — an internal re-schedule such as the token
// read-after-write AddAfter, which re-adds the key directly — records nothing,
// rather than masquerading as a relist recovery.
func TestRepositoryController_InternalRescheduleNotCounted(t *testing.T) {
	reg := prometheus.NewPedanticRegistry()
	processedDone := make(chan struct{})

	rc := &RepositoryController{
		queue: workqueue.NewTypedRateLimitingQueueWithConfig(
			workqueue.DefaultTypedControllerRateLimiter[string](),
			workqueue.TypedRateLimitingQueueConfig[string]{Name: "test-internal"},
		),
		logger:    logging.DefaultLogger.With("logger", "test"),
		processed: usinformer.NewProcessedMetrics(reg, "repositories", false),
		keyFunc:   repoKeyFunc,
		processFn: func(string) (string, error) {
			close(processedDone)
			return "", nil
		},
	}
	rc.enqueueRepository = rc.enqueue

	// Queue the key directly, as the token read-after-write AddAfter does — no
	// informer event, no trigger entry.
	rc.queue.Add("ns/repo")

	ctx, cancel := context.WithCancel(t.Context())
	runDone := make(chan struct{})
	go func() {
		rc.Run(ctx, 1, func() {}, func() {})
		close(runDone)
	}()

	select {
	case <-processedDone:
	case <-time.After(5 * time.Second):
		t.Fatal("key was not processed")
	}
	cancel()
	<-runDone

	for _, source := range []string{"live", "relist", "initial"} {
		assert.Equal(t, 0.0, processedCounterValue(t, reg, "repositories", source), "%s must not be recorded for an internal re-schedule", source)
	}
}

// TestRepositoryController_WorkerQueueWaitHistogram verifies the queue-wait histogram
// records one observation each time a worker picks a key up off the queue.
func TestRepositoryController_WorkerQueueWaitHistogram(t *testing.T) {
	const metricName = "grafana_provisioning_repository_worker_queue_wait_seconds"

	reg := prometheus.NewRegistry()
	rc := NewRepositoryController(
		nil, nil, nil, nil, nil, nil, nil, nil, nil,
		reg,
		nil,
		1,
		time.Minute, time.Minute, 30*time.Second,
		nil, nil,
		repository.IncrementalSyncPolicy{},
		30*time.Second,
		false,
	)

	require.Equal(t, uint64(0), histogramSampleCountByName(t, reg, metricName))

	// Two distinct keys, but repo-a is enqueued twice: the workqueue coalesces the
	// re-add onto the still-queued key, so only two keys are ever picked up and only
	// two wait times are observed.
	rc.queue.Add("ns/repo-a")
	rc.queue.Add("ns/repo-a")
	rc.queue.Add("ns/repo-b")

	key, _ := rc.queue.Get()
	rc.queue.Done(key)
	require.Equal(t, uint64(1), histogramSampleCountByName(t, reg, metricName))

	key, _ = rc.queue.Get()
	rc.queue.Done(key)
	require.Equal(t, uint64(2), histogramSampleCountByName(t, reg, metricName))
}

// TestRepositoryController_WorkerQueueSizeGauge verifies the worker-queue-size gauge
// reports the live depth of the replica's local work queue at scrape time.
func TestRepositoryController_WorkerQueueSizeGauge(t *testing.T) {
	const metricName = "grafana_provisioning_repository_worker_queue_size"

	reg := prometheus.NewRegistry()
	rc := NewRepositoryController(
		nil, nil, nil, nil, nil, nil, nil, nil, nil,
		reg,
		nil,
		1,
		time.Minute, time.Minute, 30*time.Second,
		nil, nil,
		repository.IncrementalSyncPolicy{},
		30*time.Second,
		false,
	)

	require.Equal(t, 0.0, gaugeValueByName(t, reg, metricName))

	rc.queue.Add("ns/repo-a")
	rc.queue.Add("ns/repo-b")
	require.Equal(t, 2.0, gaugeValueByName(t, reg, metricName))

	// Get removes the key from the queue (Len drops); Done clears it from processing.
	key, _ := rc.queue.Get()
	rc.queue.Done(key)
	require.Equal(t, 1.0, gaugeValueByName(t, reg, metricName))
}

// reconcileErrorCount returns the value of the reconcile-error counter for a
// specific {phase, cause} label pair, or 0 if that series was never recorded.
// counterValue only reads the first series, so a label-aware lookup is needed to
// distinguish user- from system-caused failures.
func reconcileErrorCount(t *testing.T, reg *prometheus.Registry, phase, cause string) float64 {
	t.Helper()
	family, ok := gatherMetrics(t, reg)["grafana_provisioning_repository_reconcile_errors_total"]
	if !ok {
		return 0
	}
	for _, m := range family.GetMetric() {
		labels := map[string]string{}
		for _, l := range m.GetLabel() {
			labels[l.GetName()] = l.GetValue()
		}
		if labels["phase"] == phase && labels["cause"] == cause {
			return m.GetCounter().GetValue()
		}
	}
	return 0
}

// TestRepositoryController_recordReconcileError verifies that reconcile failures
// are counted under the phase they occurred in and classified as user- or
// system-caused, so SLOs can exclude the user-caused ones (e.g. revoked
// credentials) that are surfaced on status rather than returned.
func TestRepositoryController_recordReconcileError(t *testing.T) {
	reg := prometheus.NewPedanticRegistry()
	rc := &RepositoryController{reconcileMetrics: registerReconcileErrorMetrics(reg)}

	// User-caused: revoked or insufficient credentials, wrapped as the callers wrap them.
	rc.recordReconcileError(reconcilePhaseDelete, fmt.Errorf("execute deletion hooks: %w", repository.ErrPermissionDenied))
	rc.recordReconcileError(reconcilePhaseBuild, fmt.Errorf("create repository from configuration: %w", repository.ErrUnauthorized))
	// User-caused: unmanaged resources block folder deletion, wrapped as handleDelete wraps it.
	rc.recordReconcileError(reconcilePhaseDelete, fmt.Errorf("process finalizers: %w", &finalizerError{
		finalizer: repository.RemoveOrphanResourcesFinalizer,
		err: fmt.Errorf("remove resources: %w", &nonEmptyFolderError{
			folder: &provisioning.ResourceListItem{Name: "folder-1"},
		}),
	}))
	// System-caused: anything not attributable to the user.
	rc.recordReconcileError(reconcilePhaseHook, errors.New("boom"))

	assert.Equal(t, 2.0, reconcileErrorCount(t, reg, reconcilePhaseDelete, reconcileCauseUser))
	assert.Equal(t, 0.0, reconcileErrorCount(t, reg, reconcilePhaseDelete, reconcileCauseSystem))
	assert.Equal(t, 1.0, reconcileErrorCount(t, reg, reconcilePhaseBuild, reconcileCauseUser))
	assert.Equal(t, 1.0, reconcileErrorCount(t, reg, reconcilePhaseHook, reconcileCauseSystem))
	// A system failure must not be miscounted as user-caused (which an SLO would ignore).
	assert.Equal(t, 0.0, reconcileErrorCount(t, reg, reconcilePhaseHook, reconcileCauseUser))
}

// The apiserver informer delivers a whole Repository and the NATS one a metadata
// projection, so keying must accept both: a key that cannot be computed is a
// repository that never gets enqueued, with no error.
func TestRepoKeyFuncAcceptsBothFeeds(t *testing.T) {
	for _, tc := range []struct {
		name string
		obj  any
	}{
		{
			name: "whole repository, from the apiserver informer",
			obj: &provisioning.Repository{ObjectMeta: metav1.ObjectMeta{
				Namespace: "ns", Name: "repo", ResourceVersion: "42",
			}},
		},
		{
			name: "metadata projection, from the NATS informer",
			obj: &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{
				Namespace: "ns", Name: "repo", ResourceVersion: "42",
			}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key, err := repoKeyFunc(tc.obj)
			require.NoError(t, err)
			assert.Equal(t, "ns/repo", key)
			assert.Equal(t, "42", resourceVersion(tc.obj))
		})
	}
}

// A delete tombstone carries no metadata to read.
func TestRepoKeyFuncHandlesTombstones(t *testing.T) {
	tombstone := cache.DeletedFinalStateUnknown{
		Key: "ns/repo",
		Obj: &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "repo"}},
	}

	key, err := repoKeyFunc(tombstone)
	require.NoError(t, err)
	assert.Equal(t, "ns/repo", key)
	assert.Empty(t, resourceVersion(tombstone), "nothing to read a version from")
}
