package authz

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/fullstorydev/grpchan/inprocgrpc"
	authnlib "github.com/grafana/authlib/authn"
	authzlib "github.com/grafana/authlib/authz"
	authzv1 "github.com/grafana/authlib/authz/proto/v1"
	"github.com/grafana/authlib/cache"
	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/dskit/middleware"
	grpcMiddleware "github.com/grpc-ecosystem/go-grpc-middleware/v2"
	grpcAuth "github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/auth"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"
	"k8s.io/client-go/rest"

	"github.com/grafana/grafana/pkg/clientauth"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/registry/apis/iam/legacy"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/permreg"
	"github.com/grafana/grafana/pkg/services/apiserver"
	apirequest "github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
	authzextv1 "github.com/grafana/grafana/pkg/services/authz/proto/v1"
	"github.com/grafana/grafana/pkg/services/authz/rbac"
	"github.com/grafana/grafana/pkg/services/authz/rbac/legacypermissions"
	"github.com/grafana/grafana/pkg/services/authz/rbac/store"
	"github.com/grafana/grafana/pkg/services/authz/zanzana"
	zClient "github.com/grafana/grafana/pkg/services/authz/zanzana/client"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/grpcserver"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

// AuthzServiceAudience is the audience for the authz service.
const AuthzServiceAudience = "authzService"

// AuthZClients exposes the authorization capabilities that may use different concrete clients.
type AuthZClients struct {
	accessClient          authlib.AccessClient
	legacyAccessClient    LegacyUserPermissionsClient
	userPermissionsClient authlib.UserPermissionsClient
}

func newAuthZClients(
	accessClient authlib.AccessClient,
	legacyAccessClient LegacyUserPermissionsClient,
	userPermissionsClient authlib.UserPermissionsClient,
) *AuthZClients {
	return &AuthZClients{
		accessClient:          accessClient,
		legacyAccessClient:    legacyAccessClient,
		userPermissionsClient: userPermissionsClient,
	}
}

// ProvideAuthZAccessClient returns the client used for authorization checks.
func ProvideAuthZAccessClient(clients *AuthZClients) authlib.AccessClient {
	return clients.accessClient
}

func ProvideAuthZLegacyAccessClient(clients *AuthZClients) LegacyUserPermissionsClient {
	return clients.legacyAccessClient
}

// ProvideAuthZUserPermissionsClient returns the RBAC client that implements GetUserPermissions.
func ProvideAuthZUserPermissionsClient(clients *AuthZClients) authlib.UserPermissionsClient {
	return clients.userPermissionsClient
}

