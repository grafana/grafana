package pluginroute

import (
	"encoding/json"
	"maps"
	"testing"

	"github.com/stretchr/testify/require"

	sdkmanifest "github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/definition"
)

// testAppPlugin is an app plugin and the API group it declares.
type testAppPlugin struct {
	ID    string
	Info  plugins.Info
	Group sdkmanifest.GroupDefinition
}

// settingsDefinition is the plugin as the app settings handler reads it.
func settingsDefinition(plugin testAppPlugin) definition.PluginDefinition {
	return definition.PluginDefinition{JSONData: plugins.JSONData{ID: plugin.ID, Type: plugins.TypeApp, Info: plugin.Info}}
}

// inVersions is a kind's entry, the same in each named version.
func inVersions(entry sdkmanifest.VersionedKindDefinition, versions ...string) map[string]sdkmanifest.VersionedKindDefinition {
	out := make(map[string]sdkmanifest.VersionedKindDefinition, len(versions))
	for _, v := range versions {
		out[v] = entry
	}
	return out
}

func testVersionSchema(t testing.TB, raw string) *sdkmanifest.RawSchema {
	t.Helper()

	var schema sdkmanifest.RawSchema
	require.NoError(t, json.Unmarshal([]byte(raw), &schema))
	return &schema
}

// renamedKind is the group with its only kind renamed, without a schema, which
// would have to be renamed too.
func renamedKind(group sdkmanifest.GroupDefinition, name string) sdkmanifest.GroupDefinition {
	for _, kind := range group.Kinds {
		kind.Versions = maps.Clone(kind.Versions)
		for v, entry := range kind.Versions {
			entry.Schema = nil
			kind.Versions[v] = entry
		}
		group.Kinds = map[string]sdkmanifest.KindDefinition{name: kind}
	}
	return group
}

// editKind changes one kind of the group in place.
func editKind(group *sdkmanifest.GroupDefinition, name string, edit func(*sdkmanifest.KindDefinition)) {
	group.Kinds = maps.Clone(group.Kinds)
	kind := group.Kinds[name]
	kind.Versions = maps.Clone(kind.Versions)
	edit(&kind)
	group.Kinds[name] = kind
}

// editKindVersion changes one version of one kind of the group in place.
func editKindVersion(group *sdkmanifest.GroupDefinition, name, version string, edit func(*sdkmanifest.VersionedKindDefinition)) {
	editKind(group, name, func(kind *sdkmanifest.KindDefinition) {
		entry := kind.Versions[version]
		edit(&entry)
		kind.Versions[version] = entry
	})
}

// renameVersion renames a version of the group and of every kind in it.
func renameVersion(group *sdkmanifest.GroupDefinition, from, to string) {
	for i := range group.Versions {
		if group.Versions[i].Name == from {
			group.Versions[i].Name = to
		}
	}
	if group.PreferredVersion == from {
		group.PreferredVersion = to
	}
	for name := range group.Kinds {
		editKind(group, name, func(kind *sdkmanifest.KindDefinition) {
			if entry, ok := kind.Versions[from]; ok {
				delete(kind.Versions, from)
				kind.Versions[to] = entry
			}
		})
	}
}

// pluginHook is an admission hook the plugin answers in every version.
func pluginHook(ops ...sdkmanifest.AdmissionOperation) sdkmanifest.AdmissionHook {
	return sdkmanifest.AdmissionHook{Operations: ops, Default: &sdkmanifest.HookHandler{Engine: "plugin"}}
}

// testKindGroup serves the kinds, by name, at the resources given, in v1alpha1.
func testKindGroup(resources map[string]string) sdkmanifest.GroupDefinition {
	group := sdkmanifest.GroupDefinition{
		Group:            "example.ext.grafana.app",
		PreferredVersion: "v1alpha1",
		Versions:         []sdkmanifest.VersionDefinition{{Name: "v1alpha1", Served: true}},
		Kinds:            map[string]sdkmanifest.KindDefinition{},
	}
	for name, resource := range resources {
		group.Kinds[name] = sdkmanifest.KindDefinition{Resource: resource, Versions: inVersions(sdkmanifest.VersionedKindDefinition{}, "v1alpha1")}
	}
	return group
}

// clusterKind is a cluster-scoped kind served in the versions named.
func clusterKind(resource string, userReadable bool, versions ...string) sdkmanifest.KindDefinition {
	return sdkmanifest.KindDefinition{
		Resource:      resource,
		Plural:        resource,
		ClusterScoped: &sdkmanifest.ClusterScopedKind{UserReadable: userReadable},
		Versions:      inVersions(sdkmanifest.VersionedKindDefinition{}, versions...),
	}
}

// addKind adds a kind to the group without changing the group it was copied from.
func addKind(group *sdkmanifest.GroupDefinition, name string, kind sdkmanifest.KindDefinition) {
	group.Kinds = maps.Clone(group.Kinds)
	if group.Kinds == nil {
		group.Kinds = map[string]sdkmanifest.KindDefinition{}
	}
	group.Kinds[name] = kind
}
