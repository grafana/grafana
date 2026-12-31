package rbac

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

var allRequestVerbs = []string{
	utils.VerbGet, utils.VerbList, utils.VerbWatch, utils.VerbCreate, utils.VerbUpdate, utils.VerbPatch,
	utils.VerbDelete, utils.VerbDeleteCollection, utils.VerbGetPermissions, utils.VerbSetPermissions,
}

// TestResourceAccessRegistry checks that the ResourceAccess declarations answer
// exactly as the mapper, for every kind, every request verb and every method.
func TestResourceAccessRegistry(t *testing.T) {
	legacy := NewMapperRegistry()
	declared := NewResourceAccessRegistry()

	require.ElementsMatch(t, legacy.GetGroups(), declared.GetGroups())

	for _, group := range legacy.GetGroups() {
		assert.ElementsMatch(t, apiResources(legacy.ResourceMappings(group)), apiResources(declared.ResourceMappings(group)), group)
		assert.Len(t, declared.GetAll(group), len(legacy.GetAll(group)), group)

		for _, rm := range legacy.ResourceMappings(group) {
			t.Run(group+"/"+rm.APIResource, func(t *testing.T) {
				resource, subresource, _ := strings.Cut(rm.APIResource, "/")
				got, ok := declared.Get(group, resource, subresource)
				require.True(t, ok)
				assertSameMapping(t, rm.Mapping, got)
			})
		}
	}
}

// TestResourceAccessRegistry_Aliases checks that requests through datasource
// and query aliases, and unknown requests, resolve the same in both registries.
func TestResourceAccessRegistry_Aliases(t *testing.T) {
	legacy := NewMapperRegistry()
	declared := NewResourceAccessRegistry()

	for _, req := range []struct{ group, resource, subresource string }{
		{"loki.datasource.grafana.app", "datasources", ""},
		{"loki.datasource.grafana.app", "datasources", "query"},
		{"loki.datasource.grafana.app", "datasources", "caching"},
		{"loki.datasource.grafana.app", "dashboards", ""},
		{"datasource.grafana.app", "query", ""},
		{"query.grafana.app", "query", ""},
		{"query.grafana.app", "datasources", ""},
		{"dashboard.grafana.app", "snapshots", "dashboard"},
		{"dashboard.grafana.app", "dashboards", "unknown"},
		{"unknown.grafana.app", "widgets", ""},
	} {
		name := req.group + "/" + req.resource + "/" + req.subresource
		want, wantOK := legacy.Get(req.group, req.resource, req.subresource)
		got, gotOK := declared.Get(req.group, req.resource, req.subresource)
		require.Equal(t, wantOK, gotOK, name)
		if wantOK {
			t.Run(name, func(t *testing.T) { assertSameMapping(t, want, got) })
		}
		assert.Len(t, declared.GetAll(req.group), len(legacy.GetAll(req.group)), name)
	}
}

func assertSameMapping(t *testing.T, want, got Mapping) {
	t.Helper()

	assert.Equal(t, want.Prefix(), got.Prefix(), "Prefix")
	for _, name := range []string{"", "abc", "general"} {
		assert.Equal(t, want.Scope(name), got.Scope(name), "Scope(%q)", name)
	}
	assert.Equal(t, want.Resource(), got.Resource(), "Resource")
	assert.Equal(t, want.HasFolderSupport(), got.HasFolderSupport(), "HasFolderSupport")
	assert.Equal(t, want.SkipWildcard(), got.SkipWildcard(), "SkipWildcard")
	assert.ElementsMatch(t, want.AllActions(), got.AllActions(), "AllActions")

	for _, verb := range allRequestVerbs {
		wantAction, wantOK := want.Action(verb)
		gotAction, gotOK := got.Action(verb)
		assert.Equal(t, wantOK, gotOK, "Action(%q) found", verb)
		assert.Equal(t, wantAction, gotAction, "Action(%q)", verb)
		assert.ElementsMatch(t, want.ActionSets(verb), got.ActionSets(verb), "ActionSets(%q)", verb)
		// The service reads SkipScope only once a verb has an action; the mapper
		// answers true for some verbs it does not map, such as playlists' get_permissions.
		if wantOK {
			assert.Equal(t, want.SkipScope(verb), got.SkipScope(verb), "SkipScope(%q)", verb)
		}
	}
}

