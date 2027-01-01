package iam

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/endpoints/request"

	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	legacyiamv0 "github.com/grafana/grafana/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/registry/apis/iam/sso"
)

// fakeAccessClient is a mock implementation of types.AccessClient for testing.
type fakeAccessClient struct {
	checkFunc func(ctx context.Context, id types.AuthInfo, req types.CheckRequest, folder string) (types.CheckResponse, error)
}

func (f *fakeAccessClient) Check(ctx context.Context, id types.AuthInfo, req types.CheckRequest, folder string) (types.CheckResponse, error) {
	if f.checkFunc != nil {
		return f.checkFunc(ctx, id, req, folder)
	}
	return types.CheckResponse{Allowed: false}, nil
}

func (f *fakeAccessClient) Compile(ctx context.Context, id types.AuthInfo, req types.ListRequest) (types.ItemChecker, types.Zookie, error) {
	return nil, types.NoopZookie{}, nil
}

func (f *fakeAccessClient) BatchCheck(ctx context.Context, id types.AuthInfo, req types.BatchCheckRequest) (types.BatchCheckResponse, error) {
	return types.BatchCheckResponse{}, nil
}

// authorizerScenario captures the per-resource configuration used to drive the shared test logic.
type authorizerScenario struct {
	name             string
	newAuthorizer    func(types.AccessClient) authorizer.Authorizer
	group            string
	resource         string
	resourceName     string
	subResources     []string // subresources that trigger the custom check
	deniedReason     string   // reason string returned when the custom check denies
	checkRequestVerb string   // verb expected in the CheckRequest built for the custom check
}

var authorizerScenarios = []authorizerScenario{
	{
		name:             "team",
		newAuthorizer:    newTeamAuthorizer,
		group:            iamv0.TeamResourceInfo.GroupResource().Group,
		resource:         iamv0.TeamResourceInfo.GroupResource().Resource,
		resourceName:     "team-abc",
		subResources:     []string{"members", "groups"},
		deniedReason:     "requires team getpermissions",
		checkRequestVerb: "get_permissions",
	},
	{
		name:             "user",
		newAuthorizer:    newUserAuthorizer,
		group:            iamv0.UserResourceInfo.GroupResource().Group,
		resource:         iamv0.UserResourceInfo.GroupResource().Resource,
		resourceName:     "user-xyz",
		subResources:     []string{"teams", "status"},
		deniedReason:     "requires user get",
		checkRequestVerb: "get", // shared tests use verb "get"; update verb tested separately
	},
	{
		name:             "serviceaccount",
		newAuthorizer:    newServiceAccountAuthorizer,
		group:            iamv0.ServiceAccountResourceInfo.GroupResource().Group,
		resource:         iamv0.ServiceAccountResourceInfo.GroupResource().Resource,
		resourceName:     "sa-abc",
		subResources:     []string{"tokens"},
		deniedReason:     "requires serviceaccount get",
		checkRequestVerb: "get",
	},
}

// newTestAuthInfo returns a minimal AuthInfo for use in authorization tests.
func newTestAuthInfo() types.AuthInfo {
	return authn.NewIDTokenAuthInfo(
		authn.Claims[authn.AccessTokenClaims]{},
		&authn.Claims[authn.IDTokenClaims]{},
	)
}

