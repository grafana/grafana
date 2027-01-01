package router

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana-plugin-sdk-go/v3/apis/apps/v1alpha1"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana-plugin-sdk-go/v3/routes"
	"github.com/grafana/grafana/pkg/util/errhttp"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// definitionDiscoveryGroups is where each served group is published as the
// GroupDefinition its backend serves, and below it each of the group's kinds as
// a KindDefinition. They are JSON as in a plugin manifest's apis, not
// Kubernetes objects, so the discovery group's resource list leaves them out.
// Hooks are left out of both. The path without a group lists the groups, with a
// summary of each (groupSummary) in place of its definition.
const (
	definitionDiscoveryList   = manifestDiscoveryPrefix + "/groups"
	definitionDiscoveryGroups = definitionDiscoveryList + "/"
)

var groupsResource = schema.GroupResource{Group: discoveryGroup, Resource: "groups"}

// definitionPath is a request for a group's definition, or for one of its kinds.
type definitionPath struct {
	group string
	kind  string // empty for the whole group
}

func parseDefinitionPath(path string) (definitionPath, bool) {
	rest, ok := strings.CutPrefix(path, definitionDiscoveryGroups)
	if !ok {
		return definitionPath{}, false
	}
	group, kind, hasKind := strings.Cut(rest, "/")
	if group == "" || hasKind && (kind == "" || strings.Contains(kind, "/")) {
		return definitionPath{}, false
	}
	return definitionPath{group: group, kind: kind}, true
}

func (p definitionPath) String() string {
	if p.kind == "" {
		return p.group
	}
	return p.group + "/" + p.kind
}

// definitionDocs holds one group's documents.
type definitionDocs struct {
	group cachedDoc
	kinds map[string]*cachedDoc
}

// lazyDefinitionDocs returns each backend's documents, by group. A group's are
// rendered on its first request, since most are never asked for. groups holds
// the published ones.
func lazyDefinitionDocs(ctx context.Context, backends []Backend, groups map[string]manifest.GroupDefinition) map[string]func() *definitionDocs {
	out := make(map[string]func() *definitionDocs, len(backends))
	for _, b := range backends {
		served := b.Group()
		group, ok := groups[served.Name]
		if !ok {
			group = stubGroupDefinition(served)
		}
		out[served.Name] = sync.OnceValue(func() *definitionDocs { return newDefinitionDocs(ctx, served, group) })
	}
	return out
}

// newDefinitionDocs renders group, or a stub of the served group when group does
// not convert, so a group that is served always has a definition.
func newDefinitionDocs(ctx context.Context, served metav1.APIGroup, group manifest.GroupDefinition) *definitionDocs {
	docs, err := renderDefinitionDocs(group)
	if err != nil {
		logging.FromContext(ctx).Warn("router: publishing only the versions of a group definition", "group", served.Name, "err", err)
		if docs, err = renderDefinitionDocs(stubGroupDefinition(served)); err != nil {
			return nil
		}
	}
	return docs
}

// stubGroupDefinition is the definition of a group the router knows only the
// versions of, such as one it forwards. It names no kinds, even those discovery
// lists: a kind without a schema or capabilities would claim the defaults.
func stubGroupDefinition(served metav1.APIGroup) manifest.GroupDefinition {
	out := manifest.GroupDefinition{Group: served.Name, PreferredVersion: served.PreferredVersion.Version}
	for _, v := range served.Versions {
		out.Versions = append(out.Versions, manifest.VersionDefinition{Name: v.Version, Served: true})
	}
	return out
}

