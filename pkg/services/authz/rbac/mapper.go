package rbac

import (
	"fmt"
	"slices"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/registry/apis/iam/datasourcek8s"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/ossaccesscontrol"
)

// Mapping maps a verb to a RBAC action and a resource name to a RBAC scope.
type Mapping interface {
	// action returns the action for the given verb.
	// If no action is found, it returns false.
	Action(verb string) (string, bool)
	// ActionSets returns the action sets for the given verb.
	// Empty is expected for resources that are not granted via managed folder/dashboard
	// (or other) action sets. Folder-scoped kinds such as dashboards, folders, alert
	// rules, and variables must include folders:view/edit/admin so onlyStoreActionSets
	// grants still authorize.
	ActionSets(verb string) []string
	// scope returns the scope for the given resource name.
	Scope(name string) string
	// prefix returns the scope prefix for the translation.
	Prefix() string
	// AllActions returns all the actions for the translation.
	AllActions() []string
	// HasFolderSupport returns true if the translation supports folders.
	HasFolderSupport() bool
	// SkipScope returns true if the translation does not require a scope for the given verb.
	SkipScope(verb string) bool
	// Resource returns the K8s resource name for this mapping.
	Resource() string
	SkipWildcard() bool
}

type translation struct {
	resource         string
	attribute        string
	verbMapping      map[string]string
	actionSetMapping map[string][]string
	folderSupport    bool
	// actions to skip scope on, e.g., create actions
	skipScopeOnVerb map[string]bool
	// use this option if you need to limit access to users that can access all resources
	useWildcardScope bool
	skipWildcard     bool
}

func (t translation) Action(verb string) (string, bool) {
	action, ok := t.verbMapping[verb]
	return action, ok
}

func (t translation) ActionSets(verb string) []string {
	actionSets := t.actionSetMapping[verb]
	return actionSets
}

func (t translation) Scope(name string) string {
	if t.useWildcardScope {
		return "*"
	}
	return t.resource + ":" + t.attribute + ":" + name
}

func (t translation) Prefix() string {
	return t.resource + ":" + t.attribute + ":"
}

func (t translation) AllActions() []string {
	actions := make([]string, 0, len(t.verbMapping))
	actionsMap := make(map[string]bool)
	for _, action := range t.verbMapping {
		if actionsMap[action] {
			continue
		}
		actionsMap[action] = true
		actions = append(actions, action)
	}
	return actions
}

func (t translation) HasFolderSupport() bool {
	return t.folderSupport
}

func (t translation) SkipScope(verb string) bool {
	if t.skipScopeOnVerb != nil {
		return t.skipScopeOnVerb[verb]
	}
	return false
}

func (t translation) Resource() string {
	return t.resource
}

func (t translation) SkipWildcard() bool {
	return t.skipWildcard
}

// MapperRegistry is a registry of mappers that maps a group and resource to a translation.
type MapperRegistry interface {
	// Get returns the permission mapper for the given group and resource.
	// If no translation is found, it returns false.
	Get(group, resource, subresource string) (Mapping, bool)
	// GetAll returns all the translations for the given group
	GetAll(group string) []Mapping
	// ResourceMappings returns registered translations with their API resource names.
	// Request aliases are resolved by Get, not included in this enumeration.
	ResourceMappings(group string) []ResourceMapping
	// GetGroups returns all registered group names
	GetGroups() []string
}

// ResourceMapping pairs a registered API resource name with its translation.
type ResourceMapping struct {
	APIResource string
	Mapping     Mapping
}

type mapper map[string]map[string]translation

func newResourceTranslation(resource string, attribute string, folderSupport bool, skipScopeOnVerb map[string]bool) translation {
	defaultMapping := func(r string) map[string]string {
		return map[string]string{
			utils.VerbGet:              fmt.Sprintf("%s:read", r),
			utils.VerbList:             fmt.Sprintf("%s:read", r),
			utils.VerbWatch:            fmt.Sprintf("%s:read", r),
			utils.VerbCreate:           fmt.Sprintf("%s:create", r),
			utils.VerbUpdate:           fmt.Sprintf("%s:write", r),
			utils.VerbPatch:            fmt.Sprintf("%s:write", r),
			utils.VerbDelete:           fmt.Sprintf("%s:delete", r),
			utils.VerbDeleteCollection: fmt.Sprintf("%s:delete", r),
			utils.VerbGetPermissions:   fmt.Sprintf("%s.permissions:read", r),
			utils.VerbSetPermissions:   fmt.Sprintf("%s.permissions:write", r),
		}
	}

	return translation{
		resource:        resource,
		attribute:       attribute,
		verbMapping:     defaultMapping(resource),
		folderSupport:   folderSupport,
		skipScopeOnVerb: skipScopeOnVerb,
	}
}

func newSecureValueTranslation() translation {
	t := newResourceTranslation("secret.securevalues", "uid", false, nil)
	t.actionSetMapping = map[string][]string{
		utils.VerbGet:              {"secret.securevalues:view", "secret.securevalues:edit", "secret.securevalues:admin"},
		utils.VerbList:             {"secret.securevalues:view", "secret.securevalues:edit", "secret.securevalues:admin"},
		utils.VerbWatch:            {"secret.securevalues:view", "secret.securevalues:edit", "secret.securevalues:admin"},
		utils.VerbUpdate:           {"secret.securevalues:edit", "secret.securevalues:admin"},
		utils.VerbPatch:            {"secret.securevalues:edit", "secret.securevalues:admin"},
		utils.VerbDelete:           {"secret.securevalues:edit", "secret.securevalues:admin"},
		utils.VerbDeleteCollection: {"secret.securevalues:edit", "secret.securevalues:admin"},
		utils.VerbGetPermissions:   {"secret.securevalues:admin"},
		utils.VerbSetPermissions:   {"secret.securevalues:admin"},
	}
	return t
}

