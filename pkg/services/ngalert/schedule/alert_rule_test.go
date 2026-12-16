package schedule

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/rand"
	"runtime"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	prometheusModel "github.com/prometheus/common/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	tracesdk "go.opentelemetry.io/otel/sdk/trace"
	"go.uber.org/atomic"

	alertingModels "github.com/grafana/alerting/models"

	"github.com/grafana/grafana/pkg/expr"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/ngalert/api/tooling/definitions"
	enginerule "github.com/grafana/grafana/pkg/services/ngalert/engine/rule"
	"github.com/grafana/grafana/pkg/services/ngalert/eval"
	"github.com/grafana/grafana/pkg/services/ngalert/eval/eval_mocks"
	"github.com/grafana/grafana/pkg/services/ngalert/metrics"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/state"
	"github.com/grafana/grafana/pkg/util"
)

func TestAlertRule(t *testing.T) {
	gen := models.RuleGen
	type evalResponse struct {
		success     bool
		droppedEval *Evaluation
	}

	t.Run("when rule evaluation is not stopped", func(t *testing.T) {
		t.Run("update should send to updateCh", func(t *testing.T) {
			r := blankRuleForTests(t.Context(), models.GenerateRuleKey(1))
			resultCh := make(chan bool)
			go func() {
				resultCh <- r.Update(&Evaluation{rule: ruleFrom(gen.With(gen.WithIsPaused(false)).GenerateRef())})
			}()
			select {
			case <-r.updateCh:
				require.True(t, <-resultCh)
			case <-time.After(5 * time.Second):
				t.Fatal("No message was received on update channel")
			}
		})
		t.Run("update should drop any concurrent sending to updateCh", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := blankRuleForTests(t.Context(), models.GenerateRuleKey(1))
				version1 := &Evaluation{rule: ruleFrom(gen.With(gen.WithIsPaused(false)).GenerateRef())}
				version2 := &Evaluation{rule: ruleFrom(gen.With(gen.WithIsPaused(false)).GenerateRef())}

				go r.Update(version1)
				// version1 must be blocked on updateCh before version2 is sent, or both sends block and nothing is dropped.
				synctest.Wait()
				go r.Update(version2)
				synctest.Wait() // at this point version1 has already been dropped
				select {
				case version := <-r.updateCh:
					require.Equal(t, version2, version)
				default:
					t.Fatal("No message was received on update channel")
				}
			})
		})
		t.Run("eval should send to evalCh", func(t *testing.T) {
			ruleSpec := gen.GenerateRef()
			r := blankRuleForTests(t.Context(), ruleSpec.GetKey())
			expected := time.Now()
			resultCh := make(chan evalResponse)
			data := &Evaluation{
				scheduledAt: expected,
				rule:        ruleFrom(ruleSpec),
				folderTitle: util.GenerateShortUID(),
			}
			go func() {
				result, dropped := r.Eval(data)
				resultCh <- evalResponse{result, dropped}
			}()
			select {
			case ctx := <-r.evalCh:
				require.Equal(t, data, ctx)
				result := <-resultCh
				require.True(t, result.success)
				require.Nilf(t, result.droppedEval, "expected no dropped evaluations but got one")
			case <-time.After(5 * time.Second):
				t.Fatal("No message was received on eval channel")
			}
		})
		t.Run("eval should drop any concurrent sending to evalCh", func(t *testing.T) {
			ruleSpec := gen.GenerateRef()
			r := blankRuleForTests(t.Context(), ruleSpec.GetKey())
			time1 := time.UnixMilli(rand.Int63n(math.MaxInt64))
			time2 := time.UnixMilli(rand.Int63n(math.MaxInt64))
			resultCh1 := make(chan evalResponse)
			resultCh2 := make(chan evalResponse)
			data := &Evaluation{
				scheduledAt: time1,
				rule:        ruleFrom(ruleSpec),
				folderTitle: util.GenerateShortUID(),
			}
			data2 := &Evaluation{
				scheduledAt: time2,
				rule:        data.rule,
				folderTitle: data.folderTitle,
			}
			wg := sync.WaitGroup{}
			wg.Add(1)
			go func() {
				wg.Done()
				result, dropped := r.Eval(data)
				wg.Done()
				resultCh1 <- evalResponse{result, dropped}
			}()
			wg.Wait()
			wg.Add(2) // one when time1 is sent, another when go-routine for time2 has started
			go func() {
				wg.Done()
				result, dropped := r.Eval(data2)
				resultCh2 <- evalResponse{result, dropped}
			}()
			wg.Wait() // at this point tick 1 has already been dropped
			select {
			case ctx := <-r.evalCh:
				require.Equal(t, time2, ctx.scheduledAt)
				result := <-resultCh1
				require.True(t, result.success)
				require.Nilf(t, result.droppedEval, "expected no dropped evaluations but got one")
				result = <-resultCh2
				require.True(t, result.success)
				require.NotNil(t, result.droppedEval, "expected no dropped evaluations but got one")
				require.Equal(t, time1, result.droppedEval.scheduledAt)
			case <-time.After(5 * time.Second):
				t.Fatal("No message was received on eval channel")
			}
		})
		t.Run("eval should exit when context is cancelled", func(t *testing.T) {
			ruleSpec := gen.GenerateRef()
			r := blankRuleForTests(t.Context(), ruleSpec.GetKey())
			resultCh := make(chan evalResponse)
			data := &Evaluation{
				scheduledAt: time.Now(),
				rule:        ruleFrom(ruleSpec),
				folderTitle: util.GenerateShortUID(),
			}
			go func() {
				result, dropped := r.Eval(data)
				resultCh <- evalResponse{result, dropped}
			}()
			runtime.Gosched()
			r.Stop(nil)
			select {
			case result := <-resultCh:
				require.False(t, result.success)
				require.Nilf(t, result.droppedEval, "expected no dropped evaluations but got one")
			case <-time.After(5 * time.Second):
				t.Fatal("No message was received on eval channel")
			}
		})
	})
	t.Run("when rule evaluation is stopped", func(t *testing.T) {
		t.Run("Update should do nothing", func(t *testing.T) {
			r := blankRuleForTests(t.Context(), models.GenerateRuleKey(1))
			r.Stop(errRuleDeleted)
			require.ErrorIs(t, r.ctx.Err(), errRuleDeleted)
			require.False(t, r.Update(&Evaluation{rule: ruleFrom(gen.GenerateRef())}))
		})
		t.Run("eval should do nothing", func(t *testing.T) {
			ruleSpec := gen.GenerateRef()
			r := blankRuleForTests(t.Context(), ruleSpec.GetKey())
			r.Stop(nil)
			data := &Evaluation{
				scheduledAt: time.Now(),
				rule:        ruleFrom(ruleSpec),
				folderTitle: util.GenerateShortUID(),
			}
			success, dropped := r.Eval(data)
			require.False(t, success)
			require.Nilf(t, dropped, "expected no dropped evaluations but got one")
		})
		t.Run("calling stop multiple times should not panic", func(t *testing.T) {
			r := blankRuleForTests(t.Context(), models.GenerateRuleKey(1))
			r.Stop(nil)
			r.Stop(nil)
		})
		t.Run("stop should not panic if parent context stopped", func(t *testing.T) {
			ctx, cancelFn := context.WithCancel(t.Context())
			r := blankRuleForTests(ctx, models.GenerateRuleKey(1))
			cancelFn()
			r.Stop(nil)
		})
	})
	t.Run("should be thread-safe", func(t *testing.T) {
		r := blankRuleForTests(t.Context(), models.GenerateRuleKey(1))
		wg := sync.WaitGroup{}
		go func() {
			for {
				select {
				case <-r.evalCh:
					time.Sleep(time.Microsecond)
				case <-r.updateCh:
					time.Sleep(time.Microsecond)
				case <-r.ctx.Done():
					return
				}
			}
		}()

		rule := gen.GenerateRef()
		rule.UID = r.key.UID
		rule.OrgID = r.key.OrgID
		for range 10 {
			wg.Go(func() {
				for i := range 20 {
					max := 3
					if i <= 10 {
						max = 2
					}
					switch rand.Intn(max) + 1 {
					case 1:
						r.Update(&Evaluation{rule: ruleFrom(gen.GenerateRef())})
					case 2:
						r.Eval(&Evaluation{
							scheduledAt: time.Now(),
							rule:        ruleFrom(rule),
							folderTitle: util.GenerateShortUID(),
						})
					case 3:
						r.Stop(nil)
					}
				}
			})
		}

		wg.Wait()
	})

	t.Run("Run should exit if idle when Stop is called", func(t *testing.T) {
		rule := blankRuleForTests(t.Context(), models.GenerateRuleKey(1))
		runResult := make(chan error)
		go func() {
			runResult <- rule.Run()
		}()

		rule.Stop(nil)

		select {
		case err := <-runResult:
			require.NoError(t, err)
		case <-time.After(5 * time.Second):
			t.Fatal("Run() never exited")
		}
	})
}

