package pluginroute

import (
	"fmt"
	"maps"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	sdkopenapi "github.com/grafana/grafana-plugin-sdk-go/v3/openapi"
	"github.com/grafana/grafana-plugin-sdk-go/v3/routes"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/services/apiserver/kindstore"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/kube-openapi/pkg/common"
	"k8s.io/kube-openapi/pkg/spec3"
	openapiutil "k8s.io/kube-openapi/pkg/util"
	"k8s.io/kube-openapi/pkg/validation/spec"
)

func (b *manifestBuilder) GetOpenAPIDefinitions() common.GetOpenAPIDefinitions {
	return func(ref common.ReferenceCallback) map[string]common.OpenAPIDefinition {
		base := apppluginV0.GetOpenAPIDefinitions(ref)
		maps.Copy(base, kindstore.LoadOpenAPIDefinitions(ref, b.group))

		// The route builder needs models for the unstructured Go types.
		base[openapiutil.GetCanonicalTypeName(unstructured.Unstructured{})] = b.unstructuredOpenAPIDefinition("")
		base[openapiutil.GetCanonicalTypeName(unstructured.UnstructuredList{})] = b.unstructuredOpenAPIDefinition("List")
		return base
	}
}

// unstructuredOpenAPIDefinition identifies kinds sharing a generic route model.
func (b *manifestBuilder) unstructuredOpenAPIDefinition(kindSuffix string) common.OpenAPIDefinition {
	s := spec.Schema{SchemaProps: spec.SchemaProps{Type: []string{"object"}}}
	gvks := []any{}
	for _, version := range b.group.Versions {
		if !version.Served {
			continue
		}
		for _, kind := range b.group.KindNamesForVersion(version.Name) {
			gvks = append(gvks, map[string]any{
				"group":   b.group.Group,
				"version": version.Name,
				"kind":    kind + kindSuffix,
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
		if version, ok := strings.CutPrefix(oas.Info.Title, b.group.Group+"/"); ok && version != "" {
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
	v := b.servedVersion(schema.GroupVersion{Group: b.group.Group, Version: version})
	if v == nil {
		return nil, fmt.Errorf("version %q is not served by %s", version, b.group.Group)
	}
	data := openAPIGroup(b.group, *v)
	custom := map[string]bool{}
	for _, route := range parseManifestRoutes(b.group, version, ignoreSkipped) {
		data.Versions[0].OpenAPI.Paths[route.Declared] = route.Operations
		custom["/apis/"+b.group.Group+"/"+version+"/"+route.SpecPath] = true
	}
	info := b.opts.PluginInfo
	doc, err := BuildGroupOpenAPI(&data, version, sdkopenapi.BuildOptions{
		PluginID:        b.pluginID,
		PluginVersion:   info.Version,
		PluginBuildTime: info.Build.Time,
		Description:     info.Description,
		BuildVersion:    b.opts.BuildVersion,
		ReportRouteProblem: func(p routes.Problem) {
			logger.Warn("skipping manifest route in OpenAPI",
				"group", b.group.Group, "version", p.Version, "path", p.Path, "method", p.Method, "reason", p.Reason)
		},
	})
	if err != nil {
		return nil, fmt.Errorf("build OpenAPI for %s/%s: %w", b.group.Group, version, err)
	}
	if installed != nil {
		maps.DeleteFunc(doc.Paths.Paths, func(path string, _ *spec3.Path) bool {
			return installed[path] == nil && !custom[path]
		})
	}
	return doc, nil
}

// BuildGroupOpenAPI adapts the SDK contract for both the router and the CLI.
// The SDK still generates a namespaced list-keys path that Grafana never mounts.
func BuildGroupOpenAPI(group *manifest.GroupDefinition, version string, opts sdkopenapi.BuildOptions) (*spec3.OpenAPI, error) {
	doc, err := sdkopenapi.Build(group, version, opts)
	if err != nil {
		return nil, err
	}
	prefix := "/apis/" + group.Group + "/" + version + "/" + routes.NamespacedPrefix + "/"
	for _, name := range group.KindNamesForVersion(version) {
		kind := group.Kinds[name]
		if kind.ClusterScoped == nil && kind.Capabilities.HasListKeysEndpoint() {
			delete(doc.Paths.Paths, prefix+kind.Resource+"/"+utils.ListKeysPathSegment)
		}
	}
	return doc, nil
}

// openAPIGroup is the part of group that the SDK describes for one served
// version: its kinds' storage, without the kind routes, health checks or hooks
// this handler serves differently or not at all. The router supplies the
// version's accepted routes.
func openAPIGroup(group manifest.GroupDefinition, v manifest.VersionDefinition) manifest.GroupDefinition {
	data := manifest.GroupDefinition{
		Group: group.Group,
		Versions: []manifest.VersionDefinition{{
			Name: v.Name, Served: v.Served,
			OpenAPI: manifest.VersionOpenAPI{Paths: map[string]spec3.PathProps{}, Components: v.OpenAPI.Components},
		}},
		Kinds: map[string]manifest.KindDefinition{},
	}
	for _, name := range group.KindNamesForVersion(v.Name) {
		k := group.Kinds[name]
		entry := k.Versions[v.Name]
		data.Kinds[name] = manifest.KindDefinition{
			Resource: k.Resource, FixedNames: k.FixedNames, FolderScoped: k.FolderScoped,
			ClusterScoped: k.ClusterScoped,
			Versions: map[string]manifest.VersionedKindDefinition{v.Name: {
				Schema: entry.Schema, SecureValues: entry.SecureValues, SelectableFields: entry.SelectableFields,
			}},
			Capabilities: manifest.KindCapabilities{Storage: k.Capabilities.Storage, Search: k.Capabilities.Search},
		}
	}
	return data
}
