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

// FillPluginManifest builds Plugin from the other fields when it is missing,
// as the loader does for a plugin that ships no plugin.api.json, and completes
// its settings group. What cannot be converted is left out, and the error says
// what: Plugin is nil only when nothing valid is left.
func (p *PluginDefinition) FillPluginManifest() error {
	if p.Plugin != nil {
		return nil
	}
	pm, errs := convertPluginManifest(*p)
	p.Plugin = pm
	return errors.Join(append(errs, p.completePluginManifest())...)
}

// convertPluginManifest builds the PluginManifest of a plugin that ships no
// plugin.api.json, from plugin.json and the app manifests loaded from
// app-sdk-manifest.json. Each group is converted as the router converts an app
// manifest it serves, so the groups served do not change. A group, or its
// access and roles, that cannot be converted is left out, with an error. An
// app's settings group is added by completePluginManifest.
func convertPluginManifest(p PluginDefinition) (*manifest.PluginManifest, []error) {
	pm := manifest.PluginManifest{
		ID:          p.JSONData.ID,
		Title:       p.JSONData.Name,
		Description: p.JSONData.Info.Description,
		Version:     p.JSONData.Info.Version,
		Server:      p.JSONData.Backend,
	}
	if iam := p.JSONData.IAM; iam != nil {
		for _, permission := range iam.Permissions {
			pm.Access.Permissions = append(pm.Access.Permissions, manifest.Permission{Action: permission.Action, Scope: permission.Scope})
		}
	}
	declared := p.Manifests
	if p.Settings != nil {
		// Its access and roles are the plugin's. Its group is replaced by the
		// settings API LoadSettings builds on it.
		declared = append([]*app.ManifestData{p.Settings}, p.Manifests...)
	}
	var errs []error
	for _, m := range declared {
		if m == nil {
			continue
		}
		if group, err := manifestcompat.GroupDefinition(m); err != nil {
			errs = append(errs, fmt.Errorf("group %q is left out: %w", m.Group, err))
		} else {
			pm.APIs = append(pm.APIs, group)
		}
		access, roles, err := manifestcompat.PluginAccess(m)
		if err != nil {
			errs = append(errs, fmt.Errorf("the access and roles of group %q are left out: %w", m.Group, err))
			continue
		}
		pm.Access = manifest.MergeAccess(pm.Access, access)
		if merged, err := manifest.MergeRoles(pm.Roles, roles); err != nil {
			errs = append(errs, fmt.Errorf("the roles of group %q are left out: %w", m.Group, err))
		} else {
			pm.Roles = merged
		}
	}
	return &pm, errs
}

// completePluginManifest replaces an app's settings group in the plugin
// manifest with the settings API LoadSettings derives from it, plugin.json and
// the schemas, so a reader of the manifest needs none of those. What is then
// invalid is left out, as servableManifest leaves it out. When nothing valid
// is left the manifest is dropped, and readers use the other fields.
func (p *PluginDefinition) completePluginManifest() error {
	if p.Plugin == nil {
		return nil
	}
	pm := *p.Plugin
	// LoadSettings replaces Settings, which stays the foundation it builds on
	// for a reader that loads the settings again.
	completed := *p
	var errs []error
	if p.JSONData.Type == plugins.TypeApp {
		if err := completed.LoadSettings(); err != nil {
			errs = append(errs, err)
		}
		pm.APIs = slices.DeleteFunc(slices.Clone(pm.APIs), func(g manifest.GroupDefinition) bool { return g.Group == p.JSONData.ID })
		if completed.Settings != nil {
			if group, err := manifestcompat.GroupDefinition(completed.Settings); err != nil {
				errs = append(errs, fmt.Errorf("the settings group cannot be converted: %w", err))
			} else {
				pm.APIs = append([]manifest.GroupDefinition{group}, pm.APIs...)
			}
		}
	}
	valid, err := servableManifest(pm)
	errs = append(errs, err)
	if valid == nil {
		p.Plugin = nil
		return errors.Join(errs...)
	}
	p.Plugin = valid
	p.Settings = completed.Settings
	return errors.Join(errs...)
}

// servableManifest is pm with what makes it invalid left out: each API group
// that is invalid beside the settings group, then the roles, then the access.
// It is nil when even the plugin's own properties and settings group are
// invalid, because nothing of the plugin can then be served from it.
func servableManifest(pm manifest.PluginManifest) (*manifest.PluginManifest, error) {
	if err := pm.Validate(); err == nil {
		return &pm, nil
	}
	base := pm
	base.APIs, base.Roles, base.Access = nil, manifest.PluginRoles{}, manifest.PluginAccess{}
	var others []manifest.GroupDefinition
	for _, g := range pm.APIs {
		if g.Group == pm.ID {
			base.APIs = append(base.APIs, g)
		} else {
			others = append(others, g)
		}
	}
	if err := base.Validate(); err != nil {
		return nil, fmt.Errorf("the plugin manifest is invalid: %w", err)
	}
	var errs []error
	for _, g := range others {
		candidate := base
		candidate.APIs = append(slices.Clone(base.APIs), g)
		if err := candidate.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("group %q is left out: %w", g.Group, err))
			continue
		}
		base.APIs = candidate.APIs
	}
	withRoles := base
	withRoles.Roles = rolesFor(pm.Roles, base.APIs)
	if err := withRoles.Validate(); err != nil {
		errs = append(errs, fmt.Errorf("the roles are left out: %w", err))
	} else {
		base = withRoles
	}
	withAccess := base
	withAccess.Access = pm.Access
	if err := withAccess.Validate(); err != nil {
		errs = append(errs, fmt.Errorf("the access is left out: %w", err))
	} else {
		base = withAccess
	}
	return &base, errors.Join(errs...)
}

// rolesFor is roles without what refers to groups not in apis: role kinds in
// other groups, roles left with no kinds, and bindings to such roles.
func rolesFor(roles manifest.PluginRoles, apis []manifest.GroupDefinition) manifest.PluginRoles {
	served := map[string]bool{}
	for _, g := range apis {
		served[g.Group] = true
	}
	out := manifest.PluginRoles{}
	if roles.Declare != nil {
		out.Declare = map[string]manifest.Role{}
	}
	for name, role := range roles.Declare {
		kinds := slices.DeleteFunc(slices.Clone(role.Kinds), func(k manifest.RoleKind) bool { return !served[k.Group] })
		if len(role.Kinds) > 0 && len(kinds) == 0 {
			continue
		}
		role.Kinds = kinds
		out.Declare[name] = role
	}
	if b := roles.Bindings; b != nil {
		declared := func(names []string) []string {
			return slices.DeleteFunc(slices.Clone(names), func(name string) bool { _, ok := out.Declare[name]; return !ok })
		}
		out.Bindings = &manifest.RoleBindings{Viewer: declared(b.Viewer), Editor: declared(b.Editor), Admin: declared(b.Admin)}
	}
	return out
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