func apiResources(mappings []ResourceMapping) []string {
	out := make([]string, 0, len(mappings))
	for _, m := range mappings {
		out = append(out, m.APIResource)
	}
	return out
}

// TestResourceAccessRegistry_RootLocation checks that the kinds declaring the
// root location on get are the ones the service checks at the root on every verb.
func TestResourceAccessRegistry_RootLocation(t *testing.T) {
	for _, ra := range resourceAccessDeclarations() {
		get, ok := ra.Rules[RulesV1].Verbs[utils.VerbGet]
		if !ok {
			continue
		}
		assert.Equal(t, usesRootFolderPermissions(ra.Group, ra.Resource), slices.Contains(get.Locations, LocationRoot),
			"%s/%s: root on get", ra.Group, ra.Resource)
	}
}

// TestResourceAccessDeclarations_RulesMatchLegacy checks that every declared
// kind has one supported rule version, granting each verb exactly where /api
// grants it, and that /api translates every verb onto it.
func TestResourceAccessDeclarations_RulesMatchLegacy(t *testing.T) {
	for _, ra := range resourceAccessDeclarations() {
		kind := ra.Group + "/" + ra.Resource
		require.Len(t, ra.Rules, 1, kind)
		v1 := ra.Rules[RulesV1]
		assert.Equal(t, VersionSupported, v1.Status, kind)
		for verb, rule := range v1.Verbs {
			lp, ok := ra.legacyPermission(verb)
			require.True(t, ok, "%s %s", kind, verb)
			assert.Equal(t, RulesV1, lp.RuleVersion, "%s %s", kind, verb)
			assert.Equal(t, lp.Locations, rule.Locations, "%s %s", kind, verb)
		}
	}
}

// TestResourceAccessDeclarations_SharedActions checks which /api actions grant
// several verbs, and that one action is split across entries only where /api
// checks it differently per verb.
func TestResourceAccessDeclarations_SharedActions(t *testing.T) {
	shared := 0
	var split []string
	for _, ra := range resourceAccessDeclarations() {
		actions := map[string]int{}
		for _, lp := range ra.Legacy {
			actions[lp.Action]++
			if len(lp.Verbs) > 1 {
				shared++
			}
		}
		for action, n := range actions {
			if n > 1 {
				split = append(split, ra.Group+"/"+ra.Resource+" "+action)
			}
		}
	}
	// 19 actions grant several verbs of one kind, such as settings:write, and
	// the config singletons' update actions, which also grant create.
	assert.Equal(t, 19, shared)
	assert.Equal(t, []string{"notifications.alerting.grafana.app/inhibitionrules alert.notifications.inhibition-rules:write"}, split,
		"only inhibition rules split one action: create is unscoped, update is not")
}

// widgets is a valid declaration of a made-up kind granted on the stack and on
// one item.
func widgets() ResourceAccess {
	return ResourceAccess{
		Group:    "example.grafana.app",
		Resource: "widgets",
		Verbs: map[string]InternalVerb{
			"get": {},
		},
		Rules: map[string]RuleVersion{
			RulesV1: {
				Status: VersionSupported,
				Verbs: map[string]Rule{
					"get": {Locations: []Location{LocationStack, LocationItem}},
				},
			},
		},
		Legacy: []LegacyPermission{
			{
				Action:      "widgets:read",
				RuleVersion: RulesV1,
				Verbs:       []string{"get"},
				Locations:   []Location{LocationStack, LocationItem},
				Scopes: map[Location][]string{
					LocationStack: {"*"},
					LocationItem:  {"widgets:uid:{name}"},
				},
			},
		},
	}
}

