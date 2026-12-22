package options

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

func TestStorageOptionsReadLargeResponse(t *testing.T) {
	for _, tc := range []struct {
		name     string
		args     []string
		wantCode codes.Code
	}{
		{name: "default", wantCode: codes.ResourceExhausted},
		{name: "explicit zero", args: []string{"--grpc-client-max-recv-msg-size=0"}, wantCode: codes.ResourceExhausted},
		{name: "configured 100 MiB", args: []string{"--grpc-client-max-recv-msg-size=104857600"}, wantCode: codes.OK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				payload := bytes.Repeat([]byte("x"), 5<<20)
				listener := bufconn.Listen(1024 * 1024)
				t.Cleanup(func() { require.NoError(t, listener.Close()) })
				server := grpc.NewServer()
				resourcepb.RegisterResourceStoreServer(server, &largeResponseStorageServer{value: payload})
				t.Cleanup(server.Stop)
				go func() { _ = server.Serve(listener) }()

				storageOpts := NewStorageOptions()
				flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
				storageOpts.AddFlags(flags)
				require.NoError(t, flags.Parse(tc.args))
				require.Empty(t, storageOpts.Validate())
				opts := storageOpts.buildGrpcDialOptions()
				opts = append(opts, grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
					return listener.DialContext(ctx)
				}))
				conn, err := grpc.NewClient("passthrough:///storage", opts...)
				require.NoError(t, err)
				t.Cleanup(func() { require.NoError(t, conn.Close()) })
				ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
				defer cancel()
				response, err := resourcepb.NewResourceStoreClient(conn).Read(ctx, &resourcepb.ReadRequest{})
				require.Equal(t, tc.wantCode, status.Code(err), "%v", err)
				if tc.wantCode != codes.OK {
					require.Contains(t, err.Error(), "5242885 vs. 4194304")
					return
				}
				require.Equal(t, payload, response.Value)
			})
		})
	}
}

func TestStorageOptionsNegativeMaxRecvMsgSize(t *testing.T) {
	opts := NewStorageOptions()
	flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
	opts.AddFlags(flags)
	require.NoError(t, flags.Parse([]string{"--grpc-client-max-recv-msg-size=-1"}))
	errs := opts.Validate()
	require.Len(t, errs, 1)
	require.EqualError(t, errs[0], "--grpc-client-max-recv-msg-size must be non-negative")
}

type largeResponseStorageServer struct {
	resourcepb.UnimplementedResourceStoreServer
	value []byte
}

func (s *largeResponseStorageServer) Read(context.Context, *resourcepb.ReadRequest) (*resourcepb.ReadResponse, error) {
	return &resourcepb.ReadResponse{Value: s.value}, nil
}

type retryTestStorageServer struct {
	resourcepb.UnimplementedResourceStoreServer
	failure  error
	attempts atomic.Int32
}

func (s *retryTestStorageServer) Update(context.Context, *resourcepb.UpdateRequest) (*resourcepb.UpdateResponse, error) {
	if s.attempts.Add(1) == 1 {
		return nil, s.failure
	}
	return &resourcepb.UpdateResponse{}, nil
}

func TestStorageOptionsRetryCodes(t *testing.T) {
	for _, code := range []codes.Code{codes.Aborted, codes.Unavailable, codes.ResourceExhausted, codes.InvalidArgument} {
		t.Run(code.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				st, err := status.New(code, "failure").WithDetails(&resourcepb.ErrorResult{Code: http.StatusConflict, Message: "conflict"})
				require.NoError(t, err)
				srv := &retryTestStorageServer{failure: st.Err()}
				listener := bufconn.Listen(1024 * 1024)
				t.Cleanup(func() { require.NoError(t, listener.Close()) })
				server := grpc.NewServer()
				resourcepb.RegisterResourceStoreServer(server, srv)
				t.Cleanup(server.Stop)
				go func() { _ = server.Serve(listener) }()

				opts := NewStorageOptions().buildGrpcDialOptions()
				opts = append(opts, grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
					return listener.DialContext(ctx)
				}))
				conn, err := grpc.NewClient("passthrough:///storage", opts...)
				require.NoError(t, err)
				t.Cleanup(func() { require.NoError(t, conn.Close()) })
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				_, err = resourcepb.NewResourceStoreClient(conn).Update(ctx, &resourcepb.UpdateRequest{})
				if code == codes.Unavailable || code == codes.ResourceExhausted {
					require.NoError(t, err)
					require.Equal(t, int32(2), srv.attempts.Load())
				} else {
					require.Equal(t, int32(1), srv.attempts.Load())
					require.Equal(t, st.Proto(), status.Convert(err).Proto())
				}
			})
		})
	}
}

