package datasource

import (
	"context"
	"errors"
	"testing"

	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/authz"
	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/api/pluginproxy"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
	"github.com/grafana/grafana/pkg/services/authz/rbac"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/stretchr/testify/require"
	krequest "k8s.io/apiserver/pkg/endpoints/request"
)

type proxyAccessClient struct {
	authlib.AccessClient
	check func(context.Context, authlib.AuthInfo, authlib.CheckRequest, string) (authlib.CheckResponse, error)
}

func (c proxyAccessClient) Check(ctx context.Context, info authlib.AuthInfo, req authlib.CheckRequest, folder string) (authlib.CheckResponse, error) {
	return c.check(ctx, info, req, folder)
}
func proxyRouteAccessChecker(client authlib.AccessClient) pluginproxy.RouteAccessChecker {
	return newAuthorizerTestBuilder(client).checkProxyRouteAccess
}

func TestProxyRouteAccessChecker(t *testing.T) {
	for _, tc := range []struct {
		action      string
		subresource string
		verb        string
	}{
		{"datasources:query", "query", "create"},
		{"datasources:read", "", "get"},
		{"datasources:write", "", "update"},
		{"datasources:delete", "", "delete"},
		{"datasources.permissions:read", "", "get_permissions"},
		{"datasources.permissions:write", "", "set_permissions"},
		{"datasources.caching:read", "caching", "get"},
		{"datasources.caching:write", "caching", "update"},
		{"alert.rules.external:read", "alertrules", "get"},
		{"alert.rules.external:write", "alertrules", "update"},
		{"alert.instances.external:read", "alertinstances", "get"},
		{"alert.instances.external:write", "alertinstances", "update"},
		{"alert.notifications.external:read", "alertnotifications", "get"},
		{"alert.notifications.external:write", "alertnotifications", "update"},
		{"custom:action", "", "custom:action"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			user := &user.SignedInUser{UserUID: "user-1", OrgID: 1}
			calls := 0
			client := proxyAccessClient{check: func(ctx context.Context, gotUser authlib.AuthInfo, req authlib.CheckRequest, folder string) (authlib.CheckResponse, error) {
				calls++
				require.Same(t, user, gotUser)
				require.Equal(t, authlib.CheckRequest{Namespace: "stacks-11", Group: "test.datasource.grafana.app", Resource: "datasources", Name: "ds-1", Subresource: tc.subresource, Verb: tc.verb}, req)
				require.Empty(t, folder)
				return authlib.CheckResponse{Allowed: true}, nil
			}}
			check := proxyRouteAccessChecker(client)
			ctx := krequest.WithNamespace(t.Context(), "stacks-11")
			allowed, err := check(ctx, user, "ds-1", tc.action)
			require.NoError(t, err)
			require.True(t, allowed)
			require.Equal(t, 1, calls)
			// Repeated checks use the authenticated request context.
			allowed, err = check(ctx, user, "ds-1", tc.action)
			require.NoError(t, err)
			require.True(t, allowed)
			require.Equal(t, 2, calls)
		})
	}
	for _, backendErr := range []error{nil, errors.New("authz unavailable")} {
		check := proxyRouteAccessChecker(proxyAccessClient{check: func(context.Context, authlib.AuthInfo, authlib.CheckRequest, string) (authlib.CheckResponse, error) {
			return authlib.CheckResponse{}, backendErr
		}})
		allowed, err := check(krequest.WithNamespace(t.Context(), "stacks-11"), &user.SignedInUser{}, "ds-1", "custom:action")
		require.False(t, allowed)
		require.Equal(t, backendErr, err)
	}
}

type proxyLegacyClient func(legacyclient.LegacyCheckRequest) (bool, error)

func (f proxyLegacyClient) LegacyCheck(_ context.Context, req legacyclient.LegacyCheckRequest) (bool, error) {
	return f(req)
}

func TestProxyRouteLegacyDatasourceScope(t *testing.T) {
	const action = "datasources.id:read"
	ctx := krequest.WithNamespace(t.Context(), "stacks-11")
	for _, tc := range []struct {
		name                   string
		identityType           authlib.IdentityType
		subject                string
		orgID                  int64
		uid                    string
		wantCheck, wantAllowed bool
	}{
		{"matching UID", authlib.TypeServiceAccount, "sa-1", 1, "ds-1", true, true},
		{"different UID", authlib.TypeServiceAccount, "sa-1", 1, "ds-2", true, false},
		{"missing subject", authlib.TypeUser, "", 1, "ds-1", false, false},
		{"different org", authlib.TypeUser, "user-1", 2, "ds-1", false, false},
		{"direct policy", authlib.TypeAccessPolicy, "policy-1", 1, "ds-1", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &identity.StaticRequester{
				Type: tc.identityType, UserUID: tc.subject, Namespace: "stacks-11", OrgID: tc.orgID,
				AccessTokenClaims: &authn.Claims[authn.AccessTokenClaims]{Rest: authn.AccessTokenClaims{
					DelegatedPermissions: []string{"*.datasource.grafana.app:*"},
				}},
			}
			b := newAuthorizerTestBuilder(nil)
			checked := false
			b.cfg.ProxyLegacyAccessClient = proxyLegacyClient(func(req legacyclient.LegacyCheckRequest) (bool, error) {
				checked = true
				require.Equal(t, "service-account:sa-1", req.Subject)
				return req.Evaluator.Evaluate(map[string][]string{action: {"datasources:uid:ds-1"}}), nil
			})
			allowed, err := b.checkProxyRouteAccess(ctx, caller, tc.uid, action)
			require.NoError(t, err)
			require.Equal(t, tc.wantCheck, checked)
			require.Equal(t, tc.wantAllowed, allowed)
		})
	}
}

