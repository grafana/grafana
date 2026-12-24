package router

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	clientv3 "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
	"github.com/grafana/grafana/apps/secret/pkg/decrypt"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/manifestcompat"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/plugins"
	v3 "github.com/grafana/grafana/pkg/plugins/backendplugin/v3"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/grafana/grafana/pkg/plugins/manager/sources"
	searchapi "github.com/grafana/grafana/pkg/registry/apis/search"
	secret "github.com/grafana/grafana/pkg/registry/apis/secret/contracts"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	keysapi "github.com/grafana/grafana/pkg/services/apiserver/keys"
	"github.com/grafana/grafana/pkg/services/apiserver/options"
	"github.com/grafana/grafana/pkg/services/apiserver/restcfg"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/baasbridge" //nolint:staticcheck // deprecated shim, used until HTTP operators move to gRPC
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginaccesscontrol"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginauth"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginroute"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginroute/appsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/open-feature/go-sdk/openfeature"
	"github.com/prometheus/client_golang/prometheus"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apiserver/pkg/authorization/authorizer"
)

type PluginClientProvider = func(ctx context.Context, id string) (plugins.Client, clientv3.Client, error)

// LegacySettingsStoreProvider binds a store to a plugin, not a tenant. The store
// must resolve the namespace and requester from each storage operation's context.
type LegacySettingsStoreProvider func(ctx context.Context, pluginID string) (grafanarest.Storage, error)

// SettingsDependencies configure storage, credentials, and compatibility for app settings.
type SettingsDependencies struct {
	ReadOnly bool
	// LegacyStore gets the legacy store for a plugin. Without one, settings use unified storage.
	LegacyStore LegacySettingsStoreProvider
	// WritableStore gets a writable legacy store for the plugins Writable
	// selects. Those plugins read from it too, instead of LegacyStore, and accept
	// writes even when ReadOnly is set.
	WritableStore LegacySettingsStoreProvider
	Writable      func(pluginID string) bool
	// WriteChecker replaces the legacy write permission check for settings writes.
	WriteChecker pluginaccesscontrol.AppAccessChecker
	// AccessChecker overrides the shared AuthZ check for ST compatibility.
	AccessChecker pluginaccesscontrol.AppAccessChecker
	// NamespaceAuthorizer replaces the default apiserver namespace authorizer.
	NamespaceAuthorizer authorizer.Authorizer
	// Middleware wraps the plugin's v2 client.
	Middleware []backend.HandlerMiddleware
	// AuthenticateV2 sends the caller's exchanged token to the plugin, as for v3.
	// It wraps the circuit breaker, as v3 authentication does: failures to
	// exchange a token say nothing about whether the plugin is reachable.
	AuthenticateV2 bool
}

// The dependencies are configured at startup and used across all plugins
type PluginDependencies struct {
	PluginClient       plugins.Client
	ContextProvider    appsettings.PluginContextWrapper
	AccessControl      accesscontrol.AccessControl
	AccessClient       types.AccessClient // runs app-access and manifest route checks
	DualWrite          dualwrite.Service
	SecureValues       secret.InlineSecureValueSupport
	MetricsRegister    prometheus.Registerer
	BuilderMetrics     *builder.BuilderMetrics
	RESTConfigProvider restcfg.RestConfigProvider
	Settings           SettingsDependencies
	Unified            resource.ResourceClient
	Decrypter          decrypt.DecryptService
	TokenExchanger     authn.TokenExchanger       // used for delegation
	PluginAuth         *pluginauth.Config         // whether Grafana signs plugin tokens itself
	Tracer             tracing.Tracer             // needed for proxy (legacy)
	Features           featuremgmt.FeatureToggles // needed for proxy (legacy)
	Cfg                *setting.Cfg
	// CustomAPIDelegates returns the clients of the plugin a CustomAPI
	// delegates to, by plugin ID. It is nil where the router can't reach a
	// plugin by its ID alone, as in the standalone router.
	CustomAPIDelegates PluginClientProvider
}