func TestStorageOptions_Validate(t *testing.T) {
	tests := []struct {
		name    string
		Opts    StorageOptions
		wantErr bool
	}{
		{
			name: "with unified storage grpc and no auth token",
			Opts: StorageOptions{
				StorageType: StorageTypeUnifiedGrpc,
			},
			wantErr: true,
		},
		{
			name: "with unified storage grpc and auth info",
			Opts: StorageOptions{
				StorageType:                              StorageTypeUnifiedGrpc,
				Address:                                  "localhost:10000",
				GrpcClientAuthenticationToken:            "1234",
				GrpcClientAuthenticationTokenExchangeURL: "http://localhost:8080",
				GrpcClientAuthenticationTokenNamespace:   "*",
			},
			wantErr: false,
		},
		{
			name: "with secrets manager grpc client and no server address",
			Opts: StorageOptions{
				StorageType:                              StorageTypeUnifiedGrpc,
				Address:                                  "localhost:10000",
				GrpcClientAuthenticationToken:            "1234",
				GrpcClientAuthenticationTokenExchangeURL: "http://localhost:8080",
				GrpcClientAuthenticationTokenNamespace:   "*",
				SecretsManagerGrpcClientEnable:           true,
			},
			wantErr: true,
		},
		{
			name: "with secrets manager grpc client and no server ca file",
			Opts: StorageOptions{
				StorageType:                              StorageTypeUnifiedGrpc,
				Address:                                  "localhost:10000",
				GrpcClientAuthenticationToken:            "1234",
				GrpcClientAuthenticationTokenExchangeURL: "http://localhost:8080",
				GrpcClientAuthenticationTokenNamespace:   "*",
				SecretsManagerGrpcClientEnable:           true,
				SecretsManagerGrpcServerAddress:          "localhost:10000",
				SecretsManagerGrpcServerUseTLS:           true,
			},
			wantErr: true,
		},
		{
			name: "with secrets manager grpc client and server ca file",
			Opts: StorageOptions{
				StorageType:                              StorageTypeUnifiedGrpc,
				Address:                                  "localhost:10000",
				GrpcClientAuthenticationToken:            "1234",
				GrpcClientAuthenticationTokenExchangeURL: "http://localhost:8080",
				GrpcClientAuthenticationTokenNamespace:   "*",
				SecretsManagerGrpcClientEnable:           true,
				SecretsManagerGrpcServerAddress:          "localhost:10000",
				SecretsManagerGrpcServerUseTLS:           true,
				SecretsManagerGrpcServerTLSCAFile:        "ca.crt",
			},
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errs := tt.Opts.Validate()
			if tt.wantErr {
				assert.NotEmpty(t, errs)
				return
			}
			assert.Empty(t, errs)
		})
	}
}

