package apiserver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"

	"github.com/prometheus/client_golang/prometheus"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apiserver/pkg/audit"
	discoveryendpoint "k8s.io/apiserver/pkg/endpoints/discovery/aggregated"
	genericapifilters "k8s.io/apiserver/pkg/endpoints/filters"
	"k8s.io/apiserver/pkg/endpoints/responsewriter"
	genericapiserver "k8s.io/apiserver/pkg/server"
	"k8s.io/apiserver/pkg/util/notfoundhandler"
	clientrest "k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/kube-openapi/pkg/common"

	"github.com/grafana/authlib/types"
	"github.com/grafana/dskit/services"
	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	"github.com/grafana/grafana/pkg/api/routing"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	iamv0 "github.com/grafana/grafana/pkg/apis/iam/v0alpha1"
	searchv0 "github.com/grafana/grafana/pkg/apis/search/v0alpha1"
	appsdkapiserver "github.com/grafana/grafana/pkg/apiserver/appsdk"
	"github.com/grafana/grafana/pkg/apiserver/auditing"
	grafanaresponsewriter "github.com/grafana/grafana/pkg/apiserver/endpoints/responsewriter"
	"github.com/grafana/grafana/pkg/apiserver/rawroutes"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/middleware"
	"github.com/grafana/grafana/pkg/modules"
	"github.com/grafana/grafana/pkg/registry"
	searchapi "github.com/grafana/grafana/pkg/registry/apis/search"
	secret "github.com/grafana/grafana/pkg/registry/apis/secret/contracts"
	"github.com/grafana/grafana/pkg/services/apiserver/aggregatorrunner"
	"github.com/grafana/grafana/pkg/services/apiserver/appinstaller"
	"github.com/grafana/grafana/pkg/services/apiserver/auth/authenticator"
	"github.com/grafana/grafana/pkg/services/apiserver/auth/authorizer"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	keysapi "github.com/grafana/grafana/pkg/services/apiserver/keys"
	"github.com/grafana/grafana/pkg/services/apiserver/keysroutes"
	grafanaapiserveroptions "github.com/grafana/grafana/pkg/services/apiserver/options"
	"github.com/grafana/grafana/pkg/services/apiserver/searchroutes"
	"github.com/grafana/grafana/pkg/services/apiserver/utils"
	"github.com/grafana/grafana/pkg/services/apiserver/versionpolicy"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/unified/apistore"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

var (
	_ Service                    = (*service)(nil)
	_ RestConfigProvider         = (*service)(nil)
	_ registry.BackgroundService = (*service)(nil)
	_ registry.CanBeDisabled     = (*service)(nil)
)

const MaxRequestBodyBytes = 16 * 1024 * 1024 // 16MB - determined by the size of `mediumtext` on mysql, which is used to save dashboard data

type Service interface {
	services.NamedService
	registry.BackgroundService
	registry.CanBeDisabled
}

// RequestRouter routes API groups before the embedded API server.
type RequestRouter interface {
	HandleFunc(http.ResponseWriter, *http.Request, http.Handler)

	// SetUpstream gives the router the started server's handler, so it can
	// serve the server's groups.
	SetUpstream(http.Handler)

	// MiddlewareEnabled reports whether the router serves API groups ahead of
	// the server. It then mounts the remote services itself, replacing the
	// kubernetes aggregator.
	MiddlewareEnabled() bool
}

