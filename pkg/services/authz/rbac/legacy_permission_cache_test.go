package rbac

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/shadow"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
	"github.com/grafana/grafana/pkg/services/authz/rbac/store"
	"github.com/grafana/grafana/pkg/services/sqlstore"
)

func TestLegacyPermissionCacheSharedByPrimaryAndShadow(t *testing.T) {
	for _, tc := range []struct {
		name      string
		grants    []accesscontrol.Permission
		evaluator accesscontrol.Evaluator
	}{
		{
			name:      "original scope",
			grants:    []accesscontrol.Permission{{Action: "dashboards:read", Scope: "folders:uid:parent"}},
			evaluator: accesscontrol.EvalPermission("dashboards:read", "folders:uid:parent"),
		},
		{
			name:      "action-only grant",
			grants:    []accesscontrol.Permission{{Action: "dashboards:read", Scope: ""}},
			evaluator: accesscontrol.EvalPermission("dashboards:read"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, order := range []struct {
				name        string
				firstShadow bool
			}{
				{name: "primary then shadow"},
				{name: "shadow then primary", firstShadow: true},
			} {
				t.Run(order.name, func(t *testing.T) {
					service := NewTestService("checked-user", tc.grants, nil)
					backing := service.store.(*fakeStore)
					permissions := &legacyPermissionStore{PermissionStore: service.permissionStore}
					service.permissionStore = permissions
					client := newEmbeddedLegacyCheckTestClient(t, service)
					orgID := int64(12)
					req := legacyclient.LegacyCheckRequest{
						Namespace:      "org-12",
						Subject:        "user:checked-user",
						RequesterOrgID: &orgID,
						Evaluator:      tc.evaluator,
					}

					firstContext, secondContext := t.Context(), shadow.WithContext(t.Context())
					if order.firstShadow {
						firstContext, secondContext = secondContext, firstContext
					}
					check := func(ctx context.Context, wantAllowed bool, wantQueries int) {
						t.Helper()
						allowed, err := client.LegacyCheck(ctx, req)
						require.NoError(t, err)
						require.Equal(t, wantAllowed, allowed)
						require.Len(t, permissions.queries, wantQueries)
					}

					check(firstContext, true, 1)

					// The other path must reuse the cached result even after the store changes.
					backing.userPermissions = nil
					check(secondContext, true, 1)

					// SkipCache refreshes the entry for both paths.
					req.SkipCache = true
					check(secondContext, false, 2)
					req.SkipCache = false
					// A cached denial is revalidated against the store.
					check(firstContext, false, 3)
				})
			}
		})
	}
}

