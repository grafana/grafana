package rbac

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fullstorydev/grpchan/inprocgrpc"
	"github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/acimpl"
	"github.com/grafana/grafana/pkg/services/accesscontrol/shadow"
	"github.com/grafana/grafana/pkg/services/apiserver/client"
	"github.com/grafana/grafana/pkg/services/apiserver/options"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
	authzv1 "github.com/grafana/grafana/pkg/services/authz/proto/v1"
	"github.com/grafana/grafana/pkg/services/authz/rbac/store"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/user"
)

const (
	legacyInternalTestOrgID   int64 = 12
	legacyInternalTestUserUID       = "u-1"
)

func TestLegacyCheckResolverCredentials(t *testing.T) {
	for _, mode := range []string{"primary", "shadow", "ordinary server"} {
		for _, tc := range []struct {
			name           string
			modify         func(*identity.StaticRequester)
			wantToken      bool
			noCaller       bool
			subjectType    types.IdentityType
			cloud          bool
			numericCaller  bool
			subject        string
			resolvedUserID int64
			globalOrgID    *int64
		}{
			{name: "matching user", wantToken: true},
			{name: "matching cloud user", cloud: true, wantToken: true},
			{name: "matching service account", subjectType: types.TypeServiceAccount, wantToken: true},
			{name: "numeric ID fallback", numericCaller: true, subject: "1", wantToken: true},
			{name: "numeric service account ID fallback", numericCaller: true, subjectType: types.TypeServiceAccount, subject: "1", wantToken: true},
			{name: "numeric fallback for different user", numericCaller: true, subject: "2", resolvedUserID: 2},
			{name: "numeric UID is not another users ID", subject: "1", modify: func(c *identity.StaticRequester) { c.UserUID, c.UserID = "1", 2 }},
			{name: "global user", globalOrgID: ptr.To(int64(accesscontrol.GlobalOrgID)), wantToken: true},
			{name: "user without organization", globalOrgID: ptr.To(int64(accesscontrol.NoOrgID)), wantToken: true},
			{name: "global numeric fallback", globalOrgID: ptr.To(int64(accesscontrol.GlobalOrgID)), numericCaller: true, subject: "1", wantToken: true},
			{name: "global namespace inferred", globalOrgID: ptr.To(int64(accesscontrol.GlobalOrgID)), modify: func(c *identity.StaticRequester) { c.Namespace = "" }, wantToken: true},
			{name: "global organization namespace normalized", globalOrgID: ptr.To(int64(accesscontrol.GlobalOrgID)), modify: func(c *identity.StaticRequester) { c.Namespace = "org-0" }, wantToken: true},
			{name: "global different namespace", globalOrgID: ptr.To(int64(accesscontrol.GlobalOrgID)), modify: func(c *identity.StaticRequester) { c.Namespace = "stacks-99" }},
			{name: "global different user", globalOrgID: ptr.To(int64(accesscontrol.GlobalOrgID)), modify: func(c *identity.StaticRequester) { c.UserUID = "another-user" }},
			{name: "global different organization", globalOrgID: ptr.To(int64(accesscontrol.GlobalOrgID)), modify: func(c *identity.StaticRequester) { c.OrgID = 12 }},
			{name: "namespace inferred from organization", modify: func(c *identity.StaticRequester) { c.Namespace = "" }, wantToken: true},
			{name: "different user", modify: func(c *identity.StaticRequester) { c.UserUID = "another-user" }},
			{name: "different identity type", modify: func(c *identity.StaticRequester) { c.Type = types.TypeServiceAccount }},
			{name: "different namespace", modify: func(c *identity.StaticRequester) { c.Namespace = "stacks-99" }},
			{name: "different organization", modify: func(c *identity.StaticRequester) { c.OrgID = 99 }},
			{name: "missing token", modify: func(c *identity.StaticRequester) { c.IDToken = "" }},
			{name: "missing caller", noCaller: true},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				orgID := legacyInternalTestOrgID
				namespace := "org-12"
				if tc.cloud {
					orgID, namespace = 1, "stacks-4693"
				}
				if tc.globalOrgID != nil {
					orgID = *tc.globalOrgID
				}
				kind := tc.subjectType
				if kind == "" {
					kind = types.TypeUser
				}
				caller := &identity.StaticRequester{
					Type: kind, UserUID: legacyInternalTestUserUID, UserID: 1, OrgID: orgID,
					Namespace: namespace, IDToken: "caller-id-token", IsGrafanaAdmin: true,
					Permissions: map[int64]map[string][]string{orgID: {"users:delete": {"*"}}},
				}
				if tc.modify != nil {
					tc.modify(caller)
				}
				var callerIdentity identity.Requester = caller
				if tc.numericCaller {
					callerIdentity = &user.SignedInUser{
						UserID: caller.UserID, OrgID: caller.OrgID, Namespace: caller.Namespace,
						IDToken: caller.IDToken, IsServiceAccount: kind == types.TypeServiceAccount,
					}
				}

				// Exercise the folder API client with the same credential requirement as aggregation.
				var downstreamRequester identity.Requester
				namespaceMapper := func(int64) string { return namespace }
				folderClient := client.NewK8sHandler(namespaceMapper,
					schema.GroupVersionResource{Group: "folder.grafana.app", Version: "v1", Resource: "folders"},
					func(context.Context) (*rest.Config, error) {
						return &rest.Config{Host: "https://folders.example.test", Transport: &options.RoundTripperFunc{
							Fn: func(r *http.Request) (*http.Response, error) {
								var err error
								downstreamRequester, err = identity.GetRequester(r.Context())
								if err != nil {
									return nil, err
								}
								if downstreamRequester.GetIDToken() == "" {
									return nil, fmt.Errorf("missing authorization for aggregated request")
								}
								return &http.Response{StatusCode: http.StatusOK,
									Header: http.Header{"Content-Type": {"application/json"}},
									Body:   io.NopCloser(strings.NewReader(`{"apiVersion":"folder.grafana.app/v1","kind":"Folder","metadata":{"name":"parent"}}`)),
								}, nil
							},
						}}, nil
					}, nil, nil)
				ac := acimpl.ProvideAccessControlTest()
				ac.RegisterScopeAttributeResolver("library.panels:uid:", accesscontrol.ScopeAttributeResolverFunc(
					func(ctx context.Context, orgID int64, _ string) ([]string, error) {
						_, err := folderClient.Get(ctx, "parent", orgID, metav1.GetOptions{})
						return []string{"folders:uid:parent"}, err
					}))
				service, err := NewTestService(legacyInternalTestUserUID, []accesscontrol.Permission{
					{Action: "library.panels:read", Scope: "folders:uid:parent"},
				}, nil).WithLegacyScopeResolvers(acimpl.ProvideScopeResolverRegistry(ac), namespaceMapper)
				require.NoError(t, err)
				if tc.resolvedUserID != 0 {
					service.store.(*fakeStore).userID.ID = tc.resolvedUserID
				}
				if tc.globalOrgID != nil {
					service.store.(*fakeStore).basicRole = &store.BasicRole{Role: "Viewer"}
					globalStore := &legacyGlobalPermissionStore{legacyPermissionStore: legacyPermissionStore{PermissionStore: service.permissionStore}}
					service.permissionStore, service.userPermissionsEvaluator = globalStore, globalStore
				}

				legacyClient := newEmbeddedLegacyCheckTestClient(t, service)
				if mode == "ordinary server" {
					channel := (&inprocgrpc.Channel{}).WithServerUnaryInterceptor(func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
						authInfo := authn.NewAccessTokenAuthInfo(authn.Claims[authn.AccessTokenClaims]{
							Rest: authn.AccessTokenClaims{Namespace: namespace},
						})
						return handler(types.WithAuthInfo(ctx, authInfo), req)
					})
					authzv1.RegisterLegacyAuthzServiceServer(channel, service)
					legacyClient = legacyclient.NewLegacyClient(channel)
				}
				ctx := t.Context()
				if !tc.noCaller {
					ctx = identity.WithRequester(ctx, callerIdentity)
				}
				if mode == "shadow" {
					ctx = shadow.WithContext(ctx)
				}
				subject := legacyInternalTestUserUID
				if tc.subject != "" {
					subject = tc.subject
				}
				checkRequest := legacyclient.LegacyCheckRequest{
					Namespace: namespace, Subject: types.NewTypeID(kind, subject),
					RequesterOrgID: ptr.To(orgID),
					Evaluator:      accesscontrol.EvalPermission("library.panels:read", "library.panels:uid:panel"),
				}
				if tc.globalOrgID != nil {
					checkRequest.Restriction = &legacyclient.LegacyActionRestriction{Actions: []string{"library.panels:read"}}
				}
				allowed, err := legacyClient.LegacyCheck(ctx, checkRequest)
				wantToken := tc.wantToken && mode != "ordinary server"
				if wantToken {
					require.NoError(t, err)
				} else {
					require.ErrorContains(t, err, "missing authorization for aggregated request")
				}
				require.Equal(t, wantToken, allowed)
				require.NotNil(t, downstreamRequester)
				require.Equal(t, types.NewTypeID(kind, legacyInternalTestUserUID), downstreamRequester.GetUID())
				require.False(t, downstreamRequester.GetIsGrafanaAdmin())
				grants := downstreamRequester.GetPermissions()
				if tc.globalOrgID != nil {
					grants = downstreamRequester.GetGlobalPermissions()
				}
				require.Equal(t, orgID, downstreamRequester.GetOrgID())
				require.Empty(t, grants["users:delete"])
				require.Equal(t, []string{"folders:uid:parent"}, grants["library.panels:read"])
				if wantToken {
					require.Equal(t, "caller-id-token", downstreamRequester.GetIDToken())
				} else {
					require.Empty(t, downstreamRequester.GetIDToken())
				}
			})
		}
	}
}

