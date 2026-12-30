package server

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	authzv1 "github.com/grafana/authlib/authz/proto/v1"
	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/openfga/openfga/pkg/storage"
	"github.com/stretchr/testify/require"

	authzextv1 "github.com/grafana/grafana/pkg/services/authz/proto/v1"
	"github.com/grafana/grafana/pkg/services/authz/zanzana"
	"github.com/grafana/grafana/pkg/services/authz/zanzana/common"
	"github.com/grafana/grafana/pkg/setting"
)

func enablePrincipalCache(srv *Server) {
	srv.permissionCacheEnabled = true
}

func permissionPairs(t *testing.T, srv *Server, subject string, teams []string, skip bool) map[[2]string]bool {
	t.Helper()
	stream := &permissionResponseStream{ctx: newContextWithNamespace()}
	require.NoError(t, srv.GetUserPermissions(&authzv1.GetUserPermissionsRequest{Namespace: namespace, Subject: subject, Teams: teams, Options: &authzv1.GetUserPermissionsOptions{Skipcache: skip}}, stream))
	result := map[[2]string]bool{}
	for _, permission := range stream.permissions {
		key := [2]string{permission.Action, permission.Scope}
		require.False(t, result[key], "response must contain unique action/scope pairs")
		result[key] = true
	}
	return result
}

func TestUserPermissionsBypassesPrincipalCache(t *testing.T) {
	grant := common.NewResourceTuple("user:alice", common.RelationGet, dashboardGroup, dashboardResource, "", "dashboard")
	srv, ds, store := newPermissionTestServer(t, []*openfgav1.TupleKey{grant})
	enablePrincipalCache(srv)
	require.NotEmpty(t, permissionPairs(t, srv, "user:alice", nil, false))
	// A write on another instance has no local invalidation hook.
	require.NoError(t, ds.Write(t.Context(), store.ID, []*openfgav1.TupleKeyWithoutCondition{{User: grant.User, Relation: grant.Relation, Object: grant.Object}}, nil))
	ds.reset()
	require.Empty(t, permissionPairs(t, srv, "user:alice", nil, true))
	counts, _ := ds.counts()
	require.Equal(t, map[string]int{"read": 1}, counts)
	require.NotEmpty(t, permissionPairs(t, srv, "user:alice", nil, false), "bypass must not populate or replace shared entries")
}

func TestUserPermissionsCachesSharedTeamForLegacyTTL(t *testing.T) {
	grant := common.NewResourceTuple("team:shared#member", common.RelationGet, dashboardGroup, dashboardResource, "", "dashboard")
	// Start the server outside the bubble because its local cache runs a background janitor.
	srv, ds, store := newPermissionTestServer(t, []*openfgav1.TupleKey{grant})
	enablePrincipalCache(srv)
	srv.cfg.CacheSettings.CheckQueryCacheTTL = 10 * time.Second

	synctest.Test(t, func(t *testing.T) {
		key := [2]string{"dashboards:read", "dashboards:uid:dashboard"}
		require.True(t, permissionPairs(t, srv, "user:alice", []string{"shared"}, false)[key])
		require.NoError(t, ds.Write(t.Context(), store.ID, []*openfgav1.TupleKeyWithoutCondition{{User: grant.User, Relation: grant.Relation, Object: grant.Object}}, nil))
		synctest.Sleep(59 * time.Second)
		ds.reset()
		require.True(t, permissionPairs(t, srv, "user:alice", []string{"shared"}, false)[key], "reuse the cached team until the legacy 60-second TTL")
		_, total := ds.counts()
		require.Zero(t, total)
		require.True(t, permissionPairs(t, srv, "user:bob", []string{"shared"}, false)[key], "another user reuses the same team at 59 seconds")
		counts, _ := ds.counts()
		require.Equal(t, map[string]int{"read": 1}, counts)
		synctest.Sleep(time.Second)
		ds.reset()
		require.False(t, permissionPairs(t, srv, "user:alice", []string{"shared"}, false)[key], "external changes are visible when the cached team grants expire")
		counts, _ = ds.counts()
		require.Equal(t, map[string]int{"read": 2}, counts)
		ds.reset()
		require.False(t, permissionPairs(t, srv, "user:bob", []string{"shared"}, false)[key], "Bob reuses the refreshed empty team, not a flattened user result")
		_, total = ds.counts()
		require.Zero(t, total)
	})
}