func TestAlertRuleIdentifier(t *testing.T) {
	t.Run("should return correct identifier", func(t *testing.T) {
		key := models.GenerateRuleKey(1)
		r := blankRuleForTests(t.Context(), key)
		require.Equal(t, models.RuleKey{OrgID: key.OrgID, Type: models.RuleTypeAlerting, UID: key.UID}, r.Identifier())
	})
}

func TestAlertRuleAfterEval(t *testing.T) {
	gen := models.RuleGen.With(models.RuleGen.WithOrgID(123))

	type testContext struct {
		rule         *models.AlertRule
		process      Rule
		evalDoneChan chan time.Time
		afterEvalCh  chan struct{}
		callCount    *atomic.Int32
		mutex        *sync.Mutex
		stateManager *state.Manager
		sender       *SyncAlertsSenderMock
	}

	// Configuration struct for test setup
	type setupConfig struct {
		queryState eval.State
		isPaused   bool
	}

	// Default configuration
	defaultSetupConfig := setupConfig{
		queryState: eval.Normal,
		isPaused:   false,
	}

	setup := func(t *testing.T, cfg setupConfig) *testContext {
		t.Helper()
		evalDoneChan := make(chan time.Time, 1) // Buffer to avoid blocking
		afterEvalCh := make(chan struct{}, 1)   // Buffer to avoid blocking
		callCount := atomic.NewInt32(0)
		mutex := &sync.Mutex{}

		sender := NewSyncAlertsSenderMock()
		sender.EXPECT().Send(mock.Anything, mock.Anything, mock.Anything).Return()

		ruleStore := newFakeRulesStore()
		instanceStore := &state.FakeInstanceStore{}
		registry := prometheus.NewPedanticRegistry()
		sch := setupScheduler(t, ruleStore, instanceStore, registry, sender, nil, nil)

		// Set up the evaluation callback
		sch.evalAppliedFunc = func(key models.AlertRuleKey, t time.Time) {
			evalDoneChan <- t
		}

		rule := gen.With(withQueryForState(t, cfg.queryState)).GenerateRef()
		if cfg.isPaused {
			rule.IsPaused = true
		}
		ruleStore.PutRule(t.Context(), rule)
		ruleFactory := ruleFactoryFromScheduler(sch)

		process := ruleFactory.new(t.Context(), ruleWithFolder{rule: ruleFrom(rule), folderTitle: ""})

		return &testContext{
			rule:         rule,
			process:      process,
			evalDoneChan: evalDoneChan,
			afterEvalCh:  afterEvalCh,
			callCount:    callCount,
			mutex:        mutex,
			stateManager: sch.stateManager,
			sender:       sender,
		}
	}

	runTest := func(t *testing.T, ctx *testContext, expectCallbackCalled bool) {
		t.Helper()

		now := time.Now()

		eval := &Evaluation{
			scheduledAt: now,
			rule:        ruleFrom(ctx.rule),
			folderTitle: "test-folder",
			afterEval: func() {
				ctx.callCount.Inc()
				select {
				case ctx.afterEvalCh <- struct{}{}:
				default:
					// Channel is full, which is fine for tests
				}
			},
		}

		// Start the rule processing goroutine
		go func() {
			_ = ctx.process.Run()
		}()

		// Send the evaluation
		ctx.process.Eval(eval)

		// Wait for evaluation to complete
		select {
		case <-ctx.evalDoneChan:
			// Evaluation was completed
		case <-time.After(5 * time.Second):
			t.Fatal("Evaluation was not completed in time")
		}

		// Wait for potential afterEval execution
		waitDuration := 500 * time.Millisecond
		if expectCallbackCalled {
			select {
			case <-ctx.afterEvalCh:
				// Success - afterEval was called
			case <-time.After(5 * time.Second):
				t.Fatal("afterEval callback was not called")
			}
		} else {
			// Just wait a bit to make sure callback isn't called
			time.Sleep(waitDuration)
		}

		// Verify callback count
		count := ctx.callCount.Load()
		if expectCallbackCalled {
			require.Equal(t, int32(1), count, "afterEval callback should have been called exactly once")
		} else {
			require.Equal(t, int32(0), count, "afterEval callback should not have been called")
		}
	}

	t.Run("afterEval callback is called after successful evaluation", func(t *testing.T) {
		ctx := setup(t, defaultSetupConfig)
		runTest(t, ctx, true)
	})

	t.Run("afterEval callback is called even when evaluation produces errors", func(t *testing.T) {
		ctx := setup(t, setupConfig{
			queryState: eval.Error,
			isPaused:   false,
		})

		// The important part of this test is confirming the callback works
		// even with an eval.Error state, which is checked by runTest
		runTest(t, ctx, true)
	})

	t.Run("afterEval callback is called when rule is paused", func(t *testing.T) {
		ctx := setup(t, setupConfig{
			queryState: eval.Normal,
			isPaused:   true,
		})
		runTest(t, ctx, true)
	})

	t.Run("afterEval callback is called before stopping rule evaluation", func(t *testing.T) {
		ctx := setup(t, defaultSetupConfig)

		// Start the rule processing goroutine
		go func() {
			_ = ctx.process.Run()
		}()

		// Create a channel to signal when Stop is called
		stopSignalCh := make(chan struct{})

		// Send an evaluation that will be pending when we stop the rule
		now := time.Now()
		eval := &Evaluation{
			scheduledAt: now,
			rule:        ruleFrom(ctx.rule),
			folderTitle: "test-folder",
			afterEval: func() {
				// Wait until we know Stop has been called
				select {
				case <-stopSignalCh:
					// Stop was called before this callback executed
				case <-time.After(100 * time.Millisecond):
					t.Error("afterEval callback executed but Stop signal wasn't received")
				}

				ctx.callCount.Inc()
				select {
				case ctx.afterEvalCh <- struct{}{}:
				default:
					// Channel is full, which is fine for tests
				}
			},
		}
		ctx.process.Eval(eval)

		// Create a stopChan to verify rule stopping
		stopChan := make(chan struct{})
		go func() {
			// Signal that we're about to call Stop
			close(stopSignalCh)
			ctx.process.Stop(nil)
			close(stopChan)
		}()

		// Verify afterEval was called during stopping
		select {
		case <-ctx.afterEvalCh:
			// Success - afterEval was called during stopping
		case <-time.After(5 * time.Second):
			t.Fatal("afterEval callback was not called during rule stopping")
		}

		// Verify the rule stopped properly
		select {
		case <-stopChan:
			// Success - the rule stopped
		case <-time.After(5 * time.Second):
			t.Fatal("Rule did not stop in time")
		}

		// Verify callback count
		count := ctx.callCount.Load()
		require.Equal(t, int32(1), count, "afterEval callback should have been called exactly once during stopping")
	})
}

func TestRuleRoutine_GatedUntilWarmed(t *testing.T) {
	gen := models.RuleGen

	t.Run("results are not applied while the state cache is not warmed", func(t *testing.T) {
		evalAppliedChan := make(chan time.Time)
		ruleStore := newFakeRulesStore()
		instanceStore := &state.FakeInstanceStore{}
		reg := prometheus.NewPedanticRegistry()
		sch := setupScheduler(t, ruleStore, instanceStore, reg, nil, nil, nil,
			withSchedulerClock(clock.NewMock()), withStateGatingUntilWarm(time.Minute))
		sch.evalAppliedFunc = func(_ models.AlertRuleKey, tm time.Time) { evalAppliedChan <- tm }

		require.Equal(t, state.NotReady, sch.stateManager.Ready(), "manager must start not-warmed")

		rule := gen.With(withQueryForState(t, eval.Alerting)).GenerateRef()
		ruleStore.PutRule(t.Context(), rule)
		folderTitle := ruleStore.getNamespaceTitle(rule.NamespaceUID)
		factory := ruleFactoryFromScheduler(sch)
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		ruleInfo := factory.new(ctx, ruleWithFolder{rule: ruleFrom(rule), folderTitle: folderTitle})
		go func() { _ = ruleInfo.Run() }()

		ruleInfo.Eval(&Evaluation{scheduledAt: time.UnixMicro(rand.Int63()), rule: ruleFrom(rule), folderTitle: folderTitle})
		waitForTimeChannel(t, evalAppliedChan)

		orgID := fmt.Sprint(rule.OrgID)

		// The evaluation runs (giving the cache time to warm)...
		require.Equal(t, 1.0, testutil.ToFloat64(sch.metrics.EvalTotal.WithLabelValues(orgID)),
			"the rule should still be evaluated")

		// ...but its results are not applied to the cold cache: no state is produced...
		states := sch.stateManager.GetStatesForRuleUID(t.Context(), rule.OrgID, rule.UID)
		require.Empty(t, states, "no state should be produced while gated")

		// ...and the skipped processing is counted with the not-warmed reason.
		require.Equal(t, 1.0, testutil.ToFloat64(
			sch.metrics.EvaluationMissed.WithLabelValues(orgID, rule.Title, "state_not_warmed")))
	})
}