// newDashboardTranslation creates a translation for dashboards and also maps the actions to action sets
func newDashboardTranslation() translation {
	dashTranslation := newResourceTranslation("dashboards", "uid", true, nil)

	actionSetMapping := make(map[string][]string)
	for verb, rbacAction := range dashTranslation.verbMapping {
		var dashActionSets []string

		// Dashboard creation is only part of folder action sets, so we handle it separately
		if rbacAction == "dashboards:create" {
			dashActionSets = append(dashActionSets, "folders:edit")
			dashActionSets = append(dashActionSets, "folders:admin")
		}

		if slices.Contains(ossaccesscontrol.DashboardViewActions, rbacAction) {
			dashActionSets = append(dashActionSets, "dashboards:view")
			dashActionSets = append(dashActionSets, "folders:view")
		}
		if slices.Contains(ossaccesscontrol.DashboardEditActions, rbacAction) {
			dashActionSets = append(dashActionSets, "dashboards:edit")
			dashActionSets = append(dashActionSets, "folders:edit")
		}
		if slices.Contains(ossaccesscontrol.DashboardAdminActions, rbacAction) {
			dashActionSets = append(dashActionSets, "dashboards:admin")
			dashActionSets = append(dashActionSets, "folders:admin")
		}
		actionSetMapping[verb] = dashActionSets
	}

	dashTranslation.actionSetMapping = actionSetMapping
	return dashTranslation
}

// Snapshot permissions are unscoped in Grafana RBAC; storage checks must use
// those actions rather than falling back to K8s-native resource permissions.
func newSnapshotTranslation() translation {
	return translation{
		resource: "snapshots",
		verbMapping: map[string]string{
			utils.VerbGet:    "snapshots:read",
			utils.VerbList:   "snapshots:read",
			utils.VerbWatch:  "snapshots:read",
			utils.VerbCreate: "snapshots:create",
			utils.VerbDelete: "snapshots:delete",
		},
		skipScopeOnVerb: map[string]bool{
			utils.VerbGet:    true,
			utils.VerbList:   true,
			utils.VerbWatch:  true,
			utils.VerbCreate: true,
			utils.VerbDelete: true,
		},
	}
}

// newNotebookTranslation creates a translation for notebooks. Notebooks have their own
// notebooks:* actions and a notebooks:uid: scope, but are folder-scoped like dashboards, so
// their verbs map onto the folder action sets (folders:view/edit/admin) and folder grants
// cover them. The notebooks:view/edit/admin object action sets (for per-notebook sharing) are
// added later together with the notebook resource-permission service.
func newNotebookTranslation() translation {
	nbTranslation := newResourceTranslation("notebooks", "uid", true, nil)

	actionSetMapping := make(map[string][]string)
	for verb, rbacAction := range nbTranslation.verbMapping {
		var actionSets []string

		// Notebook creation is only part of the folder action sets, so handle it separately.
		if rbacAction == "notebooks:create" {
			actionSets = append(actionSets, "folders:edit")
			actionSets = append(actionSets, "folders:admin")
		}
		// The permission verbs come from the default translation. set_permissions is never a granted
		// notebook action (no per-notebook permissions management) — it's mapped to folders:admin only
		// so the trash folder-admin check (TrashAuthorizer.FolderAdmin) resolves. get_permissions
		// falls through with no action set (nothing reads a notebook's permission list), so it's denied.
		if rbacAction == "notebooks.permissions:write" {
			actionSets = append(actionSets, "folders:admin")
		}

		if slices.Contains(ossaccesscontrol.NotebookViewActions, rbacAction) {
			actionSets = append(actionSets, "folders:view")
		}
		if slices.Contains(ossaccesscontrol.NotebookEditActions, rbacAction) {
			actionSets = append(actionSets, "folders:edit")
		}
		if slices.Contains(ossaccesscontrol.NotebookAdminActions, rbacAction) {
			actionSets = append(actionSets, "folders:admin")
		}
		actionSetMapping[verb] = actionSets
	}

	nbTranslation.actionSetMapping = actionSetMapping
	return nbTranslation
}

// newFolderTranslation creates a translation for folders and also maps the actions to action sets
func newFolderTranslation() translation {
	folderTranslation := newResourceTranslation("folders", "uid", true, nil)

	actionSetMapping := make(map[string][]string)
	for verb, rbacAction := range folderTranslation.verbMapping {
		var actionSets []string
		// Folder creation has not been added to the FolderEditActions and FolderAdminActions slices (https://github.com/grafana/identity-access-team/issues/794)
		// so we handle it as a special case for now
		if rbacAction == "folders:create" {
			actionSets = append(actionSets, "folders:edit")
			actionSets = append(actionSets, "folders:admin")
		}
		if slices.Contains(ossaccesscontrol.FolderViewActions, rbacAction) {
			actionSets = append(actionSets, "folders:view")
		}
		if slices.Contains(ossaccesscontrol.FolderEditActions, rbacAction) {
			actionSets = append(actionSets, "folders:edit")
		}
		if slices.Contains(ossaccesscontrol.FolderAdminActions, rbacAction) {
			actionSets = append(actionSets, "folders:admin")
		}
		actionSetMapping[verb] = actionSets
	}
	folderTranslation.actionSetMapping = actionSetMapping
	return folderTranslation
}

func newDatasourceQueryTranslation() translation {
	dsTranslation := newResourceTranslation("datasources", "uid", false, map[string]bool{utils.VerbCreate: true})

	dsTranslation.actionSetMapping = map[string][]string{
		// utils.VerbWatch: {"datasources:query"},
		utils.VerbGet:              {"datasources:query", "datasources:admin", "datasources:edit"},
		utils.VerbList:             {"datasources:query", "datasources:admin", "datasources:edit"},
		utils.VerbUpdate:           {"datasources:edit", "datasources:admin"},
		utils.VerbPatch:            {"datasources:edit", "datasources:admin"},
		utils.VerbDelete:           {"datasources:edit", "datasources:admin"},
		utils.VerbDeleteCollection: {"datasources:edit", "datasources:admin"},
		utils.VerbGetPermissions:   {"datasources:admin"},
		utils.VerbSetPermissions:   {"datasources:admin"},
	}
	return dsTranslation
}

