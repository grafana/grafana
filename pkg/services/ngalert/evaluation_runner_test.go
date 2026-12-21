package ngalert

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/kvstore"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/ngalert/eval"
	"github.com/grafana/grafana/pkg/services/ngalert/metrics"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/state"
	"github.com/grafana/grafana/pkg/setting"
)

type testEvaluationCoordinator struct {
	updates chan bool
}

func newTestCoordinator(values ...bool) *testEvaluationCoordinator {
	ch := make(chan bool, len(values))
	for _, v := range values {
		ch <- v
	}
	return &testEvaluationCoordinator{updates: ch}
}

func (c *testEvaluationCoordinator) Updates(_ context.Context) <-chan bool {
	return c.updates
}

type testSchedule struct {
	started    atomic.Bool
	stopped    atomic.Bool
	startCount atomic.Int32

	// exitImmediately causes Run to return immediately without waiting for context
	exitImmediately atomic.Bool
}

func (s *testSchedule) Run(ctx context.Context) error {
	s.started.Store(true)
	s.startCount.Add(1)

	if s.exitImmediately.Load() {
		s.stopped.Store(true)
		return nil
	}

	<-ctx.Done()
	s.stopped.Store(true)
	return nil
}

func (s *testSchedule) Status(_ context.Context, _ models.AlertRuleKey) (models.RuleStatus, bool) {
	return models.RuleStatus{}, false
}

type evaluationLoop struct {
	t      *testing.T
	ng     *AlertNG
	sched  *testSchedule
	ctx    context.Context
	cancel context.CancelFunc
	done   chan error
}

func setupEvaluationLoop(t *testing.T, coordinator *testEvaluationCoordinator, opts ...alertNGOption) *evaluationLoop {
	t.Helper()
	return setupEvaluationLoopWithSchedule(t, coordinator, &testSchedule{}, opts...)
}

func setupEvaluationLoopWithSchedule(t *testing.T, coordinator *testEvaluationCoordinator, sched *testSchedule, opts ...alertNGOption) *evaluationLoop {
	t.Helper()
	ng := createTestAlertNG(sched, coordinator, opts...)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	runner := &evaluationRunner{ng: ng}
	go func() { done <- runner.run(ctx) }()

	return &evaluationLoop{
		t:      t,
		ng:     ng,
		sched:  sched,
		ctx:    ctx,
		cancel: cancel,
		done:   done,
	}
}

func (h *evaluationLoop) stop() {
	h.t.Helper()
	h.cancel()
	require.NoError(h.t, <-h.done)
}

func waitStarted(t *testing.T, sched *testSchedule) {
	t.Helper()

	// Process coordinator updates before checking whether evaluation started.
	synctest.Wait()

	require.True(t, sched.started.Load())
}

func waitStopped(t *testing.T, sched *testSchedule) {
	t.Helper()

	// Finish demotion and scheduler cancellation before checking its stopped state.
	synctest.Wait()

	require.True(t, sched.stopped.Load())
}

func neverStarted(t *testing.T, sched *testSchedule) {
	t.Helper()

	// Drain coordinator updates so the absence of evaluation is checked after they are handled.
	synctest.Wait()

	require.False(t, sched.started.Load())
}

func TestEvaluationLifecycleRun(t *testing.T) {
	t.Run("does not start when shouldEvaluate is false", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := setupEvaluationLoop(t, newTestCoordinator(false))
			neverStarted(t, h.sched)
			h.stop()
		})
	})

	t.Run("starts when shouldEvaluate is true", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := setupEvaluationLoop(t, newTestCoordinator(true))
			waitStarted(t, h.sched)
			h.stop()
		})
	})

	t.Run("stops when becomes secondary", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := setupEvaluationLoop(t, newTestCoordinator(true, false))
			waitStarted(t, h.sched)
			waitStopped(t, h.sched)
			h.stop()
		})
	})

	t.Run("starts when becomes primary", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := setupEvaluationLoop(t, newTestCoordinator(false, true))
			waitStarted(t, h.sched)
			h.stop()
		})
	})
}

