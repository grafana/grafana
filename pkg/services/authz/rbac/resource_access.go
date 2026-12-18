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
	// nameParam stands for the folder or resource name in an /api scope.
	nameParam = "{name}"
	// wildcardScope is the /api scope that grants a verb on every resource.
	wildcardScope = "*"
	// folderScope is the /api scope that grants a verb in a folder.
	folderScope = "folders:uid:" + nameParam
	// rootScope is the /api scope that grants a verb at the root.
	rootScope = "folders:uid:general"
)

// Rule versions. A rule version is a frozen statement of what a grant means: where
// each internal verb can be granted, and under which conditions. A kind starts
// with RulesV1 and adds a version only when its rules change.
const (
	RulesV1 = "v1"
	// CurrentRules is the rule version every kind declares.
	CurrentRules = RulesV1
)

// VersionStatus says whether grants may still be written in a rule version.
type VersionStatus string

const (
	// VersionSupported is a rule version new and existing grants may use.
	VersionSupported VersionStatus = "supported"
	// VersionDeprecated keeps working; its lines are flagged and migrated.
	VersionDeprecated VersionStatus = "deprecated"
)

// ResourceAccess registers one resource with the authorization service, in
// three parts: the internal verbs Check accepts, the rule versions that say what
// a grant means, and the /api translation onto those rules. Every kind the
// mapper knew is declared in resource_access_registry.go.
type ResourceAccess struct {
	// Group is the API group, such as dashboard.grafana.app.
	Group string
	// Resource is the API resource, such as dashboards, or a subresource written
	// as dashboards/annotations.
	Resource string
	// Verbs are the internal verbs Check accepts for this resource: get, create,
	// update, delete, get_permissions or set_permissions. A verb left out is
	// denied. List and watch are checked as get, patch as update and
	// deletecollection as delete.
	Verbs map[string]InternalVerb
	// Rules holds each rule version, keyed by its name, such as RulesV1.
	// CurrentRules is required.
	Rules map[string]RuleVersion
	// Legacy is how /api actions and scopes map onto the rules. It exists only
	// for /api, and is deleted with it.
	Legacy []LegacyPermission
}

// InternalVerb is what the caller must pass in Check for one verb.
type InternalVerb struct {
	// FolderRequired is set when the caller passes the parent folder: a rule for
	// this verb can be granted on folders.
	FolderRequired bool
}

// RuleVersion is one version of a resource's rules.
type RuleVersion struct {
	// Status is VersionSupported or VersionDeprecated.
	Status VersionStatus
	// Verbs holds the rule for each internal verb, keyed by the verb. A grant
	// in this version names these verbs.
	Verbs map[string]Rule
}

// Rule is what granting one internal verb means in a rule version.
type Rule struct {
	// Locations lists where a binding may point for the verb.
	Locations []Location
}

// LegacyPermission is one /api action, and how its scopes map onto the verbs
// of a rule version.
//
// Two entries may share an action when /api checks one action differently per
// verb; they grant different verbs.
type LegacyPermission struct {
	// Action is the /api action, such as dashboards:read.
	Action string
	// RuleVersion is the rule version the action maps to, such as RulesV1.
	RuleVersion string
	// Verbs lists the internal verbs the action grants.
	Verbs []string
	// Locations lists where /api can grant the action. Each one is a location
	// of the rule for every verb in Verbs.
	Locations []Location
	// Scopes lists the /api scopes for each location, with {name} standing for
	// the folder or resource name; the first one is the one written back.
	//
	// stack starts with "*", or with "" for an action that takes no scope; such
	// an action is granted on the stack only.
	//
	// item is how /api names one resource, such as dashboards:uid:{name}, and is
	// the same on every entry of a kind: a check on one resource asks for it,
	// and a list trims it from granted scopes to find item names. It is listed
	// even where item is not a location, such as for alert rules, which /api
	// still checks against alert.rules:uid:{name}.
	Scopes map[Location][]string
	// Requests holds the Kubernetes request verbs whose /api translation
	// departs from the verb they are checked as. Each entry is an /api quirk,
	// kept so that answers do not change; list it as a discrepancy before
	// removing it.
	Requests map[string]RequestException
}

