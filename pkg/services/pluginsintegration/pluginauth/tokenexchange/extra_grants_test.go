package tokenexchange

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestConfigureExtraGrants(t *testing.T) {
	base := policyFor("example-app", []string{"grafana"}, testManifest)
	for _, tc := range []struct {
		name                                string
		settings                            map[string]string
		wantAudiences, wantPerms, wantDeleg []string
		wantError                           string
	}{
		{name: "unset", settings: map[string]string{}},
		{
			name: "adds what a manifest can't declare",
			settings: map[string]string{
				"extra_audiences":             "authzService grafana",
				"extra_permissions":           "fixed:roles:writer serviceaccounts:write example.ext.grafana.app:*",
				"extra_delegated_permissions": "grafana-other-app/app:get",
			},
			wantAudiences: []string{"authzService"},
			wantPerms:     []string{"fixed:roles:writer", "serviceaccounts:write"},
			wantDeleg:     []string{"grafana-other-app/app:get"},
		},
		{
			name:      "extra permissions are not delegated",
			settings:  map[string]string{"extra_permissions": "serviceaccounts:write"},
			wantPerms: []string{"serviceaccounts:write"},
		},
		{name: "comma separated audiences", settings: map[string]string{"extra_audiences": "a,b"}, wantError: "extra_audiences requires space-separated"},
		{name: "comma separated permissions", settings: map[string]string{"extra_permissions": "users:read,users:write"}, wantError: "extra_permissions requires space-separated"},
		{name: "missing verb", settings: map[string]string{"extra_permissions": "users:"}, wantError: "extra_permissions"},
		{name: "missing colon", settings: map[string]string{"extra_delegated_permissions": "users"}, wantError: "extra_delegated_permissions"},
		{
			name:      "nothing is added when one setting is invalid",
			settings:  map[string]string{"extra_audiences": "authzService", "extra_permissions": "*"},
			wantError: "extra_permissions",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policy := policyFor("example-app", []string{"grafana"}, testManifest)
			err := configureExtraGrants(&policy, tc.settings)
			if tc.wantError != "" {
				require.ErrorContains(t, err, tc.wantError)
				require.Equal(t, base, policy)
				return
			}
			require.NoError(t, err)
			require.Equal(t, append(base.Audiences, tc.wantAudiences...), policy.Audiences)
			require.Equal(t, append(base.Permissions, tc.wantPerms...), policy.Permissions)
			require.Equal(t, append(base.DelegatedPermissions, tc.wantDeleg...), policy.DelegatedPermissions)
			require.Equal(t, policyFor("example-app", []string{"grafana"}, testManifest), base, "the manifest's policy must not change")
		})
	}
}