// TestEvaluationLifecycle_SchedulerExitsUnexpectedly verifies that if the scheduler
// exits without context cancellation (a bug), the evaluation loop returns an error
// rather than silently stopping.
func TestEvaluationLifecycle_SchedulerExitsUnexpectedly(t *testing.T) {
	sched := &testSchedule{exitImmediately: atomic.Bool{}}
	sched.exitImmediately.Store(true)
	h := setupEvaluationLoopWithSchedule(t, newTestCoordinator(true), sched)
	defer h.cancel()

	select {
	case err := <-h.done:
		require.ErrorContains(t, err, "stopped unexpectedly")
	case <-time.After(time.Second):
		t.Fatal("expected error but loop kept running")
	}
}

func TestEvaluationRunner_StartStopIdempotency(t *testing.T) {
	t.Run("Start is idempotent when already running", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			coordinator := newTestCoordinator(true)
			h := setupEvaluationLoop(t, coordinator)
			waitStarted(t, h.sched)

			// Send the duplicate after startup so the assertion covers a new update.
			coordinator.updates <- true
			synctest.Wait()

			require.Equal(t, int32(1), h.sched.startCount.Load(), "scheduler should start only once")
			require.Same(t, h.sched, h.ng.schedule, "scheduler should not be replaced")
			h.stop()
		})
	})

	t.Run("Stop is idempotent when not running", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := setupEvaluationLoop(t, newTestCoordinator(false, false, false))
			neverStarted(t, h.sched)
			h.stop()
		})
	})
}

// windowSchedule is a testSchedule that records the evaluation window it is given.
type windowSchedule struct {
	*testSchedule

	mu      sync.Mutex
	startAt time.Time
	stopAt  time.Time
}

func (s *windowSchedule) StartAt(t time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.startAt = t
}

func (s *windowSchedule) StopAt(ctx context.Context, t time.Time) error {
	s.mu.Lock()
	s.stopAt = t
	s.mu.Unlock()
	select {
	case <-time.After(time.Until(t)):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *windowSchedule) window() (time.Time, time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.startAt, s.stopAt
}

type syncKVStore struct {
	mu sync.Mutex
	kvstore.KVStore
}

func newSyncKVStore() *syncKVStore {
	return &syncKVStore{KVStore: kvstore.NewFakeKVStore()}
}

func (s *syncKVStore) Get(ctx context.Context, orgID int64, namespace string, key string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.KVStore.Get(ctx, orgID, namespace, key)
}

func (s *syncKVStore) Set(ctx context.Context, orgID int64, namespace string, key string, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.KVStore.Set(ctx, orgID, namespace, key, value)
}

type handoverNode struct {
	sched   *windowSchedule
	updates chan bool
	left    *atomic.Bool
	cancel  context.CancelFunc
	done    chan error
}

func startHandoverNode(t *testing.T, kv kvstore.KVStore, handoverTimeout time.Duration, primary bool) handoverNode {
	t.Helper()
	sched := &windowSchedule{testSchedule: &testSchedule{}}
	coordinator := &testEvaluationCoordinator{updates: make(chan bool, 1)}
	coordinator.updates <- primary
	ng := createTestAlertNG(sched.testSchedule, coordinator, func(ng *AlertNG) {
		ng.schedule = sched
		ng.Cfg.UnifiedAlerting.BaseInterval = 10 * time.Second
	})
	left := &atomic.Bool{}
	runner := &evaluationRunner{
		ng:              ng,
		handoverTimeout: handoverTimeout,
		leaveCluster:    func() { left.Store(true) },
		kvStore:         kv,
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		done <- runner.run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-finished
	})
	synctest.Wait()
	return handoverNode{sched: sched, updates: coordinator.updates, left: left, cancel: cancel, done: done}
}

