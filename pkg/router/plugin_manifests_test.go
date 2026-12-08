package router

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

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

	"github.com/grafana/grafana-app-sdk/app"
	appclientv3 "github.com/grafana/grafana-app-sdk/plugin/client/v3"
	pluginv3 "github.com/grafana/grafana-app-sdk/plugin/genproto/grafana/plugin/v3"
	sdkbackend "github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/baasbridge" //nolint:staticcheck
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

const pluginManifestsFixture = `{
	"key": "2026-09-16T01:31:44Z",
	"plugins": [
		{
			"definition": {
				"jsonData": {"id": "grafana-appsdktest-app", "type": "app", "name": "Test App"},
				"manifests": [{
					"appName": "grafana-appsdktest-app",
					"group": "appsdktest.ext.grafana.app",
					"versions": [{"name": "v1alpha1", "served": true}],
					"preferredVersion": "v1alpha1"
				}]
			},
			"host": "grafana-appsdktest-app-operator.grafana-router-plugins.svc.cluster.local.:50051"
		},
		{
			"definition": {
				"jsonData": {"id": "no-manifest-plugin", "type": "app", "name": "No Manifest"}
			}
		}
	]
}`

func TestFetchPluginManifests_DecodesDeploymentsEnvelope(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(pluginManifestsFixture))
	}))
	defer srv.Close()

	deployment, err := fetchPluginManifests(t.Context(), srv.Client(), srv.URL)
	require.NoError(t, err)
	require.Equal(t, "2026-09-16T01:31:44Z", deployment.Key)
	require.Len(t, deployment.Plugins, 2)

	first := deployment.Plugins[0]
	require.Equal(t, "grafana-appsdktest-app", first.Definition.JSONData.ID)
	require.Len(t, first.Definition.Manifests, 1)
	require.Equal(t, "appsdktest.ext.grafana.app", first.Definition.Manifests[0].Group)
	require.Equal(t, "grafana-appsdktest-app-operator.grafana-router-plugins.svc.cluster.local.:50051", first.Host)

	second := deployment.Plugins[1]
	require.Equal(t, "no-manifest-plugin", second.Definition.JSONData.ID)
	require.Empty(t, second.Definition.Manifests)
}

func TestPluginManifestsTarget_PollsFiltersAndSkipsEntriesWithoutManifest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		srv := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(pluginManifestsFixture))
		}))
		_ = srv.Client()
		defer srv.Close()

		target, err := newPluginManifestsTarget(SourcePlugins, srv.URL, nil, srv.Client(), defaultPluginGRPCConfig(), PluginDependencies{})
		require.NoError(t, err)

		ctx, cancel := context.WithCancel(t.Context())
		dirty := make(chan struct{}, 1)
		go target.run(ctx, dirty)
		defer cancel()

		// Finish discovery and reconciliation before inspecting the served groups.
		synctest.Wait()

		require.True(t, len(target.Backends()) == 1)

		backends := target.Backends()
		require.Equal(t, "appsdktest.ext.grafana.app", backends[0].Group().Name)
		require.Contains(t, backends[0].Key(), "plugins:grafana-appsdktest-app:")
	})
}

func TestPluginManifestsTarget_GroupRegexNarrowsToMatchingGroups(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(pluginManifestsFixture))
	}))
	defer srv.Close()

	patterns := CompileGroupPatterns([]string{"*.internal"})

	target, err := newPluginManifestsTarget(SourcePlugins, srv.URL, patterns, srv.Client(), defaultPluginGRPCConfig(), PluginDependencies{})
	require.NoError(t, err)

	target.poll(t.Context(), make(chan struct{}, 1))
	require.Empty(t, target.Backends(), "appsdktest.ext.grafana.app must not match *.internal")
}

func TestPluginManifestsTarget_SignalsDirtyOnlyOnKeySetChange(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(pluginManifestsFixture))
	}))
	defer srv.Close()

	target, err := newPluginManifestsTarget(SourcePlugins, srv.URL, nil, srv.Client(), defaultPluginGRPCConfig(), PluginDependencies{})
	require.NoError(t, err)

	ctx := t.Context()
	dirty := make(chan struct{}, 1)

	target.poll(ctx, dirty)
	require.Len(t, target.Backends(), 1)
	select {
	case <-dirty:
	default:
		t.Fatal("expected dirty to be signaled on the first poll (empty -> non-empty key set)")
	}

	target.poll(ctx, dirty)
	require.Len(t, target.Backends(), 1)
	select {
	case <-dirty:
		t.Fatal("dirty must not be signaled when the discovered key set is unchanged")
	default:
	}
}