type service struct {
	services.NamedService

	options    *grafanaapiserveroptions.Options
	restConfig *clientrest.Config
	scheme     *runtime.Scheme
	codecs     serializer.CodecFactory

	cfg      *setting.Cfg
	features featuremgmt.FeatureToggles
	log      log.Logger

	stoppedCh chan error

	db       db.DB
	rr       routing.RouteRegister
	handler  http.Handler
	builders []builder.APIGroupBuilder

	tracing *tracing.TracingService
	metrics prometheus.Registerer

	authorizer *authorizer.GrafanaAuthorizer
	dualWriter dualwrite.Service

	unified            resource.ResourceClient
	secrets            secret.InlineSecureValueSupport
	restConfigProvider RestConfigProvider
	accessClient       types.AccessClient

	buildHandlerChainFuncFromBuilders builder.BuildHandlerChainFuncFromBuilders
	aggregatorRunner                  aggregatorrunner.AggregatorRunner
	apiExtensionsRunner               ApiExtensionsRunner
	appInstallers                     []appsdkapiserver.AppInstaller
	builderMetrics                    *builder.BuilderMetrics

	auditBackend            audit.Backend
	auditPolicyRuleProvider auditing.PolicyRuleProvider
	requestRouter           RequestRouter

	// vpRegistry serves the resolved policy consulted by apistore.encode.
	vpRegistry *versionpolicy.VersionPolicyRegistry
	// groupPriority reads the live scheme; reprioritizeDiscovery uses it without mutating the scheme.
	groupPriority func(string) []schema.GroupVersion
	// groupDiscoveryPriority is each builder group's discovery priority-minimum, preserved across re-prioritize.
	groupDiscoveryPriority map[string]int
	// discoveryManager is nil until the server is built; nil skips re-prioritize (startup sets order at install).
	discoveryManager discoveryendpoint.ResourceManager
}

func ProvideService(
	cfg *setting.Cfg,
	features featuremgmt.FeatureToggles,
	rr routing.RouteRegister,
	tracing *tracing.TracingService,
	db db.DB,
	dualWriter dualwrite.Service,
	unified resource.ResourceClient,
	secrets secret.InlineSecureValueSupport,
	restConfigProvider RestConfigProvider,
	accessClient types.AccessClient,
	buildHandlerChainFuncFromBuilders builder.BuildHandlerChainFuncFromBuilders,
	eventualRestConfigProvider *eventualRestConfigProvider,
	eventualResourceClient *resource.EventualClient,
	reg prometheus.Registerer,
	aggregatorRunner aggregatorrunner.AggregatorRunner,
	apiExtensionsRunner ApiExtensionsRunner,
	appInstallers []appsdkapiserver.AppInstaller,
	builderMetrics *builder.BuilderMetrics,
	auditBackend audit.Backend,
	auditPolicyRuleProvider auditing.PolicyRuleProvider,
	requestRouter RequestRouter,
) (*service, error) {
	scheme := builder.ProvideScheme()
	codecs := builder.ProvideCodecFactory(scheme)
	s := &service{
		scheme:                            scheme,
		codecs:                            codecs,
		log:                               log.New(modules.GrafanaAPIServer),
		cfg:                               cfg,
		features:                          features,
		stoppedCh:                         make(chan error, 1),
		rr:                                rr,
		builders:                          []builder.APIGroupBuilder{},
		authorizer:                        authorizer.NewGrafanaBuiltInSTAuthorizer(),
		tracing:                           tracing,
		db:                                db, // For Unified storage
		metrics:                           reg,
		dualWriter:                        dualWriter,
		unified:                           unified,
		secrets:                           secrets,
		restConfigProvider:                restConfigProvider,
		accessClient:                      accessClient,
		buildHandlerChainFuncFromBuilders: buildHandlerChainFuncFromBuilders,
		aggregatorRunner:                  aggregatorRunner,
		apiExtensionsRunner:               apiExtensionsRunner,
		appInstallers:                     appInstallers,
		builderMetrics:                    builderMetrics,
		auditBackend:                      auditBackend,
		auditPolicyRuleProvider:           auditPolicyRuleProvider,
		requestRouter:                     requestRouter,
	}
	// This will be used when running as a dskit service
	s.NamedService = services.NewBasicService(s.start, s.running, nil).WithName(modules.GrafanaAPIServer)

	// TODO: this is very hacky
	// We need to register the routes in ProvideService to make sure
	// the routes are registered before the Grafana HTTP server starts.
	proxyHandler := func(k8sRoute routing.RouteRegister) {
		handler := func(c *contextmodel.ReqContext) {
			if err := s.AwaitRunning(c.Req.Context()); err != nil {
				c.Resp.WriteHeader(http.StatusInternalServerError)
				_, _ = c.Resp.Write([]byte(http.StatusText(http.StatusInternalServerError)))
				return
			}

			if s.handler == nil {
				c.Resp.WriteHeader(http.StatusNotFound)
				_, _ = c.Resp.Write([]byte(http.StatusText(http.StatusNotFound)))
				return
			}

			req := c.Req
			if req.URL.Path == "" {
				req.URL.Path = "/"
			}

			if c.SignedInUser != nil {
				// For unauthenticated requests, we set the namespace to the requested one
				if !c.IsSignedIn {
					useNamespaceFromPath(req.URL.Path, c.SignedInUser)
				}

				ctx := identity.WithRequester(req.Context(), c.SignedInUser)
				req = req.WithContext(ctx)
			}

			resp := responsewriter.WrapForHTTP1Or2(c.Resp)
			s.requestRouter.HandleFunc(resp, req, s.handler)
		}
		// Allow unauthenticated GET access to snapshots and the dashboard subresource.
		// Snapshots are shared via URL with the key, so they are always publicly accessible.
		// Authorization is enforced by the snapshot authorizer.
		snapshotPath := "/" + dashv0.GROUP + "/" + dashv0.VERSION + "/namespaces/:namespace/snapshots/:name"
		k8sRoute.Get(snapshotPath, handler)
		k8sRoute.Get(snapshotPath+"/dashboard", handler)

		// Allow unauthenticated GET of the SSO login-config singleton: the login
		// page needs it before the user authenticates. The response is secret-free.
		ssoLoginConfigPath := "/" + iamv0.GROUP + "/" + iamv0.VERSION + "/namespaces/:namespace/ssosettings/~"
		k8sRoute.Get(ssoLoginConfigPath, handler)

		k8sRoute.Any("/", middleware.ReqSignedIn, handler)
		k8sRoute.Any("/*", middleware.ReqSignedIn, handler)
	}

	// Raw routes are registered before the /apis proxy so they are matched
	// ahead of its catch-all and never enter the k8s handler chain.
	if rawRoutes := rawroutes.Collect(appInstallers); len(rawRoutes) > 0 {
		var rawErr error
		s.rr.Group("/apis", func(apis routing.RouteRegister) {
			rawErr = registerRawRoutes(apis, rawRoutes)
		})
		if rawErr != nil {
			return nil, rawErr
		}
	}
	s.rr.Group("/apis", proxyHandler)
	s.rr.Group("/livez", proxyHandler)
	s.rr.Group("/readyz", proxyHandler)
	s.rr.Group("/healthz", proxyHandler)
	s.rr.Group("/openapi", proxyHandler)
	s.rr.Group("/version", proxyHandler)

	eventualRestConfigProvider.cfg = s
	close(eventualRestConfigProvider.ready)

	// Hand the resource client to consumers wired before it (e.g. the authz
	// folder store, which lists folders via search). See resource.EventualClient.
	eventualResourceClient.Set(unified)

	return s, nil
}