type PluginLoaderDependencies struct {
	PluginDependencies

	ClientV3Loader v3.ClientV3Loader
	PluginSources  sources.Registry
	ACService      accesscontrol.Service
}

func ProvidePluginLoaderDependencies(
	pluginClient plugins.Client,
	contextProvider appsettings.PluginContextWrapper,
	clientV3Loader v3.ClientV3Loader,
	pluginSources sources.Registry,
	pluginSettings pluginsettings.Service,
	acService accesscontrol.Service,
	accessControl accesscontrol.AccessControl,
	unified resource.ResourceClient,
	accessClient types.AccessClient,
	decrypter decrypt.DecryptService,
	tracer tracing.Tracer,
	features featuremgmt.FeatureToggles,
	cfg *setting.Cfg,
	dualWrite dualwrite.Service,
	secureValues secret.InlineSecureValueSupport,
	reg prometheus.Registerer,
	builderMetrics *builder.BuilderMetrics,
	restConfigProvider restcfg.RestConfigProvider,
	pluginAuth *pluginauth.Config,
) PluginLoaderDependencies {
	deps := PluginLoaderDependencies{
		ClientV3Loader: clientV3Loader,
		PluginSources:  pluginSources,
		ACService:      acService,
		PluginDependencies: PluginDependencies{
			PluginClient:       pluginClient,
			ContextProvider:    contextProvider,
			AccessControl:      accessControl,
			AccessClient:       accessClient,
			DualWrite:          dualWrite,
			SecureValues:       secureValues,
			MetricsRegister:    reg,
			BuilderMetrics:     builderMetrics,
			RESTConfigProvider: restConfigProvider,
			Unified:            unified,
			Decrypter:          decrypter,
			Tracer:             tracer,
			Features:           features,
			Cfg:                cfg,
			TokenExchanger:     NewClientV3TokenExchanger(cfg),
			PluginAuth:         pluginAuth,
			// The settings subresources call the plugin as the caller, as
			// remote plugins' settings and v3 calls do.
			Settings: SettingsDependencies{
				AuthenticateV2: true,
				AccessChecker:  localSettingsAccessChecker(accessClient, accessControl),
			},
		},
	}
	if pluginSettings != nil {
		deps.Settings.LegacyStore = func(_ context.Context, pluginID string) (grafanarest.Storage, error) {
			return appsettings.NewLegacySettingsStore(pluginID, pluginID, pluginSettings), nil
		}
	}
	return deps
}

func NewClientV3TokenExchanger(cfg *setting.Cfg) authn.TokenExchanger {
	// A missing exchange configuration leaves requests unauthenticated: the
	// caller's identity is not propagated, and plugins that authenticate reject
	// them. An invalid one fails each request with the configuration error.
	exchanger, err := pluginauth.NewClientV3TokenExchanger(cfg)
	if err != nil {
		return pluginauth.InvalidClientV3TokenExchanger(err)
	}
	return exchanger
}

// The router module supplies these clients so its Wire graph does not construct
// a second resource client or initialize local storage migrations.
func ProvidePluginLoaderDependenciesWithClients(
	pluginClient plugins.Client,
	contextProvider appsettings.PluginContextWrapper,
	clientV3Loader v3.ClientV3Loader,
	pluginSources sources.Registry,
	pluginSettings pluginsettings.Service,
	acService accesscontrol.Service,
	accessControl accesscontrol.AccessControl,
	decrypter decrypt.DecryptService,
	tracer tracing.Tracer,
	features featuremgmt.FeatureToggles,
	cfg *setting.Cfg,
	reg prometheus.Registerer,
	builderMetrics *builder.BuilderMetrics,
	clients RoutesLoaderClients,
	pluginAuth *pluginauth.Config,
) PluginLoaderDependencies {
	return ProvidePluginLoaderDependencies(
		pluginClient,
		contextProvider,
		clientV3Loader,
		pluginSources,
		pluginSettings,
		acService,
		accessControl,
		clients.Resource,
		clients.Access,
		decrypter,
		tracer,
		features,
		cfg,
		clients.DualWrite,
		clients.SecureValues,
		reg,
		builderMetrics,
		clients.RESTConfigProvider,
		pluginAuth,
	)
}