func TestPluginManifestsTarget_FailedPollLeavesLastKnownGoodSnapshot(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	target, err := newPluginManifestsTarget(SourcePlugins, srv.URL, nil, srv.Client(), defaultPluginGRPCConfig(), PluginDependencies{})
	require.NoError(t, err)

	// Seed a snapshot as if a previous poll had succeeded, then confirm a
	// failed poll doesn't clear it -- same last-known-good invariant as
	// aggregateTarget.
	seeded := []Backend{&PluginBackend{key: "seeded"}}
	storeBackends(&target.PolledSource, seeded...)

	target.poll(t.Context(), make(chan struct{}, 1))
	require.Equal(t, seeded, target.Backends())
}

func TestNewPluginManifestsTarget_RejectsNonAbsoluteURL(t *testing.T) {
	for _, badURL := range []string{"", "/just/a/path", "plugins.example.invalid"} {
		t.Run(badURL, func(t *testing.T) {
			_, err := newPluginManifestsTarget(SourcePlugins, badURL, nil, http.DefaultClient, defaultPluginGRPCConfig(), PluginDependencies{})
			require.ErrorContains(t, err, "must be absolute")
		})
	}
}

func TestPluginManifestsTargetReloadsOnHostChange(t *testing.T) {
	body := pluginManifestsFixture
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	target, err := newPluginManifestsTarget(SourcePlugins, srv.URL, nil, srv.Client(), defaultPluginGRPCConfig(), PluginDependencies{})
	require.NoError(t, err)
	dirty := make(chan struct{}, 1)
	target.poll(t.Context(), dirty)
	require.Len(t, target.Backends(), 1)
	first := target.Backends()[0]
	<-dirty
	body = strings.ReplaceAll(body, "grafana-appsdktest-app-operator.grafana-router-plugins.svc.cluster.local.:50051", "replacement:50051")
	target.poll(t.Context(), dirty)
	require.Len(t, target.Backends(), 1)
	second := target.Backends()[0]
	require.NotEqual(t, first.Key(), second.Key())
	require.Len(t, dirty, 1)
}

func TestPluginManifestsTargetRemoteClient(t *testing.T) {
	body := pluginManifestsFixture
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	reg := prometheus.NewRegistry()
	target, err := newPluginManifestsTarget(SourcePlugins, srv.URL, nil, srv.Client(), defaultPluginGRPCConfig(), PluginDependencies{MetricsRegister: reg})
	require.NoError(t, err)
	t.Cleanup(target.closeConnections)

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
		pluginv3.RegisterAdmissionServiceServer(server, backend)
		pluginv3.RegisterConversionServiceServer(server, backend)
		pluginv3.RegisterRouteServiceServer(server, backend)
		legacyBackend := &manifestTestLegacyPluginServer{}
		pluginv2.RegisterDiagnosticsServer(server, legacyBackend)
		pluginv2.RegisterResourceServer(server, legacyBackend)
		go func() { _ = server.Serve(listener) }()
		t.Cleanup(server.Stop)

		host := listener.Addr().String()
		body = strings.ReplaceAll(pluginManifestsFixture, "grafana-appsdktest-app-operator.grafana-router-plugins.svc.cluster.local.:50051", host)
		target.poll(t.Context(), make(chan struct{}, 1))
		require.Len(t, target.Backends(), 1)
		plugin := target.Backends()[0].(*PluginBackend)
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

		_, err = client.AdmissionReview(ctx, &pluginv3.AdmissionReviewRequest{})
		require.NoError(t, err)
		_, err = client.ConvertObjects(ctx, &pluginv3.ConvertObjectsRequest{})
		require.NoError(t, err)
		stream, err := client.CallRoute(ctx, &pluginv3.CallRouteRequest{})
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
			require.Equal(t, uint64(calls), histogramCount(t, target.requestDuration.WithLabelValues(plugin.pluginID, method, "OK")), method)
		}
		require.Len(t, traceparents, 5)
		for range 5 {
			require.Contains(t, <-traceparents, traceID.String(), "the plugin call continues the caller's trace")
		}

		key := pluginConnectionKey{host: host, pluginID: plugin.pluginID}
		conn := target.connections[key]
		require.NotNil(t, conn)
		target.poll(t.Context(), make(chan struct{}, 1))
		plugin = target.Backends()[0].(*PluginBackend)
		_, _, err = plugin.client(t.Context(), plugin.pluginID)
		require.NoError(t, err)
		require.Same(t, conn, target.connections[key])
	}
	require.Equal(t, 5, testutil.CollectAndCount(reg, "grafana_router_plugin_grpc_request_duration_seconds"))

	connections := target.connections
	target.closeConnections()
	for _, conn := range connections {
		require.Equal(t, connectivity.Shutdown, conn.conn.GetState())
	}
	_, _, err = target.pluginClients("localhost:50051", "grafana-appsdktest-app", nil)
	require.ErrorContains(t, err, "closed")
}

