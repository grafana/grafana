package pluginroute

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	authlib "github.com/grafana/authlib/types"
	"github.com/prometheus/client_golang/prometheus"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/kube-openapi/pkg/spec3"
	"k8s.io/kube-openapi/pkg/validation/spec"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/logging"
	manifestroutes "github.com/grafana/grafana-app-sdk/routes"
	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	v3grpcplugin "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	"github.com/grafana/grafana/pkg/services/apiserver/keysroutes"
	"github.com/grafana/grafana/pkg/services/apiserver/searchroutes"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/baasbridge" //nolint:staticcheck // deprecated shim; remove with it
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginroute/routemux"
	"github.com/grafana/grafana/pkg/util/errhttp"
)

const (
	namespaceParameter = manifestroutes.NamespaceParameter
	nameParameter      = manifestroutes.NameParameter
)

// routeOptions are the parts of the manifest route rules that depend on this
// server. The settings resource is served in every version. TRACE echoes the
// request back, and OPTIONS is answered 405 like any other undeclared method.
var routeOptions = manifestroutes.Options{
	ReservedResources: []string{apppluginV0.APP_RESOURCE_NAME},
	UnservedMethods:   []string{http.MethodTrace, http.MethodOptions},
}

// GetAPIRoutes returns the generic search and keys routes the apiserver mounts
// for this version's kinds. The manifest's own routes are served by routeMux.
func (b *manifestBuilder) GetAPIRoutes(gv schema.GroupVersion) *builder.APIRoutes {
	if b.servedVersion(gv) == nil {
		return nil
	}

	routes := &builder.APIRoutes{}
	for _, route := range b.clusterHybridRoutes[gv] {
		routes.Root = append(routes.Root, route.APIRouteHandler)
	}

	// A manifest whose search declarations cannot be read cannot be searched, but
	// the rest of its API still works, so this drops search rather than the group.
	searchHandlers, err := b.searchRoutes(gv)
	if err != nil {
		logging.DefaultLogger.Error("invalid manifest search declarations; search, trash and hybrid routes are not served",
			"group", gv.Group, "version", gv.Version, "error", err)
	}
	routes.Namespace = append(routes.Namespace, searchHandlers...)

	if keys := b.keysRoutes(gv); keys != nil {
		routes.Root = append(routes.Root, keys.Root...)
		routes.Namespace = append(routes.Namespace, keys.Namespace...)
	}

	if !hasRoutes(routes) {
		return nil
	}
	return routes
}

// hasRoutes reports whether any custom route is mounted.
func hasRoutes(routes *builder.APIRoutes) bool {
	return routes != nil && (len(routes.Root) > 0 || len(routes.Namespace) > 0)
}

func (b *manifestBuilder) servedVersion(gv schema.GroupVersion) *app.ManifestVersion {
	if b.manifest == nil {
		return nil
	}
	for i, version := range b.manifest.Versions {
		if version.Name == gv.Version && version.Served {
			return &b.manifest.Versions[i]
		}
	}
	return nil
}

// versionRoutes returns the custom routes a served version mounts. skip is
// told about each declared path, or method, that is not mounted.
func (b *manifestBuilder) versionRoutes(gv schema.GroupVersion, skip func(manifestroutes.Problem)) []manifestroutes.Route {
	version := b.servedVersion(gv)
	if version == nil {
		return nil
	}
	return parseManifestRoutes(*version, skip)
}

// parseManifestRoutes resolves a version's custom routes from its OpenAPI paths.
// Deprecated routes were moved there when the manifest was loaded.
func parseManifestRoutes(version app.ManifestVersion, skip func(manifestroutes.Problem)) []manifestroutes.Route {
	version.OpenAPI.Paths = manifestPaths(version, skip)
	routes, problems := manifestroutes.Parse(version, routeOptions)
	for _, p := range problems {
		skip(p)
	}
	return routes
}

