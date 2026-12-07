package router

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"k8s.io/apimachinery/pkg/util/validation"

	authnlib "github.com/grafana/authlib/authn"
	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/logging"
	appclientv3 "github.com/grafana/grafana-app-sdk/plugin/client/v3"
	pluginv3 "github.com/grafana/grafana-app-sdk/plugin/genproto/grafana/plugin/v3"
	"github.com/grafana/grafana/pkg/clientauth"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginauth"
	"github.com/grafana/grafana/pkg/setting"
)

const (
	pluginServerSectionPrefix = "router.plugin_server."
	pluginServerSourceName    = "plugin-server:"
	// sourcePluginServers labels the gRPC metrics of every plugin server; the
	// plugin_id label tells them apart.
	sourcePluginServers = "plugin-servers"
)

// pluginServerSource names the source of a [router.plugin_server.<name>] section.
func pluginServerSource(name string) string { return pluginServerSourceName + name }

// maxPluginServerManifestBytes bounds a plugin server's ListManifests
// response, which holds the manifests and schemas of the groups it serves.
const maxPluginServerManifestBytes = maxPluginManifestsBytes

// pluginServerConfig is a plugin backend running from its own image, in the
// plugin SDK's server mode, at a gRPC host. The router asks the backend what it
// serves, so it needs no manifest of its own.
type pluginServerConfig struct {
	Name     string
	PluginID string
	Host     string
	section  *setting.DynamicSection
}

func parsePluginServers(cfg *setting.Cfg) ([]pluginServerConfig, error) {
	if cfg == nil || cfg.Raw == nil {
		return nil, nil
	}
	var servers []pluginServerConfig
	seen := map[string]string{}
	for _, raw := range cfg.Raw.Sections() {
		name, ok := strings.CutPrefix(raw.Name(), pluginServerSectionPrefix)
		if !ok {
			continue
		}
		// The name labels the source's metrics and prefixes its backend keys.
		if errs := validation.IsDNS1123Label(name); len(errs) > 0 {
			return nil, fmt.Errorf("%s: the name must be a DNS label: %s", raw.Name(), strings.Join(errs, "; "))
		}
		section := cfg.SectionWithEnvOverrides(raw.Name())
		host := section.Key("host").MustString("")
		if host == "" {
			continue
		}
		pluginID := section.Key("plugin_id").MustString(name)
		// Tokens the router sends name the plugin ID as their audience.
		if !isAppPluginID(pluginID) {
			return nil, fmt.Errorf("%s: invalid app plugin ID %q", raw.Name(), pluginID)
		}
		// Two servers of one plugin would each claim its groups.
		if other, ok := seen[pluginID]; ok {
			return nil, fmt.Errorf("%s: plugin %q is already served by %s%s", raw.Name(), pluginID, pluginServerSectionPrefix, other)
		}
		seen[pluginID] = name
		servers = append(servers, pluginServerConfig{Name: name, PluginID: pluginID, Host: host, section: section})
	}
	return servers, nil
}

// pluginServers holds what the plugin server targets share: one set of
// connections, so the gRPC metrics register once.
type pluginServers struct {
	conns     *pluginConnections
	deps      PluginDependencies
	closeOnce sync.Once
}

// pluginServerTarget polls one plugin server's DiscoveryService, each manifest
// it lists a backend.
type pluginServerTarget struct {
	polledSource
	servers *pluginServers
	config  pluginServerConfig
	// release drops the poller's own reference to the connection, which keeps
	// it open between polls whether or not a backend holds it.
	release func()
}

// newPluginServerTargets returns a target per parsed
// [router.plugin_server.<name>] section, or none.
func newPluginServerTargets(cfg *setting.Cfg, configs []pluginServerConfig, deps PluginDependencies) ([]*pluginServerTarget, error) {
	if len(configs) == 0 {
		return nil, nil
	}
	grpcConfig, err := parsePluginGRPCConfig(cfg)
	if err != nil {
		return nil, err
	}
	// Like plugin deployments, plugin servers have no local plugin settings
	// for the legacy app-access check.
	deps.AccessControl = pluginManifestAccessControl{}
	servers := &pluginServers{
		conns: newPluginConnections(sourcePluginServers, grpcConfig, deps.MetricsRegister),
		deps:  deps,
	}
	targets := make([]*pluginServerTarget, 0, len(configs))
	for _, c := range configs {
		interval, err := parsePollIntervalKey(c.section, "poll_interval", defaultAggregatePollInterval)
		if err != nil {
			return nil, fmt.Errorf("%s%s: %w", pluginServerSectionPrefix, c.Name, err)
		}
		release, err := servers.conns.acquireConnection(c.Host, c.PluginID)
		if err != nil {
			servers.close()
			return nil, fmt.Errorf("%s%s: %w", pluginServerSectionPrefix, c.Name, err)
		}
		t := &pluginServerTarget{servers: servers, config: c, release: release}
		t.polledSource = polledSource{
			source:   pluginServerSource(c.Name),
			fetcher:  t,
			cooldown: newCooldown(interval, defaultAggregateMinBackoff, defaultAggregateMaxBackoff),
		}
		targets = append(targets, t)
	}
	return targets, nil
}

