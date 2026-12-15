package legacypermissions_test

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	authn "github.com/grafana/authlib/authn"
	authcache "github.com/grafana/authlib/cache"
	"github.com/grafana/authlib/types"
	grpcAuth "github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/auth"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/localcache"
	"github.com/grafana/grafana/pkg/infra/tracing"
	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
	authzv1 "github.com/grafana/grafana/pkg/services/authz/proto/v1"
	"github.com/grafana/grafana/pkg/services/authz/rbac/legacypermissions"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/team"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/util/testutil"
)

type remoteIntegrationServer struct {
	authzv1.UnimplementedLegacyAuthzServiceServer
	handler *legacypermissions.RemoteServer
}

func (s *remoteIntegrationServer) LegacyGetUserPermissions(r *authzv1.LegacyGetUserPermissionsRequest, stream authzv1.LegacyAuthzService_LegacyGetUserPermissionsServer) error {
	return s.handler.LegacyGetUserPermissions(r, stream)
}

func seedRemoteIdentity(t *testing.T, sql db.DB) {
	t.Helper()
	now := time.Now()
	require.NoError(t, sql.WithDbSession(t.Context(), func(sess *db.Session) error {
		_, err := sess.Insert(&user.User{ID: 7, UID: "user-7", Login: "remote-user", Email: "remote@example.com", Created: now, Updated: now},
			&org.OrgUser{OrgID: 1, UserID: 7, Role: org.RoleViewer, Created: now, Updated: now},
			&team.Team{ID: 9, UID: "team-9", OrgID: 1, Name: "remote-team", Created: now, Updated: now},
			&team.TeamMember{OrgID: 1, UserID: 7, TeamID: 9, Created: now, Updated: now})
		return err
	}))
}

func TestIntegrationRemoteLegacyPermissionsGRPC(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	providers := map[string]legacysql.LegacyDatabaseProvider{}
	for _, ns := range []string{"stacks-1", "stacks-2"} {
		sql := db.NewTestStore(t)
		seedRemoteIdentity(t, sql)
		seedGrant(t, sql, "custom:tenant", 1, 7, ac.Permission{Action: "dashboards:read", Scope: "dashboards:uid:" + ns})
		require.NoError(t, sql.WithDbSession(t.Context(), func(sess *db.Session) error {
			now := time.Now()
			for _, kind := range []string{"basic", "team"} {
				role := ac.Role{Name: kind + ":tenant", UID: kind + "-tenant", OrgID: 1, Created: now, Updated: now}
				if _, err := sess.Insert(&role); err != nil {
					return err
				}
				if _, err := sess.Insert(&ac.Permission{RoleID: role.ID, Action: "dashboards:read", Scope: "dashboards:uid:" + ns + "-" + kind, Created: now, Updated: now}); err != nil {
					return err
				}
				if kind == "basic" {
					if _, err := sess.Insert(&ac.BuiltinRole{Role: "Viewer", OrgID: 1, RoleID: role.ID, Created: now, Updated: now}); err != nil {
						return err
					}
				} else {
					if _, err := sess.Insert(&ac.TeamRole{TeamID: 9, OrgID: 1, RoleID: role.ID, Created: now}); err != nil {
						return err
					}
				}
			}
			return nil
		}))
		providers[ns] = legacysql.NewDatabaseProvider(sql)
	}
	loader := legacypermissions.NewEnforcedLoader(func(ctx context.Context) (*legacysql.LegacyDatabaseHelper, error) {
		provider := providers[request.NamespaceValue(ctx)]
		if provider == nil {
			return nil, status.Error(codes.Internal, "unexpected tenant")
		}
		return provider(ctx)
	}, resourcepermissions.NewActionSetService(), authcache.NewLocalCache(authcache.Config{}), loaderConfig(true), nil, nil)
	client := startRemoteReplica(t, loader)
	id := int64(999)
	maliciousKey := "same-key"
	for _, ns := range []string{"stacks-1", "stacks-2", "stacks-1", "stacks-2"} {
		req := &authzv1.LegacyGetUserPermissionsRequest{Namespace: ns, Identity: &authzv1.LegacyPermissionIdentity{Type: "user", Uid: "user-7", InternalId: &id, HasUniqueId: false, OrgRole: "Admin", IsGrafanaAdmin: true, TeamIds: []int64{999}, CacheKey: &maliciousKey}}
		//nolint:staticcheck // Exercise the transitional RPC directly, without its wrapper client.
		stream, err := client.LegacyGetUserPermissions(t.Context(), req)
		require.NoError(t, err)
		_, err = stream.Recv()
		require.Equal(t, codes.Unauthenticated, status.Code(err))
		permissions := receivePermissions(t, client, req)
		require.ElementsMatch(t, []ac.Permission{{Action: "dashboards:read", Scope: "dashboards:uid:" + ns}, {Action: "folders:read", Scope: "folders:uid:sharedwithme"}, {Action: "dashboards:read", Scope: "dashboards:uid:" + ns + "-basic"}, {Action: "dashboards:read", Scope: "dashboards:uid:" + ns + "-team"}}, permissions)
	}
}

