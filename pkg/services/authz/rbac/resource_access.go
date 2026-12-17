package rbac

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/grafana/grafana/pkg/registry/apis/iam/datasourcek8s"
)

// Location is where a binding may point for a verb.
type Location string

const (
	// LocationStack is the whole stack: every resource of the kind.
	LocationStack Location = "stack"
	// LocationRoot is what sits directly in the stack, outside any folder.
	LocationRoot Location = "root"
	// LocationFolders is a folder and everything under it.
	LocationFolders Location = "folders"
	// LocationItem is one resource.
	LocationItem Location = "item"
)

// locationOrder is the order locations are listed in, from widest to narrowest.
var locationOrder = []Location{LocationStack, LocationRoot, LocationFolders, LocationItem}

const (
	// nameParam stands for the folder or resource name in a V0 scope.
	nameParam = "{name}"
	// wildcardScope is the V0 scope that grants a verb on every resource.
	wildcardScope = "*"
	// folderScope is the V0 scope that grants a verb in a folder.
	folderScope = "folders:uid:" + nameParam
	// rootScope is the V0 scope that grants a verb at the root.
	rootScope = "folders:uid:general"
)

// ResourceAccess registers one kind of resource with the authorization service:
// where each verb can be granted, and how each verb translates to V0 actions and
// scopes. Every kind the mapper knew is declared in resource_access_registry.go.
type ResourceAccess struct {
	// Group is the API group, such as dashboard.grafana.app.
	Group string
	// Resource is the API resource, such as dashboards, or a subresource written
	// as dashboards/annotations.
	Resource string
	// Verbs holds one entry per verb: get, create, update, delete,
	// get_permissions or set_permissions. A verb left out is denied.
	//
	// When every verb is granted on the stack only, with a V0 scope, V0 grants
	// the kind only on every resource at once: a check on one resource asks for
	// the "*" scope.
	Verbs map[string]VerbAccess
}

// VerbAccess is what one verb of a kind declares.
type VerbAccess struct {
	// Locations lists where a binding may point for this verb.
	Locations []Location
	// Translation is how this verb is written in V0.
	Translation Translation
}

// Translation is how one verb is written in V0.
type Translation struct {
	// Action is the V0 action, such as dashboards:read.
	Action string
	// ActionSets are the V0 action sets, such as folders:edit, that also grant
	// the action. Managed permissions may store only these.
	ActionSets []string
	// Scopes lists the V0 scopes for each location, with {name} standing for
	// the folder or resource name; the first one is the one written back.
	//
	// stack starts with "*", or with "" for a verb whose V0 action takes no
	// scope; such a verb is granted on the stack only.
	//
	// item is how V0 names one resource, such as dashboards:uid:{name}, and is
	// the same on every verb of a kind: a check on one resource asks for it,
	// and a list trims it from granted scopes to find item names. It is listed
	// even where item is not a location, such as for alert rules, which V0
	// still checks against alert.rules:uid:{name}.
	Scopes map[Location][]string
	// Requests holds the Kubernetes request verbs whose V0 translation departs
	// from this verb's. Each entry is a V0 quirk, kept so that answers do not
	// change; list it as a discrepancy before removing it.
	Requests map[string]RequestException
}

// RequestException is how one Kubernetes request verb departs from the verb it
// collapses onto, such as deletecollection onto delete.
type RequestException struct {
	// Unmapped leaves the request verb without a V0 action, so it is denied.
	Unmapped bool
	// Action replaces the verb's V0 action.
	Action string
	// NoActionSets drops the verb's action sets.
	NoActionSets bool
}

// Validate reports the first rule the declaration breaks.
func (ra ResourceAccess) Validate() error {
	if ra.Group == "" || ra.Resource == "" {
		return errors.New("group and resource are required")
	}
	if len(ra.Verbs) == 0 {
		return errors.New("at least one verb is required")
	}

	itemScope := ""
	inFolders := 0
	for _, verb := range sortedVerbs(ra.Verbs) {
		access := ra.Verbs[verb]
		if err := validateVerb(verb, access); err != nil {
			return fmt.Errorf("verb %s: %w", verb, err)
		}
		scope := access.Translation.Scopes[LocationItem][0]
		if itemScope == "" {
			itemScope = scope
		} else if scope != itemScope {
			return fmt.Errorf("verb %s: item scope %q differs from %q: every verb names one resource the same way", verb, scope, itemScope)
		}
		if slices.Contains(access.Locations, LocationFolders) {
			inFolders++
		}
	}
	// V0 inherits grants from folders for a whole kind, not for some verbs.
	if inFolders != 0 && inFolders != len(ra.Verbs) {
		return errors.New("folders must be a location of every verb or of none")
	}
	return nil
}

