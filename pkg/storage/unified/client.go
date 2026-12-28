package unified

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/fullstorydev/grpchan"
	"github.com/grafana/authlib/types"
	"github.com/grafana/dskit/flagext"
	"github.com/grafana/dskit/grpcclient"
	"github.com/grafana/dskit/middleware"
	"github.com/grafana/dskit/services"
	"github.com/grafana/grafana-app-sdk/app"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	_ "google.golang.org/grpc/health" // Register client-side health checking.
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	infraDB "github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/infra/tracing"
	secrets "github.com/grafana/grafana/pkg/registry/apis/secret/contracts"
	"github.com/grafana/grafana/pkg/services/apiserver/options"
	authnGrpcUtils "github.com/grafana/grafana/pkg/services/authn/grpcutils"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/storage/unified/federated"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	grpcUtils "github.com/grafana/grafana/pkg/storage/unified/resource/grpc"
	"github.com/grafana/grafana/pkg/storage/unified/resource/kv"
	"github.com/grafana/grafana/pkg/storage/unified/resourceclient"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search"
	"github.com/grafana/grafana/pkg/storage/unified/search/builders"
	"github.com/grafana/grafana/pkg/storage/unified/search/embed/embedder"
	"github.com/grafana/grafana/pkg/storage/unified/search/rerank"
	"github.com/grafana/grafana/pkg/storage/unified/search/vector"
	"github.com/grafana/grafana/pkg/storage/unified/sql"
	sqldb "github.com/grafana/grafana/pkg/storage/unified/sql/db"
	"github.com/grafana/grafana/pkg/util/scheduler"
)

type Options struct {
	Cfg            *setting.Cfg
	Features       featuremgmt.FeatureToggles
	DB             infraDB.DB
	Tracer         tracing.Tracer
	Reg            prometheus.Registerer
	Authzc         types.AccessClient
	Docs           resource.DocumentBuilderSupplier
	SecureValues   secrets.InlineSecureValueSupport
	VectorBackend  vector.VectorBackend
	Embedder       *embedder.Embedder
	Reranker       *rerank.Reranker
	DashboardStats builders.DashboardStats
	KV             kv.KV
	EDB            sqldb.DBProvider
	// Publisher announces committed writes on the NATS bus. It is wired into the
	// in-process storage backend so a monolith run (storage_type=unified) emits
	// the same resource-change notifications as the storage-server module. Nil-safe
	// and gated on Enabled(): a disabled bus simply publishes nothing.
	Publisher nats.Publisher
	// Subscriber backs the shadow NATS notifier when nats.notifier_shadow is on.
	// Like Publisher, it is wired in-process so a monolith can run the shadow;
	// gated on Enabled(), so a disabled bus starts nothing.
	Subscriber  nats.Subscriber
	WatchExpiry resource.WatchExpiry
	// ManifestDiscovery loads the manifests the router publishes under
	// /apis/discovery, which in-process storage reads for search.
	ManifestDiscovery resource.ManifestDiscovery
}

// natsEventSubscriber adapts nats.Subscriber to resource.EventSubscriber for the
// in-process shadow notifier (mirrors the adapter in pkg/server). Needed because
// nats.Subscriber.Subscribe takes a nats.MessageHandler and variadic options the
// resource interface does not expose.
type natsEventSubscriber struct {
	sub nats.Subscriber
}

func (a natsEventSubscriber) Enabled() bool { return a.sub.Enabled() }

// Started lets the notifier wait for the subscriber service, which the
// monolith starts after it builds the storage server.
func (a natsEventSubscriber) Started() <-chan struct{} { return a.sub.Started() }

func (a natsEventSubscriber) Subscribe(ctx context.Context, subject string, handler func(subject string, data []byte), onReconnect func()) (resource.Subscription, error) {
	return a.sub.Subscribe(ctx, subject, nats.MessageHandler(handler), nats.WithOnReconnect(onReconnect))
}

