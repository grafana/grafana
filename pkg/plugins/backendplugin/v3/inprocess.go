package v3

import (
	"context"
	"errors"
	"fmt"
	"net"

	"github.com/grafana/grafana-plugin-sdk-go/backend/auth"
	"github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	clientv3 "github.com/grafana/grafana-app-sdk/plugin/client/v3"
	appgrpcplugin "github.com/grafana/grafana-app-sdk/plugin/grpcplugin"

	"github.com/grafana/grafana/pkg/plugins/log"
)

const inProcessBufferSize = 1 << 20

var inProcessLogger = log.New("plugins.v3.inprocess")

// NewInProcessClient serves the v3 services in opts from this process, and
// returns the client for them with the function that stops the server. A
// server held for the life of the process need not be stopped.
//
// Requests go through an in-memory gRPC connection. The plugin SDK's
// interceptors use opts.Authenticator to verify the access token so the app's
// kube client can act as the caller. The server requires an authenticator
// unless opts.InsecureSkipAuthentication is set for local development.
func NewInProcessClient(opts appgrpcplugin.ServeOpts) (clientv3.Client, func(), error) {
	authenticator := auth.NewRequestAuthenticator(auth.Settings{
		Authenticator:              opts.Authenticator,
		InsecureSkipAuthentication: opts.InsecureSkipAuthentication,
	})
	server := grpc.NewServer(
		grpc.UnaryInterceptor(authenticator.UnaryServerInterceptor()),
		grpc.StreamInterceptor(authenticator.StreamServerInterceptor()),
	)
	for key, p := range opts.PluginSet() {
		gp, ok := p.(plugin.GRPCPlugin)
		if !ok {
			return nil, nil, fmt.Errorf("v3 service %q cannot be served over gRPC", key)
		}
		if err := gp.GRPCServer(nil, server); err != nil {
			return nil, nil, fmt.Errorf("registering v3 service %q: %w", key, err)
		}
	}

	lis := bufconn.Listen(inProcessBufferSize)
	go func() {
		// Serve only fails on a listener error, and a bufconn has none.
		if err := server.Serve(lis); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			inProcessLogger.Error("The in-process v3 server stopped", "error", err)
		}
	}()

	conn, err := grpc.NewClient("passthrough:///in-process",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		server.Stop()
		return nil, nil, fmt.Errorf("connecting to the in-process v3 server: %w", err)
	}
	client, err := appgrpcplugin.NewClientV3FromConn(conn, appgrpcplugin.ClientV3Options{})
	if err != nil {
		_ = conn.Close()
		server.Stop()
		return nil, nil, err
	}
	return client, func() {
		_ = conn.Close()
		server.Stop()
	}, nil
}