func TestIntegrationRemoteLegacyPermissionsIdentityType(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	sql := db.NewTestStore(t)
	seedRemoteIdentity(t, sql)
	require.NoError(t, sql.WithDbSession(t.Context(), func(sess *db.Session) error {
		now := time.Now()
		_, err := sess.Insert(&user.User{ID: 8, UID: "sa-8", Login: "sa-remote", Email: "sa@example.com", IsServiceAccount: true, Created: now, Updated: now},
			&org.OrgUser{OrgID: 1, UserID: 8, Role: org.RoleViewer, Created: now, Updated: now})
		return err
	}))
	client := startRemoteReplica(t, legacypermissions.NewEnforcedLoader(legacysql.NewDatabaseProvider(sql), resourcepermissions.NewActionSetService(), authcache.NewLocalCache(authcache.Config{}), loaderConfig(true), nil, nil))
	for _, tc := range []struct {
		name string
		kind string
		uid  string
		code codes.Code
	}{
		{name: "user", kind: "user", uid: "user-7"},
		{name: "user by numeric ID", kind: "user", uid: "7"},
		{name: "service account", kind: "service-account", uid: "sa-8"},
		{name: "service account by numeric ID", kind: "service-account", uid: "8"},
		{name: "user sent as service account", kind: "service-account", uid: "user-7", code: codes.PermissionDenied},
		{name: "service account sent as user", kind: "user", uid: "sa-8", code: codes.PermissionDenied},
		{name: "service account sent as user by numeric ID", kind: "user", uid: "8", code: codes.PermissionDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := &authzv1.LegacyGetUserPermissionsRequest{Namespace: "stacks-1", Identity: &authzv1.LegacyPermissionIdentity{Type: tc.kind, Uid: tc.uid}}
			_, err := tryReceivePermissions(t, client, req)
			require.Equal(t, tc.code, status.Code(err), err)
		})
	}
}