func NatsStorageBackendOptions(cfg *setting.Cfg, publisher nats.Publisher, subscriber nats.Subscriber, invalidator resource.Invalidator) []sql.StorageBackendOption {
	var opts []sql.StorageBackendOption
	if publisher != nil {
		opts = append(opts, sql.WithEventPublisher(publisher))
		if cfg.NATS.NotificationMetadata {
			opts = append(opts, sql.WithWatchNotificationMetadata())
		}
	}
	if subscriber == nil {
		return opts
	}
	switch {
	case cfg.NATS.Notifier:
		opts = append(opts, sql.WithNatsNotifier(natsEventSubscriber{sub: subscriber}, invalidator))
	case cfg.NATS.NotifierShadow:
		opts = append(opts, sql.WithNatsNotifierShadow(natsEventSubscriber{sub: subscriber}))
	}
	return opts
}

type clientMetrics struct {
	requestDuration *prometheus.HistogramVec
	requestRetries  *prometheus.CounterVec
}

// ProvideUnifiedStorageClient starts local storage services with the caller's context.
func ProvideUnifiedStorageClient(ctx context.Context, opts *Options,
	storageMetrics *resource.StorageMetrics,
	indexMetrics *resource.BleveIndexMetrics,
	vectorMetrics *resource.VectorMetrics,
	gcGate *resource.GCGate,
) (resource.ResourceClient, error) {
	apiserverCfg := opts.Cfg.SectionWithEnvOverrides("grafana-apiserver")
	if err := resource.ValidateBlobURL(apiserverCfg.Key("blob_url").String()); err != nil {
		return nil, err
	}
	client, err := newClient(ctx, options.StorageOptions{
		StorageType:             options.StorageType(apiserverCfg.Key("storage_type").MustString(string(options.StorageTypeUnified))),
		DataPath:                apiserverCfg.Key("storage_path").MustString(filepath.Join(opts.Cfg.DataPath, "grafana-apiserver")),
		Address:                 apiserverCfg.Key("address").MustString(""),
		SearchServerAddress:     apiserverCfg.Key("search_server_address").MustString(""),
		GrpcClientKeepaliveTime: apiserverCfg.Key("grpc_client_keepalive_time").MustDuration(options.DefaultGrpcClientKeepaliveTime),
	}, opts.Cfg, opts.Features, opts.Tracer, opts.Reg, opts.Authzc, opts.Docs, storageMetrics, indexMetrics, vectorMetrics, opts.SecureValues, opts.VectorBackend, opts.Embedder, opts.Reranker, opts.DashboardStats, opts.KV, opts.EDB, gcGate, opts.Publisher, opts.Subscriber, opts.WatchExpiry, opts.ManifestDiscovery)
	if err == nil {
		// Used to get the folder stats
		// Pass cfg directly so the federated client reads the current dual-writer mode
		// at query time, not at creation time. This is important because auto-migration
		// may set Mode5 after the client is created during startup.
		client = federated.NewFederatedClient(
			client, // The original
			legacysql.NewDatabaseProvider(opts.DB),
			opts.Cfg,
			federated.WithMetrics(opts.Reg),
		)
	}

	return client, err
}

type localResourceClient struct {
	resource.ResourceClient
	server  resource.ResourceServerStopper
	backend services.Service
	cancel  context.CancelFunc
}

func (c *localResourceClient) Stop(ctx context.Context) error {
	err := c.server.Stop(ctx)
	if c.cancel != nil {
		c.cancel()
	}
	if c.backend != nil {
		err = errors.Join(err, services.StopAndAwaitTerminated(ctx, c.backend))
	}
	return err
}

func (c *localResourceClient) finishStartup(ctx context.Context, stopStartup func() bool) (resource.ResourceClient, error) {
	if !stopStartup() || ctx.Err() != nil {
		return nil, errors.Join(ctx.Err(), c.Stop(context.WithoutCancel(ctx)))
	}
	return c, nil
}