func TestWhoamiAuthorizer(t *testing.T) {
	authz := newWhoamiAuthorizer()
	for _, tc := range []struct {
		name         string
		verb         string
		resourceName string
		subresource  string
		namespace    string
		noIdentity   bool
		want         authorizer.Decision
	}{
		{name: "list", verb: "list", want: authorizer.DecisionAllow},
		{name: "get", verb: "get", want: authorizer.DecisionAllow},
		{name: "permissions", verb: "get", resourceName: "permissions", want: authorizer.DecisionAllow},
		{name: "permissions missing identity", verb: "get", resourceName: "permissions", noIdentity: true, want: authorizer.DecisionDeny},
		{name: "permissions list", verb: "list", resourceName: "permissions", want: authorizer.DecisionDeny},
		{name: "permissions create", verb: "create", resourceName: "permissions", want: authorizer.DecisionDeny},
		{name: "permissions watch", verb: "watch", resourceName: "permissions", want: authorizer.DecisionDeny},
		{name: "permissions subresource", verb: "get", resourceName: "permissions", subresource: "other", want: authorizer.DecisionDeny},
		{name: "permissions namespaced", verb: "get", resourceName: "permissions", namespace: "org-1", want: authorizer.DecisionDeny},
		{name: "missing identity", verb: "list", noIdentity: true, want: authorizer.DecisionDeny},
		{name: "create", verb: "create", want: authorizer.DecisionDeny},
		{name: "watch", verb: "watch", want: authorizer.DecisionDeny},
		{name: "named resource", verb: "get", resourceName: "other", want: authorizer.DecisionDeny},
		{name: "subresource", verb: "get", subresource: "permissions", want: authorizer.DecisionDeny},
		{name: "namespaced", verb: "list", namespace: "default", want: authorizer.DecisionDeny},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if !tc.noIdentity {
				ctx = types.WithAuthInfo(ctx, newTestAuthInfo())
			}
			decision, _, err := authz.Authorize(ctx, authorizer.AttributesRecord{
				ResourceRequest: true, Resource: "whoami", Verb: tc.verb,
				Name: tc.resourceName, Subresource: tc.subresource, Namespace: tc.namespace,
			})
			require.NoError(t, err)
			require.Equal(t, tc.want, decision)
		})
	}
}

func TestWhoamiAuthorizerPermissionsRequest(t *testing.T) {
	factory := &request.RequestInfoFactory{APIPrefixes: sets.NewString("apis")}
	req := httptest.NewRequest(http.MethodGet, "/apis/iam.grafana.app/v0alpha1/whoami/permissions", nil)
	info, err := factory.NewRequestInfo(req)
	require.NoError(t, err)

	ctx := types.WithAuthInfo(req.Context(), newTestAuthInfo())
	decision, _, err := newWhoamiAuthorizer().Authorize(ctx, authorizer.AttributesRecord{
		ResourceRequest: info.IsResourceRequest,
		APIGroup:        info.APIGroup,
		APIVersion:      info.APIVersion,
		Resource:        info.Resource,
		Name:            info.Name,
		Subresource:     info.Subresource,
		Namespace:       info.Namespace,
		Verb:            info.Verb,
		Path:            info.Path,
	})
	require.NoError(t, err)
	require.Equal(t, authorizer.DecisionAllow, decision)
}

func TestAllowSelfAuthorizerAllowsCurrentUserPermissions(t *testing.T) {
	base := authorizer.AuthorizerFunc(func(context.Context, authorizer.Attributes) (authorizer.Decision, string, error) {
		return authorizer.DecisionDeny, "base authorizer", nil
	})
	authz := allowSelfAuthorizer(base)
	ctx := types.WithAuthInfo(t.Context(), newTestAuthInfo())
	attr := authorizer.AttributesRecord{
		ResourceRequest: true,
		Verb:            "get",
		APIGroup:        iamv0.UserResourceInfo.GroupResource().Group,
		Resource:        iamv0.UserResourceInfo.GroupResource().Resource,
		Subresource:     "permissions",
		Namespace:       "org-1",
		Name:            "~",
	}

	decision, _, err := authz.Authorize(ctx, attr)

	require.NoError(t, err)
	require.Equal(t, authorizer.DecisionAllow, decision)
}

func TestAllowSelfAuthorizerDelegatesOtherRequests(t *testing.T) {
	base := authorizer.AuthorizerFunc(func(context.Context, authorizer.Attributes) (authorizer.Decision, string, error) {
		return authorizer.DecisionDeny, "base authorizer", nil
	})
	authz := allowSelfAuthorizer(base)
	ctx := types.WithAuthInfo(t.Context(), newTestAuthInfo())

	for _, attr := range []authorizer.AttributesRecord{
		{ResourceRequest: true, Verb: "update", Resource: "users", Subresource: "permissions", Name: "~"},
		{ResourceRequest: true, Verb: "get", Resource: "users", Subresource: "permissions", Name: "u1"},
		{ResourceRequest: true, Verb: "get", Resource: "users", Subresource: "other", Name: "~"},
	} {
		decision, reason, err := authz.Authorize(ctx, attr)
		require.NoError(t, err)
		require.Equal(t, authorizer.DecisionDeny, decision)
		require.Equal(t, "base authorizer", reason)
	}
}