func (s *pluginServers) close() {
	s.closeOnce.Do(s.conns.closeConnections)
}

// close implements [sourceCloser]. Every target stops with the loader, so the
// first one closes the shared connections.
func (t *pluginServerTarget) close() {
	t.release()
	t.servers.close()
}

// fetch implements [sourceFetcher]. A manifest that fails to build is skipped,
// while a failed call keeps the backends of the last poll.
func (t *pluginServerTarget) fetch(ctx context.Context) ([]Backend, int, error) {
	manifests, err := t.listManifests(ctx)
	if err != nil {
		return nil, 0, err
	}
	backends := make([]Backend, 0, len(manifests))
	skipped := 0
	for _, manifest := range manifests {
		backend, err := t.backend(manifest)
		if err != nil {
			logging.FromContext(ctx).Warn("router: skipping plugin server manifest", "server", t.config.Name, "pluginId", t.config.PluginID, "err", err)
			skipped++
			continue
		}
		backends = append(backends, backend)
	}
	return backends, skipped, nil
}

func (t *pluginServerTarget) backend(manifest *app.ManifestData) (*PluginBackend, error) {
	c := t.config
	conns := t.servers.conns
	clients := func(context.Context, string) (plugins.Client, appclientv3.Client, error) {
		return conns.pluginClients(c.Host, c.PluginID, manifest)
	}
	backend, err := newPluginBackend(c.PluginID, manifest, clients, t.servers.deps, nil)
	if err != nil {
		return nil, err
	}
	backend.metricsID = c.PluginID
	backend.hasBackend = true
	backend.acquire = func() (func(), error) { return conns.acquireConnection(c.Host, c.PluginID) }
	entry := definition.PluginDeployment{Host: c.Host}
	entry.Definition.JSONData.ID = c.PluginID
	key, err := pluginDeploymentKey(t.source, entry, manifest)
	if err != nil {
		return nil, err
	}
	backend.key, backend.source = key, t.source
	return backend, nil
}

// listManifests asks the server for the manifests of the groups it serves, as
// the router's own service identity.
func (t *pluginServerTarget) listManifests(ctx context.Context) ([]*app.ManifestData, error) {
	conn, err := t.servers.conns.conn(t.config.Host, t.config.PluginID)
	if err != nil {
		return nil, err
	}
	ctx, err = t.authenticate(ctx)
	if err != nil {
		return nil, err
	}
	rsp, err := pluginv3.NewDiscoveryServiceClient(conn).ListManifests(ctx, &pluginv3.ListManifestsRequest{},
		grpc.MaxCallRecvMsgSize(maxPluginServerManifestBytes))
	if err != nil {
		return nil, fmt.Errorf("router: listing the manifests of plugin server %s: %w", t.config.Host, err)
	}
	raws := rsp.GetManifests()
	if len(raws) == 0 {
		// A server that lists nothing serves no group, which is more likely a
		// broken release than a plugin with no API.
		return nil, fmt.Errorf("router: plugin server %s lists no manifests", t.config.Host)
	}
	manifests := make([]*app.ManifestData, 0, len(raws))
	for i, raw := range raws {
		manifest, err := definition.ParseManifest(raw)
		if err != nil {
			return nil, fmt.Errorf("router: plugin server %s manifest %d: %w", t.config.Host, i, err)
		}
		manifests = append(manifests, manifest)
	}
	return manifests, nil
}

// authenticate adds the router's own token for the plugin. Listing manifests
// names no namespace or group, so the token covers every namespace. Without
// a token exchange configured the call goes out unauthenticated, which a
// server checking tokens rejects.
func (t *pluginServerTarget) authenticate(ctx context.Context) (context.Context, error) {
	deps := t.servers.deps
	exchanger := pluginauth.ClientV3TokenExchanger(deps.Cfg, deps.PluginAuth, t.config.PluginID, deps.TokenExchanger)
	if exchanger == nil {
		return ctx, nil
	}
	// An empty subject token asks for the router's service token.
	rsp, err := exchanger.Exchange(ctx, authnlib.TokenExchangeRequest{
		Namespace: clientauth.WildcardNamespace,
		Audiences: []string{t.config.PluginID},
	})
	if err != nil {
		return nil, fmt.Errorf("router: plugin server %s token exchange: %w", t.config.Name, err)
	}
	if rsp == nil || rsp.Token == "" {
		return nil, errors.New("router: plugin server token exchange returned no token")
	}
	return metadata.AppendToOutgoingContext(ctx, "x-access-token", rsp.Token), nil
}

// conn returns the connection for host and plugin, creating it if needed.
func (p *pluginConnections) conn(host, pluginID string) (*grpc.ClientConn, error) {
	p.connectionsMu.Lock()
	defer p.connectionsMu.Unlock()
	c, err := p.connectionLocked(pluginConnectionKey{host: host, pluginID: pluginID})
	if err != nil {
		return nil, err
	}
	return c.conn, nil
}
