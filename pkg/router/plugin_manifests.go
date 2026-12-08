package router

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/logging"
	appclientv3 "github.com/grafana/grafana-app-sdk/plugin/client/v3"
	"github.com/grafana/grafana-app-sdk/plugin/grpcplugin"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/plugins"
	backendgrpcplugin "github.com/grafana/grafana/pkg/plugins/backendplugin/grpcplugin"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/baasbridge" //nolint:staticcheck // deprecated shim, used until HTTP operators move to gRPC
)

// PluginManifestsSourceOptions configure a source that polls a plugin
// manifests server for plugin deployments, and serves their API groups.
type PluginManifestsSourceOptions struct {
	// Source names the source in its metrics, status and backend keys:
	// SourcePlugins, SourceCore, SourceBridge or CoreSource(name). Only
	// SourcePlugins serves app settings (SettingsDependencies.Plugins).
	Source string
	// URL is the manifests server's absolute URL.
	URL string
	// GroupPatterns select the groups the source may serve; none matches
	// every group.
	GroupPatterns []*regexp.Regexp
	// Client polls URL.
	Client *http.Client
	// GRPC configures the connections to the plugin deployments.
	GRPC PluginGRPCConfig
	// Trusted sources may serve core groups, not only plugin groups. Only an
	// operator-configured source of Grafana's own apps may be trusted.
	Trusted bool
	// PollInterval paces the polls; zero means DefaultPollInterval.
	PollInterval time.Duration
}

// NewPluginManifestsSource returns a polled source of the plugin deployments
// that a plugin manifests server lists.
func NewPluginManifestsSource(opts PluginManifestsSourceOptions, deps PluginDependencies) (*PolledSource, error) {
	t, err := newPluginManifestsTarget(opts.Source, opts.URL, opts.GroupPatterns, opts.Client, opts.GRPC, deps)
	if err != nil {
		return nil, err
	}
	t.trusted = opts.Trusted
	if opts.PollInterval > 0 {
		t.cooldown = newCooldown(opts.PollInterval, defaultAggregateMinBackoff, defaultAggregateMaxBackoff).withJitter(defaultAggregateJitter)
	}
	return &t.PolledSource, nil
}

// pluginManifestsTarget discovers remote plugin deployments and builds their API handlers.
type pluginManifestsTarget struct {
	PolledSource
	*pluginConnections

	keyPrefix string // prefixes every backend Key, so sources never share a key
	url       string
	client    *http.Client
	patterns  []*regexp.Regexp
	deps      PluginDependencies
	// trusted is set for the operator-configured core sources, which may
	// serve core groups.
	trusted bool
	// settingsPlugins selects the app plugins whose settings are served. None
	// are served when it is empty.
	settingsPlugins []*regexp.Regexp
}

// pluginConnections holds the connections to the plugin deployments of one
// source, and builds their clients.
type pluginConnections struct {
	grpcConfig PluginGRPCConfig
	// httpTransport serves the baasbridge clients of deployments whose host is
	// an HTTP URL.
	httpTransport http.RoundTripper

	// requestDuration records every gRPC call to a plugin deployment, by
	// plugin, method and status code.
	requestDuration *prometheus.HistogramVec
	// requestRetries counts the retries of unary calls, by plugin and method.
	requestRetries *prometheus.CounterVec

	connectionsMu sync.Mutex
	connections   map[pluginConnectionKey]*pluginConnection
	closed        bool
}

func newPluginConnections(source string, grpcConfig PluginGRPCConfig, reg prometheus.Registerer) *pluginConnections {
	return &pluginConnections{
		grpcConfig:      grpcConfig,
		httpTransport:   baasbridge.NewTransport(grpcConfig.TLS, BackendResponseHeaderTimeout), //nolint:staticcheck
		requestDuration: newPluginGRPCRequestDuration(reg, source),
		requestRetries:  newPluginGRPCRequestRetries(reg, source),
	}
}

// pluginConnection is a connection to a plugin deployment, and the number of
// loaded handlers that use it. It closes when the last one is destroyed.
type pluginConnection struct {
	conn *grpc.ClientConn
	refs int
}

// pluginConnectionKey identifies a connection by plugin as well as host,
// because each connection records its calls under one plugin ID.
type pluginConnectionKey struct {
	host     string
	pluginID string
}