func TestLegacyCheckInternalProfiles(t *testing.T) {
	tests := []struct {
		name        string
		evaluator   accesscontrol.Evaluator
		wantAllowed bool
	}{
		{
			name:        "create provisioned dashboard",
			evaluator:   accesscontrol.EvalPermission("dashboards:create", "folders:uid:target"),
			wantAllowed: true,
		},
		{
			name:        "read nonexistent panel without lookup",
			evaluator:   accesscontrol.EvalPermission("library.panels:read", "library.panels:uid:missing"),
			wantAllowed: true,
		},
		{
			name:        "action only",
			evaluator:   accesscontrol.EvalPermission("dashboards:write"),
			wantAllowed: true,
		},
		{
			name:      "ungranted action",
			evaluator: accesscontrol.EvalPermission("users:delete"),
		},
		{
			name: "all retains denied action",
			evaluator: accesscontrol.EvalAll(
				accesscontrol.EvalPermission("dashboards:create"),
				accesscontrol.EvalPermission("users:delete"),
			),
		},
		{
			name: "any allows granted action",
			evaluator: accesscontrol.EvalAny(
				accesscontrol.EvalPermission("users:delete"),
				accesscontrol.EvalPermission("dashboards:create"),
			),
			wantAllowed: true,
		},
		{
			name:        "empty all with nonempty grants",
			evaluator:   accesscontrol.EvalAll(),
			wantAllowed: true,
		},
		{
			name:      "empty any",
			evaluator: accesscontrol.EvalAny(),
		},
	}

	for _, profile := range []legacyclient.LegacyInternalIdentityProfile{legacyclient.LegacyInternalIdentityService, legacyclient.LegacyInternalIdentityProvisioning} {
		t.Run(profile.String(), func(t *testing.T) {
			ac := acimpl.ProvideAccessControlTest()
			registry := acimpl.ProvideScopeResolverRegistry(ac)
			service, scopeResolverErr := NewTestService(legacyInternalTestUserUID, nil, nil).WithLegacyScopeResolvers(registry, types.OrgNamespaceFormatter)
			require.NoError(t, scopeResolverErr)

			// Internal checks must not read user, role, or permission stores.
			service.store, service.permissionStore = nil, nil
			client := newEmbeddedLegacyCheckTestClient(t, service)

			for _, tc := range tests {
				t.Run(tc.name, func(t *testing.T) {
					for _, skipScopeResolution := range []bool{false, true} {
						t.Run(fmt.Sprintf("skip_scope_resolution=%t", skipScopeResolution), func(t *testing.T) {
							req := internalLegacyRequest(profile, tc.evaluator)
							req.SkipScopeResolution = skipScopeResolution

							allowed, err := client.LegacyCheck(t.Context(), req)
							require.NoError(t, err)
							require.Equal(t, tc.wantAllowed, allowed)
						})
					}
				})
			}
		})
	}
}

