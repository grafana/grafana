package grpcserver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"sync/atomic"
	"time"

	"github.com/grafana/authlib/authn"
	"github.com/grafana/dskit/instrument"
	"github.com/grafana/dskit/middleware"
	"github.com/grafana/dskit/services"
	"github.com/grafana/grafana-plugin-sdk-go/backend/auth"
	grpcAuth "github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/auth"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/keepalive"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/modules"
	"github.com/grafana/grafana/pkg/registry"
	"github.com/grafana/grafana/pkg/services/grpcserver/interceptors"
	"github.com/grafana/grafana/pkg/setting"
)

var (
	grpcRequestDuration *prometheus.HistogramVec
)

type Provider interface {
	registry.BackgroundService
	registry.CanBeDisabled
	GetServer() *grpc.Server
	GetAddress() string
}

type gPRCServerService struct {
	cfg              setting.GRPCServerSettings
	logger           log.Logger
	server           *grpc.Server
	address          string
	enabled          bool
	startedChan      chan struct{}
	separateShutdown bool
	coordinatedDrain bool
	draining         atomic.Bool
	// listener, when non-nil, is served instead of dialing cfg.Address at start
	// time. Used by tests to pass a pre-bound listener through, avoiding a
	// close/re-bind race on the reserved port.
	listener net.Listener
}

func ProvideService(cfg *setting.Cfg, authenticator interceptors.Authenticator, tracer trace.Tracer, registerer prometheus.Registerer) (Provider, error) {
	return ProvideServiceWithComponent(cfg, authenticator, tracer, registerer, modules.Core)
}

// ProvideServiceWithComponent is like ProvideService, but labels the server's
// metrics with component. Each server sharing a registerer with another needs
// its own component, or registering its metrics panics.
func ProvideServiceWithComponent(cfg *setting.Cfg, authenticator interceptors.Authenticator, tracer trace.Tracer, registerer prometheus.Registerer, component string) (Provider, error) {
	return provideService(cfg, authenticator, tracer, registerer, component, false, nil)
}