func newPluginManifestsTarget(
	source string,
	rawURL string,
	patterns []*regexp.Regexp,
	client *http.Client,
	grpcConfig PluginGRPCConfig,
	deps PluginDependencies,
) (*pluginManifestsTarget, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("router: parsing %s %q: %w", source, rawURL, err)
	}
	// url.Parse accepts empty and relative URLs; see newAggregateTarget.
	if parsed.Scheme == "" || parsed.Host == "" {
		return nil, fmt.Errorf("router: %s must be absolute (scheme and host required): url=%q", source, rawURL)
	}

	t := &pluginManifestsTarget{
		pluginConnections: newPluginConnections(source, grpcConfig, deps.MetricsRegister),
		keyPrefix:         source,
		deps:              deps,
		url:               rawURL,
		client:            client,
		patterns:          patterns,
	}
	if source == SourcePlugins {
		t.settingsPlugins = deps.Settings.Plugins
	}
	t.PolledSource = PolledSource{
		source:   source,
		fetcher:  t,
		cooldown: newCooldown(DefaultPollInterval, defaultAggregateMinBackoff, defaultAggregateMaxBackoff).withJitter(defaultAggregateJitter),
	}
	return t, nil
}

// validatePluginID checks an entry's plugin ID before any backend is built for
// it. Tokens the router sends a plugin name its ID as their audience, so the ID
// must have the shape of an app plugin ID, as local plugins must. Core APIs may
// have no ID, and so may bridge entries; their tokens name their API group instead.
func (t *pluginManifestsTarget) validatePluginID(id string) error {
	if id == "" {
		if t.trusted || t.source == SourceBridge {
			return nil
		}
		return errors.New("missing plugin ID")
	}
	if !isAppPluginID(id) {
		return fmt.Errorf("invalid app plugin ID %q", id)
	}
	return nil
}

// Fetch implements [SourceFetcher]: one Fetch of the deployments, each
// manifest a backend.
func (t *pluginManifestsTarget) Fetch(ctx context.Context) ([]Backend, int, error) {
	deployment, err := fetchPluginManifests(ctx, t.client, t.url)
	if err != nil {
		return nil, 0, err
	}

	backends := make([]Backend, 0, len(deployment.Plugins))
	skipped := 0
	for _, entry := range deployment.Plugins {
		if err := t.validatePluginID(entry.Definition.JSONData.ID); err != nil {
			if len(entry.Definition.Manifests) > 0 {
				logging.FromContext(ctx).Warn("router: skipping plugin entry", "pluginId", entry.Definition.JSONData.ID, "err", err)
				skipped++
			}
			continue
		}
		if id := entry.Definition.JSONData.ID; len(t.settingsPlugins) > 0 && entry.Definition.JSONData.Type == plugins.TypeApp &&
			MatchesAnyPattern(id, t.settingsPlugins) && MatchesAnyPattern(id, t.patterns) {
			backend, err := t.newSettingsBackend(ctx, entry)
			if err != nil {
				logging.FromContext(ctx).Warn("router: skipping app plugin settings", "pluginId", entry.Definition.JSONData.ID, "err", err)
				skipped++
			} else {
				backends = append(backends, backend)
			}
		}
		for _, manifest := range entry.Definition.Manifests {
			if manifest == nil || !MatchesAnyPattern(manifest.Group, t.patterns) {
				continue
			}

			// A connection records its calls under one plugin_id. A core_url
			// entry may have no plugin ID, so its connection is labeled by its
			// API group instead, which keeps core APIs on one host apart. The
			// backend's requests are recorded under the same ID.
			connectionID := entry.Definition.JSONData.ID
			if connectionID == "" {
				connectionID = manifest.Group
			}
			clients := func(ctx context.Context, id string) (plugins.Client, appclientv3.Client, error) {
				return t.pluginClients(entry.Host, connectionID, manifest)
			}

			// Manifest APIs use their declared access checks; settings check app access.
			// TODO: this grants every requester app access. Once MT settings calls pass
			// with NewAppAccessCheckerWithClient (AuthZ Check), use it here too; see the
			// follow-up in the router specs' MT app settings plan.
			manifestDeps := t.deps
			manifestDeps.AccessControl = pluginManifestAccessControl{}
			backend, err := buildPluginBackend(entry.Definition.JSONData.ID, manifest, clients, manifestDeps, nil, t.trusted)

			if entry.Definition.JSONData.ID == "" && errors.Is(err, errNoServedVersions) {
				// A core or bridge entry has no plugin ID, and one with no served
				// version has nothing to route. Logging it on every poll is noise,
				// and a named plugin that serves nothing still warns.
				continue
			}
			if err != nil {
				logging.FromContext(ctx).Warn("router: skipping plugin entry", "pluginId", entry.Definition.JSONData.ID, "err", err)
				skipped++
				continue
			}

			backend.metricsID = connectionID
			backend.info = entry.Definition.JSONData.Info
			// Without a host, the deployment has no backend to call.
			backend.hasBackend = entry.Host != ""
			// An HTTP operator is reached through baasbridge, with no gRPC
			// connection to hold.
			if host := entry.Host; host != "" && !baasbridge.IsHTTPHost(host) { //nolint:staticcheck
				backend.acquire = func() (func(), error) { return t.acquireConnection(host, connectionID) }
			}

			// The host is outside PluginDefinition, but changing it must reload the backend.
			key, keyErr := pluginDeploymentKey(t.keyPrefix, entry, manifest)
			if keyErr != nil {
				logging.FromContext(ctx).Warn("router: skipping unfingerprintable plugin entry", "pluginId", entry.Definition.JSONData.ID, "err", keyErr)
				skipped++
				continue
			}
			backend.key, backend.source = key, t.source
			backends = append(backends, backend)
		}
	}
	return backends, skipped, nil
}