// ProvideAuthZClients provides AuthZ clients and creates the AuthZ service.
func ProvideAuthZClients(
	cfg *setting.Cfg,
	features featuremgmt.FeatureToggles,
	grpcServer grpcserver.Provider,
	tracer tracing.Tracer,
	reg prometheus.Registerer,
	db db.DB,
	acService accesscontrol.Service,
	actionResolver accesscontrol.ActionResolver,
	zanzanaClient zanzana.Client,
	restConfig apiserver.RestConfigProvider,
	eventualResourceClient *resource.EventualClient,
	legacyLoader *legacypermissions.Loader,
	scopeResolvers *accesscontrol.ScopeResolverRegistry,
	accessControl accesscontrol.AccessControl,
	permissionRegistry permreg.PermissionRegistry,
) (*AuthZClients, error) {
	//nolint:staticcheck // not yet migrated to OpenFeature
	zanzanaEnabled := features.IsEnabledGlobally(featuremgmt.FlagZanzana)
	//nolint:staticcheck // not yet migrated to OpenFeature
	zanzanaNoLegacy := zanzanaEnabled && features.IsEnabledGlobally(featuremgmt.FlagZanzanaNoLegacyClient)

	authCfg, err := readAuthzClientSettings(cfg)
	if err != nil {
		return nil, err
	}

	//nolint:staticcheck // not yet migrated to OpenFeature
	if !features.IsEnabledGlobally(featuremgmt.FlagAuthZGRPCServer) && authCfg.mode == clientModeCloud {
		return nil, errors.New("authZGRPCServer feature toggle is required for cloud and grpc mode")
	}

	switch authCfg.mode {
	case clientModeCloud:
		rbacClient, err := newRemoteRBACClient(authCfg, tracer, reg)
		if err != nil {
			return nil, err
		}
		var legacyAccessClient legacyclient.LegacyUserPermissionsClient = rbacClient.LegacyUserPermissionsClient
		if binder, ok := acService.(legacypermissions.EmbeddedLegacyCheckClientBinder); ok {
			legacyAccessClient, err = binder.BindEmbeddedLegacyCheck(func(ctx context.Context, req *authzextv1.LegacyCheckRequest) (*authzextv1.LegacyCheckResponse, error) {
				//nolint:staticcheck // Forward the legacy RPC over the configured RBAC connection.
				return rbacClient.rawLegacyClient.LegacyCheck(ctx, req)
			})
			if err != nil {
				return nil, err
			}
		}
		configureUserPermissionsClient(acService, rbacClient, cfg.IDUseExternalGroupsForGroupsClaim)
		remoteLegacy, err := remoteLegacyUserPermissionsClient(cfg, tracer, reg, rbacClient.legacyUserPermissions)
		if err != nil {
			return nil, err
		}
		if err := configureRemoteLegacyUserPermissionsClient(acService, remoteLegacy); err != nil {
			return nil, err
		}
		var accessClient authlib.AccessClient = rbacClient
		if zanzanaNoLegacy {
			accessClient = zanzanaClient
		} else if zanzanaEnabled {
			accessClient, err = newZanzanaAwareClient(cfg, rbacClient, zanzanaClient, reg)
			if err != nil {
				return nil, err
			}
		}
		return newAuthZClients(accessClient, legacyAccessClient, rbacClient), nil
	default:
		serverCfg := readEmbeddedRBACServerSettings(cfg)
		if legacyLoader == nil {
			return nil, errors.New("embedded user permission loader is not configured")
		}
		sql := legacysql.NewDatabaseProvider(db)
		rbacSettings := rbac.Settings{
			CacheTTL: authCfg.cacheTTL,
		}
		if cfg != nil {
			rbacSettings.AnonOrgRole = cfg.Anonymous.OrgRole
		}

		// When running in-proc we get an injection cycle between authz client,
		// resource client and apiserver, so the folder store resolves the rest
		// config (and, when search is enabled, the resource client) lazily.
		folderStore := store.NewAPIFolderStore(tracer, reg, restConfig.GetRestConfig)
		//nolint:staticcheck // not yet migrated to OpenFeature
		if features.IsEnabledGlobally(featuremgmt.FlagAuthzListFoldersViaSearch) {
			folderStore = folderStore.WithSearcher(eventualResourceClient)
		}

		// Register the server
		server, err := rbac.NewService(
			sql,
			folderStore,
			legacy.NewLegacySQLStores(sql),
			store.NewUnionPermissionStore(
				store.NewStaticPermissionStore(acService),
				store.NewSQLPermissionStore(sql, tracer, serverCfg.ForcePermissionRoleActionIndex),
			),
			legacyLoader,
			nil,
			actionResolver,
			log.New("authz-grpc-server"),
			tracer,
			reg,
			cache.NewLocalCache(cache.Config{Expiry: 5 * time.Minute, CleanupInterval: 10 * time.Minute}),
			rbacSettings,
		).WithLegacyScopeResolvers(
			scopeResolvers,
			apirequest.GetNamespaceMapper(cfg),
		)
		if err != nil {
			return nil, err
		}
		server = server.WithLegacyTokenPermissions(
			rbac.NewTokenPermissionExpander(
				acService,
				permissionRegistry,
				rbac.NewMapperRegistry(),
				log.New("authz-grpc-server"),
			),
		)

		channel := &inprocgrpc.Channel{}

		authenticate := func(ctx context.Context) (context.Context, error) {
			ctx = authlib.WithAuthInfo(ctx, authnlib.NewAccessTokenAuthInfo(authnlib.Claims[authnlib.AccessTokenClaims]{
				Rest: authnlib.AccessTokenClaims{
					Namespace:   "*",
					Permissions: []string{userPermissionsDelegatedGrant},
				},
			}))
			return ctx, nil
		}
		authInterceptor := grpcAuth.UnaryServerInterceptor(authenticate)
		streamAuthInterceptor := grpcAuth.StreamServerInterceptor(authenticate)
		channel.WithServerStreamInterceptor(inProcessStreamInterceptor(streamAuthInterceptor))

		// Chain trace propagation with the auth interceptor.
		// inprocgrpc.Channel wraps the server context with noValuesContext which
		// strips all context values — including OpenTelemetry spans — to prevent
		// leaking client state to the server. We recover the span context from
		// the original client context so that server-side spans are properly
		// linked to the calling trace.
		channel.WithServerUnaryInterceptor(func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			return authInterceptor(inProcessContextWithClientSpan(ctx), req, info, handler)
		})
		authzv1.RegisterAuthzServiceServer(channel, server)
		embeddedCheckBinder, hasEmbeddedCheckBinder := acService.(legacypermissions.EmbeddedLegacyCheckClientBinder)
		if !hasEmbeddedCheckBinder {
			if err := rbac.RegisterEmbeddedLegacyCheckServer(channel, server); err != nil {
				return nil, err
			}
		}
		rbacClient := authzlib.NewClient(
			channel,
			authzlib.WithCacheClientOption(&NoopCache{}),
			authzlib.WithTracerClientOption(tracer),
		)
		var legacyAccessClient legacyclient.LegacyUserPermissionsClient
		if hasEmbeddedCheckBinder {
			check := rbac.NewEmbeddedLegacyCheckHandler(server)
			legacyAccessClient, err = embeddedCheckBinder.BindEmbeddedLegacyCheck(func(ctx context.Context, req *authzextv1.LegacyCheckRequest) (*authzextv1.LegacyCheckResponse, error) {
				ctx, err := authenticate(inProcessContextWithClientSpan(ctx))
				if err != nil {
					return nil, err
				}
				return check(ctx, req)
			})
			if err != nil {
				return nil, err
			}
		} else {
			legacyAccessClient = legacyclient.NewLegacyClient(channel, legacyclient.WithLegacyTracerClientOption(tracer))
		}
		if configurable, ok := accessControl.(legacyclient.LegacyCheckClientSetter); ok {
			if err := configurable.SetLegacyCheckClient(
				legacyAccessClient,
				apirequest.GetNamespaceMapper(cfg),
				reg,
			); err != nil {
				return nil, err
			}
		}

		configureUserPermissionsClient(acService, rbacClient, cfg.IDUseExternalGroupsForGroupsClaim)
		// Only enumeration can go remote here. Check, List, and LegacyCheck stay in process.
		remoteLegacy, err := remoteLegacyUserPermissionsClient(cfg, tracer, reg, nil)
		if err != nil {
			return nil, err
		}
		if remoteLegacy != nil {
			if err := configureRemoteLegacyUserPermissionsClient(acService, remoteLegacy); err != nil {
				return nil, err
			}
		}
		var accessClient authlib.AccessClient = rbacClient
		if zanzanaNoLegacy {
			accessClient = zanzanaClient
		} else if zanzanaEnabled {
			accessClient, err = newZanzanaAwareClient(cfg, rbacClient, zanzanaClient, reg)
			if err != nil {
				return nil, err
			}
		}
		return newAuthZClients(accessClient, legacyAccessClient, rbacClient), nil
	}
}

