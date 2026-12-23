package kindstore

import (
	"fmt"

	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
)

// CheckGroupDefinition reports why the store cannot serve the kinds of group,
// if it cannot: it serves plugin callbacks only, not scripted hooks.
func CheckGroupDefinition(group manifest.GroupDefinition) error {
	for _, version := range group.Versions {
		if version.Rewrite != "" {
			continue
		}
		for _, name := range group.KindNamesForVersion(version.Name) {
			if _, err := versionHooks(group.Kinds[name].Hooks, version.Name); err != nil {
				return fmt.Errorf("%s/%s %s: %w", group.Group, version.Name, name, err)
			}
		}
	}
	return nil
}
