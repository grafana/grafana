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
		allowed   bool
	}{
		{name: "original scope", grants: []accesscontrol.Permission{{Action: "dashboards:read", Scope: "folders:uid:parent"}}, evaluator: accesscontrol.EvalPermission("dashboards:read", "folders:uid:parent"), allowed: true},
		{name: "action-only grant", grants: []accesscontrol.Permission{{Action: "dashboards:read", Scope: ""}}, evaluator: accesscontrol.EvalPermission("dashboards:read"), allowed: true},
		{name: "no grants", evaluator: accesscontrol.EvalPermission("dashboards:read")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, firstShadow := range []bool{false, true} {
				s := NewTestService("checked-user", tc.grants, nil)
				backing := s.store.(*fakeStore)
				permissions := &legacyPermissionStore{PermissionStore: s.permissionStore}
				s.permissionStore = permissions
				client := newEmbeddedLegacyCheckTestClient(t, s)
				orgID := int64(12)
				req := legacyclient.LegacyCheckRequest{Namespace: "org-12", Subject: "user:checked-user", RequesterOrgID: &orgID, Evaluator: tc.evaluator}
				check := func(isShadow, wantAllowed bool, wantQueries int) {
					t.Helper()
					ctx := t.Context()
					if isShadow {
						ctx = shadow.WithContext(ctx)
					}
					allowed, err := client.LegacyCheck(ctx, req)
					require.NoError(t, err)
					require.Equal(t, wantAllowed, allowed)
					require.Len(t, permissions.queries, wantQueries)
				}
				check(firstShadow, tc.allowed, 1)
				backing.userPermissions = nil
				if !tc.allowed {
					backing.userPermissions = []accesscontrol.Permission{{Action: "dashboards:read", Scope: "*"}}
				}
				check(!firstShadow, tc.allowed, 1)
				req.SkipCache = true
				check(!firstShadow, !tc.allowed, 2)
				req.SkipCache = false
				check(firstShadow, !tc.allowed, 2)
			}
		})
	}
}

func TestLegacyPermissionCacheQueryIsolation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*types.NamespaceInfo, *store.PermissionsQuery)
	}{
		{name: "namespace", change: func(ns *types.NamespaceInfo, _ *store.PermissionsQuery) { ns.Value = "org-13" }},
		{name: "organization", change: func(ns *types.NamespaceInfo, _ *store.PermissionsQuery) { ns.OrgID = 13 }},
		{name: "query organization", change: func(_ *types.NamespaceInfo, q *store.PermissionsQuery) { q.OrgID = 13 }},
		{name: "user", change: func(_ *types.NamespaceInfo, q *store.PermissionsQuery) { q.UserID = 2 }},
		{name: "role", change: func(_ *types.NamespaceInfo, q *store.PermissionsQuery) { q.Role = "Admin" }},
		{name: "admin", change: func(_ *types.NamespaceInfo, q *store.PermissionsQuery) { q.IsServerAdmin = true }},
		{name: "teams", change: func(_ *types.NamespaceInfo, q *store.PermissionsQuery) { q.TeamIDs = []int64{2} }},
		{name: "empty teams", change: func(_ *types.NamespaceInfo, q *store.PermissionsQuery) { q.TeamIDs = []int64{} }},
		{name: "action", change: func(_ *types.NamespaceInfo, q *store.PermissionsQuery) { q.Action = "dashboards:write" }},
		{name: "action sets", change: func(_ *types.NamespaceInfo, q *store.PermissionsQuery) { q.ActionSets = []string{"dashboards:edit"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewTestService("checked-user", []accesscontrol.Permission{{Action: "dashboards:read", Scope: "*"}}, nil)
			backing := s.store.(*fakeStore)
			backing.disableNsCheck = true
			permissions := &legacyPermissionStore{PermissionStore: s.permissionStore}
			s.permissionStore = permissions
			ns := types.NamespaceInfo{Value: "org-12", OrgID: 12}
			query := store.PermissionsQuery{UserID: 1, Role: "Viewer", TeamIDs: []int64{1}, Action: "dashboards:read"}
			scopes, err := s.getLegacyPermissionScopes(t.Context(), ns, query, false)
			require.NoError(t, err)
			require.Equal(t, []string{"*"}, scopes)
			backing.userPermissions = nil
			tc.change(&ns, &query)
			scopes, err = s.getLegacyPermissionScopes(t.Context(), ns, query, false)
			require.NoError(t, err)
			require.Empty(t, scopes)
			require.Len(t, permissions.queries, 2)
		})
	}
}

