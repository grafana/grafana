package manifests

import (
	"testing"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/kube-openapi/pkg/validation/spec"

	customv0alpha1 "github.com/grafana/grafana/apps/custom/pkg/apis/custom/v0alpha1"
)

func customAPI(namespace, name, title string) customv0alpha1.CustomAPI {
	return customv0alpha1.CustomAPI{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       customv0alpha1.CustomAPISpec{Title: title},
	}
}

func kindDef(namespace, api, kind, resource string) customv0alpha1.CustomKind {
	return customv0alpha1.CustomKind{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: KindName(api, resource)},
		Spec: customv0alpha1.CustomKindSpec{
			Api:      api,
			Kind:     kind,
			Resource: resource,
			Versions: []customv0alpha1.CustomKindKindVersion{{
				Name: Version,
				Schema: map[string]any{
					"type":       "object",
					"properties": map[string]any{"title": map[string]any{"type": "string"}},
				},
			}},
		},
	}
}

func kindNames(m *app.ManifestData) []string {
	names := make([]string, 0, len(m.Versions[0].Kinds))
	for _, k := range m.Versions[0].Kinds {
		names = append(names, k.Kind)
	}
	return names
}

func TestBuild(t *testing.T) {
	apis := []customv0alpha1.CustomAPI{
		customAPI("stacks-2", "inventory", "Inventory"),
		customAPI("stacks-1", "inventory", ""),
		customAPI("stacks-1", "empty", "Empty"),
	}
	kinds := []customv0alpha1.CustomKind{
		kindDef("stacks-1", "inventory", "Widget", "widgets"),
		kindDef("stacks-1", "inventory", "Gadget", "gadgets"),
		kindDef("stacks-2", "inventory", "Part", "parts"),
		kindDef("stacks-1", "missing", "Orphan", "orphans"),
		// APIs are joined within a namespace: stacks-3 has no inventory API.
		kindDef("stacks-3", "inventory", "Stray", "strays"),
	}

	got, errs := Build(apis, kinds)

	require.Len(t, got, 2, "the API without kinds is left out")
	assert.Equal(t, "inventory.stacks-1.x.grafana.app", got[0].Group)
	assert.Equal(t, "inventory.stacks-2.x.grafana.app", got[1].Group)

	assert.Equal(t, "inventory", got[0].AppName)
	assert.Equal(t, "inventory", got[0].AppDisplayName, "an empty title falls back to the name")
	assert.Equal(t, "Inventory", got[1].AppDisplayName)
	assert.Equal(t, Version, got[0].PreferredVersion)
	require.Len(t, got[0].Versions, 1)
	assert.True(t, got[0].Versions[0].Served)

	assert.Equal(t, []string{"Gadget", "Widget"}, kindNames(got[0]), "kinds are sorted")
	assert.Equal(t, []string{"Part"}, kindNames(got[1]))

	for _, m := range got {
		require.NoError(t, m.Validate())
	}

	require.Len(t, errs, 2)
	assert.ErrorContains(t, errs[0], `stacks-1/missing.orphans: custom API "missing" not found`)
	assert.ErrorContains(t, errs[1], `stacks-3/inventory.strays: custom API "inventory" not found`)
}

func TestBuildSkipsUnservableKinds(t *testing.T) {
	api := customAPI("default", "inventory", "Inventory")
	widget := kindDef("default", "inventory", "Widget", "awidgets")
	for _, bad := range []customv0alpha1.CustomKind{
		kindDef("default", "inventory", "Status", "statuses"),
		kindDef("default", "inventory", "Gadget", "app"),
		kindDef("default", "inventory", "WidgetList", "lists"),
	} {
		t.Run(bad.Spec.Kind, func(t *testing.T) {
			built, errs := Build([]customv0alpha1.CustomAPI{api}, []customv0alpha1.CustomKind{bad, widget})
			require.Len(t, errs, 1)
			require.Len(t, built, 1)
			require.Equal(t, []string{"Widget"}, kindNames(built[0]))
		})
	}
}

