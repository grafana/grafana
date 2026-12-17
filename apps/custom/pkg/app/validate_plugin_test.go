package app

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	customv0alpha1 "github.com/grafana/grafana/apps/custom/pkg/apis/custom/v0alpha1"
	"github.com/grafana/grafana/apps/custom/pkg/manifests"
)

const ownerPlugin = "test-delegate-app"

func pluginAPI(namespace, name, plugin string) *customv0alpha1.CustomAPI {
	api := customAPI(namespace, name)
	api.Spec.Plugin = &plugin
	return api
}

// operations is a Path Item with an operation for each method, GET when none
// is given.
func operations(route string, methods ...string) map[string]any {
	if len(methods) == 0 {
		methods = []string{"GET"}
	}
	item := map[string]any{}
	for _, method := range methods {
		item[strings.ToLower(method)] = map[string]any{
			"operationId": strings.ToLower(method) + strings.ToUpper(route[:1]) + route[1:],
			"responses":   map[string]any{"200": map[string]any{"description": "OK"}},
		}
	}
	return item
}

// routesDef is api's CustomRoutes, with paths given relative to the namespace.
func routesDef(namespace, api string, paths map[string]any) *customv0alpha1.CustomRoutes {
	full := make(map[string]any, len(paths))
	for path, item := range paths {
		full[manifests.NamespacePathPrefix+path] = item
	}
	return &customv0alpha1.CustomRoutes{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: manifests.RoutesName(api, manifests.Version)},
		Spec:       customv0alpha1.CustomRoutesSpec{Api: api, Version: manifests.Version, Paths: full},
	}
}

// summaryRoutes is api's CustomRoutes with a GET summary route.
func summaryRoutes(api string) *customv0alpha1.CustomRoutes {
	return routesDef("stacks-1", api, map[string]any{"summary": operations("summary")})
}

func hookedKind(namespace, api, kind, resource string) *customv0alpha1.CustomKind {
	def := kindDef(namespace, api, kind, resource)
	def.Spec.Admission = &customv0alpha1.CustomKindKindAdmission{Create: new(customv0alpha1.CustomKindAdmissionHookValidate)}
	return def
}

// pluginStore has the inventory API, owned by ownerPlugin, written by caller.
func pluginStore(caller Caller) *fakeStore {
	return &fakeStore{
		apis: map[resource.Identifier]*customv0alpha1.CustomAPI{
			{Namespace: "stacks-1", Name: "inventory"}: pluginAPI("stacks-1", "inventory", ownerPlugin),
			{Namespace: "stacks-1", Name: "plain"}:     customAPI("stacks-1", "plain"),
		},
		caller: caller,
	}
}

func requireForbidden(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	var admission resource.AdmissionError
	require.ErrorAs(t, err, &admission)
	assert.Equal(t, http.StatusForbidden, admission.StatusCode())
	assert.ErrorContains(t, err, `owned by plugin "test-delegate-app"`)
}

var callers = map[string]struct {
	caller Caller
	owner  bool
}{
	"the owning plugin": {Caller{Plugin: ownerPlugin}, true},
	"grafana":           {Caller{Grafana: true}, true},
	"another plugin":    {Caller{Plugin: "other-app"}, false},
	"a user":            {Caller{}, false},
}

func TestValidateCustomAPIOwner(t *testing.T) {
	for name, tc := range callers {
		t.Run(name, func(t *testing.T) {
			v := newValidator(pluginStore(tc.caller))
			api := pluginAPI("stacks-1", "inventory", ownerPlugin)
			for _, req := range []*app.AdmissionRequest{
				{Action: resource.AdmissionActionCreate, Object: api},
				{Action: resource.AdmissionActionUpdate, Object: api, OldObject: api},
				{Action: resource.AdmissionActionDelete, OldObject: api},
			} {
				err := v.validateCustomAPI(t.Context(), req)
				if tc.owner {
					require.NoError(t, err, req.Action)
				} else {
					requireForbidden(t, err)
				}
			}
		})
	}
}

