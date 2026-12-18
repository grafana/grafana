package legacypermissions_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/localcache"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
	"github.com/grafana/grafana/pkg/services/authz/rbac/legacypermissions"
	"github.com/grafana/grafana/pkg/services/licensing"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationEmbeddedLegacySentinelNamespaceValidation(t *testing.T) {
	for _, tc := range []struct {
		name, stack, namespace, original string
		noOrgMembership, globalOrg       bool
	}{
		{"sentinel without missing-membership state", "", "default", "org--1", false, false},
		{"other negative org", "", "default", "org--2", true, false},
		{"different organization", "", "org-2", "org-3", true, false},
		{"different stack", "12", "stacks-12", "stacks-13", true, false},
		{"self-managed sentinel in cloud", "12", "stacks-12", "org--1", true, false},
		{"sentinel without global state", "", "default", "org-0", false, false},
		{"global sentinel with missing-membership state", "", "default", "org-0", true, false},
		{"missing-membership sentinel with global state", "", "default", "org--1", false, true},
		{"global different organization", "", "org-2", "org-3", false, true},
		{"global different stack", "12", "stacks-12", "stacks-13", false, true},
		{"self-managed global sentinel in cloud", "12", "stacks-12", "org-0", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loaderConfig(false)
			cfg.StackID = tc.stack
			client := legacypermissions.NewEmbeddedClient(nil, cfg)
			got, err := client.LegacyGetUserPermissions(t.Context(), legacypermissions.LegacyPermissionCaller(tc.namespace), legacyclient.LegacyGetUserPermissionsRequest{
				Namespace: tc.namespace, NoOrgMembership: tc.noOrgMembership, GlobalOrg: tc.globalOrg,
				Identity: legacyclient.LegacyPermissionIdentity{RequesterNamespace: &tc.original},
			})
			require.ErrorContains(t, err, "requester namespace does not match tenant scope")
			require.Empty(t, got.Permissions)
		})
	}
}

func TestIntegrationEmbeddedLegacyRejectsMismatchedRequesterNamespace(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	sql := db.NewTestStore(t)
	cfg := loaderConfig(false)
	cfg.StackID = "12"
	client := legacypermissions.NewEmbeddedClient(legacypermissions.NewLoader(sql, legacypermissions.NewRoleCatalog(), resourcepermissions.NewActionSetService(), localcache.New(0, 0), cfg, &licensing.OSSLicensingService{}), cfg)
	wrongNamespace := "stacks-13"
	_, err := client.LegacyGetUserPermissions(t.Context(), legacypermissions.LegacyPermissionCaller("stacks-12"), legacyclient.LegacyGetUserPermissionsRequest{
		Namespace: "stacks-12", Identity: legacyclient.LegacyPermissionIdentity{RequesterNamespace: &wrongNamespace},
	})
	require.ErrorContains(t, err, "requester namespace does not match tenant scope")
}
