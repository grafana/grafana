package pluginroute

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	claims "github.com/grafana/authlib/types"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/registry/generic"
	"k8s.io/apiserver/pkg/storage/storagebackend"
	"k8s.io/kube-openapi/pkg/spec3"

	"github.com/grafana/grafana-app-sdk/app"
	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	clientv3 "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginroute/appsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/unified/apistore"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

func TestHandlerServesGroupDiscovery(t *testing.T) {
	handler := withRequester(loadHandler(t, testPlugin(), allowAll(testOptions())))

	var group metav1.APIGroup
	getJSON(t, handler, "/apis/example.ext.grafana.app", &group)
	require.Equal(t, "example.ext.grafana.app", group.Name)
	require.Equal(t, "example.ext.grafana.app/v1alpha1", group.PreferredVersion.GroupVersion)
	require.Equal(t, []metav1.GroupVersionForDiscovery{
		{GroupVersion: "example.ext.grafana.app/v1alpha1", Version: "v1alpha1"},
	}, group.Versions)

	var resources metav1.APIResourceList
	getJSON(t, handler, "/apis/example.ext.grafana.app/v1alpha1", &resources)
	names := map[string]bool{}
	for _, r := range resources.APIResources {
		names[r.Name] = true
	}
	require.True(t, names["testkinds"], "the manifest kind is served: %v", names)
	require.False(t, names["app"], "manifest plugins do not serve settings: %v", names)
}

func TestHandlerServesOpenAPIV3(t *testing.T) {
	opts := allowAll(testOptions())
	handler := withRequester(loadHandler(t, testPlugin(), opts))

	var oas spec3.OpenAPI
	getJSON(t, handler, "/openapi/v3/apis/example.ext.grafana.app/v1alpha1", &oas)
	require.Equal(t, "example.ext.grafana.app/v1alpha1", oas.Info.Title)
	require.Equal(t, "12.3.4", oas.Info.Version)

	root := "/apis/example.ext.grafana.app/v1alpha1/"
	require.Contains(t, oas.Paths.Paths, root+"namespaces/{namespace}/testkinds")
	require.Contains(t, oas.Paths.Paths, root+"namespaces/{namespace}/testkinds/{name}/reload")
	require.NotContains(t, oas.Paths.Paths, root+"namespaces/{namespace}/app/instance")
	require.NotContains(t, oas.Components.Schemas, apppluginV0.Settings{}.OpenAPIModelName())
}

func TestHandlerServesOpenAPIV3WithoutSettings(t *testing.T) {
	plugin := testPlugin()
	opts := allowAll(testOptions())
	opts.Settings.LegacyStore = appsettings.NewLegacySettingsStore(plugin.Manifests[0].Group, plugin.JSONData.ID,
		&pluginsettings.FakePluginSettings{})
	// Any attempt to construct legacy dual-write storage would call a nil service.
	opts.DualWrite = struct{ dualwrite.Service }{}
	handler := withRequester(loadHandler(t, plugin, opts))

	var oas spec3.OpenAPI
	getJSON(t, handler, "/openapi/v3/apis/example.ext.grafana.app/v1alpha1", &oas)
	require.Equal(t, "example.ext.grafana.app/v1alpha1", oas.Info.Title)

	root := "/apis/example.ext.grafana.app/v1alpha1/"
	require.Contains(t, oas.Paths.Paths, root+"namespaces/{namespace}/testkinds")
	require.Contains(t, oas.Paths.Paths, root+"namespaces/{namespace}/testkinds/{name}/reload")
	require.NotContains(t, oas.Paths.Paths, root+"namespaces/{namespace}/app/instance")
	require.NotContains(t, oas.Components.Schemas, apppluginV0.Settings{}.OpenAPIModelName())

	var resources metav1.APIResourceList
	getJSON(t, handler, "/apis/example.ext.grafana.app/v1alpha1", &resources)
	names := make([]string, 0, len(resources.APIResources))
	for _, resource := range resources.APIResources {
		names = append(names, resource.Name)
	}
	require.Contains(t, names, "testkinds")
	for _, resource := range []string{"app", "app/health", "app/resources"} {
		require.NotContains(t, names, resource)
	}
	for _, suffix := range []string{"", "/health", "/resources"} {
		res := get(t, handler, root+"namespaces/default/app/instance"+suffix)
		require.Equal(t, http.StatusNotFound, res.Code, res.Body.String())
	}
}

