package checkscheduler

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana/apps/advisor/pkg/app/checkregistry"
	"github.com/grafana/grafana/apps/advisor/pkg/app/checks"
	"github.com/grafana/grafana/apps/advisor/pkg/app/metrics"
	"golang.org/x/time/rate"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const maxConcurrency = 10

// defaultMTNamespaceRate is the number of namespaces per second the MT
// scheduler starts work for, in the initial cleanup and in each tick.
// Namespaces that need no API calls are not counted.
const defaultMTNamespaceRate rate.Limit = 10

// runMT runs the multi-tenant scheduler loop. Namespaces and their Check
// state are rediscovered cluster-wide from existing Check metadata on every
// tick, and per-namespace work is rate limited and fanned out under
// maxConcurrency.
func (r *Runner) runMT(ctx context.Context, logger logging.Logger) error {
	logger = logger.With("mode", "mt")
	ctxWithoutCancel := context.WithoutCancel(ctx)

	namespaces, states, err := r.discoverNamespaces(ctxWithoutCancel, logger)
	if err != nil {
		logger.Debug("checkscheduler step failed", "step", "discoverNamespaces.initial", "error", err)
		return fmt.Errorf("failed to discover namespaces (cluster-wide checks list): %w", err)
	}
	logger.Debug("checkscheduler step", "step", "discoverNamespaces.initial", "length_namespaces", len(namespaces))

	r.runInitialCleanupParallelMT(ctx, logger, namespaces, states)
	// Eagerly run a tick so any tenants whose last check is already stale at
	// startup get processed now instead of waiting up to defaultEvalInterval.
	// The MT ticker fires on a fixed cadence (see mtTickInterval), so without
	// this we'd be relying on the next tick — which can be a full evaluation
	// interval away — to catch up stale tenants discovered at boot.
	r.runTickParallelMT(ctx, logger, namespaces, states)

	nextEvalTime := r.mtTickInterval()
	logger.Debug("checkscheduler initial ticker interval", "next_eval", nextEvalTime)
	ticker := time.NewTicker(nextEvalTime)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			logger.Debug("checkscheduler step", "step", "discoverNamespaces.tick", "detail", "cluster-wide Check list")
			namespaces, states, err = r.discoverNamespaces(ctxWithoutCancel, logger)
			if err != nil {
				// A discovery failure mid-loop signals a real problem (RBAC, apiserver
				// reachability, etc.) that the runner shouldn't silently retry through:
				// tear down so the app-sdk runtime can surface it and restart us.
				logger.Error("Error discovering namespaces, stopping scheduler", "error", err)
				return fmt.Errorf("failed to discover namespaces (cluster-wide checks list): %w", err)
			}
			r.runTickParallelMT(ctx, logger, namespaces, states)

			nextEvalTime = r.mtTickInterval()
			logger.Debug("checkscheduler tick complete", "next_eval", nextEvalTime)
			ticker.Reset(nextEvalTime)
		case <-ctx.Done():
			logger.Debug("checkscheduler stopping", "reason", "context_done")
			return ctx.Err()
		}
	}
}

// mtTickInterval returns the MT scheduler tick interval.
//
// We deliberately don't use getNextEvalTime in MT: lastCreated is aggregated
// across many tenants and the oldest entry is almost always older than
// defaultEvalInterval, which collapses that calculation to ~0 and turns the
// ticker into a busy loop bounded only by evalIntervalRandomVariation.
// Instead we fire on a fixed cadence and let runTickParallelMT skip
// namespaces that aren't stale yet.
func (r *Runner) mtTickInterval() time.Duration {
	jitter := randomJitter(evalIntervalRandomVariation)
	return r.defaultEvalInterval + jitter
}

// newNamespaceGroup returns the pacedGroup that runs per-namespace work.
func (r *Runner) newNamespaceGroup() *pacedGroup {
	limit := r.mtNamespaceRate
	if limit == 0 {
		limit = defaultMTNamespaceRate
	}
	return newPacedGroup(limit, maxConcurrency)
}

// pendingDeleteLabel is set by the unified storage tenant watcher on every resource
// of a stack that was deleted and is waiting for its data to be removed. It mirrors
// the label of the same name in the unified storage tenant watcher.
const pendingDeleteLabel = "cloud.grafana.com/pending-delete"

