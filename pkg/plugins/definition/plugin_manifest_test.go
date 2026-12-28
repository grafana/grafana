package definition

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/auth"
	"github.com/stretchr/testify/require"
	"k8s.io/kube-openapi/pkg/spec3"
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

func groupNames(pm *manifest.PluginManifest) []string {
	names := make([]string, 0, len(pm.APIs))
	for _, api := range pm.APIs {
		names = append(names, api.Group)
	}
	return names
}

func TestPluginDefinitionPluginManifestJSON(t *testing.T) {
	t.Run("round trips", func(t *testing.T) {
		def := decodeDefinition(t, pluginAPIJSON)
		require.NotNil(t, def.Plugin)
		require.Equal(t, "test-app", def.Plugin.ID)
		require.Equal(t, "test-app", def.JSONData.ID, "the other fields are still read")
		require.Len(t, def.Manifests, 1)

		raw, err := json.Marshal(def)
		require.NoError(t, err)
		require.Contains(t, string(raw), `"kind":"PluginManifest"`, "it is written as plugin.api.json is")
		var again PluginDefinition
		require.NoError(t, json.Unmarshal(raw, &again))
		require.Equal(t, def, again)

		group, ok := again.Group("things.ext.grafana.app")
		require.True(t, ok)
		require.Equal(t, "things.ext.grafana.app", group.Group)
		_, ok = again.Group("missing.ext.grafana.app")
		require.False(t, ok)
	})

	// A deployment list is decoded as a whole, so one entry whose manifest
	// this router cannot read must not fail the others.
	t.Run("an unreadable manifest is dropped", func(t *testing.T) {
		def := decodeDefinition(t, unreadablePluginJSON)
		require.Nil(t, def.Plugin)
		require.Len(t, def.Manifests, 1, "the app manifests are still read")

		raw, err := json.Marshal(def)
		require.NoError(t, err)
		require.NotContains(t, string(raw), `"plugin"`)
	})

	t.Run("no plugin manifest", func(t *testing.T) {
		var def PluginDefinition
		require.NoError(t, json.Unmarshal([]byte(`{"jsonData":{"id":"test-app"},"plugin":null,"manifests":[`+staleManifestJSON+`]}`), &def))
		require.Nil(t, def.Plugin)
		raw, err := json.Marshal(def)
		require.NoError(t, err)
		require.NotContains(t, string(raw), `"plugin"`)
	})
}

func TestApplyPluginManifest(t *testing.T) {
	t.Run("derives the app manifests and settings", func(t *testing.T) {
		def := decodeDefinition(t, pluginAPIJSON)
		def.Manifests = nil
		require.NoError(t, def.ApplyPluginManifest())

		require.NotNil(t, def.Settings)
		require.Equal(t, "test-app", def.Settings.Group)
		require.Len(t, def.Manifests, 1)
		require.Equal(t, "things.ext.grafana.app", def.Manifests[0].Group)
		require.Equal(t, "test-app", def.Manifests[0].AppName)
	})

	t.Run("replaces stale app manifests", func(t *testing.T) {
		def := decodeDefinition(t, pluginAPIJSON)
		def.Settings = &app.ManifestData{Group: "test-app"}
		require.NoError(t, def.ApplyPluginManifest())

		require.Len(t, def.Manifests, 1)
		require.Equal(t, "things.ext.grafana.app", def.Manifests[0].Group)
		require.NotEmpty(t, def.Settings.Versions, "settings come from the plugin manifest")
	})

	t.Run("another plugin's manifest leaves the definition alone", func(t *testing.T) {
		def := decodeDefinition(t, pluginAPIJSON)
		def.Manifests = nil
		def.JSONData.ID = "other-app"
		require.ErrorContains(t, def.ApplyPluginManifest(), "does not match plugin")
		require.Empty(t, def.Manifests)
		require.Nil(t, def.Settings)
	})

	t.Run("no plugin manifest", func(t *testing.T) {
		def := PluginDefinition{JSONData: plugins.JSONData{ID: "test-app"}, Manifests: []*app.ManifestData{{Group: "stale.ext.grafana.app"}}}
		require.NoError(t, def.ApplyPluginManifest())
		require.Len(t, def.Manifests, 1)
	})
}