func blankRuleForTests(ctx context.Context, key models.AlertRuleKey) *alertRule {
	managerCfg := state.ManagerCfg{
		Clock:     clock.NewMock(),
		Historian: &state.FakeHistorian{},
		Log:       log.NewNopLogger(),
	}
	st := state.NewManager(managerCfg, state.NewNoopPersister())
	// Create a minimal rule from the key
	rule := &models.AlertRule{
		OrgID: key.OrgID,
		UID:   key.UID,
	}
	rf := ruleWithFolder{rule: ruleFrom(rule), folderTitle: ""}
	return newAlertRule(ctx, rf, nil, false, RetryConfig{}, nil, st, nil, nil, nil, log.NewNopLogger(), nil, featuremgmt.WithFeatures(), nil, nil)
}

func TestAlertRuleShutdownPreservesStateForFinalSync(t *testing.T) {
	for _, stoppedBeforeSync := range []int{0, 1, 2} {
		t.Run(fmt.Sprintf("%d_rules_stopped_before_sync", stoppedBeforeSync), func(t *testing.T) {
			store := &state.FakeInstanceStore{}
			clk := clock.New()
			cfg := state.ManagerCfg{
				InstanceStore: store,
				Clock:         clk,
				Log:           log.NewNopLogger(),
				Metrics:       metrics.NewNGAlert(prometheus.NewRegistry()).GetStateMetrics(),
				Tracer:        tracing.InitializeTracerForTest(),
				Images:        &state.NoopImageService{},
			}
			t.Cleanup(func() {
				require.NoError(t, cfg.Tracer.(*tracing.TracingService).GetTracerProvider().Shutdown(context.Background()))
			})
			persister := state.NewAsyncRuleStatePersister(cfg.Log, clk, time.Hour, cfg)
			manager := state.NewManager(cfg, persister)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			var routines []*alertRule
			expected := make(map[string]*state.State)
			for _, evalState := range []eval.State{eval.Pending, eval.Alerting} {
				rule := models.RuleGen.With(withQueryForState(t, evalState)).GenerateRef()
				_, err := manager.ProcessEvalResults(ctx, clk.Now(), ruleFrom(rule), eval.Results{{
					State:       eval.Alerting,
					EvaluatedAt: clk.Now(),
				}}, nil, nil)
				require.NoError(t, err)
				states := manager.GetStatesForRuleUID(ctx, rule.OrgID, rule.UID)
				require.Len(t, states, 1)
				require.Equal(t, evalState, states[0].State)
				expected[rule.UID] = states[0]

				routine := blankRuleForTests(ctx, rule.GetKey())
				routine.stateManager = manager
				routines = append(routines, routine)
			}

			cancel()
			// Force the shutdown interleavings without relying on goroutine scheduling.
			for _, routine := range routines[:stoppedBeforeSync] {
				require.NoError(t, routine.Run())
			}
			require.NoError(t, manager.Run(ctx))
			for _, routine := range routines[stoppedBeforeSync:] {
				require.NoError(t, routine.Run())
			}

			saved := store.RecordedOps()
			require.Len(t, saved, len(expected), "the final sync must preserve both rules")
			for _, op := range saved {
				instance := op.(models.AlertInstance)
				previous, ok := expected[instance.RuleUID]
				require.True(t, ok)
				require.Equal(t, models.InstanceStateType(previous.State.String()), instance.CurrentState)
				require.Equal(t, previous.StartsAt, instance.CurrentStateSince)
				delete(expected, instance.RuleUID)
			}
		})
	}
}