func TestHandlerServesManifestRoutes(t *testing.T) {
	handler := withRequester(loadHandler(t, testPlugin(), allowAll(testOptions())))
	root := "/apis/example.ext.grafana.app/v1alpha1"

	for _, path := range []string{
		root + "/things",                     // cluster
		root + "/namespaces/default/widgets", // namespaced
	} {
		t.Run(path, func(t *testing.T) {
			res := get(t, handler, path)
			require.Contains(t, res.Body.String(), errStubRoute.Error(),
				"the route did not reach the plugin (%d)", res.Code)
		})
	}
}

func TestHandlerDeniesUnauthenticatedRequests(t *testing.T) {
	handler := loadHandler(t, testPlugin(), testOptions())

	// Manifest routes are matched inside the apiserver chain, so they are
	// authenticated like the resources are.
	for _, path := range []string{"namespaces/default/testkinds", "namespaces/default/widgets", "things"} {
		res := get(t, handler, "/apis/example.ext.grafana.app/v1alpha1/"+path)
		require.Equal(t, http.StatusUnauthorized, res.Code, "%s: %s", path, res.Body.String())
	}
}

func TestHandlerDeniesCallerWithoutPluginAccess(t *testing.T) {
	handler := withRequester(loadHandler(t, testPlugin(), testOptions()))

	for _, path := range []string{"namespaces/default/testkinds", "namespaces/default/widgets", "things"} {
		res := get(t, handler, "/apis/example.ext.grafana.app/v1alpha1/"+path)
		require.Equal(t, http.StatusForbidden, res.Code, "%s: %s", path, res.Body.String())
		require.Contains(t, res.Body.String(), "no plugin access checker is configured")
	}
}

func TestHandlerSharesOneMetricsRegistry(t *testing.T) {
	opts := allowAll(testOptions())
	opts.MetricsRegister = prometheus.NewRegistry()

	loadHandler(t, testPlugin(), opts)

	t.Run("a second group loads onto the same registry", func(t *testing.T) {
		other := testPlugin()
		other.JSONData.ID = "other-app"
		other.Manifests[0].Group = "other.ext.grafana.app"

		handler := loadHandler(t, other, opts)
		var group metav1.APIGroup
		getJSON(t, withRequester(handler), "/apis/other.ext.grafana.app", &group)
		require.Equal(t, "other.ext.grafana.app", group.Name)
	})

	t.Run("a rebuilt group loads again", func(t *testing.T) {
		rebuilt := opts

		handler := loadHandler(t, testPlugin(), rebuilt)
		var group metav1.APIGroup
		getJSON(t, withRequester(handler), "/apis/example.ext.grafana.app", &group)
		require.Equal(t, "example.ext.grafana.app", group.Name)
	})
}

func loadHandler(t *testing.T, plugin definition.PluginDefinition, opts Options) http.Handler {
	t.Helper()
	handler, err := NewHandler(plugin.JSONData.ID, plugin.Manifests[0], opts)
	require.NoError(t, err)
	t.Cleanup(handler.Destroy)
	return handler
}

func get(t *testing.T, handler http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()

	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
	return res
}

func getJSON(t *testing.T, handler http.Handler, path string, into any) {
	t.Helper()

	res := get(t, handler, path)
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), into))
}

func withRequester(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		ctx := identity.WithRequester(req.Context(), &identity.StaticRequester{
			Type:        claims.TypeUser,
			UserID:      1,
			OrgID:       1,
			Namespace:   "default",
			Login:       "tester",
			Name:        "tester",
			Permissions: map[int64]map[string][]string{},
		})
		handler.ServeHTTP(w, req.WithContext(ctx))
	})
}

func allowAll(opts Options) Options {
	opts.AccessChecker = func(context.Context, identity.Requester, string) (authorizer.Decision, string, error) {
		return authorizer.DecisionAllow, "", nil
	}
	return opts
}

