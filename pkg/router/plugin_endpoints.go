package router

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"unicode"

	"google.golang.org/grpc"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana-app-sdk/plugin/appadapter"
	appclientv3 "github.com/grafana/grafana-app-sdk/plugin/client/v3"
	pluginv3 "github.com/grafana/grafana-app-sdk/plugin/genproto/grafana/plugin/v3"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/grafana/grafana/pkg/setting"
)

const (
	pluginEndpointSectionPrefix = "router.plugins."
	// pluginEndpointSourceName mirrors the section name. A colon would put a
	// section named settings in the key space of plugin-manifests' settings
	// backends.
	pluginEndpointSourceName = "plugins."
	// sourcePluginEndpoints labels the gRPC metrics of every plugin endpoint;
	// the plugin_id label tells them apart.
	sourcePluginEndpoints = "plugin-backends"
)

// pluginEndpointSource names the source of a [router.plugins.<name>] section.
func pluginEndpointSource(name string) string { return pluginEndpointSourceName + name }

// maxPluginEndpointManifestBytes bounds a plugin endpoint's ListManifests
// response, which holds the manifests and schemas of the groups it serves.
const maxPluginEndpointManifestBytes = maxPluginManifestsBytes

// pluginEndpointConfig is a gRPC host serving plugin backends: a plugin-server,
// one plugin's own image, or a plugin-pool host serving many. The router asks
// it what it serves, and which plugin serves each group.
type pluginEndpointConfig struct {
	Name string
	Host string
	// PluginIDs, when set, matches the only plugins whose manifests are served
	// from the endpoint. The router mints tokens for the plugin a manifest
	// names, so an endpoint must not claim another plugin's ID.
	PluginIDs *regexp.Regexp
	section   *setting.DynamicSection
}

// allows reports whether the endpoint may serve plugin pluginID.
func (c pluginEndpointConfig) allows(pluginID string) bool {
	return c.PluginIDs == nil || c.PluginIDs.MatchString(pluginID)
}

func parsePluginEndpoints(cfg *setting.Cfg) ([]pluginEndpointConfig, error) {
	if cfg == nil || cfg.Raw == nil {
		return nil, nil
	}
	var endpoints []pluginEndpointConfig
	for _, raw := range cfg.Raw.Sections() {
		name, ok := strings.CutPrefix(raw.Name(), pluginEndpointSectionPrefix)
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
		ids, err := compilePluginIDRegex(section.Key("plugin_id_regex").MustString(""))
		if err != nil {
			return nil, fmt.Errorf("%s: plugin_id_regex: %w", raw.Name(), err)
		}
		endpoints = append(endpoints, pluginEndpointConfig{Name: name, Host: host, PluginIDs: ids, section: section})
	}
	return endpoints, nil
}

// compilePluginIDRegex anchors raw to the whole plugin ID. Plugin IDs have no
// spaces, so spaces are dropped, and "a-app | b-app" reads as written. Empty
// allows every plugin.
func compilePluginIDRegex(raw string) (*regexp.Regexp, error) {
	raw = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, raw)
	if raw == "" {
		return nil, nil
	}
	return regexp.Compile("^(?:" + raw + ")$")
}

// pluginEndpoints holds what the plugin endpoint targets share: one set of
// connections, so the gRPC metrics register once.
type pluginEndpoints struct {
	conns     *pluginConnections
	deps      PluginDependencies
	closeOnce sync.Once
}

// pluginEndpointTarget polls one plugin endpoint's DiscoveryService, each
// manifest it lists a backend of the plugin the manifest names.
type pluginEndpointTarget struct {
	polledSource
	endpoints *pluginEndpoints
	config    pluginEndpointConfig
	// release drops the poller's own reference to the connection, which keeps
	// it open between polls whether or not a backend holds it.
	release func()
}

// newPluginEndpointTargets returns a target per parsed [router.plugins.<name>]
// section, or none.
func newPluginEndpointTargets(cfg *setting.Cfg, configs []pluginEndpointConfig, deps PluginDependencies) ([]*pluginEndpointTarget, error) {
	if len(configs) == 0 {
		return nil, nil
	}
	grpcConfig, err := parsePluginGRPCConfig(cfg)
	if err != nil {
		return nil, err
	}
	// Like plugins_url manifests, endpoint APIs keep their declared access
	// checks and skip the legacy app-access check.
	deps.AccessControl = pluginManifestAccessControl{}
	endpoints := &pluginEndpoints{
		conns: newPluginConnections(sourcePluginEndpoints, grpcConfig, deps.MetricsRegister),
		deps:  deps,
	}
	targets := make([]*pluginEndpointTarget, 0, len(configs))
	for _, c := range configs {
		interval, err := parsePollIntervalKey(c.section, "poll_interval", defaultAggregatePollInterval)
		if err != nil {
			endpoints.close()
			return nil, fmt.Errorf("%s%s: %w", pluginEndpointSectionPrefix, c.Name, err)
		}
		// Discovery names no plugin, so it has a connection of its own.
		release, err := endpoints.conns.acquireConnection(c.Host, "")
		if err != nil {
			endpoints.close()
			return nil, fmt.Errorf("%s%s: %w", pluginEndpointSectionPrefix, c.Name, err)
		}
		t := &pluginEndpointTarget{endpoints: endpoints, config: c, release: release}
		t.polledSource = polledSource{
			source:   pluginEndpointSource(c.Name),
			fetcher:  t,
			cooldown: newCooldown(interval, defaultAggregateMinBackoff, defaultAggregateMaxBackoff),
		}
		targets = append(targets, t)
	}
	return targets, nil
}