func TestLegacyPermissionCacheExpiry(t *testing.T) {
	s := NewTestService("checked-user", []accesscontrol.Permission{{Action: "dashboards:read", Scope: "*"}}, nil)
	permissions := &legacyPermissionStore{PermissionStore: s.permissionStore}
	s.permissionStore = permissions
	synctest.Test(t, func(t *testing.T) {
		ns := types.NamespaceInfo{Value: "org-12", OrgID: 12}
		query := store.PermissionsQuery{Action: "dashboards:read", UserID: 1}
		ctx := scopeCacheContext(t)
		for i := 0; i < 2; i++ {
			scopes, err := s.getLegacyPermissionScopes(ctx, ns, query, false)
			require.NoError(t, err)
			require.Equal(t, []string{"*"}, scopes)
			scopes[0] = "mutated"
		}
		require.Len(t, permissions.queries, 1)
		s.store.(*fakeStore).userPermissions = nil
		time.Sleep(shortCacheTTL + time.Nanosecond)
		scopes, err := s.getLegacyPermissionScopes(ctx, ns, query, false)
		require.NoError(t, err)
		require.Empty(t, scopes)
		require.Len(t, permissions.queries, 2)
	})
}

func TestLegacyPermissionCacheBypass(t *testing.T) {
	for _, mode := range []string{"transaction", "error", "disabled"} {
		t.Run(mode, func(t *testing.T) {
			s := NewTestService("checked-user", []accesscontrol.Permission{{Action: "dashboards:read", Scope: "*"}}, nil)
			permissions := &legacyPermissionStore{PermissionStore: s.permissionStore}
			s.permissionStore = permissions
			ns := types.NamespaceInfo{Value: "org-12", OrgID: 12}
			query := store.PermissionsQuery{UserID: 1, Action: "dashboards:read"}
			ctx := scopeCacheContext(t)
			if mode == "transaction" {
				ctx = context.WithValue(ctx, sqlstore.ContextSessionKey{}, &sqlstore.DBSession{})
			}
			if mode == "error" {
				permissions.err = errors.New("store unavailable")
			}
			if mode == "disabled" {
				s.legacyPermCache = newCacheWrap[[]string](newTestCache(), s.logger, s.tracer, 0)
			}
			for range 2 {
				_, err := s.getLegacyPermissionScopes(ctx, ns, query, false)
				if mode == "error" {
					require.ErrorIs(t, err, permissions.err)
				} else {
					require.NoError(t, err)
				}
			}
			require.Len(t, permissions.queries, 2)
			permissions.err = nil
			_, err := s.getLegacyPermissionScopes(scopeCacheContext(t), ns, query, false)
			require.NoError(t, err)
			require.Len(t, permissions.queries, 3)
		})
	}
}

func TestLegacyPermissionCacheTransactionIsolation(t *testing.T) {
	s := NewTestService("checked-user", []accesscontrol.Permission{{Action: "dashboards:read", Scope: "folders:uid:committed"}}, nil)
	permissions := &legacyPermissionStore{PermissionStore: s.permissionStore}
	s.permissionStore = permissions
	ns := types.NamespaceInfo{Value: "org-12", OrgID: 12}
	query := store.PermissionsQuery{UserID: 1, Action: "dashboards:read"}
	ctx := scopeCacheContext(t)
	scopes, err := s.getLegacyPermissionScopes(ctx, ns, query, false)
	require.NoError(t, err)
	require.Equal(t, []string{"folders:uid:committed"}, scopes)
	s.store.(*fakeStore).userPermissions = []accesscontrol.Permission{{Action: "dashboards:read", Scope: "folders:uid:uncommitted"}}
	txCtx := context.WithValue(ctx, sqlstore.ContextSessionKey{}, &sqlstore.DBSession{})
	scopes, err = s.getLegacyPermissionScopes(txCtx, ns, query, false)
	require.NoError(t, err)
	require.Equal(t, []string{"folders:uid:uncommitted"}, scopes)
	scopes, err = s.getLegacyPermissionScopes(ctx, ns, query, false)
	require.NoError(t, err)
	require.Equal(t, []string{"folders:uid:committed"}, scopes)
	require.Len(t, permissions.queries, 2)
}
