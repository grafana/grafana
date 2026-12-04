package app

import (
	"net/http"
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

func routeDef(namespace, api, route, path string, methods ...customv0alpha1.CustomRouteRouteMethod) *customv0alpha1.CustomRoute {
	if len(methods) == 0 {
		methods = []customv0alpha1.CustomRouteRouteMethod{customv0alpha1.CustomRouteRouteMethodGET}
	}
	return &customv0alpha1.CustomRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: manifests.RouteName(route, api)},
		Spec:       customv0alpha1.CustomRouteSpec{Api: api, Path: path, Methods: methods},
	}
}

func hookedKind(namespace, api, kind, resource string) *customv0alpha1.CustomKind {
	def := kindDef(namespace, api, kind, resource)
	def.Spec.Admission = &customv0alpha1.CustomKindKindAdmission{
		Validation: []customv0alpha1.CustomKindAdmissionOperation{customv0alpha1.CustomKindAdmissionOperationCREATE},
	}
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

func TestValidateCustomRouteNeedsPlugin(t *testing.T) {
	for name, caller := range map[string]Caller{"grafana": {Grafana: true}, "a user": {}, "a plugin": {Plugin: ownerPlugin}} {
		t.Run(name, func(t *testing.T) {
			v := newValidator(pluginStore(caller))
			err := v.validateCustomRoute(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: routeDef("stacks-1", "plain", "summary", "summary")})
			require.ErrorIs(t, err, manifests.ErrRouteNeedsPlugin)
		})
	}
}

func TestValidateCustomRouteOwner(t *testing.T) {
	for name, tc := range callers {
		t.Run(name, func(t *testing.T) {
			v := newValidator(pluginStore(tc.caller))
			def := routeDef("stacks-1", "inventory", "summary", "summary")
			for _, req := range []*app.AdmissionRequest{
				{Action: resource.AdmissionActionCreate, Object: def},
				{Action: resource.AdmissionActionUpdate, Object: def, OldObject: def},
				{Action: resource.AdmissionActionDelete, OldObject: def},
			} {
				err := v.validateCustomRoute(t.Context(), req)
				if tc.owner {
					require.NoError(t, err, req.Action)
				} else {
					requireForbidden(t, err)
				}
			}
		})
	}
}

func TestValidateCustomRoute(t *testing.T) {
	widgets := *kindDef("stacks-1", "inventory", "Widget", "widgets")
	summary := *routeDef("stacks-1", "inventory", "summary", "summary")
	for name, tc := range map[string]struct {
		route   *customv0alpha1.CustomRoute
		wantErr string
	}{
		"valid":            {route: routeDef("stacks-1", "inventory", "report", "report", "GET", "POST")},
		"kind subresource": {route: routeDef("stacks-1", "inventory", "count", "widgets/{name}/count")},
		"catch-all":        {route: routeDef("stacks-1", "inventory", "files", "files/{path}")},
		"bad name": {
			route:   &customv0alpha1.CustomRoute{ObjectMeta: metav1.ObjectMeta{Namespace: "stacks-1", Name: "summary"}, Spec: summary.Spec},
			wantErr: "name must be <route>.inventory",
		},
		"absolute path":        {route: routeDef("stacks-1", "inventory", "abs", "/abs"), wantErr: "must be relative"},
		"namespace parameter":  {route: routeDef("stacks-1", "inventory", "ns", "x/{namespace}"), wantErr: "can't have a namespace parameter"},
		"duplicate method":     {route: routeDef("stacks-1", "inventory", "twice", "twice", "GET", "GET"), wantErr: "GET is listed twice"},
		"shadows a kind":       {route: routeDef("stacks-1", "inventory", "list", "widgets"), wantErr: "shadows the widgets resource"},
		"status subresource":   {route: routeDef("stacks-1", "inventory", "status", "widgets/{name}/status"), wantErr: "shadows the status subresource"},
		"settings resource":    {route: routeDef("stacks-1", "inventory", "settings", "app"), wantErr: "shadows the app resource"},
		"parameter root":       {route: routeDef("stacks-1", "inventory", "param", "{id}"), wantErr: "must start with a literal segment"},
		"same path as another": {route: routeDef("stacks-1", "inventory", "again", "summary"), wantErr: `path "summary" is already declared`},
	} {
		t.Run(name, func(t *testing.T) {
			store := pluginStore(Caller{Plugin: ownerPlugin})
			store.kinds = []customv0alpha1.CustomKind{widgets}
			store.routes = []customv0alpha1.CustomRoute{summary}
			err := newValidator(store).validateCustomRoute(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: tc.route})
			if tc.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.wantErr)
			}
		})
	}
}

