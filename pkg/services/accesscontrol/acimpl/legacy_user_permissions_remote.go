package acimpl

import (
	"context"
	"errors"

	"github.com/grafana/authlib/types"
	"github.com/open-feature/go-sdk/openfeature"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
	"github.com/grafana/grafana/pkg/services/authz/rbac/legacypermissions"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/sqlstore"
)

func LegacyUserPermissionsRemoteEnabled(ctx context.Context) bool {
	return openfeature.NewDefaultClient().Boolean(ctx, featuremgmt.FlagAuthzLegacyUserPermissionsRemote, false, openfeature.TransactionContext(ctx))
}

var (
	_ legacyclient.LegacyUserPermissionsClient             = (*LegacyUserPermissionsRouter)(nil)
	_ legacyclient.RemoteLegacyUserPermissionsClientSetter = (*Service)(nil)
	_ legacypermissions.EmbeddedLegacyCheckClientBinder    = (*Service)(nil)
)

// BindEmbeddedLegacyCheck completes the private legacy client during AuthZ startup.
func (s *Service) BindEmbeddedLegacyCheck(handler legacypermissions.EmbeddedLegacyCheckHandler) (legacyclient.LegacyUserPermissionsClient, error) {
	return legacypermissions.BindEmbeddedLegacyCheck(s.legacyClient, handler)
}

// LegacyUserPermissionsRouter sends permission enumeration to the remote AuthZ
// service when authz.legacyUserPermissionsRemote is enabled for the request.
// Search always uses the embedded client, because the remote service does not
// implement it. Check uses the embedded client. A remote
// enumeration error is returned as is: there is no embedded fallback.
type LegacyUserPermissionsRouter struct {
	embedded legacyclient.LegacyUserPermissionsClient
	remote   legacyclient.LegacyUserPermissionsClient
}

func (r *LegacyUserPermissionsRouter) LegacyCheck(ctx context.Context, req legacyclient.LegacyCheckRequest) (bool, error) {
	return r.embedded.LegacyCheck(ctx, req)
}

func NewLegacyUserPermissionsRouter(embedded, remote legacyclient.LegacyUserPermissionsClient) (*LegacyUserPermissionsRouter, error) {
	if embedded == nil {
		return nil, errors.New("embedded legacy AuthZ client is not configured")
	}
	if remote == nil {
		return nil, errors.New("remote legacy AuthZ client is not configured")
	}
	return &LegacyUserPermissionsRouter{embedded: embedded, remote: remote}, nil
}

const (
	legacyDestinationEmbedded = "embedded"
	legacyDestinationRemote   = "remote"
)

// forContext selects the destination with the flag context of the request.
// Shadow calls run with a detached context, so callers must select before they
// schedule a shadow call.
func (r *LegacyUserPermissionsRouter) forContext(ctx context.Context) (legacyclient.LegacyUserPermissionsClient, string) {
	destination, client := legacyDestinationEmbedded, r.embedded
	// The remote service cannot read the caller's uncommitted transaction.
	inTransaction := false
	if session, ok := ctx.Value(sqlstore.ContextSessionKey{}).(*sqlstore.DBSession); ok && session != nil {
		inTransaction = true
	}
	if !inTransaction && LegacyUserPermissionsRemoteEnabled(ctx) {
		destination, client = legacyDestinationRemote, r.remote
	}
	trace.SpanFromContext(ctx).SetAttributes(
		attribute.String("legacy_user_permissions.destination", destination),
		attribute.Bool("legacy_user_permissions.in_transaction", inTransaction),
	)
	return client, destination
}

func (r *LegacyUserPermissionsRouter) LegacyGetUserPermissions(ctx context.Context, caller types.AuthInfo, req legacyclient.LegacyGetUserPermissionsRequest) (legacyclient.LegacyGetUserPermissionsResponse, error) {
	client, _ := r.forContext(ctx)
	return client.LegacyGetUserPermissions(ctx, caller, req)
}

func (r *LegacyUserPermissionsRouter) LegacySearchUsersPermissions(ctx context.Context, caller types.AuthInfo, req legacyclient.LegacySearchUsersPermissionsRequest) (legacyclient.LegacySearchUsersPermissionsResponse, error) {
	return r.embedded.LegacySearchUsersPermissions(ctx, caller, req)
}

// resolveLegacyUserPermissionsClient selects the router destination in the
// request context. Other clients are embedded and are returned unchanged.
func resolveLegacyUserPermissionsClient(ctx context.Context, client legacyclient.LegacyUserPermissionsClient) (legacyclient.LegacyUserPermissionsClient, string) {
	if router, ok := client.(*LegacyUserPermissionsRouter); ok {
		return router.forContext(ctx)
	}
	return client, legacyDestinationEmbedded
}

// SetRemoteLegacyUserPermissionsClient routes enumeration to the remote client
// when the flag is enabled. Call it during startup, before the service is used.
func (s *Service) SetRemoteLegacyUserPermissionsClient(remote legacyclient.LegacyUserPermissionsClient) error {
	router, err := NewLegacyUserPermissionsRouter(s.legacyClient, remote)
	if err != nil {
		return err
	}
	s.legacyClient = router
	return nil
}
