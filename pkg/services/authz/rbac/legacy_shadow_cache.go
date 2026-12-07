package rbac

import (
	"context"
	"fmt"
	"time"

	"github.com/grafana/authlib/cache"
	lru "github.com/hashicorp/golang-lru/v2"
)

const (
	legacyShadowCacheSize = 1024
	legacyShadowCacheTTL  = 30 * time.Second
)

// legacyShadowCache bounds metadata retained by shadow checks without adding a
// cleanup goroutine. Expired entries are misses and remain eligible for eviction.
type legacyShadowCache struct {
	entries *lru.Cache[string, localEntry[[]byte]]
}

func newLegacyShadowCache() (*legacyShadowCache, error) {
	entries, err := lru.New[string, localEntry[[]byte]](legacyShadowCacheSize)
	if err != nil {
		return nil, fmt.Errorf("creating legacy shadow cache: %w", err)
	}
	return &legacyShadowCache{entries: entries}, nil
}

func (c *legacyShadowCache) Get(_ context.Context, key string) ([]byte, error) {
	entry, ok := c.entries.Get(key)
	if !ok || !time.Now().Before(entry.expiresAt) {
		return nil, cache.ErrNotFound
	}

	return entry.value, nil
}

func (c *legacyShadowCache) Set(_ context.Context, key string, value []byte, ttl time.Duration) error {
	c.entries.Add(key, localEntry[[]byte]{value: value, expiresAt: time.Now().Add(ttl)})
	return nil
}

func (c *legacyShadowCache) Delete(_ context.Context, key string) error {
	c.entries.Remove(key)
	return nil
}
