package legacypermissions_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"io"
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
	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	authzv1 "github.com/grafana/grafana/pkg/services/authz/proto/v1"
	"github.com/grafana/grafana/pkg/services/authz/rbac/legacypermissions"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/util/testutil"
)

// TestIntegrationRemoteLegacyPermissionsCallers uses the production token
// authenticator. A service call chooses the target identity. A call on behalf
// of a user can load only the permissions of the identity in its ID token.
func TestIntegrationRemoteLegacyPermissionsCallers(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	sql := db.NewTestStore(t)
	seedRemoteIdentity(t, sql)
	// User 8 has the numeric UID "7", the same value as user 7's internal ID.
	require.NoError(t, sql.WithDbSession(t.Context(), func(sess *db.Session) error {
		now := time.Now()
		_, err := sess.Insert(&user.User{ID: 8, UID: "7", Login: "numeric-uid", Email: "numeric@example.com", Created: now, Updated: now},
			&org.OrgUser{OrgID: 1, UserID: 8, Role: org.RoleViewer, Created: now, Updated: now})
		return err
	}))
	seedGrant(t, sql, "custom:seven", 1, 7, ac.Permission{Action: "dashboards:read", Scope: "dashboards:uid:seven"})
	seedGrant(t, sql, "custom:eight", 1, 8, ac.Permission{Action: "dashboards:read", Scope: "dashboards:uid:eight"})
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
	idToken := func(typ types.IdentityType, uid string) string {
		return signTestToken(t, authn.TokenTypeID, authn.IDTokenClaims{Namespace: "stacks-1", Type: typ, Identifier: uid})
	}
	seven, internalSeven := &authzv1.LegacyPermissionIdentity{Type: "user", Uid: "user-7"}, int64(7)
	seven.InternalId = &internalSeven
	numeric := &authzv1.LegacyPermissionIdentity{Type: "user", Uid: "7", InternalId: &internalSeven}
	anonymous := &authzv1.LegacyPermissionIdentity{Type: "anonymous"}
	for _, tc := range []struct {
		name        string
		permissions []string
		delegated   []string
		idToken     string
		identity    *authzv1.LegacyPermissionIdentity
		code        codes.Code
		scope       string
		absent      string
	}{
		{name: "service call", permissions: []string{grant}, identity: seven, scope: "dashboards:uid:seven", absent: "dashboards:uid:eight"},
		{name: "service call without the grant", delegated: []string{grant}, identity: seven, code: codes.PermissionDenied},
		{name: "on behalf of the user", delegated: []string{grant}, idToken: idToken(types.TypeUser, "user-7"), identity: seven, scope: "dashboards:uid:seven", absent: "dashboards:uid:eight"},
		{name: "on behalf of another user", delegated: []string{grant}, idToken: idToken(types.TypeUser, "other-user"), identity: seven, code: codes.PermissionDenied},
		{name: "on behalf of another user with both grants", permissions: []string{grant}, delegated: []string{grant}, idToken: idToken(types.TypeUser, "other-user"), identity: seven, code: codes.PermissionDenied},
		{name: "on behalf of the user without the delegated grant", permissions: []string{grant}, idToken: idToken(types.TypeUser, "user-7"), identity: seven, code: codes.PermissionDenied},
		{name: "numeric UID does not select an internal ID", delegated: []string{grant}, idToken: idToken(types.TypeUser, "7"), identity: numeric, scope: "dashboards:uid:eight", absent: "dashboards:uid:seven"},
		{name: "on behalf of an anonymous user", delegated: []string{grant}, idToken: idToken(types.TypeAnonymous, "0"), identity: anonymous},
	} {
		t.Run(tc.name, func(t *testing.T) {
			accessToken := signTestToken(t, authn.TokenTypeAccess, authn.AccessTokenClaims{Namespace: "stacks-1", Permissions: tc.permissions, DelegatedPermissions: tc.delegated})
			md := metadata.Pairs("X-Access-Token", accessToken)
			if tc.idToken != "" {
				md.Set("X-Id-Token", tc.idToken)
			}
			req := &authzv1.LegacyGetUserPermissionsRequest{Namespace: "stacks-1", Identity: tc.identity}
			//nolint:staticcheck // Exercise the transitional RPC directly, without its wrapper client.
			stream, err := client.LegacyGetUserPermissions(metadata.NewOutgoingContext(t.Context(), md), req)
			require.NoError(t, err)
			var scopes []string
			for {
				chunk, err := stream.Recv()
				if errors.Is(err, io.EOF) {
					break
				}
				require.Equal(t, tc.code, status.Code(err), "error: %v", err)
				if err != nil {
					return
				}
				for _, p := range chunk.Permissions {
					scopes = append(scopes, p.Scope)
				}
			}
			require.Equal(t, codes.OK, tc.code, "the call succeeded")
			if tc.scope != "" {
				require.Contains(t, scopes, tc.scope)
			}
			if tc.absent != "" {
				require.NotContains(t, scopes, tc.absent)
			}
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
