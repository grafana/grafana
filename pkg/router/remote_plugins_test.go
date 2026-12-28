package router

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-app-sdk/app"
	appmanifestv1alpha2 "github.com/grafana/grafana-app-sdk/app/appmanifest/v1alpha2"
	"github.com/grafana/grafana-app-sdk/logging"
	sdkbackend "github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	clientv3 "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/baasbridge" //nolint:staticcheck
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginroute/appsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/metadata"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const testDeploymentHost = "grafana-appsdktest-app-operator.grafana-router-plugins.svc.cluster.local.:50051"

// testDeployment is a deployment of an app plugin with one manifest, at host.
func testDeployment(host string) definition.PluginDeployment {
	return definition.PluginDeployment{
		Host: host,
		Definition: definition.PluginDefinition{
			JSONData: plugins.JSONData{ID: "grafana-appsdktest-app", Type: plugins.TypeApp, Name: "Test App"},
			Manifests: []*app.ManifestData{{
				AppName:          "grafana-appsdktest-app",
				Group:            "appsdktest.ext.grafana.app",
				Versions:         []app.ManifestVersion{{Name: "v1alpha1", Served: true}},
				PreferredVersion: "v1alpha1",
			}},
		},
	}
}

func newTestRemotePlugins(t *testing.T, deps PluginDependencies) *RemotePlugins {
	t.Helper()
	p, err := NewRemotePlugins("plugins", defaultPluginGRPCConfig(), deps, devPluginAppAccess)
	require.NoError(t, err)
	t.Cleanup(p.Close)
	return p
}

func remoteBackend(t *testing.T, p *RemotePlugins, entry definition.PluginDeployment, trusted bool) *PluginBackend {
	t.Helper()
	backend, err := p.Backend(entry, entry.Definition.APIGroupNames()[0], trusted)
	require.NoError(t, err)
	return backend.(*PluginBackend)
}

func TestRemotePluginsBackend(t *testing.T) {
	p := newTestRemotePlugins(t, PluginDependencies{})
	backend := remoteBackend(t, p, testDeployment(testDeploymentHost), false)
	require.Equal(t, "appsdktest.ext.grafana.app", backend.Group().Name)
	require.Equal(t, "plugins", backend.Source())
	require.Contains(t, backend.Key(), "plugins:grafana-appsdktest-app:")

	// The host is outside the plugin definition, but changing it must reload the backend.
	moved := remoteBackend(t, p, testDeployment("replacement:50051"), false)
	require.NotEqual(t, backend.Key(), moved.Key())
}

func TestRemotePluginsBackendRejects(t *testing.T) {
	p := newTestRemotePlugins(t, PluginDependencies{})
	entry := testDeployment(testDeploymentHost)

	backend := func(m *app.ManifestData, trusted bool) error {
		entry := entry
		entry.Definition.Manifests = []*app.ManifestData{m}
		_, err := p.Backend(entry, m.Group, trusted)
		return err
	}

	_, err := p.Backend(entry, "missing.ext.grafana.app", false)
	require.ErrorContains(t, err, "does not declare group")

	err = backend(&app.ManifestData{Group: "dashboard.grafana.app", Versions: []app.ManifestVersion{{Name: "v1", Served: true}}}, false)
	require.ErrorContains(t, err, "must end in")
	err = backend(&app.ManifestData{AppName: "dashboard", Group: "dashboard.grafana.app", Versions: []app.ManifestVersion{{Name: "v1", Served: true}}}, true)
	require.NoError(t, err, "a trusted caller may serve a core group")

	for _, versions := range [][]app.ManifestVersion{nil, {{Name: "v1", Served: false}}} {
		err = backend(&app.ManifestData{AppName: "app", Group: "example.ext.grafana.app", PreferredVersion: "v1", Versions: versions}, false)
		require.ErrorIs(t, err, ErrNoServedVersions)
	}
}

// Each manifest of a deployment is its own backend, keyed so that a change to
// one leaves its siblings' handlers and watches alone.
func TestRemotePluginsMultipleManifests(t *testing.T) {
	p := newTestRemotePlugins(t, PluginDependencies{})
	entry := testDeployment(testDeploymentHost)
	first := entry.Definition.Manifests[0]
	second := *first
	second.Group = "second.ext.grafana.app"
	entry.Definition.Manifests = []*app.ManifestData{first, &second}
	build := func() []*PluginBackend {
		backends := make([]*PluginBackend, 0, len(entry.Definition.Manifests))
		for _, m := range entry.Definition.Manifests {
			backend, err := p.Backend(entry, m.Group, false)
			require.NoError(t, err)
			backends = append(backends, backend.(*PluginBackend))
		}
		return backends
	}
	backends := build()
	require.Equal(t, first.Group, backends[0].Group().Name)
	require.Equal(t, second.Group, backends[1].Group().Name)
	require.NotEqual(t, backends[0].Key(), backends[1].Key())

	second.Versions = append(append([]app.ManifestVersion(nil), second.Versions...), app.ManifestVersion{Name: "v2", Served: true})
	updated := build()
	require.Equal(t, backends[0].Key(), updated[0].Key(), "a sibling change must preserve this group's handler and watches")
	require.NotEqual(t, backends[1].Key(), updated[1].Key())

	entry.Definition.JSONData.Info.Version = "2"
	for i, backend := range build() {
		require.NotEqual(t, updated[i].Key(), backend.Key(), "shared metadata changes affect every group")
		require.Equal(t, "2", backend.info.Version)
	}
}

