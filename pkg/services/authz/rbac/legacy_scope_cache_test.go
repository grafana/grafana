package rbac

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/acimpl"
	"github.com/grafana/grafana/pkg/services/accesscontrol/shadow"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
	"github.com/grafana/grafana/pkg/services/sqlstore"
)

func TestLegacyScopeCacheRefresh(t *testing.T) {
	for _, tc := range []struct {
		name       string
		skipCache  bool
		invalidate bool
		expire     bool
		want       string
		wantCalls  int
	}{
		{name: "reuse across checks", want: "folders:uid:before", wantCalls: 1},
		{name: "skip cache refreshes", skipCache: true, want: "folders:uid:after", wantCalls: 2},
		{name: "invalidation refreshes", invalidate: true, want: "folders:uid:after", wantCalls: 2},
		{name: "expiry refreshes", expire: true, want: "folders:uid:after", wantCalls: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := NewTestService("checked-user", nil, nil)
			synctest.Test(t, func(t *testing.T) {
				registry := accesscontrol.NewScopeResolverRegistry()
				calls := 0
				current := []string{"folders:uid:before"}
				registry.Register("test:id:", accesscontrol.CacheableScopeAttributeResolverFunc(func(context.Context, int64, string) ([]string, error) {
					calls++
					return current, nil
				}))
				s, scopeResolverErr := base.WithLegacyScopeResolvers(registry, types.OrgNamespaceFormatter)
				require.NoError(t, scopeResolverErr)

				req := scopeCacheRequest()
				resolve := func() []string {
					t.Helper()
					got, err := s.newLegacyScopeMutator(req, nil)(scopeCacheContext(t), "test:id:one")
					require.NoError(t, err)
					return got
				}
				got := resolve()
				require.Equal(t, current, got)
				got[0] = "mutated by caller"
				current[0] = "folders:uid:after"
				if tc.invalidate {
					registry.Invalidate()
				}
				if tc.expire {
					time.Sleep(legacyScopeCacheTTL)
				}
				req.skipCache = tc.skipCache
				require.Equal(t, []string{tc.want}, resolve())
				req.skipCache = false
				require.Equal(t, []string{tc.want}, resolve())
				require.Equal(t, tc.wantCalls, calls)

				req.namespace.Value = "another-stack"
				_, err := s.newLegacyScopeMutator(req, nil)(scopeCacheContext(t), "test:id:one")
				require.ErrorContains(t, err, "does not belong to embedded scope resolvers")
				require.Equal(t, tc.wantCalls, calls)
			})
		})
	}
}

func TestLegacyScopeCacheEligibility(t *testing.T) {
	for _, tc := range []struct {
		name        string
		unmarked    bool
		permissions bool
		transaction bool
		resolveErr  error
	}{
		{name: "unmarked resolver", unmarked: true},
		{name: "permission-dependent resolver", permissions: true},
		{name: "transaction-local result", transaction: true},
		{name: "resolver error", resolveErr: errors.New("lookup failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			fn := accesscontrol.CacheableScopeAttributeResolverFunc(func(context.Context, int64, string) ([]string, error) {
				calls++
				return []string{"folders:uid:parent"}, tc.resolveErr
			})
			var resolver accesscontrol.ScopeAttributeResolver = fn
			if tc.unmarked {
				resolver = accesscontrol.ScopeAttributeResolverFunc(fn)
			}
			if tc.permissions {
				resolver = &permissionDependentCacheResolver{CacheableScopeAttributeResolverFunc: fn}
			}
			registry := accesscontrol.NewScopeResolverRegistry()
			registry.Register("test:id:", resolver)
			s, scopeResolverErr := NewTestService("checked-user", nil, nil).WithLegacyScopeResolvers(registry, types.OrgNamespaceFormatter)
			require.NoError(t, scopeResolverErr)

			ctx := scopeCacheContext(t)
			if tc.transaction {
				ctx = context.WithValue(ctx, sqlstore.ContextSessionKey{}, &sqlstore.DBSession{})
			}
			for range 2 {
				_, err := s.newLegacyScopeMutator(scopeCacheRequest(), nil)(ctx, "test:id:one")
				if tc.resolveErr != nil {
					require.ErrorIs(t, err, tc.resolveErr)
				} else {
					require.NoError(t, err)
				}
			}
			require.Equal(t, 2, calls)
			require.Zero(t, s.legacyScopeCache.entries.Len())
		})
	}
}

type permissionDependentCacheResolver struct {
	accesscontrol.CacheableScopeAttributeResolverFunc
}

func (*permissionDependentCacheResolver) RequiredActions() []string {
	return []string{"folders:read"}
}

func scopeCacheRequest() legacyScopeRequest {
	return legacyScopeRequest{
		namespace:    types.NamespaceInfo{Value: "org-12", OrgID: 12},
		identityType: types.TypeUser,
		userUID:      "checked-user",
	}
}

func scopeCacheContext(t *testing.T) context.Context {
	return request.WithNamespace(legacyCheckContext(t), "org-12")
}

