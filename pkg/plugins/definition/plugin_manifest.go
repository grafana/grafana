package definition

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest/manifestio"
	"github.com/grafana/grafana/pkg/apimachinery/manifestcompat"
	"github.com/grafana/grafana/pkg/plugins"
)

// pluginDefinitionFields is PluginDefinition without its JSON methods.
type pluginDefinitionFields PluginDefinition

// MarshalJSON writes Plugin as plugin.api.json is written: the PluginManifest
// type has no JSON tags of its own.
func (p PluginDefinition) MarshalJSON() ([]byte, error) {
	out := struct {
		pluginDefinitionFields
		Plugin json.RawMessage `json:"plugin,omitempty"`
	}{pluginDefinitionFields: pluginDefinitionFields(p)}
	if p.Plugin != nil {
		var buf bytes.Buffer
		if err := manifestio.Write(&buf, *p.Plugin); err != nil {
			return nil, fmt.Errorf("plugin %q: %w", p.JSONData.ID, err)
		}
		out.Plugin = buf.Bytes()
	}
	return json.Marshal(out)
}

// UnmarshalJSON reads Plugin as plugin.api.json is read. A list of plugin
// deployments is decoded as a whole, and its publisher may run a newer plugin
// SDK whose manifests this one cannot read, so such a manifest is dropped
// rather than failing the list: readers then use the other fields.
func (p *PluginDefinition) UnmarshalJSON(raw []byte) error {
	in := struct {
		*pluginDefinitionFields
		Plugin json.RawMessage `json:"plugin,omitempty"`
	}{pluginDefinitionFields: (*pluginDefinitionFields)(p)}
	if err := json.Unmarshal(raw, &in); err != nil {
		return err
	}
	p.Plugin = nil
	if len(in.Plugin) == 0 || string(in.Plugin) == "null" {
		return nil
	}
	pm, err := manifestio.Read(bytes.NewReader(in.Plugin))
	if err != nil {
		warnOnce("Ignoring a plugin manifest that cannot be read", p.JSONData.ID, err)
		return nil
	}
	p.Plugin = &pm
	return nil
}

// ApplyPluginManifest derives the app manifests that readers not yet on the
// PluginManifest still use. Settings is always derived, because the manifest's
// settings group is the complete settings API. Manifests are derived only when
// the definition has none: app manifests sent beside the PluginManifest can
// carry what it cannot, such as an HTTP operator's webhooks. A manifest that
// belongs to another plugin is an error, and the definition is left as it was.
func (p *PluginDefinition) ApplyPluginManifest() error {
	if p.Plugin == nil {
		return nil
	}
	if p.Plugin.ID != p.JSONData.ID {
		return fmt.Errorf("manifest plugin ID %q does not match plugin %q", p.Plugin.ID, p.JSONData.ID)
	}
	manifests, err := appManifests(*p.Plugin)
	if err != nil {
		return err
	}
	var settings *app.ManifestData
	apis := make([]*app.ManifestData, 0, len(manifests))
	for _, m := range manifests {
		if m.Group == p.JSONData.ID {
			// It describes the settings API, not an API of its own.
			settings = m
		} else {
			apis = append(apis, m)
		}
	}
	p.Settings = settings
	if len(p.Manifests) == 0 {
		p.Manifests = apis
	}
	return nil
}

// Group is the API group the plugin manifest declares under name. It is false
// when there is no plugin manifest, or when the group is not in it.
func (p PluginDefinition) Group(name string) (manifest.GroupDefinition, bool) {
	if p.Plugin == nil {
		return manifest.GroupDefinition{}, false
	}
	for _, api := range p.Plugin.APIs {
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
		m, err := manifestcompat.AppManifest(api)
		if err != nil {
			return nil, fmt.Errorf("group %q: %w", api.Group, err)
		}
		m.AppName = pm.ID
		m.AppDisplayName = pm.Title
		applyPluginAccess(m, pm.Access, pm.Roles)
		manifests = append(manifests, m)
	}
	return manifests, nil
}

