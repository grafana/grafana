package pluginroute

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	restful "github.com/emicklei/go-restful/v3"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime"
	discoveryendpoint "k8s.io/apiserver/pkg/endpoints/discovery/aggregated"
	openapinamer "k8s.io/apiserver/pkg/endpoints/openapi"
	genericapiserver "k8s.io/apiserver/pkg/server"
	"k8s.io/apiserver/pkg/server/mux"
	"k8s.io/apiserver/pkg/server/routes"
	serverstorage "k8s.io/apiserver/pkg/server/storage"
	"k8s.io/kube-openapi/pkg/common"
	"k8s.io/kube-openapi/pkg/validation/spec"

	"github.com/grafana/grafana-app-sdk/app"
	appsdkapiserver "github.com/grafana/grafana/pkg/apiserver/appsdk"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginroute/appsettings"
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

func TestHandlerDefersOpenAPIV2(t *testing.T) {
	opts := allowAll(testOptions())
	manifest := testPlugin().Manifests[0]
	base, err := newManifestBuilder("example-app", manifest, opts)
	require.NoError(t, err)
	b := &countedOpenAPIBuilder{manifestBuilder: base}
	authz, err := b.unionAuthorizer()
	require.NoError(t, err)
	h, err := newServerHandler(b, opts, prometheus.NewRegistry(), authz, b.buildHandlerChain)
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
		require.Equal(t, http.StatusOK, get(t, withRequester(h), "/openapi/v2").Code)
	}
	require.EqualValues(t, 1, b.v2Builds.Load())
}

func TestLazyOpenAPIV2(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("failure=%t", fail), func(t *testing.T) {
			var builds atomic.Int32
			config := genericapiserver.DefaultOpenAPIConfig(
				func(common.ReferenceCallback) map[string]common.OpenAPIDefinition { return nil },
				openapinamer.NewDefinitionNamer(runtime.NewScheme()))
			config.PostProcessSpec = func(doc *spec.Swagger) (*spec.Swagger, error) {
				builds.Add(1)
				if fail {
					return nil, errors.New("invalid test schema")
				}
				return doc, nil
			}
			container := restful.NewContainer()
			ws := new(restful.WebService).Path("/apis/example/v1")
			ws.Route(ws.GET("/items").Operation("listItems").To(func(*restful.Request, *restful.Response) {}).Returns(200, "OK", ""))
			container.Add(ws)
			target := mux.NewPathRecorderMux("lazy-openapi-test")
			installLazyOpenAPIV2(container, target, config)
			require.Zero(t, builds.Load())
			require.Equal(t, http.StatusNotFound, get(t, target, "/apis").Code)
			req := httptest.NewRequest(http.MethodGet, "/openapi/v2", nil)
			req.Header.Set("Accept", "text/plain")
			res := httptest.NewRecorder()
			target.ServeHTTP(res, req)
			require.Equal(t, http.StatusNotAcceptable, res.Code)
			require.Zero(t, builds.Load())

			responses := make(chan *httptest.ResponseRecorder, 20)
			for range cap(responses) {
				go func() {
					res := httptest.NewRecorder()
					target.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/openapi/v2", nil))
					responses <- res
				}()
			}
			wantStatus := http.StatusOK
			if fail {
				wantStatus = http.StatusServiceUnavailable
			}
			var first *httptest.ResponseRecorder
			for range cap(responses) {
				res := <-responses
				require.Equal(t, wantStatus, res.Code, res.Body.String())
				if first == nil {
					first = res
				}
				require.Equal(t, first.Body.String(), res.Body.String())
				require.Equal(t, first.Header(), res.Header())
			}
			require.EqualValues(t, 1, builds.Load())
			require.Equal(t, wantStatus, get(t, target, "/openapi/v2").Code)
			require.EqualValues(t, 1, builds.Load(), "failures are also cached")
			if fail {
				config.PostProcessSpec = nil
				replacement := mux.NewPathRecorderMux("replacement")
				installLazyOpenAPIV2(container, replacement, config)
				require.Equal(t, http.StatusOK, get(t, replacement, "/openapi/v2").Code)
			}
		})
	}
}