func initLocalPlugins(ctx context.Context, deps PluginLoaderDependencies) error {
	// Declare roles during dependency construction, before startup registers fixed
	// roles. Reconciliation must not append the same declarations on every load.
	pluginDefs, err := loadLocalPluginDefinitions(ctx, deps.PluginSources, false)
	if err != nil {
		return err
	}
	for _, plugin := range pluginDefs {
		// The handler installs settings on a copy of the storage config, so resolve
		// the shared default where the shared dual-write service reads it.
		if deps.Cfg != nil {
			appsettings.ApplyDefaultSettingsStorageConfig(deps.Cfg.UnifiedStorage, plugin.JSONData.ID)
		}

		for _, manifest := range plugin.Manifests {
			if err := declareLocalManifestRoles(ctx, deps.ACService, plugin.JSONData.ID, plugin.JSONData.Name, manifest); err != nil {
				return err
			}
		}
	}
	return nil
}

// declareLocalManifestRoles declares the roles of a manifest served by the
// local plugin loader. An invalid group gets none.
func declareLocalManifestRoles(ctx context.Context, service accesscontrol.Service, pluginID, pluginName string, manifest *app.ManifestData) error {
	if manifest == nil {
		return nil
	}
	group := manifest.Group
	if !isPluginManifestGroup(group) || len(validation.IsDNS1123Subdomain(group)) > 0 {
		logging.FromContext(ctx).Warn("router: skipping roles for invalid manifest group", "pluginId", pluginID, "group", group)
		return nil
	}
	if err := declareManifestRoles(service, group, pluginName, manifest); err != nil {
		return fmt.Errorf("error declaring roles for %s: %w", pluginID, err)
	}
	return nil
}

type PluginLoader struct {
	deps PluginLoaderDependencies

	// settings is whether the loader serves app plugin settings
	// (settingsEnabled).
	settings bool

	// dev serves the [router.dev.<name>] sections; nil when none is set.
	dev *devTargets
}

func loadLocalPluginDefinitions(ctx context.Context, registry sources.Registry, schemas bool) ([]definition.PluginDefinition, error) {
	pluginDefs, err := definition.LoadPluginDefinition(ctx, registry, definition.Options{
		Filter: func(jsonData plugins.JSONData) bool {
			if jsonData.Type == plugins.TypeApp {
				if !IsAppPluginID(jsonData.ID) {
					logging.FromContext(ctx).Warn("invalid app plugin id", "pluginId", jsonData.ID)
					return false
				}
				return true
			}
			return false
		},
		Schemas:               schemas,
		ProjectPluginManifest: true,
	})

	if err != nil {
		return nil, fmt.Errorf("error getting list of app plugins: %w", err)
	}
	for i := range pluginDefs {
		loadSettingsManifest(ctx, &pluginDefs[i])
	}
	return pluginDefs, nil
}

func (pl PluginLoader) Load(ctx context.Context) ([]Backend, error) {
	dev := pl.dev.backends(ctx)
	if pl.deps.PluginSources == nil {
		return dev, nil
	}
	pluginDefs, err := loadLocalPluginDefinitions(ctx, pl.deps.PluginSources, true)
	if err != nil {
		return nil, err
	}
	backends, err := pl.prepareBackends(ctx, pluginDefs)
	if err != nil {
		return nil, err
	}
	// Dev targets come last, so they replace a local plugin serving the same group.
	return append(backends, dev...), nil
}