// RequestException is how one Kubernetes request verb departs from the verb it
// collapses onto, such as deletecollection onto delete.
type RequestException struct {
	// Unmapped leaves the request verb without an /api action, so it is denied.
	Unmapped bool
	// Action replaces the entry's /api action.
	Action string
	// NoActionSets drops the action sets that grant the entry's verbs.
	NoActionSets bool
}

// GlobalRole is a role Grafana ships. The ones declared here are the levels
// /api writes as action sets, such as folders:edit.
type GlobalRole struct {
	// Name is the GlobalRole's name, such as folder-edit.
	Name string
	// Permissions lists what the role grants, one line per resource.
	Permissions []PermissionLine
	// Translation is the role's /api spelling.
	Translation GlobalRoleTranslation
}

// PermissionLine grants verbs of one resource, in one rule version.
type PermissionLine struct {
	// Group and Resource name the resource, as its ResourceAccess does.
	Group    string
	Resource string
	// PermissionVersion is the rule version the line is written in.
	PermissionVersion string
	// Verbs lists internal verbs of that rule version.
	Verbs []string
}

// GlobalRoleTranslation is how /api writes a GlobalRole.
type GlobalRoleTranslation struct {
	// ActionSet is the /api action set the role is, such as folders:edit.
	ActionSet string
}

// Validate reports the first rule the declaration breaks.
func (ra ResourceAccess) Validate() error {
	if ra.Group == "" || ra.Resource == "" {
		return errors.New("group and resource are required")
	}
	if len(ra.Verbs) == 0 {
		return errors.New("at least one verb is required")
	}
	for _, verb := range sortedVerbs(ra.Verbs) {
		if !slices.Contains(distinctRBACVerbs, verb) {
			return fmt.Errorf("verb %s: unknown verb, want one of %v", verb, distinctRBACVerbs)
		}
	}
	if _, ok := ra.Rules[CurrentRules]; !ok {
		return fmt.Errorf("rule version %s is required", CurrentRules)
	}
	for _, name := range sortedRuleVersions(ra.Rules) {
		if err := ra.validateRuleVersion(name, ra.Rules[name]); err != nil {
			return fmt.Errorf("rules %s: %w", name, err)
		}
	}

	// The parent folder is required exactly where a rule can be granted on
	// folders.
	for _, verb := range sortedVerbs(ra.Verbs) {
		onFolders := false
		for _, rv := range ra.Rules {
			if rule, ok := rv.Verbs[verb]; ok && slices.Contains(rule.Locations, LocationFolders) {
				onFolders = true
			}
		}
		if ra.Verbs[verb].FolderRequired != onFolders {
			return fmt.Errorf("verb %s: FolderRequired must be %t: it is set exactly when a rule for the verb lists folders", verb, onFolders)
		}
	}

	return ra.validateLegacy()
}

func (ra ResourceAccess) validateRuleVersion(name string, rv RuleVersion) error {
	if !validRuleVersionName(name) {
		return errors.New("a rule version is named v1, v2, and so on")
	}
	if rv.Status != VersionSupported && rv.Status != VersionDeprecated {
		return fmt.Errorf("status %q, want %q or %q", rv.Status, VersionSupported, VersionDeprecated)
	}
	if len(rv.Verbs) == 0 {
		return errors.New("at least one verb is required")
	}
	for _, verb := range sortedRuleVerbs(rv.Verbs) {
		if _, ok := ra.Verbs[verb]; !ok {
			return fmt.Errorf("verb %s is not a declared verb", verb)
		}
		if err := validateLocations(rv.Verbs[verb].Locations); err != nil {
			return fmt.Errorf("verb %s: %w", verb, err)
		}
	}
	if name == CurrentRules {
		for _, verb := range sortedVerbs(ra.Verbs) {
			if _, ok := rv.Verbs[verb]; !ok {
				return fmt.Errorf("verb %s has no rule: the current rule version covers every verb", verb)
			}
		}
	}
	return nil
}

