package rbac

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/authlib/cache"
	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/shadow"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
	"github.com/grafana/grafana/pkg/services/authz/rbac/store"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/services/user"
)

func TestLegacyPermissionCacheRequiresInvalidationWiring(t *testing.T) {
	for _, tc := range []struct {
		name       string
		settings   Settings
		wantCached bool
	}{
		{
			name:     "standalone defaults to uncached grants",
			settings: Settings{CacheTTL: time.Minute},
		},
		{
			name:       "embedded with invalidation caches grants",
			settings:   Settings{CacheTTL: time.Minute, EnableLegacyPermissionCache: true},
			wantCached: true,
		},
		{
			name:     "zero TTL still disables caching",
			settings: Settings{EnableLegacyPermissionCache: true},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := NewTestService("checked-user", []accesscontrol.Permission{
				{Action: "dashboards:read", Scope: "dashboards:uid:dashboard"},
			}, nil)
			permissions := &legacyPermissionStore{PermissionStore: fixture.permissionStore}
			service := NewService(nil, fixture.folderStore, fixture.identityStore, permissions,
				nil, nil, legacyActionResolver{}, fixture.logger, fixture.tracer, nil,
				cache.NewLocalCache(cache.Config{Expiry: time.Minute, CleanupInterval: time.Minute}), tc.settings)
			service.store = fixture.store
			ctx := legacyCheckContext(t)
			req := legacyPermissionRequest("user:checked-user", "dashboards:read", "dashboards:uid:dashboard")
			check := func(wantAllowed bool, wantQueries int) {
				t.Helper()
				resp, err := service.LegacyCheck(ctx, req)
				require.NoError(t, err)
				require.Empty(t, resp.GetError())
				require.Equal(t, wantAllowed, resp.GetAllowed())
				require.Len(t, permissions.queries, wantQueries)
			}

			check(true, 1)
			queries := 2
			if tc.wantCached {
				queries = 1
			}
			check(true, queries)

			fixture.store.(*fakeStore).userPermissions = nil
			if tc.wantCached {
				require.NoError(t, service.InvalidateLegacyUserPermissions(ctx, req.Namespace,
					&user.SignedInUser{UserID: 1, OrgID: 12}))
			}
			// Standalone must observe revocations without an invalidation callback or TTL wait.
			check(false, queries+1)
		})
	}
}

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
	require.NoError(t, service.InvalidateLegacyUserPermissions(txCtx, ns.Value, &user.SignedInUser{UserID: 1, OrgID: 12}))
	scopes, _, err = service.getLegacyPermissionScopes(txCtx, ns, query, false)
	require.NoError(t, err)
	require.Equal(t, []string{"folders:uid:uncommitted"}, scopes)

	scopes, _, err = service.getLegacyPermissionScopes(ctx, ns, query, false)
	require.NoError(t, err)
	require.Equal(t, []string{"folders:uid:committed"}, scopes)
	require.Len(t, permissions.queries, 2)
}

func TestLegacyPermissionCacheInvalidation(t *testing.T) {
	for _, serviceAccount := range []bool{false, true} {
		t.Run(fmt.Sprintf("serviceAccount=%t", serviceAccount), func(t *testing.T) {
			service := NewTestService("checked-user", []accesscontrol.Permission{{Action: "dashboards:read", Scope: "*"}}, nil)
			backing := service.store.(*fakeStore)
			backing.disableNsCheck = true
			ctx := scopeCacheContext(t)
			ns := types.NamespaceInfo{Value: "org-12", OrgID: 12}
			query := store.PermissionsQuery{UserID: 1, Action: "dashboards:read"}
			cases := []struct {
				name        string
				ns          types.NamespaceInfo
				query       store.PermissionsQuery
				invalidated bool
			}{
				{name: "original", ns: ns, query: query, invalidated: true},
				{name: "other action", ns: ns, query: store.PermissionsQuery{UserID: 1, Action: "dashboards:write"}, invalidated: true},
				{name: "other memberships", ns: ns, query: store.PermissionsQuery{UserID: 1, Action: "dashboards:read", TeamIDs: []int64{8}}, invalidated: true},
				{name: "other user", ns: ns, query: store.PermissionsQuery{UserID: 2, Action: "dashboards:read"}},
				{name: "other org", ns: types.NamespaceInfo{Value: "org-13", OrgID: 13}, query: query},
				{name: "other tenant", ns: types.NamespaceInfo{Value: "stacks-other", OrgID: 12}, query: query},
			}
			for _, tc := range cases {
				_, hit, err := service.getLegacyPermissionScopes(ctx, tc.ns, tc.query, false)
				require.NoError(t, err)
				require.False(t, hit, tc.name)
			}

			backing.userPermissions = nil
			require.NoError(t, service.InvalidateLegacyUserPermissions(ctx, ns.Value, &user.SignedInUser{UserID: 1, OrgID: 12, IsServiceAccount: serviceAccount}))
			for _, tc := range cases {
				scopes, hit, err := service.getLegacyPermissionScopes(ctx, tc.ns, tc.query, false)
				require.NoError(t, err)
				require.Equal(t, !tc.invalidated, hit, tc.name)
				if tc.invalidated {
					require.Empty(t, scopes, tc.name)
				}
			}
		})
	}
}

