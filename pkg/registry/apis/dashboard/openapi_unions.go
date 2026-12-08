package dashboard

import (
	"sort"
	"strings"

	"k8s.io/kube-openapi/pkg/spec3"
	"k8s.io/kube-openapi/pkg/validation/spec"
)

// The Go representation of a dashboard union has one pointer per variant,
// but MarshalJSON writes the selected variant directly. Limit the correction
// to published OpenAPI v3, without mutating schemas used for field management.
func publishDashboardUnions(doc *spec3.OpenAPI) {
	if doc.Components == nil {
		return
	}
	const prefix = "com.github.grafana.grafana.apps.dashboard.pkg.apis.dashboard."
	const refPrefix = "#/components/schemas/"
	for name, union := range doc.Components.Schemas {
		if union == nil || !strings.HasPrefix(name, prefix) || len(union.Properties) < 2 || len(union.Required) > 0 || len(union.OneOf) > 0 {
			continue
		}
		pkg := name[:strings.LastIndexByte(name, '.')+1]
		short := strings.TrimPrefix(name, pkg)
		switch strings.TrimSuffix(strings.TrimPrefix(pkg, prefix), ".") {
		case "v2alpha1", "v2beta1", "v2":
		default:
			continue
		}
		// Variable options contain either one string or multiple strings.
		// Leaving this wrapper intact rejects even a valid CustomVariable.
		if short == "DashboardStringOrArrayOfString" {
			scalar, scalarOK := union.Properties["String"]
			array, arrayOK := union.Properties["ArrayOfString"]
			if scalarOK && arrayOK && len(union.Properties) == 2 && scalar.Type.Contains("string") && array.Type.Contains("array") {
				out := *union
				out.Type = nil
				out.Properties = nil
				out.OneOf = []spec.Schema{scalar, array}
				doc.Components.Schemas[name] = &out
			}
			continue
		}
		if short != "VariableSpec" && !strings.Contains(short, "KindOr") {
			continue
		}
		keys := make([]string, 0, len(union.Properties))
		for key, field := range union.Properties {
			target, ok := strings.CutPrefix(field.Ref.String(), refPrefix+pkg)
			member := doc.Components.Schemas[pkg+target]
			if !ok || !strings.HasSuffix(key, "Kind") || !strings.HasSuffix(target, key) || member == nil || !member.Properties["kind"].Type.Contains("string") {
				break
			}
			keys = append(keys, key)
		}
		if len(keys) != len(union.Properties) {
			continue
		}
		sort.Strings(keys)
		out := *union
		out.Properties = nil
		for _, key := range keys {
			kind := strings.TrimSuffix(key, "Kind")
			switch key {
			case "V2PanelKind":
				kind = "Panel"
			case "MarkdownCellContentKind":
				kind = "Markdown"
			case "CodeCellContentKind":
				kind = "Code"
			}
			// Several variants have overlapping fields. Require the wire
			// discriminator on each branch to keep oneOf unambiguous.
			tag := spec.Schema{SchemaProps: spec.SchemaProps{
				Type:     []string{"object"},
				Required: []string{"kind"},
				Properties: map[string]spec.Schema{
					"kind": {SchemaProps: spec.SchemaProps{Type: []string{"string"}, Enum: []interface{}{kind}}},
				},
			}}
			out.OneOf = append(out.OneOf, spec.Schema{SchemaProps: spec.SchemaProps{AllOf: []spec.Schema{union.Properties[key], tag}}})
		}
		doc.Components.Schemas[name] = &out
	}
}
