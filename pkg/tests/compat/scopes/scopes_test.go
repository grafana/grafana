//go:build enterprise

package scopes

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"

	scope "github.com/grafana/grafana/apps/scope/pkg/apis/scope/v0alpha1"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/compat"
	"github.com/grafana/grafana/pkg/tests/testinfra"
)

func TestMain(m *testing.M) { compat.Main(m) }

func TestCompatSetup(t *testing.T) {
	h := newHelper(t)
	for _, f := range fixtures("first") {
		_, err := f.client(h, h.versions[f.resource][0]).Create(t.Context(), &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": f.gvr(h.versions[f.resource][0]).GroupVersion().String(), "kind": f.kind, "metadata": map[string]any{"name": f.name}, "spec": f.spec,
		}}, metav1.CreateOptions{FieldValidation: "Strict"})
		require.NoError(t, err, f.name)
	}
}

func TestCompatUpdate(t *testing.T) {
	h := newHelper(t)
	verify(t, h, "first")
	// JSON Patch lets an older updater preserve fields introduced by a newer writer,
	// including fields on individual filters.
	for _, update := range []struct {
		resource, name string
		changes        map[string]string
	}{
		{"scopes", scopeName, map[string]string{"/spec/title": "Scope second", "/spec/filters/0/value": "second", "/spec/filters/1/values/1": "second"}},
		{"scopenodes", parentName, map[string]string{"/spec/title": "Parent second"}},
		{"scopenodes", leafName, map[string]string{"/spec/title": "Leaf second"}},
		{"scopedashboardbindings", bindingName, map[string]string{"/spec/dashboard": "compat-dashboard-second"}},
		{"scopenavigations", navigationName, map[string]string{"/spec/url": "/d/compat-second"}},
	} {
		var patch []map[string]string
		for path, value := range update.changes {
			patch = append(patch, map[string]string{"op": "replace", "path": path, "value": value})
		}
		body, err := json.Marshal(patch)
		require.NoError(t, err)
		f := fixture{resource: update.resource}
		_, err = f.client(h, h.versions[update.resource][0]).Patch(t.Context(), update.name, types.JSONPatchType, body, metav1.PatchOptions{FieldValidation: "Strict"})
		require.NoError(t, err, update.name)
	}
}

func TestCompatVerify(t *testing.T) {
	h := newHelper(t)
	verify(t, h, "second")
	for _, f := range slices.Backward(fixtures("second")) {
		c := f.client(h, h.versions[f.resource][0])
		require.NoError(t, c.Delete(t.Context(), f.name, metav1.DeleteOptions{}))
		_, err := c.Get(t.Context(), f.name, metav1.GetOptions{})
		require.True(t, apierrors.IsNotFound(err), "expected %s to be absent: %v", f.name, err)
	}
}

var gv = schema.GroupVersion{Group: "scope.grafana.app", Version: "v0alpha1"}

const (
	scopeName      = "compat-scope"
	parentName     = "compat-scope-parent"
	leafName       = "compat-scope-leaf"
	bindingName    = "compat-scope-binding"
	navigationName = "compat-scope-navigation"
	otherScope     = "compat-scope-other"
	otherParent    = "compat-scope-parent-other"
)

type fixture struct {
	resource, kind, name string
	spec                 map[string]any
}

