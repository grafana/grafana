package router

import (
	"context"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	authnlib "github.com/grafana/authlib/authn"
	pluginv3 "github.com/grafana/grafana-app-sdk/plugin/genproto/grafana/plugin/v3"
)

func TestParsePluginServers(t *testing.T) {
	servers, err := parsePluginServers(devTestCfg(t, `
[router.plugin_server.grafana-b-app]
host = b.svc:50051

[router.plugin_server.a]
host = a.svc:50051
plugin_id = grafana-a-app
poll_interval = 5s

[router.plugin_server.disabled]
plugin_id = grafana-c-app
`))
	require.NoError(t, err)
	require.Len(t, servers, 2, "a server without a host is skipped")
	require.Equal(t, []string{"grafana-b-app", "grafana-a-app"}, []string{servers[0].PluginID, servers[1].PluginID},
		"section order is kept, and the plugin ID defaults to the name")
	require.Equal(t, "a.svc:50051", servers[1].Host)

	for raw, want := range map[string]string{
		"[router.plugin_server.]\nhost = x:1\n":                                                                                   "the name must be a DNS label",
		"[router.plugin_server.Bad_Name]\nhost = x:1\n":                                                                           "the name must be a DNS label",
		"[router.plugin_server.x]\nhost = x:1\nplugin_id = bad id\n":                                                              `invalid app plugin ID "bad id"`,
		"[router.plugin_server.grafana-a-app]\nhost = x:1\n[router.plugin_server.other]\nhost = y:1\nplugin_id = grafana-a-app\n": "already served by router.plugin_server.grafana-a-app",
	} {
		_, err := parsePluginServers(devTestCfg(t, raw))
		require.ErrorContains(t, err, want, raw)
	}
}

// fakeDiscoveryServer serves manifests, and records the token each call carried.
type fakeDiscoveryServer struct {
	pluginv3.UnimplementedDiscoveryServiceServer
	mu        sync.Mutex
	manifests [][]byte
	tokens    []string
}

func (s *fakeDiscoveryServer) ListManifests(ctx context.Context, _ *pluginv3.ListManifestsRequest) (*pluginv3.ListManifestsResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	md, _ := metadata.FromIncomingContext(ctx)
	s.tokens = append(s.tokens, strings.Join(md.Get("x-access-token"), ","))
	rsp := &pluginv3.ListManifestsResponse{}
	rsp.SetManifests(s.manifests)
	return rsp, nil
}

func (s *fakeDiscoveryServer) set(manifests ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.manifests = nil
	for _, m := range manifests {
		s.manifests = append(s.manifests, []byte(m))
	}
}

func startFakeDiscoveryServer(t *testing.T) (*fakeDiscoveryServer, string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	server := grpc.NewServer()
	fake := &fakeDiscoveryServer{}
	pluginv3.RegisterDiscoveryServiceServer(server, fake)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	return fake, listener.Addr().String()
}

func newTestPluginServerTarget(t *testing.T, host string, exchanger authnlib.TokenExchanger) *pluginServerTarget {
	t.Helper()
	cfg := devTestCfg(t, "[router.plugin_server.widgets]\nhost = "+host+"\nplugin_id = grafana-widgets-app\n")
	configs, err := parsePluginServers(cfg)
	require.NoError(t, err)
	targets, err := newPluginServerTargets(cfg, configs, PluginDependencies{TokenExchanger: exchanger})
	require.NoError(t, err)
	require.Len(t, targets, 1)
	t.Cleanup(targets[0].close)
	return targets[0]
}

func TestPluginServerTargetFetch(t *testing.T) {
	fake, addr := startFakeDiscoveryServer(t)
	exchanger := &recordingExchanger{}
	target := newTestPluginServerTarget(t, addr, exchanger)

	coreGroup := strings.ReplaceAll(devTestManifest, "widgets.ext.grafana.app", "dashboard.grafana.app")
	fake.set(devTestManifest, coreGroup)
	backends, skipped, err := target.fetch(t.Context())
	require.NoError(t, err)
	require.Equal(t, 1, skipped, "a plugin server may not serve a core group")
	require.Len(t, backends, 1)
	backend := backends[0].(*PluginBackend)
	require.Equal(t, "widgets.ext.grafana.app", backend.Group().Name)
	require.Equal(t, "plugin-server:widgets", backend.Source())
	require.Equal(t, "grafana-widgets-app", backend.pluginID)
	require.True(t, strings.HasPrefix(backend.Key(), "plugin-server:widgets:grafana-widgets-app:"), backend.Key())
	require.True(t, backend.hasBackend)
	require.NotNil(t, backend.acquire)

	require.Equal(t, []authnlib.TokenExchangeRequest{{Namespace: "*", Audiences: []string{"grafana-widgets-app"}}}, exchanger.reqs,
		"the router lists manifests with its own service token for the plugin")
	require.Equal(t, []string{"exchanged"}, fake.tokens)

	again, _, err := target.fetch(t.Context())
	require.NoError(t, err)
	require.Equal(t, backend.Key(), again[0].Key(), "an unchanged manifest keeps its key, so its handler is kept")

	fake.set()
	_, _, err = target.fetch(t.Context())
	require.ErrorContains(t, err, "lists no manifests")

	fake.set("{not json")
	_, _, err = target.fetch(t.Context())
	require.ErrorContains(t, err, "manifest 0")
}

func TestPluginServerTargetFetchFailures(t *testing.T) {
	_, addr := startFakeDiscoveryServer(t)
	target := newTestPluginServerTarget(t, addr, &recordingExchanger{err: context.DeadlineExceeded})
	_, _, err := target.fetch(t.Context())
	require.ErrorContains(t, err, "token exchange")

	// Nothing listens on the port of a closed listener.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	closed := listener.Addr().String()
	require.NoError(t, listener.Close())
	target = newTestPluginServerTarget(t, closed, &recordingExchanger{})
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	_, _, err = target.fetch(ctx)
	require.ErrorContains(t, err, "listing the manifests of plugin server "+closed)
}

func TestCloudRoutesLoaderPluginServers(t *testing.T) {
	cfg := devTestCfg(t, "[router.plugin_server.grafana-widgets-app]\nhost = widgets.svc:50051\n")
	loader, err := NewCloudRoutesLoader(cfg, PluginDependencies{})
	require.NoError(t, err)
	require.NotNil(t, loader, "a plugin server alone is a source")
	cloud := loader.(*cloudLoader)
	t.Cleanup(func() { _ = cloud.stopping(nil) })
	require.Len(t, cloud.sources, 1)
	require.Equal(t, "plugin-server:grafana-widgets-app", cloud.sources[0].source)

	_, err = NewCloudRoutesLoader(devTestCfg(t, "[router.plugin_server.x]\nhost = x:1\nplugin_id = bad id\n"), PluginDependencies{})
	require.ErrorContains(t, err, "invalid app plugin ID")
}

func TestPluginServersComeFirst(t *testing.T) {
	loader, err := newCloudLoader(
		[]*pluginServerTarget{{polledSource: polledSource{source: "plugin-server:a"}}},
		[]*aggregateTarget{{polledSource: polledSource{source: "aggregate:x"}}}, nil, nil)
	require.NoError(t, err)
	require.Equal(t, []string{"plugin-server:a", "aggregate:x"}, []string{loader.sources[0].source, loader.sources[1].source},
		"a plugin server overrides the plugin manifests entry of a plugin moving to its own image")
}