func testOptions() Options {
	return Options{
		BuildVersion: "12.3.4",
		PluginClient: struct{ appsettings.PluginClient }{},
		ContextProvider: struct {
			appsettings.PluginContextWrapper
		}{},
		ClientV3: stubClientV3{},
		Storage: func(_ *runtime.Scheme, codecs serializer.CodecFactory, gvs []schema.GroupVersion) (generic.RESTOptionsGetter, error) {
			return apistore.NewRESTOptionsGetterForClient(nil, nil,
				storagebackend.Config{Codec: codecs.LegacyCodec(gvs...)}, nil, nil), nil
		},
	}
}

var errStubRoute = errors.New("the stub plugin client was called")

type stubClientV3 struct{}

var _ clientv3.Client = stubClientV3{}

func (stubClientV3) AdmissionReview(context.Context, *pluginproto.AdmissionReviewRequest) (*pluginproto.AdmissionReviewResponse, error) {
	return nil, errStubRoute
}

func (stubClientV3) CallRoute(context.Context, *pluginproto.CallRouteRequest) (grpc.ServerStreamingClient[pluginproto.CallRouteResponse], error) {
	return nil, errStubRoute
}

func (stubClientV3) ConvertObjects(context.Context, *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error) {
	return nil, errStubRoute
}

func (stubClientV3) QueryChunkedData(context.Context, *pluginproto.QueryChunkedDataRequest) (grpc.ServerStreamingClient[pluginproto.QueryChunkedDataResponse], error) {
	return nil, errStubRoute
}

func (stubClientV3) CheckHealth(context.Context, *pluginproto.CheckHealthRequest) (*pluginproto.CheckHealthResponse, error) {
	return nil, errStubRoute
}

func (stubClientV3) CollectMetrics(context.Context, *pluginproto.CollectMetricsRequest) (*pluginproto.CollectMetricsResponse, error) {
	return nil, errStubRoute
}

func testPlugin() definition.PluginDefinition {
	return definition.PluginDefinition{
		JSONData: plugins.JSONData{
			ID:   "example-app",
			Type: plugins.TypeApp,
			Info: plugins.Info{Description: "An example"},
		},
		Manifests: []*app.ManifestData{{
			AppName:          "example",
			Group:            "example.ext.grafana.app",
			PreferredVersion: "v1alpha1",
			Versions: []app.ManifestVersion{
				{
					Name:   "v1alpha1",
					Served: true,
					OpenAPI: app.ManifestVersionOpenAPI{Paths: map[string]spec3.PathProps{
						"/things":                         {Get: testOperation("listThings")},
						"/namespaces/{namespace}/widgets": {Get: testOperation("listWidgets")},
						"/namespaces/{namespace}/testkinds/{name}/reload": {Get: testOperation("reloadTestKind")},
					}},
					Kinds: []app.ManifestVersionKind{{
						Kind:   "TestKind",
						Plural: "TestKinds", Resource: "testkinds",
						Scope:  "Namespaced",
						Schema: testSchema(),
					}},
				},
				{Name: "v2alpha1", Served: false},
			},
		}},
	}
}

func testOperation(id string) *spec3.Operation {
	return &spec3.Operation{OperationProps: spec3.OperationProps{
		OperationId: id,
		Responses: &spec3.Responses{ResponsesProps: spec3.ResponsesProps{
			Default: &spec3.Response{ResponseProps: spec3.ResponseProps{Description: "OK"}},
		}},
	}}
}

func testSchema() *app.VersionSchema {
	var schema app.VersionSchema
	if err := json.Unmarshal([]byte(`{
		"TestKind":{"type":"object","properties":{"spec":{"$ref":"#/components/schemas/spec"}},"required":["spec"]},
		"spec":{"type":"object","additionalProperties":false,"properties":{"testField":{"type":"string"}},"required":["testField"]}
	}`), &schema); err != nil {
		panic(err)
	}
	return &schema
}

func TestNewHandlerInvalidConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*definition.PluginDefinition, *Options)
		want   string
	}{
		{"empty manifest", func(p *definition.PluginDefinition, _ *Options) { p.Manifests = []*app.ManifestData{{}} }, "empty app manifest"},
		{"invalid group", func(p *definition.PluginDefinition, _ *Options) { p.Manifests[0].Group = "Bad_Group.example.com" }, "invalid manifest group"},
		{"missing storage", func(_ *definition.PluginDefinition, o *Options) { o.Storage = nil }, "storage provider is required"},
		{"missing unified client", func(_ *definition.PluginDefinition, o *Options) { o.Storage = UnifiedStorage(nil, nil, nil) }, "unified storage client is required"},
		{"storage provider without a getter", func(_ *definition.PluginDefinition, o *Options) {
			o.Storage = func(*runtime.Scheme, serializer.CodecFactory, []schema.GroupVersion) (generic.RESTOptionsGetter, error) {
				return nil, nil
			}
		}, "storage provider returned no REST options getter"},
		{"invalid kind", func(p *definition.PluginDefinition, _ *Options) {
			p.Manifests[0].Versions[0].Kinds[0].Kind = "Status"
		}, "reserved kind name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plugin, opts := testPlugin(), testOptions()
			tc.change(&plugin, &opts)
			handler, err := NewHandler(plugin.JSONData.ID, plugin.Manifests[0], opts)
			require.ErrorContains(t, err, tc.want)
			require.Nil(t, handler)
		})
	}
}

func TestValidateManifest(t *testing.T) {
	require.NoError(t, ValidateManifest("example-app", testPlugin().Manifests[0]))

	for _, tc := range []struct {
		name     string
		manifest *app.ManifestData
		want     string
	}{
		{"nil manifest", nil, "missing manifest"},
		{"empty manifest", &app.ManifestData{}, "empty app manifest"},
		{"group that is not a DNS name", &app.ManifestData{Group: "Bad_Group.ext.grafana.app", Versions: testPlugin().Manifests[0].Versions}, "invalid manifest group"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.ErrorContains(t, ValidateManifest("example-app", tc.manifest), tc.want)
		})
	}
}

// Two versions with one name would mount the same routes twice, which
// ServeMux refuses with a panic.
func TestNewHandlerRejectsDuplicateVersions(t *testing.T) {
	plugin := testPlugin()
	manifest := plugin.Manifests[0]
	manifest.Versions[1] = manifest.Versions[0]
	require.ErrorContains(t, ValidateManifest(plugin.JSONData.ID, manifest), "version v1alpha1 is declared more than once")

	require.NotPanics(t, func() {
		handler, err := NewHandler(plugin.JSONData.ID, manifest, allowAll(testOptions()))
		require.ErrorContains(t, err, "declared more than once")
		require.Nil(t, handler)
	})
}

// A version name is a segment of every URL the version serves. One that is not
// a valid segment would build route patterns ServeMux panics on, or routes that
// can never be reached.
func TestNewHandlerRejectsInvalidVersionNames(t *testing.T) {
	for _, name := range []string{"", "v1/beta", "V1", "1alpha1", "v1.0", "v1_alpha"} {
		t.Run(name, func(t *testing.T) {
			plugin := routesOnlyPlugin()
			manifest := plugin.Manifests[0]
			manifest.Versions[0].Name = name
			manifest.PreferredVersion = name
			require.ErrorContains(t, ValidateManifest(plugin.JSONData.ID, manifest), "invalid version name")
			require.NotPanics(t, func() {
				_, err := NewHandler(plugin.JSONData.ID, manifest, allowAll(testOptions()))
				require.ErrorContains(t, err, "invalid version name")
			})
		})
	}
	for _, name := range []string{"v1", "v1alpha1", "v2beta3", "v0alpha1"} {
		plugin := testPlugin()
		plugin.Manifests[0].Versions[0].Name = name
		require.NoError(t, ValidateManifest(plugin.JSONData.ID, plugin.Manifests[0]), name)
	}
}

func TestAPIGroupMatchesHandlerWithoutSettings(t *testing.T) {
	plugin := testPlugin()
	expected := APIGroup(plugin.Manifests[0])
	handler := withRequester(loadHandler(t, plugin, allowAll(testOptions())))
	var actual metav1.APIGroup
	getJSON(t, handler, "/apis/"+expected.Name, &actual)
	require.Equal(t, expected.Name, actual.Name)
	require.Equal(t, expected.Versions, actual.Versions)
	require.Equal(t, expected.PreferredVersion, actual.PreferredVersion)
	res := get(t, handler, "/apis/"+expected.Name+"/v2alpha1")
	require.Equal(t, http.StatusNotFound, res.Code, res.Body.String())
}

