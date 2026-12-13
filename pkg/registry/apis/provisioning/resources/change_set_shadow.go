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
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/converge/authz"
)

// DefaultChangeSetShadowTimeout bounds what the change set evaluation adds to a
// files API request.
const DefaultChangeSetShadowTimeout = 2 * time.Second

// ChangeSetOperation is the files API write a change set is derived from.
type ChangeSetOperation string

const (
	ChangeSetWriteFile    ChangeSetOperation = "write_file"
	ChangeSetDeleteFile   ChangeSetOperation = "delete_file"
	ChangeSetMoveFile     ChangeSetOperation = "move_file"
	ChangeSetCreateFolder ChangeSetOperation = "create_folder"
	ChangeSetUpdateFolder ChangeSetOperation = "update_folder"
	ChangeSetDeleteFolder ChangeSetOperation = "delete_folder"
	ChangeSetMoveFolder   ChangeSetOperation = "move_folder"
)

// changeSetRequest is a files API write as the producer needs it: the
// operation, the branch it writes to, its paths, and the new file content.
type changeSetRequest struct {
	operation    ChangeSetOperation
	ref          string
	path         string
	originalPath string
	data         []byte
}

// ChangeSetShadowMetrics counts what the change set evaluation decides next to
// the Authorizer. Build it once per registry.
type ChangeSetShadowMetrics struct {
	decisions *prometheus.CounterVec
	errors    *prometheus.CounterVec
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
			Help: "Files API writes whose change set authorization failed or timed out, by operation and reason (timeout, error).",
		}, []string{"operation", "reason"}),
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
	producer   changeSetSource
	metrics    *ChangeSetShadowMetrics
	timeout    time.Duration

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
// and decides them with authorizer, under timeout.
func NewChangeSetShadow(authorizer ChangeSetDecider, producer changeSetSource, metrics *ChangeSetShadowMetrics, timeout time.Duration) *ChangeSetShadow {
	return &ChangeSetShadow{authorizer: authorizer, producer: producer, metrics: metrics, timeout: timeout}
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
	startChangeSet(ctx context.Context, req changeSetRequest) context.CancelFunc
}

// startChangeSet starts the change set evaluation of req when the authorizer
// does one. The returned function stops an evaluation that no check waited for,
// for example when the write fails before its permission checks.
func (r *DualReadWriter) startChangeSet(ctx context.Context, req changeSetRequest) context.CancelFunc {
	if starter, ok := r.authorizer.(changeSetStarter); ok {
		return starter.startChangeSet(ctx, req)
	}
	return func() {}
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
		allowed, reasons, err := s.decide(running, req)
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
		s.result <- shadowResult{allowed: allowed, reasons: reasons, err: err}
	}()
	return s.cancel
}

// decided records the Authorizer's answer to a permission check of the write.
// final is false for a check that another check of the same write follows.
func (s *ChangeSetShadow) decided(ctx context.Context, err error, final bool) {
	switch {
	case apierrors.IsForbidden(err):
		s.compare(ctx, false)
	case err == nil && final:
		s.compare(ctx, true)
	}
}

// decide must only read s.authorizer and s.producer: it runs in its own
// goroutine.
func (s *ChangeSetShadow) decide(ctx context.Context, req changeSetRequest) (allowed bool, reasons []string, err error) {
	// The evaluation must not change the response, not even by panicking.
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("change set authorization panicked: %v", r)
		}
	}()

	requester, ok := authlib.AuthInfoFrom(ctx)
	if !ok {
		return false, nil, errors.New("no auth info in context")
	}
	cs, err := s.producer.changeSet(ctx, req)
	if err != nil {
		return false, nil, err
	}
	decision, err := s.authorizer.Decide(ctx, requester, cs)
	if err != nil {
		return false, nil, err
	}
	// The change set is allowed only when every change is.
	allowed = true
	for _, c := range cs.Changes {
		if result := decision.Results[c.ID]; !result.Allowed {
			allowed = false
			reasons = append(reasons, result.Reason)
		}
	}
	return allowed, reasons, nil
}

// compare waits for the evaluation, at most until its timeout, and records the
// Authorizer's decision against it once.
func (s *ChangeSetShadow) compare(ctx context.Context, current bool) {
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

// countError counts an evaluation that failed or timed out, and logs it at
// debug level.
func (s *ChangeSetShadow) countError(ctx context.Context, err error) {
	reason := "error"
	if errors.Is(err, context.DeadlineExceeded) {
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
func (a *shadowedAuthorizer) startChangeSet(ctx context.Context, req changeSetRequest) context.CancelFunc {
	return a.shadow.start(ctx, req)
}

// AuthorizeResource is the permission check of a file write, delete or move.
func (a *shadowedAuthorizer) AuthorizeResource(ctx context.Context, parsed *ParsedResource, verb string) error {
	err := a.Authorizer.AuthorizeResource(ctx, parsed, verb)
	// A file move checks the original resource first, then the new one.
	final := a.shadow.request.operation != ChangeSetMoveFile || verb != utils.VerbDelete
	a.shadow.decided(ctx, err, final)
	return err
}

// AuthorizeCreateFolder is the permission check of a folder create.
func (a *shadowedAuthorizer) AuthorizeCreateFolder(ctx context.Context, path string) error {
	err := a.Authorizer.AuthorizeCreateFolder(ctx, path)
	a.shadow.decided(ctx, err, true)
	return err
}

// AuthorizeUpdateFolder is the permission check of a folder metadata update.
func (a *shadowedAuthorizer) AuthorizeUpdateFolder(ctx context.Context, path string) error {
	err := a.Authorizer.AuthorizeUpdateFolder(ctx, path)
	a.shadow.decided(ctx, err, true)
	return err
}

// AuthorizeDeleteByPath is the permission check of a directory delete.
func (a *shadowedAuthorizer) AuthorizeDeleteByPath(ctx context.Context, path string) error {
	err := a.Authorizer.AuthorizeDeleteByPath(ctx, path)
	a.shadow.decided(ctx, err, true)
	return err
}

// AuthorizeMoveByPath is the permission check of a directory move.
func (a *shadowedAuthorizer) AuthorizeMoveByPath(ctx context.Context, sourcePath, targetPath string) error {
	err := a.Authorizer.AuthorizeMoveByPath(ctx, sourcePath, targetPath)
	a.shadow.decided(ctx, err, true)
	return err
}