func TestLegacyCheckInternalIdentityValidation(t *testing.T) {
	service, scopeResolverErr := NewTestService(legacyInternalTestUserUID, nil, nil).WithLegacyScopeResolvers(nil, types.OrgNamespaceFormatter)
	require.NoError(t, scopeResolverErr)

	client := newEmbeddedLegacyCheckTestClient(t, service)

	tests := []struct {
		name   string
		modify func(*legacyclient.LegacyCheckRequest)
	}{
		{
			name: "unknown profile",
			modify: func(r *legacyclient.LegacyCheckRequest) {
				r.InternalIdentity.Profile = "unknown"
			},
		},
		{
			name: "empty profile",
			modify: func(r *legacyclient.LegacyCheckRequest) {
				r.InternalIdentity.Profile = ""
			},
		},
		{
			name: "ambiguous subject",
			modify: func(r *legacyclient.LegacyCheckRequest) {
				r.Subject = types.NewTypeID(types.TypeUser, legacyInternalTestUserUID)
			},
		},
		{
			name: "global user evaluation",
			modify: func(r *legacyclient.LegacyCheckRequest) {
				r.RequesterOrgID = ptr.To(int64(accesscontrol.GlobalOrgID))
			},
		},
		{
			name: "wildcard target",
			modify: func(r *legacyclient.LegacyCheckRequest) {
				r.Namespace = "*"
			},
		},
		{
			name: "missing target",
			modify: func(r *legacyclient.LegacyCheckRequest) {
				r.Namespace = ""
			},
		},
		{
			name: "unconfigured stack",
			modify: func(r *legacyclient.LegacyCheckRequest) {
				r.Namespace = "stacks-123"
			},
		},
		{
			name: "plain access policy",
			modify: func(r *legacyclient.LegacyCheckRequest) {
				r.InternalIdentity = nil
				r.Subject = types.NewTypeID(types.TypeAccessPolicy, identity.InternalIdentityService.String())
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := internalLegacyRequest(legacyclient.LegacyInternalIdentityService, accesscontrol.EvalPermission("dashboards:create"))
			tc.modify(&req)

			allowed, err := client.LegacyCheck(t.Context(), req)
			require.Error(t, err)
			require.False(t, allowed)
		})
	}
}