func TestLegacyPermissionCacheRefreshesDeniedChecks(t *testing.T) {
	for _, tc := range []struct {
		name   string
		grants []accesscontrol.Permission
	}{
		{name: "cached empty grants"},
		{
			name:   "cached grants for another folder",
			grants: []accesscontrol.Permission{{Action: "folders:read", Scope: "folders:uid:old"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []struct {
				name   string
				shadow bool
			}{
				{name: "primary"},
				{name: "shadow", shadow: true},
			} {
				t.Run(mode.name, func(t *testing.T) {
					service := NewTestService("checked-user", tc.grants, nil)
					permissions := &legacyPermissionStore{PermissionStore: service.permissionStore}
					service.permissionStore = permissions
					client := newEmbeddedLegacyCheckTestClient(t, service)
					orgID := int64(12)
					req := legacyclient.LegacyCheckRequest{
						Namespace:      "org-12",
						Subject:        "user:checked-user",
						RequesterOrgID: &orgID,
						Evaluator:      accesscontrol.EvalPermission("folders:read", "folders:uid:new"),
					}
					ctx := t.Context()
					if mode.shadow {
						ctx = shadow.WithContext(ctx)
					}

					allowed, err := client.LegacyCheck(ctx, req)
					require.NoError(t, err)
					require.False(t, allowed)
					require.Len(t, permissions.queries, 1, "a cold-cache denial needs only one lookup")

					service.store.(*fakeStore).userPermissions = []accesscontrol.Permission{
						{Action: "folders:read", Scope: "folders:uid:new"},
					}
					allowed, err = client.LegacyCheck(ctx, req)
					require.NoError(t, err)
					require.True(t, allowed, "new grants must be visible before the cache expires")
					require.Len(t, permissions.queries, 2)
					require.False(t, req.SkipCache, "the retry must not mutate the caller's request")

					allowed, err = client.LegacyCheck(ctx, req)
					require.NoError(t, err)
					require.True(t, allowed)
					require.Len(t, permissions.queries, 2, "the refreshed grant should now be cached")
				})
			}
		})
	}
}

func TestLegacyPermissionCacheQueryIsolation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*types.NamespaceInfo, *store.PermissionsQuery)
	}{
		{
			name: "namespace",
			change: func(ns *types.NamespaceInfo, _ *store.PermissionsQuery) {
				ns.Value = "org-13"
			},
		},
		{
			name: "organization",
			change: func(ns *types.NamespaceInfo, _ *store.PermissionsQuery) {
				ns.OrgID = 13
			},
		},
		{
			name: "query organization",
			change: func(_ *types.NamespaceInfo, q *store.PermissionsQuery) {
				q.OrgID = 13
			},
		},
		{
			name: "user",
			change: func(_ *types.NamespaceInfo, q *store.PermissionsQuery) {
				q.UserID = 2
			},
		},
		{
			name: "role",
			change: func(_ *types.NamespaceInfo, q *store.PermissionsQuery) {
				q.Role = "Admin"
			},
		},
		{
			name: "admin",
			change: func(_ *types.NamespaceInfo, q *store.PermissionsQuery) {
				q.IsServerAdmin = true
			},
		},
		{
			name: "teams",
			change: func(_ *types.NamespaceInfo, q *store.PermissionsQuery) {
				q.TeamIDs = []int64{2}
			},
		},
		{
			name: "empty teams",
			change: func(_ *types.NamespaceInfo, q *store.PermissionsQuery) {
				q.TeamIDs = []int64{}
			},
		},
		{
			name: "action",
			change: func(_ *types.NamespaceInfo, q *store.PermissionsQuery) {
				q.Action = "dashboards:write"
			},
		},
		{
			name: "action sets",
			change: func(_ *types.NamespaceInfo, q *store.PermissionsQuery) {
				q.ActionSets = []string{"dashboards:edit"}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := NewTestService("checked-user", []accesscontrol.Permission{{Action: "dashboards:read", Scope: "*"}}, nil)
			backing := service.store.(*fakeStore)
			backing.disableNsCheck = true
			permissions := &legacyPermissionStore{PermissionStore: service.permissionStore}
			service.permissionStore = permissions
			ns := types.NamespaceInfo{Value: "org-12", OrgID: 12}
			query := store.PermissionsQuery{
				UserID:  1,
				Role:    "Viewer",
				TeamIDs: []int64{1},
				Action:  "dashboards:read",
			}

			scopes, _, err := service.getLegacyPermissionScopes(t.Context(), ns, query, false)
			require.NoError(t, err)
			require.Equal(t, []string{"*"}, scopes)

			backing.userPermissions = nil
			tc.change(&ns, &query)
			scopes, _, err = service.getLegacyPermissionScopes(t.Context(), ns, query, false)
			require.NoError(t, err)
			require.Empty(t, scopes)
			require.Len(t, permissions.queries, 2)
		})
	}
}

func TestLegacyPermissionCacheExpiryAndCopyIsolation(t *testing.T) {
	service := NewTestService("checked-user", []accesscontrol.Permission{{Action: "dashboards:read", Scope: "*"}}, nil)
	permissions := &legacyPermissionStore{PermissionStore: service.permissionStore}
	service.permissionStore = permissions
	synctest.Test(t, func(t *testing.T) {
		ns := types.NamespaceInfo{Value: "org-12", OrgID: 12}
		query := store.PermissionsQuery{Action: "dashboards:read", UserID: 1}
		ctx := scopeCacheContext(t)

		// Mutating either the initial result or a cache hit must not alter the entry.
		for range 2 {
			scopes, _, err := service.getLegacyPermissionScopes(ctx, ns, query, false)
			require.NoError(t, err)
			require.Equal(t, []string{"*"}, scopes)
			scopes[0] = "mutated"
		}
		require.Len(t, permissions.queries, 1)

		service.store.(*fakeStore).userPermissions = nil
		time.Sleep(shortCacheTTL + time.Nanosecond)
		scopes, _, err := service.getLegacyPermissionScopes(ctx, ns, query, false)
		require.NoError(t, err)
		require.Empty(t, scopes)
		require.Len(t, permissions.queries, 2)
	})
}

