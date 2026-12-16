package rbac

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/grafana/authlib/cache"
	"github.com/grafana/authlib/types"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/authz/rbac/store"
	"github.com/grafana/grafana/pkg/services/sqlstore"
)

type legacyPermissionCacheRevisions struct {
	cache    cache.Cache
	ttl      time.Duration
	disabled atomic.Bool
}

func newLegacyPermissionCacheRevisions(backend cache.Cache, ttl time.Duration) *legacyPermissionCacheRevisions {
	return &legacyPermissionCacheRevisions{cache: backend, ttl: ttl}
}

func legacyPermissionRevisionKey(namespace string, orgID, userID int64) string {
	return fmt.Sprintf("%s.legacy_perm_revision_%d_%d", namespace, orgID, userID)
}

func (c *legacyPermissionCacheRevisions) get(ctx context.Context, ns types.NamespaceInfo, userID int64) (string, error) {
	key := legacyPermissionRevisionKey(ns.Value, ns.OrgID, userID)
	revision, err := c.cache.Get(ctx, key)
	if err != nil && !errors.Is(err, cache.ErrNotFound) {
		return "", fmt.Errorf("get cache: %w", err)
	}

	if err == nil {
		return string(revision), nil
	}

	// A new token on every miss prevents expired or evicted revision entries
	// from making old grants visible again. Publish it before loading SQL grants.
	token, err := uuid.NewRandom()
	if err != nil {
		return "", err
	}

	revision = []byte(token.String())
	if err := c.cache.Set(ctx, key, revision, c.ttl); err != nil {
		return "", fmt.Errorf("set cache: %w", err)
	}

	return string(revision), nil
}

// InvalidateLegacyUserPermissions invalidates all action and membership variants
// for this user. In-flight SQL loads keep their old revision and cannot refill
// the entries that subsequent checks use.
func (s *Service) InvalidateLegacyUserPermissions(ctx context.Context, namespace string, requester identity.Requester) error {
	if s.legacyPermRevisions == nil || s.legacyPermRevisions.ttl == 0 || !requester.IsIdentityType(types.TypeUser, types.TypeServiceAccount) {
		return nil
	}

	// Transaction-local enumeration already bypasses the grant cache. Mutation
	// callers must invalidate after commit, when other checks can see the writes.
	if sqlstore.IsInTransaction(ctx) {
		return nil
	}

	userID, err := identity.IntIdentifier(requester.GetID())
	if err != nil {
		return err
	}

	err = s.legacyPermRevisions.cache.Delete(ctx, legacyPermissionRevisionKey(namespace, requester.GetOrgID(), userID))
	if err != nil && !errors.Is(err, cache.ErrNotFound) {
		// ClearUserPermissionCache has no error return. Stop consuming grant
		// entries in this service rather than retaining stale allows on failure.
		s.legacyPermRevisions.disabled.Store(true)
		return err
	}
	return nil
}

func legacyPermissionCacheKey(ns types.NamespaceInfo, query store.PermissionsQuery) string {
	actionSets := slices.Clone(query.ActionSets)
	slices.Sort(actionSets)

	teamIDs := slices.Clone(query.TeamIDs)
	slices.Sort(teamIDs)

	// Legacy scopes must not collide with modern Check's normalized scopes.
	// Include the complete query so caller-provided memberships and refreshed
	// role/admin state cannot reuse grants loaded for a different identity state.
	digest := sha256.Sum256(
		fmt.Appendf(
			nil,
			"%d/%d/%d/%q/%t/%q/%q/%v",
			ns.OrgID,
			query.OrgID,
			query.UserID,
			query.Role,
			query.IsServerAdmin,
			query.Action,
			actionSets,
			teamIDs,
		),
	)

	return fmt.Sprintf("%s.legacy_perm_%x", ns.Value, digest)
}

func (s *Service) getLegacyPermissionScopes(ctx context.Context, ns types.NamespaceInfo, query store.PermissionsQuery, skipCache bool) (scopes []string, cacheHit bool, err error) {
	// Transaction-local permissions must neither consume nor populate shared entries.
	cacheable := s.legacyPermCache != nil && s.legacyPermRevisions != nil && s.legacyPermRevisions.ttl != 0 && !s.legacyPermRevisions.disabled.Load() && !sqlstore.IsInTransaction(ctx)
	key := legacyPermissionCacheKey(ns, query)
	if cacheable {
		revision, err := s.legacyPermRevisions.get(ctx, ns, query.UserID)
		if err != nil {
			s.logger.Warn("Failed to read legacy permission cache revision", "error", err)
			cacheable = false
		} else {
			key = fmt.Sprintf("%s.%s", key, revision)
		}
	}
	if cacheable && !skipCache {
		if scopes, ok := s.legacyPermCache.Get(ctx, key); ok {
			return slices.Clone(scopes), true, nil
		}
	}

	grants, err := s.permissionStore.GetUserPermissions(ctx, ns, query)
	if err != nil {
		return nil, false, err
	}

	// Legacy evaluation needs original scopes, including the empty string for
	// action-only grants. An empty slice instead represents no grants at all.
	scopes = make([]string, 0, len(grants))
	for _, grant := range grants {
		scopes = append(scopes, grant.Scope)
	}

	if cacheable && ctx.Err() == nil {
		s.legacyPermCache.Set(ctx, key, slices.Clone(scopes))
	}

	return scopes, false, nil
}
