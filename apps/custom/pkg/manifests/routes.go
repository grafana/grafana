package manifests

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/grafana/grafana-app-sdk/app"
	manifestroutes "github.com/grafana/grafana-app-sdk/routes"
	"k8s.io/kube-openapi/pkg/spec3"

	customv0alpha1 "github.com/grafana/grafana/apps/custom/pkg/apis/custom/v0alpha1"
)

// RouteOptions are the rules the router serves a version's routes by: it
// reserves the plugin settings resource, app, and serves no TRACE or OPTIONS.
var RouteOptions = manifestroutes.Options{
	ReservedResources: []string{"app"},
	UnservedMethods:   []string{http.MethodTrace, http.MethodOptions},
}

// ErrRouteNeedsPlugin is why a CustomRoute of an API without a plugin is
// refused: there is nothing to send its requests to.
var ErrRouteNeedsPlugin = errors.New("custom routes need a custom API owned by a plugin, which serves them")

// RouteName is the name a CustomRoute must have: <route>.<api>.
func RouteName(route, api string) string {
	return route + "." + api
}

// RoutePath is the version-relative path a CustomRoute's path is served at.
func RoutePath(path string) string {
	return "/" + manifestroutes.NamespacedPrefix + "/" + path
}

// RouteOperations is the path item a CustomRoute declares: one operation per
// method, each sent to the API's plugin.
func RouteOperations(def *customv0alpha1.CustomRoute) (spec3.PathProps, error) {
	if len(def.Spec.Methods) == 0 {
		return spec3.PathProps{}, errors.New("spec.methods needs at least one method")
	}
	route, _, _ := strings.Cut(def.Name, ".")
	var props spec3.PathProps
	for _, method := range def.Spec.Methods {
		op := &spec3.Operation{OperationProps: spec3.OperationProps{
			OperationId: strings.ToLower(string(method)) + capitalize(route),
			Responses: &spec3.Responses{ResponsesProps: spec3.ResponsesProps{
				Default: &spec3.Response{ResponseProps: spec3.ResponseProps{Description: "The plugin's response"}},
			}},
		}}
		if def.Spec.Summary != nil {
			op.Summary = *def.Spec.Summary
		}
		var slot **spec3.Operation
		switch method {
		case customv0alpha1.CustomRouteRouteMethodGET:
			slot = &props.Get
		case customv0alpha1.CustomRouteRouteMethodPOST:
			slot = &props.Post
		case customv0alpha1.CustomRouteRouteMethodPUT:
			slot = &props.Put
		case customv0alpha1.CustomRouteRouteMethodPATCH:
			slot = &props.Patch
		case customv0alpha1.CustomRouteRouteMethodDELETE:
			slot = &props.Delete
		default:
			return spec3.PathProps{}, fmt.Errorf("spec.methods: %q is not supported", method)
		}
		if *slot != nil {
			return spec3.PathProps{}, fmt.Errorf("spec.methods: %s is listed twice", method)
		}
		*slot = op
	}
	return props, nil
}

// ValidateRoutes checks that routes can all be served in a version with kinds,
// by the same rules the router serves them by.
func ValidateRoutes(kinds []app.ManifestVersionKind, routes []*customv0alpha1.CustomRoute) error {
	version := app.ManifestVersion{Name: Version, Kinds: kinds}
	errs := addRoutes(&version, routes)
	return errors.Join(errs...)
}

// addRoutes adds routes to version's OpenAPI paths, sorted by name, so which
// of two clashing routes wins doesn't depend on the input order. A route that
// can't be served is left out and reported.
func addRoutes(version *app.ManifestVersion, routes []*customv0alpha1.CustomRoute) []error {
	if len(routes) == 0 {
		return nil
	}
	sorted := slices.Clone(routes)
	slices.SortFunc(sorted, func(a, b *customv0alpha1.CustomRoute) int { return cmp.Compare(a.Name, b.Name) })

	var errs []error
	for _, def := range sorted {
		fail := func(err error) {
			errs = append(errs, fmt.Errorf("custom route %s/%s: %w", def.Namespace, def.Name, err))
		}
		props, err := RouteOperations(def)
		if err != nil {
			fail(err)
			continue
		}
		path := RoutePath(def.Spec.Path)
		if _, ok := version.OpenAPI.Paths[path]; ok {
			fail(fmt.Errorf("path %q is already declared", def.Spec.Path))
			continue
		}
		// The accepted routes parse without problems, so any problem is the
		// candidate's, whichever path Parse reports it on.
		candidate := *version
		candidate.OpenAPI.Paths = make(map[string]spec3.PathProps, len(version.OpenAPI.Paths)+1)
		for p, v := range version.OpenAPI.Paths {
			candidate.OpenAPI.Paths[p] = v
		}
		candidate.OpenAPI.Paths[path] = props
		if _, problems := manifestroutes.Parse(candidate, RouteOptions); len(problems) > 0 {
			fail(errors.New(problems[0].Reason))
			continue
		}
		version.OpenAPI.Paths = candidate.OpenAPI.Paths
	}
	return errs
}