func TestValidateCustomAPIPluginIsFixed(t *testing.T) {
	v := newValidator(pluginStore(Caller{Plugin: ownerPlugin}))
	owned := pluginAPI("stacks-1", "inventory", ownerPlugin)
	for name, tc := range map[string]struct{ old, obj *customv0alpha1.CustomAPI }{
		"removed": {owned, customAPI("stacks-1", "inventory")},
		"added":   {customAPI("stacks-1", "inventory"), owned},
		"changed": {owned, pluginAPI("stacks-1", "inventory", "other-app")},
	} {
		t.Run(name, func(t *testing.T) {
			err := v.validateCustomAPI(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionUpdate, Object: tc.obj, OldObject: tc.old})
			require.ErrorContains(t, err, "spec.plugin can't be changed")
		})
	}

	err := v.validateCustomAPI(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: pluginAPI("stacks-1", "inventory", "Not A Plugin")})
	require.ErrorContains(t, err, "must be a plugin ID")
}

func TestValidateCustomKindOwner(t *testing.T) {
	for name, tc := range callers {
		t.Run(name, func(t *testing.T) {
			store := pluginStore(tc.caller)
			v := newValidator(store)
			def := hookedKind("stacks-1", "inventory", "Widget", "widgets")
			for _, req := range []*app.AdmissionRequest{
				{Action: resource.AdmissionActionCreate, Object: def},
				{Action: resource.AdmissionActionUpdate, Object: def, OldObject: def},
				{Action: resource.AdmissionActionDelete, OldObject: def},
			} {
				err := v.validateCustomKind(t.Context(), req)
				if tc.owner {
					require.NoError(t, err, req.Action)
				} else {
					requireForbidden(t, err)
				}
			}
		})
	}
}

func TestValidateCustomKindAdmissionNeedsPlugin(t *testing.T) {
	// Even Grafana can't declare hooks nothing would serve.
	v := newValidator(pluginStore(Caller{Grafana: true}))
	err := v.validateCustomKind(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: hookedKind("stacks-1", "plain", "Widget", "widgets")})
	require.ErrorContains(t, err, "spec.admission needs a custom API with a plugin")

	// Without hooks, an API without a plugin keeps working as before, for anyone.
	v = newValidator(pluginStore(Caller{}))
	err = v.validateCustomKind(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: kindDef("stacks-1", "plain", "Widget", "widgets")})
	require.NoError(t, err)
}

func TestValidateCustomKindDeleteCanOnlyBeValidated(t *testing.T) {
	def := kindDef("stacks-1", "inventory", "Widget", "widgets")
	def.Spec.Admission = &customv0alpha1.CustomKindKindAdmission{Delete: new(customv0alpha1.CustomKindAdmissionHookMutate)}
	err := newValidator(pluginStore(Caller{Plugin: ownerPlugin})).validateCustomKind(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: def})
	require.ErrorContains(t, err, "spec.admission.delete can only be validate")
}

func TestValidateCustomRoutesNeedsPlugin(t *testing.T) {
	for name, caller := range map[string]Caller{"grafana": {Grafana: true}, "a user": {}, "a plugin": {Plugin: ownerPlugin}} {
		t.Run(name, func(t *testing.T) {
			v := newValidator(pluginStore(caller))
			err := v.validateCustomRoutes(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: summaryRoutes("plain")})
			require.ErrorIs(t, err, manifests.ErrRoutesNeedPlugin)
		})
	}
}

func TestValidateCustomRoutesOwner(t *testing.T) {
	for name, tc := range callers {
		t.Run(name, func(t *testing.T) {
			v := newValidator(pluginStore(tc.caller))
			def := summaryRoutes("inventory")
			for _, req := range []*app.AdmissionRequest{
				{Action: resource.AdmissionActionCreate, Object: def},
				{Action: resource.AdmissionActionUpdate, Object: def, OldObject: def},
				{Action: resource.AdmissionActionDelete, OldObject: def},
			} {
				err := v.validateCustomRoutes(t.Context(), req)
				if tc.owner {
					require.NoError(t, err, req.Action)
				} else {
					requireForbidden(t, err)
				}
			}
		})
	}
}

func TestValidateCustomRoutesPaths(t *testing.T) {
	widgets := *kindDef("stacks-1", "inventory", "Widget", "widgets")
	for name, tc := range map[string]struct {
		path    string
		wantErr string
	}{
		"kind subresource":   {path: "widgets/{name}/count"},
		"catch-all":          {path: "files/{path}"},
		"shadows a kind":     {path: "widgets", wantErr: "shadows the widgets resource"},
		"status subresource": {path: "widgets/{name}/status", wantErr: "shadows the status subresource"},
		"settings resource":  {path: "app", wantErr: "shadows the app resource"},
		"parameter root":     {path: "{id}", wantErr: "must start with a literal segment"},
	} {
		t.Run(name, func(t *testing.T) {
			store := pluginStore(Caller{Plugin: ownerPlugin})
			store.kinds = []customv0alpha1.CustomKind{widgets}
			def := routesDef("stacks-1", "inventory", map[string]any{
				"summary": operations("summary", "GET", "POST"),
				tc.path:   operations("route"),
			})
			err := newValidator(store).validateCustomRoutes(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: def})
			if tc.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, fmt.Sprintf("spec.paths[%q]", manifests.NamespacePathPrefix+tc.path))
				require.ErrorContains(t, err, tc.wantErr)
			}
		})
	}
}