func validRuleVersionName(name string) bool {
	digits, ok := strings.CutPrefix(name, "v")
	if !ok || digits == "" || digits[0] == '0' {
		return false
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func validateLocations(locations []Location) error {
	if len(locations) == 0 {
		return errors.New("at least one location is required")
	}
	seen := map[Location]bool{}
	for _, loc := range locations {
		if !slices.Contains(locationOrder, loc) {
			return fmt.Errorf("unknown location %q", loc)
		}
		if seen[loc] {
			return fmt.Errorf("location %q listed twice", loc)
		}
		seen[loc] = true
	}
	return nil
}

// validateLegacy checks the /api translation.
func (ra ResourceAccess) validateLegacy() error {
	grantedBy := map[string]string{}
	itemScope := ""
	inFolders := 0
	for _, lp := range ra.Legacy {
		if lp.Action == "" {
			return errors.New("legacy: action is required")
		}
		if err := ra.validateLegacyPermission(lp); err != nil {
			return fmt.Errorf("legacy %s: %w", lp.Action, err)
		}
		for _, verb := range lp.Verbs {
			if other, ok := grantedBy[verb]; ok {
				return fmt.Errorf("legacy: verb %s is granted by %s and %s: at most one /api action per verb", verb, other, lp.Action)
			}
			grantedBy[verb] = lp.Action
		}
		scope := lp.Scopes[LocationItem][0]
		if itemScope == "" {
			itemScope = scope
		} else if scope != itemScope {
			return fmt.Errorf("legacy %s: item scope %q differs from %q: every entry names one resource the same way", lp.Action, scope, itemScope)
		}
		if slices.Contains(lp.Locations, LocationFolders) {
			inFolders++
		}
	}
	// /api inherits grants from folders for a whole kind, not for some verbs.
	if inFolders != 0 && inFolders != len(ra.Legacy) {
		return errors.New("legacy: folders must be a location of every entry or of none")
	}
	return nil
}

func (ra ResourceAccess) validateLegacyPermission(lp LegacyPermission) error {
	rv, ok := ra.Rules[lp.RuleVersion]
	if !ok {
		return fmt.Errorf("maps to rule version %q, which is not declared", lp.RuleVersion)
	}
	if len(lp.Verbs) == 0 {
		return errors.New("grants at least one verb")
	}
	if err := validateLocations(lp.Locations); err != nil {
		return err
	}
	for i, verb := range lp.Verbs {
		if slices.Contains(lp.Verbs[:i], verb) {
			return fmt.Errorf("grants %s twice", verb)
		}
		rule, ok := rv.Verbs[verb]
		if !ok {
			return fmt.Errorf("grants %s, which rules %s does not declare", verb, lp.RuleVersion)
		}
		// /api never grants more than the rule does.
		for _, loc := range lp.Locations {
			if !slices.Contains(rule.Locations, loc) {
				return fmt.Errorf("grants %s at %q, which is not a location of rules %s for %s", verb, loc, lp.RuleVersion, verb)
			}
		}
	}

	seen := map[Location]bool{}
	for _, loc := range lp.Locations {
		seen[loc] = true
	}
	for _, loc := range locationOrder {
		scopes, listed := lp.Scopes[loc]
		if listed && len(scopes) == 0 {
			return fmt.Errorf("scopes.%s is empty", loc)
		}
		switch {
		case seen[loc] && !listed:
			return fmt.Errorf("scopes has no scope for location %q", loc)
		case listed && !seen[loc] && loc != LocationItem:
			return fmt.Errorf("scopes lists %q, which is not a location", loc)
		}
	}
	for loc := range lp.Scopes {
		if !slices.Contains(locationOrder, loc) {
			return fmt.Errorf("scopes lists unknown location %q", loc)
		}
	}

	stack := lp.Scopes[LocationStack]
	if len(stack) == 0 {
		return errors.New("scopes.stack is required")
	}
	if !slices.Contains(stack, wildcardScope) {
		return fmt.Errorf(`stack scopes must include %q`, wildcardScope)
	}
	if unscoped(lp) && !slices.Equal(lp.Locations, []Location{LocationStack}) {
		return errors.New("an action that takes no scope is granted on the stack only")
	}

	item := lp.Scopes[LocationItem]
	if len(item) == 0 {
		return errors.New("scopes.item is required: it names one resource in /api")
	}
	if !strings.HasSuffix(item[0], nameParam) || strings.Count(item[0], nameParam) != 1 {
		return fmt.Errorf("item scope %q must end with %s, once", item[0], nameParam)
	}
	if root, _, ok := strings.Cut(item[0], ":"); !ok || root == "" {
		return fmt.Errorf("item scope %q must start with a resource and a colon", item[0])
	}
	if scopes, ok := lp.Scopes[LocationRoot]; ok && scopes[0] != rootScope {
		return fmt.Errorf("the first root scope must be %q, got %q", rootScope, scopes[0])
	}
	if scopes, ok := lp.Scopes[LocationFolders]; ok && scopes[0] != folderScope {
		return fmt.Errorf("the first folders scope must be %q, got %q", folderScope, scopes[0])
	}

	for _, request := range sortedRequests(lp.Requests) {
		ex := lp.Requests[request]
		verb, ok := rbacVerbs[request]
		if !ok || request == verb || !slices.Contains(lp.Verbs, verb) {
			return fmt.Errorf("request verb %q does not collapse onto a verb this action grants", request)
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

// FallbackAction is the /api spelling of a Role line that no Legacy entry
// covers exactly, such as create alone on settings, or any line in a later
// rule version: <group>/<resource>:<verb>, scoped as V1 lines are. It is
// generated, and read-only in /api.
func FallbackAction(group, resource, verb string) string {
	return group + "/" + resource + ":" + verb
}

// fallbackCollides reports whether the fallback spelling of a verb is already a
// Legacy action that grants something else. A line that would need that
// spelling has no /api form, so the write API refuses it while /api is in use.
func (ra ResourceAccess) fallbackCollides(verb string) bool {
	action := FallbackAction(ra.Group, ra.Resource, verb)
	for _, lp := range ra.Legacy {
		if lp.Action == action && !slices.Equal(lp.Verbs, []string{verb}) {
			return true
		}
	}
	return false
}

// validateGlobalRoles checks the GlobalRoles against the resources they grant:
// each line names a declared resource, rule version and verbs.
func validateGlobalRoles(roles []GlobalRole, declarations []ResourceAccess) error {
	byKind := map[string]ResourceAccess{}
	for _, ra := range declarations {
		byKind[ra.Group+"/"+ra.Resource] = ra
	}
	names := map[string]bool{}
	actionSets := map[string]bool{}
	for _, role := range roles {
		if role.Name == "" {
			return errors.New("global role: name is required")
		}
		if names[role.Name] {
			return fmt.Errorf("global role %s: declared twice", role.Name)
		}
		names[role.Name] = true
		if set := role.Translation.ActionSet; set != "" {
			if actionSets[set] {
				return fmt.Errorf("global role %s: action set %s names another role too", role.Name, set)
			}
			actionSets[set] = true
		}
		lines := map[string]bool{}
		for _, line := range role.Permissions {
			kind := line.Group + "/" + line.Resource
			ra, ok := byKind[kind]
			if !ok {
				return fmt.Errorf("global role %s: %s is not a declared resource", role.Name, kind)
			}
			if lines[kind] {
				return fmt.Errorf("global role %s: %s has two lines", role.Name, kind)
			}
			lines[kind] = true
			rv, ok := ra.Rules[line.PermissionVersion]
			if !ok {
				return fmt.Errorf("global role %s: %s has no rule version %q", role.Name, kind, line.PermissionVersion)
			}
			if len(line.Verbs) == 0 {
				return fmt.Errorf("global role %s: %s grants no verb", role.Name, kind)
			}
			for i, verb := range line.Verbs {
				if _, ok := rv.Verbs[verb]; !ok {
					return fmt.Errorf("global role %s: %s rules %s declare no verb %s", role.Name, kind, line.PermissionVersion, verb)
				}
				if slices.Contains(line.Verbs[:i], verb) {
					return fmt.Errorf("global role %s: %s grants %s twice", role.Name, kind, verb)
				}
			}
		}
	}
	return nil
}

// unscoped reports whether the /api action takes no scope.
func unscoped(lp LegacyPermission) bool {
	stack := lp.Scopes[LocationStack]
	return len(stack) > 0 && stack[0] == ""
}

func sortedVerbs(verbs map[string]InternalVerb) []string {
	out := make([]string, 0, len(verbs))
	for verb := range verbs {
		out = append(out, verb)
	}
	sort.Strings(out)
	return out
}

func sortedRuleVerbs(verbs map[string]Rule) []string {
	out := make([]string, 0, len(verbs))
	for verb := range verbs {
		out = append(out, verb)
	}
	sort.Strings(out)
	return out
}

func sortedRuleVersions(rules map[string]RuleVersion) []string {
	out := make([]string, 0, len(rules))
	for name := range rules {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func sortedRequests(requests map[string]RequestException) []string {
	out := make([]string, 0, len(requests))
	for request := range requests {
		out = append(out, request)
	}
	sort.Strings(out)
	return out
}

// legacyPermission returns the /api entry that grants an internal verb.
func (ra ResourceAccess) legacyPermission(verb string) (LegacyPermission, bool) {
	for _, lp := range ra.Legacy {
		if slices.Contains(lp.Verbs, verb) {
			return lp, true
		}
	}
	return LegacyPermission{}, false
}

// resourceAccessMapping serves the Mapping interface from a ResourceAccess,
// answering with its /api translation: the Mapping interface speaks /api.
type resourceAccessMapping struct {
	access ResourceAccess
	// actionSets lists, for each internal verb, the action sets whose
	// GlobalRole grants it on this resource.
	actionSets map[string][]string
	prefix     string
	resource   string
	folders    bool
	// wildcard is set when every /api entry is granted on the stack only, with
	// a scope: a check on one resource then asks for "*".
	wildcard bool
}

var _ Mapping = (*resourceAccessMapping)(nil)

func newResourceAccessMapping(ra ResourceAccess, roles []GlobalRole) *resourceAccessMapping {
	// Validate checked that every /api entry names one resource the same way.
	itemScope := ra.Legacy[0].Scopes[LocationItem][0]
	resource, _, _ := strings.Cut(itemScope, ":")
	m := &resourceAccessMapping{
		access:     ra,
		actionSets: map[string][]string{},
		prefix:     strings.TrimSuffix(itemScope, nameParam),
		resource:   resource,
		wildcard:   true,
	}
	for _, role := range roles {
		for _, line := range role.Permissions {
			if line.Group != ra.Group || line.Resource != ra.Resource {
				continue
			}
			for _, verb := range line.Verbs {
				m.actionSets[verb] = append(m.actionSets[verb], role.Translation.ActionSet)
			}
		}
	}
	for _, lp := range ra.Legacy {
		if slices.Contains(lp.Locations, LocationFolders) {
			m.folders = true
		}
		if unscoped(lp) || !slices.Equal(lp.Locations, []Location{LocationStack}) {
			m.wildcard = false
		}
	}
	return m
}

// lookup returns the /api entry a Kubernetes request verb resolves to, and
// whether it maps to an /api action at all.
func (m *resourceAccessMapping) lookup(requestVerb string) (LegacyPermission, RequestException, bool) {
	verb, ok := rbacVerbs[requestVerb]
	if !ok {
		return LegacyPermission{}, RequestException{}, false
	}
	if _, ok := m.access.Verbs[verb]; !ok {
		return LegacyPermission{}, RequestException{}, false
	}
	lp, ok := m.access.legacyPermission(verb)
	if !ok {
		return LegacyPermission{}, RequestException{}, false
	}
	ex := lp.Requests[requestVerb]
	if ex.Unmapped {
		return LegacyPermission{}, RequestException{}, false
	}
	return lp, ex, true
}

func (m *resourceAccessMapping) Action(verb string) (string, bool) {
	p, ex, ok := m.lookup(verb)
	if !ok {
		return "", false
	}
	if ex.Action != "" {
		return ex.Action, true
	}
	return p.Action, true
}

func (m *resourceAccessMapping) ActionSets(verb string) []string {
	_, ex, ok := m.lookup(verb)
	if !ok || ex.NoActionSets {
		return nil
	}
	return m.actionSets[rbacVerbs[verb]]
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

// SkipScope reports whether the verb's /api action takes no scope.
func (m *resourceAccessMapping) SkipScope(verb string) bool {
	p, _, ok := m.lookup(verb)
	return ok && unscoped(p)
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
	reg, err := newResourceAccessRegistry(resourceAccessDeclarations(), globalRoleDeclarations())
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

func newResourceAccessRegistry(declarations []ResourceAccess, roles []GlobalRole) (resourceAccessRegistry, error) {
	if err := validateGlobalRoles(roles, declarations); err != nil {
		return nil, err
	}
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
		if len(ra.Legacy) == 0 {
			return nil, fmt.Errorf("%s/%s: the mapper registry needs an /api translation", ra.Group, ra.Resource)
		}
		resources[ra.Resource] = newResourceAccessMapping(ra, roles)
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
