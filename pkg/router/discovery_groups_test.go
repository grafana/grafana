package router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-plugin-sdk-go/v3/apis/apps/v1alpha1"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/kube-openapi/pkg/spec3"
	"k8s.io/kube-openapi/pkg/validation/spec"
)

// definitionBackend serves exactly the v3 group it is given.
type definitionBackend struct {
	fakeBackend
	definition manifest.GroupDefinition
}

func (b *definitionBackend) GroupDefinition() (manifest.GroupDefinition, bool) {
	return b.definition, true
}

func newDefinitionRouter(t *testing.T, builtin []*app.ManifestData, backends ...Backend) func(method, path string) *httptest.ResponseRecorder {
	t.Helper()
	r := NewGrafanaRouter(stubLoader{}, nil)
	r.builtinGroups = builtinGroups(t.Context(), builtin)
	for _, b := range backends {
		r.served[b.Group().Name] = &handlerEntry{backend: b, handler: http.NotFoundHandler(), lastKey: b.Key(), breaker: newGroupBreaker(b.Group().Name)}
	}
	r.publish(t.Context())
	return func(method, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		r.HandleFunc(rec, newAuthenticatedRequest(method, path, nil))
		return rec
	}
}

func TestServeGroupDefinition(t *testing.T) {
	def := manifest.GroupDefinition{
		Group:            manifestTestGroup,
		PreferredVersion: "v1",
		Versions:         []manifest.VersionDefinition{{Name: "v1", Served: true}},
		Kinds: map[string]manifest.KindDefinition{
			"Widget": {
				Resource: "widgets",
				Versions: map[string]manifest.VersionedKindDefinition{"v1": {}},
				Hooks: manifest.KindHooks{
					Mutation:    &manifest.AdmissionHook{Default: &manifest.HookHandler{Engine: "cel", Script: "hook-script"}},
					Validation:  []manifest.AdmissionHook{{Default: &manifest.HookHandler{Engine: "cel", Script: "hook-script"}}},
					Conversions: []manifest.ObjectConversion{{Engine: "cel", Script: "hook-script"}},
				},
			},
			"Gear": {Resource: "gears", Versions: map[string]manifest.VersionedKindDefinition{"v1": {}}},
		},
	}
	serve := newDefinitionRouter(t, nil, &definitionBackend{
		fakeBackend: fakeBackend{key: "k", group: testAPIGroup(manifestTestGroup, "v1")}, definition: def,
	})
	groupPath := "/apis/discovery/v1alpha2/groups/" + manifestTestGroup

	rec := serve(http.MethodGet, groupPath)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var group v1alpha1.PluginManifestGroupDefinition
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &group))
	require.Equal(t, manifestTestGroup, group.Group)
	require.Equal(t, "v1", *group.PreferredVersion)
	require.Len(t, group.Versions, 1)
	require.Len(t, group.Kinds, 2)
	require.NotContains(t, rec.Body.String(), `"hooks"`, "hooks are not published")
	require.NotContains(t, rec.Body.String(), `"plural"`, "the deprecated plural is not published")
	require.NotContains(t, rec.Body.String(), "hook-script")
	require.NotNil(t, def.Kinds["Widget"].Hooks.Mutation, "publishing does not change the served group")

	var raw struct{ Kinds map[string]json.RawMessage }
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &raw))
	for _, kind := range []string{"Widget", "Gear"} {
		rec := serve(http.MethodGet, groupPath+"/"+kind)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.JSONEq(t, string(raw.Kinds[kind]), rec.Body.String(), "the kind document is the group's entry for it")
	}

	for _, path := range []string{groupPath, groupPath + "/", groupPath + "/Widget", groupPath + "/Widget/"} {
		t.Run("caching "+path, func(t *testing.T) {
			rec := serve(http.MethodGet, path)
			require.Equal(t, http.StatusOK, rec.Code)
			require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
			require.NotEmpty(t, rec.Header().Get("ETag"))
			require.Equal(t, rec.Header().Get("ETag"), serve(http.MethodHead, path).Header().Get("ETag"))
			rec = serve(http.MethodPost, path)
			require.Equal(t, http.StatusMethodNotAllowed, rec.Code)
			require.Equal(t, "GET, HEAD", rec.Header().Get("Allow"))
		})
	}

	for _, tc := range []struct{ path, name string }{
		{"/apis/discovery/v1alpha2/groups/missing.example.com", "missing.example.com"},
		{"/apis/discovery/v1alpha2/groups/missing.example.com/Widget", "missing.example.com/Widget"},
		{groupPath + "/Missing", manifestTestGroup + "/Missing"},
		{groupPath + "/widget", manifestTestGroup + "/widget"},
		{groupPath + "/Widget/v1", ""},
	} {
		t.Run("not found "+tc.path, func(t *testing.T) {
			rec := serve(http.MethodGet, tc.path)
			require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
			var status metav1.Status
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &status))
			require.Equal(t, metav1.StatusReasonNotFound, status.Reason)
			if tc.name != "" {
				require.Equal(t, tc.name, status.Details.Name)
				require.Equal(t, "groups", status.Details.Kind)
			}
		})
	}
}

