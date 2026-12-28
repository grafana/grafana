package manifestcompat

import (
	"fmt"
	"testing"

	"github.com/grafana/grafana-app-sdk/app"
	appresource "github.com/grafana/grafana-app-sdk/resource"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	sdkresource "github.com/grafana/grafana-plugin-sdk-go/v3/resource"
	"github.com/stretchr/testify/require"
	"k8s.io/kube-openapi/pkg/spec3"
)

func TestGroupDefinitionRoundTrip(t *testing.T) {
	op := &spec3.Operation{}
	group := manifest.GroupDefinition{
		Group: "sample.ext.grafana.app", PreferredVersion: "v2",
		Versions: []manifest.VersionDefinition{
			{Name: "v1", Served: true, OpenAPI: manifest.VersionOpenAPI{Paths: map[string]spec3.PathProps{}}},
			{Name: "v2", Served: true, OpenAPI: manifest.VersionOpenAPI{Paths: map[string]spec3.PathProps{"/widgets/{name}/describe": {Get: op}}}},
			{Name: "v2beta1", Rewrite: "v2"},
		},
		Kinds: map[string]manifest.KindDefinition{"Widget": {
			Resource: "widgets", Plural: "Widgets", ClusterScoped: &manifest.ClusterScopedKind{UserReadable: true},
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

	back, err := GroupDefinition(md)
	require.NoError(t, err)
	// The rewrite keeps no OpenAPI of its own.
	group.Versions[2].OpenAPI = manifest.VersionOpenAPI{}
	require.Equal(t, group, back)
}

func TestGroupDefinitionKeepsKindRoutes(t *testing.T) {
	op := &spec3.Operation{}
	back, err := GroupDefinition(&app.ManifestData{Group: "sample.ext.grafana.app", Versions: []app.ManifestVersion{{
		Name: "v1", Served: true,
		Kinds: []app.ManifestVersionKind{{
			Kind: "Widget", Plural: "Widgets", Resource: "widgets", Scope: "Namespaced",
			Routes: map[string]spec3.PathProps{"/describe": {Get: op}},
			NamingStrategy: &app.ManifestKindNamingStrategy{Mode: "owner", Owner: &app.ManifestKindNamingStrategyOwner{
				Owners: []appresource.Owner{appresource.TeamResourceOwner},
			}},
		}},
	}}})
	require.NoError(t, err)
	kind := back.Kinds["Widget"]
	require.Nil(t, kind.ClusterScoped)
	require.Same(t, op, kind.Versions["v1"].Routes["/describe"].Get)
	require.Equal(t, []sdkresource.Owner{sdkresource.TeamResourceOwner}, kind.NamingStrategy.Owner.Owners)
}

func TestGroupDefinitionAdmission(t *testing.T) {
	validation := func(ops ...app.AdmissionOperation) *app.AdmissionCapabilities {
		return &app.AdmissionCapabilities{Validation: &app.ValidationCapability{Operations: ops}}
	}
	widget := func(admission *app.AdmissionCapabilities) app.ManifestVersionKind {
		return app.ManifestVersionKind{Kind: "Widget", Plural: "Widgets", Resource: "widgets", Scope: "Namespaced", Admission: admission}
	}
	group := func(v1, v2 *app.AdmissionCapabilities) *app.ManifestData {
		return &app.ManifestData{Group: "sample.ext.grafana.app", Versions: []app.ManifestVersion{
			{Name: "v1", Served: true, Kinds: []app.ManifestVersionKind{widget(v1)}},
			{Name: "v2", Served: true, Kinds: []app.ManifestVersionKind{widget(v2)}},
		}}
	}

	t.Run("every version", func(t *testing.T) {
		out, err := GroupDefinition(group(validation(app.AdmissionOperationCreate), validation(app.AdmissionOperationCreate)))
		require.NoError(t, err)
		hook := out.Kinds["Widget"].Hooks.Validation[0]
		require.Equal(t, &manifest.HookHandler{Engine: "plugin"}, hook.Default)
		require.Empty(t, hook.Versions)
	})

	t.Run("some versions", func(t *testing.T) {
		out, err := GroupDefinition(group(nil, validation(app.AdmissionOperationCreate)))
		require.NoError(t, err)
		hook := out.Kinds["Widget"].Hooks.Validation[0]
		require.Nil(t, hook.Default)
		require.Equal(t, map[string]manifest.HookHandler{"v2": {Engine: "plugin"}}, hook.Versions)
		// The projection back calls the plugin only for v2.
		md, err := AppManifest(out)
		require.NoError(t, err)
		require.Nil(t, md.Versions[0].Kinds[0].Admission)
		require.NotNil(t, md.Versions[1].Kinds[0].Admission)
	})

	t.Run("validation and mutation apply independently", func(t *testing.T) {
		v1 := validation(app.AdmissionOperationCreate)
		v2 := validation()
		v2.Mutation = &app.MutationCapability{Operations: []app.AdmissionOperation{app.AdmissionOperationUpdate}}
		out, err := GroupDefinition(group(v1, v2))
		require.NoError(t, err)
		md, err := AppManifest(out)
		require.NoError(t, err)
		require.Equal(t, v1, md.Versions[0].Kinds[0].Admission)
		require.Equal(t, &app.AdmissionCapabilities{Mutation: v2.Mutation}, md.Versions[1].Kinds[0].Admission)
	})

	t.Run("operation order does not matter", func(t *testing.T) {
		out, err := GroupDefinition(group(validation(app.AdmissionOperationUpdate, app.AdmissionOperationCreate), validation(app.AdmissionOperationCreate, app.AdmissionOperationUpdate)))
		require.NoError(t, err)
		require.Equal(t, []manifest.AdmissionHook{{Operations: []manifest.AdmissionOperation{"UPDATE", "CREATE"}, Default: &manifest.HookHandler{Engine: "plugin"}}}, out.Kinds["Widget"].Hooks.Validation)
	})

	t.Run("different operations", func(t *testing.T) {
		_, err := GroupDefinition(group(validation(app.AdmissionOperationCreate), validation(app.AdmissionOperationUpdate)))
		require.ErrorContains(t, err, "admission operations must be the same")
	})
}

func TestGroupDefinitionDefaultsResource(t *testing.T) {
	m := &app.ManifestData{Group: "sample.ext.grafana.app", Versions: []app.ManifestVersion{{
		Name: "v1", Served: true, Kinds: []app.ManifestVersionKind{{Kind: "Widget", Plural: "Widgets"}},
	}}}
	out, err := GroupDefinition(m)
	require.NoError(t, err)
	require.Equal(t, "widgets", out.Kinds["Widget"].Resource)
	require.Empty(t, m.Versions[0].Kinds[0].Resource)
}

func TestGroupDefinitionRefusesDisagreeingVersions(t *testing.T) {
	kind := app.ManifestVersionKind{Kind: "Widget", Plural: "Widgets", Resource: "widgets", Scope: "Namespaced"}
	cluster := kind
	cluster.Scope = "Cluster"
	_, err := GroupDefinition(&app.ManifestData{Group: "sample.ext.grafana.app", Versions: []app.ManifestVersion{
		{Name: "v1", Served: true, Kinds: []app.ManifestVersionKind{kind}},
		{Name: "v2", Served: true, Kinds: []app.ManifestVersionKind{cluster}},
	}})
	require.ErrorContains(t, err, "must be the same in every version")
}

func TestGroupDefinitionRefusesUnmigratedRoutes(t *testing.T) {
	_, err := GroupDefinition(&app.ManifestData{Group: "sample.ext.grafana.app", Versions: []app.ManifestVersion{{
		Name: "v1", Served: true,
		Routes: app.ManifestVersionRoutes{Namespaced: map[string]spec3.PathProps{"/things": {}}}, //nolint:staticcheck // SA1019: the input being refused.
	}}})
	require.ErrorContains(t, err, "deprecated routes")
}

func TestGroupDefinitionEmpty(t *testing.T) {
	_, err := GroupDefinition(nil)
	require.Error(t, err)
	_, err = GroupDefinition(&app.ManifestData{})
	require.Error(t, err)
}

func TestGroupDefinitionFolderScopedWhenAnyVersionIs(t *testing.T) {
	off, on := new(false), new(true)
	group := func(scope string, scopes ...*bool) *app.ManifestData {
		m := &app.ManifestData{Group: "sample.ext.grafana.app"}
		for i, folderScoped := range scopes {
			m.Versions = append(m.Versions, app.ManifestVersion{Name: fmt.Sprintf("v%d", i+1), Served: true, Kinds: []app.ManifestVersionKind{{
				Kind: "Widget", Plural: "Widgets", Resource: "widgets", Scope: scope, FolderScoped: folderScoped,
			}}})
		}
		return m
	}
	for name, tc := range map[string]struct {
		scope  string
		scopes []*bool
		want   *bool
	}{
		"all unset":                 {"Namespaced", []*bool{nil, nil}, nil},
		"all off":                   {"Namespaced", []*bool{off, off}, off},
		"unset is folder scoped":    {"Namespaced", []*bool{off, nil}, on},
		"one version on":            {"Namespaced", []*bool{off, on, off}, on},
		"cluster scoped kinds":      {"Cluster", []*bool{off, nil}, nil},
		"unset and on are the same": {"Namespaced", []*bool{nil, on}, on},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := GroupDefinition(group(tc.scope, tc.scopes...))
			require.NoError(t, err)
			require.Equal(t, tc.want, out.Kinds["Widget"].FolderScoped)
		})
	}
}
