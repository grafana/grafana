package rbac

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/authlib/cache"
	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/acimpl"
	"github.com/grafana/grafana/pkg/services/accesscontrol/shadow"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
	"github.com/grafana/grafana/pkg/services/authz/rbac/store"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/org"
)

func TestLegacyCheckShadowDoesNotChangeCaches(t *testing.T) {
	for _, tc := range []struct {
		name      string
		warmCache bool
	}{
		{name: "cold caches remain empty"},
		{name: "warm caches remain unchanged", warmCache: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := NewTestService("checked-user", []accesscontrol.Permission{
				{Action: "folders:read", Scope: "folders:uid:allowed"},
			}, nil)
			ctx := t.Context()
			idKey := userIdentifierCacheKey("org-12", "checked-user")
			roleKey := userBasicRoleCacheKey("org-12", "checked-user")
			teamsKey := userTeamCacheKey("org-12", "checked-user")
			if tc.warmCache {
				service.idCache.Set(ctx, idKey, store.UserIdentifiers{ID: 99, UID: "checked-user"})
				service.basicRoleCache.Set(ctx, roleKey, store.BasicRole{Role: "Admin", IsAdmin: true})
				service.userTeamCache.Set(ctx, teamsKey, []int64{99})
			}

			before := snapshotLegacyCheckCaches(ctx, service)
			client := newEmbeddedLegacyCheckTestClient(t, service)
			orgID := int64(12)

			allowed, err := client.LegacyCheck(shadow.WithContext(ctx), legacyclient.LegacyCheckRequest{
				Namespace:      "org-12",
				Subject:        "user:checked-user",
				RequesterOrgID: &orgID,
				Evaluator:      accesscontrol.EvalPermission("folders:read", "folders:uid:allowed"),
			})

			require.NoError(t, err)
			require.True(t, allowed)
			require.Equal(t, before, snapshotLegacyCheckCaches(ctx, service))
		})
	}
}

func TestLegacyCheckShadowReusesMetadata(t *testing.T) {
	for _, skipCache := range []bool{false, true} {
		t.Run(fmt.Sprintf("skipCache=%t", skipCache), func(t *testing.T) {
			service := NewTestService("checked-user", nil, nil)
			metadata := service.store.(*fakeStore)
			metadata.basicRole = &store.BasicRole{Role: string(org.RoleViewer)}
			memberships := service.identityStore.(*fakeIdentityStore)
			memberships.userTeams = []int64{legacyGrantedTeamID}
			permissions := &legacyTeamGrantStore{}
			service.permissionStore = permissions
			client := newEmbeddedLegacyCheckTestClient(t, service)
			before := snapshotLegacyCheckCaches(t.Context(), service)

			synctest.Test(t, func(t *testing.T) {
				orgID := int64(12)
				req := legacyclient.LegacyCheckRequest{
					Namespace: "org-12", Subject: "user:checked-user", RequesterOrgID: &orgID,
					Evaluator: accesscontrol.EvalPermission("dashboards:read", "folders:uid:parent"),
				}
				check := func(wantAllowed bool, wantQuery store.PermissionsQuery, wantMetadataCalls, wantMembershipCalls int) {
					t.Helper()
					previousQueries := len(permissions.queries)
					allowed, err := client.LegacyCheck(shadow.WithContext(t.Context()), req)
					require.NoError(t, err)
					require.Equal(t, wantAllowed, allowed)
					require.Equal(t, wantMetadataCalls, metadata.calls)
					require.Equal(t, wantMembershipCalls, memberships.calls)
					// Only metadata is cached; every comparison must reload its grants.
					require.Len(t, permissions.queries, previousQueries+1)
					require.Equal(t, wantQuery, permissions.queries[previousQueries])
				}
				initialQuery := store.PermissionsQuery{
					UserID: 1, TeamIDs: []int64{legacyGrantedTeamID}, Role: string(org.RoleViewer), Action: "dashboards:read",
				}
				check(true, initialQuery, 2, 1)
				check(true, initialQuery, 2, 1)

				metadata.userID = &store.UserIdentifiers{ID: 2, UID: "checked-user"}
				metadata.basicRole = &store.BasicRole{Role: string(org.RoleEditor)}
				memberships.userTeams = []int64{}
				check(true, initialQuery, 2, 1)

				if skipCache {
					req.SkipCache = true
				} else {
					time.Sleep(legacyShadowCacheTTL)
				}
				updatedQuery := store.PermissionsQuery{UserID: 2, TeamIDs: []int64{}, Role: string(org.RoleEditor), Action: "dashboards:read"}
				check(false, updatedQuery, 4, 2)
				req.SkipCache = false
				check(false, updatedQuery, 4, 2)
				require.Equal(t, before, snapshotLegacyCheckCaches(t.Context(), service))
			})
		})
	}
}

