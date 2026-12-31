package kindstore

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/validation"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/kube-openapi/pkg/common"
	"k8s.io/kube-openapi/pkg/validation/spec"
)

const preserveUnknownFields = "x-kubernetes-preserve-unknown-fields"

// newSchemaValidator expands refs that kube-openapi's validator cannot resolve.
func newSchemaValidator(kindSchema spec.Schema, defs map[string]common.OpenAPIDefinition) validation.SchemaValidator {
	expanded := expandSchemaRefs(schemaRoot(kindSchema), defs, map[string]bool{})
	return validation.NewSchemaValidatorFromOpenAPI(&expanded)
}

// NewSpecValidator returns a function that checks a spec against the schema a
// kind declares, as [Store] does for the objects it serves. It is for kinds
// that have their own storage.
func NewSpecValidator(kindSchema *manifest.RawSchema, gvk schema.GroupVersionKind) (func(value map[string]any) field.ErrorList, error) {
	defs := LoadOpenAPIDefinitions(spec.MustCreateRef, manifest.GroupDefinition{
		Group:    gvk.Group,
		Versions: []manifest.VersionDefinition{{Name: gvk.Version, Served: true}},
		Kinds: map[string]manifest.KindDefinition{gvk.Kind: {
			Versions: map[string]manifest.VersionedKindDefinition{gvk.Version: {Schema: kindSchema}},
		}},
	})
	def, ok := defs[OpenAPIName(gvk)]
	if !ok {
		return nil, fmt.Errorf("invalid schema for %s", gvk)
	}
	specSchema, ok := def.Schema.Properties["spec"]
	if !ok {
		return nil, fmt.Errorf("the schema of %s has no spec", gvk)
	}
	expanded := expandSchemaRefs(specSchema, defs, map[string]bool{})
	validator := validation.NewSchemaValidatorFromOpenAPI(&expanded)
	return func(value map[string]any) field.ErrorList {
		return validation.ValidateCustomResource(field.NewPath("spec"), value, validator)
	}, nil
}

// schemaRoot drops the fields the API server owns from a kind's schema.
//
// A manifest kind's schema describes metadata as a ref to ObjectMeta, which no
// caller here can resolve: the validator would reject every object against the
// empty schema the ref expands to, and the structural schema would refuse a
// property with no type at all. The API server validates these three itself, and
// pruning leaves them alone at the resource root.
func schemaRoot(kindSchema spec.Schema) spec.Schema {
	root := kindSchema
	root.Properties = maps.Clone(kindSchema.Properties)
	root.Required = slices.Clone(kindSchema.Required)
	for _, name := range []string{"metadata", "kind", "apiVersion"} {
		delete(root.Properties, name)
		root.Required = slices.DeleteFunc(root.Required, func(r string) bool { return r == name })
	}
	return root
}

// expandSchemaRefs replaces refs with definitions. Cycles become permissive schemas.
func expandSchemaRefs(s spec.Schema, defs map[string]common.OpenAPIDefinition, expanding map[string]bool) spec.Schema {
	if ref := s.Ref.String(); ref != "" {
		def, ok := defs[ref]
		if !ok || expanding[ref] {
			return spec.Schema{}
		}
		expanding[ref] = true
		out := expandSchemaRefs(def.Schema, defs, expanding)
		delete(expanding, ref)
		return out
	}

	out := s
	out.Definitions = nil // never consulted by the validator
	if len(s.Properties) > 0 {
		out.Properties = make(map[string]spec.Schema, len(s.Properties))
		for k, v := range s.Properties {
			out.Properties[k] = expandSchemaRefs(v, defs, expanding)
		}
	}
	// Open maps keep additionalProperties in discovery for clients. The server
	// accepts arbitrary values here, matching the CRD schema.
	if hasOpenMapValues(s) {
		out.AdditionalProperties = nil
	} else if s.AdditionalProperties != nil && s.AdditionalProperties.Schema != nil {
		ap := *s.AdditionalProperties
		sub := expandSchemaRefs(*ap.Schema, defs, expanding)
		ap.Schema = &sub
		out.AdditionalProperties = &ap
	}
	if s.AdditionalItems != nil && s.AdditionalItems.Schema != nil {
		ai := *s.AdditionalItems
		sub := expandSchemaRefs(*ai.Schema, defs, expanding)
		ai.Schema = &sub
		out.AdditionalItems = &ai
	}
	if s.Items != nil {
		items := *s.Items
		if items.Schema != nil {
			sub := expandSchemaRefs(*items.Schema, defs, expanding)
			items.Schema = &sub
		}
		if len(items.Schemas) > 0 {
			items.Schemas = expandSchemaSlice(items.Schemas, defs, expanding)
		}
		out.Items = &items
	}
	out.AllOf = expandSchemaSlice(s.AllOf, defs, expanding)
	out.AnyOf = expandSchemaSlice(s.AnyOf, defs, expanding)
	out.OneOf = expandSchemaSlice(s.OneOf, defs, expanding)
	if s.Not != nil {
		sub := expandSchemaRefs(*s.Not, defs, expanding)
		out.Not = &sub
	}
	return out
}

// hasOpenMapValues recognizes true, {}, and {"type":"object"} when the
// schema marks the map open. Maps with value constraints retain their schema.
func hasOpenMapValues(s spec.Schema) bool {
	ap := s.AdditionalProperties
	preserve, _ := s.Extensions[preserveUnknownFields].(bool)
	if ap == nil || !preserve {
		return false
	}
	if ap.Schema == nil {
		return ap.Allows
	}
	value := *ap.Schema
	if len(value.Type) > 0 && !slices.Equal(value.Type, []string{"object"}) {
		return false
	}
	value.Type = nil
	// Opaque metadata must not turn an open map into a constrained value schema.
	value.Extensions = maps.Clone(value.Extensions)
	for name := range value.Extensions {
		if len(name) > len("x-") && strings.HasPrefix(name, "x-") &&
			!strings.HasPrefix(name, "x-kubernetes-") && !strings.HasPrefix(name, "x-grafana-") {
			delete(value.Extensions, name)
		}
	}
	if len(value.Extensions) == 0 {
		value.Extensions = nil
	}
	return isEmptySchema(value)
}

func expandSchemaSlice(in []spec.Schema, defs map[string]common.OpenAPIDefinition, expanding map[string]bool) []spec.Schema {
	if len(in) == 0 {
		return in
	}
	out := make([]spec.Schema, len(in))
	for i, v := range in {
		out[i] = expandSchemaRefs(v, defs, expanding)
	}
	return out
}
