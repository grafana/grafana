package acimpl

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/utils/ptr"

	authnlib "github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	apirequest "github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
)

func TestBuildLegacyCheckRequest(t *testing.T) {
	ac := ProvideAccessControlTest()
	requester := &user.SignedInUser{
		UserID:    42,
		UserUID:   "user-uid",
		OrgID:     1,
		Namespace: "stacks-123",
	}
	evaluator := accesscontrol.EvalAll(
		accesscontrol.EvalPermission("dashboards:read", "dashboards:uid:dash-1", "dashboards:uid:dash-2"),
		accesscontrol.EvalAny(
			accesscontrol.EvalPermission("users:create"),
			accesscontrol.EvalPermission("users:write", ""),
		),
	)
	expected := legacyclient.LegacyCheckRequest{
		RequesterOrgID:      ptr.To(int64(1)),
		Restriction:         &legacyclient.LegacyActionRestriction{},
		Namespace:           "stacks-123",
		Subject:             "user:user-uid",
		SkipCache:           false,
		SkipScopeResolution: false,
		Evaluator:           evaluator,
	}

	request, err := ac.buildLegacyCheckRequest(
		requester,
		evaluator,
		types.OrgNamespaceFormatter,
	)

	require.NoError(t, err)
	require.Equal(t, expected, request)
}

func TestBuildLegacyCheckRequestIdentity(t *testing.T) {
	tests := []struct {
		name      string
		requester user.SignedInUser
		subject   string
	}{
		{
			name: "user UID",
			requester: user.SignedInUser{
				UserID:  42,
				UserUID: "user-uid",
				OrgID:   2,
			},
			subject: "user:user-uid",
		},
		{
			name: "service account UID",
			requester: user.SignedInUser{
				UserID:           43,
				UserUID:          "sa-uid",
				IsServiceAccount: true,
				OrgID:            2,
			},
			subject: "service-account:sa-uid",
		},
		{
			name: "anonymous",
			requester: user.SignedInUser{
				IsAnonymous: true,
				OrgID:       2,
			},
			subject: "anonymous:0",
		},
		{
			name: "render service",
			requester: user.SignedInUser{
				AuthenticatedBy: "render",
				OrgID:           2,
			},
			subject: "render:0",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ac := ProvideAccessControlTest()
			expected := legacyclient.LegacyCheckRequest{
				RequesterOrgID:      ptr.To(int64(2)),
				Restriction:         &legacyclient.LegacyActionRestriction{},
				Namespace:           "org-2",
				Subject:             tc.subject,
				Evaluator:           accesscontrol.EvalPermission("dashboards:read"),
				SkipCache:           false,
				SkipScopeResolution: false,
			}

			request, err := ac.buildLegacyCheckRequest(
				&tc.requester,
				accesscontrol.EvalPermission("dashboards:read"),
				types.OrgNamespaceFormatter,
			)

			require.NoError(t, err)
			require.Equal(t, expected, request)
		})
	}
}

func TestBuildLegacyCheckRequestWithoutResolvers(t *testing.T) {
	ac := ProvideAccessControlTest()
	withoutResolvers := ac.WithoutResolvers().(*AccessControl)
	requester := &user.SignedInUser{
		UserID:    42,
		UserUID:   "user-uid",
		OrgID:     1,
		Namespace: "stacks-123",
	}
	evaluator := accesscontrol.EvalPermission("dashboards:read", "dashboards:id:1")

	for _, tc := range []struct {
		name                string
		ac                  *AccessControl
		skipScopeResolution bool
	}{
		{name: "without resolvers", ac: withoutResolvers, skipScopeResolution: true},
		{name: "without resolvers called twice", ac: withoutResolvers.WithoutResolvers().(*AccessControl), skipScopeResolution: true},
		{name: "original instance still resolves scopes", ac: ac},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request, err := tc.ac.buildLegacyCheckRequest(
				requester,
				evaluator,
				types.OrgNamespaceFormatter,
			)

			require.NoError(t, err)
			expected := legacyclient.LegacyCheckRequest{
				RequesterOrgID:      ptr.To(int64(1)),
				Restriction:         &legacyclient.LegacyActionRestriction{},
				Namespace:           "stacks-123",
				Subject:             "user:user-uid",
				Evaluator:           accesscontrol.EvalPermission("dashboards:read", "dashboards:id:1"),
				SkipScopeResolution: tc.skipScopeResolution,
			}
			require.Equal(t, expected, request)
		})
	}
}

func TestBuildLegacyCheckRequestRejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name      string
		requester identity.Requester
		evaluator accesscontrol.Evaluator
		error     string
	}{
		{
			name:      "nil requester",
			requester: nil,
			evaluator: accesscontrol.EvalPermission("dashboards:read"),
			error:     "legacy check requester is required",
		},
		{
			name:      "typed nil requester",
			requester: (*user.SignedInUser)(nil),
			evaluator: accesscontrol.EvalPermission("dashboards:read"),
			error:     "legacy check requester is required",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ac := ProvideAccessControlTest()

			request, err := ac.buildLegacyCheckRequest(
				tc.requester,
				tc.evaluator,
				types.OrgNamespaceFormatter,
			)

			require.ErrorContains(t, err, tc.error)
			require.Empty(t, request)
		})
	}
}

func TestBuildLegacyCheckRequestGlobalEvaluation(t *testing.T) {
	for _, tc := range []struct {
		name             string
		orgID            int64
		namespace        string
		stackID          string
		permissions      map[int64]map[string][]string
		wantNamespace    string
		permittedActions []string
	}{
		{
			name:             "NoOrgID with a global map",
			orgID:            accesscontrol.NoOrgID,
			namespace:        "stacks-123",
			permissions:      map[int64]map[string][]string{0: {"users:read": {"users:*"}}},
			wantNamespace:    "stacks-123",
			permittedActions: []string{"users:read"},
		},
		{
			name:          "organization map does not count as global",
			orgID:         accesscontrol.NoOrgID,
			namespace:     "org--1",
			permissions:   map[int64]map[string][]string{12: {"users:read": {"users:*"}}},
			wantNamespace: "default",
		},
		{
			name:          "minus one map does not count as global",
			orgID:         accesscontrol.NoOrgID,
			permissions:   map[int64]map[string][]string{-1: {"users:read": {"users:*"}}},
			wantNamespace: "default",
		},
		{
			name:             "explicit global identity",
			orgID:            accesscontrol.GlobalOrgID,
			namespace:        "org-0",
			permissions:      map[int64]map[string][]string{0: {"users:read": {"users:*"}}},
			wantNamespace:    "default",
			permittedActions: []string{"users:read"},
		},
		{
			name:          "global identity with empty global map",
			orgID:         accesscontrol.GlobalOrgID,
			namespace:     "stacks-123",
			permissions:   map[int64]map[string][]string{0: {}},
			wantNamespace: "stacks-123",
		},
		{
			name:             "cloud NoOrgID with empty namespace",
			orgID:            accesscontrol.NoOrgID,
			stackID:          "123",
			permissions:      map[int64]map[string][]string{0: {"users:read": {"users:*"}}},
			wantNamespace:    "stacks-123",
			permittedActions: []string{"users:read"},
		},
		{
			name:             "cloud global identity with empty namespace",
			orgID:            accesscontrol.GlobalOrgID,
			stackID:          "123",
			permissions:      map[int64]map[string][]string{0: {"users:read": {"users:*"}}},
			wantNamespace:    "stacks-123",
			permittedActions: []string{"users:read"},
		},
		{
			name:             "cloud NoOrgID with sentinel namespace",
			orgID:            accesscontrol.NoOrgID,
			namespace:        "org--1",
			stackID:          "123",
			permissions:      map[int64]map[string][]string{0: {"users:read": {"users:*"}}},
			wantNamespace:    "stacks-123",
			permittedActions: []string{"users:read"},
		},
		{
			name:             "cloud global identity with sentinel namespace",
			orgID:            accesscontrol.GlobalOrgID,
			namespace:        "org-0",
			stackID:          "123",
			permissions:      map[int64]map[string][]string{0: {"users:read": {"users:*"}}},
			wantNamespace:    "stacks-123",
			permittedActions: []string{"users:read"},
		},
		{
			name:             "explicit namespace is preserved for server validation",
			orgID:            accesscontrol.GlobalOrgID,
			namespace:        "stacks-456",
			stackID:          "123",
			permissions:      map[int64]map[string][]string{0: {"users:read": {"users:*"}}},
			wantNamespace:    "stacks-456",
			permittedActions: []string{"users:read"},
		},
		{
			name:      "effective action list includes resolver dependencies in sorted order",
			orgID:     accesscontrol.NoOrgID,
			namespace: "stacks-123",
			permissions: map[int64]map[string][]string{
				0:  {"users:read": {"users:*"}, "folders:read": {"folders:*"}},
				12: {"users:delete": {"users:*"}},
			},
			wantNamespace:    "stacks-123",
			permittedActions: []string{"folders:read", "users:read"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := setting.NewCfg()
			cfg.StackID = tc.stackID

			requester := &user.SignedInUser{
				UserID:      1,
				UserUID:     "user-uid",
				OrgID:       tc.orgID,
				Namespace:   tc.namespace,
				Permissions: tc.permissions,
			}
			want := legacyclient.LegacyCheckRequest{
				Restriction:    &legacyclient.LegacyActionRestriction{Actions: tc.permittedActions},
				Namespace:      tc.wantNamespace,
				Subject:        "user:user-uid",
				Evaluator:      accesscontrol.EvalPermission("users:read"),
				RequesterOrgID: ptr.To(tc.orgID),
			}

			got, err := ProvideAccessControlTest().
				buildLegacyCheckRequest(
					requester,
					accesscontrol.EvalPermission("users:read"),
					apirequest.GetNamespaceMapper(cfg),
				)
			require.NoError(t, err)
			require.Equal(t, want, got)
		})
	}
}

