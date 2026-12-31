package acimpl

import (
	"context"
	"crypto/rand"
	"errors"
	"math/big"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"golang.org/x/time/rate"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/shadow"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
)

// legacyCheckPreparer snapshots a check before the shadow goroutine runs it.
// LegacyAccessClient only requires LegacyCheck; the concrete client implements this.
type legacyCheckPreparer interface {
	PrepareLegacyCheck(legacyclient.LegacyCheckRequest) (func(context.Context) (bool, error), error)
}

const (
	legacyCheckShadowMaxConcurrent    = 32
	legacyCheckShadowChecksPerSecond  = 5
	legacyCheckShadowBurst            = 1
	legacyCheckShadowSamplePercentage = 1
	legacyCheckShadowSampleBuckets    = 100

	legacyCheckShadowSampling      shadow.SkipReason = "sampling"
	legacyCheckShadowSamplingError shadow.SkipReason = "sampling_error"
	legacyCheckShadowRateLimit     shadow.SkipReason = "rate_limit"

	legacyCheckShadowCacheRefreshed shadow.Outcome = "cache_refreshed"
	legacyCheckShadowUnconfirmed    shadow.Outcome = "unconfirmed"
)

type legacyCheckShadow struct {
	runner       *shadow.Runner
	logger       log.Logger
	duration     *prometheus.HistogramVec
	results      *prometheus.CounterVec
	skipped      *prometheus.CounterVec
	limiter      *rate.Limiter
	sampleBucket func() (int, error)
}

type legacyCheckShadowOption func(*legacyCheckShadow)

func withLegacyCheckShadowSampler(sampleBucket func() (int, error)) legacyCheckShadowOption {
	return func(s *legacyCheckShadow) {
		s.sampleBucket = sampleBucket
	}
}

func withLegacyCheckShadowRateLimit(limit rate.Limit, burst int) legacyCheckShadowOption {
	return func(s *legacyCheckShadow) {
		s.limiter = rate.NewLimiter(limit, burst)
	}
}

func newLegacyCheckShadow(reg prometheus.Registerer, options ...legacyCheckShadowOption) (*legacyCheckShadow, error) {
	runner, err := shadow.NewRunner(legacyCheckShadowMaxConcurrent, 10*time.Second)
	if err != nil {
		return nil, err
	}

	factory := promauto.With(reg)
	sampleBuckets := big.NewInt(legacyCheckShadowSampleBuckets)
	comparison := &legacyCheckShadow{
		runner: runner,
		logger: log.New("accesscontrol.legacy-check-shadow"),
		// Bound sustained SQL load as well as concurrency. Each runner has its own budget.
		limiter: rate.NewLimiter(legacyCheckShadowChecksPerSecond, legacyCheckShadowBurst),
		sampleBucket: func() (int, error) {
			bucket, err := rand.Int(rand.Reader, sampleBuckets)
			if err != nil {
				return 0, err
			}
			return int(bucket.Int64()), nil
		},
		duration: factory.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "grafana_accesscontrol_legacy_check_shadow_duration_seconds",
			Help:    "Execution time of local and LegacyCheck evaluations during shadow comparisons.",
			Buckets: append(prometheus.ExponentialBuckets(0.00001, 4, 10), 5, 10),
		}, []string{"implementation"}),
		results: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "grafana_accesscontrol_legacy_check_shadow_comparisons_total",
			Help: "LegacyCheck shadow comparisons by result: match, mismatch after cache bypass, cache_refreshed, unconfirmed because of the rate limit, or error.",
		}, []string{"result"}),
		skipped: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "grafana_accesscontrol_legacy_check_shadow_skipped_total",
			Help: "LegacyCheck comparisons skipped because of sampling, sampling errors, rate limiting, an active transaction or the concurrency limit.",
		}, []string{"reason"}),
	}
	for _, option := range options {
		option(comparison)
	}

	return comparison, nil
}