// TestResourceAccessMapping_StackOnly checks how a kind granted on the stack
// only is checked: against "*" when its /api actions take a scope, without a
// scope when they take none.
func TestResourceAccessMapping_StackOnly(t *testing.T) {
	stackOnly := func(stack ...string) *resourceAccessMapping {
		return newResourceAccessMapping(ResourceAccess{
			Group:    "example.grafana.app",
			Resource: "widgets",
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
					Action:      "widgets:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack},
					Scopes: map[Location][]string{
						LocationStack: stack,
						LocationItem:  {"widgets:uid:{name}"},
					},
				},
			},
		}, nil)
	}

	scoped := stackOnly("*")
	assert.Equal(t, "*", scoped.Scope("w1"))
	assert.Equal(t, "widgets:uid:", scoped.Prefix())
	assert.False(t, scoped.SkipScope(utils.VerbGet))

	unscopedKind := stackOnly("", "*")
	assert.Equal(t, "widgets:uid:w1", unscopedKind.Scope("w1"))
	assert.Equal(t, "widgets:uid:", unscopedKind.Prefix())
	assert.True(t, unscopedKind.SkipScope(utils.VerbGet))
	assert.True(t, unscopedKind.SkipScope(utils.VerbList))
}

// TestResourceAccessMapping_SharedAction checks that one /api entry granting
// several verbs answers the same action for each.
func TestResourceAccessMapping_SharedAction(t *testing.T) {
	m, ok := NewResourceAccessRegistry().Get("setting.grafana.app", "settings", "")
	require.True(t, ok)
	for _, verb := range []string{utils.VerbCreate, utils.VerbUpdate, utils.VerbPatch, utils.VerbDelete} {
		action, ok := m.Action(verb)
		require.True(t, ok, verb)
		assert.Equal(t, "settings:write", action, verb)
	}
}

// TestResourceAccessRegistry_AliasGroupOwnResources checks that a plugin group
// that registers its own resources keeps them, as with the mapper.
func TestResourceAccessRegistry_AliasGroupOwnResources(t *testing.T) {
	ownWidgets := widgets()
	ownWidgets.Group = "loki.datasource.grafana.app"
	reg, err := newResourceAccessRegistry(append(resourceAccessDeclarations(), ownWidgets), globalRoleDeclarations())
	require.NoError(t, err)

	mappings := reg.ResourceMappings("loki.datasource.grafana.app")
	require.Len(t, mappings, 1)
	assert.Equal(t, "widgets", mappings[0].APIResource)

	// Data source requests from that group still resolve to the shared group.
	m, ok := reg.Get("loki.datasource.grafana.app", "datasources", "")
	require.True(t, ok)
	assert.Equal(t, "datasources:uid:", m.Prefix())
}

func TestResourceAccessRegistry_DeclaredTwice(t *testing.T) {
	_, err := newResourceAccessRegistry([]ResourceAccess{widgets(), widgets()}, nil)
	require.ErrorContains(t, err, "declared twice")
}

// TestResourceAccessRegistry_NeedsLegacy checks that a kind with no /api
// translation is valid, but cannot serve the mapper.
func TestResourceAccessRegistry_NeedsLegacy(t *testing.T) {
	noLegacy := widgets()
	noLegacy.Legacy = nil
	require.NoError(t, noLegacy.Validate())
	_, err := newResourceAccessRegistry([]ResourceAccess{noLegacy}, nil)
	require.ErrorContains(t, err, "needs an /api translation")
}

func TestNewMapperRegistryFor(t *testing.T) {
	assert.IsType(t, resourceAccessRegistry{}, NewMapperRegistryFor(true))
	assert.IsType(t, mapper{}, NewMapperRegistryFor(false))
}

// editLegacy changes one /api entry in place.
func editLegacy(ra *ResourceAccess, index int, change func(*LegacyPermission)) {
	legacy := slices.Clone(ra.Legacy)
	lp := legacy[index]
	scopes := map[Location][]string{}
	for loc, s := range lp.Scopes {
		scopes[loc] = s
	}
	lp.Scopes = scopes
	change(&lp)
	legacy[index] = lp
	ra.Legacy = legacy
}