func TestPluginManifestsTargetWithoutBackendClient(t *testing.T) {
	target := &pluginConnections{}
	clientV2, clientV3, err := target.pluginClients("", "grafana-appsdktest-app", nil)
	require.NoError(t, err)
	require.Nil(t, clientV2)
	require.Nil(t, clientV3)
	require.Empty(t, target.connections)
}

type manifestTestPluginServer struct {
	pluginv3.UnimplementedAdmissionServiceServer
	pluginv3.UnimplementedConversionServiceServer
	pluginv3.UnimplementedRouteServiceServer
	calls chan string
}

func (s *manifestTestPluginServer) AdmissionReview(context.Context, *pluginv3.AdmissionReviewRequest) (*pluginv3.AdmissionReviewResponse, error) {
	s.calls <- "admission"
	return &pluginv3.AdmissionReviewResponse{}, nil
}

func (s *manifestTestPluginServer) ConvertObjects(context.Context, *pluginv3.ConvertObjectsRequest) (*pluginv3.ConvertObjectsResponse, error) {
	s.calls <- "conversion"
	return &pluginv3.ConvertObjectsResponse{}, nil
}

func (s *manifestTestPluginServer) CallRoute(_ *pluginv3.CallRouteRequest, stream grpc.ServerStreamingServer[pluginv3.CallRouteResponse]) error {
	s.calls <- "route"
	return stream.Send(&pluginv3.CallRouteResponse{})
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

func TestPluginManifestsTargetServesKindsWithoutBackendClient(t *testing.T) {
	var deployment definition.PluginDeployments
	require.NoError(t, json.Unmarshal([]byte(pluginManifestsFixture), &deployment))
	entry := &deployment.Plugins[0]
	entry.Host = ""
	folderScoped := false
	entry.Definition.Manifests[0].Versions[0].Kinds = []app.ManifestVersionKind{{
		Kind: "Thing", Plural: "things", Resource: "things", Scope: "Namespaced", FolderScoped: &folderScoped,
	}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewEncoder(w).Encode(deployment))
	}))
	defer srv.Close()
	storage := &manifestKindResourceClient{}
	target, err := newPluginManifestsTarget(SourcePlugins, srv.URL, nil, srv.Client(), defaultPluginGRPCConfig(), PluginDependencies{Unified: storage})
	require.NoError(t, err)
	target.poll(t.Context(), make(chan struct{}, 1))
	require.Len(t, target.Backends(), 1)
	handler, err := target.Backends()[0].Load(t.Context())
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
	require.Empty(t, target.connections)

	for _, tc := range []struct {
		name         string
		capabilities *app.AdmissionCapabilities
	}{
		{"mutation", &app.AdmissionCapabilities{Mutation: &app.MutationCapability{Operations: []app.AdmissionOperation{app.AdmissionOperationCreate}}}},
		{"validation", &app.AdmissionCapabilities{Validation: &app.ValidationCapability{Operations: []app.AdmissionOperation{app.AdmissionOperationCreate}}}},
	} {
		t.Run(tc.name+" requires a backend client", func(t *testing.T) {
			entry.Definition.Manifests[0].Versions[0].Kinds[0].Admission = tc.capabilities
			target.poll(t.Context(), make(chan struct{}, 1))
			require.Len(t, target.Backends(), 1)
			_, err := target.Backends()[0].Load(t.Context())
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

func TestPluginManifestsTargetMultipleManifests(t *testing.T) {
	var deployment definition.PluginDeployments
	require.NoError(t, json.Unmarshal([]byte(pluginManifestsFixture), &deployment))
	first := deployment.Plugins[0].Definition.Manifests[0]
	second := *first
	second.Group = "second.ext.grafana.app"
	deployment.Plugins[0].Definition.Manifests = []*app.ManifestData{
		first, nil, {Group: "dashboard.grafana.app"}, &second,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewEncoder(w).Encode(deployment))
	}))
	defer srv.Close()
	target, err := newPluginManifestsTarget(SourcePlugins, srv.URL, nil, srv.Client(), defaultPluginGRPCConfig(), PluginDependencies{})
	require.NoError(t, err)
	dirty := make(chan struct{}, 1)
	target.poll(t.Context(), dirty)
	backends := target.Backends()
	require.Len(t, backends, 2)
	require.Equal(t, first.Group, backends[0].Group().Name)
	require.Equal(t, second.Group, backends[1].Group().Name)
	require.NotEqual(t, backends[0].Key(), backends[1].Key())
	require.Len(t, dirty, 1)
	<-dirty
	target.poll(t.Context(), dirty)
	require.Empty(t, dirty)
	second.Versions = append(append([]app.ManifestVersion(nil), second.Versions...), app.ManifestVersion{Name: "v2", Served: true})
	target.poll(t.Context(), dirty)
	updated := target.Backends()
	require.Equal(t, backends[0].Key(), updated[0].Key(), "a sibling change must preserve this group's handler and watches")
	require.NotEqual(t, backends[1].Key(), updated[1].Key())

	deployment.Plugins[0].Definition.JSONData.Info.Version = "2"
	target.poll(t.Context(), dirty)
	for i, backend := range target.Backends() {
		require.NotEqual(t, updated[i].Key(), backend.Key(), "shared metadata changes affect every group")
		require.Equal(t, "2", backend.(*PluginBackend).info.Version)
	}
}