func TestBuildDuplicateKind(t *testing.T) {
	apis := []customv0alpha1.CustomAPI{customAPI("default", "inventory", "Inventory")}
	first := kindDef("default", "inventory", "Widget", "awidgets")
	second := kindDef("default", "inventory", "Widget", "widgets")

	// The winner is the same whichever order the definitions come in.
	for _, kinds := range [][]customv0alpha1.CustomKind{{first, second}, {second, first}} {
		got, errs := Build(apis, kinds)
		require.Len(t, got, 1)
		require.Len(t, got[0].Versions[0].Kinds, 1)
		assert.Equal(t, "awidgets", got[0].Versions[0].Kinds[0].Resource)
		require.Len(t, errs, 1)
		assert.ErrorContains(t, errs[0], `default/inventory.widgets: kind "Widget" is already declared`)
	}
}

func TestBuildRejectedKindDoesNotReserveNames(t *testing.T) {
	api := customAPI("default", "inventory", "Inventory")
	list := kindDef("default", "inventory", "WidgetList", "a-list")
	rejected := kindDef("default", "inventory", "Widget", "b-widget")
	valid := kindDef("default", "inventory", "Gadget", "c-gadget")
	// The rejected kind collides only on its list type, after its own name and
	// resource have been checked. A later definition may still use that resource.
	valid.Spec.Resource = rejected.Spec.Resource
	got, errs := Build([]customv0alpha1.CustomAPI{api}, []customv0alpha1.CustomKind{valid, rejected, list})
	require.Len(t, errs, 1)
	require.Len(t, got, 1)
	require.Equal(t, []string{"Gadget", "WidgetList"}, kindNames(got[0]))
}

func TestKindManifest(t *testing.T) {
	def := kindDef("default", "inventory", "Widget", "widgets")
	folderScoped := true
	def.Spec.FolderScoped = &folderScoped

	kind, err := KindManifest(&def)
	require.NoError(t, err)

	assert.Equal(t, "Widget", kind.Kind)
	assert.Equal(t, "Widgets", kind.Plural)
	assert.Equal(t, "widgets", kind.Resource)
	assert.Equal(t, "Namespaced", kind.Scope)
	require.NotNil(t, kind.FolderScoped)
	assert.True(t, *kind.FolderScoped)
	assert.Empty(t, kind.SelectableFields)

	crd, err := kind.Schema.AsCRDOpenAPI3("Widget")
	require.NoError(t, err)
	require.Contains(t, crd.Properties, "spec")
	assert.Contains(t, crd.Properties["spec"].Value.Properties, "title")
	assert.Equal(t, []string{"spec"}, crd.Required)

	// The stored definition's schema isn't shared with the manifest.
	def.Spec.Versions[0].Schema["properties"].(map[string]any)["title"] = map[string]any{"type": "integer"}
	crd, err = kind.Schema.AsCRDOpenAPI3("Widget")
	require.NoError(t, err)
	assert.True(t, crd.Properties["spec"].Value.Properties["title"].Value.Type.Is("string"))
}

func TestKindManifestDefaultsNotFolderScoped(t *testing.T) {
	def := kindDef("default", "inventory", "Widget", "widgets")
	kind, err := KindManifest(&def)
	require.NoError(t, err)
	// The manifest's own default, a nil FolderScoped, means folder-scoped.
	require.NotNil(t, kind.FolderScoped)
	assert.False(t, *kind.FolderScoped)
}