func TestStorageOptionsHealthChecking(t *testing.T) {
	for _, initiallyServing := range []bool{false, true} {
		name := "initially unhealthy"
		if initiallyServing {
			name = "becomes unhealthy"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				listener := bufconn.Listen(1024 * 1024)
				t.Cleanup(func() { require.NoError(t, listener.Close()) })
				server := grpc.NewServer()
				t.Cleanup(server.Stop)
				application := &healthTestStorageServer{}
				resourcepb.RegisterResourceStoreServer(server, application)
				healthServer := health.NewServer()
				if !initiallyServing {
					healthServer.SetServingStatus("", grpc_health_v1.HealthCheckResponse_NOT_SERVING)
				}
				grpc_health_v1.RegisterHealthServer(server, healthServer)
				go func() { _ = server.Serve(listener) }()

				opts := NewStorageOptions().buildGrpcDialOptions()
				opts = append(opts, grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
					return listener.DialContext(ctx)
				}))
				conn, err := grpc.NewClient("passthrough:///storage", opts...)
				require.NoError(t, err)
				t.Cleanup(func() { require.NoError(t, conn.Close()) })
				client := resourcepb.NewResourceStoreClient(conn)
				read := func() error {
					ctx, cancel := context.WithTimeout(t.Context(), time.Second)
					defer cancel()
					_, err := client.Read(ctx, &resourcepb.ReadRequest{}, grpc.WaitForReady(true))
					return err
				}

				if initiallyServing {
					require.NoError(t, read())
					healthServer.SetServingStatus("", grpc_health_v1.HealthCheckResponse_NOT_SERVING)
					synctest.Wait()
				}

				before := application.calls.Load()
				assert.Equal(t, codes.DeadlineExceeded, status.Code(read()), "requests must wait while the endpoint is NOT_SERVING")
				require.Equal(t, before, application.calls.Load(), "an unhealthy endpoint must not receive application requests")

				healthServer.SetServingStatus("", grpc_health_v1.HealthCheckResponse_SERVING)
				require.NoError(t, read())
				require.Equal(t, before+1, application.calls.Load(), "a recovered endpoint must receive requests again")
			})
		})
	}
}

type healthTestStorageServer struct {
	resourcepb.UnimplementedResourceStoreServer
	calls atomic.Int32
}

func (s *healthTestStorageServer) Read(context.Context, *resourcepb.ReadRequest) (*resourcepb.ReadResponse, error) {
	s.calls.Add(1)
	return &resourcepb.ReadResponse{}, nil
}

func TestStorageOptionsClientRequestDuration(t *testing.T) {
	dial := func(t *testing.T, opts *StorageOptions, srv resourcepb.ResourceStoreServer) resourcepb.ResourceStoreClient {
		listener := bufconn.Listen(1024 * 1024)
		t.Cleanup(func() { require.NoError(t, listener.Close()) })
		server := grpc.NewServer()
		resourcepb.RegisterResourceStoreServer(server, srv)
		t.Cleanup(server.Stop)
		go func() { _ = server.Serve(listener) }()
		dialOpts := append(opts.buildGrpcDialOptions(), grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}))
		conn, err := grpc.NewClient("passthrough:///storage", dialOpts...)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, conn.Close()) })
		return resourcepb.NewResourceStoreClient(conn)
	}

	t.Run("when MetricsRegisterer is set and Update is retried once, resource_server_client_request_duration_seconds has 1 sample with status_code OK", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			reg := prometheus.NewPedanticRegistry()
			opts := NewStorageOptions()
			opts.MetricsRegisterer = reg
			srv := &retryTestStorageServer{failure: status.Error(codes.Unavailable, "unavailable")}
			client := dial(t, opts, srv)

			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			_, err := client.Update(ctx, &resourcepb.UpdateRequest{})
			require.NoError(t, err)
			require.Equal(t, int32(2), srv.attempts.Load())

			require.Equal(t, map[string]uint64{"/resource.ResourceStore/Update OK": 1}, clientRequestDurationCounts(t, reg))
		})
	})

	t.Run("when buildGrpcDialOptions runs twice on one MetricsRegisterer, resource_server_client_request_duration_seconds counts both connections", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			reg := prometheus.NewPedanticRegistry()
			opts := NewStorageOptions()
			opts.MetricsRegisterer = reg
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			for range 2 {
				_, err := dial(t, opts, &healthTestStorageServer{}).Read(ctx, &resourcepb.ReadRequest{})
				require.NoError(t, err)
			}

			require.Equal(t, map[string]uint64{"/resource.ResourceStore/Read OK": 2}, clientRequestDurationCounts(t, reg))
		})
	})
}

func clientRequestDurationCounts(t *testing.T, reg *prometheus.Registry) map[string]uint64 {
	t.Helper()
	families, err := reg.Gather()
	require.NoError(t, err)
	counts := map[string]uint64{}
	for _, family := range families {
		if family.GetName() != "resource_server_client_request_duration_seconds" {
			continue
		}
		for _, m := range family.GetMetric() {
			labels := map[string]string{}
			for _, l := range m.GetLabel() {
				labels[l.GetName()] = l.GetValue()
			}
			counts[labels["operation"]+" "+labels["status_code"]] += m.GetHistogram().GetSampleCount()
		}
	}
	return counts
}