func inProcessStreamInterceptor(next grpc.StreamServerInterceptor) grpc.StreamServerInterceptor {
	return func(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		wrapped := grpcMiddleware.WrapServerStream(stream)
		wrapped.WrappedContext = inProcessContextWithClientSpan(stream.Context())
		return next(srv, wrapped, info, handler)
	}
}

func inProcessContextWithClientSpan(ctx context.Context) context.Context {
	if clientCtx := inprocgrpc.ClientContext(ctx); clientCtx != nil {
		if spanContext := trace.SpanContextFromContext(clientCtx); spanContext.IsValid() {
			return trace.ContextWithRemoteSpanContext(ctx, spanContext)
		}
	}
	return ctx
}

// ProvideStandaloneAuthZClient provides a standalone AuthZ client, without registering the AuthZ service.
// You need to provide a remote address in the configuration
func ProvideStandaloneAuthZClient(
	cfg *setting.Cfg, features featuremgmt.FeatureToggles, tracer trace.Tracer, reg prometheus.Registerer,
) (authlib.AccessClient, error) {
	clients, err := ProvideStandaloneAuthZClients(cfg, features, tracer, reg)
	if err != nil {
		return nil, err
	}
	return clients.accessClient, nil
}

// ProvideStandaloneAuthZClients shares the remote connection across modern and
// legacy permission checks without constructing the local SQL services.
func ProvideStandaloneAuthZClients(
	cfg *setting.Cfg, features featuremgmt.FeatureToggles, tracer trace.Tracer, reg prometheus.Registerer,
) (*AuthZClients, error) {
	//nolint:staticcheck // not yet migrated to OpenFeature
	if !features.IsEnabledGlobally(featuremgmt.FlagAuthZGRPCServer) {
		return &AuthZClients{}, nil
	}

	//nolint:staticcheck // not yet migrated to OpenFeature
	zanzanaEnabled := features.IsEnabledGlobally(featuremgmt.FlagZanzana)

	zanzanaClient, err := ProvideStandaloneZanzanaClient(cfg, features, reg)
	if err != nil {
		return nil, err
	}

	//nolint:staticcheck // not yet migrated to OpenFeature
	if zanzanaEnabled && features.IsEnabledGlobally(featuremgmt.FlagZanzanaNoLegacyClient) {
		return newAuthZClients(zanzanaClient, nil, nil), nil
	}

	authCfg, err := readAuthzClientSettings(cfg)
	if err != nil {
		return nil, err
	}

	remoteRBACClient, err := newRemoteRBACClient(authCfg, tracer, reg)
	if err != nil {
		return nil, err
	}

	if zanzanaEnabled {
		client, err := newShadowClient(cfg.ZanzanaClient.PrimaryEngine, remoteRBACClient, zanzanaClient, reg)
		if err != nil {
			return nil, err
		}
		return newAuthZClients(client, remoteRBACClient.LegacyUserPermissionsClient, remoteRBACClient.UserPermissionsClient), nil
	}

	return newAuthZClients(remoteRBACClient, remoteRBACClient.LegacyUserPermissionsClient, remoteRBACClient.UserPermissionsClient), nil
}

