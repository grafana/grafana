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
	"github.com/grafana/grafana/pkg/apimachinery/identity"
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
// next to an Authorizer, which still decides. The DualReadWriter starts the
// evaluation through the Authorizer before its first permission check, and it
// runs while the request parses and checks. Where the Authorizer decides, its
// check waits for the evaluation, at most until its timeout, before returning,
// so before any write. Disagreements are logged and counted. Errors, timeouts
// and panics of the evaluation are counted and never reach the response.
//
// Only the request's goroutine calls its methods; the evaluation hands its
// result back through a channel.
type ChangeSetShadow struct {
	authorizer ChangeSetDecider
	producer   changeSetSource
	metrics    *ChangeSetShadowMetrics
	timeout    time.Duration

	request  changeSetRequest
	started  time.Time
	running  context.Context
	cancel   context.CancelFunc
	result   chan shadowResult
	compared bool
}

type shadowResult struct {
	allowed  bool
	reasons  []string
	err      error
	finished time.Time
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

func NewChangeSetShadow(authorizer ChangeSetDecider, producer changeSetSource, metrics *ChangeSetShadowMetrics, timeout time.Duration) *ChangeSetShadow {
	return &ChangeSetShadow{authorizer: authorizer, producer: producer, metrics: metrics, timeout: timeout}
}

// Authorizer returns inner with the change set of each files API write
// evaluated next to its permission checks. A forbidden answer from inner is its
// decision on the request, and so is the last check of the write passing.
// AuthorizeWrite is not compared: it checks the repository's workflows, which a
// change set does not cover.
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
// the shadow's timeout.
func (s *ChangeSetShadow) start(ctx context.Context, req changeSetRequest) context.CancelFunc {
	if s.result != nil {
		return func() {}
	}
	s.request = req
	s.started = time.Now()
	s.running, s.cancel = context.WithTimeout(ctx, s.timeout)
	s.result = make(chan shadowResult, 1)
	running := s.running
	go func() {
		allowed, reasons, err := s.decide(running, req)
		s.result <- shadowResult{allowed: allowed, reasons: reasons, err: err, finished: time.Now()}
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

	requester, err := identity.GetRequester(ctx)
	if err != nil {
		return false, nil, err
	}
	cs, err := s.producer.changeSet(ctx, req)
	if err != nil {
		return false, nil, err
	}
	decision, err := s.authorizer.Decide(ctx, requester, cs)
	if err != nil {
		return false, nil, err
	}
	allowed = true
	for _, c := range cs.Changes {
		if !decision.Allowed[c.ID] {
			allowed = false
			reasons = append(reasons, decision.Reasons[c.ID])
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
	if !ok {
		s.countError(ctx, s.running.Err())
		return
	}
	s.metrics.duration.WithLabelValues(op).Observe(res.finished.Sub(s.started).Seconds())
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

func (s *ChangeSetShadow) countError(ctx context.Context, err error) {
	reason := "error"
	if errors.Is(err, context.DeadlineExceeded) {
		reason = "timeout"
	}
	s.metrics.errors.WithLabelValues(string(s.request.operation), reason).Inc()
	logging.FromContext(ctx).Debug("change set authorization failed", "operation", s.request.operation, "path", s.request.path, "error", err)
}

func decisionLabel(allowed bool) string {
	if allowed {
		return "allowed"
	}
	return "denied"
}

type shadowedAuthorizer struct {
	Authorizer
	shadow *ChangeSetShadow
}

func (a *shadowedAuthorizer) startChangeSet(ctx context.Context, req changeSetRequest) context.CancelFunc {
	return a.shadow.start(ctx, req)
}

func (a *shadowedAuthorizer) AuthorizeResource(ctx context.Context, parsed *ParsedResource, verb string) error {
	err := a.Authorizer.AuthorizeResource(ctx, parsed, verb)
	// A file move checks the original resource first, then the new one.
	final := a.shadow.request.operation != ChangeSetMoveFile || verb != utils.VerbDelete
	a.shadow.decided(ctx, err, final)
	return err
}

func (a *shadowedAuthorizer) AuthorizeCreateFolder(ctx context.Context, path string) error {
	err := a.Authorizer.AuthorizeCreateFolder(ctx, path)
	a.shadow.decided(ctx, err, true)
	return err
}

func (a *shadowedAuthorizer) AuthorizeUpdateFolder(ctx context.Context, path string) error {
	err := a.Authorizer.AuthorizeUpdateFolder(ctx, path)
	a.shadow.decided(ctx, err, true)
	return err
}

func (a *shadowedAuthorizer) AuthorizeDeleteByPath(ctx context.Context, path string) error {
	err := a.Authorizer.AuthorizeDeleteByPath(ctx, path)
	a.shadow.decided(ctx, err, true)
	return err
}

func (a *shadowedAuthorizer) AuthorizeMoveByPath(ctx context.Context, sourcePath, targetPath string) error {
	err := a.Authorizer.AuthorizeMoveByPath(ctx, sourcePath, targetPath)
	a.shadow.decided(ctx, err, true)
	return err
}
