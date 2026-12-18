package plugins

import (
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/org"
)

const (
	// Plugins
	ActionPluginsPluginsCreate = "plugins.plugins:create" // CREATE.
	ActionPluginsPluginsWrite  = "plugins.plugins:write"  // UPDATE.
	ActionPluginsPluginsRead   = "plugins.plugins:read"   // GET + LIST.
	ActionPluginsPluginsDelete = "plugins.plugins:delete" // DELETE.
)

var (
	ScopeProviderPluginsPlugins = accesscontrol.NewScopeProvider("plugins.plugins")

	ScopeAllPluginsPlugins = ScopeProviderPluginsPlugins.GetResourceAllScope()
)

// FixedRoleRegistrations returns the plugins app role registrations.
func FixedRoleRegistrations() []accesscontrol.RoleRegistration {
	// Plugins
	pluginsReader := accesscontrol.RoleRegistration{
		Role: accesscontrol.RoleDTO{
			Name:        "fixed:plugins.plugins:reader",
			DisplayName: "Plugins Reader",
			Description: "Read and list plugins.",
			Group:       "Plugins",
			Permissions: []accesscontrol.Permission{
				{
					Action: ActionPluginsPluginsRead,
					Scope:  ScopeAllPluginsPlugins,
				},
			},
		},
		Grants: []string{string(org.RoleViewer), string(org.RoleEditor), string(org.RoleAdmin)},
	}

	pluginsWriter := accesscontrol.RoleRegistration{
		Role: accesscontrol.RoleDTO{
			Name:        "fixed:plugins.plugins:writer",
			DisplayName: "Plugins Writer",
			Description: "Create, update and delete plugins.",
			Group:       "Plugins",
			Permissions: []accesscontrol.Permission{
				{
					Action: ActionPluginsPluginsCreate,
					Scope:  ScopeAllPluginsPlugins,
				},
				{
					Action: ActionPluginsPluginsRead,
					Scope:  ScopeAllPluginsPlugins,
				},
				{
					Action: ActionPluginsPluginsWrite,
					Scope:  ScopeAllPluginsPlugins,
				},
				{
					Action: ActionPluginsPluginsDelete,
					Scope:  ScopeAllPluginsPlugins,
				},
			},
		},
		Grants: []string{string(org.RoleAdmin)},
	}

	return []accesscontrol.RoleRegistration{
		pluginsReader,
		pluginsWriter,
	}
}

func registerAccessControlRoles(service accesscontrol.Service) error {
	return service.DeclareFixedRoles(FixedRoleRegistrations()...)
}