// manifestPaths returns the paths this API serves. Proxy routes are served only
// by the app settings API, below its settings object, so a proxy operation
// is refused.
func manifestPaths(version app.ManifestVersion, skip func(manifestroutes.Problem)) map[string]spec3.PathProps {
	paths := make(map[string]spec3.PathProps, len(version.OpenAPI.Paths))
	for path, props := range version.OpenAPI.Paths {
		for method, op := range manifestroutes.Operations(&props) {
			if _, ok := op.Extensions[manifestroutes.ExtensionProxy]; !ok {
				continue
			}
			skip(manifestroutes.Problem{Version: version.Name, Path: path, Method: method,
				Reason: manifestroutes.ExtensionProxy + " is only served by the app settings API, declared in the manifest whose group is the plugin ID"})
			props = withoutOperation(props, method)
		}
		paths[path] = props
	}
	return paths
}

func withoutOperation(props spec3.PathProps, method string) spec3.PathProps {
	switch method {
	case http.MethodGet:
		props.Get = nil
	case http.MethodHead:
		props.Head = nil
	case http.MethodPost:
		props.Post = nil
	case http.MethodPut:
		props.Put = nil
	case http.MethodPatch:
		props.Patch = nil
	case http.MethodDelete:
		props.Delete = nil
	case http.MethodOptions:
		props.Options = nil
	case http.MethodTrace:
		props.Trace = nil
	}
	return props
}

func ignoreSkipped(manifestroutes.Problem) {}

// routeMux serves the manifest's custom routes and hands every other request
// to next. It wraps the apiserver's handler, inside the filter chain, so a
// request reaching a route has already been authenticated and authorized.
func (b *manifestBuilder) routeMux(next http.Handler, reg prometheus.Registerer) http.Handler {
	if b.manifest == nil {
		return next
	}
	versions := b.routeVersions(func(gv schema.GroupVersion, p manifestroutes.Problem) {
		logging.DefaultLogger.Warn("skipping manifest route",
			"group", gv.Group, "version", gv.Version, "path", p.Path, "method", p.Method, "reason", p.Reason)
	})
	return routemux.Wrap(b.group, versions, func(gv schema.GroupVersion, route manifestroutes.Route) http.Handler {
		return b.routeHandler(gv, route)
	}, next, reg)
}

// routeVersions returns the custom routes of every served version.
func (b *manifestBuilder) routeVersions(skip func(schema.GroupVersion, manifestroutes.Problem)) []routemux.Version {
	if b.manifest == nil {
		return nil
	}
	var versions []routemux.Version
	for _, version := range b.manifest.Versions {
		if !version.Served {
			continue
		}
		gv := schema.GroupVersion{Group: b.group, Version: version.Name}
		routes := b.versionRoutes(gv, func(p manifestroutes.Problem) { skip(gv, p) })
		versions = append(versions, routemux.Version{Name: version.Name, Routes: routes})
	}
	return versions
}

// extensionLongRunning declares, on an operation of a route, that its requests
// may last as long as a watch: the API server's request timeout does not end
// them. It is for a route that streams its response or waits on the plugin for
// longer than the timeout.
const extensionLongRunning = "x-grafana-long-running"

func isLongRunningOperation(op *spec3.Operation) bool {
	long, _ := op.Extensions[extensionLongRunning].(bool)
	return long
}

// withLongRunningRoutes extends the API server's long-running check, which the
// request timeout and in-flight limits consult before a request reaches
// routeMux, to the route operations that declare extensionLongRunning.
func (b *manifestBuilder) withLongRunningRoutes(base request.LongRunningRequestCheck) request.LongRunningRequestCheck {
	routes := routemux.LongRunning(b.group, b.routeVersions(func(schema.GroupVersion, manifestroutes.Problem) {}), isLongRunningOperation)
	if routes == nil {
		return base
	}
	return func(r *http.Request, info *request.RequestInfo) bool {
		return base(r, info) || routes(r)
	}
}

