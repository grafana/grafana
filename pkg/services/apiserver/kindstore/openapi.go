package kindstore

import (
	"encoding/json"
	"maps"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/kube-openapi/pkg/common"
	"k8s.io/kube-openapi/pkg/validation/spec"

	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	sdkopenapi "github.com/grafana/grafana-plugin-sdk-go/v3/openapi"
)

// OpenAPIName is the key a kind's schema is published and looked up under.
func OpenAPIName(gvk schema.GroupVersionKind) string {
	return gvk.Group + "." + gvk.Version + "." + gvk.Kind
}

// LoadOpenAPIDefinitions loads the schemas of the kinds in every version the
// group serves. A version that rewrites to another serves that one's kinds,
// which are loaded under the other version.
func LoadOpenAPIDefinitions(ref common.ReferenceCallback, group manifest.GroupDefinition) map[string]common.OpenAPIDefinition {
	defs := map[string]common.OpenAPIDefinition{}
	for _, version := range group.Versions {
		if !version.Served || version.Rewrite != "" {
			continue
		}

		prefix := group.Group + "." + version.Name
		for _, name := range group.KindNamesForVersion(version.Name) {
			kindSchema := group.Kinds[name].Versions[version.Name].Schema
			if kindSchema == nil {
				continue
			}
			gvk := schema.GroupVersionKind{
				Group:   group.Group,
				Version: version.Name,
				Kind:    name,
			}
			k, err := sdkopenapi.KubeDefinitions(kindSchema, gvk, ref, prefix)
			if err != nil {
				logger.Error("invalid manifest kind schema; the kind will be missing from the OpenAPI spec",
					"gvk", gvk.String(), "error", err)
				continue
			}
			// The SDK drops behavioral Kubernetes extensions during OpenAPI conversion.
			// Restore the CRD schema markers before validation and field management consume it.
			data, err := json.Marshal(kindSchema.AsOpenAPI3SchemasMap())
			var sources map[string]spec.Schema
			if err == nil {
				err = json.Unmarshal(data, &sources)
			}
			if err != nil {
				logger.Warn("could not restore merge markers; using the SDK schema", "gvk", gvk.String(), "error", err)
				maps.Copy(defs, k)
				continue
			}
			nameForRef := manifest.KubeOpenAPIReferenceReplacerFunc(prefix, gvk)
			for name, source := range sources {
				target := nameForRef(name)
				if _, ok := k[target]; !ok {
					target = OpenAPIName(gvk)
				}
				definition := k[target]
				copyMergeExtensions(&definition.Schema, &source)
				k[target] = definition
			}
			maps.Copy(defs, k)
		}
	}
	return defs
}

func copyMergeExtensions(dst, src *spec.Schema) {
	if dst == nil || src == nil {
		return
	}
	for _, name := range []string{"x-kubernetes-list-type", "x-kubernetes-list-map-keys", "x-kubernetes-map-type", "x-kubernetes-preserve-unknown-fields", "x-kubernetes-embedded-resource", "x-kubernetes-int-or-string"} {
		if value, ok := src.Extensions[name]; ok {
			dst.AddExtension(name, value)
		}
	}
	for name, source := range src.Properties {
		if target, ok := dst.Properties[name]; ok {
			copyMergeExtensions(&target, &source)
			dst.Properties[name] = target
		}
	}
	if src.Items != nil && dst.Items != nil {
		copyMergeExtensions(dst.Items.Schema, src.Items.Schema)
	}
	if src.AdditionalProperties != nil && dst.AdditionalProperties != nil {
		copyMergeExtensions(dst.AdditionalProperties.Schema, src.AdditionalProperties.Schema)
	}
	for _, pair := range [][2][]spec.Schema{{dst.AllOf, src.AllOf}, {dst.AnyOf, src.AnyOf}, {dst.OneOf, src.OneOf}} {
		for i := range min(len(pair[0]), len(pair[1])) {
			copyMergeExtensions(&pair[0][i], &pair[1][i])
		}
	}
	copyMergeExtensions(dst.Not, src.Not)
}
