package rbac

import (
	"context"
	"fmt"

	"github.com/grafana/grafana/pkg/services/authz/rbac/store"
)

// Reuse the configured backend and TTLs, but keep LegacyCheck lookups independent
// of ordinary AuthZ Check. Primary and shadow LegacyCheck use the same entries.
func (s *Service) withLegacyCheckCaches() Service {
	service := *s
	service.idCache = legacyCheckCache[store.UserIdentifiers]{cache: s.idCache}
	service.userTeamCache = legacyCheckCache[[]int64]{cache: s.userTeamCache}
	service.basicRoleCache = legacyCheckCache[store.BasicRole]{cache: s.basicRoleCache}
	service.folderCache = legacyCheckCache[folderTree]{cache: s.folderCache}
	service.teamIDCache = legacyCheckCache[map[int64]string]{cache: s.teamIDCache}
	// Scope resolutions already have a LegacyCheck-specific cache. Grants stay uncached.
	return service
}

type legacyCheckCache[T any] struct {
	cache cacheWrap[T]
}

func (c legacyCheckCache[T]) Get(ctx context.Context, key string) (T, bool) {
	return c.cache.Get(ctx, legacyCheckLookupCacheKey(key))
}

func (c legacyCheckCache[T]) Set(ctx context.Context, key string, value T) {
	c.cache.Set(ctx, legacyCheckLookupCacheKey(key), value)
}

func legacyCheckLookupCacheKey(key string) string {
	return fmt.Sprintf("legacy_check:%s", key)
}