// TestIntegrationRemoteLegacyPermissionsIdentitiesWithoutUser covers identities
// that have no user row. The server sets their org role.
func TestIntegrationRemoteLegacyPermissionsIdentitiesWithoutUser(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	providers := map[string]legacysql.LegacyDatabaseProvider{}
	// AuthN gives a render key without a user the Admin role, and anonymous
	// users the instance's anonymous role (Viewer by default).
	localIdentities := map[types.IdentityType]legacyclient.LegacyPermissionIdentity{
		types.TypeRenderService: {Type: types.TypeRenderService, UID: "0", OrgRole: "Admin"},
		types.TypeAnonymous:     {Type: types.TypeAnonymous, UID: "0", OrgRole: "Viewer"},
	}
	// Zanzana holds these grants for the subjects that AuthN creates.
	zanzanaGrants := map[string][]ac.Permission{
		"render:0":    {{Action: "dashboards:read", Scope: "dashboards:uid:zanzana-render"}},
		"anonymous:0": {{Action: "dashboards:read", Scope: "dashboards:uid:zanzana-anonymous"}},
	}
	embedded := map[string][]ac.Permission{}
	for _, ns := range []string{"stacks-1", "stacks-2"} {
		// The tenant has no user, org membership or team rows, so a user lookup fails.
		sql := db.NewTestStore(t)
		require.NoError(t, sql.WithDbSession(t.Context(), func(sess *db.Session) error {
			now := time.Now()
			for _, builtin := range []string{"Admin", "Editor", "Viewer", ac.RoleGrafanaAdmin} {
				orgID := int64(1)
				if builtin == ac.RoleGrafanaAdmin {
					orgID = ac.GlobalOrgID
				}
				role := ac.Role{Name: "basic:" + builtin, UID: "basic-" + builtin, OrgID: orgID, Created: now, Updated: now}
				if _, err := sess.Insert(&role); err != nil {
					return err
				}
				if _, err := sess.Insert(&ac.Permission{RoleID: role.ID, Action: "dashboards:read", Scope: "dashboards:uid:" + ns + "-" + builtin, Created: now, Updated: now}); err != nil {
					return err
				}
				if _, err := sess.Insert(&ac.BuiltinRole{Role: builtin, OrgID: orgID, RoleID: role.ID, Created: now, Updated: now}); err != nil {
					return err
				}
			}
			role := ac.Role{Name: "team:tenant", UID: "team-tenant", OrgID: 1, Created: now, Updated: now}
			if _, err := sess.Insert(&role); err != nil {
				return err
			}
			if _, err := sess.Insert(&ac.Permission{RoleID: role.ID, Action: "dashboards:read", Scope: "dashboards:uid:" + ns + "-team", Created: now, Updated: now}); err != nil {
				return err
			}
			_, err := sess.Insert(&ac.TeamRole{TeamID: 9, OrgID: 1, RoleID: role.ID, Created: now})
			return err
		}))
		providers[ns] = legacysql.NewDatabaseProvider(sql)
		cfg := loaderConfig(true)
		cfg.StackID = strings.TrimPrefix(ns, "stacks-")
		embeddedLoader := legacypermissions.NewLoader(sql, legacypermissions.NewRoleCatalog(), resourcepermissions.NewActionSetService(), localcache.New(0, 0), cfg, &enforcementLicense{enabled: true}, &observingMigratedResolver{grants: zanzanaGrants})
		for kind, identity := range localIdentities {
			result, err := legacypermissions.NewEmbeddedClient(embeddedLoader, cfg).LegacyGetUserPermissions(t.Context(), legacypermissions.LegacyPermissionCaller(ns), legacyclient.LegacyGetUserPermissionsRequest{Namespace: ns, Identity: identity})
			require.NoError(t, err)
			key := ns + "/" + string(kind)
			embedded[key] = []ac.Permission{}
			for _, p := range result.Permissions {
				embedded[key] = append(embedded[key], ac.Permission{Action: p.Action, Scope: p.Scope})
			}
		}
	}
	// The process anonymous role is not the tenant's role, so the server does not use it.
	serverCfg := loaderConfig(true)
	serverCfg.Anonymous.OrgRole = "Editor"
	migrated := &observingMigratedResolver{grants: zanzanaGrants}
	loader := legacypermissions.NewEnforcedLoader(func(ctx context.Context) (*legacysql.LegacyDatabaseHelper, error) {
		provider := providers[request.NamespaceValue(ctx)]
		if provider == nil {
			return nil, status.Error(codes.Internal, "unexpected tenant")
		}
		return provider(ctx)
	}, resourcepermissions.NewActionSetService(), authcache.NewLocalCache(authcache.Config{}), serverCfg, migrated, nil)
	client := startRemoteReplica(t, loader)

	id := int64(7)
	sharedWithMe := ac.Permission{Action: "folders:read", Scope: "folders:uid:sharedwithme"}
	for _, tc := range []struct {
		name     string
		identity *authzv1.LegacyPermissionIdentity
		global   bool
		noOrg    bool
		code     codes.Code
		// basicRole is the basic role whose grants the result contains. Empty means none.
		basicRole string
		// subject is the identity that the server sends to Zanzana.
		subject string
	}{
		{name: "render key without a user", identity: &authzv1.LegacyPermissionIdentity{Type: "render", Uid: "0", OrgRole: "Admin"}, basicRole: "Admin", subject: "render:0"},
		{name: "render ignores caller claims", identity: &authzv1.LegacyPermissionIdentity{Type: "render", Uid: "0", InternalId: &id, HasUniqueId: true, OrgRole: "Viewer", IsGrafanaAdmin: true, TeamIds: []int64{9}, Groups: []string{"group"}}, basicRole: "Admin", subject: "render:0"},
		{name: "render without UID", identity: &authzv1.LegacyPermissionIdentity{Type: "render"}, basicRole: "Admin", subject: "render:0"},
		{name: "render in global org", identity: &authzv1.LegacyPermissionIdentity{Type: "render", Uid: "0", OrgRole: "Admin"}, global: true, code: codes.InvalidArgument},
		{name: "render without org membership", identity: &authzv1.LegacyPermissionIdentity{Type: "render", Uid: "0", OrgRole: "Admin"}, noOrg: true, code: codes.InvalidArgument},
		{name: "anonymous", identity: &authzv1.LegacyPermissionIdentity{Type: "anonymous", Uid: "0", OrgRole: "Viewer"}, basicRole: "Viewer", subject: "anonymous:0"},
		{name: "anonymous without UID", identity: &authzv1.LegacyPermissionIdentity{Type: "anonymous", OrgRole: "Viewer"}, basicRole: "Viewer", subject: "anonymous:0"},
		{name: "anonymous ignores caller claims", identity: &authzv1.LegacyPermissionIdentity{Type: "anonymous", Uid: "7", InternalId: &id, HasUniqueId: true, OrgRole: "Admin", IsGrafanaAdmin: true, TeamIds: []int64{9}, Groups: []string{"group"}}, basicRole: "Viewer", subject: "anonymous:0"},
		{name: "anonymous in global org", identity: &authzv1.LegacyPermissionIdentity{Type: "anonymous", Uid: "0", OrgRole: "Viewer"}, global: true, subject: "anonymous:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, ns := range []string{"stacks-1", "stacks-2"} {
				migrated.requester = nil
				req := &authzv1.LegacyGetUserPermissionsRequest{Namespace: ns, GlobalOrg: tc.global, NoOrgMembership: tc.noOrg, Identity: tc.identity}
				permissions, err := tryReceivePermissions(t, client, req)
				if tc.code != codes.OK {
					require.Equal(t, tc.code, status.Code(err), err)
					continue
				}
				require.NoError(t, err)
				// Zanzana resolves team grants from groups, so the server must not pass caller groups.
				require.NotNil(t, migrated.requester)
				require.Equal(t, tc.subject, migrated.requester.GetUID())
				require.Empty(t, migrated.requester.GetGroups())
				require.Empty(t, migrated.requester.GetExternalGroups())
				require.Empty(t, migrated.requester.GetTeams())
				want := append([]ac.Permission{sharedWithMe}, zanzanaGrants[tc.subject]...)
				if tc.basicRole != "" {
					want = append(want, ac.Permission{Action: "dashboards:read", Scope: "dashboards:uid:" + ns + "-" + tc.basicRole})
				}
				require.ElementsMatch(t, want, permissions)
				if !tc.global {
					require.ElementsMatch(t, embedded[ns+"/"+tc.identity.Type], permissions)
				}
			}
		})
	}
}