func TestBuildLegacyCheckRequestCloudOrganization(t *testing.T) {
	cfg := setting.NewCfg()
	cfg.StackID = "123"
	requester := &user.SignedInUser{
		UserID:  1,
		UserUID: "user-uid",
		OrgID:   1,
	}
	want := legacyclient.LegacyCheckRequest{
		RequesterOrgID: ptr.To(int64(1)),
		Restriction:    &legacyclient.LegacyActionRestriction{},
		Namespace:      "stacks-123",
		Subject:        "user:user-uid",
		Evaluator:      accesscontrol.EvalPermission("users:read"),
	}

	got, err := ProvideAccessControlTest().buildLegacyCheckRequest(
		requester,
		accesscontrol.EvalPermission("users:read"),
		apirequest.GetNamespaceMapper(cfg),
	)

	require.NoError(t, err)
	require.Equal(t, want, got)
}

func TestBuildLegacyCheckRequestEffectiveActions(t *testing.T) {
	for _, tc := range []struct {
		name        string
		permissions map[int64]map[string][]string
		want        []string
	}{
		{name: "missing permission map"},
		{name: "empty effective permissions", permissions: map[int64]map[string][]string{12: {}}},
		{name: "other organization and global grants are excluded", permissions: map[int64]map[string][]string{
			0:  {"users:delete": {"*"}},
			13: {"dashboards:write": {"*"}},
		}},
		{name: "effective actions include resolver dependencies and action-only grants", permissions: map[int64]map[string][]string{
			12: {"library.panels:read": {"folders:uid:parent"}, "folders:read": {"folders:uid:parent"}, "users:read": {}},
		}, want: []string{"folders:read", "library.panels:read", "users:read"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requester := &user.SignedInUser{
				UserID: 1, UserUID: "u-1", OrgID: 12, Permissions: tc.permissions,
			}
			req, err := ProvideAccessControlTest().buildLegacyCheckRequest(
				requester, accesscontrol.EvalPermission("library.panels:read"), types.OrgNamespaceFormatter,
			)
			require.NoError(t, err)
			require.NotNil(t, req.Restriction)
			require.Equal(t, tc.want, req.Restriction.Actions)

			if len(tc.want) > 0 {
				delete(requester.Permissions[12], "folders:read")
				require.Equal(t, tc.want, req.Restriction.Actions)
			}
		})
	}
}

func TestBuildLegacyCheckRequestAccessPolicy(t *testing.T) {
	for _, namespace := range []string{"", "*", "org-12"} {
		t.Run(namespace, func(t *testing.T) {
			requester := &identity.StaticRequester{
				Type: types.TypeAccessPolicy, UserUID: "policy-1", OrgID: 12, Namespace: namespace,
				OrgRole:           types.RoleNone,
				AccessTokenClaims: &authnlib.Claims[authnlib.AccessTokenClaims]{Rest: authnlib.AccessTokenClaims{Permissions: []string{"fixed:folders:reader"}}},
				Permissions:       map[int64]map[string][]string{12: {"folders:read": {"folders:uid:allowed"}}},
			}
			evaluator := accesscontrol.EvalPermission("folders:read")
			req, err := ProvideAccessControlTest().buildLegacyCheckRequest(requester, evaluator, types.OrgNamespaceFormatter)
			require.NoError(t, err)
			want := legacyclient.LegacyCheckRequest{
				Namespace: "org-12", RequesterOrgID: ptr.To(int64(12)), Evaluator: evaluator,
				InternalIdentity: &legacyclient.LegacyInternalIdentity{AccessPolicy: &legacyclient.LegacyAccessPolicyIdentity{
					UID:              "policy-1",
					TokenPermissions: []string{"fixed:folders:reader"}, AllowedActions: []string{"folders:read"},
				}},
			}
			require.Equal(t, want, req)
			requester.GetTokenPermissions()[0] = "folders:write"
			requester.GetPermissions()["users:delete"] = []string{"*"}
			require.Equal(t, want, req)
		})
	}
	for _, orgID := range []int64{accesscontrol.NoOrgID, accesscontrol.GlobalOrgID} {
		requester := &identity.StaticRequester{Type: types.TypeAccessPolicy, UserUID: "policy-1", OrgID: orgID, Namespace: "org-12"}
		_, err := ProvideAccessControlTest().buildLegacyCheckRequest(requester, accesscontrol.EvalAll(), types.OrgNamespaceFormatter)
		require.ErrorContains(t, err, "requires an organization and policy UID")
	}
}
