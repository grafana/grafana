package resource

import (
	"slices"
	"sync"

	"github.com/grafana/grafana-app-sdk/app"
	sdkresource "github.com/grafana/grafana-app-sdk/resource"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// HybridSearchConfigRegistry tracks manifest opt-in independently of index
// rebuilds, so disabling hybrid search does not wait for an index update.
type HybridSearchConfigRegistry struct {
	mu      sync.RWMutex
	configs map[schema.GroupResource]hybridSearchConfig
}

type hybridSearchConfig struct {
	enabled        bool
	cluster        bool
	clusterEnabled bool
	kind           string
}

type hybridSearchConfigSource interface {
	lookup(group, resource string) hybridSearchConfig
}

func NewHybridSearchConfigRegistry(manifests []*app.ManifestData) *HybridSearchConfigRegistry {
	r := &HybridSearchConfigRegistry{}
	r.Reload(manifests)
	return r
}

func (r *HybridSearchConfigRegistry) Enabled(group, resource string) bool {
	return r.lookup(group, resource).enabled
}

func (r *HybridSearchConfigRegistry) lookup(group, resource string) hybridSearchConfig {
	if r == nil {
		return hybridSearchConfig{}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.configs[schema.GroupResource{Group: group, Resource: resource}]
}

// Reload replaces the snapshot, with later sources and the first manifest
// within each source winning. A winning resource's absent or false declarations
// also override older versions, even when it declares no search fields.
func (r *HybridSearchConfigRegistry) Reload(sources ...[]*app.ManifestData) {
	configs := make(map[schema.GroupResource]hybridSearchConfig)
	for _, source := range slices.Backward(sources) {
		for _, manifest := range source {
			if manifest == nil {
				continue
			}
			declared := make(map[schema.GroupResource]hybridSearchConfig)
			for _, version := range manifest.Versions {
				for _, kind := range version.Kinds {
					key := schema.GroupResource{Group: manifest.Group, Resource: kind.Resource}
					config := declared[key]
					scope := sdkresource.SchemaScope(kind.Scope)
					config.cluster = config.cluster || scope == sdkresource.ClusterScope
					if config.kind == "" {
						config.kind = kind.Kind
					}
					if version.Served && kind.HasHybridEndpoint() {
						switch scope {
						case sdkresource.NamespacedScope:
							if !config.enabled {
								config.enabled = true
								config.kind = kind.Kind
							}
						case sdkresource.ClusterScope:
							if !config.clusterEnabled {
								config.clusterEnabled = true
								config.kind = kind.Kind
							}
						}
					}
					declared[key] = config
				}
			}
			for key, config := range declared {
				if _, claimed := configs[key]; !claimed {
					configs[key] = config
				}
			}
		}
	}
	r.mu.Lock()
	r.configs = configs
	r.mu.Unlock()
}