func TestLoadInfoPluginManifest(t *testing.T) {
	legacy := `{"apiVersion":"apps.grafana.app/v1alpha2","kind":"AppManifest","spec":{"appName":"test-app","group":"legacy.ext.grafana.app","versions":[{"name":"v1","served":true}]}}`
	app := plugins.JSONData{
		ID:     "test-app",
		Type:   plugins.TypeApp,
		Name:   "Test App",
		Routes: []*plugins.Route{{Path: "upstream", Method: http.MethodGet, URL: "https://upstream.example"}},
	}

	settingsPaths := func(t *testing.T, pm *manifest.PluginManifest) []string {
		t.Helper()
		group, ok := PluginDefinition{Plugin: pm}.Group("test-app")
		require.True(t, ok, "the manifest has a settings group")
		var paths []string
		for _, version := range group.Versions {
			for path := range version.OpenAPI.Paths {
				paths = append(paths, path)
			}
		}
		return paths
	}
	hasProxyRoute := func(paths []string) bool {
		for _, path := range paths {
			if strings.HasPrefix(path, SettingsProxyRoot+"/upstream") {
				return true
			}
		}
		return false
	}

	t.Run("plugin.api.json is kept and preferred", func(t *testing.T) {
		info, err := loadInfo(fstest.MapFS{
			pluginAPIManifestFile: &fstest.MapFile{Data: []byte(pluginAPIJSON)},
			appSDKManifestFile:    &fstest.MapFile{Data: []byte(legacy)},
		}, app, Options{AppManifest: true})
		require.NoError(t, err)
		require.NotNil(t, info.Plugin)
		require.ElementsMatch(t, []string{"test-app", "things.ext.grafana.app"}, groupNames(info.Plugin))
		require.Len(t, info.Manifests, 1)
		require.Equal(t, "things.ext.grafana.app", info.Manifests[0].Group)

		require.False(t, hasProxyRoute(settingsPaths(t, info.Plugin)))
		group, _ := info.Group("test-app")
		require.Len(t, group.Versions, 1)
		require.Equal(t, "v1", group.Versions[0].Name)
		require.Equal(t, "v1", info.Settings.Versions[0].Name)
		require.Contains(t, info.Settings.Versions[0].OpenAPI.Paths, SettingsResourcesRoot+"/test")
	})

	t.Run("converted from plugin.json and app-sdk-manifest.json", func(t *testing.T) {
		info, err := loadInfo(manifestFS(legacy), app, Options{AppManifest: true})
		require.NoError(t, err)
		require.NotNil(t, info.Plugin)
		require.Equal(t, "test-app", info.Plugin.ID)
		require.Equal(t, "Test App", info.Plugin.Title)
		require.ElementsMatch(t, []string{"test-app", "legacy.ext.grafana.app"}, groupNames(info.Plugin))
		require.True(t, hasProxyRoute(settingsPaths(t, info.Plugin)))

		require.Len(t, info.Manifests, 1, "the app manifests are kept as loaded")
		require.Equal(t, "legacy.ext.grafana.app", info.Manifests[0].Group)
	})

	t.Run("the router projects native and converted APIs", func(t *testing.T) {
		opts := Options{ProjectPluginManifest: true}
		native, err := loadInfo(fstest.MapFS{
			pluginAPIManifestFile: &fstest.MapFile{Data: []byte(pluginAPIJSON)},
		}, app, opts)
		require.NoError(t, err)
		require.Len(t, native.Manifests, 1)
		require.Equal(t, "things.ext.grafana.app", native.Manifests[0].Group)
		require.NotNil(t, native.Settings)
		require.Equal(t, "v1", native.Settings.Versions[0].Name)

		converted, err := loadInfo(manifestFS(legacy), app, opts)
		require.NoError(t, err)
		require.Len(t, converted.Manifests, 1)
		require.Equal(t, "legacy.ext.grafana.app", converted.Manifests[0].Group)
		require.NotNil(t, converted.Settings)
		require.Contains(t, converted.Settings.Versions[0].OpenAPI.Paths, SettingsProxyRoot+"/upstream")
	})

	t.Run("converted from plugin.json alone", func(t *testing.T) {
		info, err := loadInfo(fstest.MapFS{}, app, Options{AppManifest: true})
		require.NoError(t, err)
		require.NotNil(t, info.Plugin)
		require.Equal(t, []string{"test-app"}, groupNames(info.Plugin))
		require.Empty(t, info.Manifests)
	})

	t.Run("a plugin other than an app", func(t *testing.T) {
		ds := plugins.JSONData{ID: "test-datasource", Type: plugins.TypeDataSource, Name: "Test"}
		ds.IAM = &auth.IAM{Permissions: []auth.Permission{{Action: "datasources:read", Scope: "datasources:*"}}}
		info, err := loadInfo(fstest.MapFS{}, ds, Options{AppManifest: true})
		require.NoError(t, err)
		require.NotNil(t, info.Plugin, "every plugin has one, even without an API")
		require.Equal(t, "Test", info.Plugin.Title)
		require.Empty(t, info.Plugin.APIs)
		require.Equal(t, []manifest.Permission{{Action: "datasources:read", Scope: "datasources:*"}}, info.Plugin.Access.Permissions)

		info, err = loadInfo(manifestFS(legacy), ds, Options{AppManifest: true})
		require.NoError(t, err)
		require.NotNil(t, info.Plugin)
		require.Equal(t, []string{"legacy.ext.grafana.app"}, groupNames(info.Plugin))
	})

	t.Run("an invalid plugin.api.json is skipped", func(t *testing.T) {
		other := app
		other.ID = "other-app"
		info, err := loadInfo(fstest.MapFS{
			pluginAPIManifestFile: &fstest.MapFile{Data: []byte(pluginAPIJSON)},
		}, other, Options{AppManifest: true})
		require.NoError(t, err)
		require.Nil(t, info.Plugin)
		require.Empty(t, info.Manifests)
		require.Nil(t, info.Settings)
	})

	t.Run("no app manifests asked for", func(t *testing.T) {
		info, err := loadInfo(manifestFS(legacy), app, Options{})
		require.NoError(t, err)
		require.NotNil(t, info.Plugin, "the plugin manifest is loaded anyway")
		require.ElementsMatch(t, []string{"test-app", "legacy.ext.grafana.app"}, groupNames(info.Plugin))
		require.Empty(t, info.Manifests)
		require.Nil(t, info.Settings)
	})
}

