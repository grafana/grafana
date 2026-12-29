package appsettings

import (
	"context"
	"fmt"
	"sync"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/experimental/pluginschema"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana/apps/secret/pkg/decrypt"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	grafanaregistry "github.com/grafana/grafana/pkg/apiserver/registry/generic"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/definition"
	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginaccesscontrol"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/apistore"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/registry/rest"
	genericapiserver "k8s.io/apiserver/pkg/server"
)

var (
	_ builder.APIGroupBuilder          = (*Builder)(nil)
	_ builder.APIGroupVersionsProvider = (*Builder)(nil)
)

// Direct access to read objects directly from storage.
type getter = func(ctx context.Context, gvr schema.GroupVersionResource, name string) (runtime.Object, error)

// PluginClient is a subset of the plugins.Client interface with only the
// functions supported by the app plugins
type PluginClient interface {
	backend.CheckHealthHandler
	backend.CallResourceHandler
}

// PluginContext requires adding system settings (feature flags, etc) to the datasource config
type PluginContextWrapper interface {
	// Get the plugin context for an app plugin request
	PluginContextForApp(ctx context.Context, pluginID string, appSettings *backend.AppInstanceSettings) (context.Context, backend.PluginContext, error)
}

type Options struct {
	RegisterProxy bool
	// ReadOnly disables settings writes and watches without changing storage
	// selection. The settings are otherwise described as when they are writable,
	// and their subresources, including the plugin's custom routes, are served
	// unchanged.
	ReadOnly bool

	DataProxyLogging         bool // from cfg
	SendUserHeader           bool // from cfg
	PluginsAppsSkipVerifyTLS bool // from cfg

	// ClientV3, when set, is called for health and resources instead of the v2
	// client, which serves what the plugin does not implement in v3. It must
	// authenticate its calls. Settings writes are then also validated against
	// the schema the plugin declares.
	ClientV3 ClientV3
	// ClientV3Available, when set, is whether ClientV3 can be called now.
	ClientV3Available func(context.Context) bool

	// When this exists, dual write settings will be used
	LegacyStore grafanarest.Storage

	// Direct access to legacy access control, for settings writes and the proxy
	AccessControl ac.AccessControl

	// WriteChecker authorizes settings writes instead of the legacy write
	// permission check through AccessControl.
	WriteChecker pluginaccesscontrol.AppAccessChecker
}

// Builder serves app settings and their health, resource and proxy endpoints.
type Builder struct {
	// The settings API group is the plugin ID.
	group      string
	pluginJSON plugins.JSONData
	settings   *manifest.GroupDefinition // declares the resources and proxy routes
	backend    pluginBackend
	schemas    map[string]*pluginschema.PluginSchema
	decrypter  decrypt.DecryptService
	authorizer authorizer.Authorizer
	features   featuremgmt.FeatureToggles
	tracer     tracing.Tracer

	// optional configuration
	opts Options

	// Get values from storage
	getter getter

	validateSpec specValidator // nil when settings are not validated

	secureValues secureValuesCache
	proxy        *proxyHandler

	routesOnce sync.Once
	routes     *settingsRoutes
}

// ValidateVersions keeps discovery and the settings handler in sync. An app
// that declares no settings group gets the built-in settings API.
func ValidateVersions(plugin definition.PluginDefinition) error {
	settings, ok, err := plugin.SettingsGroup()
	if err != nil || !ok {
		return err
	}
	for _, v := range settings.Versions {
		if v.Served && v.Name != apppluginV0.VERSION {
			return fmt.Errorf("plugin %q: unsupported settings version %q, only %s is served", plugin.JSONData.ID, v.Name, apppluginV0.VERSION)
		}
	}
	for _, v := range settings.Versions {
		if v.Served {
			return nil
		}
	}
	return fmt.Errorf("plugin %q: settings must serve %s", plugin.JSONData.ID, apppluginV0.VERSION)
}

func NewBuilder(
	plugin definition.PluginDefinition,
	client PluginClient, // will only ever be called with the same plugin id!
	contextProvider PluginContextWrapper,
	decrypter decrypt.DecryptService, // when not reading legacy
	accessChecker pluginaccesscontrol.AppAccessChecker,
	opts Options, // can change without updating wire :)
	tracer tracing.Tracer, // needed for proxy
	features featuremgmt.FeatureToggles, // needed for proxy
) (*Builder, error) {
	if err := ValidateVersions(plugin); err != nil {
		return nil, err
	}
	if client == nil || contextProvider == nil {
		return nil, fmt.Errorf("plugin %q: settings require a plugin client and context provider", plugin.JSONData.ID)
	}
	settings, _, err := plugin.SettingsGroup()
	if err != nil {
		return nil, err
	}
	var calls pluginBackend = &v2Backend{pluginID: plugin.JSONData.ID, client: client, contextProvider: contextProvider}
	if opts.ClientV3 != nil {
		calls = &v3Backend{pluginID: plugin.JSONData.ID, client: opts.ClientV3, available: opts.ClientV3Available, v2: calls}
	}
	b := &Builder{
		group:      plugin.JSONData.ID,
		pluginJSON: plugin.JSONData,
		settings:   settings,
		backend:    calls,
		schemas:    plugin.Schemas,
		decrypter:  decrypter,
		authorizer: newSettingsAuthorizer(plugin.JSONData.ID, accessChecker, opts),
		opts:       opts,
		features:   features,
		tracer:     tracer,
	}
	if opts.ClientV3 != nil {
		b.validateSpec = b.newSpecValidator()
	}
	return b, nil
}