func newClient(ctx context.Context, opts options.StorageOptions,
	cfg *setting.Cfg,
	features featuremgmt.FeatureToggles,
	tracer tracing.Tracer,
	reg prometheus.Registerer,
	authzc types.AccessClient,
	docs resource.DocumentBuilderSupplier,
	storageMetrics *resource.StorageMetrics,
	indexMetrics *resource.BleveIndexMetrics,
	vectorMetrics *resource.VectorMetrics,
	secure secrets.InlineSecureValueSupport,
	vectorBackend vector.VectorBackend,
	embedderInstance *embedder.Embedder,
	rerankerInstance *rerank.Reranker,
	dashboardStats builders.DashboardStats,
	kvStore kv.KV,
	eDB sqldb.DBProvider,
	gcGate *resource.GCGate,
	eventPublisher nats.Publisher,
	eventSubscriber nats.Subscriber,
	watchExpiry resource.WatchExpiry,
	manifestDiscovery resource.ManifestDiscovery,
) (resource.ResourceClient, error) {
	switch opts.StorageType {
	case options.StorageTypeFile:
		backend, err := sql.NewFileBackend(cfg, kvStore)
		if err != nil {
			return nil, err
		}

		server, err := resource.NewResourceServer(resource.ResourceServerOptions{
			Backend:              backend,
			SeededWatchesEnabled: cfg.SeededWatchesEnabled,
		})
		if err != nil {
			return nil, err
		}
		return &localResourceClient{ResourceClient: resource.NewLocalResourceClient(server), server: server}, nil

	case options.StorageTypeUnifiedGrpc:
		if opts.Address == "" {
			return nil, fmt.Errorf("expecting address for storage_type: %s", opts.StorageType)
		}

		var (
			conn      grpc.ClientConnInterface
			indexConn grpc.ClientConnInterface
			err       error
			metrics   = newClientMetrics(reg)
		)

		conn, err = grpcConn(opts.Address, metrics, opts.GrpcClientKeepaliveTime)
		if err != nil {
			return nil, err
		}

		if opts.SearchServerAddress != "" {
			indexConn, err = grpcConn(opts.SearchServerAddress, metrics, opts.GrpcClientKeepaliveTime)

			if err != nil {
				return nil, err
			}
		} else {
			indexConn = conn
		}

		// Create a resource client
		return resource.NewResourceClient(conn, indexConn, cfg, features, tracer)

	default:
		storageOpts := append([]sql.StorageBackendOption{sql.WithVectorBackend(vectorBackend)},
			NatsStorageBackendOptions(cfg, eventPublisher, eventSubscriber, watchExpiry)...)
		backend, err := sql.NewStorageBackend(cfg, eDB, reg, storageMetrics, false, kvStore, gcGate, storageOpts...)
		if err != nil {
			return nil, err
		}

		// Snapshots live in the storage KV, so the store can only be built once the backend exists.
		var snapshotStore search.RemoteIndexStore
		if cfg.IndexSnapshotEnabled {
			snapshotStore, err = sql.BuildKVSnapshotStore(cfg, backend, log.New("unified-storage-snapshot-store"))
			if err != nil {
				return nil, err
			}
		}

		searchOptions, err := search.NewSearchOptions(cfg, docs, indexMetrics, nil, snapshotStore)
		if err != nil {
			return nil, err
		}
		// Startup cancellation must not stop services after the client takes ownership.
		serviceCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		stopStartup := context.AfterFunc(ctx, cancel)
		defer func() {
			if stopStartup() {
				cancel()
			}
		}()
		if err := configureInProcessManifests(serviceCtx, cfg, searchOptions, manifestDiscovery, reg); err != nil {
			return nil, err
		}

		if backendService, ok := backend.(services.Service); ok {
			if err := services.StartAndAwaitRunning(serviceCtx, backendService); err != nil {
				return nil, fmt.Errorf("failed to start storage backend: %w", err)
			}
		}

		var blobBackend resource.BlobSupport
		if cfg.EnableSQLKVBackend {
			blobBackend = resource.NewKVBlobSupport(kvStore)
		}

		serverOptions := sql.ServerOptions{
			WatchExpiry:    watchExpiry,
			Backend:        backend,
			BlobBackend:    blobBackend,
			VectorBackend:  vectorBackend,
			Embedder:       embedderInstance,
			Reranker:       rerankerInstance,
			Cfg:            cfg,
			Tracer:         tracer,
			Reg:            reg,
			AccessClient:   authzc,
			SearchOptions:  searchOptions,
			StorageMetrics: storageMetrics,
			IndexMetrics:   indexMetrics,
			VectorMetrics:  vectorMetrics,
			Features:       features,
			SecureValues:   secure,
			DashboardStats: dashboardStats,
		}

		if cfg.QOSEnabled {
			queue := scheduler.NewQueue(&scheduler.QueueOptions{
				MaxSizePerTenant:       cfg.QOSMaxSizePerTenant,
				MaxConcurrentPerTenant: cfg.QOSMaxConcurrentPerTenant,
				Registerer:             reg,
				Logger:                 cfg.Logger,
			})
			scheduler, err := scheduler.NewScheduler(queue, &scheduler.Config{
				NumWorkers: cfg.QOSNumberWorker,
				Logger:     cfg.Logger,
			})
			if err != nil {
				return nil, fmt.Errorf("failed to create scheduler: %w", err)
			}

			if err := services.StartAndAwaitRunning(serviceCtx, queue); err != nil {
				return nil, fmt.Errorf("failed to start queue: %w", err)
			}

			err = services.StartAndAwaitRunning(serviceCtx, scheduler)
			if err != nil {
				return nil, fmt.Errorf("failed to start scheduler: %w", err)
			}
			serverOptions.QOSQueue = queue
		}

		// only enable if an overrides file path is provided
		if cfg.OverridesFilePath != "" {
			overridesSvc, err := resource.NewOverridesService(serviceCtx, cfg.Logger, reg, tracer, resource.ReloadOptions{
				FilePath:     cfg.OverridesFilePath,
				ReloadPeriod: cfg.OverridesReloadInterval,
			})
			if err != nil {
				return nil, err
			}

			serverOptions.OverridesService = overridesSvc
		}

		server, err := sql.NewResourceServer(serverOptions)
		if err != nil {
			return nil, err
		}

		backendService, _ := backend.(services.Service)
		client := &localResourceClient{
			ResourceClient: resource.NewLocalResourceClient(server),
			server:         server,
			backend:        backendService,
			cancel:         cancel,
		}
		return client.finishStartup(ctx, stopStartup)
	}
}