// newAppSettingsTranslation matches the legacy plugin settings permissions, scoped by plugin ID
func newAppSettingsTranslation() translation {
	return translation{
		resource:  "plugins",
		attribute: "id",
		verbMapping: map[string]string{
			utils.VerbGet:              "plugins.app:access",
			utils.VerbList:             "plugins.app:access",
			utils.VerbWatch:            "plugins.app:access",
			utils.VerbCreate:           "plugins:write",
			utils.VerbUpdate:           "plugins:write",
			utils.VerbPatch:            "plugins:write",
			utils.VerbDelete:           "plugins:write",
			utils.VerbDeleteCollection: "plugins:write",
		},
	}
}

// newServiceAccountTranslation creates a translation for service accounts and maps actions to action sets.
// Service accounts only have Edit and Admin permission levels — there is no View level.
func newServiceAccountTranslation() translation {
	saTranslation := newResourceTranslation("serviceaccounts", "uid", false, map[string]bool{utils.VerbCreate: true})

	actionSetMapping := make(map[string][]string)
	for verb, rbacAction := range saTranslation.verbMapping {
		var (
			actionSets    []string
			containsEdit  = slices.Contains(ossaccesscontrol.ServiceAccountEditActions, rbacAction)
			containsAdmin = slices.Contains(ossaccesscontrol.ServiceAccountAdminActions, rbacAction)
		)
		if containsEdit {
			actionSets = append(actionSets, "serviceaccounts:edit")
			actionSets = append(actionSets, "serviceaccounts:admin")
		} else if containsAdmin {
			actionSets = append(actionSets, "serviceaccounts:admin")
		}
		actionSetMapping[verb] = actionSets
	}

	saTranslation.actionSetMapping = actionSetMapping
	return saTranslation
}

// newRoutingTreeTranslation maps the notifications.alerting.grafana.app
// routingtrees resource to the granular, per-resource managed route actions
// (notifications.alerting.grafana.app/routingtrees:get, ...:uid:<name>) and to
// the view/edit/admin action sets registered by RoutePermissionsService.
func newRoutingTreeTranslation() translation {
	verbMapping := map[string]string{
		utils.VerbGet:              accesscontrol.ActionAlertingManagedRoutesRead,
		utils.VerbList:             accesscontrol.ActionAlertingManagedRoutesRead,
		utils.VerbWatch:            accesscontrol.ActionAlertingManagedRoutesRead,
		utils.VerbCreate:           accesscontrol.ActionAlertingManagedRoutesCreate,
		utils.VerbUpdate:           accesscontrol.ActionAlertingManagedRoutesWrite,
		utils.VerbPatch:            accesscontrol.ActionAlertingManagedRoutesWrite,
		utils.VerbDelete:           accesscontrol.ActionAlertingManagedRoutesDelete,
		utils.VerbDeleteCollection: accesscontrol.ActionAlertingManagedRoutesDelete,
		utils.VerbGetPermissions:   accesscontrol.ActionAlertingRoutesPermissionsWrite,
		utils.VerbSetPermissions:   accesscontrol.ActionAlertingRoutesPermissionsRead,
	}

	const (
		viewSet  = "notifications.alerting.grafana.app/routingtrees:view"
		editSet  = "notifications.alerting.grafana.app/routingtrees:edit"
		adminSet = "notifications.alerting.grafana.app/routingtrees:admin"
	)

	actionSetMapping := make(map[string][]string)
	for verb, action := range verbMapping {
		switch {
		case slices.Contains(ossaccesscontrol.RoutesViewActions, action):
			actionSetMapping[verb] = []string{viewSet, editSet, adminSet}
		case slices.Contains(ossaccesscontrol.RoutesEditActions, action):
			actionSetMapping[verb] = []string{editSet, adminSet}
		case slices.Contains(ossaccesscontrol.RoutesAdminActions, action):
			actionSetMapping[verb] = []string{adminSet}
		}
	}

	return translation{
		resource:         accesscontrol.AlertingRoutesKind,
		attribute:        "uid",
		verbMapping:      verbMapping,
		actionSetMapping: actionSetMapping,
		folderSupport:    false,
		skipScopeOnVerb:  map[string]bool{utils.VerbCreate: true},
	}
}

// newAlertmanagerImportsTranslation maps the notifications.alerting.grafana.app
// alertmanagerimports resource to its granular, per-resource actions. There is
// no resource permissions service for this resource, so it has no action sets.
func newAlertmanagerImportsTranslation() translation {
	return translation{
		resource:  accesscontrol.AlertingAlertmanagerImportsKind,
		attribute: "uid",
		verbMapping: map[string]string{
			utils.VerbGet:              accesscontrol.ActionAlertingAlertmanagerImportsRead,
			utils.VerbList:             accesscontrol.ActionAlertingAlertmanagerImportsRead,
			utils.VerbWatch:            accesscontrol.ActionAlertingAlertmanagerImportsRead,
			utils.VerbCreate:           accesscontrol.ActionAlertingAlertmanagerImportsCreate,
			utils.VerbUpdate:           accesscontrol.ActionAlertingAlertmanagerImportsWrite,
			utils.VerbPatch:            accesscontrol.ActionAlertingAlertmanagerImportsWrite,
			utils.VerbDelete:           accesscontrol.ActionAlertingAlertmanagerImportsDelete,
			utils.VerbDeleteCollection: accesscontrol.ActionAlertingAlertmanagerImportsDelete,
		},
		folderSupport:   false,
		skipScopeOnVerb: map[string]bool{utils.VerbCreate: true},
	}
}