// routeSpec documents the path segments a route is mounted under.
func routeSpec(route manifestroutes.Route) *spec3.PathProps {
	var params []*spec3.Parameter
	if route.Namespaced {
		params = append(params, namespacePathParameter())
	}
	if route.Kind == nil {
		return withPathParameters(route.Operations, nil, params...)
	}
	return withPathParameters(route.Operations, []string{route.Kind.Kind}, append(params, namePathParameter())...)
}

// searchRoutes builds the generic search, trash and hybrid endpoints for the kinds this
// version serves.
//
// Delegated to searchroutes rather than mounted per kind here, because which
// kinds get these endpoints is not a decision this builder should be making on
// its own: the same manifest served as a custom resource definition goes through
// the same package, and a kind that is searchable one way must be searchable the
// other. That is where the eligibility rules and each kind's opt-out are applied.
func (b *manifestBuilder) searchRoutes(gv schema.GroupVersion) ([]builder.APIRouteHandler, error) {
	if b.search == nil {
		return nil, nil
	}

	manifest := *b.manifest
	manifest.Group = b.group
	built, err := searchroutes.BuildForServedGroupVersions(
		[]*app.ManifestData{&manifest},
		map[schema.GroupVersion]bool{gv: true},
		true,
		true,
		b.tracer,
		b.search,
		searchroutes.Options{HybridEnabled: b.opts.HybridAPIEnabled},
	)
	if err != nil {
		return nil, err
	}

	var handlers []builder.APIRouteHandler
	for _, gvRoutes := range built {
		if gvRoutes.GroupVersion != gv || gvRoutes.Routes == nil {
			continue
		}
		handlers = append(handlers, gvRoutes.Routes.Namespace...)
	}
	return handlers, nil
}

// keysRoutes builds the generic list-keys endpoints for the kinds this version
// serves, at both scopes.
//
// Delegated to keysroutes for the same reason as searchRoutes: which kinds get
// the endpoint is not a decision this builder should be making on its own, so the
// config toggle and the namespaced-kind rule are applied in one place and a
// plugin-served manifest agrees with the same manifest served as a custom
// resource definition.
func (b *manifestBuilder) keysRoutes(gv schema.GroupVersion) *builder.APIRoutes {
	if b.store == nil {
		return nil
	}

	manifest := *b.manifest
	manifest.Group = b.group
	built := keysroutes.BuildForServedGroupVersions(
		[]*app.ManifestData{&manifest},
		map[schema.GroupVersion]bool{gv: true},
		b.opts.KeysAPIEnabled,
		b.tracer,
		b.store,
	)

	// One manifest and one served version in, so at most one entry matches.
	for _, gvRoutes := range built {
		if gvRoutes.GroupVersion == gv {
			return gvRoutes.Routes
		}
	}
	return nil
}

// allowsMissingParent is whether the route's operation for the method is
// served when no object is stored under the name, so the plugin answers for
// the name alone.
func allowsMissingParent(route manifestroutes.Route, method string) bool {
	op := manifestroutes.Operations(&route.Operations)[method]
	if op == nil {
		return false
	}
	allowed, _ := op.Extensions[manifestroutes.ExtensionAllowMissingParent].(bool)
	return allowed
}

