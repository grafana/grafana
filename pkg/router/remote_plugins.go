package router

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/plugins"
	backendgrpcplugin "github.com/grafana/grafana/pkg/plugins/backendplugin/grpcplugin"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/baasbridge" //nolint:staticcheck // deprecated shim, used until HTTP operators move to gRPC
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginaccesscontrol"
	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
)

// RemotePlugins builds the backends of plugin deployments that the router
// calls over the network, and holds their connections. A deployment's host is
// a gRPC target, or an http or https URL for an operator written for
// apiextensions-apiserver, which serves only the v3 calls (baasbridge).
type RemotePlugins struct {
	*pluginConnections
	source    string
	deps      PluginDependencies
	appAccess pluginaccesscontrol.AppAccessChecker
}

// NewRemotePlugins returns the builder of source's deployments. source is
// their backends' Source and key prefix, and labels their gRPC metrics.
// appAccess decides legacy app access for the manifests' APIs, and must not be
// nil; app settings keep their own checker in deps.Settings.
func NewRemotePlugins(source string, grpcConfig PluginGRPCConfig, deps PluginDependencies, appAccess pluginaccesscontrol.AppAccessChecker) (*RemotePlugins, error) {
	if appAccess == nil {
		return nil, fmt.Errorf("remote plugins %q: app access checker is required", source)
	}
	return &RemotePlugins{
		pluginConnections: newPluginConnections(source, grpcConfig, deps.MetricsRegister),
		source:            source,
		deps:              deps,
		appAccess:         appAccess,
	}, nil
}

// Backend builds the backend that serves the deployment entry's API group
// name, as the entry's plugin manifest declares it. An entry without one, from
// a publisher that predates it, has the group converted from its app manifest.
// An entry may have no plugin ID, as core APIs do: its connection and requests
// are then labeled by the group, and its tokens name the group as their
// audience. Only a trusted caller may serve groups other than plugin groups
// (*.ext.grafana.app), such as an operator-configured source of Grafana's own
// apps. The error wraps ErrNoServedVersions when the group serves no version.
//
// The group's APIs use the builder's app-access checker as well as their
// declared access checks.
func (p *RemotePlugins) Backend(entry definition.PluginDeployment, name string, trusted bool) (Backend, error) {
	id := entry.Definition.JSONData.ID
	group, err := entry.Definition.APIGroup(name)
	if err != nil {
		return nil, err
	}
	connectionID := cmp.Or(id, name)
	// A deployment written before its webhooks field carries the paths in
	// the app manifest's operator.
	webhooks := entry.WebhooksFor(entry.Definition.AppManifest(name))
	clients := func(context.Context, string) (plugins.Client, grpcplugin.Client, error) {
		return p.pluginClients(entry.Host, connectionID, group, webhooks)
	}
	backend, err := buildPluginBackend(id, group, clients, p.deps, nil, trusted)
	if err != nil {
		return nil, err
	}
	backend.metricsID = connectionID
	backend.appAccess = p.appAccess
	backend.declared = declarationOf(entry.Definition)
	backend.info = entry.Definition.JSONData.Info
	// Without a host, the deployment has no backend to call.
	backend.hasBackend = entry.Host != ""
	// An HTTP operator is reached through baasbridge, with no gRPC connection
	// to hold.
	if host := entry.Host; host != "" && !baasbridge.IsHTTPHost(host) { //nolint:staticcheck
		backend.acquire = func() (func(), error) { return p.acquireConnection(host, connectionID) }
	}
	// The host is outside PluginDefinition, but changing it must reload the backend.
	if backend.key, err = pluginDeploymentKey(p.source, entry, &group, webhooks); err != nil {
		return nil, err
	}
	backend.source = p.source
	return backend, nil
}

// SettingsBackend builds the backend that serves the settings API of the app
// plugin the deployment entry runs, under the plugin's ID. Settings call the
// plugin over gRPC only, which an HTTP host does not serve.
func (p *RemotePlugins) SettingsBackend(ctx context.Context, entry definition.PluginDeployment) (Backend, error) {
	plugin := entry.Definition
	loadSettingsManifest(ctx, &plugin)
	clients := func(context.Context, string) (plugins.Client, grpcplugin.Client, error) {
		client, clientV3, err := p.pluginClients(entry.Host, plugin.JSONData.ID, manifest.GroupDefinition{}, definition.OperatorWebhooks{})
		if err != nil {
			return nil, nil, err
		}
		if baasbridge.IsHTTPHost(entry.Host) { //nolint:staticcheck
			clientV3 = nil
		}
		client, err = settingsClient(client, p.deps.Settings.Middleware)
		return client, clientV3, err
	}
	b, err := newPluginSettingsBackend(plugin, clients, p.deps)
	if err != nil {
		return nil, err
	}
	if b.key, err = pluginDeploymentKey(p.source+":settings", entry, nil, definition.OperatorWebhooks{}); err != nil {
		return nil, err
	}
	b.source = p.source
	// The deployment decides, not the plugin.json.
	b.hasBackend = false
	if host := entry.Host; host != "" && !baasbridge.IsHTTPHost(host) { //nolint:staticcheck
		b.hasBackend = true
		b.acquire = func() (func(), error) { return p.acquireConnection(host, plugin.JSONData.ID) }
	}
	return b, nil
}

