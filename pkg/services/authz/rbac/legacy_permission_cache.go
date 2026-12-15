package rbac

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"

	"github.com/grafana/authlib/types"

	"github.com/grafana/grafana/pkg/services/authz/rbac/store"
	"github.com/grafana/grafana/pkg/services/sqlstore"
)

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
	cacheable := s.legacyPermCache != nil && !sqlstore.IsInTransaction(ctx)
	key := legacyPermissionCacheKey(ns, query)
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
