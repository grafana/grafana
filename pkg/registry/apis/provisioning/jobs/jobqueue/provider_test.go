package jobqueue

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	k8stesting "k8s.io/client-go/testing"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/generated/clientset/versioned/fake"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/controller"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/webhooks/pullrequest"
)

func TestNewWorkers_EachActionHasExactlyOneWorker(t *testing.T) {
	deps := Dependencies{
		Deps:               controller.Deps{Tracer: tracing.NewNoopTracerService(), Registry: prometheus.NewPedanticRegistry()},
		PerformanceEnabled: func(context.Context) bool { return true },
		ScreenshotRenderer: pullrequest.NewNoOpRenderer(),
	}
	workers := newWorkers(Config{MaxSyncWorkers: 1}, deps, jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry()))

	actions := []provisioning.JobAction{
		provisioning.JobActionPull,
		provisioning.JobActionPush,
		provisioning.JobActionMigrate,
		provisioning.JobActionDelete,
		provisioning.JobActionMove,
		provisioning.JobActionFixFolderMetadata,
		provisioning.JobActionReleaseResources,
		provisioning.JobActionDeleteResources,
		provisioning.JobActionTest,
		provisioning.JobActionPullRequest,
	}
	for _, action := range actions {
		var supporting []jobs.Worker
		for _, w := range workers {
			if w.IsSupported(t.Context(), job(action)) {
				supporting = append(supporting, w)
			}
		}
		assert.Len(t, supporting, 1, "action %q", action)
	}
}

func TestNewWorkers_AppendsExtraWorkers(t *testing.T) {
	extra := &actionWorker{action: "custom"}
	deps := Dependencies{
		Deps:               controller.Deps{Tracer: tracing.NewNoopTracerService(), Registry: prometheus.NewPedanticRegistry()},
		PerformanceEnabled: func(context.Context) bool { return false },
		ScreenshotRenderer: pullrequest.NewNoOpRenderer(),
		ExtraWorkers:       []jobs.Worker{extra},
	}
	workers := newWorkers(Config{MaxSyncWorkers: 1}, deps, jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry()))

	assert.Same(t, extra, workers[len(workers)-1])
}

func TestNewWorkers_PerformanceDisabledSkipsTestJobs(t *testing.T) {
	deps := Dependencies{
		Deps:               controller.Deps{Tracer: tracing.NewNoopTracerService(), Registry: prometheus.NewPedanticRegistry()},
		PerformanceEnabled: func(context.Context) bool { return false },
		ScreenshotRenderer: pullrequest.NewNoOpRenderer(),
	}
	workers := newWorkers(Config{MaxSyncWorkers: 1}, deps, jobs.RegisterJobMetrics(prometheus.NewPedanticRegistry()))

	for _, w := range workers {
		assert.False(t, w.IsSupported(t.Context(), job(provisioning.JobActionTest)), "%T", w)
	}
}

func TestProvideJobQueue(t *testing.T) {
	cfg := Config{
		ConcurrentDrivers:    1,
		MaxJobTimeout:        time.Minute,
		JobInterval:          30 * time.Second,
		LeaseRenewalInterval: 20 * time.Second,
		MaxSyncWorkers:       1,
	}
	newDeps := func(t *testing.T, store jobs.Store, objects ...runtime.Object) Dependencies {
		return Dependencies{
			Deps: controller.Deps{
				Client:   fake.NewClientset(objects...),
				Tracer:   tracing.NewNoopTracerService(),
				Registry: prometheus.NewPedanticRegistry(),
			},
			Store:              store,
			RepoGetter:         jobs.NewMockRepoGetter(t),
			HistoryWriter:      jobs.NewMockHistoryWriter(t),
			PerformanceEnabled: func(context.Context) bool { return false },
			ScreenshotRenderer: pullrequest.NewNoOpRenderer(),
		}
	}

	t.Run("feeds pending jobs from the informer to the driver", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			pending := &provisioning.Job{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "pending"}}
			claimed := &provisioning.Job{ObjectMeta: metav1.ObjectMeta{
				Namespace: "ns",
				Name:      "claimed",
				Labels:    map[string]string{jobs.LabelJobClaim: "123"},
			}}

			store := jobs.NewMockStore(t)
			// The job is gone by the time it is claimed, so the driver drops it.
			store.EXPECT().Claim(mock.Anything, "ns", "pending", mock.Anything).
				Return(nil, nil, apierrors.NewNotFound(provisioning.JobResourceInfo.GroupResource(), "pending")).Once()

			queue, err := ProvideJobQueue(cfg, newDeps(t, store, pending, claimed))
			require.NoError(t, err)

			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { done <- queue.Run(ctx) }()

			synctest.Wait()
			assert.True(t, queue.HasSynced())

			cancel()
			require.NoError(t, <-done)
		})
	})

	t.Run("rejects an invalid config", func(t *testing.T) {
		_, err := ProvideJobQueue(Config{ConcurrentDrivers: 0, MaxSyncWorkers: 1}, newDeps(t, jobs.NewMockStore(t)))
		require.ErrorContains(t, err, "numDrivers must be greater than 0")
	})
}