func TestGroupDefinitionNotModified(t *testing.T) {
	r := NewGrafanaRouter(stubLoader{}, nil)
	for _, b := range testManifestBackends() {
		r.served[b.Group().Name] = &handlerEntry{backend: b, handler: http.NotFoundHandler(), lastKey: b.Key(), breaker: newGroupBreaker(b.Group().Name)}
	}
	r.publish(t.Context())
	path := definitionDiscoveryGroups + manifestTestGroup + "/Widget"
	rec := httptest.NewRecorder()
	r.HandleFunc(rec, newAuthenticatedRequest(http.MethodGet, path, nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	req := newAuthenticatedRequest(http.MethodGet, path, nil)
	req.Header.Set("If-None-Match", rec.Header().Get("ETag"))
	rec = httptest.NewRecorder()
	r.HandleFunc(rec, req)
	require.Equal(t, http.StatusNotModified, rec.Code)
	require.Empty(t, rec.Body.String())
}

// A backend that does not say what it serves has the compiled-in manifest's
// group, limited to the versions it serves, as its app manifest is.
func TestGroupDefinitionFallsBackToTheCompiledInManifest(t *testing.T) {
	builtin := &app.ManifestData{AppName: "gadgets", Group: "gadgets.example.com", PreferredVersion: "v1", Versions: []app.ManifestVersion{
		{Name: "v1", Served: true, Kinds: []app.ManifestVersionKind{{Kind: "Old", Plural: "olds", Scope: "Namespaced"}}},
		{Name: "v2", Served: true, Kinds: []app.ManifestVersionKind{{Kind: "Gadget", Plural: "gadgets", Scope: "Namespaced"}}},
	}}
	gadgets := &fakeBackend{key: "g", group: testAPIGroup("gadgets.example.com", "v2")}
	unknown := &fakeBackend{key: "u", group: testAPIGroup("unknown.example.com", "v1")}
	serve := newDefinitionRouter(t, []*app.ManifestData{builtin}, gadgets, unknown)

	rec := serve(http.MethodGet, definitionDiscoveryGroups+"gadgets.example.com")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var group v1alpha1.PluginManifestGroupDefinition
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &group))
	require.Len(t, group.Versions, 1)
	require.Equal(t, "v2", group.Versions[0].Name)
	require.Equal(t, http.StatusOK, serve(http.MethodGet, definitionDiscoveryGroups+"gadgets.example.com/Gadget").Code)
	require.Equal(t, http.StatusNotFound, serve(http.MethodGet, definitionDiscoveryGroups+"gadgets.example.com/Old").Code)

	// The router knows only the versions of a group with neither.
	rec = serve(http.MethodGet, definitionDiscoveryGroups+"unknown.example.com")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.JSONEq(t, `{"group":"unknown.example.com","preferredVersion":"v1","versions":[{"name":"v1","served":true}]}`, rec.Body.String())
	require.Equal(t, http.StatusNotFound, serve(http.MethodGet, definitionDiscoveryGroups+"unknown.example.com/Gadget").Code)
	require.Equal(t, http.StatusNotFound, serve(http.MethodGet, manifestDiscoveryGroups+"unknown.example.com").Code, "a stub is not a manifest")
}

