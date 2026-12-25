// Package searchroutes mounts the search API on every namespaced kind a manifest
// declares, unless the kind opts out.
//
// It exists as glue because the routes are the same for every kind and so belong
// to no single builder, and because both the single-tenant and multi-tenant
// apiservers mount them from wiring that mirrors each other.
package searchroutes

import (
	"slices"
	"strings"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	searchv0 "github.com/grafana/grafana/pkg/apis/search/v0alpha1"
	appsdkapiserver "github.com/grafana/grafana/pkg/apiserver/appsdk"
	"github.com/grafana/grafana/pkg/infra/tracing"
	searchapi "github.com/grafana/grafana/pkg/registry/apis/search"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/authorization/authorizer"
)

// namespacedScope is the manifest's spelling for a kind that lives in a
// namespace. Cluster-scoped kinds have no namespace to search within.
const namespacedScope = "Namespaced"

type Options struct {
	HybridEnabled bool
}

// Build returns the search, trash and hybrid routes to mount, or nil when all are off or
// there is no client to serve them with.
//
// Trash has a separate allowlist because it grants access differently from search.
// See resource.TrashSearchAllowed.
//
// builders and installers are the two ways a kind reaches the apiserver; a route
// is only mounted on a group version one of them actually serves.
func Build(
	searchEnabled bool,
	trashEnabled bool,
	tracer tracing.Tracer,
	index resourcepb.ResourceIndexClient,
	builders []builder.APIGroupBuilder,
	installers []appsdkapiserver.AppInstaller,
	opts Options,
) []builder.GroupVersionRoutes {
	return BuildFromManifests(resource.AppManifests(), searchEnabled, trashEnabled, tracer, index, builders, installers, opts)
}

// BuildFromManifests is Build with the kind declarations supplied by the caller.
//
// A host that learns about apps after it starts can pass those manifests here,
// merged with the compiled-in set, and their kinds are mounted like any other.
// Build supplies the compiled-in set. Both add builder manifests, and installer
// manifests for hybrid routes only.
//
// The provider is built from the manifests passed in, so a route can only ever
// validate against the declarations it was mounted from.
//
// Panics on a bad declaration, because in a compiled-in manifest that is a bug.
func BuildFromManifests(
	manifests []*app.ManifestData,
	searchEnabled bool,
	trashEnabled bool,
	tracer tracing.Tracer,
	index resourcepb.ResourceIndexClient,
	builders []builder.APIGroupBuilder,
	installers []appsdkapiserver.AppInstaller,
	opts Options,
) []builder.GroupVersionRoutes {
	builderManifests := builder.ManifestsFromBuilders(builders)
	served := builder.ServedGroupVersions(builders, installers)
	routes, err := BuildForServedGroupVersions(
		slices.Concat(manifests, builderManifests),
		served,
		searchEnabled,
		trashEnabled,
		tracer,
		index,
		Options{},
	)
	if err != nil {
		panic(err.Error())
	}
	if !opts.HybridEnabled {
		return routes
	}

	// Installer manifests enable hybrid opt-in without exposing new lexical or
	// trash routes, which default to enabled when a declaration is omitted.
	manifests = slices.Clone(manifests)
	for _, installer := range installers {
		manifests = append(manifests, installer.ManifestData())
	}
	hybridRoutes, err := BuildForServedGroupVersions(
		append(manifests, builderManifests...), served, false, false, tracer, index, opts,
	)
	if err != nil {
		panic(err.Error())
	}
	for _, hybrid := range hybridRoutes {
		i := slices.IndexFunc(routes, func(r builder.GroupVersionRoutes) bool {
			return r.GroupVersion == hybrid.GroupVersion
		})
		if i < 0 {
			routes = append(routes, hybrid)
		} else {
			routes[i].Routes.Namespace = append(routes[i].Routes.Namespace, hybrid.Routes.Namespace...)
		}
	}
	return routes
}

// BuildForServedGroupVersions is BuildFromManifests for a host that has no
// builders or installers to derive the served group versions from, such as one
// serving its kinds as custom resource definitions.
//
// Returns an error rather than panicking, because manifests read at runtime can
// be malformed without this build being at fault.
func BuildForServedGroupVersions(
	manifests []*app.ManifestData,
	served map[schema.GroupVersion]bool,
	searchEnabled bool,
	trashEnabled bool,
	tracer tracing.Tracer,
	index resourcepb.ResourceIndexClient,
	opts Options,
) ([]builder.GroupVersionRoutes, error) {
	return build(manifestKinds(manifests, served), func() (resource.SearchFieldsProvider, error) {
		return resource.ManifestBackedProvider(manifests...)
	}, searchEnabled, trashEnabled, tracer, index, opts)
}