func TestTeamLBACRuleAuthorizer(t *testing.T) {
	baseCalled := false
	base := authorizer.AuthorizerFunc(func(context.Context, authorizer.Attributes) (authorizer.Decision, string, error) {
		baseCalled = true
		return authorizer.DecisionAllow, "", nil
	})
	authz := newTeamLBACRuleAuthorizer(base)
	forSubject := authorizer.AttributesRecord{
		ResourceRequest: true,
		Verb:            "get",
		APIGroup:        "iam.grafana.app",
		Resource:        "teamlbacrules",
		Subresource:     "for-subject",
		Namespace:       "default",
		Name:            "prometheus.datasource-a",
	}

	t.Run("denies a request without an authenticated identity", func(t *testing.T) {
		decision, reason, err := authz.Authorize(t.Context(), forSubject)
		require.NoError(t, err)
		require.Equal(t, authorizer.DecisionDeny, decision)
		require.Equal(t, "for-subject requires an authenticated service identity", reason)
	})

	t.Run("allows the internal Grafana service permission", func(t *testing.T) {
		authInfo := authn.NewAccessTokenAuthInfo(authn.Claims[authn.AccessTokenClaims]{
			Rest: authn.AccessTokenClaims{Permissions: []string{"iam.grafana.app:*"}},
		})
		decision, _, err := authz.Authorize(types.WithAuthInfo(t.Context(), authInfo), forSubject)
		require.NoError(t, err)
		require.Equal(t, authorizer.DecisionAllow, decision)
	})

	t.Run("allows an MT service with for-subject read permission", func(t *testing.T) {
		authInfo := authn.NewAccessTokenAuthInfo(authn.Claims[authn.AccessTokenClaims]{
			Rest: authn.AccessTokenClaims{Permissions: []string{"iam.grafana.app/teamlbacrules/for-subject:get"}},
		})
		decision, _, err := authz.Authorize(types.WithAuthInfo(t.Context(), authInfo), forSubject)
		require.NoError(t, err)
		require.Equal(t, authorizer.DecisionAllow, decision)
	})

	t.Run("allows a direct service with parent read permission during migration", func(t *testing.T) {
		authInfo := authn.NewAccessTokenAuthInfo(authn.Claims[authn.AccessTokenClaims]{
			Rest: authn.AccessTokenClaims{Permissions: []string{"iam.grafana.app/teamlbacrules:get"}},
		})
		decision, _, err := authz.Authorize(types.WithAuthInfo(t.Context(), authInfo), forSubject)
		require.NoError(t, err)
		require.Equal(t, authorizer.DecisionAllow, decision)
	})

	t.Run("denies a service without TeamLBACRule read permission", func(t *testing.T) {
		authInfo := authn.NewAccessTokenAuthInfo(authn.Claims[authn.AccessTokenClaims]{
			Rest: authn.AccessTokenClaims{Permissions: []string{"iam.grafana.app/teams:get"}},
		})
		decision, reason, err := authz.Authorize(types.WithAuthInfo(t.Context(), authInfo), forSubject)
		require.NoError(t, err)
		require.Equal(t, authorizer.DecisionDeny, decision)
		require.Equal(t, "calling service lacks TeamLBACRule for-subject read permission", reason)
	})

	t.Run("denies a user even with delegated for-subject read permission", func(t *testing.T) {
		authInfo := authn.NewIDTokenAuthInfo(
			authn.Claims[authn.AccessTokenClaims]{
				Rest: authn.AccessTokenClaims{DelegatedPermissions: []string{"iam.grafana.app/teamlbacrules/for-subject:get"}},
			},
			&authn.Claims[authn.IDTokenClaims]{Rest: authn.IDTokenClaims{Type: types.TypeUser}},
		)
		decision, reason, err := authz.Authorize(types.WithAuthInfo(t.Context(), authInfo), forSubject)
		require.NoError(t, err)
		require.Equal(t, authorizer.DecisionDeny, decision)
		require.Equal(t, "for-subject only accepts direct service calls", reason)
	})

	t.Run("keeps base CRUD delegated to its existing authorizer", func(t *testing.T) {
		baseCalled = false
		baseGet := forSubject
		baseGet.Subresource = ""
		decision, _, err := authz.Authorize(t.Context(), baseGet)
		require.NoError(t, err)
		require.Equal(t, authorizer.DecisionAllow, decision)
		require.True(t, baseCalled)
	})
}