// A definition that can't be rendered is no reason to say the group is missing.
func TestGroupDefinitionThatDoesNotConvertIsAStub(t *testing.T) {
	def := manifest.GroupDefinition{
		Group: manifestTestGroup,
		Versions: []manifest.VersionDefinition{{Name: "v1", Served: true, OpenAPI: manifest.VersionOpenAPI{Paths: map[string]spec3.PathProps{
			"/broken": {Get: &spec3.Operation{VendorExtensible: spec.VendorExtensible{Extensions: spec.Extensions{"x-broken": func() {}}}}},
		}}}},
		Kinds: map[string]manifest.KindDefinition{"Widget": {Resource: "widgets", Versions: map[string]manifest.VersionedKindDefinition{"v1": {}}}},
	}
	_, err := renderDefinitionDocs(def)
	require.Error(t, err)
	docs := newDefinitionDocs(t.Context(), testAPIGroup(manifestTestGroup, "v1"), def)
	require.NotNil(t, docs)
	require.JSONEq(t, `{"group":"`+manifestTestGroup+`","preferredVersion":"v1","versions":[{"name":"v1","served":true}]}`, string(docs.group.body))
}

func TestVisibilityFiltersTheGroupDefinitions(t *testing.T) {
	f := newVisibilityFixture(t, false)
	for _, tc := range visibilityCases {
		t.Run(tc.name, func(t *testing.T) {
			for _, group := range []string{publicGroup, internalGroup, installedGroup} {
				rec := f.serve(newRequestAs(http.MethodGet, definitionDiscoveryGroups+group, tc.requester))
				require.Equal(t, "private", rec.Header().Get("Cache-Control"))
				if slices.Contains(tc.want, group) {
					require.Equal(t, http.StatusOK, rec.Code, group)
				} else {
					require.Equal(t, http.StatusNotFound, rec.Code, group)
				}
			}
		})
	}

	// Nothing in the answer tells a hidden group from one that does not exist.
	for _, suffix := range []string{"", "/Widget"} {
		hidden := f.serve(newRequestAs(http.MethodGet, definitionDiscoveryGroups+internalGroup+suffix, userIn1))
		missing := f.serve(newRequestAs(http.MethodGet, definitionDiscoveryGroups+"nobody.ext.grafana.app"+suffix, policyWildcard))
		require.Equal(t, http.StatusNotFound, hidden.Code)
		require.Equal(t, missing.Code, hidden.Code)
		require.Equal(t, missing.Header(), hidden.Header())
		var a, b metav1.Status
		require.NoError(t, json.Unmarshal(hidden.Body.Bytes(), &a))
		require.NoError(t, json.Unmarshal(missing.Body.Bytes(), &b))
		require.Equal(t, internalGroup+suffix, a.Details.Name)
		a.Details.Name, a.Message = b.Details.Name, b.Message
		require.Equal(t, b, a)
	}
}

func TestCustomAPIGroupDefinitionOnlyInItsNamespace(t *testing.T) {
	f := newNSFixture(t, CustomAPILimits{})
	path := definitionDiscoveryGroups + nsGroup
	rec := f.serve(newRequestAs(http.MethodGet, path, userIn1))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "private", rec.Header().Get("Cache-Control"))
	require.Contains(t, rec.Body.String(), `"group":"`+nsGroup+`"`)

	require.Equal(t, http.StatusNotFound, f.serve(newRequestAs(http.MethodGet, path, userIn2)).Code)
	require.Equal(t, http.StatusNotFound, f.serve(newRequestAs(http.MethodGet, path, policyWildcard)).Code)
	require.Equal(t, http.StatusNotFound, f.serve(newRequestAs(http.MethodGet, path, userWithoutNS)).Code)
	require.Zero(t, f.backend.loads.Load(), "describing a group must not load it")
}