// newZanzanaAwareClient returns the appropriate access client when Zanzana is
// enabled. If a rollout map is configured it wraps rbacClient in a shadow
// comparison client and routes per-resource tenants deterministically via the
// rollout percentages; otherwise it delegates to newShadowClient.
func newZanzanaAwareClient(cfg *setting.Cfg, rbacClient, zanzanaClient authlib.AccessClient, reg prometheus.Registerer) (authlib.AccessClient, error) {
	if len(cfg.ZanzanaRollout.ResourcePercentages) > 0 {
		shadowClient, err := zClient.WithShadowRBACClient(zanzanaClient, rbacClient, reg)
		if err != nil {
			return nil, err
		}
		return newRolloutAccessClient(rbacClient, shadowClient, cfg.ZanzanaRollout.ResourcePercentages), nil
	}
	return newShadowClient(cfg.ZanzanaClient.PrimaryEngine, rbacClient, zanzanaClient, reg)
}

// newShadowClient returns either a ShadowClient (RBAC primary) or a
// ShadowRBACClient (Zanzana primary) depending on the configured primary engine.
func newShadowClient(engine setting.ZanzanaPrimaryEngine, rbacClient authlib.AccessClient, zanzanaClient authlib.AccessClient, reg prometheus.Registerer) (authlib.AccessClient, error) {
	if engine == setting.ZanzanaPrimaryEngineZanzana {
		return zClient.WithShadowRBACClient(zanzanaClient, rbacClient, reg)
	}
	return zClient.WithShadowClient(rbacClient, zanzanaClient, reg)
}

type remoteRBACClient struct {
	authlib.AccessClient
	LegacyUserPermissionsClient
	authlib.UserPermissionsClient
	legacyUserPermissions legacyclient.LegacyUserPermissionsClient
	rawLegacyClient       authzextv1.LegacyAuthzServiceClient
}

