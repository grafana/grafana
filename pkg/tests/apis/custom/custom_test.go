package custom

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	appmanifestv1alpha2 "github.com/grafana/grafana-app-sdk/app/appmanifest/v1alpha2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apidiscoveryv2 "k8s.io/api/apidiscovery/v2"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	"k8s.io/kube-openapi/pkg/spec3"

	customv0alpha1 "github.com/grafana/grafana/apps/custom/pkg/apis/custom/v0alpha1"
	"github.com/grafana/grafana/apps/custom/pkg/manifests"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/apiserver/kindstore"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/tests/testsuite"
	"github.com/grafana/grafana/pkg/util/testutil"
)

const aggregatedDiscovery = "application/json;g=apidiscovery.k8s.io;v=v2;as=APIGroupDiscoveryList"

func TestMain(m *testing.M) {
	testsuite.Run(m)
}

// TestIntegrationCustomApp defines a kind through custom.grafana.app and uses it under
// /apis: definitions only matter once the router serves the group they declare.
func TestIntegrationCustomApp(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
		AppModeProduction:    false,
		DisableAnonymous:     true,
		EnableFeatureToggles: []string{featuremgmt.FlagGrafanaUseRouterMiddleware},
		RouterSettings: map[string]string{
			"custom_apis_enabled": "true",
			"custom_apis_ttl":     "1s",
		},
	})
	t.Cleanup(func() { helper.Shutdown() })
	ctx := t.Context()

	apisGVR := customv0alpha1.CustomAPIKind().GroupVersionResource()
	kindsGVR := customv0alpha1.CustomKindKind().GroupVersionResource()
	admin := helper.Org1.Admin
	adminAPIs := helper.GetResourceClient(apis.ResourceClientArgs{User: admin, GVR: apisGVR})
	adminKinds := helper.GetResourceClient(apis.ResourceClientArgs{User: admin, GVR: kindsGVR})
	namespace := adminAPIs.Args.Namespace
	group := manifests.GroupName("inventory", namespace)
	widgets := schema.GroupVersionResource{Group: group, Version: manifests.Version, Resource: "widgets"}

	// listedFor reports whether user's aggregated discovery lists the group.
	listedFor := func(user apis.User) bool {
		t.Helper()
		var list apidiscoveryv2.APIGroupDiscoveryList
		rsp := apis.DoRequest(helper, apis.RequestParams{User: user, Path: "/apis", Accept: aggregatedDiscovery}, &list)
		require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))
		for _, g := range list.Items {
			if g.Name == group {
				require.Len(t, g.Versions, 1)
				require.Len(t, g.Versions[0].Resources, 1)
				assert.Equal(t, "widgets", g.Versions[0].Resources[0].Resource)
				return true
			}
		}
		return false
	}

	// The router starts serving custom.grafana.app after the server is up; until then
	// every request to the group is a NotFound, which would mask the Forbidden below.
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		_, err := adminKinds.Resource.List(ctx, metav1.ListOptions{})
		assert.NoError(c, err)
		_, err = adminAPIs.Resource.List(ctx, metav1.ListOptions{})
		assert.NoError(c, err)
	}, 30*time.Second, 200*time.Millisecond, "custom.grafana.app is not served")

	t.Run("only admins write definitions", func(t *testing.T) {
		editorAPIs := helper.GetResourceClient(apis.ResourceClientArgs{User: helper.Org1.Editor, GVR: apisGVR})
		_, err := editorAPIs.Resource.Create(ctx, customAPIObject("inventory"), metav1.CreateOptions{})
		require.True(t, apierrors.IsForbidden(err), "got %v", err)
	})

	require.False(t, listedFor(admin), "nothing is listed before it is defined")
	_, err := adminAPIs.Resource.Create(ctx, customAPIObject("inventory"), metav1.CreateOptions{})
	require.NoError(t, err)
	definition := customKindObject("inventory", "Widget", "widgets")
	versions, _, err := unstructured.NestedSlice(definition.Object, "spec", "versions")
	require.NoError(t, err)
	titleSchema := versions[0].(map[string]any)["schema"].(map[string]any)["properties"].(map[string]any)["title"].(map[string]any)
	marker := map[string]any{
		"kind": "Team", "verb": "ownedBy", "direction": "outgoing",
		"const": "metadata, not a constraint",
	}
	titleSchema["x-catalog-type"] = "relationship"
	titleSchema["x-catalog-ref"] = marker
	titleSchema["minLength"] = int64(2)
	require.NoError(t, unstructured.SetNestedSlice(definition.Object, versions, "spec", "versions"))
	_, err = adminKinds.Resource.Create(ctx, definition, metav1.CreateOptions{})
	require.NoError(t, err)

	t.Run("admission", func(t *testing.T) {
		for _, definition := range []*unstructured.Unstructured{
			customKindObject("inventory", "Status", "statuses"),
			customKindObject("inventory", "Gadget", "app"),
			customKindObject("inventory", "WidgetList", "widgetlists"),
		} {
			_, err := adminKinds.Resource.Create(ctx, definition, metav1.CreateOptions{})
			assert.ErrorContains(t, err, "reserved")
		}
		_, err := adminKinds.Resource.Create(ctx, customKindObject("missing", "Widget", "widgets"), metav1.CreateOptions{})
		assert.ErrorContains(t, err, `custom API "missing" not found`)

		_, err = adminKinds.Resource.Create(ctx, customKindObject("inventory", "Widget", "gizmos"), metav1.CreateOptions{})
		assert.ErrorContains(t, err, `kind "Widget" is already declared`)

		bad := customKindObject("inventory", "Gizmo", "gizmos")
		bad.SetName("gizmo")
		_, err = adminKinds.Resource.Create(ctx, bad, metav1.CreateOptions{})
		assert.ErrorContains(t, err, `name must be "inventory.gizmos"`)

		err = adminAPIs.Resource.Delete(ctx, "inventory", metav1.DeleteOptions{})
		assert.ErrorContains(t, err, "is used by custom kinds inventory.widgets")

		// The api, kind and resource are fixed once created.
		stored, err := adminKinds.Resource.Get(ctx, "inventory.widgets", metav1.GetOptions{})
		require.NoError(t, err)
		require.NoError(t, unstructured.SetNestedField(stored.Object, "Gizmo", "spec", "kind"))
		_, err = adminKinds.Resource.Update(ctx, stored, metav1.UpdateOptions{})
		assert.ErrorContains(t, err, "spec.api, spec.kind and spec.resource can't be changed")
	})

	t.Run("viewers read definitions", func(t *testing.T) {
		viewerKinds := helper.GetResourceClient(apis.ResourceClientArgs{User: helper.Org1.Viewer, GVR: kindsGVR})
		list, err := viewerKinds.Resource.List(ctx, metav1.ListOptions{})
		require.NoError(t, err)
		require.Len(t, list.Items, 1)
		assert.Equal(t, "inventory.widgets", list.Items[0].GetName())

		// custom:reader is bound to Viewer, so a user without a basic role gets nothing.
		noneKinds := helper.GetResourceClient(apis.ResourceClientArgs{User: helper.Org1.None, GVR: kindsGVR})
		_, err = noneKinds.Resource.List(ctx, metav1.ListOptions{})
		require.True(t, apierrors.IsForbidden(err), "got %v", err)
	})

	t.Run("the defined group is discoverable in its namespace only", func(t *testing.T) {
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			assert.True(c, listedFor(admin))
		}, 10*time.Second, 200*time.Millisecond)

		for _, user := range []apis.User{admin, helper.Org1.Viewer} {
			for flavor, found := range discoveryFlavors(t, helper, user, group) {
				assert.True(t, found, "%s: %s", user.Identity.GetLogin(), flavor)
			}
		}
		for flavor, found := range discoveryFlavors(t, helper, helper.OrgB.Admin, group) {
			assert.False(t, found, "another org: %s", flavor)
		}

		var manifest struct {
			Spec struct {
				Group          string `json:"group"`
				AppDisplayName string `json:"appDisplayName"`
			} `json:"spec"`
		}
		rsp := apis.DoRequest(helper, apis.RequestParams{User: admin, Path: "/apis/discovery/v1alpha2/manifests/" + group}, &manifest)
		require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))
		assert.Equal(t, group, manifest.Spec.Group)
		assert.Equal(t, "Inventory", manifest.Spec.AppDisplayName)
	})

	t.Run("objects of the defined kind are stored and served", func(t *testing.T) {
		client := helper.GetResourceClient(apis.ResourceClientArgs{User: admin, GVR: widgets})
		created, err := client.Resource.Create(ctx, widgetObject(group, "first"), metav1.CreateOptions{})
		require.NoError(t, err)
		require.Equal(t, "first", created.GetName())
		meta, err := utils.MetaAccessor(created)
		require.NoError(t, err)
		require.Equal(t, admin.Identity.GetUID(), meta.GetCreatedBy(), "the caller is recorded, not the router that stored it")

		got, err := client.Resource.Get(ctx, "first", metav1.GetOptions{})
		require.NoError(t, err)
		title, _, _ := unstructured.NestedString(got.Object, "spec", "title")
		require.Equal(t, "first", title)

		list, err := client.Resource.List(ctx, metav1.ListOptions{})
		require.NoError(t, err)
		require.Len(t, list.Items, 1)

		require.NoError(t, client.Resource.Delete(ctx, "first", metav1.DeleteOptions{}))
	})

	t.Run("vendor extensions survive storage and discovery", func(t *testing.T) {
		stored, err := adminKinds.Resource.Get(ctx, "inventory.widgets", metav1.GetOptions{})
		require.NoError(t, err)
		storedVersions, _, err := unstructured.NestedSlice(stored.Object, "spec", "versions")
		require.NoError(t, err)
		assert.Equal(t, versions, storedVersions)

		var manifest appmanifestv1alpha2.AppManifest
		rsp := apis.DoRequest(helper, apis.RequestParams{User: admin, Path: "/apis/discovery/v1alpha2/manifests/" + group}, &manifest)
		require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))
		require.Len(t, manifest.Spec.Versions, 1)
		require.Len(t, manifest.Spec.Versions[0].Kinds, 1)
		raw := manifest.Spec.Versions[0].Kinds[0].Schemas["Widget"].(map[string]any)
		field := raw["properties"].(map[string]any)["spec"].(map[string]any)["properties"].(map[string]any)["title"].(map[string]any)
		assert.Equal(t, "relationship", field["x-catalog-type"])
		assert.Equal(t, marker, field["x-catalog-ref"])

		var document spec3.OpenAPI
		openapiResponse := apis.DoRequest(helper, apis.RequestParams{User: admin, Path: "/openapi/v3/apis/" + group + "/" + manifests.Version}, &document)
		require.Equal(t, http.StatusOK, openapiResponse.Response.StatusCode, string(openapiResponse.Body))
		require.NotNil(t, document.Components)
		kind := document.Components.Schemas[kindstore.OpenAPIName(widgets.GroupVersion().WithKind("Widget"))]
		require.NotNil(t, kind)
		servedField := kind.Properties["spec"].Properties["title"]
		assert.Equal(t, "relationship", servedField.Extensions["x-catalog-type"])
		assert.Equal(t, marker, servedField.Extensions["x-catalog-ref"])
	})

	t.Run("vendor extensions do not replace schema validation", func(t *testing.T) {
		client := helper.GetResourceClient(apis.ResourceClientArgs{User: admin, GVR: widgets})
		for _, title := range []any{"a", int64(42)} {
			invalid := widgetObject(group, "invalid")
			require.NoError(t, unstructured.SetNestedField(invalid.Object, title, "spec", "title"))
			_, err := client.Resource.Create(ctx, invalid, metav1.CreateOptions{})
			assert.True(t, apierrors.IsInvalid(err), "got %v", err)
		}
	})

	t.Run("basic roles decide access to the objects", func(t *testing.T) {
		editor := helper.GetResourceClient(apis.ResourceClientArgs{User: helper.Org1.Editor, GVR: widgets})
		viewer := helper.GetResourceClient(apis.ResourceClientArgs{User: helper.Org1.Viewer, GVR: widgets})
		none := helper.GetResourceClient(apis.ResourceClientArgs{User: helper.Org1.None, GVR: widgets})

		_, err := editor.Resource.Create(ctx, widgetObject(group, "by-editor"), metav1.CreateOptions{})
		require.NoError(t, err)

		_, err = viewer.Resource.Get(ctx, "by-editor", metav1.GetOptions{})
		require.NoError(t, err)
		_, err = viewer.Resource.Create(ctx, widgetObject(group, "by-viewer"), metav1.CreateOptions{})
		require.True(t, apierrors.IsForbidden(err), "a viewer can't write: %v", err)

		_, err = none.Resource.List(ctx, metav1.ListOptions{})
		require.True(t, apierrors.IsForbidden(err), "a user without a basic role can't read: %v", err)

		require.NoError(t, editor.Resource.Delete(ctx, "by-editor", metav1.DeleteOptions{}))
	})

	t.Run("another namespace gets a 404", func(t *testing.T) {
		rsp := apis.DoRequest(helper, apis.RequestParams{User: helper.OrgB.Admin, Path: "/apis/" + group}, &metav1.APIGroup{})
		require.Equal(t, http.StatusNotFound, rsp.Response.StatusCode, string(rsp.Body))

		other := helper.GetResourceClient(apis.ResourceClientArgs{User: helper.OrgB.Admin, GVR: widgets})
		_, err := other.Resource.List(ctx, metav1.ListOptions{})
		require.True(t, apierrors.IsNotFound(err) || apierrors.IsForbidden(err), "got %v", err)
	})

	t.Run("deleting the definitions removes the group", func(t *testing.T) {
		client := helper.GetResourceClient(apis.ResourceClientArgs{User: admin, GVR: widgets})
		_, err := client.Resource.Create(ctx, widgetObject(group, "retained"), metav1.CreateOptions{})
		require.NoError(t, err)
		require.NoError(t, adminKinds.Resource.Delete(ctx, "inventory.widgets", metav1.DeleteOptions{}))
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			assert.False(c, listedFor(admin))
		}, 10*time.Second, 200*time.Millisecond)
		for flavor, found := range discoveryFlavors(t, helper, admin, group) {
			assert.False(t, found, "after deleting the kind: %s", flavor)
		}
		_, err = client.Resource.Get(ctx, "retained", metav1.GetOptions{})
		require.True(t, apierrors.IsNotFound(err), "the unpublished kind is unreachable: %v", err)
		_, err = adminKinds.Resource.Create(ctx, customKindObject("inventory", "Widget", "widgets"), metav1.CreateOptions{})
		require.NoError(t, err)
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			assert.True(c, listedFor(admin))
		}, 10*time.Second, 200*time.Millisecond)
		_, err = client.Resource.Get(ctx, "retained", metav1.GetOptions{})
		require.NoError(t, err, "recreating the definition exposes retained objects")
		require.NoError(t, client.Resource.Delete(ctx, "retained", metav1.DeleteOptions{}))
		require.NoError(t, adminKinds.Resource.Delete(ctx, "inventory.widgets", metav1.DeleteOptions{}))
		require.NoError(t, adminAPIs.Resource.Delete(ctx, "inventory", metav1.DeleteOptions{}))
	})
}

