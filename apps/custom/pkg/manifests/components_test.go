package manifests

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	customv0alpha1 "github.com/grafana/grafana/apps/custom/pkg/apis/custom/v0alpha1"
)

func TestBuildAPIsOpenAPIComponents(t *testing.T) {
	components := customv0alpha1.CustomComponents{
		ObjectMeta: metav1.ObjectMeta{Namespace: "stacks-1", Name: "inventory.v0alpha1"},
		Spec: customv0alpha1.CustomComponentsSpec{
			Api: "inventory", Version: Version,
			Schemas: map[string]any{"Summary": map[string]any{"type": "object", "properties": map[string]any{"count": map[string]any{"type": "integer"}}}},
			Responses: map[string]any{"SummaryResponse": map[string]any{"description": "Summary", "content": map[string]any{"application/json": map[string]any{
				"schema":   map[string]any{"$ref": "#/components/schemas/Summary"},
				"examples": map[string]any{"sample": map[string]any{"$ref": "#/components/examples/SummaryExample"}},
			}}}},
			Examples: map[string]any{"SummaryExample": map[string]any{"value": map[string]any{"count": int64(3)}}},
		},
	}
	path := routeDef("stacks-1", "inventory", "summary", "summary", "GET", "POST")
	path.Spec.Openapi["summary"] = "Summary operations"
	path.Spec.Openapi["parameters"] = []any{map[string]any{"name": "limit", "in": "query", "schema": map[string]any{"type": "integer"}}}
	path.Spec.Openapi["get"].(map[string]any)["responses"] = map[string]any{"200": map[string]any{"$ref": "#/components/responses/SummaryResponse"}}
	path.Spec.Openapi["post"].(map[string]any)["requestBody"] = map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/Summary"}}}}
	original, err := json.Marshal(path.Spec.Openapi)
	require.NoError(t, err)
	defs := Definitions{
		APIs:       []customv0alpha1.CustomAPI{pluginAPI("stacks-1", "inventory", "test-app"), pluginAPI("stacks-2", "inventory", "test-app")},
		Paths:      []customv0alpha1.CustomPath{path, routeDef("stacks-2", "inventory", "summary", "summary", "GET")},
		Components: []customv0alpha1.CustomComponents{components},
	}
	got, errs := BuildAPIs(defs)
	require.Empty(t, errs)
	require.Len(t, got, 2)
	doc := got[0].Manifest.Versions[0].OpenAPI
	actual, err := json.Marshal(doc.Paths[path.Spec.Path])
	require.NoError(t, err)
	require.JSONEq(t, string(original), string(actual), "all Path Item fields survive assembly")
	require.Contains(t, doc.Components.Schemas, "Summary")
	require.Equal(t, "#/components/schemas/Summary", doc.Components.Responses["SummaryResponse"].Content["application/json"].Schema.Ref.String())
	require.Contains(t, doc.Components.Examples, "SummaryExample")
	require.True(t, got[1].Manifest.Versions[0].OpenAPI.Components.IsZero(), "components stay in their API namespace")
	// Editing a built manifest must not mutate the stored definitions.
	props := doc.Paths[path.Spec.Path]
	props.Get.OperationId = "changed"
	actual, err = json.Marshal(path.Spec.Openapi)
	require.NoError(t, err)
	require.JSONEq(t, string(original), string(actual))

	for _, change := range []func(*customv0alpha1.CustomComponents){
		func(d *customv0alpha1.CustomComponents) { d.Spec.Api = "missing" },
		func(d *customv0alpha1.CustomComponents) { d.Spec.Version = "v2" },
		func(d *customv0alpha1.CustomComponents) { d.Spec.Schemas = map[string]any{"invalid": false} },
	} {
		invalid := components.Copy().(*customv0alpha1.CustomComponents)
		change(invalid)
		defs.Components = []customv0alpha1.CustomComponents{*invalid}
		got, errs = BuildAPIs(defs)
		require.Len(t, errs, 1)
		require.True(t, got[0].Manifest.Versions[0].OpenAPI.Components.IsZero())
	}
}
