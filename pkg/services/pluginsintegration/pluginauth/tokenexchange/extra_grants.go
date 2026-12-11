package tokenexchange

import (
	"fmt"
	"slices"
	"strings"

	v3 "github.com/grafana/grafana/pkg/plugins/backendplugin/v3"
)

// Settings in a plugin's [plugin.<id>] section that add to what its app
// manifest grants, for what a manifest can't declare, such as RBAC actions and
// roles or the audiences of services outside Grafana's API. Each takes a
// space-separated list. plugin-manifests reads the same settings, from its own
// per-plugin sections, for the plugin's CAP token in Grafana Cloud.
const (
	settingExtraAudiences            = "extra_audiences"
	settingExtraPermissions          = "extra_permissions"
	settingExtraDelegatedPermissions = "extra_delegated_permissions"
)

// configureExtraGrants adds the extra audiences and permissions settings give
// the plugin to policy. Only server configuration can add them: the plugin
// never sees its settings' keys. Extra permissions are granted to the plugin's
// own tokens only; to use one on behalf of a caller, it must also be in
// extra_delegated_permissions. Nothing is added if any setting is invalid.
func configureExtraGrants(policy *v3.LocalAccessPolicy, settings map[string]string) error {
	audiences := strings.Fields(settings[settingExtraAudiences])
	for _, audience := range audiences {
		if strings.Contains(audience, ",") {
			return fmt.Errorf("%s requires space-separated audiences", settingExtraAudiences)
		}
	}
	permissions := strings.Fields(settings[settingExtraPermissions])
	delegated := strings.Fields(settings[settingExtraDelegatedPermissions])
	for key, list := range map[string][]string{settingExtraPermissions: permissions, settingExtraDelegatedPermissions: delegated} {
		for _, permission := range list {
			action, verb, ok := strings.Cut(permission, ":")
			if !ok || action == "" || verb == "" || strings.Contains(permission, ",") {
				return fmt.Errorf("%s requires space-separated actions", key)
			}
		}
	}

	policy.Audiences = withExtra(policy.Audiences, audiences)
	policy.Permissions = withExtra(policy.Permissions, permissions)
	policy.DelegatedPermissions = withExtra(policy.DelegatedPermissions, delegated)
	return nil
}

// withExtra returns list with the values it lacks appended, in a new slice, so
// that a copy of the policy it came from keeps its grants.
func withExtra(list, values []string) []string {
	out := slices.Clone(list)
	for _, value := range values {
		if !slices.Contains(out, value) {
			out = append(out, value)
		}
	}
	return out
}
