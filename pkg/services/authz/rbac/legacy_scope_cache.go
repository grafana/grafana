package rbac

import (
	"fmt"
	"slices"
	"time"

	"github.com/grafana/authlib/types"
	lru "github.com/hashicorp/golang-lru/v2"
)

const (
	legacyScopeCacheSize = 1024
	legacyScopeCacheTTL  = 30 * time.Second
)

type legacyScopeCacheKey struct {
	namespace string
	orgID     int64
	scope     string
	revision  uint64
}

func newLegacyScopeCacheKey(namespace types.NamespaceInfo, scope string, revision uint64) legacyScopeCacheKey {
	return legacyScopeCacheKey{
		namespace: namespace.Value,
		orgID:     namespace.OrgID,
		scope:     scope,
		revision:  revision,
	}
}

// The cache belongs to one AuthZ resolver configuration. Service copies used by
// shadow checks share it, but the deprecated AccessControl path does not.
type legacyScopeCache struct {
	entries *lru.Cache[legacyScopeCacheKey, localEntry[[]string]]
}

func newLegacyScopeCache() (*legacyScopeCache, error) {
	entries, err := lru.New[legacyScopeCacheKey, localEntry[[]string]](legacyScopeCacheSize)
	if err != nil {
		return nil, fmt.Errorf("creating legacy scope cache: %w", err)
	}

	return &legacyScopeCache{entries: entries}, nil
}

func (c *legacyScopeCache) get(key legacyScopeCacheKey) ([]string, bool) {
	entry, ok := c.entries.Get(key)
	if !ok || !time.Now().Before(entry.expiresAt) {
		return nil, false
	}

	return slices.Clone(entry.value), true
}

func (c *legacyScopeCache) set(key legacyScopeCacheKey, scopes []string) {
	c.entries.Add(key, localEntry[[]string]{value: slices.Clone(scopes), expiresAt: time.Now().Add(legacyScopeCacheTTL)})
}