// TestAuthorizerCheckRequest verifies that each authorizer builds the correct
// CheckRequest when its custom subresources are accessed.
func TestAuthorizerCheckRequest(t *testing.T) {
	for _, sc := range authorizerScenarios {
		t.Run(sc.name, func(t *testing.T) {
			for _, sub := range sc.subResources {
				t.Run(sub, func(t *testing.T) {
					var capturedReq *types.CheckRequest
					fakeClient := &fakeAccessClient{
						checkFunc: func(_ context.Context, _ types.AuthInfo, req types.CheckRequest, _ string) (types.CheckResponse, error) {
							capturedReq = &req
							return types.CheckResponse{Allowed: true}, nil
						},
					}

					auth := sc.newAuthorizer(fakeClient)
					ctx := types.WithAuthInfo(t.Context(), newTestAuthInfo())

					attr := authorizer.AttributesRecord{
						ResourceRequest: true,
						APIGroup:        sc.group,
						Resource:        sc.resource,
						Subresource:     sub,
						Name:            sc.resourceName,
						Verb:            "get",
						Namespace:       "org-1",
					}

					_, _, err := auth.Authorize(ctx, attr)
					require.NoError(t, err)
					require.NotNil(t, capturedReq)

					assert.Equal(t, sc.checkRequestVerb, capturedReq.Verb)
					assert.Equal(t, sc.group, capturedReq.Group)
					assert.Equal(t, sc.resource, capturedReq.Resource)
					assert.Equal(t, sc.resourceName, capturedReq.Name)
					assert.Equal(t, "org-1", capturedReq.Namespace)
				})
			}
		})
	}
}

// TestAuthorizerDecisionMatrix covers all decision paths for each authorizer.
func TestAuthorizerDecisionMatrix(t *testing.T) {
	for _, sc := range authorizerScenarios {
		t.Run(sc.name, func(t *testing.T) {
			type testCase struct {
				name            string
				subresource     string
				resourceRequest bool
				checkFunc       func(ctx context.Context, id types.AuthInfo, req types.CheckRequest, folder string) (types.CheckResponse, error)
				wantDecision    authorizer.Decision
				wantReason      string
				wantErr         bool
				wantCheckCalled bool
			}

			var tests []testCase

			for _, sub := range sc.subResources {
				tests = append(tests, testCase{
					name:            sub + " subresource - allowed",
					subresource:     sub,
					resourceRequest: true,
					checkFunc: func(_ context.Context, _ types.AuthInfo, _ types.CheckRequest, _ string) (types.CheckResponse, error) {
						return types.CheckResponse{Allowed: true}, nil
					},
					wantDecision:    authorizer.DecisionAllow,
					wantCheckCalled: true,
				}, testCase{
					name:            sub + " subresource - denied",
					subresource:     sub,
					resourceRequest: true,
					checkFunc: func(_ context.Context, _ types.AuthInfo, _ types.CheckRequest, _ string) (types.CheckResponse, error) {
						return types.CheckResponse{Allowed: false}, nil
					},
					wantDecision:    authorizer.DecisionDeny,
					wantReason:      sc.deniedReason,
					wantCheckCalled: true,
				}, testCase{
					name:            sub + " subresource - error",
					subresource:     sub,
					resourceRequest: true,
					checkFunc: func(_ context.Context, _ types.AuthInfo, _ types.CheckRequest, _ string) (types.CheckResponse, error) {
						return types.CheckResponse{}, errors.New("database error")
					},
					wantDecision:    authorizer.DecisionDeny,
					wantErr:         true,
					wantCheckCalled: true,
				})
			}

			tests = append(tests, testCase{
				name:            "no subresource - delegates to ResourceAuthorizer",
				subresource:     "",
				resourceRequest: true,
				checkFunc: func(_ context.Context, _ types.AuthInfo, _ types.CheckRequest, _ string) (types.CheckResponse, error) {
					return types.CheckResponse{Allowed: true}, nil
				},
				wantDecision:    authorizer.DecisionAllow,
				wantCheckCalled: true,
			}, testCase{
				name:            "not specified subresource ( unknown ) - denied",
				subresource:     "unknown",
				resourceRequest: true,
				wantDecision:    authorizer.DecisionDeny,
				wantErr:         true,
			}, testCase{
				name:            "non-resource request - no opinion",
				resourceRequest: false,
				wantDecision:    authorizer.DecisionNoOpinion,
			})

			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					checkCalled := false
					wrappedCheck := func(ctx context.Context, id types.AuthInfo, req types.CheckRequest, folder string) (types.CheckResponse, error) {
						checkCalled = true
						if tt.checkFunc != nil {
							return tt.checkFunc(ctx, id, req, folder)
						}
						return types.CheckResponse{Allowed: false}, nil
					}

					auth := sc.newAuthorizer(&fakeAccessClient{checkFunc: wrappedCheck})
					ctx := types.WithAuthInfo(t.Context(), newTestAuthInfo())

					attr := authorizer.AttributesRecord{
						ResourceRequest: tt.resourceRequest,
						APIGroup:        sc.group,
						Resource:        sc.resource,
						Subresource:     tt.subresource,
						Name:            sc.resourceName,
						Verb:            "get",
					}

					decision, reason, err := auth.Authorize(ctx, attr)

					if tt.wantErr {
						require.Error(t, err)
					} else {
						require.NoError(t, err)
					}
					assert.Equal(t, tt.wantDecision, decision)
					assert.Equal(t, tt.wantReason, reason)
					assert.Equal(t, tt.wantCheckCalled, checkCalled, "Check call mismatch")
				})
			}
		})
	}
}

