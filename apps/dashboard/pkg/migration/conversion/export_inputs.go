package conversion

import (
	"context"
	"strings"

	"github.com/grafana/grafana/apps/dashboard/pkg/migration/schemaversion"
)

const expressionDatasourceType = "__expr__"

// resolveExportInputs substitutes the ${NAME} placeholders produced by the
// classic "Export for sharing externally" flow with values derived from the
// dashboard's top-level __inputs section.
//
// Those exports are import templates: the exporter moves each constant variable's
// value into __inputs and replaces datasource uids and the constant variable's
// query/current with "${DS_<NAME>}" and "${VAR_<NAME>}" placeholders, expecting the
// import API to resolve them. A template written through any other path
// (Terraform's grafana_dashboard resource, provisioning, a direct POST) is stored
// verbatim as v0alpha1 with __inputs intact. The placeholders must therefore be
// resolved here, when the raw v0 spec is canonicalized to v1, before the schema
// migration drops __inputs and the inputs are no longer recoverable.
//
// Constant inputs resolve to their embedded value. A datasource input resolves to
// the namespace's only datasource of the input's plugin type, the same choice the
// import UI has when there is nothing to pick from. With none or several of that
// type the placeholder is kept, so the dashboard reports a missing datasource
// instead of silently querying one the author never chose. Expression inputs
// resolve to the expression datasource, as the import API does. __elements (library
// panels) would need a library-element resource recreated (a side effect) and stay
// out of scope.
func resolveExportInputs(ctx context.Context, dash map[string]interface{}, dsIndexProvider schemaversion.DataSourceIndexProvider) {
	inputs, ok := dash["__inputs"].([]interface{})
	if !ok || len(inputs) == 0 {
		return
	}

	var dsIndex *schemaversion.DatasourceIndex
	replacements := map[string]string{}
	for _, raw := range inputs {
		input, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		name, _ := input["name"].(string)
		if name == "" {
			continue
		}
		switch input["type"] {
		case "constant":
			if value, ok := input["value"].(string); ok {
				replacements["${"+name+"}"] = value
			}
		case "datasource":
			pluginID, _ := input["pluginId"].(string)
			if pluginID == expressionDatasourceType {
				replacements["${"+name+"}"] = expressionDatasourceType
				continue
			}
			if dsIndex == nil && dsIndexProvider != nil {
				dsIndex = dsIndexProvider.Index(ctx)
			}
			if uid, ok := onlyDatasourceOfType(dsIndex, pluginID); ok {
				replacements["${"+name+"}"] = uid
			}
		}
	}
	if len(replacements) == 0 {
		return
	}

	for key, child := range dash {
		// the input definitions themselves keep their placeholder-free values
		if key == "__inputs" {
			continue
		}
		dash[key] = substituteExportPlaceholders(child, replacements)
	}
}

func onlyDatasourceOfType(index *schemaversion.DatasourceIndex, pluginID string) (string, bool) {
	if index == nil || pluginID == "" {
		return "", false
	}
	uid := ""
	for _, ds := range index.ByUID {
		if ds.Type != pluginID {
			continue
		}
		if uid != "" {
			return "", false
		}
		uid = ds.UID
	}
	return uid, uid != ""
}

func substituteExportPlaceholders(node interface{}, replacements map[string]string) interface{} {
	switch v := node.(type) {
	case string:
		for placeholder, value := range replacements {
			v = strings.ReplaceAll(v, placeholder, value)
		}
		return v
	case map[string]interface{}:
		for key, child := range v {
			v[key] = substituteExportPlaceholders(child, replacements)
		}
		return v
	case []interface{}:
		for i, child := range v {
			v[i] = substituteExportPlaceholders(child, replacements)
		}
		return v
	default:
		return node
	}
}