func TestRuleRoutine(t *testing.T) {
	gen := models.RuleGen
	createSchedule := func(
		t *testing.T,
		evalAppliedChan chan time.Time,
		senderMock *SyncAlertsSenderMock,
		clk clock.Clock,
	) (*schedule, *fakeRulesStore, *state.FakeInstanceStore, prometheus.Gatherer) {
		ruleStore := newFakeRulesStore()
		instanceStore := &state.FakeInstanceStore{}

		registry := prometheus.NewPedanticRegistry()
		sch := setupScheduler(t, ruleStore, instanceStore, registry, senderMock, nil, nil, withSchedulerClock(clk))
		sch.evalAppliedFunc = func(key models.AlertRuleKey, t time.Time) {
			evalAppliedChan <- t
		}
		return sch, ruleStore, instanceStore, registry
	}

	// normal states do not include NoData and Error because currently it is not possible to perform any sensible test
	normalStates := []eval.State{eval.Normal, eval.Alerting, eval.Pending}
	allStates := [...]eval.State{eval.Normal, eval.Alerting, eval.Pending, eval.NoData, eval.Error}

	for _, evalState := range normalStates {
		// TODO rewrite when we are able to mock/fake state manager
		t.Run(fmt.Sprintf("when rule evaluation happens (evaluation state %s)", evalState), func(t *testing.T) {
			evalAppliedChan := make(chan time.Time)
			sch, ruleStore, instanceStore, reg := createSchedule(t, evalAppliedChan, nil, clock.NewMock())

			rule := gen.With(withQueryForState(t, evalState)).GenerateRef()
			ruleStore.PutRule(t.Context(), rule)
			folderTitle := ruleStore.getNamespaceTitle(rule.NamespaceUID)
			factory := ruleFactoryFromScheduler(sch)
			ctx, cancel := context.WithCancel(t.Context())
			t.Cleanup(cancel)
			ruleInfo := factory.new(ctx, ruleWithFolder{rule: ruleFrom(rule), folderTitle: folderTitle})
			go func() {
				_ = ruleInfo.Run()
			}()

			expectedTime := time.UnixMicro(rand.Int63())

			ruleInfo.Eval(&Evaluation{
				scheduledAt: expectedTime,
				rule:        ruleFrom(rule),
				folderTitle: folderTitle,
			})

			actualTime := waitForTimeChannel(t, evalAppliedChan)
			require.Equal(t, expectedTime, actualTime)

			t.Run("it should add extra labels", func(t *testing.T) {
				states := sch.stateManager.GetStatesForRuleUID(t.Context(), rule.OrgID, rule.UID)
				for _, s := range states {
					assert.Equal(t, rule.UID, s.Labels[alertingModels.RuleUIDLabel])
					assert.Equal(t, rule.NamespaceUID, s.Labels[alertingModels.NamespaceUIDLabel])
					assert.Equal(t, rule.Title, s.Labels[prometheusModel.AlertNameLabel])
					assert.Equal(t, folderTitle, s.Labels[models.FolderTitleLabel])
				}
			})

			t.Run("it should process evaluation results via state manager", func(t *testing.T) {
				// TODO rewrite when we are able to mock/fake state manager
				states := sch.stateManager.GetStatesForRuleUID(t.Context(), rule.OrgID, rule.UID)
				require.Len(t, states, 1)
				s := states[0]
				require.Equal(t, rule.UID, s.AlertRuleUID)
				require.NotNil(t, s.LatestResult)
				var expectedStatus = evalState
				if evalState == eval.Pending {
					expectedStatus = eval.Alerting
				}
				require.Equal(t, expectedStatus.String(), s.LatestResult.EvaluationState.String())
				require.Equal(t, expectedTime, s.LatestResult.EvaluationTime)
			})
			t.Run("it should save alert instances to storage", func(t *testing.T) {
				// TODO rewrite when we are able to mock/fake state manager
				states := sch.stateManager.GetStatesForRuleUID(t.Context(), rule.OrgID, rule.UID)
				require.Len(t, states, 1)
				s := states[0]

				var cmd *models.AlertInstance
				for _, op := range instanceStore.RecordedOps() {
					switch q := op.(type) {
					case models.AlertInstance:
						cmd = &q
					}
					if cmd != nil {
						break
					}
				}

				require.NotNil(t, cmd)
				t.Logf("Saved alert instances: %v", cmd)
				require.Equal(t, rule.OrgID, cmd.RuleOrgID)
				require.Equal(t, expectedTime, cmd.LastEvalTime)
				require.Equal(t, rule.UID, cmd.RuleUID)
				require.Equal(t, evalState.String(), string(cmd.CurrentState))
				require.Equal(t, s.Labels, data.Labels(cmd.Labels))
			})

			t.Run("status should accurately reflect latest evaluation", func(t *testing.T) {
				states := sch.stateManager.GetStatesForRuleUID(t.Context(), rule.OrgID, rule.UID)
				require.NotEmpty(t, states)

				status := ruleInfo.Status()
				require.Equal(t, "ok", status.Health)
				require.Nil(t, status.LastError)
				require.Equal(t, states[0].LastEvaluationTime, status.EvaluationTimestamp)
				require.Equal(t, states[0].EvaluationDuration, status.EvaluationDuration)
			})

			t.Run("it reports metrics", func(t *testing.T) {
				// Only the two retry delays contribute to evaluation duration.
				expectedMetric := fmt.Sprintf(
					`# HELP grafana_alerting_rule_evaluation_duration_seconds The time to evaluate a rule.
        	            	# TYPE grafana_alerting_rule_evaluation_duration_seconds histogram
        	            	grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="0.01"} 1
        	            	grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="0.1"} 1
        	            	grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="0.5"} 1
        	            	grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="1"} 1
        	            	grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="5"} 1
        	            	grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="10"} 1
        	            	grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="15"} 1
        	            	grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="30"} 1
							grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="60"} 1
							grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="120"} 1
							grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="180"} 1
							grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="240"} 1
							grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="300"} 1
        	            	grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="+Inf"} 1
        	            	grafana_alerting_rule_evaluation_duration_seconds_sum{org="%[1]d"} 0
        	            	grafana_alerting_rule_evaluation_duration_seconds_count{org="%[1]d"} 1
							# HELP grafana_alerting_rule_evaluation_failures_total The total number of rule evaluation failures.
        	            	# TYPE grafana_alerting_rule_evaluation_failures_total counter
        	            	grafana_alerting_rule_evaluation_failures_total{org="%[1]d"} 0
        	            	# HELP grafana_alerting_rule_evaluations_total The total number of rule evaluations.
        	            	# TYPE grafana_alerting_rule_evaluations_total counter
        	            	grafana_alerting_rule_evaluations_total{org="%[1]d"} 1
        	            	# HELP grafana_alerting_rule_evaluation_attempt_failures_total The total number of rule evaluation attempt failures.
        	            	# TYPE grafana_alerting_rule_evaluation_attempt_failures_total counter
        	            	grafana_alerting_rule_evaluation_attempt_failures_total{org="%[1]d"} 0
        	            	# HELP grafana_alerting_rule_evaluation_attempts_total The total number of rule evaluation attempts.
        	            	# TYPE grafana_alerting_rule_evaluation_attempts_total counter
        	            	grafana_alerting_rule_evaluation_attempts_total{org="%[1]d"} 1

							# HELP grafana_alerting_rule_process_evaluation_duration_seconds The time to process the evaluation results for a rule.
							# TYPE grafana_alerting_rule_process_evaluation_duration_seconds histogram
							grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="0.01"} 1
							grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="0.1"} 1
							grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="0.5"} 1
							grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="1"} 1
							grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="5"} 1
							grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="10"} 1
							grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="15"} 1
							grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="30"} 1
							grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="60"} 1
							grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="120"} 1
							grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="180"} 1
							grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="240"} 1
							grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="300"} 1
							grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="+Inf"} 1
							grafana_alerting_rule_process_evaluation_duration_seconds_sum{org="%[1]d"} 0
							grafana_alerting_rule_process_evaluation_duration_seconds_count{org="%[1]d"} 1
							# HELP grafana_alerting_rule_send_alerts_duration_seconds The time to send the alerts to Alertmanager.
							# TYPE grafana_alerting_rule_send_alerts_duration_seconds histogram
							grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="0.01"} 1
							grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="0.1"} 1
							grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="0.5"} 1
							grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="1"} 1
							grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="5"} 1
							grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="10"} 1
							grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="15"} 1
							grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="30"} 1
							grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="60"} 1
							grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="120"} 1
							grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="180"} 1
							grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="240"} 1
							grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="300"} 1
							grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="+Inf"} 1
							grafana_alerting_rule_send_alerts_duration_seconds_sum{org="%[1]d"} 0
							grafana_alerting_rule_send_alerts_duration_seconds_count{org="%[1]d"} 1
				`, rule.OrgID)

				err := testutil.GatherAndCompare(reg, bytes.NewBufferString(expectedMetric),
					"grafana_alerting_rule_evaluation_duration_seconds",
					"grafana_alerting_rule_evaluations_total",
					"grafana_alerting_rule_evaluation_failures_total",
					"grafana_alerting_rule_evaluation_attempts_total",
					"grafana_alerting_rule_evaluation_attempt_failures_total",
					"grafana_alerting_rule_process_evaluation_duration_seconds",
					"grafana_alerting_rule_send_alerts_duration_seconds")
				require.NoError(t, err)
			})
		})
	}

	t.Run("should exit", func(t *testing.T) {
		rule := gen.With(withQueryForState(t, eval.Alerting)).GenerateRef()
		genEvalResults := func(now time.Time) eval.Results {
			return eval.GenerateResults(
				rand.Intn(5)+1,
				eval.ResultGen(
					eval.WithEvaluatedAt(now),
					// State should be alerting to test resolved notifications in some cases.
					// When the alert rule is firing and is deleted, we should send
					// resolved notifications.
					eval.WithState(eval.Alerting),
				),
			)
		}

		t.Run("and preserve the state if parent context is cancelled", func(t *testing.T) {
			stoppedChan := make(chan error)
			sender := NewSyncAlertsSenderMock()
			sch, _, _, _ := createSchedule(t, make(chan time.Time, 1), sender, clock.NewMock())

			_, _ = sch.stateManager.ProcessEvalResults(t.Context(), sch.clock.Now(), ruleFrom(rule), genEvalResults(sch.clock.Now()), nil, nil)
			expectedStates := sch.stateManager.GetStatesForRuleUID(t.Context(), rule.OrgID, rule.UID)
			require.NotEmpty(t, expectedStates)

			factory := ruleFactoryFromScheduler(sch)
			ctx, cancel := context.WithCancel(t.Context())
			folderTitle := ""
			ruleInfo := factory.new(ctx, ruleWithFolder{rule: ruleFrom(rule), folderTitle: folderTitle})
			go func() {
				err := ruleInfo.Run()
				stoppedChan <- err
			}()

			cancel()
			err := waitForErrChannel(t, stoppedChan)
			require.NoError(t, err)
			require.ElementsMatch(t, expectedStates, sch.stateManager.GetStatesForRuleUID(t.Context(), rule.OrgID, rule.UID))
			sender.AssertNotCalled(t, "Send")
		})

		for _, stopReason := range []error{nil, errRuleRestarted, errors.New("some reason")} {
			t.Run(fmt.Sprintf("and clean up the state without sending notifications for stop reason %v", stopReason), func(t *testing.T) {
				stoppedChan := make(chan error)
				sender := NewSyncAlertsSenderMock()
				sch, _, _, _ := createSchedule(t, make(chan time.Time, 1), sender, clock.NewMock())

				_, _ = sch.stateManager.ProcessEvalResults(t.Context(), sch.clock.Now(), ruleFrom(rule), genEvalResults(sch.clock.Now()), nil, nil)
				require.NotEmpty(t, sch.stateManager.GetStatesForRuleUID(t.Context(), rule.OrgID, rule.UID))

				factory := ruleFactoryFromScheduler(sch)
				ruleInfo := factory.new(t.Context(), ruleWithFolder{rule: ruleFrom(rule), folderTitle: ""})
				go func() {
					err := ruleInfo.Run()
					stoppedChan <- err
				}()

				ruleInfo.Stop(stopReason)
				err := waitForErrChannel(t, stoppedChan)
				require.NoError(t, err)

				require.Empty(t, sch.stateManager.GetStatesForRuleUID(t.Context(), rule.OrgID, rule.UID))
				sender.AssertNotCalled(t, "Send")
			})
		}

		t.Run("and send resolved notifications if errRuleDeleted is the reason for stopping", func(t *testing.T) {
			stoppedChan := make(chan error)
			sender := NewSyncAlertsSenderMock()
			sender.EXPECT().Send(mock.Anything, mock.Anything, mock.Anything).Times(1)
			sch, _, _, _ := createSchedule(t, make(chan time.Time, 1), sender, clock.NewMock())

			_, _ = sch.stateManager.ProcessEvalResults(t.Context(), sch.clock.Now(), ruleFrom(rule), genEvalResults(sch.clock.Now()), nil, nil)
			require.NotEmpty(t, sch.stateManager.GetStatesForRuleUID(t.Context(), rule.OrgID, rule.UID))

			factory := ruleFactoryFromScheduler(sch)
			ruleInfo := factory.new(t.Context(), ruleWithFolder{rule: ruleFrom(rule), folderTitle: ""})
			go func() {
				err := ruleInfo.Run()
				stoppedChan <- err
			}()

			ruleInfo.Stop(errRuleDeleted)
			err := waitForErrChannel(t, stoppedChan)
			require.NoError(t, err)

			require.Empty(t, sch.stateManager.GetStatesForRuleUID(t.Context(), rule.OrgID, rule.UID))
			sender.AssertExpectations(t)
		})

		t.Run("and clean up deleted state if parent context is cancelled before Run", func(t *testing.T) {
			sender := NewSyncAlertsSenderMock()
			sender.EXPECT().Send(mock.Anything, mock.Anything, mock.Anything).Times(1)
			sch, _, _, _ := createSchedule(t, make(chan time.Time, 1), sender, clock.NewMock())

			_, _ = sch.stateManager.ProcessEvalResults(t.Context(), sch.clock.Now(), ruleFrom(rule), genEvalResults(sch.clock.Now()), nil, nil)
			expectedStates := sch.stateManager.GetStatesForRuleUID(t.Context(), rule.OrgID, rule.UID)
			require.NotEmpty(t, expectedStates)

			factory := ruleFactoryFromScheduler(sch)
			ctx, cancel := context.WithCancel(t.Context())
			ruleInfo := factory.new(ctx, ruleWithFolder{rule: ruleFrom(rule), folderTitle: ""})
			ruleInfo.Stop(errRuleDeleted)
			cancel()

			require.NoError(t, ruleInfo.Run())
			assert.Empty(t, sch.stateManager.GetStatesForRuleUID(t.Context(), rule.OrgID, rule.UID))
			sender.AssertExpectations(t)
		})
	})

	t.Run("when a message is sent to update channel", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rule := gen.With(withQueryForState(t, eval.Normal)).GenerateRef()
			folderTitle := "folderName"

			evalAppliedChan := make(chan time.Time)

			sender := NewSyncAlertsSenderMock()
			sender.EXPECT().Send(mock.Anything, rule.GetKey(), mock.Anything).Return()

			sch, ruleStore, _, _ := createSchedule(t, evalAppliedChan, sender, clock.NewMock())
			ruleStore.PutRule(t.Context(), rule)
			sch.schedulableAlertRules.set([]*models.AlertRule{rule}, map[models.FolderKey]string{rule.GetFolderKey(): folderTitle}, nil)
			factory := ruleFactoryFromScheduler(sch)
			ctx, cancel := context.WithCancel(t.Context())
			t.Cleanup(cancel)
			ruleInfo := factory.new(ctx, ruleWithFolder{rule: ruleFrom(rule), folderTitle: folderTitle})

			go func() {
				_ = ruleInfo.Run()
			}()

			// init evaluation loop so it got the rule version
			ruleInfo.Eval(&Evaluation{
				scheduledAt: sch.clock.Now(),
				rule:        ruleFrom(rule),
				folderTitle: folderTitle,
			})

			waitForTimeChannel(t, evalAppliedChan)

			// define some state
			states := make([]*state.State, 0, len(allStates))
			for _, s := range allStates {
				for range 2 {
					states = append(states, &state.State{
						AlertRuleUID: rule.UID,
						CacheID:      data.Labels(rule.Labels).Fingerprint(),
						OrgID:        rule.OrgID,
						State:        s,
						StartsAt:     sch.clock.Now(),
						EndsAt:       sch.clock.Now().Add(time.Duration(rand.Intn(25)+5) * time.Second),
						Labels:       rule.Labels,
					})
				}
			}
			sch.stateManager.Put(states)

			states = sch.stateManager.GetStatesForRuleUID(t.Context(), rule.OrgID, rule.UID)
			expectedToBeSent := 0
			for _, s := range states {
				if s.State == eval.Normal || s.State == eval.Pending {
					continue
				}
				expectedToBeSent++
			}
			require.Greaterf(t, expectedToBeSent, 0, "State manager was expected to return at least one state that can be expired")

			{
				ruleInfo.Update(&Evaluation{rule: ruleFrom(rule), folderTitle: folderTitle})
				ruleInfo.Update(&Evaluation{rule: ruleFrom(rule), folderTitle: folderTitle}) // second time just to make sure that previous messages were handled

				actualStates := sch.stateManager.GetStatesForRuleUID(t.Context(), rule.OrgID, rule.UID)
				require.Len(t, actualStates, len(states))

				sender.AssertNotCalled(t, "Send", mock.Anything, mock.Anything)
			}

			{
				updatedRule := models.CopyRule(rule, gen.WithTitle(util.GenerateShortUID()))
				ruleInfo.Update(&Evaluation{rule: ruleFrom(updatedRule), folderTitle: folderTitle})

				// Finish processing the rule change and sending its resolved alerts before inspecting state.
				synctest.Wait()

				require.NotEmpty(t, sender.Calls())

				require.Empty(t, sch.stateManager.GetStatesForRuleUID(t.Context(), rule.OrgID, rule.UID))
				sender.AssertNumberOfCalls(t, "Send", 1)
				args, ok := sender.Calls()[0].Arguments[2].(definitions.PostableAlerts)
				require.Truef(t, ok, fmt.Sprintf("expected argument of function was supposed to be 'definitions.PostableAlerts' but got %T", sender.Calls()[0].Arguments[2]))
				require.Len(t, args.PostableAlerts, expectedToBeSent)
			}
		})
	})

	t.Run("when update is sent before first evaluation", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rule := gen.With(withQueryForState(t, eval.Normal)).GenerateRef()
			folderTitle := "folderName"

			evalAppliedChan := make(chan time.Time)

			sender := NewSyncAlertsSenderMock()
			sender.EXPECT().Send(mock.Anything, rule.GetKey(), mock.Anything).Return()

			sch, ruleStore, _, _ := createSchedule(t, evalAppliedChan, sender, clock.NewMock())
			ruleStore.PutRule(t.Context(), rule)
			sch.schedulableAlertRules.set([]*models.AlertRule{rule}, map[models.FolderKey]string{rule.GetFolderKey(): folderTitle}, nil)

			// Add state to verify it's not cleared
			states := []*state.State{
				{
					AlertRuleUID: rule.UID,
					CacheID:      data.Labels(rule.Labels).Fingerprint(),
					OrgID:        rule.OrgID,
					State:        eval.Alerting,
					StartsAt:     sch.clock.Now(),
					EndsAt:       sch.clock.Now().Add(5 * time.Second),
					Labels:       rule.Labels,
				},
			}
			sch.stateManager.Put(states)

			{
				factory := ruleFactoryFromScheduler(sch)
				ctx, cancel := context.WithCancel(t.Context())
				t.Cleanup(cancel)
				ruleInfo := factory.new(ctx, ruleWithFolder{rule: ruleFrom(rule), folderTitle: folderTitle})

				go func() {
					_ = ruleInfo.Run()
				}()

				// Send update before first evaluation - same rule, same fingerprint
				// This should not reset state since fingerprint is the same
				ruleInfo.Update(&Evaluation{rule: ruleFrom(rule), folderTitle: folderTitle})

				// Finish the unchanged-rule update before verifying that its state is retained.
				synctest.Wait()

				actualStates := sch.stateManager.GetStatesForRuleUID(t.Context(), rule.OrgID, rule.UID)
				require.NotEmpty(t, actualStates)
			}

			{
				// Re-add state for this test
				sch.stateManager.Put(states)

				sender := NewSyncAlertsSenderMock()
				sender.EXPECT().Send(mock.Anything, rule.GetKey(), mock.Anything).Return()

				sch2, ruleStore2, _, _ := createSchedule(t, make(chan time.Time, 1), sender, clock.NewMock())
				ruleStore2.PutRule(t.Context(), rule)
				sch2.schedulableAlertRules.set([]*models.AlertRule{rule}, map[models.FolderKey]string{rule.GetFolderKey(): folderTitle}, nil)
				sch2.stateManager.Put(states)

				factory := ruleFactoryFromScheduler(sch2)
				ctx, cancel := context.WithCancel(t.Context())
				t.Cleanup(cancel)
				ruleInfo := factory.new(ctx, ruleWithFolder{rule: ruleFrom(rule), folderTitle: folderTitle})

				go func() {
					_ = ruleInfo.Run()
				}()

				// Send update before first eval, with a changed alert rule title.
				// This should reset state and send resolved alerts
				updatedRule := models.CopyRule(rule, gen.WithTitle(util.GenerateShortUID()))
				ruleInfo.Update(&Evaluation{rule: ruleFrom(updatedRule), folderTitle: folderTitle})

				// Wait for sender to be called (which happens when state is cleared and resolved alerts are sent)

				// Finish processing the rule change and sending its resolved alerts before inspecting state.
				synctest.Wait()

				require.NotEmpty(t, sender.Calls())

				// State should be cleared because fingerprint changed
				actualStates := sch2.stateManager.GetStatesForRuleUID(t.Context(), rule.OrgID, rule.UID)
				require.Empty(t, actualStates)
			}
		})
	})

	t.Run("paused rule should reset state on first evaluation", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rule := gen.With(withQueryForState(t, eval.Normal)).GenerateRef()
			rule.IsPaused = true
			folderTitle := "folderName"

			sender := NewSyncAlertsSenderMock()
			sender.EXPECT().Send(mock.Anything, rule.GetKey(), mock.Anything).Return()

			sch, ruleStore, _, _ := createSchedule(t, make(chan time.Time, 1), sender, clock.NewMock())
			ruleStore.PutRule(t.Context(), rule)
			sch.schedulableAlertRules.set([]*models.AlertRule{rule}, map[models.FolderKey]string{rule.GetFolderKey(): folderTitle}, nil)

			states := []*state.State{
				{
					AlertRuleUID: rule.UID,
					CacheID:      data.Labels(rule.Labels).Fingerprint(),
					OrgID:        rule.OrgID,
					State:        eval.Alerting,
					StartsAt:     sch.clock.Now(),
					EndsAt:       sch.clock.Now().Add(5 * time.Second),
					Labels:       rule.Labels,
				},
			}
			sch.stateManager.Put(states)
			require.NotEmpty(t, sch.stateManager.GetStatesForRuleUID(t.Context(), rule.OrgID, rule.UID))

			factory := ruleFactoryFromScheduler(sch)
			ctx, cancel := context.WithCancel(t.Context())
			t.Cleanup(cancel)
			ruleInfo := factory.new(ctx, ruleWithFolder{rule: ruleFrom(rule), folderTitle: folderTitle})

			go func() {
				_ = ruleInfo.Run()
			}()

			ruleInfo.Eval(&Evaluation{
				scheduledAt: sch.clock.Now(),
				rule:        ruleFrom(rule),
				folderTitle: folderTitle,
			})

			// Finish processing the rule change and sending its resolved alerts before inspecting state.
			synctest.Wait()

			require.NotEmpty(t, sender.Calls())

			actualStates := sch.stateManager.GetStatesForRuleUID(t.Context(), rule.OrgID, rule.UID)
			require.Empty(t, actualStates)
		})
	})

	t.Run("when evaluation fails", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rule := gen.With(withQueryForState(t, eval.Error)).GenerateRef()
			rule.ExecErrState = models.ErrorErrState

			evalAppliedChan := make(chan time.Time)

			sender := NewSyncAlertsSenderMock()
			sender.EXPECT().Send(mock.Anything, rule.GetKey(), mock.Anything).Return()

			clk := clock.New()
			sch, ruleStore, _, reg := createSchedule(t, evalAppliedChan, sender, clk)
			sch.retryConfig = RetryConfig{
				MaxAttempts:         3,
				InitialRetryDelay:   1 * time.Second,
				MaxRetryDelay:       1 * time.Second,
				RandomizationFactor: 0,
			}
			ruleStore.PutRule(t.Context(), rule)

			factory := newRuleFactory(
				sch.appURL,
				sch.disableGrafanaFolder,
				sch.retryConfig,
				sch.alertsSender,
				sch.stateManager,
				sch.evaluatorFactory,
				sch.clock,
				sch.rrCfg,
				sch.metrics,
				sch.log,
				sch.tracer,
				sch.featureToggles,
				sch.recordingWriter,
				sch.recordingRulePluginOriginFilter,
				sch.seriesBudget,
				sch.evalAppliedFunc,
				sch.stopAppliedFunc,
			)

			ctx, cancel := context.WithCancel(t.Context())
			t.Cleanup(cancel)
			ruleInfo := factory.new(ctx, ruleWithFolder{rule: ruleFrom(rule), folderTitle: ""})

			go func() {
				_ = ruleInfo.Run()
			}()

			ruleInfo.Eval(&Evaluation{
				scheduledAt: sch.clock.Now(),
				rule:        ruleFrom(rule),
			})

			// Finish the first failed evaluation and register its retry timer.
			synctest.Wait()

			// Exhaust the two one-second retry delays before observing the completed evaluation.
			synctest.Sleep(2 * time.Second)

			<-evalAppliedChan

			{
				// Only the two retry delays contribute to evaluation duration.
				expectedMetric := fmt.Sprintf(
					`# HELP grafana_alerting_rule_evaluation_duration_seconds The time to evaluate a rule.
        	            # TYPE grafana_alerting_rule_evaluation_duration_seconds histogram
        	            grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="0.01"} 0
        	            grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="0.1"} 0
        	            grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="0.5"} 0
        	            grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="1"} 0
        	            grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="5"} 1
        	            grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="10"} 1
        	            grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="15"} 1
        	            grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="30"} 1
						grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="60"} 1
						grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="120"} 1
						grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="180"} 1
						grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="240"} 1
						grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="300"} 1
        	            grafana_alerting_rule_evaluation_duration_seconds_bucket{org="%[1]d",le="+Inf"} 1
        	            grafana_alerting_rule_evaluation_duration_seconds_sum{org="%[1]d"} 2
        	            grafana_alerting_rule_evaluation_duration_seconds_count{org="%[1]d"} 1
						# HELP grafana_alerting_rule_evaluation_failures_total The total number of rule evaluation failures.
        	            # TYPE grafana_alerting_rule_evaluation_failures_total counter
        	            grafana_alerting_rule_evaluation_failures_total{org="%[1]d"} 1
        	            # HELP grafana_alerting_rule_evaluations_total The total number of rule evaluations.
        	            # TYPE grafana_alerting_rule_evaluations_total counter
        	            grafana_alerting_rule_evaluations_total{org="%[1]d"} 1
        	            # HELP grafana_alerting_rule_evaluation_attempt_failures_total The total number of rule evaluation attempt failures.
        	            # TYPE grafana_alerting_rule_evaluation_attempt_failures_total counter
        	            grafana_alerting_rule_evaluation_attempt_failures_total{org="%[1]d"} 3
        	            # HELP grafana_alerting_rule_evaluation_attempts_total The total number of rule evaluation attempts.
        	            # TYPE grafana_alerting_rule_evaluation_attempts_total counter
        	            grafana_alerting_rule_evaluation_attempts_total{org="%[1]d"} 3
						# HELP grafana_alerting_rule_process_evaluation_duration_seconds The time to process the evaluation results for a rule.
						# TYPE grafana_alerting_rule_process_evaluation_duration_seconds histogram
						grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="0.01"} 1
						grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="0.1"} 1
						grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="0.5"} 1
						grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="1"} 1
						grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="5"} 1
						grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="10"} 1
						grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="15"} 1
						grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="30"} 1
						grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="60"} 1
						grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="120"} 1
						grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="180"} 1
						grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="240"} 1
						grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="300"} 1
						grafana_alerting_rule_process_evaluation_duration_seconds_bucket{org="%[1]d",le="+Inf"} 1
						grafana_alerting_rule_process_evaluation_duration_seconds_sum{org="%[1]d"} 0
						grafana_alerting_rule_process_evaluation_duration_seconds_count{org="%[1]d"} 1
						# HELP grafana_alerting_rule_send_alerts_duration_seconds The time to send the alerts to Alertmanager.
						# TYPE grafana_alerting_rule_send_alerts_duration_seconds histogram
						grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="0.01"} 1
						grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="0.1"} 1
						grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="0.5"} 1
						grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="1"} 1
						grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="5"} 1
						grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="10"} 1
						grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="15"} 1
						grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="30"} 1
						grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="60"} 1
						grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="120"} 1
						grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="180"} 1
						grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="240"} 1
						grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="300"} 1
						grafana_alerting_rule_send_alerts_duration_seconds_bucket{org="%[1]d",le="+Inf"} 1
						grafana_alerting_rule_send_alerts_duration_seconds_sum{org="%[1]d"} 0
						grafana_alerting_rule_send_alerts_duration_seconds_count{org="%[1]d"} 1
				`, rule.OrgID)

				err := testutil.GatherAndCompare(reg, bytes.NewBufferString(expectedMetric),
					"grafana_alerting_rule_evaluation_duration_seconds",
					"grafana_alerting_rule_evaluations_total",
					"grafana_alerting_rule_evaluation_failures_total",
					"grafana_alerting_rule_evaluation_attempts_total",
					"grafana_alerting_rule_evaluation_attempt_failures_total",
					"grafana_alerting_rule_process_evaluation_duration_seconds",
					"grafana_alerting_rule_send_alerts_duration_seconds")
				require.NoError(t, err)
			}

			{
				sender.AssertNumberOfCalls(t, "Send", 1)
				args, ok := sender.Calls()[0].Arguments[2].(definitions.PostableAlerts)
				require.Truef(t, ok, fmt.Sprintf("expected argument of function was supposed to be 'definitions.PostableAlerts' but got %T", sender.Calls()[0].Arguments[2]))
				assert.Len(t, args.PostableAlerts, 1)
				assert.Equal(t, state.ErrorAlertName, args.PostableAlerts[0].Labels[prometheusModel.AlertNameLabel])
			}

			{
				status := ruleInfo.Status()
				require.Equal(t, "error", status.Health)
				require.NotNil(t, status.LastError, "expected status to carry the latest evaluation error")
				require.Contains(t, status.LastError.Error(), "cannot reference itself")
				require.Equal(t, time.Now().Add(-2*time.Second).UTC(), status.EvaluationTimestamp.UTC())
				require.Equal(t, time.Duration(0), status.EvaluationDuration)
			}
		})
	})

	t.Run("when there are alerts that should be firing", func(t *testing.T) {
		t.Run("it should call sender", func(t *testing.T) {
			// eval.Alerting makes state manager to create notifications for alertmanagers
			rule := gen.With(withQueryForState(t, eval.Alerting)).GenerateRef()

			evalAppliedChan := make(chan time.Time)

			sender := NewSyncAlertsSenderMock()
			sender.EXPECT().Send(mock.Anything, rule.GetKey(), mock.Anything).Return()

			sch, ruleStore, _, _ := createSchedule(t, evalAppliedChan, sender, clock.NewMock())
			ruleStore.PutRule(t.Context(), rule)
			factory := ruleFactoryFromScheduler(sch)
			ctx, cancel := context.WithCancel(t.Context())
			t.Cleanup(cancel)
			ruleInfo := factory.new(ctx, ruleWithFolder{rule: ruleFrom(rule), folderTitle: ""})

			go func() {
				_ = ruleInfo.Run()
			}()

			ruleInfo.Eval(&Evaluation{
				scheduledAt: sch.clock.Now(),
				rule:        ruleFrom(rule),
			})

			waitForTimeChannel(t, evalAppliedChan)

			sender.AssertNumberOfCalls(t, "Send", 1)
			args, ok := sender.Calls()[0].Arguments[2].(definitions.PostableAlerts)
			require.Truef(t, ok, fmt.Sprintf("expected argument of function was supposed to be 'definitions.PostableAlerts' but got %T", sender.Calls()[0].Arguments[2]))

			require.Len(t, args.PostableAlerts, 1)
		})
	})

	t.Run("when there are no alerts to send it should not call notifiers", func(t *testing.T) {
		rule := gen.With(withQueryForState(t, eval.Normal)).GenerateRef()

		evalAppliedChan := make(chan time.Time)

		sender := NewSyncAlertsSenderMock()
		sender.EXPECT().Send(mock.Anything, rule.GetKey(), mock.Anything).Return()

		sch, ruleStore, _, _ := createSchedule(t, evalAppliedChan, sender, clock.NewMock())
		ruleStore.PutRule(t.Context(), rule)
		factory := ruleFactoryFromScheduler(sch)
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		ruleInfo := factory.new(ctx, ruleWithFolder{rule: ruleFrom(rule), folderTitle: ""})

		go func() {
			_ = ruleInfo.Run()
		}()

		ruleInfo.Eval(&Evaluation{
			scheduledAt: sch.clock.Now(),
			rule:        ruleFrom(rule),
		})

		waitForTimeChannel(t, evalAppliedChan)

		sender.AssertNotCalled(t, "Send", mock.Anything, mock.Anything)

		require.NotEmpty(t, sch.stateManager.GetStatesForRuleUID(t.Context(), rule.OrgID, rule.UID))
	})

	t.Run("when there are resolved alerts they should keep sending until retention period is over", func(t *testing.T) {
		rule := gen.With(
			withQueryForState(t, eval.Normal),
			models.RuleMuts.WithInterval(time.Second),
			models.RuleMuts.WithKeepFiringFor(0),
		).GenerateRef()

		evalAppliedChan := make(chan time.Time)

		sender := NewSyncAlertsSenderMock()
		sender.EXPECT().Send(mock.Anything, rule.GetKey(), mock.Anything).Return()

		sch, ruleStore, _, _ := createSchedule(t, evalAppliedChan, sender, clock.NewMock())
		sch.stateManager.ResolvedRetention = 4 * time.Second
		sch.stateManager.ResendDelay = 2 * time.Second
		sch.stateManager.Put([]*state.State{
			stateForRule(rule, sch.clock.Now(), eval.Alerting), // Add existing Alerting state so evals will resolve.
		})

		ruleStore.PutRule(t.Context(), rule)
		factory := ruleFactoryFromScheduler(sch)
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		ruleInfo := factory.new(ctx, ruleWithFolder{rule: ruleFrom(rule), folderTitle: ""})

		go func() {
			_ = ruleInfo.Run()
		}()

		// Evaluate 10 times:
		// 1. Send resolve #1.
		// 2. 2s resend delay.
		// 3. Send resolve #2.
		// 4. 2s resend delay.
		// 5. Send resolve #3.
		// 6. No more sends, 4s retention period is over.
		expectedResolves := map[time.Time]struct{}{
			sch.clock.Now().Add(1 * time.Second): {},
			sch.clock.Now().Add(3 * time.Second): {},
			sch.clock.Now().Add(5 * time.Second): {},
		}
		calls := 0
		for i := 1; i < 10; i++ {
			ts := sch.clock.Now().Add(time.Duration(int64(i)*rule.IntervalSeconds) * time.Second)
			ruleInfo.Eval(&Evaluation{
				scheduledAt: ts,
				rule:        ruleFrom(rule),
			})
			waitForTimeChannel(t, evalAppliedChan)

			if _, ok := expectedResolves[ts]; ok {
				calls++
				prevCallAlerts, ok := sender.Calls()[calls-1].Arguments[2].(definitions.PostableAlerts)
				assert.Truef(t, ok, fmt.Sprintf("expected argument of function was supposed to be 'definitions.PostableAlerts' but got %T", sender.Calls()[calls-1].Arguments[2]))
				assert.Len(t, prevCallAlerts.PostableAlerts, 1)
			}
			sender.AssertNumberOfCalls(t, "Send", calls)
		}
	})
}

func TestAlertRuleRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const maxAttempts = 3
		const backoffDuration = 10 * time.Millisecond

		ruleStore := newFakeRulesStore()
		instanceStore := &state.FakeInstanceStore{}
		reg := prometheus.NewPedanticRegistry()

		rule := models.RuleGen.With(withQueryForState(t, eval.Error)).GenerateRef()
		rule.ExecErrState = models.ErrorErrState

		sender := NewSyncAlertsSenderMock()
		sender.EXPECT().Send(mock.Anything, rule.GetKey(), mock.Anything).Return()

		// Use a real clock, since we're inside synctest!
		sch := setupScheduler(t, ruleStore, instanceStore, reg, sender, nil, nil, withSchedulerClock(clock.New()))

		// The shared setup starts separate scheduler and evaluator trace exporters that must exit with the bubble.
		schedulerTracer := sch.tracer.(*tracing.TracingService)
		evaluatorTracer := otel.GetTracerProvider().(*tracesdk.TracerProvider)
		t.Cleanup(func() {
			// The test context is canceled before cleanup; exporter shutdown needs a live context.
			assert.NoError(t, schedulerTracer.GetTracerProvider().Shutdown(context.WithoutCancel(t.Context())))
			assert.NoError(t, evaluatorTracer.Shutdown(context.WithoutCancel(t.Context())))
		})

		sch.retryConfig = RetryConfig{
			MaxAttempts:       maxAttempts,
			InitialRetryDelay: backoffDuration,
			MaxRetryDelay:     backoffDuration,
		}
		ruleInfo := ruleFactoryFromScheduler(sch).new(t.Context(), ruleWithFolder{rule: ruleFrom(rule)})
		t.Cleanup(func() { ruleInfo.Stop(nil) })
		go func() {
			assert.NoError(t, ruleInfo.Run())
		}()

		// Run the rule evaluation tick
		ruleInfo.Eval(&Evaluation{
			scheduledAt: sch.clock.Now(),
			rule:        ruleFrom(rule),
		})

		// Let the first failed attempt finish and install its retry timer before checking metrics.
		synctest.Wait()

		compareMetrics := func(t *testing.T, attempts int) {
			t.Helper()

			expectedMetrics := fmt.Sprintf(
				`# HELP grafana_alerting_rule_evaluation_attempts_total The total number of rule evaluation attempts.
				# TYPE grafana_alerting_rule_evaluation_attempts_total counter
				grafana_alerting_rule_evaluation_attempts_total{org="%[1]d"} %[2]d
				# HELP grafana_alerting_rule_evaluation_attempt_failures_total The total number of rule evaluation attempt failures.
				# TYPE grafana_alerting_rule_evaluation_attempt_failures_total counter
				grafana_alerting_rule_evaluation_attempt_failures_total{org="%[1]d"} %[2]d
				# HELP grafana_alerting_rule_evaluations_total The total number of rule evaluations.
				# TYPE grafana_alerting_rule_evaluations_total counter
				grafana_alerting_rule_evaluations_total{org="%[1]d"} 1
				`, rule.OrgID, attempts)

			require.NoError(t, testutil.GatherAndCompare(
				reg,
				bytes.NewBufferString(expectedMetrics),
				"grafana_alerting_rule_evaluations_total",
				"grafana_alerting_rule_evaluation_attempts_total",
				"grafana_alerting_rule_evaluation_attempt_failures_total",
			))
		}

		compareMetrics(t, 1)

		for attempt := 2; attempt <= maxAttempts; attempt++ {
			// Expire the backoff and let the retry finish before checking its metrics.
			synctest.Sleep(backoffDuration)

			compareMetrics(t, attempt)
		}

		// Advance beyond further backoffs and let any unexpected fourth attempt finish before checking.
		synctest.Sleep(backoffDuration * 10)

		compareMetrics(t, maxAttempts)
	})
}