// TestAuthorizerListDefersToStorage verifies that a nameless collection list
// (no subresource, no name) is allowed at the authorizer layer without a
// per-request RBAC Check, so unified storage can filter results per-item.
// Zanzana maps a nameless list to a group_resource (wildcard) check, so routing
// it through the ResourceAuthorizer would 403 any user who cannot read every
// item. Named get and named list stay strict.
func TestAuthorizerListDefersToStorage(t *testing.T) {
	ctx := types.WithAuthInfo(t.Context(), newTestAuthInfo())

	for _, sc := range authorizerScenarios {
		t.Run(sc.name, func(t *testing.T) {
			attr := func(verb, name string) authorizer.AttributesRecord {
				return authorizer.AttributesRecord{
					ResourceRequest: true,
					APIGroup:        sc.group,
					Resource:        sc.resource,
					Name:            name,
					Verb:            verb,
					Namespace:       "org-1",
				}
			}
			newAuth := func(checkCalled *bool) authorizer.Authorizer {
				return sc.newAuthorizer(&fakeAccessClient{
					checkFunc: func(_ context.Context, _ types.AuthInfo, _ types.CheckRequest, _ string) (types.CheckResponse, error) {
						*checkCalled = true
						return types.CheckResponse{Allowed: false}, nil
					},
				})
			}

			t.Run("nameless list denied without identity", func(t *testing.T) {
				checkCalled := false
				decision, _, err := newAuth(&checkCalled).Authorize(t.Context(), attr("list", ""))
				require.NoError(t, err)
				assert.Equal(t, authorizer.DecisionDeny, decision)
				assert.False(t, checkCalled)
			})

			t.Run("nameless list is allowed without calling Check", func(t *testing.T) {
				checkCalled := false
				decision, _, err := newAuth(&checkCalled).Authorize(ctx, attr("list", ""))
				require.NoError(t, err)
				assert.Equal(t, authorizer.DecisionAllow, decision)
				assert.False(t, checkCalled, "nameless list must not perform a group-resource Check; storage filters per-item")
			})

			t.Run("named list still delegates to Check", func(t *testing.T) {
				checkCalled := false
				decision, _, err := newAuth(&checkCalled).Authorize(ctx, attr("list", sc.resourceName))
				require.NoError(t, err)
				assert.Equal(t, authorizer.DecisionDeny, decision)
				assert.True(t, checkCalled, "named list must still be authorized")
			})

			t.Run("named get still delegates to Check", func(t *testing.T) {
				checkCalled := false
				decision, _, err := newAuth(&checkCalled).Authorize(ctx, attr("get", sc.resourceName))
				require.NoError(t, err)
				assert.Equal(t, authorizer.DecisionDeny, decision)
				assert.True(t, checkCalled, "named get must still be authorized per-item")
			})
		})
	}
}

// ssoSettingAttr builds an SSOSetting request; the object name is the provider.
func ssoSettingAttr(verb, name string) authorizer.AttributesRecord {
	return authorizer.AttributesRecord{
		ResourceRequest: true,
		APIGroup:        legacyiamv0.SSOSettingResourceInfo.GroupResource().Group,
		Resource:        legacyiamv0.SSOSettingResourceInfo.GroupResource().Resource,
		Name:            name,
		Verb:            verb,
		Namespace:       "org-1",
	}
}