func renderDefinitionDocs(def manifest.GroupDefinition) (*definitionDocs, error) {
	// The conversion may share or change what it is given.
	def = def.DeepCopy()
	// Hook scripts can be large, and API clients have no use for hooks.
	for name, kind := range def.Kinds {
		kind.Hooks = manifest.KindHooks{}
		def.Kinds[name] = kind
	}
	group, err := v1alpha1.GroupDefinitionFromManifest(def)
	if err != nil {
		return nil, err
	}
	for name, kind := range group.Kinds {
		// The SDK adds the deprecated plural for older readers of plugin
		// manifests, which these documents have none of.
		kind.Plural = nil //nolint:staticcheck
		group.Kinds[name] = kind
	}
	render := func(value any) (cachedDoc, error) {
		// The ETag is a hash of the body, so the body must not depend on map order.
		body, err := json.Marshal(value, json.Deterministic(true))
		if err != nil {
			return cachedDoc{}, err
		}
		return newCachedDoc("application/json", body), nil
	}
	docs := &definitionDocs{kinds: make(map[string]*cachedDoc, len(group.Kinds))}
	if docs.group, err = render(group); err != nil {
		return nil, err
	}
	for name, kind := range group.Kinds {
		doc, err := render(kind)
		if err != nil {
			return nil, err
		}
		docs.kinds[name] = &doc
	}
	return docs, nil
}

// definitionDoc returns the document at p, or nil when there is none that v
// may see. The caller has checked that v may see the group itself.
func (r *GrafanaRouter) definitionDoc(ctx context.Context, v view, p definitionPath) *cachedDoc {
	var docs *definitionDocs
	if published, ok := r.manifestDocs.Load().definitions[p.group]; ok {
		docs = published()
	} else if _, custom := r.customAPI(p.group); custom {
		for _, b := range r.customAPIBackends(ctx, v) {
			if b.Group().Name == p.group {
				group, ok := backendGroupDefinition(b)
				if !ok {
					group = stubGroupDefinition(b.Group())
				}
				docs = newDefinitionDocs(ctx, b.Group(), group)
				break
			}
		}
	}
	switch {
	case docs == nil:
		return nil
	case p.kind == "":
		return &docs.group
	default:
		return docs.kinds[p.kind]
	}
}

// serveDefinition serves the document at p. A hidden group, a missing group and
// a missing kind get the same 404.
func (r *GrafanaRouter) serveDefinition(w http.ResponseWriter, req *http.Request, v view, p definitionPath, hidden bool) {
	var doc *cachedDoc
	if !hidden {
		doc = r.definitionDoc(req.Context(), v, p)
	}
	if doc == nil {
		_ = errhttp.Write(req.Context(), apierrors.NewNotFound(groupsResource, p.String()), w)
		return
	}
	serveCachedDoc(w, req, doc)
}

// groupSummaryList is the list of groups: what each one has, without the
// schemas and routes that make a definition large.
type groupSummaryList struct {
	APIVersion string         `json:"apiVersion"`
	Kind       string         `json:"kind"`
	Items      []groupSummary `json:"items"`
}

// groupSummary describes one group. Its versions are the ones /apis lists.
type groupSummary struct {
	Group            string         `json:"group"`
	Plugin           string         `json:"plugin"` // the plugin's ID, empty when unknown
	Backend          backendSummary `json:"backend"`
	PreferredVersion string         `json:"preferredVersion"`
	Versions         []string       `json:"versions"`
	Routes           *routeSummary  `json:"routes,omitempty"` // nil when it has none, or they are not known
	// Kinds is nil, and left out, when the router does not know them.
	Kinds []kindSummary `json:"kinds,omitzero"`
}

type kindSummary struct {
	Kind          string   `json:"kind"`
	Resource      string   `json:"resource"`
	ClusterScoped bool     `json:"clusterScoped,omitempty"`
	Versions      []string `json:"versions"`
	// Capabilities are as in the kind's definition: only what it declares, so
	// an absent one has its default.
	Capabilities *v1alpha1.PluginManifestKindCapabilities `json:"capabilities,omitempty"`
	Hooks        *hookSummary                             `json:"hooks,omitempty"`
}

