package kindstore

import (
	"encoding/json"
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
			// The SDK drops behavioral Kubernetes extensions during OpenAPI conversion.
			// Restore the CRD schema markers before validation and field management consume it.
			data, err := json.Marshal(kind.Schema.AsOpenAPI3SchemasMap())
			var sources map[string]spec.Schema
			if err == nil {
				err = json.Unmarshal(data, &sources)
			}
			if err != nil {
				logging.DefaultLogger.Warn("could not restore merge markers; using the SDK schema", "gvk", gvk.String(), "error", err)
				maps.Copy(defs, k)
				continue
			}
			nameForRef := app.KubeOpenAPIReferenceReplacerFunc(prefix, gvk)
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
