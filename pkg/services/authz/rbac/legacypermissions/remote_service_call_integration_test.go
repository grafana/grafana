package legacypermissions_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"net"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	authn "github.com/grafana/authlib/authn"
	authcache "github.com/grafana/authlib/cache"
	"github.com/grafana/authlib/grpcutils"
	"github.com/grafana/authlib/types"
	grpcAuth "github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/auth"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	authzv1 "github.com/grafana/grafana/pkg/services/authz/proto/v1"
	"github.com/grafana/grafana/pkg/services/authz/rbac/legacypermissions"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/util/testutil"
)

// TestIntegrationRemoteLegacyPermissionsRequiresServiceCall uses the production
// token authenticator. A token that acts on behalf of a user must not choose
// the target identity in the request body.
func TestIntegrationRemoteLegacyPermissionsRequiresServiceCall(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	sql := db.NewTestStore(t)
	seedRemoteIdentity(t, sql)
	loader := legacypermissions.NewEnforcedLoader(legacysql.NewDatabaseProvider(sql), resourcepermissions.NewActionSetService(),
		authcache.NewLocalCache(authcache.Config{}), loaderConfig(true), nil, nil)

	listener := bufconn.Listen(1024 * 1024)
	authenticate := grpcutils.NewUnsafeAuthenticator(noop.NewTracerProvider().Tracer(""))
	server := grpc.NewServer(grpc.StreamInterceptor(grpcAuth.StreamServerInterceptor(authenticate)))
	authzv1.RegisterLegacyAuthzServiceServer(server, &remoteIntegrationServer{handler: legacypermissions.NewRemoteServer(loader, nil, tracing.InitializeTracerForTest())})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///remote-test",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	client := authzv1.NewLegacyAuthzServiceClient(conn)

	const grant = "authz.grafana.app/userpermissions:get"
	userIDToken := signTestToken(t, authn.TokenTypeID, authn.IDTokenClaims{Namespace: "stacks-1", Type: types.TypeUser, Identifier: "other-user"})
	for _, tc := range []struct {
		name        string
		permissions []string
		delegated   []string
		idToken     string
		code        codes.Code
	}{
		{name: "service call", permissions: []string{grant}, code: codes.OK},
		{name: "delegated grant on behalf of a user", delegated: []string{grant}, idToken: userIDToken, code: codes.PermissionDenied},
		{name: "service and delegated grant on behalf of a user", permissions: []string{grant}, delegated: []string{grant}, idToken: userIDToken, code: codes.PermissionDenied},
		{name: "service grant on behalf of a user", permissions: []string{grant}, idToken: userIDToken, code: codes.PermissionDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			accessToken := signTestToken(t, authn.TokenTypeAccess, authn.AccessTokenClaims{Namespace: "stacks-1", Permissions: tc.permissions, DelegatedPermissions: tc.delegated})
			md := metadata.Pairs("X-Access-Token", accessToken)
			if tc.idToken != "" {
				md.Set("X-Id-Token", tc.idToken)
			}
			id := int64(7)
			req := &authzv1.LegacyGetUserPermissionsRequest{Namespace: "stacks-1", Identity: &authzv1.LegacyPermissionIdentity{Type: "user", Uid: "user-7", InternalId: &id}}
			//nolint:staticcheck // Exercise the transitional RPC directly, without its wrapper client.
			stream, err := client.LegacyGetUserPermissions(metadata.NewOutgoingContext(t.Context(), md), req)
			require.NoError(t, err)
			_, err = stream.Recv()
			require.Equal(t, tc.code, status.Code(err), "error: %v", err)
		})
	}
}

func signTestToken[T any](t *testing.T, typ authn.TokenType, rest T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: key},
		(&jose.SignerOptions{}).WithHeader(jose.HeaderKey("typ"), typ))
	require.NoError(t, err)
	now := time.Now()
	token, err := jwt.Signed(signer).Claims(jwt.Claims{
		Subject:  "access-policy:test",
		IssuedAt: jwt.NewNumericDate(now),
		Expiry:   jwt.NewNumericDate(now.Add(time.Hour)),
	}).Claims(rest).Serialize()
	require.NoError(t, err)
	return token
}
