package accesscontrol

import "sync"

// ScopeResolverRegistry shares registrations without sharing evaluation caches.
// Consumers holding the registry also see resolvers registered later.
type ScopeResolverRegistry struct {
	mu        sync.RWMutex
	resolvers map[string]ScopeAttributeResolver
	revision  uint64
}

func NewScopeResolverRegistry() *ScopeResolverRegistry {
	return &ScopeResolverRegistry{
		resolvers: make(map[string]ScopeAttributeResolver),
	}
}

func (r *ScopeResolverRegistry) Register(prefix string, resolver ScopeAttributeResolver) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.resolvers == nil {
		r.resolvers = make(map[string]ScopeAttributeResolver)
	}
	r.resolvers[prefix] = resolver
	r.revision++
}

func (r *ScopeResolverRegistry) Get(prefix string) (ScopeAttributeResolver, bool) {
	resolver, _, ok := r.GetWithRevision(prefix)
	return resolver, ok
}

// GetWithRevision snapshots a resolver and the invalidation generation together.
// Consumers own their caches; results from an older generation cannot be reused.
func (r *ScopeResolverRegistry) GetWithRevision(prefix string) (ScopeAttributeResolver, uint64, bool) {
	if r == nil {
		return nil, 0, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	resolver, ok := r.resolvers[prefix]

	return resolver, r.revision, ok
}

// Invalidate advances all consumers without retaining per-resource invalidation keys.
// In-flight lookups keep their old revision and cannot populate the new generation.
func (r *ScopeResolverRegistry) Invalidate() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	r.revision++
}

func (r *ScopeResolverRegistry) HasResolvers() bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	return len(r.resolvers) > 0
}
