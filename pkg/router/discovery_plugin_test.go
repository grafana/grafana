package router

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-plugin-sdk-go/v3/apis/apps/v1alpha1"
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
	hookIn := func(version string, has ...string) manifest.KindDefinition {
		kind := manifest.KindDefinition{
			Hooks: manifest.KindHooks{Validation: []manifest.AdmissionHook{{
				Default: script, Versions: map[string]manifest.HookHandler{version: *plugin},
			}}},
			Versions: map[string]manifest.VersionedKindDefinition{},
		}
		for _, v := range has {
			kind.Versions[v] = manifest.VersionedKindDefinition{}
		}
		return kind
	}
	unserved := withHook(plugin)
	unserved.Versions = map[string]manifest.VersionedKindDefinition{"v0": {}}
	managed := &PluginBackend{group: served}
	for name, tc := range map[string]struct {
		got, want string
	}{
		"storage only":                              {summarize(managed, manifest.KindDefinition{}, nil), "managed"},
		"a script hook":                             {summarize(managed, withHook(script), nil), "managed"},
		"a plugin hook":                             {summarize(managed, withHook(plugin), nil), "plugin"},
		"a plugin hook on an unserved kind":         {summarize(managed, unserved, nil), "managed"},
		"a plugin hook in an unserved version":      {summarize(managed, hookIn("v0", "v0", "v1"), nil), "managed"},
		"a plugin hook in a version the kind lacks": {summarize(managed, hookIn("v1", "v0"), nil), "managed"},
		"a custom route":                            {summarize(managed, manifest.KindDefinition{}, route), "plugin"},
		"a proxied route":                           {summarize(managed, manifest.KindDefinition{}, proxied), "managed"},
		"a kind's route":                            {summarize(managed, withRoutes("v1"), nil), "plugin"},
		"a route that isn't served":                 {summarize(managed, withRoutes("v0"), nil), "managed"},
		"wrapped":                                   {summarize(markRemoteService(managed), withHook(plugin), nil), "plugin"},
		"in this process":                           {summarize(&PluginBackend{group: served, inProcess: true}, withHook(plugin), route), "managed"},
		"settings of a plugin with a backend":       {summarize(&PluginBackend{group: served, settings: &definition.PluginDefinition{}, hasBackend: true}, manifest.KindDefinition{}, nil), "plugin"},
		"settings of a plugin without a backend":    {summarize(&PluginBackend{group: served, settings: &definition.PluginDefinition{}}, manifest.KindDefinition{}, nil), "managed"},
		"forwarded":                                 {summarize(&aggregateBackend{group: served}, withHook(plugin), route), "proxy"},
		"a plugin, with other versions embedded":    {summarize(splitVersions(markRemoteService(managed), &embeddedBackend{group: testAPIGroup(manifestTestGroup, "v1beta1")}), withHook(plugin), nil), "plugin"},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, tc.want, tc.got)
		})
	}
}

func TestDeclarationAccess(t *testing.T) {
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

	const folders = `{"group":"folder.grafana.app","resource":"folders","actions":["get"]}`
	for name, tc := range map[string]struct {
		plugin definition.PluginDefinition
		want   string
	}{
		"plugin manifest": {definition.PluginDefinition{Plugin: &manifest.PluginManifest{
			Access: manifest.PluginAccess{
				Kinds:       []manifest.KindPermission{{Group: "folder.grafana.app", Resource: "folders", Actions: []manifest.KindPermissionAction{"get"}}},
				Permissions: []manifest.Permission{{Action: "folders:read", Scope: "folders:*"}},
			},
			Roles: manifest.PluginRoles{
				Declare:  map[string]manifest.Role{"reader": {Title: "Reader", Description: "Reads"}},
				Bindings: &manifest.RoleBindings{Viewer: []string{}, Admin: []string{"reader"}},
			},
		}}, `{"access":{"kinds":[` + folders + `],"permissions":[{"action":"folders:read","scope":"folders:*"}]},
			"roles":{"declare":{"reader":{"title":"Reader","description":"Reads"}},"bindings":{"viewer":[],"admin":["reader"]}}}`},
		"plugin manifest without access": {definition.PluginDefinition{Plugin: &manifest.PluginManifest{}}, `{"access":{}}`},
		"app manifests, each grant once": {legacy, `{"access":{"kinds":[` + folders + `,{"group":"folder.grafana.app","resource":"other","actions":["get"]}],
			"delegated":[` + folders + `],"permissions":[{"action":"folders:read","scope":""}]},
			"roles":{"declare":{"reader":{"title":"","description":""}}}}`},
		"part of it can't be read": {unreadable, `{}`},
		"nothing declared":         {definition.PluginDefinition{}, `{}`},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := json.Marshal(declarationOf(tc.plugin))
			require.NoError(t, err)
			require.JSONEq(t, tc.want, string(got))
		})
	}
}