// discoverNamespaces lists Check metadata cluster-wide (namespace ""), paginates, and returns
// every cloud-stack namespace that has at least one check, plus a summary of its Checks.
// Namespaces marked as pending delete are left out.
func (r *Runner) discoverNamespaces(ctx context.Context, log logging.Logger) ([]string, map[string]*namespaceState, error) {
	start := time.Now()
	var discoveryErr error
	defer func() {
		metrics.MTSchedulerDiscoveryDurationSeconds.Observe(time.Since(start).Seconds())
		if discoveryErr != nil {
			metrics.MTSchedulerDiscoveriesTotal.WithLabelValues("error").Inc()
		} else {
			metrics.MTSchedulerDiscoveriesTotal.WithLabelValues("success").Inc()
		}
	}()

	// Pages are folded into per-namespace summaries as they arrive, so memory
	// stays proportional to the number of namespaces and check types, not the
	// number of Checks.
	states := make(map[string]*namespaceState)
	checksTotal, skipped := 0, 0
	err := r.forEachCheckMetadata(ctx, log, metav1.NamespaceAll, func(item *metav1.PartialObjectMetadata) {
		checksTotal++
		ns := item.GetNamespace()
		info, parseErr := types.ParseNamespace(ns)
		if parseErr != nil || info.StackID == 0 {
			skipped++
			return
		}
		state, ok := states[ns]
		if !ok {
			state = newNamespaceState()
			states[ns] = state
		}
		state.observe(item)
	})
	if err != nil {
		log.Debug("checkscheduler discoverNamespaces cluster-wide Check list failed", "error", err)
		discoveryErr = err
		return nil, nil, err
	}

	// A namespace whose stack was deleted keeps its data for a while, labelled as
	// pending delete. Drop it here so no later step (skip lookup, plugin listing,
	// cleanup, check creation) spends calls on a stack that no longer exists.
	pendingDelete := 0
	namespaces := make([]string, 0, len(states))
	for ns, state := range states {
		if state.pendingDelete {
			delete(states, ns)
			pendingDelete++
			continue
		}
		namespaces = append(namespaces, ns)
	}
	sort.Strings(namespaces)
	metrics.MTSchedulerNamespacesDiscovered.Set(float64(len(namespaces)))
	log.Debug("checkscheduler discoverNamespaces complete", "checks_total", checksTotal,
		"skipped_non_stack", skipped, "skipped_pending_delete", pendingDelete, "stack_namespace_count", len(namespaces))
	return namespaces, states, nil
}

// runInitialCleanupParallelMT deletes Checks over maxHistory and marks
// unprocessed Checks as errored, only in the namespaces whose discovered
// state shows that work is needed. Work is rate limited and runs in
// parallel, bounded by maxConcurrency.
func (r *Runner) runInitialCleanupParallelMT(ctx context.Context, logger logging.Logger, namespaces []string, states map[string]*namespaceState) {
	logger.Debug("checkscheduler MT initial cleanup start", "namespaces_total", len(namespaces), "max_concurrency", maxConcurrency)

	group := r.newNamespaceGroup()
	cleaned := 0
	for _, namespace := range namespaces {
		state := states[namespace]
		if state == nil {
			continue
		}
		overHistory := state.overHistory(r.maxHistory)
		hasUnprocessed := state.hasUnprocessed
		if !overHistory && !hasUnprocessed {
			continue
		}
		// Stop scheduling once ctx is done (shutdown or lost leader lease)
		// instead of failing, and logging, once per remaining namespace.
		err := group.Go(ctx, func() {
			nsLogger := logger.With("namespace", namespace)
			nsLogger.Debug("checkscheduler MT initial cleanup namespace", "step", "begin",
				"over_history", overHistory, "has_unprocessed", hasUnprocessed)
			if overHistory {
				if err := r.cleanupChecks(ctx, nsLogger, namespace); err != nil {
					nsLogger.Error("Error cleaning up old check reports", "error", err)
					return
				}
			}
			if hasUnprocessed {
				if err := r.markUnprocessedChecks(ctx, nsLogger, namespace); err != nil {
					nsLogger.Error("Error marking unprocessed checks", "error", err)
					return
				}
			}
			nsLogger.Debug("checkscheduler MT initial cleanup namespace", "step", "done")
		})
		if err != nil {
			break
		}
		cleaned++
	}
	group.Wait()
	logger.Debug("checkscheduler MT initial cleanup finished", "cleaned_namespaces", cleaned)
}