func TestUserPermissionsWriteEvictsEmptyPrincipalGrants(t *testing.T) {
	srv, _, _ := newPermissionTestServer(t, nil)
	enablePrincipalCache(srv)
	require.Empty(t, permissionPairs(t, srv, "user:alice", nil, false))
	grant := common.NewResourceTuple("user:alice", common.RelationGet, dashboardGroup, dashboardResource, "", "dashboard")
	_, err := srv.Write(newContextWithNamespaceAndPermissions(zanzana.TokenPermissionUpdate), &authzextv1.WriteRequest{Namespace: namespace, Writes: &authzextv1.WriteRequestWrites{TupleKeys: []*authzextv1.TupleKey{common.ToAuthzExtTupleKey(grant)}}})
	require.NoError(t, err)
	require.True(t, permissionPairs(t, srv, "user:alice", nil, false)[[2]string{"dashboards:read", "dashboards:uid:dashboard"}])
}

type gatedPermissionStore struct {
	storage.OpenFGADatastore
	mu      sync.Mutex
	entered chan struct{}
	release chan struct{}
	block   bool
	reads   int
}

func (s *gatedPermissionStore) Read(ctx context.Context, store string, filter storage.ReadFilter, options storage.ReadOptions) (storage.TupleIterator, error) {
	iterator, err := s.OpenFGADatastore.Read(ctx, store, filter, options)
	if err != nil {
		return nil, err
	}
	if filter.User != "team:shared#member" {
		return iterator, nil
	}
	// Capture results before the gate so a concurrent revocation can make this
	// in-flight read stale, just as with a remote database read.
	var rows []*openfgav1.Tuple
	for {
		row, err := iterator.Next(ctx)
		if errors.Is(err, storage.ErrIteratorDone) {
			break
		}
		if err != nil {
			iterator.Stop()
			return nil, err
		}
		rows = append(rows, row)
	}
	iterator.Stop()
	s.mu.Lock()
	s.reads++
	block := s.block
	if block {
		s.block = false
		close(s.entered)
	}
	s.mu.Unlock()
	if block {
		select {
		case <-s.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return storage.NewStaticTupleIterator(rows), nil
}

func TestUserPermissionsCoalescesSharedLoadsAcrossCanceledWaiter(t *testing.T) {
	srv, ds, _ := newPermissionTestServer(t, []*openfgav1.TupleKey{common.NewResourceTuple("team:shared#member", common.RelationGet, dashboardGroup, dashboardResource, "", "dashboard")})
	enablePrincipalCache(srv)
	// Warm only the individual empty users.
	permissionPairs(t, srv, "user:alice", nil, false)
	permissionPairs(t, srv, "user:bob", nil, false)
	gate := &gatedPermissionStore{OpenFGADatastore: ds, entered: make(chan struct{}), release: make(chan struct{}), block: true}
	srv.store = gate
	ctx, cancel := context.WithCancel(newContextWithNamespace())
	first := make(chan error, 1)
	go func() {
		first <- srv.GetUserPermissions(&authzv1.GetUserPermissionsRequest{Namespace: namespace, Subject: "user:alice", Teams: []string{"shared"}}, &permissionResponseStream{ctx: ctx})
	}()
	<-gate.entered
	second := make(chan error, 1)
	go func() {
		second <- srv.GetUserPermissions(&authzv1.GetUserPermissionsRequest{Namespace: namespace, Subject: "user:bob", Teams: []string{"shared"}}, &permissionResponseStream{ctx: newContextWithNamespace()})
	}()
	cancel()
	require.ErrorIs(t, <-first, context.Canceled)
	close(gate.release)
	require.NoError(t, <-second)
	gate.mu.Lock()
	defer gate.mu.Unlock()
	require.Equal(t, 1, gate.reads)
}

func TestUserPermissionsDoesNotRepopulateCacheFromReadBeforeWrite(t *testing.T) {
	grant := common.NewResourceTuple("team:shared#member", common.RelationGet, dashboardGroup, dashboardResource, "", "dashboard")
	srv, ds, store := newPermissionTestServer(t, []*openfgav1.TupleKey{grant})
	enablePrincipalCache(srv)
	permissionPairs(t, srv, "user:alice", nil, false)
	gate := &gatedPermissionStore{OpenFGADatastore: ds, entered: make(chan struct{}), release: make(chan struct{}), block: true}
	srv.store = gate
	done := make(chan error, 1)
	go func() {
		done <- srv.GetUserPermissions(&authzv1.GetUserPermissionsRequest{Namespace: namespace, Subject: "user:alice", Teams: []string{"shared"}}, &permissionResponseStream{ctx: newContextWithNamespace()})
	}()
	<-gate.entered
	require.NoError(t, srv.WriteTuples(t.Context(), store, nil, []*openfgav1.TupleKeyWithoutCondition{{User: grant.User, Relation: grant.Relation, Object: grant.Object}}))
	require.False(t, permissionPairs(t, srv, "user:bob", []string{"shared"}, false)[[2]string{"dashboards:read", "dashboards:uid:dashboard"}])
	close(gate.release)
	require.NoError(t, <-done)
	require.False(t, permissionPairs(t, srv, "user:alice", []string{"shared"}, false)[[2]string{"dashboards:read", "dashboards:uid:dashboard"}])
}

func TestUserPermissionsComposesStoredAndContextualTeams(t *testing.T) {
	membership := common.NewTypedTuple(common.TypeTeam, "user:alice", common.RelationTeamMember, "stored")
	srv, _, store := newPermissionTestServer(t, []*openfgav1.TupleKey{
		membership,
		common.NewResourceTuple("team:stored#member", common.RelationGet, dashboardGroup, dashboardResource, "", "stored"),
		common.NewResourceTuple("team:external#member", common.RelationGet, dashboardGroup, dashboardResource, "", "external"),
	})
	enablePrincipalCache(srv)
	stored := [2]string{"dashboards:read", "dashboards:uid:stored"}
	external := [2]string{"dashboards:read", "dashboards:uid:external"}
	got := permissionPairs(t, srv, "user:alice", []string{"external"}, false)
	require.True(t, got[stored])
	require.True(t, got[external])
	got = permissionPairs(t, srv, "user:alice", nil, false)
	require.True(t, got[stored])
	require.False(t, got[external])
	require.Empty(t, permissionPairs(t, srv, "user:bob", nil, false), "Alice's stored and contextual memberships must not leak to Bob")
	require.NoError(t, srv.WriteTuples(t.Context(), store, nil, []*openfgav1.TupleKeyWithoutCondition{{User: membership.User, Relation: membership.Relation, Object: membership.Object}}))
	require.Empty(t, permissionPairs(t, srv, "user:alice", nil, false))
}

func TestUserPermissionsPrincipalCacheIsolatesStores(t *testing.T) {
	srv, ds, _ := newPermissionTestServer(t, []*openfgav1.TupleKey{common.NewResourceTuple("user:alice", common.RelationGet, dashboardGroup, dashboardResource, "", "first")})
	enablePrincipalCache(srv)
	permissionPairs(t, srv, "user:alice", nil, false)
	srv.cfg.AllowInsecure = true
	other, err := srv.getStoreInfo(t.Context(), "stacks-42")
	require.NoError(t, err)
	require.NoError(t, ds.Write(t.Context(), other.ID, nil, []*openfgav1.TupleKey{common.NewResourceTuple("user:alice", common.RelationGet, dashboardGroup, dashboardResource, "", "second")}))
	stream := &permissionResponseStream{ctx: t.Context()}
	require.NoError(t, srv.GetUserPermissions(&authzv1.GetUserPermissionsRequest{Namespace: "stacks-42", Subject: "user:alice"}, stream))
	require.Equal(t, []*authzv1.UserPermission{{Action: "dashboards:read", Scope: "dashboards:uid:second"}}, stream.permissions)
}

func TestUserPermissionsDoesNotCacheFailedRead(t *testing.T) {
	srv, ds, _ := newPermissionTestServer(t, []*openfgav1.TupleKey{common.NewResourceTuple("user:alice", common.RelationGet, dashboardGroup, dashboardResource, "", "dashboard")})
	enablePrincipalCache(srv)
	ds.failIterator = errors.New("read interrupted")
	stream := &permissionResponseStream{ctx: newContextWithNamespace()}
	require.Error(t, srv.GetUserPermissions(&authzv1.GetUserPermissionsRequest{Namespace: namespace, Subject: "user:alice"}, stream))
	require.Empty(t, stream.permissions)
	ds.failIterator = nil
	require.NotEmpty(t, permissionPairs(t, srv, "user:alice", nil, false))
}

func TestUserPermissionsUsesLegacyPermissionCacheFlag(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("enabled=%t", enabled), func(t *testing.T) {
			srv, ds, _ := newPermissionTestServer(t, nil, func(cfg *setting.Cfg) {
				cfg.RBAC.PermissionCache = enabled
				cfg.ZanzanaServer.CacheSettings.CheckQueryCacheEnabled = !enabled
				cfg.ZanzanaServer.CacheSettings.CheckQueryCacheTTL = time.Minute
				cfg.ZanzanaServer.CacheSettings.CheckCacheLimit = 100
				if enabled {
					cfg.ZanzanaServer.CacheSettings.CheckQueryCacheTTL = 0
					cfg.ZanzanaServer.CacheSettings.CheckCacheLimit = 0
				}
			})
			require.Empty(t, permissionPairs(t, srv, "user:nobody", nil, false))
			ds.reset()
			require.Empty(t, permissionPairs(t, srv, "user:nobody", nil, false))
			_, total := ds.counts()
			if enabled {
				require.Zero(t, total)
			} else {
				require.Equal(t, 1, total)
			}
		})
	}
}

