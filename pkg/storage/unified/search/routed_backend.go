package search

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

// routedSearchBackend keeps local maintenance on the default backend. Remote
// indexes are created only when a dashboard build is enabled for a namespace.
type routedSearchBackend struct {
	resource.SearchBackend
	newRemote   func(resource.NamespacedResource) (*grpcSearchBackend, error)
	enabled     func(string) bool
	closeRemote func()

	mu      sync.RWMutex
	remotes map[resource.NamespacedResource]*grpcSearchBackend
}

func (b *routedSearchBackend) useRemote(key resource.NamespacedResource) bool {
	return key.Namespace != "" && key.Group == dashboardGroup && key.Resource == dashboardResource && b.enabled(key.Namespace)
}

func (b *routedSearchBackend) remote(key resource.NamespacedResource) *grpcSearchBackend {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.remotes[key]
}

func (b *routedSearchBackend) GetIndex(key resource.NamespacedResource) resource.ResourceIndex {
	if !b.useRemote(key) {
		return b.SearchBackend.GetIndex(key)
	}
	if remote := b.remote(key); remote != nil {
		return remote.GetIndex(key)
	}
	return nil
}

func (b *routedSearchBackend) PeekIndex(key resource.NamespacedResource) resource.ResourceIndex {
	if !b.useRemote(key) {
		return b.SearchBackend.PeekIndex(key)
	}
	if remote := b.remote(key); remote != nil {
		return remote.PeekIndex(key)
	}
	return nil
}

func (b *routedSearchBackend) remoteIndexes() map[resource.NamespacedResource]*grpcSearchBackend {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return maps.Clone(b.remotes)
}

func (b *routedSearchBackend) GetOpenIndexes() []resource.NamespacedResource {
	keys := b.SearchBackend.GetOpenIndexes()
	for key, remote := range b.remoteIndexes() {
		if !b.useRemote(key) {
			continue
		}
		keys = slices.DeleteFunc(slices.Clone(keys), func(local resource.NamespacedResource) bool { return local == key })
		if remote.PeekIndex(key) != nil {
			keys = append(keys, key)
		}
	}
	return keys
}

func (b *routedSearchBackend) getOrCreateRemote(key resource.NamespacedResource) (*grpcSearchBackend, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if remote := b.remotes[key]; remote != nil {
		return remote, nil
	}
	remote, err := b.newRemote(key)
	if err != nil {
		return nil, err
	}
	if b.remotes == nil {
		b.remotes = make(map[resource.NamespacedResource]*grpcSearchBackend)
	}
	b.remotes[key] = remote
	return remote, nil
}

func (b *routedSearchBackend) BuildIndex(ctx context.Context, key resource.NamespacedResource, size int64, reason string, build resource.BuildFn, update resource.UpdateFn, rebuild bool, lastImportTime time.Time, maxFreshSnapshotAge time.Duration, opts resource.BuildIndexOptions) (resource.ResourceIndex, error) {
	if !b.useRemote(key) {
		return b.SearchBackend.BuildIndex(ctx, key, size, reason, build, update, rebuild, lastImportTime, maxFreshSnapshotAge, opts)
	}
	remote, err := b.getOrCreateRemote(key)
	if err != nil {
		return nil, err
	}
	return remote.BuildIndex(ctx, key, size, reason, build, update, rebuild, lastImportTime, maxFreshSnapshotAge, opts)
}

func (b *routedSearchBackend) Stop() {
	for _, remote := range b.remoteIndexes() {
		remote.Stop()
	}
	if b.closeRemote != nil {
		b.closeRemote()
	}
	b.SearchBackend.Stop()
}
