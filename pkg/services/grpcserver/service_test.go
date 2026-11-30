package grpcserver

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	"github.com/grafana/dskit/services"
	goplugin "github.com/hashicorp/go-plugin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	pluginv3 "github.com/grafana/grafana-app-sdk/plugin/genproto/grafana/plugin/v3"
	"github.com/grafana/grafana-app-sdk/plugin/grpcplugin"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/modules"
	v3 "github.com/grafana/grafana/pkg/plugins/backendplugin/v3"
	"github.com/grafana/grafana/pkg/setting"
)

func TestDSKitDrainTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cfg := setting.NewCfg()
	cfg.GRPCServer.GracefulShutdownTimeout = 50 * time.Millisecond
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	svc, err := ProvideDSKitServiceWithListener(cfg, noop.NewTracerProvider().Tracer(""), prometheus.NewRegistry(), "grpc", listener)
	require.NoError(t, err)
	t.Cleanup(svc.GetServer().Stop)
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
		defer cancel()
		require.NoError(t, services.StopAndAwaitTerminated(stopCtx, svc))
	})
	require.NoError(t, services.StartAndAwaitRunning(ctx, svc))
	conn, err := grpc.NewClient(svc.GetAddress(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	watch, err := grpc_health_v1.NewHealthClient(conn).Watch(ctx, &grpc_health_v1.HealthCheckRequest{})
	require.NoError(t, err)
	_, err = watch.Recv()
	require.NoError(t, err)

	start := time.Now()
	var drains sync.WaitGroup
	for range 3 {
		drains.Go(svc.Drain)
	}
	drained := make(chan struct{})
	go func() {
		drains.Wait()
		close(drained)
	}()
	select {
	case <-drained:
	case <-ctx.Done():
		t.Fatal("draining did not honor the graceful shutdown timeout")
	}
	require.GreaterOrEqual(t, time.Since(start), cfg.GRPCServer.GracefulShutdownTimeout)
	for err == nil {
		_, err = watch.Recv()
	}
	require.Error(t, err)
	// The normal module shutdown must not start a second drain or deadlock.
	require.NoError(t, services.StopAndAwaitTerminated(ctx, svc))
}

func TestCoreAppsGRPCAuthentication(t *testing.T) {
	const group, namespace = "test.grafana.app", "default"
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	jwks, err := v3.LocalSigningKeys()
	require.NoError(t, err)
	keys := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, jwks)
	}))
	t.Cleanup(keys.Close)
	cfg := setting.NewCfg()
	cfg.Target = []string{modules.CloudCoreAppsServer}
	cfg.ExtJWTAuth.JWKSUrl = keys.URL

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	svc, err := ProvideDSKitServiceWithListener(cfg, noop.NewTracerProvider().Tracer(""), withFreshServerMetrics(t), "core-apps-auth-test", listener)
	require.NoError(t, err)
	t.Cleanup(svc.GetServer().Stop)
	keyRetriever, err := v3.LocalKeyRetriever()
	require.NoError(t, err)
	opts := grpcplugin.ServeOpts{
		Authenticator:    authn.NewAccessTokenAuthenticator(authn.NewAccessTokenVerifier(authn.VerifierConfig{AllowedAudiences: []string{group}}, keyRetriever)),
		ConversionServer: coreAppsIdentityServer{},
		RouteServer:      coreAppsIdentityServer{},
	}
	for _, service := range opts.PluginSet() {
		require.NoError(t, service.(goplugin.GRPCPlugin).GRPCServer(nil, svc.GetServer()))
	}
	require.NoError(t, services.StartAndAwaitRunning(ctx, svc))
	t.Cleanup(func() {
		stopCtx, stop := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
		defer stop()
		require.NoError(t, services.StopAndAwaitTerminated(stopCtx, svc))
	})
	conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })

	exchanger, err := v3.LocalTokenExchanger()
	require.NoError(t, err)
	token, err := exchanger.Exchange(ctx, authn.TokenExchangeRequest{Audiences: []string{group}, Namespace: namespace})
	require.NoError(t, err)
	withToken := metadata.AppendToOutgoingContext(ctx, "x-access-token", token.Token)
	conversion := pluginv3.NewConversionServiceClient(conn)
	request := &pluginv3.ConvertObjectsRequest{}
	request.SetTarget(pluginv3.GroupVersionKind_builder{Group: new(group)}.Build())
	request.SetNamespace(namespace)
	resp, err := conversion.ConvertObjects(withToken, request)
	require.NoError(t, err)
	require.Equal(t, namespace, resp.GetUid())

	_, err = conversion.ConvertObjects(ctx, request)
	require.Equal(t, codes.Unauthenticated, status.Code(err))
	request.SetNamespace("other")
	_, err = conversion.ConvertObjects(withToken, request)
	require.Equal(t, codes.PermissionDenied, status.Code(err))

	route := &pluginv3.CallRouteRequest{}
	route.SetGroup(group)
	route.SetNamespace(namespace)
	routes := pluginv3.NewRouteServiceClient(conn)
	stream, err := routes.CallRoute(withToken, route)
	require.NoError(t, err)
	chunk, err := stream.Recv()
	require.NoError(t, err)
	require.Equal(t, namespace, string(chunk.GetBody()))
	route.SetGroup("other.grafana.app")
	stream, err = routes.CallRoute(withToken, route)
	require.NoError(t, err)
	_, err = stream.Recv()
	require.Equal(t, codes.PermissionDenied, status.Code(err))

	_, err = grpc_health_v1.NewHealthClient(conn).Check(ctx, &grpc_health_v1.HealthCheckRequest{})
	require.NoError(t, err)
}