func ruleFactoryFromScheduler(sch *schedule) ruleFactory {
	return newRuleFactory(
		sch.appURL,
		sch.disableGrafanaFolder,
		sch.retryConfig,
		sch.alertsSender,
		sch.stateManager,
		sch.evaluatorFactory,
		sch.clock,
		sch.rrCfg,
		sch.metrics,
		sch.log,
		sch.tracer,
		sch.featureToggles,
		sch.recordingWriter,
		sch.recordingRulePluginOriginFilter,
		sch.seriesBudget,
		sch.evalAppliedFunc,
		sch.stopAppliedFunc,
	)
}

func stateForRule(rule *models.AlertRule, ts time.Time, evalState eval.State) *state.State {
	s := &state.State{
		OrgID:              rule.OrgID,
		AlertRuleUID:       rule.UID,
		CacheID:            0,
		State:              evalState,
		Annotations:        make(map[string]string),
		Labels:             make(map[string]string),
		StartsAt:           ts,
		EndsAt:             ts,
		ResolvedAt:         &ts,
		LastSentAt:         &ts,
		LastEvaluationTime: ts,
	}
	maps.Copy(s.Labels, rule.Labels)
	r := enginerule.Decode([]*models.AlertRule{rule}, nil, nil, enginerule.DecodeOptions{Features: featuremgmt.WithFeatures()})[0]
	for k, v := range state.GetRuleExtraLabels(r, "", true) {
		if _, ok := s.Labels[k]; !ok {
			s.Labels[k] = v
		}
	}
	il := models.InstanceLabels(s.Labels)
	s.Labels = data.Labels(il)
	id := il.Fingerprint()
	s.CacheID = id

	return s
}