func TestEvaluationRunner_HandoverOnShutdown(t *testing.T) {
	t.Run("next primary starts at a tick boundary and the old primary evaluates until that tick", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			kv := newSyncKVStore()
			oldPrimary := startHandoverNode(t, kv, 25*time.Second, true)
			nextPrimary := startHandoverNode(t, kv, 25*time.Second, false)
			require.True(t, oldPrimary.sched.started.Load())
			require.False(t, nextPrimary.sched.started.Load())

			oldPrimary.cancel()
			synctest.Wait()
			require.True(t, oldPrimary.left.Load(), "old primary should leave the cluster")
			require.False(t, oldPrimary.sched.stopped.Load(), "old primary should evaluate until the next primary takes over")

			time.Sleep(3 * time.Second)
			promotedAt := time.Now()
			nextPrimary.updates <- true
			synctest.Wait()
			require.True(t, nextPrimary.sched.started.Load())

			startAt, _ := nextPrimary.sched.window()
			require.False(t, startAt.IsZero(), "next primary should wait for the start tick")
			require.Zero(t, startAt.UnixNano()%(10*time.Second).Nanoseconds(), "start tick should be on an interval mark")
			require.GreaterOrEqual(t, startAt.Sub(promotedAt), handoverStartDelay)

			time.Sleep(time.Second)
			synctest.Wait()
			_, stopAt := oldPrimary.sched.window()
			require.True(t, startAt.Equal(stopAt), "old primary should stop at the tick the next primary starts from, got %s and %s", startAt, stopAt)
			require.False(t, oldPrimary.sched.stopped.Load())

			time.Sleep(time.Until(startAt))
			synctest.Wait()
			require.True(t, oldPrimary.sched.stopped.Load())
			require.NoError(t, <-oldPrimary.done)

			nextPrimary.cancel()
			synctest.Wait()
		})
	})

	t.Run("a node handing over before its own start tick never lets the next one start earlier", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			kv := newSyncKVStore()
			first := startHandoverNode(t, kv, 25*time.Second, true)
			second := startHandoverNode(t, kv, 25*time.Second, false)
			third := startHandoverNode(t, kv, 25*time.Second, false)

			first.cancel()
			synctest.Wait()
			second.updates <- true
			synctest.Wait()
			secondStart, _ := second.sched.window()
			require.False(t, secondStart.IsZero())

			time.Sleep(time.Second)
			second.cancel()
			synctest.Wait()
			third.updates <- true
			synctest.Wait()

			thirdStart, _ := third.sched.window()
			require.True(t, thirdStart.Equal(secondStart), "expected %s, got %s", secondStart, thirdStart)
			_, firstStop := first.sched.window()
			require.True(t, firstStop.Equal(secondStart))
		})
	})

	t.Run("next primary starts right away when the old primary stops before the next possible tick", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			kv := newSyncKVStore()
			oldPrimary := startHandoverNode(t, kv, 5*time.Second, true)
			nextPrimary := startHandoverNode(t, kv, 25*time.Second, false)

			oldPrimary.cancel()
			synctest.Wait()
			time.Sleep(3 * time.Second)
			nextPrimary.updates <- true
			synctest.Wait()

			require.True(t, nextPrimary.sched.started.Load())
			startAt, _ := nextPrimary.sched.window()
			require.True(t, startAt.IsZero(), "a start tick after the old primary stops would leave a gap")
		})
	})

	t.Run("old primary stops when no node takes over before the timeout", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			oldPrimary := startHandoverNode(t, newSyncKVStore(), 25*time.Second, true)

			oldPrimary.cancel()
			time.Sleep(25*time.Second - time.Millisecond)
			synctest.Wait()
			require.False(t, oldPrimary.sched.stopped.Load())

			time.Sleep(time.Millisecond)
			synctest.Wait()
			require.True(t, oldPrimary.sched.stopped.Load())
			_, stopAt := oldPrimary.sched.window()
			require.True(t, stopAt.IsZero())
			require.NoError(t, <-oldPrimary.done)
		})
	})

	t.Run("new primary starts right away without a recent handover request", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			kv := newSyncKVStore()
			oldPrimary := startHandoverNode(t, kv, 25*time.Second, true)
			oldPrimary.cancel()
			time.Sleep(25 * time.Second)
			synctest.Wait()
			require.NoError(t, <-oldPrimary.done)

			time.Sleep(time.Second)
			nextPrimary := startHandoverNode(t, kv, 25*time.Second, true)
			require.True(t, nextPrimary.sched.started.Load())
			startAt, _ := nextPrimary.sched.window()
			require.True(t, startAt.IsZero())
			nextPrimary.cancel()
			synctest.Wait()
		})
	})

	t.Run("primary stops immediately without a handover timeout", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			primary := startHandoverNode(t, newSyncKVStore(), 0, true)
			require.True(t, primary.sched.started.Load())

			primary.cancel()
			synctest.Wait()
			require.False(t, primary.left.Load())
			require.True(t, primary.sched.stopped.Load())
			require.NoError(t, <-primary.done)
		})
	})

	t.Run("secondary does not hand over", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			kv := newSyncKVStore()
			secondary := startHandoverNode(t, kv, 25*time.Second, false)

			secondary.cancel()
			synctest.Wait()
			require.False(t, secondary.left.Load())
			require.NoError(t, <-secondary.done)
			_, found, err := kv.Get(t.Context(), 0, handoverKVNamespace, handoverKVKey)
			require.NoError(t, err)
			require.False(t, found)
		})
	})
}