func (s *service) GetRestConfig(ctx context.Context) (*clientrest.Config, error) {
	if err := s.AwaitRunning(ctx); err != nil {
		return nil, fmt.Errorf("unable to get rest config: %w", err)
	}
	return s.restConfig, nil
}

func (s *service) IsDisabled() bool {
	return false
}

// Run is an adapter for the BackgroundService interface.
func (s *service) Run(ctx context.Context) error {
	if err := s.StartAsync(ctx); err != nil {
		return err
	}
	stopCtx := context.Background()
	return s.AwaitTerminated(stopCtx)
}

func (s *service) RegisterAPI(b builder.APIGroupBuilder) {
	s.builders = append(s.builders, b)
}

func (s *service) RegisterAppInstaller(i appsdkapiserver.AppInstaller) {
	s.appInstallers = append(s.appInstallers, i)
}

// nolint:gocyclo
func (s *service) start(ctx context.Context) error {
	// Get the list of groups the server will support
	builders := s.builders
	groupVersions := make([]schema.GroupVersion, 0, len(builders))

	// Install schemas for existing builders
	for _, b := range builders {
		gvs := builder.GetGroupVersions(b)
		groupVersions = append(groupVersions, gvs...)
		if len(gvs) == 0 {
			return fmt.Errorf("no group versions found for builder %T", b)
		}
		if err := b.InstallSchema(s.scheme); err != nil {
			return err
		}
		pvs := s.scheme.PrioritizedVersionsForGroup(gvs[0].Group)

		for _, gv := range pvs {
			if a, ok := b.(builder.APIGroupAuthorizer); ok {
				auth := a.GetAuthorizer()
				if auth != nil {
					s.authorizer.Register(gv, auth)
				} else {
					panic("authorizer can not be nil for api group=" + gv.String())
				}
			}
		}
	}

	// Add schemas from app installers to the scheme before creating options
	additionalGroupVersions, err := appinstaller.AddToScheme(s.appInstallers, s.scheme)
	if err != nil {
		return err
	}
	groupVersions = append(groupVersions, additionalGroupVersions...)

	// reorder so the preferred version, if set in the config.ini, is first in the slice.
	// this will impact what version is stored in unified storage.
	groupVersions, err = ReorderGroupVersionsForLegacyCodec(s.log, s.cfg, s.scheme, groupVersions)
	if err != nil {
		return fmt.Errorf("preferred_api_version: %w", err)
	}

	o := grafanaapiserveroptions.NewOptions(s.codecs.LegacyCodec(groupVersions...))

	// Register authorizers from app installers
	appinstaller.RegisterAuthorizers(ctx, s.appInstallers, s.authorizer)

	err = applyGrafanaConfig(s.cfg, o)
	if err != nil {
		return err
	}

	if errs := o.Validate(); len(errs) != 0 {
		return errs[0]
	}

	if errs := o.APIEnablementOptions.Validate(s.scheme); len(errs) != 0 {
		return errs[0]
	}

	serverConfig := genericapiserver.NewRecommendedConfig(s.codecs)
	if err := o.ApplyTo(serverConfig); err != nil {
		return err
	}
	if serverConfig.SecureServing == nil && serverConfig.ShutdownWatchTerminationGracePeriod == 0 {
		// In-process watches have no HTTP connection for net/http to cancel.
		serverConfig.ShutdownWatchTerminationGracePeriod = serverConfig.RequestTimeout
	}
	serverConfig.EffectiveVersion = builder.GetEffectiveVersion(
		s.cfg.BuildStamp,
		s.cfg.BuildVersion,
		s.cfg.BuildCommit,
		s.cfg.BuildBranch,
	)

	// Read here rather than next to the routes: whether the search that spans
	// resource types is on decides what the api resource config below enables.
	apiserverSection := s.cfg.SectionWithEnvOverrides(searchapi.ConfigSection)
	hybridAPIEnabled := apiserverSection.Key(searchapi.ConfigKeyHybrid).MustBool(true)
	globalSearchAPIEnabled := apiserverSection.Key(searchapi.ConfigKeyGlobalSearch).MustBool(false)
	globalHybridAPIEnabled := hybridAPIEnabled && apiserverSection.Key(searchapi.ConfigKeyGlobalHybrid).MustBool(false)
	globalSearchGV := schema.GroupVersion{Group: searchv0.GROUP, Version: searchv0.VERSION}

	apiResourceConfig := appinstaller.NewAPIResourceConfig(s.appInstallers)
	// add the builder group versions to the api resource config
	apiResourceConfig.EnableVersions(groupVersions...)
	if globalSearchAPIEnabled || globalHybridAPIEnabled {
		// No builder serves this group version, so nothing else enables it, and a
		// group version that is not enabled has its custom routes skipped.
		apiResourceConfig.EnableVersions(globalSearchGV)
	}

	if err := o.APIEnablementOptions.ApplyTo(&serverConfig.Config, apiResourceConfig, s.scheme); err != nil {
		return err
	}

	// Snapshot natural priority before applyPreferredAPIVersions reorders the scheme, so the cap ranks against natural order and preferred can't weaken it.
	naturalOrder := NaturalOrderSnapshot(s.scheme, groupVersions)

	if err := applyPreferredAPIVersions(s.log, s.cfg, s.scheme, apiResourceConfig); err != nil {
		return err
	}
	// groupPriority reads the live scheme (discovery follows preferred); the cap ranks against the natural snapshot instead.
	s.groupPriority = s.scheme.PrioritizedVersionsForGroup

	serverConfig.Authorization.Authorizer = authorizer.WithWatchRestriction(s.authorizer)
	serverConfig.Authentication.Authenticator = authenticator.NewAuthenticator(serverConfig.Authentication.Authenticator)
	serverConfig.TracerProvider = s.tracing.GetTracerProvider()

	// setup loopback transport for the aggregator server
	transport := &grafanaapiserveroptions.RoundTripperFunc{Ready: make(chan struct{})}
	serverConfig.LoopbackClientConfig.Transport = transport
	serverConfig.LoopbackClientConfig.TLSClientConfig = clientrest.TLSClientConfig{}
	serverConfig.MaxRequestBodyBytes = MaxRequestBodyBytes

	var optsregister apistore.StorageOptionsRegister

	if o.StorageOptions.StorageType == grafanaapiserveroptions.StorageTypeEtcd {
		if err := o.RecommendedOptions.Etcd.Validate(); len(err) > 0 {
			return err[0]
		}
		if err := o.RecommendedOptions.Etcd.ApplyTo(&serverConfig.Config); err != nil {
			return err
		}
	} else {
		if s.cfg.EnableVersionPolicy {
			versionPolicyIni, err := buildVersionPolicyIniLayer(s.cfg)
			if err != nil {
				return err
			}
			s.vpRegistry = versionpolicy.NewVersionPolicyRegistry(
				versionpolicy.NewResolver(naturalOrder),
				versionPolicyIni,
			)
			if err := s.vpRegistry.Validate(apiResourceConfig); err != nil {
				return err
			}
		}

		getter := apistore.NewRESTOptionsGetterForClient(s.unified, s.secrets, o.RecommendedOptions.Etcd.StorageConfig, s.restConfigProvider, s.vpRegistry)

		optsregister = getter.RegisterOptions
		serverConfig.RESTOptionsGetter = getter
	}

	defGetters := []common.GetOpenAPIDefinitions{
		appinstaller.BuildOpenAPIDefGetter(s.appInstallers),
	}

	// Auditing Options
	serverConfig.AuditBackend = s.auditBackend
	serverConfig.AuditPolicyRuleEvaluator = s.auditPolicyRuleProvider.PolicyRuleProvider(builder.EvaluatorPolicyRuleFromBuilders(s.builders))

	// Built once and used twice: the routes have to reach both the OpenAPI spec
	// and the served WebServices, or the endpoint works but is undiscoverable.
	searchAndStorageRoutes := searchroutes.Build(
		true, true, s.tracing, s.unified, builders, s.appInstallers,
		searchroutes.Options{HybridEnabled: hybridAPIEnabled},
	)
	if globalSearchAPIEnabled {
		searchAndStorageRoutes = append(searchAndStorageRoutes,
			searchroutes.BuildGlobalSearch(s.tracing, s.unified)...)
	}
	if globalHybridAPIEnabled {
		searchAndStorageRoutes = append(searchAndStorageRoutes,
			searchroutes.BuildGlobalHybridSearch(s.tracing, s.unified, builders, s.appInstallers, s.authorizer, s.cfg.HybridSearchDefaultResources...)...)
	}
	if globalSearchAPIEnabled || globalHybridAPIEnabled {
		// Global search has no resource of its own to hold a permission on. The
		// hybrid handler checks locally registered API policies; storage checks
		// manifest opt-in. Lexical search relies on get and list permissions being
		// equivalent for every covered type. Both authorize every result in
		// storage against its own group, resource and folder.
		s.authorizer.Register(globalSearchGV, authorizer.NewAllowAuthorizer())
	}

	keysAPIEnabled := apiserverSection.Key(keysapi.ConfigKey).MustBool(false)
	searchAndStorageRoutes = append(searchAndStorageRoutes,
		keysroutes.Build(keysAPIEnabled, s.tracing, s.unified, builders, s.appInstallers)...)

	// Add OpenAPI specs for each group+version (existing builders)
	err = builder.SetupConfig(
		s.scheme,
		serverConfig,
		builders,
		s.cfg.BuildVersion,
		s.buildHandlerChainFuncFromBuilders,
		groupVersions,
		defGetters,
		s.metrics,
		apiResourceConfig,
		searchAndStorageRoutes...,
	)
	if err != nil {
		return err
	}

	// OpenAPI v2 is unsupported; keep v3 enabled for clients and structural schemas.
	serverConfig.OpenAPIConfig = nil

	serverConfig.AdmissionControl, err = appinstaller.RegisterAdmission(
		serverConfig.AdmissionControl,
		s.appInstallers,
	)
	if err != nil {
		return err
	}

	notFoundHandler := notfoundhandler.New(s.codecs, genericapifilters.NoMuxAndDiscoveryIncompleteKey)

	if err := appinstaller.RegisterPostStartHooks(s.appInstallers, serverConfig); err != nil {
		return fmt.Errorf("failed to register post start hooks for app installers: %w", err)
	}

	// The base of the delegation chain is the notFound handler. When embedded
	// apiextensions is enabled (enterprise only), the apiextensions server is
	// chained in front of it so unknown CRD-backed groups fall through to it,
	// mirroring kube-apiserver: core groups -> apiextensions -> notFound.
	coreDelegate := genericapiserver.NewEmptyDelegateWithCustomHandler(notFoundHandler)
	var apiExtAutoRegistration aggregatorrunner.AutoRegistrationControllerProvider
	if s.apiExtensionsRunner.IsEnabled() {
		delegate, autoReg, err := s.apiExtensionsRunner.BuildDelegate(ctx, ApiExtensionsDelegateConfig{
			ServerConfig:          serverConfig,
			Scheme:                s.scheme,
			RESTOptionsGetter:     serverConfig.RESTOptionsGetter,
			StorageClient:         s.unified,
			HybridAPIEnabled:      hybridAPIEnabled,
			AccessClient:          s.accessClient,
			AuthorizerRegistry:    s.authorizer,
			BuildHandlerChainFunc: s.buildHandlerChainFuncFromBuilders(s.builders, builder.ServerRegisterer(s.metrics, builder.ServerAPIExtensions)),
			SecureValues:          s.secrets,
			ConfigProvider:        s.restConfigProvider,
			Metrics:               s.metrics,
			Delegate:              coreDelegate,
		})
		if err != nil {
			return fmt.Errorf("failed to build apiextensions delegate: %w", err)
		}
		coreDelegate = delegate
		apiExtAutoRegistration = autoReg
	}

	// Create the server
	server, err := serverConfig.Complete().New("grafana-apiserver", coreDelegate)
	if err != nil {
		return err
	}

	// Capture the discovery seam so preferred can re-prioritize without a scheme mutation; group priorities mirror startup.
	s.groupDiscoveryPriority = builder.BuilderGroupPriorities(builders)
	s.discoveryManager = server.AggregatedDiscoveryGroupManager
	if globalSearchAPIEnabled || globalHybridAPIEnabled {
		// Global search has routes but no resources.
		appsdkapiserver.AdvertiseRouteOnlyVersion(server.AggregatedDiscoveryGroupManager, globalSearchGV)
	}

	// Install the API group+version for existing builders
	err = builder.InstallAPIs(s.scheme,
		s.codecs,
		server,
		serverConfig.RESTOptionsGetter,
		builders,
		o.StorageOptions,
		s.metrics,
		s.dualWriter,
		optsregister,
		s.features,
		s.builderMetrics,
		apiResourceConfig,
	)
	if err != nil {
		return err
	}

	if err := appinstaller.InstallAPIs(
		ctx,
		s.appInstallers,
		server,
		serverConfig.RESTOptionsGetter,
		o.StorageOptions,
		s.dualWriter,
		s.builderMetrics,
		serverConfig.MergedResourceConfig,
	); err != nil {
		return err
	}

	// Augment existing WebServices with custom routes from builders
	// This directly adds routes to existing WebServices using the OpenAPI specs from builders
	if server.Handler != nil && server.Handler.GoRestfulContainer != nil {
		if err := builder.AugmentWebServicesWithCustomRoutes(
			server.Handler.GoRestfulContainer,
			builders,
			s.metrics,
			serverConfig.MergedResourceConfig,
			searchAndStorageRoutes...,
		); err != nil {
			return fmt.Errorf("failed to augment web services with custom routes: %w", err)
		}
	}

	// stash the options for later use
	s.options = o

	var runningServer *genericapiserver.GenericAPIServer
	isKubernetesAggregatorEnabled := s.cfg.EnableKubernetesAggregator
	if isKubernetesAggregatorEnabled && s.requestRouter != nil && s.requestRouter.MiddlewareEnabled() {
		s.log.Info("kubernetes aggregator is not started: the router middleware serves the remote services")
		isKubernetesAggregatorEnabled = false
	}

	if isKubernetesAggregatorEnabled {
		aggregatorServer, err := s.aggregatorRunner.Configure(
			s.options, serverConfig, &aggregatorrunner.ExtraConfig{
				// When embedded apiextensions is enabled, CRD-backed groups are
				// auto-registered into the aggregator's aggregated discovery.
				AutoRegistrationControllerProvider: apiExtAutoRegistration,
			}, server, s.scheme, builders,
		)
		if err != nil {
			return err
		}
		// we are running with the kubernetes aggregator enabled but with enterprise unlinked, handle this gracefully
		if aggregatorServer != nil {
			runningServer, err = s.aggregatorRunner.Run(ctx, transport, s.stoppedCh)
			if err != nil {
				s.log.Error("aggregator runner failed to run", "err", err)
				return err
			}
		} else {
			// even though the aggregator is enabled, enterprise isn't linked
			isKubernetesAggregatorEnabled = false
		}
	}

	if !isKubernetesAggregatorEnabled {
		// Without the aggregator there is no APIService registry, but the CRD
		// registration controller must still run: it dynamically registers the
		// per-CRD-group authorizers on the GrafanaAuthorizer. Skipping it would
		// leave CRD-backed groups to the org-role fallback authorizer, denying
		// RBAC-granted access (e.g. service accounts with manifest role
		// permissions). APIService syncing is satisfied by a no-op sink.
		if apiExtAutoRegistration != nil {
			crdRegistration := apiExtAutoRegistration(noopAPIServiceRegistration{})
			if err := server.AddPostStartHook("grafana-apiextensions-authorizer-registration",
				func(hookCtx genericapiserver.PostStartHookContext) error {
					go crdRegistration.Run(5, hookCtx.Done())
					return nil
				},
			); err != nil {
				return err
			}
		}

		runningServer, err = s.startCoreServer(ctx, transport, server)
		if err != nil {
			return err
		}
	}

	// only write kubeconfig in dev mode
	if o.ExtraOptions.DevMode {
		if err := ensureKubeConfig(runningServer.LoopbackClientConfig, o.StorageOptions.DataPath); err != nil {
			return err
		}
	}

	// used by the proxy wrapper registered in ProvideService
	s.handler = runningServer.Handler
	if s.requestRouter != nil {
		s.requestRouter.SetUpstream(s.handler)
	}
	// used by local clients to make requests to the server. Kubernetes' own
	// loopback clients keep the server's config; Grafana's go through the
	// router, as requests over HTTP do.
	s.restConfig = clientrest.CopyConfig(runningServer.LoopbackClientConfig)
	s.restConfig.Transport = &grafanaapiserveroptions.RoundTripperFunc{
		// nolint:bodyclose
		Fn: grafanaresponsewriter.WrapHandler(http.HandlerFunc(s.serveRouted)),
	}

	for _, installer := range s.appInstallers {
		err := installer.InitializeApp(*s.restConfig)
		if err != nil && !errors.Is(err, appsdkapiserver.ErrAppAlreadyInitialized) {
			return err
		}
	}

	return nil
}