func TestRemotePluginsRemoteClient(t *testing.T) {
	reg := prometheus.NewRegistry()
	p := newTestRemotePlugins(t, PluginDependencies{MetricsRegister: reg})

	// Grafana's tracing service sets the global propagator that otelgrpc uses.
	previousPropagator := otel.GetTextMapPropagator()
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() { otel.SetTextMapPropagator(previousPropagator) })
	traceID := trace.TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	callerSpan := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    traceID,
		SpanID:     trace.SpanID{1, 2, 3, 4, 5, 6, 7, 8},
		TraceFlags: trace.FlagsSampled,
	})

	for i := range 2 {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		traceparents := make(chan string, 10)
		recordTraceparent := func(ctx context.Context) {
			md, _ := metadata.FromIncomingContext(ctx)
			traceparents <- strings.Join(md.Get("traceparent"), ",")
		}
		server := grpc.NewServer(
			grpc.ChainUnaryInterceptor(func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
				recordTraceparent(ctx)
				return handler(ctx, req)
			}),
			grpc.ChainStreamInterceptor(func(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
				recordTraceparent(ss.Context())
				return handler(srv, ss)
			}),
		)
		backend := &manifestTestPluginServer{calls: make(chan string, 3)}
		pluginproto.RegisterAdmissionServiceServer(server, backend)
		pluginproto.RegisterConversionServiceServer(server, backend)
		pluginproto.RegisterRouteServiceServer(server, backend)
		legacyBackend := &manifestTestLegacyPluginServer{}
		pluginv2.RegisterDiagnosticsServer(server, legacyBackend)
		pluginv2.RegisterResourceServer(server, legacyBackend)
		go func() { _ = server.Serve(listener) }()
		t.Cleanup(server.Stop)

		host := listener.Addr().String()
		plugin := remoteBackend(t, p, testDeployment(host), false)
		legacy, client, err := plugin.client(t.Context(), plugin.pluginID)
		require.NoError(t, err)
		require.NotNil(t, legacy)
		require.NotNil(t, client)

		ctx, cancel := context.WithTimeout(trace.ContextWithSpanContext(t.Context(), callerSpan), 5*time.Second)
		defer cancel()
		health, err := legacy.CheckHealth(ctx, &sdkbackend.CheckHealthRequest{
			PluginContext: sdkbackend.PluginContext{PluginID: plugin.pluginID},
		})
		require.NoError(t, err)
		require.Equal(t, sdkbackend.HealthStatusOk, health.Status)
		require.Equal(t, plugin.pluginID, health.Message)
		var responses []*sdkbackend.CallResourceResponse
		err = legacy.CallResource(ctx, &sdkbackend.CallResourceRequest{
			Path: "test-resource",
			Body: []byte("request body"),
		}, sdkbackend.CallResourceResponseSenderFunc(func(response *sdkbackend.CallResourceResponse) error {
			responses = append(responses, response)
			return nil
		}))
		require.NoError(t, err)
		require.Len(t, responses, 2)
		require.Equal(t, http.StatusOK, responses[0].Status)
		require.Equal(t, []byte("test-resource"), responses[0].Body)
		require.Equal(t, []byte("request body"), responses[1].Body)

		_, err = client.AdmissionReview(ctx, &pluginproto.AdmissionReviewRequest{})
		require.NoError(t, err)
		_, err = client.ConvertObjects(ctx, &pluginproto.ConvertObjectsRequest{})
		require.NoError(t, err)
		stream, err := client.CallRoute(ctx, &pluginproto.CallRouteRequest{})
		require.NoError(t, err)
		_, err = stream.Recv()
		require.NoError(t, err)
		_, err = stream.Recv()
		require.ErrorIs(t, err, io.EOF)
		require.Equal(t, "admission", <-backend.calls)
		require.Equal(t, "conversion", <-backend.calls)
		require.Equal(t, "route", <-backend.calls)

		calls := i + 1
		for _, method := range []string{
			"/pluginv2.Diagnostics/CheckHealth",
			"/pluginv2.Resource/CallResource",
			"/grafana.plugin.v3.AdmissionService/AdmissionReview",
			"/grafana.plugin.v3.ConversionService/ConvertObjects",
			"/grafana.plugin.v3.RouteService/CallRoute",
		} {
			require.Equal(t, uint64(calls), histogramCount(t, p.requestDuration.WithLabelValues(plugin.pluginID, method, "OK")), method)
		}
		require.Len(t, traceparents, 5)
		for range 5 {
			require.Contains(t, <-traceparents, traceID.String(), "the plugin call continues the caller's trace")
		}

		// A rebuilt backend for the same deployment shares its connection.
		key := pluginConnectionKey{host: host, pluginID: plugin.pluginID}
		conn := p.connections[key]
		require.NotNil(t, conn)
		plugin = remoteBackend(t, p, testDeployment(host), false)
		_, _, err = plugin.client(t.Context(), plugin.pluginID)
		require.NoError(t, err)
		require.Same(t, conn, p.connections[key])
	}
	require.Equal(t, 5, testutil.CollectAndCount(reg, "grafana_router_plugin_grpc_request_duration_seconds"))

	connections := p.connections
	p.Close()
	for _, conn := range connections {
		require.Equal(t, connectivity.Shutdown, conn.conn.GetState())
	}
	_, _, err := p.pluginClients("localhost:50051", "grafana-appsdktest-app", manifest.GroupDefinition{}, definition.OperatorWebhooks{})
	require.ErrorContains(t, err, "closed")
}

func TestRemotePluginsWithoutBackendClient(t *testing.T) {
	conns := &pluginConnections{}
	clientV2, clientV3, err := conns.pluginClients("", "grafana-appsdktest-app", manifest.GroupDefinition{}, definition.OperatorWebhooks{})
	require.NoError(t, err)
	require.Nil(t, clientV2)
	require.Nil(t, clientV3)
	require.Empty(t, conns.connections)
}

type manifestTestPluginServer struct {
	pluginproto.UnimplementedAdmissionServiceServer
	pluginproto.UnimplementedConversionServiceServer
	pluginproto.UnimplementedRouteServiceServer
	calls chan string
}