func (t *pluginManifestsTarget) newSettingsBackend(ctx context.Context, entry definition.PluginDeployment) (*PluginBackend, error) {
	plugin := entry.Definition
	loadSettingsManifest(ctx, &plugin)
	clients := func(context.Context, string) (plugins.Client, appclientv3.Client, error) {
		client, _, err := t.pluginClients(entry.Host, plugin.JSONData.ID, plugin.Settings)
		if err != nil {
			return nil, nil, err
		}
		client, err = settingsClient(client, t.deps.Settings.Middleware)
		return client, nil, err
	}
	b, err := newPluginSettingsBackend(plugin, clients, t.deps)
	if err != nil {
		return nil, err
	}
	b.key, err = pluginDeploymentKey(SourcePlugins+":settings", entry, nil)
	if err != nil {
		return nil, err
	}
	b.source = SourcePlugins
	// Settings call the plugin over v2 only, which a BaaS HTTP host does not serve.
	if host := entry.Host; host != "" && !baasbridge.IsHTTPHost(host) { //nolint:staticcheck
		b.hasBackend = true
		b.acquire = func() (func(), error) { return t.acquireConnection(host, plugin.JSONData.ID) }
	}
	return b, nil
}

// close implements [sourceCloser].
func (t *pluginManifestsTarget) close() {
	t.closeConnections()
}

// pluginClients returns the clients for a deployment's host. A host that is an
// http or https URL is an operator written for apiextensions-apiserver, which
// serves only the v3 calls, over HTTP; manifest declares its admission hooks.
func (p *pluginConnections) pluginClients(host, pluginID string, manifest *app.ManifestData) (plugins.Client, appclientv3.Client, error) {
	if host == "" {
		return nil, nil, nil // no client exists
	}
	p.connectionsMu.Lock()
	defer p.connectionsMu.Unlock()
	if p.closed {
		return nil, nil, fmt.Errorf("router: plugin connections are closed")
	}

	// Temporarily support the BaaS HTTP style operators
	if baasbridge.IsHTTPHost(host) { //nolint:staticcheck
		clientV3, err := baasbridge.NewClient(host, manifest, baasbridge.Options{ //nolint:staticcheck
			HTTPClient:       &http.Client{Transport: p.httpTransport},
			MaxResponseBytes: int64(p.grpcConfig.Message.MaxRecvSize),
			RouteCredentials: forwardRouteCredentials,
		})
		if err != nil {
			return nil, nil, err
		}
		return nil, clientV3, nil
	}

	c, err := p.connectionLocked(pluginConnectionKey{host: host, pluginID: pluginID})
	if err != nil {
		return nil, nil, err
	}
	conn := c.conn
	// Caller authentication is added by PluginBackend.Load.
	clientV3, err := grpcplugin.NewClientV3FromConn(conn, grpcplugin.ClientV3Options{})
	if err != nil {
		return nil, nil, err
	}
	// The settings backend wraps this raw client with its configured middleware.
	return &backendgrpcplugin.ClientV2{
		DiagnosticsClient: pluginv2.NewDiagnosticsClient(conn),
		ResourceClient:    pluginv2.NewResourceClient(conn),
		DataClient:        pluginv2.NewDataClient(conn),
		StreamClient:      pluginv2.NewStreamClient(conn),
	}, clientV3, nil
}

