package ngalert

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/grafana/grafana/pkg/infra/kvstore"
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
// With a handover timeout, a primary node that shuts down hands evaluation over to the next
// primary at a tick boundary, so that no tick is evaluated twice or skipped. See handOverAndStop.
type evaluationRunner struct {
	ng *AlertNG

	handoverTimeout time.Duration
	leaveCluster    func()
	kvStore         kvstore.KVStore
	// startAt is the first tick this node evaluates when it took over from another node.
	startAt time.Time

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
	r.acceptHandover(ctx)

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
	r.startAt = time.Time{}
	r.cancel = nil
	r.done = nil
	r.stopped = nil
}

const (
	handoverKVNamespace = "alerting"
	handoverKVKey       = "single_node_evaluation_handover"
	handoverPollPeriod  = 500 * time.Millisecond
	// handoverStartDelay gives the old primary time to learn the start tick before it is due.
	handoverStartDelay = 2 * time.Second
)

// handoverRecord is how a primary that shuts down and the next primary agree on the first
// tick that the next primary evaluates. Its time values come from the clocks of different nodes.
type handoverRecord struct {
	RequestedAt time.Time `json:"requestedAt"`
	// NotBefore is set when the node asking for the handover has not started evaluating yet,
	// because it took over itself only moments ago and its predecessor still evaluates until then.
	NotBefore time.Time `json:"notBefore"`
	// Deadline is when the node asking for the handover stops evaluating whether or not it was accepted.
	Deadline time.Time `json:"deadline"`
	StartAt  time.Time `json:"startAt"`
}

// evaluationWindow limits the ticks that a scheduler evaluates.
type evaluationWindow interface {
	StartAt(t time.Time)
	StopAt(ctx context.Context, t time.Time) error
}

func (r *evaluationRunner) readHandover(ctx context.Context) (handoverRecord, bool, error) {
	var rec handoverRecord
	value, ok, err := r.kvStore.Get(ctx, 0, handoverKVNamespace, handoverKVKey)
	if err != nil || !ok {
		return rec, false, err
	}
	if err := json.Unmarshal([]byte(value), &rec); err != nil {
		return rec, false, err
	}
	return rec, true, nil
}

func (r *evaluationRunner) writeHandover(ctx context.Context, rec handoverRecord) error {
	value, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return r.kvStore.Set(ctx, 0, handoverKVNamespace, handoverKVKey, string(value))
}

// acceptHandover runs on a node that has just become primary. If the previous primary is
// waiting for a handover, it picks the first tick this node evaluates and tells it.
// Otherwise this node starts evaluating right away.
func (r *evaluationRunner) acceptHandover(ctx context.Context) {
	window, ok := r.ng.schedule.(evaluationWindow)
	if r.handoverTimeout <= 0 || r.kvStore == nil || !ok {
		return
	}
	rec, ok, err := r.readHandover(ctx)
	if err != nil {
		r.ng.Log.Warn("Unable to read the evaluation handover request, starting evaluation now", "error", err)
		return
	}
	now := time.Now()
	if !ok || !rec.StartAt.IsZero() || now.Sub(rec.RequestedAt) > r.handoverTimeout {
		return
	}

	interval := r.ng.Cfg.UnifiedAlerting.BaseInterval.Nanoseconds()
	earliest := now.Add(handoverStartDelay)
	if rec.NotBefore.After(earliest) {
		earliest = rec.NotBefore
	}
	rec.StartAt = time.Unix(0, (earliest.UnixNano()+interval-1)/interval*interval)
	if !rec.Deadline.IsZero() && rec.StartAt.After(rec.Deadline) {
		// The previous primary stops before this tick, so waiting for it would leave a gap.
		r.ng.Log.Warn("Previous primary node stops evaluating before the next possible handover tick, starting evaluation now", "firstTick", rec.StartAt, "deadline", rec.Deadline)
		return
	}
	if err := r.writeHandover(ctx, rec); err != nil {
		r.ng.Log.Warn("Unable to accept the evaluation handover, starting evaluation now. The previous primary node can keep evaluating until its handover timeout", "error", err)
		return
	}
	window.StartAt(rec.StartAt)
	r.startAt = rec.StartAt
	r.ng.Log.Info("Taking over alert rule evaluation from the previous primary node", "firstTick", rec.StartAt)
}

// handOverAndStop stops evaluation on shutdown. With a handover timeout, it asks the next
// primary to take over, leaves the cluster, and keeps evaluating until the tick the next
// primary starts from. Evaluations of earlier ticks are allowed to finish before it stops.
// If no node takes over in time, evaluation stops when the timeout ends.
func (r *evaluationRunner) handOverAndStop() {
	defer r.stopEvaluation()

	window, ok := r.ng.schedule.(evaluationWindow)
	if r.handoverTimeout <= 0 || r.leaveCluster == nil || r.kvStore == nil || !ok {
		return
	}
	// The whole handover, including leaving the cluster, has to fit in the shutdown timeout.
	now := time.Now()
	deadline := now.Add(r.handoverTimeout)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()

	r.ng.Log.Info("Shutting down primary node, handing over alert rule evaluation", "timeout", r.handoverTimeout)
	request := handoverRecord{RequestedAt: now, NotBefore: r.startAt, Deadline: deadline}
	if err := r.writeHandover(ctx, request); err != nil {
		r.ng.Log.Error("Unable to request the evaluation handover", "error", err)
		return
	}
	r.leaveCluster()

	startAt, err := r.waitForSuccessor(ctx, request.RequestedAt)
	if ctx.Err() != nil {
		r.ng.Log.Warn("No node took over alert rule evaluation before the handover timeout")
		return
	}
	if err != nil {
		r.ng.Log.Error("Alert rule evaluation stopped during handover", "error", err)
		return
	}
	if !time.Now().Before(startAt) {
		r.ng.Log.Warn("Learned the handover tick after it passed, so that tick can be evaluated twice", "firstTick", startAt)
	}
	r.ng.Log.Info("Next primary node takes over alert rule evaluation, evaluating until then", "firstTick", startAt)
	if err := window.StopAt(ctx, startAt); err != nil {
		r.ng.Log.Warn("Handover timed out before all evaluations finished", "error", err)
	}
}

func (r *evaluationRunner) waitForSuccessor(ctx context.Context, requestedAt time.Time) (time.Time, error) {
	ticker := time.NewTicker(handoverPollPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return time.Time{}, ctx.Err()
		case err, ok := <-r.done:
			if !ok {
				err = errors.New("evaluation stopped")
			}
			return time.Time{}, err
		case <-ticker.C:
			rec, ok, err := r.readHandover(ctx)
			if err != nil {
				r.ng.Log.Warn("Unable to read the evaluation handover", "error", err)
				continue
			}
			if ok && rec.RequestedAt.Equal(requestedAt) && !rec.StartAt.IsZero() {
				return rec.StartAt, nil
			}
			// The node that took over is already handing over itself and replaced the record.
			if ok && rec.RequestedAt.After(requestedAt) && !rec.NotBefore.IsZero() {
				return rec.NotBefore, nil
			}
		}
	}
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