// runTickParallelMT processes a scheduler tick across all discovered
// namespaces. Namespaces without Checks, and namespaces whose newest Check of
// every registered type they have is newer than the evaluation interval, are
// skipped without API calls. The evaluation deadline is computed when each
// namespace is reached. The rest are rate limited and processed in parallel.
// Per-namespace errors are swallowed (and logged) so one bad namespace can't
// stop the whole tick.
func (r *Runner) runTickParallelMT(ctx context.Context, logger logging.Logger, namespaces []string, states map[string]*namespaceState) {
	logger.Debug("checkscheduler MT tick start", "namespaces", len(namespaces), "max_concurrency", maxConcurrency)
	registered := r.checkRegistry.Checks()
	typeIDs := make([]string, 0, len(registered))
	for _, c := range registered {
		typeIDs = append(typeIDs, c.ID())
	}
	group := r.newNamespaceGroup()

	var succeeded atomic.Int64
	due := 0
	for _, namespace := range namespaces {
		if ctx.Err() != nil {
			break
		}
		nsLogger := logger.With("namespace", namespace)
		lastRun, hasChecks := states[namespace].lastRun(typeIDs)
		if !hasChecks {
			nsLogger.Debug("checkscheduler tickNamespace skip", "reason", "no_existing_checks")
			metrics.MTSchedulerNamespaceTicksTotal.WithLabelValues("skipped_no_checks").Inc()
			continue
		}
		deadline := time.Now().Add(-r.defaultEvalInterval)
		if !lastRun.Before(deadline) {
			nsLogger.Debug("checkscheduler tickNamespace skip", "reason", "not_stale_yet",
				"last_run", lastRun, "eval_deadline", deadline, "eval_interval", r.defaultEvalInterval)
			metrics.MTSchedulerNamespaceTicksTotal.WithLabelValues("skipped_not_stale").Inc()
			continue
		}
		err := group.Go(ctx, func() {
			ran, err := r.tickNamespace(ctx, nsLogger, namespace)
			if err != nil {
				nsLogger.Error("Error during scheduled check tick", "error", err)
				return
			}
			if ran {
				succeeded.Add(1)
			}
		})
		if err != nil {
			break
		}
		due++
	}
	group.Wait()
	logger.Debug("checkscheduler MT tick finished", "due_namespaces", due, "updated_namespaces", succeeded.Load())
}

// tickNamespace syncs CheckTypes, creates a new Check of every registered
// type and cleans up old ones, for a namespace that is due. It reports
// whether Checks were created. It returns false without error when the check
// registry skips the namespace or the namespace no longer has any Check.
func (r *Runner) tickNamespace(ctx context.Context, log logging.Logger, namespace string) (bool, error) {
	start := time.Now()
	var tickResult string
	var observeDuration bool
	defer func() {
		metrics.MTSchedulerNamespaceTicksTotal.WithLabelValues(tickResult).Inc()
		if observeDuration {
			metrics.MTSchedulerNamespaceTickDurationSeconds.Observe(time.Since(start).Seconds())
		}
	}()

	// Skip namespaces the check registry rejects. If the lookup fails, schedule as usual.
	if skipper, ok := r.checkRegistry.(checkregistry.NamespaceSkipper); ok {
		reason, err := skipper.SkipReason(ctx, namespace)
		if err != nil {
			log.Debug("checkscheduler tickNamespace skip lookup failed, scheduling anyway", "error", err)
		} else if reason != "" {
			log.Debug("checkscheduler tickNamespace skip", "reason", reason)
			tickResult = "skipped_" + reason
			return false, nil
		}
	}
	// The namespace state comes from the discovery list at the start of the
	// tick. Skip the namespace if all its Checks have been deleted since then:
	// a namespace without Checks doesn't use Advisor.
	hasChecks, err := r.namespaceHasChecks(ctx, namespace)
	if err != nil {
		log.Debug("checkscheduler tickNamespace failed", "step", "namespaceHasChecks", "error", err)
		tickResult = "error"
		return false, err
	}
	if !hasChecks {
		log.Debug("checkscheduler tickNamespace skip", "reason", "no_existing_checks")
		tickResult = "skipped_no_checks"
		return false, nil
	}
	observeDuration = true
	// In MT, CheckType registration is on-demand (the "/register" endpoint),
	// so this namespace can hold a stale CheckType set if check types were
	// added to or removed from the binary since the tenant last registered.
	// Sync them first so every Check created below has a matching CheckType.
	log.Debug("checkscheduler tickNamespace run", "step", "syncCheckTypes")
	if err := r.checkTypeSyncer.RegisterCheckTypesInNamespace(ctx, log, namespace); err != nil {
		log.Debug("checkscheduler tickNamespace failed", "step", "syncCheckTypes", "error", err)
		tickResult = "error"
		return false, err
	}
	log.Debug("checkscheduler tickNamespace run", "step", "createChecks")
	if err := r.createChecks(ctx, log, namespace); err != nil {
		log.Debug("checkscheduler tickNamespace failed", "step", "createChecks", "error", err)
		tickResult = "error"
		return false, err
	}
	log.Debug("checkscheduler tickNamespace run", "step", "cleanupChecks")
	if err := r.cleanupChecks(ctx, log, namespace); err != nil {
		log.Debug("checkscheduler tickNamespace failed", "step", "cleanupChecks", "error", err)
		tickResult = "error"
		return false, err
	}
	log.Debug("checkscheduler tickNamespace done")
	tickResult = "success"
	return true, nil
}

