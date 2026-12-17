package ngalert

import (
	"context"
	"errors"
	"fmt"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/ngalert/schedule"
	alertstatus "github.com/grafana/grafana/pkg/services/ngalert/status"
)

// EvaluationCoordinator determines whether this instance should evaluate alert rules.
// In HA single-node evaluation mode, only one node in the cluster evaluates rules.
type EvaluationCoordinator interface {
	// Updates returns a channel that emits the current evaluation decision immediately,
	// then emits only when the decision changes.
	Updates(ctx context.Context) <-chan bool
}

// evaluationRunner manages alert rule evaluation lifecycle for HA single-node evaluation mode.
//
// In HA deployments with single-node evaluation enabled, only the primary node (position 0)
// evaluates alert rules. The EvaluationCoordinator monitors cluster position and signals
// when this node should start or stop evaluation:
//   - When a node becomes primary, its state cache is warmed from DB, then scheduler starts.
//   - When a node becomes secondary, evaluation stops and state cache is cleared.
//
// The scheduler is recreated on each promotion to primary.
//
// On shutdown, a primary node with a handover period leaves the cluster first and keeps
// evaluating for that period, so the next node takes over before evaluation stops here.
type evaluationRunner struct {
	ng *AlertNG

	handoverPeriod time.Duration
	leaveCluster   func()

	cancel  context.CancelFunc
	done    chan error    // Receives error on crash, closed on clean exit
	stopped chan struct{} // Closed when goroutine exits (for Stop to wait)
}

// startEvaluation starts the scheduler and state manager for alert rule evaluation.
func (r *evaluationRunner) startEvaluation(ctx context.Context) {
	if r.cancel != nil {
		return
	}

	// Warm the state manager cache from the store before starting evaluation
	// to ensure we have the latest alert rule state in memory.
	r.ng.stateManager.Warm(ctx, r.ng.store, r.ng.ruleService, r.ng.StartupInstanceReader)
	if r.ng.schedule == nil {
		r.ng.schedule = schedule.NewScheduler(r.ng.schedCfg, r.ng.stateManager)
	}

	// Detach from the parent context so that shutdown does not stop evaluation before
	// the handover finishes. Evaluation is stopped explicitly by stopEvaluation.
	schedCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	r.cancel = cancel
	r.done = make(chan error, 1)
	r.stopped = make(chan struct{})

	// Start the scheduler
	g, gCtx := errgroup.WithContext(schedCtx)
	g.Go(func() error {
		err := r.ng.schedule.Run(gCtx)
		if err == nil && gCtx.Err() == nil {
			return fmt.Errorf("scheduler stopped unexpectedly")
		}
		return err
	})

	// Start the state manager
	g.Go(func() error { return r.ng.stateManager.Run(gCtx) })

	//nolint:staticcheck // not yet migrated to OpenFeature
	if r.ng.FeatureToggles.IsEnabledGlobally(featuremgmt.FlagAlertingRuleStatusSync) {
		syncer := alertstatus.NewSyncer(
			r.ng.store,
			r.ng.stateManager,
			r.ng.schedule,
			request.GetNamespaceMapper(r.ng.Cfg),
			r.ng.Cfg.UnifiedAlerting.RuleStatusSyncInterval,
			log.New("ngalert.status.syncer"),
			r.ng.Metrics.GetStatusSyncerMetrics(),
			r.ng.clientGenerator,
			r.ng.Cfg.UnifiedAlerting.DisabledOrgs,
		)
		// Best-effort: swallow the syncer's return so it can never cancel the evaluation
		// errgroup (and thereby stop the scheduler). It still stops with gCtx on demotion.
		g.Go(func() error {
			_ = syncer.Run(gCtx)
			return nil
		})
	}

	// Wait for scheduler and state manager to finish in background.
	// Signal errors via r.done, completion via r.stopped.
	go func() {
		defer close(r.stopped)
		defer close(r.done)
		if err := g.Wait(); err != nil && !errors.Is(err, context.Canceled) {
			r.done <- err
		}
	}()
}

// stopEvaluation cancels evaluation, waits for completion, and clears state.
func (r *evaluationRunner) stopEvaluation() {
	if r.cancel == nil {
		return
	}
	r.cancel()
	<-r.stopped
	r.ng.stateManager.ClearCache()
	r.ng.schedule = nil
	r.cancel = nil
	r.done = nil
	r.stopped = nil
}

// handOverAndStop stops evaluation on shutdown. With a handover period, it first leaves
// the cluster so another node becomes primary, and keeps evaluating until the period ends.
// Both nodes evaluate for a short time, which avoids a gap in evaluations.
func (r *evaluationRunner) handOverAndStop() {
	if r.handoverPeriod > 0 && r.leaveCluster != nil {
		r.ng.Log.Info("Shutting down primary node, handing over alert rule evaluation", "handoverPeriod", r.handoverPeriod)
		// Start counting before leaving, since leaving can block and the whole handover
		// has to fit in the shutdown timeout.
		timer := time.NewTimer(r.handoverPeriod)
		defer timer.Stop()
		r.leaveCluster()

		select {
		case <-timer.C:
		case err, ok := <-r.done:
			if ok {
				r.ng.Log.Error("Alert rule evaluation stopped during handover", "error", err)
			}
		}
	}
	r.stopEvaluation()
}

// run manages the lifecycle of the scheduler and state manager based on HA coordination.
// It listens for updates from the evaluation coordinator and starts/stops evaluation accordingly.
func (r *evaluationRunner) run(ctx context.Context) error {
	updates := r.ng.evaluationCoordinator.Updates(ctx)

	var shouldEvaluate bool
	for {
		select {
		case <-ctx.Done():
			if shouldEvaluate {
				r.handOverAndStop()
			}
			return nil
		case err, ok := <-r.done:
			if ok {
				return err
			}
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("evaluation stopped unexpectedly")
		case newShouldEvaluate, ok := <-updates:
			if !ok {
				if shouldEvaluate {
					r.handOverAndStop()
				}
				return nil
			}
			if newShouldEvaluate && !shouldEvaluate {
				r.ng.Log.Info("Primary node, alert rule evaluation enabled")
				r.startEvaluation(ctx)
			} else if !newShouldEvaluate && shouldEvaluate {
				r.ng.Log.Info("Secondary node, alert rule evaluation disabled")
				r.stopEvaluation()
			}
			shouldEvaluate = newShouldEvaluate
		}
	}
}
