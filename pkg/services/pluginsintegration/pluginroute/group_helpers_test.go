package pluginroute

import (
	"encoding/json"
	"maps"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/definition"
)

// testAppPlugin is an app plugin and the API group it declares.
type testAppPlugin struct {
	ID    string
	Info  plugins.Info
	Group manifest.GroupDefinition
}

// settingsDefinition is the plugin as the app settings handler reads it.
func settingsDefinition(plugin testAppPlugin) definition.PluginDefinition {
	return definition.PluginDefinition{JSONData: plugins.JSONData{ID: plugin.ID, Type: plugins.TypeApp, Info: plugin.Info}}
}

// inVersions is a kind's entry, the same in each named version.
func inVersions(entry manifest.VersionedKindDefinition, versions ...string) map[string]manifest.VersionedKindDefinition {
	out := make(map[string]manifest.VersionedKindDefinition, len(versions))
	for _, v := range versions {
		out[v] = entry
	}
	return out
}

func testVersionSchema(t testing.TB, raw string) *manifest.RawSchema {
	t.Helper()

	var schema manifest.RawSchema
	require.NoError(t, json.Unmarshal([]byte(raw), &schema))
	return &schema
}

// renamedKind is the group with its only kind renamed, without a schema, which
// would have to be renamed too.
func renamedKind(group manifest.GroupDefinition, name string) manifest.GroupDefinition {
	for _, kind := range group.Kinds {
		kind.Versions = maps.Clone(kind.Versions)
		for v, entry := range kind.Versions {
			entry.Schema = nil
			kind.Versions[v] = entry
		}
		group.Kinds = map[string]manifest.KindDefinition{name: kind}
	}
	return group
}

// editKind changes one kind of the group in place.
func editKind(group *manifest.GroupDefinition, name string, edit func(*manifest.KindDefinition)) {
	group.Kinds = maps.Clone(group.Kinds)
	kind := group.Kinds[name]
	kind.Versions = maps.Clone(kind.Versions)
	edit(&kind)
	group.Kinds[name] = kind
}

// editKindVersion changes one version of one kind of the group in place.
func editKindVersion(group *manifest.GroupDefinition, name, version string, edit func(*manifest.VersionedKindDefinition)) {
	editKind(group, name, func(kind *manifest.KindDefinition) {
		entry := kind.Versions[version]
		edit(&entry)
		kind.Versions[version] = entry
	})
}

// renameVersion renames a version of the group and of every kind in it.
func renameVersion(group *manifest.GroupDefinition, from, to string) {
	for i := range group.Versions {
		if group.Versions[i].Name == from {
			group.Versions[i].Name = to
		}
	}
	if group.PreferredVersion == from {
		group.PreferredVersion = to
	}
	for name := range group.Kinds {
		editKind(group, name, func(kind *manifest.KindDefinition) {
			if entry, ok := kind.Versions[from]; ok {
				delete(kind.Versions, from)
				kind.Versions[to] = entry
			}
		})
	}
}

// pluginHook is an admission hook the plugin answers in every version.
func pluginHook(ops ...manifest.AdmissionOperation) manifest.AdmissionHook {
	return manifest.AdmissionHook{Operations: ops, Default: &manifest.HookHandler{Engine: "plugin"}}
}

// testKindGroup serves the kinds, by name, at the resources given, in v1alpha1.
func testKindGroup(resources map[string]string) manifest.GroupDefinition {
	group := manifest.GroupDefinition{
		Group:            "example.ext.grafana.app",
		PreferredVersion: "v1alpha1",
		Versions:         []manifest.VersionDefinition{{Name: "v1alpha1", Served: true}},
		Kinds:            map[string]manifest.KindDefinition{},
	}
	for name, resource := range resources {
		group.Kinds[name] = manifest.KindDefinition{Resource: resource, Versions: inVersions(manifest.VersionedKindDefinition{}, "v1alpha1")}
	}
	return group
}

// clusterKind is a cluster-scoped kind served in the versions named.
func clusterKind(resource string, userReadable bool, versions ...string) manifest.KindDefinition {
	return manifest.KindDefinition{
		Resource:      resource,
		Plural:        resource,
		ClusterScoped: &manifest.ClusterScopedKind{UserReadable: userReadable},
		Versions:      inVersions(manifest.VersionedKindDefinition{}, versions...),
	}
}

// addKind adds a kind to the group without changing the group it was copied from.
func addKind(group *manifest.GroupDefinition, name string, kind manifest.KindDefinition) {
	group.Kinds = maps.Clone(group.Kinds)
	if group.Kinds == nil {
		group.Kinds = map[string]manifest.KindDefinition{}
	}
	group.Kinds[name] = kind
}