func (s *legacyCheckShadow) evaluate(ctx context.Context, ac *AccessControl, user identity.Requester, evaluator accesscontrol.Evaluator) (bool, error) {
	if s == nil {
		return ac.evaluateLocal(ctx, user, evaluator)
	}

	var allowed bool
	var err error
	s.runner.Run(
		ctx,
		s,
		func() {
			allowed, err = ac.evaluateLocal(ctx, user, evaluator)
		},
		func() shadow.Work {
			permissions := evaluator.GoString()
			req, shadowErr := ac.buildLegacyCheckRequest(user, evaluator, ac.legacyNamespace)
			var call, recheck func(context.Context) (bool, error)
			if shadowErr == nil {
				call, shadowErr = prepareLegacyCheck(ac.legacyCheckClient, req)
			}
			if shadowErr == nil {
				// Snapshot both calls before background execution can outlive the evaluator.
				freshRequest := req
				freshRequest.SkipCache = true
				recheck, shadowErr = prepareLegacyCheck(ac.legacyCheckClient, freshRequest)
			}

			// The runner drops caller-owned context values. Snapshot only the identity
			// and token needed by embedded resolvers to authenticate downstream API calls.
			var resolverCaller *identity.StaticRequester
			if caller, err := identity.GetRequester(ctx); err == nil && caller.GetIDToken() != "" {
				resolverCaller = &identity.StaticRequester{
					Type:      caller.GetIdentityType(),
					UserUID:   caller.GetIdentifier(),
					OrgID:     caller.GetOrgID(),
					Namespace: caller.GetNamespace(),
					IDToken:   caller.GetIDToken(),
				}
				if userID, err := caller.GetInternalID(); err == nil {
					resolverCaller.UserID = userID
				}
			}

			var expected, actual bool
			var primaryErr error
			var outcome shadow.Outcome

			return shadow.Work{
				Snapshot: func() {
					expected, primaryErr = allowed, err
				},
				Call: func(ctx context.Context) {
					if resolverCaller != nil {
						ctx = identity.WithRequester(ctx, resolverCaller)
					}
					if shadowErr == nil {
						actual, shadowErr = call(ctx)
					}
					if primaryErr == nil && shadowErr == nil {
						actual, outcome, shadowErr = s.confirmMismatch(ctx, expected, actual, recheck)
					}
				},
				Compare: func(ctx context.Context) shadow.Outcome {
					if primaryErr != nil || shadowErr != nil {
						s.logger.FromContext(ctx).Warn("LegacyCheck shadow comparison failed", "namespace", req.Namespace, "subject", req.Subject, "permissions", permissions, "currentError", primaryErr, "shadowError", shadowErr)
						return shadow.Failed
					}
					if outcome == shadow.Mismatch {
						s.logger.FromContext(ctx).Warn("LegacyCheck shadow results differ", "namespace", req.Namespace, "subject", req.Subject, "permissions", permissions, "currentAllowed", expected, "shadowAllowed", actual)
						return shadow.Mismatch
					}
					return outcome
				},
			}
		},
		shadow.WithSkip(s.skip),
	)
	return allowed, err
}

func (s *legacyCheckShadow) confirmMismatch(ctx context.Context, expected, actual bool, recheck func(context.Context) (bool, error)) (bool, shadow.Outcome, error) {
	if expected == actual {
		return actual, shadow.Match, nil
	}
	if err := ctx.Err(); err != nil {
		return actual, shadow.Failed, err
	}
	// Confirmation shares the admission budget and deadline; do not queue extra SQL work.
	if !s.limiter.Allow() {
		return actual, legacyCheckShadowUnconfirmed, nil
	}

	actual, err := recheck(ctx)
	if err != nil {
		return actual, shadow.Failed, err
	}
	if actual == expected {
		return actual, legacyCheckShadowCacheRefreshed, nil
	}
	return actual, shadow.Mismatch, nil
}

func (s *legacyCheckShadow) skip(ctx context.Context) shadow.SkipReason {
	if reason := skipPermissionShadowForSQLSession(ctx); reason != "" {
		return reason
	}

	bucket, err := s.sampleBucket()
	if err != nil {
		return legacyCheckShadowSamplingError
	}
	if bucket >= legacyCheckShadowSamplePercentage {
		return legacyCheckShadowSampling
	}

	if !s.limiter.Allow() {
		return legacyCheckShadowRateLimit
	}
	return ""
}

func prepareLegacyCheck(client legacyclient.LegacyAccessClient, req legacyclient.LegacyCheckRequest) (func(context.Context) (bool, error), error) {
	if client == nil {
		return nil, errors.New("legacy check client is not configured")
	}
	if preparer, ok := client.(legacyCheckPreparer); ok {
		return preparer.PrepareLegacyCheck(req)
	}
	return func(ctx context.Context) (bool, error) {
		return client.LegacyCheck(ctx, req)
	}, nil
}

func (s *legacyCheckShadow) ObserveDuration(implementation shadow.Implementation, elapsed time.Duration) {
	s.duration.WithLabelValues(string(implementation)).Observe(elapsed.Seconds())
}

func (s *legacyCheckShadow) ObserveOutcome(outcome shadow.Outcome) {
	s.results.WithLabelValues(string(outcome)).Inc()
}

func (s *legacyCheckShadow) ObserveSkip(reason shadow.SkipReason) {
	s.skipped.WithLabelValues(string(reason)).Inc()
}

func (s *legacyCheckShadow) ObserveError(ctx context.Context, err error) {
	s.logger.FromContext(ctx).Warn("LegacyCheck shadow work failed", "error", err)
}

func (s *legacyCheckShadow) ObservePanic(ctx context.Context, recovered any) {
	s.logger.FromContext(ctx).Warn("LegacyCheck shadow call panicked", "panic", recovered)
}
