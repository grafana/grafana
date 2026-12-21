package rbac

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/fullstorydev/grpchan/inprocgrpc"
	"go.opentelemetry.io/otel/attribute"

	"github.com/grafana/authlib/types"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/sqlstore"
)

// WithLegacyScopeResolvers returns a new service instance that shares existing
// dependencies and live resolver registrations with embedded Access Control.
// Captured Grafana services belong to this process, so callbacks may only serve
// namespaces produced by its namespace mapper. Standalone AuthZ needs its own providers.
func (s *Service) WithLegacyScopeResolvers(
	resolvers *accesscontrol.ScopeResolverRegistry,
	namespace types.NamespaceFormatter,
) (*Service, error) {
	cache, err := newLegacyScopeCache()
	if err != nil {
		return nil, err
	}

	service := *s
	service.legacyScopeResolvers = resolvers
	service.legacyScopeNamespace = namespace
	service.legacyScopeCache = cache

	return &service, nil
}

type legacyScopeRequest struct {
	namespace         types.NamespaceInfo
	identityType      types.IdentityType
	userUID           string
	skipCache         bool
	teamIDs           []int64
	restrictedActions []string
	globalIdentity    *legacyGlobalIdentity
	internalRequester identity.Requester
}

// Evaluate the original expression first. If it denies access, resolve its
// scopes and evaluate again, matching Access Control's two-pass behavior.
func (s *Service) evaluateLegacyWithResolvers(
	ctx context.Context,
	evaluator accesscontrol.Evaluator,
	permissions map[string][]string,
	hasAnyPermissions bool,
	skipScopeResolution bool,
	req legacyScopeRequest,
) (bool, error) {
	if !hasAnyPermissions {
		return false, nil
	}

	if evaluator.Evaluate(permissions) {
		return true, nil
	}

	if skipScopeResolution || !s.legacyScopeResolvers.HasResolvers() {
		return false, nil
	}

	resolved, err := evaluator.MutateScopes(ctx, s.newLegacyScopeMutator(req, permissions))

	switch {
	case errors.Is(err, accesscontrol.ErrResolverNotFound):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("could not evaluate legacy expression: %w", err)
	default:
		return resolved.Evaluate(permissions), nil
	}
}

func (s *Service) validateLegacyScopeNamespace(ns types.NamespaceInfo) error {
	if s.legacyScopeResolvers == nil {
		return nil
	}

	if s.legacyScopeNamespace == nil {
		return errors.New("legacy scope namespace is not set")
	}

	namespace := s.legacyScopeNamespace(ns.OrgID)
	if namespace != ns.Value {
		return fmt.Errorf(
			"namespace %q does not belong to embedded scope resolvers: expected %q",
			ns.Value,
			namespace,
		)
	}

	return nil
}

func (s *Service) newLegacyScopeMutator(
	req legacyScopeRequest,
	permissions map[string][]string,
) accesscontrol.ScopeAttributeMutator {
	// Per-check reuse also covers resolvers that cannot share results across requests.
	resolved := make(map[string][]string)
	loadedActions := make(map[string]bool)
	var requester identity.Requester

	return func(ctx context.Context, scope string) (scopes []string, err error) {
		start := time.Now()
		ctx, span := s.tracer.Start(ctx, "authz_direct_db.service.resolveLegacyScope")
		defer func() {
			if err != nil && !errors.Is(err, accesscontrol.ErrResolverNotFound) {
				_ = tracing.Error(span, err)
			}

			s.metrics.legacyScopeResolutionDuration.Observe(time.Since(start).Seconds())
			span.SetAttributes(attribute.Int("resolved_scope_count", len(scopes)))
			span.End()
		}()

		if err := s.validateLegacyScopeNamespace(req.namespace); err != nil {
			return nil, err
		}

		if scopes, ok := resolved[scope]; ok {
			return slices.Clone(scopes), nil
		}

		resolver, revision, ok := s.legacyScopeResolvers.GetWithRevision(accesscontrol.ScopePrefix(scope))
		if !ok {
			return nil, accesscontrol.ErrResolverNotFound
		}
		span.SetAttributes(attribute.String("scope_prefix", accesscontrol.ScopePrefix(scope)), attribute.Bool("scope_cache_hit", false))

		cacheable := s.legacyScopeCache != nil && legacyScopeCacheable(ctx, resolver, req)
		key := newLegacyScopeCacheKey(req.namespace, scope, revision)
		if cacheable && !req.skipCache {
			if scopes, ok := s.legacyScopeCache.get(key); ok {
				span.SetAttributes(attribute.Bool("scope_cache_hit", true))
				resolved[scope] = slices.Clone(scopes)

				return scopes, nil
			}
		}

		if requester == nil {
			var err error
			requester, err = s.legacyResolverRequester(ctx, req, permissions)
			if err != nil {
				return nil, err
			}
		}
		if err := s.loadLegacyResolverPermissions(ctx, req, resolver, requester, loadedActions); err != nil {
			return nil, err
		}

		// The authenticated RPC caller can be a service acting for another user.
		// Resolvers must observe the checked subject, never that caller's privileges.
		ctx = withLegacyResolverCallerContext(ctx, requester)
		ctx = identity.WithRequester(ctx, requester)

		scopes, err = resolver.Resolve(ctx, requester.GetOrgID(), scope)
		if err != nil {
			return nil, fmt.Errorf("could not resolve %v: %w", scope, err)
		}

		resolved[scope] = slices.Clone(scopes)
		if cacheable && ctx.Err() == nil {
			s.legacyScopeCache.set(key, scopes)
		}

		return scopes, nil
	}
}

