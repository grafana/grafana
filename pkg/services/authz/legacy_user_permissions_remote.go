package authz

import (
	"context"
	"time"

	"github.com/grafana/authlib/types"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/trace"

	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
	"github.com/grafana/grafana/pkg/setting"
)

// timeoutLegacyUserPermissionsClient applies the client timeout to the
// enumeration stream. The timeout interceptor covers only unary calls.
type timeoutLegacyUserPermissionsClient struct {
	legacyclient.LegacyUserPermissionsClient
	timeout time.Duration
}

func (c timeoutLegacyUserPermissionsClient) LegacyGetUserPermissions(ctx context.Context, caller types.AuthInfo, req legacyclient.LegacyGetUserPermissionsRequest) (legacyclient.LegacyGetUserPermissionsResponse, error) {
	if deadline, ok := ctx.Deadline(); c.timeout > 0 && (!ok || time.Until(deadline) > c.timeout) {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	return c.LegacyUserPermissionsClient.LegacyGetUserPermissions(ctx, caller, req)
}

func newRemoteLegacyUserPermissionsClient(client *legacyclient.LegacyClient, timeout time.Duration) legacyclient.LegacyUserPermissionsClient {
	if timeout <= 0 {
		return client
	}
	return timeoutLegacyUserPermissionsClient{LegacyUserPermissionsClient: client, timeout: timeout}
}

// configureRemoteLegacyUserPermissionsClient gives Access Control the remote
// enumeration client. The authz.legacyUserPermissionsRemote flag selects it per
// request.
func configureRemoteLegacyUserPermissionsClient(service accesscontrol.Service, remote legacyclient.LegacyUserPermissionsClient) error {
	setter, ok := service.(legacyclient.RemoteLegacyUserPermissionsClientSetter)
	if !ok {
		// Enterprise implements the setter in a separate repository. A missing
		// setter keeps the embedded client, so the flag has no effect.
		return nil
	}
	return setter.SetRemoteLegacyUserPermissionsClient(remote)
}

// remoteLegacyUserPermissionsClient returns the client for remote enumeration.
// legacy_user_permissions_remote_address selects a connection that only
// enumeration uses, so inproc mode can keep Check and List in process. Without
// it, the result is fallback: the RBAC connection in cloud mode, nil in inproc mode.
func remoteLegacyUserPermissionsClient(cfg *setting.Cfg, tracer trace.Tracer, reg prometheus.Registerer, fallback legacyclient.LegacyUserPermissionsClient) (legacyclient.LegacyUserPermissionsClient, error) {
	settings, err := readLegacyUserPermissionsClientSettings(cfg)
	if err != nil {
		return nil, err
	}
	if settings.remoteAddress == "" {
		return fallback, nil
	}
	conn, err := newRemoteAuthzConn(settings, reg, "authz_server_legacy_user_permissions_client_request_duration_seconds")
	if err != nil {
		return nil, err
	}
	client := legacyclient.NewLegacyClient(conn, legacyclient.WithLegacyTracerClientOption(tracer))
	return newRemoteLegacyUserPermissionsClient(client, settings.grpcClientTimeout), nil
}