// BuildForServedGroups is BuildForServedGroupVersions for plugin SDK groups,
// such as those of an app plugin.
func BuildForServedGroups(
	groups []manifest.GroupDefinition,
	served map[schema.GroupVersion]bool,
	searchEnabled bool,
	trashEnabled bool,
	tracer tracing.Tracer,
	index resourcepb.ResourceIndexClient,
	opts Options,
) ([]builder.GroupVersionRoutes, error) {
	return build(groupKinds(groups, served), func() (resource.SearchFieldsProvider, error) {
		return groupSearchFields(groups)
	}, searchEnabled, trashEnabled, tracer, index, opts)
}

// servedKind is one served version of a kind, as the search routes read it.
type servedKind struct {
	gv                    schema.GroupVersion
	kind                  string
	resource              string
	namespaced            bool
	search, trash, hybrid bool
}

func manifestKinds(manifests []*app.ManifestData, served map[schema.GroupVersion]bool) []servedKind {
	var out []servedKind
	for _, m := range manifests {
		if m == nil {
			continue
		}
		for _, version := range m.Versions {
			gv := schema.GroupVersion{Group: m.Group, Version: version.Name}
			if !version.Served || !served[gv] {
				continue
			}
			for _, kind := range version.Kinds {
				out = append(out, servedKind{
					gv: gv, kind: kind.Kind, resource: kind.Resource,
					namespaced: kind.Scope == namespacedScope,
					search:     kind.HasSearchEndpoint(),
					trash:      kind.HasTrashEndpoint(),
					hybrid:     kind.HasHybridEndpoint(),
				})
			}
		}
	}
	return out
}

// groupKinds reads the served versions of each group. A version that rewrites
// to another has no kinds of its own.
func groupKinds(groups []manifest.GroupDefinition, served map[schema.GroupVersion]bool) []servedKind {
	var out []servedKind
	for _, group := range groups {
		for _, version := range group.Versions {
			gv := schema.GroupVersion{Group: group.Group, Version: version.Name}
			if !version.Served || version.Rewrite != "" || !served[gv] {
				continue
			}
			for _, name := range group.KindNamesForVersion(version.Name) {
				kind := group.Kinds[name]
				out = append(out, servedKind{
					gv: gv, kind: name, resource: kind.Resource,
					namespaced: kind.ClusterScoped == nil,
					search:     kind.Capabilities.HasSearchEndpoint(),
					trash:      kind.Capabilities.HasTrashEndpoint(),
					hybrid:     kind.Capabilities.HasHybridEndpoint(),
				})
			}
		}
	}
	return out
}

// groupSearchFields is resource.ManifestBackedProvider for plugin SDK groups:
// the search fields of every version that declares them, served or not, with
// the group's preferred version, or else the last version declaring the kind.
func groupSearchFields(groups []manifest.GroupDefinition) (resource.SearchFieldsProvider, error) {
	fields := map[schema.GroupVersionResource][]resource.SearchFieldDefinition{}
	preferred := map[schema.GroupResource]string{}
	for _, group := range groups {
		for _, version := range group.Versions {
			if version.Rewrite != "" {
				continue
			}
			for _, name := range group.KindNamesForVersion(version.Name) {
				kind := group.Kinds[name]
				declared := kind.Versions[version.Name].SearchFields
				if len(declared) == 0 {
					continue
				}
				gvr := schema.GroupVersionResource{Group: group.Group, Version: version.Name, Resource: kind.Resource}
				fields[gvr] = searchFieldDefinitions(declared)
				preferred[gvr.GroupResource()] = version.Name
				if group.PreferredVersion != "" {
					preferred[gvr.GroupResource()] = group.PreferredVersion
				}
			}
		}
	}
	return resource.MapProvider(fields, preferred)
}