// component labels the server's own metrics, so that servers sharing a
// registerer, such as core Grafana and a dskit gRPC server in one process,
// report separately.
func provideService(cfg *setting.Cfg, authenticator interceptors.Authenticator, tracer trace.Tracer, registerer prometheus.Registerer, component string, separateShutdown bool, listener net.Listener, options ...grpc.ServerOption) (*gPRCServerService, error) {
	s := &gPRCServerService{
		cfg:              cfg.GRPCServer,
		logger:           log.New("grpc-server"),
		enabled:          cfg.GRPCServer.Enabled,
		startedChan:      make(chan struct{}),
		separateShutdown: separateShutdown,
		listener:         listener,
	}

	// Register the metric here instead of an init() function so that we do
	// nothing unless the gRPC server is actually enabled.
	if grpcRequestDuration == nil {
		grpcRequestDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace:                       "grafana",
			Name:                            "grpc_request_duration_seconds",
			Help:                            "Time (in seconds) spent serving gRPC calls.",
			Buckets:                         instrument.DefBuckets,
			NativeHistogramBucketFactor:     1.1, // enable native histograms
			NativeHistogramMaxBucketNumber:  160,
			NativeHistogramMinResetDuration: time.Hour,
		}, []string{"method", "route", "status_code", "ws"})

		if err := registerer.Register(grpcRequestDuration); err != nil {
			return nil, err
		}
	}
	concurrency := interceptors.NewConcurrencyMetrics(prometheus.WrapRegistererWith(prometheus.Labels{"component": component}, registerer))

	var instrumentationOptions []middleware.InstrumentationOption
	if cfg.GRPCServer.ReportGRPCCodesInInstrumentationLabelEnabled {
		instrumentationOptions = append(instrumentationOptions, middleware.ReportGRPCStatusOption)
	}

	// Recovery is listed first so it is outermost and catches panics in every
	// subsequent interceptor and in the handlers themselves. Without it an
	// unrecovered panic crashes the whole process.
	unaryInterceptors := []grpc.UnaryServerInterceptor{
		interceptors.UnaryPanicRecoveryInterceptor(),
		interceptors.UnaryConcurrencyInterceptor(concurrency),
		interceptors.LoggingUnaryInterceptor(s.logger, s.cfg.EnableLogging), // needs to be registered after tracing interceptor to get trace id
		middleware.UnaryServerInstrumentInterceptor(grpcRequestDuration, instrumentationOptions...),
	}
	streamInterceptors := []grpc.StreamServerInterceptor{
		interceptors.StreamPanicRecoveryInterceptor(),
		interceptors.StreamConcurrencyInterceptor(concurrency),
		interceptors.TracingStreamInterceptor(tracer),
		interceptors.LoggingStreamInterceptor(s.logger, s.cfg.EnableLogging),
		middleware.StreamServerInstrumentInterceptor(grpcRequestDuration, instrumentationOptions...),
	}
	if authenticator != nil {
		unaryInterceptors = append(unaryInterceptors, grpcAuth.UnaryServerInterceptor(authenticator.Authenticate))
		streamInterceptors = append(streamInterceptors, grpcAuth.StreamServerInterceptor(authenticator.Authenticate))
	}
	// Service identity reads the auth info, so it must run after authentication.
	unaryInterceptors = append(unaryInterceptors, interceptors.InnermostServiceIdentityUnaryServerInterceptor())
	streamInterceptors = append(streamInterceptors, interceptors.InnermostServiceIdentityStreamServerInterceptor())

	// Default auth is admin token check, but this can be overridden by
	// services which implement ServiceAuthFuncOverride interface.
	// See https://github.com/grpc-ecosystem/go-grpc-middleware/blob/main/interceptors/auth/auth.go#L30.
	opts := []grpc.ServerOption{
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		grpc.ChainUnaryInterceptor(unaryInterceptors...),
		grpc.ChainStreamInterceptor(streamInterceptors...),
	}

	if s.cfg.TLSConfig != nil {
		opts = append(opts, grpc.Creds(credentials.NewTLS(s.cfg.TLSConfig)))
	}

	if s.cfg.MaxRecvMsgSize > 0 {
		opts = append(opts, grpc.MaxRecvMsgSize(s.cfg.MaxRecvMsgSize))
	}

	if s.cfg.MaxSendMsgSize > 0 {
		opts = append(opts, grpc.MaxSendMsgSize(s.cfg.MaxSendMsgSize))
	}

	// Apply connection management settings
	keepaliveParams := keepalive.ServerParameters{
		MaxConnectionAge:      s.cfg.MaxConnectionAge,
		MaxConnectionAgeGrace: s.cfg.MaxConnectionAgeGrace,
		MaxConnectionIdle:     s.cfg.MaxConnectionIdle,
		Time:                  s.cfg.KeepaliveTime,
		Timeout:               s.cfg.KeepaliveTimeout,
	}
	keepalivePolicy := keepalive.EnforcementPolicy{
		MinTime: s.cfg.KeepaliveMinTime,
		// Clients such as dskit's also ping connections without active calls.
		// Without this, each of those pings counts as a violation, and the
		// connection is closed after a few with GOAWAY(too_many_pings).
		PermitWithoutStream: true,
	}

	// Only add keepalive options if any values are configured
	if s.cfg.MaxConnectionAge > 0 || s.cfg.MaxConnectionAgeGrace > 0 || s.cfg.MaxConnectionIdle > 0 ||
		s.cfg.KeepaliveTime > 0 || s.cfg.KeepaliveTimeout > 0 {
		opts = append(opts, grpc.KeepaliveParams(keepaliveParams))
	}
	if s.cfg.KeepaliveMinTime > 0 {
		opts = append(opts, grpc.KeepaliveEnforcementPolicy(keepalivePolicy))
	}

	s.server = grpc.NewServer(append(opts, options...)...)
	return s, nil
}

