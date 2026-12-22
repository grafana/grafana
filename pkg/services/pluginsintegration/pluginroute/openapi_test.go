package pluginroute

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/kube-openapi/pkg/spec3"
	openapiutil "k8s.io/kube-openapi/pkg/util"
	"k8s.io/kube-openapi/pkg/validation/spec"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/services/apiserver/kindstore"
)

// The definition map, the validator lookup in UpdateAPIGroupInfo, and the
// SDK document must agree on kindstore.OpenAPIName.
func TestManifestKindOpenAPINames(t *testing.T) {
	manifest := testManifest(t)
	b := &manifestBuilder{
		group:    manifest.Group,
		manifest: manifest,
	}
	defs := b.GetOpenAPIDefinitions()(func(path string) spec.Ref {
		return spec.MustCreateRef("#/definitions/" + path)
	})

	gvk := schema.GroupVersionKind{Group: manifest.Group, Version: "v1alpha1", Kind: "TestKind"}
	name := kindstore.OpenAPIName(gvk)
	require.Equal(t, "example.ext.grafana.app.v1alpha1.TestKind", name)

	def, ok := defs[name]
	require.True(t, ok, "definition map must contain the kind's OpenAPI name, got keys: %v", keys(defs))
	require.Contains(t, def.Schema.Properties, "spec")
	require.Contains(t, def.Schema.Properties, "status")

	_, ok = defs[name+"List"]
	require.True(t, ok, "expected a list definition for the kind")
}

// A client matches a schema to its kind by the group-version-kind extension, which
// the kind's own schema has to carry once it replaces the generic model.
func TestPostProcessManifestKindGroupVersionKind(t *testing.T) {
	manifest := testManifest(t)
	b := &manifestBuilder{group: manifest.Group, manifest: manifest}
	oas, err := b.buildOpenAPI("v1alpha1", nil)
	require.NoError(t, err)

	name := "example.ext.grafana.app.v1alpha1.TestKind"
	for schemaName, kind := range map[string]string{name: "TestKind", name + "List": "TestKindList"} {
		s, ok := oas.Components.Schemas[schemaName]
		require.True(t, ok, "expected schema %s", schemaName)
		require.Equal(t, []any{map[string]any{
			"group":   manifest.Group,
			"version": "v1alpha1",
			"kind":    kind,
		}}, s.Extensions["x-kubernetes-group-version-kind"], schemaName)
	}
	// Only the kind and its list are models of a kind; its spec and status aren't.
	require.NotContains(t, oas.Components.Schemas[name+"Spec"].Extensions, "x-kubernetes-group-version-kind")
}

func TestPostProcessManifestKindRequestBodies(t *testing.T) {
	manifest := testManifest(t)
	group := manifest.Group
	version := "v1alpha1"

	b := &manifestBuilder{
		group:    manifest.Group,
		manifest: manifest,
	}

	root := "/apis/" + group + "/" + version + "/"
	base := root + "namespaces/{namespace}/testkinds"
	oas, err := b.buildOpenAPI("v1alpha1", nil)
	require.NoError(t, err)

	kindName := "example.ext.grafana.app.v1alpha1.TestKind"
	expected := "#/components/schemas/" + kindName
	for _, mt := range oas.Paths.Paths[base].Post.RequestBody.Content {
		require.Equal(t, expected, mt.Schema.Ref.String())
	}
	item := oas.Paths.Paths[base+"/{name}"]
	for _, mt := range item.Put.RequestBody.Content {
		require.Equal(t, expected, mt.Schema.Ref.String())
	}
	for _, op := range []*spec3.Operation{item.Get, item.Put, item.Patch} {
		for _, mt := range op.Responses.StatusCodeResponses[200].Content {
			require.Equal(t, expected, mt.Schema.Ref.String())
		}
	}
	// PATCH request bodies are patch documents and must be left alone
	for _, mt := range item.Patch.RequestBody.Content {
		require.Equal(t, "#/components/schemas/io.k8s.apimachinery.pkg.apis.meta.v1.Patch", mt.Schema.Ref.String())
	}

	// No route sample references the manifest definitions, so post-processing
	// must inject the components its refs point at -- otherwise every ref
	// above dangles and clients see empty models.
	kindSchema, ok := oas.Components.Schemas[kindName]
	require.True(t, ok, "expected the kind component to be injected, got: %v", keys(oas.Components.Schemas))
	require.Contains(t, kindSchema.Properties, "spec")
	_, ok = oas.Components.Schemas[kindName+"Spec"]
	require.True(t, ok, "expected the kind's nested definitions to be injected")

	// The list component must be injected and the list response repointed at it
	listSchema, ok := oas.Components.Schemas[kindName+"List"]
	require.True(t, ok, "expected the TestKindList component to be injected")
	require.Equal(t, expected, listSchema.Properties["items"].Items.Schema.Ref.String())
	for _, mt := range oas.Paths.Paths[base].Get.Responses.StatusCodeResponses[200].Content {
		require.Equal(t, expected+"List", mt.Schema.Ref.String())
	}

	// Each version's spec is self-contained: other versions must not leak in
	for name := range oas.Components.Schemas {
		require.NotContains(t, name, group+".v0alpha1.", "other versions must not be injected into this version's spec")
	}
}