// Reconcile keeps a backend while its key is unchanged, so the key must change
// for the list to show what changed.
func TestPluginSummaryShowsWhatChanged(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*manifest.PluginManifest)
		want   string
	}{
		"access": {func(p *manifest.PluginManifest) {
			p.Access.Delegated = []manifest.KindPermission{{Group: "folder.grafana.app", Resource: "folders", Actions: []manifest.KindPermissionAction{"get"}}}
		}, `"access":{"delegated":[{"group":"folder.grafana.app","resource":"folders","actions":["get"]}]}`},
		"roles": {func(p *manifest.PluginManifest) {
			p.Roles = manifest.PluginRoles{Declare: map[string]manifest.Role{"new-role": {Title: "New", Description: "New"}}}
		}, `"new-role"`},
		"title":   {func(p *manifest.PluginManifest) { p.Title = "New title" }, `"title":"New title"`},
		"version": {func(p *manifest.PluginManifest) { p.Version = "9.8.7" }, `"version":"9.8.7"`},
		"runnables": {func(p *manifest.PluginManifest) {
			p.Runnables = []manifest.Runnable{{Target: "sync", Description: "Syncs widgets"}, {Target: "cleanup"}}
		}, `"runnables":[{"target":"sync","description":"Syncs widgets"},{"target":"cleanup"}]`},
	} {
		t.Run(name, func(t *testing.T) {
			entry := testDeploymentWithPluginManifest(t, testPluginManifest)
			PrepareRemotePlugin(t.Context(), &entry.Definition)
			plugins := newTestRemotePlugins(t, PluginDependencies{})
			before := remoteBackend(t, plugins, entry, false)

			changed := *entry.Definition.Plugin
			tc.change(&changed)
			entry.Definition.Plugin = &changed
			after := remoteBackend(t, plugins, entry, false)
			require.NotEqual(t, before.Key(), after.Key())

			require.NotContains(t, newDefinitionRouter(t, nil, before)(http.MethodGet, pluginDiscoveryList).Body.String(), tc.want)
			serve := newDefinitionRouter(t, nil, after)
			rec := serve(http.MethodGet, pluginDiscoveryList)
			require.Equal(t, http.StatusOK, rec.Code)
			require.Contains(t, rec.Body.String(), tc.want)
			require.NotContains(t, serve(http.MethodGet, definitionDiscoveryList).Body.String(), `"access"`)
		})
	}
}

func TestDeclarationOf(t *testing.T) {
	var plugin definition.PluginDefinition
	plugin.JSONData.Name, plugin.JSONData.Info.Version = "From plugin.json", "1.0.0"
	require.Equal(t, pluginDeclaration{Title: "From plugin.json", Version: "1.0.0"}, declarationOf(plugin))

	plugin.Plugin = &manifest.PluginManifest{Title: "From the manifest", Runnables: []manifest.Runnable{{Target: "sync"}}}
	require.Equal(t, pluginDeclaration{
		Title: "From the manifest", Version: "1.0.0", Access: &v1alpha1.PluginManifestAccess{},
		Runnables: []v1alpha1.PluginManifestRunnable{{Target: "sync"}},
	}, declarationOf(plugin), "the manifest wins where it says something")

	require.Equal(t, pluginDeclaration{Title: "playlist", Access: &v1alpha1.PluginManifestAccess{}},
		appDeclaration(&app.ManifestData{AppName: "playlist", Group: "playlist.grafana.app"}))
}