type coreAppsIdentityServer struct {
	pluginv3.UnimplementedConversionServiceServer
	pluginv3.UnimplementedRouteServiceServer
}

func (coreAppsIdentityServer) ConvertObjects(ctx context.Context, _ *pluginv3.ConvertObjectsRequest) (*pluginv3.ConvertObjectsResponse, error) {
	info, _ := types.AuthInfoFrom(ctx)
	resp := &pluginv3.ConvertObjectsResponse{}
	resp.SetUid(info.GetNamespace())
	return resp, nil
}

func (coreAppsIdentityServer) CallRoute(_ *pluginv3.CallRouteRequest, stream grpc.ServerStreamingServer[pluginv3.CallRouteResponse]) error {
	info, _ := types.AuthInfoFrom(stream.Context())
	resp := &pluginv3.CallRouteResponse{}
	resp.SetBody([]byte(info.GetNamespace()))
	return stream.Send(resp)
}

func TestGracefulShutdown(t *testing.T) {
	t.Run("graceful shutdown completes before timeout", func(t *testing.T) {
		// Setup
		cfg := &setting.GRPCServerSettings{
			Network:                 "tcp",
			Address:                 "127.0.0.1:0", // Use port 0 to get a random available port
			GracefulShutdownTimeout: 5 * time.Second,
		}

		service := &gPRCServerService{
			cfg:         *cfg,
			logger:      log.NewNopLogger(),
			enabled:     true,
			startedChan: make(chan struct{}),
			server:      grpc.NewServer(),
		}

		// Register health service to have something to call
		grpc_health_v1.RegisterHealthServer(service.server, &testHealthServer{})

		// Start the server in a goroutine
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		serverDone := make(chan error, 1)
		go func() {
			serverDone <- service.Run(ctx)
		}()

		// Wait for server to start
		<-service.startedChan

		// Create a client connection to verify server is running
		conn, err := grpc.NewClient(
			service.GetAddress(),
			grpc.WithTransportCredentials(insecure.NewCredentials()),
		)
		require.NoError(t, err)
		defer func() {
			err := conn.Close()
			require.NoError(t, err)
		}()

		// Make a health check call to ensure server is working
		healthClient := grpc_health_v1.NewHealthClient(conn)
		_, err = healthClient.Check(context.Background(), &grpc_health_v1.HealthCheckRequest{})
		require.NoError(t, err)

		// Trigger shutdown
		shutdownStart := time.Now()
		cancel()

		// Wait for shutdown to complete
		err = <-serverDone
		shutdownDuration := time.Since(shutdownStart)

		// Assertions
		assert.NoError(t, err)
		assert.Less(t, shutdownDuration, cfg.GracefulShutdownTimeout,
			"Shutdown should complete before timeout")
		assert.Greater(t, shutdownDuration, time.Duration(0),
			"Shutdown should take some time")

		// Verify server is actually stopped by attempting another call
		ctx, cancel = context.WithTimeout(context.Background(), 1*time.Second)
		defer cancel()
		_, err = healthClient.Check(ctx, &grpc_health_v1.HealthCheckRequest{})
		assert.Error(t, err, "Server should not accept new connections after shutdown")
	})

	t.Run("graceful shutdown times out and forces stop", func(t *testing.T) {
		// Setup with very short timeout
		cfg := &setting.GRPCServerSettings{
			Network:                 "tcp",
			Address:                 "127.0.0.1:0",
			GracefulShutdownTimeout: 100 * time.Millisecond, // Very short timeout
		}

		service := &gPRCServerService{
			cfg:         *cfg,
			logger:      log.NewNopLogger(),
			enabled:     true,
			startedChan: make(chan struct{}),
			server:      grpc.NewServer(),
		}

		grpc_health_v1.RegisterHealthServer(service.server, &testHealthServer{})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		serverDone := make(chan error, 1)
		go func() {
			serverDone <- service.Run(ctx)
		}()

		<-service.startedChan

		// Create a long-running streaming call that won't finish quickly
		conn, err := grpc.NewClient(
			service.GetAddress(),
			grpc.WithTransportCredentials(insecure.NewCredentials()),
		)
		require.NoError(t, err)
		defer func() {
			err := conn.Close()
			require.NoError(t, err)
		}()

		healthClient := grpc_health_v1.NewHealthClient(conn)

		// Start a watch that simulates a hanging connection
		streamCtx, streamCancel := context.WithCancel(context.Background())
		defer streamCancel()

		stream, err := healthClient.Watch(streamCtx, &grpc_health_v1.HealthCheckRequest{})
		require.NoError(t, err)

		// Trigger shutdown while stream is active
		shutdownStart := time.Now()
		cancel()

		// Wait for shutdown to complete
		err = <-serverDone
		shutdownDuration := time.Since(shutdownStart)

		// Assertions
		assert.NoError(t, err)
		// Should timeout and force stop, taking approximately the timeout duration
		assert.GreaterOrEqual(t, shutdownDuration, cfg.GracefulShutdownTimeout,
			"Should wait for graceful shutdown timeout")
		assert.Less(t, shutdownDuration, cfg.GracefulShutdownTimeout+500*time.Millisecond,
			"Should force stop shortly after timeout")

		// Stream should be terminated (may or may not error depending on timing)
		_, _ = stream.Recv()
	})

	t.Run("handles server startup failure", func(t *testing.T) {
		// Try to bind to an invalid address
		cfg := &setting.GRPCServerSettings{
			Network:                 "tcp",
			Address:                 "999.999.999.999:0", // Invalid address
			GracefulShutdownTimeout: 5 * time.Second,
		}

		service := &gPRCServerService{
			cfg:         *cfg,
			logger:      log.NewNopLogger(),
			enabled:     true,
			startedChan: make(chan struct{}),
			server:      grpc.NewServer(),
		}

		ctx := context.Background()
		err := service.Run(ctx)

		// Should return error immediately without hanging
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "failed to listen")
	})

	t.Run("context cancellation is respected", func(t *testing.T) {
		cfg := &setting.GRPCServerSettings{
			Network:                 "tcp",
			Address:                 "127.0.0.1:0",
			GracefulShutdownTimeout: 5 * time.Second,
		}

		service := &gPRCServerService{
			cfg:         *cfg,
			logger:      log.NewNopLogger(),
			enabled:     true,
			startedChan: make(chan struct{}),
			server:      grpc.NewServer(),
		}

		grpc_health_v1.RegisterHealthServer(service.server, &testHealthServer{})

		// Create a context with timeout
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		serverDone := make(chan error, 1)
		go func() {
			serverDone <- service.Run(ctx)
		}()

		<-service.startedChan

		// Wait for context to expire
		<-ctx.Done()

		// Server should stop gracefully
		err := <-serverDone
		assert.NoError(t, err)
	})

	t.Run("multiple concurrent clients shutdown cleanly", func(t *testing.T) {
		cfg := &setting.GRPCServerSettings{
			Network:                 "tcp",
			Address:                 "127.0.0.1:0",
			GracefulShutdownTimeout: 5 * time.Second,
		}

		service := &gPRCServerService{
			cfg:         *cfg,
			logger:      log.NewNopLogger(),
			enabled:     true,
			startedChan: make(chan struct{}),
			server:      grpc.NewServer(),
		}

		grpc_health_v1.RegisterHealthServer(service.server, &testHealthServer{})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		serverDone := make(chan error, 1)
		go func() {
			serverDone <- service.Run(ctx)
		}()

		<-service.startedChan

		// Create multiple client connections
		for range 5 {
			conn, err := grpc.NewClient(
				service.GetAddress(),
				grpc.WithTransportCredentials(insecure.NewCredentials()),
			)
			require.NoError(t, err)
			defer func() {
				err := conn.Close()
				require.NoError(t, err)
			}()

			// Make a call to ensure connection is established
			healthClient := grpc_health_v1.NewHealthClient(conn)
			_, err = healthClient.Check(context.Background(), &grpc_health_v1.HealthCheckRequest{})
			require.NoError(t, err)
		}

		// Trigger shutdown
		cancel()

		// Should return without error
		err := <-serverDone
		assert.NoError(t, err)
	})
}