// The declared types and capabilities are spelled as the SearchFieldType and
// SearchCapability values.
func searchFieldDefinitions(declared []manifest.SearchField) []resource.SearchFieldDefinition {
	out := make([]resource.SearchFieldDefinition, len(declared))
	for i, f := range declared {
		capabilities := make([]resource.SearchCapability, len(f.Capabilities))
		for j, c := range f.Capabilities {
			capabilities[j] = resource.SearchCapability(c)
		}
		out[i] = resource.SearchFieldDefinition{
			Name:             f.Name,
			Path:             f.Path,
			Type:             resource.SearchFieldType(f.Type),
			Array:            f.Array,
			Capabilities:     capabilities,
			EmitZeroIfAbsent: f.EmitZeroIfAbsent,
			Description:      f.Description,
		}
	}
	return out
}

func build(
	kinds []servedKind,
	fields func() (resource.SearchFieldsProvider, error),
	searchEnabled bool,
	trashEnabled bool,
	tracer tracing.Tracer,
	index resourcepb.ResourceIndexClient,
	opts Options,
) ([]builder.GroupVersionRoutes, error) {
	// The booleans also let BuildFromManifests build hybrid-only routes without
	// exposing lexical search or trash for installer manifests.
	if (!searchEnabled && !trashEnabled && !opts.HybridEnabled) || index == nil {
		return nil, nil
	}

	var handler *searchapi.Handler
	if searchEnabled || trashEnabled {
		provider, err := fields()
		if err != nil {
			return nil, err
		}
		handler = searchapi.NewHandler(index, provider, tracer)
	}
	hybridHandler := searchapi.NewHybridHandler(index, tracer)

	byGroupVersion := map[schema.GroupVersion][]searchapi.Route{}
	mounted := map[schema.GroupVersionResource]bool{}
	for _, k := range kinds {
		// Without a resource name the route would mount at the group root.
		if !k.namespaced || k.resource == "" {
			continue
		}
		gv := k.gv
		gvr := gv.WithResource(k.resource)
		if mounted[gvr] {
			continue
		}
		mounted[gvr] = true
		// A kind can opt out of each endpoint independently.
		if searchEnabled && k.search {
			byGroupVersion[gv] = append(byGroupVersion[gv],
				handler.SearchRoute(gv.Group, gv.Version, k.resource, k.kind))
		}
		if trashEnabled && resource.TrashSearchAllowed(gv.Group, k.resource) && k.trash {
			byGroupVersion[gv] = append(byGroupVersion[gv],
				handler.TrashRoute(gv.Group, gv.Version, k.resource, k.kind))
		}
		if opts.HybridEnabled && k.hybrid {
			byGroupVersion[gv] = append(byGroupVersion[gv],
				hybridHandler.HybridSearchRoute(gv.Group, gv.Version, k.resource, k.kind))
		}
	}

	return toGroupVersionRoutes(byGroupVersion), nil
}

// BuildGlobalSearch returns the route for the search that spans resource types,
// or nil when there is no client to serve it with.
//
// It is mounted under the search group itself, because it belongs to no kind's
// group. Nothing serves kinds there, so the route is in no discovery document
// and a caller has to know the path.
func BuildGlobalSearch(tracer tracing.Tracer, index resourcepb.ResourceIndexClient) []builder.GroupVersionRoutes {
	if index == nil {
		return nil
	}
	// From the manifests compiled in here, which may be a different release than
	// the search server's. A type it covers that these do not name is returned
	// with no kind.
	kinds := resource.GlobalSearchKinds()
	// No field provider: the global index has a fixed field set, which the
	// manifests do not declare.
	handler := searchapi.NewHandler(index, nil, tracer)
	gv := schema.GroupVersion{Group: searchv0.GROUP, Version: searchv0.VERSION}
	return toGroupVersionRoutes(map[schema.GroupVersion][]searchapi.Route{gv: {handler.GlobalSearchRoute(kinds)}})
}

// BuildGlobalHybridSearch retains locally registered resource identities for API
// authorization. The search backend owns hybrid eligibility.
func BuildGlobalHybridSearch(
	tracer tracing.Tracer,
	index resourcepb.ResourceIndexClient,
	builders []builder.APIGroupBuilder,
	installers []appsdkapiserver.AppInstaller,
	auth authorizer.Authorizer,
	defaultResourcePairs ...string,
) []builder.GroupVersionRoutes {
	return BuildGlobalHybridSearchWithDelegate(tracer, index, builders, installers, auth, nil, defaultResourcePairs...)
}