// startRemoteReplica serves one AuthZ replica over gRPC with the production
// authentication interceptor. It accepts a fixed test credential.
func startRemoteReplica(t *testing.T, loader *legacypermissions.Loader) authzv1.LegacyAuthzServiceClient {
	t.Helper()
	listener := bufconn.Listen(1024 * 1024)
	authenticate := func(ctx context.Context) (context.Context, error) {
		md, _ := metadata.FromIncomingContext(ctx)
		if len(md.Get("authorization")) != 1 || md.Get("authorization")[0] != "test-credential" {
			return nil, status.Error(codes.Unauthenticated, "invalid test credential")
		}
		return types.WithAuthInfo(ctx, authn.NewAccessTokenAuthInfo(authn.Claims[authn.AccessTokenClaims]{Rest: authn.AccessTokenClaims{Namespace: "*", Permissions: []string{"authz.grafana.app/userpermissions:get"}}})), nil
	}
	server := grpc.NewServer(grpc.StreamInterceptor(grpcAuth.StreamServerInterceptor(authenticate)))
	authzv1.RegisterLegacyAuthzServiceServer(server, &remoteIntegrationServer{handler: legacypermissions.NewRemoteServer(loader, nil, tracing.InitializeTracerForTest())})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	t.Cleanup(func() { _ = listener.Close() })
	connection, err := grpc.NewClient("passthrough:///remote-test", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = connection.Close() })
	return authzv1.NewLegacyAuthzServiceClient(connection)
}

// receivePermissions reads the stream to EOF with the test credential.
func receivePermissions(t *testing.T, client authzv1.LegacyAuthzServiceClient, req *authzv1.LegacyGetUserPermissionsRequest) []ac.Permission {
	t.Helper()
	permissions, err := tryReceivePermissions(t, client, req)
	require.NoError(t, err)
	return permissions
}

// tryReceivePermissions reads the stream to EOF with the test credential and returns the first stream error.
func tryReceivePermissions(t *testing.T, client authzv1.LegacyAuthzServiceClient, req *authzv1.LegacyGetUserPermissionsRequest) ([]ac.Permission, error) {
	t.Helper()
	ctx := metadata.NewOutgoingContext(t.Context(), metadata.Pairs("authorization", "test-credential"))
	//nolint:staticcheck // Exercise the transitional RPC directly, without its wrapper client.
	stream, err := client.LegacyGetUserPermissions(ctx, req)
	if err != nil {
		return nil, err
	}
	permissions := []ac.Permission{}
	for {
		chunk, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return permissions, nil
		}
		if err != nil {
			return nil, err
		}
		for _, p := range chunk.Permissions {
			permissions = append(permissions, ac.Permission{Action: p.Action, Scope: p.Scope})
		}
	}
}