func TestHandlerOpenAPIV2Parity(t *testing.T) {
	for _, name := range []string{"manifest", "multiple versions", "settings"} {
		t.Run(name, func(t *testing.T) {
			opts := allowAll(testOptions())
			plugin := testPlugin()
			if name == "multiple versions" {
				plugin = conversionPlugin()
			}
			var groupBuilder builder.APIGroupBuilder
			var h *Handler
			var err error
			if name == "settings" {
				groupBuilder, err = appsettings.NewBuilder(plugin, opts.PluginClient, opts.ContextProvider,
					nil, opts.AccessChecker, opts.Settings, tracing.NewNoopTracerService(), featuremgmt.WithFeatures())
				require.NoError(t, err)
				h, err = NewAppSettingsHandler(plugin, opts)
			} else {
				groupBuilder, err = newManifestBuilder(plugin.JSONData.ID, plugin.Manifests[0], opts)
				require.NoError(t, err)
				h, err = NewHandler(plugin.JSONData.ID, plugin.Manifests[0], opts)
			}
			require.NoError(t, err)
			t.Cleanup(h.Destroy)
			actual := withRequester(h)
			for range 3 {
				require.Equal(t, http.StatusOK, get(t, actual, "/apis").Code)
				require.Equal(t, http.StatusOK, get(t, actual, "/openapi/v3").Code)
			}
			unauthenticated := get(t, h, "/openapi/v2")
			require.Equal(t, http.StatusUnauthorized, unauthenticated.Code)

			// Use Kubernetes' eager installer against the same routes and completed
			// configuration to check the wire contract, including default pruning.
			scheme := builder.ProvideScheme()
			require.NoError(t, groupBuilder.InstallSchema(scheme))
			config := genericapiserver.NewRecommendedConfig(builder.ProvideCodecFactory(scheme))
			config.ExternalAddress = "localhost:3000"
			config.AggregatedDiscoveryGroupManager = discoveryendpoint.NewResourceManager("apis")
			config.EffectiveVersion = builder.GetEffectiveVersion(0, opts.BuildVersion, "", "")
			gvs := builder.GetGroupVersions(groupBuilder)
			resources := serverstorage.NewResourceConfig()
			resources.EnableVersions(gvs...)
			require.NoError(t, builder.SetupConfig(scheme, config, []builder.APIGroupBuilder{groupBuilder}, opts.BuildVersion,
				builder.GetDefaultBuildHandlerChainFunc, gvs,
				[]common.GetOpenAPIDefinitions{appsdkapiserver.GetCommonOpenAPIDefinitions}, prometheus.NewRegistry(), resources))
			config.Complete()
			eager := mux.NewPathRecorderMux("eager-openapi-test")
			server := h.Handler.(*genericapiserver.APIServerHandler)
			routes.OpenAPI{Config: config.OpenAPIConfig}.InstallV2(server.GoRestfulContainer, eager)
			for _, tc := range []struct{ method, accept, encoding string }{
				{http.MethodGet, "application/json", ""},
				{http.MethodHead, "application/json", ""},
				{http.MethodGet, "application/json", "gzip"},
				{http.MethodGet, "application/com.github.proto-openapi.spec.v2@v1.0+protobuf", ""},
				{http.MethodGet, "application/com.github.proto-openapi.spec.v2.v1.0+protobuf", ""},
				{http.MethodGet, "text/plain", ""},
			} {
				t.Run(tc.method+tc.accept+tc.encoding, func(t *testing.T) {
					call := func(target http.Handler, etag string) *httptest.ResponseRecorder {
						req := httptest.NewRequest(tc.method, "/openapi/v2", nil)
						req.Header.Set("Accept", tc.accept)
						req.Header.Set("Accept-Encoding", tc.encoding)
						req.Header.Set("If-None-Match", etag)
						res := httptest.NewRecorder()
						target.ServeHTTP(res, req)
						return res
					}
					want, got := call(eager, ""), call(actual, "")
					require.Equal(t, want.Code, got.Code, got.Body.String())
					require.Equal(t, want.Body.Bytes(), got.Body.Bytes())
					for _, header := range []string{"Content-Type", "Content-Encoding", "Content-Length", "ETag", "Vary"} {
						require.Equal(t, want.Header().Values(header), got.Header().Values(header), header)
					}
					if got.Code == http.StatusOK {
						require.NotEmpty(t, got.Header().Get("Last-Modified"))
						require.Equal(t, http.StatusNotModified, call(actual, got.Header().Get("ETag")).Code)
					}
				})
			}
		})
	}
}

func BenchmarkHandlerOpenAPIV2(b *testing.B) {
	for _, count := range []int{1, 10} {
		for _, warm := range []bool{false, true} {
			b.Run(fmt.Sprintf("kinds=%d/v2=%t", count, warm), func(b *testing.B) {
				manifest := testPlugin().Manifests[0]
				kind := manifest.Versions[0].Kinds[0]
				manifest.Versions[0].Kinds = nil
				for i := range count {
					next := kind
					next.Kind = fmt.Sprintf("TestKind%d", i)
					raw, err := json.Marshal(kind.Schema)
					require.NoError(b, err)
					next.Schema = &app.VersionSchema{}
					require.NoError(b, json.Unmarshal([]byte(strings.ReplaceAll(string(raw), "TestKind", next.Kind)), next.Schema))
					next.Plural = fmt.Sprintf("testkinds%d", i)
					next.Resource = next.Plural
					manifest.Versions[0].Kinds = append(manifest.Versions[0].Kinds, next)
				}
				b.ReportAllocs()
				for b.Loop() {
					h, err := NewHandler("example-app", manifest, allowAll(testOptions()))
					require.NoError(b, err)
					if warm {
						res := httptest.NewRecorder()
						withRequester(h).ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/openapi/v2", nil))
						require.Equal(b, http.StatusOK, res.Code)
					}
					h.Destroy()
				}
			})
		}
	}
}
