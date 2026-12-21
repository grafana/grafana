package kindstore

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/kube-openapi/pkg/validation/spec"

	"github.com/grafana/grafana-app-sdk/app"
)

// structuralFor builds the structural schema for a kind declared inline, the way
// New does from a manifest.
func structuralFor(t *testing.T, schemas string) (*Store, error) {
	t.Helper()

	manifest := testManifest(t)
	manifest.Versions = []app.ManifestVersion{{
		Name:   "v1alpha1",
		Served: true,
		Kinds: []app.ManifestVersionKind{{
			Kind:   "TestKind",
			Plural: "TestKinds", Resource: "testkinds",
			Scope:  "Namespaced",
			Schema: testVersionSchema(t, schemas),
		}},
	}}
	defs := LoadOpenAPIDefinitions(func(name string) spec.Ref {
		return spec.MustCreateRef(name)
	}, manifest.Group, manifest)

	gvk := schema.GroupVersionKind{Group: manifest.Group, Version: "v1alpha1", Kind: "TestKind"}
	def, ok := defs[OpenAPIName(gvk)]
	require.True(t, ok)

	structural, err := newStructuralSchema(def.Schema, defs)
	s := testStore(false, false)
	s.structural = structural
	return s, err
}

// A manifest kind is pruned and defaulted the way apiextensions prunes and
// defaults a custom resource, so the object this path stores is the object a CRD
// would have stored.
func TestPruneAndDefault(t *testing.T) {
	s, err := structuralFor(t, `{
		"TestKind":{"type":"object","properties":{"spec":{"$ref":"#/components/schemas/spec"}},"required":["spec"]},
		"spec":{"type":"object","properties":{
			"declared":{"type":"string"},
			"tier":{"type":"string","default":"standard"},
			"nested":{"type":"object","properties":{"kept":{"type":"string"}}}
		}}
	}`)
	require.NoError(t, err)
	require.NotNil(t, s.structural)

	obj := &unstructured.Unstructured{Object: map[string]any{
		"spec": map[string]any{
			"declared": "yes",
			"unknown":  "dropped",
			"nested":   map[string]any{"kept": "yes", "alsoUnknown": "dropped"},
		},
	}}
	obj.SetName("thing")
	obj.SetLabels(map[string]string{"a": "b"})

	s.PrepareForCreate(t.Context(), obj)

	require.Equal(t, map[string]any{
		"declared": "yes",
		"tier":     "standard",
		"nested":   map[string]any{"kept": "yes"},
	}, obj.Object["spec"])

	// The schema describes none of these, and pruning at a resource root leaves
	// them alone rather than deleting the object's identity.
	require.Equal(t, "thing", obj.GetName())
	require.Equal(t, map[string]string{"a": "b"}, obj.GetLabels())
	require.Equal(t, s.gvk, obj.GroupVersionKind())
}

// additionalProperties keeps what it allows, pruned or not -- the same rule
// apiextensions applies, quirk included.
func TestPruneKeepsAdditionalProperties(t *testing.T) {
	s, err := structuralFor(t, `{
		"TestKind":{"type":"object","properties":{"spec":{"$ref":"#/components/schemas/spec"}},"required":["spec"]},
		"spec":{"type":"object","additionalProperties":false,"properties":{"declared":{"type":"string"}}}
	}`)
	require.NoError(t, err)

	obj := &unstructured.Unstructured{Object: map[string]any{
		"spec": map[string]any{"declared": "yes", "unknown": "kept"},
	}}
	s.PrepareForCreate(t.Context(), obj)

	// Kept here, and then rejected by validation, which is what the same schema
	// does in a CRD.
	require.Equal(t, map[string]any{"declared": "yes", "unknown": "kept"}, obj.Object["spec"])
}

// A schema apiextensions would refuse costs the kind pruning and defaulting, not
// the kind itself.
func TestStructuralSchemaRejectsUnstructural(t *testing.T) {
	s, err := structuralFor(t, `{
		"TestKind":{"type":"object","properties":{"spec":{"$ref":"#/components/schemas/spec"}},"required":["spec"]},
		"spec":{"type":"object","properties":{"declared":{}}}
	}`)
	require.Error(t, err, "a property with no type is not structural")
	require.Nil(t, s.structural)

	// Still serves: prune and default are a no-op without one.
	obj := &unstructured.Unstructured{Object: map[string]any{
		"spec": map[string]any{"declared": "yes", "unknown": "kept"},
	}}
	s.PrepareForCreate(t.Context(), obj)
	require.Equal(t, map[string]any{"declared": "yes", "unknown": "kept"}, obj.Object["spec"])
}