func TestValidateCustomRoutesNeedsAPathAndAMethod(t *testing.T) {
	v := newValidator(pluginStore(Caller{Plugin: ownerPlugin}))
	err := v.validateCustomRoutes(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: routesDef("stacks-1", "inventory", nil)})
	require.ErrorContains(t, err, "spec.paths needs at least one path")

	err = v.validateCustomRoutes(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: routesDef("stacks-1", "inventory", map[string]any{"none": map[string]any{}})})
	require.ErrorContains(t, err, "at least one method")
}

func TestValidateCustomRoutesUpdate(t *testing.T) {
	v := newValidator(pluginStore(Caller{Plugin: ownerPlugin}))
	old := summaryRoutes("inventory")
	for _, change := range []func(*customv0alpha1.CustomRoutes){
		func(d *customv0alpha1.CustomRoutes) { d.Spec.Api = "plain" },
		func(d *customv0alpha1.CustomRoutes) { d.Spec.Version = "v2" },
	} {
		changed := old.Copy().(*customv0alpha1.CustomRoutes)
		change(changed)
		err := v.validateCustomRoutes(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionUpdate, Object: changed, OldObject: old})
		require.ErrorContains(t, err, "spec.api and spec.version can't be changed")
	}

	more := routesDef("stacks-1", "inventory", map[string]any{"summary": operations("summary", "GET", "POST"), "report": operations("report")})
	err := v.validateCustomRoutes(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionUpdate, Object: more, OldObject: old})
	require.NoError(t, err, "paths and methods can change")
}

func TestValidateDeletesWithRoutes(t *testing.T) {
	store := pluginStore(Caller{Plugin: ownerPlugin})
	widgets := *kindDef("stacks-1", "inventory", "Widget", "widgets")
	store.kinds = []customv0alpha1.CustomKind{widgets}
	store.routes = []customv0alpha1.CustomRoutes{*routesDef("stacks-1", "inventory", map[string]any{"widgets/{name}/count": operations("count")})}
	v := newValidator(store)

	err := v.validateCustomKind(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionDelete, OldObject: &widgets})
	require.ErrorContains(t, err, "has routes /namespaces/{namespace}/widgets/{name}/count in custom routes inventory.v0alpha1; remove them first")

	store.kinds = nil
	err = v.validateCustomAPI(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionDelete, OldObject: pluginAPI("stacks-1", "inventory", ownerPlugin)})
	require.ErrorContains(t, err, "is used by custom routes inventory.v0alpha1; delete them first")
}

func TestValidateCustomRoutesRefusePercentEncoding(t *testing.T) {
	for _, path := range []string{"%77idgets/{name}/count", "widgets%2F{name}/count", "widgets/{name}/c%6Funt"} {
		t.Run(path, func(t *testing.T) {
			store := pluginStore(Caller{Plugin: ownerPlugin})
			store.kinds = []customv0alpha1.CustomKind{*kindDef("stacks-1", "inventory", "Widget", "widgets")}
			routes := routesDef("stacks-1", "inventory", map[string]any{path: operations("count")})
			err := newValidator(store).validateCustomRoutes(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: routes})
			require.ErrorContains(t, err, "cannot contain percent encoding")
		})
	}
}

func TestValidateCustomKindCannotTakeARoutePath(t *testing.T) {
	store := pluginStore(Caller{Plugin: ownerPlugin})
	store.routes = []customv0alpha1.CustomRoutes{*summaryRoutes("inventory")}
	err := newValidator(store).validateCustomKind(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: kindDef("stacks-1", "inventory", "Summary", "summary")})
	require.ErrorContains(t, err, "shadows the summary resource")
}

