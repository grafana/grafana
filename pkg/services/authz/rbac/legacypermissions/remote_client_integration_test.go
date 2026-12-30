package legacypermissions_test

import (
	"context"
	"strings"
	"testing"
	"time"

	authcache "github.com/grafana/authlib/cache"
	"github.com/grafana/authlib/types"
	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/localcache"
	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/acimpl"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
	"github.com/grafana/grafana/pkg/services/authz/rbac/legacypermissions"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/util/testutil"
)

// testCredential sends the credential that startRemoteReplicaConnection accepts.
type testCredential struct{}

func (testCredential) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	return map[string]string{"authorization": "test-credential"}, nil
}
func (testCredential) RequireTransportSecurity() bool { return false }

// countingClient counts enumeration calls, so the test can prove which destination was used.
type countingClient struct {
	legacyclient.LegacyUserPermissionsClient
	calls int
}

func (c *countingClient) LegacyGetUserPermissions(ctx context.Context, caller types.AuthInfo, req legacyclient.LegacyGetUserPermissionsRequest) (legacyclient.LegacyGetUserPermissionsResponse, error) {
	c.calls++
	return c.LegacyUserPermissionsClient.LegacyGetUserPermissions(ctx, caller, req)
}

// TestIntegrationRemoteLegacyPermissionsThroughRouter sends Access Control
// requesters through the router and the production client to a remote replica.
// The remote result must equal the embedded result for the same tenant.
func TestIntegrationRemoteLegacyPermissionsThroughRouter(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	require.NoError(t, openfeature.SetProviderAndWait(memprovider.NewInMemoryProvider(map[string]memprovider.InMemoryFlag{
		featuremgmt.FlagAuthzLegacyUserPermissionsRemote: {State: memprovider.Enabled, Variants: map[string]any{"value": true}, DefaultVariant: "value"},
	})))
	t.Cleanup(func() { require.NoError(t, openfeature.SetProviderAndWait(openfeature.NoopProvider{})) })

	tenants := map[string]db.DB{}
	providers := map[string]legacysql.LegacyDatabaseProvider{}
	for _, ns := range []string{"stacks-1", "stacks-2"} {
		sql := db.NewTestStore(t)
		seedRemoteIdentity(t, sql)
		seedGrant(t, sql, "custom:tenant", 1, 7, ac.Permission{Action: "dashboards:read", Scope: "dashboards:uid:" + ns})
		require.NoError(t, sql.WithDbSession(t.Context(), func(sess *db.Session) error {
			now := time.Now()
			for _, builtin := range []string{"Admin", "Viewer"} {
				role := ac.Role{Name: "basic:" + builtin, UID: "basic-" + builtin, OrgID: 1, Created: now, Updated: now}
				if _, err := sess.Insert(&role); err != nil {
					return err
				}
				if _, err := sess.Insert(&ac.Permission{RoleID: role.ID, Action: "dashboards:read", Scope: "dashboards:uid:" + ns + "-" + builtin, Created: now, Updated: now}); err != nil {
					return err
				}
				if _, err := sess.Insert(&ac.BuiltinRole{Role: builtin, OrgID: 1, RoleID: role.ID, Created: now, Updated: now}); err != nil {
					return err
				}
			}
			return nil
		}))
		tenants[ns] = sql
		providers[ns] = legacysql.NewDatabaseProvider(sql)
	}
	loader := legacypermissions.NewEnforcedLoader(func(ctx context.Context) (*legacysql.LegacyDatabaseHelper, error) {
		provider := providers[request.NamespaceValue(ctx)]
		if provider == nil {
			return nil, status.Error(codes.Internal, "unexpected tenant")
		}
		return provider(ctx)
	}, resourcepermissions.NewActionSetService(), authcache.NewLocalCache(authcache.Config{}), loaderConfig(true), nil, nil)
	remote := &countingClient{LegacyUserPermissionsClient: legacyclient.NewLegacyClient(startRemoteReplicaConnection(t, loader, grpc.WithPerRPCCredentials(testCredential{})))}

	for ns, sql := range tenants {
		cfg := loaderConfig(true)
		cfg.StackID = strings.TrimPrefix(ns, "stacks-")
		embedded := legacypermissions.NewEmbeddedClient(legacypermissions.NewLoader(sql, legacypermissions.NewRoleCatalog(), resourcepermissions.NewActionSetService(), localcache.New(0, 0), cfg, &enforcementLicense{enabled: true}, nil), cfg)
		router, err := acimpl.NewLegacyUserPermissionsRouter(embedded, remote)
		require.NoError(t, err)
		sharedWithMe := ac.Permission{Action: "folders:read", Scope: "folders:uid:sharedwithme"}
		for _, tc := range []struct {
			name      string
			requester identity.Requester
			want      []ac.Permission
		}{
			{
				name:      "user",
				requester: &user.SignedInUser{UserID: 7, UserUID: "user-7", OrgID: 1, OrgRole: org.RoleViewer, TeamIDs: []int64{9}, Namespace: ns}, //nolint:staticcheck // The legacy contract carries numeric team IDs.
				want:      []ac.Permission{sharedWithMe, {Action: "dashboards:read", Scope: "dashboards:uid:" + ns}, {Action: "dashboards:read", Scope: "dashboards:uid:" + ns + "-Viewer"}},
			},
			{
				name:      "anonymous",
				requester: &user.SignedInUser{IsAnonymous: true, OrgID: 1, OrgRole: org.RoleViewer, Namespace: ns},
				want:      []ac.Permission{sharedWithMe, {Action: "dashboards:read", Scope: "dashboards:uid:" + ns + "-Viewer"}},
			},
			{
				name:      "render service",
				requester: &user.SignedInUser{AuthenticatedBy: "render", OrgID: 1, OrgRole: org.RoleAdmin, Namespace: ns},
				want:      []ac.Permission{sharedWithMe, {Action: "dashboards:read", Scope: "dashboards:uid:" + ns + "-Admin"}},
			},
		} {
			t.Run(ns+"/"+tc.name, func(t *testing.T) {
				before := remote.calls
				got, err := acimpl.GetLegacyUserPermissions(t.Context(), router, tc.requester, ac.Options{}, cfg)
				require.NoError(t, err)
				require.Equal(t, before+1, remote.calls)
				require.ElementsMatch(t, tc.want, got)
				local, err := acimpl.GetLegacyUserPermissions(t.Context(), embedded, tc.requester, ac.Options{}, cfg)
				require.NoError(t, err)
				require.ElementsMatch(t, local, got)
			})
		}
	}
}