// newAlertingConfigTranslation maps an alerting app's per-org Config singleton
// (and its /status subresource) to its read/update actions, mirroring the
// app's own authorizer. Delete is deliberately unmapped because the singleton
// can never be deleted; the app authorizer additionally restricts create to
// the service identity, which a verb mapping cannot express.
func newAlertingConfigTranslation(scopeRoot, readAction, updateAction string) translation {
	return translation{
		resource:  scopeRoot,
		attribute: "uid",
		verbMapping: map[string]string{
			utils.VerbGet:    readAction,
			utils.VerbList:   readAction,
			utils.VerbWatch:  readAction,
			utils.VerbCreate: updateAction,
			utils.VerbUpdate: updateAction,
			utils.VerbPatch:  updateAction,
		},
		folderSupport: false,
	}
}

// newAlertRuleTranslation maps the rule resources in rules.alerting.grafana.app
// (alertrules, recordingrules, rulesequences) to the alert.rules:* actions.
//
// Alert-rule permissions are always folder-scoped: they are granted on the folder
// scope (folders:uid:<uid>), never on a per-rule scope. Authorization therefore
// flows entirely through folder inheritance (folderSupport: true), which the check
// path evaluates against the object's parent folder using a hardcoded folders:uid:
// prefix — independent of this translation's resource.
//
// The resource is deliberately "alert.rules" (not "folders"). The direct-scope
// check builds Scope(name) from the request's object name (the rule UID); with a
// "folders" resource that would produce folders:uid:<ruleUID>, which could collide
// with a real folder grant when a rule UID happens to equal a folder UID and grant
// unintended access. Using "alert.rules" yields alert.rules:uid:<ruleUID>, a scope
// no grant ever has, so the direct-scope check is a guaranteed no-op and only the
// folder-inheritance path decides access.
//
// The alert.rules:* actions are also part of the folder view/edit/admin action
// sets, so users granted via managed folder roles are matched too.
func newAlertRuleTranslation() translation {
	t := translation{
		// See doc comment: "alert.rules" makes the per-object direct-scope check a
		// no-op; folder inheritance (below) does the real authorization.
		resource:  "alert.rules",
		attribute: "uid",
		verbMapping: map[string]string{
			utils.VerbGet:              accesscontrol.ActionAlertingRuleRead,
			utils.VerbList:             accesscontrol.ActionAlertingRuleRead,
			utils.VerbWatch:            accesscontrol.ActionAlertingRuleRead,
			utils.VerbCreate:           accesscontrol.ActionAlertingRuleCreate,
			utils.VerbUpdate:           accesscontrol.ActionAlertingRuleUpdate,
			utils.VerbPatch:            accesscontrol.ActionAlertingRuleUpdate,
			utils.VerbDelete:           accesscontrol.ActionAlertingRuleDelete,
			utils.VerbDeleteCollection: accesscontrol.ActionAlertingRuleDelete,
		},
		folderSupport: true,
	}

	actionSetMapping := make(map[string][]string)
	for verb, rbacAction := range t.verbMapping {
		var actionSets []string
		if slices.Contains(ossaccesscontrol.FolderViewActions, rbacAction) {
			actionSets = append(actionSets, "folders:view")
		}
		if slices.Contains(ossaccesscontrol.FolderEditActions, rbacAction) {
			actionSets = append(actionSets, "folders:edit")
		}
		if slices.Contains(ossaccesscontrol.FolderAdminActions, rbacAction) {
			actionSets = append(actionSets, "folders:admin")
		}
		actionSetMapping[verb] = actionSets
	}
	t.actionSetMapping = actionSetMapping
	return t
}

// newSilenceTranslation maps silences to the alert.silences:* actions.
//
// Silences have no App Platform kind of their own — they are still served by the
// legacy Alertmanager API — but their permissions are folder-scoped exactly like
// alert rules, so folder-scoped capability questions ("can this user create a
// silence in folder F?") need a translation to resolve. The resource is
// "alert.silences" for the same reason newAlertRuleTranslation uses
// "alert.rules": the direct-scope check builds Scope(name) from the request's
// object name, and alert.silences:uid:<name> is a scope no grant ever has, so
// that check is a guaranteed no-op and folder inheritance decides access.
//
// There is no alert.silences:delete action; expiring a silence is a write.
func newSilenceTranslation() translation {
	t := translation{
		resource:  "alert.silences",
		attribute: "uid",
		verbMapping: map[string]string{
			utils.VerbGet:              accesscontrol.ActionAlertingSilencesRead,
			utils.VerbList:             accesscontrol.ActionAlertingSilencesRead,
			utils.VerbWatch:            accesscontrol.ActionAlertingSilencesRead,
			utils.VerbCreate:           accesscontrol.ActionAlertingSilencesCreate,
			utils.VerbUpdate:           accesscontrol.ActionAlertingSilencesWrite,
			utils.VerbPatch:            accesscontrol.ActionAlertingSilencesWrite,
			utils.VerbDelete:           accesscontrol.ActionAlertingSilencesWrite,
			utils.VerbDeleteCollection: accesscontrol.ActionAlertingSilencesWrite,
		},
		folderSupport: true,
	}

	return withFolderActionSets(t)
}

// newVariableTranslation maps dashboard.grafana.app/variables to variables:*
// and to the folder view/edit/admin action sets. Managed folder roles only
// persist those action-set tokens when onlyStoreActionSets is on, so without
// this mapping an Editor with folder Edit cannot create/update/delete
// folder-scoped variables even though FolderEditActions includes variables:*.
func newVariableTranslation() translation {
	return withFolderActionSets(newResourceTranslation("variables", "uid", true, nil))
}

// newLibraryPanelTranslation maps dashboard.grafana.app/librarypanels to
// library.panels:* and to the folder view/edit/admin action sets. Library panels
// have no action sets of their own — they are only granted through folder
// permissions — so without this mapping a user holding folder Edit via a managed
// role cannot be seen to create/update/delete library panels in that folder.
func newLibraryPanelTranslation() translation {
	return withFolderActionSets(newResourceTranslation("library.panels", "uid", true, nil))
}