func TestGetAddress(t *testing.T) {
	t.Run("blocks until server starts", func(t *testing.T) {
		service := &gPRCServerService{
			startedChan: make(chan struct{}),
			address:     "127.0.0.1:9999",
		}

		// Start a goroutine that gets the address
		addressChan := make(chan string, 1)
		go func() {
			addressChan <- service.GetAddress()
		}()

		// Should block initially
		select {
		case <-addressChan:
			t.Fatal("GetAddress should block until server starts")
		case <-time.After(100 * time.Millisecond):
			// Expected - still blocking
		}

		// Close the started channel
		close(service.startedChan)

		// Now should get the address
		select {
		case addr := <-addressChan:
			assert.Equal(t, "127.0.0.1:9999", addr)
		case <-time.After(1 * time.Second):
			t.Fatal("GetAddress should return after server starts")
		}
	})
}

func TestDelayShutdown(t *testing.T) {
	t.Run("separateShutdown=false shuts down server when context is cancelled", func(t *testing.T) {
		cfg := &setting.GRPCServerSettings{
			Network:                 "tcp",
			Address:                 "127.0.0.1:0",
			GracefulShutdownTimeout: 5 * time.Second,
		}

		service := &gPRCServerService{
			cfg:              *cfg,
			logger:           log.NewNopLogger(),
			enabled:          true,
			startedChan:      make(chan struct{}),
			server:           grpc.NewServer(),
			separateShutdown: false, // Default behavior - shutdown in Run()
		}

		grpc_health_v1.RegisterHealthServer(service.server, &testHealthServer{})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		serverDone := make(chan error, 1)
		go func() {
			serverDone <- service.Run(ctx)
		}()

		<-service.startedChan

		// Verify server is running
		conn, err := grpc.NewClient(
			service.GetAddress(),
			grpc.WithTransportCredentials(insecure.NewCredentials()),
		)
		require.NoError(t, err)
		defer func() { _ = conn.Close() }()

		healthClient := grpc_health_v1.NewHealthClient(conn)
		_, err = healthClient.Check(context.Background(), &grpc_health_v1.HealthCheckRequest{})
		require.NoError(t, err)

		// Cancel context to trigger shutdown
		cancel()

		// Wait for Run() to return
		err = <-serverDone
		assert.NoError(t, err)

		// Server should be stopped - new connections should fail
		checkCtx, checkCancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer checkCancel()
		_, err = healthClient.Check(checkCtx, &grpc_health_v1.HealthCheckRequest{})
		assert.Error(t, err, "Server should be stopped after Run() returns with separateShutdown=false")
	})

	t.Run("separateShutdown=true keeps server running after context is cancelled", func(t *testing.T) {
		cfg := &setting.GRPCServerSettings{
			Network:                 "tcp",
			Address:                 "127.0.0.1:0",
			GracefulShutdownTimeout: 5 * time.Second,
		}

		service := &gPRCServerService{
			cfg:              *cfg,
			logger:           log.NewNopLogger(),
			enabled:          true,
			startedChan:      make(chan struct{}),
			server:           grpc.NewServer(),
			separateShutdown: true, // DSKit behavior - shutdown delayed
		}

		grpc_health_v1.RegisterHealthServer(service.server, &testHealthServer{})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		serverDone := make(chan error, 1)
		go func() {
			serverDone <- service.Run(ctx)
		}()

		<-service.startedChan

		// Verify server is running
		conn, err := grpc.NewClient(
			service.GetAddress(),
			grpc.WithTransportCredentials(insecure.NewCredentials()),
		)
		require.NoError(t, err)
		defer func() { _ = conn.Close() }()

		healthClient := grpc_health_v1.NewHealthClient(conn)
		_, err = healthClient.Check(context.Background(), &grpc_health_v1.HealthCheckRequest{})
		require.NoError(t, err)

		// Cancel context
		cancel()

		// Wait for Run() to return
		err = <-serverDone
		assert.NoError(t, err)

		// Server should STILL be running - connections should work
		checkCtx, checkCancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer checkCancel()
		_, err = healthClient.Check(checkCtx, &grpc_health_v1.HealthCheckRequest{})
		assert.NoError(t, err, "Server should still be running after Run() returns with separateShutdown=true")

		// Now explicitly call shutdown
		service.shutdown()

		// Now server should be stopped
		checkCtx2, checkCancel2 := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer checkCancel2()
		_, err = healthClient.Check(checkCtx2, &grpc_health_v1.HealthCheckRequest{})
		assert.Error(t, err, "Server should be stopped after explicit shutdown() call")
	})
}