func TestHandlerWithoutManifest(t *testing.T) {
	_, err := NewHandler("example-app", nil, testOptions())
	require.ErrorContains(t, err, "missing manifest")
}

func TestHandlerDeniesOtherNamespaces(t *testing.T) {
	handler := withRequester(loadHandler(t, testPlugin(), allowAll(testOptions())))
	for _, namespace := range []string{"org-2", "invalid"} {
		res := get(t, handler, "/apis/example.ext.grafana.app/v1alpha1/namespaces/"+namespace+"/widgets")
		require.Equal(t, http.StatusForbidden, res.Code, res.Body.String())
	}
}

const testObjectJSON = `{"apiVersion":"example.ext.grafana.app/v1alpha1","kind":"TestKind","metadata":{"name":"example","namespace":"default"},"spec":{"testField":"hello"}}`

func TestHandlerResourceStorage(t *testing.T) {
	client := &resourceClient{}
	opts := allowAll(testOptions())
	opts.Storage = UnifiedStorage(client, nil, nil)
	plugin := testPlugin()
	folderScoped := false
	plugin.Manifests[0].Versions[0].Kinds[0].FolderScoped = &folderScoped
	handler := withRequester(loadHandler(t, plugin, opts))
	root := "/apis/example.ext.grafana.app/v1alpha1/namespaces/default/testkinds"

	res := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, root, strings.NewReader(testObjectJSON))
	req.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(res, req)
	require.Equal(t, http.StatusCreated, res.Code, res.Body.String())
	require.NotNil(t, client.created)
	require.Equal(t, "example.ext.grafana.app", client.created.Key.Group)
	require.Equal(t, "testkinds", client.created.Key.Resource)
	require.Equal(t, "default", client.created.Key.Namespace)

	res = get(t, handler, root+"/example")
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	require.Contains(t, res.Body.String(), `"testField":"hello"`)
	require.Contains(t, res.Body.String(), `"resourceVersion":"1"`)
	require.NotNil(t, client.read)
	require.Equal(t, "example", client.read.Key.Name)

	res = get(t, handler, root+"/example/reload")
	require.Contains(t, res.Body.String(), errStubRoute.Error())
}

func TestHandlerTrashListFieldSelectors(t *testing.T) {
	plugin := testPlugin()
	plugin.Manifests[0].Versions[0].Kinds[0].SelectableFields = []string{".spec.testField"}
	client := &resourceClient{list: &resourcepb.ListResponse{
		ResourceVersion: 1,
		Items:           []*resourcepb.ResourceWrapper{{ResourceVersion: 1, Value: []byte(testObjectJSON)}},
	}}
	opts := allowAll(testOptions())
	opts.Storage = UnifiedStorage(client, nil, nil)
	handler := withRequester(loadHandler(t, plugin, opts))
	root := "/apis/example.ext.grafana.app/v1alpha1/namespaces/default/testkinds"
	const trash = "labelSelector=grafana.app%2Fget-trash%3Dtrue"

	res := get(t, handler, root+"?"+trash)
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	require.Contains(t, res.Body.String(), "hello")

	res = get(t, handler, root+"?fieldSelector=spec.testField%3Dhello")
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	require.Contains(t, res.Body.String(), "hello")

	for _, selector := range []string{"spec.testField=other", ".spec.testField="} {
		res = get(t, handler, root+"?"+trash+"&fieldSelector="+url.QueryEscape(selector))
		require.Equal(t, http.StatusBadRequest, res.Code, res.Body.String())
	}

	t.Run("watch rejects trash requests", func(t *testing.T) {
		server := httptest.NewServer(handler)
		t.Cleanup(server.Close)
		client := server.Client()
		client.Timeout = 5 * time.Second
		for _, tc := range []struct {
			selector string
			want     string
		}{
			{"spec.testField=other", "field selector spec.testField is not supported for trash requests"},
			{"metadata.name!=example", "watch is not supported for trash requests"},
		} {
			t.Run(tc.selector, func(t *testing.T) {
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
					server.URL+root+"?"+trash+"&watch=true&fieldSelector="+url.QueryEscape(tc.selector), nil)
				require.NoError(t, err)
				res, err := client.Do(req)
				require.NoError(t, err)
				t.Cleanup(func() { _ = res.Body.Close() })
				require.Equal(t, http.StatusBadRequest, res.StatusCode)

				var status metav1.Status
				require.NoError(t, json.NewDecoder(res.Body).Decode(&status))
				require.Contains(t, status.Message, tc.want)
			})
		}
	})

	for _, tc := range []struct {
		selector string
		want     int
	}{
		{"metadata.name=example", 1},
		{"metadata.name=other", 0},
		{"metadata.name!=example", 0},
		{"metadata.namespace=default", 1},
		{"metadata.namespace!=default", 0},
		{"metadata.name=example,metadata.namespace!=default", 0},
	} {
		t.Run(tc.selector, func(t *testing.T) {
			var list metav1.PartialObjectMetadataList
			getJSON(t, handler, root+"?"+trash+"&fieldSelector="+url.QueryEscape(tc.selector), &list)
			require.Len(t, list.Items, tc.want)
		})
	}
}