// TestSSOSettingAuthorizerCheckRequest asserts the Check targets the foreign
// setting.grafana.app/settings resource named auth.<provider>, verb forwarded.
func TestSSOSettingAuthorizerCheckRequest(t *testing.T) {
	for _, verb := range []string{"get", "list", "watch", "update", "patch", "delete"} {
		t.Run(verb, func(t *testing.T) {
			var capturedReq *types.CheckRequest
			client := &fakeAccessClient{
				checkFunc: func(_ context.Context, _ types.AuthInfo, req types.CheckRequest, _ string) (types.CheckResponse, error) {
					capturedReq = &req
					return types.CheckResponse{Allowed: true}, nil
				},
			}
			ctx := identity.WithRequester(t.Context(), &identity.StaticRequester{Type: types.TypeUser})

			decision, _, err := newSSOSettingAuthorizer(client).Authorize(ctx, ssoSettingAttr(verb, "github"))
			require.NoError(t, err)
			assert.Equal(t, authorizer.DecisionAllow, decision)

			require.NotNil(t, capturedReq)
			assert.Equal(t, sso.SettingsAuthzGroup, capturedReq.Group)
			assert.Equal(t, sso.SettingsAuthzResource, capturedReq.Resource)
			assert.Equal(t, "auth.github", capturedReq.Name)
			assert.Equal(t, verb, capturedReq.Verb, "the request verb is forwarded for the mapper to translate")
			assert.Equal(t, "org-1", capturedReq.Namespace)
		})
	}
}

// TestSSOSettingAuthorizerCreateDefersToStorage asserts a collection create is allowed
// at the API authorizer without a per-provider Check (there is no name at authz time);
// the redacting store enforces settings:write on the decoded provider instead.
func TestSSOSettingAuthorizerCreateDefersToStorage(t *testing.T) {
	checkCalled := false
	client := &fakeAccessClient{checkFunc: func(context.Context, types.AuthInfo, types.CheckRequest, string) (types.CheckResponse, error) {
		checkCalled = true
		return types.CheckResponse{Allowed: false}, nil
	}}
	ctx := identity.WithRequester(t.Context(), &identity.StaticRequester{Type: types.TypeUser})

	decision, _, err := newSSOSettingAuthorizer(client).Authorize(ctx, ssoSettingAttr("create", ""))
	require.NoError(t, err)
	assert.Equal(t, authorizer.DecisionAllow, decision)
	assert.False(t, checkCalled, "create must not run the per-provider Check")
}

// TestSSOSettingAuthorizerDecisions covers the deny/allow/error paths for a named verb.
func TestSSOSettingAuthorizerDecisions(t *testing.T) {
	userCtx := identity.WithRequester(t.Context(), &identity.StaticRequester{Type: types.TypeUser})

	t.Run("allowed", func(t *testing.T) {
		client := &fakeAccessClient{checkFunc: func(context.Context, types.AuthInfo, types.CheckRequest, string) (types.CheckResponse, error) {
			return types.CheckResponse{Allowed: true}, nil
		}}
		decision, _, err := newSSOSettingAuthorizer(client).Authorize(userCtx, ssoSettingAttr("get", "github"))
		require.NoError(t, err)
		assert.Equal(t, authorizer.DecisionAllow, decision)
	})

	t.Run("denied", func(t *testing.T) {
		client := &fakeAccessClient{checkFunc: func(context.Context, types.AuthInfo, types.CheckRequest, string) (types.CheckResponse, error) {
			return types.CheckResponse{Allowed: false}, nil
		}}
		decision, reason, err := newSSOSettingAuthorizer(client).Authorize(userCtx, ssoSettingAttr("update", "github"))
		require.NoError(t, err)
		assert.Equal(t, authorizer.DecisionDeny, decision)
		assert.Equal(t, "requires settings permission for the provider", reason)
	})

	t.Run("check error", func(t *testing.T) {
		client := &fakeAccessClient{checkFunc: func(context.Context, types.AuthInfo, types.CheckRequest, string) (types.CheckResponse, error) {
			return types.CheckResponse{}, errors.New("boom")
		}}
		decision, _, err := newSSOSettingAuthorizer(client).Authorize(userCtx, ssoSettingAttr("get", "github"))
		require.Error(t, err)
		assert.Equal(t, authorizer.DecisionDeny, decision)
	})
}

