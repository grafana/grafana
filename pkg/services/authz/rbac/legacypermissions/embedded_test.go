package legacypermissions

import (
	"context"
	"testing"

	"github.com/fullstorydev/grpchan/inprocgrpc"
	"github.com/grafana/authlib/types"
	"github.com/open-feature/go-sdk/openfeature"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
	authzv1 "github.com/grafana/grafana/pkg/services/authz/proto/v1"
	"github.com/grafana/grafana/pkg/setting"
)

func TestLegacyHandlerRejectsUntrustedTransport(t *testing.T) {
	channel := &inprocgrpc.Channel{}
	authzv1.RegisterLegacyAuthzServiceServer(channel, &embeddedServer{guard: new(int)})
	ctx := types.WithAuthInfo(t.Context(), LegacyPermissionCaller("*"))
	//nolint:staticcheck // Exercise the deprecated RPC's private-transport guard.
	stream, err := authzv1.NewLegacyAuthzServiceClient(channel).LegacyGetUserPermissions(ctx, &authzv1.LegacyGetUserPermissionsRequest{
		Namespace: "default", Identity: &authzv1.LegacyPermissionIdentity{Type: "user", Uid: "one"},
	})
	if err == nil {
		_, err = stream.Recv()
	}
	require.Equal(t, codes.PermissionDenied, status.Code(err))
}

func TestEmbeddedClientBindsLegacyCheck(t *testing.T) {
	client := NewEmbeddedClient(nil, setting.NewCfg())
	req := legacyclient.LegacyCheckRequest{Namespace: "org-1", Subject: "user:one", Evaluator: accesscontrol.EvalPermission("users:read")}
	_, err := client.LegacyCheck(t.Context(), req)
	require.Equal(t, codes.Unavailable, status.Code(err))

	bound, err := BindEmbeddedLegacyCheck(client, func(ctx context.Context, request *authzv1.LegacyCheckRequest) (*authzv1.LegacyCheckResponse, error) {
		if request.GetNamespace() != "org-1" {
			return nil, status.Error(codes.InvalidArgument, "unexpected namespace")
		}
		if openfeature.TransactionContext(ctx).TargetingKey() != "targeted" {
			return nil, status.Error(codes.InvalidArgument, "request targeting was lost")
		}
		return &authzv1.LegacyCheckResponse{Allowed: true}, nil
	})
	require.NoError(t, err)
	require.Same(t, client, bound)
	ctx := openfeature.WithTransactionContext(t.Context(), openfeature.NewEvaluationContext("targeted", nil))
	allowed, err := bound.LegacyCheck(ctx, req)
	require.NoError(t, err)
	require.True(t, allowed)
	_, err = BindEmbeddedLegacyCheck(client, func(context.Context, *authzv1.LegacyCheckRequest) (*authzv1.LegacyCheckResponse, error) {
		return &authzv1.LegacyCheckResponse{}, nil
	})
	require.ErrorContains(t, err, "already configured")
}

func TestEmbeddedClientPreparesLegacyCheckBeforeBackgroundCall(t *testing.T) {
	client := NewEmbeddedClient(nil, setting.NewCfg())
	var received *authzv1.LegacyCheckRequest
	bound, err := BindEmbeddedLegacyCheck(client, func(_ context.Context, request *authzv1.LegacyCheckRequest) (*authzv1.LegacyCheckResponse, error) {
		received = request
		return &authzv1.LegacyCheckResponse{Allowed: true}, nil
	})
	require.NoError(t, err)

	preparer, ok := bound.(interface {
		PrepareLegacyCheck(legacyclient.LegacyCheckRequest) (func(context.Context) (bool, error), error)
	})
	require.True(t, ok)
	scopes := []string{"folders:uid:allowed"}
	call, err := preparer.PrepareLegacyCheck(legacyclient.LegacyCheckRequest{
		Namespace: "org-1", Subject: "user:one", Evaluator: accesscontrol.EvalPermission("folders:read", scopes...),
	})
	require.NoError(t, err)
	scopes[0] = "folders:uid:changed"

	allowed, err := call(t.Context())
	require.NoError(t, err)
	require.True(t, allowed)
	expected, err := accesscontrol.ToLegacyExpression(accesscontrol.EvalPermission("folders:read", "folders:uid:allowed"))
	require.NoError(t, err)
	require.True(t, proto.Equal(expected, received.GetExpression()))
}

func TestEmbeddedLegacyCheckRejectsUntrustedTransport(t *testing.T) {
	server := &embeddedServer{guard: new(int)}
	_, err := server.LegacyCheck(t.Context(), &authzv1.LegacyCheckRequest{})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
}

func TestEmbeddedLegacyRejectsContradictoryScope(t *testing.T) {
	guard := new(int)
	server := &embeddedServer{guard: guard, cfg: setting.NewCfg()}
	// Bypass client preflight, but provide the trusted transport context, so
	// this asserts the handler's own scope validation before any loader access.
	stream := embeddedStream{ctx: context.WithValue(t.Context(), embeddedCallKey{}, guard)}
	err := server.LegacyGetUserPermissions(&authzv1.LegacyGetUserPermissionsRequest{
		Namespace: "default", GlobalOrg: true, NoOrgMembership: true,
		Identity: &authzv1.LegacyPermissionIdentity{Type: "user", Uid: "seven"},
	}, &grpc.GenericServerStream[authzv1.LegacyGetUserPermissionsRequest, authzv1.LegacyGetUserPermissionsResponse]{ServerStream: stream})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestEmbeddedLegacyNamespaceValidation(t *testing.T) {
	for _, tc := range []struct{ name, stack, namespace string }{
		{"wrong stack", "12", "stacks-13"},
		{"org alias on cloud", "12", "default"},
		{"stack on self managed", "", "stacks-12"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := setting.NewCfg()
			cfg.StackID = tc.stack
			client := NewEmbeddedClient(nil, cfg) // Rejection must happen before any load.
			for _, evaluation := range []struct{ global, noOrgMembership bool }{{}, {global: true}, {noOrgMembership: true}} {
				result, err := client.LegacyGetUserPermissions(t.Context(), LegacyPermissionCaller("*"), legacyclient.LegacyGetUserPermissionsRequest{
					Namespace: tc.namespace, GlobalOrg: evaluation.global, NoOrgMembership: evaluation.noOrgMembership, Identity: legacyclient.LegacyPermissionIdentity{Type: types.TypeUser, UID: "one"},
				})
				require.Equal(t, codes.PermissionDenied, status.Code(err))
				require.Empty(t, result.Permissions)
			}
		})
	}
}