func TestLegacySettingsRetainExplicitProxyDeclaration(t *testing.T) {
	// Even an invalid explicit proxy suppresses the fallback from plugin.json.
	def := appWithRoutes([]*plugins.Route{{Path: "legacy", URL: "https://legacy.example"}})
	def.Settings = &app.ManifestData{Group: def.JSONData.ID, Versions: []app.ManifestVersion{{
		Name: SettingsAPIVersion, Served: true,
		OpenAPI: app.ManifestVersionOpenAPI{Paths: map[string]spec3.PathProps{
			SettingsProxyRoot + "/bad": {Get: &spec3.Operation{}},
		}},
	}}}
	require.ErrorContains(t, def.FillPluginManifest(), "must declare")
	require.NotNil(t, def.Plugin)
	raw, err := json.Marshal(def)
	require.NoError(t, err)

	var legacy pluginDefinitionFields
	require.NoError(t, json.Unmarshal(raw, &legacy))
	old := PluginDefinition(legacy)
	require.ErrorContains(t, old.LoadSettings(), "must declare")
	require.Empty(t, settingsPaths(t, old.Settings))

	require.NoError(t, def.ApplyPluginManifest())
	require.Empty(t, settingsPaths(t, def.Settings))
}

func TestStableErrorText(t *testing.T) {
	a, b := errors.New("a"), errors.New("b")
	require.Equal(t, StableErrorText(errors.Join(a, b)), StableErrorText(errors.Join(b, a)))
	require.NotEqual(t, StableErrorText(errors.Join(a, b)), StableErrorText(a))
}