// TestSSOSettingAuthorizerIdentityGuards covers anonymous/no-identity denial, the
// nameless-list allowance, and the public "~" carve-out.
func TestSSOSettingAuthorizerIdentityGuards(t *testing.T) {
	newAuth := func(checkCalled *bool) authorizer.Authorizer {
		return newSSOSettingAuthorizer(&fakeAccessClient{
			checkFunc: func(context.Context, types.AuthInfo, types.CheckRequest, string) (types.CheckResponse, error) {
				*checkCalled = true
				return types.CheckResponse{Allowed: true}, nil
			},
		})
	}

	t.Run("no identity denied", func(t *testing.T) {
		checkCalled := false
		decision, reason, err := newAuth(&checkCalled).Authorize(t.Context(), ssoSettingAttr("get", "github"))
		require.NoError(t, err)
		assert.Equal(t, authorizer.DecisionDeny, decision)
		assert.Equal(t, "cannot access ssosettings without an identity", reason)
		assert.False(t, checkCalled)
	})

	t.Run("anonymous denied", func(t *testing.T) {
		checkCalled := false
		ctx := identity.WithRequester(t.Context(), &identity.StaticRequester{Type: types.TypeAnonymous})
		decision, reason, err := newAuth(&checkCalled).Authorize(ctx, ssoSettingAttr("get", "github"))
		require.NoError(t, err)
		assert.Equal(t, authorizer.DecisionDeny, decision)
		assert.Equal(t, "anonymous identities cannot access ssosettings", reason)
		assert.False(t, checkCalled)
	})

	t.Run("nameless list allowed for authenticated caller without Check", func(t *testing.T) {
		checkCalled := false
		ctx := identity.WithRequester(t.Context(), &identity.StaticRequester{Type: types.TypeUser})
		decision, _, err := newAuth(&checkCalled).Authorize(ctx, ssoSettingAttr("list", ""))
		require.NoError(t, err)
		assert.Equal(t, authorizer.DecisionAllow, decision)
		assert.False(t, checkCalled, "nameless list must not Check; filtered per-item downstream")
	})

	t.Run("nameless list denied for anonymous without Check", func(t *testing.T) {
		checkCalled := false
		ctx := identity.WithRequester(t.Context(), &identity.StaticRequester{Type: types.TypeAnonymous})
		decision, reason, err := newAuth(&checkCalled).Authorize(ctx, ssoSettingAttr("list", ""))
		require.NoError(t, err)
		assert.Equal(t, authorizer.DecisionDeny, decision)
		assert.Equal(t, "anonymous identities cannot access ssosettings", reason)
		assert.False(t, checkCalled)
	})

	t.Run("nameless list denied without identity", func(t *testing.T) {
		checkCalled := false
		decision, _, err := newAuth(&checkCalled).Authorize(t.Context(), ssoSettingAttr("list", ""))
		require.NoError(t, err)
		assert.Equal(t, authorizer.DecisionDeny, decision)
		assert.False(t, checkCalled)
	})

	t.Run("login-config singleton allowed for anonymous without Check", func(t *testing.T) {
		checkCalled := false
		ctx := identity.WithRequester(t.Context(), &identity.StaticRequester{Type: types.TypeAnonymous})
		decision, _, err := newAuth(&checkCalled).Authorize(ctx, ssoSettingAttr("get", sso.LoginConfigName))
		require.NoError(t, err)
		assert.Equal(t, authorizer.DecisionAllow, decision)
		assert.False(t, checkCalled, "the login singleton is exempt from the per-provider Check")
	})

	t.Run("login-config singleton allowed with no identity without Check", func(t *testing.T) {
		checkCalled := false
		decision, _, err := newAuth(&checkCalled).Authorize(t.Context(), ssoSettingAttr("get", sso.LoginConfigName))
		require.NoError(t, err)
		assert.Equal(t, authorizer.DecisionAllow, decision)
		assert.False(t, checkCalled)
	})

	// The carve-out is GET-only: a write to "~" must still go through Check.
	t.Run("write to login-config singleton is not exempt", func(t *testing.T) {
		checkCalled := false
		ctx := identity.WithRequester(t.Context(), &identity.StaticRequester{Type: types.TypeUser})
		_, _, err := newAuth(&checkCalled).Authorize(ctx, ssoSettingAttr("update", sso.LoginConfigName))
		require.NoError(t, err)
		assert.True(t, checkCalled, "a write to ~ must not use the public GET carve-out")
	})
}

