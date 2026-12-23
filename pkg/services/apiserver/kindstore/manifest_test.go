package kindstore

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
)

// pluginConversion sends every conversion of a kind to the plugin.
var pluginConversion = manifest.KindHooks{Conversions: []manifest.ObjectConversion{{Engine: "plugin"}}}

func testSchema(t *testing.T, raw string) *manifest.RawSchema {
	t.Helper()

	var s manifest.RawSchema
	require.NoError(t, json.Unmarshal([]byte(raw), &s))
	return &s
}

// testKind is kind with version as its only version.
func testKind(gvk schema.GroupVersionKind, kind manifest.KindDefinition, version manifest.VersionedKindDefinition) manifest.KindDefinition {
	if kind.Resource == "" {
		kind.Resource = "testkinds"
	}
	if kind.Plural == "" {
		kind.Plural = "TestKinds"
	}
	kind.Versions = map[string]manifest.VersionedKindDefinition{gvk.Version: version}
	return kind
}

// testGroup serves gvk's version with kind as its only kind.
func testGroup(gvk schema.GroupVersionKind, kind manifest.KindDefinition) manifest.GroupDefinition {
	return manifest.GroupDefinition{
		Group:            gvk.Group,
		PreferredVersion: gvk.Version,
		Versions:         []manifest.VersionDefinition{{Name: gvk.Version, Served: true}},
		Kinds:            map[string]manifest.KindDefinition{gvk.Kind: kind},
	}
}

// testManifest declares one kind across two versions: v0alpha1 without a status,
// v1alpha1 with one and with a schema deep enough to exercise ref expansion.
func testManifest(t *testing.T) manifest.GroupDefinition {
	t.Helper()

	return manifest.GroupDefinition{
		Group:            "example.ext.grafana.app",
		PreferredVersion: "v1alpha1",
		Versions: []manifest.VersionDefinition{
			{Name: "v0alpha1", Served: true},
			{Name: "v1alpha1", Served: true},
		},
		Kinds: map[string]manifest.KindDefinition{"TestKind": {
			Plural: "TestKinds", Resource: "testkinds",
			Versions: map[string]manifest.VersionedKindDefinition{
				"v0alpha1": {Schema: testSchema(t, `{
					"TestKind":{"type":"object","properties":{"spec":{"$ref":"#/components/schemas/spec"}},"required":["spec"]},
					"spec":{"type":"object","additionalProperties":false,"properties":{"testField":{"type":"integer"}},"required":["testField"]}
				}`)},
				"v1alpha1": {Schema: testSchema(t, `{
					"TestKind":{"type":"object","properties":{"spec":{"$ref":"#/components/schemas/spec"},"status":{"$ref":"#/components/schemas/status"}},"required":["spec"]},
					"spec":{"type":"object","additionalProperties":false,"properties":{"testField":{"type":"string"},"foo":{"$ref":"#/components/schemas/Foo"}},"required":["testField","foo"]},
					"status":{"type":"object","additionalProperties":true},
					"Foo":{"type":"object","additionalProperties":false,"properties":{"foo":{"type":"string"},"bar":{"$ref":"#/components/schemas/Bar"}},"required":["foo","bar"]},
					"Bar":{"type":"object","additionalProperties":false,"properties":{"value":{"type":"string"},"baz":{"$ref":"#/components/schemas/Baz"}},"required":["value","baz"]},
					"Baz":{"type":"object","additionalProperties":false,"properties":{"value":{"type":"integer"}},"required":["value"]}
				}`)},
			},
		}},
	}
}