func TestServableManifestLeavesOutWhatIsInvalid(t *testing.T) {
	def := decodeDefinition(t, pluginAPIJSON)
	pm := *def.Plugin
	served := pm.APIs[1]
	core := served
	core.Group = "dashboard.grafana.app"
	pm.APIs = append(pm.APIs, core)
	reader := manifest.Role{Title: "Reader", Kinds: []manifest.RoleKind{
		{Group: "test-app", Kind: "Settings", Verbs: []string{"get"}},
		{Group: "dashboard.grafana.app", Kind: "Settings", Verbs: []string{"get"}},
	}}
	gone := manifest.Role{Title: "Gone", Kinds: []manifest.RoleKind{{Group: "dashboard.grafana.app", Kind: "Settings", Verbs: []string{"get"}}}}
	pm.Roles = manifest.PluginRoles{
		Declare:  map[string]manifest.Role{"reader": reader, "gone": gone},
		Bindings: &manifest.RoleBindings{Viewer: []string{"reader", "gone"}},
	}

	valid, err := servableManifest(pm)
	require.ErrorContains(t, err, `group "dashboard.grafana.app" is left out`)
	require.NotNil(t, valid)
	require.Equal(t, []string{"test-app", "things.ext.grafana.app"}, groupNames(valid))
	require.Equal(t, []manifest.RoleKind{reader.Kinds[0]}, valid.Roles.Declare["reader"].Kinds, "a role keeps its kinds in the groups left")
	require.NotContains(t, valid.Roles.Declare, "gone")
	require.Equal(t, []string{"reader"}, valid.Roles.Bindings.Viewer)
	require.Len(t, valid.Access.Kinds, 1, "the access is kept")

	t.Run("nothing is left without a valid settings group", func(t *testing.T) {
		broken := *def.Plugin
		broken.APIs = broken.APIs[1:]
		valid, err := servableManifest(broken)
		require.Error(t, err)
		require.Nil(t, valid)
	})
}

// An app whose ID a plugin manifest does not allow keeps its settings routes,
// declared by its settings manifest.
func TestSettingsGroupWithoutAPluginManifest(t *testing.T) {
	p := PluginDefinition{JSONData: plugins.JSONData{ID: "example-app-with-backend", Type: plugins.TypeApp,
		Routes: []*plugins.Route{{Path: "api/*", URL: "https://example"}}}}
	require.Error(t, p.FillPluginManifest(), "the ID does not end in -app")
	require.Nil(t, p.Plugin)
	require.NoError(t, p.LoadSettings())

	group, ok, err := p.SettingsGroup()
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "example-app-with-backend", group.Group)
	require.Contains(t, group.Versions[0].OpenAPI.Paths, SettingsProxyRoot+"/api/{path:*}")

	_, ok, err = PluginDefinition{JSONData: p.JSONData}.SettingsGroup()
	require.NoError(t, err)
	require.False(t, ok, "nothing declares the settings")
}