// Manifests from the feed are moved off the deprecated routes when they are
// read, as manifests from files are, so the handler never sees those.
func TestFetchPluginManifestsMigratesDeprecatedRoutes(t *testing.T) {
	var payload map[string]any
	require.NoError(t, json.Unmarshal([]byte(pluginManifestsFixture), &payload))
	plugin := payload["plugins"].([]any)[0].(map[string]any)["definition"].(map[string]any)
	manifest := plugin["manifests"].([]any)[0].(map[string]any)
	version := manifest["versions"].([]any)[0].(map[string]any)
	version["routes"] = map[string]any{"namespaced": map[string]any{
		"/ping": map[string]any{"get": map[string]any{"responses": map[string]any{"200": map[string]any{"description": "OK"}}}},
	}}
	delete(version, "openapi")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewEncoder(w).Encode(payload))
	}))
	defer srv.Close()

	deployment, err := fetchPluginManifests(t.Context(), srv.Client(), srv.URL)
	require.NoError(t, err)
	got := deployment.Plugins[0].Definition.Manifests[0].Versions[0]
	require.Contains(t, got.OpenAPI.Paths, "/namespaces/{namespace}/ping")
	require.Equal(t, app.ManifestVersionRoutes{}, got.Routes) //nolint:staticcheck // SA1019: checking it is cleared.
}

// The settings manifest from the feed is migrated as the manifests are, or
// its deprecated routes would be read as none.
func TestFetchPluginManifestsMigratesSettingsRoutes(t *testing.T) {
	var payload map[string]any
	require.NoError(t, json.Unmarshal([]byte(pluginManifestsFixture), &payload))
	plugin := payload["plugins"].([]any)[0].(map[string]any)["definition"].(map[string]any)
	plugin["jsonData"].(map[string]any)["type"] = "app"
	plugin["settings"] = map[string]any{
		"appName": "example-app", "group": "example-app", "preferredVersion": definition.SettingsAPIVersion,
		"versions": []any{map[string]any{
			"name": definition.SettingsAPIVersion, "served": true,
			"routes": map[string]any{"namespaced": map[string]any{
				"/app/{name}/resources/ping": map[string]any{"get": map[string]any{"responses": map[string]any{"200": map[string]any{"description": "OK"}}}},
			}},
		}},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewEncoder(w).Encode(payload))
	}))
	defer srv.Close()

	deployment, err := fetchPluginManifests(t.Context(), srv.Client(), srv.URL)
	require.NoError(t, err)
	got := deployment.Plugins[0].Definition.Settings.Versions[0]
	require.Contains(t, got.OpenAPI.Paths, definition.SettingsResourcesRoot+"/ping")
}