func TestDiscoveryOpenAPIDescribesTheDefinitions(t *testing.T) {
	var doc spec3.OpenAPI
	require.NoError(t, json.Unmarshal(discoveryOpenAPIDoc.body, &doc))
	for path, name := range map[string]string{
		definitionDiscoveryList:                      "GroupSummaryList",
		pluginDiscoveryList:                          "PluginSummaryList",
		definitionDiscoveryGroups + "{group}":        "GroupDefinition",
		definitionDiscoveryGroups + "{group}/{kind}": "KindDefinition",
	} {
		require.Contains(t, doc.Paths.Paths, path)
		ref := doc.Paths.Paths[path].Get.Responses.StatusCodeResponses[http.StatusOK].Content["application/json"].Schema.Ref
		require.Equal(t, "#/components/schemas/"+name, ref.String())
		require.Contains(t, doc.Components.Schemas, name)
	}
}

func summarize(t *testing.T, rec *httptest.ResponseRecorder) []groupSummary {
	t.Helper()
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var list groupSummaryList
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &list))
	require.Equal(t, "discovery/v1alpha2", list.APIVersion)
	require.Equal(t, "GroupSummaryList", list.Kind)
	return list.Items
}

func summarizedGroups(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()
	items := summarize(t, rec)
	groups := make([]string, 0, len(items))
	for _, item := range items {
		groups = append(groups, item.Group)
	}
	return groups
}

func TestServeGroupSummaries(t *testing.T) {
	versions := func(names ...string) map[string]manifest.VersionedKindDefinition {
		out := map[string]manifest.VersionedKindDefinition{}
		for _, name := range names {
			out[name] = manifest.VersionedKindDefinition{}
		}
		return out
	}
	widgets := &definitionBackend{
		fakeBackend: fakeBackend{key: "w", group: testAPIGroup(manifestTestGroup, "v2", "v1", "v1beta1")},
		definition: manifest.GroupDefinition{
			Group: manifestTestGroup,
			Versions: []manifest.VersionDefinition{
				{Name: "v0"}, {Name: "v1beta1", Rewrite: "v1"}, {Name: "v1", Served: true}, {Name: "v2", Served: true},
			},
			Kinds: map[string]manifest.KindDefinition{
				"Widget": {Resource: "widgets", Versions: versions("v0", "v1", "v2"), Capabilities: manifest.KindCapabilities{
					Search: &manifest.Search{Trash: new(false), Global: new(true)},
					UI:     &manifest.UI{Icon: "cube", Route: "/a/widgets/{name}"},
				}},
				"Gear":    {Resource: "gears", ClusterScoped: &manifest.ClusterScopedKind{}, Versions: versions("v2")},
				"Retired": {Resource: "retired", Versions: versions("v0")},
			},
		},
	}
	builtin := &app.ManifestData{AppName: "gadgets", Group: "gadgets.example.com", Versions: []app.ManifestVersion{
		{Name: "v1", Served: true}, {Name: "v2", Served: true},
	}}
	serve := newDefinitionRouter(t, []*app.ManifestData{builtin}, widgets,
		&fakeBackend{key: "g", group: testAPIGroup("gadgets.example.com", "v2")},
		&fakeBackend{key: "u", group: testAPIGroup("unknown.example.com", "v1")})

	rec := serve(http.MethodGet, definitionDiscoveryList)
	require.Equal(t, []groupSummary{
		{Group: "gadgets.example.com", Backend: backendSummary{Handler: "proxy"}, PreferredVersion: "v2", Versions: []string{"v2"}, Kinds: []kindSummary{}},
		{Group: "unknown.example.com", Backend: backendSummary{Handler: "proxy"}, PreferredVersion: "v1", Versions: []string{"v1"}},
		{Group: manifestTestGroup, Backend: backendSummary{Handler: "proxy"}, PreferredVersion: "v2", Versions: []string{"v2", "v1", "v1beta1"}, Kinds: []kindSummary{
			{Kind: "Gear", Resource: "gears", ClusterScoped: true, Versions: []string{"v2"}},
			{Kind: "Widget", Resource: "widgets", Versions: []string{"v2", "v1", "v1beta1"}, Capabilities: &v1alpha1.PluginManifestKindCapabilities{
				Search: &v1alpha1.PluginManifestSearch{Trash: new(false), Global: new(true)},
				Ui:     &v1alpha1.PluginManifestUI{Icon: new("cube"), Route: new("/a/widgets/{name}")},
			}},
		}},
	}, summarize(t, rec), "only a group whose kinds are unknown has none")
	require.Contains(t, rec.Body.String(), `"versions":["v2"],"kinds":[]`, "known to have no kinds")
	require.NotContains(t, rec.Body.String(), `null`)

	var list struct {
		Items []struct{ Kinds []map[string]json.RawMessage }
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &list))
	var definition map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(serve(http.MethodGet, definitionDiscoveryGroups+manifestTestGroup+"/Widget").Body.Bytes(), &definition))
	require.NotContains(t, list.Items[2].Kinds[0], "capabilities", "a kind that declares none has none")
	require.JSONEq(t, "true", string(list.Items[2].Kinds[0]["clusterScoped"]))
	require.NotContains(t, list.Items[2].Kinds[1], "clusterScoped", "absent for a namespaced kind")
	require.JSONEq(t, string(definition["capabilities"]), string(list.Items[2].Kinds[1]["capabilities"]), "the same as in the definition")
	for _, item := range summarize(t, rec) {
		require.Equal(t, http.StatusOK, serve(http.MethodGet, definitionDiscoveryGroups+item.Group).Code, "each listed group has a definition")
	}

	require.Equal(t, rec.Body.String(), serve(http.MethodGet, definitionDiscoveryGroups).Body.String(), "a trailing slash is the same list")
	require.NotEmpty(t, rec.Header().Get("ETag"))
	require.Equal(t, rec.Header().Get("ETag"), serve(http.MethodHead, definitionDiscoveryList).Header().Get("ETag"))
	rec = serve(http.MethodPost, definitionDiscoveryList)
	require.Equal(t, http.StatusMethodNotAllowed, rec.Code)
	require.Contains(t, rec.Body.String(), "groups.discovery")
	require.Empty(t, summarize(t, newDefinitionRouter(t, nil)(http.MethodGet, definitionDiscoveryList)))
}

