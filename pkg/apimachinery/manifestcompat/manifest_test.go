package manifestcompat

import (
	"testing"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/stretchr/testify/require"
	"k8s.io/kube-openapi/pkg/spec3"
)

func TestAppManifest(t *testing.T) {
	op := &spec3.Operation{}
	group := manifest.GroupDefinition{
		Group: "sample.ext.grafana.app", PreferredVersion: "v2",
		Versions: []manifest.VersionDefinition{{Name: "v1", Served: true}, {Name: "v2", Served: true}},
		Kinds: map[string]manifest.KindDefinition{"Widget": {
			Resource: "widgets", Plural: "Widgets", ClusterScoped: &manifest.ClusterScopedKind{UserReadable: true},
			Capabilities: manifest.KindCapabilities{Storage: &manifest.Storage{ListKeys: new(true)}},
			Hooks: manifest.KindHooks{Validation: []manifest.AdmissionHook{{
				Versions:   map[string]manifest.HookHandler{"v2": {Engine: "plugin"}},
				Operations: []manifest.AdmissionOperation{manifest.AdmissionOperationCreate},
			}}},
			Versions: map[string]manifest.VersionedKindDefinition{
				"v1": {},
				"v2": {
					SecureValues:             []manifest.SecureValue{{Key: "token"}},
					Routes:                   map[string]spec3.PathProps{"/describe": {Get: op}},
					AdditionalPrinterColumns: []manifest.AdditionalPrinterColumn{{Name: "Title", JSONPath: ".spec.title", Type: "string"}},
				},
			},
		}},
	}
	out, err := AppManifest(group)
	require.NoError(t, err)
	require.Equal(t, "v2", out.PreferredVersion)
	require.Len(t, out.Versions, 2)
	for _, v := range out.Versions {
		require.Len(t, v.Kinds, 1)
		kind := v.Kinds[0]
		require.Equal(t, "Cluster", kind.Scope)
		require.True(t, kind.UserReadable)
		require.True(t, kind.HasListKeysEndpoint())
	}
	first, second := out.Versions[0], out.Versions[1]
	require.Empty(t, first.OpenAPI.Paths)
	require.Nil(t, first.Kinds[0].Admission)
	require.Same(t, op, second.OpenAPI.Paths["/widgets/{name}/describe"].Get)
	kind := second.Kinds[0]
	require.Equal(t, []app.AdmissionOperation{app.AdmissionOperationCreate}, kind.Admission.Validation.Operations)
	require.Equal(t, "token", kind.SecureValues[0].Key)
	require.Equal(t, ".spec.title", kind.AdditionalPrinterColumns[0].JSONPath)
}

// Health and query are declared per version, and a settings group is invalid
// without its health endpoint, so a round trip must keep them.
func TestAppManifestKeepsHealthAndQuery(t *testing.T) {
	details, err := manifest.RawSchemaFromMap(map[string]any{"HealthCheckDetails": map[string]any{"type": "object"}}, "HealthCheckDetails")
	require.NoError(t, err)
	group := manifest.GroupDefinition{
		Group: "sample.ext.grafana.app", PreferredVersion: "v1",
		Versions: []manifest.VersionDefinition{{Name: "v1", Served: true}},
		Kinds: map[string]manifest.KindDefinition{"Widget": {
			Resource: "widgets", Plural: "Widgets",
			Versions: map[string]manifest.VersionedKindDefinition{"v1": {
				Health: &manifest.Health{Endpoint: new(true), Details: details},
				Query:  &manifest.Query{Endpoint: new(false)},
			}},
		}},
	}
	out, err := AppManifest(group)
	require.NoError(t, err)
	kind := out.Versions[0].Kinds[0]
	require.NotNil(t, kind.Health)
	require.True(t, *kind.Health.Endpoint)
	require.Contains(t, kind.Health.Details.AsOpenAPI3SchemasMap(), "HealthCheckDetails")
	require.NotNil(t, kind.Query)
	require.False(t, *kind.Query.Endpoint)

	back, err := GroupDefinition(out)
	require.NoError(t, err)
	require.Equal(t, group.Kinds["Widget"].Versions["v1"].Health.Endpoint, back.Kinds["Widget"].Versions["v1"].Health.Endpoint)
	require.NotNil(t, back.Kinds["Widget"].Versions["v1"].Health.Details)
	require.Equal(t, group.Kinds["Widget"].Versions["v1"].Query, back.Kinds["Widget"].Versions["v1"].Query)
}