func TestPluginManifestsTargetValidatesPluginIDs(t *testing.T) {
	entry := func(id, group string) string {
		return `{"definition": {"jsonData": {"id": "` + id + `", "type": "app"}, "manifests": [{
			"appName": "app", "group": "` + group + `",
			"versions": [{"name": "v1", "served": true}], "preferredVersion": "v1"}]}}`
	}
	for _, tc := range []struct {
		name    string
		source  string
		id      string
		group   string
		loaded  bool
		skipped int
	}{
		{name: "plugin", source: SourcePlugins, id: "example-app", group: "example.ext.grafana.app", loaded: true},
		{name: "plugin without an ID", source: SourcePlugins, id: "", group: "example.ext.grafana.app", skipped: 1},
		{name: "plugin ID with a dot", source: SourcePlugins, id: "folder.grafana.app", group: "example.ext.grafana.app", skipped: 1},
		{name: "plugin ID without a hyphen", source: SourcePlugins, id: "example", group: "example.ext.grafana.app", skipped: 1},
		{name: "core API without an ID", source: SourceCore, id: "", group: "playlist.grafana.app", loaded: true},
		{name: "plugin claiming a core group", source: SourcePlugins, id: "example-app", group: "playlist.grafana.app", skipped: 1},
		{name: "core API serving any core group", source: SourceCore, id: "", group: "dashboard.grafana.app", loaded: true},
		{name: "bridge without an ID", source: SourceBridge, id: "", group: "example.ext.grafana.app", loaded: true},
		{name: "bridge with an invalid ID", source: SourceBridge, id: "bridge.grafana.app", group: "example.ext.grafana.app", skipped: 1},
		{name: "core API with an invalid ID", source: SourceCore, id: "playlist.grafana.app", group: "playlist.grafana.app", skipped: 1},
		{name: "untrusted source named like a core source", source: coreSourceName, id: "", group: "playlist.grafana.app", skipped: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"key": "k", "plugins": [` + entry(tc.id, tc.group) + `]}`))
			}))
			defer srv.Close()

			target, err := newPluginManifestsTarget(tc.source, srv.URL, nil, srv.Client(), defaultPluginGRPCConfig(), PluginDependencies{})
			require.NoError(t, err)
			target.trusted = tc.source == SourceCore
			target.poll(t.Context(), make(chan struct{}, 1))

			if tc.loaded {
				require.Len(t, target.Backends(), 1)
				require.Equal(t, tc.group, target.Backends()[0].Group().Name)
			} else {
				require.Empty(t, target.Backends())
			}
			require.Equal(t, tc.skipped, target.status.status(tc.source).Skipped)
		})
	}
}

// An entry without a plugin ID and without a served version has nothing to
// route, so the target drops it without counting a skipped backend. A named
// plugin that serves nothing still counts.
func TestPluginManifestsTargetIgnoresUnnamedManifestsWithoutServedVersions(t *testing.T) {
	entry := func(id, versions string) string {
		return `{"definition": {"jsonData": {"id": "` + id + `", "type": "app"}, "manifests": [{
			"appName": "app", "group": "example.ext.grafana.app",
			"versions": ` + versions + `, "preferredVersion": "v1"}]}}`
	}
	for _, tc := range []struct {
		name     string
		id       string
		versions string
		loaded   bool
		skipped  int
	}{
		{name: "no ID and no versions", versions: `[]`},
		{name: "no ID and only unserved versions", versions: `[{"name": "v1", "served": false}]`},
		{name: "no ID and a served version", versions: `[{"name": "v1", "served": true}]`, loaded: true},
		{name: "an ID and no versions", id: "example-app", versions: `[]`, skipped: 1},
		{name: "an ID and only unserved versions", id: "example-app", versions: `[{"name": "v1", "served": false}]`, skipped: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"key": "k", "plugins": [` + entry(tc.id, tc.versions) + `]}`))
			}))
			defer srv.Close()

			target, err := newPluginManifestsTarget(SourceCore, srv.URL, nil, srv.Client(), defaultPluginGRPCConfig(), PluginDependencies{})
			require.NoError(t, err)
			target.trusted = true
			target.poll(t.Context(), make(chan struct{}, 1))

			require.Equal(t, tc.skipped, target.status.status(SourceCore).Skipped)
			if tc.loaded {
				require.Len(t, target.Backends(), 1)
			} else {
				require.Empty(t, target.Backends())
			}
		})
	}
}