// setRule sets the rule for one verb of a rule version.
func setRule(ra *ResourceAccess, version, verb string, rule Rule) {
	rv := ra.Rules[version]
	verbs := map[string]Rule{}
	for v, r := range rv.Verbs {
		verbs[v] = r
	}
	verbs[verb] = rule
	rv.Verbs = verbs
	ra.Rules[version] = rv
}

func TestResourceAccess_Validate(t *testing.T) {
	// valid declares get, create and delete on folders: Legacy index 0 is
	// widgets:read, 1 widgets:create, 2 widgets:delete.
	valid := func() ResourceAccess {
		return ResourceAccess{
			Group:    "example.grafana.app",
			Resource: "widgets",
			Verbs: map[string]InternalVerb{
				"get":    {FolderRequired: true},
				"create": {FolderRequired: true},
				"delete": {FolderRequired: true},
			},
			Rules: map[string]RuleVersion{
				RulesV1: {
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get":    {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
						"create": {Locations: []Location{LocationStack, LocationRoot, LocationFolders}},
						"delete": {Locations: []Location{LocationStack, LocationFolders, LocationItem}},
					},
				},
			},
			Legacy: []LegacyPermission{
				{
					Action:      "widgets:read",
					RuleVersion: RulesV1,
					Verbs:       []string{"get"},
					Locations:   []Location{LocationStack, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"widgets:uid:{name}"},
					},
				},
				{
					Action:      "widgets:create",
					RuleVersion: RulesV1,
					Verbs:       []string{"create"},
					Locations:   []Location{LocationStack, LocationRoot, LocationFolders},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationRoot:    {"folders:uid:general"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"widgets:uid:{name}"},
					},
				},
				{
					Action:      "widgets:delete",
					RuleVersion: RulesV1,
					Verbs:       []string{"delete"},
					Locations:   []Location{LocationStack, LocationFolders, LocationItem},
					Scopes: map[Location][]string{
						LocationStack:   {"*"},
						LocationFolders: {"folders:uid:{name}"},
						LocationItem:    {"widgets:uid:{name}"},
					},
					Requests: map[string]RequestException{
						"deletecollection": {Unmapped: true},
					},
				},
			},
		}
	}
	require.NoError(t, valid().Validate())

	for name, tc := range map[string]struct {
		change func(*ResourceAccess)
		err    string
	}{
		"no group": {
			change: func(ra *ResourceAccess) { ra.Group = "" },
			err:    "group and resource are required",
		},
		"no verbs": {
			change: func(ra *ResourceAccess) { ra.Verbs = nil },
			err:    "at least one verb",
		},
		"request verb as an internal verb": {
			change: func(ra *ResourceAccess) { ra.Verbs["list"] = InternalVerb{} },
			err:    "unknown verb",
		},
		"no current rule version": {
			change: func(ra *ResourceAccess) { delete(ra.Rules, RulesV1) },
			err:    "rule version v1 is required",
		},
		"rule version named v0": {
			change: func(ra *ResourceAccess) { ra.Rules["v0"] = ra.Rules[RulesV1] },
			err:    "rules v0: a rule version is named v1, v2",
		},
		"later rule version": {
			change: func(ra *ResourceAccess) {
				ra.Rules["v2"] = RuleVersion{
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"get": {Locations: []Location{LocationStack, LocationFolders}},
					},
				}
			},
		},
		"no status": {
			change: func(ra *ResourceAccess) {
				rv := ra.Rules[RulesV1]
				rv.Status = ""
				ra.Rules[RulesV1] = rv
			},
			err: "rules v1: status",
		},
		"rule for an undeclared verb": {
			change: func(ra *ResourceAccess) { setRule(ra, RulesV1, "update", Rule{Locations: []Location{LocationStack}}) },
			err:    "verb update is not a declared verb",
		},
		"current rule version misses a verb": {
			change: func(ra *ResourceAccess) {
				rv := ra.Rules[RulesV1]
				verbs := map[string]Rule{"get": rv.Verbs["get"], "create": rv.Verbs["create"]}
				rv.Verbs = verbs
				ra.Rules[RulesV1] = rv
			},
			err: "verb delete has no rule",
		},
		"unknown location": {
			change: func(ra *ResourceAccess) { setRule(ra, RulesV1, "get", Rule{Locations: []Location{"planet"}}) },
			err:    `unknown location "planet"`,
		},
		"folder required without folders": {
			change: func(ra *ResourceAccess) {
				ra.Verbs["update"] = InternalVerb{FolderRequired: true}
				setRule(ra, RulesV1, "update", Rule{Locations: []Location{LocationStack}})
			},
			err: "verb update: FolderRequired must be false",
		},
		"folders without folder required": {
			change: func(ra *ResourceAccess) { ra.Verbs["get"] = InternalVerb{} },
			err:    "verb get: FolderRequired must be true",
		},
		"no action": {
			change: func(ra *ResourceAccess) { editLegacy(ra, 0, func(lp *LegacyPermission) { lp.Action = "" }) },
			err:    "legacy: action is required",
		},
		"maps to an undeclared rule version": {
			change: func(ra *ResourceAccess) { editLegacy(ra, 0, func(lp *LegacyPermission) { lp.RuleVersion = "v2" }) },
			err:    `maps to rule version "v2", which is not declared`,
		},
		"grants nothing": {
			change: func(ra *ResourceAccess) { editLegacy(ra, 0, func(lp *LegacyPermission) { lp.Verbs = nil }) },
			err:    "grants at least one verb",
		},
		"grants a verb the rules do not declare": {
			change: func(ra *ResourceAccess) {
				ra.Verbs["update"] = InternalVerb{FolderRequired: true}
				ra.Rules["v2"] = RuleVersion{
					Status: VersionSupported,
					Verbs: map[string]Rule{
						"update": {Locations: []Location{LocationStack, LocationFolders}},
					},
				}
				setRule(ra, RulesV1, "update", Rule{Locations: []Location{LocationStack, LocationFolders}})
				editLegacy(ra, 0, func(lp *LegacyPermission) { lp.RuleVersion = "v2" })
			},
			err: "grants get, which rules v2 does not declare",
		},
		"grants more than the rule": {
			change: func(ra *ResourceAccess) {
				setRule(ra, RulesV1, "get", Rule{Locations: []Location{LocationStack, LocationFolders}})
			},
			err: `grants get at "item", which is not a location of rules v1 for get`,
		},
		"verb granted by two actions": {
			change: func(ra *ResourceAccess) {
				editLegacy(ra, 1, func(lp *LegacyPermission) { lp.Verbs = []string{"create", "get"} })
				setRule(ra, RulesV1, "get", Rule{Locations: []Location{LocationStack, LocationRoot, LocationFolders, LocationItem}})
			},
			err: "verb get is granted by widgets:read and widgets:create",
		},
		"location without scopes": {
			change: func(ra *ResourceAccess) {
				setRule(ra, RulesV1, "get", Rule{Locations: []Location{LocationStack, LocationRoot, LocationFolders, LocationItem}})
				editLegacy(ra, 0, func(lp *LegacyPermission) {
					lp.Locations = []Location{LocationStack, LocationRoot, LocationFolders, LocationItem}
				})
			},
			err: `no scope for location "root"`,
		},
		"scopes for a location that is not one": {
			change: func(ra *ResourceAccess) {
				editLegacy(ra, 0, func(lp *LegacyPermission) { lp.Locations = []Location{LocationStack, LocationItem} })
			},
			err: `lists "folders", which is not a location`,
		},
		"stack without the wildcard": {
			change: func(ra *ResourceAccess) {
				editLegacy(ra, 0, func(lp *LegacyPermission) { lp.Scopes[LocationStack] = []string{"widgets:*"} })
			},
			err: `stack scopes must include "*"`,
		},
		"unscoped action beyond the stack": {
			change: func(ra *ResourceAccess) {
				editLegacy(ra, 1, func(lp *LegacyPermission) { lp.Scopes[LocationStack] = []string{"", "*"} })
			},
			err: "granted on the stack only",
		},
		"no item scope": {
			change: func(ra *ResourceAccess) {
				editLegacy(ra, 1, func(lp *LegacyPermission) { delete(lp.Scopes, LocationItem) })
			},
			err: "scopes.item is required",
		},
		"item scope without name": {
			change: func(ra *ResourceAccess) {
				editLegacy(ra, 0, func(lp *LegacyPermission) { lp.Scopes[LocationItem] = []string{"widgets:uid:"} })
			},
			err: "must end with {name}",
		},
		"item scope without resource": {
			change: func(ra *ResourceAccess) {
				editLegacy(ra, 0, func(lp *LegacyPermission) { lp.Scopes[LocationItem] = []string{"{name}"} })
			},
			err: "must start with a resource",
		},
		"item scope differs between entries": {
			change: func(ra *ResourceAccess) {
				editLegacy(ra, 0, func(lp *LegacyPermission) { lp.Scopes[LocationItem] = []string{"gadgets:uid:{name}"} })
			},
			err: "every entry names one resource the same way",
		},
		"folders on some entries only": {
			change: func(ra *ResourceAccess) {
				ra.Verbs["update"] = InternalVerb{FolderRequired: true}
				setRule(ra, RulesV1, "update", Rule{Locations: []Location{LocationStack, LocationFolders, LocationItem}})
				ra.Legacy = append(ra.Legacy, LegacyPermission{
					Action:      "widgets:write",
					RuleVersion: RulesV1,
					Verbs:       []string{"update"},
					Locations:   []Location{LocationStack, LocationItem},
					Scopes: map[Location][]string{
						LocationStack: {"*"},
						LocationItem:  {"widgets:uid:{name}"},
					},
				})
			},
			err: "every entry or of none",
		},
		"exception on a verb not granted": {
			change: func(ra *ResourceAccess) {
				editLegacy(ra, 0, func(lp *LegacyPermission) {
					lp.Requests = map[string]RequestException{"patch": {Unmapped: true}}
				})
			},
			err: `"patch" does not collapse onto a verb this action grants`,
		},
		"empty exception": {
			change: func(ra *ResourceAccess) {
				editLegacy(ra, 0, func(lp *LegacyPermission) { lp.Requests = map[string]RequestException{"watch": {}} })
			},
			err: "declares no exception",
		},
		"unmapped exception with an action": {
			change: func(ra *ResourceAccess) {
				editLegacy(ra, 0, func(lp *LegacyPermission) {
					lp.Requests = map[string]RequestException{"watch": {Unmapped: true, Action: "widgets:watch"}}
				})
			},
			err: "is unmapped",
		},
	} {
		t.Run(name, func(t *testing.T) {
			ra := valid()
			tc.change(&ra)
			if tc.err == "" {
				require.NoError(t, ra.Validate())
				return
			}
			require.ErrorContains(t, ra.Validate(), tc.err)
		})
	}
}

