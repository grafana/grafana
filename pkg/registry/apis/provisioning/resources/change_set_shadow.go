package resources

import (
	"context"
	"errors"
	"fmt"
	"time"

	authlib "github.com/grafana/authlib/types"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/converge/authz"
)

// DefaultChangeSetShadowTimeout bounds what the change set evaluation adds to a
// files API request.
const DefaultChangeSetShadowTimeout = 2 * time.Second

// ChangeSetShadowMetrics counts what the change set evaluation decides next to
// the Authorizer. Build it once per registry.
type ChangeSetShadowMetrics struct {
	decisions *prometheus.CounterVec
	errors    *prometheus.CounterVec
	denials   *prometheus.CounterVec
	duration  *prometheus.HistogramVec
	wait      *prometheus.HistogramVec
}

// NewChangeSetShadowMetrics registers the shadow's metrics on reg.
func NewChangeSetShadowMetrics(reg prometheus.Registerer) *ChangeSetShadowMetrics {
	f := promauto.With(reg)
	return &ChangeSetShadowMetrics{
		decisions: f.NewCounterVec(prometheus.CounterOpts{
			Name: "grafana_provisioning_files_change_set_shadow_decisions_total",
			Help: "Files API writes on which both the current authorization and the change set authorization decided, by operation and by each decision. They disagree where current and change_set differ.",
		}, []string{"operation", "current", "change_set"}),
		errors: f.NewCounterVec(prometheus.CounterOpts{
			Name: "grafana_provisioning_files_change_set_shadow_errors_total",
			Help: "Files API writes whose change set authorization did not decide, by operation and reason: conflict (a folder or resource of another manager), timeout, error.",
		}, []string{"operation", "reason"}),
		denials: f.NewCounterVec(prometheus.CounterOpts{
			Name: "grafana_provisioning_files_change_set_shadow_denials_total",
			Help: "Files API writes that the change set authorization denied, by operation and by the decision on the same change set without the access checker's caches (denied, allowed, error).",
		}, []string{"operation", "uncached"}),
		duration: f.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "grafana_provisioning_files_change_set_shadow_duration_seconds",
			Help:    "Time the change set authorization took for a files API write, by operation. It runs while the current authorization checks.",
			Buckets: prometheus.DefBuckets,
		}, []string{"operation"}),
		wait: f.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "grafana_provisioning_files_change_set_shadow_wait_seconds",
			Help:    "Time a files API write waited for the change set authorization after the current authorization decided, by operation.",
			Buckets: prometheus.DefBuckets,
		}, []string{"operation"}),
	}
}

// ChangeSetShadow evaluates the change set authorizer for one files API request
// next to an Authorizer, which still decides, and logs and counts the result.
// Only the request's goroutine calls its methods.
type ChangeSetShadow struct {
	authorizer ChangeSetDecider
	// uncached decides a denied change set again without the access checker's
	// caches, for the denials metric only; nil skips it.
	uncached ChangeSetDecider
	producer changeSetSource
	metrics  *ChangeSetShadowMetrics
	timeout  time.Duration

	// The evaluation started for the request; compared is set once its result
	// is recorded.
	request  changeSetRequest
	running  context.Context
	cancel   context.CancelFunc
	result   chan shadowResult
	compared bool
}

// shadowResult is the outcome of one evaluation: a decision, or an error.
type shadowResult struct {
	allowed bool
	reasons []string
	err     error
	// uncached is the label of the uncached decision of a denied change set;
	// empty when there is none.
	uncached string
}

// ChangeSetDecider decides a change set, as the change set authorizer in
// converge/authz does.
type ChangeSetDecider interface {
	Decide(ctx context.Context, requester authlib.AuthInfo, cs authz.ChangeSet) (authz.Decision, error)
}

// changeSetSource derives the change set of a request.
type changeSetSource interface {
	changeSet(ctx context.Context, req changeSetRequest) (authz.ChangeSet, error)
}

// NewChangeSetShadow returns a shadow that derives change sets with producer
// and decides them with authorizer, under timeout. When uncached is not nil, a
// denied change set is decided again with it, for the denials metric only.
func NewChangeSetShadow(authorizer, uncached ChangeSetDecider, producer changeSetSource, metrics *ChangeSetShadowMetrics, timeout time.Duration) *ChangeSetShadow {
	return &ChangeSetShadow{authorizer: authorizer, uncached: uncached, producer: producer, metrics: metrics, timeout: timeout}
}

// UncachedBatchChecker returns a BatchChecker that asks checker to skip its
// caches.
func UncachedBatchChecker(checker authz.BatchChecker) authz.BatchChecker {
	return uncachedBatchChecker{checker: checker, now: time.Now}
}

// uncachedBatchChecker sets SkipCache on every request to checker, and gives
// every item a FreshnessTimestamp of now: the authz service skips its caches
// per item, from that timestamp, and other checkers from SkipCache.
type uncachedBatchChecker struct {
	checker authz.BatchChecker
	now     func() time.Time
}

