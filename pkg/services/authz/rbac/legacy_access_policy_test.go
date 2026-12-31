package rbac

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/fullstorydev/grpchan/inprocgrpc"
	authnlib "github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/acimpl"
	acmock "github.com/grafana/grafana/pkg/services/accesscontrol/mock"
	"github.com/grafana/grafana/pkg/services/accesscontrol/permreg"
	"github.com/grafana/grafana/pkg/services/authn"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
	authzv1 "github.com/grafana/grafana/pkg/services/authz/proto/v1"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
)

func TestLegacyCheckAccessPolicyParity(t *testing.T) {
	for _, mode := range []struct {
		name            string
		primary, shadow bool
	}{
		{name: "local"}, {name: "primary", primary: true}, {name: "shadow", primary: true, shadow: true},
	} {
		t.Run(mode.name, func(t *testing.T) {
			featuremgmt.WithFlagValues(t, map[string]any{
				featuremgmt.FlagAuthzUseLegacyCheck:       mode.primary,
				featuremgmt.FlagAuthzUseLegacyCheckShadow: mode.shadow,
			})
			for _, tc := range []struct {
				name                              string
				evaluator                         accesscontrol.Evaluator
				empty, withoutDependency, allowed bool
			}{
				{name: "granted scope", evaluator: accesscontrol.EvalPermission("test:read", "folders:uid:allowed"), allowed: true},
				{name: "other scope", evaluator: accesscontrol.EvalPermission("test:read", "folders:uid:other")},
				{name: "missing action", evaluator: accesscontrol.EvalPermission("test:write")},
				{name: "action only", evaluator: accesscontrol.EvalPermission("action:only"), allowed: true},
				{name: "empty all", evaluator: accesscontrol.EvalAll(), allowed: true},
				{name: "empty permissions", evaluator: accesscontrol.EvalPermission("test:read"), empty: true},
				{name: "empty permissions empty all", evaluator: accesscontrol.EvalAll(), empty: true},
				{name: "resolver dependency", evaluator: accesscontrol.EvalPermission("test:read", "test:id:target"), allowed: true},
				{name: "missing resolver dependency", evaluator: accesscontrol.EvalPermission("test:read", "test:id:target"), withoutDependency: true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					permissions := map[string][]string{"test:read": {"folders:uid:allowed"}, "folders:read": {"folders:uid:allowed"}, "action:only": {""}}
					if tc.empty {
						permissions = nil
					}
					if tc.withoutDependency {
						delete(permissions, "folders:read")
					}
					requester := &authn.Identity{ID: "policy-1", UID: "policy-1", Type: types.TypeAccessPolicy, OrgID: 12, Namespace: "*",
						Permissions:       map[int64]map[string][]string{12: permissions},
						AccessTokenClaims: &authnlib.Claims[authnlib.AccessTokenClaims]{Rest: authnlib.AccessTokenClaims{Permissions: []string{"fixed:policy", "action:only"}}},
					}
					ac := acimpl.ProvideAccessControlTest()
					var without accesscontrol.AccessControl
					ac.RegisterScopeAttributeResolver("test:id:", accesscontrol.WithRequiredActions(accesscontrol.ScopeAttributeResolverFunc(
						func(ctx context.Context, orgID int64, _ string) ([]string, error) {
							checked, err := identity.GetRequester(ctx)
							require.NoError(t, err)
							require.Equal(t, "access-policy:policy-1", checked.GetUID())
							require.Equal(t, requester.GetID(), checked.GetID())
							require.Equal(t, types.TypeAccessPolicy, checked.GetIdentityType())
							require.Equal(t, requester.GetOrgRole(), checked.GetOrgRole())
							require.False(t, checked.GetIsGrafanaAdmin())
							require.Equal(t, int64(12), orgID)
							require.Equal(t, permissions, checked.GetPermissions())
							allowed, err := without.Evaluate(ctx, checked, accesscontrol.EvalPermission("folders:read", "folders:uid:allowed"))
							if err != nil {
								return nil, err
							}
							if !allowed {
								return []string{"folders:uid:denied"}, nil
							}
							return []string{"folders:uid:allowed"}, nil
						}), "folders:read"))
					service, scopeResolverErr := NewTestService("unused", nil, nil).WithLegacyScopeResolvers(acimpl.ProvideScopeResolverRegistry(ac), types.OrgNamespaceFormatter)
					require.NoError(t, scopeResolverErr)
					service.store, service.permissionStore = nil, nil
					registry := permreg.ProvidePermissionRegistry()
					require.NoError(t, registry.RegisterPermission("action:only", ""))
					roles := &acmock.Mock{GetRoleByNameFunc: func(ctx context.Context, orgID int64, name string) (*accesscontrol.RoleDTO, error) {
						require.Equal(t, int64(12), orgID)
						require.Equal(t, "fixed:policy", name)
						return &accesscontrol.RoleDTO{Permissions: []accesscontrol.Permission{
							{Action: "test:read", Scope: "folders:uid:allowed"},
							{Action: "folders:read", Scope: "folders:uid:allowed"},
							{Action: "test:write", Scope: "folders:uid:allowed"},
						}}, nil
					}}
					service = service.WithLegacyTokenPermissions(NewTokenPermissionExpander(roles, registry, NewMapperRegistry(), log.NewNopLogger()))
					client := &accessPolicyCheckClient{LegacyUserPermissionsClient: newEmbeddedLegacyCheckTestClient(t, service)}
					require.NoError(t, ac.SetLegacyCheckClient(client, types.OrgNamespaceFormatter, nil))
					without = ac.WithoutResolvers()
					synctest.Test(t, func(t *testing.T) {
						allowed, err := ac.Evaluate(identity.WithRequester(t.Context(), requester), requester, tc.evaluator)
						require.NoError(t, err)
						require.Equal(t, tc.allowed, allowed)
						synctest.Wait()
						if mode.primary {
							require.NotEmpty(t, client.results)
							result := client.results[len(client.results)-1]
							require.NoError(t, result.err)
							require.Equal(t, tc.allowed, result.allowed)
						}
					})
				})
			}
		})
	}
}