func configureInProcessManifests(ctx context.Context, cfg *setting.Cfg, searchOptions resource.SearchOptions, discovery resource.ManifestDiscovery, reg prometheus.Registerer) error {
	if cfg.ManifestApiServerAddress != "" || cfg.ManifestDiscoveryAddress != "" {
		cfg.Logger.Warn("manifest_api_server_address and manifest_discovery_url are ignored by in-process storage; search reads the router's discovery manifests in-process")
	}
	// The router discovers plugin manifests, but not provisioned custom-resource
	// manifests, so keep provisioning as a lower-priority source on every reload.
	var manifests []*app.ManifestData
	if cfg.EnableEmbeddedAPIExtensions {
		var err error
		manifests, err = loadEmbeddedAppManifests(cfg.ProvisioningPath)
		if err != nil {
			cfg.Logger.Error("failed to load embedded app manifests for search", "error", err)
		}
		if err := searchOptions.ReloadManifests(resource.AppManifests(), manifests); err != nil {
			cfg.Logger.Error("failed to load embedded search fields", "error", err)
		}
	}
	if discovery != nil && (searchOptions.SearchFields != nil || searchOptions.EmbeddingConfig != nil) {
		watcherLog := log.New("search-manifest-watcher")
		watcherReg := prometheus.WrapRegistererWith(prometheus.Labels{"component": "search"}, reg)
		watcher := resource.NewLocalManifestWatcher(discovery, watcherReg, searchOptions.ManifestReloader(watcherLog, manifests), watcherLog)
		if err := watcher.StartAsync(ctx); err != nil {
			return fmt.Errorf("failed to start manifest watcher: %w", err)
		}
	}
	return nil
}

