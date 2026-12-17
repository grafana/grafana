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
		get, ok := ra.Verbs[utils.VerbGet]
		if !ok {
			continue
		}
		assert.Equal(t, usesRootFolderPermissions(ra.Group, ra.Resource), slices.Contains(get.Locations, LocationRoot),
			"%s/%s: root on get", ra.Group, ra.Resource)
	}
}

// widgetsGet is a valid get verb for the made-up kind used below.
func widgetsGet() VerbAccess {
	return VerbAccess{
		Locations: []Location{LocationStack, LocationItem},
		Translation: Translation{
			Action: "widgets:read",
			Scopes: map[Location][]string{
				LocationStack: {"*"},
				LocationItem:  {"widgets:uid:{name}"},
			},
		},
	}
}

// TestResourceAccessMapping_StackOnly checks how a kind granted on the stack
// only is checked: against "*" when its verbs take a V0 scope, without a scope
// when they take none.
func TestResourceAccessMapping_StackOnly(t *testing.T) {
	stackOnly := func(stack ...string) *resourceAccessMapping {
		return newResourceAccessMapping(ResourceAccess{
			Group:    "example.grafana.app",
			Resource: "widgets",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack},
					Translation: Translation{
						Action: "widgets:read",
						Scopes: map[Location][]string{
							LocationStack: stack,
							LocationItem:  {"widgets:uid:{name}"},
						},
					},
				},
			},
		})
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

// TestResourceAccessRegistry_AliasGroupOwnResources checks that a plugin group
// that registers its own resources keeps them, as with the mapper.
func TestResourceAccessRegistry_AliasGroupOwnResources(t *testing.T) {
	reg, err := newResourceAccessRegistry(append(resourceAccessDeclarations(), ResourceAccess{
		Group:    "loki.datasource.grafana.app",
		Resource: "widgets",
		Verbs:    map[string]VerbAccess{"get": widgetsGet()},
	}))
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
	widgets := ResourceAccess{
		Group:    "example.grafana.app",
		Resource: "widgets",
		Verbs:    map[string]VerbAccess{"get": widgetsGet()},
	}
	_, err := newResourceAccessRegistry([]ResourceAccess{widgets, widgets})
	require.ErrorContains(t, err, "declared twice")
}

func TestNewMapperRegistryFor(t *testing.T) {
	assert.IsType(t, resourceAccessRegistry{}, NewMapperRegistryFor(true))
	assert.IsType(t, mapper{}, NewMapperRegistryFor(false))
}

// setItemScope replaces the item scope of one verb.
func setItemScope(ra *ResourceAccess, verb, scope string) {
	v := ra.Verbs[verb]
	scopes := map[Location][]string{}
	for loc, s := range v.Translation.Scopes {
		scopes[loc] = s
	}
	scopes[LocationItem] = []string{scope}
	v.Translation.Scopes = scopes
	ra.Verbs[verb] = v
}

