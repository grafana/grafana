package pluginroute

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/require"
	"k8s.io/kube-openapi/pkg/spec3"

	sdkmanifest "github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana/pkg/plugins"
)

func TestBuildOpenAPI(t *testing.T) {
	oas, err := BuildOpenAPI("example-app", offlineManifest(t), "v1alpha1", OpenAPIOptions{
		PluginInfo:   plugins.Info{Description: "An example"},
		BuildVersion: "12.3.4",
	})
	require.NoError(t, err)

	require.Equal(t, "example.ext.grafana.app/v1alpha1", oas.Info.Title)
	require.Equal(t, "12.3.4", oas.Info.Version)
	require.Equal(t, "An example", oas.Info.Description)
	raw, err := json.Marshal(oas)
	require.NoError(t, err)
	_, err = openapi3.NewLoader().LoadFromData(raw)
	require.NoError(t, err, "all schema references must resolve without settings")

	root := "/apis/example.ext.grafana.app/v1alpha1/"
	require.Equal(t, []string{
		root,
		// The kind, from resource storage.
		root + "namespaces/{namespace}/testkinds",
		// The routes the manifest declares, plus the generic ones. list-keys is the
		// only generic route mounted at both scopes.
		root + "namespaces/{namespace}/testkinds/list-keys",
		root + "namespaces/{namespace}/testkinds/search",
		root + "namespaces/{namespace}/testkinds/{name}",
		root + "namespaces/{namespace}/testkinds/{name}/reload",
		root + "testkinds/list-keys",
	}, slices.Sorted(maps.Keys(oas.Paths.Paths)), "paths should not include the watch or all-namespace routes the server hides")

	// The kind's schema, and the list wrapper around it, are the response types.
	kind := "example.ext.grafana.app.v1alpha1.TestKind"
	require.Contains(t, oas.Components.Schemas, kind)
	require.Contains(t, oas.Components.Schemas, kind+"List")
	require.Equal(t, "#/components/schemas/"+kind+"List",
		responseRef(t, oas.Paths.Paths[root+"namespaces/{namespace}/testkinds"].Get))
	require.Equal(t, "#/components/schemas/"+kind,
		responseRef(t, oas.Paths.Paths[root+"namespaces/{namespace}/testkinds/{name}"].Get))
}

func TestBuildOpenAPIHybridRoute(t *testing.T) {
	manifest := offlineManifest(t)
	hybrid, endpoint := true, false
	editKind(&manifest, "TestKind", func(k *sdkmanifest.KindDefinition) {
		k.Capabilities.Search = &sdkmanifest.Search{Endpoint: &endpoint, Hybrid: &hybrid}
	})
	oas, err := BuildOpenAPI("example-app", manifest, "v1alpha1", OpenAPIOptions{})
	require.NoError(t, err)

	root := "/apis/example.ext.grafana.app/v1alpha1/namespaces/{namespace}/testkinds"
	require.NotContains(t, oas.Paths.Paths, root+"/search")
	route, ok := oas.Paths.Paths[root+"/search/hybrid"]
	require.True(t, ok)
	require.NotNil(t, route.Post)
	require.Contains(t, responseRef(t, route.Post), "HybridSearchResults")

	raw, err := json.Marshal(oas)
	require.NoError(t, err)
	_, err = openapi3.NewLoader().LoadFromData(raw)
	require.NoError(t, err, "hybrid request and response schemas must resolve")
}

func TestBuildOpenAPIVersionSelection(t *testing.T) {
	t.Run("no version renders the preferred one", func(t *testing.T) {
		oas, err := BuildOpenAPI("example-app", offlineManifest(t), "", OpenAPIOptions{})
		require.NoError(t, err)
		require.Equal(t, "example.ext.grafana.app/v1alpha1", oas.Info.Title)
	})

	t.Run("an unserved version is refused", func(t *testing.T) {
		_, err := BuildOpenAPI("example-app", offlineManifest(t), "v9", OpenAPIOptions{})
		require.ErrorContains(t, err, `does not serve version "v9"`)
	})

	// Settings are never part of a manifest's API.
	t.Run("the settings version is refused", func(t *testing.T) {
		_, err := BuildOpenAPI("example-app", offlineManifest(t), "v0alpha1", OpenAPIOptions{})
		require.ErrorContains(t, err, `does not serve version "v0alpha1"`)
	})

	t.Run("a manifest without served versions is refused", func(t *testing.T) {
		manifest := offlineManifest(t)
		manifest.Versions[0].Served = false
		for _, version := range []string{"", "v1alpha1"} {
			_, err := BuildOpenAPI("example-app", manifest, version, OpenAPIOptions{})
			require.ErrorContains(t, err, "no served versions")
		}
	})

	t.Run("a manifest the handler refuses is reported", func(t *testing.T) {
		group := renamedKind(offlineManifest(t), "Status")
		_, err := BuildOpenAPI("example-app", group, "", OpenAPIOptions{})
		require.ErrorContains(t, err, "reserved kind name")
	})

	t.Run("an invalid manifest is refused", func(t *testing.T) {
		manifest := offlineManifest(t)
		manifest.Group = "Bad_Group.example.com"
		_, err := BuildOpenAPI("example-app", manifest, "", OpenAPIOptions{})
		require.ErrorContains(t, err, "invalid manifest group")
	})
}