// TestEvaluationRunner_PersisterIsActive verifies that after the evaluation loop starts,
// the state persister is functional and saves alert instances when evaluation results
// are processed.
func TestEvaluationRunner_PersisterIsActive(t *testing.T) {
	fakeStore := &state.FakeInstanceStore{}
	clk := clock.NewMock()
	stateManagerCfg := state.ManagerCfg{
		Metrics:                 metrics.NewNGAlert(prometheus.NewPedanticRegistry()).GetStateMetrics(),
		InstanceStore:           fakeStore,
		Images:                  &state.NotAvailableImageService{},
		Clock:                   clk,
		Historian:               &state.FakeHistorian{},
		Tracer:                  tracing.InitializeTracerForTest(),
		Log:                     log.NewNopLogger(),
		MaxStateSaveConcurrency: 1,
	}
	stateManager := state.NewManager(stateManagerCfg, state.NewSyncStatePersisiter(log.NewNopLogger(), stateManagerCfg))

	synctest.Test(t, func(t *testing.T) {
		h := setupEvaluationLoop(t, newTestCoordinator(true),
			withStateManager(stateManager),
		)
		waitStarted(t, h.sched)

		// Process an evaluation result to trigger state persistence
		rule := models.RuleGen.GenerateRef()
		now := clk.Now()
		results := eval.GenerateResults(1, eval.ResultGen(eval.WithEvaluatedAt(now)))
		_, _ = h.ng.stateManager.ProcessEvalResults(h.ctx, now, rule, results, make(data.Labels), nil)

		var saveCount int
		for _, op := range fakeStore.RecordedOps() {
			if _, ok := op.(models.AlertInstance); ok {
				saveCount++
			}
		}
		require.Greater(t, saveCount, 0, "persister should save alert instance")

		h.stop()
	})
}

type alertNGOption func(*AlertNG)

func withStateManager(mgr *state.Manager) alertNGOption {
	return func(ng *AlertNG) {
		ng.stateManager = mgr
	}
}

func createTestAlertNG(sched *testSchedule, coordinator *testEvaluationCoordinator, opts ...alertNGOption) *AlertNG {
	defaultCfg := state.ManagerCfg{
		Clock:                     clock.NewMock(),
		Log:                       log.NewNopLogger(),
		StatePeriodicSaveInterval: time.Minute,
	}

	stateManager := state.NewManager(defaultCfg, state.NewNoopPersister())

	ng := &AlertNG{
		Cfg: &setting.Cfg{
			UnifiedAlerting: setting.UnifiedAlertingSettings{
				BaseInterval:              50 * time.Millisecond,
				StatePeriodicSaveInterval: time.Minute,
			},
		},
		Log:                   log.NewNopLogger(),
		FeatureToggles:        featuremgmt.WithFeatures(),
		schedule:              sched,
		stateManager:          stateManager,
		evaluationCoordinator: coordinator,
	}

	for _, opt := range opts {
		opt(ng)
	}

	return ng
}