func TestLegacyPermissionCacheInvalidationDuringLoad(t *testing.T) {
	for _, organization := range []bool{false, true} {
		t.Run(fmt.Sprintf("organization=%t", organization), func(t *testing.T) {
			service := setupService()
			invalidate := func(ctx context.Context, namespace string) error {
				if organization {
					return service.InvalidateLegacyOrgPermissions(ctx, namespace, 12)
				}
				return service.InvalidateLegacyUserPermissions(ctx, namespace, &user.SignedInUser{UserID: 1, OrgID: 12})
			}
			ctx := scopeCacheContext(t)
			ns := types.NamespaceInfo{Value: "org-12", OrgID: 12}
			query := store.PermissionsQuery{UserID: 1, Action: "dashboards:read"}
			started, release := make(chan struct{}), make(chan struct{})
			var calls atomic.Int32
			service.permissionStore = &blockingLegacyPermissionStore{load: func() []accesscontrol.Permission {
				if calls.Add(1) == 1 {
					close(started)
					<-release
					return []accesscontrol.Permission{{Action: query.Action, Scope: "*"}}
				}
				return nil
			}}
			finished := make(chan error, 1)
			go func() {
				_, _, err := service.getLegacyPermissionScopes(ctx, ns, query, false)
				finished <- err
			}()
			<-started
			require.NoError(t, invalidate(ctx, ns.Value))
			close(release)
			require.NoError(t, <-finished)

			scopes, hit, err := service.getLegacyPermissionScopes(ctx, ns, query, false)
			require.NoError(t, err)
			require.False(t, hit, "the old in-flight load must not restore revoked grants")
			require.Empty(t, scopes)
			require.EqualValues(t, 2, calls.Load())
		})
	}
}

type blockingLegacyPermissionStore struct {
	store.PermissionStore
	load func() []accesscontrol.Permission
}

func (s *blockingLegacyPermissionStore) GetUserPermissions(context.Context, types.NamespaceInfo, store.PermissionsQuery) ([]accesscontrol.Permission, error) {
	return s.load(), nil
}

func TestLegacyPermissionCacheRevisionEviction(t *testing.T) {
	service := NewTestService("checked-user", []accesscontrol.Permission{{Action: "dashboards:read", Scope: "*"}}, nil)
	ctx := scopeCacheContext(t)
	ns := types.NamespaceInfo{Value: "org-12", OrgID: 12}
	query := store.PermissionsQuery{UserID: 1, Action: "dashboards:read"}
	_, _, err := service.getLegacyPermissionScopes(ctx, ns, query, false)
	require.NoError(t, err)

	// The grant entry outlives its revision entry, as can happen with independent eviction.
	require.NoError(t, service.legacyPermRevisions.cache.Delete(ctx, legacyPermissionRevisionKey(ns.Value, ns.OrgID, query.UserID)))
	service.store.(*fakeStore).userPermissions = nil
	scopes, hit, err := service.getLegacyPermissionScopes(ctx, ns, query, false)
	require.NoError(t, err)
	require.False(t, hit)
	require.Empty(t, scopes)
}

