package kindstore

import (
	"maps"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/kube-openapi/pkg/common"
	"k8s.io/kube-openapi/pkg/validation/spec"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/logging"
)

// OpenAPIName is the key a kind's schema is published and looked up under.
func OpenAPIName(gvk schema.GroupVersionKind) string {
	return gvk.Group + "." + gvk.Version + "." + gvk.Kind
}

// LoadOpenAPIDefinitions loads schemas for all served kinds, keyed by the group
// the plugin is served under. That is not always the manifest's own group: a
// manifest that declares none is served under the plugin id, and a definition
// keyed any other way is one no kind can find. The caller decides which group that is.
func LoadOpenAPIDefinitions(ref common.ReferenceCallback, group string, manifest *app.ManifestData) map[string]common.OpenAPIDefinition {
	defs := map[string]common.OpenAPIDefinition{}
	if manifest == nil {
		return defs
	}
	for _, version := range manifest.Versions {
		if !version.Served {
			continue
		}

		prefix := group + "." + version.Name
		for _, kind := range version.Kinds {
			if kind.Schema == nil {
				continue
			}
			gvk := schema.GroupVersionKind{
				Group:   group,
				Version: version.Name,
				Kind:    kind.Kind,
			}
			k, err := kind.Schema.AsKubeOpenAPI(gvk, ref, prefix)
			if err != nil {
				logging.DefaultLogger.Error("invalid manifest kind schema; the kind will be missing from the OpenAPI spec",
					"gvk", gvk.String(), "error", err)
				continue
			}
			for name, def := range k {
				preserveOpenObjects(&def.Schema)
				k[name] = def
			}
			maps.Copy(defs, k)
		}
	}
	return defs
}

const preserveUnknownFields = "x-kubernetes-preserve-unknown-fields"

// preserveOpenObjects rewrites an open object the way it is served as a custom
// resource definition: "additionalProperties: true", or one whose schema is an
// empty object, becomes x-kubernetes-preserve-unknown-fields.
//
// The two are not the same to pruning. With additionalProperties and no schema
// for its values, pruning has nothing to check a value against and empties every
// nested object in it, while the extension keeps the value whole. app-sdk's CRD
// conversion makes this rewrite already; AsKubeOpenAPI does not, so without it a
// kind prunes and is published differently here than behind apiextensions.
func preserveOpenObjects(s *spec.Schema) {
	if s == nil {
		return
	}
	if ap := s.AdditionalProperties; ap != nil {
		open := ap.Schema == nil && ap.Allows
		if sub := ap.Schema; sub != nil {
			objectOrUntyped := len(sub.Type) == 0 || (len(sub.Type) == 1 && sub.Type[0] == "object")
			open = objectOrUntyped && len(sub.Properties) == 0 && sub.Ref.String() == "" &&
				sub.AdditionalProperties == nil && sub.Items == nil && !hasComposition(sub)
		}
		if open {
			s.AdditionalProperties = nil
			s.AddExtension(preserveUnknownFields, true)
		}
	}
	for name, sub := range s.Properties {
		preserveOpenObjects(&sub)
		s.Properties[name] = sub
	}
	if s.AdditionalProperties != nil {
		preserveOpenObjects(s.AdditionalProperties.Schema)
	}
	if s.Items != nil {
		preserveOpenObjects(s.Items.Schema)
		for i := range s.Items.Schemas {
			preserveOpenObjects(&s.Items.Schemas[i])
		}
	}
	for _, list := range [][]spec.Schema{s.AllOf, s.AnyOf, s.OneOf} {
		for i := range list {
			preserveOpenObjects(&list[i])
		}
	}
}

func hasComposition(s *spec.Schema) bool {
	return len(s.AllOf) > 0 || len(s.AnyOf) > 0 || len(s.OneOf) > 0 || s.Not != nil
}