func (s *pluginEndpoints) close() {
	s.closeOnce.Do(s.conns.closeConnections)
}

// close implements [sourceCloser]. Every target stops with the loader, so the
// first one closes the shared connections.
func (t *pluginEndpointTarget) close() {
	t.release()
	t.endpoints.close()
}

// listedManifest is a manifest an endpoint lists, with the plugin it names.
type listedManifest struct {
	pluginID string
	manifest *app.ManifestData
}

// fetch implements [sourceFetcher]. A manifest that names no allowed plugin,
// or fails to build, is skipped, while a failed call keeps the backends of the
// last poll.
func (t *pluginEndpointTarget) fetch(ctx context.Context) ([]Backend, int, error) {
	listed, err := t.listManifests(ctx)
	if err != nil {
		return nil, 0, err
	}
	backends := make([]Backend, 0, len(listed))
	skipped := 0
	for _, l := range listed {
		backend, err := t.backend(l)
		if err != nil {
			logging.FromContext(ctx).Warn("router: skipping plugin endpoint manifest", "endpoint", t.config.Name, "pluginId", l.pluginID, "group", l.manifest.Group, "err", err)
			skipped++
			continue
		}
		backends = append(backends, backend)
	}
	return backends, skipped, nil
}

func (t *pluginEndpointTarget) backend(l listedManifest) (*PluginBackend, error) {
	switch {
	case l.pluginID == "":
		return nil, fmt.Errorf("the manifest has no %s label", appadapter.PluginIDLabel)
	case !isAppPluginID(l.pluginID):
		return nil, fmt.Errorf("invalid app plugin ID %q", l.pluginID)
	case !t.config.allows(l.pluginID):
		return nil, fmt.Errorf("plugin %q does not match plugin_id_regex", l.pluginID)
	}
	host, pluginID, manifest := t.config.Host, l.pluginID, l.manifest
	conns := t.endpoints.conns
	clients := func(context.Context, string) (plugins.Client, appclientv3.Client, error) {
		return conns.pluginClients(host, pluginID, manifest)
	}
	backend, err := newPluginBackend(pluginID, manifest, clients, t.endpoints.deps, nil)
	if err != nil {
		return nil, err
	}
	backend.metricsID = pluginID
	backend.hasBackend = true
	backend.acquire = func() (func(), error) { return conns.acquireConnection(host, pluginID) }
	entry := definition.PluginDeployment{Host: host}
	entry.Definition.JSONData.ID = pluginID
	key, err := pluginDeploymentKey(t.source, entry, manifest)
	if err != nil {
		return nil, err
	}
	backend.key, backend.source = key, t.source
	return backend, nil
}

// listManifests asks the endpoint for the manifests of the groups it serves.
// The call needs no token: the manifests are public.
func (t *pluginEndpointTarget) listManifests(ctx context.Context) ([]listedManifest, error) {
	conn, err := t.endpoints.conns.conn(t.config.Host, "")
	if err != nil {
		return nil, err
	}
	rsp, err := pluginv3.NewDiscoveryServiceClient(conn).ListManifests(ctx, &pluginv3.ListManifestsRequest{},
		grpc.MaxCallRecvMsgSize(maxPluginEndpointManifestBytes))
	if err != nil {
		return nil, fmt.Errorf("router: listing the manifests of plugin endpoint %s: %w", t.config.Host, err)
	}
	raws := rsp.GetManifests()
	if len(raws) == 0 {
		// An endpoint that lists nothing serves no group, which is more likely a
		// broken release than a plugin with no API.
		return nil, fmt.Errorf("router: plugin endpoint %s lists no manifests", t.config.Host)
	}
	listed := make([]listedManifest, 0, len(raws))
	for i, raw := range raws {
		manifest, err := definition.ParseManifest(raw)
		if err != nil {
			return nil, fmt.Errorf("router: plugin endpoint %s manifest %d: %w", t.config.Host, i, err)
		}
		var object struct {
			Metadata struct {
				Labels map[string]string `json:"labels"`
			} `json:"metadata"`
		}
		if err := json.Unmarshal(raw, &object); err != nil {
			return nil, fmt.Errorf("router: plugin endpoint %s manifest %d: %w", t.config.Host, i, err)
		}
		listed = append(listed, listedManifest{pluginID: object.Metadata.Labels[appadapter.PluginIDLabel], manifest: manifest})
	}
	return listed, nil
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