// discoveryFlavors reports, for each way a client discovers APIs, whether
// user finds group and its widgets resource there.
func discoveryFlavors(t *testing.T, helper *apis.K8sTestHelper, user apis.User, group string) map[string]bool {
	t.Helper()
	gv := group + "/" + manifests.Version
	get := func(path, accept string) (int, []byte) {
		t.Helper()
		rsp := apis.DoRequest(helper, apis.RequestParams{User: user, Path: path, Accept: accept}, &json.RawMessage{})
		return rsp.Response.StatusCode, rsp.Body
	}
	found := map[string]bool{}

	_, body := get("/apis", "application/json")
	var groupList metav1.APIGroupList
	require.NoError(t, json.Unmarshal(body, &groupList))
	found["/apis"] = slices.ContainsFunc(groupList.Groups, func(g metav1.APIGroup) bool { return g.Name == group })

	_, body = get("/apis", aggregatedDiscovery)
	var aggregated apidiscoveryv2.APIGroupDiscoveryList
	require.NoError(t, json.Unmarshal(body, &aggregated))
	found["/apis (aggregated)"] = slices.ContainsFunc(aggregated.Items, func(g apidiscoveryv2.APIGroupDiscovery) bool {
		return g.Name == group && len(g.Versions) == 1 && len(g.Versions[0].Resources) == 1 && g.Versions[0].Resources[0].Resource == "widgets"
	})

	code, body := get("/apis/"+group, "application/json")
	var apiGroup metav1.APIGroup
	found["/apis/<group>"] = code == http.StatusOK && json.Unmarshal(body, &apiGroup) == nil && apiGroup.Name == group

	code, body = get("/apis/"+gv, "application/json")
	var resources metav1.APIResourceList
	found["/apis/<group>/<version>"] = code == http.StatusOK && json.Unmarshal(body, &resources) == nil &&
		slices.ContainsFunc(resources.APIResources, func(r metav1.APIResource) bool { return r.Name == "widgets" && r.Namespaced })

	_, body = get("/openapi/v3", "application/json")
	var index struct {
		Paths map[string]json.RawMessage `json:"paths"`
	}
	require.NoError(t, json.Unmarshal(body, &index))
	_, found["/openapi/v3"] = index.Paths["apis/"+gv]

	code, body = get("/openapi/v3/apis/"+gv, "application/json")
	found["/openapi/v3/apis/<group>/<version>"] = code == http.StatusOK && strings.Contains(string(body), "/namespaces/{namespace}/widgets")

	_, body = get("/apis/discovery/v1alpha2/manifests", "application/json")
	found["/apis/discovery/v1alpha2/manifests"] = strings.Contains(string(body), `"name":"`+group+`"`)

	code, _ = get("/apis/discovery/v1alpha2/manifests/"+group, "application/json")
	found["/apis/discovery/v1alpha2/manifests/<group>"] = code == http.StatusOK

	_, body = get("/apis/discovery/v1alpha2/AGENTS.md", "")
	found["/apis/discovery/v1alpha2/AGENTS.md"] = strings.Contains(string(body), group)

	// How gcx and other client-go tools discover resources.
	client, err := discovery.NewDiscoveryClientForConfig(user.NewRestConfig())
	require.NoError(t, err)
	_, lists, err := client.ServerGroupsAndResources()
	require.NoError(t, err)
	found["client-go discovery"] = slices.ContainsFunc(lists, func(l *metav1.APIResourceList) bool {
		return l.GroupVersion == gv && slices.ContainsFunc(l.APIResources, func(r metav1.APIResource) bool { return r.Name == "widgets" })
	})
	return found
}

func customAPIObject(name string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": customv0alpha1.GroupVersion.String(),
		"kind":       "CustomAPI",
		"metadata":   map[string]any{"name": name},
		"spec":       map[string]any{"title": "Inventory"},
	}}
}

func customKindObject(api, kind, resource string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": customv0alpha1.GroupVersion.String(),
		"kind":       "CustomKind",
		"metadata":   map[string]any{"name": manifests.KindName(api, resource)},
		"spec": map[string]any{
			"api":      api,
			"kind":     kind,
			"resource": resource,
			"versions": []any{map[string]any{
				"name": manifests.Version,
				"schema": map[string]any{
					"type":       "object",
					"properties": map[string]any{"title": map[string]any{"type": "string"}},
				},
			}},
		},
	}}
}

func widgetObject(group, name string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": group + "/" + manifests.Version,
		"kind":       "Widget",
		"metadata":   map[string]any{"name": name},
		"spec":       map[string]any{"title": name},
	}}
}