func TestLegacyCheckInternalIdentityRequiresEmbeddedServer(t *testing.T) {
	tests := []struct {
		name     string
		embedded bool
	}{
		{name: "ordinary server rejects internal profiles"},
		{name: "embedded server accepts internal profiles", embedded: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			service, scopeResolverErr := NewTestService(legacyInternalTestUserUID, nil, nil).WithLegacyScopeResolvers(nil, types.OrgNamespaceFormatter)
			require.NoError(t, scopeResolverErr)

			channel := (&inprocgrpc.Channel{}).WithServerUnaryInterceptor(func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
				_, caller := identity.WithServiceIdentity(ctx, legacyInternalTestOrgID)

				return handler(types.WithAuthInfo(ctx, caller), req)
			})
			if tc.embedded {
				require.NoError(t, RegisterEmbeddedLegacyCheckServer(channel, service))
			} else {
				authzv1.RegisterLegacyAuthzServiceServer(channel, service)
			}

			client := legacyclient.NewLegacyClient(channel)
			req := internalLegacyRequest(legacyclient.LegacyInternalIdentityService, accesscontrol.EvalPermission("dashboards:create"))

			allowed, err := client.LegacyCheck(t.Context(), req)
			if tc.embedded {
				require.NoError(t, err)
				require.True(t, allowed)
			} else {
				require.ErrorContains(t, err, "require the embedded server")
				require.False(t, allowed)
			}
		})
	}
}

func TestLegacyCheckInternalClientPreservesUserGrants(t *testing.T) {
	service, scopeResolverErr := NewTestService(legacyInternalTestUserUID, nil, nil).WithLegacyScopeResolvers(nil, types.OrgNamespaceFormatter)
	require.NoError(t, scopeResolverErr)

	client := newEmbeddedLegacyCheckTestClient(t, service)
	subject := types.NewTypeID(types.TypeUser, legacyInternalTestUserUID)

	allowed, err := client.LegacyCheck(t.Context(), legacyclient.LegacyCheckRequest{
		Namespace:      types.OrgNamespaceFormatter(legacyInternalTestOrgID),
		RequesterOrgID: ptr.To[int64](legacyInternalTestOrgID),
		Subject:        subject,
		Evaluator:      accesscontrol.EvalPermission("dashboards:create"),
	})
	require.NoError(t, err)
	require.False(t, allowed)
}