func (s *manifestTestPluginServer) AdmissionReview(context.Context, *pluginproto.AdmissionReviewRequest) (*pluginproto.AdmissionReviewResponse, error) {
	s.calls <- "admission"
	return &pluginproto.AdmissionReviewResponse{}, nil
}

func (s *manifestTestPluginServer) ConvertObjects(context.Context, *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error) {
	s.calls <- "conversion"
	return &pluginproto.ConvertObjectsResponse{}, nil
}

func (s *manifestTestPluginServer) CallRoute(_ *pluginproto.CallRouteRequest, stream grpc.ServerStreamingServer[pluginproto.CallRouteResponse]) error {
	s.calls <- "route"
	return stream.Send(&pluginproto.CallRouteResponse{})
}

type manifestTestLegacyPluginServer struct {
	pluginv2.UnimplementedDiagnosticsServer
	pluginv2.UnimplementedResourceServer
}

func (s *manifestTestLegacyPluginServer) CheckHealth(_ context.Context, req *pluginv2.CheckHealthRequest) (*pluginv2.CheckHealthResponse, error) {
	return &pluginv2.CheckHealthResponse{
		Status:  pluginv2.CheckHealthResponse_OK,
		Message: req.PluginContext.PluginId,
	}, nil
}

func (s *manifestTestLegacyPluginServer) CallResource(req *pluginv2.CallResourceRequest, stream pluginv2.Resource_CallResourceServer) error {
	if err := stream.Send(&pluginv2.CallResourceResponse{Code: http.StatusOK, Body: []byte(req.Path)}); err != nil {
		return err
	}
	return stream.Send(&pluginv2.CallResourceResponse{Body: req.Body})
}

func TestRemotePluginsServesKindsWithoutBackendClient(t *testing.T) {
	storage := &manifestKindResourceClient{}
	p := newTestRemotePlugins(t, PluginDependencies{Unified: storage})
	entry := testDeployment("")
	folderScoped := false
	entry.Definition.Manifests[0].Versions[0].Kinds = []app.ManifestVersionKind{{
		Kind: "Thing", Plural: "things", Resource: "things", Scope: "Namespaced", FolderScoped: &folderScoped,
	}}
	handler, err := remoteBackend(t, p, entry, false).Load(t.Context())
	require.NoError(t, err)
	t.Cleanup(handler.(interface{ Destroy() }).Destroy)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := newAuthenticatedRequest(method, path, strings.NewReader(body))
		req.Header.Set("X-Access-Token", "test-token")
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res
	}
	root := "/apis/appsdktest.ext.grafana.app/v1alpha1"
	res := request(http.MethodGet, root, "")
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	var discovery metav1.APIResourceList
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &discovery))
	require.Len(t, discovery.APIResources, 1)
	require.Equal(t, "Thing", discovery.APIResources[0].Kind)
	require.Equal(t, "things", discovery.APIResources[0].Name)
	root += "/namespaces/default/things"
	res = request(http.MethodPost, root, `{"apiVersion":"appsdktest.ext.grafana.app/v1alpha1","kind":"Thing","metadata":{"name":"example"}}`)
	require.Equal(t, http.StatusCreated, res.Code, res.Body.String())
	require.NotNil(t, storage.created)
	require.Equal(t, "things", storage.created.Key.Resource)
	res = request(http.MethodGet, root+"/example", "")
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	require.Contains(t, res.Body.String(), `"name":"example"`)
	res = request(http.MethodGet, root+"/example/reload", "")
	require.Equal(t, http.StatusNotFound, res.Code, res.Body.String())
	require.Empty(t, p.connections)

	for _, tc := range []struct {
		name         string
		capabilities *app.AdmissionCapabilities
	}{
		{"mutation", &app.AdmissionCapabilities{Mutation: &app.MutationCapability{Operations: []app.AdmissionOperation{app.AdmissionOperationCreate}}}},
		{"validation", &app.AdmissionCapabilities{Validation: &app.ValidationCapability{Operations: []app.AdmissionOperation{app.AdmissionOperationCreate}}}},
	} {
		t.Run(tc.name+" requires a backend client", func(t *testing.T) {
			entry.Definition.Manifests[0].Versions[0].Kinds[0].Admission = tc.capabilities
			_, err := remoteBackend(t, p, entry, false).Load(t.Context())
			require.ErrorContains(t, err, "declares admission capabilities but has no plugin client")
		})
	}
}

type manifestKindResourceClient struct {
	resource.ResourceClient
	created *resourcepb.CreateRequest
}

func (c *manifestKindResourceClient) Create(_ context.Context, req *resourcepb.CreateRequest, _ ...grpc.CallOption) (*resourcepb.CreateResponse, error) {
	c.created = req
	return &resourcepb.CreateResponse{ResourceVersion: 1}, nil
}

func (c *manifestKindResourceClient) Read(_ context.Context, _ *resourcepb.ReadRequest, _ ...grpc.CallOption) (*resourcepb.ReadResponse, error) {
	return &resourcepb.ReadResponse{ResourceVersion: 1, Value: c.created.Value}, nil
}

// Remote manifests are moved off the deprecated routes when they are read, as
// manifests from files are, so the handler never sees those.
func TestPrepareRemotePluginMigratesDeprecatedRoutes(t *testing.T) {
	var plugin definition.PluginDefinition
	require.NoError(t, json.Unmarshal([]byte(`{
		"jsonData": {"id": "grafana-appsdktest-app", "type": "app"},
		"manifests": [{"appName": "grafana-appsdktest-app", "group": "appsdktest.ext.grafana.app", "preferredVersion": "v1alpha1",
			"versions": [{"name": "v1alpha1", "served": true, "routes": {"namespaced": {
				"/ping": {"get": {"responses": {"200": {"description": "OK"}}}}
			}}}]}]
	}`), &plugin))

	PrepareRemotePlugin(t.Context(), &plugin)
	got := plugin.Manifests[0].Versions[0]
	require.Contains(t, got.OpenAPI.Paths, "/namespaces/{namespace}/ping")
	require.Equal(t, app.ManifestVersionRoutes{}, got.Routes) //nolint:staticcheck // SA1019: checking it is cleared.
}