func TestUserPermissionsPrincipalCacheIsolatesModels(t *testing.T) {
	old := common.NewFolderTuple("user:alice", common.RelationGet, "old")
	srv, ds, store := newPermissionTestServer(t, []*openfgav1.TupleKey{old})
	enablePrincipalCache(srv)
	require.True(t, permissionPairs(t, srv, "user:alice", nil, false)[[2]string{"folders:read", "folders:uid:old"}])
	require.NoError(t, ds.Write(t.Context(), store.ID, []*openfgav1.TupleKeyWithoutCondition{{User: old.User, Relation: old.Relation, Object: old.Object}}, []*openfgav1.TupleKey{common.NewFolderTuple("user:alice", common.RelationGet, "new")}))
	srv.storesMU.Lock()
	updated := srv.stores[namespace]
	updated.ModelID += "-next"
	srv.stores[namespace] = updated
	srv.storesMU.Unlock()
	ds.reset()
	got := permissionPairs(t, srv, "user:alice", nil, false)
	require.Equal(t, map[[2]string]bool{{"folders:read", "folders:uid:new"}: true}, got)
	counts, _ := ds.counts()
	require.Equal(t, map[string]int{"read": 1}, counts)
}

func TestUserPermissionsReusesSharedPrincipalGrants(t *testing.T) {
	srv, ds, _ := newPermissionTestServer(t, []*openfgav1.TupleKey{
		common.NewTypedTuple(common.TypeRole, "team:shared#member", common.RelationAssignee, "reader"),
		common.NewTypedTuple(common.TypeRole, "team:shared#member", common.RelationAssignee, "empty"),
		common.NewResourceTuple("role:reader#assignee", common.RelationGet, dashboardGroup, dashboardResource, "", "dashboard"),
	})
	enablePrincipalCache(srv)
	request := func(subject string) {
		stream := &permissionResponseStream{ctx: newContextWithNamespace()}
		require.NoError(t, srv.GetUserPermissions(&authzv1.GetUserPermissionsRequest{Namespace: namespace, Subject: subject, Teams: []string{"shared", "empty"}}, stream))
		require.Contains(t, stream.permissions, &authzv1.UserPermission{Action: "dashboards:read", Scope: "dashboards:uid:dashboard"})
	}
	request("user:alice")
	counts, total := ds.counts()
	require.Equal(t, map[string]int{"read": 5}, counts)
	require.Equal(t, 5, total)
	ds.reset()
	request("user:bob")
	counts, _ = ds.counts()
	require.Equal(t, 1, counts["read"], "Bob should read only his own grants; the team and role are shared")
	ds.reset()
	request("user:bob")
	counts, _ = ds.counts()
	require.Zero(t, counts["read"], "reuse empty user, team and role grants too")
}

