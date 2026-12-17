package acimpl

import (
	"testing"

	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	"k8s.io/utils/ptr"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
	"github.com/grafana/grafana/pkg/services/org"
)

const (
	legacyInternalRequestTestOrgID          int64 = 12
	legacyInternalRequestTestStackNamespace       = "stacks-123"
)

func TestBuildLegacyCheckInternalIdentity(t *testing.T) {
	namespace := types.OrgNamespaceFormatter(legacyInternalRequestTestOrgID)
	_, service := identity.WithServiceIdentity(t.Context(), legacyInternalRequestTestOrgID)
	_, namespaced := identity.WithServiceIdentityForSingleNamespace(t.Context(), namespace)
	_, provisioning, err := identity.WithProvisioningIdentity(t.Context(), namespace)
	require.NoError(t, err)

	_, instance := identity.WithServiceIdentity(t.Context(), accesscontrol.GlobalOrgID)

	tests := []struct {
		name      string
		requester identity.Requester
		mapper    types.NamespaceFormatter
		namespace string
		profile   legacyclient.LegacyInternalIdentityProfile
		wantError bool
	}{
		{
			name:      "org namespace from wildcard",
			requester: service,
			mapper:    types.OrgNamespaceFormatter,
			namespace: namespace,
			profile:   legacyclient.LegacyInternalIdentityService,
		},
		{
			name:      "stack namespace from wildcard",
			requester: service,
			mapper: func(int64) string {
				return legacyInternalRequestTestStackNamespace
			},
			namespace: legacyInternalRequestTestStackNamespace,
			profile:   legacyclient.LegacyInternalIdentityService,
		},
		{
			name:      "explicit namespace wins over placeholder org",
			requester: namespaced,
			mapper:    types.OrgNamespaceFormatter,
			namespace: namespace,
			profile:   legacyclient.LegacyInternalIdentityService,
		},
		{
			name:      "provisioning identity",
			requester: provisioning,
			mapper:    types.OrgNamespaceFormatter,
			namespace: namespace,
			profile:   legacyclient.LegacyInternalIdentityProvisioning,
		},
		{
			name:      "missing target for instance identity",
			requester: instance,
			mapper:    types.OrgNamespaceFormatter,
			wantError: true,
		},
		{
			name:      "missing namespace mapper",
			requester: service,
			wantError: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ac := ProvideAccessControlTest().WithoutResolvers().(*AccessControl)
			evaluator := accesscontrol.EvalPermission("dashboards:create", "folders:uid:target")

			req, err := ac.buildLegacyCheckRequest(tc.requester, evaluator, tc.mapper)
			if tc.wantError {
				require.Error(t, err)
				require.Equal(t, legacyclient.LegacyCheckRequest{}, req)

				return
			}

			require.NoError(t, err)
			require.Equal(t, legacyclient.LegacyCheckRequest{
				Namespace:           tc.namespace,
				InternalIdentity:    &legacyclient.LegacyInternalIdentity{Profile: tc.profile},
				Evaluator:           accesscontrol.EvalPermission("dashboards:create", "folders:uid:target"),
				SkipScopeResolution: true,
			}, req)
		})
	}
}

func TestBuildLegacyCheckBackgroundIdentity(t *testing.T) {
	for _, namespace := range []string{"org-12", "stacks-123"} {
		t.Run(namespace, func(t *testing.T) {
			requester := accesscontrol.BackgroundUser("provisioner", 12, org.RoleAdmin, []accesscontrol.Permission{
				{Action: "folders:read", Scope: "folders:uid:allowed"},
				{Action: "alert.provisioning:write"},
			})
			requester.GetPermissions()["action:without-scopes"] = nil

			req, err := ProvideAccessControlTest().buildLegacyCheckRequest(requester, accesscontrol.EvalPermission("folders:read"), func(int64) string { return namespace })
			require.NoError(t, err)

			expected := legacyclient.LegacyCheckRequest{
				Namespace: namespace,
				Evaluator: accesscontrol.EvalPermission("folders:read"),
				InternalIdentity: &legacyclient.LegacyInternalIdentity{
					Background: &legacyclient.LegacyBackgroundIdentity{
						Name:    "provisioner",
						OrgRole: string(org.RoleAdmin),
						Permissions: map[string][]string{
							"folders:read":             {"folders:uid:allowed"},
							"alert.provisioning:write": {""},
							"action:without-scopes":    nil,
						},
					},
				},
			}
			require.Equal(t, expected, req)

			requester.GetPermissions()["folders:read"][0] = "folders:uid:changed"
			delete(requester.GetPermissions(), "alert.provisioning:write")
			require.Equal(t, expected, req, "the request must retain an independent copy of the permissions")
		})
	}
}

func TestBuildLegacyCheckDoesNotInferInternalProfile(t *testing.T) {
	requester := &identity.StaticRequester{
		Type:      types.TypeAccessPolicy,
		UserUID:   identity.InternalIdentityService.String(),
		OrgID:     legacyInternalRequestTestOrgID,
		Namespace: types.OrgNamespaceFormatter(legacyInternalRequestTestOrgID),
	}

	req, err := ProvideAccessControlTest().buildLegacyCheckRequest(requester, accesscontrol.EvalPermission("dashboards:create"), types.OrgNamespaceFormatter)
	require.NoError(t, err)
	require.Equal(t, legacyclient.LegacyCheckRequest{
		RequesterOrgID: ptr.To(legacyInternalRequestTestOrgID),
		Namespace:      types.OrgNamespaceFormatter(legacyInternalRequestTestOrgID),
		Evaluator:      accesscontrol.EvalPermission("dashboards:create"),
		InternalIdentity: &legacyclient.LegacyInternalIdentity{
			AccessPolicy: &legacyclient.LegacyAccessPolicyIdentity{
				UID:              identity.InternalIdentityService.String(),
				TokenPermissions: []string{},
			},
		},
	}, req)
}
