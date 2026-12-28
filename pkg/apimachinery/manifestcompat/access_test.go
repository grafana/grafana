package manifestcompat

import (
	"testing"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/stretchr/testify/require"
)

func TestPluginAccess(t *testing.T) {
	m := &app.ManifestData{
		Group: "sample.ext.grafana.app",
		ExtraPermissions: &app.Permissions{
			AccessKinds:          []app.KindPermission{{Group: "folder.grafana.app", Resource: "folders", Actions: []app.KindPermissionAction{"get"}}},
			DelegatedAccessKinds: []app.KindPermission{{Group: "dashboard.grafana.app", Resource: "dashboards", Actions: []app.KindPermissionAction{"list"}}},
		},
		Roles: map[string]app.ManifestRole{"reader": {
			Title: "Reader",
			Kinds: []app.ManifestRoleKind{{Kind: "Widget", Verbs: []string{"get", "list"}}},
		}},
		RoleBindings: &app.ManifestRoleBindings{Viewer: []string{"reader"}},
	}
	access, roles, err := PluginAccess(m)
	require.NoError(t, err)
	require.Equal(t, manifest.PluginAccess{
		Kinds:     []manifest.KindPermission{{Group: "folder.grafana.app", Resource: "folders", Actions: []manifest.KindPermissionAction{"get"}}},
		Delegated: []manifest.KindPermission{{Group: "dashboard.grafana.app", Resource: "dashboards", Actions: []manifest.KindPermissionAction{"list"}}},
	}, access)
	require.Equal(t, []manifest.RoleKind{{Group: "sample.ext.grafana.app", Kind: "Widget", Verbs: []string{"get", "list"}}}, roles.Declare["reader"].Kinds,
		"a role's kinds are qualified by the manifest's group")
	require.Equal(t, []string{"reader"}, roles.Bindings.Viewer)

	t.Run("nothing requested", func(t *testing.T) {
		access, roles, err := PluginAccess(&app.ManifestData{Group: "sample.ext.grafana.app"})
		require.NoError(t, err)
		require.Zero(t, access)
		require.Zero(t, roles)
	})

	t.Run("role routes are refused", func(t *testing.T) {
		_, _, err := PluginAccess(&app.ManifestData{Roles: map[string]app.ManifestRole{"r": {Routes: []string{"ping"}}}})
		require.ErrorContains(t, err, "routes")
	})

	t.Run("additional bindings are refused", func(t *testing.T) {
		_, _, err := PluginAccess(&app.ManifestData{RoleBindings: &app.ManifestRoleBindings{Additional: map[string][]string{"x": {"r"}}}})
		require.ErrorContains(t, err, "additional")
	})
}