func TestUnsupportedHooksAreNotDropped(t *testing.T) {
	for _, hooks := range []manifest.KindHooks{
		{Conversions: []manifest.ObjectConversion{{Engine: "risor", Source: "v1", Target: "v2", Script: "object"}}},
		{Mutation: &manifest.AdmissionHook{Default: &manifest.HookHandler{Engine: "risor", Script: "object"}}},
	} {
		group := manifest.GroupDefinition{
			Group: "sample.ext.grafana.app", Versions: []manifest.VersionDefinition{{Name: "v1", Served: true}},
			Kinds: map[string]manifest.KindDefinition{"Widget": {Hooks: hooks, Versions: map[string]manifest.VersionedKindDefinition{"v1": {}}}},
		}
		_, err := AppManifest(group)
		require.ErrorContains(t, err, "v1 Widget")
	}
}

func TestAppManifestKeepsVersionRewrites(t *testing.T) {
	group := manifest.GroupDefinition{
		Group:    "sample.grafana.app",
		Versions: []manifest.VersionDefinition{{Name: "v1", Served: true}, {Name: "v1alpha1", Rewrite: "v1"}},
		Kinds: map[string]manifest.KindDefinition{"Widget": {
			Resource: "widgets", Plural: "Widgets", Versions: map[string]manifest.VersionedKindDefinition{"v1": {}},
		}},
	}
	out, err := AppManifest(group)
	require.NoError(t, err)
	require.Len(t, out.Versions, 2)
	require.Equal(t, app.ManifestVersion{Name: "v1alpha1", Rewrite: "v1"}, out.Versions[1], "a rewrite is not served from kinds of its own")
}

func TestVersionKind(t *testing.T) {
	kind := manifest.KindDefinition{
		Resource: "things", Plural: "Things", FolderScoped: new(false),
		Versions: map[string]manifest.VersionedKindDefinition{"v1": {SelectableFields: []string{"spec.a"}}},
	}
	got, err := VersionKind("Thing", "v1", kind)
	require.NoError(t, err)
	require.Equal(t, "Thing", got.Kind)
	require.Equal(t, "things", got.Resource)
	require.Equal(t, "Namespaced", got.Scope)
	require.Equal(t, new(false), got.FolderScoped)
	require.Equal(t, []string{"spec.a"}, got.SelectableFields)

	_, err = VersionKind("Thing", "v2", kind)
	require.ErrorContains(t, err, "kind Thing has no version v2")
}

func TestAppManifests(t *testing.T) {
	groups := []manifest.GroupDefinition{
		{Group: "a.ext.grafana.app", Versions: []manifest.VersionDefinition{{Name: "v1", Served: true}}},
		{Group: "b.ext.grafana.app", Versions: []manifest.VersionDefinition{{Name: "v1", Served: true}}},
	}
	got, err := AppManifests(groups)
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, "b.ext.grafana.app", got[1].Group)

	scripted := manifest.GroupDefinition{
		Group:    "scripted.ext.grafana.app",
		Versions: []manifest.VersionDefinition{{Name: "v1", Served: true}},
		Kinds: map[string]manifest.KindDefinition{"Thing": {
			Resource: "things", Plural: "Things",
			Versions: map[string]manifest.VersionedKindDefinition{"v1": {}},
			Hooks: manifest.KindHooks{Validation: []manifest.AdmissionHook{{
				Operations: []manifest.AdmissionOperation{manifest.AdmissionOperationCreate},
				Default:    &manifest.HookHandler{Engine: "risor", Script: "true"},
			}}},
		}},
	}
	_, err = AppManifests(append(groups, scripted))
	require.ErrorContains(t, err, "group scripted.ext.grafana.app")
}
