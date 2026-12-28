package router

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana-plugin-sdk-go/v3/routes"
	"github.com/grafana/grafana/pkg/plugins/auth"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/stretchr/testify/require"
	"k8s.io/kube-openapi/pkg/spec3"
	"k8s.io/kube-openapi/pkg/validation/spec"
)

func TestGroupSummaryHandler(t *testing.T) {
	script := &manifest.HookHandler{Engine: "risor", Script: "true"}
	plugin := &manifest.HookHandler{Engine: "plugin"}
	route := map[string]spec3.PathProps{"/describe": {Get: &spec3.Operation{}}}
	proxied := map[string]spec3.PathProps{"/describe": {Get: &spec3.Operation{
		VendorExtensible: spec.VendorExtensible{Extensions: spec.Extensions{routes.ExtensionProxy: map[string]any{"url": "https://example.com"}}},
	}}}
	served := testAPIGroup(manifestTestGroup, "v1")
	summarize := func(b Backend, kind manifest.KindDefinition, paths map[string]spec3.PathProps) string {
		kind.Resource = "widgets"
		if kind.Versions == nil {
			kind.Versions = map[string]manifest.VersionedKindDefinition{"v1": {}}
		}
		return summarizeGroup(b, manifest.GroupDefinition{
			Group:    manifestTestGroup,
			Versions: []manifest.VersionDefinition{{Name: "v0"}, {Name: "v1", Served: true, OpenAPI: manifest.VersionOpenAPI{Paths: paths}}},
			Kinds:    map[string]manifest.KindDefinition{"Widget": kind},
		}, nil).Backend.Handler
	}
	withHook := func(h *manifest.HookHandler) manifest.KindDefinition {
		return manifest.KindDefinition{Hooks: manifest.KindHooks{Validation: []manifest.AdmissionHook{{Default: h}}}}
	}
	withRoutes := func(version string) manifest.KindDefinition {
		return manifest.KindDefinition{Versions: map[string]manifest.VersionedKindDefinition{"v1": {}, version: {Routes: route}}}
	}
	managed := &PluginBackend{group: served}
	for name, tc := range map[string]struct {
		got, want string
	}{
		"storage only":                           {summarize(managed, manifest.KindDefinition{}, nil), "managed"},
		"a script hook":                          {summarize(managed, withHook(script), nil), "managed"},
		"a plugin hook":                          {summarize(managed, withHook(plugin), nil), "plugin"},
		"a custom route":                         {summarize(managed, manifest.KindDefinition{}, route), "plugin"},
		"a proxied route":                        {summarize(managed, manifest.KindDefinition{}, proxied), "managed"},
		"a kind's route":                         {summarize(managed, withRoutes("v1"), nil), "plugin"},
		"a route that isn't served":              {summarize(managed, withRoutes("v0"), nil), "managed"},
		"wrapped":                                {summarize(markRemoteService(managed), withHook(plugin), nil), "plugin"},
		"in this process":                        {summarize(&PluginBackend{group: served, inProcess: true}, withHook(plugin), route), "managed"},
		"settings of a plugin with a backend":    {summarize(&PluginBackend{group: served, settings: &definition.PluginDefinition{}, hasBackend: true}, manifest.KindDefinition{}, nil), "plugin"},
		"settings of a plugin without a backend": {summarize(&PluginBackend{group: served, settings: &definition.PluginDefinition{}}, manifest.KindDefinition{}, nil), "managed"},
		"forwarded":                              {summarize(&aggregateBackend{group: served}, withHook(plugin), route), "proxy"},
		"a plugin, with other versions embedded": {summarize(splitVersions(markRemoteService(managed), &embeddedBackend{group: testAPIGroup(manifestTestGroup, "v1beta1")}), withHook(plugin), nil), "plugin"},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, tc.want, tc.got)
		})
	}
}

func TestDeclaredAccess(t *testing.T) {
	grant := func(resource string) app.KindPermission {
		return app.KindPermission{Group: "folder.grafana.app", Resource: resource, Actions: []app.KindPermissionAction{"get"}}
	}
	legacy := definition.PluginDefinition{Manifests: []*app.ManifestData{
		{Group: "a.ext.grafana.app", ExtraPermissions: &app.Permissions{AccessKinds: []app.KindPermission{grant("folders"), grant("other")}}},
		{Group: "b.ext.grafana.app", Roles: map[string]app.ManifestRole{"reader": {}}, ExtraPermissions: &app.Permissions{
			AccessKinds: []app.KindPermission{grant("folders")}, DelegatedAccessKinds: []app.KindPermission{grant("folders")},
		}},
	}}
	legacy.JSONData.IAM = &auth.IAM{Permissions: []auth.Permission{{Action: "folders:read"}}}
	unreadable := legacy
	unreadable.Manifests = append(unreadable.Manifests[:1:1], &app.ManifestData{Group: "c.ext.grafana.app", RoleBindings: &app.ManifestRoleBindings{Additional: map[string][]string{"team": {"reader"}}}})

	for name, tc := range map[string]struct {
		plugin definition.PluginDefinition
		want   *accessSummary
	}{
		"plugin manifest": {definition.PluginDefinition{Plugin: &manifest.PluginManifest{
			Access: manifest.PluginAccess{Kinds: make([]manifest.KindPermission, 2), Delegated: make([]manifest.KindPermission, 3), Permissions: make([]manifest.Permission, 1)},
			Roles:  manifest.PluginRoles{Declare: map[string]manifest.Role{"reader": {}, "writer": {}}},
		}}, &accessSummary{Kinds: 2, Delegated: 3, Permissions: 1, Roles: 2}},
		"plugin manifest without access": {definition.PluginDefinition{Plugin: &manifest.PluginManifest{}}, &accessSummary{}},
		"app manifests, each grant once": {legacy, &accessSummary{Kinds: 2, Delegated: 1, Permissions: 1, Roles: 1}},
		"part of it can't be read":       {unreadable, nil},
		"nothing declared":               {definition.PluginDefinition{}, nil},
	} {
		t.Run(name, func(t *testing.T) { require.Equal(t, tc.want, declaredAccess(tc.plugin)) })
	}
}

