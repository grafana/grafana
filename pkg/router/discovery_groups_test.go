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
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/kube-openapi/pkg/spec3"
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
	r.builtinManifests = manifestsByGroup(builtin)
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
		// There is no list of groups.
		{"/apis/discovery/v1alpha2/groups", ""},
		{"/apis/discovery/v1alpha2/groups/", ""},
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

	require.Equal(t, http.StatusNotFound, serve(http.MethodGet, definitionDiscoveryGroups+"unknown.example.com").Code)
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
		definitionDiscoveryGroups + "{group}":        "GroupDefinition",
		definitionDiscoveryGroups + "{group}/{kind}": "KindDefinition",
	} {
		require.Contains(t, doc.Paths.Paths, path)
		ref := doc.Paths.Paths[path].Get.Responses.StatusCodeResponses[http.StatusOK].Content["application/json"].Schema.Ref
		require.Equal(t, "#/components/schemas/"+name, ref.String())
		require.Contains(t, doc.Components.Schemas, name)
	}
	require.NotContains(t, doc.Paths.Paths, "/apis/discovery/v1alpha2/groups", "there is no list of groups")
}
