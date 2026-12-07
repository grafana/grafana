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

	pluginv3 "github.com/grafana/grafana-app-sdk/plugin/genproto/grafana/plugin/v3"
)

func TestParsePluginEndpoints(t *testing.T) {
	endpoints, err := parsePluginEndpoints(devTestCfg(t, `
[router.plugins.grafana-b-app]
host = b.svc:50051

[router.plugins.plugin-pool-01]
host = pool.svc:50051
plugin_id_regex = grafana-a-app | grafana-c-.*
poll_interval = 5s

[router.plugins.disabled]
plugin_id_regex = grafana-d-app
`))
	require.NoError(t, err)
	require.Len(t, endpoints, 2, "an endpoint without a host is skipped")
	require.Equal(t, []string{"grafana-b-app", "plugin-pool-01"}, []string{endpoints[0].Name, endpoints[1].Name}, "section order is kept")
	require.Nil(t, endpoints[0].PluginIDs, "no plugin_id_regex allows every plugin")
	require.True(t, endpoints[0].allows("anything-app"))

	pool := endpoints[1]
	require.Equal(t, "pool.svc:50051", pool.Host)
	for id, want := range map[string]bool{
		"grafana-a-app":  true,
		"grafana-c-app":  true,
		"grafana-b-app":  false,
		"grafana-a-app2": false, // anchored to the whole ID
		"xgrafana-a-app": false,
	} {
		require.Equal(t, want, pool.allows(id), id)
	}

	for raw, want := range map[string]string{
		"[router.plugins.]\nhost = x:1\n":                        "the name must be a DNS label",
		"[router.plugins.Bad_Name]\nhost = x:1\n":                "the name must be a DNS label",
		"[router.plugins.x]\nhost = x:1\nplugin_id_regex = (a\n": "plugin_id_regex",
	} {
		_, err := parsePluginEndpoints(devTestCfg(t, raw))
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

// endpointManifest is devTestManifest for group, labeled with pluginID when set.
func endpointManifest(group, pluginID string) string {
	m := strings.ReplaceAll(devTestManifest, "widgets.ext.grafana.app", group)
	if pluginID == "" {
		return m
	}
	return strings.Replace(m, `"metadata": {"name": "widgets"}`,
		`"metadata": {"name": "widgets", "labels": {"plugins.grafana.app/id": "`+pluginID+`"}}`, 1)
}

func newTestPluginEndpointTarget(t *testing.T, host, extra string, exchanger *recordingExchanger) *pluginEndpointTarget {
	t.Helper()
	cfg := devTestCfg(t, "[router.plugins.pool]\nhost = "+host+"\n"+extra)
	configs, err := parsePluginEndpoints(cfg)
	require.NoError(t, err)
	targets, err := newPluginEndpointTargets(cfg, configs, PluginDependencies{TokenExchanger: exchanger})
	require.NoError(t, err)
	require.Len(t, targets, 1)
	t.Cleanup(targets[0].close)
	return targets[0]
}

func TestPluginEndpointTargetFetch(t *testing.T) {
	fake, addr := startFakeDiscoveryServer(t)
	exchanger := &recordingExchanger{}
	target := newTestPluginEndpointTarget(t, addr, "plugin_id_regex = grafana-widgets-app|grafana-gadgets-app\n", exchanger)

	fake.set(
		endpointManifest("widgets.ext.grafana.app", "grafana-widgets-app"),
		endpointManifest("gadgets.ext.grafana.app", "grafana-gadgets-app"),
		endpointManifest("unlabeled.ext.grafana.app", ""),
		endpointManifest("other.ext.grafana.app", "grafana-other-app"),
		endpointManifest("dashboard.grafana.app", "grafana-widgets-app"),
	)
	backends, skipped, err := target.fetch(t.Context())
	require.NoError(t, err)
	require.Equal(t, 3, skipped, "a manifest without a plugin ID, of a plugin plugin_id_regex leaves out, or of a core group is skipped")
	require.Len(t, backends, 2, "one endpoint serves several plugins")
	byPlugin := map[string]*PluginBackend{}
	for _, b := range backends {
		backend := b.(*PluginBackend)
		byPlugin[backend.pluginID] = backend
		require.Equal(t, "plugins.pool", backend.Source())
		require.True(t, strings.HasPrefix(backend.Key(), "plugins.pool:"+backend.pluginID+":"), backend.Key())
		require.True(t, backend.hasBackend)
		require.NotNil(t, backend.acquire)
	}
	require.Equal(t, "widgets.ext.grafana.app", byPlugin["grafana-widgets-app"].Group().Name)
	require.Equal(t, "gadgets.ext.grafana.app", byPlugin["grafana-gadgets-app"].Group().Name)

	require.Empty(t, exchanger.reqs, "listing manifests needs no token")
	require.Equal(t, []string{""}, fake.tokens)

	again, _, err := target.fetch(t.Context())
	require.NoError(t, err)
	keys := map[string]bool{}
	for _, b := range again {
		keys[b.Key()] = true
	}
	for _, b := range backends {
		require.True(t, keys[b.Key()], "an unchanged manifest keeps its key, so its handler is kept")
	}

	fake.set()
	_, _, err = target.fetch(t.Context())
	require.ErrorContains(t, err, "lists no manifests")

	fake.set("{not json")
	_, _, err = target.fetch(t.Context())
	require.ErrorContains(t, err, "manifest 0")
}

func TestPluginEndpointWithoutRegexServesEveryPlugin(t *testing.T) {
	fake, addr := startFakeDiscoveryServer(t)
	target := newTestPluginEndpointTarget(t, addr, "", &recordingExchanger{})
	fake.set(endpointManifest("widgets.ext.grafana.app", "grafana-widgets-app"), endpointManifest("other.ext.grafana.app", "grafana-other-app"))
	backends, skipped, err := target.fetch(t.Context())
	require.NoError(t, err)
	require.Zero(t, skipped)
	require.Len(t, backends, 2)
}

func TestPluginEndpointTargetFetchFailures(t *testing.T) {
	// Nothing listens on the port of a closed listener.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	closed := listener.Addr().String()
	require.NoError(t, listener.Close())
	target := newTestPluginEndpointTarget(t, closed, "", &recordingExchanger{})
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	_, _, err = target.fetch(ctx)
	require.ErrorContains(t, err, "listing the manifests of plugin endpoint "+closed)
}

func TestCloudRoutesLoaderPluginEndpoints(t *testing.T) {
	cfg := devTestCfg(t, "[router.plugins.grafana-widgets-app]\nhost = widgets.svc:50051\n")
	loader, err := NewCloudRoutesLoader(cfg, PluginDependencies{})
	require.NoError(t, err)
	require.NotNil(t, loader, "a plugin endpoint alone is a source")
	cloud := loader.(*cloudLoader)
	t.Cleanup(func() { _ = cloud.stopping(nil) })
	require.Len(t, cloud.sources, 1)
	require.Equal(t, "plugins.grafana-widgets-app", cloud.sources[0].source)

	_, err = NewCloudRoutesLoader(devTestCfg(t, "[router.plugins.x]\nhost = x:1\nplugin_id_regex = (a\n"), PluginDependencies{})
	require.ErrorContains(t, err, "plugin_id_regex")
}

func TestPluginEndpointsComeFirst(t *testing.T) {
	loader, err := newCloudLoader(
		[]*pluginEndpointTarget{{polledSource: polledSource{source: "plugins.a"}}},
		[]*aggregateTarget{{polledSource: polledSource{source: "aggregate:x"}}}, nil, nil)
	require.NoError(t, err)
	require.Equal(t, []string{"plugins.a", "aggregate:x"}, []string{loader.sources[0].source, loader.sources[1].source},
		"a plugin endpoint overrides the plugin manifests entry of a plugin moving to a plugin-server or plugin-pool")
}