func (c uncachedBatchChecker) BatchCheck(ctx context.Context, requester authlib.AuthInfo, req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
	req.SkipCache = true
	now := c.now()
	checks := make([]authlib.BatchCheckItem, len(req.Checks))
	for i, check := range req.Checks {
		check.FreshnessTimestamp = now
		checks[i] = check
	}
	req.Checks = checks
	return c.checker.BatchCheck(ctx, requester, req)
}

// Authorizer returns inner with the change set of each files API write
// evaluated next to its permission checks.
func (s *ChangeSetShadow) Authorizer(inner Authorizer) Authorizer {
	if s == nil {
		return inner
	}
	return &shadowedAuthorizer{Authorizer: inner, shadow: s}
}

// changeSetStarter is implemented by an Authorizer that evaluates the change set
// of a write next to its permission checks.
type changeSetStarter interface {
	startChangeSet(ctx context.Context, req changeSetRequest) changeSetRun
}

// changeSetRun is the change set evaluation of one write; its zero value does
// nothing.
type changeSetRun struct {
	shadow *ChangeSetShadow
	cancel context.CancelFunc
}

// passed records that every permission check of the write allowed it. A denied
// check is recorded by the check itself.
func (r changeSetRun) passed(ctx context.Context) {
	if r.shadow != nil {
		r.shadow.finish(ctx, true)
	}
}

// stop ends an evaluation that nothing finished, for example when the write
// fails before its permission checks.
func (r changeSetRun) stop() {
	if r.cancel != nil {
		r.cancel()
	}
}

// startChangeSet starts the change set evaluation of req when the authorizer
// does one.
func (r *DualReadWriter) startChangeSet(ctx context.Context, req changeSetRequest) changeSetRun {
	if starter, ok := r.authorizer.(changeSetStarter); ok {
		return starter.startChangeSet(ctx, req)
	}
	return changeSetRun{}
}

// start begins deciding the change set of req as the requester in ctx, under
// the shadow's timeout. The evaluation's duration is recorded when it ends,
// including on timeout, unless the request stopped it first.
func (s *ChangeSetShadow) start(ctx context.Context, req changeSetRequest) context.CancelFunc {
	// One evaluation per request: a second start does nothing.
	if s.result != nil {
		return func() {}
	}
	s.request = req
	started := time.Now()
	s.running, s.cancel = context.WithTimeout(ctx, s.timeout)
	s.result = make(chan shadowResult, 1)
	running := s.running
	duration := s.metrics.duration
	go func() {
		allowed, reasons, uncached, err := s.decide(running, req)
		// The request stopped the evaluation when its context is canceled; a
		// result that comes after that, error or not, is not a duration sample.
		if !errors.Is(running.Err(), context.Canceled) {
			duration.WithLabelValues(string(req.operation)).Observe(time.Since(started).Seconds())
		}
		// A result that comes after the deadline is a timeout, a decision and an
		// error alike, even when a check that outlasted the deadline still finds
		// it.
		if err == nil || errors.Is(running.Err(), context.DeadlineExceeded) {
			err = running.Err()
		}
		s.result <- shadowResult{allowed: allowed, reasons: reasons, err: err, uncached: uncached}
	}()
	return s.cancel
}

// checked records a denied permission check of the write as the Authorizer's
// decision. Allowed checks wait for the write's changeSetRun.passed.
func (s *ChangeSetShadow) checked(ctx context.Context, err error) {
	if apierrors.IsForbidden(err) {
		s.finish(ctx, false)
	}
}

// decide must only read s.authorizer, s.uncached and s.producer: it runs in
// its own goroutine. For a denied change set it also returns the label of the
// uncached decision, when s.uncached is set.
func (s *ChangeSetShadow) decide(ctx context.Context, req changeSetRequest) (allowed bool, reasons []string, uncached string, err error) {
	// The evaluation must not change the response, not even by panicking.
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("change set authorization panicked: %v", r)
		}
	}()

	requester, ok := authlib.AuthInfoFrom(ctx)
	if !ok {
		return false, nil, "", errors.New("no auth info in context")
	}
	cs, err := s.producer.changeSet(ctx, req)
	if err != nil {
		return false, nil, "", err
	}
	decision, err := s.authorizer.Decide(ctx, requester, cs)
	if err != nil {
		return false, nil, "", err
	}
	allowed, reasons = allChanges(cs, decision)
	if allowed || s.uncached == nil {
		return allowed, reasons, "", nil
	}
	// A denial from cached permissions may not hold without the caches: the
	// metric measures it, and the decision stays the cached one.
	uncached = "error"
	if fresh, err := s.uncached.Decide(ctx, requester, cs); err == nil {
		freshAllowed, _ := allChanges(cs, fresh)
		uncached = decisionLabel(freshAllowed)
	}
	return allowed, reasons, uncached, nil
}

