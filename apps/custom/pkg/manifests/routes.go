package manifests

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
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

// ErrRoutesNeedPlugin is why a CustomRoutes of an API without a plugin is
// refused: there is nothing to send its requests to.
var ErrRoutesNeedPlugin = errors.New("custom routes need a custom API owned by a plugin, which serves them")

// NamespacePathPrefix starts every route path: routes are served in a
// namespace.
const NamespacePathPrefix = "/" + manifestroutes.NamespacedPrefix + "/"

var componentNamePattern = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

// RoutesName is the name a CustomRoutes must have: <api>.<version>.
func RoutesName(api, version string) string {
	return api + "." + version
}

// ValidateRoutes reports every reason def's routes can't be served in a
// version with kinds, by the same rules the router serves them by.
func ValidateRoutes(kinds []app.ManifestVersionKind, def *customv0alpha1.CustomRoutes) error {
	version := app.ManifestVersion{Name: Version, Kinds: kinds}
	return errors.Join(addRoutes(&version, def)...)
}

// RoutePaths returns the paths def declares, sorted.
func RoutePaths(def *customv0alpha1.CustomRoutes) []string {
	return slices.Sorted(maps.Keys(def.Spec.Paths))
}

// addRoutes sets version's OpenAPI section from def. Paths are added in order,
// so which of two clashing paths is served doesn't depend on map order. A path
// that can't be served is left out and reported.
func addRoutes(version *app.ManifestVersion, def *customv0alpha1.CustomRoutes) []error {
	if def.Spec.Version != Version {
		return []error{fmt.Errorf("spec.version must be %s", Version)}
	}
	if want := RoutesName(def.Spec.Api, def.Spec.Version); def.Name != want {
		return []error{fmt.Errorf("name must be %q (<spec.api>.<spec.version>)", want)}
	}
	if len(def.Spec.Paths) == 0 {
		return []error{errors.New("spec.paths needs at least one path")}
	}

	var errs []error
	if def.Spec.Components != nil {
		components, err := routeComponents(def.Spec.Components)
		if err != nil {
			errs = append(errs, fmt.Errorf("spec.components: %w", err))
		} else {
			version.OpenAPI.Components = components
		}
	}
	if version.OpenAPI.Paths == nil {
		version.OpenAPI.Paths = make(map[string]spec3.PathProps, len(def.Spec.Paths))
	}
	for _, path := range RoutePaths(def) {
		fail := func(err error) {
			errs = append(errs, fmt.Errorf("spec.paths[%q]: %w", path, err))
		}
		props, err := pathItem(path, def.Spec.Paths[path])
		if err != nil {
			fail(err)
			continue
		}
		// The accepted paths parse without problems, so any problem is the
		// candidate's, whichever path Parse reports it on.
		version.OpenAPI.Paths[path] = props
		if _, problems := manifestroutes.Parse(*version, RouteOptions); len(problems) > 0 {
			delete(version.OpenAPI.Paths, path)
			fail(errors.New(problems[0].Reason))
		}
	}
	return errs
}

// pathItem decodes one of a CustomRoutes' paths into the OpenAPI Path Item
// type the SDK manifest uses.
func pathItem(path string, value any) (spec3.PathProps, error) {
	var props spec3.PathProps
	if !strings.HasPrefix(path, NamespacePathPrefix) {
		return props, fmt.Errorf("the path must start with %s", NamespacePathPrefix)
	}
	// The route parser and the server's mux each decode escapes, so an encoded
	// path could name a resource that the checks on the plain path miss.
	if strings.Contains(path, "%") {
		return props, errors.New("the path cannot contain percent encoding")
	}
	item, ok := value.(map[string]any)
	if !ok {
		return props, errors.New("must be a Path Item object")
	}
	for _, key := range slices.Sorted(maps.Keys(item)) {
		switch key {
		case "summary", "description", "servers", "parameters":
		case "get", "put", "post", "delete", "options", "head", "patch", "trace":
			if _, ok := item[key].(map[string]any); !ok {
				return props, fmt.Errorf("%s must be an operation object", key)
			}
		default:
			return props, fmt.Errorf("unsupported Path Item field %q", key)
		}
	}
	data, err := json.Marshal(item)
	if err != nil {
		return props, err
	}
	if err := json.Unmarshal(data, &props); err != nil {
		return props, err
	}
	ops := manifestroutes.Operations(&props)
	if len(ops) == 0 {
		return props, errors.New("needs at least one method")
	}
	for _, method := range slices.Sorted(maps.Keys(ops)) {
		op := ops[method]
		method = strings.ToLower(method)
		if _, ok := op.Extensions[manifestroutes.ExtensionProxy]; ok {
			return props, fmt.Errorf("%s: proxy operations are only supported by the app settings API", method)
		}
		// A runtime group has no RBAC roles yet, so a declared check would
		// refuse every caller.
		for _, ext := range []string{manifestroutes.ExtensionAuthzResource, manifestroutes.ExtensionAuthzSubresource, manifestroutes.ExtensionAuthzVerb} {
			if _, ok := op.Extensions[ext]; ok {
				return props, fmt.Errorf("%s: %s isn't supported: runtime APIs have no roles to check", method, ext)
			}
		}
		if op.Responses == nil || (op.Responses.Default == nil && len(op.Responses.StatusCodeResponses) == 0) {
			return props, fmt.Errorf("%s.responses needs at least one response", method)
		}
	}
	return props, nil
}

// routeComponents decodes the component types SDK manifests support.
func routeComponents(def *customv0alpha1.CustomRoutesRouteComponents) (app.ManifestVersionOpenAPIComponents, error) {
	var components app.ManifestVersionOpenAPIComponents
	for _, section := range []struct {
		name    string
		entries map[string]any
	}{{"schemas", def.Schemas}, {"responses", def.Responses}, {"examples", def.Examples}} {
		for _, name := range slices.Sorted(maps.Keys(section.entries)) {
			if !componentNamePattern.MatchString(name) {
				return components, fmt.Errorf("%s: invalid component name %q", section.name, name)
			}
			if _, ok := section.entries[name].(map[string]any); !ok {
				return components, fmt.Errorf("%s.%s must be an object", section.name, name)
			}
		}
	}
	data, err := json.Marshal(def)
	if err != nil {
		return components, err
	}
	if err := json.Unmarshal(data, &components); err != nil {
		return components, fmt.Errorf("invalid OpenAPI components: %w", err)
	}
	return components, nil
}