func TestValidateCustomRouteNeedsAMethod(t *testing.T) {
	route := routeDef("stacks-1", "inventory", "none", "none")
	route.Spec.Methods = nil
	err := newValidator(pluginStore(Caller{Plugin: ownerPlugin})).validateCustomRoute(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: route})
	require.ErrorContains(t, err, "at least one method")
}

func TestValidateCustomRouteUpdate(t *testing.T) {
	v := newValidator(pluginStore(Caller{Plugin: ownerPlugin}))
	old := routeDef("stacks-1", "inventory", "summary", "summary")
	moved := routeDef("stacks-1", "inventory", "summary", "elsewhere")
	err := v.validateCustomRoute(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionUpdate, Object: moved, OldObject: old})
	require.ErrorContains(t, err, "spec.api and spec.path can't be changed")

	more := routeDef("stacks-1", "inventory", "summary", "summary", "GET", "POST")
	err = v.validateCustomRoute(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionUpdate, Object: more, OldObject: old})
	require.NoError(t, err, "methods can change")
}

func TestValidateDeletesWithRoutes(t *testing.T) {
	store := pluginStore(Caller{Plugin: ownerPlugin})
	widgets := *kindDef("stacks-1", "inventory", "Widget", "widgets")
	store.kinds = []customv0alpha1.CustomKind{widgets}
	store.routes = []customv0alpha1.CustomRoute{*routeDef("stacks-1", "inventory", "count", "widgets/{name}/count")}
	v := newValidator(store)

	err := v.validateCustomKind(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionDelete, OldObject: &widgets})
	require.ErrorContains(t, err, "has custom routes count.inventory; delete them first")

	store.kinds = nil
	err = v.validateCustomAPI(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionDelete, OldObject: pluginAPI("stacks-1", "inventory", ownerPlugin)})
	require.ErrorContains(t, err, "is used by custom routes count.inventory; delete them first")
}

func TestValidateCustomKindDeleteWithEscapedRoute(t *testing.T) {
	for _, path := range []string{"widgets/{name}/count", "%77idgets/{name}/count", "widget%73/{name}/count"} {
		t.Run(path, func(t *testing.T) {
			store := pluginStore(Caller{Plugin: ownerPlugin})
			widgets := kindDef("stacks-1", "inventory", "Widget", "widgets")
			store.kinds = []customv0alpha1.CustomKind{*widgets}
			route := routeDef("stacks-1", "inventory", "count", path)
			v := newValidator(store)
			require.NoError(t, v.validateCustomRoute(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: route}))
			store.routes = []customv0alpha1.CustomRoute{*route}

			err := v.validateCustomKind(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionDelete, OldObject: widgets})
			require.ErrorContains(t, err, "has custom routes count.inventory; delete them first")
		})
	}
}

func TestValidateCustomKindCannotTakeARoutePath(t *testing.T) {
	store := pluginStore(Caller{Plugin: ownerPlugin})
	store.routes = []customv0alpha1.CustomRoute{*routeDef("stacks-1", "inventory", "summary", "summary")}
	err := newValidator(store).validateCustomKind(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: kindDef("stacks-1", "inventory", "Summary", "summary")})
	require.ErrorContains(t, err, "shadows the summary resource")
}

func TestValidateDeletesOfMissingAPIs(t *testing.T) {
	// A definition whose API is gone can always be cleaned up.
	v := newValidator(&fakeStore{})
	require.NoError(t, v.validateCustomKind(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionDelete, OldObject: kindDef("stacks-1", "gone", "Widget", "widgets")}))
	require.NoError(t, v.validateCustomRoute(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionDelete, OldObject: routeDef("stacks-1", "gone", "summary", "summary")}))
}