func TestLegacyScopeCacheInvalidatesInflightResolution(t *testing.T) {
	for _, replace := range []bool{false, true} {
		t.Run(fmt.Sprintf("replaceResolver=%t", replace), func(t *testing.T) {
			base := NewTestService("checked-user", nil, nil)
			synctest.Test(t, func(t *testing.T) {
				registry := accesscontrol.NewScopeResolverRegistry()
				release := make(chan struct{})
				calls := 0
				resolver := accesscontrol.CacheableScopeAttributeResolverFunc(func(context.Context, int64, string) ([]string, error) {
					calls++
					if calls == 1 {
						<-release
						return []string{"folders:uid:old"}, nil
					}
					return []string{"folders:uid:new"}, nil
				})
				registry.Register("test:id:", resolver)
				s, scopeResolverErr := base.WithLegacyScopeResolvers(registry, types.OrgNamespaceFormatter)
				require.NoError(t, scopeResolverErr)

				resolve := func() ([]string, error) {
					return s.newLegacyScopeMutator(scopeCacheRequest(), nil)(scopeCacheContext(t), "test:id:one")
				}
				var old []string
				var oldErr error
				go func() { old, oldErr = resolve() }()
				synctest.Wait()
				if replace {
					registry.Register("test:id:", resolver)
				} else {
					registry.Invalidate()
				}
				fresh, err := resolve()
				require.NoError(t, err)
				require.Equal(t, []string{"folders:uid:new"}, fresh)
				close(release)
				synctest.Wait()
				require.NoError(t, oldErr)
				require.Equal(t, []string{"folders:uid:old"}, old)
				got, err := resolve()
				require.NoError(t, err)
				require.Equal(t, fresh, got)
				require.Equal(t, 2, calls)
			})
		})
	}
}

func TestLegacyScopeCacheOwnership(t *testing.T) {
	ac := acimpl.ProvideAccessControlTest()
	calls := 0
	ac.RegisterScopeAttributeResolver("test:id:", accesscontrol.CacheableScopeAttributeResolverFunc(func(context.Context, int64, string) ([]string, error) {
		calls++
		return []string{"folders:uid:parent"}, nil
	}))
	grants := []accesscontrol.Permission{{Action: "folders:read", Scope: "folders:uid:parent"}}
	s, scopeResolverErr := NewTestService("checked-user", grants, nil).WithLegacyScopeResolvers(acimpl.ProvideScopeResolverRegistry(ac), types.OrgNamespaceFormatter)
	require.NoError(t, scopeResolverErr)

	evaluator := accesscontrol.EvalPermission("folders:read", "test:id:one")
	requester := &identity.StaticRequester{OrgID: 12, Permissions: map[int64]map[string][]string{12: {"folders:read": {"folders:uid:parent"}}}}
	allowed, err := ac.Evaluate(t.Context(), requester, evaluator)
	require.NoError(t, err)
	require.True(t, allowed)
	require.Equal(t, 1, calls)

	client := newEmbeddedLegacyCheckTestClient(t, s)
	orgID := int64(12)
	req := legacyclient.LegacyCheckRequest{Namespace: "org-12", Subject: "user:checked-user", RequesterOrgID: &orgID, Evaluator: evaluator}
	for _, ctx := range []context.Context{t.Context(), shadow.WithContext(t.Context()), t.Context()} {
		allowed, err := client.LegacyCheck(ctx, req)
		require.NoError(t, err)
		require.True(t, allowed)
		require.Equal(t, 2, calls, "AuthZ owns one cache shared by primary and shadow, independent of local AccessControl")
	}
	ac.InvalidateResolverCache(12, "test:id:one")
	allowed, err = client.LegacyCheck(t.Context(), req)
	require.NoError(t, err)
	require.True(t, allowed)
	require.Equal(t, 3, calls)

	other, scopeResolverErr := s.WithLegacyScopeResolvers(accesscontrol.NewScopeResolverRegistry(), types.OrgNamespaceFormatter)
	require.NoError(t, scopeResolverErr)

	require.NotSame(t, s.legacyScopeCache, other.legacyScopeCache)
}

func TestLegacyScopeCacheBoundsAndKeys(t *testing.T) {
	c, err := newLegacyScopeCache()
	require.NoError(t, err)
	key := newLegacyScopeCacheKey(types.NamespaceInfo{Value: "stack-a", OrgID: 1}, "test:id:one", 1)
	c.set(key, []string{"test:uid:one"})
	for _, other := range []legacyScopeCacheKey{
		{namespace: "stack-b", orgID: 1, scope: key.scope, revision: 1},
		{namespace: key.namespace, orgID: 2, scope: key.scope, revision: 1},
		{namespace: key.namespace, orgID: 1, scope: "test:id:two", revision: 1},
		{namespace: key.namespace, orgID: 1, scope: key.scope, revision: 2},
	} {
		_, ok := c.get(other)
		require.False(t, ok)
	}
	for i := range legacyScopeCacheSize {
		c.set(legacyScopeCacheKey{scope: fmt.Sprintf("test:id:%d", i)}, nil)
	}
	require.Equal(t, legacyScopeCacheSize, c.entries.Len())
	_, ok := c.get(key)
	require.False(t, ok, "oldest entry is evicted")
}
