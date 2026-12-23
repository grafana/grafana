package definition

import (
	"encoding/json"
	"testing"
	"testing/fstest"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/stretchr/testify/require"
)

// unreadablePluginJSON is a PluginManifest with a member this plugin SDK does
// not know, as a newer one might write.
const unreadablePluginJSON = `{
	"apiVersion": "app.grafana.app/v1alpha1",
	"kind": "PluginManifest",
	"spec": {"id": "test-app", "server": true, "notYetKnown": true}
}`

const staleManifestJSON = `{"appName":"test-app","group":"stale.ext.grafana.app","versions":[{"name":"v1","served":true}]}`

func decodeDefinition(t *testing.T, plugin string) PluginDefinition {
	t.Helper()
	var def PluginDefinition
	require.NoError(t, json.Unmarshal([]byte(`{
		"jsonData": {"id": "test-app", "type": "app"},
		"plugin": `+plugin+`,
		"manifests": [`+staleManifestJSON+`]
	}`), &def))
	return def
}

func TestPluginDefinitionPluginManifestJSON(t *testing.T) {
	t.Run("round trips", func(t *testing.T) {
		def := decodeDefinition(t, pluginAPIJSON)
		require.NotNil(t, def.Plugin)
		require.NoError(t, def.Plugin.Err)
		require.Equal(t, "test-app", def.Plugin.Manifest.ID)

		raw, err := json.Marshal(def)
		require.NoError(t, err)
		var again PluginDefinition
		require.NoError(t, json.Unmarshal(raw, &again))
		require.NoError(t, again.Plugin.Err)
		require.Equal(t, def.Plugin.Manifest, again.Plugin.Manifest)

		group, ok := again.Group("things.ext.grafana.app")
		require.True(t, ok)
		require.Equal(t, "things.ext.grafana.app", group.Group)
		_, ok = again.Group("missing.ext.grafana.app")
		require.False(t, ok)
	})

	// A deployment list is decoded as a whole, so one entry whose manifest
	// this router cannot read must not fail the others.
	t.Run("an unreadable manifest is kept as an error", func(t *testing.T) {
		def := decodeDefinition(t, unreadablePluginJSON)
		require.NotNil(t, def.Plugin)
		require.Error(t, def.Plugin.Err)
		require.Len(t, def.Manifests, 1, "the app manifests are still read")
		_, ok := def.Group("things.ext.grafana.app")
		require.False(t, ok)

		_, err := json.Marshal(def)
		require.Error(t, err, "an unreadable manifest is not written back as an empty one")
	})

	t.Run("no plugin manifest", func(t *testing.T) {
		var def PluginDefinition
		require.NoError(t, json.Unmarshal([]byte(`{"jsonData":{"id":"test-app"},"manifests":[`+staleManifestJSON+`]}`), &def))
		require.Nil(t, def.Plugin)
		raw, err := json.Marshal(def)
		require.NoError(t, err)
		require.NotContains(t, string(raw), `"plugin"`)
	})
}

func TestApplyPluginManifest(t *testing.T) {
	t.Run("replaces the app manifests and settings", func(t *testing.T) {
		def := decodeDefinition(t, pluginAPIJSON)
		def.Settings = &app.ManifestData{Group: "test-app"}
		require.NoError(t, def.ApplyPluginManifest())

		require.NotNil(t, def.Settings)
		require.Equal(t, "test-app", def.Settings.Group)
		require.NotEmpty(t, def.Settings.Versions, "settings come from the plugin manifest")
		require.Len(t, def.Manifests, 1)
		require.Equal(t, "things.ext.grafana.app", def.Manifests[0].Group)
		require.Equal(t, "test-app", def.Manifests[0].AppName)
	})

	t.Run("an unreadable manifest leaves the definition alone", func(t *testing.T) {
		def := decodeDefinition(t, unreadablePluginJSON)
		require.Error(t, def.ApplyPluginManifest())
		require.Len(t, def.Manifests, 1)
		require.Equal(t, "stale.ext.grafana.app", def.Manifests[0].Group)
	})

	t.Run("another plugin's manifest leaves the definition alone", func(t *testing.T) {
		def := decodeDefinition(t, pluginAPIJSON)
		def.JSONData.ID = "other-app"
		require.ErrorContains(t, def.ApplyPluginManifest(), "does not match plugin")
		require.Len(t, def.Manifests, 1)
		require.Equal(t, "stale.ext.grafana.app", def.Manifests[0].Group)
	})

	t.Run("no plugin manifest", func(t *testing.T) {
		def := PluginDefinition{JSONData: plugins.JSONData{ID: "test-app"}, Manifests: []*app.ManifestData{{Group: "stale.ext.grafana.app"}}}
		require.NoError(t, def.ApplyPluginManifest())
		require.Len(t, def.Manifests, 1)
	})
}

func TestLoadInfoKeepsPluginManifest(t *testing.T) {
	legacy := `{"apiVersion":"apps.grafana.app/v1alpha2","kind":"AppManifest","spec":{"appName":"legacy","group":"legacy.ext.grafana.app","versions":[]}}`

	t.Run("plugin.api.json is kept and preferred", func(t *testing.T) {
		info, err := loadInfo(fstest.MapFS{
			pluginAPIManifestFile: &fstest.MapFile{Data: []byte(pluginAPIJSON)},
			appSDKManifestFile:    &fstest.MapFile{Data: []byte(legacy)},
		}, plugins.JSONData{ID: "test-app"}, Options{AppManifest: true})
		require.NoError(t, err)
		require.NotNil(t, info.Plugin)
		require.Equal(t, "test-app", info.Plugin.Manifest.ID)
		require.Len(t, info.Manifests, 1)
		require.Equal(t, "things.ext.grafana.app", info.Manifests[0].Group)
	})

	t.Run("an invalid plugin.api.json is skipped", func(t *testing.T) {
		info, err := loadInfo(fstest.MapFS{
			pluginAPIManifestFile: &fstest.MapFile{Data: []byte(pluginAPIJSON)},
		}, plugins.JSONData{ID: "other-app"}, Options{AppManifest: true})
		require.NoError(t, err)
		require.Nil(t, info.Plugin)
		require.Empty(t, info.Manifests)
		require.Nil(t, info.Settings)
	})

	t.Run("app-sdk-manifest.json alone", func(t *testing.T) {
		info, err := loadInfo(manifestFS(legacy), plugins.JSONData{ID: "test-app"}, Options{AppManifest: true})
		require.NoError(t, err)
		require.Nil(t, info.Plugin)
		require.Len(t, info.Manifests, 1)
		require.Equal(t, "legacy.ext.grafana.app", info.Manifests[0].Group)
	})
}