func TestServedVersions(t *testing.T) {
	manifest := offlineManifest(t)
	manifest.Versions = append(manifest.Versions,
		sdkmanifest.VersionDefinition{Name: "v2alpha1", Served: true},
		sdkmanifest.VersionDefinition{Name: "v0alpha1", Served: false})
	require.Equal(t, []string{"v1alpha1", "v2alpha1"}, ServedVersions(manifest), "preferred version first, unserved left out")
	require.Empty(t, ServedVersions(sdkmanifest.GroupDefinition{}))
}

// responseRef returns the schema an operation's 200 response refers to.
func responseRef(t *testing.T, op *spec3.Operation) string {
	t.Helper()

	require.NotNil(t, op)
	content := op.Responses.StatusCodeResponses[200].Content["application/json"]
	require.NotNil(t, content)
	return content.Schema.Ref.String()
}

func offlineManifest(t *testing.T) sdkmanifest.GroupDefinition {
	t.Helper()

	schema := testVersionSchema(t, `{
		"TestKind":{"type":"object","properties":{"spec":{"$ref":"#/components/schemas/spec"}},"required":["spec"]},
		"spec":{"type":"object","additionalProperties":false,"properties":{"testField":{"type":"string"}},"required":["testField"]}
	}`)

	return sdkmanifest.GroupDefinition{
		Group:            "example.ext.grafana.app",
		PreferredVersion: "v1alpha1",
		Versions: []sdkmanifest.VersionDefinition{{
			Name:   "v1alpha1",
			Served: true,
			OpenAPI: sdkmanifest.VersionOpenAPI{Paths: map[string]spec3.PathProps{
				"/namespaces/{namespace}/testkinds/{name}/reload": {Post: &spec3.Operation{OperationProps: spec3.OperationProps{
					OperationId: "reloadTestKind",
					Responses: &spec3.Responses{ResponsesProps: spec3.ResponsesProps{
						Default: &spec3.Response{ResponseProps: spec3.ResponseProps{Description: "OK"}},
					}},
				}}},
			}},
		}},
		Kinds: map[string]sdkmanifest.KindDefinition{
			"TestKind": {
				Resource: "testkinds",
				Plural:   "TestKinds",
				Versions: inVersions(sdkmanifest.VersionedKindDefinition{
					Schema: schema,
					// Declared search fields are what enrol a kind in the
					// generic search endpoint.
					SearchFields: []sdkmanifest.SearchField{{Name: "testField", Path: "spec.testField", Type: "string"}},
				}, "v1alpha1"),
			},
		},
	}
}

func TestLiveOpenAPIInstalledPaths(t *testing.T) {
	plugin := testPlugin()
	manifest := offlineManifest(t)
	plugin.Group = manifest
	opts := allowAll(testOptions())
	opts.PluginInfo = plugin.Info
	root := "/apis/" + manifest.Group + "/v1alpha1"
	base := root + "/namespaces/{namespace}/testkinds"
	offline, err := BuildOpenAPI(plugin.ID, manifest, "", OpenAPIOptions{PluginInfo: opts.PluginInfo, BuildVersion: opts.BuildVersion})
	require.NoError(t, err)
	require.Contains(t, offline.Paths.Paths, base+"/search")
	require.Contains(t, offline.Paths.Paths, base+"/list-keys")

	var live spec3.OpenAPI
	getJSON(t, withRequester(loadHandler(t, plugin, opts)), "/openapi/v3"+root, &live)
	require.NotContains(t, live.Paths.Paths, base+"/search")
	require.NotContains(t, live.Paths.Paths, base+"/list-keys")
	require.NotContains(t, live.Paths.Paths, root+"/testkinds/list-keys")
	for _, path := range []string{base, base + "/{name}", base + "/{name}/reload"} {
		require.Contains(t, live.Paths.Paths, path)
		want, err := json.Marshal(offline.Paths.Paths[path])
		require.NoError(t, err)
		got, err := json.Marshal(live.Paths.Paths[path])
		require.NoError(t, err)
		require.JSONEq(t, string(want), string(got), path)
	}
	opts.Search = stubIndexClient{}
	getJSON(t, withRequester(loadHandler(t, plugin, opts)), "/openapi/v3"+root, &live)
	require.Contains(t, live.Paths.Paths, base+"/search")
}
