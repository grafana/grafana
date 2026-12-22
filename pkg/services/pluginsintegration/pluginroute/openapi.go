package pluginroute

import (
	"fmt"
	"maps"
	"strings"

	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/kube-openapi/pkg/common"
	"k8s.io/kube-openapi/pkg/spec3"
	openapiutil "k8s.io/kube-openapi/pkg/util"
	"k8s.io/kube-openapi/pkg/validation/spec"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/logging"
	sdkmanifest "github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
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
	v := b.servedVersion(schema.GroupVersion{Group: b.group, Version: version})
	if v == nil {
		return nil, fmt.Errorf("version %q is not served by %s", version, b.group)
	}
	data, err := openAPIGroup(b.group, *v)
	if err != nil {
		return nil, err
	}
	custom := map[string]bool{}
	for _, route := range parseManifestRoutes(*v, ignoreSkipped) {
		data.Versions[0].OpenAPI.Paths[route.Declared] = route.Operations
		custom["/apis/"+b.group+"/"+version+"/"+route.SpecPath] = true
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

// App SDK capabilities can differ across versions. Project only the version
// being served, and let the router supply the accepted operations.
func openAPIGroup(group string, v app.ManifestVersion) (sdkmanifest.GroupDefinition, error) {
	data := sdkmanifest.GroupDefinition{
		Group: group,
		Versions: []sdkmanifest.VersionDefinition{{
			Name: v.Name, Served: v.Served,
			OpenAPI: sdkmanifest.VersionOpenAPI{Paths: map[string]spec3.PathProps{}, Components: sdkmanifest.OpenAPIComponents(v.OpenAPI.Components)},
		}},
		Kinds: make(map[string]sdkmanifest.KindDefinition, len(v.Kinds)),
	}
	for _, k := range v.Kinds {
		entry := sdkmanifest.VersionedKindDefinition{SelectableFields: k.SelectableFields}
		if k.Schema != nil {
			raw, err := sdkmanifest.RawSchemaFromMap(k.Schema.AsOpenAPI3SchemasMap(), k.Kind)
			if err != nil {
				return data, fmt.Errorf("schema for %s: %w", k.Kind, err)
			}
			entry.Schema = raw
		}
		for _, value := range k.SecureValues {
			entry.SecureValues = append(entry.SecureValues, sdkmanifest.SecureValue(value))
		}
		kind := sdkmanifest.KindDefinition{
			Resource: k.Resource, Plural: k.Plural, FixedNames: k.FixedNames, FolderScoped: k.FolderScoped,
			Versions:     map[string]sdkmanifest.VersionedKindDefinition{v.Name: entry},
			Capabilities: sdkmanifest.KindCapabilities{Storage: (*sdkmanifest.Storage)(k.Storage), Search: (*sdkmanifest.Search)(k.Search)},
		}
		if k.Scope == "Cluster" {
			kind.ClusterScoped = &sdkmanifest.ClusterScopedKind{UserReadable: k.UserReadable}
		}
		data.Kinds[k.Kind] = kind
	}
	return data, nil
}