func (pl PluginLoader) prepareBackends(ctx context.Context, pluginDefs []definition.PluginDefinition) ([]Backend, error) {
	backends := make([]Backend, 0, len(pluginDefs))
	for _, plugin := range pluginDefs {
		client := func(ctx context.Context, id string) (plugins.Client, clientv3.Client, error) {
			return pl.deps.PluginClient, v3.NewLazyClient(pl.deps.ClientV3Loader, id), nil
		}

		if pl.settings {
			if backend, err := newPluginSettingsBackend(plugin, client, pl.deps.PluginDependencies); err != nil {
				logging.FromContext(ctx).Warn("router: skipping app plugin settings", "pluginId", plugin.JSONData.ID, "err", err)
			} else {
				backends = append(backends, backend)
			}
		}

		for _, name := range plugin.APIGroupNames() {
			backend, err := newPluginBackend(plugin, name, client, pl.deps.PluginDependencies)
			if err != nil {
				// One bad manifest must not keep its siblings or other plugins from loading.
				logging.FromContext(ctx).Warn("router: skipping app plugin", "pluginId", plugin.JSONData.ID, "err", err)
				continue
			}
			backend.info = plugin.JSONData.Info
			backend.hasBackend = plugin.JSONData.Backend
			backends = append(backends, backend)
		}
	}
	return backends, nil
}

// pluginManifestKeyData fingerprints what the backend of group serves, which
// is also what discovery publishes for it. Without a group it fingerprints the
// settings backend. Shared plugin metadata affects every group, but sibling
// groups must not invalidate each other's handlers and active watches.
func pluginManifestKeyData(plugin definition.PluginDefinition, group *manifest.GroupDefinition, host string) ([]byte, error) {
	settingsBackend := group == nil
	name := plugin.JSONData.ID
	if !settingsBackend {
		name = group.Group
	}
	info := pluginAppInfo(plugin, name)
	if settingsBackend {
		// The settings handler serves the settings group, which its projected
		// app manifest may not fully describe.
		if settings, ok := plugin.Group(plugin.JSONData.ID); ok {
			group = &settings
		}
	}
	plugin.Manifests = nil
	plugin.Plugin = nil
	if !settingsBackend {
		plugin.Settings = nil
	}
	return json.Marshal(struct {
		Definition definition.PluginDefinition
		Group      *manifest.GroupDefinition
		App        *AppInfo
		Host       string
	}{plugin, group, info, host})
}

// ErrNoServedVersions is returned for a manifest that declares no served
// version, which leaves nothing to route.
var ErrNoServedVersions = errors.New("no served versions")

// pluginManifestGroupSuffix is required on manifest groups: unified storage
// always enforces RBAC on it, and no core Grafana group uses it.
const pluginManifestGroupSuffix = ".ext.grafana.app"

// isPluginManifestGroup reports whether group is a plugin manifest group: a
// name followed by pluginManifestGroupSuffix.
func isPluginManifestGroup(group string) bool {
	name, ok := strings.CutSuffix(group, pluginManifestGroupSuffix)
	return ok && name != ""
}

// IsAppPluginID reports whether id has the shape of an app plugin ID: it
// contains a hyphen and no dots.
func IsAppPluginID(id string) bool {
	return strings.Contains(id, "-") && !strings.Contains(id, ".")
}

func (pl PluginLoader) Notify(ctx context.Context) (<-chan struct{}, error) {
	if pl.dev != nil {
		return pl.dev.notify(ctx)
	}
	return make(chan struct{}), nil // TODO? is there a plugin registry with update events?
}

//-----------------------
// BACKEND
//-----------------------

// newPluginBackend builds the backend for the plugin's API group name. It
// must be a plugin group (*.ext.grafana.app): plugins may not claim core
// groups.
func newPluginBackend(plugin definition.PluginDefinition, name string, client PluginClientProvider, deps PluginDependencies) (*PluginBackend, error) {
	group, err := plugin.APIGroup(name)
	if err != nil {
		return nil, err
	}
	key, err := pluginManifestKeyData(plugin, &group, "")
	if err != nil {
		return nil, fmt.Errorf("plugin %q: fingerprinting group %q: %w", plugin.JSONData.ID, name, err)
	}
	backend, err := buildPluginBackend(plugin.JSONData.ID, group, client, deps, key, false)
	if err != nil {
		return nil, err
	}
	backend.appInfo = pluginAppInfo(plugin, name)
	return backend, nil
}