func TestProxyRouteMappedActionNeverRetries(t *testing.T) {
	ctx := krequest.WithNamespace(t.Context(), "stacks-11")
	caller := &identity.StaticRequester{
		Type: authlib.TypeUser, UserUID: "user-1", Namespace: "stacks-11", OrgID: 1,
		AccessTokenClaims: &authn.Claims[authn.AccessTokenClaims]{Rest: authn.AccessTokenClaims{DelegatedPermissions: []string{"*.datasource.grafana.app:*"}}},
	}
	for _, backendErr := range []error{nil, errors.New("authz unavailable")} {
		b := newAuthorizerTestBuilder(proxyAccessClient{check: func(context.Context, authlib.AuthInfo, authlib.CheckRequest, string) (authlib.CheckResponse, error) {
			return authlib.CheckResponse{}, backendErr
		}})
		b.cfg.ProxyLegacyAccessClient = proxyLegacyClient(func(legacyclient.LegacyCheckRequest) (bool, error) {
			t.Fatal("a denied datasource check must not retry through LegacyCheck")
			return false, nil
		})
		allowed, err := b.checkProxyRouteAccess(ctx, caller, "ds-1", "datasources:query")
		require.False(t, allowed)
		require.Equal(t, backendErr, err)
	}
}

func TestProxyRouteDelegatedActions(t *testing.T) {
	for _, scope := range []string{"", "/datasources", "/datasources/query", "/datasources/alertrules", "/datasources/alertinstances", "/datasources/alertnotifications"} {
		for _, grantedVerb := range []string{"create", "get", "update"} {
			t.Run(scope+":"+grantedVerb, func(t *testing.T) {
				caller := authn.NewIDTokenAuthInfo(
					authn.Claims[authn.AccessTokenClaims]{
						Claims: jwt.Claims{Subject: "service"},
						Rest: authn.AccessTokenClaims{Namespace: "stacks-11", DelegatedPermissions: []string{
							"*.datasource.grafana.app" + scope + ":" + grantedVerb,
						}},
					},
					&authn.Claims[authn.IDTokenClaims]{
						Claims: jwt.Claims{Subject: "user:user-1"},
						Rest:   authn.IDTokenClaims{Namespace: "stacks-11"},
					},
				)
				check := proxyRouteAccessChecker(proxyAccessClient{check: func(_ context.Context, _ authlib.AuthInfo, req authlib.CheckRequest, _ string) (authlib.CheckResponse, error) {
					// Mirror authlib's service check; the real client also checks user permissions.
					result := authz.CheckServicePermissions(caller, req.Group, req.Resource, req.Subresource, req.Verb)
					require.False(t, result.ServiceCall, "user permissions must still be checked")
					return authlib.CheckResponse{Allowed: result.Allowed}, nil
				}})
				for _, tc := range []struct {
					action      string
					subresource string
					verb        string
				}{
					{"datasources:query", "query", "create"},
					{"datasources:write", "", "update"},
					{"alert.rules.external:read", "alertrules", "get"},
					{"alert.rules.external:write", "alertrules", "update"},
					{"alert.instances.external:read", "alertinstances", "get"},
					{"alert.instances.external:write", "alertinstances", "update"},
					{"alert.notifications.external:read", "alertnotifications", "get"},
					{"alert.notifications.external:write", "alertnotifications", "update"},
				} {
					allowed, err := check(krequest.WithNamespace(t.Context(), "stacks-11"), &user.SignedInUser{}, "ds-1", tc.action)
					require.NoError(t, err)
					want := tc.verb == grantedVerb && (scope == "" || scope == "/datasources" || scope == "/datasources/"+tc.subresource)
					require.Equal(t, want, allowed, tc.action)
				}
			})
		}
	}
}

func TestProxyRouteAccessCheckerTenantScope(t *testing.T) {
	var namespaces []string
	client := proxyAccessClient{check: func(_ context.Context, _ authlib.AuthInfo, req authlib.CheckRequest, _ string) (authlib.CheckResponse, error) {
		namespaces = append(namespaces, req.Namespace)
		return authlib.CheckResponse{Allowed: true}, nil
	}}
	check := proxyRouteAccessChecker(client)
	for _, namespace := range []string{"default", "org-2", "stacks-11", "stacks-22", "stacks-11"} {
		allowed, err := check(krequest.WithNamespace(t.Context(), namespace), &user.SignedInUser{}, "same-uid", "datasources:query")
		require.NoError(t, err)
		require.True(t, allowed)
	}
	require.Equal(t, []string{"default", "org-2", "stacks-11", "stacks-22", "stacks-11"}, namespaces)

	allowed, err := check(t.Context(), &user.SignedInUser{}, "same-uid", "datasources:query")
	require.Error(t, err)
	require.False(t, allowed)
	require.Len(t, namespaces, 5, "a missing namespace must not reach authz")
}

// Every route action the proxy translates must resolve back to the same
// datasource-scoped action in the authz mapper, otherwise authz denies the route.
func TestProxyRouteChecksRoundTrip(t *testing.T) {
	reg := rbac.NewMapperRegistry()
	for _, group := range []string{"datasource.grafana.app", "prometheus.datasource.grafana.app", "grafana-pyroscope-datasource.datasource.grafana.app"} {
		for action, check := range proxyRouteChecks {
			t.Run(group+"/"+action, func(t *testing.T) {
				mapping, ok := reg.Get(group, "datasources", check.subresource)
				require.True(t, ok, "no mapping for subresource %q", check.subresource)
				got, ok := mapping.Action(check.verb)
				require.True(t, ok, "no action for verb %q", check.verb)
				require.Equal(t, action, got)
				require.Equal(t, "datasources:uid:ds-1", mapping.Scope("ds-1"))
			})
		}
	}
}