func TestVisibilityFiltersTheGroupSummaries(t *testing.T) {
	f := newVisibilityFixture(t, false)
	for _, tc := range visibilityCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := f.serve(newRequestAs(http.MethodGet, definitionDiscoveryList, tc.requester))
			require.Equal(t, "private", rec.Header().Get("Cache-Control"))
			got := summarizedGroups(t, rec)
			for _, group := range []string{publicGroup, internalGroup, installedGroup} {
				require.Equal(t, slices.Contains(tc.want, group), slices.Contains(got, group), "%s in %v", group, got)
			}
		})
	}
}

func TestCustomAPIGroupSummaryOnlyInItsNamespace(t *testing.T) {
	f := newNSFixture(t, CustomAPILimits{})
	rec := f.serve(newRequestAs(http.MethodGet, definitionDiscoveryList, userIn1))
	require.Equal(t, "private", rec.Header().Get("Cache-Control"))
	require.Contains(t, summarizedGroups(t, rec), nsGroup)
	require.NotContains(t, summarizedGroups(t, f.serve(newRequestAs(http.MethodGet, definitionDiscoveryList, userIn2))), nsGroup)
	require.NotContains(t, summarizedGroups(t, f.serve(newRequestAs(http.MethodGet, definitionDiscoveryList, policyWildcard))), nsGroup)
	require.NotContains(t, summarizedGroups(t, f.serve(newRequestAs(http.MethodGet, definitionDiscoveryList, userWithoutNS))), nsGroup)
	require.Zero(t, f.backend.loads.Load(), "listing groups must not load one")
}