// convertPluginManifest builds the PluginManifest of a plugin that ships no
// plugin.api.json, from plugin.json and the app manifests loaded from
// app-sdk-manifest.json. Each group is converted as the router converts an app
// manifest it serves, so the groups served do not change. It is nil for a
// plugin other than an app that declares no API.
func convertPluginManifest(p PluginDefinition) (*manifest.PluginManifest, error) {
	pm := manifest.PluginManifest{
		ID:          p.JSONData.ID,
		Title:       p.JSONData.Name,
		Description: p.JSONData.Info.Description,
		Version:     p.JSONData.Info.Version,
		Server:      p.JSONData.Backend,
	}
	switch {
	case p.JSONData.Type == plugins.TypeApp:
		raw, err := json.Marshal(p.JSONData)
		if err != nil {
			return nil, err
		}
		if pm, err = manifestio.FromPluginJSON(bytes.NewReader(raw)); err != nil {
			return nil, err
		}
	case len(p.Manifests) == 0:
		return nil, nil
	}
	declared := p.Manifests
	if p.Settings != nil {
		// It replaces the settings group plugin.json implies, as LoadSettings
		// builds on it rather than on plugin.json alone.
		pm.APIs = slices.DeleteFunc(pm.APIs, func(g manifest.GroupDefinition) bool { return g.Group == p.JSONData.ID })
		declared = append([]*app.ManifestData{p.Settings}, p.Manifests...)
	}
	for _, m := range declared {
		group, err := manifestcompat.GroupDefinition(m)
		if err != nil {
			return nil, fmt.Errorf("group %q: %w", m.Group, err)
		}
		access, roles, err := manifestcompat.PluginAccess(m)
		if err != nil {
			return nil, fmt.Errorf("group %q: %w", m.Group, err)
		}
		pm.Access = manifest.MergeAccess(pm.Access, access)
		if pm.Roles, err = manifest.MergeRoles(pm.Roles, roles); err != nil {
			return nil, fmt.Errorf("group %q: %w", m.Group, err)
		}
		pm.APIs = append(pm.APIs, group)
	}
	return &pm, nil
}

// completePluginManifest replaces an app's settings group in the plugin
// manifest with the settings API LoadSettings derives from it, plugin.json and
// the schemas, so a reader of the manifest needs none of those. When that
// fails, or the manifest is then invalid, it is dropped, and readers use the
// other fields.
func (p *PluginDefinition) completePluginManifest() error {
	if p.Plugin == nil {
		return nil
	}
	pm := *p.Plugin
	// LoadSettings replaces Settings, which stays the foundation it builds on
	// for a reader that loads the settings again.
	completed := *p
	var loadErr error
	if p.JSONData.Type == plugins.TypeApp {
		loadErr = completed.LoadSettings()
		if completed.Settings == nil {
			p.Plugin = nil
			return loadErr
		}
		group, err := manifestcompat.GroupDefinition(completed.Settings)
		if err != nil {
			p.Plugin = nil
			return errors.Join(loadErr, fmt.Errorf("the settings group cannot be converted: %w", err))
		}
		pm.APIs = slices.Clone(pm.APIs)
		if i := slices.IndexFunc(pm.APIs, func(g manifest.GroupDefinition) bool { return g.Group == p.JSONData.ID }); i >= 0 {
			pm.APIs[i] = group
		} else {
			pm.APIs = append([]manifest.GroupDefinition{group}, pm.APIs...)
		}
	}
	if err := pm.Validate(); err != nil {
		p.Plugin = nil
		return errors.Join(loadErr, fmt.Errorf("the plugin manifest is invalid: %w", err))
	}
	p.Plugin = &pm
	p.Settings = completed.Settings
	return loadErr
}

// StableErrorText is err's text with its lines sorted. Errors joined from maps
// come in a different order each time.
func StableErrorText(err error) string {
	lines := strings.Split(err.Error(), "\n")
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

// warned holds the (message, plugin, reason) triples warnOnce has logged. It
// is bounded by the plugins and the ways their manifests can be wrong.
var warned sync.Map

// warnOnce logs a warning about a plugin the first time it is given. Plugins
// are loaded and deployment lists decoded on every poll, and the reason does
// not change until the plugin does.
func warnOnce(msg, pluginID string, err error) {
	if _, seen := warned.LoadOrStore(msg+"\x00"+pluginID+"\x00"+StableErrorText(err), struct{}{}); !seen {
		backend.Logger.Warn(msg, "pluginId", pluginID, "error", err)
	}
}