// TestGlobalRoleDeclarations checks the level roles: one per /api action set,
// each line on a declared resource.
func TestGlobalRoleDeclarations(t *testing.T) {
	roles := globalRoleDeclarations()
	require.NoError(t, validateGlobalRoles(roles, resourceAccessDeclarations()))
	require.Len(t, roles, 17)

	var folderEdit GlobalRole
	for _, role := range roles {
		if role.Name == "folder-edit" {
			folderEdit = role
		}
	}
	assert.Equal(t, "folders:edit", folderEdit.Translation.ActionSet)
	assert.Contains(t, folderEdit.Permissions, PermissionLine{
		Group: "dashboard.grafana.app", Resource: "dashboards", PermissionVersion: RulesV1,
		Verbs: []string{"get", "create", "update", "delete"},
	})

	// Creating a dashboard is only part of the folder action sets.
	for _, role := range roles {
		if role.Name != "dashboard-edit" {
			continue
		}
		for _, line := range role.Permissions {
			if line.Resource == "dashboards" {
				assert.NotContains(t, line.Verbs, "create")
			}
		}
	}
}

func TestValidateGlobalRoles(t *testing.T) {
	valid := func() GlobalRole {
		return GlobalRole{
			Name: "widget-view",
			Permissions: []PermissionLine{
				{Group: "example.grafana.app", Resource: "widgets", PermissionVersion: RulesV1, Verbs: []string{"get"}},
			},
			Translation: GlobalRoleTranslation{ActionSet: "widgets:view"},
		}
	}
	declarations := []ResourceAccess{widgets()}
	require.NoError(t, validateGlobalRoles([]GlobalRole{valid()}, declarations))

	for name, tc := range map[string]struct {
		roles func() []GlobalRole
		err   string
	}{
		"no name": {
			roles: func() []GlobalRole { r := valid(); r.Name = ""; return []GlobalRole{r} },
			err:   "name is required",
		},
		"declared twice": {
			roles: func() []GlobalRole { return []GlobalRole{valid(), valid()} },
			err:   "declared twice",
		},
		"one action set, two roles": {
			roles: func() []GlobalRole {
				other := valid()
				other.Name = "widget-view-2"
				return []GlobalRole{valid(), other}
			},
			err: "action set widgets:view names another role too",
		},
		"undeclared resource": {
			roles: func() []GlobalRole { r := valid(); r.Permissions[0].Resource = "gadgets"; return []GlobalRole{r} },
			err:   "example.grafana.app/gadgets is not a declared resource",
		},
		"two lines on one resource": {
			roles: func() []GlobalRole {
				r := valid()
				r.Permissions = append(r.Permissions, r.Permissions[0])
				return []GlobalRole{r}
			},
			err: "has two lines",
		},
		"undeclared rule version": {
			roles: func() []GlobalRole { r := valid(); r.Permissions[0].PermissionVersion = "v2"; return []GlobalRole{r} },
			err:   `has no rule version "v2"`,
		},
		"undeclared verb": {
			roles: func() []GlobalRole { r := valid(); r.Permissions[0].Verbs = []string{"update"}; return []GlobalRole{r} },
			err:   "declare no verb update",
		},
	} {
		t.Run(name, func(t *testing.T) {
			require.ErrorContains(t, validateGlobalRoles(tc.roles(), declarations), tc.err)
		})
	}
}