func TestIsDisabled(t *testing.T) {
	tests := []struct {
		name    string
		enabled bool
		want    bool
	}{
		{
			name:    "enabled service",
			enabled: true,
			want:    false,
		},
		{
			name:    "disabled service",
			enabled: false,
			want:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &gPRCServerService{
				enabled: tt.enabled,
			}
			assert.Equal(t, tt.want, service.IsDisabled())
		})
	}
}

// testHealthServer implements a simple health check server for testing
type testHealthServer struct {
	grpc_health_v1.UnimplementedHealthServer
}

func (h *testHealthServer) Check(ctx context.Context, req *grpc_health_v1.HealthCheckRequest) (*grpc_health_v1.HealthCheckResponse, error) {
	return &grpc_health_v1.HealthCheckResponse{
		Status: grpc_health_v1.HealthCheckResponse_SERVING,
	}, nil
}

func (h *testHealthServer) Watch(req *grpc_health_v1.HealthCheckRequest, stream grpc_health_v1.Health_WatchServer) error {
	// Send initial status
	if err := stream.Send(&grpc_health_v1.HealthCheckResponse{
		Status: grpc_health_v1.HealthCheckResponse_SERVING,
	}); err != nil {
		return err
	}

	// Block until context is cancelled (simulates long-running stream)
	<-stream.Context().Done()
	return stream.Context().Err()
}