// routeHandler forwards a manifest route to the plugin's v3 route service. A
// kind subresource route also carries the parent object, named by the path.
func (b *manifestBuilder) routeHandler(gv schema.GroupVersion, route manifestroutes.Route) http.HandlerFunc {
	path, resource := route.Path, ""
	if route.Kind != nil {
		path, resource = route.Subresource, route.Kind.Resource
	}
	forward := v3grpcplugin.NewRouteHTTPHandler(b.clientV3)
	checks := routeChecks(gv, route, resource)
	// ServeMux matches HEAD against a GET pattern, so a route that declares GET
	// but not HEAD is called for HEAD too.
	headAsGet := route.Operations.Head == nil && route.Operations.Get != nil
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		ns := ""
		if route.Namespaced {
			ns = r.PathValue(namespaceParameter)
			ctx = request.WithNamespace(ctx, ns)
			r = r.WithContext(ctx)
		}

		// Without this the plugin only sees the raw URL, and no group, version,
		// namespace or parent object. Path is the declared route, not the one it
		// was called with, because app-sdk's simple.App finds handlers by exact
		// declared path; the request URL still carries the concrete one.
		info := v3grpcplugin.RouteInfo{
			Group:     gv.Group,
			Version:   gv.Version,
			Namespace: ns,
			Path:      path,
		}

		// Unified storage applies the resource level access control to reading the parent.
		var parentMeta utils.GrafanaMetaAccessor
		var parentObj runtime.Object
		name := ""
		if resource != "" {
			name = r.PathValue(nameParameter)
		}
		if name != "" {
			// The getter is wired in UpdateAPIGroupInfo; a route that somehow
			// serves before then must not panic on the request path.
			if b.getter == nil {
				_ = errhttp.Write(ctx, apierrors.NewInternalError(
					errors.New("plugin storage is not ready")), w)
				return
			}
			obj, err := b.getter(ctx, gv.WithResource(resource), name)
			switch {
			case err == nil:
				m, err := utils.MetaAccessor(obj)
				if err != nil {
					_ = errhttp.Write(ctx, err, w)
					return
				}
				parentObj, parentMeta = obj, m
			case apierrors.IsNotFound(err) && allowsMissingParent(route, r.Method):
				// The plugin is called with the name alone.
			default:
				_ = errhttp.Write(ctx, err, w)
				return
			}
		}

		// Before the parent's secure values are decrypted, so a request the
		// manifest refuses never decrypts them.
		if check, declared := checks[r.Method]; declared {
			if err := b.checkDeclaredAccess(ctx, check, ns, name, parentMeta); err != nil {
				_ = errhttp.Write(ctx, err, w)
				return
			}
			// Only an operator behind baasbridge is told; it is then not sent the
			// caller's access token.
			ctx = baasbridge.WithDeclaredAccessChecked(ctx) //nolint:staticcheck
		}

		if resource != "" {
			parent := &pluginproto.ResourceObject{}
			parent.SetResource(resource)
			parent.SetKind(route.Kind.Kind)
			parent.SetName(name)
			if parentObj != nil {
				raw, err := json.Marshal(parentObj)
				if err != nil {
					_ = errhttp.Write(ctx, err, w)
					return
				}
				sv, err := b.decrypter.get(ctx, parentMeta)
				if err != nil {
					_ = errhttp.Write(ctx, err, w)
					return
				}
				parent.SetRv(parentMeta.GetResourceVersion())
				parent.SetRaw(raw)
				parent.SetDecryptedSecureValues(sv)
			}
			info.Resource = parent
		}

		// The caller's identity reaches the plugin only as the access token the
		// v3 client exchanges for it: the route handler drops the ID token and the other
		// credential headers, so the request is not cloned to remove them.
		req := r.WithContext(v3grpcplugin.WithRouteInfo(ctx, info))
		if headAsGet && req.Method == http.MethodHead {
			// The plugin is asked for what it declared, and a plugin that finds its
			// handler by method, as app-sdk's simple.App does, has none for HEAD.
			req.Method = http.MethodGet
			w = headResponseWriter{w}
		}
		forward.ServeHTTP(w, req)
	}
}

// headResponseWriter answers a HEAD request served by a GET operation: it keeps
// the status and headers, and drops the body.
type headResponseWriter struct {
	http.ResponseWriter
}

func (w headResponseWriter) Write(p []byte) (int, error) { return len(p), nil }