func (s *gPRCServerService) Run(ctx context.Context) error {
	s.logger.Info("Running GRPC server",
		"address", s.cfg.Address,
		"network", s.cfg.Network,
		"tls", s.cfg.TLSConfig != nil,
		"max_recv_msg_size", s.cfg.MaxRecvMsgSize,
		"max_send_msg_size", s.cfg.MaxSendMsgSize,
		"max_connection_age", s.cfg.MaxConnectionAge,
		"max_connection_idle", s.cfg.MaxConnectionIdle,
		"keepalive_time", s.cfg.KeepaliveTime,
		"keepalive_timeout", s.cfg.KeepaliveTimeout,
		"keepalive_min_time", s.cfg.KeepaliveMinTime)

	listener := s.listener
	if listener == nil && !s.isCoordinatedDraining() {
		var err error
		listener, err = net.Listen(s.cfg.Network, s.cfg.Address)
		if err != nil {
			return fmt.Errorf("GRPC server: failed to listen: %w", err)
		}
	}
	if s.isCoordinatedDraining() {
		if listener != nil {
			_ = listener.Close()
		}
		close(s.startedChan)
		<-ctx.Done()
		return nil
	}

	s.address = listener.Addr().String()
	close(s.startedChan)

	serveErrCh := make(chan error, 1)
	go func() {
		s.logger.Info("GRPC server: starting")
		if err := s.server.Serve(listener); err != nil && (!errors.Is(err, grpc.ErrServerStopped) || !s.isCoordinatedDraining()) {
			s.logger.Error("GRPC server: failed to serve", "err", err)
			serveErrCh <- err
		}
	}()

	select {
	case err := <-serveErrCh:
		return err
	case <-ctx.Done():
		// If separateShutdown is true (DSKit), shutdown is called during services.StoppingFn.
		if !s.separateShutdown {
			s.shutdown()
		}
		return nil
	}
}

func (s *gPRCServerService) isCoordinatedDraining() bool {
	return s.coordinatedDrain && s.draining.Load()
}

// shutdown gracefully stops the gRPC server.
func (s *gPRCServerService) shutdown() {
	ctx, cancel := context.WithTimeout(context.Background(), s.cfg.GracefulShutdownTimeout)
	defer cancel()
	s.shutdownWithContext(ctx)
}

func (s *gPRCServerService) shutdownWithContext(ctx context.Context) {
	s.logger.Info("GRPC server: initiating graceful shutdown")
	gracefulStopDone := make(chan struct{})
	go func() {
		s.server.GracefulStop()
		close(gracefulStopDone)
	}()

	select {
	case <-gracefulStopDone:
		s.logger.Info("GRPC server: graceful shutdown complete")
	case <-ctx.Done():
		s.logger.Warn("GRPC server: graceful shutdown timed out, forcing stop")
		s.server.Stop()
	}
}

func (s *gPRCServerService) IsDisabled() bool {
	return !s.enabled
}

func (s *gPRCServerService) GetServer() *grpc.Server {
	return s.server
}

func (s *gPRCServerService) GetAddress() string {
	<-s.startedChan
	return s.address
}

// DSKitService is a wrapper around a dskit BasicService and a Provider.
type DSKitService struct {
	*services.BasicService
	Provider

	// Health is the gRPC health server registered on this service.
	Health *HealthService

	drain func(ctx context.Context, useConfiguredTimeout bool)
}

// Drain lets dependent services finish accepted RPCs before closing their backends.
func (s *DSKitService) Drain() {
	s.drain(context.Background(), true)
}

// DrainWithContext stops accepting connections and drains the entire server.
// When ctx is canceled it force-stops the server, subject to the connection
// handshake timeout. The first caller owns the drain and subsequent calls
// wait for it to return.
func (s *DSKitService) DrainWithContext(ctx context.Context) {
	s.drain(ctx, false)
}

// ProvideDSKitService wraps a Provider into a dskit BasicService.
func ProvideDSKitService(
	cfg *setting.Cfg,
	tracer trace.Tracer,
	registerer prometheus.Registerer,
	serviceName string,
) (*DSKitService, error) {
	return provideDSKitService(cfg, tracer, registerer, serviceName, nil, false)
}

// ProvideDSKitServiceWithCoordinatedDrain enables a short connection handshake
// timeout so a pending handshake cannot hold up an early shutdown.
func ProvideDSKitServiceWithCoordinatedDrain(
	cfg *setting.Cfg,
	tracer trace.Tracer,
	registerer prometheus.Registerer,
	serviceName string,
) (*DSKitService, error) {
	return provideDSKitService(cfg, tracer, registerer, serviceName, nil, true)
}