func TestPluginDefinitionAPIGroups(t *testing.T) {
	widgets := &app.ManifestData{AppName: "test-app", Group: "widgets.ext.grafana.app",
		Versions: []app.ManifestVersion{{Name: "v1", Served: true}}}
	stale := &app.ManifestData{Group: "stale.ext.grafana.app"}

	t.Run("an entry without a plugin manifest converts its app manifests", func(t *testing.T) {
		p := PluginDefinition{JSONData: plugins.JSONData{ID: "test-app"}, Manifests: []*app.ManifestData{widgets, nil}}
		require.Equal(t, []string{"widgets.ext.grafana.app"}, p.APIGroupNames())
		group, err := p.APIGroup("widgets.ext.grafana.app")
		require.NoError(t, err)
		require.Equal(t, "widgets.ext.grafana.app", group.Group)
		require.Len(t, group.Versions, 1)
		require.Equal(t, "v1", group.Versions[0].Name)
		require.Same(t, widgets, p.AppManifest("widgets.ext.grafana.app"))
		_, err = p.APIGroup("other.ext.grafana.app")
		require.ErrorContains(t, err, "does not declare group")
	})

	t.Run("a plugin manifest's groups come first, and only it declares them", func(t *testing.T) {
		gadgets := manifest.GroupDefinition{Group: "gadgets.ext.grafana.app"}
		p := PluginDefinition{
			JSONData:  plugins.JSONData{ID: "test-app"},
			Plugin:    &manifest.PluginManifest{ID: "test-app", APIs: []manifest.GroupDefinition{{Group: "test-app"}, gadgets}},
			Manifests: []*app.ManifestData{stale},
		}
		require.Equal(t, []string{"gadgets.ext.grafana.app", "stale.ext.grafana.app"}, p.APIGroupNames(),
			"the settings group is left out, and a group only an app manifest names is still tried")
		group, err := p.APIGroup("gadgets.ext.grafana.app")
		require.NoError(t, err)
		require.Equal(t, gadgets, group)
		require.Nil(t, p.AppManifest("gadgets.ext.grafana.app"))
		_, err = p.APIGroup("stale.ext.grafana.app")
		require.ErrorContains(t, err, "does not declare group", "a stale app manifest never brings back a group")
	})
}

func TestFillPluginManifestReportsIncompleteAccess(t *testing.T) {
	const group = "example.ext.grafana.app"
	newVersion := func() []app.ManifestVersion { return []app.ManifestVersion{{Name: "v1", Served: true}} }
	for name, tc := range map[string]struct {
		manifest *app.ManifestData
		want     bool
	}{
		"complete": {&app.ManifestData{Group: group, Versions: newVersion(), PreferredVersion: "v1", ExtraPermissions: &app.Permissions{
			AccessKinds: []app.KindPermission{{Group: "folder.grafana.app", Resource: "folders", Actions: []app.KindPermissionAction{"get"}}},
		}}, false},
		"a role that can't be converted": {&app.ManifestData{Group: group, Versions: newVersion(), PreferredVersion: "v1",
			RoleBindings: &app.ManifestRoleBindings{Additional: map[string][]string{"team": {"reader"}}}}, true},
		"access that isn't valid": {&app.ManifestData{Group: group, Versions: newVersion(), PreferredVersion: "v1", ExtraPermissions: &app.Permissions{
			AccessKinds: []app.KindPermission{{Group: "folder.grafana.app"}},
		}}, true},
		"only a group left out": {&app.ManifestData{Group: "not-allowed.example.com", Versions: newVersion(), PreferredVersion: "v1"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			p := PluginDefinition{JSONData: plugins.JSONData{ID: "example-app", Type: plugins.TypeApp}, Manifests: []*app.ManifestData{tc.manifest}}
			err := p.FillPluginManifest()
			require.Equal(t, tc.want || name == "only a group left out", err != nil, "%v", err)
			require.NotNil(t, p.Plugin)
			require.Equal(t, tc.want, p.AccessIncomplete)

			// A publisher converts the definition, and the router reads the result.
			raw, err := json.Marshal(p)
			require.NoError(t, err)
			var read PluginDefinition
			require.NoError(t, json.Unmarshal(raw, &read))
			require.Equal(t, tc.want, read.AccessIncomplete)
		})
	}
}