func validateVerb(verb string, access VerbAccess) error {
	if !slices.Contains(distinctRBACVerbs, verb) {
		return fmt.Errorf("unknown verb, want one of %v", distinctRBACVerbs)
	}
	t := access.Translation
	if t.Action == "" {
		return errors.New("translation.action is required")
	}
	if len(access.Locations) == 0 {
		return errors.New("at least one location is required")
	}
	seen := map[Location]bool{}
	for _, loc := range access.Locations {
		if !slices.Contains(locationOrder, loc) {
			return fmt.Errorf("unknown location %q", loc)
		}
		if seen[loc] {
			return fmt.Errorf("location %q listed twice", loc)
		}
		seen[loc] = true
	}

	for _, loc := range locationOrder {
		scopes, listed := t.Scopes[loc]
		if listed && len(scopes) == 0 {
			return fmt.Errorf("translation.scopes.%s is empty", loc)
		}
		switch {
		case seen[loc] && !listed:
			return fmt.Errorf("translation.scopes has no scope for location %q", loc)
		case listed && !seen[loc] && loc != LocationItem:
			return fmt.Errorf("translation.scopes lists %q, which is not a location", loc)
		}
	}
	for loc := range t.Scopes {
		if !slices.Contains(locationOrder, loc) {
			return fmt.Errorf("translation.scopes lists unknown location %q", loc)
		}
	}

	stack := t.Scopes[LocationStack]
	if len(stack) == 0 {
		return errors.New("translation.scopes.stack is required")
	}
	if !slices.Contains(stack, wildcardScope) {
		return fmt.Errorf(`stack scopes must include %q`, wildcardScope)
	}
	if unscoped(access) && !slices.Equal(access.Locations, []Location{LocationStack}) {
		return errors.New("a verb whose V0 action takes no scope is granted on the stack only")
	}

	item := t.Scopes[LocationItem]
	if len(item) == 0 {
		return errors.New("translation.scopes.item is required: it names one resource in V0")
	}
	if !strings.HasSuffix(item[0], nameParam) || strings.Count(item[0], nameParam) != 1 {
		return fmt.Errorf("item scope %q must end with %s, once", item[0], nameParam)
	}
	if root, _, ok := strings.Cut(item[0], ":"); !ok || root == "" {
		return fmt.Errorf("item scope %q must start with a resource and a colon", item[0])
	}
	if scopes, ok := t.Scopes[LocationRoot]; ok && scopes[0] != rootScope {
		return fmt.Errorf("the first root scope must be %q, got %q", rootScope, scopes[0])
	}
	if scopes, ok := t.Scopes[LocationFolders]; ok && scopes[0] != folderScope {
		return fmt.Errorf("the first folders scope must be %q, got %q", folderScope, scopes[0])
	}

	for request, ex := range t.Requests {
		if request == verb || rbacVerbs[request] != verb {
			return fmt.Errorf("request verb %q does not collapse onto %s", request, verb)
		}
		if ex.Unmapped && (ex.Action != "" || ex.NoActionSets) {
			return fmt.Errorf("request verb %q is unmapped, so it takes no action or action sets", request)
		}
		if !ex.Unmapped && ex.Action == "" && !ex.NoActionSets {
			return fmt.Errorf("request verb %q declares no exception", request)
		}
	}
	return nil
}

// unscoped reports whether the verb's V0 action takes no scope.
func unscoped(access VerbAccess) bool {
	stack := access.Translation.Scopes[LocationStack]
	return len(stack) > 0 && stack[0] == ""
}

func sortedVerbs(verbs map[string]VerbAccess) []string {
	out := make([]string, 0, len(verbs))
	for verb := range verbs {
		out = append(out, verb)
	}
	sort.Strings(out)
	return out
}

// resourceAccessMapping serves the Mapping interface from a ResourceAccess.
type resourceAccessMapping struct {
	access   ResourceAccess
	prefix   string
	resource string
	folders  bool
	// wildcard is set when every verb is granted on the stack only, with a V0
	// scope: a check on one resource then asks for "*".
	wildcard bool
}

var _ Mapping = (*resourceAccessMapping)(nil)

func newResourceAccessMapping(ra ResourceAccess) *resourceAccessMapping {
	// Validate checked that every verb names one resource the same way.
	itemScope := ra.Verbs[sortedVerbs(ra.Verbs)[0]].Translation.Scopes[LocationItem][0]
	resource, _, _ := strings.Cut(itemScope, ":")
	m := &resourceAccessMapping{
		access:   ra,
		prefix:   strings.TrimSuffix(itemScope, nameParam),
		resource: resource,
		wildcard: true,
	}
	for _, access := range ra.Verbs {
		if slices.Contains(access.Locations, LocationFolders) {
			m.folders = true
		}
		if unscoped(access) || !slices.Equal(access.Locations, []Location{LocationStack}) {
			m.wildcard = false
		}
	}
	return m
}

// lookup returns what a Kubernetes request verb resolves to, and whether it
// maps to a V0 action at all.
func (m *resourceAccessMapping) lookup(requestVerb string) (VerbAccess, RequestException, bool) {
	verb, ok := rbacVerbs[requestVerb]
	if !ok {
		return VerbAccess{}, RequestException{}, false
	}
	access, ok := m.access.Verbs[verb]
	if !ok {
		return VerbAccess{}, RequestException{}, false
	}
	ex := access.Translation.Requests[requestVerb]
	if ex.Unmapped {
		return VerbAccess{}, RequestException{}, false
	}
	return access, ex, true
}