type accessPolicyCheckResult struct {
	allowed bool
	err     error
}
type accessPolicyCheckClient struct {
	legacyclient.LegacyUserPermissionsClient
	mu      sync.Mutex
	results []accessPolicyCheckResult
}

func (c *accessPolicyCheckClient) LegacyCheck(ctx context.Context, req legacyclient.LegacyCheckRequest) (bool, error) {
	allowed, err := c.LegacyUserPermissionsClient.LegacyCheck(ctx, req)
	c.mu.Lock()
	c.results = append(c.results, accessPolicyCheckResult{allowed, err})
	c.mu.Unlock()
	return allowed, err
}

func TestLegacyCheckAccessPolicyValidation(t *testing.T) {
	service, scopeResolverErr := NewTestService("unused", nil, nil).WithLegacyScopeResolvers(nil, types.OrgNamespaceFormatter)
	require.NoError(t, scopeResolverErr)
	service.store, service.permissionStore = nil, nil
	registry := permreg.ProvidePermissionRegistry()
	require.NoError(t, registry.RegisterPermission("folders:read", "folders:uid:"))
	service = service.WithLegacyTokenPermissions(NewTokenPermissionExpander(nil, registry, NewMapperRegistry(), log.NewNopLogger()))
	for _, tc := range []struct {
		name      string
		modify    func(*legacyclient.LegacyCheckRequest)
		remote    bool
		wantError string
	}{
		{name: "remote cannot assert permissions", remote: true},
		{name: "profile", modify: func(r *legacyclient.LegacyCheckRequest) {
			r.InternalIdentity.Profile = legacyclient.LegacyInternalIdentityService
		}},
		{name: "background", modify: func(r *legacyclient.LegacyCheckRequest) {
			r.InternalIdentity.Background = &legacyclient.LegacyBackgroundIdentity{}
		}},
		{name: "subject", modify: func(r *legacyclient.LegacyCheckRequest) { r.Subject = "access-policy:policy-1" }},
		{name: "restriction", modify: func(r *legacyclient.LegacyCheckRequest) { r.Restriction = &legacyclient.LegacyActionRestriction{} }},
		{name: "missing UID", wantError: "access policy UID must not be empty", modify: func(r *legacyclient.LegacyCheckRequest) { r.InternalIdentity.AccessPolicy.UID = "" }},
		{name: "typed UID", wantError: "access policy UID must not contain ':'; provide the UID without an identity type prefix", modify: func(r *legacyclient.LegacyCheckRequest) { r.InternalIdentity.AccessPolicy.UID = "user:1" }},
		{name: "different stack", modify: func(r *legacyclient.LegacyCheckRequest) { r.Namespace = "stacks-123" }},
		{name: "different organization", modify: func(r *legacyclient.LegacyCheckRequest) { r.RequesterOrgID = new(int64(13)) }},
		{name: "global organization", modify: func(r *legacyclient.LegacyCheckRequest) { r.RequesterOrgID = new(int64(0)) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := newEmbeddedLegacyCheckTestClient(t, service)
			if tc.remote {
				channel := &inprocgrpc.Channel{}
				authzv1.RegisterLegacyAuthzServiceServer(channel, service)
				client = legacyclient.NewLegacyClient(channel)
			}
			req := legacyclient.LegacyCheckRequest{
				Namespace: "org-12", RequesterOrgID: new(int64(12)), Evaluator: accesscontrol.EvalPermission("folders:read"),
				InternalIdentity: &legacyclient.LegacyInternalIdentity{AccessPolicy: &legacyclient.LegacyAccessPolicyIdentity{
					UID: "policy-1", TokenPermissions: []string{"folders:read"}, AllowedActions: []string{"folders:read"},
				}},
			}
			if tc.modify != nil {
				tc.modify(&req)
			}
			allowed, err := client.LegacyCheck(t.Context(), req)
			require.Error(t, err)
			require.False(t, allowed)
			if tc.wantError != "" {
				require.ErrorContains(t, err, tc.wantError)
			}
			if tc.remote {
				require.ErrorContains(t, err, "require the embedded server")
			}
		})
	}
}