// Unwrap lets http.ResponseController reach the underlying writer.
func (w headResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// routeCheck is a declared access check, complete but for what only a request
// knows.
type routeCheck struct {
	check authlib.CheckRequest
	// namesParent is set when the check is for the parent object's own
	// resource, so it is checked against that object and its folder.
	namesParent bool
}

// routeChecks completes a route's declared checks, by method, as far as they
// can be before a request. A HEAD request reads what a GET does, so without a
// check of its own it gets the GET operation's.
func routeChecks(gv schema.GroupVersion, route manifestroutes.Route, parentResource string) map[string]routeCheck {
	if len(route.Authz) == 0 {
		return nil
	}
	checks := make(map[string]routeCheck, len(route.Authz)+1)
	for method, check := range route.Authz {
		check.Group = gv.Group
		checks[method] = routeCheck{check: check, namesParent: parentResource != "" && check.Resource == parentResource}
	}
	if _, ok := checks[http.MethodHead]; !ok {
		if get, ok := checks[http.MethodGet]; ok {
			checks[http.MethodHead] = get
		}
	}
	return checks
}

// checkDeclaredAccess runs a route's declared access check for a request,
// filling in its namespace and, for a check on the parent's own resource, the
// parent's name and folder.
func (b *manifestBuilder) checkDeclaredAccess(ctx context.Context, rc routeCheck, namespace, name string, parent utils.GrafanaMetaAccessor) error {
	check := rc.check
	if b.accessClient == nil {
		return forbidden(check, "the route declares an access check, and no access client is configured")
	}
	authInfo, ok := authlib.AuthInfoFrom(ctx)
	if !ok {
		return apierrors.NewUnauthorized("no identity found for the request")
	}

	check.Namespace = namespace
	folder := ""
	if rc.namesParent {
		check.Name = name
		if parent != nil {
			folder = parent.GetFolder()
		}
	}

	res, err := b.accessClient.Check(ctx, authInfo, check, folder)
	if err != nil {
		return apierrors.NewInternalError(fmt.Errorf("access check: %w", err))
	}
	if !res.Allowed {
		return forbidden(check, fmt.Sprintf("%s %s is not allowed", check.Verb, check.Resource))
	}
	return nil
}

func forbidden(check authlib.CheckRequest, reason string) error {
	return apierrors.NewForbidden(schema.GroupResource{Group: check.Group, Resource: check.Resource}, check.Name, errors.New(reason))
}

// namespacePathParameter documents the {namespace} segment that namespaced
// routes mount under.
func namespacePathParameter() *spec3.Parameter {
	return &spec3.Parameter{
		ParameterProps: spec3.ParameterProps{
			Name:        namespaceParameter,
			In:          "path",
			Required:    true,
			Example:     "default",
			Description: "workspace",
			Schema:      spec.StringProperty(),
		},
	}
}

// namePathParameter documents the {name} segment that kind routes mount under.
func namePathParameter() *spec3.Parameter {
	return &spec3.Parameter{
		ParameterProps: spec3.ParameterProps{
			Name:        nameParameter,
			In:          "path",
			Required:    true,
			Description: "name of the parent resource",
			Schema:      spec.StringProperty(),
		},
	}
}

// withPathParameters documents the path segments a route is mounted under, since
// a path parameter missing from the spec makes the operation invalid. The
// operations are copied because they are shared with the loaded manifest.
func withPathParameters(props spec3.PathProps, tags []string, params ...*spec3.Parameter) *spec3.PathProps {
	out := props
	for _, op := range []**spec3.Operation{
		&out.Get, &out.Head, &out.Delete, &out.Post,
		&out.Put, &out.Patch, &out.Trace, &out.Options,
	} {
		if *op == nil {
			continue
		}
		*op = operationWithPathParameters(**op, tags, params...)
	}
	return &out
}

func operationWithPathParameters(op spec3.Operation, tags []string, params ...*spec3.Parameter) *spec3.Operation {
	// Each operation gets its own copy so the spec has no aliased parameters.
	declared := slices.Clone(op.Parameters)
	for _, param := range params {
		if slices.ContainsFunc(declared, func(p *spec3.Parameter) bool {
			return p != nil && p.Name == param.Name && p.In == "path"
		}) {
			continue
		}
		p := *param
		declared = append(declared, &p)
	}
	op.Parameters = declared
	if tags != nil {
		op.Tags = slices.Clone(tags)
	}
	return &op
}