// The settings manifest is migrated as the manifests are, or its deprecated
// routes would be read as none.
func TestPrepareRemotePluginMigratesSettingsRoutes(t *testing.T) {
	var plugin definition.PluginDefinition
	require.NoError(t, json.Unmarshal([]byte(`{
		"jsonData": {"id": "example-app", "type": "app"},
		"settings": {"appName": "example-app", "group": "example-app", "preferredVersion": "`+definition.SettingsAPIVersion+`",
			"versions": [{"name": "`+definition.SettingsAPIVersion+`", "served": true, "routes": {"namespaced": {
				"/app/{name}/resources/ping": {"get": {"responses": {"200": {"description": "OK"}}}}
			}}}]}
	}`), &plugin))

	PrepareRemotePlugin(t.Context(), &plugin)
	require.Contains(t, plugin.Settings.Versions[0].OpenAPI.Paths, definition.SettingsResourcesRoot+"/ping")
}

// An HTTP operator gets only a v3 client, from baasbridge, and no connection.
func TestRemotePluginsHTTPClient(t *testing.T) {
	conns := &pluginConnections{}
	clientV2, clientV3, err := conns.pluginClients("http://127.0.0.1:8080", "grafana-appsdktest-app", manifest.GroupDefinition{}, definition.OperatorWebhooks{})
	require.NoError(t, err)
	require.Nil(t, clientV2)
	require.True(t, baasbridge.IsClient(clientV3)) //nolint:staticcheck
	require.Empty(t, conns.connections)

	_, _, err = conns.pluginClients("http://", "grafana-appsdktest-app", manifest.GroupDefinition{}, definition.OperatorWebhooks{})
	require.ErrorContains(t, err, "absolute http or https URL")
}

// An HTTP operator's hooks come from the group its backend serves, and its
// webhook paths from the deployment, or else from the app manifest's operator.
func TestRemotePluginsHTTPOperatorWebhooks(t *testing.T) {
	var calls []string
	operator := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		http.Error(w, "not an operator", http.StatusInternalServerError)
	}))
	t.Cleanup(operator.Close)

	entry := testDeployment(operator.URL)
	widgets := entry.Definition.Manifests[0]
	widgets.Versions[0].Kinds = []app.ManifestVersionKind{{Kind: "Widget", Plural: "widgets", Resource: "widgets", Scope: "Namespaced",
		Admission: &app.AdmissionCapabilities{Validation: &app.ValidationCapability{Operations: []app.AdmissionOperation{app.AdmissionOperationCreate}}}}}
	widgets.Operator = &app.ManifestOperatorInfo{Webhooks: &app.ManifestOperatorWebhookProperties{ValidationPath: "/from-manifest"}}
	p := newTestRemotePlugins(t, PluginDependencies{})
	review := func(entry definition.PluginDeployment) string {
		t.Helper()
		backend := remoteBackend(t, p, entry, false)
		_, client, err := backend.client(t.Context(), backend.pluginID)
		require.NoError(t, err)
		kind := &pluginproto.GroupVersionKind{}
		kind.SetGroup(widgets.Group)
		kind.SetVersion("v1alpha1")
		kind.SetKind("Widget")
		req := &pluginproto.AdmissionReviewRequest{}
		req.SetKind(kind)
		req.SetOperation(pluginproto.AdmissionReviewRequest_OPERATION_CREATE)
		req.SetObjectBytes([]byte(`{"metadata":{"name":"w"}}`))
		calls = nil
		_, err = client.AdmissionReview(t.Context(), req)
		require.Error(t, err, "the operator fails every call")
		require.Len(t, calls, 1)
		return calls[0]
	}

	require.Equal(t, "/from-manifest", review(entry), "without deployment webhooks, the manifest's operator names them")
	before := remoteBackend(t, p, entry, false).Key()

	entry.Webhooks = &definition.OperatorWebhooks{ValidationPath: "/from-deployment"}
	require.Equal(t, "/from-deployment", review(entry))
	require.NotEqual(t, before, remoteBackend(t, p, entry, false).Key(), "changing the paths reloads the backend")

	entry.Webhooks = &definition.OperatorWebhooks{}
	require.Equal(t, "/validate", review(entry), "a path the deployment leaves empty is the default")
}

func TestForwardRouteCredentials(t *testing.T) {
	requester := &identity.StaticRequester{AccessToken: "access", IDToken: "id"}

	header := http.Header{}
	require.NoError(t, forwardRouteCredentials(identity.WithRequester(t.Context(), requester), header))
	require.Equal(t, http.Header{"X-Access-Token": {"access"}, "X-Grafana-Id": {"id"}}, header,
		"without a declared check the operator authorizes the route, so it gets the access token")

	header = http.Header{}
	require.NoError(t, forwardRouteCredentials(baasbridge.WithDeclaredAccessChecked(identity.WithRequester(t.Context(), requester)), header)) //nolint:staticcheck
	require.Equal(t, http.Header{"X-Grafana-Id": {"id"}}, header, "a declared check already authorized the route")

	header = http.Header{}
	require.NoError(t, forwardRouteCredentials(t.Context(), header))
	require.Empty(t, header, "a request without a requester carries no credentials")
}

