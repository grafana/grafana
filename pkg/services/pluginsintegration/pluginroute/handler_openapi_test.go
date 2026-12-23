package pluginroute

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/kube-openapi/pkg/common"
	"k8s.io/kube-openapi/pkg/spec3"

	sdkmanifest "github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
)

type countedOpenAPIBuilder struct {
	*manifestBuilder
	v2Builds atomic.Int32
}

func (b *countedOpenAPIBuilder) GetOpenAPIDefinitions() common.GetOpenAPIDefinitions {
	definitions := b.manifestBuilder.GetOpenAPIDefinitions()
	return func(ref common.ReferenceCallback) map[string]common.OpenAPIDefinition {
		// The same getter serves v2 and v3; their reference prefixes distinguish them.
		reference := ref("test")
		if strings.HasPrefix(reference.String(), "#/definitions/") {
			b.v2Builds.Add(1)
		}
		return definitions(ref)
	}
}

func TestHandlerDoesNotBuildOpenAPIV2(t *testing.T) {
	opts := allowAll(testOptions())
	manifest := testPlugin().Group
	base, err := newManifestBuilder("example-app", manifest, opts)
	require.NoError(t, err)
	b := &countedOpenAPIBuilder{manifestBuilder: base}
	authz, err := b.unionAuthorizer()
	require.NoError(t, err)
	h, err := newServerHandler(b, opts, prometheus.NewRegistry(), authz, b.buildHandlerChain, b.installAPIGroup)
	require.NoError(t, err)
	t.Cleanup(h.Destroy)
	require.Zero(t, b.v2Builds.Load())
	for range 3 {
		for _, path := range []string{"/apis", "/apis/" + manifest.Group + "/v1alpha1", "/openapi/v3", "/openapi/v3/apis/" + manifest.Group + "/v1alpha1"} {
			require.Equal(t, http.StatusOK, get(t, withRequester(h), path).Code, path)
		}
	}
	require.Equal(t, http.StatusUnauthorized, get(t, h, "/openapi/v2").Code)
	require.Zero(t, b.v2Builds.Load(), "discovery, v3, and unauthenticated requests must not build v2")
	for range 3 {
		require.Equal(t, http.StatusNotFound, get(t, withRequester(h), "/openapi/v2").Code)
	}
	require.Zero(t, b.v2Builds.Load(), "v2 requests must not build a document")
}

func TestHandlerServesOnlyOpenAPIV3(t *testing.T) {
	for _, name := range []string{"manifest", "multiple versions", "settings"} {
		t.Run(name, func(t *testing.T) {
			opts := allowAll(testOptions())
			plugin := testPlugin()
			if name == "multiple versions" {
				plugin = conversionPlugin()
			}
			var h *Handler
			var err error
			var versions []schema.GroupVersion
			resourcePath := "testkinds"
			if name == "settings" {
				h, err = NewAppSettingsHandler(settingsDefinition(plugin), opts)
				versions = []schema.GroupVersion{{Group: plugin.ID, Version: apppluginV0.VERSION}}
				resourcePath = "app/instance"
			} else {
				manifest := plugin.Group
				h, err = NewHandler(plugin.ID, manifest, opts)
				for _, version := range manifest.Versions {
					if version.Served {
						versions = append(versions, schema.GroupVersion{Group: manifest.Group, Version: version.Name})
					}
				}
			}
			require.NoError(t, err)
			t.Cleanup(h.Destroy)
			handler := withRequester(h)
			require.Equal(t, http.StatusOK, get(t, handler, "/apis").Code)
			var index struct {
				Paths map[string]struct {
					ServerRelativeURL string `json:"serverRelativeURL"`
				} `json:"paths"`
			}
			getJSON(t, handler, "/openapi/v3", &index)
			for _, gv := range versions {
				path := "apis/" + gv.String()
				require.Contains(t, index.Paths, path)
				var doc spec3.OpenAPI
				getJSON(t, handler, index.Paths[path].ServerRelativeURL, &doc)
				require.NotNil(t, doc.Paths)
				require.Contains(t, doc.Paths.Paths, "/"+path+"/namespaces/{namespace}/"+resourcePath)
				require.NotNil(t, doc.Components)
				require.NotEmpty(t, doc.Components.Schemas)
				require.Equal(t, http.StatusOK, get(t, handler, "/"+path).Code)
			}
			for _, path := range []string{"/openapi/v2", "/openapi/v2/", "/openapi/v2/apis/example/v1"} {
				require.Equal(t, http.StatusNotFound, get(t, handler, path).Code, path)
			}
		})
	}
}

func BenchmarkHandlerBuild(b *testing.B) {
	for _, count := range []int{1, 10} {
		b.Run(fmt.Sprintf("kinds=%d", count), func(b *testing.B) {
			manifest := testPlugin().Group
			kind := manifest.Kinds["TestKind"]
			manifest.Kinds = map[string]sdkmanifest.KindDefinition{}
			for i := range count {
				name := fmt.Sprintf("TestKind%d", i)
				raw, err := json.Marshal(kind.Versions["v1alpha1"].Schema)
				require.NoError(b, err)
				schema := &sdkmanifest.RawSchema{}
				require.NoError(b, json.Unmarshal([]byte(strings.ReplaceAll(string(raw), "TestKind", name)), schema))
				next := kind
				next.Plural = fmt.Sprintf("testkinds%d", i)
				next.Resource = next.Plural
				next.Versions = inVersions(sdkmanifest.VersionedKindDefinition{Schema: schema}, "v1alpha1")
				manifest.Kinds[name] = next
			}
			b.ReportAllocs()
			for b.Loop() {
				h, err := NewHandler("example-app", manifest, allowAll(testOptions()))
				require.NoError(b, err)
				h.Destroy()
			}
		})
	}
}