// withFolderActionSets attaches the folder view/edit/admin action sets to every
// verb whose action belongs to the corresponding folder bundle. Use it for
// resources that are granted purely through folder permissions.
func withFolderActionSets(t translation) translation {
	actionSetMapping := make(map[string][]string)
	for verb, rbacAction := range t.verbMapping {
		var actionSets []string
		if slices.Contains(ossaccesscontrol.FolderViewActions, rbacAction) {
			actionSets = append(actionSets, "folders:view")
		}
		if slices.Contains(ossaccesscontrol.FolderEditActions, rbacAction) {
			actionSets = append(actionSets, "folders:edit")
		}
		if slices.Contains(ossaccesscontrol.FolderAdminActions, rbacAction) {
			actionSets = append(actionSets, "folders:admin")
		}
		actionSetMapping[verb] = actionSets
	}
	t.actionSetMapping = actionSetMapping
	return t
}

// newSettingsTranslation maps setting.grafana.app/settings to the legacy
// settings:read / settings:write actions. The K8s object name is the section,
// so it lands in the conventional "uid" (object-name) attribute and the scope
// is settings:uid:<section>. Settings are authorized per section; key-level
// granularity is intentionally dropped.
func newSettingsTranslation() translation {
	return translation{
		resource:  "settings",
		attribute: "uid",
		verbMapping: map[string]string{
			utils.VerbGet:              accesscontrol.ActionSettingsRead,
			utils.VerbList:             accesscontrol.ActionSettingsRead,
			utils.VerbWatch:            accesscontrol.ActionSettingsRead,
			utils.VerbCreate:           accesscontrol.ActionSettingsWrite,
			utils.VerbUpdate:           accesscontrol.ActionSettingsWrite,
			utils.VerbPatch:            accesscontrol.ActionSettingsWrite,
			utils.VerbDelete:           accesscontrol.ActionSettingsWrite,
			utils.VerbDeleteCollection: accesscontrol.ActionSettingsWrite,
		},
		folderSupport: false,
	}
}

// newBannersTranslation maps banners.grafana.app/announcement-banners to the
// enterprise banners:write action, which is granted without a scope: banners
// apply to the whole namespace.
//
// Reads map to banners:write too. Storage authorizes a read as the caller only
// for writers: an update or delete reads the current object as the caller
// first. Everyone else reads banners through the router, which serves the
// kind's reads as the service (pluginroute hardcodedNamespaceReadable), so no
// read action is needed and none is open to every identity.
func newBannersTranslation() translation {
	verbs := []string{
		utils.VerbGet, utils.VerbList, utils.VerbWatch,
		utils.VerbCreate, utils.VerbUpdate, utils.VerbPatch, utils.VerbDelete, utils.VerbDeleteCollection,
	}
	t := translation{
		resource:        "banners",
		attribute:       "uid",
		verbMapping:     map[string]string{},
		skipScopeOnVerb: map[string]bool{},
		folderSupport:   false,
	}
	for _, verb := range verbs {
		t.verbMapping[verb] = "banners:write"
		t.skipScopeOnVerb[verb] = true
	}
	return t
}

// newUnscopedTranslation maps a resource whose API authorizer checks
// unscoped read, write and delete actions, with create mapping to write.
// Every verb skips scope, as the resource's roles grant the actions unscoped.
func newUnscopedTranslation(resource, readAction, writeAction, deleteAction string) translation {
	t := translation{
		resource:  resource,
		attribute: "uid",
		verbMapping: map[string]string{
			utils.VerbGet:              readAction,
			utils.VerbList:             readAction,
			utils.VerbWatch:            readAction,
			utils.VerbCreate:           writeAction,
			utils.VerbUpdate:           writeAction,
			utils.VerbPatch:            writeAction,
			utils.VerbDelete:           deleteAction,
			utils.VerbDeleteCollection: deleteAction,
		},
		skipScopeOnVerb: map[string]bool{},
		folderSupport:   false,
	}
	for verb := range t.verbMapping {
		t.skipScopeOnVerb[verb] = true
	}
	return t
}

// newInhibitionRuleTranslation maps notifications.alerting.grafana.app
// inhibitionrules to the alert.notifications.inhibition-rules:* actions, which
// are scoped by rule UID. Create is checked without a scope, as the rule has
// no UID yet.
func newInhibitionRuleTranslation() translation {
	return translation{
		resource:  "inhibition-rules",
		attribute: "uid",
		verbMapping: map[string]string{
			utils.VerbGet:              accesscontrol.ActionAlertingNotificationsInhibitionRulesRead,
			utils.VerbList:             accesscontrol.ActionAlertingNotificationsInhibitionRulesRead,
			utils.VerbWatch:            accesscontrol.ActionAlertingNotificationsInhibitionRulesRead,
			utils.VerbCreate:           accesscontrol.ActionAlertingNotificationsInhibitionRulesWrite,
			utils.VerbUpdate:           accesscontrol.ActionAlertingNotificationsInhibitionRulesWrite,
			utils.VerbPatch:            accesscontrol.ActionAlertingNotificationsInhibitionRulesWrite,
			utils.VerbDelete:           accesscontrol.ActionAlertingNotificationsInhibitionRulesDelete,
			utils.VerbDeleteCollection: accesscontrol.ActionAlertingNotificationsInhibitionRulesDelete,
		},
		folderSupport:   false,
		skipScopeOnVerb: map[string]bool{utils.VerbCreate: true},
	}
}