// BuildGlobalHybridSearchWithDelegate lets the caller dispatch explicit targets
// to a backend that owns their authorization.
func BuildGlobalHybridSearchWithDelegate(
	tracer tracing.Tracer,
	index resourcepb.ResourceIndexClient,
	builders []builder.APIGroupBuilder,
	installers []appsdkapiserver.AppInstaller,
	auth authorizer.Authorizer,
	delegate searchapi.GlobalHybridSearchDelegate,
	defaultResourcePairs ...string,
) []builder.GroupVersionRoutes {
	if index == nil {
		return nil
	}
	manifests := slices.Clone(resource.AppManifests())
	for _, installer := range installers {
		manifests = append(manifests, installer.ManifestData())
	}
	manifests = append(manifests, builder.ManifestsFromBuilders(builders)...)
	targets := globalHybridSearchTargets(manifests, builder.ServedGroupVersions(builders, installers))
	defaultResources := make([]searchv0.HybridSearchResource, 0, len(defaultResourcePairs))
	for _, pair := range defaultResourcePairs {
		group, resourceName, _ := strings.Cut(pair, "/")
		defaultResources = append(defaultResources, searchv0.HybridSearchResource{Group: group, Resource: resourceName})
	}
	handler := searchapi.NewHybridHandler(index, tracer)
	gv := schema.GroupVersion{Group: searchv0.GROUP, Version: searchv0.VERSION}
	return toGroupVersionRoutes(map[schema.GroupVersion][]searchapi.Route{gv: {handler.GlobalHybridSearchRoute(targets, globalHybridSearchKinds(manifests), auth, defaultResources, delegate)}})
}

// globalHybridSearchKinds names the results from every version, so a process
// that serves none of the types, such as the standalone search API server,
// names them as the others do.
func globalHybridSearchKinds(manifests []*app.ManifestData) map[schema.GroupResource]string {
	kinds := map[schema.GroupResource]string{}
	for gr, gvk := range firstManifestKinds(manifests, func(*app.ManifestData, app.ManifestVersion, app.ManifestVersionKind) bool { return true }) {
		kinds[gr] = gvk.Kind
	}
	return kinds
}

// globalHybridSearchTargets selects a registered version for API authorization.
// Disabling an HTTP route must not bypass its authorization, so only versions in
// registered count.
func globalHybridSearchTargets(manifests []*app.ManifestData, registered map[schema.GroupVersion]bool) map[schema.GroupResource]schema.GroupVersionKind {
	return firstManifestKinds(manifests, func(m *app.ManifestData, version app.ManifestVersion, _ app.ManifestVersionKind) bool {
		return registered[schema.GroupVersion{Group: m.Group, Version: version.Name}]
	})
}

// firstManifestKinds applies resource.ManifestKinds to the namespaced kinds of
// each manifest. The first manifest declaring a resource wins.
func firstManifestKinds(manifests []*app.ManifestData, include func(*app.ManifestData, app.ManifestVersion, app.ManifestVersionKind) bool) map[schema.GroupResource]schema.GroupVersionKind {
	out := map[schema.GroupResource]schema.GroupVersionKind{}
	for _, m := range manifests {
		if m == nil {
			continue
		}
		kinds := resource.ManifestKinds(m, func(version app.ManifestVersion, kind app.ManifestVersionKind) bool {
			return kind.Scope == namespacedScope && include(m, version, kind)
		})
		for gr, gvk := range kinds {
			if _, ok := out[gr]; !ok {
				out[gr] = gvk
			}
		}
	}
	return out
}

func toGroupVersionRoutes(byGroupVersion map[schema.GroupVersion][]searchapi.Route) []builder.GroupVersionRoutes {
	out := make([]builder.GroupVersionRoutes, 0, len(byGroupVersion))
	for gv, routes := range byGroupVersion {
		handlers := make([]builder.APIRouteHandler, 0, len(routes))
		for _, r := range routes {
			handlers = append(handlers, builder.APIRouteHandler{
				Path:    r.Path,
				Spec:    r.Spec,
				Handler: r.Handler,
				Schemas: r.Schemas,
			})
		}
		out = append(out, builder.GroupVersionRoutes{
			GroupVersion: gv,
			Routes:       &builder.APIRoutes{Namespace: handlers},
		})
	}
	return out
}
