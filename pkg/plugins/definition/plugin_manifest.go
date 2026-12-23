package definition

import (
	"bytes"
	"fmt"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest/manifestio"
	"github.com/grafana/grafana/pkg/apimachinery/manifestcompat"
)

// PluginManifest is a plugin SDK v3 PluginManifest, serialized as plugin.api.json is.
type PluginManifest struct {
	Manifest manifest.PluginManifest

	// Err is why the JSON could not be read. A list of plugin deployments is
	// decoded as a whole, and its publisher may run a newer plugin SDK whose
	// manifests this one cannot read, so one such entry must not fail the
	// others: its reader falls back to the entry's app manifests.
	Err error
}

func (m PluginManifest) MarshalJSON() ([]byte, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	var buf bytes.Buffer
	if err := manifestio.Write(&buf, m.Manifest); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (m *PluginManifest) UnmarshalJSON(raw []byte) error {
	manifest, err := manifestio.Read(bytes.NewReader(raw))
	*m = PluginManifest{Manifest: manifest, Err: err}
	return nil
}

// ApplyPluginManifest makes the plugin manifest, when there is one, the source
// of the app manifests: Manifests and Settings are replaced by its groups. A
// manifest that cannot be read, or that belongs to another plugin, is an error,
// and the definition is left as it was.
func (p *PluginDefinition) ApplyPluginManifest() error {
	if p.Plugin == nil {
		return nil
	}
	if p.Plugin.Err != nil {
		return p.Plugin.Err
	}
	pm := p.Plugin.Manifest
	if pm.ID != p.JSONData.ID {
		return fmt.Errorf("manifest plugin ID %q does not match plugin %q", pm.ID, p.JSONData.ID)
	}
	manifests, err := appManifests(pm)
	if err != nil {
		return err
	}
	p.Manifests, p.Settings = nil, nil
	for _, m := range manifests {
		if m.Group == p.JSONData.ID {
			// It describes the settings API, not an API of its own.
			p.Settings = m
		} else {
			p.Manifests = append(p.Manifests, m)
		}
	}
	return nil
}

// Group is the API group the plugin manifest declares under name. It is false
// when there is no plugin manifest, or when the group is not in it.
func (p PluginDefinition) Group(name string) (manifest.GroupDefinition, bool) {
	if p.Plugin == nil || p.Plugin.Err != nil {
		return manifest.GroupDefinition{}, false
	}
	for _, api := range p.Plugin.Manifest.APIs {
		if api.Group == name {
			return api, true
		}
	}
	return manifest.GroupDefinition{}, false
}

// appManifests projects each API group of a plugin manifest as an app manifest.
func appManifests(pm manifest.PluginManifest) ([]*app.ManifestData, error) {
	manifests := make([]*app.ManifestData, 0, len(pm.APIs))
	for _, api := range pm.APIs {
		manifest, err := manifestcompat.AppManifest(api)
		if err != nil {
			return nil, fmt.Errorf("group %q: %w", api.Group, err)
		}
		manifest.AppName = pm.ID
		manifest.AppDisplayName = pm.Title
		applyPluginAccess(manifest, pm.Access, pm.Roles)
		manifests = append(manifests, manifest)
	}
	return manifests, nil
}