func TestResourceAccess_Validate(t *testing.T) {
	valid := func() ResourceAccess {
		return ResourceAccess{
			Group:    "example.grafana.app",
			Resource: "widgets",
			Verbs: map[string]VerbAccess{
				"get": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action: "widgets:read",
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"widgets:uid:{name}"},
						},
					},
				},
				"create": {
					Locations: []Location{LocationStack, LocationRoot, LocationFolders},
					Translation: Translation{
						Action: "widgets:create",
						Scopes: map[Location][]string{
							LocationStack:   {"*"},
							LocationRoot:    {"folders:uid:general"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"widgets:uid:{name}"},
						},
					},
				},
				"delete": {
					Locations: []Location{LocationStack, LocationFolders, LocationItem},
					Translation: Translation{
						Action: "widgets:delete",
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
		"request verb as key": {
			change: func(ra *ResourceAccess) { ra.Verbs["list"] = ra.Verbs["get"] },
			err:    "unknown verb",
		},
		"no action": {
			change: func(ra *ResourceAccess) {
				v := ra.Verbs["get"]
				v.Translation.Action = ""
				ra.Verbs["get"] = v
			},
			err: "translation.action is required",
		},
		"unknown location": {
			change: func(ra *ResourceAccess) {
				ra.Verbs["update"] = VerbAccess{
					Locations:   []Location{"planet"},
					Translation: Translation{Action: "widgets:write"},
				}
			},
			err: `unknown location "planet"`,
		},
		"location without scopes": {
			change: func(ra *ResourceAccess) {
				v := ra.Verbs["get"]
				v.Locations = []Location{LocationStack, LocationRoot, LocationFolders, LocationItem}
				ra.Verbs["get"] = v
			},
			err: `no scope for location "root"`,
		},
		"scopes for a location that is not one": {
			change: func(ra *ResourceAccess) {
				v := ra.Verbs["get"]
				v.Locations = []Location{LocationStack, LocationItem}
				ra.Verbs["get"] = v
			},
			err: `lists "folders", which is not a location`,
		},
		"stack without the wildcard": {
			change: func(ra *ResourceAccess) {
				v := ra.Verbs["get"]
				v.Translation.Scopes = map[Location][]string{
					LocationStack:   {"widgets:*"},
					LocationFolders: {"folders:uid:{name}"},
					LocationItem:    {"widgets:uid:{name}"},
				}
				ra.Verbs["get"] = v
			},
			err: `stack scopes must include "*"`,
		},
		"unscoped verb beyond the stack": {
			change: func(ra *ResourceAccess) {
				ra.Verbs["update"] = VerbAccess{
					Locations: []Location{LocationStack, LocationFolders},
					Translation: Translation{
						Action: "widgets:write",
						Scopes: map[Location][]string{
							LocationStack:   {"", "*"},
							LocationFolders: {"folders:uid:{name}"},
							LocationItem:    {"widgets:uid:{name}"},
						},
					},
				}
			},
			err: "granted on the stack only",
		},
		"no item scope": {
			change: func(ra *ResourceAccess) {
				v := ra.Verbs["get"]
				v.Locations = []Location{LocationStack, LocationFolders}
				v.Translation.Scopes = map[Location][]string{
					LocationStack:   {"*"},
					LocationFolders: {"folders:uid:{name}"},
				}
				ra.Verbs["get"] = v
			},
			err: "translation.scopes.item is required",
		},
		"item scope without name": {
			change: func(ra *ResourceAccess) { setItemScope(ra, "get", "widgets:uid:") },
			err:    "must end with {name}",
		},
		"item scope without resource": {
			change: func(ra *ResourceAccess) { setItemScope(ra, "get", "{name}") },
			err:    "must start with a resource",
		},
		"item scope differs between verbs": {
			change: func(ra *ResourceAccess) { setItemScope(ra, "get", "gadgets:uid:{name}") },
			err:    "every verb names one resource the same way",
		},
		"folders on some verbs only": {
			change: func(ra *ResourceAccess) { ra.Verbs["update"] = widgetsGet() },
			err:    "every verb or of none",
		},
		"exception on another verb's request": {
			change: func(ra *ResourceAccess) {
				v := ra.Verbs["get"]
				v.Translation.Requests = map[string]RequestException{"patch": {Unmapped: true}}
				ra.Verbs["get"] = v
			},
			err: `"patch" does not collapse onto get`,
		},
		"empty exception": {
			change: func(ra *ResourceAccess) {
				v := ra.Verbs["get"]
				v.Translation.Requests = map[string]RequestException{"watch": {}}
				ra.Verbs["get"] = v
			},
			err: "declares no exception",
		},
		"unmapped exception with an action": {
			change: func(ra *ResourceAccess) {
				v := ra.Verbs["get"]
				v.Translation.Requests = map[string]RequestException{"watch": {Unmapped: true, Action: "widgets:watch"}}
				ra.Verbs["get"] = v
			},
			err: "is unmapped",
		},
	} {
		t.Run(name, func(t *testing.T) {
			ra := valid()
			tc.change(&ra)
			require.ErrorContains(t, ra.Validate(), tc.err)
		})
	}
}
