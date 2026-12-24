package definition

import (
	"slices"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
)

// ApplyPluginAccess sets out's ExtraPermissions, Roles and RoleBindings from a
// plugin's access and roles. Access grants belong to the plugin. Each API
// carries only the roles for its group.
func ApplyPluginAccess(out *app.ManifestData, access manifest.PluginAccess, roles manifest.PluginRoles) {
	if len(access.Kinds)+len(access.Delegated) > 0 {
		out.ExtraPermissions = &app.Permissions{AccessKinds: kindPermissions(access.Kinds), DelegatedAccessKinds: kindPermissions(access.Delegated)}
	}
	for name, r := range roles.Declare {
		role := app.ManifestRole{Title: r.Title, Description: r.Description}
		for _, k := range r.Kinds {
			if k.Group == out.Group {
				role.Kinds = append(role.Kinds, app.ManifestRoleKind{Kind: k.Kind, Verbs: k.Verbs, PermissionSet: k.PermissionSet})
			}
		}
		if len(role.Kinds) > 0 || len(r.Kinds) == 0 {
			if out.Roles == nil {
				out.Roles = map[string]app.ManifestRole{}
			}
			out.Roles[name] = role
		}
	}
	if b := roles.Bindings; b != nil {
		filter := func(names []string) []string {
			return slices.DeleteFunc(slices.Clone(names), func(name string) bool { _, ok := out.Roles[name]; return !ok })
		}
		out.RoleBindings = &app.ManifestRoleBindings{Viewer: filter(b.Viewer), Editor: filter(b.Editor), Admin: filter(b.Admin)}
	}
}

func kindPermissions(grants []manifest.KindPermission) []app.KindPermission {
	if len(grants) == 0 {
		return nil
	}
	result := make([]app.KindPermission, 0, len(grants))
	for _, grant := range grants {
		p := app.KindPermission{Group: grant.Group, Resource: grant.Resource}
		for _, action := range grant.Actions {
			p.Actions = append(p.Actions, app.KindPermissionAction(action))
		}
		result = append(result, p)
	}
	return result
}