func TestMergeDeclarations(t *testing.T) {
	declare := func(pm manifest.PluginManifest) pluginDeclaration {
		return declarationOf(definition.PluginDefinition{Plugin: &pm})
	}
	grant := func(resource string) manifest.KindPermission {
		return manifest.KindPermission{Group: "folder.grafana.app", Resource: resource}
	}
	reads, writes := manifest.RoleKind{Group: "g", Kind: "Widget", Verbs: []string{"get"}}, manifest.RoleKind{Group: "g", Kind: "Widget", Verbs: []string{"update"}}
	first := declare(manifest.PluginManifest{
		Title: "Widgets", Runnables: []manifest.Runnable{{Target: "sync", Description: "Syncs"}},
		Access: manifest.PluginAccess{Kinds: []manifest.KindPermission{grant("a")}},
		Roles:  manifest.PluginRoles{Declare: map[string]manifest.Role{"editor": {Title: "Editor", Description: "Old", Kinds: []manifest.RoleKind{reads}}}},
	})
	second := declare(manifest.PluginManifest{
		Title: "Widgets 2", Version: "2.0.0",
		Runnables: []manifest.Runnable{{Target: "cleanup"}, {Target: "sync", Description: "Syncs more"}},
		Access:    manifest.PluginAccess{Kinds: []manifest.KindPermission{grant("a"), grant("b")}},
		Roles: manifest.PluginRoles{Declare: map[string]manifest.Role{
			"editor": {Title: "Editor", Description: "Reworded", Kinds: []manifest.RoleKind{reads, writes}}, "admin": {Title: "Admin"},
		}},
	})
	want := declare(manifest.PluginManifest{
		Title: "Widgets", Version: "2.0.0",
		Runnables: []manifest.Runnable{{Target: "sync", Description: "Syncs"}, {Target: "cleanup"}},
		Access:    manifest.PluginAccess{Kinds: []manifest.KindPermission{grant("a"), grant("b")}},
		Roles: manifest.PluginRoles{Declare: map[string]manifest.Role{
			"editor": {Title: "Editor", Description: "Old", Kinds: []manifest.RoleKind{reads, writes}}, "admin": {Title: "Admin"},
		}},
	})
	toJSON := func(d pluginDeclaration) string {
		out, err := json.Marshal(d)
		require.NoError(t, err)
		return string(out)
	}
	before := toJSON(first)
	require.JSONEq(t, toJSON(want), toJSON(first.merge(second)))
	require.Equal(t, before, toJSON(first), "the backends' own declarations are not changed")

	unknown := pluginDeclaration{Title: "Widgets"}
	require.JSONEq(t, before, toJSON(unknown.merge(first)))
	require.JSONEq(t, before, toJSON(first.merge(unknown)))
}

// The plugin's own files don't decide whether there is a server to call.
func TestPluginSummaryServerFollowsTheDeployment(t *testing.T) {
	plugins := newTestRemotePlugins(t, PluginDependencies{})
	for _, tc := range []struct {
		name, host      string
		group, settings bool
	}{
		{name: "no host"},
		{name: "gRPC host", host: "example-app.plugins.svc:10000", group: true, settings: true},
		// A BaaS HTTP host serves v3 only, and settings use v2.
		{name: "HTTP host", host: "https://example-app.baas.example", group: true},
	} {
		for _, declared := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, declared %t", tc.name, declared), func(t *testing.T) {
				entry := testDeployment(tc.host)
				entry.Definition.JSONData.Backend = declared
				PrepareRemotePlugin(t.Context(), &entry.Definition)
				require.Equal(t, declared, entry.Definition.Plugin.Server)
				group := remoteBackend(t, plugins, entry, false)
				settings, err := plugins.SettingsBackend(t.Context(), entry)
				require.NoError(t, err)

				hasServer := func(backends ...Backend) bool {
					var list struct {
						Items []struct{ Server bool }
					}
					require.NoError(t, json.Unmarshal(buildPluginSummaries(backends).body, &list))
					require.Len(t, list.Items, 1)
					return list.Items[0].Server
				}
				require.Equal(t, tc.group, hasServer(group))
				require.Equal(t, tc.settings, hasServer(settings))
				require.Equal(t, tc.group || tc.settings, hasServer(group, settings))
				require.Equal(t, tc.settings, pluginBackendOf(settings).requiresPlugin(manifest.GroupDefinition{}, nil))
			})
		}
	}
}

