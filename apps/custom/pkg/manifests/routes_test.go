package manifests

import (
	"strings"
	"testing"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	customv0alpha1 "github.com/grafana/grafana/apps/custom/pkg/apis/custom/v0alpha1"
)

func pluginAPI(namespace, name, plugin string) customv0alpha1.CustomAPI {
	api := customAPI(namespace, name, "")
	api.Spec.Plugin = &plugin
	return api
}

func routeDef(namespace, api, route, path string, methods ...string) customv0alpha1.CustomPath {
	openapi := map[string]any{}
	for _, method := range methods {
		openapi[strings.ToLower(method)] = map[string]any{
			"operationId": strings.ToLower(method) + strings.ToUpper(route[:1]) + route[1:],
			"responses":   map[string]any{"200": map[string]any{"description": "OK"}},
		}
	}

	return customv0alpha1.CustomPath{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: PathName(api, Version, route)},
		Spec:       customv0alpha1.CustomPathSpec{Api: api, Version: Version, Path: NamespacePathPrefix + path, Openapi: openapi},
	}
}

func TestBuildAPIsDelegatesToThePlugin(t *testing.T) {
	widgets := kindDef("stacks-1", "inventory", "Widget", "widgets")
	widgets.Spec.Admission = &customv0alpha1.CustomKindKindAdmission{
		Validation: []customv0alpha1.CustomKindAdmissionOperation{"CREATE", "UPDATE"},
		Mutation:   []customv0alpha1.CustomKindAdmissionOperation{"CREATE"},
	}
	summary := "Counts the widgets"
	route := routeDef("stacks-1", "inventory", "summary", "summary", "GET", "POST")
	route.Spec.Openapi["get"].(map[string]any)["summary"] = summary

	got, errs := BuildAPIs(Definitions{
		APIs:  []customv0alpha1.CustomAPI{pluginAPI("stacks-1", "inventory", "test-delegate-app")},
		Kinds: []customv0alpha1.CustomKind{widgets},
		Paths: []customv0alpha1.CustomPath{route, routeDef("stacks-1", "inventory", "count", "widgets/{name}/count", "GET")},
	})
	require.Empty(t, errs)
	require.Len(t, got, 1)
	assert.Equal(t, "test-delegate-app", got[0].Plugin)

	version := got[0].Manifest.Versions[0]
	require.Len(t, version.Kinds, 1)
	assert.Equal(t, &app.AdmissionCapabilities{
		Validation: &app.ValidationCapability{Operations: []app.AdmissionOperation{"CREATE", "UPDATE"}},
		Mutation:   &app.MutationCapability{Operations: []app.AdmissionOperation{"CREATE"}},
	}, version.Kinds[0].Admission)

	require.Contains(t, version.OpenAPI.Paths, "/namespaces/{namespace}/summary")
	props := version.OpenAPI.Paths["/namespaces/{namespace}/summary"]
	require.NotNil(t, props.Get)
	require.NotNil(t, props.Post)
	assert.Nil(t, props.Put)
	assert.Equal(t, "getSummary", props.Get.OperationId)
	assert.Equal(t, summary, props.Get.Summary)
	assert.Contains(t, version.OpenAPI.Paths, "/namespaces/{namespace}/widgets/{name}/count")

	require.NoError(t, got[0].Manifest.Validate())
}

func TestBuildAPIsServesARouteOnlyAPI(t *testing.T) {
	got, errs := BuildAPIs(Definitions{
		APIs:  []customv0alpha1.CustomAPI{pluginAPI("stacks-1", "tools", "test-delegate-app")},
		Paths: []customv0alpha1.CustomPath{routeDef("stacks-1", "tools", "ping", "ping", "GET")},
	})
	require.Empty(t, errs)
	require.Len(t, got, 1, "an API with routes and no kinds is served")
	assert.Empty(t, got[0].Manifest.Versions[0].Kinds)
}

func TestBuildAPIsWithoutAPluginServesNoHooksOrRoutes(t *testing.T) {
	hooked := kindDef("stacks-1", "inventory", "Gadget", "gadgets")
	hooked.Spec.Admission = &customv0alpha1.CustomKindKindAdmission{Validation: []customv0alpha1.CustomKindAdmissionOperation{"CREATE"}}

	got, errs := BuildAPIs(Definitions{
		APIs:  []customv0alpha1.CustomAPI{customAPI("stacks-1", "inventory", "")},
		Kinds: []customv0alpha1.CustomKind{kindDef("stacks-1", "inventory", "Widget", "widgets"), hooked},
		Paths: []customv0alpha1.CustomPath{routeDef("stacks-1", "inventory", "summary", "summary", "GET")},
	})
	require.Len(t, got, 1)
	assert.Empty(t, got[0].Plugin)
	assert.Equal(t, []string{"Widget"}, kindNames(got[0].Manifest), "a kind whose hooks can't be called isn't served")
	assert.Empty(t, got[0].Manifest.Versions[0].OpenAPI.Paths)
	require.Len(t, errs, 2)
	assert.ErrorContains(t, errs[0], "admission hooks need a custom API with a plugin")
	assert.ErrorIs(t, errs[1], ErrPathNeedsPlugin)
}

func TestBuildAPIsSkipsUnservableRoutes(t *testing.T) {
	routes := []customv0alpha1.CustomPath{
		routeDef("stacks-1", "inventory", "a-summary", "summary", "GET"),
		routeDef("stacks-1", "inventory", "b-summary", "summary", "POST"),
		routeDef("stacks-1", "inventory", "list", "widgets", "GET"),
		routeDef("stacks-1", "inventory", "none", "none"),
		routeDef("stacks-1", "inventory", "orphan", "x", "GET"),
	}
	routes[4].Spec.Api = "missing"
	// Sorted by name before they're checked, so the input order doesn't decide.
	for _, order := range [][]customv0alpha1.CustomPath{routes, {routes[4], routes[3], routes[2], routes[1], routes[0]}} {
		got, errs := BuildAPIs(Definitions{
			APIs:  []customv0alpha1.CustomAPI{pluginAPI("stacks-1", "inventory", "test-delegate-app")},
			Kinds: []customv0alpha1.CustomKind{kindDef("stacks-1", "inventory", "Widget", "widgets")},
			Paths: order,
		})
		require.Len(t, got, 1)
		paths := got[0].Manifest.Versions[0].OpenAPI.Paths
		require.Len(t, paths, 1)
		assert.NotNil(t, paths["/namespaces/{namespace}/summary"].Get, "the first route by name keeps the path")
		require.Len(t, errs, 4)
	}
}
