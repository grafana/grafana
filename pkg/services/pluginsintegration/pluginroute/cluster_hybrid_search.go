package pluginroute

import (
	"context"
	"strings"

	authlib "github.com/grafana/authlib/types"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/authorization/authorizer"

	manifestroutes "github.com/grafana/grafana-app-sdk/routes"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	searchapi "github.com/grafana/grafana/pkg/registry/apis/search"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	"github.com/grafana/grafana/pkg/services/apiserver/kindstore"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginroute/routemux"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

type clusterHybridRoute struct {
	resource string
	builder.APIRouteHandler
}

func (b *manifestBuilder) buildClusterHybridRoutes() map[schema.GroupVersion][]clusterHybridRoute {
	if b.opts.ClusterHybridSearch == nil || !b.opts.HybridAPIEnabled {
		return nil
	}

	handler := searchapi.NewHybridHandler(clusterHybridClient{b.opts.ClusterHybridSearch}, b.tracer)
	var routes map[schema.GroupVersion][]clusterHybridRoute
	var ownsCustomPath func(string) bool
	for _, gv := range b.GetGroupVersions() {
		for _, kind := range b.servedVersion(gv).Kinds {
			if kind.Scope != kindstore.ClusterScope || kind.Resource == "" || !kind.HasHybridEndpoint() {
				continue
			}
			if ownsCustomPath == nil {
				// The other generated search routes use the same manifest-wide validation.
				if _, err := resource.ManifestBackedProvider(b.manifest); err != nil {
					return nil
				}
				ownsCustomPath = routemux.OwnsPath(b.group, b.routeVersions(func(schema.GroupVersion, manifestroutes.Problem) {}))
				routes = make(map[schema.GroupVersion][]clusterHybridRoute)
			}
			route := handler.ClusterHybridSearchRoute(gv.Group, gv.Version, kind.Resource, kind.Kind)
			// Manifest routes sit in front of the generated handlers and can
			// reserve the path for another method.
			if ownsCustomPath(clusterHybridPath(gv, route.Path)) {
				continue
			}
			routes[gv] = append(routes[gv], clusterHybridRoute{
				resource: kind.Resource,
				APIRouteHandler: builder.APIRouteHandler{
					Path:    route.Path,
					Spec:    route.Spec,
					Handler: route.Handler,
					Schemas: route.Schemas,
				},
			})
		}
	}
	return routes
}

func (b *manifestBuilder) isClusterHybridSearch(attr authorizer.Attributes) bool {
	if !attr.IsResourceRequest() || attr.GetVerb() != "create" || attr.GetNamespace() != "" {
		return false
	}
	gv := schema.GroupVersion{Group: attr.GetAPIGroup(), Version: attr.GetAPIVersion()}
	path := strings.TrimSuffix(attr.GetPath(), "/")
	for _, route := range b.clusterHybridRoutes[gv] {
		if attr.GetResource() == route.resource && path == clusterHybridPath(gv, route.Path) {
			return true
		}
	}
	return false
}

func clusterHybridPath(gv schema.GroupVersion, routePath string) string {
	return "/apis/" + gv.String() + "/" + routePath
}

type clusterHybridClient struct{ searchapi.HybridSearchClient }

func (c clusterHybridClient) HybridSearch(ctx context.Context, req *resourcepb.HybridSearchRequest, opts ...grpc.CallOption) (*resourcepb.HybridSearchResponse, error) {
	caller, ok := authlib.AuthInfoFrom(ctx)
	if !ok || caller == nil {
		return nil, status.Error(codes.Unauthenticated, "cluster hybrid search requires an authenticated caller")
	}
	if caller.GetNamespace() != "*" || caller.GetIdentityType() != authlib.TypeAccessPolicy {
		tenant, err := authlib.ParseNamespace(caller.GetNamespace())
		if err != nil || tenant.OrgID <= 0 {
			return nil, status.Error(codes.PermissionDenied, "cluster hybrid search requires a tenant namespace")
		}
		req.QuotaTenantNamespace = tenant.Value
	}
	// The parent list check has already run. Empty-namespace storage calls
	// require the router's service token, while the quota tracks the caller.
	return c.HybridSearchClient.HybridSearch(identity.WithServiceIdentityContext(ctx, 0), req, opts...)
}