func fixtures(stage string) []fixture {
	return []fixture{
		{"scopes", "Scope", scopeName, map[string]any{"title": "Scope " + stage, "defaultPath": []any{parentName}, "filters": []any{
			map[string]any{"key": "environment", "operator": "equals", "value": stage},
			map[string]any{"key": "region", "operator": "one-of", "value": "", "values": []any{"west", stage}},
		}}},
		{"scopenodes", "ScopeNode", parentName, map[string]any{"nodeType": "container", "title": "Parent " + stage, "disableMultiSelect": false}},
		{"scopenodes", "ScopeNode", leafName, map[string]any{"nodeType": "leaf", "parentName": parentName, "title": "Leaf " + stage, "linkType": "scope", "linkId": scopeName, "disableMultiSelect": false}},
		{"scopedashboardbindings", "ScopeDashboardBinding", bindingName, map[string]any{"scope": scopeName, "dashboard": "compat-dashboard-" + stage}},
		{"scopenavigations", "ScopeNavigation", navigationName, map[string]any{"scope": scopeName, "url": "/d/compat-" + stage}},
		{"scopes", "Scope", otherScope, map[string]any{"title": "Other scope"}},
		{"scopenavigations", "ScopeNavigation", "compat-scope-other-navigation", map[string]any{"scope": otherScope, "url": "/d/compat-other"}},
		{"scopenodes", "ScopeNode", otherParent, map[string]any{"nodeType": "container", "title": "Other parent"}},
		{"scopenodes", "ScopeNode", "compat-scope-other-leaf", map[string]any{"nodeType": "leaf", "title": "Other leaf", "parentName": otherParent, "linkType": "scope", "linkId": otherScope}},
		{"scopedashboardbindings", "ScopeDashboardBinding", "compat-scope-other-binding", map[string]any{"scope": otherScope, "dashboard": "compat-other-dashboard"}},
	}
}

type scopeAPI struct {
	*apis.K8sTestHelper
	versions map[string][]string
}

// Explain each waiver and add a TODO for any coverage the suite can add later.
var scopeResourceWaivers = map[string]string{}

func newHelper(t *testing.T) *scopeAPI {
	t.Helper()
	h := compat.NewHelperWithOpts(t, testinfra.GrafanaOpts{ScopesApiEnabled: true})
	served := compat.Served(t, h)
	covered := fixtures("first")
	require.Empty(t, uncoveredScopeResources(served, covered, scopeResourceWaivers),
		"add a fixture or document a waiver for each Scopes CRUD resource")

	versions := map[string][]string{}
	for _, f := range covered {
		if _, ok := versions[f.resource]; ok {
			continue
		}
		versions[f.resource] = served[gv.WithResource(f.resource).GroupResource()].Versions
		require.Contains(t, versions[f.resource], gv.Version, f.resource)
	}
	return &scopeAPI{h, versions}
}

func uncoveredScopeResources(served map[schema.GroupResource]compat.Resource, covered []fixture, waivers map[string]string) []string {
	fixtureResources := make(map[string]bool)
	for _, f := range covered {
		fixtureResources[f.resource] = true
	}
	var missing []string
	for gr := range served {
		if gr.Group == gv.Group && !fixtureResources[gr.Resource] && waivers[gr.Resource] == "" {
			missing = append(missing, gr.Resource)
		}
	}
	slices.Sort(missing)
	return missing
}

func TestUncoveredScopeResources(t *testing.T) {
	served := map[schema.GroupResource]compat.Resource{
		gv.WithResource("scopes").GroupResource():                {Kind: "Scope"},
		gv.WithResource("newscopes").GroupResource():             {Kind: "NewScope"},
		gv.WithResource("externalscopes").GroupResource():        {Kind: "ExternalScope"},
		{Group: "dashboard.grafana.app", Resource: "dashboards"}: {Kind: "Dashboard"},
	}
	covered := []fixture{{resource: "scopes", kind: "Scope"}}
	waivers := map[string]string{"externalscopes": "requires an external provider"}
	require.Equal(t, []string{"newscopes"}, uncoveredScopeResources(served, covered, waivers))
}

func (f fixture) gvr(version string) schema.GroupVersionResource {
	return schema.GroupVersionResource{Group: gv.Group, Version: version, Resource: f.resource}
}

func (f fixture) client(h *scopeAPI, version string) dynamic.ResourceInterface {
	return h.GetResourceClient(apis.ResourceClientArgs{User: h.Org1.Admin, Namespace: "default", GVR: f.gvr(version)}).Resource
}

