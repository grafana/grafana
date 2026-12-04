package manifests

import (
	"encoding/json"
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

// operations is a Path Item with an operation for each method.
func operations(route string, methods ...string) map[string]any {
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
func routesDef(namespace, api string, paths map[string]any) customv0alpha1.CustomRoutes {
	full := make(map[string]any, len(paths))
	for path, item := range paths {
		full[NamespacePathPrefix+path] = item
	}
	return customv0alpha1.CustomRoutes{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: RoutesName(api, Version)},
		Spec:       customv0alpha1.CustomRoutesSpec{Api: api, Version: Version, Paths: full},
	}
}

func TestBuildAPIsDelegatesToThePlugin(t *testing.T) {
	widgets := kindDef("stacks-1", "inventory", "Widget", "widgets")
	widgets.Spec.Admission = &customv0alpha1.CustomKindKindAdmission{
		Validation: []customv0alpha1.CustomKindAdmissionOperation{"CREATE", "UPDATE"},
		Mutation:   []customv0alpha1.CustomKindAdmissionOperation{"CREATE"},
	}
	summary := operations("summary", "GET", "POST")
	summary["get"].(map[string]any)["summary"] = "Counts the widgets"

	got, errs := BuildAPIs(Definitions{
		APIs:  []customv0alpha1.CustomAPI{pluginAPI("stacks-1", "inventory", "test-delegate-app")},
		Kinds: []customv0alpha1.CustomKind{widgets},
		Routes: []customv0alpha1.CustomRoutes{routesDef("stacks-1", "inventory", map[string]any{
			"summary":              summary,
			"widgets/{name}/count": operations("count", "GET"),
		})},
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
	assert.Equal(t, "Counts the widgets", props.Get.Summary)
	assert.Contains(t, version.OpenAPI.Paths, "/namespaces/{namespace}/widgets/{name}/count")

	require.NoError(t, got[0].Manifest.Validate())
}

func TestBuildAPIsServesARouteOnlyAPI(t *testing.T) {
	got, errs := BuildAPIs(Definitions{
		APIs:   []customv0alpha1.CustomAPI{pluginAPI("stacks-1", "tools", "test-delegate-app")},
		Routes: []customv0alpha1.CustomRoutes{routesDef("stacks-1", "tools", map[string]any{"ping": operations("ping", "GET")})},
	})
	require.Empty(t, errs)
	require.Len(t, got, 1, "an API with routes and no kinds is served")
	assert.Empty(t, got[0].Manifest.Versions[0].Kinds)
}

func TestBuildAPIsWithoutAPluginServesNoHooksOrRoutes(t *testing.T) {
	hooked := kindDef("stacks-1", "inventory", "Gadget", "gadgets")
	hooked.Spec.Admission = &customv0alpha1.CustomKindKindAdmission{Validation: []customv0alpha1.CustomKindAdmissionOperation{"CREATE"}}

	got, errs := BuildAPIs(Definitions{
		APIs:   []customv0alpha1.CustomAPI{customAPI("stacks-1", "inventory", "")},
		Kinds:  []customv0alpha1.CustomKind{kindDef("stacks-1", "inventory", "Widget", "widgets"), hooked},
		Routes: []customv0alpha1.CustomRoutes{routesDef("stacks-1", "inventory", map[string]any{"summary": operations("summary", "GET")})},
	})
	require.Len(t, got, 1)
	assert.Empty(t, got[0].Plugin)
	assert.Equal(t, []string{"Widget"}, kindNames(got[0].Manifest), "a kind whose hooks can't be called isn't served")
	assert.Empty(t, got[0].Manifest.Versions[0].OpenAPI.Paths)
	require.Len(t, errs, 2)
	assert.ErrorContains(t, errs[0], "admission hooks need a custom API with a plugin")
	assert.ErrorIs(t, errs[1], ErrRoutesNeedPlugin)
}

// A path that can't be served is left out, and the API's other paths are
// still served.
func TestBuildAPIsSkipsUnservablePaths(t *testing.T) {
	routes := routesDef("stacks-1", "inventory", map[string]any{
		"summary": operations("summary", "GET"),
		"widgets": operations("list", "GET"),
		"none":    operations("none"),
	})
	routes.Spec.Paths["/outside"] = operations("outside", "GET")
	orphan := routesDef("stacks-1", "missing", map[string]any{"x": operations("x", "GET")})
	misnamed := routesDef("stacks-1", "inventory", map[string]any{"other": operations("other", "GET")})
	misnamed.Name = "inventory.other"

	got, errs := BuildAPIs(Definitions{
		APIs:   []customv0alpha1.CustomAPI{pluginAPI("stacks-1", "inventory", "test-delegate-app")},
		Kinds:  []customv0alpha1.CustomKind{kindDef("stacks-1", "inventory", "Widget", "widgets")},
		Routes: []customv0alpha1.CustomRoutes{routes, orphan, misnamed},
	})
	require.Len(t, got, 1)
	paths := got[0].Manifest.Versions[0].OpenAPI.Paths
	require.Len(t, paths, 1)
	assert.NotNil(t, paths["/namespaces/{namespace}/summary"].Get)

	msgs := make([]string, 0, len(errs))
	for _, err := range errs {
		msgs = append(msgs, err.Error())
	}
	require.Len(t, errs, 5, msgs)
	joined := strings.Join(msgs, "\n")
	assert.Contains(t, joined, `custom API "missing" not found`)
	assert.Contains(t, joined, `name must be "inventory.v0alpha1"`)
	assert.Contains(t, joined, `spec.paths["/namespaces/{namespace}/none"]: needs at least one method`)
	assert.Contains(t, joined, `spec.paths["/namespaces/{namespace}/widgets"]`)
	assert.Contains(t, joined, `spec.paths["/outside"]: the path must start with /namespaces/{namespace}/`)
}

func TestBuildAPIsOpenAPIComponents(t *testing.T) {
	item := operations("summary", "GET", "POST")
	item["summary"] = "Summary operations"
	item["parameters"] = []any{map[string]any{"name": "limit", "in": "query", "schema": map[string]any{"type": "integer"}}}
	item["get"].(map[string]any)["responses"] = map[string]any{"200": map[string]any{"$ref": "#/components/responses/SummaryResponse"}}
	item["post"].(map[string]any)["requestBody"] = map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/Summary"}}}}
	routes := routesDef("stacks-1", "inventory", map[string]any{"summary": item})
	routes.Spec.Components = &customv0alpha1.CustomRoutesRouteComponents{
		Schemas: map[string]any{"Summary": map[string]any{"type": "object", "properties": map[string]any{"count": map[string]any{"type": "integer"}}}},
		Responses: map[string]any{"SummaryResponse": map[string]any{"description": "Summary", "content": map[string]any{"application/json": map[string]any{
			"schema":   map[string]any{"$ref": "#/components/schemas/Summary"},
			"examples": map[string]any{"sample": map[string]any{"$ref": "#/components/examples/SummaryExample"}},
		}}}},
		Examples: map[string]any{"SummaryExample": map[string]any{"value": map[string]any{"count": int64(3)}}},
	}
	path := NamespacePathPrefix + "summary"
	original, err := json.Marshal(item)
	require.NoError(t, err)
	defs := Definitions{
		APIs:   []customv0alpha1.CustomAPI{pluginAPI("stacks-1", "inventory", "test-app"), pluginAPI("stacks-2", "inventory", "test-app")},
		Routes: []customv0alpha1.CustomRoutes{routes, routesDef("stacks-2", "inventory", map[string]any{"summary": operations("summary", "GET")})},
	}
	got, errs := BuildAPIs(defs)
	require.Empty(t, errs)
	require.Len(t, got, 2)
	doc := got[0].Manifest.Versions[0].OpenAPI
	actual, err := json.Marshal(doc.Paths[path])
	require.NoError(t, err)
	require.JSONEq(t, string(original), string(actual), "all Path Item fields survive assembly")
	require.Contains(t, doc.Components.Schemas, "Summary")
	require.Equal(t, "#/components/schemas/Summary", doc.Components.Responses["SummaryResponse"].Content["application/json"].Schema.Ref.String())
	require.Contains(t, doc.Components.Examples, "SummaryExample")
	require.True(t, got[1].Manifest.Versions[0].OpenAPI.Components.IsZero(), "components stay in their API namespace")
	// Editing a built manifest must not mutate the stored definitions.
	doc.Paths[path].Get.OperationId = "changed"
	actual, err = json.Marshal(item)
	require.NoError(t, err)
	require.JSONEq(t, string(original), string(actual))

	// Invalid components are left out, and the paths are still served.
	routes.Spec.Components.Schemas = map[string]any{"invalid": false}
	defs.Routes[0] = routes
	got, errs = BuildAPIs(defs)
	require.Len(t, errs, 1)
	require.ErrorContains(t, errs[0], "spec.components: schemas.invalid must be an object")
	require.Contains(t, got[0].Manifest.Versions[0].OpenAPI.Paths, path)
	require.True(t, got[0].Manifest.Versions[0].OpenAPI.Components.IsZero())
}
