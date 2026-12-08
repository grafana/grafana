package dashboard

import (
	"testing"

	"k8s.io/kube-openapi/pkg/spec3"
	"k8s.io/kube-openapi/pkg/validation/spec"
)

func TestPublishDashboardUnions(t *testing.T) {
	const prefix = "com.github.grafana.grafana.apps.dashboard.pkg.apis.dashboard.v2."
	const key = prefix + "VariableSpec"
	props := map[string]spec.Schema{}
	schemas := map[string]*spec.Schema{}
	for _, variant := range []string{"TextVariableKind", "SwitchVariableKind"} {
		target := prefix + "Dashboard" + variant
		props[variant] = *spec.RefSchema("#/components/schemas/" + target)
		schemas[target] = &spec.Schema{SchemaProps: spec.SchemaProps{Properties: map[string]spec.Schema{"kind": *spec.StringProperty()}}}
	}
	original := &spec.Schema{SchemaProps: spec.SchemaProps{Type: []string{"object"}, Properties: props}}
	schemas[key] = original
	schemas["unrelated.VariableSpec"] = original
	doc := &spec3.OpenAPI{Components: &spec3.Components{Schemas: schemas}}
	publishDashboardUnions(doc)
	publishDashboardUnions(doc)
	got := schemas[key]
	if len(got.OneOf) != 2 || len(got.Properties) != 0 || len(original.Properties) != 2 || schemas["unrelated.VariableSpec"] != original {
		t.Fatal("incorrect union replacement")
	}
	for i, want := range []string{"SwitchVariable", "TextVariable"} {
		branch := got.OneOf[i].AllOf
		if len(branch) != 2 || branch[0].Ref.String() != "#/components/schemas/"+prefix+"Dashboard"+want+"Kind" {
			t.Fatalf("wrong reference for %s", want)
		}
		tag := branch[1]
		values := tag.Properties["kind"].Enum
		if len(tag.Required) != 1 || tag.Required[0] != "kind" || len(values) != 1 || values[0] != want {
			t.Fatalf("wrong discriminator for %s", want)
		}
	}
}
func TestPublishVariableOptionValues(t *testing.T) {
	const name = "com.github.grafana.grafana.apps.dashboard.pkg.apis.dashboard.v2.DashboardStringOrArrayOfString"
	original := &spec.Schema{SchemaProps: spec.SchemaProps{
		Type: []string{"object"},
		Properties: map[string]spec.Schema{
			"String":        *spec.StringProperty(),
			"ArrayOfString": *spec.ArrayProperty(spec.StringProperty()),
		},
	}}
	schemas := map[string]*spec.Schema{name: original}
	publishDashboardUnions(&spec3.OpenAPI{Components: &spec3.Components{Schemas: schemas}})
	got := schemas[name]
	if len(got.Properties) != 0 || len(got.Type) != 0 || len(got.OneOf) != 2 {
		t.Fatalf("expected a string or array instead of an object: %#v", got)
	}
	if !got.OneOf[0].Type.Contains("string") || !got.OneOf[1].Type.Contains("array") || !got.OneOf[1].Items.Schema.Type.Contains("string") {
		t.Fatal("unexpected variable option value types")
	}
	if len(original.Properties) != 2 || !original.Type.Contains("object") {
		t.Fatal("mutated shared definition")
	}
}