func newRemoteRBACClient(clientCfg *authzClientSettings, tracer trace.Tracer, reg prometheus.Registerer) (*remoteRBACClient, error) {
	conn, err := newRemoteAuthzConn(clientCfg, reg, "authz_server_client_request_duration_seconds")
	if err != nil {
		return nil, err
	}

	// Client side cache
	var authzCache cache.Cache = &NoopCache{}
	if clientCfg.cacheTTL != 0 {
		authzCache = cache.NewLocalCache(cache.Config{
			Expiry:          clientCfg.cacheTTL,
			CleanupInterval: 2 * time.Minute,
		})
	}

	legacyClient := legacyclient.NewLegacyClient(
		conn,
		legacyclient.WithLegacyTracerClientOption(tracer),
	)
	return &remoteRBACClient{
		LegacyUserPermissionsClient: legacyClient,
		legacyUserPermissions:       newRemoteLegacyUserPermissionsClient(legacyClient, clientCfg.grpcClientTimeout),
		rawLegacyClient:             authzextv1.NewLegacyAuthzServiceClient(conn),
		AccessClient: authzlib.NewClient(
			conn,
			authzlib.WithCacheClientOption(authzCache),
			authzlib.WithTracerClientOption(tracer),
		),
		// Keep permission snapshots out of the process-local cache. The standalone
		// AuthZ server owns their bounded-staleness caching strategy.
		UserPermissionsClient: authzlib.NewClient(
			conn,
			authzlib.WithCacheClientOption(&NoopCache{}),
			authzlib.WithTracerClientOption(tracer),
		),
	}, nil
}

// newRemoteAuthzConn connects to the remote AuthZ service with token exchange,
// TLS, client metrics, and the optional keepalive and unary timeout settings.
// metricName must be unique per connection in one process.
func newRemoteAuthzConn(clientCfg *authzClientSettings, reg prometheus.Registerer, metricName string) (*grpc.ClientConn, error) {
	tokenClient, err := authnlib.NewTokenExchangeClient(authnlib.TokenExchangeConfig{
		Token:            clientCfg.token,
		TokenExchangeURL: clientCfg.tokenExchangeURL,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to initialize token exchange client: %w", err)
	}

	transportCreds := insecure.NewCredentials()
	if clientCfg.certFile != "" {
		transportCreds, err = credentials.NewClientTLSFromFile(clientCfg.certFile, "")
		if err != nil {
			return nil, fmt.Errorf("failed to load TLS credentials: %w", err)
		}
	}

	authzRequestDuration := promauto.With(reg).NewHistogramVec(prometheus.HistogramOpts{
		Name:                            metricName,
		Help:                            "Time spent executing requests to authz server.",
		NativeHistogramBucketFactor:     1.1,
		NativeHistogramMaxBucketNumber:  160,
		NativeHistogramMinResetDuration: time.Hour,
	}, []string{"operation", "status_code"})

	unaryInterceptors, streamInterceptors := instrument(authzRequestDuration, middleware.ReportGRPCStatusOption)
	if clientCfg.grpcClientTimeout > 0 {
		unaryInterceptors = append([]grpc.UnaryClientInterceptor{timeoutUnaryClientInterceptor(clientCfg.grpcClientTimeout)}, unaryInterceptors...)
	}

	opts := []grpc.DialOption{
		grpc.WithTransportCredentials(transportCreds),
		grpc.WithPerRPCCredentials(
			NewGRPCTokenAuth(AuthzServiceAudience, clientCfg.tokenNamespace, tokenClient),
		),
		grpc.WithChainUnaryInterceptor(unaryInterceptors...),
		grpc.WithChainStreamInterceptor(streamInterceptors...),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
	}

	// // if we serve the client as a load balancer
	if clientCfg.loadBalancingEnabled {
		// Use round_robin to balances requests more evenly over the available Grafana replicas.
		opts = append(opts, grpc.WithDefaultServiceConfig(`{"loadBalancingPolicy": "round_robin"}`))

		// Disable looking up service config from TXT DNS records.
		// This reduces the number of requests made to the DNS servers.
		opts = append(opts, grpc.WithDisableServiceConfig())
	}

	// Keepalive pings detect silently dead connections (e.g. an unreachable server node),
	// which would otherwise block calls until their deadline. The server must allow it:
	// grpcserver only applies an enforcement policy when [grpc_server] keepalive_min_time
	// is set, otherwise gRPC's default MinTime (5m, no pings without active streams) applies,
	// and pinging more often results in GOAWAY(too_many_pings).
	if clientCfg.grpcClientKeepaliveTime > 0 {
		opts = append(opts, grpc.WithKeepaliveParams(keepalive.ClientParameters{
			Time:    clientCfg.grpcClientKeepaliveTime,
			Timeout: clientCfg.grpcClientKeepaliveTimeout,
		}))
	}

	conn, err := grpc.NewClient(clientCfg.remoteAddress, opts...)
	if err != nil {
		return nil, fmt.Errorf("failed to create authz client to remote server: %w", err)
	}
	return conn, nil
}

func timeoutUnaryClientInterceptor(timeout time.Duration) grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		if timeout <= 0 {
			return invoker(ctx, method, req, reply, cc, opts...)
		}
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= timeout {
			return invoker(ctx, method, req, reply, cc, opts...)
		}
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		return invoker(ctx, method, req, reply, cc, opts...)
	}
}

