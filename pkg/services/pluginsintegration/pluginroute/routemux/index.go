package routemux

import (
	"net/http"
	"strings"

	manifestroutes "github.com/grafana/grafana-app-sdk/routes"
)

// routeIndex decides from a request's path alone whether it can be for a
// manifest route, so the many requests for the API server's own resources go
// straight to it without a ServeMux lookup, which is far more expensive.
//
// It relies on manifestroutes.Parse: a version route starts with a literal
// segment that is not a kind's plural, the settings resource, or namespaces,
// and a kind route is below {plural}/{name}/ with a subresource that starts
// with a literal segment other than status. So the first segment of a path
// decides whether a route can match it, a path the index rejects is never a
// manifest route's, and one it accepts still has to match one in the mux.
//
// Each entry holds the methods it was added for, so a caller that cares about
// only some operations can reject the rest from the path and method alone.
type routeIndex struct {
	prefix   string // /apis/<group>/
	versions map[string]*[2]scopeIndex
}

// scopeIndex holds one scope's routes: cluster (0) or namespaced (1).
type scopeIndex struct {
	roots map[string]methodSet // first path segment of a version route
	// kinds holds, by plural, the first segments below {plural}/{name}/ of the
	// kind's routes.
	kinds map[string]map[string]methodSet
}

// methodSet is a set of HTTP methods, one bit each.
type methodSet uint8

const anyMethod = ^methodSet(0)

func methodBit(method string) methodSet {
	switch method {
	case http.MethodGet:
		return 1 << 0
	case http.MethodHead:
		return 1 << 1
	case http.MethodPost:
		return 1 << 2
	case http.MethodPut:
		return 1 << 3
	case http.MethodPatch:
		return 1 << 4
	case http.MethodDelete:
		return 1 << 5
	case http.MethodOptions:
		return 1 << 6
	case http.MethodTrace:
		return 1 << 7
	}
	return 0
}

func newRouteIndex(group string) *routeIndex {
	return &routeIndex{prefix: "/apis/" + group + "/", versions: map[string]*[2]scopeIndex{}}
}

// add indexes route for methods.
func (x *routeIndex) add(version string, route manifestroutes.Route, methods methodSet) {
	scopes := x.versions[version]
	if scopes == nil {
		scopes = &[2]scopeIndex{}
		x.versions[version] = scopes
	}
	scope := &scopes[0]
	if route.Namespaced {
		scope = &scopes[1]
	}

	if route.Kind != nil {
		if scope.kinds == nil {
			scope.kinds = map[string]map[string]methodSet{}
		}
		plural := route.Kind.Resource
		if scope.kinds[plural] == nil {
			scope.kinds[plural] = map[string]methodSet{}
		}
		first, _, _ := strings.Cut(route.Subresource, "/")
		scope.kinds[plural][first] |= methods
		return
	}

	if scope.roots == nil {
		scope.roots = map[string]methodSet{}
	}
	root, _, _ := strings.Cut(route.Path, "/")
	scope.roots[root] |= methods
}

// candidate reports whether path can be for a manifest route.
func (x *routeIndex) candidate(path string) bool {
	return x.methods(path) != 0
}

// methods returns the methods of the routes path can be for.
func (x *routeIndex) methods(path string) methodSet {
	rest, ok := strings.CutPrefix(path, x.prefix)
	if !ok {
		return 0
	}
	version, rest, ok := strings.Cut(rest, "/")
	if !ok {
		return 0
	}
	scopes := x.versions[version]
	if scopes == nil {
		return 0
	}
	scope := &scopes[0]
	if after, ok := strings.CutPrefix(rest, "namespaces/"); ok {
		namespace, after, ok := strings.Cut(after, "/")
		if !ok || namespace == "" {
			return 0
		}
		scope, rest = &scopes[1], after
	}

	root, below, _ := strings.Cut(rest, "/")
	if subresources, ok := scope.kinds[root]; ok {
		name, sub, ok := strings.Cut(below, "/")
		if !ok || name == "" {
			return 0
		}
		first, _, _ := strings.Cut(sub, "/")
		return subresources[first]
	}
	return scope.roots[root]
}
