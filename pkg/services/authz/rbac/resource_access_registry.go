package rbac

// resourceAccessDeclarations declares, as ResourceAccess, every kind the mapper
// in mapper.go translates. Each entry answers exactly as the mapper's
// translation for the same group and resource; TestResourceAccessRegistry
// checks it verb by verb.
//
// Everything is written out, with no helpers: a kind reads the way it would be
// registered. Verbs are get, create, update, delete, get_permissions and
// set_permissions; list and watch are get, patch is update, deletecollection is
// delete, unless Requests says otherwise.
//
// Every verb lists translation.scopes.item, how V0 names one resource, even
// where item is not a location; it repeats on every verb of a kind. A verb whose
// V0 action takes no scope starts its stack scopes with "".
//
// Locations say where a grant can point. They do not change how a request is
// checked, except folders: a kind whose verbs list it inherits grants from
// folders, and stack: a kind whose every verb lists only stack, with a V0 scope,
// is checked against "*" for one resource.
//
// Action sets are not derived from the ossaccesscontrol action lists, so a
// change to those lists must be made here as well; TestResourceAccessRegistry
// fails until it is.
func resourceAccessDeclarations() []ResourceAccess {
	return []ResourceAccess{
		// notifications.alerting.grafana.app

		{
			Group:    "notifications.alerting.grafana.app",
			Resource: "routingtrees",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "notifications.alerting.grafana.app/routingtrees:get",
						ActionSets: []string{"notifications.alerting.grafana.app/routingtrees:view", "notifications.alerting.grafana.app/routingtrees:edit", "notifications.alerting.grafana.app/routingtrees:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"notifications.alerting.grafana.app/routingtrees:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "notifications.alerting.grafana.app/routingtrees:create",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"notifications.alerting.grafana.app/routingtrees:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "notifications.alerting.grafana.app/routingtrees:update",
						ActionSets: []string{"notifications.alerting.grafana.app/routingtrees:edit", "notifications.alerting.grafana.app/routingtrees:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"notifications.alerting.grafana.app/routingtrees:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "notifications.alerting.grafana.app/routingtrees:delete",
						ActionSets: []string{"notifications.alerting.grafana.app/routingtrees:edit", "notifications.alerting.grafana.app/routingtrees:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"notifications.alerting.grafana.app/routingtrees:uid:{name}"},
						},
					},
				},
				// accesscontrol.ActionAlertingRoutesPermissionsWrite: the constant names are swapped.
				"get_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "notifications.alerting.grafana.app/routingtrees:get_permissions",
						ActionSets: []string{"notifications.alerting.grafana.app/routingtrees:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"notifications.alerting.grafana.app/routingtrees:uid:{name}"},
						},
					},
				},
				// accesscontrol.ActionAlertingRoutesPermissionsRead: the constant names are swapped.
				"set_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "notifications.alerting.grafana.app/routingtrees:set_permissions",
						ActionSets: []string{"notifications.alerting.grafana.app/routingtrees:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"notifications.alerting.grafana.app/routingtrees:uid:{name}"},
						},
					},
				},
			},
		},
		{
			Group:    "notifications.alerting.grafana.app",
			Resource: "alertmanagerimports",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "notifications.alerting.grafana.app/alertmanagerimports:get",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"notifications.alerting.grafana.app/alertmanagerimports:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "notifications.alerting.grafana.app/alertmanagerimports:create",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"notifications.alerting.grafana.app/alertmanagerimports:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "notifications.alerting.grafana.app/alertmanagerimports:update",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"notifications.alerting.grafana.app/alertmanagerimports:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "notifications.alerting.grafana.app/alertmanagerimports:delete",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"notifications.alerting.grafana.app/alertmanagerimports:uid:{name}"},
						},
					},
				},
			},
		},
		{
			// No silence kind is served yet; this lets folder-scoped silence checks resolve.
			// alert.silences:uid:{name} is a scope no grant has, so only folders decide.
			Group:    "notifications.alerting.grafana.app",
			Resource: "silences",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationFolders},
					Translation: Translation{
						Action:     "alert.silences:read",
						ActionSets: []string{"folders:view", "folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"alert.silences:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationFolders},
					Translation: Translation{
						Action:     "alert.silences:create",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"alert.silences:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationFolders},
					Translation: Translation{
						Action:     "alert.silences:write",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"alert.silences:uid:{name}"},
						},
					},
				},
				// There is no alert.silences:delete: expiring a silence is a write.
				"delete": {
					Locations: []Location{LocationStack, LocationFolders},
					Translation: Translation{
						Action:     "alert.silences:write",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"alert.silences:uid:{name}"},
						},
					},
				},
			},
		},
		{
			Group:    "notifications.alerting.grafana.app",
			Resource: "inhibitionrules",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "alert.notifications.inhibition-rules:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"inhibition-rules:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "alert.notifications.inhibition-rules:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"inhibition-rules:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "alert.notifications.inhibition-rules:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"inhibition-rules:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "alert.notifications.inhibition-rules:delete",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"inhibition-rules:uid:{name}"},
						},
					},
				},
			},
		},
		{
			// The API checks unscoped actions; create is a write.
			Group:    "notifications.alerting.grafana.app",
			Resource: "templategroups",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "alert.notifications.templates:read",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"alert.notifications.templates:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "alert.notifications.templates:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"alert.notifications.templates:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "alert.notifications.templates:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"alert.notifications.templates:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "alert.notifications.templates:delete",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"alert.notifications.templates:uid:{name}"},
						},
					},
				},
			},
		},
		{
			// The API checks unscoped actions; create is a write.
			Group:    "notifications.alerting.grafana.app",
			Resource: "timeintervals",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "alert.notifications.time-intervals:read",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"alert.notifications.time-intervals:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "alert.notifications.time-intervals:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"alert.notifications.time-intervals:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "alert.notifications.time-intervals:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"alert.notifications.time-intervals:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "alert.notifications.time-intervals:delete",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"alert.notifications.time-intervals:uid:{name}"},
						},
					},
				},
			},
		},
		{
			// The alerting app's per-org Config singleton. It cannot be deleted; the app's
			// own authorizer also limits create to the service identity, which a
			// declaration cannot express.
			Group:    "notifications.alerting.grafana.app",
			Resource: "configs",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "notifications.alerting.grafana.app/configs:get",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"configs:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "notifications.alerting.grafana.app/configs:update",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"configs:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "notifications.alerting.grafana.app/configs:update",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"configs:uid:{name}"},
						},
					},
				},
			},
		},
		{
			// The status of the Config singleton.
			Group:    "notifications.alerting.grafana.app",
			Resource: "configs/status",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "notifications.alerting.grafana.app/configs:get",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"configs:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "notifications.alerting.grafana.app/configs/status:update",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"configs:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "notifications.alerting.grafana.app/configs/status:update",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"configs:uid:{name}"},
						},
					},
				},
			},
		},

		// rules.alerting.grafana.app

		{
			// Alert-rule permissions are granted on folders, never on one rule.
			// alert.rules:uid:{name} is a scope no grant has, so the check on one rule is
			// a no-op and only folders decide; using folders there could match a real
			// folder whose UID equals a rule UID.
			Group:    "rules.alerting.grafana.app",
			Resource: "alertrules",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationFolders},
					Translation: Translation{
						Action:     "alert.rules:read",
						ActionSets: []string{"folders:view", "folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"alert.rules:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationFolders},
					Translation: Translation{
						Action:     "alert.rules:create",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"alert.rules:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationFolders},
					Translation: Translation{
						Action:     "alert.rules:write",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"alert.rules:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationFolders},
					Translation: Translation{
						Action:     "alert.rules:delete",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"alert.rules:uid:{name}"},
						},
					},
				},
			},
		},
		{
			// Granted on folders only, as alertrules.
			Group:    "rules.alerting.grafana.app",
			Resource: "recordingrules",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationFolders},
					Translation: Translation{
						Action:     "alert.rules:read",
						ActionSets: []string{"folders:view", "folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"alert.rules:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationFolders},
					Translation: Translation{
						Action:     "alert.rules:create",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"alert.rules:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationFolders},
					Translation: Translation{
						Action:     "alert.rules:write",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"alert.rules:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationFolders},
					Translation: Translation{
						Action:     "alert.rules:delete",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"alert.rules:uid:{name}"},
						},
					},
				},
			},
		},
		{
			// Granted on folders only, as alertrules.
			Group:    "rules.alerting.grafana.app",
			Resource: "rulesequences",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationFolders},
					Translation: Translation{
						Action:     "alert.rules:read",
						ActionSets: []string{"folders:view", "folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"alert.rules:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationFolders},
					Translation: Translation{
						Action:     "alert.rules:create",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"alert.rules:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationFolders},
					Translation: Translation{
						Action:     "alert.rules:write",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"alert.rules:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationFolders},
					Translation: Translation{
						Action:     "alert.rules:delete",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"alert.rules:uid:{name}"},
						},
					},
				},
			},
		},
		{
			// The rules app's per-org Config singleton. It cannot be deleted; the app's
			// own authorizer also limits create to the service identity.
			Group:    "rules.alerting.grafana.app",
			Resource: "configs",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "rules.alerting.grafana.app/configs:get",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"rules-configs:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "rules.alerting.grafana.app/configs:update",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"rules-configs:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "rules.alerting.grafana.app/configs:update",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"rules-configs:uid:{name}"},
						},
					},
				},
			},
		},
		{
			// The status of the Config singleton.
			Group:    "rules.alerting.grafana.app",
			Resource: "configs/status",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "rules.alerting.grafana.app/configs:get",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"rules-configs:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "rules.alerting.grafana.app/configs/status:update",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"rules-configs:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "rules.alerting.grafana.app/configs/status:update",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"rules-configs:uid:{name}"},
						},
					},
				},
			},
		},

		// assistant.alertrules.ext.grafana.app

		{
			// Assistant-pushed alert-rule embeddings, authorized like the native rule kinds.
			Group:    "assistant.alertrules.ext.grafana.app",
			Resource: "alertrules",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationFolders},
					Translation: Translation{
						Action:     "alert.rules:read",
						ActionSets: []string{"folders:view", "folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"alert.rules:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationFolders},
					Translation: Translation{
						Action:     "alert.rules:create",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"alert.rules:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationFolders},
					Translation: Translation{
						Action:     "alert.rules:write",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"alert.rules:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationFolders},
					Translation: Translation{
						Action:     "alert.rules:delete",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"alert.rules:uid:{name}"},
						},
					},
				},
			},
		},

		// reporting.grafana.app

		{
			Group:    "reporting.grafana.app",
			Resource: "reports",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "reports:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"reports:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "reports:create",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"reports:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "reports:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"reports:uid:{name}"},
						},
					},
				},
				// V0 never mapped deletecollection.
				"delete": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "reports:delete",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"reports:uid:{name}"},
						},
						Requests: map[string]RequestException{
							"deletecollection": {Unmapped: true},
						},
					},
				},
			},
		},
		{
			// The API checks unscoped actions; create is a write.
			Group:    "reporting.grafana.app",
			Resource: "reportsettings",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "reports.settings:read",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"reportsettings:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "reports.settings:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"reportsettings:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "reports.settings:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"reportsettings:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "reports.settings:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"reportsettings:uid:{name}"},
						},
					},
				},
			},
		},

		// dashboard.grafana.app

		{
			Group:    "dashboard.grafana.app",
			Resource: "dashboards",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "dashboards:read",
						ActionSets: []string{"dashboards:view", "folders:view", "dashboards:edit", "folders:edit", "dashboards:admin", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"dashboards:uid:{name}"},
						},
					},
				},
				// Creating a dashboard is only part of the folder action sets.
				"create": {
					Locations: []Location{LocationStack, LocationRoot, LocationFolders},
					Translation: Translation{
						Action:     "dashboards:create",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationRoot:    {"folders:uid:general"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"dashboards:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "dashboards:write",
						ActionSets: []string{"dashboards:edit", "folders:edit", "dashboards:admin", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"dashboards:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "dashboards:delete",
						ActionSets: []string{"dashboards:edit", "folders:edit", "dashboards:admin", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"dashboards:uid:{name}"},
						},
					},
				},
				"get_permissions": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "dashboards.permissions:read",
						ActionSets: []string{"dashboards:admin", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"dashboards:uid:{name}"},
						},
					},
				},
				"set_permissions": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "dashboards.permissions:write",
						ActionSets: []string{"dashboards:admin", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"dashboards:uid:{name}"},
						},
					},
				},
			},
		},
		{
			// Snapshot actions are unscoped, so storage checks use them rather than
			// falling back to K8s-native permissions.
			Group:    "dashboard.grafana.app",
			Resource: "snapshots",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "snapshots:read",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"snapshots::{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "snapshots:create",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"snapshots::{name}"},
						},
					},
				},
				// V0 never mapped deletecollection.
				"delete": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "snapshots:delete",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"snapshots::{name}"},
						},
						Requests: map[string]RequestException{
							"deletecollection": {Unmapped: true},
						},
					},
				},
			},
		},
		{
			// Notebooks are folder-scoped like dashboards, so folder grants cover them.
			// Their own notebooks:view/edit/admin action sets come with per-notebook sharing.
			Group:    "dashboard.grafana.app",
			Resource: "notebooks",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "notebooks:read",
						ActionSets: []string{"folders:view", "folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"notebooks:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationRoot, LocationFolders},
					Translation: Translation{
						Action:     "notebooks:create",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationRoot:    {"folders:uid:general"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"notebooks:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "notebooks:write",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"notebooks:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "notebooks:delete",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"notebooks:uid:{name}"},
						},
					},
				},
				// Nothing reads a notebook's permission list: no action set grants it.
				"get_permissions": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action: "notebooks.permissions:read",
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"notebooks:uid:{name}"},
						},
					},
				},
				// Never granted as an action; folders:admin lets the trash folder-admin check resolve.
				"set_permissions": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "notebooks.permissions:write",
						ActionSets: []string{"folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"notebooks:uid:{name}"},
						},
					},
				},
			},
		},
		{
			// Granted only through folders, at the root too: no action sets of their own.
			Group:    "dashboard.grafana.app",
			Resource: "librarypanels",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationRoot, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "library.panels:read",
						ActionSets: []string{"folders:view", "folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationRoot:    {"folders:uid:general"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"library.panels:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationRoot, LocationFolders},
					Translation: Translation{
						Action:     "library.panels:create",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationRoot:    {"folders:uid:general"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"library.panels:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationRoot, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "library.panels:write",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationRoot:    {"folders:uid:general"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"library.panels:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationRoot, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "library.panels:delete",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationRoot:    {"folders:uid:general"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"library.panels:uid:{name}"},
						},
					},
				},
				"get_permissions": {
					Locations: []Location{LocationStack, LocationRoot, LocationFolders, LocationItem},
					Translation: Translation{
						Action: "library.panels.permissions:read",
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationRoot:    {"folders:uid:general"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"library.panels:uid:{name}"},
						},
					},
				},
				"set_permissions": {
					Locations: []Location{LocationStack, LocationRoot, LocationFolders, LocationItem},
					Translation: Translation{
						Action: "library.panels.permissions:write",
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationRoot:    {"folders:uid:general"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"library.panels:uid:{name}"},
						},
					},
				},
			},
		},
		{
			// Granted only through folders, at the root too: no action sets of their own.
			Group:    "dashboard.grafana.app",
			Resource: "variables",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationRoot, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "variables:read",
						ActionSets: []string{"folders:view", "folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationRoot:    {"folders:uid:general"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"variables:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationRoot, LocationFolders},
					Translation: Translation{
						Action:     "variables:create",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationRoot:    {"folders:uid:general"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"variables:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationRoot, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "variables:write",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationRoot:    {"folders:uid:general"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"variables:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationRoot, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "variables:delete",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationRoot:    {"folders:uid:general"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"variables:uid:{name}"},
						},
					},
				},
				"get_permissions": {
					Locations: []Location{LocationStack, LocationRoot, LocationFolders, LocationItem},
					Translation: Translation{
						Action: "variables.permissions:read",
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationRoot:    {"folders:uid:general"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"variables:uid:{name}"},
						},
					},
				},
				"set_permissions": {
					Locations: []Location{LocationStack, LocationRoot, LocationFolders, LocationItem},
					Translation: Translation{
						Action: "variables.permissions:write",
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationRoot:    {"folders:uid:general"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"variables:uid:{name}"},
						},
					},
				},
			},
		},
		{
			// Annotations on a dashboard: the dashboard's scope with annotation actions,
			// and the dashboard action sets, so dashboards:view also grants annotations:read.
			Group:    "dashboard.grafana.app",
			Resource: "dashboards/annotations",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "annotations:read",
						ActionSets: []string{"dashboards:view", "folders:view", "dashboards:edit", "folders:edit", "dashboards:admin", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"dashboards:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "annotations:create",
						ActionSets: []string{"dashboards:edit", "folders:edit", "dashboards:admin", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"dashboards:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "annotations:write",
						ActionSets: []string{"dashboards:edit", "folders:edit", "dashboards:admin", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"dashboards:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "annotations:delete",
						ActionSets: []string{"dashboards:edit", "folders:edit", "dashboards:admin", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"dashboards:uid:{name}"},
						},
					},
				},
			},
		},
		{
			Group:    "dashboard.grafana.app",
			Resource: "notebooks/comments",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action: "notebooks.comments:read",
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"notebooks:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action: "notebooks.comments:write",
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"notebooks:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action: "notebooks.comments:write",
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"notebooks:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action: "notebooks.comments:write",
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"notebooks:uid:{name}"},
						},
					},
				},
			},
		},

		// folder.grafana.app

		{
			Group:    "folder.grafana.app",
			Resource: "folders",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "folders:read",
						ActionSets: []string{"folders:view", "folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"folders:uid:{name}"},
						},
					},
				},
				// The folder action lists do not include folders:create yet.
				"create": {
					Locations: []Location{LocationStack, LocationRoot, LocationFolders},
					Translation: Translation{
						Action:     "folders:create",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationRoot:    {"folders:uid:general"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"folders:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "folders:write",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"folders:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "folders:delete",
						ActionSets: []string{"folders:edit", "folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"folders:uid:{name}"},
						},
					},
				},
				"get_permissions": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "folders.permissions:read",
						ActionSets: []string{"folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"folders:uid:{name}"},
						},
					},
				},
				"set_permissions": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action:     "folders.permissions:write",
						ActionSets: []string{"folders:admin"},
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"folders:uid:{name}"},
						},
					},
				},
			},
		},

		// playlist.grafana.app

		{
			// The API authorizer checks unscoped actions, with every write as write. This
			// lets the provisioning export preflight authorize playlists.
			Group:    "playlist.grafana.app",
			Resource: "playlists",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "playlists:read",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"playlists:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "playlists:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"playlists:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "playlists:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"playlists:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "playlists:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"playlists:uid:{name}"},
						},
					},
				},
			},
		},

		// dashboardtemplates.grafana.app

		{
			// The API authorizer checks the unscoped actions of its fixed roles, with every
			// write as write.
			Group:    "dashboardtemplates.grafana.app",
			Resource: "dashboardtemplates",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "dashboardtemplates:read",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"dashboardtemplates:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "dashboardtemplates:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"dashboardtemplates:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "dashboardtemplates:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"dashboardtemplates:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "dashboardtemplates:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"dashboardtemplates:uid:{name}"},
						},
					},
				},
			},
		},

		// iam.grafana.app

		{
			// Users translate from id-based to uid-based scopes.
			Group:    "iam.grafana.app",
			Resource: "users",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "org.users:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"users:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "users:create",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"users:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "org.users:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"users:uid:{name}"},
						},
					},
				},
				// delete removes a user from the org; deletecollection deletes users from the instance.
				"delete": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "org.users:remove",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"users:uid:{name}"},
						},
						Requests: map[string]RequestException{
							"deletecollection": {Action: "users:delete"},
						},
					},
				},
				"get_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "users.permissions:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"users:uid:{name}"},
						},
					},
				},
				"set_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "users.permissions:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"users:uid:{name}"},
						},
					},
				},
			},
		},
		{
			// Service accounts have Edit and Admin levels, no View.
			Group:    "iam.grafana.app",
			Resource: "serviceaccounts",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "serviceaccounts:read",
						ActionSets: []string{"serviceaccounts:edit", "serviceaccounts:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"serviceaccounts:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "serviceaccounts:create",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"serviceaccounts:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "serviceaccounts:write",
						ActionSets: []string{"serviceaccounts:edit", "serviceaccounts:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"serviceaccounts:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "serviceaccounts:delete",
						ActionSets: []string{"serviceaccounts:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"serviceaccounts:uid:{name}"},
						},
					},
				},
				"get_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "serviceaccounts.permissions:read",
						ActionSets: []string{"serviceaccounts:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"serviceaccounts:uid:{name}"},
						},
					},
				},
				"set_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "serviceaccounts.permissions:write",
						ActionSets: []string{"serviceaccounts:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"serviceaccounts:uid:{name}"},
						},
					},
				},
			},
		},
		{
			// Teams translate from id-based to uid-based scopes.
			Group:    "iam.grafana.app",
			Resource: "teams",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "teams:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"teams:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "teams:create",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"teams:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "teams:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"teams:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "teams:delete",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"teams:uid:{name}"},
						},
					},
				},
				"get_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "teams.permissions:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"teams:uid:{name}"},
						},
					},
				},
				"set_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "teams.permissions:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"teams:uid:{name}"},
						},
					},
				},
			},
		},
		{
			Group:    "iam.grafana.app",
			Resource: "globalroles",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "roles:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"roles:uid:{name}"},
						},
					},
				},
			},
		},
		{
			// Create is scoped: permissions:type:delegate translates to roles:*.
			Group:    "iam.grafana.app",
			Resource: "roles",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "roles:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"roles:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "roles:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"roles:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "roles:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"roles:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "roles:delete",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"roles:uid:{name}"},
						},
					},
				},
			},
		},
		{
			// Only admins with wildcard access change role bindings.
			Group:    "iam.grafana.app",
			Resource: "rolebindings",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "users.roles:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"rolebindings::{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "users.roles:add",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"rolebindings::{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "users.roles:add",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"rolebindings::{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "users.roles:remove",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"rolebindings::{name}"},
						},
					},
				},
			},
		},

		// provisioning.grafana.app: every action is unscoped.

		{
			Group:    "provisioning.grafana.app",
			Resource: "repositories",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.repositories:read",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.repositories:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.repositories:create",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.repositories:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.repositories:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.repositories:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.repositories:delete",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.repositories:uid:{name}"},
						},
					},
				},
				"get_permissions": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.repositories.permissions:read",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.repositories:uid:{name}"},
						},
					},
				},
				"set_permissions": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.repositories.permissions:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.repositories:uid:{name}"},
						},
					},
				},
			},
		},
		{
			Group:    "provisioning.grafana.app",
			Resource: "connections",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.connections:read",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.connections:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.connections:create",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.connections:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.connections:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.connections:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.connections:delete",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.connections:uid:{name}"},
						},
					},
				},
				"get_permissions": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.connections.permissions:read",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.connections:uid:{name}"},
						},
					},
				},
				"set_permissions": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.connections.permissions:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.connections:uid:{name}"},
						},
					},
				},
			},
		},
		{
			Group:    "provisioning.grafana.app",
			Resource: "jobs",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.jobs:read",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.jobs:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.jobs:create",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.jobs:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.jobs:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.jobs:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.jobs:delete",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.jobs:uid:{name}"},
						},
					},
				},
				"get_permissions": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.jobs.permissions:read",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.jobs:uid:{name}"},
						},
					},
				},
				"set_permissions": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.jobs.permissions:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.jobs:uid:{name}"},
						},
					},
				},
			},
		},
		{
			Group:    "provisioning.grafana.app",
			Resource: "historicjobs",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.historicjobs:read",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.historicjobs:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.historicjobs:create",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.historicjobs:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.historicjobs:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.historicjobs:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.historicjobs:delete",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.historicjobs:uid:{name}"},
						},
					},
				},
				"get_permissions": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.historicjobs.permissions:read",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.historicjobs:uid:{name}"},
						},
					},
				},
				"set_permissions": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.historicjobs.permissions:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.historicjobs:uid:{name}"},
						},
					},
				},
			},
		},
		{
			Group:    "provisioning.grafana.app",
			Resource: "settings",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.settings:read",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.settings::{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.settings:create",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.settings::{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.settings:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.settings::{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.settings:delete",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.settings::{name}"},
						},
					},
				},
				"get_permissions": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.settings.permissions:read",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.settings::{name}"},
						},
					},
				},
				"set_permissions": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.settings.permissions:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.settings::{name}"},
						},
					},
				},
			},
		},
		{
			Group:    "provisioning.grafana.app",
			Resource: "stats",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.stats:read",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.stats::{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.stats:create",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.stats::{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.stats:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.stats::{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.stats:delete",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.stats::{name}"},
						},
					},
				},
				"get_permissions": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.stats.permissions:read",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.stats::{name}"},
						},
					},
				},
				"set_permissions": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "provisioning.stats.permissions:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"provisioning.stats::{name}"},
						},
					},
				},
			},
		},

		// secret.grafana.app

		{
			Group:    "secret.grafana.app",
			Resource: "securevalues",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "secret.securevalues:read",
						ActionSets: []string{"secret.securevalues:view", "secret.securevalues:edit", "secret.securevalues:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"secret.securevalues:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "secret.securevalues:create",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"secret.securevalues:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "secret.securevalues:write",
						ActionSets: []string{"secret.securevalues:edit", "secret.securevalues:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"secret.securevalues:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "secret.securevalues:delete",
						ActionSets: []string{"secret.securevalues:edit", "secret.securevalues:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"secret.securevalues:uid:{name}"},
						},
					},
				},
				"get_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "secret.securevalues.permissions:read",
						ActionSets: []string{"secret.securevalues:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"secret.securevalues:uid:{name}"},
						},
					},
				},
				"set_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "secret.securevalues.permissions:write",
						ActionSets: []string{"secret.securevalues:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"secret.securevalues:uid:{name}"},
						},
					},
				},
			},
		},
		{
			Group:    "secret.grafana.app",
			Resource: "keepers",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "secret.keepers:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"secret.keepers:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "secret.keepers:create",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"secret.keepers:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "secret.keepers:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"secret.keepers:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "secret.keepers:delete",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"secret.keepers:uid:{name}"},
						},
					},
				},
				"get_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "secret.keepers.permissions:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"secret.keepers:uid:{name}"},
						},
					},
				},
				"set_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "secret.keepers.permissions:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"secret.keepers:uid:{name}"},
						},
					},
				},
			},
		},

		// datasource.grafana.app: unified storage keeps every data source type here.

		{
			Group:    "datasource.grafana.app",
			Resource: "datasources",
			Verbs: map[string]VerbAccess{
				// watch was never given the action sets.
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "datasources:read",
						ActionSets: []string{"datasources:query", "datasources:admin", "datasources:edit"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"datasources:uid:{name}"},
						},
						Requests: map[string]RequestException{
							"watch": {NoActionSets: true},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "datasources:create",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"datasources:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "datasources:write",
						ActionSets: []string{"datasources:edit", "datasources:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"datasources:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "datasources:delete",
						ActionSets: []string{"datasources:edit", "datasources:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"datasources:uid:{name}"},
						},
					},
				},
				"get_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "datasources.permissions:read",
						ActionSets: []string{"datasources:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"datasources:uid:{name}"},
						},
					},
				},
				"set_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "datasources.permissions:write",
						ActionSets: []string{"datasources:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"datasources:uid:{name}"},
						},
					},
				},
			},
		},
		{
			// Every data source permission level carries datasources:query, so grants
			// stored only as action sets still authorize a query.
			Group:    "datasource.grafana.app",
			Resource: "datasources/query",
			Verbs: map[string]VerbAccess{
				"create": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "datasources:query",
						ActionSets: []string{"datasources:query", "datasources:edit", "datasources:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"datasources:uid:{name}"},
						},
					},
				},
			},
		},
		{
			// Alerting objects stored in an external data source: V0 maps get and update only.
			Group:    "datasource.grafana.app",
			Resource: "datasources/alertrules",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "alert.rules.external:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"datasources:uid:{name}"},
						},
						Requests: map[string]RequestException{
							"list":  {Unmapped: true},
							"watch": {Unmapped: true},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "alert.rules.external:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"datasources:uid:{name}"},
						},
						Requests: map[string]RequestException{
							"patch": {Unmapped: true},
						},
					},
				},
			},
		},
		{
			// Alerting objects stored in an external data source: V0 maps get and update only.
			Group:    "datasource.grafana.app",
			Resource: "datasources/alertinstances",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "alert.instances.external:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"datasources:uid:{name}"},
						},
						Requests: map[string]RequestException{
							"list":  {Unmapped: true},
							"watch": {Unmapped: true},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "alert.instances.external:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"datasources:uid:{name}"},
						},
						Requests: map[string]RequestException{
							"patch": {Unmapped: true},
						},
					},
				},
			},
		},
		{
			// Alerting objects stored in an external data source: V0 maps get and update only.
			Group:    "datasource.grafana.app",
			Resource: "datasources/alertnotifications",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "alert.notifications.external:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"datasources:uid:{name}"},
						},
						Requests: map[string]RequestException{
							"list":  {Unmapped: true},
							"watch": {Unmapped: true},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "alert.notifications.external:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"datasources:uid:{name}"},
						},
						Requests: map[string]RequestException{
							"patch": {Unmapped: true},
						},
					},
				},
			},
		},
		{
			// Only datasources:admin carries the caching actions.
			Group:    "datasource.grafana.app",
			Resource: "datasources/caching",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "datasources.caching:read",
						ActionSets: []string{"datasources:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"datasources:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "datasources.caching:write",
						ActionSets: []string{"datasources:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"datasources:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "datasources.caching:write",
						ActionSets: []string{"datasources:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"datasources:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action:     "datasources.caching:write",
						ActionSets: []string{"datasources:admin"},
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"datasources:uid:{name}"},
						},
					},
				},
			},
		},

		// plugins.grafana.app

		{
			Group:    "plugins.grafana.app",
			Resource: "plugins",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "plugins.plugins:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"plugins.plugins:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "plugins.plugins:create",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"plugins.plugins:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "plugins.plugins:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"plugins.plugins:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "plugins.plugins:delete",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"plugins.plugins:uid:{name}"},
						},
					},
				},
				"get_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "plugins.plugins.permissions:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"plugins.plugins:uid:{name}"},
						},
					},
				},
				"set_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "plugins.plugins.permissions:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"plugins.plugins:uid:{name}"},
						},
					},
				},
			},
		},
		{
			Group:    "plugins.grafana.app",
			Resource: "metas",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "plugins.metas:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"plugins.metas:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "plugins.metas:create",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"plugins.metas:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "plugins.metas:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"plugins.metas:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "plugins.metas:delete",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"plugins.metas:uid:{name}"},
						},
					},
				},
				"get_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "plugins.metas.permissions:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"plugins.metas:uid:{name}"},
						},
					},
				},
				"set_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "plugins.metas.permissions:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"plugins.metas:uid:{name}"},
						},
					},
				},
			},
		},
		{
			// Unified storage keeps every app plugin's settings here, named by plugin ID,
			// with the legacy plugin settings actions.
			Group:    "plugins.grafana.app",
			Resource: "app",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "plugins.app:access",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"plugins:id:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "plugins:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"plugins:id:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "plugins:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"plugins:id:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "plugins:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"plugins:id:{name}"},
						},
					},
				},
			},
		},

		// advisor.grafana.app

		{
			Group:    "advisor.grafana.app",
			Resource: "checks",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.checks:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.checks:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.checks:create",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.checks:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.checks:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.checks:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.checks:delete",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.checks:uid:{name}"},
						},
					},
				},
				"get_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.checks.permissions:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.checks:uid:{name}"},
						},
					},
				},
				"set_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.checks.permissions:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.checks:uid:{name}"},
						},
					},
				},
			},
		},
		{
			Group:    "advisor.grafana.app",
			Resource: "checktypes",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.checktypes:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.checktypes:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.checktypes:create",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.checktypes:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.checktypes:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.checktypes:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.checktypes:delete",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.checktypes:uid:{name}"},
						},
					},
				},
				"get_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.checktypes.permissions:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.checktypes:uid:{name}"},
						},
					},
				},
				"set_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.checktypes.permissions:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.checktypes:uid:{name}"},
						},
					},
				},
			},
		},
		{
			Group:    "advisor.grafana.app",
			Resource: "register",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.register:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.register:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.register:create",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.register:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.register:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.register:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.register:delete",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.register:uid:{name}"},
						},
					},
				},
				"get_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.register.permissions:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.register:uid:{name}"},
						},
					},
				},
				"set_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.register.permissions:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.register:uid:{name}"},
						},
					},
				},
			},
		},
		{
			Group:    "advisor.grafana.app",
			Resource: "translations",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.translations:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.translations:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.translations:create",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.translations:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.translations:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.translations:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.translations:delete",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.translations:uid:{name}"},
						},
					},
				},
				"get_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.translations.permissions:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.translations:uid:{name}"},
						},
					},
				},
				"set_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "advisor.translations.permissions:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"advisor.translations:uid:{name}"},
						},
					},
				},
			},
		},

		// annotation.grafana.app

		{
			// Org-level annotations use the type attribute, such as
			// annotations:type:organization. Dashboard action sets do not apply to them.
			Group:    "annotation.grafana.app",
			Resource: "annotations",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "annotations:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"annotations:type:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "annotations:create",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"annotations:type:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "annotations:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"annotations:type:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "annotations:delete",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"annotations:type:{name}"},
						},
					},
				},
				"get_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "annotations.permissions:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"annotations:type:{name}"},
						},
					},
				},
				"set_permissions": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "annotations.permissions:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"annotations:type:{name}"},
						},
					},
				},
			},
		},

		// setting.grafana.app

		{
			// The object name is the settings section; key-level granularity is dropped.
			Group:    "setting.grafana.app",
			Resource: "settings",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "settings:read",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"settings:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "settings:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"settings:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "settings:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"settings:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationItem},
					Translation: Translation{
						Action: "settings:write",
						Scopes: map[Location][]string{
							LocationStack: {"*"},
							LocationItem:  {"settings:uid:{name}"},
						},
					},
				},
			},
		},

		// banners.grafana.app

		{
			// banners:write is unscoped: banners apply to the whole stack. Reads map to it
			// too, because storage only reads banners as the caller for writers; everyone
			// else reads them through the router as the service.
			Group:    "banners.grafana.app",
			Resource: "announcement-banners",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "banners:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"banners:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "banners:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"banners:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "banners:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"banners:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "banners:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"banners:uid:{name}"},
						},
					},
				},
			},
		},

		// alertenrichment.grafana.app

		{
			// An enterprise API that checks unscoped actions, with no delete action of its own.
			Group:    "alertenrichment.grafana.app",
			Resource: "alert-enrichments",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "alert.enrichments:read",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"alert.enrichments:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "alert.enrichments:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"alert.enrichments:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "alert.enrichments:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"alert.enrichments:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "alert.enrichments:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"alert.enrichments:uid:{name}"},
						},
					},
				},
			},
		},

		// queries.grafana.app

		{
			// The query library checks unscoped actions, with no delete action of its own.
			Group:    "queries.grafana.app",
			Resource: "queries",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "queries:read",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"queries:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "queries:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"queries:uid:{name}"},
						},
					},
				},
				"update": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "queries:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"queries:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "queries:write",
						Scopes: map[Location][]string{
							LocationStack: {"", "*"},
							LocationItem:  {"queries:uid:{name}"},
						},
					},
				},
			},
		},
	}
}