// An HTTP operator gets only a v3 client, from baasbridge, and no connection.
func TestPluginManifestsTargetHTTPClient(t *testing.T) {
	target := &pluginConnections{}
	clientV2, clientV3, err := target.pluginClients("http://127.0.0.1:8080", "grafana-appsdktest-app", &app.ManifestData{})
	require.NoError(t, err)
	require.Nil(t, clientV2)
	require.True(t, baasbridge.IsClient(clientV3)) //nolint:staticcheck
	require.Empty(t, target.connections)

	_, _, err = target.pluginClients("http://", "grafana-appsdktest-app", nil)
	require.ErrorContains(t, err, "absolute http or https URL")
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
	target, err := newPluginManifestsTarget(SourcePlugins, "https://plugins.invalid/plugins", nil, http.DefaultClient, defaultPluginGRPCConfig(), PluginDependencies{MetricsRegister: prometheus.NewRegistry()})
	require.NoError(t, err)
	key := pluginConnectionKey{host: "localhost:50051", pluginID: "grafana-appsdktest-app"}

	releaseOld, err := target.acquireConnection(key.host, key.pluginID)
	require.NoError(t, err)
	releaseNew, err := target.acquireConnection(key.host, key.pluginID)
	require.NoError(t, err)
	c := target.connections[key]
	require.Equal(t, 2, c.refs)

	releaseOld()
	releaseOld() // releasing twice drops one reference
	require.Same(t, c, target.connections[key])
	require.NotEqual(t, connectivity.Shutdown, c.conn.GetState())

	releaseNew()
	require.NotContains(t, target.connections, key)
	require.Equal(t, connectivity.Shutdown, c.conn.GetState())

	// A new handler gets a new connection; one released after shutdown is a no-op.
	release, err := target.acquireConnection(key.host, key.pluginID)
	require.NoError(t, err)
	require.NotSame(t, c, target.connections[key])
	target.closeConnections()
	release()
	_, err = target.acquireConnection(key.host, key.pluginID)
	require.ErrorContains(t, err, "closed")
}

// A handler that fails to load releases what Load acquired for it, also
// when the load panics and the router recovers it.
func TestPluginBackendLoadFailureReleases(t *testing.T) {
	for name, client := range map[string]PluginClientProvider{
		"error": func(context.Context, string) (plugins.Client, appclientv3.Client, error) {
			return nil, nil, errors.New("unreachable")
		},
		"panic": func(context.Context, string) (plugins.Client, appclientv3.Client, error) {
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
func TestPluginManifestsTargetAcquiresConnectionsOnlyForGRPCHosts(t *testing.T) {
	for host, acquires := range map[string]bool{
		"localhost:50051":       true,
		"http://127.0.0.1:8080": false,
	} {
		t.Run(host, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"key": "k", "plugins": [{"host": "` + host + `", "definition": {"jsonData": {"id": "example-app", "type": "app"}, "manifests": [{
					"appName": "example", "group": "example.ext.grafana.app",
					"versions": [{"name": "v1", "served": true}], "preferredVersion": "v1"}]}}]}`))
			}))
			defer srv.Close()
			target, err := newPluginManifestsTarget(SourcePlugins, srv.URL, nil, srv.Client(), defaultPluginGRPCConfig(), PluginDependencies{})
			require.NoError(t, err)
			target.poll(t.Context(), make(chan struct{}, 1))
			require.Len(t, target.Backends(), 1)
			backend := target.Backends()[0].(*PluginBackend)
			require.Equal(t, acquires, backend.acquire != nil)
		})
	}
}

// A core_url entry without a plugin ID reports no plugin, and its connection
// and requests are recorded under its API group, so core APIs on one host stay
// apart.
func TestCoreEntryWithoutPluginID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"key": "k", "plugins": [{"host": "localhost:50051", "definition": {"jsonData": {"type": "app"}, "manifests": [{
			"appName": "playlist", "group": "playlist.grafana.app",
			"versions": [{"name": "v1", "served": true}], "preferredVersion": "v1"}]}}]}`))
	}))
	defer srv.Close()
	target, err := newPluginManifestsTarget(SourceCore, srv.URL, nil, srv.Client(), defaultPluginGRPCConfig(), PluginDependencies{})
	require.NoError(t, err)
	target.trusted = true
	target.poll(t.Context(), make(chan struct{}, 1))
	require.Len(t, target.Backends(), 1)
	backend := target.Backends()[0].(*PluginBackend)

	_, ok := backend.PluginStatus()
	require.False(t, ok)
	require.Empty(t, backend.pluginID)
	require.Equal(t, "playlist.grafana.app", backend.metricsPluginID())

	release, err := backend.acquire()
	require.NoError(t, err)
	defer release()
	require.Contains(t, target.connections, pluginConnectionKey{host: "localhost:50051", pluginID: "playlist.grafana.app"})
	target.closeConnections()
}