func RegisterRBACAuthZService(
	handler grpcserver.Provider,
	db legacysql.LegacyDatabaseProvider,
	tracer tracing.Tracer,
	reg prometheus.Registerer,
	cache cache.Cache,
	actionResolver accesscontrol.ActionResolver,
	userPermissionsResolver rbac.UserPermissionsResolver,
	exchangeClient authnlib.TokenExchanger,
	cfg RBACServerSettings,
	legacyEnumeration ...*legacypermissions.RemoteServer,
) {
	var folderStore store.FolderStore
	// FIXME: for now we default to using database read proxy for folders if the api url is not configured.
	// we should remove this and the sql implementation once we have verified that is works correctly
	if cfg.Folder.Host == "" {
		folderStore = store.NewSQLFolderStore(db, tracer)
	} else {
		folderStore = store.NewAPIFolderStore(tracer, reg, func(ctx context.Context) (*rest.Config, error) {
			return &rest.Config{
				Host: cfg.Folder.Host,
				WrapTransport: clientauth.NewStaticTokenExchangeTransportWrapper(
					exchangeClient,
					"folder.grafana.app",
					clientauth.WildcardNamespace,
				),
				TLSClientConfig: rest.TLSClientConfig{
					Insecure: cfg.Folder.Insecure,
					CAFile:   cfg.Folder.CAFile,
				},
				QPS:   50,
				Burst: 100,
			}, nil
		})
	}

	server := rbac.NewService(
		db,
		folderStore,
		legacy.NewLegacySQLStores(db),
		store.NewSQLPermissionStore(db, tracer, cfg.ForcePermissionRoleActionIndex),
		nil,
		userPermissionsResolver,
		actionResolver,
		log.New("authz-grpc-server"),
		tracer,
		reg,
		cache,
		rbac.Settings{
			CacheTTL:            cfg.CacheTTL,
			LocalFolderCacheTTL: cfg.LocalFolderCacheTTL,
		}, // anonymous org role can only be set in-proc
	)

	srv := handler.GetServer()
	authzv1.RegisterAuthzServiceServer(srv, server)
	if len(legacyEnumeration) > 0 && legacyEnumeration[0] != nil {
		authzextv1.RegisterLegacyAuthzServiceServer(srv, &remoteLegacyServer{Service: server, enumeration: legacyEnumeration[0]})
	} else {
		authzextv1.RegisterLegacyAuthzServiceServer(srv, server)
	}
}

type remoteLegacyServer struct {
	*rbac.Service
	enumeration *legacypermissions.RemoteServer
}

func (s *remoteLegacyServer) LegacyGetUserPermissions(req *authzextv1.LegacyGetUserPermissionsRequest, stream authzextv1.LegacyAuthzService_LegacyGetUserPermissionsServer) error {
	return s.enumeration.LegacyGetUserPermissions(req, stream)
}

type NoopCache struct{}

func (lc *NoopCache) Get(ctx context.Context, key string) ([]byte, error) {
	return nil, cache.ErrNotFound
}

func (lc *NoopCache) Set(ctx context.Context, key string, data []byte, exp time.Duration) error {
	return nil
}

func (lc *NoopCache) Delete(ctx context.Context, key string) error {
	return nil
}

// instrument is the same as grpcclient.Instrument but without the middleware.ClientUserHeaderInterceptor,
// otgrpc.OpenTracingClientInterceptor, otgrpc.OpenTracingStreamClientInterceptor
// and middleware.StreamClientUserHeaderInterceptor as we don't need them.
func instrument(requestDuration *prometheus.HistogramVec, instrumentationLabelOptions ...middleware.InstrumentationOption) ([]grpc.UnaryClientInterceptor, []grpc.StreamClientInterceptor) {
	return []grpc.UnaryClientInterceptor{
		middleware.UnaryClientInstrumentInterceptor(requestDuration, instrumentationLabelOptions...),
	}, []grpc.StreamClientInterceptor{
		middleware.StreamClientInstrumentInterceptor(requestDuration, instrumentationLabelOptions...),
	}
}