func TestLegacyPermissionCacheInvalidationFailure(t *testing.T) {
	for _, organization := range []bool{false, true} {
		t.Run(fmt.Sprintf("organization=%t", organization), func(t *testing.T) {
			service := NewTestService("checked-user", []accesscontrol.Permission{{Action: "dashboards:read", Scope: "*"}}, nil)
			invalidate := func(ctx context.Context, namespace string) error {
				if organization {
					return service.InvalidateLegacyOrgPermissions(ctx, namespace, 12)
				}
				return service.InvalidateLegacyUserPermissions(ctx, namespace, &user.SignedInUser{UserID: 1, OrgID: 12})
			}
			ctx := scopeCacheContext(t)
			ns := types.NamespaceInfo{Value: "org-12", OrgID: 12}
			query := store.PermissionsQuery{UserID: 1, Action: "dashboards:read"}
			_, _, err := service.getLegacyPermissionScopes(ctx, ns, query, false)
			require.NoError(t, err)

			cacheErr := errors.New("cache unavailable")
			service.legacyPermRevisions.cache = &failingInvalidationCache{Cache: service.legacyPermRevisions.cache, err: cacheErr}
			require.ErrorIs(t, invalidate(ctx, ns.Value), cacheErr)
			service.store.(*fakeStore).userPermissions = nil
			scopes, hit, err := service.getLegacyPermissionScopes(ctx, ns, query, false)
			require.NoError(t, err)
			require.False(t, hit)
			require.Empty(t, scopes, "failed invalidation must not retain stale allows")
		})
	}
}

type failingInvalidationCache struct {
	cache.Cache
	err error
}

func (c *failingInvalidationCache) Delete(context.Context, string) error { return c.err }

func TestLegacyPermissionCacheEnumerationRefresh(t *testing.T) {
	service := NewTestService("checked-user", []accesscontrol.Permission{{Action: "dashboards:read", Scope: "*"}}, nil)
	ctx := scopeCacheContext(t)
	ns := types.NamespaceInfo{Value: "org-12", OrgID: 12}
	query := store.PermissionsQuery{UserID: 1, Action: "dashboards:read"}
	_, _, err := service.getLegacyPermissionScopes(ctx, ns, query, false)
	require.NoError(t, err)

	service.store.(*fakeStore).userPermissions = nil
	_, _, err = service.getAllIdentityPermissions(ctx, ns, types.TypeUser, "checked-user", nil, true)
	require.NoError(t, err)
	scopes, hit, err := service.getLegacyPermissionScopes(ctx, ns, query, false)
	require.NoError(t, err)
	require.False(t, hit, "AuthZ enumeration with SkipCache must invalidate legacy grants too")
	require.Empty(t, scopes)
}

func TestLegacyPermissionCacheOrgInvalidationIsolation(t *testing.T) {
	service := NewTestService("checked-user", []accesscontrol.Permission{{Action: "dashboards:read", Scope: "*"}}, nil)
	backing := service.store.(*fakeStore)
	backing.disableNsCheck = true
	ctx := scopeCacheContext(t)
	ns := types.NamespaceInfo{Value: "stacks-1", OrgID: 12}
	cases := []struct {
		name        string
		ns          types.NamespaceInfo
		userID      int64
		invalidated bool
	}{
		{name: "first user", ns: ns, userID: 1, invalidated: true},
		{name: "second user", ns: ns, userID: 2, invalidated: true},
		{name: "anonymous", ns: ns, invalidated: true},
		{name: "other org", ns: types.NamespaceInfo{Value: ns.Value, OrgID: 13}, userID: 1},
		{name: "other tenant", ns: types.NamespaceInfo{Value: "stacks-2", OrgID: ns.OrgID}, userID: 1},
	}
	for _, tc := range cases {
		_, hit, err := service.getLegacyPermissionScopes(ctx, tc.ns, store.PermissionsQuery{UserID: tc.userID, Action: "dashboards:read"}, false)
		require.NoError(t, err)
		require.False(t, hit, tc.name)
	}
	backing.userPermissions = nil
	require.NoError(t, service.InvalidateLegacyOrgPermissions(ctx, ns.Value, ns.OrgID))
	for _, tc := range cases {
		scopes, hit, err := service.getLegacyPermissionScopes(ctx, tc.ns, store.PermissionsQuery{UserID: tc.userID, Action: "dashboards:read"}, false)
		require.NoError(t, err)
		require.Equal(t, !tc.invalidated, hit, tc.name)
		if tc.invalidated {
			require.Empty(t, scopes, tc.name)
		} else {
			require.Equal(t, []string{"*"}, scopes, tc.name)
		}
	}
}