// Reconcile keeps a backend while its key is unchanged, so the key must change
// for the list to show new access.
func TestGroupSummaryShowsChangedAccess(t *testing.T) {
	entry := testDeploymentWithPluginManifest(t, testPluginManifest)
	PrepareRemotePlugin(t.Context(), &entry.Definition)
	plugins := newTestRemotePlugins(t, PluginDependencies{})
	before := remoteBackend(t, plugins, entry, false)

	changed := *entry.Definition.Plugin
	changed.Access = manifest.PluginAccess{Delegated: []manifest.KindPermission{{Group: "secret-group.grafana.app", Resource: "things", Actions: []manifest.KindPermissionAction{"get"}}}}
	entry.Definition.Plugin = &changed
	after := remoteBackend(t, plugins, entry, false)
	require.NotEqual(t, before.Key(), after.Key())

	rec := newDefinitionRouter(t, nil, after)(http.MethodGet, definitionDiscoveryList)
	require.Equal(t, http.StatusOK, rec.Code)
	var list struct{ Items []map[string]json.RawMessage }
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &list))
	require.Len(t, list.Items, 1)
	require.JSONEq(t, `{"handler":"managed","access":{"delegated":1}}`, string(list.Items[0]["backend"]))
	require.NotContains(t, rec.Body.String(), "secret-group", "any caller can read the list, so it has only counts")
}

func TestAccessSummaryLeavesOutZeroCounts(t *testing.T) {
	for want, access := range map[string]*accessSummary{
		`{"handler":"managed","access":{"kinds":2,"roles":1}}`: {Kinds: 2, Roles: 1},
		`{"handler":"managed","access":{}}`:                    {},
		`{"handler":"managed"}`:                                nil,
	} {
		got, err := json.Marshal(backendSummary{Handler: processedByManaged, Access: access})
		require.NoError(t, err)
		require.JSONEq(t, want, string(got))
	}
}

func TestSummarizeRoutes(t *testing.T) {
	get := spec3.PathProps{Get: &spec3.Operation{}}
	getAndPost := spec3.PathProps{Get: &spec3.Operation{}, Post: &spec3.Operation{}}
	paths := func(p map[string]spec3.PathProps) manifest.VersionOpenAPI { return manifest.VersionOpenAPI{Paths: p} }
	object := func(p map[string]spec3.PathProps) manifest.VersionedKindDefinition {
		return manifest.VersionedKindDefinition{Routes: p}
	}
	group := manifest.GroupDefinition{
		Versions: []manifest.VersionDefinition{
			{Name: "v0", OpenAPI: paths(map[string]spec3.PathProps{"/a": getAndPost, "/b": getAndPost})},
			{Name: "v1", OpenAPI: paths(map[string]spec3.PathProps{"/a": getAndPost, "/namespaces/{namespace}/stats": get})},
			{Name: "v2", OpenAPI: paths(map[string]spec3.PathProps{
				"/a": get, "/namespaces/{namespace}/stats": get, "/namespaces/{namespace}/widgets-report": getAndPost,
				"/namespaces/{namespace}/widgets/{name}/declared-on-version": get,
			})},
			{Name: "v3"},
		},
		Kinds: map[string]manifest.KindDefinition{
			"Widget": {Resource: "widgets", Versions: map[string]manifest.VersionedKindDefinition{
				"v1": object(map[string]spec3.PathProps{"/describe": get}), "v2": object(map[string]spec3.PathProps{"/describe": get}),
			}},
			"Region": {Resource: "regions", ClusterScoped: &manifest.ClusterScopedKind{}, Versions: map[string]manifest.VersionedKindDefinition{
				"v2": object(map[string]spec3.PathProps{"/describe": get}),
			}},
		},
	}
	require.Equal(t, &routeSummary{Cluster: 2, Namespaced: 3, Kind: 3}, summarizeRoutes(group, []string{"v1", "v2"}),
		"each is the highest of the served versions")
	require.Equal(t, &routeSummary{Cluster: 4}, summarizeRoutes(group, []string{"v0"}))
	require.Nil(t, summarizeRoutes(group, []string{"v3"}))
	require.Nil(t, summarizeRoutes(manifest.GroupDefinition{}, []string{""}), "not known")

	got, err := json.Marshal(groupSummary{Routes: &routeSummary{Kind: 2}})
	require.NoError(t, err)
	require.Contains(t, string(got), `"routes":{"kind":2}`)
}
