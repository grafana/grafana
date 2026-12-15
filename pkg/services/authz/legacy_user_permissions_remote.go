package authz

import (
	"context"
	"time"

	"github.com/grafana/authlib/types"

	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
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