func (s *service) startCoreServer(
	ctx context.Context,
	transport *grafanaapiserveroptions.RoundTripperFunc,
	server *genericapiserver.GenericAPIServer,
) (*genericapiserver.GenericAPIServer, error) {
	// setup the loopback transport and signal that it's ready.
	// ignore the lint error because the response is passed directly to the client,
	// so the client will be responsible for closing the response body.
	// nolint:bodyclose
	transport.Fn = grafanaresponsewriter.WrapHandler(server.Handler)
	close(transport.Ready)

	if server.SecureServingInfo == nil {
		// The upstream lifecycle requires listener shutdown signals even when
		// Grafana owns the HTTP transport. No socket or connections are needed.
		server.SecureServingInfo = &genericapiserver.SecureServingInfo{
			Listener: &inProcessListener{closed: make(chan struct{})},
		}
	}
	prepared := server.PrepareRun()
	go func() {
		s.stoppedCh <- prepared.RunWithContext(ctx)
	}()

	return server, nil
}

type inProcessListener struct {
	closed chan struct{}
	once   sync.Once
}

func (l *inProcessListener) Accept() (net.Conn, error) {
	<-l.closed
	return nil, net.ErrClosed
}

func (l *inProcessListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *inProcessListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)}
}

func (s *service) GetDirectRestConfig(c *contextmodel.ReqContext) *clientrest.Config {
	return &clientrest.Config{
		Transport: &grafanaapiserveroptions.RoundTripperFunc{
			Fn: func(req *http.Request) (*http.Response, error) {
				if err := s.AwaitRunning(req.Context()); err != nil {
					return nil, err
				}
				ctx := req.Context()
				// Preserve a Requester already on ctx (e.g. service identity
				// injected by an internal lookup); fall back to c.SignedInUser.
				if _, err := identity.GetRequester(ctx); err != nil {
					ctx = identity.WithRequester(ctx, c.SignedInUser)
				}
				// nolint:bodyclose
				wrapped := grafanaresponsewriter.WrapHandler(http.HandlerFunc(s.serveRouted))
				return wrapped(req.WithContext(ctx))
			},
		},
	}
}