// BenchmarkGracefulShutdown benchmarks the graceful shutdown process
func BenchmarkGracefulShutdown(b *testing.B) {
	for range b.N {
		cfg := &setting.GRPCServerSettings{
			Network:                 "tcp",
			Address:                 "127.0.0.1:0",
			GracefulShutdownTimeout: 5 * time.Second,
		}

		service := &gPRCServerService{
			cfg:         *cfg,
			logger:      log.NewNopLogger(),
			enabled:     true,
			startedChan: make(chan struct{}),
			server:      grpc.NewServer(),
		}

		grpc_health_v1.RegisterHealthServer(service.server, &testHealthServer{})

		ctx, cancel := context.WithCancel(context.Background())
		serverDone := make(chan error, 1)

		go func() {
			serverDone <- service.Run(ctx)
		}()

		<-service.startedChan
		cancel()
		<-serverDone
	}
}

func TestRunUsesProvidedListener(t *testing.T) {
	// Reserve a port and hand the live listener to the server, mirroring how the
	// integration test harness avoids a close/re-bind race on the reserved port.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	reservedAddr := listener.Addr().String()

	service := &gPRCServerService{
		cfg: setting.GRPCServerSettings{
			Network:                 "tcp",
			Address:                 "127.0.0.1:0",
			GracefulShutdownTimeout: 5 * time.Second,
		},
		logger:      log.NewNopLogger(),
		enabled:     true,
		startedChan: make(chan struct{}),
		server:      grpc.NewServer(),
		listener:    listener,
	}
	grpc_health_v1.RegisterHealthServer(service.server, &testHealthServer{})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	serverDone := make(chan error, 1)
	go func() {
		serverDone <- service.Run(ctx)
	}()

	<-service.startedChan

	// The server must serve on the reserved listener, not dial cfg.Address.
	assert.Equal(t, reservedAddr, service.GetAddress())

	conn, err := grpc.NewClient(reservedAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	_, err = grpc_health_v1.NewHealthClient(conn).Check(context.Background(), &grpc_health_v1.HealthCheckRequest{})
	require.NoError(t, err)

	cancel()
	require.NoError(t, <-serverDone)
}