// hookSummary lists the engines that run each kind of hook in the served
// versions, sorted: a rule can have its own, and so can a version. pluginEngine
// calls the plugin, and the router runs the others itself.
type hookSummary struct {
	Mutation   []string `json:"mutation,omitempty"`
	Validation []string `json:"validation,omitempty"`
	Conversion []string `json:"conversion,omitempty"`
}

const pluginEngine = "plugin"

func (h *hookSummary) callPlugin() bool {
	return h != nil && (slices.Contains(h.Mutation, pluginEngine) || slices.Contains(h.Validation, pluginEngine) || slices.Contains(h.Conversion, pluginEngine))
}

// summarizeHooks returns nil when no hook applies to versions.
func summarizeHooks(hooks manifest.KindHooks, versions []string) *hookSummary {
	distinct := func(engines []string) []string {
		slices.Sort(engines)
		return slices.Compact(engines)
	}
	admission := func(rules ...manifest.AdmissionHook) []string {
		var engines []string
		for _, rule := range rules {
			for _, version := range versions {
				if handler, ok := rule.Handler(version); ok {
					engines = append(engines, handler.Engine)
				}
			}
		}
		return distinct(engines)
	}
	out := hookSummary{Validation: admission(hooks.Validation...)}
	if hooks.Mutation != nil {
		out.Mutation = admission(*hooks.Mutation)
	}
	for _, rule := range hooks.Conversions {
		// A noop says that two versions are the same, so nothing runs.
		if rule.Engine != "noop" {
			out.Conversion = append(out.Conversion, rule.Engine)
		}
	}
	out.Conversion = distinct(out.Conversion)
	if len(out.Mutation)+len(out.Validation)+len(out.Conversion) == 0 {
		return nil
	}
	return &out
}

// routeSummary counts the custom routes, each method of a path as one. Versions
// can differ, so each count is the highest any served version has: an
// indication, not a total.
type routeSummary struct {
	Cluster    int `json:"cluster,omitempty"`
	Namespaced int `json:"namespaced,omitempty"`
	// Kind is how many are below one object, for all kinds together.
	Kind int `json:"kind,omitempty"`
}

// summarizeRoutes returns nil when versions have no custom routes.
func summarizeRoutes(group manifest.GroupDefinition, versions []string) *routeSummary {
	var out routeSummary
	for _, v := range group.Versions {
		if !slices.Contains(versions, v.Name) {
			continue
		}
		paths, err := v.ResolvedPaths(group.Kinds)
		if err != nil {
			continue // nothing serves conflicting routes
		}
		var objects []string
		for _, name := range group.KindNamesForVersion(v.Name) {
			prefix := group.Kinds[name].Resource + "/{name}/"
			if group.Kinds[name].ClusterScoped == nil {
				prefix = routes.NamespacedPrefix + "/" + prefix
			}
			objects = append(objects, prefix)
		}
		var count routeSummary
		for path, props := range paths {
			path = strings.TrimPrefix(path, "/")
			operations := len(routes.Operations(&props))
			switch {
			case slices.ContainsFunc(objects, func(prefix string) bool { return strings.HasPrefix(path, prefix) }):
				count.Kind += operations
			case strings.HasPrefix(path, routes.NamespacedPrefix+"/"):
				count.Namespaced += operations
			default:
				count.Cluster += operations
			}
		}
		out.Cluster = max(out.Cluster, count.Cluster)
		out.Namespaced = max(out.Namespaced, count.Namespaced)
		out.Kind = max(out.Kind, count.Kind)
	}
	if out == (routeSummary{}) {
		return nil
	}
	return &out
}

