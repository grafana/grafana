package settingsschema

import (
	"encoding/json"
	"slices"

	"github.com/grafana/grafana-plugin-sdk-go/experimental/pluginschema"
)

// Annotations on a settings object that record what its manager set. Each
// holds a JSON array of keys: top-level jsonData keys, and secure value keys.
const (
	AnnoKeyManagedKeys    = "settings.grafana.app/managed-keys"
	AnnoKeyManagedSecrets = "settings.grafana.app/managed-secrets"
)

// Managed says what a manager's value of a key allows others to do, from the
// key's x-grafana-managed annotation in the schema.
type Managed string

const (
	// ManagedCloud is locked: only the manager changes it.
	ManagedCloud Managed = "cloud"
	// ManagedCloudOptional may be changed by anyone; a change by someone other
	// than the manager takes the key over from the manager.
	ManagedCloudOptional Managed = "cloud-optional"
)

// ManagedPolicy returns the policy of a top-level key. A key the schema does
// not annotate, or does not declare, is locked.
func ManagedPolicy(s *pluginschema.Settings, key string) Managed {
	if s == nil || s.Spec == nil {
		return ManagedCloud
	}
	p, ok := s.Spec.Properties[key]
	if !ok {
		return ManagedCloud
	}
	if v, _ := p.Extensions.GetString("x-grafana-managed"); Managed(v) == ManagedCloudOptional {
		return ManagedCloudOptional
	}
	return ManagedCloud
}

// ParseManagedKeys reads a managed-keys or managed-secrets annotation. An
// absent or malformed annotation names no keys.
func ParseManagedKeys(annotation string) []string {
	if annotation == "" {
		return nil
	}
	var keys []string
	if err := json.Unmarshal([]byte(annotation), &keys); err != nil {
		return nil
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

// FormatManagedKeys writes keys as a managed-keys or managed-secrets annotation.
func FormatManagedKeys(keys []string) string {
	sorted := slices.Clone(keys)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	if sorted == nil {
		sorted = []string{}
	}
	raw, _ := json.Marshal(sorted)
	return string(raw)
}