func TestLegacyCheckInternalResolverRequester(t *testing.T) {
	const targetUserID = 42

	tests := []struct {
		name              string
		action            string
		requiredActions   []string
		wantAllowed       bool
		wantResolverCalls int
	}{
		{
			name:              "denied action resolves as the internal requester",
			action:            "users:delete",
			wantResolverCalls: 1,
		},
		{
			name:              "resolver uses existing profile dependency grants",
			action:            "users:delete",
			requiredActions:   []string{"folders:read"},
			wantResolverCalls: 1,
		},
		{
			name:              "missing profile dependency does not load user permissions",
			action:            "users:delete",
			requiredActions:   []string{"users:delete"},
			wantResolverCalls: 1,
		},
		{
			name:        "wildcard grant avoids resource lookups",
			action:      "users:read",
			wantAllowed: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ac := acimpl.ProvideAccessControlTest()
			calls := 0
			ac.RegisterScopeAttributeResolver("users:id:", accesscontrol.WithRequiredActions(accesscontrol.ScopeAttributeResolverFunc(func(ctx context.Context, orgID int64, scope string) ([]string, error) {
				calls++

				requester, err := identity.GetRequester(ctx)
				require.NoError(t, err)
				require.Equal(t, legacyInternalTestOrgID, orgID)
				require.Equal(t, types.OrgNamespaceFormatter(legacyInternalTestOrgID), requester.GetNamespace())

				profile, ok := identity.InternalIdentityProfileFor(requester)
				require.True(t, ok)
				require.Equal(t, identity.InternalIdentityService, profile)
				require.Equal(t, []string{"*"}, requester.GetPermissions()["folders:read"])
				require.NotContains(t, requester.GetPermissions(), "users:delete")

				return []string{"users:uid:target"}, nil
			}), tc.requiredActions...))

			registry := acimpl.ProvideScopeResolverRegistry(ac)
			service, scopeResolverErr := NewTestService(legacyInternalTestUserUID, nil, nil).WithLegacyScopeResolvers(registry, types.OrgNamespaceFormatter)
			require.NoError(t, scopeResolverErr)

			service.store, service.permissionStore = nil, nil
			client := newEmbeddedLegacyCheckTestClient(t, service)
			evaluator := accesscontrol.EvalPermission(tc.action, fmt.Sprintf("users:id:%d", targetUserID))
			req := internalLegacyRequest(legacyclient.LegacyInternalIdentityService, evaluator)

			allowed, err := client.LegacyCheck(t.Context(), req)
			require.NoError(t, err)
			require.Equal(t, tc.wantAllowed, allowed)
			require.Equal(t, tc.wantResolverCalls, calls)
		})
	}
}

func newEmbeddedLegacyCheckTestClient(t *testing.T, service *Service) *legacyclient.LegacyClient {
	t.Helper()

	channel := (&inprocgrpc.Channel{}).WithServerUnaryInterceptor(func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		ctx = types.WithAuthInfo(ctx, authn.NewAccessTokenAuthInfo(authn.Claims[authn.AccessTokenClaims]{
			Rest: authn.AccessTokenClaims{Namespace: "*"},
		}))

		return handler(ctx, req)
	})
	require.NoError(t, RegisterEmbeddedLegacyCheckServer(channel, service))

	return legacyclient.NewLegacyClient(channel, legacyclient.WithLegacyTracerClientOption(service.tracer))
}

func internalLegacyRequest(profile legacyclient.LegacyInternalIdentityProfile, evaluator accesscontrol.Evaluator) legacyclient.LegacyCheckRequest {
	return legacyclient.LegacyCheckRequest{
		Namespace:        types.OrgNamespaceFormatter(legacyInternalTestOrgID),
		InternalIdentity: &legacyclient.LegacyInternalIdentity{Profile: profile},
		Evaluator:        evaluator,
	}
}