// namespaceHasChecks reports whether the namespace has at least one Check,
// listing the metadata of a single Check.
func (r *Runner) namespaceHasChecks(ctx context.Context, namespace string) (bool, error) {
	list, err := r.checksMetadata.Namespace(namespace).List(ctx, metav1.ListOptions{Limit: 1})
	if err != nil {
		return false, err
	}
	return len(list.Items) > 0, nil
}

// pacedGroup runs functions in goroutines, starting at most limit per
// second and running at most concurrency at a time.
type pacedGroup struct {
	slots   chan struct{}
	limiter *rate.Limiter
	wg      sync.WaitGroup
}

func newPacedGroup(limit rate.Limit, concurrency int) *pacedGroup {
	return &pacedGroup{
		slots:   make(chan struct{}, concurrency),
		limiter: rate.NewLimiter(limit, 1),
	}
}

// Go waits for a free slot, then for the limiter, and then runs fn in a new
// goroutine, so consecutive starts are at least 1/limit apart even when every
// slot was busy. It returns ctx's error without running fn when ctx is done
// first.
func (p *pacedGroup) Go(ctx context.Context, fn func()) error {
	select {
	case p.slots <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := p.limiter.Wait(ctx); err != nil {
		<-p.slots
		return err
	}
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		defer func() { <-p.slots }()
		fn()
	}()
	return nil
}

// Wait blocks until every function started by Go has returned.
func (p *pacedGroup) Wait() {
	p.wg.Wait()
}

// namespaceState summarizes the Checks of one namespace, built from the
// cluster-wide Check metadata list.
type namespaceState struct {
	// lastCreated is the newest Check creation time across all check types.
	lastCreated time.Time
	// lastCreatedByType is the newest Check creation time per check type label.
	lastCreatedByType map[string]time.Time
	// countByType is the number of Checks per check type label.
	countByType map[string]int
	// hasUnprocessed is true when at least one Check has no status annotation.
	hasUnprocessed bool
	// pendingDelete is true when at least one Check carries the pending-delete label,
	// meaning the stack was deleted and its data is awaiting removal.
	pendingDelete bool
}

func newNamespaceState() *namespaceState {
	return &namespaceState{
		lastCreatedByType: map[string]time.Time{},
		countByType:       map[string]int{},
	}
}

func (s *namespaceState) observe(item *metav1.PartialObjectMetadata) {
	created := item.GetCreationTimestamp().Time
	if created.After(s.lastCreated) {
		s.lastCreated = created
	}
	if item.GetLabels()[pendingDeleteLabel] == "true" {
		s.pendingDelete = true
	}
	if item.GetAnnotations()[checks.StatusAnnotation] == "" {
		s.hasUnprocessed = true
	}
	checkType := item.GetLabels()[checks.TypeLabel]
	if checkType == "" {
		return
	}
	s.countByType[checkType]++
	if created.After(s.lastCreatedByType[checkType]) {
		s.lastCreatedByType[checkType] = created
	}
}

// overHistory reports whether any check type has more Checks than maxHistory.
func (s *namespaceState) overHistory(maxHistory int) bool {
	for _, n := range s.countByType {
		if n > maxHistory {
			return true
		}
	}
	return false
}

// lastRun returns the oldest of the newest Check creation times of the given
// check types that have Checks in the namespace, so the namespace is due as
// soon as one of them is stale. Types with no Check are ignored; if none of
// the given types has a Check, it returns the newest creation time of any
// Check. hasChecks is false when the namespace has no Checks at all: those
// namespaces don't use Advisor and the scheduler never creates Checks in them.
func (s *namespaceState) lastRun(typeIDs []string) (last time.Time, hasChecks bool) {
	if s == nil || s.lastCreated.IsZero() {
		return time.Time{}, false
	}
	for _, id := range typeIDs {
		created, ok := s.lastCreatedByType[id]
		if !ok {
			continue
		}
		if last.IsZero() || created.Before(last) {
			last = created
		}
	}
	if last.IsZero() {
		last = s.lastCreated
	}
	return last, true
}