func TestLegacyCheckShadowMetadataIsolation(t *testing.T) {
	service := NewTestService("first-user", []accesscontrol.Permission{{Action: "dashboards:read", Scope: "dashboards:*"}}, nil)
	metadata := service.store.(*fakeStore)
	memberships := service.identityStore.(*fakeIdentityStore)
	client := newEmbeddedLegacyCheckTestClient(t, service)

	for _, tc := range []struct {
		name                string
		orgID               int64
		uid                 string
		wantStoreCalls      int
		wantMembershipCalls int
	}{
		{name: "first subject", orgID: 12, uid: "first-user", wantStoreCalls: 3, wantMembershipCalls: 1},
		{name: "repeated subject", orgID: 12, uid: "first-user", wantStoreCalls: 4, wantMembershipCalls: 1},
		{name: "different subject", orgID: 12, uid: "second-user", wantStoreCalls: 7, wantMembershipCalls: 2},
		{name: "different namespace", orgID: 13, uid: "first-user", wantStoreCalls: 10, wantMembershipCalls: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			metadata.userID = &store.UserIdentifiers{ID: 1, UID: tc.uid}
			allowed, err := client.LegacyCheck(shadow.WithContext(t.Context()), legacyclient.LegacyCheckRequest{
				Namespace: types.OrgNamespaceFormatter(tc.orgID), Subject: fmt.Sprintf("user:%s", tc.uid), RequesterOrgID: &tc.orgID,
				Evaluator: accesscontrol.EvalPermission("dashboards:read", "dashboards:uid:one"),
			})
			require.NoError(t, err)
			require.True(t, allowed)
			require.Equal(t, tc.wantStoreCalls, metadata.calls)
			require.Equal(t, tc.wantMembershipCalls, memberships.calls)
		})
	}
}

func TestLegacyShadowCacheCapacity(t *testing.T) {
	c, err := newLegacyShadowCache()
	require.NoError(t, err)
	ctx := t.Context()
	key := func(i int) string { return fmt.Sprintf("key-%d", i) }
	for i := 0; i < legacyShadowCacheSize; i++ {
		require.NoError(t, c.Set(ctx, key(i), []byte("metadata"), legacyShadowCacheTTL))
	}
	_, err = c.Get(ctx, key(0))
	require.NoError(t, err)
	require.NoError(t, c.Set(ctx, key(legacyShadowCacheSize), []byte("metadata"), legacyShadowCacheTTL))

	require.Equal(t, legacyShadowCacheSize, c.entries.Len())
	_, err = c.Get(ctx, key(1))
	require.ErrorIs(t, err, cache.ErrNotFound)
	_, err = c.Get(ctx, key(0))
	require.NoError(t, err)
}

type legacyCheckCacheSnapshot struct {
	id              store.UserIdentifiers
	idFound         bool
	internalID      store.UserIdentifiers
	internalIDFound bool
	role            store.BasicRole
	roleFound       bool
	teams           []int64
	teamsFound      bool
}