// A connection lives as long as a loaded handler uses it: superseded
// handlers keep it until they are destroyed, and the last release closes it.
func TestPluginConnectionClosesWithItsLastHandler(t *testing.T) {
	p := newTestRemotePlugins(t, PluginDependencies{MetricsRegister: prometheus.NewRegistry()})
	key := pluginConnectionKey{host: "localhost:50051", pluginID: "grafana-appsdktest-app"}

	releaseOld, err := p.acquireConnection(key.host, key.pluginID)
	require.NoError(t, err)
	releaseNew, err := p.acquireConnection(key.host, key.pluginID)
	require.NoError(t, err)
	c := p.connections[key]
	require.Equal(t, 2, c.refs)

	releaseOld()
	releaseOld() // releasing twice drops one reference
	require.Same(t, c, p.connections[key])
	require.NotEqual(t, connectivity.Shutdown, c.conn.GetState())

	releaseNew()
	require.NotContains(t, p.connections, key)
	require.Equal(t, connectivity.Shutdown, c.conn.GetState())

	// A new handler gets a new connection; one released after shutdown is a no-op.
	release, err := p.acquireConnection(key.host, key.pluginID)
	require.NoError(t, err)
	require.NotSame(t, c, p.connections[key])
	p.Close()
	release()
	_, err = p.acquireConnection(key.host, key.pluginID)
	require.ErrorContains(t, err, "closed")
}

// A handler that fails to load releases what Load acquired for it, also
// when the load panics and the router recovers it.
func TestPluginBackendLoadFailureReleases(t *testing.T) {
	for name, client := range map[string]PluginClientProvider{
		"error": func(context.Context, string) (plugins.Client, clientv3.Client, error) {
			return nil, nil, errors.New("unreachable")
		},
		"panic": func(context.Context, string) (plugins.Client, clientv3.Client, error) {
			panic("unreachable")
		},
	} {
		t.Run(name, func(t *testing.T) {
			acquired, released := 0, 0
			backend := &PluginBackend{
				pluginID: "grafana-appsdktest-app",
				client:   client,
				acquire: func() (func(), error) {
					acquired++
					return func() { released++ }, nil
				},
			}
			_, err := loadBackend(t.Context(), backend)
			require.ErrorContains(t, err, "unreachable")
			require.Equal(t, 1, acquired)
			require.Equal(t, 1, released)
		})
	}
}

// Only a gRPC deployment holds a connection; an HTTP operator, reached
// through baasbridge, takes no connection reference when it loads.
func TestRemotePluginsAcquireConnectionsOnlyForGRPCHosts(t *testing.T) {
	p := newTestRemotePlugins(t, PluginDependencies{})
	for host, acquires := range map[string]bool{
		"localhost:50051":       true,
		"http://127.0.0.1:8080": false,
	} {
		t.Run(host, func(t *testing.T) {
			backend := remoteBackend(t, p, testDeployment(host), false)
			require.Equal(t, acquires, backend.acquire != nil)
		})
	}
}

// An entry without a plugin ID, such as a core API's, reports no plugin, and
// its connection and requests are recorded under its API group, so core APIs
// on one host stay apart.
func TestRemotePluginsEntryWithoutPluginID(t *testing.T) {
	p := newTestRemotePlugins(t, PluginDependencies{})
	entry := definition.PluginDeployment{Host: "localhost:50051"}
	entry.Definition.JSONData.Type = plugins.TypeApp
	entry.Definition.Manifests = []*app.ManifestData{{
		AppName: "playlist", Group: "playlist.grafana.app",
		Versions: []app.ManifestVersion{{Name: "v1", Served: true}}, PreferredVersion: "v1",
	}}
	backend := remoteBackend(t, p, entry, true)

	_, ok := backend.PluginStatus()
	require.False(t, ok)
	require.Empty(t, backend.pluginID)
	require.Equal(t, "playlist.grafana.app", backend.metricsPluginID())

	release, err := backend.acquire()
	require.NoError(t, err)
	defer release()
	require.Contains(t, p.connections, pluginConnectionKey{host: "localhost:50051", pluginID: "playlist.grafana.app"})
}

type settingsDestroyStore struct {
	grafanarest.Storage
	destroyed int
}

func (s *settingsDestroyStore) Destroy() { s.destroyed++ }

// A settings backend destroys its store once: when its handler is retired, or
// when its load fails.
func TestPluginSettingsStoreLifecycle(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "retirement", true: "failed load"}[fail], func(t *testing.T) {
			store := &settingsDestroyStore{Storage: appsettings.NewLegacySettingsStore("example-app", "example-app", &pluginsettings.FakePluginSettings{})}
			deps := PluginDependencies{DualWrite: dualwrite.ProvideServiceForTests(nil), ContextProvider: namespacePluginContext{}, Unified: &resource.MockResourceClient{}, Settings: SettingsDependencies{ReadOnly: true, LegacyStore: func(context.Context, string) (grafanarest.Storage, error) { return store, nil }}}
			if fail {
				deps.ContextProvider = nil
			}
			plugin := definition.PluginDefinition{JSONData: plugins.JSONData{ID: "example-app", Type: plugins.TypeApp}}
			loadSettingsManifest(t.Context(), &plugin)
			b, err := newPluginSettingsBackend(plugin, func(context.Context, string) (plugins.Client, clientv3.Client, error) {
				return struct{ plugins.Client }{}, nil, nil
			}, deps)
			require.NoError(t, err)
			h, err := b.Load(t.Context())
			if fail {
				require.ErrorContains(t, err, "context provider")
			} else {
				require.NoError(t, err)
				require.Zero(t, store.destroyed)
				h.(interface{ Destroy() }).Destroy()
				h.(interface{ Destroy() }).Destroy()
			}
			require.Equal(t, 1, store.destroyed)
		})
	}
}

