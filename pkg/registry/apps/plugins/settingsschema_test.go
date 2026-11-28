package plugins

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/apps/plugins/pkg/app/settingsschema"
	pluginslib "github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/manager/pluginfakes"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
)

func pluginWithFiles(t *testing.T, id string, files map[string]string) pluginstore.Plugin {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	return pluginstore.Plugin{
		JSONData: pluginslib.JSONData{ID: id, Type: pluginslib.TypeApp},
		FS:       pluginslib.NewLocalFS(dir),
	}
}

func TestLocalSettingsSchemaProvider(t *testing.T) {
	store := pluginstore.NewFakePluginStore(
		pluginWithFiles(t, "schema-app", map[string]string{
			"plugin.json":          `{}`,
			"schema/v0alpha1.json": `{"settings": {"spec": {"type": "object", "properties": {"model": {"type": "string"}}}}}`,
		}),
		pluginWithFiles(t, "plain-app", map[string]string{"plugin.json": `{}`}),
		pluginWithFiles(t, "broken-app", map[string]string{"schema/v0alpha1.json": `{"settings": {"spec": {"type": "string"}}}`}),
		pluginstore.Plugin{
			JSONData: pluginslib.JSONData{ID: "cdn-app", Type: pluginslib.TypeApp},
			FS:       &pluginfakes.FakePluginFS{TypeFunc: func() pluginslib.FSType { return pluginslib.FSTypeCDN }},
		},
	)
	p := newLocalSettingsSchemaProvider(store)
	ctx := context.Background()

	s, err := p.GetSettingsSchema(ctx, settingsschema.PluginRef{ID: "schema-app", Version: "1.0.0"})
	require.NoError(t, err)
	require.NotNil(t, s.Spec)
	assert.Contains(t, s.Spec.Properties, "model")

	_, err = p.GetSettingsSchema(ctx, settingsschema.PluginRef{ID: "plain-app"})
	require.ErrorIs(t, err, settingsschema.ErrNoSchema, "the plugin's files are here and hold no schema, so the CDN is not asked")

	_, err = p.GetSettingsSchema(ctx, settingsschema.PluginRef{ID: "not-installed"})
	require.ErrorIs(t, err, settingsschema.ErrNotFound, "a plugin not loaded here is left to the next provider")
	require.NotErrorIs(t, err, settingsschema.ErrNoSchema)

	_, err = p.GetSettingsSchema(ctx, settingsschema.PluginRef{ID: "cdn-app"})
	require.ErrorIs(t, err, settingsschema.ErrNotFound, "a plugin loaded from a CDN is left to the CDN provider")
	require.NotErrorIs(t, err, settingsschema.ErrNoSchema)

	_, err = p.GetSettingsSchema(ctx, settingsschema.PluginRef{ID: "broken-app"})
	require.Error(t, err)
	assert.NotErrorIs(t, err, settingsschema.ErrNotFound)
}