// TestUserAuthorizerStatusVerbMapping verifies that the user/status subresource
// maps request verbs to the correct RBAC check verbs (GET→get, UPDATE→update, PATCH→update).
func TestUserAuthorizerStatusVerbMapping(t *testing.T) {
	tests := []struct {
		name             string
		requestVerb      string
		wantCheckVerb    string
		wantDeniedReason string
	}{
		{name: "get maps to get", requestVerb: "get", wantCheckVerb: "get", wantDeniedReason: "requires user get"},
		{name: "update maps to update", requestVerb: "update", wantCheckVerb: "update", wantDeniedReason: "requires user update"},
		{name: "patch maps to update", requestVerb: "patch", wantCheckVerb: "update", wantDeniedReason: "requires user update"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var capturedReq *types.CheckRequest
			fakeClient := &fakeAccessClient{
				checkFunc: func(_ context.Context, _ types.AuthInfo, req types.CheckRequest, _ string) (types.CheckResponse, error) {
					capturedReq = &req
					return types.CheckResponse{Allowed: false}, nil
				},
			}

			auth := newUserAuthorizer(fakeClient)
			ctx := types.WithAuthInfo(t.Context(), newTestAuthInfo())

			attr := authorizer.AttributesRecord{
				ResourceRequest: true,
				APIGroup:        iamv0.UserResourceInfo.GroupResource().Group,
				Resource:        iamv0.UserResourceInfo.GroupResource().Resource,
				Subresource:     "status",
				Name:            "user-xyz",
				Verb:            tt.requestVerb,
				Namespace:       "org-1",
			}

			decision, reason, _ := auth.Authorize(ctx, attr)

			require.NotNil(t, capturedReq)
			assert.Equal(t, tt.wantCheckVerb, capturedReq.Verb)
			assert.Equal(t, authorizer.DecisionDeny, decision)
			assert.Equal(t, tt.wantDeniedReason, reason)
		})
	}
}

func TestSearchUsersAuthorizer(t *testing.T) {
	attrs := func(verb string) authorizer.Attributes {
		return authorizer.AttributesRecord{
			ResourceRequest: true,
			APIGroup:        iamv0.UserResourceInfo.GroupResource().Group,
			Resource:        "searchUsers",
			Namespace:       "stacks-1",
			Verb:            verb,
		}
	}
	client := func(allowed bool, got *types.CheckRequest) types.AccessClient {
		return &fakeAccessClient{checkFunc: func(_ context.Context, _ types.AuthInfo, req types.CheckRequest, _ string) (types.CheckResponse, error) {
			if got != nil {
				*got = req
			}
			return types.CheckResponse{Allowed: allowed}, nil
		}}
	}
	ctx := types.WithAuthInfo(t.Context(), newTestAuthInfo())

	t.Run("allows list when users read is granted", func(t *testing.T) {
		var got types.CheckRequest
		decision, _, err := newSearchUsersAuthorizer(client(true, &got)).Authorize(ctx, attrs("list"))
		require.NoError(t, err)
		assert.Equal(t, authorizer.DecisionAllow, decision)
		assert.Equal(t, "users", got.Resource)
		assert.Equal(t, "get", got.Verb)
		assert.Equal(t, "stacks-1", got.Namespace)
	})

	t.Run("denies when users read is missing", func(t *testing.T) {
		decision, reason, err := newSearchUsersAuthorizer(client(false, nil)).Authorize(ctx, attrs("list"))
		require.NoError(t, err)
		assert.Equal(t, authorizer.DecisionDeny, decision)
		assert.Equal(t, "requires users read", reason)
	})

	t.Run("denies writes", func(t *testing.T) {
		decision, _, err := newSearchUsersAuthorizer(client(true, nil)).Authorize(ctx, attrs("create"))
		require.NoError(t, err)
		assert.Equal(t, authorizer.DecisionDeny, decision)
	})

	t.Run("errors without identity", func(t *testing.T) {
		decision, _, err := newSearchUsersAuthorizer(client(true, nil)).Authorize(t.Context(), attrs("list"))
		require.Error(t, err)
		assert.Equal(t, authorizer.DecisionDeny, decision)
	})
}