func TestHandlerSettingsTrashWatchRejectsInvalidName(t *testing.T) {
	plugin := testPlugin()
	opts := allowAll(testOptions())
	opts.Storage = UnifiedStorage(&resourceClient{}, nil, nil)
	handler, err := NewAppSettingsHandler(plugin, opts)
	require.NoError(t, err)
	t.Cleanup(handler.Destroy)

	query := url.Values{
		"watch":         {"true"},
		"labelSelector": {utils.LabelKeyGetTrash + "=true"},
		"fieldSelector": {"metadata.name=other"},
	}
	path := "/apis/" + plugin.JSONData.ID + "/" + apppluginV0.VERSION + "/namespaces/default/app"
	res := &watchResponseRecorder{httptest.NewRecorder()}
	req := httptest.NewRequest(http.MethodGet, path+"?"+query.Encode(), nil)
	withRequester(handler).ServeHTTP(res, req)
	require.Equal(t, http.StatusBadRequest, res.Code, res.Body.String())

	var status metav1.Status
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &status))
	require.Contains(t, status.Message, "name must be \"instance\"")
}

type watchResponseRecorder struct {
	*httptest.ResponseRecorder
}

// The apiserver preserves Flush through its wrappers only when CloseNotify is also present.
func (*watchResponseRecorder) CloseNotify() <-chan bool { return nil }

type resourceClient struct {
	resource.ResourceClient
	created *resourcepb.CreateRequest
	read    *resourcepb.ReadRequest
	list    *resourcepb.ListResponse
}

func (c *resourceClient) Create(_ context.Context, req *resourcepb.CreateRequest, _ ...grpc.CallOption) (*resourcepb.CreateResponse, error) {
	c.created = req
	return &resourcepb.CreateResponse{ResourceVersion: 1}, nil
}

func (c *resourceClient) Read(_ context.Context, req *resourcepb.ReadRequest, _ ...grpc.CallOption) (*resourcepb.ReadResponse, error) {
	c.read = req
	return &resourcepb.ReadResponse{ResourceVersion: 1, Value: c.created.Value}, nil
}

func (c *resourceClient) List(_ context.Context, _ *resourcepb.ListRequest, _ ...grpc.CallOption) (*resourcepb.ListResponse, error) {
	return c.list, nil
}

func (c *resourceClient) Watch(context.Context, *resourcepb.WatchRequest, ...grpc.CallOption) (resourcepb.ResourceStore_WatchClient, error) {
	return nil, io.EOF
}