func TestPostProcessManifestKindPostExample(t *testing.T) {
	manifest := testManifest(t)
	version := "v1alpha1"
	b := &manifestBuilder{group: manifest.Group, manifest: manifest}

	root := "/apis/" + manifest.Group + "/" + version + "/"
	base := root + "namespaces/{namespace}/testkinds"
	oas, err := b.buildOpenAPI("v1alpha1", nil)
	require.NoError(t, err)

	example := oas.Paths.Paths[base].Post.RequestBody.Content["application/json"].Example.(map[string]any)
	require.Equal(t, manifest.Group+"/"+version, example["apiVersion"])
	require.Equal(t, "TestKind", example["kind"])

	// A namespaced kind that does not set folderScoped is folder-scoped, and
	// storage requires the folder, so the example must carry the annotation.
	require.Equal(t, "{folder-name}", example["metadata"].(map[string]any)["annotations"].(map[string]any)[utils.AnnoKeyFolder])

	// The spec property is a $ref, and Foo/Bar/Baz are refs nested inside it:
	// every level must be resolved so the example is a usable request body.
	// Each placeholder is named after the field it stands in for, so the example
	// reads as a description of the body rather than as a wall of "example".
	require.Equal(t, map[string]any{
		"testField": "testField",
		"foo": map[string]any{
			"foo": "foo",
			"bar": map[string]any{
				"value": "value",
				"baz":   map[string]any{"value": 0},
			},
		},
	}, example["spec"])
}

func TestSpecVersion(t *testing.T) {
	b := &manifestBuilder{group: "example.ext.grafana.app", pluginID: "example-app"}

	// The builder framework stamps Info.Title with "<group>/<version>"
	oas := &spec3.OpenAPI{Info: &spec.Info{InfoProps: spec.InfoProps{Title: "example.ext.grafana.app/v1alpha1"}}}
	require.Equal(t, "v1alpha1", b.specVersion(oas))

	// Falls back to the settings version when the title is missing or foreign
	require.Equal(t, apppluginV0.VERSION, b.specVersion(&spec3.OpenAPI{}))
	other := &spec3.OpenAPI{Info: &spec.Info{InfoProps: spec.InfoProps{Title: "other-group/v1"}}}
	require.Equal(t, apppluginV0.VERSION, b.specVersion(other))
}

func keys[T any](m map[string]T) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestDropUnstructuredModels(t *testing.T) {
	unstructuredModels := []string{
		openapiutil.GetCanonicalTypeName(unstructured.Unstructured{}),
		openapiutil.GetCanonicalTypeName(unstructured.UnstructuredList{}),
	}

	t.Run("dropped once every kind has its own schema", func(t *testing.T) {
		manifest := testManifest(t)
		b := &manifestBuilder{group: manifest.Group, manifest: manifest}

		oas, err := b.buildOpenAPI("v1alpha1", nil)
		require.NoError(t, err)

		for _, name := range unstructuredModels {
			require.NotContains(t, oas.Components.Schemas, name)
		}
	})

	t.Run("dropped for a kind that declares no schema", func(t *testing.T) {
		manifest := testManifest(t)
		manifest.Versions[1].Kinds = append(manifest.Versions[1].Kinds, app.ManifestVersionKind{
			Kind: "Schemaless", Plural: "schemaless", Resource: "schemaless", Scope: "Namespaced",
		})
		b := &manifestBuilder{group: manifest.Group, manifest: manifest}

		oas, err := b.buildOpenAPI("v1alpha1", nil)
		require.NoError(t, err)

		for _, name := range unstructuredModels {
			require.NotContains(t, oas.Components.Schemas, name)
		}
		require.Contains(t, oas.Components.Schemas, manifest.Group+".v1alpha1.Schemaless",
			"the SDK models a schemaless kind under its own name")
		require.Contains(t, oas.Components.Schemas, manifest.Group+".v1alpha1.SchemalessList")
	})

	// Route generation still needs the generic model before post-processing.
	t.Run("still declared for route generation", func(t *testing.T) {
		manifest := testManifest(t)
		b := &manifestBuilder{group: manifest.Group, manifest: manifest}

		defs := b.GetOpenAPIDefinitions()(func(path string) spec.Ref {
			return spec.MustCreateRef("#/definitions/" + path)
		})
		def, ok := defs[openapiutil.GetCanonicalTypeName(unstructured.Unstructured{})]
		require.True(t, ok)
		require.Contains(t, def.Schema.Extensions, "x-kubernetes-group-version-kind")
	})
}