func TestSummarizeHooks(t *testing.T) {
	script := &manifest.HookHandler{Engine: "risor", Script: "hook-script", Description: "hook-description"}
	plugin := &manifest.HookHandler{Engine: "plugin"}
	for name, tc := range map[string]struct {
		hooks manifest.KindHooks
		want  string
	}{
		"none": {manifest.KindHooks{}, `null`},
		"scripts": {manifest.KindHooks{
			Mutation:    &manifest.AdmissionHook{Default: script},
			Validation:  []manifest.AdmissionHook{{Default: script}, {Default: script}},
			Conversions: []manifest.ObjectConversion{{Engine: "risor", Source: "v1", Target: "v2", Script: "hook-script"}, {Engine: "noop", Source: "v2", Target: "v1"}},
		}, `{"mutation":["risor"],"validation":["risor"],"conversion":["risor"]}`},
		"a noop conversion runs nothing": {manifest.KindHooks{
			Conversions: []manifest.ObjectConversion{{Engine: "noop", Source: "v1", Target: "v2"}},
		}, `null`},
		"plugin": {manifest.KindHooks{
			Mutation:    &manifest.AdmissionHook{Default: plugin},
			Validation:  []manifest.AdmissionHook{{Default: plugin}},
			Conversions: []manifest.ObjectConversion{{Engine: "plugin"}},
		}, `{"mutation":["plugin"],"validation":["plugin"],"conversion":["plugin"]}`},
		"several engines, in any order": {manifest.KindHooks{
			Mutation:    &manifest.AdmissionHook{Default: script, Versions: map[string]manifest.HookHandler{"v1": *plugin}},
			Validation:  []manifest.AdmissionHook{{Default: script}, {Default: plugin}, {Default: &manifest.HookHandler{Engine: "cel"}}},
			Conversions: []manifest.ObjectConversion{{Engine: "plugin"}, {Engine: "risor", Source: "v1", Target: "v2", Script: "hook-script"}},
		}, `{"mutation":["plugin","risor"],"validation":["cel","plugin","risor"],"conversion":["plugin","risor"]}`},
		"a version that is not served does not count": {manifest.KindHooks{
			Mutation:   &manifest.AdmissionHook{Versions: map[string]manifest.HookHandler{"v0": *plugin}},
			Validation: []manifest.AdmissionHook{{Default: script, Versions: map[string]manifest.HookHandler{"v0": *plugin}}},
		}, `{"validation":["risor"]}`},
	} {
		t.Run(name, func(t *testing.T) {
			body, err := json.Marshal(summarizeHooks(tc.hooks, []string{"v1", "v2"}))
			require.NoError(t, err)
			require.JSONEq(t, tc.want, string(body))
		})
	}

	group := manifest.GroupDefinition{
		Group: manifestTestGroup,
		// Served as v1beta1, which has v1's kinds and so its hooks.
		Versions: []manifest.VersionDefinition{{Name: "v1beta1", Rewrite: "v1"}, {Name: "v1"}},
		Kinds: map[string]manifest.KindDefinition{"Widget": {
			Resource: "widgets", Versions: map[string]manifest.VersionedKindDefinition{"v1": {}},
			Hooks: manifest.KindHooks{Mutation: &manifest.AdmissionHook{Versions: map[string]manifest.HookHandler{"v1": *script}}},
		}},
	}
	summary := summarizeGroup(&fakeBackend{group: testAPIGroup(manifestTestGroup, "v1beta1")}, group, nil)
	require.Equal(t, &hookSummary{Mutation: []string{"risor"}}, summary.Kinds[0].Hooks)
}

func TestGroupSummaryNamesThePlugin(t *testing.T) {
	group := testAPIGroup(manifestTestGroup, "v1")
	groups := map[string]manifest.GroupDefinition{manifestTestGroup: {Group: manifestTestGroup}}
	for name, tc := range map[string]struct {
		backend Backend
		plugin  string
	}{
		"plugin":        {&PluginBackend{group: group, pluginID: "widgets-app"}, "widgets-app"},
		"without an ID": {&PluginBackend{group: group}, ""},
		"forwarded":     {&aggregateBackend{group: group}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			doc := buildGroupSummaries(t.Context(), []Backend{tc.backend}, groups)
			require.Contains(t, string(doc.body), `"plugin":"`+tc.plugin+`"`, "present even when empty")
		})
	}
}