func TestHandlerAdmission(t *testing.T) {
	for _, mutation := range []bool{true} {
		t.Run(fmt.Sprint("mutation=", mutation), func(t *testing.T) {
			plugin := testPlugin()
			capabilities := &app.AdmissionCapabilities{}
			if mutation {
				capabilities.Mutation = &app.MutationCapability{Operations: []app.AdmissionOperation{app.AdmissionOperationCreate}}
			} else {
				capabilities.Validation = &app.ValidationCapability{Operations: []app.AdmissionOperation{app.AdmissionOperationCreate}}
			}
			plugin.Manifests[0].Versions[0].Kinds[0].Admission = capabilities
			folderScoped := false
			plugin.Manifests[0].Versions[0].Kinds[0].FolderScoped = &folderScoped
			client := &admissionClient{}
			opts := allowAll(testOptions())
			opts.ClientV3 = client
			handler := withRequester(loadHandler(t, plugin, opts))
			res := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost,
				"/apis/example.ext.grafana.app/v1alpha1/namespaces/default/testkinds", strings.NewReader(testObjectJSON))
			req.Header.Set("Content-Type", "application/json")
			handler.ServeHTTP(res, req)
			require.Equal(t, http.StatusForbidden, res.Code, res.Body.String())
			require.NotNil(t, client.review)
			require.Equal(t, "TestKind", client.review.GetKind().GetKind())
		})
	}
}

type admissionClient struct {
	stubClientV3
	review *pluginproto.AdmissionReviewRequest
}

func (c *admissionClient) AdmissionReview(_ context.Context, req *pluginproto.AdmissionReviewRequest) (*pluginproto.AdmissionReviewResponse, error) {
	c.review = req
	return &pluginproto.AdmissionReviewResponse{}, nil
}

func TestHandlerExcludesLegacySettings(t *testing.T) {
	plugin := testPlugin()
	group := APIGroup(plugin.Manifests[0])
	opts := allowAll(testOptions())
	opts.Settings.LegacyStore = appsettings.NewLegacySettingsStore(group.Name, plugin.JSONData.ID,
		&pluginsettings.FakePluginSettings{})
	opts.DualWrite = dualwrite.ProvideServiceForTests(nil)
	handler := withRequester(loadHandler(t, plugin, opts))
	for _, version := range group.Versions {
		res := get(t, handler, "/apis/"+version.GroupVersion+"/namespaces/default/app/instance")
		require.Equal(t, http.StatusNotFound, res.Code)
	}
}

func TestHandlerOpenAPIExcludesSettings(t *testing.T) {
	opts := allowAll(testOptions())
	opts.PluginClient = nil
	opts.ContextProvider = nil
	plugin := testPlugin()
	expected := APIGroup(plugin.Manifests[0])
	handler := withRequester(loadHandler(t, plugin, opts))
	var actual metav1.APIGroup
	getJSON(t, handler, "/apis/"+expected.Name, &actual)
	require.Equal(t, expected.Versions, actual.Versions)
	require.Len(t, actual.Versions, 1)
	var oas spec3.OpenAPI
	getJSON(t, handler, "/openapi/v3/apis/example.ext.grafana.app/v1alpha1", &oas)
	require.NotContains(t, oas.Components.Schemas, apppluginV0.Settings{}.OpenAPIModelName())
}

func TestHandlerRejectsManifestWithoutServedVersions(t *testing.T) {
	plugin := testPlugin()
	for i := range plugin.Manifests[0].Versions {
		plugin.Manifests[0].Versions[i].Served = false
	}
	require.Empty(t, APIGroup(plugin.Manifests[0]).Versions)
	_, err := NewHandler(plugin.JSONData.ID, plugin.Manifests[0], testOptions())
	require.ErrorContains(t, err, "no served versions")
}

func TestAPIGroupPreferredVersion(t *testing.T) {
	for _, tc := range []struct {
		name, preferred, want string
		versions              []app.ManifestVersion
	}{
		{"explicit", "v1", "v1", []app.ManifestVersion{{Name: "v2", Served: true}, {Name: "v1", Served: true}}},
		{"stable fallback", "", "v2", []app.ManifestVersion{{Name: "v1", Served: true}, {Name: "v2", Served: true}, {Name: "v3alpha1", Served: true}}},
		{"alpha fallback", "", "v2alpha1", []app.ManifestVersion{{Name: "v1alpha1", Served: true}, {Name: "v2alpha1", Served: true}}},
		{"unserved preferred", "v2", "v1", []app.ManifestVersion{{Name: "v1", Served: true}, {Name: "v2", Served: false}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := &app.ManifestData{Group: "example.ext.grafana.app", PreferredVersion: tc.preferred, Versions: tc.versions}
			group := APIGroup(manifest)
			require.Equal(t, tc.want, group.PreferredVersion.Version)
			require.Equal(t, group.PreferredVersion, group.Versions[0])
			builder := &manifestBuilder{manifest: manifest, group: manifest.Group}
			versions := builder.GetGroupVersions()
			require.Len(t, versions, len(group.Versions))
			for i, version := range versions {
				require.Equal(t, group.Versions[i].GroupVersion, version.String())
			}
		})
	}
}