// forwardRouteCredentials sends an HTTP operator's route the caller's identity
// as apiextensions-apiserver's custom-route proxy does, with raw tokens: the ID
// token always, and the access token, a bearer credential the operator could
// replay, only when no declared check authorized the route, leaving the
// operator to authorize it.
func forwardRouteCredentials(ctx context.Context, header http.Header) error {
	requester, err := identity.GetRequester(ctx)
	if err != nil {
		return nil
	}
	if token := requester.GetIDToken(); token != "" {
		header.Set("X-Grafana-Id", token)
	}
	if !baasbridge.DeclaredAccessChecked(ctx) { //nolint:staticcheck
		if token := requester.GetAccessToken(); token != "" {
			header.Set(accessTokenHeader, token)
		}
	}
	return nil
}

// acquireConnection takes a reference to the connection for host and plugin,
// for a handler about to be loaded. The returned release drops it, when the
// handler is destroyed or fails to load, and the connection closes with its
// last reference. A handler from a superseded entry keeps its connection
// until it is destroyed, since the router may still serve it.
func (p *pluginConnections) acquireConnection(host, pluginID string) (func(), error) {
	key := pluginConnectionKey{host: host, pluginID: pluginID}
	p.connectionsMu.Lock()
	defer p.connectionsMu.Unlock()
	c, err := p.connectionLocked(key)
	if err != nil {
		return nil, err
	}
	c.refs++
	var once sync.Once
	return func() {
		once.Do(func() {
			p.connectionsMu.Lock()
			defer p.connectionsMu.Unlock()
			c.refs--
			// After closeConnections, every connection is already closed.
			if c.refs == 0 && !p.closed && p.connections[key] == c {
				_ = c.conn.Close()
				delete(p.connections, key)
			}
		})
	}, nil
}

// connectionLocked returns the connection for key, creating it if needed.
func (p *pluginConnections) connectionLocked(key pluginConnectionKey) (*pluginConnection, error) {
	if p.closed {
		return nil, fmt.Errorf("router: plugin connections are closed")
	}
	if c := p.connections[key]; c != nil {
		return c, nil
	}
	labels := prometheus.Labels{"plugin_id": key.pluginID}
	requestDuration := p.requestDuration.MustCurryWith(labels).(*prometheus.HistogramVec)
	requestRetries := p.requestRetries.MustCurryWith(labels)
	conn, err := grpc.NewClient(key.host, p.grpcConfig.dialOptions(requestDuration, requestRetries)...)
	if err != nil {
		return nil, fmt.Errorf("router: creating plugin client for %q: %w", key.host, err)
	}
	if p.connections == nil {
		p.connections = make(map[pluginConnectionKey]*pluginConnection)
	}
	c := &pluginConnection{conn: conn}
	p.connections[key] = c
	return c, nil
}

func (p *pluginConnections) closeConnections() {
	p.connectionsMu.Lock()
	defer p.connectionsMu.Unlock()
	p.closed = true
	for _, c := range p.connections {
		_ = c.conn.Close()
	}
	p.connections = nil
}

// maxPluginManifestsBytes bounds the plugin manifests response, which holds
// every deployment's manifest and schemas.
const maxPluginManifestsBytes = 32 << 20 // 32MB

// fetchPluginManifests fetches the plugin-manifests operator's GET /plugins
// response, decoded as definition.PluginDeployments.
func fetchPluginManifests(ctx context.Context, client *http.Client, rawURL string) (*definition.PluginDeployments, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("router: building plugin manifests request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("router: plugin manifests request to %s failed: %w", rawURL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("router: plugin manifests request to %s returned status %d", rawURL, resp.StatusCode)
	}

	deployment := &definition.PluginDeployments{}
	if err := decodeLimitedJSON(resp.Body, maxPluginManifestsBytes, deployment); err != nil {
		return nil, fmt.Errorf("router: decoding plugin manifests from %s: %w", rawURL, err)
	}

	for i := range deployment.Plugins {
		plugin := &deployment.Plugins[i].Definition
		for _, manifest := range plugin.Manifests {
			definition.MigrateDeprecatedRoutes(manifest)
		}
		definition.MigrateDeprecatedRoutes(plugin.Settings)
		loadSettingsManifest(ctx, plugin)
	}

	return deployment, nil
}

func pluginDeploymentKey(keyPrefix string, entry definition.PluginDeployment, manifest *app.ManifestData) (string, error) {
	body, err := pluginManifestKeyData(entry.Definition, manifest, entry.Host)
	if err != nil {
		return "", fmt.Errorf("router: fingerprinting plugin manifest entry %q: %w", entry.Definition.JSONData.ID, err)
	}
	sum := sha256.Sum256(body)
	return keyPrefix + ":" + entry.Definition.JSONData.ID + ":" + hex.EncodeToString(sum[:])[:16], nil
}