func TestLegacyCheckPrimaryAndShadowShareMetadata(t *testing.T) {
	for _, tc := range []struct {
		name        string
		firstShadow bool
		skipCache   bool
	}{
		{name: "primary then shadow with expiry"},
		{name: "primary then shadow with skip cache", skipCache: true},
		{name: "shadow then primary with expiry", firstShadow: true},
		{name: "shadow then primary with skip cache", firstShadow: true, skipCache: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := NewTestService("checked-user", nil, nil)
			metadata := service.store.(*fakeStore)
			metadata.basicRole = &store.BasicRole{Role: string(org.RoleViewer)}
			memberships := service.identityStore.(*fakeIdentityStore)
			memberships.userTeams = []int64{legacyGrantedTeamID}
			permissions := &legacyTeamGrantStore{}
			service.permissionStore = permissions
			client := newEmbeddedLegacyCheckTestClient(t, service)
			synctest.Test(t, func(t *testing.T) {
				orgID := int64(12)
				req := legacyclient.LegacyCheckRequest{
					Namespace:      "org-12",
					Subject:        "user:checked-user",
					RequesterOrgID: &orgID,
					Evaluator:      accesscontrol.EvalPermission("dashboards:read", "folders:uid:parent"),
				}

				firstContext, secondContext := t.Context(), shadow.WithContext(t.Context())
				if tc.firstShadow {
					firstContext, secondContext = secondContext, firstContext
				}
				type checkResult struct {
					allowed         bool
					query           store.PermissionsQuery
					metadataCalls   int
					membershipCalls int
				}
				check := func(ctx context.Context, want checkResult) {
					t.Helper()
					allowed, err := client.LegacyCheck(ctx, req)
					require.NoError(t, err)
					require.NotEmpty(t, permissions.queries)
					require.Equal(t, want, checkResult{
						allowed:         allowed,
						query:           permissions.queries[len(permissions.queries)-1],
						metadataCalls:   metadata.calls,
						membershipCalls: memberships.calls,
					})
				}
				initial := checkResult{
					allowed: true,
					query: store.PermissionsQuery{
						UserID:  1,
						TeamIDs: []int64{legacyGrantedTeamID},
						Role:    string(org.RoleViewer),
						Action:  "dashboards:read",
					},
					metadataCalls:   2,
					membershipCalls: 1,
				}
				check(firstContext, initial)

				// Store changes remain hidden while the shared metadata entries are valid.
				metadata.userID = &store.UserIdentifiers{ID: 2, UID: "checked-user"}
				metadata.basicRole = &store.BasicRole{Role: string(org.RoleEditor)}
				memberships.userTeams = []int64{}
				check(secondContext, initial)

				if tc.skipCache {
					req.SkipCache = true
				} else {
					time.Sleep(longCacheTTL + time.Nanosecond)
				}
				updated := checkResult{
					query: store.PermissionsQuery{
						UserID:  2,
						TeamIDs: []int64{},
						Role:    string(org.RoleEditor),
						Action:  "dashboards:read",
					},
					metadataCalls:   4,
					membershipCalls: 2,
				}
				check(secondContext, updated)
				req.SkipCache = false
				check(firstContext, updated)
			})
		})
	}
}

func TestLegacyCheckShadowCacheIsolation(t *testing.T) {
	service := NewTestService("first-user", []accesscontrol.Permission{{Action: "dashboards:read", Scope: "dashboards:*"}}, nil)
	metadata := service.store.(*fakeStore)
	memberships := service.identityStore.(*fakeIdentityStore)
	client := newEmbeddedLegacyCheckTestClient(t, service)

	for _, tc := range []struct {
		name                string
		orgID               int64
		userID              int64
		uid                 string
		wantStoreCalls      int
		wantMembershipCalls int
	}{
		{name: "first subject", orgID: 12, userID: 1, uid: "first-user", wantStoreCalls: 3, wantMembershipCalls: 1},
		{name: "repeated subject", orgID: 12, userID: 1, uid: "first-user", wantStoreCalls: 4, wantMembershipCalls: 1},
		{name: "different subject", orgID: 12, userID: 2, uid: "second-user", wantStoreCalls: 7, wantMembershipCalls: 2},
		{name: "different namespace", orgID: 13, userID: 1, uid: "first-user", wantStoreCalls: 10, wantMembershipCalls: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			metadata.userID = &store.UserIdentifiers{ID: tc.userID, UID: tc.uid}
			allowed, err := client.LegacyCheck(shadow.WithContext(t.Context()), legacyclient.LegacyCheckRequest{
				Namespace:      types.OrgNamespaceFormatter(tc.orgID),
				Subject:        fmt.Sprintf("user:%s", tc.uid),
				RequesterOrgID: &tc.orgID,
				Evaluator:      accesscontrol.EvalPermission("dashboards:read", "dashboards:uid:one"),
			})
			require.NoError(t, err)
			require.True(t, allowed)
			require.Equal(t, tc.wantStoreCalls, metadata.calls)
			require.Equal(t, tc.wantMembershipCalls, memberships.calls)
		})
	}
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
