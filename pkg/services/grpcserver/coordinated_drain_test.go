package grpcserver

import (
	"context"
	"io"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/dskit/services"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	"golang.org/x/net/http2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/resolver"
	"google.golang.org/grpc/resolver/manual"
	"google.golang.org/grpc/test/bufconn"

	pluginv3 "github.com/grafana/grafana-app-sdk/plugin/genproto/grafana/plugin/v3"
	"github.com/grafana/grafana/pkg/setting"
)

func TestCoordinatedDrainMovesNewStreams(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		primary, primaryListener := newCoordinatedDrainTestService(t)
		secondary, secondaryListener := newCoordinatedDrainTestService(t)
		finish := make(chan struct{})
		pluginv3.RegisterRouteServiceServer(primary.GetServer(), drainRouteServer{name: "primary", finish: finish})
		pluginv3.RegisterRouteServiceServer(secondary.GetServer(), drainRouteServer{name: "secondary"})
		require.NoError(t, services.StartAndAwaitRunning(ctx, primary))
		require.NoError(t, services.StartAndAwaitRunning(ctx, secondary))

		r := manual.NewBuilderWithScheme("test")
		r.InitialState(resolver.State{Addresses: []resolver.Address{{Addr: "primary"}, {Addr: "secondary"}}})
		conn, err := grpc.NewClient("test:///routes", grpc.WithResolvers(r), grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithContextDialer(func(ctx context.Context, addr string) (net.Conn, error) {
				if addr == "primary" {
					return primaryListener.DialContext(ctx)
				}
				return secondaryListener.DialContext(ctx)
			}))
		require.NoError(t, err)
		defer func() { require.NoError(t, conn.Close()) }()
		client := pluginv3.NewRouteServiceClient(conn)
		first, err := client.CallRoute(ctx, &pluginv3.CallRouteRequest{})
		require.NoError(t, err)
		resp, err := first.Recv()
		require.NoError(t, err)
		require.Equal(t, "primary", string(resp.GetBody()))

		drained := make(chan struct{})
		go func() {
			primary.DrainWithContext(ctx)
			close(drained)
		}()
		synctest.Wait()
		secondCtx, cancelSecond := context.WithCancel(ctx)
		cancelSecond()
		secondDrain := make(chan struct{})
		go func() {
			primary.DrainWithContext(secondCtx)
			close(secondDrain)
		}()
		synctest.Wait()
		select {
		case <-drained:
			t.Fatal("drain returned with an active stream")
		case <-secondDrain:
			t.Fatal("second drain returned before the first finished")
		default:
		}

		next, err := client.CallRoute(ctx, &pluginv3.CallRouteRequest{}, grpc.WaitForReady(true))
		require.NoError(t, err)
		resp, err = next.Recv()
		require.NoError(t, err)
		require.Equal(t, "secondary", string(resp.GetBody()))
		_, err = next.Recv()
		require.ErrorIs(t, err, io.EOF)

		close(finish)
		resp, err = first.Recv()
		require.NoError(t, err)
		require.Equal(t, "primary", string(resp.GetBody()))
		_, err = first.Recv()
		require.ErrorIs(t, err, io.EOF)
		select {
		case <-drained:
		case <-ctx.Done():
			t.Fatal("drain did not return after the stream finished")
		}
		select {
		case <-secondDrain:
		case <-ctx.Done():
			t.Fatal("second drain did not return after the stream finished")
		}
		require.NoError(t, services.StopAndAwaitTerminated(ctx, primary))
	})
}

func TestDrainBoundsPendingHandshakeOnlyWithOptIn(t *testing.T) {
	for _, tt := range []struct {
		name        string
		coordinated bool
		want        time.Duration
	}{
		{name: "coordinated", coordinated: true, want: drainHandshakeTimeout},
		{name: "default", want: 120 * time.Second},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				listener := bufconn.Listen(64 << 10)
				svc := newDrainTestService(t, listener, tt.coordinated)
				require.NoError(t, services.StartAndAwaitRunning(ctx, svc))
				raw, err := listener.DialContext(ctx)
				require.NoError(t, err)
				defer func() { require.NoError(t, raw.Close()) }()

				frame, err := http2.NewFramer(raw, raw).ReadFrame()
				require.NoError(t, err)
				require.IsType(t, &http2.SettingsFrame{}, frame)

				start := time.Now()
				if tt.coordinated {
					svc.DrainWithContext(ctx)
					require.NoError(t, ctx.Err())
				} else {
					svc.Drain()
				}
				require.Equal(t, tt.want, time.Since(start))
				_, err = listener.DialContext(t.Context())
				require.Error(t, err)
			})
		})
	}
}

func TestCoordinatedDrainForcesStopAtDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		svc, listener := newCoordinatedDrainTestService(t)
		require.NoError(t, services.StartAndAwaitRunning(t.Context(), svc))
		conn, err := grpc.NewClient("passthrough:///grpc", grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
				return listener.DialContext(ctx)
			}))
		require.NoError(t, err)
		defer func() { require.NoError(t, conn.Close()) }()
		watch, err := grpc_health_v1.NewHealthClient(conn).Watch(t.Context(), &grpc_health_v1.HealthCheckRequest{})
		require.NoError(t, err)
		_, err = watch.Recv()
		require.NoError(t, err)

		const timeout = 5 * time.Second
		ctx, cancel := context.WithTimeout(t.Context(), timeout)
		defer cancel()
		start := time.Now()
		svc.DrainWithContext(ctx)
		require.Equal(t, timeout, time.Since(start))
		for err == nil {
			_, err = watch.Recv()
		}
		require.NotErrorIs(t, err, io.EOF)
	})
}

func TestCoordinatedDrainBeforeServe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		svc, listener := newCoordinatedDrainTestService(t)
		svc.DrainWithContext(t.Context())
		require.NoError(t, services.StartAndAwaitRunning(t.Context(), svc))
		synctest.Wait()

		_, err := listener.DialContext(t.Context())
		require.Error(t, err)
		require.NoError(t, services.StopAndAwaitTerminated(t.Context(), svc))
	})
}

func TestCoordinatedDrainBeforeBind(t *testing.T) {
	cfg := setting.NewCfg()
	cfg.GRPCServer.Network = "invalid-network"
	svc, err := ProvideDSKitServiceWithCoordinatedDrain(cfg, noop.NewTracerProvider().Tracer(""), withFreshServerMetrics(t), "grpc")
	require.NoError(t, err)
	svc.DrainWithContext(t.Context())
	require.NoError(t, services.StartAndAwaitRunning(t.Context(), svc))
	require.Empty(t, svc.GetAddress())
	require.NoError(t, services.StopAndAwaitTerminated(t.Context(), svc))
}

func TestLegacyDrainBeforeServeReportsStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		listener := bufconn.Listen(64 << 10)
		defer func() { require.NoError(t, listener.Close()) }()
		cfg := setting.NewCfg()
		cfg.GRPCServer.GracefulShutdownTimeout = 10 * time.Second
		svc, err := ProvideDSKitServiceWithListener(cfg, noop.NewTracerProvider().Tracer(""), withFreshServerMetrics(t), "grpc", listener)
		require.NoError(t, err)
		svc.Drain()
		require.NoError(t, svc.StartAsync(t.Context()))
		require.ErrorIs(t, svc.AwaitTerminated(t.Context()), grpc.ErrServerStopped)
	})
}

func newCoordinatedDrainTestService(t *testing.T) (*DSKitService, *bufconn.Listener) {
	t.Helper()
	listener := bufconn.Listen(64 << 10)
	return newDrainTestService(t, listener, true), listener
}

func newDrainTestService(t *testing.T, listener *bufconn.Listener, coordinated bool) *DSKitService {
	t.Helper()
	t.Cleanup(func() { require.NoError(t, listener.Close()) })
	cfg := setting.NewCfg()
	cfg.GRPCServer.GracefulShutdownTimeout = 10 * time.Second
	svc, err := provideDSKitService(cfg, noop.NewTracerProvider().Tracer(""), withFreshServerMetrics(t), "grpc", listener, coordinated)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 15*time.Second)
		defer cancel()
		require.NoError(t, services.StopAndAwaitTerminated(ctx, svc))
	})
	return svc
}

type drainRouteServer struct {
	pluginv3.UnimplementedRouteServiceServer
	name   string
	finish <-chan struct{}
}

func (s drainRouteServer) CallRoute(_ *pluginv3.CallRouteRequest, stream grpc.ServerStreamingServer[pluginv3.CallRouteResponse]) error {
	resp := &pluginv3.CallRouteResponse{}
	resp.SetBody([]byte(s.name))
	if err := stream.Send(resp); err != nil || s.finish == nil {
		return err
	}
	select {
	case <-s.finish:
		return stream.Send(resp)
	case <-stream.Context().Done():
		return stream.Context().Err()
	}
}