func TestAlertRuleNoRetryOnNonRetryableError(t *testing.T) {
	gen := models.RuleGen.With(models.RuleGen.WithOrgID(123), withQueryForState(t, eval.Error))
	rule := gen.GenerateRef()
	rule.ExecErrState = models.ErrorErrState

	// The evaluator returns a deterministic, non-retryable error as the top-level
	// pipeline error, mirroring a Mimir query-limit rejection on an alert rule.
	nonRetryable := fmt.Errorf("server side expressions pipeline returned an error: %w",
		expr.MakeQueryError("A", "uid", errors.New("the query exceeded the maximum number of chunks (err-mimir-max-chunks-per-query)")))

	condMock := &eval_mocks.ConditionEvaluatorMock{}
	condMock.EXPECT().Evaluate(mock.Anything, mock.Anything).Return(nil, nonRetryable)

	evalAppliedChan := make(chan time.Time)
	sender := NewSyncAlertsSenderMock()
	sender.EXPECT().Send(mock.Anything, rule.GetKey(), mock.Anything).Return()

	ruleStore := newFakeRulesStore()
	reg := prometheus.NewPedanticRegistry()
	clk := clock.NewMock()
	sch := setupScheduler(t, ruleStore, &state.FakeInstanceStore{}, reg, sender, eval_mocks.NewEvaluatorFactory(condMock), nil, withSchedulerClock(clk))
	// MaxAttempts: 3 means that, without fail-fast classification, this rule would
	// be attempted 3 times. We assert it is attempted exactly once.
	sch.retryConfig = RetryConfig{
		MaxAttempts:         3,
		InitialRetryDelay:   1 * time.Second,
		MaxRetryDelay:       1 * time.Second,
		RandomizationFactor: 0,
	}
	sch.evalAppliedFunc = func(key models.AlertRuleKey, t time.Time) {
		evalAppliedChan <- t
	}
	ruleStore.PutRule(t.Context(), rule)

	factory := newRuleFactory(
		sch.appURL,
		sch.disableGrafanaFolder,
		sch.retryConfig,
		sch.alertsSender,
		sch.stateManager,
		sch.evaluatorFactory,
		sch.clock,
		sch.rrCfg,
		sch.metrics,
		sch.log,
		sch.tracer,
		sch.featureToggles,
		sch.recordingWriter,
		sch.recordingRulePluginOriginFilter,
		sch.seriesBudget,
		sch.evalAppliedFunc,
		sch.stopAppliedFunc,
	)

	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	ruleInfo := factory.new(ctx, ruleWithFolder{rule: ruleFrom(rule), folderTitle: ""})

	go func() {
		_ = ruleInfo.Run()
	}()

	ruleInfo.Eval(&Evaluation{
		scheduledAt: sch.clock.Now(),
		rule:        ruleFrom(rule),
	})

	waitForTimeChannel(t, evalAppliedChan)

	orgID := fmt.Sprint(rule.OrgID)
	require.Equal(t, float64(1), testutil.ToFloat64(sch.metrics.EvalAttemptTotal.WithLabelValues(orgID)),
		"a non-retryable error must be attempted exactly once, not retried")
	require.Equal(t, float64(1), testutil.ToFloat64(sch.metrics.EvalAttemptFailures.WithLabelValues(orgID)))
	require.Equal(t, float64(1), testutil.ToFloat64(sch.metrics.EvalFailures.WithLabelValues(orgID)),
		"the rule-level failure must be counted once even though retries stopped early")

	condMock.AssertNumberOfCalls(t, "Evaluate", 1)

	status := ruleInfo.Status()
	require.Equal(t, "error", status.Health)
	require.NotNil(t, status.LastError)
	require.Contains(t, status.LastError.Error(), "err-mimir-max-chunks-per-query")
}