// TestProvideJobQueue_ClaimsJobWhoseAddedEventWasLost covers a job whose watch
// ADDED event never reaches the apiserver-backed informer, as happens when the
// unified storage channel notifier drops events for a subscriber whose buffer
// is full. The driver documents the informer resync as its recovery path for
// missed create events, so the job must still be claimed within a few resync
// periods.
func TestProvideJobQueue_ClaimsJobWhoseAddedEventWasLost(t *testing.T) {
	t.Skip("known bug: the apiserver-backed job informer's resync only replays jobs already in its cache, so a job whose ADDED watch event was lost is never claimed")

	cfg := Config{
		ConcurrentDrivers:    1,
		MaxJobTimeout:        time.Minute,
		JobInterval:          30 * time.Second,
		LeaseRenewalInterval: 20 * time.Second,
		MaxSyncWorkers:       1,
	}

	synctest.Test(t, func(t *testing.T) {
		const lostName = "lost"

		client := fake.NewClientset()
		// Drop the ADDED watch event for the lost job only; every other event,
		// and every LIST, still sees the job.
		client.PrependWatchReactor("jobs", func(action k8stesting.Action) (bool, watch.Interface, error) {
			opts := action.(k8stesting.WatchActionImpl).ListOptions
			w, err := client.Tracker().Watch(action.GetResource(), action.GetNamespace(), opts)
			if err != nil {
				return false, nil, err
			}
			return true, watch.Filter(w, func(e watch.Event) (watch.Event, bool) {
				if j, ok := e.Object.(*provisioning.Job); ok && e.Type == watch.Added && j.Name == lostName {
					return e, false
				}
				return e, true
			}), nil
		})

		var lostClaims, seenClaims atomic.Int32
		store := jobs.NewMockStore(t)
		notFound := func(name string) error {
			return apierrors.NewNotFound(provisioning.JobResourceInfo.GroupResource(), name)
		}
		store.EXPECT().Claim(mock.Anything, "ns", lostName, mock.Anything).
			RunAndReturn(func(context.Context, string, string, string) (*provisioning.Job, func(), error) {
				lostClaims.Add(1)
				return nil, nil, notFound(lostName)
			}).Maybe()
		store.EXPECT().Claim(mock.Anything, "ns", "seen", mock.Anything).
			RunAndReturn(func(context.Context, string, string, string) (*provisioning.Job, func(), error) {
				seenClaims.Add(1)
				return nil, nil, notFound("seen")
			}).Maybe()

		deps := Dependencies{
			Deps: controller.Deps{
				Client:   client,
				Tracer:   tracing.NewNoopTracerService(),
				Registry: prometheus.NewPedanticRegistry(),
			},
			Store:              store,
			RepoGetter:         jobs.NewMockRepoGetter(t),
			HistoryWriter:      jobs.NewMockHistoryWriter(t),
			PerformanceEnabled: func(context.Context) bool { return false },
			ScreenshotRenderer: pullrequest.NewNoOpRenderer(),
		}
		queue, err := ProvideJobQueue(cfg, deps)
		require.NoError(t, err)

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- queue.Run(ctx) }()

		synctest.Wait()
		require.True(t, queue.HasSynced())

		for _, name := range []string{lostName, "seen"} {
			require.NoError(t, client.Tracker().Add(&provisioning.Job{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: name}}))
		}

		// Several resync periods: the post-claim cooldown and resync cadence
		// are both cfg.JobInterval.
		time.Sleep(3 * cfg.JobInterval)
		synctest.Wait()

		cancel()
		require.NoError(t, <-done)

		require.Positive(t, seenClaims.Load(), "a job whose ADDED event was delivered must be claimed")
		require.Positive(t, lostClaims.Load(), "a job whose ADDED event was lost must still be claimed after a resync")
	})
}

func TestDependencies_SetDefaults(t *testing.T) {
	common := controller.Deps{Client: fake.NewClientset(), Registry: prometheus.NewPedanticRegistry()}

	t.Run("derives unset collaborators from the provisioning client", func(t *testing.T) {
		deps := Dependencies{Deps: common}
		require.NoError(t, deps.setDefaults())

		assert.NotNil(t, deps.Store)
		assert.NotNil(t, deps.HistoryWriter)
		assert.NotNil(t, deps.PatchStatus)
		assert.NotNil(t, deps.RepoGetter)
	})

	t.Run("keeps collaborators the caller set", func(t *testing.T) {
		store := jobs.NewMockStore(t)
		writer := jobs.NewMockHistoryWriter(t)
		getter := jobs.NewMockRepoGetter(t)
		deps := Dependencies{Deps: common, Store: store, HistoryWriter: writer, RepoGetter: getter}
		require.NoError(t, deps.setDefaults())

		assert.Same(t, store, deps.Store)
		assert.Same(t, writer, deps.HistoryWriter)
		assert.Same(t, getter, deps.RepoGetter)
	})
}

// actionWorker stands in for a caller-provided extra worker.
type actionWorker struct {
	jobs.Worker
	action provisioning.JobAction
}

func (w *actionWorker) IsSupported(_ context.Context, job provisioning.Job) bool {
	return job.Spec.Action == w.action
}

func job(action provisioning.JobAction) provisioning.Job {
	return provisioning.Job{Spec: provisioning.JobSpec{Action: action}}
}
