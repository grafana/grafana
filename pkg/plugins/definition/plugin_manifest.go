package definition

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/app/pluginmanifest"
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

// ApplyPluginManifest projects the plugin's APIs for app SDK consumers.
// Only operator webhooks have to come from the deployment's app manifests.
func (p *PluginDefinition) ApplyPluginManifest() error {
	if p.Plugin == nil {
		return nil
	}
	if p.JSONData.ID != "" && p.Plugin.ID != p.JSONData.ID {
		return fmt.Errorf("manifest plugin ID %q does not match plugin %q", p.Plugin.ID, p.JSONData.ID)
	}
	pm := p.Plugin
	p.JSONData.ID = pm.ID
	p.JSONData.Backend = pm.Server
	p.JSONData.Name = cmp.Or(pm.Title, p.JSONData.Name)
	p.JSONData.Info.Version = cmp.Or(pm.Version, p.JSONData.Info.Version)
	p.JSONData.Info.Description = cmp.Or(pm.Description, p.JSONData.Info.Description)
	if p.JSONData.Type == "" {
		if strings.HasSuffix(pm.ID, "-app") {
			p.JSONData.Type = plugins.TypeApp
		} else if strings.HasSuffix(pm.ID, "-datasource") {
			p.JSONData.Type = plugins.TypeDataSource
		}
	}

	operators := make(map[string]*app.ManifestOperatorInfo)
	for _, m := range p.Manifests {
		if m != nil && m.Operator != nil {
			operators[m.Group] = m.Operator
		}
	}
	manifests, err := appManifests(*pm)
	p.Manifests, p.Settings = nil, nil
	for _, m := range manifests {
		if m.Group == pm.ID {
			p.Settings = m
		} else {
			m.Operator = operators[m.Group]
			p.Manifests = append(p.Manifests, m)
		}
	}
	return err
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

// APIGroupNames names the API groups the plugin serves, other than its
// settings API: the plugin manifest's, then those only its app manifests name.
// Those are an entry's without a plugin manifest, such as one from a publisher
// that predates it, and groups left out of the plugin manifest, which a caller
// still tries so that it reports them.
func (p PluginDefinition) APIGroupNames() []string {
	var names []string
	if p.Plugin != nil {
		for _, api := range p.Plugin.APIs {
			if api.Group != p.Plugin.ID {
				names = append(names, api.Group)
			}
		}
	}
	for _, m := range p.Manifests {
		if m != nil && m.Group != "" && !slices.Contains(names, m.Group) {
			names = append(names, m.Group)
		}
	}
	return names
}

// APIGroup is the API group name as the plugin serves it: as its plugin
// manifest declares it, or else converted from its app manifest. A group the
// plugin manifest leaves out is an error, so that a stale app manifest never
// brings back a group the conversion dropped. Only an entry without a plugin
// manifest is converted: one from a publisher that predates it, or a core or
// bridge entry, which has no plugin ID.
func (p PluginDefinition) APIGroup(name string) (manifest.GroupDefinition, error) {
	if p.Plugin != nil {
		group, ok := p.Group(name)
		if !ok {
			return manifest.GroupDefinition{}, fmt.Errorf("plugin %q does not declare group %q", p.Plugin.ID, name)
		}
		return group, nil
	}
	m := p.AppManifest(name)
	if m == nil {
		return manifest.GroupDefinition{}, fmt.Errorf("plugin %q does not declare group %q", p.JSONData.ID, name)
	}
	group, err := GroupFromAppManifest(m)
	if err != nil {
		return manifest.GroupDefinition{}, fmt.Errorf("plugin %q: %w", p.JSONData.ID, err)
	}
	return group, nil
}

// AppManifest is the app manifest of group name, or nil when there is none.
func (p PluginDefinition) AppManifest(name string) *app.ManifestData {
	for _, m := range p.Manifests {
		if m != nil && m.Group == name {
			return m
		}
	}
	return nil
}

// SettingsGroup is the group that declares an app's settings API: the plugin
// manifest's group named by the plugin ID, or else the settings manifest of a
// plugin that has no plugin manifest, such as one whose ID a plugin manifest
// does not allow. It is false when the plugin declares neither.
func (p PluginDefinition) SettingsGroup() (*manifest.GroupDefinition, bool, error) {
	if p.Plugin != nil {
		group, ok := p.Group(p.JSONData.ID)
		if !ok {
			return nil, false, nil
		}
		return &group, true, nil
	}
	if p.Settings == nil {
		return nil, false, nil
	}
	group, err := GroupFromAppManifest(p.Settings)
	if err != nil {
		return nil, false, fmt.Errorf("plugin %q: settings manifest: %w", p.JSONData.ID, err)
	}
	return &group, true, nil
}

// appManifests projects each API group of a plugin manifest as an app manifest.
func appManifests(pm manifest.PluginManifest) ([]*app.ManifestData, error) {
	var errs []error
	manifests := make([]*app.ManifestData, 0, len(pm.APIs))
	for _, api := range pm.APIs {
		m, err := manifestcompat.AppManifest(api)
		if err != nil {
			errs = append(errs, fmt.Errorf("group %q: %w", api.Group, err))
			continue
		}
		m.AppName = pm.ID
		m.AppDisplayName = pm.Title
		applyPluginAccess(m, pm.Access, pm.Roles)
		manifests = append(manifests, m)
	}
	return manifests, errors.Join(errs...)
}

// FillPluginManifest converts a legacy definition only when the plugin has
// no native manifest. Keep the original settings declaration for older
// readers, which apply plugin.json routes themselves.
func (p *PluginDefinition) FillPluginManifest() error {
	if p.Plugin != nil {
		return nil
	}
	legacy := *p
	var errs []error
	if legacy.JSONData.Type == plugins.TypeApp {
		if err := legacy.LoadSettings(); err != nil {
			errs = append(errs, err)
		}
	}
	pm, conversionErrs := convertPluginManifest(legacy)
	errs = append(errs, conversionErrs...)
	valid, err := servableManifest(pm)
	p.Plugin = valid
	err = errors.Join(append(errs, err)...)
	var leftOut accessLeftOutError
	p.AccessIncomplete = valid != nil && errors.As(err, &leftOut)
	return err
}

// accessLeftOutError is a conversion error that leaves declared access or roles
// out of the plugin manifest.
type accessLeftOutError struct{ error }

func (e accessLeftOutError) Unwrap() error { return e.error }

func convertPluginManifest(p PluginDefinition) (manifest.PluginManifest, []error) {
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
		declared = append([]*app.ManifestData{p.Settings}, p.Manifests...)
	}
	var errs []error
	for _, m := range declared {
		if m == nil {
			continue
		}
		if group, err := GroupFromAppManifest(m); err != nil {
			errs = append(errs, fmt.Errorf("group %q is left out: %w", m.Group, err))
		} else {
			pm.APIs = append(pm.APIs, group)
		}
		access, roles, err := pluginmanifest.AccessFromAppManifest(*m)
		if err != nil {
			errs = append(errs, accessLeftOutError{fmt.Errorf("the access and roles of group %q are left out: %w", m.Group, err)})
			continue
		}
		pm.Access = manifest.MergeAccess(pm.Access, access)
		if merged, err := manifest.MergeRoles(pm.Roles, roles); err != nil {
			errs = append(errs, accessLeftOutError{fmt.Errorf("the roles of group %q are left out: %w", m.Group, err)})
		} else {
			pm.Roles = merged
		}
	}
	return pm, errs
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
		errs = append(errs, accessLeftOutError{fmt.Errorf("the roles are left out: %w", err)})
	} else {
		base = withRoles
	}
	withAccess := base
	withAccess.Access = pm.Access
	if err := withAccess.Validate(); err != nil {
		errs = append(errs, accessLeftOutError{fmt.Errorf("the access is left out: %w", err)})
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