// ProvideDSKitServiceWithListener is like ProvideDSKitService but serves the
// gRPC server on a caller-supplied listener instead of dialing cfg.Address at
// start time. Tests use this to reserve an ephemeral port and pass the live
// listener straight through, avoiding a close/re-bind race where a parallel
// process could claim the port in between. A nil listener falls back to the
// configured address.
func ProvideDSKitServiceWithListener(
	cfg *setting.Cfg,
	tracer trace.Tracer,
	registerer prometheus.Registerer,
	serviceName string,
	listener net.Listener,
) (*DSKitService, error) {
	return provideDSKitService(cfg, tracer, registerer, serviceName, listener, false)
}

const drainHandshakeTimeout = time.Second

func provideDSKitService(
	cfg *setting.Cfg,
	tracer trace.Tracer,
	registerer prometheus.Registerer,
	serviceName string,
	listener net.Listener,
	coordinatedDrain bool,
) (*DSKitService, error) {
	// Use a passthrough authenticator so the grpc_auth interceptor is
	// registered. This enables per-service auth via ServiceAuthFuncOverride.
	passthrough := interceptors.AuthenticatorFunc(func(ctx context.Context) (context.Context, error) {
		return ctx, nil
	})
	opts := coreAppsGRPCOptions(cfg)
	if coordinatedDrain {
		opts = append(opts, grpc.ConnectionTimeout(drainHandshakeTimeout))
	}
	grpcService, err := provideService(cfg, passthrough, tracer, registerer, serviceName, true, listener, opts...)
	if err != nil {
		return nil, err
	}

	hs := newHealthService()
	hs.setServingStatus("", grpc_health_v1.HealthCheckResponse_NOT_SERVING)
	grpc_health_v1.RegisterHealthServer(grpcService.GetServer(), hs)

	grpcService.coordinatedDrain = coordinatedDrain
	drained := make(chan struct{})
	svc := &DSKitService{
		Provider: grpcService,
		Health:   hs,
		drain: func(ctx context.Context, useConfiguredTimeout bool) {
			if !grpcService.draining.CompareAndSwap(false, true) {
				<-drained
				return
			}
			defer close(drained)
			hs.Shutdown()
			if useConfiguredTimeout {
				grpcService.shutdown()
			} else {
				grpcService.shutdownWithContext(ctx)
			}
		},
	}
	svc.BasicService = services.NewBasicService(func(context.Context) error {
		hs.start()
		return nil
	}, grpcService.Run, func(_ error) error {
		svc.Drain()
		return nil
	}).WithName(serviceName)
	return svc, nil
}

func coreAppsGRPCOptions(cfg *setting.Cfg) []grpc.ServerOption {
	if !slices.Contains(cfg.Target, modules.CloudCoreAppsServer) {
		return nil
	}
	section := cfg.SectionWithEnvOverrides("cloud_core_apps_server")
	if !section.Key("operators").MustBool(true) {
		return nil
	}

	settings := auth.Settings{
		InsecureSkipAuthentication: cfg.Env == setting.Dev && section.Key("insecure_skip_authentication").MustBool(false),
	}
	if !settings.InsecureSkipAuthentication && cfg.ExtJWTAuth.JWKSUrl != "" {
		keys := authn.NewKeyRetriever(authn.KeyRetrieverConfig{SigningKeysURL: cfg.ExtJWTAuth.JWKSUrl})
		// The App SDK checks the verified audience and namespace against each
		// RPC. The shared server only needs the signing keys.
		settings.Authenticator = authn.NewAccessTokenAuthenticator(authn.NewAccessTokenVerifier(authn.VerifierConfig{}, keys))
	}
	authenticator := auth.NewRequestAuthenticator(settings)
	return []grpc.ServerOption{
		grpc.ChainUnaryInterceptor(authenticator.UnaryServerInterceptor()),
		grpc.ChainStreamInterceptor(authenticator.StreamServerInterceptor()),
	}
}