func TestBackendProcessedBy(t *testing.T) {
	keep := func(h http.Handler) http.Handler { return h }
	embedded := &embeddedBackend{group: testAPIGroup(manifestTestGroup, "v1", "v1beta1")}
	aggregate := &aggregateBackend{targetName: "internal-name", group: testAPIGroup(manifestTestGroup, "v1")}
	plugin := &PluginBackend{group: testAPIGroup(manifestTestGroup, "v1")}
	for name, tc := range map[string]struct {
		backend Backend
		want    string
	}{
		"plugin":                      {plugin, "managed"},
		"wrapped plugin":              {WrapBackend(plugin, keep), "managed"},
		"custom API":                  {&customAPIBackend{PluginBackend: plugin}, "managed"},
		"custom definitions":          {&definitionsBackend{PluginBackend: plugin}, "managed"},
		"embedded":                    {embedded, "embedded"},
		"aggregate":                   {aggregate, "proxy"},
		"wrapped aggregate":           {WrapBackend(aggregate, keep), "proxy"},
		"remote service":              {markRemoteService(aggregate), "proxy"},
		"split with a server":         {splitVersions(markRemoteService(aggregate), embedded), "mixed"},
		"a backend that says nothing": {&fakeBackend{}, "proxy"},
	} {
		t.Run(name, func(t *testing.T) { require.Equal(t, tc.want, backendProcessedBy(tc.backend)) })
	}

	doc := buildGroupSummaries(t.Context(), []Backend{aggregate}, map[string]manifest.GroupDefinition{manifestTestGroup: {Group: manifestTestGroup}})
	require.Contains(t, string(doc.body), `"backend":{"handler":"proxy"}`)
	require.NotContains(t, string(doc.body), "internal-name", "any caller can read the list, so it never names the target")
}

// The groups the router forwards have no definition of their own, so theirs are
// the app manifests compiled into this binary.
func TestCompiledInGroupsRenderBehindOtherServers(t *testing.T) {
	compiledIn := resource.AppManifests()
	groups := builtinGroups(t.Context(), compiledIn)
	require.Contains(t, groups, "dashboard.grafana.app")

	for name, group := range groups {
		var served []string
		for _, v := range group.Versions {
			if v.Served {
				served = append(served, v.Name)
			}
		}
		if len(served) == 0 {
			continue
		}
		all := testAPIGroup(name, served...)
		embedded := &embeddedBackend{group: all, key: "embedded"}
		backends := map[string]Backend{
			processedByProxy:    &aggregateBackend{group: all, key: "aggregate"},
			processedByEmbedded: embedded,
		}
		if len(served) > 1 {
			backends[processedByMixed] = splitVersions(markRemoteService(&aggregateBackend{group: testAPIGroup(name, served[0]), key: "remote"}), embedded)
		}
		for handler, backend := range backends {
			t.Run(name+"/"+handler, func(t *testing.T) {
				serve := newDefinitionRouter(t, compiledIn, backend)
				get := func(path string, into any) {
					rec := serve(http.MethodGet, definitionDiscoveryList+path)
					require.Equal(t, http.StatusOK, rec.Code, path)
					require.NoError(t, json.Unmarshal(rec.Body.Bytes(), into), path)
				}
				var list groupSummaryList
				get("", &list)
				require.Len(t, list.Items, 1)
				summary := list.Items[0]
				require.Equal(t, handler, summary.Backend.Handler)
				require.ElementsMatch(t, served, summary.Versions)

				var definition struct {
					Group    string
					Versions []struct{ Name string }
					Kinds    map[string]json.RawMessage
				}
				get("/"+name, &definition)
				require.Equal(t, name, definition.Group)
				require.Len(t, definition.Versions, len(served), "every served version, whichever server has it")
				require.Len(t, definition.Kinds, len(summary.Kinds))
				for _, kind := range summary.Kinds {
					require.Contains(t, definition.Kinds, kind.Kind)
					var doc map[string]any
					get("/"+name+"/"+kind.Kind, &doc)
				}
				if name == "dashboard.grafana.app" {
					require.Contains(t, definition.Kinds, "Dashboard", "not a stub")
				}
			})
		}
	}
}
