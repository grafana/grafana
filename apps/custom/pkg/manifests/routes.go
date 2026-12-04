package manifests

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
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

// ErrPathNeedsPlugin is why a CustomPath of an API without a plugin is
// refused: there is nothing to send its requests to.
var ErrPathNeedsPlugin = errors.New("custom paths need a custom API owned by a plugin, which serves them")

// PathName keeps all definitions of an API together when sorted by name.
func PathName(api, version, name string) string {
	return api + "." + version + "." + name
}

const NamespacePathPrefix = "/" + manifestroutes.NamespacedPrefix + "/"

// PathItem decodes the same OpenAPI Path Item type used by the SDK manifest.
func PathItem(def *customv0alpha1.CustomPath) (spec3.PathProps, error) {
	var props spec3.PathProps
	if def.Spec.Version != Version {
		return props, fmt.Errorf("spec.version must be %s", Version)
	}
	if !strings.HasPrefix(def.Spec.Path, NamespacePathPrefix) {
		return props, errors.New("spec.path must start with /namespaces/{namespace}/")
	}
	for _, key := range slices.Sorted(maps.Keys(def.Spec.Openapi)) {
		value := def.Spec.Openapi[key]
		switch key {
		case "summary", "description", "servers", "parameters":
		case "get", "put", "post", "delete", "options", "head", "patch", "trace":
			if _, ok := value.(map[string]any); !ok {
				return props, fmt.Errorf("spec.openapi: %s must be an operation object", key)
			}
		default:
			return props, fmt.Errorf("spec.openapi: unsupported Path Item field %q", key)
		}
	}
	data, err := json.Marshal(def.Spec.Openapi)
	if err != nil {
		return props, fmt.Errorf("spec.openapi: %w", err)
	}
	if err := json.Unmarshal(data, &props); err != nil {
		return props, fmt.Errorf("spec.openapi: %w", err)
	}
	ops := manifestroutes.Operations(&props)
	if len(ops) == 0 {
		return props, errors.New("spec.openapi needs at least one method")
	}
	for _, method := range slices.Sorted(maps.Keys(ops)) {
		op := ops[method]
		if _, ok := op.Extensions[manifestroutes.ExtensionProxy]; ok {
			return props, fmt.Errorf("spec.openapi.%s: proxy operations are only supported by the app settings API", strings.ToLower(method))
		}
		// A runtime group has no RBAC roles yet, so a declared check would
		// refuse every caller.
		for _, ext := range []string{manifestroutes.ExtensionAuthzResource, manifestroutes.ExtensionAuthzSubresource, manifestroutes.ExtensionAuthzVerb} {
			if _, ok := op.Extensions[ext]; ok {
				return props, fmt.Errorf("spec.openapi.%s: %s isn't supported: runtime APIs have no roles to check", strings.ToLower(method), ext)
			}
		}
		if op.Responses == nil || (op.Responses.Default == nil && len(op.Responses.StatusCodeResponses) == 0) {
			return props, fmt.Errorf("spec.openapi.%s.responses needs at least one response", strings.ToLower(method))
		}
	}
	return props, nil
}

// ValidatePaths checks that routes can all be served in a version with kinds,
// by the same rules the router serves them by.
func ValidatePaths(kinds []app.ManifestVersionKind, routes []*customv0alpha1.CustomPath) error {
	version := app.ManifestVersion{Name: Version, Kinds: kinds}
	errs := addPaths(&version, routes)
	return errors.Join(errs...)
}

// addPaths adds routes to version's OpenAPI paths, sorted by name, so which
// of two clashing routes wins doesn't depend on the input order. A route that
// can't be served is left out and reported.
func addPaths(version *app.ManifestVersion, routes []*customv0alpha1.CustomPath) []error {
	if len(routes) == 0 {
		return nil
	}
	sorted := slices.Clone(routes)
	slices.SortFunc(sorted, func(a, b *customv0alpha1.CustomPath) int { return cmp.Compare(a.Name, b.Name) })
	if version.OpenAPI.Paths == nil {
		version.OpenAPI.Paths = make(map[string]spec3.PathProps, len(routes))
	}

	var errs []error
	for _, def := range sorted {
		fail := func(err error) {
			errs = append(errs, fmt.Errorf("custom path %s/%s: %w", def.Namespace, def.Name, err))
		}
		props, err := PathItem(def)
		if err != nil {
			fail(err)
			continue
		}
		path := def.Spec.Path
		if _, ok := version.OpenAPI.Paths[path]; ok {
			fail(fmt.Errorf("path %q is already declared", def.Spec.Path))
			continue
		}
		// The accepted routes parse without problems, so any problem is the
		// candidate's, whichever path Parse reports it on.
		version.OpenAPI.Paths[path] = props
		if _, problems := manifestroutes.Parse(*version, RouteOptions); len(problems) > 0 {
			delete(version.OpenAPI.Paths, path)
			fail(errors.New(problems[0].Reason))
			continue
		}
	}
	return errs
}