func NewMapperRegistry() MapperRegistry {
	skipScopeOnAllVerbs := map[string]bool{
		utils.VerbCreate:           true,
		utils.VerbGet:              true,
		utils.VerbUpdate:           true,
		utils.VerbPatch:            true,
		utils.VerbDelete:           true,
		utils.VerbDeleteCollection: true,
		utils.VerbList:             true,
		utils.VerbWatch:            true,
		utils.VerbGetPermissions:   true,
		utils.VerbSetPermissions:   true,
	}

	mapper := mapper(map[string]map[string]translation{
		"notifications.alerting.grafana.app": {
			"routingtrees":        newRoutingTreeTranslation(),
			"alertmanagerimports": newAlertmanagerImportsTranslation(),
			// No silence kind is served here yet; the translation exists so folder-scoped
			// silence capability checks resolve. See newSilenceTranslation.
			"silences":        newSilenceTranslation(),
			"inhibitionrules": newInhibitionRuleTranslation(),
			"templategroups": newUnscopedTranslation(
				"alert.notifications.templates",
				accesscontrol.ActionAlertingNotificationsTemplatesRead,
				accesscontrol.ActionAlertingNotificationsTemplatesWrite,
				accesscontrol.ActionAlertingNotificationsTemplatesDelete,
			),
			"timeintervals": newUnscopedTranslation(
				"alert.notifications.time-intervals",
				accesscontrol.ActionAlertingNotificationsTimeIntervalsRead,
				accesscontrol.ActionAlertingNotificationsTimeIntervalsWrite,
				accesscontrol.ActionAlertingNotificationsTimeIntervalsDelete,
			),
			"configs": newAlertingConfigTranslation(
				accesscontrol.AlertingConfigResource,
				accesscontrol.ActionAlertingConfigRead,
				accesscontrol.ActionAlertingConfigUpdate,
			),
			"configs/status": newAlertingConfigTranslation(
				accesscontrol.AlertingConfigResource,
				accesscontrol.ActionAlertingConfigRead,
				accesscontrol.ActionAlertingConfigStatusUpdate,
			),
		},
		"rules.alerting.grafana.app": {
			// All rule resources share the folder-scoped alert.rules:* actions.
			"alertrules":     newAlertRuleTranslation(),
			"recordingrules": newAlertRuleTranslation(),
			"rulesequences":  newAlertRuleTranslation(),
			"configs": newAlertingConfigTranslation(
				accesscontrol.AlertingRulesConfigScopeRoot,
				accesscontrol.ActionAlertingRulesConfigRead,
				accesscontrol.ActionAlertingRulesConfigUpdate,
			),
			"configs/status": newAlertingConfigTranslation(
				accesscontrol.AlertingRulesConfigScopeRoot,
				accesscontrol.ActionAlertingRulesConfigRead,
				accesscontrol.ActionAlertingRulesConfigStatusUpdate,
			),
		},
		// Assistant-pushed alert-rule embeddings, authorized like the native rule kinds above.
		"assistant.alertrules.ext.grafana.app": {
			"alertrules": newAlertRuleTranslation(),
		},
		"reporting.grafana.app": {
			"reports": translation{
				resource:  "reports",
				attribute: "uid",
				verbMapping: map[string]string{
					utils.VerbGet:    "reports:read",
					utils.VerbList:   "reports:read",
					utils.VerbWatch:  "reports:read",
					utils.VerbCreate: "reports:create",
					utils.VerbUpdate: "reports:write",
					utils.VerbPatch:  "reports:write",
					utils.VerbDelete: "reports:delete",
				},
				skipScopeOnVerb: map[string]bool{utils.VerbCreate: true},
			},
			"reportsettings": newUnscopedTranslation("reportsettings", "reports.settings:read", "reports.settings:write", "reports.settings:write"),
		},
		"dashboard.grafana.app": {
			"dashboards":    newDashboardTranslation(),
			"snapshots":     newSnapshotTranslation(),
			"notebooks":     newNotebookTranslation(),
			"librarypanels": newLibraryPanelTranslation(),
			"variables":     newVariableTranslation(),
			// Annotations subresource for dashboards
			// Uses dashboard scope (dashboards:uid:...) but annotation actions
			"dashboards/annotations": translation{
				resource:  "dashboards",
				attribute: "uid",
				verbMapping: map[string]string{
					utils.VerbGet:              "annotations:read",
					utils.VerbList:             "annotations:read",
					utils.VerbWatch:            "annotations:read",
					utils.VerbCreate:           "annotations:create",
					utils.VerbUpdate:           "annotations:write",
					utils.VerbPatch:            "annotations:write",
					utils.VerbDelete:           "annotations:delete",
					utils.VerbDeleteCollection: "annotations:delete",
				},
				// Mirror dashboard action sets so managed roles like "dashboards:view" also grant annotations:read.
				actionSetMapping: map[string][]string{
					utils.VerbGet:              {"dashboards:view", "folders:view", "dashboards:edit", "folders:edit", "dashboards:admin", "folders:admin"},
					utils.VerbList:             {"dashboards:view", "folders:view", "dashboards:edit", "folders:edit", "dashboards:admin", "folders:admin"},
					utils.VerbWatch:            {"dashboards:view", "folders:view", "dashboards:edit", "folders:edit", "dashboards:admin", "folders:admin"},
					utils.VerbCreate:           {"dashboards:edit", "folders:edit", "dashboards:admin", "folders:admin"},
					utils.VerbUpdate:           {"dashboards:edit", "folders:edit", "dashboards:admin", "folders:admin"},
					utils.VerbPatch:            {"dashboards:edit", "folders:edit", "dashboards:admin", "folders:admin"},
					utils.VerbDelete:           {"dashboards:edit", "folders:edit", "dashboards:admin", "folders:admin"},
					utils.VerbDeleteCollection: {"dashboards:edit", "folders:edit", "dashboards:admin", "folders:admin"},
				},
				folderSupport: true,
			},
			"notebooks/comments": translation{
				resource:  "notebooks",
				attribute: "uid",
				verbMapping: map[string]string{
					utils.VerbGet:              "notebooks.comments:read",
					utils.VerbList:             "notebooks.comments:read",
					utils.VerbWatch:            "notebooks.comments:read",
					utils.VerbCreate:           "notebooks.comments:write",
					utils.VerbUpdate:           "notebooks.comments:write",
					utils.VerbPatch:            "notebooks.comments:write",
					utils.VerbDelete:           "notebooks.comments:write",
					utils.VerbDeleteCollection: "notebooks.comments:write",
				},
				folderSupport: true,
			},
		},
		"folder.grafana.app": {
			"folders": newFolderTranslation(),
		},
		"playlist.grafana.app": {
			// Playlists only define two actions (playlists:read / playlists:write) and are
			// neither folder-scoped nor scope-checked by their own authorizer, so writes map
			// to playlists:write and every verb skips scope. This lets the provisioning export
			// preflight (run under the requesting user) authorize playlists like other kinds.
			"playlists": translation{
				resource:  "playlists",
				attribute: "uid",
				verbMapping: map[string]string{
					utils.VerbGet:              "playlists:read",
					utils.VerbList:             "playlists:read",
					utils.VerbWatch:            "playlists:read",
					utils.VerbCreate:           "playlists:write",
					utils.VerbUpdate:           "playlists:write",
					utils.VerbPatch:            "playlists:write",
					utils.VerbDelete:           "playlists:write",
					utils.VerbDeleteCollection: "playlists:write",
				},
				folderSupport:   false,
				skipScopeOnVerb: skipScopeOnAllVerbs,
			},
		},
		"dashboardtemplates.grafana.app": {
			// Its API authorizer checks the unscoped dashboardtemplates:read/write actions from
			// its fixed roles, so every write verb maps to write and no verb is scoped.
			"dashboardtemplates": translation{
				resource:  "dashboardtemplates",
				attribute: "uid",
				verbMapping: map[string]string{
					utils.VerbGet:              "dashboardtemplates:read",
					utils.VerbList:             "dashboardtemplates:read",
					utils.VerbWatch:            "dashboardtemplates:read",
					utils.VerbCreate:           "dashboardtemplates:write",
					utils.VerbUpdate:           "dashboardtemplates:write",
					utils.VerbPatch:            "dashboardtemplates:write",
					utils.VerbDelete:           "dashboardtemplates:write",
					utils.VerbDeleteCollection: "dashboardtemplates:write",
				},
				folderSupport:   false,
				skipScopeOnVerb: skipScopeOnAllVerbs,
			},
		},
		"iam.grafana.app": {
			// Users is a special case. We translate user permissions from id to uid based.
			"users": translation{
				resource:  "users",
				attribute: "uid",
				verbMapping: map[string]string{
					utils.VerbCreate:           "users:create",
					utils.VerbGet:              "org.users:read",
					utils.VerbUpdate:           "org.users:write",
					utils.VerbPatch:            "org.users:write",
					utils.VerbDelete:           "org.users:remove",
					utils.VerbDeleteCollection: "users:delete",
					utils.VerbList:             "org.users:read",
					utils.VerbWatch:            "org.users:read",
					utils.VerbGetPermissions:   "users.permissions:read",
					utils.VerbSetPermissions:   "users.permissions:write",
				},
				folderSupport:   false,
				skipScopeOnVerb: map[string]bool{utils.VerbCreate: true},
			},
			"serviceaccounts": newServiceAccountTranslation(),
			// Teams is a special case. We translate user permissions from id to uid based.
			"teams": newResourceTranslation("teams", "uid", false, map[string]bool{utils.VerbCreate: true}),
			"globalroles": translation{
				resource:  "roles",
				attribute: "uid",
				verbMapping: map[string]string{
					utils.VerbGet:   "roles:read",
					utils.VerbList:  "roles:read",
					utils.VerbWatch: "roles:read",
				},
				folderSupport:    false,
				useWildcardScope: true,
			},
			"roles": translation{
				resource:  "roles",
				attribute: "uid",
				verbMapping: map[string]string{
					utils.VerbCreate:           "roles:write",
					utils.VerbGet:              "roles:read",
					utils.VerbUpdate:           "roles:write",
					utils.VerbPatch:            "roles:write",
					utils.VerbDelete:           "roles:delete",
					utils.VerbDeleteCollection: "roles:delete",
					utils.VerbList:             "roles:read",
					utils.VerbWatch:            "roles:read",
				},
				folderSupport: false,
				// No need to skip scope on create for roles because we translate `permissions:type:delegate` to `roles:*``
				skipScopeOnVerb: nil,
			},
			"rolebindings": translation{
				resource: "rolebindings",
				// rolebidings should only be modifiable by admins with a wildcard access
				useWildcardScope: true,
				verbMapping: map[string]string{
					utils.VerbCreate:           "users.roles:add",
					utils.VerbGet:              "users.roles:read",
					utils.VerbUpdate:           "users.roles:add",
					utils.VerbPatch:            "users.roles:add",
					utils.VerbDelete:           "users.roles:remove",
					utils.VerbDeleteCollection: "users.roles:remove",
					utils.VerbList:             "users.roles:read",
					utils.VerbWatch:            "users.roles:read",
				},
				folderSupport: false,
			},
		},
		"provisioning.grafana.app": {
			"repositories": newResourceTranslation("provisioning.repositories", "uid", false, skipScopeOnAllVerbs),
			"connections":  newResourceTranslation("provisioning.connections", "uid", false, skipScopeOnAllVerbs),
			"jobs":         newResourceTranslation("provisioning.jobs", "uid", false, skipScopeOnAllVerbs),
			"historicjobs": newResourceTranslation("provisioning.historicjobs", "uid", false, skipScopeOnAllVerbs),
			"settings":     newResourceTranslation("provisioning.settings", "", false, skipScopeOnAllVerbs),
			"stats":        newResourceTranslation("provisioning.stats", "", false, skipScopeOnAllVerbs),
		},
		"secret.grafana.app": {
			"securevalues": newSecureValueTranslation(),
			"keepers":      newResourceTranslation("secret.keepers", "uid", false, nil),
		},
		"datasource.grafana.app": {
			// Unified storage keeps every datasource type under this group
			"datasources": newDatasourceQueryTranslation(),
			"datasources/query": translation{
				resource:  "datasources",
				attribute: "uid",
				verbMapping: map[string]string{
					utils.VerbCreate: "datasources:query",
				},
				// Every datasource permission level carries datasources:query, so managed
				// grants stored only as action sets must still authorize the subresources.
				actionSetMapping: map[string][]string{
					utils.VerbCreate: {"datasources:query", "datasources:edit", "datasources:admin"},
				},
				folderSupport:   false,
				skipScopeOnVerb: nil,
			},
			"datasources/alertrules": translation{
				resource:  "datasources",
				attribute: "uid",
				verbMapping: map[string]string{
					utils.VerbGet:    accesscontrol.ActionAlertingRuleExternalRead,
					utils.VerbUpdate: accesscontrol.ActionAlertingRuleExternalWrite,
				},
			},
			"datasources/alertinstances": translation{
				resource:  "datasources",
				attribute: "uid",
				verbMapping: map[string]string{
					utils.VerbGet:    accesscontrol.ActionAlertingInstancesExternalRead,
					utils.VerbUpdate: accesscontrol.ActionAlertingInstancesExternalWrite,
				},
			},
			"datasources/alertnotifications": translation{
				resource:  "datasources",
				attribute: "uid",
				verbMapping: map[string]string{
					utils.VerbGet:    accesscontrol.ActionAlertingNotificationsExternalRead,
					utils.VerbUpdate: accesscontrol.ActionAlertingNotificationsExternalWrite,
				},
			},
			// Only datasources:admin carries the caching actions.
			"datasources/caching": translation{
				resource:  "datasources",
				attribute: "uid",
				verbMapping: map[string]string{
					utils.VerbGet:              "datasources.caching:read",
					utils.VerbList:             "datasources.caching:read",
					utils.VerbWatch:            "datasources.caching:read",
					utils.VerbCreate:           "datasources.caching:write",
					utils.VerbUpdate:           "datasources.caching:write",
					utils.VerbPatch:            "datasources.caching:write",
					utils.VerbDelete:           "datasources.caching:write",
					utils.VerbDeleteCollection: "datasources.caching:write",
				},
				actionSetMapping: map[string][]string{
					utils.VerbGet:              {"datasources:admin"},
					utils.VerbList:             {"datasources:admin"},
					utils.VerbWatch:            {"datasources:admin"},
					utils.VerbCreate:           {"datasources:admin"},
					utils.VerbUpdate:           {"datasources:admin"},
					utils.VerbPatch:            {"datasources:admin"},
					utils.VerbDelete:           {"datasources:admin"},
					utils.VerbDeleteCollection: {"datasources:admin"},
				},
				folderSupport:   false,
				skipScopeOnVerb: nil,
			},
		},
		"plugins.grafana.app": {
			"plugins": newResourceTranslation("plugins.plugins", "uid", false, nil),
			"metas":   newResourceTranslation("plugins.metas", "uid", false, nil),
			// Unified storage keeps every app plugin's settings here, named by plugin ID
			"app": newAppSettingsTranslation(),
		},
		"advisor.grafana.app": {
			"checks":       newResourceTranslation("advisor.checks", "uid", false, nil),
			"checktypes":   newResourceTranslation("advisor.checktypes", "uid", false, nil),
			"register":     newResourceTranslation("advisor.register", "uid", false, nil),
			"translations": newResourceTranslation("advisor.translations", "uid", false, nil),
		},
		"annotation.grafana.app": {
			// Uses "type" as scope attribute for org-level annotations (e.g. annotations:type:organization).
			// No actionSetMapping — dashboard action sets don't apply to org-level annotations.
			"annotations": newResourceTranslation("annotations", "type", false, nil),
		},
		// The comments app authorizes each request itself, by the kind of the comment's target, and checks
		// the target in admission. Storage cannot see the target, so it only asks for a kind-neutral action
		// without a scope. Every kind's comment role grants comments:read / comments:write, so adding a
		// kind (dashboards, ...) needs no change here: only a per-target entry such as "notebooks/comments".
		"comments.grafana.app": {
			"comments": newUnscopedTranslation("comments", "comments:read", "comments:write", "comments:write"),
		},
		"setting.grafana.app": {
			"settings": newSettingsTranslation(),
		},
		"banners.grafana.app": {
			"announcement-banners": newBannersTranslation(),
		},
		// The enterprise alert enrichments and query library APIs check these
		// unscoped actions, and have no delete action of their own.
		"alertenrichment.grafana.app": {
			"alert-enrichments": newUnscopedTranslation("alert.enrichments", "alert.enrichments:read", "alert.enrichments:write", "alert.enrichments:write"),
		},
		"queries.grafana.app": {
			"queries": newUnscopedTranslation("queries", "queries:read", "queries:write", "queries:write"),
		},
	})

	return mapper
}