func TestValidateDeletesOfMissingAPIs(t *testing.T) {
	// A definition whose API is gone can always be cleaned up.
	v := newValidator(&fakeStore{})
	require.NoError(t, v.validateCustomKind(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionDelete, OldObject: kindDef("stacks-1", "gone", "Widget", "widgets")}))
	require.NoError(t, v.validateCustomRoutes(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionDelete, OldObject: summaryRoutes("gone")}))
}

func TestValidateCustomRoutesOpenAPI(t *testing.T) {
	summary := manifests.NamespacePathPrefix + "summary"
	get := func(d *customv0alpha1.CustomRoutes) map[string]any {
		return d.Spec.Paths[summary].(map[string]any)["get"].(map[string]any)
	}
	item := func(d *customv0alpha1.CustomRoutes) map[string]any { return d.Spec.Paths[summary].(map[string]any) }
	for name, tc := range map[string]struct {
		change func(*customv0alpha1.CustomRoutes)
		want   string
	}{
		"wrong version":           {func(d *customv0alpha1.CustomRoutes) { d.Spec.Version = "v2"; d.Name = "inventory.v2" }, "spec.version must be"},
		"wrong name":              {func(d *customv0alpha1.CustomRoutes) { d.Name = "summary.inventory" }, `name must be "inventory.v0alpha1"`},
		"namespace-relative path": {func(d *customv0alpha1.CustomRoutes) { d.Spec.Paths["summary"] = d.Spec.Paths[summary] }, "must start with"},
		"cluster path":            {func(d *customv0alpha1.CustomRoutes) { d.Spec.Paths["/summary"] = d.Spec.Paths[summary] }, "must start with"},
		"fixed namespace": {func(d *customv0alpha1.CustomRoutes) {
			d.Spec.Paths["/namespaces/stacks-2/summary"] = d.Spec.Paths[summary]
		}, "must start with"},
		"not a Path Item":                         {func(d *customv0alpha1.CustomRoutes) { d.Spec.Paths[summary] = "invalid" }, "must be a Path Item object"},
		"uppercase method":                        {func(d *customv0alpha1.CustomRoutes) { item(d)["GET"] = get(d) }, "unsupported Path Item field"},
		"malformed operation":                     {func(d *customv0alpha1.CustomRoutes) { item(d)["get"] = "invalid" }, "get must be an operation object"},
		"null operation alongside a valid method": {func(d *customv0alpha1.CustomRoutes) { item(d)["post"] = nil }, "post must be an operation object"},
		"no responses":                            {func(d *customv0alpha1.CustomRoutes) { item(d)["get"] = map[string]any{} }, "responses needs at least one response"},
		"unsupported method":                      {func(d *customv0alpha1.CustomRoutes) { item(d)["trace"] = get(d) }, "method is not served"},
		"proxy":                                   {func(d *customv0alpha1.CustomRoutes) { get(d)["x-grafana-proxy"] = map[string]any{} }, "proxy operations"},
		"access check": {func(d *customv0alpha1.CustomRoutes) {
			get(d)["x-grafana-declared-authz-resource"] = "widgets"
		}, "runtime APIs have no roles to check"},
	} {
		t.Run(name, func(t *testing.T) {
			def := summaryRoutes("inventory")
			tc.change(def)
			err := newValidator(pluginStore(Caller{Plugin: ownerPlugin})).validateCustomRoutes(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: def})
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestValidateCustomRoutesComponents(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*customv0alpha1.CustomRoutesRouteComponents)
		want   string
	}{
		"valid":              {func(*customv0alpha1.CustomRoutesRouteComponents) {}, ""},
		"bad component name": {func(c *customv0alpha1.CustomRoutesRouteComponents) { c.Schemas["bad/name"] = map[string]any{} }, "invalid component name"},
		"null schema":        {func(c *customv0alpha1.CustomRoutesRouteComponents) { c.Schemas["Summary"] = nil }, "must be an object"},
		"malformed schema": {func(c *customv0alpha1.CustomRoutesRouteComponents) {
			c.Schemas["Summary"] = map[string]any{"properties": "invalid"}
		}, "invalid OpenAPI components"},
		"malformed response": {func(c *customv0alpha1.CustomRoutesRouteComponents) {
			c.Responses = map[string]any{"OK": map[string]any{"description": true}}
		}, "invalid OpenAPI components"},
	} {
		t.Run(name, func(t *testing.T) {
			def := summaryRoutes("inventory")
			def.Spec.Components = &customv0alpha1.CustomRoutesRouteComponents{Schemas: map[string]any{"Summary": map[string]any{"type": "object"}}}
			tc.change(def.Spec.Components)
			err := newValidator(pluginStore(Caller{Plugin: ownerPlugin})).validateCustomRoutes(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: def})
			if tc.want == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, "spec.components")
				require.ErrorContains(t, err, tc.want)
			}
		})
	}
}