func TestKindManifestPreservesVendorExtensions(t *testing.T) {
	def := kindDef("default", "inventory", "Widget", "widgets")
	marker := map[string]any{"kind": "Team", "verb": "ownedBy", "direction": "outgoing"}
	field := def.Spec.Versions[0].Schema["properties"].(map[string]any)["title"].(map[string]any)
	field["x-catalog-type"] = "relationship"
	field["x-catalog-ref"] = marker
	require.NoError(t, ValidateSchema("schema", def.Spec.Versions[0].Schema))
	kind, err := KindManifest(&def)
	require.NoError(t, err)

	raw := kind.Schema.AsOpenAPI3SchemasMap()["Widget"].(map[string]any)
	manifestField := raw["properties"].(map[string]any)["spec"].(map[string]any)["properties"].(map[string]any)["title"].(map[string]any)
	assert.Equal(t, marker, manifestField["x-catalog-ref"])
	defs, err := kind.Schema.AsKubeOpenAPI(schema.GroupVersionKind{Kind: "Widget"}, spec.MustCreateRef, "test")
	require.NoError(t, err)
	servedField := defs["test.Widget"].Schema.Properties["spec"].Properties["title"]
	assert.Equal(t, "relationship", servedField.Extensions["x-catalog-type"])
	assert.Equal(t, marker, servedField.Extensions["x-catalog-ref"])

	marker["kind"] = "Changed"
	assert.Equal(t, "Team", manifestField["x-catalog-ref"].(map[string]any)["kind"])
}

func TestKindManifestVersions(t *testing.T) {
	for name, versions := range map[string][]string{
		"none":          {},
		"other version": {"v1"},
		"two versions":  {Version, "v1"},
	} {
		t.Run(name, func(t *testing.T) {
			def := kindDef("default", "inventory", "Widget", "widgets")
			def.Spec.Versions = nil
			for _, v := range versions {
				def.Spec.Versions = append(def.Spec.Versions, customv0alpha1.CustomKindKindVersion{Name: v, Schema: map[string]any{"type": "object"}})
			}
			_, err := KindManifest(&def)
			assert.ErrorContains(t, err, "exactly one version, v0alpha1, is required")
		})
	}
}

func TestParseGroupName(t *testing.T) {
	for group, want := range map[string]struct {
		name, namespace string
		ok              bool
	}{
		"inventory.default.x.grafana.app":      {"inventory", "default", true},
		"inventory.org-4.x.grafana.app":        {"inventory", "org-4", true},
		"inventory.stacks-1234.x.grafana.app":  {"inventory", "stacks-1234", true},
		"custom.grafana.app":                   {},
		"x.grafana.app":                        {},
		"default.x.grafana.app":                {},
		"a.b.c.x.grafana.app":                  {},
		".default.x.grafana.app":               {},
		"inventory..x.grafana.app":             {},
		"Inventory.default.x.grafana.app":      {},
		"inventory.default.ext.grafana.app":    {},
		"inventory.default.x.grafana.app.evil": {},
	} {
		t.Run(group, func(t *testing.T) {
			name, namespace, ok := ParseGroupName(group)
			assert.Equal(t, want.ok, ok)
			assert.Equal(t, want.name, name)
			assert.Equal(t, want.namespace, namespace)
			if ok {
				assert.Equal(t, group, GroupName(name, namespace))
			}
		})
	}
}

func TestValidateKinds(t *testing.T) {
	kind := func(name, resource string) app.ManifestVersionKind {
		return app.ManifestVersionKind{Kind: name, Resource: resource}
	}
	for _, tc := range []struct {
		name  string
		kinds []app.ManifestVersionKind
		want  string
	}{
		{"ordinary kinds", []app.ManifestVersionKind{kind("Widget", "widgets"), kind("Settings", "settings")}, ""},
		{"status", []app.ManifestVersionKind{kind("Status", "statuses")}, "reserved kind name"},
		{"watch event", []app.ManifestVersionKind{kind("WatchEvent", "events")}, "reserved kind name"},
		{"list options", []app.ManifestVersionKind{kind("ListOptions", "options")}, "reserved kind name"},
		{"health", []app.ManifestVersionKind{kind("HealthCheckResult", "healthchecks")}, "reserved kind name"},
		{"settings path", []app.ManifestVersionKind{kind("Widget", "app")}, "reserved resource name"},
		{"list collision", []app.ManifestVersionKind{kind("Widget", "widgets"), kind("WidgetList", "lists")}, "reserved kind name"},
		{"reverse list collision", []app.ManifestVersionKind{kind("WidgetList", "lists"), kind("Widget", "widgets")}, "reserved kind name"},
		{"duplicate kind", []app.ManifestVersionKind{kind("Widget", "widgets"), kind("Widget", "others")}, "reserved kind name"},
		{"duplicate resource", []app.ManifestVersionKind{kind("Widget", "widgets"), kind("Gadget", "widgets")}, "already registered resource"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateKinds(tc.kinds)
			if tc.want == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.want)
			}
		})
	}
}