// pluginAppInfo is what discovery publishes about the plugin that serves group
// name: from its plugin manifest, or else from the group's app manifest, for an
// entry without one.
func pluginAppInfo(plugin definition.PluginDefinition, name string) *AppInfo {
	if pm := plugin.Plugin; pm != nil {
		return &AppInfo{Name: pm.ID, Title: pm.Title, Access: pm.Access, Roles: pm.Roles}
	}
	if m := plugin.AppManifest(name); m != nil {
		return manifestAppInfo(m)
	}
	return nil
}

// manifestAppInfo is what an app manifest says about its app. Roles that a
// plugin manifest can't hold, such as roles with routes, are left out, as a
// plugin manifest converted from m leaves them out.
func manifestAppInfo(m *app.ManifestData) *AppInfo {
	access, roles, _ := manifestcompat.PluginAccess(m)
	return &AppInfo{Name: m.AppName, Title: m.AppDisplayName, Access: access, Roles: roles}
}

// buildPluginBackend is newPluginBackend, where trusted lets the backend serve
// any group. Only sources the operator or Grafana itself controls are trusted:
// trusted RemotePlugins callers, such as an operator-configured source of
// Grafana's own apps, and the core apps built from Grafana's own installers.
// Local plugins, dev targets and plugin deployments are not, or they could
// claim groups such as dashboards or IAM.
//
// group is what the backend serves.
func buildPluginBackend(pluginID string, group manifest.GroupDefinition, client PluginClientProvider, deps PluginDependencies, key []byte, trusted bool) (_ *PluginBackend, err error) {
	// The plugin API builder panics on an invalid manifest. Plugins are loaded
	// inside the reconcile loop, so a panic here would stop it for every group.
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("plugin %q: %v", pluginID, p)
		}
	}()

	if group.Group == "" {
		return nil, fmt.Errorf("plugin %q: missing API group", pluginID)
	}
	if !trusted && !isPluginManifestGroup(group.Group) {
		return nil, fmt.Errorf("plugin %q: API group %q must end in %s", pluginID, group.Group, pluginManifestGroupSuffix)
	}
	if err := pluginroute.ValidateManifest(pluginID, group); err != nil {
		return nil, err
	}
	apiGroup := pluginroute.APIGroup(group)
	if len(apiGroup.Versions) == 0 {
		return nil, fmt.Errorf("plugin %q has %w", pluginID, ErrNoServedVersions)
	}
	h := sha256.New()
	_, _ = h.Write(key)
	_, _ = h.Write([]byte(group.Group))

	return &PluginBackend{
		key:      "p:" + hex.EncodeToString(h.Sum(nil)),
		pluginID: pluginID,
		group:    apiGroup,
		def:      group,
		client:   client,
		deps:     deps,
	}, nil
}

// newPluginSettingsBackend builds the backend for an app plugin's settings
// API, whose group is the plugin ID. A plugin ID has no dots, so it can never
// claim a core group or a manifest group.
func newPluginSettingsBackend(plugin definition.PluginDefinition, client PluginClientProvider, deps PluginDependencies) (*PluginBackend, error) {
	id := plugin.JSONData.ID
	if !IsAppPluginID(id) || len(validation.IsDNS1123Label(id)) > 0 {
		return nil, fmt.Errorf("plugin %q: invalid app plugin ID for a settings API group", id)
	}
	if err := appsettings.ValidateVersions(plugin); err != nil {
		return nil, err
	}
	key, err := pluginManifestKeyData(plugin, nil, "")
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	_, _ = h.Write(key)
	_, _ = h.Write([]byte(id))

	version := metav1.GroupVersionForDiscovery{GroupVersion: id + "/" + apppluginV0.VERSION, Version: apppluginV0.VERSION}
	return &PluginBackend{
		key:        "p:" + hex.EncodeToString(h.Sum(nil)),
		pluginID:   id,
		info:       plugin.JSONData.Info,
		group:      metav1.APIGroup{Name: id, Versions: []metav1.GroupVersionForDiscovery{version}, PreferredVersion: version},
		settings:   &plugin,
		appInfo:    pluginAppInfo(plugin, id),
		client:     client,
		deps:       deps,
		hasBackend: plugin.JSONData.Backend,
	}, nil
}

