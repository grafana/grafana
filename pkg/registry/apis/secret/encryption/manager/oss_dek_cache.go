package manager

import (
	"context"
	"sync"
	"time"

	"github.com/grafana/grafana/pkg/registry/apis/secret/encryption"
	"github.com/grafana/grafana/pkg/setting"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

type namespacedKey struct {
	namespace string
	value     string
}

type ossDataKeyCache struct {
	tracer       trace.Tracer
	mtx          sync.RWMutex
	byId         map[namespacedKey]encryption.DataKeyCacheEntry
	byLabel      map[namespacedKey]encryption.DataKeyCacheEntry
	cacheTTL     time.Duration
	readsByID    *cacheReadCounters
	readsByLabel *cacheReadCounters
}

func ProvideOSSDataKeyCache(tracer trace.Tracer, cfg *setting.Cfg) encryption.DataKeyCache {
	return &ossDataKeyCache{
		tracer:       tracer,
		byId:         make(map[namespacedKey]encryption.DataKeyCacheEntry),
		byLabel:      make(map[namespacedKey]encryption.DataKeyCacheEntry),
		cacheTTL:     cfg.SecretsManagement.DataKeysCacheTTL,
		readsByID:    cacheReadsByID,
		readsByLabel: cacheReadsByLabel,
	}
}

func (c *ossDataKeyCache) GetById(ctx context.Context, namespace, id string) (encryption.DataKeyCacheEntry, bool, error) {
	_, span := c.tracer.Start(ctx, "GetById", trace.WithAttributes(
		attribute.String("namespace", namespace),
		attribute.String("id", id),
	))
	defer span.End()

	return c.get(c.byId, namespacedKey{namespace, id}, c.readsByID)
}

func (c *ossDataKeyCache) GetByLabel(ctx context.Context, namespace, label string) (encryption.DataKeyCacheEntry, bool, error) {
	_, span := c.tracer.Start(ctx, "ossDataKeyCache.GetByLabel", trace.WithAttributes(
		attribute.String("namespace", namespace),
		attribute.String("label", label),
	))
	defer span.End()

	return c.get(c.byLabel, namespacedKey{namespace, label}, c.readsByLabel)
}

func (c *ossDataKeyCache) get(entries map[namespacedKey]encryption.DataKeyCacheEntry, key namespacedKey, reads *cacheReadCounters) (encryption.DataKeyCacheEntry, bool, error) {
	c.mtx.RLock()
	defer c.mtx.RUnlock()

	entry, exists := entries[key]
	if !exists {
		reads.absent.Inc()
		return entry, false, nil
	}
	if validateErr := encryption.ValidateDataKeyCacheEntryNamespace(key.namespace, entry); validateErr != nil {
		reads.namespaceMismatch.Inc()
		return encryption.DataKeyCacheEntry{}, false, validateErr
	}
	if entry.IsExpired() {
		reads.expired.Inc()
		return entry, false, nil
	}

	reads.hit.Inc()
	return entry, true, nil
}

func (c *ossDataKeyCache) Set(ctx context.Context, namespace string, entry encryption.DataKeyCacheEntry) error {
	_, span := c.tracer.Start(ctx, "ossDataKeyCache.Set", trace.WithAttributes(
		attribute.String("namespace", namespace),
		attribute.String("id", entry.Id),
		attribute.String("label", entry.Label),
	))
	defer span.End()

	if err := encryption.ValidateDataKeyCacheEntryNamespace(namespace, entry); err != nil {
		return err
	}

	span.AddEvent("will wait for mutex")
	c.mtx.Lock()
	defer c.mtx.Unlock()
	span.AddEvent("mutex acquired")

	entry.Expiration = time.Now().Add(c.cacheTTL)

	c.byId[namespacedKey{namespace, entry.Id}] = entry
	c.byLabel[namespacedKey{namespace, entry.Label}] = entry
	return nil
}

func (c *ossDataKeyCache) RemoveExpired(ctx context.Context) {
	_, span := c.tracer.Start(ctx, "ossDataKeyCache.RemoveExpired")
	defer span.End()

	c.mtx.Lock()
	defer c.mtx.Unlock()

	for key, entry := range c.byId {
		if entry.IsExpired() {
			delete(c.byId, key)
		}
	}

	for key, entry := range c.byLabel {
		if entry.IsExpired() {
			delete(c.byLabel, key)
		}
	}
}

func (c *ossDataKeyCache) Flush(ctx context.Context, namespace string) {
	_, span := c.tracer.Start(ctx, "ossDataKeyCache.Flush", trace.WithAttributes(
		attribute.String("namespace", namespace),
	))
	defer span.End()

	c.mtx.Lock()
	defer c.mtx.Unlock()

	for key := range c.byId {
		if key.namespace == namespace {
			delete(c.byId, key)
		}
	}

	for key := range c.byLabel {
		if key.namespace == namespace {
			delete(c.byLabel, key)
		}
	}
}