// The shape app-sdk codegen gives a manifest's secure values: a map whose value
// is a ref wrapped in allOf so it can carry a description.
const secureValuesSchema = `{
	"TestKind":{"type":"object","properties":{
		"spec":{"$ref":"#/components/schemas/spec"},
		"secure":{"type":"object","additionalProperties":{
			"description":"Provider API key, keyed by the provider name",
			"allOf":[{"$ref":"#/components/schemas/com.github.grafana.grafana-app-sdk.resource.InlineSecureValue"}]
		}}
	},"required":["spec"]},
	"com.github.grafana.grafana-app-sdk.resource.InlineSecureValue":{
		"type":"object",
		"oneOf":[{"required":["create"]},{"required":["name"]},{"required":["remove"]}],
		"not":{"required":["description"],"not":{"required":["create"]}},
		"properties":{
			"create":{"description":"Plaintext value.","type":"string","minLength":1},
			"description":{"description":"Description of a new secret.","type":"string"},
			"name":{"description":"Reference to an existing value.","type":"string","minLength":1},
			"remove":{"description":"Remove this entry.","type":"boolean"}
		}
	},
	"spec":{"type":"object","properties":{"declared":{"type":"string"}}}
}`

// A ref wrapped in allOf, the way codegen attaches a description to a secure
// value, is still a structural schema once its type is lifted out of the
// junction, so secure values are pruned like the rest of the kind.
func TestStructuralSchemaLiftsAllOfRef(t *testing.T) {
	s, err := structuralFor(t, secureValuesSchema)
	require.NoError(t, err)
	require.NotNil(t, s.structural)

	obj := &unstructured.Unstructured{Object: map[string]any{
		"spec": map[string]any{"declared": "yes"},
		"secure": map[string]any{
			"openai": map[string]any{"name": "existing", "unknown": "dropped"},
		},
	}}
	s.PrepareForCreate(t.Context(), obj)
	require.Equal(t, map[string]any{"openai": map[string]any{"name": "existing"}}, obj.Object["secure"])
}

// A default beside a ref is applied once the referenced type is lifted out.
func TestStructuralSchemaDefaultsBesideRef(t *testing.T) {
	s, err := structuralFor(t, `{
		"TestKind":{"type":"object","properties":{"spec":{"$ref":"#/components/schemas/spec"}},"required":["spec"]},
		"Tier":{"type":"string","enum":["standard","premium"]},
		"spec":{"type":"object","properties":{
			"tier":{"allOf":[{"$ref":"#/components/schemas/Tier"}],"default":"standard"}
		}}
	}`)
	require.NoError(t, err)

	obj := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{}}}
	s.PrepareForCreate(t.Context(), obj)
	require.Equal(t, map[string]any{"tier": "standard"}, obj.Object["spec"])
}

// Lifting happens on the structural schema alone; the definitions the validator
// is built from keep their allOf.
func TestStructuralSchemaLeavesDefinitions(t *testing.T) {
	manifest := testManifest(t)
	manifest.Versions = []app.ManifestVersion{{
		Name: "v1alpha1", Served: true,
		Kinds: []app.ManifestVersionKind{{
			Kind: "TestKind", Plural: "TestKinds", Resource: "testkinds", Scope: "Namespaced",
			Schema: testVersionSchema(t, secureValuesSchema),
		}},
	}}
	defs := LoadOpenAPIDefinitions(func(name string) spec.Ref { return spec.MustCreateRef(name) }, manifest.Group, manifest)
	def := defs[OpenAPIName(schema.GroupVersionKind{Group: manifest.Group, Version: "v1alpha1", Kind: "TestKind"})]
	before, err := json.Marshal(defs)
	require.NoError(t, err)

	_, err = newStructuralSchema(def.Schema, defs)
	require.NoError(t, err)

	after, err := json.Marshal(defs)
	require.NoError(t, err)
	require.JSONEq(t, string(before), string(after))
}

// Open objects keep their values whole. Maps with a value schema still prune
// each value against that schema.
func TestPruneKeepsOpenObjects(t *testing.T) {
	for name, open := range map[string]string{
		"true":                    `true`,
		"empty object":            `{"type":"object"}`,
		"empty":                   `{}`,
		"vendor metadata":         `{"type":"object","x-catalog-ref":{"kind":"Team"}}`,
		"untyped vendor metadata": `{"x-catalog-type":"relationship"}`,
	} {
		t.Run(name, func(t *testing.T) {
			s, err := structuralFor(t, `{
				"TestKind":{"type":"object","properties":{"spec":{"$ref":"#/components/schemas/spec"}},"required":["spec"]},
				"spec":{"type":"object","properties":{
					"config":{"type":"object","additionalProperties":`+open+`},
					"typed":{"type":"object","x-kubernetes-preserve-unknown-fields":true,
						"additionalProperties":{"type":"object","properties":{"kept":{"type":"string"}}}}
				}}
			}`)
			require.NoError(t, err)

			config := map[string]any{"a": map[string]any{"b": "c", "d": []any{map[string]any{"e": "value"}}}}
			obj := &unstructured.Unstructured{Object: map[string]any{
				"spec": map[string]any{
					"config": runtime.DeepCopyJSON(config),
					"typed":  map[string]any{"a": map[string]any{"kept": "yes", "unknown": "dropped"}},
				},
			}}
			s.PrepareForCreate(t.Context(), obj)
			require.Equal(t, map[string]any{
				"config": config,
				"typed":  map[string]any{"a": map[string]any{"kept": "yes"}},
			}, obj.Object["spec"])
		})
	}
}

