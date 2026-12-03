package pluginroute

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/stretchr/testify/require"
)

// The switch only exists in the test binary, allowing the existing contracts to
// run against both implementations without adding a production rollout flag.
func testManifestHandler(pluginID string, manifest *app.ManifestData, opts Options) (*Handler, error) {
	if os.Getenv("GRAFANA_TEST_PLUGINROUTE_ENGINE") == "endpoints-lazy-v2" {
		return newLazyEndpointPrototype(pluginID, manifest, opts)
	}
	if os.Getenv("GRAFANA_TEST_PLUGINROUTE_ENGINE") == "endpoints" {
		return newEndpointPrototype(pluginID, manifest, opts)
	}
	return NewHandler(pluginID, manifest, opts)
}

func TestEndpointPrototypeParity(t *testing.T) {
	for _, engine := range []struct {
		name  string
		build func(string, *app.ManifestData, Options) (*Handler, error)
	}{{"endpoints", newEndpointPrototype}, {"endpoints-lazy-v2", newLazyEndpointPrototype}} {
		t.Run(engine.name, func(t *testing.T) { testEndpointParity(t, engine.build) })
	}
}

func testEndpointParity(t *testing.T, build func(string, *app.ManifestData, Options) (*Handler, error)) {
	custom := typeMetaPlugin().Manifests[0]
	custom.Group = "inventory.default.x.grafana.app"
	custom.Versions[0].OpenAPI = app.ManifestVersionOpenAPI{}
	for _, plugin := range []struct {
		name     string
		manifest *app.ManifestData
	}{
		{"plugin", testPlugin().Manifests[0]},
		{"multiple versions", conversionPlugin().Manifests[0]},
		{"runtime group without plugin", custom},
	} {
		t.Run(plugin.name, func(t *testing.T) {
			opts := allowAll(testOptions())
			if plugin.manifest == custom {
				opts.ClientV3 = nil
			}
			legacy, err := NewHandler("example-app", plugin.manifest, opts)
			require.NoError(t, err)
			t.Cleanup(legacy.Destroy)
			candidate, err := build("example-app", plugin.manifest, opts)
			require.NoError(t, err)
			t.Cleanup(candidate.Destroy)
			for _, tc := range []struct{ method, path, accept string }{
				{"GET", "/apis", "application/json"},
				{"GET", "/apis", "application/json;g=apidiscovery.k8s.io;v=v2;as=APIGroupDiscoveryList"},
				{"GET", "/apis/example.ext.grafana.app", "application/json"},
				{"GET", "/apis/example.ext.grafana.app/v1alpha1", "application/json"},
				{"GET", "/apis/example.ext.grafana.app/v9", "application/json"},
				{"GET", "/openapi/v3", "application/json"},
				{"GET", "/openapi/v3/apis/example.ext.grafana.app/v1alpha1", "application/json"},
				{"GET", "/openapi/v2", "application/json"},
				{"HEAD", "/openapi/v2", "application/json"},
				{"GET", "/openapi/v2", "application/com.github.proto-openapi.spec.v2@v1.0+protobuf"},
				{"GET", "/apis/example.ext.grafana.app/v1alpha1/things", "application/json"},
				{"HEAD", "/apis/example.ext.grafana.app/v1alpha1/things", "application/json"},
				{"POST", "/apis/example.ext.grafana.app/v1alpha1/things", "application/json"},
			} {
				t.Run(tc.method+tc.path+tc.accept, func(t *testing.T) {
					call := func(h http.Handler) *httptest.ResponseRecorder {
						req := httptest.NewRequest(tc.method, strings.ReplaceAll(tc.path, "example.ext.grafana.app", plugin.manifest.Group), nil)
						req.Header.Set("Accept", tc.accept)
						res := httptest.NewRecorder()
						withRequester(h).ServeHTTP(res, req)
						return res
					}
					want, got := call(legacy), call(candidate)
					require.Equal(t, want.Code, got.Code, got.Body.String())
					for _, name := range []string{"Content-Type", "Cache-Control", "Vary", "Allow", "ETag", "Location"} {
						require.Equal(t, want.Header().Values(name), got.Header().Values(name), name)
					}
					if json.Valid(want.Body.Bytes()) {
						require.JSONEq(t, want.Body.String(), got.Body.String())
					} else {
						require.Equal(t, want.Body.String(), got.Body.String())
					}
				})
			}
		})
	}
}