func TestValidateCustomKindUIRoutes(t *testing.T) {
	const pages = "/a/" + ownerPlugin + "/"
	for name, tc := range map[string]struct {
		route, createRoute string
		wantErr            string
	}{
		"plugin pages":              {route: pages + "widgets/{name}", createRoute: pages + "widgets/new"},
		"route only":                {route: pages + "widgets/{name}/edit"},
		"create route with a slash": {createRoute: pages + "widgets/new/"},
		"route without name":        {route: pages + "widgets", wantErr: "spec.extensions.ui.route must contain {name}"},
		"another plugin's page":     {route: "/a/other-app/widgets/{name}", wantErr: `must be a page of plugin "test-delegate-app"`},
		"plugin id prefix only":     {route: "/a/" + ownerPlugin + "x/{name}", wantErr: "must be a page of plugin"},
		"plugin root":               {createRoute: pages, wantErr: "must be a page of plugin"},
		"outside the plugin":        {createRoute: "/dashboards/new", wantErr: "must be a page of plugin"},
		"absolute url":              {createRoute: "https://example.com" + pages, wantErr: "must be a page of plugin"},
		"protocol relative":         {createRoute: "//example.com" + pages, wantErr: "must be a page of plugin"},
		"dot segments":              {route: pages + "../../admin/{name}", wantErr: "must be a clean path"},
		"escapes":                   {createRoute: pages + "%2e%2e/new", wantErr: "must be a path of letters"},
		"query":                     {createRoute: pages + "new?x=1", wantErr: "must be a path of letters"},
		"backslash":                 {createRoute: pages + `\new`, wantErr: "must be a path of letters"},
		"another parameter":         {route: pages + "{name}/{id}", wantErr: "with {name} as its only parameter"},
		"name in create route":      {createRoute: pages + "{name}", wantErr: "with {name} as its only parameter"},
		"too long":                  {route: pages + strings.Repeat("w", 255) + "/{name}", wantErr: "must be at most 255 characters"},
	} {
		t.Run(name, func(t *testing.T) {
			def := kindDef("stacks-1", "inventory", "Widget", "widgets")
			ui := &customv0alpha1.CustomKindKindUI{}
			if tc.route != "" {
				ui.Route = &tc.route
			}
			if tc.createRoute != "" {
				ui.CreateRoute = &tc.createRoute
			}
			def.Spec.Extensions = &customv0alpha1.CustomKindKindExtensions{Ui: ui}
			err := newValidator(pluginStore(Caller{Plugin: ownerPlugin})).validateCustomKind(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: def})
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestValidateCustomKindUIRouteNameOutsidePluginSegment(t *testing.T) {
	// With the name replaced by "name", /a/my-{name}-app/ reads as the plugin's
	// own pages, but an object named foo would link to plugin my-foo-app.
	const plugin = "my-name-app"
	store := &fakeStore{
		apis:   map[resource.Identifier]*customv0alpha1.CustomAPI{{Namespace: "stacks-1", Name: "inventory"}: pluginAPI("stacks-1", "inventory", plugin)},
		caller: Caller{Plugin: plugin},
	}
	for _, route := range []string{"/a/my-{name}-app/widgets", "/a/{name}/widgets"} {
		t.Run(route, func(t *testing.T) {
			def := kindDef("stacks-1", "inventory", "Widget", "widgets")
			def.Spec.Extensions = &customv0alpha1.CustomKindKindExtensions{Ui: &customv0alpha1.CustomKindKindUI{Route: new(route)}}
			err := newValidator(store).validateCustomKind(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: def})
			require.ErrorContains(t, err, `must be a page of plugin "my-name-app"`)
		})
	}

	def := kindDef("stacks-1", "inventory", "Widget", "widgets")
	def.Spec.Extensions = &customv0alpha1.CustomKindKindExtensions{Ui: &customv0alpha1.CustomKindKindUI{Route: new("/a/my-name-app/widgets/{name}")}}
	err := newValidator(store).validateCustomKind(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: def})
	require.NoError(t, err)
}