func TestRemotePluginsSettingsBackend(t *testing.T) {
	p := newTestRemotePlugins(t, PluginDependencies{})
	for _, tc := range []struct {
		host string
		want bool
	}{
		{host: "", want: false},
		{host: "example-app.plugins.svc:10000", want: true},
		// A BaaS HTTP host serves v3 only, and settings use v2.
		{host: "https://example-app.baas.example", want: false},
	} {
		t.Run(tc.host, func(t *testing.T) {
			backend, err := p.SettingsBackend(t.Context(), definition.PluginDeployment{
				Host:       tc.host,
				Definition: definition.PluginDefinition{JSONData: plugins.JSONData{ID: "example-app", Type: plugins.TypeApp}},
			})
			require.NoError(t, err)
			b := backend.(*PluginBackend)
			require.Equal(t, "example-app", b.Group().Name)
			require.Equal(t, "plugins", b.Source())
			require.True(t, strings.HasPrefix(b.Key(), "plugins:settings:example-app:"), b.Key())
			status, ok := b.PluginStatus()
			require.True(t, ok)
			require.Equal(t, tc.want, status.HasBackend)
			require.Equal(t, tc.want, b.acquire != nil)
		})
	}

	_, err := p.SettingsBackend(t.Context(), definition.PluginDeployment{
		Definition: definition.PluginDefinition{JSONData: plugins.JSONData{ID: "example", Type: plugins.TypeApp}},
	})
	require.ErrorContains(t, err, "invalid app plugin ID")
}

// testPluginManifest declares the test deployment's group with a kind its app
// manifest does not have.
const testPluginManifest = `{
	"apiVersion": "app.grafana.app/v1alpha1",
	"kind": "PluginManifest",
	"spec": {
		"id": "grafana-appsdktest-app",
		"server": true,
		"apis": [{
			"group": "grafana-appsdktest-app",
			"versions": [{"name": "v1", "served": true}],
			"kinds": {"Settings": {"resource": "app", "versions": {"v1": {"health": {},
				"schemas": {"Settings": {"type": "object", "properties": {"spec": {"type": "object"}}}}
			}}}}
		}, {
			"group": "appsdktest.ext.grafana.app",
			"versions": [{"name": "v1alpha1", "served": true}],
			"kinds": {"Thing": {"resource": "things", "versions": {"v1alpha1": {
				"schemas": {"Thing": {"type": "object", "properties": {"spec": {"type": "object"}}}}
			}}}}
		}]
	}
}`

func testDeploymentWithPluginManifest(t *testing.T, plugin string) definition.PluginDeployment {
	t.Helper()
	entry := testDeployment(testDeploymentHost)
	raw, err := json.Marshal(entry)
	require.NoError(t, err)
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &fields))
	var def map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(fields["definition"], &def))
	def["plugin"] = json.RawMessage(plugin)
	fields["definition"], err = json.Marshal(def)
	require.NoError(t, err)
	raw, err = json.Marshal(fields)
	require.NoError(t, err)

	var decoded definition.PluginDeployment
	require.NoError(t, json.Unmarshal(raw, &decoded))
	return decoded
}

func TestRemoteSettingsVersionMatchesDiscovery(t *testing.T) {
	p := newTestRemotePlugins(t, PluginDependencies{})
	entry := testDeploymentWithPluginManifest(t, testPluginManifest)
	PrepareRemotePlugin(t.Context(), &entry.Definition)
	_, err := p.SettingsBackend(t.Context(), entry)
	require.ErrorContains(t, err, `unsupported settings version "v1"`)
	require.Contains(t, remoteBackend(t, p, entry, false).def.Kinds, "Thing")

	entry = testDeploymentWithPluginManifest(t, strings.ReplaceAll(testPluginManifest, `"v1"`, `"v0alpha1"`))
	PrepareRemotePlugin(t.Context(), &entry.Definition)
	backend, err := p.SettingsBackend(t.Context(), entry)
	require.NoError(t, err)
	require.Equal(t, entry.Definition.Settings.Versions[0].Name, backend.Group().PreferredVersion.Version)
}

func TestRemotePluginsPrefersPluginManifest(t *testing.T) {
	p := newTestRemotePlugins(t, PluginDependencies{})
	entry := testDeploymentWithPluginManifest(t, testPluginManifest)
	require.NotNil(t, entry.Definition.Plugin)

	backend := remoteBackend(t, p, entry, false)
	require.Contains(t, backend.def.Kinds, "Thing", "the declared group is served, not one converted from the app manifest")

	without := remoteBackend(t, p, testDeployment(testDeploymentHost), false)
	require.Empty(t, without.def.Kinds)
}

func TestRemotePluginKeyTracksOnlyServedGroup(t *testing.T) {
	p := newTestRemotePlugins(t, PluginDependencies{})
	key := func(raw string) string {
		entry := testDeploymentWithPluginManifest(t, raw)
		PrepareRemotePlugin(t.Context(), &entry.Definition)
		return remoteBackend(t, p, entry, false).Key()
	}

	before := key(testPluginManifest)
	require.Equal(t, before, key(strings.ReplaceAll(testPluginManifest, `"v1"`, `"v2"`)))
	require.NotEqual(t, before, key(strings.ReplaceAll(testPluginManifest, `"Thing"`, `"Widget"`)))
}

func TestRemotePluginRejectsUndeclaredGroup(t *testing.T) {
	entry := testDeploymentWithPluginManifest(t, testPluginManifest)
	stale := &app.ManifestData{Group: "stale.ext.grafana.app", Versions: []app.ManifestVersion{{Name: "v1", Served: true}}}
	entry.Definition.Manifests = append(entry.Definition.Manifests, stale)
	_, err := newTestRemotePlugins(t, PluginDependencies{}).Backend(entry, stale.Group, false)
	require.ErrorContains(t, err, "does not declare group")
}

