package manifestcompat

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
)

// PluginAccess is the access an app manifest requests and the roles it
// declares, as a PluginManifest holds them for the whole plugin. Merge them
// across a plugin's manifests with manifest.MergeAccess and manifest.MergeRoles.
// Role routes and additional role bindings have no PluginManifest equivalent,
// so they are refused rather than dropped.
func PluginAccess(m *app.ManifestData) (manifest.PluginAccess, manifest.PluginRoles, error) {
	var access manifest.PluginAccess
	if p := m.ExtraPermissions; p != nil {
		access = manifest.PluginAccess{Kinds: kindPermissions(p.AccessKinds), Delegated: kindPermissions(p.DelegatedAccessKinds)}
	}
	var roles manifest.PluginRoles
	if b := m.RoleBindings; b != nil {
		if len(b.Additional) > 0 {
			return access, roles, errors.New("roleBindings.additional has no PluginManifest equivalent")
		}
		roles.Bindings = &manifest.RoleBindings{Viewer: slices.Clone(b.Viewer), Editor: slices.Clone(b.Editor), Admin: slices.Clone(b.Admin)}
	}
	if m.Roles != nil {
		roles.Declare = map[string]manifest.Role{}
	}
	for _, name := range slices.Sorted(maps.Keys(m.Roles)) {
		old := m.Roles[name]
		if len(old.Routes) > 0 {
			return access, roles, fmt.Errorf("role %q declares routes, which have no PluginManifest equivalent", name)
		}
		role := manifest.Role{Title: old.Title, Description: old.Description}
		for _, kind := range old.Kinds {
			role.Kinds = append(role.Kinds, manifest.RoleKind{Group: m.Group, Kind: kind.Kind, Verbs: slices.Clone(kind.Verbs), PermissionSet: kind.PermissionSet})
		}
		roles.Declare[name] = role
	}
	return access, roles, nil
}

func kindPermissions(grants []app.KindPermission) []manifest.KindPermission {
	if len(grants) == 0 {
		return nil
	}
	result := make([]manifest.KindPermission, 0, len(grants))
	for _, grant := range grants {
		p := manifest.KindPermission{Group: grant.Group, Resource: grant.Resource}
		for _, action := range grant.Actions {
			p.Actions = append(p.Actions, manifest.KindPermissionAction(action))
		}
		result = append(result, p)
	}
	return result
}