func TestServePluginSummaries(t *testing.T) {
	backend := func(id, group string, access *v1alpha1.PluginManifestAccess) Backend {
		return &PluginBackend{pluginID: id, group: testAPIGroup(group, "v1"), key: group, declared: pluginDeclaration{Access: access}}
	}
	grants := func(resources ...string) *v1alpha1.PluginManifestAccess {
		var out v1alpha1.PluginManifestAccess
		for _, resource := range resources {
			out.Kinds = append(out.Kinds, v1alpha1.PluginManifestKindPermission{Group: "g", Resource: resource})
		}
		return &out
	}
	keep := func(h http.Handler) http.Handler { return h }
	serve := newDefinitionRouter(t, nil,
		WrapBackend(backend("widgets-app", "widgets.ext.grafana.app", grants("a")), keep),
		backend("widgets-app", "gadgets.ext.grafana.app", grants("a", "b")),
		backend("widgets-app", "gears.ext.grafana.app", nil),
		backend("quiet-app", "quiet.ext.grafana.app", grants()),
		backend("unknown-app", "unknown.ext.grafana.app", nil),
		&aggregateBackend{group: testAPIGroup("forwarded.grafana.app", "v1"), key: "f"},
	)
	rec := serve(http.MethodGet, pluginDiscoveryList)
	require.Equal(t, http.StatusOK, rec.Code)
	require.JSONEq(t, `{"apiVersion":"discovery/v1alpha2","kind":"PluginSummaryList","items":[
		{"id":"quiet-app","groups":["quiet.ext.grafana.app"],"access":{}},
		{"id":"unknown-app","groups":["unknown.ext.grafana.app"]},
		{"id":"widgets-app","groups":["gadgets.ext.grafana.app","gears.ext.grafana.app","widgets.ext.grafana.app"],"access":{"kinds":[{"group":"g","resource":"a"},{"group":"g","resource":"b"}]}}
	]}`, rec.Body.String())
	require.NotEmpty(t, rec.Header().Get("ETag"))

	require.Equal(t, rec.Body.String(), serve(http.MethodGet, pluginDiscoveryList+"/").Body.String())
	require.Equal(t, http.StatusNotFound, serve(http.MethodGet, pluginDiscoveryList+"/widgets-app").Code)
	rec = serve(http.MethodPost, pluginDiscoveryList)
	require.Equal(t, http.StatusMethodNotAllowed, rec.Code)
	require.Contains(t, rec.Body.String(), "plugins.discovery")

	require.JSONEq(t, `{"apiVersion":"discovery/v1alpha2","kind":"PluginSummaryList","items":[]}`,
		newDefinitionRouter(t, nil)(http.MethodGet, pluginDiscoveryList).Body.String())
}

// A plugin can have both hidden and visible groups, and one with only hidden
// groups must not be listed.
func TestVisibilityFiltersThePluginSummaries(t *testing.T) {
	f := newVisibilityFixture(t, false)
	backends := make([]Backend, 0, 3)
	for group, id := range map[string]string{publicGroup: "shared-app", internalGroup: "shared-app", installedGroup: "installed-app"} {
		backends = append(backends, &PluginBackend{pluginID: id, group: testAPIGroup(group, "v1"), key: group})
	}
	f.router = NewGrafanaRouter(stubLoader{}, nil)
	require.NoError(t, f.router.SetGroupVisibility([]string{internalGroup}, f.namespaces))
	for _, b := range backends {
		f.router.served[b.Group().Name] = &handlerEntry{backend: b, handler: http.NotFoundHandler(), lastKey: b.Key(), breaker: newGroupBreaker(b.Group().Name)}
	}
	f.router.publish(t.Context())

	for _, tc := range visibilityCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := f.serve(newRequestAs(http.MethodGet, pluginDiscoveryList, tc.requester))
			require.Equal(t, http.StatusOK, rec.Code)
			require.Equal(t, "private", rec.Header().Get("Cache-Control"))
			var list pluginSummaryList
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &list))
			groups := []string{}
			for _, plugin := range list.Items {
				require.NotEmpty(t, plugin.Groups)
				groups = append(groups, plugin.Groups...)
			}
			require.ElementsMatch(t, tc.want, groups)
		})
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