func TestUserPermissionsEvictsSharedRoleAfterWrite(t *testing.T) {
	grant := common.NewResourceTuple("role:reader#assignee", common.RelationGet, dashboardGroup, dashboardResource, "", "dashboard")
	srv, ds, store := newPermissionTestServer(t, []*openfgav1.TupleKey{
		common.NewTypedTuple(common.TypeRole, "team:shared#member", common.RelationAssignee, "reader"), grant,
	})
	enablePrincipalCache(srv)
	request := func(subject string) map[[2]string]bool {
		stream := &permissionResponseStream{ctx: newContextWithNamespace()}
		require.NoError(t, srv.GetUserPermissions(&authzv1.GetUserPermissionsRequest{Namespace: namespace, Subject: subject, Teams: []string{"shared"}}, stream))
		got := map[[2]string]bool{}
		for _, p := range stream.permissions {
			got[[2]string{p.Action, p.Scope}] = true
		}
		return got
	}
	key := [2]string{"dashboards:read", "dashboards:uid:dashboard"}
	require.True(t, request("user:alice")[key])
	require.True(t, request("user:bob")[key])
	require.NoError(t, srv.WriteTuples(t.Context(), store, nil, []*openfgav1.TupleKeyWithoutCondition{{User: grant.User, Relation: grant.Relation, Object: grant.Object}}))
	ds.reset()
	require.False(t, request("user:alice")[key])
	require.False(t, request("user:bob")[key])
	counts, _ := ds.counts()
	require.Equal(t, 1, counts["read"], "only the changed role is reloaded; both users and the team remain reusable")
}