func verify(t *testing.T, h *scopeAPI, stage string) {
	t.Helper()
	for _, f := range fixtures(stage) {
		for _, version := range h.versions[f.resource] {
			obj, err := f.client(h, version).Get(t.Context(), f.name, metav1.GetOptions{})
			require.NoError(t, err)
			require.Equal(t, f.gvr(version).GroupVersion().String(), obj.GetAPIVersion(), f.name)
			want := f.spec
			if filters, ok := f.spec["filters"].([]any); ok {
				gotFilters, _, err := unstructured.NestedSlice(obj.Object, "spec", "filters")
				require.NoError(t, err)
				require.Len(t, gotFilters, len(filters), f.name, version)
				for i, filter := range filters {
					got, ok := gotFilters[i].(map[string]any)
					require.True(t, ok, "%s %s filter %d must be an object", f.name, version, i)
					known := make(map[string]any)
					for _, key := range []string{"key", "operator", "value", "values"} {
						if value, exists := got[key]; exists {
							known[key] = value
						}
					}
					require.Equal(t, filter, known, "%s %s filter %d", f.name, version, i)
				}
				want = maps.Clone(want)
				delete(want, "filters")
			}
			require.Subset(t, obj.Object["spec"], want, f.name, version)
		}
	}
	roots := find[scope.ScopeNode](t, h, "FindScopeNodeChildrenResults", "scope_node_children")
	var rootNames []string
	for _, root := range roots {
		require.Empty(t, root.Spec.ParentName, root.Name)
		rootNames = append(rootNames, root.Name)
	}
	require.Subset(t, rootNames, []string{parentName, otherParent})

	children := find[scope.ScopeNode](t, h, "FindScopeNodeChildrenResults", "scope_node_children?parent="+parentName)
	for _, child := range children {
		require.Equal(t, parentName, child.Spec.ParentName, child.Name)
	}
	leaf := slices.IndexFunc(children, func(child scope.ScopeNode) bool { return child.Name == leafName })
	require.NotEqual(t, -1, leaf, "find must return %s", leafName)
	require.Equal(t, scopeName, children[leaf].Spec.LinkID)
	require.Equal(t, "Leaf "+stage, children[leaf].Spec.Title)
	require.Empty(t, find[scope.ScopeNode](t, h, "FindScopeNodeChildrenResults", "scope_node_children?parent=compat-unrelated-parent"))

	bindings := find[scope.ScopeDashboardBinding](t, h, "FindScopeDashboardBindingsResults", "scope_dashboard_bindings?scope="+scopeName)
	for _, binding := range bindings {
		require.Equal(t, scopeName, binding.Spec.Scope, binding.Name)
	}
	binding := slices.IndexFunc(bindings, func(binding scope.ScopeDashboardBinding) bool { return binding.Name == bindingName })
	require.NotEqual(t, -1, binding, "find must return %s", bindingName)
	require.Equal(t, "compat-dashboard-"+stage, bindings[binding].Spec.Dashboard)
	require.Empty(t, find[scope.ScopeDashboardBinding](t, h, "FindScopeDashboardBindingsResults", "scope_dashboard_bindings?scope=compat-unrelated-scope"))

	// The endpoint can also return built-in drilldown links without an associated scope.
	navigations := find[scope.ScopeNavigation](t, h, "FindScopeNavigationsResults", "scope_navigations?scope="+scopeName)
	var names []string
	for _, nav := range navigations {
		if nav.Spec.Scope == "" {
			continue
		}
		names = append(names, nav.Name)
		require.Equal(t, scopeName, nav.Spec.Scope)
		if nav.Name == navigationName {
			require.Equal(t, "/d/compat-"+stage, nav.Spec.URL)
		}
	}
	require.Contains(t, names, navigationName)
}

func find[T any](t *testing.T, h *scopeAPI, kind, query string) []T {
	t.Helper()
	var result struct {
		metav1.TypeMeta
		Items []T `json:"items"`
	}
	resp := apis.DoRequest(h.K8sTestHelper, apis.RequestParams{User: h.Org1.Admin, Path: "/apis/" + gv.String() + "/namespaces/default/find/" + query}, &json.RawMessage{})
	require.Equal(t, http.StatusOK, resp.Response.StatusCode)
	require.NoError(t, json.Unmarshal(resp.Body, &result))
	require.Equal(t, kind, result.Kind)
	require.Equal(t, gv.String(), result.APIVersion)
	return result.Items
}