func TestLegacyCheckAccessPolicyTokenGrants(t *testing.T) {
	registry := permreg.ProvidePermissionRegistry()
	require.NoError(t, registry.RegisterPermission("folders:read", "folders:uid:"))
	roles := &acmock.Mock{GetRoleByNameFunc: func(context.Context, int64, string) (*accesscontrol.RoleDTO, error) {
		return nil, accesscontrol.ErrRoleNotFound
	}}
	service, scopeResolverErr := NewTestService("unused", nil, nil).
		WithLegacyScopeResolvers(nil, types.OrgNamespaceFormatter)
	require.NoError(t, scopeResolverErr)
	service = service.WithLegacyTokenPermissions(NewTokenPermissionExpander(roles, registry, NewMapperRegistry(), log.NewNopLogger()))
	client := newEmbeddedLegacyCheckTestClient(t, service)
	for _, tc := range []struct {
		name           string
		grants         []string
		allowedActions []string
		wantAllowed    bool
	}{
		{name: "granted action", grants: []string{"folders:read"}, allowedActions: []string{"folders:read"}, wantAllowed: true},
		{name: "same policy without token grants", allowedActions: []string{"folders:read"}},
		{name: "unknown action", grants: []string{"unknown:read"}, allowedActions: []string{"folders:read"}},
		{name: "unknown role", grants: []string{"fixed:unknown:reader"}, allowedActions: []string{"folders:read"}},
		{name: "empty action filter", grants: []string{"folders:read"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			allowed, err := client.LegacyCheck(t.Context(), legacyclient.LegacyCheckRequest{
				Namespace: "org-12", RequesterOrgID: new(int64(12)), Evaluator: accesscontrol.EvalPermission("folders:read"),
				InternalIdentity: &legacyclient.LegacyInternalIdentity{AccessPolicy: &legacyclient.LegacyAccessPolicyIdentity{
					UID: "policy-1", TokenPermissions: tc.grants, AllowedActions: tc.allowedActions,
				}},
			})
			require.NoError(t, err)
			require.Equal(t, tc.wantAllowed, allowed)
		})
	}
}