func TestAddRouteComponents(t *testing.T) {
	const existing = "example.ext.grafana.app.v1alpha1.TestKindSpec"
	manifest := testManifest(t)
	manifest.Versions[1].OpenAPI = app.ManifestVersionOpenAPI{
		Paths: map[string]spec3.PathProps{"/x": {Get: testOperation("getX")}},
		Components: app.ManifestVersionOpenAPIComponents{
			Schemas:   map[string]spec.Schema{"Result": *spec.StringProperty(), existing: *spec.BoolProperty()},
			Responses: map[string]*spec3.Response{"NotFound": {ResponseProps: spec3.ResponseProps{Description: "missing"}}},
			Examples:  map[string]*spec3.Example{"Sample": {ExampleProps: spec3.ExampleProps{Value: "x"}}},
		},
	}
	b := &manifestBuilder{group: manifest.Group, manifest: manifest}

	oas, err := b.buildOpenAPI("v1alpha1", nil)
	require.NoError(t, err)
	require.Equal(t, spec.StringProperty(), oas.Components.Schemas["Result"])
	require.Equal(t, spec.BoolProperty(), oas.Components.Schemas[existing], "the manifest replaces a schema already in the spec")
	require.Equal(t, "missing", oas.Components.Responses["NotFound"].Description, "the manifest supplies a response")
	require.Equal(t, "x", oas.Components.Examples["Sample"].Value, "the manifest supplies an example")
}

// A cluster-scoped kind is served at the version root, not under a namespace,
// so its paths are found there to be given the kind's schemas.
func TestPostProcessClusterScopedKind(t *testing.T) {
	manifest := &app.ManifestData{
		Group: "example.ext.grafana.app",
		Versions: []app.ManifestVersion{{
			Name: "v1", Served: true,
			Kinds: []app.ManifestVersionKind{{
				Kind: "Node", Plural: "Nodes", Resource: "nodes", Scope: kindstore.ClusterScope,
				Schema: testVersionSchema(t, `{"Node":{"type":"object","properties":{"spec":{"type":"object"}}}}`),
			}},
		}},
	}
	b := &manifestBuilder{group: manifest.Group, manifest: manifest}
	root := "/apis/example.ext.grafana.app/v1/"
	oas, err := b.buildOpenAPI("v1", nil)
	require.NoError(t, err)
	kind := "example.ext.grafana.app.v1.Node"
	ref := func(path string) string {
		return oas.Paths.Paths[path].Get.Responses.StatusCodeResponses[200].Content["application/json"].Schema.Ref.String()
	}
	require.Equal(t, "#/components/schemas/"+kind+"List", ref(root+"nodes"))
	require.Equal(t, "#/components/schemas/"+kind, ref(root+"nodes/{name}"))
}

func TestOpenAPISkipsMissingOperationIDs(t *testing.T) {
	manifest := offlineManifest(t)
	paths := manifest.Versions[0].OpenAPI.Paths
	paths["/empty"] = spec3.PathProps{Get: &spec3.Operation{}}
	paths["/mixed"] = spec3.PathProps{Get: testOperation("readMixed"), Post: testOperation("")}
	doc, err := BuildOpenAPI("example-app", manifest, "", OpenAPIOptions{})
	require.NoError(t, err)
	root := "/apis/" + manifest.Group + "/v1alpha1"
	require.NotContains(t, doc.Paths.Paths, root+"/empty")
	mixed := doc.Paths.Paths[root+"/mixed"]
	require.NotNil(t, mixed)
	require.Equal(t, "readMixed", mixed.Get.OperationId)
	require.Nil(t, mixed.Post)
	require.NotNil(t, paths["/mixed"].Post)
}