func TestPrepareRemotePluginPrefersPluginManifest(t *testing.T) {
	t.Run("an entry with only a plugin manifest", func(t *testing.T) {
		entry := testDeploymentWithPluginManifest(t, testPluginManifest)
		entry.Definition.JSONData = plugins.JSONData{}
		entry.Definition.Manifests = nil

		PrepareRemotePlugin(t.Context(), &entry.Definition)
		require.Equal(t, "grafana-appsdktest-app", entry.Definition.JSONData.ID)
		require.Equal(t, plugins.TypeApp, entry.Definition.JSONData.Type)
		require.True(t, entry.Definition.JSONData.Backend)
		require.NotNil(t, entry.Definition.Plugin)
		require.Len(t, entry.Definition.Manifests, 1)
		require.Equal(t, "appsdktest.ext.grafana.app", entry.Definition.Manifests[0].Group, "the app manifests are derived from the plugin manifest")
		require.NotNil(t, entry.Definition.Settings)
		require.Equal(t, "grafana-appsdktest-app", entry.Definition.Settings.Group)
	})

	// The entry's app manifests can carry what a plugin manifest cannot, such
	// as an HTTP operator's webhooks.
	t.Run("only matching operator metadata is kept", func(t *testing.T) {
		entry := testDeploymentWithPluginManifest(t, testPluginManifest)
		entry.Definition.Manifests[0].Operator = &app.ManifestOperatorInfo{URL: "https://operator.example"}
		entry.Definition.Manifests = append(entry.Definition.Manifests, &app.ManifestData{Group: "stale.ext.grafana.app"})

		PrepareRemotePlugin(t.Context(), &entry.Definition)
		require.Len(t, entry.Definition.Manifests, 1)
		operator := entry.Definition.AppManifest("appsdktest.ext.grafana.app").Operator
		require.NotNil(t, operator)
		require.Equal(t, "https://operator.example", operator.URL)
		backend := remoteBackend(t, newTestRemotePlugins(t, PluginDependencies{}), entry, false)
		published := publishedManifests([]Backend{backend}, nil)[backend.Group().Name]
		require.NotNil(t, published)
		require.Len(t, published.Versions, 1)
		require.Len(t, published.Versions[0].Kinds, 1)
		require.Equal(t, "Thing", published.Versions[0].Kinds[0].Kind)
		require.NotNil(t, entry.Definition.Settings, "settings come from the plugin manifest")
	})

	// The publisher completed the settings group, so the router does not
	// derive it again from plugin.json.
	t.Run("the settings group is served as declared", func(t *testing.T) {
		entry := testDeploymentWithPluginManifest(t, testPluginManifest)
		entry.Definition.JSONData.Routes = []*plugins.Route{{Path: "upstream", URL: "https://upstream.example"}}

		PrepareRemotePlugin(t.Context(), &entry.Definition)
		for path := range entry.Definition.Settings.Versions[0].OpenAPI.Paths {
			require.NotContains(t, path, "/proxy/")
		}
	})
}

// A deployment written by a newer plugin SDK still serves, from its app
// manifests.
func TestPrepareRemotePluginFallsBackFromUnreadablePluginManifest(t *testing.T) {
	entry := testDeploymentWithPluginManifest(t, `{
		"apiVersion": "app.grafana.app/v1alpha1",
		"kind": "PluginManifest",
		"spec": {"id": "grafana-appsdktest-app", "server": true, "notYetKnown": true}
	}`)
	require.Nil(t, entry.Definition.Plugin, "the entry is decoded without it")

	PrepareRemotePlugin(t.Context(), &entry.Definition)
	require.Len(t, entry.Definition.Manifests, 1)
	require.Equal(t, "appsdktest.ext.grafana.app", entry.Definition.Manifests[0].Group)
	require.NotNil(t, entry.Definition.Plugin, "one is built from the app manifests")
	_, ok := entry.Definition.Group("appsdktest.ext.grafana.app")
	require.True(t, ok)

	p := newTestRemotePlugins(t, PluginDependencies{})
	backend := remoteBackend(t, p, entry, false)
	require.Equal(t, "appsdktest.ext.grafana.app", backend.Group().Name)
}

// An entry from a publisher that does not send a plugin manifest gets one,
// with what cannot be converted left out and the rest still served.
func TestPrepareRemotePluginFillsPluginManifest(t *testing.T) {
	entry := testDeployment(testDeploymentHost)
	// Its preferred version is not served, which a group definition refuses.
	mismatched := &app.ManifestData{
		AppName: "grafana-appsdktest-app", Group: "mismatched.ext.grafana.app", PreferredVersion: "v2",
		Versions: []app.ManifestVersion{
			{Name: "v1", Served: true, Kinds: []app.ManifestVersionKind{{Kind: "Thing", Plural: "Things", Scope: "Namespaced"}}},
			{Name: "v2", Served: false, Kinds: []app.ManifestVersionKind{{Kind: "Thing", Plural: "Things", Scope: "Namespaced"}}},
		},
	}
	entry.Definition.Manifests = append(entry.Definition.Manifests, mismatched)

	PrepareRemotePlugin(t.Context(), &entry.Definition)
	require.NotNil(t, entry.Definition.Plugin)
	_, ok := entry.Definition.Group("appsdktest.ext.grafana.app")
	require.True(t, ok, "the group that converts is kept")
	_, ok = entry.Definition.Group("mismatched.ext.grafana.app")
	require.False(t, ok, "the group that does not is left out")
	_, ok = entry.Definition.Group("grafana-appsdktest-app")
	require.True(t, ok, "the settings group is completed")
	require.NotNil(t, entry.Definition.Settings)
	require.Len(t, entry.Definition.Manifests, 2, "the source can still count skipped groups")

	p := newTestRemotePlugins(t, PluginDependencies{})
	_, err := p.Backend(entry, entry.Definition.Manifests[1].Group, false)
	require.ErrorContains(t, err, "does not declare group")
	require.Equal(t, "appsdktest.ext.grafana.app", remoteBackend(t, p, entry, false).Group().Name)
}

