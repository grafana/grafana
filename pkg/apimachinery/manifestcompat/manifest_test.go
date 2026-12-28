package manifestcompat

import (
	"testing"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/app/pluginmanifest"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	sdkresource "github.com/grafana/grafana-plugin-sdk-go/v3/resource"
	"github.com/stretchr/testify/require"
	"k8s.io/kube-openapi/pkg/spec3"
)

func TestAppManifest(t *testing.T) {
	op := &spec3.Operation{}
	group := manifest.GroupDefinition{
		Group: "sample.ext.grafana.app", PreferredVersion: "v2",
		Versions: []manifest.VersionDefinition{{Name: "v1", Served: true}, {Name: "v2", Served: true}},
		Kinds: map[string]manifest.KindDefinition{"Widget": {
			Resource: "widgets", ClusterScoped: &manifest.ClusterScopedKind{UserReadable: true},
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
			Resource: "widgets",
			Versions: map[string]manifest.VersionedKindDefinition{"v1": {
				Health: &manifest.Health{Details: *details},
				Query:  &manifest.Query{},
			}},
		}},
	}
	out, err := AppManifest(group)
	require.NoError(t, err)
	kind := out.Versions[0].Kinds[0]
	require.Equal(t, "widgets", kind.Plural)
	require.NotNil(t, kind.Health)
	require.Nil(t, kind.Health.Endpoint, "an unset endpoint is on")
	require.Contains(t, kind.Health.Details.AsOpenAPI3SchemasMap(), "HealthCheckDetails")
	require.NotNil(t, kind.Query)

	// app-sdk refuses query on any kind but a data source's, so only health
	// goes back.
	out.Versions[0].Kinds[0].Query = nil
	back, err := pluginmanifest.GroupFromAppManifest(*out)
	require.NoError(t, err)
	require.NotNil(t, back.Kinds["Widget"].Versions["v1"].Health)
	require.NotEmpty(t, back.Kinds["Widget"].Versions["v1"].Health.Details)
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
			Resource: "widgets", Versions: map[string]manifest.VersionedKindDefinition{"v1": {}},
		}},
	}
	out, err := AppManifest(group)
	require.NoError(t, err)
	require.Len(t, out.Versions, 2)
	require.Equal(t, app.ManifestVersion{Name: "v1alpha1", Rewrite: "v1"}, out.Versions[1], "a rewrite is not served from kinds of its own")
}

// An app manifest projected from a group must convert back to the same group
// with app-sdk, which reads what discovery publishes.
func TestAppManifestRoundTrip(t *testing.T) {
	op := &spec3.Operation{OperationProps: spec3.OperationProps{OperationId: "describeWidget"}}
	group := manifest.GroupDefinition{
		Group: "sample.ext.grafana.app", PreferredVersion: "v2",
		Versions: []manifest.VersionDefinition{
			{Name: "v1", Served: true, OpenAPI: manifest.VersionOpenAPI{Paths: map[string]spec3.PathProps{}}},
			{Name: "v2", Served: true, OpenAPI: manifest.VersionOpenAPI{Paths: map[string]spec3.PathProps{"/widgets/{name}/describe": {Get: op}}}},
			{Name: "v2beta1", Rewrite: "v2"},
		},
		Kinds: map[string]manifest.KindDefinition{"Widget": {
			Resource: "widgets", ClusterScoped: &manifest.ClusterScopedKind{UserReadable: true},
			FixedNames: []string{"merged"},
			NamingStrategy: &manifest.NamingStrategy{Mode: manifest.NamingStrategyModeOwner, Owner: &manifest.OwnerNamingStrategy{
				Owners: []sdkresource.Owner{sdkresource.UserResourceOwner}, AllowOrgAdmin: true,
			}},
			Capabilities: manifest.KindCapabilities{
				Storage: &manifest.Storage{ListKeys: new(true)},
				Embed:   &manifest.ResourceEmbed{ReembedVersion: 2},
			},
			Hooks: manifest.KindHooks{
				Validation: []manifest.AdmissionHook{{
					Versions:   map[string]manifest.HookHandler{"v2": {Engine: "plugin"}},
					Operations: []manifest.AdmissionOperation{manifest.AdmissionOperationCreate},
				}},
				Conversions: []manifest.ObjectConversion{{Engine: "plugin"}},
			},
			Versions: map[string]manifest.VersionedKindDefinition{
				"v1": {},
				"v2": {
					SecureValues:             []manifest.SecureValue{{Key: "token"}},
					SelectableFields:         []string{"spec.title"},
					AdditionalPrinterColumns: []manifest.AdditionalPrinterColumn{{Name: "Title", JSONPath: ".spec.title", Type: "string"}},
				},
			},
		}},
	}
	md, err := AppManifest(group)
	require.NoError(t, err)

	back, err := pluginmanifest.GroupFromAppManifest(*md)
	require.NoError(t, err)
	// The rewrite keeps no OpenAPI of its own, and app-sdk leaves a version
	// without paths with none.
	group.Versions[2].OpenAPI = manifest.VersionOpenAPI{}
	group.Versions[0].OpenAPI.Paths = nil
	// app-sdk gives a kind without a schema an empty one, so it still serves.
	for name, version := range back.Kinds["Widget"].Versions {
		require.NotNil(t, version.Schema, name)
		version.Schema = nil
		back.Kinds["Widget"].Versions[name] = version
	}
	require.Equal(t, group, back)
}
