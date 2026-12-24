package router

import (
	"testing"

	"github.com/grafana/grafana-app-sdk/app"
	clientv3 "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
	"github.com/grafana/grafana/pkg/apimachinery/manifestcompat"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/stretchr/testify/require"
)

func TestCoreAppPluginID(t *testing.T) {
	require.Equal(t, "grafana-playlist-app", coreAppPluginID("playlist.grafana.app"))
	require.Equal(t, "grafana-advisor-app", coreAppPluginID("advisor.grafana.app"))
}

func TestCoreAppsLoader(t *testing.T) {
	base := noRoutesLoader{}

	t.Run("no apps returns the base loader", func(t *testing.T) {
		require.Equal(t, RoutesLoader(base), newCoreAppsLoader(base, PluginDependencies{}, nil))
	})

	t.Run("serves a group that is not routable for plugins", func(t *testing.T) {
		manifest := &app.ManifestData{
			Group:            "advisor.grafana.app",
			AppName:          "advisor",
			PreferredVersion: "v0alpha1",
			Versions:         []app.ManifestVersion{{Name: "v0alpha1", Served: true}},
		}
		group, err := manifestcompat.GroupDefinition(manifest)
		require.NoError(t, err)
		loader := newCoreAppsLoader(base, PluginDependencies{}, []CoreApp{
			{PluginID: "grafana-advisor-app", Group: group, Client: struct{ clientv3.Client }{}},
		})
		_, berr := loader.(*coreAppsLoader).backend(loader.(*coreAppsLoader).apps[0])
		require.NoError(t, berr)
		backends, err := loader.Load(t.Context())
		require.NoError(t, err)
		require.Len(t, backends, 1)
		require.Equal(t, SourceCore, backends[0].Source())
		require.Equal(t, "advisor.grafana.app", backends[0].Group().Name)

		// A plugin may not claim it.
		_, err = newPluginBackend(definition.PluginDefinition{JSONData: plugins.JSONData{ID: "grafana-advisor-app"}, Manifests: []*app.ManifestData{manifest}}, manifest.Group, nil, PluginDependencies{})
		require.Error(t, err)
	})

	t.Run("a core app without a client is skipped", func(t *testing.T) {
		loader := newCoreAppsLoader(base, PluginDependencies{}, []CoreApp{{PluginID: "grafana-x-app"}})
		backends, err := loader.Load(t.Context())
		require.NoError(t, err)
		require.Empty(t, backends)
	})
}

func TestWithOwnAccessKinds(t *testing.T) {
	manifest := &app.ManifestData{
		Group: "rules.alerting.grafana.app",
		Versions: []app.ManifestVersion{{Name: "v0alpha1", Served: true, Kinds: []app.ManifestVersionKind{
			{Kind: "RuleSequence", Plural: "RuleSequences", Resource: "rulesequences"},
			{Kind: "Other", Plural: "others", Resource: "others"},
		}}},
		ExtraPermissions: &app.Permissions{AccessKinds: []app.KindPermission{
			{Group: "folder.grafana.app", Resource: "folders", Actions: []app.KindPermissionAction{"get"}},
			{Group: "rules.alerting.grafana.app", Resource: "others", Actions: []app.KindPermissionAction{"get"}},
		}, DelegatedAccessKinds: []app.KindPermission{
			{Group: "dashboard.grafana.app", Resource: "dashboards", Actions: []app.KindPermissionAction{"create"}},
		}},
	}
	got := withOwnAccessKinds(manifest)

	require.ElementsMatch(t, []app.KindPermission{
		{Group: "folder.grafana.app", Resource: "folders", Actions: []app.KindPermissionAction{"get"}},
		{Group: "rules.alerting.grafana.app", Resource: "others", Actions: []app.KindPermissionAction{"get"}},
		{Group: "rules.alerting.grafana.app", Resource: "rulesequences", Actions: ownAccessActions},
	}, got.ExtraPermissions.AccessKinds, "its own kinds are added, and what the manifest asks for is kept")
	require.Equal(t, manifest.ExtraPermissions.DelegatedAccessKinds, got.ExtraPermissions.DelegatedAccessKinds, "delegated kinds are kept")
	require.Len(t, manifest.ExtraPermissions.AccessKinds, 2, "the served manifest is not changed")
}