func NewStorageApiSearchClient(cfg *setting.Cfg, features featuremgmt.FeatureToggles) (resourcepb.ResourceIndexClient, error) {
	var searchClient resourcepb.ResourceIndexClient
	var err error
	if cfg.EnableSearchClient {
		searchClient, err = newSearchClient(cfg, features, cfg.SearchClientForwardAuthEnabled)
		if err != nil {
			return nil, fmt.Errorf("failed to create search client: %w", err)
		}
	}
	return searchClient, nil
}

// NewStandaloneRemoteResourceClientWithAuth creates a standalone remote client with explicit
// authentication, using the storage and optional search-server addresses from [grafana-apiserver].
func NewStandaloneRemoteResourceClientWithAuth(cfg *setting.Cfg, tracer trace.Tracer, reg prometheus.Registerer, auth resource.RemoteResourceClientConfig) (resource.ResourceClient, error) {
	target := RemoteResourceTargetFromConfig(cfg)
	if target.Address == "" {
		return nil, fmt.Errorf("expecting address to be set for remote unified storage client under grafana-apiserver section")
	}
	client, _, err := NewRemoteResourceClient(target, tracer, reg, nil, auth)
	return client, err
}

// RemoteResourceTarget is where a standalone remote resource client connects.
type RemoteResourceTarget struct {
	Address string
	// SearchAddress serves search requests; empty sends them to Address.
	SearchAddress string
	KeepaliveTime time.Duration
}

// RemoteResourceTargetFromConfig reads the target from [grafana-apiserver]
// address, search_server_address and grpc_client_keepalive_time.
func RemoteResourceTargetFromConfig(cfg *setting.Cfg) RemoteResourceTarget {
	apiserverCfg := cfg.SectionWithEnvOverrides("grafana-apiserver")
	return RemoteResourceTarget{
		Address:       apiserverCfg.Key("address").MustString(""),
		SearchAddress: apiserverCfg.Key("search_server_address").MustString(""),
		KeepaliveTime: apiserverCfg.Key("grpc_client_keepalive_time").MustDuration(options.DefaultGrpcClientKeepaliveTime),
	}
}

// NewRemoteResourceClient connects a standalone remote client to target and
// reports client metrics on reg. A non-nil searchReg gets its own metrics for
// the search connection; nil reports both connections on reg. closeConns
// closes the connections.
func NewRemoteResourceClient(target RemoteResourceTarget, tracer trace.Tracer, reg, searchReg prometheus.Registerer, auth resource.RemoteResourceClientConfig) (client resource.ResourceClient, closeConns func(), err error) {
	if target.Address == "" {
		return nil, nil, fmt.Errorf("remote unified storage client needs an address")
	}
	metrics := newClientMetrics(reg)
	storageConn, err := grpcConn(target.Address, metrics, target.KeepaliveTime)
	if err != nil {
		return nil, nil, fmt.Errorf("create unified storage connection: %w", err)
	}

	indexConn := grpc.ClientConnInterface(storageConn)
	var searchConn *grpc.ClientConn
	if target.SearchAddress != "" {
		searchMetrics := metrics
		if searchReg != nil {
			searchMetrics = newClientMetrics(searchReg)
		}
		searchConn, err = grpcConn(target.SearchAddress, searchMetrics, target.KeepaliveTime)
		if err != nil {
			_ = storageConn.Close()
			return nil, nil, fmt.Errorf("create search server connection: %w", err)
		}
		indexConn = searchConn
	}
	closeConns = func() {
		_ = storageConn.Close()
		if searchConn != nil {
			_ = searchConn.Close()
		}
	}

	client, err = resource.NewStandaloneRemoteResourceClient(tracer, storageConn, indexConn, auth)
	if err != nil {
		closeConns()
		return nil, nil, fmt.Errorf("create remote resource client: %w", err)
	}
	return client, closeConns, nil
}

func NewSearchClient(cfg *setting.Cfg, features featuremgmt.FeatureToggles) (resourcepb.ResourceIndexClient, error) {
	return newSearchClient(cfg, features, false)
}