// TestResourceAccessDeclarations_FallbackCollisions lists the verbs whose
// fallback /api spelling is already an action that grants more: a line on one
// of them alone has no /api form.
func TestResourceAccessDeclarations_FallbackCollisions(t *testing.T) {
	var collisions []string
	for _, ra := range resourceAccessDeclarations() {
		for _, verb := range sortedVerbs(ra.Verbs) {
			if ra.fallbackCollides(verb) {
				collisions = append(collisions, FallbackAction(ra.Group, ra.Resource, verb))
			}
			// A legacy action spelled as the fallback, granting just that verb,
			// must be grantable wherever the rule is: otherwise the fallback would
			// name it at a location /api does not allow.
			lp, ok := ra.legacyPermission(verb)
			if ok && lp.Action == FallbackAction(ra.Group, ra.Resource, verb) {
				assert.Equal(t, ra.Rules[lp.RuleVersion].Verbs[verb].Locations, lp.Locations, lp.Action)
			}
		}
	}
	assert.Equal(t, []string{
		"notifications.alerting.grafana.app/configs:update",
		"notifications.alerting.grafana.app/configs/status:update",
		"rules.alerting.grafana.app/configs:update",
		"rules.alerting.grafana.app/configs/status:update",
	}, collisions)
	assert.Equal(t, "setting.grafana.app/settings:create", FallbackAction("setting.grafana.app", "settings", "create"))
}