// buildGroupSummaries renders the list of the backends' groups. Unlike the
// manifests, it has the groups with only a stub definition.
func buildGroupSummaries(ctx context.Context, backends []Backend, groups map[string]manifest.GroupDefinition) cachedDoc {
	list := groupSummaryList{APIVersion: discoveryGroupVersion.GroupVersion, Kind: "GroupSummaryList", Items: []groupSummary{}}
	for _, b := range sortedManifestBackends(backends) {
		name := b.Group().Name
		group, ok := groups[name]
		if !ok {
			summary := summarizeGroup(b, manifest.GroupDefinition{}, nil)
			summary.Kinds = nil
			list.Items = append(list.Items, summary)
			continue
		}
		capabilities, err := kindCapabilities(group)
		if err != nil {
			logging.FromContext(ctx).Warn("router: listing a group without its kinds' capabilities", "group", name, "err", err)
		}
		list.Items = append(list.Items, summarizeGroup(b, group, capabilities))
	}
	return newJSONDoc(list)
}

// kindCapabilities returns the capabilities each kind declares, by kind, in the
// JSON form of its definition. The SDK converts only whole groups, so it is
// given one with nothing else in it, which skips the schemas.
func kindCapabilities(group manifest.GroupDefinition) (map[string]*v1alpha1.PluginManifestKindCapabilities, error) {
	only := manifest.GroupDefinition{Group: group.Group, Kinds: make(map[string]manifest.KindDefinition, len(group.Kinds))}
	for name, kind := range group.Kinds {
		only.Kinds[name] = manifest.KindDefinition{Resource: kind.Resource, Capabilities: kind.Capabilities}
	}
	converted, err := v1alpha1.GroupDefinitionFromManifest(only)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*v1alpha1.PluginManifestKindCapabilities, len(converted.Kinds))
	for name, kind := range converted.Kinds {
		out[name] = kind.Capabilities
	}
	return out, nil
}

func summarizeGroup(b Backend, group manifest.GroupDefinition, capabilities map[string]*v1alpha1.PluginManifestKindCapabilities) groupSummary {
	served := b.Group()
	out := groupSummary{
		Group: served.Name, Plugin: backendPluginID(b), PreferredVersion: served.PreferredVersion.Version,
		Versions: make([]string, 0, len(served.Versions)), Kinds: []kindSummary{},
	}
	for _, v := range served.Versions {
		out.Versions = append(out.Versions, v.Version)
	}
	// A version that rewrites to another has that one's kinds.
	declaredIn := make(map[string]string, len(group.Versions))
	for _, v := range group.Versions {
		declaredIn[v.Name] = cmp.Or(v.Rewrite, v.Name)
	}
	servedDeclarations := make([]string, 0, len(out.Versions))
	for _, version := range out.Versions {
		servedDeclarations = append(servedDeclarations, declaredIn[version])
	}
	out.Backend = summarizeBackend(b, group, servedDeclarations)
	out.Routes = summarizeRoutes(group, servedDeclarations)
	for _, name := range slices.Sorted(maps.Keys(group.Kinds)) {
		kind := group.Kinds[name]
		summary := kindSummary{Kind: name, Resource: kind.Resource, ClusterScoped: kind.ClusterScoped != nil, Capabilities: capabilities[name]}
		var declared []string
		for _, version := range out.Versions {
			if _, ok := kind.Versions[declaredIn[version]]; ok {
				summary.Versions = append(summary.Versions, version)
				declared = append(declared, declaredIn[version])
			}
		}
		if len(summary.Versions) > 0 {
			summary.Hooks = summarizeHooks(kind.Hooks, declared)
			out.Kinds = append(out.Kinds, summary)
		}
	}
	return out
}

// groupSummariesFor returns the list of the groups v may see.
func (r *GrafanaRouter) groupSummariesFor(ctx context.Context, v view) *cachedDoc {
	if v.namespace != "" {
		entry, visible := r.scopedViewDocs(ctx, v)
		return entry.summaries.get(func() cachedDoc {
			return buildGroupSummaries(ctx, visible, publishedGroups(visible, r.builtinGroups))
		})
	}
	docs := r.manifestDocs.Load()
	summaries := &docs.publicSummaries
	if v.internal {
		summaries = &docs.internalSummaries
	}
	return summaries.get(func() cachedDoc { return buildGroupSummaries(ctx, docs.backendsIn(v.internal), docs.groups) })
}