func BenchmarkResourceEngineBuild(b *testing.B) {
	for _, count := range []int{1, 10} {
		for _, engine := range []struct {
			name  string
			build func(string, *app.ManifestData, Options) (*Handler, error)
		}{{"server", NewHandler}, {"endpoints", newEndpointPrototype}, {"endpoints-lazy-v2", newLazyEndpointPrototype}} {
			b.Run(fmt.Sprintf("%s/kinds=%d", engine.name, count), func(b *testing.B) {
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
					h, err := engine.build("example-app", manifest, allowAll(testOptions()))
					if err != nil {
						b.Fatal(err)
					}
					h.Destroy()
				}
			})
		}
	}
}

func TestEndpointPrototypeConcurrentOpenAPI(t *testing.T) {
	opts := allowAll(testOptions())
	manifest := testPlugin().Manifests[0]
	legacy, err := NewHandler("example-app", manifest, opts)
	require.NoError(t, err)
	t.Cleanup(legacy.Destroy)
	candidate, err := newLazyEndpointPrototype("example-app", manifest, opts)
	require.NoError(t, err)
	t.Cleanup(candidate.Destroy)
	want := get(t, withRequester(legacy), "/openapi/v2")
	responses := make(chan *httptest.ResponseRecorder, 20)
	for range cap(responses) {
		go func() {
			res := httptest.NewRecorder()
			withRequester(candidate).ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/openapi/v2", nil))
			responses <- res
		}()
	}
	for range cap(responses) {
		got := <-responses
		require.Equal(t, want.Code, got.Code)
		require.JSONEq(t, want.Body.String(), got.Body.String())
	}
}

func TestEndpointPrototypeGroupIsolation(t *testing.T) {
	build := func(group, fieldType string) *Handler {
		manifest := typeMetaPlugin().Manifests[0]
		manifest.Group = group
		raw, err := json.Marshal(manifest.Versions[0].Kinds[0].Schema)
		require.NoError(t, err)
		schema := &app.VersionSchema{}
		require.NoError(t, json.Unmarshal([]byte(strings.ReplaceAll(string(raw), `"type":"string"`, `"type":"`+fieldType+`"`)), schema))
		manifest.Versions[0].Kinds[0].Schema = schema
		opts := allowAll(testOptions())
		opts.Storage = UnifiedStorage(&resourceClient{}, nil, nil)
		h, err := newLazyEndpointPrototype(group, manifest, opts)
		require.NoError(t, err)
		t.Cleanup(h.Destroy)
		return h
	}
	first := build("first.ext.grafana.app", "string")
	second := build("second.ext.grafana.app", "integer")
	create := func(h *Handler, group, value string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/apis/"+group+"/v1alpha1/namespaces/default/testkinds",
			strings.NewReader(`{"metadata":{"name":"example"},"spec":{"testField":`+value+`}}`))
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		withRequester(h).ServeHTTP(res, req)
		return res
	}
	res := create(first, "first.ext.grafana.app", `"hello"`)
	require.Equal(t, http.StatusCreated, res.Code, res.Body.String())
	res = create(second, "second.ext.grafana.app", `"hello"`)
	require.Equal(t, http.StatusUnprocessableEntity, res.Code, res.Body.String())
	first.Destroy()
	res = create(second, "second.ext.grafana.app", `42`)
	require.Equal(t, http.StatusCreated, res.Code, res.Body.String())
}