// A publisher that predates the plugin field, or a bridge entry, which has no
// plugin ID, sends only app manifests: the group is converted from them.
func TestRemotePluginsServeAnEntryWithoutPluginManifest(t *testing.T) {
	p := newTestRemotePlugins(t, PluginDependencies{})
	for name, entry := range map[string]definition.PluginDeployment{
		"plugin entry": testDeployment(testDeploymentHost),
		"bridge entry": {Host: testDeploymentHost, Definition: definition.PluginDefinition{Manifests: testDeployment("").Definition.Manifests}},
	} {
		t.Run(name, func(t *testing.T) {
			PrepareRemotePlugin(t.Context(), &entry.Definition)
			backend := remoteBackend(t, p, entry, false)
			group, ok := backend.GroupDefinition()
			require.True(t, ok)
			require.Equal(t, "appsdktest.ext.grafana.app", group.Group)
			require.Len(t, group.Versions, 1)
			published, ok := backendManifest(backend)
			require.True(t, ok, "the app manifest is still published")
			require.Equal(t, group.Group, published.Group)
			require.Equal(t, "grafana-appsdktest-app", published.AppName, "clients find a plugin's pages by its app name")

			wrapped, ok := (&wrappedBackend{Backend: backend}).GroupDefinition()
			require.True(t, ok)
			require.Equal(t, group, wrapped)
		})
	}

	_, ok := (&wrappedBackend{Backend: &fakeBackend{}}).GroupDefinition()
	require.False(t, ok)
}

// Discovery publishes a plugin's ID and title with its group, from the plugin
// manifest, and none of its access or roles.
func TestRemotePluginsPublishThePluginsAppInfo(t *testing.T) {
	plugin := strings.Replace(testPluginManifest, `"server": true,`, `"server": true, "title": "Test App",
		"access": {"kinds": [{"group": "folder.grafana.app", "resource": "folders", "actions": ["get"]}]},
		"roles": {"declare": {"reader": {"title": "Reader", "kinds": [{"group": "appsdktest.ext.grafana.app", "kind": "Thing", "verbs": ["get"]}]},
			"other": {"title": "Other", "kinds": [{"group": "grafana-appsdktest-app", "kind": "Settings", "verbs": ["get"]}]}}},`, 1)
	entry := testDeploymentWithPluginManifest(t, plugin)
	PrepareRemotePlugin(t.Context(), &entry.Definition)
	require.NotNil(t, entry.Definition.Plugin)

	p := newTestRemotePlugins(t, PluginDependencies{})
	backend := remoteBackend(t, p, entry, false)
	published, ok := backendManifest(backend)
	require.True(t, ok)
	require.Equal(t, "grafana-appsdktest-app", published.AppName)
	require.Equal(t, "Test App", published.AppDisplayName)
	doc, err := appManifestJSON(published)
	require.NoError(t, err)
	var served appmanifestv1alpha2.AppManifest
	require.NoError(t, json.Unmarshal(doc, &served))
	require.Nil(t, served.Spec.ExtraPermissions, "access is not published")
	require.Empty(t, served.Spec.Roles, "roles are not published")
	require.Nil(t, served.Spec.RoleBindings, "role bindings are not published")

	retitled := testDeploymentWithPluginManifest(t, strings.Replace(plugin, `"title": "Test App"`, `"title": "Renamed"`, 1))
	PrepareRemotePlugin(t.Context(), &retitled.Definition)
	require.NotEqual(t, backend.Key(), remoteBackend(t, p, retitled, false).Key(), "a new title republishes the document")
}

// A kind that moves between versions is served from its first version, and the
// mismatch is logged once, also for a bridge entry, which has no plugin ID.
func TestPrepareRemotePluginWarnsAboutKindDifferences(t *testing.T) {
	manifestWith := func(group, plural, scope string) *app.ManifestData {
		kind := func(plural, scope string) []app.ManifestVersionKind {
			return []app.ManifestVersionKind{{Kind: "Thing", Plural: plural, Resource: strings.ToLower(plural), Scope: scope}}
		}
		return &app.ManifestData{AppName: "moves", Group: group, PreferredVersion: "v1", Versions: []app.ManifestVersion{
			{Name: "v1", Served: true, Kinds: kind("Things", "Namespaced")},
			{Name: "v2", Served: true, Kinds: kind(plural, scope)},
		}}
	}
	for name, tc := range map[string]struct {
		group, plural, scope string
		warns                int
	}{
		"resource": {"moves-resource.ext.grafana.app", "Widgets", "Namespaced", 1},
		"scope":    {"moves-scope.ext.grafana.app", "Things", "Cluster", 1},
		"same":     {"moves-nowhere.ext.grafana.app", "Things", "Namespaced", 0},
	} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			ctx := logging.Context(t.Context(), logging.NewSLogLogger(slog.NewTextHandler(&logs, nil)))
			for range 2 {
				plugin := definition.PluginDefinition{Manifests: []*app.ManifestData{manifestWith(tc.group, tc.plural, tc.scope), nil}}
				PrepareRemotePlugin(ctx, &plugin)
				group, err := plugin.APIGroup(tc.group)
				require.NoError(t, err, "the group is still served")
				require.Equal(t, "things", group.Kinds["Thing"].Resource)
			}
			require.Equal(t, tc.warns, strings.Count(logs.String(), "kind properties differ between versions"), logs.String())
			if tc.warns > 0 {
				require.Contains(t, logs.String(), tc.group)
			}
		})
	}
}
