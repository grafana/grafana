package meta

import (
	"context"
	"time"

	"github.com/grafana/grafana/pkg/plugins/pluginassets/modulehash"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
)

const (
	defaultLocalTTL = 1 * time.Hour
)

// LocalProvider retrieves plugin metadata for locally installed plugins.
// It uses the plugin store to access plugins that have already been loaded.
type LocalProvider struct {
	store          pluginstore.Store
	moduleHashCalc *modulehash.Calculator
}

// NewLocalProvider creates a new LocalProvider for locally installed plugins.
func NewLocalProvider(pluginStore pluginstore.Store, moduleHashCalc *modulehash.Calculator) *LocalProvider {
	return &LocalProvider{
		store:          pluginStore,
		moduleHashCalc: moduleHashCalc,
	}
}

func (p *LocalProvider) Name() string {
	return "local"
}

// Resolve retrieves plugin metadata for locally installed plugins.
func (p *LocalProvider) Resolve(ctx context.Context, ref PluginRef) Resolution {
	plugin, exists := p.store.Plugin(ctx, ref.ID)
	if !exists {
		return Absent("")
	}

	moduleHash := p.moduleHashCalc.ModuleHash(ctx, ref.ID, ref.Version)
	return Found(pluginStorePluginToMeta(plugin, moduleHash), defaultLocalTTL)
}