func TestOpenObjectsArePublishedAsPreserveUnknownFields(t *testing.T) {
	manifest := testManifest(t)
	manifest.Versions = []app.ManifestVersion{{
		Name:   "v1alpha1",
		Served: true,
		Kinds: []app.ManifestVersionKind{{
			Kind: "TestKind", Plural: "TestKinds", Resource: "testkinds", Scope: "Namespaced",
			Schema: testVersionSchema(t, `{
				"TestKind":{"type":"object","properties":{"spec":{"$ref":"#/components/schemas/spec"}},"required":["spec"]},
				"spec":{"type":"object","properties":{
					"config":{"type":"object","additionalProperties":true},
					"typed":{"type":"object","additionalProperties":{"type":"string"}}
				}}
			}`),
		}},
	}}
	defs := LoadOpenAPIDefinitions(func(name string) spec.Ref { return spec.MustCreateRef(name) }, manifest.Group, manifest)
	gvk := schema.GroupVersionKind{Group: manifest.Group, Version: "v1alpha1", Kind: "TestKind"}
	var found bool
	for name, def := range defs {
		if name == OpenAPIName(gvk) {
			continue
		}
		if config, ok := def.Schema.Properties["config"]; ok {
			found = true
			require.NotNil(t, config.AdditionalProperties)
			require.True(t, config.AdditionalProperties.Allows)
			require.Equal(t, true, config.Extensions[preserveUnknownFields])
			typed := def.Schema.Properties["typed"]
			require.NotNil(t, typed.AdditionalProperties)
			require.Nil(t, typed.Extensions[preserveUnknownFields])
		}
	}
	require.True(t, found, "spec schema not found in %v", defs)
}

func TestStructuralMergeExtensions(t *testing.T) {
	s, err := structuralFor(t, `{
  "TestKind":{"type":"object","properties":{"spec":{"$ref":"#/components/schemas/spec"}}},
  "spec":{"type":"object","properties":{
   "ports":{"$ref":"#/components/schemas/ports"},
   "tags":{"type":"array","x-kubernetes-list-type":"set","items":{"type":"string"}},
   "settings":{"type":"object","x-kubernetes-map-type":"atomic","additionalProperties":{"type":"string"}}
  }},
  "ports":{"type":"array","x-kubernetes-list-type":"map","x-kubernetes-list-map-keys":["name"],"items":{
   "type":"object","properties":{"name":{"type":"string"}},"required":["name"]
  }}
 }`)
	require.NoError(t, err)
	props := s.structural.Properties["spec"].Properties
	require.Equal(t, "map", *props["ports"].XListType)
	require.Equal(t, []string{"name"}, props["ports"].XListMapKeys)
	require.Equal(t, "set", *props["tags"].XListType)
	require.Equal(t, "atomic", *props["settings"].XMapType)
}

func TestPruneNonNullableNulls(t *testing.T) {
	s, err := structuralFor(t, `{
  "TestKind":{"type":"object","properties":{"spec":{"type":"object","properties":{
   "optional":{"type":"string"},"defaulted":{"type":"string","default":"value"},"nullable":{"type":"string","nullable":true}
  }}}}
 }`)
	require.NoError(t, err)
	obj := newTestResource()
	obj.Object["spec"] = map[string]any{"optional": nil, "defaulted": nil, "nullable": nil}
	s.PrepareForCreate(t.Context(), obj)
	require.Equal(t, map[string]any{"defaulted": "value", "nullable": nil}, obj.Object["spec"])
}

func TestOpenAPIDefinitionSurvivesUnsupportedMergeMarkerSource(t *testing.T) {
	for _, property := range []string{
		`{"type":"number","exclusiveMinimum":3}`,
		`{"type":"object","discriminator":{"propertyName":"kind"}}`,
	} {
		t.Run(property, func(t *testing.T) {
			manifest := testManifest(t)
			version := &manifest.Versions[0]
			version.Kinds[0].Schema = testVersionSchema(t, `{"TestKind":{"type":"object","properties":{"spec":`+property+`}}}`)
			defs := LoadOpenAPIDefinitions(func(name string) spec.Ref { return spec.MustCreateRef(name) }, manifest.Group, manifest)
			gvk := schema.GroupVersionKind{Group: manifest.Group, Version: version.Name, Kind: "TestKind"}
			require.Contains(t, defs[OpenAPIName(gvk)].Schema.Properties, "spec")
		})
	}
}