type PluginBackend struct {
	key string
	// source is reported by Source; empty for a local plugin.
	source string

	pluginID string
	// metricsID, when set, is the plugin_id the backend's requests are
	// recorded under instead of pluginID, in metrics and spans. A remote
	// deployment without a plugin ID uses its API group, as its connection does.
	metricsID string
	info      plugins.Info
	group     metav1.APIGroup
	// def is the group the handler serves. The settings backend has none: it
	// serves settings.
	def manifest.GroupDefinition
	// appInfo, when set, is published with def's app manifest.
	appInfo *AppInfo
	client  PluginClientProvider
	deps    PluginDependencies

	// settings is set for the backend that serves the plugin's settings API
	// under its plugin ID. Its manifest, the settings manifest, is only
	// published: what it serves is built from settings. It is published as
	// served, with its x-grafana-proxy routes, so a plugin can declare it in
	// place of its plugin.json routes.
	settings *definition.PluginDefinition

	// hasBackend is whether the plugin runs a backend process, for the
	// status page.
	hasBackend bool

	// ownedBy, when set, is the manifest handler's pluginroute.Options.OwnedBy.
	ownedBy func(identity.Requester) bool

	// appAccess overrides local app access for a remote manifest backend.
	// Settings backends keep their separate Settings.AccessChecker policy.
	appAccess pluginaccesscontrol.AppAccessChecker

	// acquire, when set, takes what each loaded handler holds until it is
	// destroyed, such as a reference to a managed plugin's connection.
	acquire func() (release func(), err error)
}

// PluginStatus implements [PluginStatusProvider]. A remote deployment without
// a plugin ID serves no plugin, so it reports none.
func (b *PluginBackend) PluginStatus() (PluginStatus, bool) {
	if b.pluginID == "" {
		return PluginStatus{}, false
	}
	return PluginStatus{ID: b.pluginID, Version: b.info.Version, HasBackend: b.hasBackend}, true
}

func (b *PluginBackend) Group() metav1.APIGroup {
	return b.group
}

// Source implements [Backend].
func (b *PluginBackend) Source() string { return cmp.Or(b.source, sourceLocalPlugin) }

// GroupDefinition implements [GroupDefinitionProvider]. The settings backend
// serves the settings group.
func (b *PluginBackend) GroupDefinition() (manifest.GroupDefinition, bool) {
	if b.settings != nil {
		group, ok, err := b.settings.SettingsGroup()
		if err != nil || !ok {
			return manifest.GroupDefinition{}, false
		}
		return *group, true
	}
	return b.def, b.def.Group != ""
}

// AppInfo implements [AppInfoProvider].
func (b *PluginBackend) AppInfo() (AppInfo, bool) {
	if b.appInfo == nil {
		return AppInfo{}, false
	}
	return *b.appInfo, true
}

func (b *PluginBackend) Key() string {
	return b.key
}

func (b *PluginBackend) Load(ctx context.Context) (http.Handler, error) {
	release := func() {}
	if b.acquire != nil {
		var err error
		if release, err = b.acquire(); err != nil {
			return nil, err
		}
	}
	// Release unless the handler takes it over, also when load panics: the
	// router recovers the panic and retries the load.
	loaded := false
	defer func() {
		if !loaded {
			release()
		}
	}()
	handler, err := b.load(ctx)
	if err != nil {
		return nil, err
	}
	loaded = true
	return &tracedPluginHandler{Handler: handler, pluginID: b.metricsPluginID(), group: b.group.Name, release: release}, nil
}

// metricsPluginID is the plugin_id the backend's requests are recorded under.
func (b *PluginBackend) metricsPluginID() string {
	return cmp.Or(b.metricsID, b.pluginID)
}

