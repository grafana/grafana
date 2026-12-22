package legacypermissions

import (
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	authzv1 "github.com/grafana/grafana/pkg/services/authz/proto/v1"
)

func TestParseRequestScope(t *testing.T) {
	requester := func(namespace string) *authzv1.LegacyPermissionIdentity {
		return &authzv1.LegacyPermissionIdentity{RequesterNamespace: &namespace}
	}
	absent := &authzv1.LegacyPermissionIdentity{}
	for _, tc := range []struct {
		name          string
		namespace     string
		identity      *authzv1.LegacyPermissionIdentity
		global, noOrg bool
		code          codes.Code
		orgID         int64
		requester     string
		sentinel      bool
	}{
		{name: "organization", namespace: "org-2", identity: requester("org-2"), orgID: 2, requester: "org-2"},
		{name: "stack", namespace: "stacks-12", identity: requester("stacks-12"), orgID: 1, requester: "stacks-12"},
		{name: "absent requester namespace", namespace: "org-2", identity: absent, orgID: 2, requester: "org-2"},
		{name: "empty requester namespace", namespace: "org-2", identity: requester(""), orgID: 2, requester: ""},
		{name: "global stack", namespace: "stacks-12", identity: requester("stacks-12"), global: true, orgID: 0, requester: "stacks-12"},
		{name: "global sentinel", namespace: "default", identity: requester("org-0"), global: true, orgID: 0, requester: "org-0", sentinel: true},
		{name: "no membership sentinel", namespace: "default", identity: requester("org--1"), noOrg: true, orgID: -1, requester: "org--1", sentinel: true},
		{name: "sentinel for the other flag", namespace: "default", identity: requester("org--1"), global: true, code: codes.PermissionDenied},
		{name: "sentinel without a flag", namespace: "default", identity: requester("org-0"), code: codes.PermissionDenied},
		{name: "sentinel in a stack", namespace: "stacks-12", identity: requester("org-0"), global: true, code: codes.PermissionDenied},
		{name: "other tenant", namespace: "stacks-12", identity: requester("stacks-13"), code: codes.PermissionDenied},
		{name: "missing identity", namespace: "default", code: codes.InvalidArgument},
		{name: "both flags", namespace: "default", identity: absent, global: true, noOrg: true, code: codes.InvalidArgument},
		{name: "empty namespace", namespace: "", identity: absent, code: codes.InvalidArgument},
		{name: "wildcard namespace", namespace: "*", identity: absent, code: codes.InvalidArgument},
		{name: "global org namespace", namespace: "org-0", identity: absent, global: true, code: codes.InvalidArgument},
		{name: "invalid namespace", namespace: "stacks-x", identity: absent, code: codes.InvalidArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scope, err := parseRequestScope(&authzv1.LegacyGetUserPermissionsRequest{
				Namespace: tc.namespace, Identity: tc.identity, GlobalOrg: tc.global, NoOrgMembership: tc.noOrg,
			})
			require.Equal(t, tc.code, status.Code(err), err)
			if tc.code != codes.OK {
				return
			}
			require.Equal(t, tc.namespace, scope.tenant.Value)
			require.Equal(t, tc.orgID, scope.orgID)
			require.Equal(t, tc.requester, scope.requesterNamespace)
			require.Equal(t, tc.sentinel, scope.sentinel)
		})
	}
	_, err := parseRequestScope(nil)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
}
