// Package keysroutes mounts the list-keys API on the kinds that support it.
// Endpoint: POST /apis/{group}/{version}/{resource}/list-keys.
package keysroutes

import (
	"slices"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"k8s.io/apimachinery/pkg/runtime/schema"

	appsdkapiserver "github.com/grafana/grafana/pkg/apiserver/appsdk"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	keysapi "github.com/grafana/grafana/pkg/services/apiserver/keys"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// supportedKindScope is the only kind scope list-keys is mounted for. A
// cluster-scoped kind has no namespaces to list across, and it does register
// {resource}/{name}, which the endpoint path would collide with.
const supportedKindScope = "Namespaced"

// Build returns the keys routes to mount, or nil when the endpoint is off or there
// is no client to serve it with. builders and installers are the two ways a kind
// reaches the apiserver; a route is mounted only on a group version one serves.
func Build(
	enabled bool,
	tracer tracing.Tracer,
	store resourcepb.ResourceStoreClient,
	builders []builder.APIGroupBuilder,
	installers []appsdkapiserver.AppInstaller,
) []builder.GroupVersionRoutes {
	return BuildFromManifests(resource.AppManifests(), enabled, tracer, store, builders, installers)
}

// BuildFromManifests is Build with the kind declarations supplied by the caller,
// for a host that learns about apps after it starts.
func BuildFromManifests(
	manifests []*app.ManifestData,
	enabled bool,
	tracer tracing.Tracer,
	store resourcepb.ResourceStoreClient,
	builders []builder.APIGroupBuilder,
	installers []appsdkapiserver.AppInstaller,
) []builder.GroupVersionRoutes {
	manifests = slices.Concat(manifests, builder.ManifestsFromBuilders(builders))
	return BuildForServedGroupVersions(
		manifests, builder.ServedGroupVersions(builders, installers), enabled, tracer, store)
}

// BuildForServedGroupVersions is BuildFromManifests for a host that knows which
// group versions it serves without builders or installers to ask.
func BuildForServedGroupVersions(
	manifests []*app.ManifestData,
	served map[schema.GroupVersion]bool,
	enabled bool,
	tracer tracing.Tracer,
	store resourcepb.ResourceStoreClient,
) []builder.GroupVersionRoutes {
	return build(manifestKinds(manifests, served), enabled, tracer, store)
}

// BuildForServedGroups is BuildForServedGroupVersions for plugin SDK groups,
// such as those of an app plugin.
func BuildForServedGroups(
	groups []manifest.GroupDefinition,
	served map[schema.GroupVersion]bool,
	enabled bool,
	tracer tracing.Tracer,
	store resourcepb.ResourceStoreClient,
) []builder.GroupVersionRoutes {
	return build(groupKinds(groups, served), enabled, tracer, store)
}

// servedKind is one served version of a kind, as the list-keys routes read it.
type servedKind struct {
	gv         schema.GroupVersion
	kind       string
	resource   string
	namespaced bool
	listKeys   bool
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
					namespaced: kind.Scope == supportedKindScope,
					listKeys:   kind.HasListKeysEndpoint(),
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
					listKeys:   kind.Capabilities.HasListKeysEndpoint(),
				})
			}
		}
	}
	return out
}

func build(kinds []servedKind, enabled bool, tracer tracing.Tracer, store resourcepb.ResourceStoreClient) []builder.GroupVersionRoutes {
	// Callers own the toggle: they read it from their own config, and the plugin
	// spec builder sets it unconditionally to describe the route.
	if !enabled || store == nil {
		return nil
	}

	// A resource that any declaration opts out of is not mounted, whichever
	// declaration comes first.
	optedOut := map[schema.GroupVersionResource]bool{}
	for _, k := range kinds {
		if !k.listKeys {
			optedOut[k.gv.WithResource(k.resource)] = true
		}
	}

	handler := keysapi.NewHandler(store, tracer)
	scopes := map[schema.GroupVersion]*routeScopes{}
	mounted := map[schema.GroupVersionResource]bool{}
	for _, k := range kinds {
		// Without a resource name the route would mount at the group root.
		if !k.namespaced || k.resource == "" {
			continue
		}
		gvr := k.gv.WithResource(k.resource)
		if optedOut[gvr] || mounted[gvr] {
			continue
		}
		mounted[gvr] = true
		if scopes[k.gv] == nil {
			scopes[k.gv] = &routeScopes{}
		}
		scopes[k.gv].cluster = append(scopes[k.gv].cluster,
			handler.ListKeysRoute(k.gv.Group, k.gv.Version, k.resource, k.kind))
		scopes[k.gv].namespaced = append(scopes[k.gv].namespaced,
			handler.ListKeysInNamespaceRoute(k.gv.Group, k.gv.Version, k.resource, k.kind))
	}

	return toGroupVersionRoutes(scopes)
}

// The scopes share a path and differ only in where they mount.
type routeScopes struct {
	cluster    []keysapi.Route
	namespaced []keysapi.Route
}

func toGroupVersionRoutes(scopes map[schema.GroupVersion]*routeScopes) []builder.GroupVersionRoutes {
	out := make([]builder.GroupVersionRoutes, 0, len(scopes))
	for gv, s := range scopes {
		out = append(out, builder.GroupVersionRoutes{
			GroupVersion: gv,
			// Namespace prefixes .../namespaces/{namespace}/.
			Routes: &builder.APIRoutes{
				Root:      toHandlers(s.cluster),
				Namespace: toHandlers(s.namespaced),
			},
		})
	}
	return out
}

func toHandlers(routes []keysapi.Route) []builder.APIRouteHandler {
	handlers := make([]builder.APIRouteHandler, 0, len(routes))
	for _, r := range routes {
		handlers = append(handlers, builder.APIRouteHandler{
			Path:    r.Path,
			Spec:    r.Spec,
			Handler: r.Handler,
			Schemas: r.Schemas,
		})
	}
	return handlers
}