func (b *PluginBackend) load(ctx context.Context) (*pluginroute.Handler, error) {
	clientV2, clientV3, err := b.client(ctx, b.pluginID)
	if err != nil {
		return nil, err
	}
	cfg := b.deps.Cfg
	if cfg == nil {
		cfg = setting.NewCfg()
	}
	opts := pluginroute.Options{
		PluginInfo:      b.info,
		Storage:         pluginroute.UnifiedStorage(b.deps.Unified, b.deps.SecureValues, b.deps.RESTConfigProvider),
		Decrypter:       b.deps.Decrypter,
		Tracer:          b.deps.Tracer,
		BuildVersion:    cfg.BuildVersion,
		MetricsRegister: b.deps.MetricsRegister,
	}
	if b.settings != nil {
		return b.loadSettings(ctx, cfg, opts, clientV2)
	}
	if b.appAccess != nil {
		opts.AccessChecker = b.appAccess
	} else if b.deps.AccessControl != nil {
		opts.AccessChecker = pluginaccesscontrol.NewAppAccessChecker(b.deps.AccessControl)
	}
	opts.OwnedBy = b.ownedBy
	return b.loadManifest(cfg, opts, clientV3)
}

// settingsPluginClient guards client with the circuit breaker and, when
// Settings.AuthenticateV2 is set (for local and remote plugins), authenticates
// calls outside it. Authentication failures say nothing about whether the plugin
// is reachable, so the breaker must not see them.
func (b *PluginBackend) settingsPluginClient(client plugins.Client) (plugins.Client, error) {
	client = &breakerPluginClient{Client: client}
	if !b.deps.Settings.AuthenticateV2 {
		return client, nil
	}
	return settingsClient(client, []backend.HandlerMiddleware{newV2AuthenticationMiddleware(b.pluginID,
		withAuthFailureOutcome(pluginauth.ClientV3TokenExchanger(b.deps.Cfg, b.deps.PluginAuth, b.pluginID, b.deps.TokenExchanger)))})
}

// loadSettings serves the settings API, which calls the plugin through its
// v2 client only.
func (b *PluginBackend) loadSettings(ctx context.Context, cfg *setting.Cfg, opts pluginroute.Options, client plugins.Client) (*pluginroute.Handler, error) {
	opts.AccessChecker = pluginaccesscontrol.NewAppAccessCheckerWithClient(b.deps.AccessClient)
	if b.deps.Settings.AccessChecker != nil {
		opts.AccessChecker = b.deps.Settings.AccessChecker
	}
	opts.NamespaceAuthorizer = b.deps.Settings.NamespaceAuthorizer
	if client != nil {
		var err error
		if opts.PluginClient, err = b.settingsPluginClient(client); err != nil {
			return nil, err
		}
	}
	opts.ContextProvider = b.deps.ContextProvider
	opts.Features = b.deps.Features
	readOnly, storeFor := b.deps.Settings.ReadOnly, b.deps.Settings.LegacyStore
	if b.deps.Settings.WritableStore != nil && b.deps.Settings.Writable != nil && b.deps.Settings.Writable(b.pluginID) {
		readOnly, storeFor = false, b.deps.Settings.WritableStore
	}
	opts.Settings = appsettings.Options{
		ReadOnly:                 readOnly,
		WriteChecker:             b.deps.Settings.WriteChecker,
		RegisterProxy:            openfeature.NewDefaultClient().Boolean(ctx, featuremgmt.FlagApppluginsHandleProxyRequests, false, openfeature.TransactionContext(ctx)),
		AccessControl:            b.deps.AccessControl,
		DataProxyLogging:         cfg.DataProxyLogging,
		SendUserHeader:           cfg.SendUserHeader,
		PluginsAppsSkipVerifyTLS: cfg.PluginsAppsSkipVerifyTLS,
	}
	if storeFor != nil {
		store, err := storeFor(ctx, b.pluginID)
		if err != nil {
			return nil, fmt.Errorf("plugin %q: legacy settings store: %w", b.pluginID, err)
		}
		if store == nil {
			return nil, fmt.Errorf("plugin %q: legacy settings store provider returned no store", b.pluginID)
		}
		opts.Settings.LegacyStore = store
	}
	opts.DualWrite = b.deps.DualWrite
	opts.StorageOpts = &options.StorageOptions{UnifiedStorageConfig: cfg.UnifiedStorage}
	opts.BuilderMetrics = b.deps.BuilderMetrics
	handler, err := pluginroute.NewAppSettingsHandler(*b.settings, opts)
	if err != nil && opts.Settings.LegacyStore != nil {
		opts.Settings.LegacyStore.Destroy()
	}
	return handler, err
}

