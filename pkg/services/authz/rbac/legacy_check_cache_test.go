package rbac

import (
	"testing"

	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/shadow"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
	"github.com/grafana/grafana/pkg/services/authz/rbac/store"
	"github.com/grafana/grafana/pkg/services/org"
)

func TestLegacyCheckCacheIsolatedFromOrdinaryAuthZ(t *testing.T) {
	service := NewTestService("checked-user", []accesscontrol.Permission{
		{Action: "dashboards:read", Scope: "dashboards:uid:one"},
	}, nil)
	metadata := service.store.(*fakeStore)
	permissions := &legacyPermissionStore{PermissionStore: service.permissionStore}
	service.permissionStore = permissions
	memberships := service.identityStore.(*fakeIdentityStore)
	ns := types.NamespaceInfo{Value: "org-12", OrgID: 12}
	ctx := request.WithNamespace(legacyCheckContext(t), ns.Value)

	// Warm the ordinary AuthZ lookup caches before the underlying data changes.
	metadata.basicRole = &store.BasicRole{Role: string(org.RoleViewer)}
	memberships.userTeams = []int64{1}
	identifiers, err := service.GetUserIdentifiers(ctx, ns, "checked-user")
	require.NoError(t, err)
	_, err = service.getUserTeams(ctx, ns, identifiers)
	require.NoError(t, err)
	_, err = service.getUserBasicRole(ctx, ns, identifiers)
	require.NoError(t, err)

	metadata.userID = &store.UserIdentifiers{ID: 2, UID: "checked-user"}
	metadata.basicRole = &store.BasicRole{Role: string(org.RoleEditor)}
	memberships.userTeams = []int64{2}
	client := newEmbeddedLegacyCheckTestClient(t, service)
	req := legacyclient.LegacyCheckRequest{
		Namespace: ns.Value, RequesterOrgID: &ns.OrgID, Subject: "user:checked-user",
		Evaluator: accesscontrol.EvalPermission("dashboards:read", "dashboards:uid:one"),
	}
	allowed, err := client.LegacyCheck(ctx, req)
	require.NoError(t, err)
	require.True(t, allowed)
	require.Len(t, permissions.queries, 1)
	require.Equal(t, int64(2), permissions.queries[0].UserID)
	require.Equal(t, string(org.RoleEditor), permissions.queries[0].Role)
	require.Equal(t, []int64{2}, permissions.queries[0].TeamIDs)

	// Shadow reuses metadata, while permission grants are still loaded on every check.
	calls, membershipCalls := metadata.calls, memberships.calls
	allowed, err = client.LegacyCheck(shadow.WithContext(ctx), req)
	require.NoError(t, err)
	require.True(t, allowed)
	require.Equal(t, calls+1, metadata.calls)
	require.Equal(t, membershipCalls, memberships.calls)
	require.Len(t, permissions.queries, 2)

	// Even an uncached shadow refresh must not overwrite ordinary AuthZ entries.
	req.SkipCache = true
	allowed, err = client.LegacyCheck(shadow.WithContext(ctx), req)
	require.NoError(t, err)
	require.True(t, allowed)
	identifiers, err = service.GetUserIdentifiers(ctx, ns, "checked-user")
	require.NoError(t, err)
	require.Equal(t, int64(1), identifiers.ID)
	teams, err := service.getUserTeams(ctx, ns, identifiers)
	require.NoError(t, err)
	require.Equal(t, []int64{1}, teams)
	role, err := service.getUserBasicRole(ctx, ns, identifiers)
	require.NoError(t, err)
	require.Equal(t, string(org.RoleViewer), role.Role)

	// Revocations take effect in both paths without any grant-cache invalidation.
	metadata.userPermissions = nil
	req.SkipCache = false
	allowed, err = client.LegacyCheck(ctx, req)
	require.NoError(t, err)
	require.False(t, allowed)
	allowed, err = client.LegacyCheck(shadow.WithContext(ctx), req)
	require.NoError(t, err)
	require.False(t, allowed)
}