func (m mapper) Get(group, resource, subresource string) (Mapping, bool) {
	group, resource, subresource = datasourcek8s.AuthorizationResource(group, resource, subresource)

	resources, ok := m[group]
	if !ok {
		return nil, false
	}

	lookupResource := resource
	if subresource != "" {
		lookupResource = resource + "/" + subresource
	}

	t, ok := resources[lookupResource]
	if !ok {
		return nil, false
	}

	return &t, true
}

func (m mapper) GetAll(group string) []Mapping {
	mappings := m.ResourceMappings(group)
	if mappings == nil {
		return nil
	}
	translations := make([]Mapping, 0, len(mappings))
	for _, mapping := range mappings {
		translations = append(translations, mapping.Mapping)
	}

	return translations
}

func (m mapper) ResourceMappings(group string) []ResourceMapping {
	resources, ok := m[group]
	if !ok {
		return nil
	}

	mappings := make([]ResourceMapping, 0, len(resources))
	for apiResource, t := range resources {
		mapping := t
		mappings = append(mappings, ResourceMapping{
			APIResource: apiResource,
			Mapping:     &mapping,
		})
	}

	return mappings
}

func (m mapper) GetGroups() []string {
	groups := make([]string, 0, len(m))
	for group := range m {
		groups = append(groups, group)
	}
	return groups
}
