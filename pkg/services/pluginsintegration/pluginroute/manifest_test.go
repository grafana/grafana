package pluginroute

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/kube-openapi/pkg/spec3"

	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
)

func testManifest(t testing.TB) manifest.GroupDefinition {
	t.Helper()

	operation := func(id string) *spec3.Operation {
		return &spec3.Operation{OperationProps: spec3.OperationProps{
			OperationId: id,
			Responses: &spec3.Responses{ResponsesProps: spec3.ResponsesProps{
				Default: &spec3.Response{ResponseProps: spec3.ResponseProps{Description: "OK"}},
			}},
		}}
	}

	return manifest.GroupDefinition{
		Group:            "example.ext.grafana.app",
		PreferredVersion: "v1alpha1",
		Versions: []manifest.VersionDefinition{
			{Name: "v0alpha1", Served: true},
			{
				Name:   "v1alpha1",
				Served: true,
				OpenAPI: manifest.VersionOpenAPI{Paths: map[string]spec3.PathProps{
					"/foobar":                        {Get: operation("getClusterFoobar")},
					"/namespaces/{namespace}/foobar": {Get: operation("getFoobar")},
					"/namespaces/{namespace}/testkinds/{name}/reload": {Post: operation("reloadTestKind")},
				}},
			},
			{
				Name:   "v2alpha1",
				Served: true,
				OpenAPI: manifest.VersionOpenAPI{Paths: map[string]spec3.PathProps{
					"/namespaces/{namespace}/example": {Get: operation("getExample")},
				}},
			},
		},
		Kinds: map[string]manifest.KindDefinition{
			"TestKind": {
				Resource: "testkinds",
				Plural:   "TestKinds",
				Versions: map[string]manifest.VersionedKindDefinition{
					"v0alpha1": {Schema: testVersionSchema(t, `{
						"TestKind":{"type":"object","properties":{"spec":{"$ref":"#/components/schemas/spec"}},"required":["spec"]},
						"spec":{"type":"object","additionalProperties":false,"properties":{"testField":{"type":"integer"}},"required":["testField"]}
					}`)},
					"v1alpha1": {
						// Declared search fields are what enrol a kind in the search
						// endpoints; the v0alpha1 kind above declares none.
						SearchFields: []manifest.SearchField{{Name: "testField", Path: "spec.testField", Type: "string"}},
						Schema: testVersionSchema(t, `{
						"TestKind":{"type":"object","properties":{"spec":{"$ref":"#/components/schemas/spec"},"status":{"$ref":"#/components/schemas/status"}},"required":["spec"]},
						"spec":{"type":"object","additionalProperties":false,"properties":{"testField":{"type":"string"},"foo":{"$ref":"#/components/schemas/Foo"}},"required":["testField","foo"]},
						"status":{"type":"object","additionalProperties":true},
						"Foo":{"type":"object","additionalProperties":false,"properties":{"foo":{"type":"string"},"bar":{"$ref":"#/components/schemas/Bar"}},"required":["foo","bar"]},
						"Bar":{"type":"object","additionalProperties":false,"properties":{"value":{"type":"string"},"baz":{"$ref":"#/components/schemas/Baz"}},"required":["value","baz"]},
						"Baz":{"type":"object","additionalProperties":false,"properties":{"value":{"type":"integer"}},"required":["value"]}
					}`),
					},
				},
			},
		},
	}
}

func TestGetGroupVersions(t *testing.T) {
	groupDef := testManifest(t)
	groupDef.Versions = append(groupDef.Versions, manifest.VersionDefinition{Name: "unused", Served: false})
	b := &manifestBuilder{
		group:    groupDef.Group,
		def:      groupDef,
		pluginID: "example-app",
	}

	require.Equal(t, []schema.GroupVersion{
		{Group: "example.ext.grafana.app", Version: "v1alpha1"},
		{Group: "example.ext.grafana.app", Version: "v0alpha1"},
		{Group: "example.ext.grafana.app", Version: "v2alpha1"},
	}, b.GetGroupVersions())
}

// Only versions explicitly served by the manifest belong to its group.
func TestGetGroupVersionsWithoutSettings(t *testing.T) {
	groupDef := testManifest(t)
	groupDef.Versions = slices.DeleteFunc(groupDef.Versions, func(v manifest.VersionDefinition) bool {
		return v.Name == apppluginV0.VERSION
	})
	for name, kind := range groupDef.Kinds {
		delete(kind.Versions, apppluginV0.VERSION)
		groupDef.Kinds[name] = kind
	}
	b := testBuilder(t, groupDef)

	require.Equal(t, []schema.GroupVersion{
		{Group: "example.ext.grafana.app", Version: "v1alpha1"},
		{Group: "example.ext.grafana.app", Version: "v2alpha1"},
	}, b.GetGroupVersions(), "settings must not add versions to the manifest group")
}

func TestGetGroupVersionsWithoutServedVersions(t *testing.T) {
	groupDef := testManifest(t)
	for i := range groupDef.Versions {
		groupDef.Versions[i].Served = false
	}
	b := testBuilder(t, groupDef)
	require.Empty(t, b.GetGroupVersions())
	require.ErrorContains(t, b.InstallSchema(runtime.NewScheme()), "no served versions")
}
