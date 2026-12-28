package router

import (
	"cmp"
	"context"
	"maps"
	"slices"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/app/pluginmanifest"
	"github.com/grafana/grafana-plugin-sdk-go/v3/apis/apps/v1alpha1"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana-plugin-sdk-go/v3/routes"
	"github.com/grafana/grafana/pkg/plugins/auth"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// pluginDiscoveryList is the list of plugins that serve the groups in the group
// list (definitionDiscoveryList).
const pluginDiscoveryList = manifestDiscoveryPrefix + "/plugins"

var pluginsResource = schema.GroupResource{Group: discoveryGroup, Resource: "plugins"}

type pluginSummaryList struct {
	APIVersion string          `json:"apiVersion"`
	Kind       string          `json:"kind"`
	Items      []pluginSummary `json:"items"`
}

// pluginSummary describes one plugin: what is true of all its groups, which the
// group list has the rest of.
type pluginSummary struct {
	ID string `json:"id"`
	pluginDeclaration
	// Groups are the plugin's groups the caller may see.
	Groups []string `json:"groups"`
}

// pluginDeclaration is what a plugin declares about itself, apart from its
// APIs, in the format of its manifest. The access is what it asks for: what it
// is granted is decided elsewhere, and can differ.
type pluginDeclaration struct {
	Title   string `json:"title,omitempty"`
	Version string `json:"version,omitempty"`
	// Server is whether the plugin has a server for the router to call. A
	// group needs it only when its handler is processedByPlugin.
	Server    bool                              `json:"server,omitempty"`
	Runnables []v1alpha1.PluginManifestRunnable `json:"runnables,omitempty"`
	// Access is empty when the plugin asks for nothing. It is nil, and Roles is
	// too, when the router does not know what the plugin declares.
	Access *v1alpha1.PluginManifestAccess `json:"access,omitempty"`
	Roles  *v1alpha1.PluginManifestRoles  `json:"roles,omitempty"`
}

// declarationOf returns what plugin declares, from its plugin.json and app
// manifests when it has no plugin manifest.
func declarationOf(plugin definition.PluginDefinition) pluginDeclaration {
	out := pluginDeclaration{Title: plugin.JSONData.Name, Version: plugin.JSONData.Info.Version, Server: plugin.JSONData.Backend}
	pm := plugin.Plugin
	if pm == nil {
		out.setAppAccess(plugin.JSONData.IAM, append([]*app.ManifestData{plugin.Settings}, plugin.Manifests...)...)
		return out
	}
	out.Title, out.Version = cmp.Or(pm.Title, out.Title), cmp.Or(pm.Version, out.Version)
	out.Server = pm.Server || out.Server
	for _, task := range pm.Runnables {
		runnable := v1alpha1.PluginManifestRunnable{Target: task.Target}
		if task.Description != "" {
			runnable.Description = new(task.Description)
		}
		out.Runnables = append(out.Runnables, runnable)
	}
	if !plugin.AccessIncomplete {
		out.setAccess(pm.Access, pm.Roles)
	}
	return out
}

// appDeclaration is what the manifest of an app that runs in this process
// declares. It has no version or server of its own.
func appDeclaration(m *app.ManifestData) pluginDeclaration {
	out := pluginDeclaration{Title: cmp.Or(m.AppDisplayName, m.AppName)}
	out.setAppAccess(nil, m)
	return out
}

func (d *pluginDeclaration) setAccess(access manifest.PluginAccess, roles manifest.PluginRoles) {
	d.Access, d.Roles = new(v1alpha1.AccessFromPluginAccess(access)), nil
	if len(roles.Declare) > 0 || roles.Bindings != nil {
		d.Roles = new(v1alpha1.RolesFromPluginRoles(roles))
	}
}

// setAppAccess sets the access that app manifests declare, with the
// permissions of a plugin.json. It sets none when part of it can't be read: a
// list that leaves some out would look like less access than the plugin asks
// for.
func (d *pluginDeclaration) setAppAccess(iam *auth.IAM, manifests ...*app.ManifestData) {
	var access manifest.PluginAccess
	var roles manifest.PluginRoles
	found := false
	for _, m := range manifests {
		if m == nil {
			continue
		}
		a, r, err := pluginmanifest.AccessFromAppManifest(*m)
		if err != nil {
			return
		}
		if roles, err = manifest.MergeRoles(roles, r); err != nil {
			return
		}
		access, found = manifest.MergeAccess(access, a), true
	}
	if !found {
		return
	}
	if iam != nil {
		var legacy manifest.PluginAccess
		for _, p := range iam.Permissions {
			legacy.Permissions = append(legacy.Permissions, manifest.Permission{Action: p.Action, Scope: p.Scope})
		}
		access = manifest.MergeAccess(access, legacy)
	}
	d.setAccess(access, roles)
}

// merge combines the declarations of two of a plugin's groups. They can be
// mounted from two releases of it for a while, or one may not know everything,
// and the list must not understate what the plugin has.
func (d pluginDeclaration) merge(other pluginDeclaration) pluginDeclaration {
	out := d
	out.Title, out.Version = cmp.Or(d.Title, other.Title), cmp.Or(d.Version, other.Version)
	out.Server = d.Server || other.Server
	out.Runnables = slices.Clone(d.Runnables)
	for _, task := range other.Runnables {
		if !slices.ContainsFunc(out.Runnables, func(r v1alpha1.PluginManifestRunnable) bool { return r.Target == task.Target }) {
			out.Runnables = append(out.Runnables, task)
		}
	}
	switch {
	case other.Access == nil:
		return out
	case d.Access == nil:
		out.Access, out.Roles = other.Access, other.Roles
		return out
	}
	roles, otherRoles := d.Roles.ToPluginRoles(), other.Roles.ToPluginRoles()
	for name, role := range otherRoles.Declare {
		// MergeRoles refuses a role whose title or description changed.
		if known, ok := roles.Declare[name]; ok {
			role.Title, role.Description = known.Title, known.Description
			otherRoles.Declare[name] = role
		}
	}
	roles, err := manifest.MergeRoles(roles, otherRoles)
	if err != nil {
		out.Access, out.Roles = nil, nil
		return out
	}
	out.setAccess(manifest.MergeAccess(d.Access.ToPluginAccess(), other.Access.ToPluginAccess()), roles)
	return out
}

// buildPluginSummaries renders the list of the plugins that serve backends'
// groups. A group whose plugin is not known, such as a forwarded one, is only
// in the group list.
func buildPluginSummaries(backends []Backend) cachedDoc {
	list := pluginSummaryList{APIVersion: discoveryGroupVersion.GroupVersion, Kind: "PluginSummaryList", Items: []pluginSummary{}}
	plugins := map[string]*pluginSummary{}
	for _, b := range sortedManifestBackends(backends) {
		id := backendPluginID(b)
		if id == "" {
			continue
		}
		plugin := plugins[id]
		if plugin == nil {
			plugin = &pluginSummary{ID: id}
			plugins[id] = plugin
		}
		plugin.Groups = append(plugin.Groups, b.Group().Name)
		if p := pluginBackendOf(b); p != nil {
			declared := p.declared
			// A deployment can have a host that the plugin's own files don't mention.
			declared.Server = declared.Server || p.hasBackend
			plugin.pluginDeclaration = plugin.merge(declared)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(plugins)) {
		list.Items = append(list.Items, *plugins[id])
	}
	return newJSONDoc(list)
}

// pluginSummariesFor returns the list of the plugins with a group v may see.
func (r *GrafanaRouter) pluginSummariesFor(ctx context.Context, v view) *cachedDoc {
	if v.namespace != "" {
		entry, visible := r.scopedViewDocs(ctx, v)
		return entry.plugins.get(func() cachedDoc { return buildPluginSummaries(visible) })
	}
	docs := r.manifestDocs.Load()
	plugins := &docs.publicPlugins
	if v.internal {
		plugins = &docs.internalPlugins
	}
	return plugins.get(func() cachedDoc { return buildPluginSummaries(docs.backendsIn(v.internal)) })
}

// backendSummary says what serves a group.
type backendSummary struct {
	Handler string `json:"handler"` // see backendProcessedBy
}

// summarizeBackend describes b, which serves versions of group.
func summarizeBackend(b Backend, group manifest.GroupDefinition, versions []string) backendSummary {
	out := backendSummary{Handler: backendProcessedBy(b)}
	if p := pluginBackendOf(b); p != nil && out.Handler == processedByManaged && p.requiresPlugin(group, versions) {
		out.Handler = processedByPlugin
	}
	return out
}

// pluginBackendProvider is implemented by the backends that are, or wrap, a
// PluginBackend.
type pluginBackendProvider interface {
	pluginBackend() *PluginBackend
}

// pluginBackendOf returns the PluginBackend that serves b's group, or nil when
// none does, as for a group the router forwards.
func pluginBackendOf(b Backend) *PluginBackend {
	if p, ok := b.(pluginBackendProvider); ok {
		return p.pluginBackend()
	}
	return nil
}

// requiresPlugin reports whether some request to versions of group, which b
// serves, calls a plugin that runs outside this process.
func (b *PluginBackend) requiresPlugin(group manifest.GroupDefinition, versions []string) bool {
	if b.inProcess {
		return false
	}
	if b.settings != nil {
		// The settings API always has health and resources, which call it.
		return b.hasBackend
	}
	for _, kind := range group.Kinds {
		served := slices.DeleteFunc(slices.Clone(versions), func(v string) bool { _, ok := kind.Versions[v]; return !ok })
		if len(served) == 0 {
			continue
		}
		if summarizeHooks(kind.Hooks, served).callPlugin() {
			return true
		}
	}
	for _, v := range group.Versions {
		if !slices.Contains(versions, v.Name) {
			continue
		}
		paths, err := v.ResolvedPaths(group.Kinds)
		if err != nil {
			continue // nothing serves conflicting routes
		}
		for _, props := range paths {
			for _, op := range routes.Operations(&props) {
				// Only the settings API serves proxy routes, itself.
				if _, proxied := op.Extensions[routes.ExtensionProxy]; !proxied {
					return true
				}
			}
		}
	}
	return false
}
