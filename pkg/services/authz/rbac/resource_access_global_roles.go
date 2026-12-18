package rbac

// globalRoleDeclarations declares the GlobalRoles that /api writes as action
// sets: folder, dashboard, data source, service account, secure value and
// routing tree levels. Each lists, line by line, the permissions its action set
// gives today, and names its /api spelling in Translation.ActionSet. A binding
// of folder-edit at folder f is the /api grant folders:edit on folders:uid:f.
//
// The mapper's ActionSets answers are derived from these lines: an action set
// grants a verb of a resource when its GlobalRole has a line for that resource
// and verb. TestResourceAccessRegistry checks the result against the mapper.
//
// They are not derived from the ossaccesscontrol action lists, so a change to
// those lists must be made here as well; TestResourceAccessRegistry fails until
// it is. Plugins that extend an action set in plugin.json will add lines here
// at registration.
func globalRoleDeclarations() []GlobalRole {
	return []GlobalRole{
		{
			Name: "folder-view",
			Permissions: []PermissionLine{
				{Group: "notifications.alerting.grafana.app", Resource: "silences", PermissionVersion: RulesV1, Verbs: []string{"get"}},
				{Group: "rules.alerting.grafana.app", Resource: "alertrules", PermissionVersion: RulesV1, Verbs: []string{"get"}},
				{Group: "rules.alerting.grafana.app", Resource: "recordingrules", PermissionVersion: RulesV1, Verbs: []string{"get"}},
				{Group: "rules.alerting.grafana.app", Resource: "rulesequences", PermissionVersion: RulesV1, Verbs: []string{"get"}},
				{Group: "assistant.alertrules.ext.grafana.app", Resource: "alertrules", PermissionVersion: RulesV1, Verbs: []string{"get"}},
				{Group: "dashboard.grafana.app", Resource: "dashboards", PermissionVersion: RulesV1, Verbs: []string{"get"}},
				{Group: "dashboard.grafana.app", Resource: "notebooks", PermissionVersion: RulesV1, Verbs: []string{"get"}},
				{Group: "dashboard.grafana.app", Resource: "librarypanels", PermissionVersion: RulesV1, Verbs: []string{"get"}},
				{Group: "dashboard.grafana.app", Resource: "variables", PermissionVersion: RulesV1, Verbs: []string{"get"}},
				{Group: "dashboard.grafana.app", Resource: "dashboards/annotations", PermissionVersion: RulesV1, Verbs: []string{"get"}},
				{Group: "folder.grafana.app", Resource: "folders", PermissionVersion: RulesV1, Verbs: []string{"get"}},
			},
			Translation: GlobalRoleTranslation{ActionSet: "folders:view"},
		},
		{
			Name: "folder-edit",
			Permissions: []PermissionLine{
				{Group: "notifications.alerting.grafana.app", Resource: "silences", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete"}},
				{Group: "rules.alerting.grafana.app", Resource: "alertrules", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete"}},
				{Group: "rules.alerting.grafana.app", Resource: "recordingrules", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete"}},
				{Group: "rules.alerting.grafana.app", Resource: "rulesequences", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete"}},
				{Group: "assistant.alertrules.ext.grafana.app", Resource: "alertrules", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete"}},
				{Group: "dashboard.grafana.app", Resource: "dashboards", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete"}},
				{Group: "dashboard.grafana.app", Resource: "notebooks", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete"}},
				{Group: "dashboard.grafana.app", Resource: "librarypanels", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete"}},
				{Group: "dashboard.grafana.app", Resource: "variables", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete"}},
				{Group: "dashboard.grafana.app", Resource: "dashboards/annotations", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete"}},
				{Group: "folder.grafana.app", Resource: "folders", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete"}},
			},
			Translation: GlobalRoleTranslation{ActionSet: "folders:edit"},
		},
		{
			Name: "folder-admin",
			Permissions: []PermissionLine{
				{Group: "notifications.alerting.grafana.app", Resource: "silences", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete"}},
				{Group: "rules.alerting.grafana.app", Resource: "alertrules", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete"}},
				{Group: "rules.alerting.grafana.app", Resource: "recordingrules", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete"}},
				{Group: "rules.alerting.grafana.app", Resource: "rulesequences", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete"}},
				{Group: "assistant.alertrules.ext.grafana.app", Resource: "alertrules", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete"}},
				{Group: "dashboard.grafana.app", Resource: "dashboards", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete", "get_permissions", "set_permissions"}},
				{Group: "dashboard.grafana.app", Resource: "notebooks", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete", "set_permissions"}},
				{Group: "dashboard.grafana.app", Resource: "librarypanels", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete"}},
				{Group: "dashboard.grafana.app", Resource: "variables", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete"}},
				{Group: "dashboard.grafana.app", Resource: "dashboards/annotations", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete"}},
				{Group: "folder.grafana.app", Resource: "folders", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete", "get_permissions", "set_permissions"}},
			},
			Translation: GlobalRoleTranslation{ActionSet: "folders:admin"},
		},
		{
			Name: "dashboard-view",
			Permissions: []PermissionLine{
				{Group: "dashboard.grafana.app", Resource: "dashboards", PermissionVersion: RulesV1, Verbs: []string{"get"}},
				{Group: "dashboard.grafana.app", Resource: "dashboards/annotations", PermissionVersion: RulesV1, Verbs: []string{"get"}},
			},
			Translation: GlobalRoleTranslation{ActionSet: "dashboards:view"},
		},
		{
			Name: "dashboard-edit",
			Permissions: []PermissionLine{
				{Group: "dashboard.grafana.app", Resource: "dashboards", PermissionVersion: RulesV1, Verbs: []string{"get", "update", "delete"}},
				{Group: "dashboard.grafana.app", Resource: "dashboards/annotations", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete"}},
			},
			Translation: GlobalRoleTranslation{ActionSet: "dashboards:edit"},
		},
		{
			Name: "dashboard-admin",
			Permissions: []PermissionLine{
				{Group: "dashboard.grafana.app", Resource: "dashboards", PermissionVersion: RulesV1, Verbs: []string{"get", "update", "delete", "get_permissions", "set_permissions"}},
				{Group: "dashboard.grafana.app", Resource: "dashboards/annotations", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete"}},
			},
			Translation: GlobalRoleTranslation{ActionSet: "dashboards:admin"},
		},
		{
			Name: "datasource-query",
			Permissions: []PermissionLine{
				{Group: "datasource.grafana.app", Resource: "datasources", PermissionVersion: RulesV1, Verbs: []string{"get"}},
				{Group: "datasource.grafana.app", Resource: "datasources/query", PermissionVersion: RulesV1, Verbs: []string{"create"}},
			},
			Translation: GlobalRoleTranslation{ActionSet: "datasources:query"},
		},
		{
			Name: "datasource-edit",
			Permissions: []PermissionLine{
				{Group: "datasource.grafana.app", Resource: "datasources", PermissionVersion: RulesV1, Verbs: []string{"get", "update", "delete"}},
				{Group: "datasource.grafana.app", Resource: "datasources/query", PermissionVersion: RulesV1, Verbs: []string{"create"}},
			},
			Translation: GlobalRoleTranslation{ActionSet: "datasources:edit"},
		},
		{
			Name: "datasource-admin",
			Permissions: []PermissionLine{
				{Group: "datasource.grafana.app", Resource: "datasources", PermissionVersion: RulesV1, Verbs: []string{"get", "update", "delete", "get_permissions", "set_permissions"}},
				{Group: "datasource.grafana.app", Resource: "datasources/query", PermissionVersion: RulesV1, Verbs: []string{"create"}},
				{Group: "datasource.grafana.app", Resource: "datasources/caching", PermissionVersion: RulesV1, Verbs: []string{"get", "create", "update", "delete"}},
			},
			Translation: GlobalRoleTranslation{ActionSet: "datasources:admin"},
		},
		{
			Name: "serviceaccount-edit",
			Permissions: []PermissionLine{
				{Group: "iam.grafana.app", Resource: "serviceaccounts", PermissionVersion: RulesV1, Verbs: []string{"get", "update"}},
			},
			Translation: GlobalRoleTranslation{ActionSet: "serviceaccounts:edit"},
		},
		{
			Name: "serviceaccount-admin",
			Permissions: []PermissionLine{
				{Group: "iam.grafana.app", Resource: "serviceaccounts", PermissionVersion: RulesV1, Verbs: []string{"get", "update", "delete", "get_permissions", "set_permissions"}},
			},
			Translation: GlobalRoleTranslation{ActionSet: "serviceaccounts:admin"},
		},
		{
			Name: "securevalue-view",
			Permissions: []PermissionLine{
				{Group: "secret.grafana.app", Resource: "securevalues", PermissionVersion: RulesV1, Verbs: []string{"get"}},
			},
			Translation: GlobalRoleTranslation{ActionSet: "secret.securevalues:view"},
		},
		{
			Name: "securevalue-edit",
			Permissions: []PermissionLine{
				{Group: "secret.grafana.app", Resource: "securevalues", PermissionVersion: RulesV1, Verbs: []string{"get", "update", "delete"}},
			},
			Translation: GlobalRoleTranslation{ActionSet: "secret.securevalues:edit"},
		},
		{
			Name: "securevalue-admin",
			Permissions: []PermissionLine{
				{Group: "secret.grafana.app", Resource: "securevalues", PermissionVersion: RulesV1, Verbs: []string{"get", "update", "delete", "get_permissions", "set_permissions"}},
			},
			Translation: GlobalRoleTranslation{ActionSet: "secret.securevalues:admin"},
		},
		{
			Name: "routingtree-view",
			Permissions: []PermissionLine{
				{Group: "notifications.alerting.grafana.app", Resource: "routingtrees", PermissionVersion: RulesV1, Verbs: []string{"get"}},
			},
			Translation: GlobalRoleTranslation{ActionSet: "notifications.alerting.grafana.app/routingtrees:view"},
		},
		{
			Name: "routingtree-edit",
			Permissions: []PermissionLine{
				{Group: "notifications.alerting.grafana.app", Resource: "routingtrees", PermissionVersion: RulesV1, Verbs: []string{"get", "update", "delete"}},
			},
			Translation: GlobalRoleTranslation{ActionSet: "notifications.alerting.grafana.app/routingtrees:edit"},
		},
		{
			Name: "routingtree-admin",
			Permissions: []PermissionLine{
				{Group: "notifications.alerting.grafana.app", Resource: "routingtrees", PermissionVersion: RulesV1, Verbs: []string{"get", "update", "delete", "get_permissions", "set_permissions"}},
			},
			Translation: GlobalRoleTranslation{ActionSet: "notifications.alerting.grafana.app/routingtrees:admin"},
		},
	}
}
