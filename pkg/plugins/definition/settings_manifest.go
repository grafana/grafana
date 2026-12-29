package definition

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/grafana/grafana-app-sdk/app"
	approutes "github.com/grafana/grafana-app-sdk/routes"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest/manifestio"
	"github.com/grafana/grafana-plugin-sdk-go/v3/routes"
	"github.com/grafana/grafana/pkg/apimachinery/manifestcompat"
	"github.com/grafana/grafana/pkg/plugins"
	"k8s.io/kube-openapi/pkg/spec3"
)

// The settings API's version, resource and the name of its one object. They
// are those of pkg/apis/appplugin/v0alpha1, which this module cannot import.
const (
	SettingsAPIVersion  = "v0alpha1"
	SettingsAPIResource = "app"
	SettingsAPIInstance = "instance"
)

// The settings manifest's version declares its routes below the settings
// object's subresources: the plugin's own resources, which it serves, and the
// routes its proxy forwards. Those are the only routes the settings API serves.
const (
	SettingsProxyRoot     = settingsObjectRoot + "/proxy"
	SettingsResourcesRoot = settingsObjectRoot + "/resources"

	settingsObjectRoot = "/namespaces/{namespace}/" + SettingsAPIResource + "/{name}"
	// settingsInstanceRoot is the settings object as an app manifest may
	// name it instead: by the URL it is served at.
	settingsInstanceRoot = "/namespaces/{namespace}/" + SettingsAPIResource + "/" + SettingsAPIInstance
)

// IsBelow reports whether path is root or below it.
func IsBelow(path, root string) bool {
	return path == root || strings.HasPrefix(path, root+"/")
}

// SettingsRouteOptions are the rules the settings group's routes are served
// with. settingsManifestRouteOptions are the same rules for the app manifest
// LoadSettings checks.
var (
	SettingsRouteOptions         = routes.Options{UnservedMethods: []string{http.MethodTrace}}
	settingsManifestRouteOptions = approutes.Options{UnservedMethods: SettingsRouteOptions.UnservedMethods}
)

// LoadSettings derives the app settings group from the plugin.json data
// available to both local and remote loaders. Explicit routes take precedence.
func (p *PluginDefinition) LoadSettings() error {
	foundation := p.Settings
	p.Settings = nil
	if p.JSONData.Type != plugins.TypeApp {
		return nil
	}
	if foundation == nil {
		foundation = &app.ManifestData{}
	}
	resources, proxy, components, errs := settingsRoutes(foundation)
	overlay := app.ManifestVersion{
		Name:    SettingsAPIVersion,
		OpenAPI: app.ManifestVersionOpenAPI{Components: cloneComponents(components)},
	}
	schema := p.Schemas[SettingsAPIVersion]
	if err := withPluginSchema(&overlay, resources, schema); err != nil {
		errs = append(errs, err)
	}
	data := p.JSONData
	// A declared proxy replaces plugin.json routes even if it is invalid.
	if len(proxy) != 0 {
		data.Routes = nil
	}
	errs = append(errs, dropInvalidProxyOperations(proxy)...)
	for _, set := range []struct {
		name  string
		paths map[string]spec3.PathProps
	}{{"resource", resources}, {"proxy", proxy}} {
		if len(set.paths) == 0 {
			continue
		}
		candidate := withPaths(overlay, set.paths)
		if _, problems := approutes.Parse(candidate, settingsManifestRouteOptions); len(problems) > 0 {
			errs = append(errs, fmt.Errorf("%s routes are left out: %w", set.name, problems[0]))
			continue
		}
		overlay = candidate
	}
	settings, err := deriveSettings(data, overlay.OpenAPI.Paths)
	if err != nil && len(data.Routes) > 0 {
		errs = append(errs, fmt.Errorf("proxy routes are left out: %w", err))
		data.Routes = nil
		settings, err = deriveSettings(data, overlay.OpenAPI.Paths)
	}
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	settings.ExtraPermissions = foundation.ExtraPermissions
	settings.Roles = foundation.Roles
	settings.RoleBindings = foundation.RoleBindings
	settings.AppName = p.JSONData.ID
	if foundation.AppName != "" {
		settings.AppName = foundation.AppName
	}
	version := &settings.Versions[0]
	version.OpenAPI.Components = overlay.OpenAPI.Components
	// Grafana already serves opaque backend resources and trailing slash
	// aliases. Only publish explicitly described resource and proxy paths.
	for path := range version.OpenAPI.Paths {
		if _, declared := overlay.OpenAPI.Paths[path]; !declared && (IsBelow(path, SettingsResourcesRoot) || strings.HasSuffix(path, "/")) {
			delete(version.OpenAPI.Paths, path)
		}
	}
	kind := &version.Kinds[0]
	// Only publish the secure keys declared by the installed plugin.
	kind.SecureValues = nil
	for _, v := range foundation.Versions {
		if v.Name != SettingsAPIVersion || !v.Served {
			continue
		}
		for _, declared := range v.Kinds {
			if declared.Kind == "Settings" && declared.Resource == SettingsAPIResource {
				if declared.Schema != nil {
					kind.Schema = declared.Schema
				}
				kind.SecureValues = slices.Clone(declared.SecureValues)
			}
		}
	}
	if schema != nil && schema.SettingsSchema != nil {
		if err := withSettingsSchema(kind, schema.SettingsSchema); err != nil {
			errs = append(errs, fmt.Errorf("the settings schema is left out: %w", err))
		}
	}
	p.Settings = settings
	return errors.Join(errs...)
}