func (s *service) DirectlyServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := s.AwaitRunning(r.Context()); err != nil {
		return
	}
	s.serveRouted(w, r)
}

// serveRouted serves an in-process request as a request over HTTP is served:
// through the router, so a group the router serves is the router's here too.
// A request without a Grafana requester, such as one from Kubernetes' own
// loopback clients, which authenticate with the loopback token instead, goes
// straight to the server: the router would refuse it.
func (s *service) serveRouted(w http.ResponseWriter, r *http.Request) {
	if s.requestRouter != nil {
		if requester, err := identity.GetRequester(r.Context()); err == nil && requester != nil {
			s.requestRouter.HandleFunc(w, r, s.handler)
			return
		}
	}
	s.handler.ServeHTTP(w, r)
}

func (s *service) IsReady() bool {
	return s.handler != nil
}

func (s *service) running(ctx context.Context) error {
	// Apply the global preferred order to aggregated discovery now the manager exists (startup one-shot).
	s.reprioritizeDiscovery()
	select {
	case err := <-s.stoppedCh:
		if err != nil {
			return err
		}
	case <-ctx.Done():
		return <-s.stoppedCh
	}
	return nil
}

// reprioritizeDiscovery reports each group's global preferred version first in aggregated discovery; advisory only (no scheme/storage/cap effect), reverting to natural order when preferred is unset.
func (s *service) reprioritizeDiscovery() {
	if s.discoveryManager == nil || s.vpRegistry == nil {
		return
	}
	for group, groupPriority := range s.groupDiscoveryPriority {
		pvs := s.groupPriority(group)
		if len(pvs) == 0 {
			continue
		}
		ordered := pvs
		if preferred := s.vpRegistry.Preferred(group); preferred != "" {
			ordered = preferredFirst(pvs, schema.GroupVersion{Group: group, Version: preferred})
		}
		builder.SetGroupVersionPriorities(s.discoveryManager, groupPriority, ordered)
	}
}

func ensureKubeConfig(restConfig *clientrest.Config, dir string) error {
	return clientcmd.WriteToFile(
		utils.FormatKubeConfig(restConfig),
		path.Join(dir, "grafana.kubeconfig"),
	)
}

func useNamespaceFromPath(path string, user *user.SignedInUser) {
	if strings.HasPrefix(path, "/apis/") && len(path) > 6 {
		parts := strings.Split(path[6:], "/")
		if len(parts) >= 4 && parts[2] == "namespaces" {
			ns, err := types.ParseNamespace(parts[3])
			if err == nil {
				user.Namespace = ns.Value
				user.OrgID = ns.OrgID
			}
		}
	}
}