// Close closes the deployments' connections. Backends built before it fail to
// load after it.
func (p *RemotePlugins) Close() {
	p.closeConnections()
}

// PrepareRemotePlugin converts legacy deployments before projecting the
// authoritative groups for routing and discovery.
func PrepareRemotePlugin(ctx context.Context, plugin *definition.PluginDefinition) {
	if pm := plugin.Plugin; pm != nil && plugin.JSONData.ID != "" && pm.ID != plugin.JSONData.ID {
		warnPluginOnce(ctx, "router: ignoring mismatched plugin manifest", plugin.JSONData.ID, fmt.Errorf("manifest plugin ID %q", pm.ID))
		plugin.Plugin = nil
		plugin.ShipsPluginManifest = false
	}
	if plugin.Plugin != nil {
		preparePluginAPIs(ctx, plugin)
		return
	}

	legacy := plugin.Manifests
	for _, m := range legacy {
		definition.MigrateDeprecatedRoutes(m)
		warnKindDifferences(ctx, plugin.JSONData.ID, m)
	}
	definition.MigrateDeprecatedRoutes(plugin.Settings)
	// Core and bridge deployments have no plugin identity.
	if plugin.JSONData.ID == "" {
		return
	}
	err := plugin.FillPluginManifest()
	preparePluginAPIs(ctx, plugin)
	if err == nil {
		return
	}
	warnPluginOnce(ctx, "router: parts of the plugin manifest are not served", plugin.JSONData.ID, err)
	if plugin.Plugin == nil {
		return
	}
	// Deployment sources count skipped groups when Backend rejects them.
	// Keep their names for that check without restoring their legacy APIs.
	for _, m := range legacy {
		if m == nil {
			continue
		}
		if _, ok := plugin.Group(m.Group); !ok {
			plugin.Manifests = append(plugin.Manifests, &app.ManifestData{Group: m.Group})
		}
	}
}

// warnKindDifferences reports a kind whose resource, scope or other shared
// property differs between versions. Its group is still served, with the first
// version's, so the other versions may not be served where their operator
// expects. app-sdk warns too, but to a default logger Grafana does not set.
func warnKindDifferences(ctx context.Context, pluginID string, m *app.ManifestData) {
	if m == nil {
		return
	}
	// The conversion reports what is invalid.
	if differences, _ := m.ValidateAllowingKindDifferences(); differences != nil {
		warnPluginOnce(ctx, "router: kind properties differ between versions, serving the first version's", pluginID,
			fmt.Errorf("group %q: %w", m.Group, differences))
	}
}

// maxManifestBytes bounds a plugin manifest read from a file, which holds the
// manifest and its schemas.
const maxManifestBytes = 32 << 20 // 32MB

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

// pluginClients returns the clients for a deployment's host. A host that is an
// http or https URL is an operator written for apiextensions-apiserver, which
// serves only the v3 calls, over HTTP: group declares its admission hooks, and
// webhooks where it serves them.
func (p *pluginConnections) pluginClients(host, pluginID string, group manifest.GroupDefinition, webhooks definition.OperatorWebhooks) (plugins.Client, grpcplugin.Client, error) {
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
		clientV3, err := baasbridge.NewClient(host, group, webhooks, baasbridge.Options{ //nolint:staticcheck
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

func pluginDeploymentKey(keyPrefix string, entry definition.PluginDeployment, group *manifest.GroupDefinition, webhooks definition.OperatorWebhooks) (string, error) {
	body, err := pluginManifestKeyData(entry.Definition, group, entry.Host)
	if err != nil {
		return "", fmt.Errorf("router: fingerprinting plugin manifest entry %q: %w", entry.Definition.JSONData.ID, err)
	}
	if webhooks != (definition.OperatorWebhooks{}) {
		paths, err := json.Marshal(webhooks)
		if err != nil {
			return "", err
		}
		body = append(body, paths...)
	}
	sum := sha256.Sum256(body)
	return keyPrefix + ":" + entry.Definition.JSONData.ID + ":" + hex.EncodeToString(sum[:])[:16], nil
}
