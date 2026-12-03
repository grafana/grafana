package acimpl

import (
	"context"
	"errors"

	"github.com/grafana/authlib/types"
	"github.com/open-feature/go-sdk/openfeature"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel"
	"golang.org/x/time/rate"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/metrics"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/shadow"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/login"
)

var tracer = otel.Tracer("github.com/grafana/grafana/pkg/services/accesscontrol/acimpl")

var _ accesscontrol.AccessControl = (*AccessControl)(nil)

func ProvideAccessControl(features featuremgmt.FeatureToggles) *AccessControl {
	logger := log.New("accesscontrol")

	return &AccessControl{
		features:          features,
		log:               logger,
		resolvers:         accesscontrol.NewResolvers(logger),
		openFeatureClient: openfeature.NewDefaultClient(),
	}
}

func ProvideAccessControlTest(options ...legacyCheckShadowOption) *AccessControl {
	ac := ProvideAccessControl(featuremgmt.WithFeatures())

	ac.legacyCheckShadowOptions = append([]legacyCheckShadowOption{
		withLegacyCheckShadowSampler(func() (int, error) { return 0, nil }),
		withLegacyCheckShadowRateLimit(rate.Inf, legacyCheckShadowBurst),
	}, options...)

	return ac
}

func ProvideScopeResolverRegistry(ac *AccessControl) *accesscontrol.ScopeResolverRegistry {
	return ac.resolvers.ScopeResolverRegistry()
}

type AccessControl struct {
	features                 featuremgmt.FeatureToggles
	log                      log.Logger
	resolvers                accesscontrol.Resolvers
	skipScopeResolution      bool
	openFeatureClient        *openfeature.Client
	legacyCheckClient        legacyclient.LegacyAccessClient
	legacyCheckShadow        *legacyCheckShadow
	legacyCheckShadowOptions []legacyCheckShadowOption
	legacyNamespace          types.NamespaceFormatter
}

func (a *AccessControl) Evaluate(ctx context.Context, user identity.Requester, evaluator accesscontrol.Evaluator) (bool, error) {
	ctx, span := tracer.Start(ctx, "accesscontrol.acimpl.Evaluate")
	defer span.End()

	return a.evaluate(ctx, user, evaluator)
}

func (a *AccessControl) evaluate(ctx context.Context, user identity.Requester, evaluator accesscontrol.Evaluator) (bool, error) {
	ctx, span := tracer.Start(ctx, "accesscontrol.acimpl.evaluate")
	defer span.End()

	timer := prometheus.NewTimer(metrics.MAccessEvaluationsSummary)
	defer timer.ObserveDuration()
	metrics.MAccessEvaluationCount.Inc()

	if user == nil || user.IsNil() {
		a.log.Warn("No entity set for access control evaluation")
		return false, nil
	}

	const (
		defaultLegacyCheck       = false
		defaultLegacyCheckShadow = false
	)
	flagContext := openfeature.TransactionContext(ctx)
	// The legacy check resolves the owner's stored permissions and would ignore the
	// token-narrowed ones, so personal access tokens always use the in-memory path.
	legacyEnabled := !isPersonalToken(user) && !shadow.IsShadow(ctx) &&
		a.openFeatureClient.Boolean(ctx, featuremgmt.FlagAuthzUseLegacyCheck, defaultLegacyCheck, flagContext)
	shadowEnabled := legacyEnabled &&
		a.openFeatureClient.Boolean(ctx, featuremgmt.FlagAuthzUseLegacyCheckShadow, defaultLegacyCheckShadow, flagContext)
	if shadowEnabled {
		return a.legacyCheckShadow.evaluate(ctx, a, user, evaluator)
	}
	if legacyEnabled {
		return a.evaluateLegacyCheck(ctx, user, evaluator)
	}

	return a.evaluateLocal(ctx, user, evaluator)
}

func (a *AccessControl) evaluateLocal(ctx context.Context, user identity.Requester, evaluator accesscontrol.Evaluator) (bool, error) {
	// If the user is in no organization, then the evaluation must happen based on the user's global permissions
	permissions := user.GetPermissions()
	if user.GetOrgID() == accesscontrol.NoOrgID {
		permissions = user.GetGlobalPermissions()
	}
	if len(permissions) == 0 {
		a.debug(ctx, user, "No permissions set", evaluator)
		return false, nil
	}

	a.debug(ctx, user, "Evaluating permissions", evaluator)
	// Test evaluation without scope resolver first, this will prevent 403 for wildcard scopes when resource does not exist
	if evaluator.Evaluate(permissions) {
		return true, nil
	}

	resolvedEvaluator, err := evaluator.MutateScopes(ctx, a.resolvers.GetScopeAttributeMutator(user.GetOrgID()))
	if err != nil {
		if errors.Is(err, accesscontrol.ErrResolverNotFound) {
			return false, nil
		}
		return false, err
	}

	a.debug(ctx, user, "Evaluating resolved permissions", resolvedEvaluator)
	return resolvedEvaluator.Evaluate(permissions), nil
}

func (a *AccessControl) RegisterScopeAttributeResolver(prefix string, resolver accesscontrol.ScopeAttributeResolver) {
	a.resolvers.AddScopeAttributeResolver(prefix, resolver)
}

func (a *AccessControl) WithoutResolvers() accesscontrol.AccessControl {
	return &AccessControl{
		features:                 a.features,
		log:                      a.log,
		resolvers:                accesscontrol.NewResolvers(a.log),
		skipScopeResolution:      true,
		openFeatureClient:        a.openFeatureClient,
		legacyCheckClient:        a.legacyCheckClient,
		legacyCheckShadow:        a.legacyCheckShadow,
		legacyCheckShadowOptions: a.legacyCheckShadowOptions,
		legacyNamespace:          a.legacyNamespace,
	}
}

func (a *AccessControl) InvalidateResolverCache(orgID int64, scope string) {
	a.resolvers.InvalidateCache(orgID, scope)
}

func (a *AccessControl) debug(ctx context.Context, ident identity.Requester, msg string, eval accesscontrol.Evaluator) {
	ctx, span := tracer.Start(ctx, "accesscontrol.acimpl.debug")
	defer span.End()

	a.log.FromContext(ctx).Debug(msg, "id", ident.GetID(), "orgID", ident.GetOrgID(), "permissions", eval.GoString())
}

func isPersonalToken(user identity.Requester) bool {
	by, ok := user.(interface{ GetAuthenticatedBy() string })
	return ok && by.GetAuthenticatedBy() == login.PersonalTokenAuthModule
}
