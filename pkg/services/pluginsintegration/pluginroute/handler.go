// Package pluginroute builds an HTTP handler for a single app plugin's API group.
package pluginroute

import (
	"context"
	"fmt"
	"maps"
	"mime"
	"net/http"
	"slices"
	"strings"
	"sync"

	authlib "github.com/grafana/authlib/types"
	"github.com/prometheus/client_golang/prometheus"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/authorization/union"
	discoveryendpoint "k8s.io/apiserver/pkg/endpoints/discovery/aggregated"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/generic"
	genericapiserver "k8s.io/apiserver/pkg/server"
	serverstorage "k8s.io/apiserver/pkg/server/storage"
	"k8s.io/apiserver/pkg/storage/storagebackend"
	clientrest "k8s.io/client-go/rest"
	"k8s.io/kube-openapi/pkg/common"

	"github.com/grafana/grafana-app-sdk/app"
	clientv3 "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
	"github.com/grafana/grafana/apps/secret/pkg/decrypt"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	appsdkapiserver "github.com/grafana/grafana/pkg/apiserver/appsdk"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/definition"
	searchapi "github.com/grafana/grafana/pkg/registry/apis/search"
	secret "github.com/grafana/grafana/pkg/registry/apis/secret/contracts"
	apiserverauthenticator "github.com/grafana/grafana/pkg/services/apiserver/auth/authenticator"
	apiserverauthorizer "github.com/grafana/grafana/pkg/services/apiserver/auth/authorizer"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	"github.com/grafana/grafana/pkg/services/apiserver/options"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginaccesscontrol"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginroute/appsettings"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/unified/apistore"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// StorageProvider gets the plugin's own scheme and codecs, since another
// plugin's scheme cannot encode this plugin's manifest kinds.
type StorageProvider func(*runtime.Scheme, serializer.CodecFactory, []schema.GroupVersion) (generic.RESTOptionsGetter, error)

type Options struct {
	PluginInfo          plugins.Info
	Storage             StorageProvider
	PluginClient        appsettings.PluginClient
	ClientV3            clientv3.Client
	ContextProvider     appsettings.PluginContextWrapper
	Decrypter           decrypt.DecryptService
	AccessChecker       pluginaccesscontrol.AppAccessChecker
	NamespaceAuthorizer authorizer.Authorizer
	// AccessClient runs the access checks a manifest declares on its routes.
	// A route that declares one is refused without it.
	AccessClient authlib.AccessChecker
	// OwnedBy reports whether an access policy owns the group, which grants it
	// every verb on the group's kinds. Set it for a group made at runtime,
	// whose name a token's permissions can't hold in advance.
	OwnedBy          func(identity.Requester) bool
	HybridAPIEnabled bool
	KeysAPIEnabled   bool
	Search           resourcepb.ResourceIndexClient

	// ClusterHybridSearch uses service credentials accepted by remote storage for cluster search.
	ClusterHybridSearch searchapi.HybridSearchClient

	Store           resourcepb.ResourceStoreClient
	Settings        appsettings.Options
	Tracer          tracing.Tracer
	Features        featuremgmt.FeatureToggles
	BuildVersion    string
	MetricsRegister prometheus.Registerer

	// Legacy settings use the same migration policy as the embedded API server.
	DualWrite      dualwrite.Service
	StorageOpts    *options.StorageOptions
	BuilderMetrics *builder.BuilderMetrics
}

type Handler struct {
	http.Handler
	destroy func()
	once    sync.Once
}

// Destroy releases storage after the caller has stopped serving and drained requests.
func (h *Handler) Destroy() {
	h.once.Do(h.destroy)
}

func APIGroup(m *app.ManifestData) metav1.APIGroup {
	g := metav1.APIGroup{Name: m.Group}
	for _, v := range m.Versions {
		if !v.Served {
			continue
		}
		gv := metav1.GroupVersionForDiscovery{GroupVersion: fmt.Sprintf("%s/%s", g.Name, v.Name), Version: v.Name}
		g.Versions = append(g.Versions, gv)
		if v.Name == m.PreferredVersion {
			g.PreferredVersion = gv
		}
	}

	// When the preferred version is not specified, pick the last non-alpha version
	if g.PreferredVersion.Version == "" && len(g.Versions) > 0 {
		for _, v := range slices.Backward(g.Versions) {
			if !strings.Contains(v.Version, "alpha") {
				g.PreferredVersion = v
				break
			}
		}
		if g.PreferredVersion.Version == "" {
			g.PreferredVersion = g.Versions[len(g.Versions)-1]
		}
	}
	// Discovery lists versions in order of preference.
	if i := slices.Index(g.Versions, g.PreferredVersion); i > 0 {
		g.Versions = append([]metav1.GroupVersionForDiscovery{g.PreferredVersion}, slices.Delete(g.Versions, i, i+1)...)
	}
	return g
}

// NewHandler installs resources, admission, custom routes and OpenAPI without
// starting a listener or background hooks. The caller must authenticate requests
// and put an identity.Requester in their context before invoking the handler.
// A manifest without kinds gets a handler with no API server behind it, and
// needs no storage provider.
func NewHandler(pluginID string, manifest *app.ManifestData, opts Options) (*Handler, error) {
	b, err := newManifestBuilder(pluginID, manifest, opts)
	if err != nil {
		return nil, err
	}
	if len(b.GetGroupVersions()) == 0 {
		return nil, fmt.Errorf("plugin %q has no served versions", pluginID)
	}
	reg := opts.MetricsRegister
	if reg == nil {
		reg = prometheus.NewRegistry()
	}
	if !hasKinds(manifest) {
		return newRoutesOnlyHandler(b, reg)
	}
	authz, err := b.unionAuthorizer()
	if err != nil {
		return nil, fmt.Errorf("%s: authorization: %w", manifest.Group, err)
	}
	if b.documents, err = b.versionDocuments(b.kindlessVersions()); err != nil {
		return nil, err
	}
	return newServerHandler(b, opts, reg, authz, b.buildHandlerChain, b.installAPIGroup)
}

// NewAppSettingsHandler serves the settings API of an app plugin under its plugin
// ID: the single "app" resource, always named "instance", with its health,
// resources and proxy subresources. Like [NewHandler], it starts no listener and
// the caller must authenticate requests.
func NewAppSettingsHandler(plugin definition.PluginDefinition, opts Options) (*Handler, error) {
	if opts.AccessChecker == nil {
		opts.AccessChecker = denyPluginAccess
	}
	if opts.Tracer == nil {
		opts.Tracer = tracing.NewNoopTracerService()
	}
	if opts.Features == nil {
		opts.Features = featuremgmt.WithFeatures()
	}
	b, err := appsettings.NewBuilder(plugin, opts.PluginClient, opts.ContextProvider,
		opts.Decrypter, opts.AccessChecker, opts.Settings, opts.Tracer, opts.Features)
	if err != nil {
		return nil, err
	}
	reg := opts.MetricsRegister
	if reg == nil {
		reg = prometheus.NewRegistry()
	}
	namespaceAuthorizer := opts.NamespaceAuthorizer
	if namespaceAuthorizer == nil {
		namespaceAuthorizer = apiserverauthorizer.NewNamespaceAuthorizer()
	}
	authz, err := union.New(
		union.NamedAuthorizer{AuthorizerName: "impersonation", Authorizer: apiserverauthorizer.NewImpersonationAuthorizer()},
		union.NamedAuthorizer{AuthorizerName: "namespace", Authorizer: namespaceAuthorizer},
		union.NamedAuthorizer{AuthorizerName: "plugin", Authorizer: b.GetAuthorizer()},
	)
	if err != nil {
		return nil, fmt.Errorf("%s: authorization: %w", plugin.JSONData.ID, err)
	}
	// The subresources sit inside the chain so they are authenticated and
	// authorized like the settings resource itself.
	chain := func(builders []builder.APIGroupBuilder, reg prometheus.Registerer) builder.BuildHandlerChainFunc {
		defaultChain := builder.GetDefaultBuildHandlerChainFunc(builders, reg)
		return func(delegate http.Handler, c *genericapiserver.Config) http.Handler {
			return defaultChain(b.SubresourceHandler(delegate), c)
		}
	}
	handler, err := newServerHandler(b, opts, reg, authz, chain,
		func(server *genericapiserver.GenericAPIServer, _ *genericapiserver.Config, info *genericapiserver.APIGroupInfo) error {
			return server.InstallAPIGroup(info)
		})
	if err != nil {
		return nil, err
	}
	destroy := handler.destroy
	handler.destroy = func() {
		destroy()
		b.Destroy()
	}
	return handler, nil
}

func denyPluginAccess(context.Context, identity.Requester, string) (authorizer.Decision, string, error) {
	return authorizer.DecisionDeny, "no plugin access checker is configured", nil
}

// longRunningRoutes is implemented by a builder whose routes can declare that
// they are long-running.
type longRunningRoutes interface {
	withLongRunningRoutes(base request.LongRunningRequestCheck) request.LongRunningRequestCheck
}

// newServerHandler builds an API server for one group builder, backed by the
// options' storage provider.
func newServerHandler(b builder.APIGroupBuilder, opts Options, reg prometheus.Registerer, authz authorizer.Authorizer,
	chain func([]builder.APIGroupBuilder, prometheus.Registerer) builder.BuildHandlerChainFunc,
	installAPIGroup func(*genericapiserver.GenericAPIServer, *genericapiserver.Config, *genericapiserver.APIGroupInfo) error) (*Handler, error) {
	gvs := builder.GetGroupVersions(b)
	group := gvs[0].Group
	if opts.Storage == nil {
		return nil, fmt.Errorf("%s: a storage provider is required", group)
	}
	scheme := builder.ProvideScheme()
	if err := b.InstallSchema(scheme); err != nil {
		return nil, fmt.Errorf("%s: install schema: %w", group, err)
	}
	codecs := builder.ProvideCodecFactory(scheme)
	getter, err := opts.Storage(scheme, codecs, gvs)
	if err != nil {
		return nil, fmt.Errorf("%s: storage: %w", group, err)
	}
	if getter == nil {
		return nil, fmt.Errorf("%s: storage provider returned no REST options getter", group)
	}
	resources := serverstorage.NewResourceConfig()
	resources.EnableVersions(gvs...)
	builders := []builder.APIGroupBuilder{b}
	config := genericapiserver.NewRecommendedConfig(codecs)
	// Complete otherwise derives an address from a listener and exits without one.
	config.ExternalAddress = "localhost:3000"
	config.LoopbackClientConfig = &clientrest.Config{Host: config.ExternalAddress}
	config.EffectiveVersion = builder.GetEffectiveVersion(0, opts.BuildVersion, "", "")
	config.RESTOptionsGetter = getter
	config.AggregatedDiscoveryGroupManager = discoveryendpoint.NewResourceManager("apis")
	config.Authorization.Authorizer = authz
	config.Authentication.Authenticator = apiserverauthenticator.NewAuthenticator()
	if routes, ok := b.(longRunningRoutes); ok {
		config.LongRunningFunc = routes.withLongRunningRoutes(config.LongRunningFunc)
	}
	if err := builder.SetupConfig(scheme, config, builders, opts.BuildVersion,
		chain, gvs,
		[]common.GetOpenAPIDefinitions{appsdkapiserver.GetCommonOpenAPIDefinitions}, reg, resources); err != nil {
		return nil, fmt.Errorf("%s: setup config: %w", group, err)
	}
	// SetupConfig enables v2 by default; PrepareRun would generate an unused
	// document for every group. The router supports only v3 and never routes v2
	// to these handlers. V2 is intentionally unsupported here: do not add eager,
	// lazy, or placeholder v2 handlers. Keep v3 enabled for discovery and the
	// structural schemas used by resource installation and server-side apply.
	config.OpenAPIConfig = nil
	server, err := config.Complete().New(group, genericapiserver.NewEmptyDelegate())
	if err != nil {
		return nil, fmt.Errorf("%s: new server: %w", group, err)
	}
	installed := false
	defer func() {
		if !installed {
			server.Destroy()
		}
	}()

	storageOpts := &options.StorageOptions{}
	if opts.StorageOpts != nil {
		*storageOpts = *opts.StorageOpts
	}
	// Installing settings adds a per-plugin default; do not mutate shared config.
	storageOpts.UnifiedStorageConfig = maps.Clone(storageOpts.UnifiedStorageConfig)
	if storageOpts.UnifiedStorageConfig == nil {
		storageOpts.UnifiedStorageConfig = map[string]setting.UnifiedStorageConfig{}
	}
	var dualWriteBuilder grafanarest.DualWriteBuilder
	if opts.DualWrite != nil && opts.Settings.LegacyStore != nil {
		dualWriteBuilder = builder.NewDualWriteBuilder(scheme, storageOpts, opts.DualWrite, opts.BuilderMetrics)
	}
	info := genericapiserver.NewDefaultAPIGroupInfo(group, scheme, metav1.ParameterCodec, codecs)
	if err := b.UpdateAPIGroupInfo(&info, builder.APIGroupOptions{
		Scheme: scheme, OptsGetter: getter, MetricsRegister: reg,
		StorageOpts:      storageOpts,
		DualWriteBuilder: dualWriteBuilder,
	}); err != nil {
		return nil, fmt.Errorf("%s: build group: %w", group, err)
	}
	info.NegotiatedSerializer = listKindPreserving{typeMetaDefaulting{grafanarest.DefaultNoProtobufNegotiatedSerializer(codecs)}}
	if err := installAPIGroup(server, &config.Config, &info); err != nil {
		return nil, fmt.Errorf("%s: install group: %w", group, err)
	}
	if err := builder.AugmentWebServicesWithCustomRoutes(server.Handler.GoRestfulContainer, builders, reg, resources); err != nil {
		return nil, fmt.Errorf("%s: install custom routes: %w", group, err)
	}
	// OpenAPI v3 is installed by PrepareRun, even though this server is never Run.
	server.PrepareRun()
	installed = true
	return &Handler{Handler: server.Handler, destroy: server.Destroy}, nil
}

var (
	_ builder.APIGroupBuilder          = (*manifestBuilder)(nil)
	_ builder.APIGroupVersionsProvider = (*manifestBuilder)(nil)
	_ builder.APIGroupRouteProvider    = (*manifestBuilder)(nil)
	_ builder.OpenAPIPostProcessor     = (*manifestBuilder)(nil)
)

// ValidateManifest reports whether a manifest can be served for a plugin. It
// checks only that the group is a valid name: which groups a plugin may serve
// is the caller's policy (see newPluginBackend in pkg/router).
func ValidateManifest(pluginID string, manifest *app.ManifestData) error {
	if manifest == nil {
		return fmt.Errorf("missing manifest")
	}
	if manifest.IsEmpty() {
		return fmt.Errorf("plugin %q has an empty app manifest", pluginID)
	}
	if len(validation.IsDNS1123Subdomain(manifest.Group)) > 0 {
		return fmt.Errorf("plugin %q: invalid manifest group %q: must be a DNS subdomain", pluginID, manifest.Group)
	}
	versions := make(map[string]bool, len(manifest.Versions))
	for _, version := range manifest.Versions {
		// Every version is looked up by its name, so a second one with the same
		// name would never be served as declared, and its routes would be mounted
		// twice.
		// A version name is a path segment of every URL the version serves, so it
		// must be one, as it must be for a custom resource definition.
		if errs := validation.IsDNS1035Label(version.Name); len(errs) > 0 {
			return fmt.Errorf("plugin %q: invalid version name %q: %s", pluginID, version.Name, strings.Join(errs, "; "))
		}
		if versions[version.Name] {
			return fmt.Errorf("plugin %q: version %s is declared more than once", pluginID, version.Name)
		}
		versions[version.Name] = true

		// Loading a manifest moves these to the OpenAPI paths, so a manifest that
		// still has them was not loaded through definition and would lose them.
		routes := version.Routes //nolint:staticcheck // SA1019: only checked, to refuse a manifest that was not migrated.
		if len(routes.Cluster) > 0 || len(routes.Namespaced) > 0 || len(routes.Schemas) > 0 {
			return fmt.Errorf("plugin %q: version %s still has deprecated routes; load the manifest with definition.ParseManifest, or call definition.MigrateDeprecatedRoutes", pluginID, version.Name)
		}
		for _, kind := range version.Kinds {
			if len(kind.Routes) > 0 {
				return fmt.Errorf("plugin %q: kind %s in version %s still has its own routes; load the manifest with definition.ParseManifest, or call definition.MigrateDeprecatedRoutes", pluginID, kind.Kind, version.Name)
			}
		}
	}
	return nil
}

func newManifestBuilder(pluginID string, manifest *app.ManifestData, opts Options) (*manifestBuilder, error) {
	if err := ValidateManifest(pluginID, manifest); err != nil {
		return nil, err
	}

	if opts.AccessChecker == nil {
		opts.AccessChecker = denyPluginAccess
	}
	if opts.Tracer == nil {
		opts.Tracer = tracing.NewNoopTracerService()
	}
	b := &manifestBuilder{
		group:         manifest.Group,
		manifest:      manifest,
		pluginID:      pluginID,
		clientV3:      opts.ClientV3,
		decrypter:     newSecureValueLookup(opts.Decrypter),
		accessChecker: opts.AccessChecker,
		accessClient:  opts.AccessClient,
		search:        opts.Search,
		store:         opts.Store,
		tracer:        opts.Tracer,
		opts:          opts,
		kindPolicies:  kindPolicies(manifest),
	}
	b.clusterHybridRoutes = b.buildClusterHybridRoutes()
	return b, nil
}

// unionAuthorizer is the authorizer a plugin's requests pass, whether or not an
// API server is built for them.
func (b *manifestBuilder) unionAuthorizer() (authorizer.Authorizer, error) {
	return union.New(
		union.NamedAuthorizer{AuthorizerName: "impersonation", Authorizer: apiserverauthorizer.NewImpersonationAuthorizer()},
		union.NamedAuthorizer{AuthorizerName: "namespace", Authorizer: apiserverauthorizer.NewNamespaceAuthorizer()},
		union.NamedAuthorizer{AuthorizerName: "plugin", Authorizer: b.GetAuthorizer()},
	)
}

// buildHandlerChain is the default apiserver chain with the manifest's routes
// mounted ahead of the apiserver's own handlers. They sit inside the chain so
// they are authenticated and authorized like any other request.
func (b *manifestBuilder) buildHandlerChain(builders []builder.APIGroupBuilder, reg prometheus.Registerer) builder.BuildHandlerChainFunc {
	chain := builder.GetDefaultBuildHandlerChainFunc(builders, reg)
	return func(delegate http.Handler, c *genericapiserver.Config) http.Handler {
		next := delegate
		if b.documents != nil {
			next = b.documents(delegate)
		}
		return strategicMergeAsMergePatch(chain(b.routeMux(next, reg), c))
	}
}

// strategicMergeAsMergePatch translates older frontend clients' default patches
// to JSON merge patches because unstructured kinds reject strategic merge.
// TODO: Remove this wrapper once the frontend change in #140874 has been deployed for two weeks.
func strategicMergeAsMergePatch(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch {
			mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err == nil && mediaType == string(types.StrategicMergePatchType) {
				r.Header.Set("Content-Type", mime.FormatMediaType(string(types.MergePatchType), params))
			}
		}
		next.ServeHTTP(w, r)
	})
}

func UnifiedStorage(client resource.ResourceClient, secrets secret.InlineSecureValueSupport, configProvider apistore.RestConfigProvider) StorageProvider {
	return func(_ *runtime.Scheme, codecs serializer.CodecFactory, gvs []schema.GroupVersion) (generic.RESTOptionsGetter, error) {
		if client == nil {
			return nil, fmt.Errorf("a unified storage client is required")
		}
		return apistore.NewRESTOptionsGetterForClient(client, secrets,
			storagebackend.Config{Codec: codecs.LegacyCodec(gvs...)}, configProvider, nil), nil
	}
}