// loadManifest serves a manifest's kinds and routes, which call the plugin
// through its v3 client only.
func (b *PluginBackend) loadManifest(cfg *setting.Cfg, opts pluginroute.Options, client clientv3.Client) (*pluginroute.Handler, error) {
	// A baasbridge client forwards the requester's own credentials, so an
	// exchanged token would go unused.
	bridged := baasbridge.IsClient(client) //nolint:staticcheck
	if client != nil {
		client = &breakerPluginClientV3{Client: client}
	}
	if !bridged {
		// Keep authentication outside the breaker: token exchange failures do not
		// indicate whether the plugin is reachable.
		var err error
		client, err = v3.WithAuthentication(client, b.pluginID, []string{b.group.Name},
			withAuthFailureOutcome(pluginauth.ClientV3TokenExchanger(b.deps.Cfg, b.deps.PluginAuth, b.pluginID, b.deps.TokenExchanger)))
		if err != nil {
			return nil, err
		}
	}
	apiserverSection := cfg.SectionWithEnvOverrides(searchapi.ConfigSection)
	opts.ClientV3 = client
	opts.AccessClient = b.deps.AccessClient
	opts.Search = b.deps.Unified
	opts.Store = b.deps.Unified
	opts.HybridAPIEnabled = apiserverSection.Key(searchapi.ConfigKeyHybrid).MustBool(true)
	opts.KeysAPIEnabled = apiserverSection.Key(keysapi.ConfigKey).MustBool(false)
	return pluginroute.NewHandler(b.pluginID, b.def, opts)
}

// withAuthFailureOutcome records failed token exchanges on the request, for
// grafana_router_backend_failures_total. They fail the call before it reaches
// the plugin.
func withAuthFailureOutcome(exchanger authn.TokenExchanger) authn.TokenExchanger {
	if exchanger == nil {
		return nil
	}
	return &authOutcomeExchanger{TokenExchanger: exchanger}
}

type authOutcomeExchanger struct{ authn.TokenExchanger }

func (e *authOutcomeExchanger) Exchange(ctx context.Context, r authn.TokenExchangeRequest) (*authn.TokenExchangeResponse, error) {
	res, err := e.TokenExchanger.Exchange(ctx, r)
	if err != nil && ctx.Err() == nil {
		setContextFailure(ctx, FailureAuth)
	}
	return res, err
}

func preparePluginAPIs(ctx context.Context, plugin *definition.PluginDefinition) {
	if plugin.Plugin == nil {
		loadSettingsManifest(ctx, plugin)
		return
	}
	if err := plugin.ApplyPluginManifest(); err != nil {
		warnPluginOnce(ctx, "router: skipping unsupported plugin APIs", plugin.JSONData.ID, err)
	}
}

func loadSettingsManifest(ctx context.Context, plugin *definition.PluginDefinition) {
	if plugin.Plugin != nil {
		return
	}
	if err := plugin.LoadSettings(); err != nil {
		warnPluginOnce(ctx, "router: parts of the plugin settings manifest are not served", plugin.JSONData.ID, err)
	}
}

// pluginWarned holds the (message, plugin, reason) triples warnPluginOnce has
// logged. It is bounded by the plugins and the ways their manifests can be
// wrong.
var pluginWarned sync.Map

// warnPluginOnce logs a warning about a plugin the first time it is given.
// Every poll loads each plugin's manifests again, and the reason does not
// change until the plugin does.
func warnPluginOnce(ctx context.Context, msg, pluginID string, err error) {
	if _, seen := pluginWarned.LoadOrStore(msg+"\x00"+pluginID+"\x00"+definition.StableErrorText(err), struct{}{}); !seen {
		logging.FromContext(ctx).Warn(msg, "pluginId", pluginID, "reason", err)
	}
}