func newSearchClient(cfg *setting.Cfg, features featuremgmt.FeatureToggles, forwardAuth bool) (resourcepb.ResourceIndexClient, error) {
	apiserverCfg := cfg.SectionWithEnvOverrides("grafana-apiserver")
	searchServerAddress := apiserverCfg.Key("search_server_address").MustString("")
	grpcClientKeepaliveTime := apiserverCfg.Key("grpc_client_keepalive_time").MustDuration(options.DefaultGrpcClientKeepaliveTime)

	if searchServerAddress == "" {
		return nil, fmt.Errorf("expecting search_server_address to be set for search client under grafana-apiserver section")
	}
	//nolint:staticcheck // not yet migrated to OpenFeature
	grpcClientAuth := features != nil && features.IsEnabledGlobally(featuremgmt.FlagAppPlatformGrpcClientAuth)
	if forwardAuth && !grpcClientAuth {
		return nil, fmt.Errorf("search_client_forward_auth_enabled requires appPlatformGrpcClientAuth")
	}

	metrics := newClientMetrics(prometheus.NewRegistry())
	conn, err := grpcConn(searchServerAddress, metrics, grpcClientKeepaliveTime)
	if err != nil {
		return nil, err
	}
	if forwardAuth {
		cc := grpchan.InterceptClientConn(conn, forwardSearchUnaryInterceptor, nil)
		return resourcepb.NewResourceIndexClient(cc), nil
	}

	// Mirror NewStandaloneRemoteResourceClient so exchanges preserve the caller's identity.
	if grpcClientAuth {
		clientCfg := authnGrpcUtils.ReadGrpcClientConfig(cfg)
		clientInt, err := resourceclient.NewAuthnGrpcClientInterceptor(
			otel.Tracer("github.com/grafana/grafana/pkg/storage/unified"),
			resourceclient.RemoteResourceClientConfig{
				Token:            clientCfg.Token,
				TokenExchangeURL: clientCfg.TokenExchangeURL,
				Audiences:        []string{"resourceStore"},
				Namespace:        clientCfg.TokenNamespace,
				AllowInsecure:    cfg.Env == setting.Dev,
				IsDev:            cfg.Env == setting.Dev,
			},
			resourceclient.ModeStandalone,
		)
		if err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("could not create authn interceptor for search client: %w", err)
		}
		cc := grpchan.InterceptClientConn(conn, clientInt.UnaryClientInterceptor, clientInt.StreamClientInterceptor)
		return resourcepb.NewResourceIndexClient(cc), nil
	}

	cc := grpchan.InterceptClientConn(conn, grpcUtils.UnaryClientInterceptor, grpcUtils.StreamClientInterceptor)
	return resourcepb.NewResourceIndexClient(cc), nil
}

// forwardSearchCredentials carries the caller's verified tokens to search without
// exchanging them. Search must share storage's authentication audience and signing keys.
// Like the search distributor, it forwards credentials in outgoing gRPC metadata.
// AuthInfo supplies verified credentials; metadata is copied so replacing stale
// tokens cannot affect other calls.
func forwardSearchCredentials(ctx context.Context) (context.Context, error) {
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}
	info, ok := types.AuthInfoFrom(ctx)
	if !ok || info == nil || info.GetAccessToken() == "" {
		return nil, status.Error(codes.Unauthenticated, "authenticated access token is required to call search")
	}
	md, _ := metadata.FromOutgoingContext(ctx)
	md = md.Copy()
	if md == nil {
		md = make(metadata.MD)
	}
	md.Set("x-access-token", info.GetAccessToken())
	if idToken := info.GetIDToken(); idToken != "" {
		md.Set("x-id-token", idToken)
	} else {
		md.Delete("x-id-token")
	}
	return metadata.NewOutgoingContext(ctx, md), nil
}

func forwardSearchUnaryInterceptor(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
	ctx, err := forwardSearchCredentials(ctx)
	if err != nil {
		return err
	}
	resourceclient.RecordForwardedClientIdentity()
	return invoker(ctx, method, req, reply, cc, opts...)
}