// allChanges reports whether decision allows every change of cs, with the
// reasons of the changes it denies.
func allChanges(cs authz.ChangeSet, decision authz.Decision) (bool, []string) {
	allowed := true
	var reasons []string
	for _, c := range cs.Changes {
		if result := decision.Results[c.ID]; !result.Allowed {
			allowed = false
			reasons = append(reasons, result.Reason)
		}
	}
	return allowed, reasons
}

// finish waits for the evaluation, at most until its timeout, and records the
// Authorizer's decision, current, against it. Only the first call records.
func (s *ChangeSetShadow) finish(ctx context.Context, current bool) {
	if s.result == nil || s.compared {
		return
	}
	s.compared = true
	defer s.cancel()
	op := string(s.request.operation)
	waitStart := time.Now()
	res, ok := s.wait()
	s.metrics.wait.WithLabelValues(op).Observe(time.Since(waitStart).Seconds())
	// No result before the timeout, or the evaluation failed: an error, not a
	// decision.
	if !ok {
		s.countError(ctx, s.running.Err())
		return
	}
	if res.err != nil {
		s.countError(ctx, res.err)
		return
	}
	s.metrics.decisions.WithLabelValues(op, decisionLabel(current), decisionLabel(res.allowed)).Inc()
	if res.uncached != "" {
		s.metrics.denials.WithLabelValues(op, res.uncached).Inc()
	}
	if current != res.allowed {
		logging.FromContext(ctx).Info("change set authorization disagrees with the current authorization",
			"operation", op, "path", s.request.path, "original_path", s.request.originalPath,
			"current", decisionLabel(current), "change_set", decisionLabel(res.allowed), "denied", res.reasons)
	}
}

// wait returns the evaluation's result, or false once its context is done
// without one.
func (s *ChangeSetShadow) wait() (shadowResult, bool) {
	select {
	case res := <-s.result:
		return res, true
	case <-s.running.Done():
		select {
		case res := <-s.result:
			return res, true
		default:
			return shadowResult{}, false
		}
	}
}

// countError counts an evaluation that did not decide, and logs it at debug
// level. A conflict is counted apart from failures: it is an expected outcome
// of the new path, not a failure to evaluate.
func (s *ChangeSetShadow) countError(ctx context.Context, err error) {
	reason := "error"
	switch {
	case errors.Is(err, ErrFolderConflict) || errors.Is(err, ErrResourceConflict):
		reason = "conflict"
	case errors.Is(err, context.DeadlineExceeded):
		reason = "timeout"
	}
	s.metrics.errors.WithLabelValues(string(s.request.operation), reason).Inc()
	logging.FromContext(ctx).Debug("change set authorization failed", "operation", s.request.operation, "path", s.request.path, "error", err)
}

// decisionLabel is the metric label of a decision.
func decisionLabel(allowed bool) string {
	if allowed {
		return "allowed"
	}
	return "denied"
}

// shadowedAuthorizer is the inner Authorizer, unchanged, whose permission
// checks also record the change set evaluation against its answer.
type shadowedAuthorizer struct {
	Authorizer
	shadow *ChangeSetShadow
}

// startChangeSet starts the evaluation of req.
func (a *shadowedAuthorizer) startChangeSet(ctx context.Context, req changeSetRequest) changeSetRun {
	return changeSetRun{shadow: a.shadow, cancel: a.shadow.start(ctx, req)}
}

// AuthorizeResource is the permission check of a file write, delete or move.
func (a *shadowedAuthorizer) AuthorizeResource(ctx context.Context, parsed *ParsedResource, verb string) error {
	err := a.Authorizer.AuthorizeResource(ctx, parsed, verb)
	a.shadow.checked(ctx, err)
	return err
}

// AuthorizeCreateFolder is the permission check of a folder create.
func (a *shadowedAuthorizer) AuthorizeCreateFolder(ctx context.Context, path string) error {
	err := a.Authorizer.AuthorizeCreateFolder(ctx, path)
	a.shadow.checked(ctx, err)
	return err
}

// AuthorizeUpdateFolder is the permission check of a folder metadata update.
func (a *shadowedAuthorizer) AuthorizeUpdateFolder(ctx context.Context, path string) error {
	err := a.Authorizer.AuthorizeUpdateFolder(ctx, path)
	a.shadow.checked(ctx, err)
	return err
}

// AuthorizeDeleteByPath is the permission check of a directory delete.
func (a *shadowedAuthorizer) AuthorizeDeleteByPath(ctx context.Context, path string) error {
	err := a.Authorizer.AuthorizeDeleteByPath(ctx, path)
	a.shadow.checked(ctx, err)
	return err
}

// AuthorizeMoveByPath is the permission check of a directory move.
func (a *shadowedAuthorizer) AuthorizeMoveByPath(ctx context.Context, sourcePath, targetPath string) error {
	err := a.Authorizer.AuthorizeMoveByPath(ctx, sourcePath, targetPath)
	a.shadow.checked(ctx, err)
	return err
}
