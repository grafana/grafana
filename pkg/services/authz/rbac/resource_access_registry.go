package rbac

// resourceAccessDeclarations declares, as ResourceAccess, every kind the mapper
// in mapper.go translates. Each entry answers exactly as the mapper's
// translation for the same group and resource; TestResourceAccessRegistry
// checks it verb by verb.
//
// Everything is written out, with no helpers: a kind reads the way it would be
// registered.
//
// Verbs are the internal verbs Check accepts: get, create, update, delete,
// get_permissions and set_permissions. List and watch are checked as get, patch
// as update and deletecollection as delete, unless a Legacy entry's Requests
// says otherwise. FolderRequired marks the verbs whose rules can be granted on
// folders.
//
// Rules say what a grant means. Every kind declared here has one rule version,
// RulesV1, granting each verb where /api grants it today. A kind adds a rule
// version only when its rules change.
//
// Legacy is /api: each entry is an /api action, the rule version it maps to,
// and the verbs it grants. Verbs that share an action share an entry. Action
// sets are GlobalRoles, declared in resource_access_global_roles.go. Every
// entry lists scopes.item, how /api names one resource, even where item is not
// a location; it repeats on every entry of a kind. An action that takes no
// scope starts its stack scopes with "".
//
// Locations say where a grant can point. They do not change how a request is
// checked, except folders: a kind whose Legacy entries list it inherits grants
// from folders, and stack: a kind whose every Legacy entry lists only stack,
// with a scope, is checked against "*" for one resource.
func resourceAccessDeclarations() []ResourceAccess {
	return []ResourceAccess{
		// notifications.alerting.grafana.app

		{
			Group:    "notifications.alerting.grafana.app",
			Resource: "routingtrees",
			Verbs: map[string]InternalVerb{
				"get":             {},
				"create":          {},
				"update":          {},
				"delete":          {},
				"get_permissions": {},
				"set_permissions": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack, LocationItem}},
						"create":          {Locations: []Location{LocationStack}},
						"update":          {Locations: []Location{LocationStack, LocationItem}},
						"delete":          {Locations: []Location{LocationStack, LocationItem}},
						"get_permissions": {Locations: []Location{LocationStack, LocationItem}},
						"set_permissions": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "notifications.alerting.grafana.app/routingtrees:get",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"notifications.alerting.grafana.app/routingtrees:uid:{name}"},
					},
				},
				{
					Action:      "notifications.alerting.grafana.app/routingtrees:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"notifications.alerting.grafana.app/routingtrees:uid:{name}"},
					},
				},
				{
					Action:      "notifications.alerting.grafana.app/routingtrees:update",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"notifications.alerting.grafana.app/routingtrees:uid:{name}"},
					},
				},
				{
					Action:      "notifications.alerting.grafana.app/routingtrees:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"notifications.alerting.grafana.app/routingtrees:uid:{name}"},
					},
				},
				// accesscontrol.ActionAlertingRoutesPermissionsWrite: the constant names are swapped.
				{
					Action:      "notifications.alerting.grafana.app/routingtrees:get_permissions",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"notifications.alerting.grafana.app/routingtrees:uid:{name}"},
					},
				},
				// accesscontrol.ActionAlertingRoutesPermissionsRead: the constant names are swapped.
				{
					Action:      "notifications.alerting.grafana.app/routingtrees:set_permissions",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"notifications.alerting.grafana.app/routingtrees:uid:{name}"},
					},
				},
			},
		},
		{
			Group:    "notifications.alerting.grafana.app",
			Resource: "alertmanagerimports",
			Verbs: map[string]InternalVerb{
				"get":    {},
				"create": {},
				"update": {},
				"delete": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack, LocationItem}},
						"create": {Locations: []Location{LocationStack}},
						"update": {Locations: []Location{LocationStack, LocationItem}},
						"delete": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "notifications.alerting.grafana.app/alertmanagerimports:get",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"notifications.alerting.grafana.app/alertmanagerimports:uid:{name}"},
					},
				},
				{
					Action:      "notifications.alerting.grafana.app/alertmanagerimports:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"notifications.alerting.grafana.app/alertmanagerimports:uid:{name}"},
					},
				},
				{
					Action:      "notifications.alerting.grafana.app/alertmanagerimports:update",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"notifications.alerting.grafana.app/alertmanagerimports:uid:{name}"},
					},
				},
				{
					Action:      "notifications.alerting.grafana.app/alertmanagerimports:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"notifications.alerting.grafana.app/alertmanagerimports:uid:{name}"},
					},
				},
			},
		},
		{
			// No silence kind is served yet; this lets folder-scoped silence checks resolve.
			// alert.silences:uid:{name} is a scope no grant has, so only folders decide.
			Group:    "notifications.alerting.grafana.app",
			Resource: "silences",
			Verbs: map[string]InternalVerb{
				"get":    {FolderRequired: true},
				"create": {FolderRequired: true},
				"update": {FolderRequired: true},
				"delete": {FolderRequired: true},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack, LocationFolders}},
						"create": {Locations: []Location{LocationStack, LocationFolders}},
						"update": {Locations: []Location{LocationStack, LocationFolders}},
						"delete": {Locations: []Location{LocationStack, LocationFolders}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "alert.silences:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"alert.silences:uid:{name}"},
					},
				},
				{
					Action:      "alert.silences:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"alert.silences:uid:{name}"},
					},
				},
				// There is no alert.silences:delete: expiring a silence is a write.
				{
					Action:      "alert.silences:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update", "delete"},
					Locations:   []Location{LocationStack, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"alert.silences:uid:{name}"},
					},
				},
			},
		},
		{
			Group:    "notifications.alerting.grafana.app",
			Resource: "inhibitionrules",
			Verbs: map[string]InternalVerb{
				"get":    {},
				"create": {},
				"update": {},
				"delete": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack, LocationItem}},
						"create": {Locations: []Location{LocationStack}},
						"update": {Locations: []Location{LocationStack, LocationItem}},
						"delete": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "alert.notifications.inhibition-rules:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"inhibition-rules:uid:{name}"},
					},
				},
				{
					Action:      "alert.notifications.inhibition-rules:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"inhibition-rules:uid:{name}"},
					},
				},
				{
					Action:      "alert.notifications.inhibition-rules:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"inhibition-rules:uid:{name}"},
					},
				},
				{
					Action:      "alert.notifications.inhibition-rules:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"inhibition-rules:uid:{name}"},
					},
				},
			},
		},
		{
			// The API checks unscoped actions; create is a write.
			Group:    "notifications.alerting.grafana.app",
			Resource: "templategroups",
			Verbs: map[string]InternalVerb{
				"get":    {},
				"create": {},
				"update": {},
				"delete": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack}},
						"create": {Locations: []Location{LocationStack}},
						"update": {Locations: []Location{LocationStack}},
						"delete": {Locations: []Location{LocationStack}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "alert.notifications.templates:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"alert.notifications.templates:uid:{name}"},
					},
				},
				{
					Action:      "alert.notifications.templates:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"create", "update"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"alert.notifications.templates:uid:{name}"},
					},
				},
				{
					Action:      "alert.notifications.templates:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"alert.notifications.templates:uid:{name}"},
					},
				},
			},
		},
		{
			// The API checks unscoped actions; create is a write.
			Group:    "notifications.alerting.grafana.app",
			Resource: "timeintervals",
			Verbs: map[string]InternalVerb{
				"get":    {},
				"create": {},
				"update": {},
				"delete": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack}},
						"create": {Locations: []Location{LocationStack}},
						"update": {Locations: []Location{LocationStack}},
						"delete": {Locations: []Location{LocationStack}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "alert.notifications.time-intervals:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"alert.notifications.time-intervals:uid:{name}"},
					},
				},
				{
					Action:      "alert.notifications.time-intervals:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"create", "update"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"alert.notifications.time-intervals:uid:{name}"},
					},
				},
				{
					Action:      "alert.notifications.time-intervals:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"alert.notifications.time-intervals:uid:{name}"},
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
			Verbs: map[string]InternalVerb{
				"get":    {},
				"create": {},
				"update": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack, LocationItem}},
						"create": {Locations: []Location{LocationStack, LocationItem}},
						"update": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "notifications.alerting.grafana.app/configs:get",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"configs:uid:{name}"},
					},
				},
				{
					Action:      "notifications.alerting.grafana.app/configs:update",
					RuleVersion: RulesV1,
					Verbs:       []string{"create", "update"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"configs:uid:{name}"},
					},
				},
			},
		},
		{
			// The status of the Config singleton.
			Group:    "notifications.alerting.grafana.app",
			Resource: "configs/status",
			Verbs: map[string]InternalVerb{
				"get":    {},
				"create": {},
				"update": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack, LocationItem}},
						"create": {Locations: []Location{LocationStack, LocationItem}},
						"update": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "notifications.alerting.grafana.app/configs:get",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"configs:uid:{name}"},
					},
				},
				{
					Action:      "notifications.alerting.grafana.app/configs/status:update",
					RuleVersion: RulesV1,
					Verbs:       []string{"create", "update"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"configs:uid:{name}"},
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
			Verbs: map[string]InternalVerb{
				"get":    {FolderRequired: true},
				"create": {FolderRequired: true},
				"update": {FolderRequired: true},
				"delete": {FolderRequired: true},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack, LocationFolders}},
						"create": {Locations: []Location{LocationStack, LocationFolders}},
						"update": {Locations: []Location{LocationStack, LocationFolders}},
						"delete": {Locations: []Location{LocationStack, LocationFolders}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "alert.rules:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"alert.rules:uid:{name}"},
					},
				},
				{
					Action:      "alert.rules:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"alert.rules:uid:{name}"},
					},
				},
				{
					Action:      "alert.rules:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"alert.rules:uid:{name}"},
					},
				},
				{
					Action:      "alert.rules:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"alert.rules:uid:{name}"},
					},
				},
			},
		},
		{
			// Granted on folders only, as alertrules.
			Group:    "rules.alerting.grafana.app",
			Resource: "recordingrules",
			Verbs: map[string]InternalVerb{
				"get":    {FolderRequired: true},
				"create": {FolderRequired: true},
				"update": {FolderRequired: true},
				"delete": {FolderRequired: true},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack, LocationFolders}},
						"create": {Locations: []Location{LocationStack, LocationFolders}},
						"update": {Locations: []Location{LocationStack, LocationFolders}},
						"delete": {Locations: []Location{LocationStack, LocationFolders}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "alert.rules:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"alert.rules:uid:{name}"},
					},
				},
				{
					Action:      "alert.rules:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"alert.rules:uid:{name}"},
					},
				},
				{
					Action:      "alert.rules:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"alert.rules:uid:{name}"},
					},
				},
				{
					Action:      "alert.rules:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"alert.rules:uid:{name}"},
					},
				},
			},
		},
		{
			// Granted on folders only, as alertrules.
			Group:    "rules.alerting.grafana.app",
			Resource: "rulesequences",
			Verbs: map[string]InternalVerb{
				"get":    {FolderRequired: true},
				"create": {FolderRequired: true},
				"update": {FolderRequired: true},
				"delete": {FolderRequired: true},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack, LocationFolders}},
						"create": {Locations: []Location{LocationStack, LocationFolders}},
						"update": {Locations: []Location{LocationStack, LocationFolders}},
						"delete": {Locations: []Location{LocationStack, LocationFolders}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "alert.rules:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"alert.rules:uid:{name}"},
					},
				},
				{
					Action:      "alert.rules:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"alert.rules:uid:{name}"},
					},
				},
				{
					Action:      "alert.rules:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"alert.rules:uid:{name}"},
					},
				},
				{
					Action:      "alert.rules:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"alert.rules:uid:{name}"},
					},
				},
			},
		},
		{
			// The rules app's per-org Config singleton. It cannot be deleted; the app's
			// own authorizer also limits create to the service identity.
			Group:    "rules.alerting.grafana.app",
			Resource: "configs",
			Verbs: map[string]InternalVerb{
				"get":    {},
				"create": {},
				"update": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack, LocationItem}},
						"create": {Locations: []Location{LocationStack, LocationItem}},
						"update": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "rules.alerting.grafana.app/configs:get",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"rules-configs:uid:{name}"},
					},
				},
				{
					Action:      "rules.alerting.grafana.app/configs:update",
					RuleVersion: RulesV1,
					Verbs:       []string{"create", "update"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"rules-configs:uid:{name}"},
					},
				},
			},
		},
		{
			// The status of the Config singleton.
			Group:    "rules.alerting.grafana.app",
			Resource: "configs/status",
			Verbs: map[string]InternalVerb{
				"get":    {},
				"create": {},
				"update": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack, LocationItem}},
						"create": {Locations: []Location{LocationStack, LocationItem}},
						"update": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "rules.alerting.grafana.app/configs:get",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"rules-configs:uid:{name}"},
					},
				},
				{
					Action:      "rules.alerting.grafana.app/configs/status:update",
					RuleVersion: RulesV1,
					Verbs:       []string{"create", "update"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"rules-configs:uid:{name}"},
					},
				},
			},
		},

		// assistant.alertrules.ext.grafana.app

		{
			// Assistant-pushed alert-rule embeddings, authorized like the native rule kinds.
			Group:    "assistant.alertrules.ext.grafana.app",
			Resource: "alertrules",
			Verbs: map[string]InternalVerb{
				"get":    {FolderRequired: true},
				"create": {FolderRequired: true},
				"update": {FolderRequired: true},
				"delete": {FolderRequired: true},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack, LocationFolders}},
						"create": {Locations: []Location{LocationStack, LocationFolders}},
						"update": {Locations: []Location{LocationStack, LocationFolders}},
						"delete": {Locations: []Location{LocationStack, LocationFolders}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "alert.rules:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"alert.rules:uid:{name}"},
					},
				},
				{
					Action:      "alert.rules:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"alert.rules:uid:{name}"},
					},
				},
				{
					Action:      "alert.rules:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"alert.rules:uid:{name}"},
					},
				},
				{
					Action:      "alert.rules:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"alert.rules:uid:{name}"},
					},
				},
			},
		},

		// reporting.grafana.app

		{
			Group:    "reporting.grafana.app",
			Resource: "reports",
			Verbs: map[string]InternalVerb{
				"get":    {},
				"create": {},
				"update": {},
				"delete": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack, LocationItem}},
						"create": {Locations: []Location{LocationStack}},
						"update": {Locations: []Location{LocationStack, LocationItem}},
						"delete": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "reports:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"reports:uid:{name}"},
					},
				},
				{
					Action:      "reports:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"reports:uid:{name}"},
					},
				},
				{
					Action:      "reports:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"reports:uid:{name}"},
					},
				},
				// V0 never mapped deletecollection.
				{
					Action:      "reports:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationItem},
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
		{
			// The API checks unscoped actions; create is a write.
			Group:    "reporting.grafana.app",
			Resource: "reportsettings",
			Verbs: map[string]InternalVerb{
				"get":    {},
				"create": {},
				"update": {},
				"delete": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack}},
						"create": {Locations: []Location{LocationStack}},
						"update": {Locations: []Location{LocationStack}},
						"delete": {Locations: []Location{LocationStack}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "reports.settings:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"reportsettings:uid:{name}"},
					},
				},
				{
					Action:      "reports.settings:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"create", "update", "delete"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"reportsettings:uid:{name}"},
					},
				},
			},
		},

		// dashboard.grafana.app

		{
			Group:    "dashboard.grafana.app",
			Resource: "dashboards",
			Verbs: map[string]InternalVerb{
				"get":             {FolderRequired: true},
				"create":          {FolderRequired: true},
				"update":          {FolderRequired: true},
				"delete":          {FolderRequired: true},
				"get_permissions": {FolderRequired: true},
				"set_permissions": {FolderRequired: true},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
						"create":          {Locations: []Location{LocationStack, LocationRoot, LocationFolders}},
						"update":          {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
						"delete":          {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
						"get_permissions": {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
						"set_permissions": {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "dashboards:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"dashboards:uid:{name}"},
					},
				},
				// Creating a dashboard is only part of the folder action sets.
				{
					Action:      "dashboards:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack, LocationRoot, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationRoot:    {"folders:uid:general"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"dashboards:uid:{name}"},
					},
				},
				{
					Action:      "dashboards:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"dashboards:uid:{name}"},
					},
				},
				{
					Action:      "dashboards:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"dashboards:uid:{name}"},
					},
				},
				{
					Action:      "dashboards.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"dashboards:uid:{name}"},
					},
				},
				{
					Action:      "dashboards.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"dashboards:uid:{name}"},
					},
				},
			},
		},
		{
			// Snapshot actions are unscoped, so storage checks use them rather than
			// falling back to K8s-native permissions.
			Group:    "dashboard.grafana.app",
			Resource: "snapshots",
			Verbs: map[string]InternalVerb{
				"get":    {},
				"create": {},
				"delete": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack}},
						"create": {Locations: []Location{LocationStack}},
						"delete": {Locations: []Location{LocationStack}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "snapshots:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"snapshots::{name}"},
					},
				},
				{
					Action:      "snapshots:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"snapshots::{name}"},
					},
				},
				// V0 never mapped deletecollection.
				{
					Action:      "snapshots:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack},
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
		{
			// Notebooks are folder-scoped like dashboards, so folder grants cover them.
			// Their own notebooks:view/edit/admin action sets come with per-notebook sharing.
			Group:    "dashboard.grafana.app",
			Resource: "notebooks",
			Verbs: map[string]InternalVerb{
				"get":             {FolderRequired: true},
				"create":          {FolderRequired: true},
				"update":          {FolderRequired: true},
				"delete":          {FolderRequired: true},
				"get_permissions": {FolderRequired: true},
				"set_permissions": {FolderRequired: true},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
						"create":          {Locations: []Location{LocationStack, LocationRoot, LocationFolders}},
						"update":          {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
						"delete":          {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
						"get_permissions": {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
						"set_permissions": {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "notebooks:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"notebooks:uid:{name}"},
					},
				},
				{
					Action:      "notebooks:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack, LocationRoot, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationRoot:    {"folders:uid:general"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"notebooks:uid:{name}"},
					},
				},
				{
					Action:      "notebooks:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"notebooks:uid:{name}"},
					},
				},
				{
					Action:      "notebooks:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"notebooks:uid:{name}"},
					},
				},
				// Nothing reads a notebook's permission list: no action set grants it.
				{
					Action:      "notebooks.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"notebooks:uid:{name}"},
					},
				},
				// Never granted as an action; folders:admin lets the trash folder-admin check resolve.
				{
					Action:      "notebooks.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"notebooks:uid:{name}"},
					},
				},
			},
		},
		{
			// Granted only through folders, at the root too: no action sets of their own.
			Group:    "dashboard.grafana.app",
			Resource: "librarypanels",
			Verbs: map[string]InternalVerb{
				"get":             {FolderRequired: true},
				"create":          {FolderRequired: true},
				"update":          {FolderRequired: true},
				"delete":          {FolderRequired: true},
				"get_permissions": {FolderRequired: true},
				"set_permissions": {FolderRequired: true},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack, LocationRoot, LocationFolders, LocationItem}},
						"create":          {Locations: []Location{LocationStack, LocationRoot, LocationFolders}},
						"update":          {Locations: []Location{LocationStack, LocationRoot, LocationFolders, LocationItem}},
						"delete":          {Locations: []Location{LocationStack, LocationRoot, LocationFolders, LocationItem}},
						"get_permissions": {Locations: []Location{LocationStack, LocationRoot, LocationFolders, LocationItem}},
						"set_permissions": {Locations: []Location{LocationStack, LocationRoot, LocationFolders, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "library.panels:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationRoot, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationRoot:    {"folders:uid:general"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"library.panels:uid:{name}"},
					},
				},
				{
					Action:      "library.panels:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack, LocationRoot, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationRoot:    {"folders:uid:general"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"library.panels:uid:{name}"},
					},
				},
				{
					Action:      "library.panels:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationRoot, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationRoot:    {"folders:uid:general"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"library.panels:uid:{name}"},
					},
				},
				{
					Action:      "library.panels:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationRoot, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationRoot:    {"folders:uid:general"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"library.panels:uid:{name}"},
					},
				},
				{
					Action:      "library.panels.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack, LocationRoot, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationRoot:    {"folders:uid:general"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"library.panels:uid:{name}"},
					},
				},
				{
					Action:      "library.panels.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack, LocationRoot, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationRoot:    {"folders:uid:general"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"library.panels:uid:{name}"},
					},
				},
			},
		},
		{
			// Granted only through folders, at the root too: no action sets of their own.
			Group:    "dashboard.grafana.app",
			Resource: "variables",
			Verbs: map[string]InternalVerb{
				"get":             {FolderRequired: true},
				"create":          {FolderRequired: true},
				"update":          {FolderRequired: true},
				"delete":          {FolderRequired: true},
				"get_permissions": {FolderRequired: true},
				"set_permissions": {FolderRequired: true},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack, LocationRoot, LocationFolders, LocationItem}},
						"create":          {Locations: []Location{LocationStack, LocationRoot, LocationFolders}},
						"update":          {Locations: []Location{LocationStack, LocationRoot, LocationFolders, LocationItem}},
						"delete":          {Locations: []Location{LocationStack, LocationRoot, LocationFolders, LocationItem}},
						"get_permissions": {Locations: []Location{LocationStack, LocationRoot, LocationFolders, LocationItem}},
						"set_permissions": {Locations: []Location{LocationStack, LocationRoot, LocationFolders, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "variables:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationRoot, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationRoot:    {"folders:uid:general"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"variables:uid:{name}"},
					},
				},
				{
					Action:      "variables:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack, LocationRoot, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationRoot:    {"folders:uid:general"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"variables:uid:{name}"},
					},
				},
				{
					Action:      "variables:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationRoot, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationRoot:    {"folders:uid:general"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"variables:uid:{name}"},
					},
				},
				{
					Action:      "variables:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationRoot, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationRoot:    {"folders:uid:general"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"variables:uid:{name}"},
					},
				},
				{
					Action:      "variables.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack, LocationRoot, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationRoot:    {"folders:uid:general"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"variables:uid:{name}"},
					},
				},
				{
					Action:      "variables.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack, LocationRoot, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationRoot:    {"folders:uid:general"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"variables:uid:{name}"},
					},
				},
			},
		},
		{
			// Annotations on a dashboard: the dashboard's scope with annotation actions,
			// and the dashboard action sets, so dashboards:view also grants annotations:read.
			Group:    "dashboard.grafana.app",
			Resource: "dashboards/annotations",
			Verbs: map[string]InternalVerb{
				"get":    {FolderRequired: true},
				"create": {FolderRequired: true},
				"update": {FolderRequired: true},
				"delete": {FolderRequired: true},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
						"create": {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
						"update": {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
						"delete": {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "annotations:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"dashboards:uid:{name}"},
					},
				},
				{
					Action:      "annotations:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"dashboards:uid:{name}"},
					},
				},
				{
					Action:      "annotations:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"dashboards:uid:{name}"},
					},
				},
				{
					Action:      "annotations:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"dashboards:uid:{name}"},
					},
				},
			},
		},
		{
			Group:    "dashboard.grafana.app",
			Resource: "notebooks/comments",
			Verbs: map[string]InternalVerb{
				"get":    {FolderRequired: true},
				"create": {FolderRequired: true},
				"update": {FolderRequired: true},
				"delete": {FolderRequired: true},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
						"create": {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
						"update": {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
						"delete": {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "notebooks.comments:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"notebooks:uid:{name}"},
					},
				},
				{
					Action:      "notebooks.comments:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"create", "update", "delete"},
					Locations:   []Location{LocationStack, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"notebooks:uid:{name}"},
					},
				},
			},
		},

		// folder.grafana.app

		{
			Group:    "folder.grafana.app",
			Resource: "folders",
			Verbs: map[string]InternalVerb{
				"get":             {FolderRequired: true},
				"create":          {FolderRequired: true},
				"update":          {FolderRequired: true},
				"delete":          {FolderRequired: true},
				"get_permissions": {FolderRequired: true},
				"set_permissions": {FolderRequired: true},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
						"create":          {Locations: []Location{LocationStack, LocationRoot, LocationFolders}},
						"update":          {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
						"delete":          {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
						"get_permissions": {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
						"set_permissions": {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "folders:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"folders:uid:{name}"},
					},
				},
				// The folder action lists do not include folders:create yet.
				{
					Action:      "folders:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack, LocationRoot, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationRoot:    {"folders:uid:general"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"folders:uid:{name}"},
					},
				},
				{
					Action:      "folders:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"folders:uid:{name}"},
					},
				},
				{
					Action:      "folders:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"folders:uid:{name}"},
					},
				},
				{
					Action:      "folders.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"folders:uid:{name}"},
					},
				},
				{
					Action:      "folders.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"folders:uid:{name}"},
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
			Verbs: map[string]InternalVerb{
				"get":    {},
				"create": {},
				"update": {},
				"delete": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack}},
						"create": {Locations: []Location{LocationStack}},
						"update": {Locations: []Location{LocationStack}},
						"delete": {Locations: []Location{LocationStack}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "playlists:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"playlists:uid:{name}"},
					},
				},
				{
					Action:      "playlists:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"create", "update", "delete"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"playlists:uid:{name}"},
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
			Verbs: map[string]InternalVerb{
				"get":    {},
				"create": {},
				"update": {},
				"delete": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack}},
						"create": {Locations: []Location{LocationStack}},
						"update": {Locations: []Location{LocationStack}},
						"delete": {Locations: []Location{LocationStack}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "dashboardtemplates:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"dashboardtemplates:uid:{name}"},
					},
				},
				{
					Action:      "dashboardtemplates:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"create", "update", "delete"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"dashboardtemplates:uid:{name}"},
					},
				},
			},
		},

		// iam.grafana.app

		{
			// Users translate from id-based to uid-based scopes.
			Group:    "iam.grafana.app",
			Resource: "users",
			Verbs: map[string]InternalVerb{
				"get":             {},
				"create":          {},
				"update":          {},
				"delete":          {},
				"get_permissions": {},
				"set_permissions": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack, LocationItem}},
						"create":          {Locations: []Location{LocationStack}},
						"update":          {Locations: []Location{LocationStack, LocationItem}},
						"delete":          {Locations: []Location{LocationStack, LocationItem}},
						"get_permissions": {Locations: []Location{LocationStack, LocationItem}},
						"set_permissions": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "org.users:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"users:uid:{name}"},
					},
				},
				{
					Action:      "users:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"users:uid:{name}"},
					},
				},
				{
					Action:      "org.users:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"users:uid:{name}"},
					},
				},
				// delete removes a user from the org; deletecollection deletes users from the instance.
				{
					Action:      "org.users:remove",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"users:uid:{name}"},
					},
					Requests: map[string]RequestException{
						"deletecollection": {Action: "users:delete"},
					},
				},
				{
					Action:      "users.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"users:uid:{name}"},
					},
				},
				{
					Action:      "users.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"users:uid:{name}"},
					},
				},
			},
		},
		{
			// Service accounts have Edit and Admin levels, no View.
			Group:    "iam.grafana.app",
			Resource: "serviceaccounts",
			Verbs: map[string]InternalVerb{
				"get":             {},
				"create":          {},
				"update":          {},
				"delete":          {},
				"get_permissions": {},
				"set_permissions": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack, LocationItem}},
						"create":          {Locations: []Location{LocationStack}},
						"update":          {Locations: []Location{LocationStack, LocationItem}},
						"delete":          {Locations: []Location{LocationStack, LocationItem}},
						"get_permissions": {Locations: []Location{LocationStack, LocationItem}},
						"set_permissions": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "serviceaccounts:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"serviceaccounts:uid:{name}"},
					},
				},
				{
					Action:      "serviceaccounts:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"serviceaccounts:uid:{name}"},
					},
				},
				{
					Action:      "serviceaccounts:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"serviceaccounts:uid:{name}"},
					},
				},
				{
					Action:      "serviceaccounts:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"serviceaccounts:uid:{name}"},
					},
				},
				{
					Action:      "serviceaccounts.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"serviceaccounts:uid:{name}"},
					},
				},
				{
					Action:      "serviceaccounts.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"serviceaccounts:uid:{name}"},
					},
				},
			},
		},
		{
			// Teams translate from id-based to uid-based scopes.
			Group:    "iam.grafana.app",
			Resource: "teams",
			Verbs: map[string]InternalVerb{
				"get":             {},
				"create":          {},
				"update":          {},
				"delete":          {},
				"get_permissions": {},
				"set_permissions": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack, LocationItem}},
						"create":          {Locations: []Location{LocationStack}},
						"update":          {Locations: []Location{LocationStack, LocationItem}},
						"delete":          {Locations: []Location{LocationStack, LocationItem}},
						"get_permissions": {Locations: []Location{LocationStack, LocationItem}},
						"set_permissions": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "teams:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"teams:uid:{name}"},
					},
				},
				{
					Action:      "teams:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"teams:uid:{name}"},
					},
				},
				{
					Action:      "teams:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"teams:uid:{name}"},
					},
				},
				{
					Action:      "teams:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"teams:uid:{name}"},
					},
				},
				{
					Action:      "teams.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"teams:uid:{name}"},
					},
				},
				{
					Action:      "teams.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"teams:uid:{name}"},
					},
				},
			},
		},
		{
			Group:    "iam.grafana.app",
			Resource: "globalroles",
			Verbs: map[string]InternalVerb{
				"get": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get": {Locations: []Location{LocationStack}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "roles:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"roles:uid:{name}"},
					},
				},
			},
		},
		{
			// Create is scoped: permissions:type:delegate translates to roles:*.
			Group:    "iam.grafana.app",
			Resource: "roles",
			Verbs: map[string]InternalVerb{
				"get":    {},
				"create": {},
				"update": {},
				"delete": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack, LocationItem}},
						"create": {Locations: []Location{LocationStack, LocationItem}},
						"update": {Locations: []Location{LocationStack, LocationItem}},
						"delete": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "roles:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"roles:uid:{name}"},
					},
				},
				{
					Action:      "roles:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"create", "update"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"roles:uid:{name}"},
					},
				},
				{
					Action:      "roles:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"roles:uid:{name}"},
					},
				},
			},
		},
		{
			// Only admins with wildcard access change role bindings.
			Group:    "iam.grafana.app",
			Resource: "rolebindings",
			Verbs: map[string]InternalVerb{
				"get":    {},
				"create": {},
				"update": {},
				"delete": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack}},
						"create": {Locations: []Location{LocationStack}},
						"update": {Locations: []Location{LocationStack}},
						"delete": {Locations: []Location{LocationStack}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "users.roles:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"rolebindings::{name}"},
					},
				},
				{
					Action:      "users.roles:add",
					RuleVersion: RulesV1,
					Verbs:       []string{"create", "update"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"rolebindings::{name}"},
					},
				},
				{
					Action:      "users.roles:remove",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"rolebindings::{name}"},
					},
				},
			},
		},

		// provisioning.grafana.app: every action is unscoped.

		{
			Group:    "provisioning.grafana.app",
			Resource: "repositories",
			Verbs: map[string]InternalVerb{
				"get":             {},
				"create":          {},
				"update":          {},
				"delete":          {},
				"get_permissions": {},
				"set_permissions": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack}},
						"create":          {Locations: []Location{LocationStack}},
						"update":          {Locations: []Location{LocationStack}},
						"delete":          {Locations: []Location{LocationStack}},
						"get_permissions": {Locations: []Location{LocationStack}},
						"set_permissions": {Locations: []Location{LocationStack}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "provisioning.repositories:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.repositories:uid:{name}"},
					},
				},
				{
					Action:      "provisioning.repositories:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.repositories:uid:{name}"},
					},
				},
				{
					Action:      "provisioning.repositories:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.repositories:uid:{name}"},
					},
				},
				{
					Action:      "provisioning.repositories:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.repositories:uid:{name}"},
					},
				},
				{
					Action:      "provisioning.repositories.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.repositories:uid:{name}"},
					},
				},
				{
					Action:      "provisioning.repositories.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.repositories:uid:{name}"},
					},
				},
			},
		},
		{
			Group:    "provisioning.grafana.app",
			Resource: "connections",
			Verbs: map[string]InternalVerb{
				"get":             {},
				"create":          {},
				"update":          {},
				"delete":          {},
				"get_permissions": {},
				"set_permissions": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack}},
						"create":          {Locations: []Location{LocationStack}},
						"update":          {Locations: []Location{LocationStack}},
						"delete":          {Locations: []Location{LocationStack}},
						"get_permissions": {Locations: []Location{LocationStack}},
						"set_permissions": {Locations: []Location{LocationStack}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "provisioning.connections:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.connections:uid:{name}"},
					},
				},
				{
					Action:      "provisioning.connections:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.connections:uid:{name}"},
					},
				},
				{
					Action:      "provisioning.connections:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.connections:uid:{name}"},
					},
				},
				{
					Action:      "provisioning.connections:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.connections:uid:{name}"},
					},
				},
				{
					Action:      "provisioning.connections.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.connections:uid:{name}"},
					},
				},
				{
					Action:      "provisioning.connections.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.connections:uid:{name}"},
					},
				},
			},
		},
		{
			Group:    "provisioning.grafana.app",
			Resource: "jobs",
			Verbs: map[string]InternalVerb{
				"get":             {},
				"create":          {},
				"update":          {},
				"delete":          {},
				"get_permissions": {},
				"set_permissions": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack}},
						"create":          {Locations: []Location{LocationStack}},
						"update":          {Locations: []Location{LocationStack}},
						"delete":          {Locations: []Location{LocationStack}},
						"get_permissions": {Locations: []Location{LocationStack}},
						"set_permissions": {Locations: []Location{LocationStack}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "provisioning.jobs:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.jobs:uid:{name}"},
					},
				},
				{
					Action:      "provisioning.jobs:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.jobs:uid:{name}"},
					},
				},
				{
					Action:      "provisioning.jobs:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.jobs:uid:{name}"},
					},
				},
				{
					Action:      "provisioning.jobs:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.jobs:uid:{name}"},
					},
				},
				{
					Action:      "provisioning.jobs.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.jobs:uid:{name}"},
					},
				},
				{
					Action:      "provisioning.jobs.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.jobs:uid:{name}"},
					},
				},
			},
		},
		{
			Group:    "provisioning.grafana.app",
			Resource: "historicjobs",
			Verbs: map[string]InternalVerb{
				"get":             {},
				"create":          {},
				"update":          {},
				"delete":          {},
				"get_permissions": {},
				"set_permissions": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack}},
						"create":          {Locations: []Location{LocationStack}},
						"update":          {Locations: []Location{LocationStack}},
						"delete":          {Locations: []Location{LocationStack}},
						"get_permissions": {Locations: []Location{LocationStack}},
						"set_permissions": {Locations: []Location{LocationStack}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "provisioning.historicjobs:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.historicjobs:uid:{name}"},
					},
				},
				{
					Action:      "provisioning.historicjobs:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.historicjobs:uid:{name}"},
					},
				},
				{
					Action:      "provisioning.historicjobs:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.historicjobs:uid:{name}"},
					},
				},
				{
					Action:      "provisioning.historicjobs:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.historicjobs:uid:{name}"},
					},
				},
				{
					Action:      "provisioning.historicjobs.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.historicjobs:uid:{name}"},
					},
				},
				{
					Action:      "provisioning.historicjobs.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.historicjobs:uid:{name}"},
					},
				},
			},
		},
		{
			Group:    "provisioning.grafana.app",
			Resource: "settings",
			Verbs: map[string]InternalVerb{
				"get":             {},
				"create":          {},
				"update":          {},
				"delete":          {},
				"get_permissions": {},
				"set_permissions": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack}},
						"create":          {Locations: []Location{LocationStack}},
						"update":          {Locations: []Location{LocationStack}},
						"delete":          {Locations: []Location{LocationStack}},
						"get_permissions": {Locations: []Location{LocationStack}},
						"set_permissions": {Locations: []Location{LocationStack}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "provisioning.settings:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.settings::{name}"},
					},
				},
				{
					Action:      "provisioning.settings:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.settings::{name}"},
					},
				},
				{
					Action:      "provisioning.settings:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.settings::{name}"},
					},
				},
				{
					Action:      "provisioning.settings:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.settings::{name}"},
					},
				},
				{
					Action:      "provisioning.settings.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.settings::{name}"},
					},
				},
				{
					Action:      "provisioning.settings.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.settings::{name}"},
					},
				},
			},
		},
		{
			Group:    "provisioning.grafana.app",
			Resource: "stats",
			Verbs: map[string]InternalVerb{
				"get":             {},
				"create":          {},
				"update":          {},
				"delete":          {},
				"get_permissions": {},
				"set_permissions": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack}},
						"create":          {Locations: []Location{LocationStack}},
						"update":          {Locations: []Location{LocationStack}},
						"delete":          {Locations: []Location{LocationStack}},
						"get_permissions": {Locations: []Location{LocationStack}},
						"set_permissions": {Locations: []Location{LocationStack}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "provisioning.stats:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.stats::{name}"},
					},
				},
				{
					Action:      "provisioning.stats:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.stats::{name}"},
					},
				},
				{
					Action:      "provisioning.stats:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.stats::{name}"},
					},
				},
				{
					Action:      "provisioning.stats:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.stats::{name}"},
					},
				},
				{
					Action:      "provisioning.stats.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.stats::{name}"},
					},
				},
				{
					Action:      "provisioning.stats.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"provisioning.stats::{name}"},
					},
				},
			},
		},

		// secret.grafana.app

		{
			Group:    "secret.grafana.app",
			Resource: "securevalues",
			Verbs: map[string]InternalVerb{
				"get":             {},
				"create":          {},
				"update":          {},
				"delete":          {},
				"get_permissions": {},
				"set_permissions": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack, LocationItem}},
						"create":          {Locations: []Location{LocationStack, LocationItem}},
						"update":          {Locations: []Location{LocationStack, LocationItem}},
						"delete":          {Locations: []Location{LocationStack, LocationItem}},
						"get_permissions": {Locations: []Location{LocationStack, LocationItem}},
						"set_permissions": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "secret.securevalues:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"secret.securevalues:uid:{name}"},
					},
				},
				{
					Action:      "secret.securevalues:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"secret.securevalues:uid:{name}"},
					},
				},
				{
					Action:      "secret.securevalues:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"secret.securevalues:uid:{name}"},
					},
				},
				{
					Action:      "secret.securevalues:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"secret.securevalues:uid:{name}"},
					},
				},
				{
					Action:      "secret.securevalues.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"secret.securevalues:uid:{name}"},
					},
				},
				{
					Action:      "secret.securevalues.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"secret.securevalues:uid:{name}"},
					},
				},
			},
		},
		{
			Group:    "secret.grafana.app",
			Resource: "keepers",
			Verbs: map[string]InternalVerb{
				"get":             {},
				"create":          {},
				"update":          {},
				"delete":          {},
				"get_permissions": {},
				"set_permissions": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack, LocationItem}},
						"create":          {Locations: []Location{LocationStack, LocationItem}},
						"update":          {Locations: []Location{LocationStack, LocationItem}},
						"delete":          {Locations: []Location{LocationStack, LocationItem}},
						"get_permissions": {Locations: []Location{LocationStack, LocationItem}},
						"set_permissions": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "secret.keepers:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"secret.keepers:uid:{name}"},
					},
				},
				{
					Action:      "secret.keepers:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"secret.keepers:uid:{name}"},
					},
				},
				{
					Action:      "secret.keepers:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"secret.keepers:uid:{name}"},
					},
				},
				{
					Action:      "secret.keepers:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"secret.keepers:uid:{name}"},
					},
				},
				{
					Action:      "secret.keepers.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"secret.keepers:uid:{name}"},
					},
				},
				{
					Action:      "secret.keepers.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"secret.keepers:uid:{name}"},
					},
				},
			},
		},

		// datasource.grafana.app: unified storage keeps every data source type here.

		{
			Group:    "datasource.grafana.app",
			Resource: "datasources",
			Verbs: map[string]InternalVerb{
				"get":             {},
				"create":          {},
				"update":          {},
				"delete":          {},
				"get_permissions": {},
				"set_permissions": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack, LocationItem}},
						"create":          {Locations: []Location{LocationStack}},
						"update":          {Locations: []Location{LocationStack, LocationItem}},
						"delete":          {Locations: []Location{LocationStack, LocationItem}},
						"get_permissions": {Locations: []Location{LocationStack, LocationItem}},
						"set_permissions": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				// watch was never given the action sets.
				{
					Action:      "datasources:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"datasources:uid:{name}"},
					},
					Requests: map[string]RequestException{
						"watch": {NoActionSets: true},
					},
				},
				{
					Action:      "datasources:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"datasources:uid:{name}"},
					},
				},
				{
					Action:      "datasources:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"datasources:uid:{name}"},
					},
				},
				{
					Action:      "datasources:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"datasources:uid:{name}"},
					},
				},
				{
					Action:      "datasources.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"datasources:uid:{name}"},
					},
				},
				{
					Action:      "datasources.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"datasources:uid:{name}"},
					},
				},
			},
		},
		{
			// Every data source permission level carries datasources:query, so grants
			// stored only as action sets still authorize a query.
			Group:    "datasource.grafana.app",
			Resource: "datasources/query",
			Verbs: map[string]InternalVerb{
				"create": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"create": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "datasources:query",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"datasources:uid:{name}"},
					},
				},
			},
		},
		{
			// Alerting objects stored in an external data source: V0 maps get and update only.
			Group:    "datasource.grafana.app",
			Resource: "datasources/alertrules",
			Verbs: map[string]InternalVerb{
				"get":    {},
				"update": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack, LocationItem}},
						"update": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "alert.rules.external:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"datasources:uid:{name}"},
					},
					Requests: map[string]RequestException{
						"list":  {Unmapped: true},
						"watch": {Unmapped: true},
					},
				},
				{
					Action:      "alert.rules.external:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationItem},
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
		{
			// Alerting objects stored in an external data source: V0 maps get and update only.
			Group:    "datasource.grafana.app",
			Resource: "datasources/alertinstances",
			Verbs: map[string]InternalVerb{
				"get":    {},
				"update": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack, LocationItem}},
						"update": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "alert.instances.external:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"datasources:uid:{name}"},
					},
					Requests: map[string]RequestException{
						"list":  {Unmapped: true},
						"watch": {Unmapped: true},
					},
				},
				{
					Action:      "alert.instances.external:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationItem},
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
		{
			// Alerting objects stored in an external data source: V0 maps get and update only.
			Group:    "datasource.grafana.app",
			Resource: "datasources/alertnotifications",
			Verbs: map[string]InternalVerb{
				"get":    {},
				"update": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack, LocationItem}},
						"update": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "alert.notifications.external:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"datasources:uid:{name}"},
					},
					Requests: map[string]RequestException{
						"list":  {Unmapped: true},
						"watch": {Unmapped: true},
					},
				},
				{
					Action:      "alert.notifications.external:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationItem},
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
		{
			// Only datasources:admin carries the caching actions.
			Group:    "datasource.grafana.app",
			Resource: "datasources/caching",
			Verbs: map[string]InternalVerb{
				"get":    {},
				"create": {},
				"update": {},
				"delete": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack, LocationItem}},
						"create": {Locations: []Location{LocationStack, LocationItem}},
						"update": {Locations: []Location{LocationStack, LocationItem}},
						"delete": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "datasources.caching:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"datasources:uid:{name}"},
					},
				},
				{
					Action:      "datasources.caching:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"create", "update", "delete"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"datasources:uid:{name}"},
					},
				},
			},
		},

		// plugins.grafana.app

		{
			Group:    "plugins.grafana.app",
			Resource: "plugins",
			Verbs: map[string]InternalVerb{
				"get":             {},
				"create":          {},
				"update":          {},
				"delete":          {},
				"get_permissions": {},
				"set_permissions": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack, LocationItem}},
						"create":          {Locations: []Location{LocationStack, LocationItem}},
						"update":          {Locations: []Location{LocationStack, LocationItem}},
						"delete":          {Locations: []Location{LocationStack, LocationItem}},
						"get_permissions": {Locations: []Location{LocationStack, LocationItem}},
						"set_permissions": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "plugins.plugins:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"plugins.plugins:uid:{name}"},
					},
				},
				{
					Action:      "plugins.plugins:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"plugins.plugins:uid:{name}"},
					},
				},
				{
					Action:      "plugins.plugins:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"plugins.plugins:uid:{name}"},
					},
				},
				{
					Action:      "plugins.plugins:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"plugins.plugins:uid:{name}"},
					},
				},
				{
					Action:      "plugins.plugins.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"plugins.plugins:uid:{name}"},
					},
				},
				{
					Action:      "plugins.plugins.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"plugins.plugins:uid:{name}"},
					},
				},
			},
		},
		{
			Group:    "plugins.grafana.app",
			Resource: "metas",
			Verbs: map[string]InternalVerb{
				"get":             {},
				"create":          {},
				"update":          {},
				"delete":          {},
				"get_permissions": {},
				"set_permissions": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack, LocationItem}},
						"create":          {Locations: []Location{LocationStack, LocationItem}},
						"update":          {Locations: []Location{LocationStack, LocationItem}},
						"delete":          {Locations: []Location{LocationStack, LocationItem}},
						"get_permissions": {Locations: []Location{LocationStack, LocationItem}},
						"set_permissions": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "plugins.metas:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"plugins.metas:uid:{name}"},
					},
				},
				{
					Action:      "plugins.metas:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"plugins.metas:uid:{name}"},
					},
				},
				{
					Action:      "plugins.metas:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"plugins.metas:uid:{name}"},
					},
				},
				{
					Action:      "plugins.metas:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"plugins.metas:uid:{name}"},
					},
				},
				{
					Action:      "plugins.metas.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"plugins.metas:uid:{name}"},
					},
				},
				{
					Action:      "plugins.metas.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"plugins.metas:uid:{name}"},
					},
				},
			},
		},
		{
			// Unified storage keeps every app plugin's settings here, named by plugin ID,
			// with the legacy plugin settings actions.
			Group:    "plugins.grafana.app",
			Resource: "app",
			Verbs: map[string]InternalVerb{
				"get":    {},
				"create": {},
				"update": {},
				"delete": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack, LocationItem}},
						"create": {Locations: []Location{LocationStack, LocationItem}},
						"update": {Locations: []Location{LocationStack, LocationItem}},
						"delete": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "plugins.app:access",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"plugins:id:{name}"},
					},
				},
				{
					Action:      "plugins:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"create", "update", "delete"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"plugins:id:{name}"},
					},
				},
			},
		},

		// advisor.grafana.app

		{
			Group:    "advisor.grafana.app",
			Resource: "checks",
			Verbs: map[string]InternalVerb{
				"get":             {},
				"create":          {},
				"update":          {},
				"delete":          {},
				"get_permissions": {},
				"set_permissions": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack, LocationItem}},
						"create":          {Locations: []Location{LocationStack, LocationItem}},
						"update":          {Locations: []Location{LocationStack, LocationItem}},
						"delete":          {Locations: []Location{LocationStack, LocationItem}},
						"get_permissions": {Locations: []Location{LocationStack, LocationItem}},
						"set_permissions": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "advisor.checks:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.checks:uid:{name}"},
					},
				},
				{
					Action:      "advisor.checks:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.checks:uid:{name}"},
					},
				},
				{
					Action:      "advisor.checks:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.checks:uid:{name}"},
					},
				},
				{
					Action:      "advisor.checks:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.checks:uid:{name}"},
					},
				},
				{
					Action:      "advisor.checks.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.checks:uid:{name}"},
					},
				},
				{
					Action:      "advisor.checks.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.checks:uid:{name}"},
					},
				},
			},
		},
		{
			Group:    "advisor.grafana.app",
			Resource: "checktypes",
			Verbs: map[string]InternalVerb{
				"get":             {},
				"create":          {},
				"update":          {},
				"delete":          {},
				"get_permissions": {},
				"set_permissions": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack, LocationItem}},
						"create":          {Locations: []Location{LocationStack, LocationItem}},
						"update":          {Locations: []Location{LocationStack, LocationItem}},
						"delete":          {Locations: []Location{LocationStack, LocationItem}},
						"get_permissions": {Locations: []Location{LocationStack, LocationItem}},
						"set_permissions": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "advisor.checktypes:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.checktypes:uid:{name}"},
					},
				},
				{
					Action:      "advisor.checktypes:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.checktypes:uid:{name}"},
					},
				},
				{
					Action:      "advisor.checktypes:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.checktypes:uid:{name}"},
					},
				},
				{
					Action:      "advisor.checktypes:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.checktypes:uid:{name}"},
					},
				},
				{
					Action:      "advisor.checktypes.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.checktypes:uid:{name}"},
					},
				},
				{
					Action:      "advisor.checktypes.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.checktypes:uid:{name}"},
					},
				},
			},
		},
		{
			Group:    "advisor.grafana.app",
			Resource: "register",
			Verbs: map[string]InternalVerb{
				"get":             {},
				"create":          {},
				"update":          {},
				"delete":          {},
				"get_permissions": {},
				"set_permissions": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack, LocationItem}},
						"create":          {Locations: []Location{LocationStack, LocationItem}},
						"update":          {Locations: []Location{LocationStack, LocationItem}},
						"delete":          {Locations: []Location{LocationStack, LocationItem}},
						"get_permissions": {Locations: []Location{LocationStack, LocationItem}},
						"set_permissions": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "advisor.register:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.register:uid:{name}"},
					},
				},
				{
					Action:      "advisor.register:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.register:uid:{name}"},
					},
				},
				{
					Action:      "advisor.register:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.register:uid:{name}"},
					},
				},
				{
					Action:      "advisor.register:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.register:uid:{name}"},
					},
				},
				{
					Action:      "advisor.register.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.register:uid:{name}"},
					},
				},
				{
					Action:      "advisor.register.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.register:uid:{name}"},
					},
				},
			},
		},
		{
			Group:    "advisor.grafana.app",
			Resource: "translations",
			Verbs: map[string]InternalVerb{
				"get":             {},
				"create":          {},
				"update":          {},
				"delete":          {},
				"get_permissions": {},
				"set_permissions": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack, LocationItem}},
						"create":          {Locations: []Location{LocationStack, LocationItem}},
						"update":          {Locations: []Location{LocationStack, LocationItem}},
						"delete":          {Locations: []Location{LocationStack, LocationItem}},
						"get_permissions": {Locations: []Location{LocationStack, LocationItem}},
						"set_permissions": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "advisor.translations:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.translations:uid:{name}"},
					},
				},
				{
					Action:      "advisor.translations:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.translations:uid:{name}"},
					},
				},
				{
					Action:      "advisor.translations:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.translations:uid:{name}"},
					},
				},
				{
					Action:      "advisor.translations:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.translations:uid:{name}"},
					},
				},
				{
					Action:      "advisor.translations.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.translations:uid:{name}"},
					},
				},
				{
					Action:      "advisor.translations.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"advisor.translations:uid:{name}"},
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
			Verbs: map[string]InternalVerb{
				"get":             {},
				"create":          {},
				"update":          {},
				"delete":          {},
				"get_permissions": {},
				"set_permissions": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":             {Locations: []Location{LocationStack, LocationItem}},
						"create":          {Locations: []Location{LocationStack, LocationItem}},
						"update":          {Locations: []Location{LocationStack, LocationItem}},
						"delete":          {Locations: []Location{LocationStack, LocationItem}},
						"get_permissions": {Locations: []Location{LocationStack, LocationItem}},
						"set_permissions": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "annotations:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"annotations:type:{name}"},
					},
				},
				{
					Action:      "annotations:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"annotations:type:{name}"},
					},
				},
				{
					Action:      "annotations:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"annotations:type:{name}"},
					},
				},
				{
					Action:      "annotations:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"annotations:type:{name}"},
					},
				},
				{
					Action:      "annotations.permissions:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"annotations:type:{name}"},
					},
				},
				{
					Action:      "annotations.permissions:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"set_permissions"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"annotations:type:{name}"},
					},
				},
			},
		},

		// setting.grafana.app

		{
			// The object name is the settings section; key-level granularity is dropped.
			Group:    "setting.grafana.app",
			Resource: "settings",
			Verbs: map[string]InternalVerb{
				"get":    {},
				"create": {},
				"update": {},
				"delete": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack, LocationItem}},
						"create": {Locations: []Location{LocationStack, LocationItem}},
						"update": {Locations: []Location{LocationStack, LocationItem}},
						"delete": {Locations: []Location{LocationStack, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "settings:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"settings:uid:{name}"},
					},
				},
				{
					Action:      "settings:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"create", "update", "delete"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"settings:uid:{name}"},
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
			Verbs: map[string]InternalVerb{
				"get":    {},
				"create": {},
				"update": {},
				"delete": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack}},
						"create": {Locations: []Location{LocationStack}},
						"update": {Locations: []Location{LocationStack}},
						"delete": {Locations: []Location{LocationStack}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "banners:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"get", "create", "update", "delete"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"banners:uid:{name}"},
					},
				},
			},
		},

		// alertenrichment.grafana.app

		{
			// An enterprise API that checks unscoped actions, with no delete action of its own.
			Group:    "alertenrichment.grafana.app",
			Resource: "alert-enrichments",
			Verbs: map[string]InternalVerb{
				"get":    {},
				"create": {},
				"update": {},
				"delete": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack}},
						"create": {Locations: []Location{LocationStack}},
						"update": {Locations: []Location{LocationStack}},
						"delete": {Locations: []Location{LocationStack}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "alert.enrichments:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"alert.enrichments:uid:{name}"},
					},
				},
				{
					Action:      "alert.enrichments:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"create", "update", "delete"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"alert.enrichments:uid:{name}"},
					},
				},
			},
		},

		// queries.grafana.app

		{
			// The query library checks unscoped actions, with no delete action of its own.
			Group:    "queries.grafana.app",
			Resource: "queries",
			Verbs: map[string]InternalVerb{
				"get":    {},
				"create": {},
				"update": {},
				"delete": {},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack}},
						"create": {Locations: []Location{LocationStack}},
						"update": {Locations: []Location{LocationStack}},
						"delete": {Locations: []Location{LocationStack}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "queries:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"queries:uid:{name}"},
					},
				},
				{
					Action:      "queries:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"create", "update", "delete"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: {"", "*"},
						LocationItem:  {"queries:uid:{name}"},
					},
				},
			},
		},
	}
}
