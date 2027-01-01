package accesscontrol

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/grafana/grafana/pkg/infra/localcache"
	"github.com/grafana/grafana/pkg/infra/log"
)

// ScopeAttributeResolver is used to resolve attributes in scopes to one or more scopes that are
// evaluated by logical or. E.g. "dashboards:id:1" -> "dashboards:uid:test-dashboard" or "folder:uid:test-folder"
// Resolvers that check permissions as the subject, directly or through other services,
// must declare the extra actions with WithRequiredActions.
type ScopeAttributeResolver interface {
	Resolve(ctx context.Context, orgID int64, scope string) ([]string, error)
}

// ScopeResolverPermissionDependencies declares extra subject permissions used by
// a resolver. Callers that load only the checked actions must load these too.
type ScopeResolverPermissionDependencies interface {
	RequiredActions() []string
}

// WithRequiredActions lets LegacyCheck load existing subject grants before resolution.
// Update actions when the resolver or its downstream services add permission checks.
func WithRequiredActions(resolver ScopeAttributeResolver, actions ...string) ScopeAttributeResolver {
	return scopeResolverWithRequiredActions{ScopeAttributeResolver: resolver, actions: slices.Clone(actions)}
}

type scopeResolverWithRequiredActions struct {
	ScopeAttributeResolver
	actions []string
}

func (r scopeResolverWithRequiredActions) RequiredActions() []string {
	return slices.Clone(r.actions)
}

type ActionResolver interface {
	// ExpandActionSets takes a set of permissions that might include some action set permissions, and returns a set of permissions with action sets expanded into underlying permissions
	ExpandActionSets(permissions []Permission) []Permission
	// ExpandActionSetsWithFilter works like ExpandActionSets, but it also takes a function for action filtering. When action sets are expanded into the underlying permissions,
	// only those permissions whose action is matched by actionMatcher are included.
	ExpandActionSetsWithFilter(permissions []Permission, actionMatcher func(action string) bool) []Permission
	// ResolveAction returns all action sets that include the given action
	ResolveAction(action string) []string
	// ResolveActionPrefix returns all action sets that include at least one action with the specified prefix
	ResolveActionPrefix(prefix string) []string
}

// ScopeAttributeResolverFunc is an adapter to allow functions to implement ScopeAttributeResolver interface
type ScopeAttributeResolverFunc func(ctx context.Context, orgID int64, scope string) ([]string, error)

func (f ScopeAttributeResolverFunc) Resolve(ctx context.Context, orgID int64, scope string) ([]string, error) {
	return f(ctx, orgID, scope)
}

// CacheableScopeAttributeResolverFunc opts into AuthZ's cross-request cache.
// Results must depend only on the namespace, organization and scope, never on
// subject permissions or request context. Resource changes must invalidate the registry.
type CacheableScopeAttributeResolverFunc ScopeAttributeResolverFunc

func (f CacheableScopeAttributeResolverFunc) Resolve(ctx context.Context, orgID int64, scope string) ([]string, error) {
	return f(ctx, orgID, scope)
}

func (f CacheableScopeAttributeResolverFunc) CacheScopeResults() bool { return true }

// ScopeResolverCachePolicy declares whether a resolver supports cross-request reuse.
type ScopeResolverCachePolicy interface {
	CacheScopeResults() bool
}

type ScopeAttributeMutator func(context.Context, string) ([]string, error)

const (
	ttl           = 30 * time.Second
	cleanInterval = 2 * time.Minute
)

func NewResolvers(log log.Logger) Resolvers {
	return Resolvers{
		log:                log,
		cache:              localcache.New(ttl, cleanInterval),
		attributeResolvers: NewScopeResolverRegistry(),
	}
}

type Resolvers struct {
	log                log.Logger
	cache              *localcache.CacheService
	attributeResolvers *ScopeResolverRegistry
}

func (s *Resolvers) AddScopeAttributeResolver(prefix string, resolver ScopeAttributeResolver) {
	s.log.Debug("Adding scope attribute resolver", "prefix", prefix)
	s.attributeResolvers.Register(prefix, resolver)
}

func (s *Resolvers) ScopeResolverRegistry() *ScopeResolverRegistry {
	return s.attributeResolvers
}

func (s *Resolvers) GetScopeAttributeMutator(orgID int64) ScopeAttributeMutator {
	return func(ctx context.Context, scope string) ([]string, error) {
		ctx, span := tracer.Start(ctx, "accesscontrol.GetScopeAttributeMutator")
		defer span.End()

		key := getScopeCacheKey(orgID, scope)
		// Check cache before computing the scope
		if cachedScope, ok := s.cache.Get(key); ok {
			scopes := cachedScope.([]string)
			s.log.Debug("Used cache to resolve scope", "scope", scope, "resolved_scopes", scopes)
			return scopes, nil
		}

		prefix := ScopePrefix(scope)
		if resolver, ok := s.attributeResolvers.Get(prefix); ok {
			scopes, err := resolver.Resolve(ctx, orgID, scope)
			if err != nil {
				return nil, fmt.Errorf("could not resolve %v: %w", scope, err)
			}
			// Cache result
			s.cache.Set(key, scopes, ttl)
			s.log.Debug("Resolved scope", "scope", scope, "resolved_scopes", scopes)
			return scopes, nil
		}
		return nil, ErrResolverNotFound
	}
}

// getScopeCacheKey creates an identifier to fetch and store resolution of scopes in the cache
func getScopeCacheKey(orgID int64, scope string) string {
	return fmt.Sprintf("%s-%v", scope, orgID)
}

// InvalidateCache removes a scope resolution from the cache
func (s *Resolvers) InvalidateCache(orgID int64, scope string) {
	s.attributeResolvers.Invalidate()
	key := getScopeCacheKey(orgID, scope)
	s.cache.Delete(key)
	s.log.Debug("Invalidated scope cache", "scope", scope, "orgID", orgID)
}