func deriveSettings(data plugins.JSONData, paths map[string]spec3.PathProps) (*app.ManifestData, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	group, err := manifestio.SettingsFromPluginJSON(bytes.NewReader(raw), paths)
	if err != nil {
		return nil, err
	}
	return manifestcompat.AppManifest(group)
}

// settingsRoutes returns the resource and proxy routes the settings manifest's
// foundation declares, below the settings object as SettingsResourcesRoot and
// SettingsProxyRoot name it, and errors for what it declares that the settings
// API does not serve, with the components its routes may refer to.
func settingsRoutes(foundation *app.ManifestData) (resources, proxy map[string]spec3.PathProps, components app.ManifestVersionOpenAPIComponents, errs []error) {
	resources, proxy = map[string]spec3.PathProps{}, map[string]spec3.PathProps{}
	for _, version := range foundation.Versions {
		if version.Name != SettingsAPIVersion {
			if version.Served {
				errs = append(errs, fmt.Errorf("version %s is not served: the settings API serves only %s", version.Name, SettingsAPIVersion))
			}
			continue
		}
		components = version.OpenAPI.Components
		for path, props := range version.OpenAPI.Paths {
			if rest, ok := strings.CutPrefix(path, settingsInstanceRoot); ok && (rest == "" || rest[0] == '/') {
				path = settingsObjectRoot + rest
			}
			switch {
			case IsBelow(path, SettingsProxyRoot):
				proxy[path] = props
			case IsBelow(path, SettingsResourcesRoot):
				for method, op := range routes.Operations(&props) {
					if _, ok := op.Extensions[routes.ExtensionProxy]; ok {
						errs = append(errs, fmt.Errorf("%s %s: %s is only served below the proxy subresource", method, path, routes.ExtensionProxy))
						props = WithoutProxyExtension(props)
						break
					}
				}
				resources[path] = props
			default:
				errs = append(errs, fmt.Errorf("%s is not served: the settings API serves routes only below its resources and proxy subresources", path))
			}
		}
	}
	return resources, proxy, components, errs
}

// dropInvalidProxyOperations removes from proxy each operation whose
// ExtensionProxy is missing or does not decode, and returns why, so one bad
// operation does not leave out every proxy route. A path left without
// operations is removed.
func dropInvalidProxyOperations(proxy map[string]spec3.PathProps) []error {
	var errs []error
	for _, path := range slices.Sorted(maps.Keys(proxy)) {
		props := proxy[path]
		ops := routes.Operations(&props)
		for _, method := range slices.Sorted(maps.Keys(ops)) {
			_, err := ProxyRouteFor(path, method, ops[method])
			if err == nil {
				continue
			}
			errs = append(errs, fmt.Errorf("proxy route is left out: %w", err))
			*operationFor(&props, method) = nil
			delete(ops, method)
		}
		if len(ops) == 0 {
			delete(proxy, path)
			continue
		}
		proxy[path] = props
	}
	return errs
}

// withPaths returns version with paths added to its OpenAPI paths.
func withPaths(version app.ManifestVersion, paths map[string]spec3.PathProps) app.ManifestVersion {
	merged := make(map[string]spec3.PathProps, len(version.OpenAPI.Paths)+len(paths))
	maps.Copy(merged, version.OpenAPI.Paths)
	maps.Copy(merged, paths)
	version.OpenAPI.Paths = merged
	return version
}

// ProxyRouteFor returns the plugin route an operation of the settings proxy
// route declared at path is forwarded with.
func ProxyRouteFor(declared string, method string, op *spec3.Operation) (*plugins.Route, error) {
	rel := strings.TrimPrefix(declared, SettingsProxyRoot)
	forwarded, ok, err := ProxyRouteFromOperation(rel, method, op)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, declared, err)
	}
	if !ok {
		return nil, fmt.Errorf("%s %s: a route below the proxy subresource must declare %s", method, declared, routes.ExtensionProxy)
	}
	return forwarded, nil
}

// WithTrailingSlashes returns routes with a copy of each proxy route that does
// not match the rest of the path, which matches its path with a trailing
// slash, as the plugin proxy does. A copy keeps the route's Declared path, so it
// is served and published as that route. A path a route already matches is not
// copied, nor is a copy that would conflict with another route: routes are
// mounted on a ServeMux, which panics on a conflict, and routes.Parse
// only checked the declared routes.
func WithTrailingSlashes(routes []routes.Route) []routes.Route {
	scratch := http.NewServeMux()
	for _, r := range routes {
		_ = registers(scratch, r)
	}
	out := slices.Clone(routes)
	for _, r := range routes {
		if !IsBelow(r.Declared, SettingsProxyRoot) || strings.HasSuffix(r.Pattern, "...}") || strings.HasSuffix(r.Pattern, "{$}") {
			continue
		}
		copied := r
		copied.Pattern += "/{$}"
		if registers(scratch, copied) {
			out = append(out, copied)
		}
	}
	return out
}

// registers registers r's operations on mux, reporting false if one conflicts
// with a pattern already registered, or is one.
func registers(mux *http.ServeMux, r routes.Route) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	for method := range routes.Operations(&r.Operations) {
		mux.Handle(method+" /"+r.Pattern, http.NotFoundHandler())
	}
	return true
}
