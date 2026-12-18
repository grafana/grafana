package authn

import "strings"

// SplitTokenPermissions preserves the token's distinction between fixed roles,
// Grafana actions and Kubernetes resource grants.
func SplitTokenPermissions(grants []string) (roles, actions, k8s []string) {
	if len(grants) > 0 {
		roles = make([]string, 0, len(grants))
		actions = make([]string, 0, len(grants))
		k8s = make([]string, 0, len(grants))
	}

	for _, grant := range grants {
		switch {
		case strings.HasPrefix(grant, "fixed:"):
			roles = append(roles, grant)
		case strings.Contains(grant, "grafana.app"):
			k8s = append(k8s, grant)
		default:
			actions = append(actions, grant)
		}
	}

	return
}