func (m *resourceAccessMapping) Action(verb string) (string, bool) {
	access, ex, ok := m.lookup(verb)
	if !ok {
		return "", false
	}
	if ex.Action != "" {
		return ex.Action, true
	}
	return access.Translation.Action, true
}

func (m *resourceAccessMapping) ActionSets(verb string) []string {
	access, ex, ok := m.lookup(verb)
	if !ok || ex.NoActionSets {
		return nil
	}
	return access.Translation.ActionSets
}

func (m *resourceAccessMapping) Scope(name string) string {
	if m.wildcard {
		return wildcardScope
	}
	return m.prefix + name
}

func (m *resourceAccessMapping) Prefix() string {
	return m.prefix
}

func (m *resourceAccessMapping) AllActions() []string {
	requestVerbs := make([]string, 0, len(rbacVerbs))
	for verb := range rbacVerbs {
		requestVerbs = append(requestVerbs, verb)
	}
	sort.Strings(requestVerbs)

	actions := make([]string, 0, len(requestVerbs))
	for _, verb := range requestVerbs {
		if action, ok := m.Action(verb); ok && !slices.Contains(actions, action) {
			actions = append(actions, action)
		}
	}
	return actions
}

func (m *resourceAccessMapping) HasFolderSupport() bool {
	return m.folders
}

// SkipScope reports whether the verb's V0 action takes no scope.
func (m *resourceAccessMapping) SkipScope(verb string) bool {
	access, _, ok := m.lookup(verb)
	return ok && unscoped(access)
}

func (m *resourceAccessMapping) Resource() string {
	return m.resource
}

// SkipWildcard is false: every kind honours the "*" scope.
func (m *resourceAccessMapping) SkipWildcard() bool {
	return false
}

// resourceAccessRegistry serves the MapperRegistry interface from ResourceAccess
// declarations.
type resourceAccessRegistry map[string]map[string]*resourceAccessMapping

var _ MapperRegistry = resourceAccessRegistry(nil)

// NewResourceAccessRegistry returns a MapperRegistry built from the ResourceAccess
// declarations in resource_access_registry.go. It answers exactly as
// NewMapperRegistry does.
func NewResourceAccessRegistry() MapperRegistry {
	reg, err := newResourceAccessRegistry(resourceAccessDeclarations())
	if err != nil {
		panic(fmt.Sprintf("invalid ResourceAccess declarations: %v", err))
	}
	return reg
}

// NewMapperRegistryFor returns the registry built from ResourceAccess
// declarations when useResourceAccess is set, and the mapper otherwise. The
// authz.resourceAccessMapper feature toggle decides which.
func NewMapperRegistryFor(useResourceAccess bool) MapperRegistry {
	if useResourceAccess {
		return NewResourceAccessRegistry()
	}
	return NewMapperRegistry()
}

func newResourceAccessRegistry(declarations []ResourceAccess) (resourceAccessRegistry, error) {
	reg := resourceAccessRegistry{}
	for _, ra := range declarations {
		if err := ra.Validate(); err != nil {
			return nil, fmt.Errorf("%s/%s: %w", ra.Group, ra.Resource, err)
		}
		resources, ok := reg[ra.Group]
		if !ok {
			resources = map[string]*resourceAccessMapping{}
			reg[ra.Group] = resources
		}
		if _, ok := resources[ra.Resource]; ok {
			return nil, fmt.Errorf("%s/%s: declared twice", ra.Group, ra.Resource)
		}
		resources[ra.Resource] = newResourceAccessMapping(ra)
	}
	return reg, nil
}

func (r resourceAccessRegistry) Get(group, resource, subresource string) (Mapping, bool) {
	group, resource, subresource = datasourcek8s.AuthorizationResource(group, resource, subresource)

	resources, ok := r[group]
	if !ok {
		return nil, false
	}
	lookup := resource
	if subresource != "" {
		lookup = resource + "/" + subresource
	}
	m, ok := resources[lookup]
	if !ok {
		return nil, false
	}
	return m, true
}

func (r resourceAccessRegistry) GetAll(group string) []Mapping {
	mappings := r.ResourceMappings(group)
	if mappings == nil {
		return nil
	}
	out := make([]Mapping, 0, len(mappings))
	for _, mapping := range mappings {
		out = append(out, mapping.Mapping)
	}
	return out
}

func (r resourceAccessRegistry) ResourceMappings(group string) []ResourceMapping {
	resources, ok := r[group]
	if !ok {
		return nil
	}
	names := make([]string, 0, len(resources))
	for name := range resources {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]ResourceMapping, 0, len(names))
	for _, name := range names {
		out = append(out, ResourceMapping{APIResource: name, Mapping: resources[name]})
	}
	return out
}

func (r resourceAccessRegistry) GetGroups() []string {
	groups := make([]string, 0, len(r))
	for group := range r {
		groups = append(groups, group)
	}
	sort.Strings(groups)
	return groups
}
