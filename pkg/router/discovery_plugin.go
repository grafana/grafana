package router

import (
	"slices"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/app/pluginmanifest"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana-plugin-sdk-go/v3/routes"
	"github.com/grafana/grafana/pkg/plugins/definition"
)

// accessSummary counts the access a plugin declares, for all of its groups
// together, so the plugins that ask for any stand out in the group list. Any
// caller can read the list, so it has only counts. What the plugin is granted is
// decided elsewhere, and can differ.
// A zero count is left out, so a plugin that asks for nothing has an empty
// summary, unlike one whose access is not known, which has none.
type accessSummary struct {
	// Kinds is how many kinds the plugin asks to use as itself.
	Kinds int `json:"kinds,omitempty"`
	// Delegated is how many it asks to use on behalf of a caller. A kind can be in both.
	Delegated int `json:"delegated,omitempty"`
	// Permissions is how many legacy action and scope grants it asks for.
	Permissions int `json:"permissions,omitempty"`
	// Roles is how many roles it declares for users.
	Roles int `json:"roles,omitempty"`
}

// declaredAccess summarizes the access plugin declares. It is nil when the
// definition does not say, or part of it can't be read, since a count that
// leaves some out would look like less access than the plugin asks for.
func declaredAccess(plugin definition.PluginDefinition) *accessSummary {
	if pm := plugin.Plugin; pm != nil {
		return summarizeAccess(pm.Access, pm.Roles)
	}
	out := manifestAccess(append([]*app.ManifestData{plugin.Settings}, plugin.Manifests...)...)
	if iam := plugin.JSONData.IAM; iam != nil && out != nil {
		out.Permissions += len(iam.Permissions)
	}
	return out
}

func manifestAccess(manifests ...*app.ManifestData) *accessSummary {
	var access manifest.PluginAccess
	var roles manifest.PluginRoles
	found := false
	for _, m := range manifests {
		if m == nil {
			continue
		}
		a, r, err := pluginmanifest.AccessFromAppManifest(*m)
		if err != nil {
			return nil
		}
		if roles, err = manifest.MergeRoles(roles, r); err != nil {
			return nil
		}
		access, found = manifest.MergeAccess(access, a), true
	}
	if !found {
		return nil
	}
	return summarizeAccess(access, roles)
}

func summarizeAccess(access manifest.PluginAccess, roles manifest.PluginRoles) *accessSummary {
	return &accessSummary{
		Kinds: len(access.Kinds), Delegated: len(access.Delegated),
		Permissions: len(access.Permissions), Roles: len(roles.Declare),
	}
}

// backendSummary says what serves a group, and the access it declares.
type backendSummary struct {
	Handler string         `json:"handler"`          // see backendProcessedBy
	Access  *accessSummary `json:"access,omitempty"` // nil when not known
}

// summarizeBackend describes b, which serves versions of group.
func summarizeBackend(b Backend, group manifest.GroupDefinition, versions []string) backendSummary {
	out := backendSummary{Handler: backendProcessedBy(b)}
	if p := pluginBackendOf(b); p != nil {
		out.Access = p.access
		if out.Handler == processedByManaged && p.requiresPlugin(group, versions) {
			out.Handler = processedByPlugin
		}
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
		if hooks := summarizeHooks(kind.Hooks, versions); hooks != nil &&
			(hooks.Mutation == hookPlugin || hooks.Validation == hookPlugin || hooks.Conversion == hookPlugin) {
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