func legacyScopeCacheable(ctx context.Context, resolver accesscontrol.ScopeAttributeResolver, req legacyScopeRequest) bool {
	// Transaction-local data must not escape into the shared cache. Global and
	// internal requesters can resolve against a different organization.
	if sqlstore.IsInTransaction(ctx) || req.globalIdentity != nil || req.internalRequester != nil {
		return false
	}
	// The resolver may inherit this transaction after its requester is loaded.
	if clientCtx := inprocgrpc.ClientContext(ctx); clientCtx != nil && sqlstore.IsInTransaction(clientCtx) {
		return false
	}

	policy, ok := resolver.(accesscontrol.ScopeResolverCachePolicy)
	if !ok || !policy.CacheScopeResults() {
		return false
	}

	// These results may depend on requester permissions, which the shared cache key does not include.
	if dependencies, ok := resolver.(accesscontrol.ScopeResolverPermissionDependencies); ok && len(dependencies.RequiredActions()) > 0 {
		return false
	}

	return true
}

func (s *Service) loadLegacyResolverPermissions(
	ctx context.Context,
	req legacyScopeRequest,
	resolver accesscontrol.ScopeAttributeResolver,
	requester identity.Requester,
	loadedActions map[string]bool,
) error {
	// Internal profiles already contain their full grants and have no database
	// subject. Missing actions must remain denied instead of triggering a lookup.
	if req.internalRequester != nil {
		return nil
	}

	dependencies, ok := resolver.(accesscontrol.ScopeResolverPermissionDependencies)
	if !ok {
		return nil
	}

	grants := requester.GetPermissions()
	if req.globalIdentity != nil {
		grants = requester.GetGlobalPermissions()
	}

	for _, action := range dependencies.RequiredActions() {
		if !req.permitsAction(action) {
			continue
		}
		if _, ok := grants[action]; ok || loadedActions[action] {
			continue
		}

		additional, err := s.getLegacyPermissions(ctx, req, []string{action})
		if err != nil {
			return fmt.Errorf("could not get legacy resolver permissions: %w", err)
		}
		if scopes, ok := additional[action]; ok {
			grants[action] = scopes
		}
		// Remember empty lookups separately: adding even a nil scope slice to
		// grants would allow action-only checks for an action the subject lacks.
		loadedActions[action] = true
	}
	return nil
}

func (s *Service) legacyResolverRequester(
	ctx context.Context,
	req legacyScopeRequest,
	permissions map[string][]string,
) (identity.Requester, error) {
	if req.internalRequester != nil {
		return req.internalRequester, nil
	}

	if req.globalIdentity != nil {
		requester := legacyGlobalResolverRequester(req, permissions)
		restoreLegacyResolverCredentials(ctx, requester)
		return requester, nil
	}

	requester := &identity.StaticRequester{
		Type:      req.identityType,
		UserUID:   req.userUID,
		OrgID:     req.namespace.OrgID,
		Namespace: req.namespace.Value,
		CacheKey:  fmt.Sprintf("%s:%s", req.namespace.Value, types.NewTypeID(req.identityType, req.userUID)),
	}

	switch req.identityType {
	case types.TypeUser, types.TypeServiceAccount:
		identifiers, err := s.getUserIdentifiers(ctx, req.namespace, req.userUID, req.skipCache)
		if err != nil {
			return nil, fmt.Errorf("could not get user identifiers: %w", err)
		}

		role, err := s.getUserBasicRoleWithCache(ctx, req.namespace, identifiers, req.skipCache)
		if err != nil {
			return nil, fmt.Errorf("could not get user basic role: %w", err)
		}

		requester.UserID = identifiers.ID
		requester.UserUID = identifiers.UID
		requester.OrgRole = types.RoleType(role.Role)
		requester.IsGrafanaAdmin = role.IsAdmin
	case types.TypeAnonymous:
		requester.OrgRole = types.RoleType(s.settings.AnonOrgRole)
	case types.TypeRenderService:
	default:
		return nil, fmt.Errorf("unsupported identity type: %s", req.identityType)
	}

	grants := make(map[string][]string, len(permissions))
	for action, scopes := range permissions {
		grants[action] = slices.Clone(scopes)
	}

	requester.Permissions = map[int64]map[string][]string{
		req.namespace.OrgID: grants,
	}

	restoreLegacyResolverCredentials(ctx, requester)
	return requester, nil
}

func restoreLegacyResolverCredentials(ctx context.Context, requester *identity.StaticRequester) {
	// Aggregated APIs require an ID token. A caller checking another subject must
	// never lend that subject its credentials or replace the freshly loaded grants.
	credentials, ok := ctx.Value(legacyResolverCredentialsKey{}).(legacyResolverCredentials)
	if ok {
		subjectMatches := credentials.subject == requester.GetUID()
		if !subjectMatches && credentials.userID > 0 {
			// Legacy callers without a UID use their numeric ID. Verify both the
			// typed fallback and stored ID so a numeric UID cannot borrow another user's token.
			subjectMatches = credentials.subject == requester.GetID() && credentials.userID == requester.UserID
		}
		credentialsMatchRequester := subjectMatches &&
			credentials.namespace == requester.GetNamespace() &&
			credentials.orgID == requester.GetOrgID()

		if credentialsMatchRequester {
			requester.IDToken = credentials.idToken
		}
	}
}
