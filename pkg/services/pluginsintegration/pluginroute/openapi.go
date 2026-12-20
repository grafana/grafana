package pluginroute

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/kube-openapi/pkg/common"
	"k8s.io/kube-openapi/pkg/spec3"
	openapiutil "k8s.io/kube-openapi/pkg/util"
	"k8s.io/kube-openapi/pkg/validation/spec"

	"github.com/grafana/grafana-app-sdk/logging"
	sdkapp "github.com/grafana/grafana-plugin-sdk-go/v3/app"
	sdkopenapi "github.com/grafana/grafana-plugin-sdk-go/v3/openapi"
	sdkroutes "github.com/grafana/grafana-plugin-sdk-go/v3/routes"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/services/apiserver/kindstore"
)

func (b *manifestBuilder) GetOpenAPIDefinitions() common.GetOpenAPIDefinitions {
	return func(ref common.ReferenceCallback) map[string]common.OpenAPIDefinition {
		base := apppluginV0.GetOpenAPIDefinitions(ref)
		if b.manifest != nil {
			maps.Copy(base, kindstore.LoadOpenAPIDefinitions(ref, b.group, b.manifest))

			// The route builder needs models for the unstructured Go types.
			base[openapiutil.GetCanonicalTypeName(unstructured.Unstructured{})] = b.unstructuredOpenAPIDefinition("")
			base[openapiutil.GetCanonicalTypeName(unstructured.UnstructuredList{})] = b.unstructuredOpenAPIDefinition("List")
		}
		return base
	}
}

// unstructuredOpenAPIDefinition identifies kinds sharing a generic route model.
func (b *manifestBuilder) unstructuredOpenAPIDefinition(kindSuffix string) common.OpenAPIDefinition {
	s := spec.Schema{SchemaProps: spec.SchemaProps{Type: []string{"object"}}}
	gvks := []any{}
	for _, version := range b.manifest.Versions {
		if !version.Served {
			continue
		}
		for _, kind := range version.Kinds {
			gvks = append(gvks, map[string]any{
				"group":   b.group,
				"version": version.Name,
				"kind":    kind.Kind + kindSuffix,
			})
		}
	}
	if len(gvks) > 0 {
		s.AddExtension("x-kubernetes-group-version-kind", gvks)
	}

	return common.OpenAPIDefinition{
		Schema: s,
		Dependencies: []string{
			v1.ObjectMeta{}.OpenAPIModelName(),
			v1.ListMeta{}.OpenAPIModelName(),
		},
	}
}

// specVersion reads the group version from the title set by the API builder.
func (b *manifestBuilder) specVersion(oas *spec3.OpenAPI) string {
	if oas.Info != nil {
		if version, ok := strings.CutPrefix(oas.Info.Title, b.group+"/"); ok && version != "" {
			return version
		}
	}
	return apppluginV0.VERSION
}

func (b *manifestBuilder) PostProcessOpenAPI(oas *spec3.OpenAPI) (*spec3.OpenAPI, error) {
	return b.buildOpenAPI(b.specVersion(oas), oas.Paths.Paths)
}

// The SDK describes every eligible built-in endpoint. The live server publishes
// only installed paths plus the custom routes mounted outside the API server.
// A nil installed map selects the full offline contract.
func (b *manifestBuilder) buildOpenAPI(version string, installed map[string]*spec3.Path) (*spec3.OpenAPI, error) {
	// The app SDK and plugin SDK share the manifest wire format. Filter custom
	// operations before conversion so the document follows routeMux's policy.
	manifest := *b.manifest
	// APIGroup already selected the version. Avoid reordering it again in
	// SDK alpha.3, which loses a preferred version in the middle of the list.
	manifest.PreferredVersion = ""
	manifest.Versions = slices.Clone(manifest.Versions)
	custom := map[string]bool{}
	for i, v := range manifest.Versions {
		paths := map[string]spec3.PathProps{}
		if v.Name == version {
			for _, route := range parseManifestRoutes(v, ignoreSkipped) {
				// SDK alpha.3 can drop empty operations during its JSON copy.
				// Apply the SDK's operationId rule before handing it the paths.
				ops := sdkroutes.Operations(&route.Operations)
				for method, op := range ops {
					if strings.TrimSpace(op.OperationId) == "" {
						logging.DefaultLogger.Warn("skipping manifest operation without operationId in OpenAPI",
							"group", b.group, "version", version, "path", route.Declared, "method", method)
						route.Operations = withoutOperation(route.Operations, method)
					}
				}
				if len(sdkroutes.Operations(&route.Operations)) == 0 {
					continue
				}
				paths[route.Declared] = route.Operations
				custom["/apis/"+b.group+"/"+version+"/"+route.SpecPath] = true
			}
		}
		manifest.Versions[i].OpenAPI.Paths = paths
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		return nil, fmt.Errorf("encode app manifest: %w", err)
	}
	var data sdkapp.ManifestData
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("decode plugin SDK manifest: %w", err)
	}

	info := b.opts.PluginInfo
	doc, err := sdkopenapi.Build(&data, version, sdkopenapi.BuildOptions{
		PluginID:        b.pluginID,
		PluginVersion:   info.Version,
		PluginBuildTime: info.Build.Time,
		Description:     info.Description,
		BuildVersion:    b.opts.BuildVersion,
		ReportRouteProblem: func(p sdkroutes.Problem) {
			logging.DefaultLogger.Warn("skipping manifest route in OpenAPI",
				"group", b.group, "version", p.Version, "path", p.Path, "method", p.Method, "reason", p.Reason)
		},
	})
	if err != nil {
		return nil, fmt.Errorf("build OpenAPI for %s/%s: %w", b.group, version, err)
	}
	if installed != nil {
		maps.DeleteFunc(doc.Paths.Paths, func(path string, _ *spec3.Path) bool {
			return installed[path] == nil && !custom[path]
		})
	}
	return doc, nil
}