// A mutating hook is also a validating one: its one review carries the
// plugin's decision too.
func TestKindManifestAdmission(t *testing.T) {
	validate, mutate := customv0alpha1.CustomKindAdmissionHookValidate, customv0alpha1.CustomKindAdmissionHookMutate
	for name, tc := range map[string]struct {
		admission *customv0alpha1.CustomKindKindAdmission
		want      *app.AdmissionCapabilities
		wantErr   string
	}{
		"none":  {admission: nil},
		"empty": {admission: &customv0alpha1.CustomKindKindAdmission{}},
		"validate only": {
			admission: &customv0alpha1.CustomKindKindAdmission{Update: new(validate), Delete: new(validate)},
			want:      &app.AdmissionCapabilities{Validation: &app.ValidationCapability{Operations: []app.AdmissionOperation{"UPDATE", "DELETE"}}},
		},
		"mutate and validate": {
			admission: &customv0alpha1.CustomKindKindAdmission{Create: new(mutate), Update: new(mutate), Delete: new(validate)},
			want: &app.AdmissionCapabilities{
				Validation: &app.ValidationCapability{Operations: []app.AdmissionOperation{"CREATE", "UPDATE", "DELETE"}},
				Mutation:   &app.MutationCapability{Operations: []app.AdmissionOperation{"CREATE", "UPDATE"}},
			},
		},
		"mutate on delete": {
			admission: &customv0alpha1.CustomKindKindAdmission{Delete: new(mutate)},
			wantErr:   "spec.admission.delete can only be validate",
		},
		"unknown hook": {
			admission: &customv0alpha1.CustomKindKindAdmission{Create: new(customv0alpha1.CustomKindAdmissionHook("audit"))},
			wantErr:   `spec.admission.create must be validate or mutate, not "audit"`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			def := kindDef("stacks-1", "inventory", "Widget", "widgets")
			def.Spec.Admission = tc.admission
			kind, err := KindManifest(&def)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, kind.Admission)
		})
	}
}

func TestKindManifestSearchAndExtensions(t *testing.T) {
	def := kindDef("default", "inventory", "Widget", "widgets")
	kind, err := KindManifest(&def)
	require.NoError(t, err)
	// Unset, every endpoint keeps the manifest's default.
	assert.Nil(t, kind.Search)
	assert.Nil(t, kind.Extensions)
	assert.True(t, kind.HasSearchEndpoint())

	def.Spec.Search = &customv0alpha1.CustomKindKindSearch{Endpoint: new(false), Trash: new(false)}
	def.Spec.Extensions = &customv0alpha1.CustomKindKindExtensions{
		Provisioning: &customv0alpha1.CustomKindKindProvisioning{Enabled: new(false)},
		Ui: &customv0alpha1.CustomKindKindUI{
			Icon:        new("cube"),
			Route:       new("/a/inventory-app/widgets/{name}"),
			CreateRoute: new("/a/inventory-app/widgets/new"),
			Label:       new("widget"),
			LabelPlural: new("widgets"),
		},
	}
	kind, err = KindManifest(&def)
	require.NoError(t, err)
	assert.False(t, kind.HasSearchEndpoint())
	assert.False(t, kind.HasTrashEndpoint())
	assert.Equal(t, &app.ManifestVersionKindExtensions{
		Provisioning: &app.ManifestVersionKindProvisioning{Enabled: new(false)},
		UI: &app.ManifestVersionKindUI{
			Icon:        "cube",
			Route:       "/a/inventory-app/widgets/{name}",
			CreateRoute: "/a/inventory-app/widgets/new",
			Label:       "widget",
			LabelPlural: "widgets",
		},
	}, kind.Extensions)
}