// settingsRoutes returns the routes the settings manifest declares. When they
// cannot be compiled, none are served or published.
func (b *Builder) settingsRoutes() *settingsRoutes {
	b.routesOnce.Do(func() {
		routes, err := compileSettingsRoutes(b.settings)
		if err != nil {
			logger.Warn("plugin settings routes are not served", "plugin", b.group, "reason", err)
			routes = &settingsRoutes{}
		}
		b.routes = routes
	})
	return b.routes
}

// proxyRoutes returns the proxy routes the settings manifest declares, or nil
// when the proxy is not registered or there are none.
func (b *Builder) proxyRoutes() *proxyRoutes {
	if !b.opts.RegisterProxy {
		return nil
	}
	return b.settingsRoutes().proxy
}

// GetGroupVersions returns the settings API version.
func (b *Builder) GetGroupVersions() []schema.GroupVersion {
	return []schema.GroupVersion{{Group: b.group, Version: apppluginV0.VERSION}}
}

func (b *Builder) InstallSchema(scheme *runtime.Scheme) error {
	gv := b.GetGroupVersions()[0]
	if err := apppluginV0.AddKnownTypes(scheme, gv); err != nil {
		return err
	}
	return scheme.SetVersionPriority(gv)
}

func (b *Builder) UpdateAPIGroupInfo(apiGroupInfo *genericapiserver.APIGroupInfo, opts builder.APIGroupOptions) error {
	registerSubresourceMetrics(opts.MetricsRegister)
	settingsRI := apppluginV0.SettingsResourceInfo.WithGroupAndShortName(
		b.group, b.pluginJSON.ID,
	)

	if opts.OptsGetter == nil {
		return fmt.Errorf("apps require a storage options getter")
	}

	b.applyDefaultStorageConfig(opts, settingsRI)
	unified, err := grafanaregistry.NewRegistryStore(opts.Scheme, settingsRI,
		opts.StorageOptsGetterFor(settingsRI, apistore.StorageOptions{
			EnableFolderSupport: false,
			SharedStorage: &apistore.SharedStorage{
				Group: apppluginV0.GROUP,
				Name: &apistore.SharedName{
					Served: apppluginV0.INSTANCE_NAME,
					Stored: b.pluginJSON.ID,
				},
			},
		}))
	if err != nil {
		return err
	}
	if legacy, ok := b.opts.LegacyStore.(interface{ setAutoEnabled(bool) }); ok {
		legacy.setAutoEnabled(b.pluginJSON.AutoEnabled)
	}
	var settingsStorage grafanarest.Storage = unified
	if b.opts.LegacyStore != nil && opts.DualWriteBuilder != nil {
		settingsStorage, err = opts.DualWriteBuilder(settingsRI.GroupResource(), b.opts.LegacyStore, unified)
		if err != nil {
			return err
		}
	}
	settingsStorage = &lifecycleStorage{Storage: settingsStorage, pluginID: b.pluginJSON.ID, autoEnabled: b.pluginJSON.AutoEnabled}
	// The subresources are served by SubresourceHandler.
	served := rest.Storage(settingsStorage)
	if b.opts.ReadOnly {
		served = readOnlyStorage{settingsStorage}
	}
	apiGroupInfo.VersionedResourcesStorageMap[apppluginV0.VERSION] = map[string]rest.Storage{
		settingsRI.StoragePath(): served,
	}

	// Direct reads of this plugin's own storage, by group version resource.
	b.getter = func(ctx context.Context, gvr schema.GroupVersionResource, name string) (runtime.Object, error) {
		if gvr.Resource == apppluginV0.APP_RESOURCE_NAME {
			return settingsStorage.Get(ctx, name, &v1.GetOptions{})
		}

		return nil, apierrors.NewInternalError(fmt.Errorf("no storage registered for %s", gvr))
	}
	return nil
}

func (b *Builder) applyDefaultStorageConfig(opts builder.APIGroupOptions, ri utils.ResourceInfo) {
	if opts.StorageOpts == nil {
		return
	}
	applyDefaultSettingsStorageConfig(opts.StorageOpts.UnifiedStorageConfig, ri)
}

// ApplyDefaultSettingsStorageConfig resolves the settings storage config
// for pluginID into cfg. The dual-write service reads the shared config map, so
// callers that install settings on a copy of it must resolve the default here first.
func ApplyDefaultSettingsStorageConfig(cfg map[string]setting.UnifiedStorageConfig, pluginID string) {
	applyDefaultSettingsStorageConfig(cfg, apppluginV0.SettingsResourceInfo.WithGroupAndShortName(pluginID, pluginID))
}

func applyDefaultSettingsStorageConfig(cfg map[string]setting.UnifiedStorageConfig, ri utils.ResourceInfo) {
	if cfg == nil {
		return
	}
	key := ri.GroupResource().String()
	if config, ok := setting.ResolveAppSettingsStorageConfig(cfg, key); ok {
		cfg[key] = config
	}
}

func (b *Builder) AllowedV0Alpha1Resources() []string {
	return []string{builder.AllResourcesAllowed}
}
