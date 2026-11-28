package plugins

import (
	"context"

	"github.com/grafana/grafana-plugin-sdk-go/experimental/pluginschema"

	"github.com/grafana/grafana/apps/plugins/pkg/app/settingsschema"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
	schemafile "github.com/grafana/grafana/pkg/services/pluginsintegration/settingsschema"
)

var _ settingsschema.Provider = (*localSettingsSchemaProvider)(nil)

// localSettingsSchemaProvider reads the schema file of plugins loaded by this
// instance from their files, through the settingsschema cache and its file guards.
type localSettingsSchemaProvider struct {
	store pluginstore.Store
	cache *schemafile.Cache
}

func newLocalSettingsSchemaProvider(store pluginstore.Store) *localSettingsSchemaProvider {
	return &localSettingsSchemaProvider{store: store, cache: schemafile.NewCache()}
}

func (p *localSettingsSchemaProvider) Name() string {
	return "local"
}

func (p *localSettingsSchemaProvider) GetSettingsSchema(ctx context.Context, ref settingsschema.PluginRef) (*pluginschema.Settings, error) {
	plugin, ok := p.store.Plugin(ctx, ref.ID)
	// Plugins loaded from a CDN have no files here; the CDN provider reads them.
	if !ok || plugin.FS == nil || plugin.FS.Type().CDN() {
		return nil, settingsschema.ErrNotFound
	}
	s, _, err := p.cache.Get(plugin.ID, plugin.FS)
	if err != nil {
		return nil, err
	}
	if s == nil {
		// The files are here, so asking elsewhere cannot find a schema.
		return nil, settingsschema.ErrNoSchema
	}
	return s, nil
}