// grpcConn creates a new gRPC connection to the provided address.
func grpcConn(address string, metrics *clientMetrics, clientKeepaliveTime time.Duration) (*grpc.ClientConn, error) {
	// Report gRPC status code errors as labels.
	unary, stream := instrument(metrics.requestDuration, middleware.ReportGRPCStatusOption)

	// Add middleware to retry on transient connection issues. Note that
	// we do not implement it for streams, as we don't currently use streams.
	retryCfg := retryConfig{
		Max:           3,
		Backoff:       time.Second,
		BackoffJitter: 0.1,
	}
	unary = append(unary, unaryRetryInterceptor(retryCfg))
	unary = append(unary, unaryRetryInstrument(metrics.requestRetries))

	cfg := grpcclient.Config{}
	// Set the defaults that are normally set by Config.RegisterFlags.
	flagext.DefaultValues(&cfg)

	opts, err := cfg.DialOption(unary, stream, nil)
	if err != nil {
		return nil, fmt.Errorf("could not instrument grpc client: %w", err)
	}

	opts = append(opts, grpc.WithStatsHandler(otelgrpc.NewClientHandler()))
	opts = append(opts, grpc.WithTransportCredentials(insecure.NewCredentials()))

	// Use round_robin to balance requests more evenly over the available Storage server.
	opts = append(opts, grpc.WithDefaultServiceConfig(`{"loadBalancingPolicy":"round_robin","healthCheckConfig":{"serviceName":""}}`))

	// Disable looking up service config from TXT DNS records.
	// This reduces the number of requests made to the DNS servers.
	opts = append(opts, grpc.WithDisableServiceConfig())

	opts = append(opts, connectionBackoffOptions())

	if clientKeepaliveTime > 0 {
		opts = append(opts, grpc.WithKeepaliveParams(keepalive.ClientParameters{
			Time:    clientKeepaliveTime,
			Timeout: 10 * time.Second,
		}))
	}
	// Create a connection to the gRPC server
	return grpc.NewClient(address, opts...)
}

// GrpcConn is the public constructor that can be used for testing.
// TODO: also use grpc_client_keepalive_time here.
func GrpcConn(address string, reg prometheus.Registerer) (*grpc.ClientConn, error) {
	metrics := newClientMetrics(reg)
	return grpcConn(address, metrics, 0)
}

// instrument is the same as grpcclient.Instrument but without the middleware.ClientUserHeaderInterceptor
// and middleware.StreamClientUserHeaderInterceptor as we don't need them.
func instrument(requestDuration *prometheus.HistogramVec, instrumentationLabelOptions ...middleware.InstrumentationOption) ([]grpc.UnaryClientInterceptor, []grpc.StreamClientInterceptor) {
	return []grpc.UnaryClientInterceptor{
		middleware.UnaryClientInstrumentInterceptor(requestDuration, instrumentationLabelOptions...),
	}, []grpc.StreamClientInterceptor{
		middleware.StreamClientInstrumentInterceptor(requestDuration, instrumentationLabelOptions...),
	}
}

func newClientMetrics(reg prometheus.Registerer) *clientMetrics {
	// This works for now as the Provide function is only called once during startup.
	// We might eventually want to tight this factory to a struct for more runtime control.
	return &clientMetrics{
		requestDuration: promauto.With(reg).NewHistogramVec(prometheus.HistogramOpts{
			Name:    "resource_server_client_request_duration_seconds",
			Help:    "Time spent executing requests to the resource server.",
			Buckets: prometheus.ExponentialBuckets(0.008, 4, 7),

			NativeHistogramBucketFactor:     1.1,
			NativeHistogramMaxBucketNumber:  160,
			NativeHistogramMinResetDuration: time.Hour,
		}, []string{"operation", "status_code"}),
		requestRetries: promauto.With(reg).NewCounterVec(prometheus.CounterOpts{
			Name: "resource_server_client_request_retries_total",
			Help: "Total number of retries for requests to the resource server.",
		}, []string{"operation"}),
	}
}