func TestHandlerOpenAPIPluginMetadata(t *testing.T) {
	for _, version := range []string{"", "1.2.3"} {
		t.Run(version, func(t *testing.T) {
			opts := allowAll(testOptions())
			opts.PluginInfo.Description = "Example plugin"
			opts.PluginInfo.Version = version
			if version != "" {
				opts.PluginInfo.Build.Time = 1234567890
			}
			handler := withRequester(loadHandler(t, testPlugin(), opts))
			var document spec3.OpenAPI
			getJSON(t, handler, "/openapi/v3/apis/example.ext.grafana.app/v1alpha1", &document)
			require.Equal(t, "Example plugin", document.Info.Description)
			info := document.Info.Extensions["x-grafana-plugin"].(map[string]any)
			require.Equal(t, "example-app", info["id"])
			if version == "" {
				require.NotContains(t, info, "version")
				require.NotContains(t, info, "build")
			} else {
				require.Equal(t, version, info["version"])
				require.Equal(t, float64(1234567890), info["build"])
			}
		})
	}
}

func TestStrategicMergeAsMergePatch(t *testing.T) {
	for _, tc := range []struct{ method, in, want string }{
		{http.MethodPatch, "application/strategic-merge-patch+json", "application/merge-patch+json"},
		{http.MethodPatch, "application/strategic-merge-patch+json; charset=utf-8", "application/merge-patch+json; charset=utf-8"},
		{http.MethodPatch, "application/json-patch+json", "application/json-patch+json"},
		{http.MethodPatch, "application/merge-patch+json", "application/merge-patch+json"},
		{http.MethodPost, "application/strategic-merge-patch+json", "application/strategic-merge-patch+json"},
	} {
		var got string
		h := strategicMergeAsMergePatch(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			got = r.Header.Get("Content-Type")
		}))
		req := httptest.NewRequest(tc.method, "/", nil)
		req.Header.Set("Content-Type", tc.in)
		h.ServeHTTP(httptest.NewRecorder(), req)
		require.Equal(t, tc.want, got, "%s %s", tc.method, tc.in)
	}
}

func TestHandlerListKindMatchesResource(t *testing.T) {
	opts := allowAll(testOptions())
	opts.Storage = UnifiedStorage(listClient{}, nil, nil)
	plugin := testPlugin()
	version := &plugin.Manifests[0].Versions[0]
	second := version.Kinds[0]
	second.Kind, second.Plural, second.Resource, second.Schema = "OtherKind", "OtherKinds", "otherkinds", nil
	version.Kinds = append(version.Kinds, second)
	handler := withRequester(loadHandler(t, plugin, opts))

	root := "/apis/example.ext.grafana.app/v1alpha1/namespaces/default/"
	for _, tc := range []struct{ resource, kind string }{
		{"testkinds", "TestKind"},
		{"otherkinds", "OtherKind"}, // registered second, so the stock encoder labelled it TestKindList
	} {
		t.Run(tc.kind, func(t *testing.T) {
			var list metav1.TypeMeta
			getJSON(t, handler, root+tc.resource, &list)
			require.Equal(t, metav1.TypeMeta{Kind: tc.kind + "List", APIVersion: "example.ext.grafana.app/v1alpha1"}, list)

			req := httptest.NewRequest(http.MethodGet, root+tc.resource, nil)
			req.Header.Set("Accept", runtime.ContentTypeYAML)
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			require.Equal(t, http.StatusOK, res.Code, res.Body.String())
			require.Contains(t, res.Body.String(), "kind: "+tc.kind+"List\n")
		})
	}
}

type listClient struct {
	resource.ResourceClient
}

func (listClient) List(context.Context, *resourcepb.ListRequest, ...grpc.CallOption) (*resourcepb.ListResponse, error) {
	return &resourcepb.ListResponse{ResourceVersion: 1}, nil
}