func snapshotLegacyCheckCaches(ctx context.Context, service *Service) legacyCheckCacheSnapshot {
	var snapshot legacyCheckCacheSnapshot
	snapshot.id, snapshot.idFound = service.idCache.Get(ctx, userIdentifierCacheKey("org-12", "checked-user"))
	snapshot.internalID, snapshot.internalIDFound = service.idCache.Get(ctx, userIdentifierCacheKeyById("org-12", "checked-user"))
	snapshot.role, snapshot.roleFound = service.basicRoleCache.Get(ctx, userBasicRoleCacheKey("org-12", "checked-user"))
	snapshot.teams, snapshot.teamsFound = service.userTeamCache.Get(ctx, userTeamCacheKey("org-12", "checked-user"))
	snapshot.teams = slices.Clone(snapshot.teams)
	return snapshot
}

func TestLegacyCheckShadowNestedResolverUsesLocalEvaluation(t *testing.T) {
	featuremgmt.WithEnabledFlags(t, featuremgmt.FlagAuthzUseLegacyCheck, featuremgmt.FlagAuthzUseLegacyCheckShadow)
	ac := acimpl.ProvideAccessControlTest()
	service, scopeResolverErr := NewTestService("checked-user", []accesscontrol.Permission{
		{Action: "folders:read", Scope: "folders:uid:allowed"},
	}, nil).
		WithLegacyScopeResolvers(acimpl.ProvideScopeResolverRegistry(ac), types.OrgNamespaceFormatter)
	require.NoError(t, scopeResolverErr)

	// A nested RPC would fail because no client is attached. The shadow marker must keep it local.
	calls := 0
	ac.RegisterScopeAttributeResolver("test:id:", accesscontrol.ScopeAttributeResolverFunc(func(ctx context.Context, _ int64, _ string) ([]string, error) {
		calls++
		requester, err := identity.GetRequester(ctx)
		if err != nil {
			return nil, err
		}

		allowed, err := ac.Evaluate(ctx, requester, accesscontrol.EvalPermission("folders:read", "folders:uid:allowed"))
		if err != nil {
			return nil, err
		}
		if !allowed {
			return nil, fmt.Errorf("nested evaluation denied")
		}
		return []string{"folders:uid:allowed"}, nil
	}))
	client := newEmbeddedLegacyCheckTestClient(t, service)
	orgID := int64(12)

	allowed, err := client.LegacyCheck(shadow.WithContext(t.Context()), legacyclient.LegacyCheckRequest{
		Namespace:      "org-12",
		Subject:        "user:checked-user",
		RequesterOrgID: &orgID,
		Evaluator:      accesscontrol.EvalPermission("folders:read", "test:id:one"),
	})

	require.NoError(t, err)
	require.True(t, allowed)
	require.Equal(t, 1, calls)
}

func TestLegacyCheckShadowContainsResolverPanic(t *testing.T) {
	ac := acimpl.ProvideAccessControlTest()
	service, scopeResolverErr := NewTestService("checked-user", []accesscontrol.Permission{
		{Action: "folders:read", Scope: "folders:uid:allowed"},
	}, nil).
		WithLegacyScopeResolvers(acimpl.ProvideScopeResolverRegistry(ac), types.OrgNamespaceFormatter)
	require.NoError(t, scopeResolverErr)

	ac.RegisterScopeAttributeResolver("test:id:", accesscontrol.ScopeAttributeResolverFunc(func(context.Context, int64, string) ([]string, error) {
		panic("resolver failed")
	}))
	client := newEmbeddedLegacyCheckTestClient(t, service)
	orgID := int64(12)

	allowed, err := client.LegacyCheck(shadow.WithContext(t.Context()), legacyclient.LegacyCheckRequest{
		Namespace:      "org-12",
		Subject:        "user:checked-user",
		RequesterOrgID: &orgID,
		Evaluator:      accesscontrol.EvalPermission("folders:read", "test:id:one"),
	})

	require.False(t, allowed)
	require.ErrorContains(t, err, "legacy check shadow panicked: resolver failed")
}
