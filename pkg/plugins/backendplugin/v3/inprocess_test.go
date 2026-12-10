package v3

import (
	"context"
	"testing"

	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	pluginv3 "github.com/grafana/grafana-app-sdk/plugin/genproto/grafana/plugin/v3"
	"github.com/grafana/grafana-app-sdk/plugin/grpcplugin"
)

func TestInProcessClientAuthenticatesCalls(t *testing.T) {
	client, stop, err := NewInProcessClient(grpcplugin.ServeOpts{
		ConversionServer: inProcessConversionServer{},
		Authenticator:    inProcessTestAuthenticator{},
	})
	require.NoError(t, err)
	t.Cleanup(stop)

	req := &pluginv3.ConvertObjectsRequest{}
	req.SetTarget(pluginv3.GroupVersionKind_builder{Group: new("test.grafana.app")}.Build())
	req.SetNamespace("default")
	ctx := metadata.AppendToOutgoingContext(t.Context(), "x-access-token", "test-token")
	resp, err := client.ConvertObjects(ctx, req)
	require.NoError(t, err)
	require.Equal(t, "default", resp.GetUid())

	_, err = client.ConvertObjects(t.Context(), req)
	require.Equal(t, codes.Unauthenticated, status.Code(err))
}

type inProcessTestAuthenticator struct{}

func (inProcessTestAuthenticator) Authenticate(ctx context.Context, p authn.TokenProvider) (types.AuthInfo, error) {
	if token, ok := p.AccessToken(ctx); !ok || token != "test-token" {
		return nil, authn.ErrMissingRequiredToken
	}
	return authn.NewAccessTokenAuthInfo(authn.Claims[authn.AccessTokenClaims]{
		Claims: jwt.Claims{Subject: "access-policy:test", Audience: jwt.Audience{"test.grafana.app"}},
		Rest:   authn.AccessTokenClaims{Namespace: "default"},
	}), nil
}

type inProcessConversionServer struct {
	pluginv3.UnimplementedConversionServiceServer
}

func (inProcessConversionServer) ConvertObjects(ctx context.Context, _ *pluginv3.ConvertObjectsRequest) (*pluginv3.ConvertObjectsResponse, error) {
	info, _ := types.AuthInfoFrom(ctx)
	if info == nil {
		return nil, status.Error(codes.Internal, "caller identity missing")
	}
	resp := &pluginv3.ConvertObjectsResponse{}
	resp.SetUid(info.GetNamespace())
	return resp, nil
}