func TestLegacyPermissionCacheSkipsTransactionResults(t *testing.T) {
	service := NewTestService("checked-user", []accesscontrol.Permission{
		{Action: "dashboards:read", Scope: "*"},
	}, nil)
	permissions := &legacyPermissionStore{PermissionStore: service.permissionStore}
	service.permissionStore = permissions
	ns := types.NamespaceInfo{Value: "org-12", OrgID: 12}
	query := store.PermissionsQuery{UserID: 1, Action: "dashboards:read"}
	ctx := scopeCacheContext(t)
	txCtx := context.WithValue(ctx, sqlstore.ContextSessionKey{}, &sqlstore.DBSession{})

	for range 2 {
		scopes, _, err := service.getLegacyPermissionScopes(txCtx, ns, query, false)
		require.NoError(t, err)
		require.Equal(t, []string{"*"}, scopes)
	}
	require.Len(t, permissions.queries, 2)

	// Transaction-local reads must not warm the shared cache.
	_, _, err := service.getLegacyPermissionScopes(ctx, ns, query, false)
	require.NoError(t, err)
	require.Len(t, permissions.queries, 3)
}

func TestLegacyPermissionCacheDoesNotCacheErrors(t *testing.T) {
	service := NewTestService("checked-user", nil, nil)
	storeErr := errors.New("store unavailable")
	permissions := &legacyPermissionStore{PermissionStore: service.permissionStore, err: storeErr}
	service.permissionStore = permissions
	ns := types.NamespaceInfo{Value: "org-12", OrgID: 12}
	query := store.PermissionsQuery{UserID: 1, Action: "dashboards:read"}
	ctx := scopeCacheContext(t)

	for range 2 {
		_, _, err := service.getLegacyPermissionScopes(ctx, ns, query, false)
		require.ErrorIs(t, err, storeErr)
	}
	require.Len(t, permissions.queries, 2)

	permissions.err = nil
	_, _, err := service.getLegacyPermissionScopes(ctx, ns, query, false)
	require.NoError(t, err)
	require.Len(t, permissions.queries, 3)
}

func TestLegacyPermissionCacheDisabled(t *testing.T) {
	service := NewTestService("checked-user", []accesscontrol.Permission{
		{Action: "dashboards:read", Scope: "*"},
	}, nil)
	permissions := &legacyPermissionStore{PermissionStore: service.permissionStore}
	service.permissionStore = permissions
	service.legacyPermCache = newCacheWrap[[]string](newTestCache(), service.logger, service.tracer, 0)
	ns := types.NamespaceInfo{Value: "org-12", OrgID: 12}
	query := store.PermissionsQuery{UserID: 1, Action: "dashboards:read"}
	ctx := scopeCacheContext(t)

	for range 3 {
		scopes, _, err := service.getLegacyPermissionScopes(ctx, ns, query, false)
		require.NoError(t, err)
		require.Equal(t, []string{"*"}, scopes)
	}
	require.Len(t, permissions.queries, 3)
}

func TestLegacyPermissionCacheTransactionIsolation(t *testing.T) {
	service := NewTestService("checked-user", []accesscontrol.Permission{{Action: "dashboards:read", Scope: "folders:uid:committed"}}, nil)
	permissions := &legacyPermissionStore{PermissionStore: service.permissionStore}
	service.permissionStore = permissions
	ns := types.NamespaceInfo{Value: "org-12", OrgID: 12}
	query := store.PermissionsQuery{UserID: 1, Action: "dashboards:read"}
	ctx := scopeCacheContext(t)

	scopes, _, err := service.getLegacyPermissionScopes(ctx, ns, query, false)
	require.NoError(t, err)
	require.Equal(t, []string{"folders:uid:committed"}, scopes)

	service.store.(*fakeStore).userPermissions = []accesscontrol.Permission{
		{Action: "dashboards:read", Scope: "folders:uid:uncommitted"},
	}
	txCtx := context.WithValue(ctx, sqlstore.ContextSessionKey{}, &sqlstore.DBSession{})
	scopes, _, err = service.getLegacyPermissionScopes(txCtx, ns, query, false)
	require.NoError(t, err)
	require.Equal(t, []string{"folders:uid:uncommitted"}, scopes)

	scopes, _, err = service.getLegacyPermissionScopes(ctx, ns, query, false)
	require.NoError(t, err)
	require.Equal(t, []string{"folders:uid:committed"}, scopes)
	require.Len(t, permissions.queries, 2)
}
