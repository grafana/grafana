package appplugin

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	k8srest "k8s.io/client-go/rest"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/util/testutil"
)

// A manifest kind is served under the group the manifest declares, not the plugin id.
const thingAPIVersion = testAppGroup + "/v1"

// A manifest serves only its declared API; settings stay under the plugin ID.
func TestIntegrationPluginManifestSettingsUsePluginID(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := setupHelperWithManifest(t, rest.Mode5, featuremgmt.FlagGrafanaUseRouterMiddleware)

	disco, err := helper.GetGroupVersionInfoJSON(testAppGroup)
	require.NoError(t, err)
	require.JSONEq(t, `[
  {
    "version": "v1",
    "freshness": "Current",
    "resources": [
      {
        "resource": "things",
        "responseKind": {
          "group": "",
          "kind": "Thing",
          "version": ""
        },
        "scope": "Namespaced",
        "singularResource": "thing",
        "subresources": [
          {
            "responseKind": {
              "group": "",
              "kind": "Thing",
              "version": ""
            },
            "subresource": "status",
            "verbs": [
              "get",
              "patch",
              "update"
            ]
          }
        ],
        "verbs": [
          "create",
          "delete",
          "deletecollection",
          "get",
          "list",
          "patch",
          "update",
          "watch"
        ]
      },
      {
        "resource": "widgets",
        "responseKind": {
          "group": "",
          "kind": "Widget",
          "version": ""
        },
        "scope": "Namespaced",
        "singularResource": "widget",
        "subresources": [
          {
            "responseKind": {
              "group": "",
              "kind": "Widget",
              "version": ""
            },
            "subresource": "status",
            "verbs": [
              "get",
              "patch",
              "update"
            ]
          }
        ],
        "verbs": [
          "create",
          "delete",
          "deletecollection",
          "get",
          "list",
          "patch",
          "update",
          "watch"
        ]
      }
    ]
  }
]`, disco)
	settingsDiscovery, err := helper.GetGroupVersionInfoJSON(testAppID)
	require.NoError(t, err)
	require.Contains(t, settingsDiscovery, `"resource": "app"`)
	require.Contains(t, settingsDiscovery, `"version": "v0alpha1"`)
	for _, version := range []string{"v1", "v0alpha1"} {
		client := helper.GetResourceClient(apis.ResourceClientArgs{
			User: helper.Org1.Admin,
			GVR:  schema.GroupVersionResource{Group: testAppGroup, Version: version, Resource: "app"},
		})
		_, err := client.Resource.List(t.Context(), metav1.ListOptions{})
		require.True(t, apierrors.IsNotFound(err), "settings must not be served under the manifest group: %v", err)
	}
}

// TestIntegrationPluginManifestOpenAPIV3 verifies discovery links resolve the plugin's schemas.
func TestIntegrationPluginManifestOpenAPIV3(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := setupHelperWithManifest(t, rest.Mode5, featuremgmt.FlagGrafanaUseRouterMiddleware)

	disco := helper.NewDiscoveryClient()
	paths, err := disco.OpenAPIV3().Paths()
	require.NoError(t, err)
	require.Contains(t, paths, "apis/"+testAppGroup+"/v1")
	_, hasSettingsVersion := paths["apis/"+testAppGroup+"/v0alpha1"]
	require.False(t, hasSettingsVersion)
	require.Contains(t, paths, "apis/folder.grafana.app/v1", "embedded APIs must remain discoverable")

	raw, err := paths["apis/"+testAppGroup+"/v1"].Schema("application/json")
	require.NoError(t, err)
	doc, err := openapi3.NewLoader().LoadFromData(raw)
	require.NoError(t, err, "all schema references must resolve")
	require.Nil(t, doc.Paths.Find("/apis/"+testAppGroup+"/v1/namespaces/{namespace}/app/instance"))
	path := "/apis/" + testAppGroup + "/v1/namespaces/{namespace}/things/{name}"
	thing := doc.Paths.Find(path)
	require.NotNil(t, thing)
	response := thing.Get.Responses.Status(http.StatusOK)
	require.NotNil(t, response)
	spec := response.Value.Content["application/json"].Schema.Value.Properties["spec"]
	require.NotNil(t, spec)
	require.True(t, spec.Value.Properties["foo"].Value.Type.Is("string"))
	require.True(t, spec.Value.Properties["count"].Value.Type.Is("integer"))
}

// newThing is the body of a valid Thing, ready to be given a name.
func newThing(name string, spec map[string]any) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": thingAPIVersion,
		"kind":       "Thing",
		"metadata": map[string]any{
			"name":      name,
			"namespace": "default",
		},
		"spec": spec,
	}}
}

// thingsClient returns a client for the manifest kind in the default namespace.
func thingsClient(t *testing.T, helper *apis.K8sTestHelper) dynamic.ResourceInterface {
	t.Helper()
	return helper.GetResourceClient(apis.ResourceClientArgs{
		User:      helper.Org1.Admin,
		Namespace: "default",
		GVR: schema.GroupVersionResource{
			Group:    testAppGroup,
			Version:  "v1",
			Resource: "things",
		},
	}).Resource
}

// TestIntegrationPluginManifestKindCRUD covers the full request lifecycle of a
// manifest kind: it is stored, read back, updated through every write verb the
// discovery document advertises, and deleted.
func TestIntegrationPluginManifestKindCRUD(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := setupHelperWithManifest(t, rest.Mode5, featuremgmt.FlagGrafanaUseRouterMiddleware)
	client := thingsClient(t, helper)
	ctx := t.Context()

	t.Run("server-side apply creates a missing object", func(t *testing.T) {
		const name = "apply-create"
		obj := newThing(name, map[string]any{"foo": "bar"})
		opts := metav1.ApplyOptions{FieldManager: "pluginmanifest-test", DryRun: []string{metav1.DryRunAll}}
		preview, err := client.Apply(ctx, name, obj, opts)
		require.NoError(t, err)
		require.Equal(t, obj.GroupVersionKind(), preview.GroupVersionKind())
		_, err = client.Get(ctx, name, metav1.GetOptions{})
		require.Truef(t, apierrors.IsNotFound(err), "dry run must not persist the object: %v", err)

		opts.DryRun = nil
		applied, err := client.Apply(ctx, name, obj, opts)
		require.NoError(t, err)
		t.Cleanup(func() { _ = client.Delete(context.WithoutCancel(ctx), name, metav1.DeleteOptions{}) })
		stored, err := client.Get(ctx, name, metav1.GetOptions{})
		require.NoError(t, err)
		require.NotEmpty(t, applied.GetUID())
		require.Equal(t, applied.GetUID(), stored.GetUID())
		require.Equal(t, obj.Object["spec"], stored.Object["spec"])
		fields := stored.GetManagedFields()
		require.Len(t, fields, 1)
		require.Equal(t, opts.FieldManager, fields[0].Manager)
		require.Equal(t, metav1.ManagedFieldsOperationApply, fields[0].Operation)

		changed := newThing(name, map[string]any{"foo": "changed"})
		other := metav1.ApplyOptions{FieldManager: "other-manager"}
		_, err = client.Apply(ctx, name, changed, other)
		require.Truef(t, apierrors.IsConflict(err), "expected field ownership conflict: %v", err)
		other.Force = true
		updated, err := client.Apply(ctx, name, changed, other)
		require.NoError(t, err)
		require.Equal(t, stored.GetUID(), updated.GetUID())
		require.Equal(t, changed.Object["spec"], updated.Object["spec"])
	})

	t.Run("server-side apply cannot create with an explicit UID", func(t *testing.T) {
		const name = "apply-with-uid"
		obj := newThing(name, map[string]any{"foo": "bar"})
		obj.SetUID("not-a-stored-uid")
		_, err := client.Apply(ctx, name, obj, metav1.ApplyOptions{FieldManager: "pluginmanifest-test"})
		require.Truef(t, apierrors.IsConflict(err), "expected UID conflict: %v", err)
		_, err = client.Get(ctx, name, metav1.GetOptions{})
		require.Truef(t, apierrors.IsNotFound(err), "apply with an explicit UID must not create the object: %v", err)
	})

	created, err := client.Create(ctx, newThing("thing-1", map[string]any{"foo": "bar"}), metav1.CreateOptions{})
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = client.Delete(context.WithoutCancel(ctx), "thing-1", metav1.DeleteOptions{})
	})

	t.Run("create returns a fully identified object", func(t *testing.T) {
		require.Equal(t, thingAPIVersion, created.GetAPIVersion())
		require.Equal(t, "Thing", created.GetKind())
		require.Equal(t, "thing-1", created.GetName())
		require.Equal(t, "default", created.GetNamespace())
		require.NotEmpty(t, created.GetUID())
		require.NotEmpty(t, created.GetResourceVersion())
		require.EqualValues(t, 1, created.GetGeneration())
		require.Equal(t, map[string]any{"foo": "bar"}, created.Object["spec"])
	})

	t.Run("create tracks managed fields", func(t *testing.T) {
		fields := created.GetManagedFields()
		require.Len(t, fields, 1, "the create is tracked as one entry")
		require.Equal(t, thingAPIVersion, fields[0].APIVersion)
		require.Equal(t, metav1.ManagedFieldsOperationUpdate, fields[0].Operation)
		require.Contains(t, fields[0].FieldsV1.GetRawString(), "f:spec")
	})

	t.Run("create rejects a body the manifest schema does not allow", func(t *testing.T) {
		for name, spec := range map[string]map[string]any{
			"missing a required field": {"count": 1},
			"wrong type":               {"foo": 42},
			"unknown field":            {"foo": "bar", "nope": true},
		} {
			t.Run(name, func(t *testing.T) {
				_, err := client.Create(ctx, newThing("thing-invalid", spec), metav1.CreateOptions{})
				require.Truef(t, apierrors.IsInvalid(err), "got %v", err)
			})
		}
	})

	t.Run("get reads the object back", func(t *testing.T) {
		got, err := client.Get(ctx, "thing-1", metav1.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, thingAPIVersion, got.GetAPIVersion())
		require.Equal(t, "Thing", got.GetKind())
		require.Equal(t, created.GetUID(), got.GetUID())
		require.Equal(t, map[string]any{"foo": "bar"}, got.Object["spec"])
	})

	t.Run("get of an unknown name is a 404", func(t *testing.T) {
		_, err := client.Get(ctx, "does-not-exist", metav1.GetOptions{})
		require.Truef(t, apierrors.IsNotFound(err), "got %v", err)
	})

	t.Run("list returns the kind's objects", func(t *testing.T) {
		// LIST exercises unified storage's unstructured list handling.
		list, err := client.List(ctx, metav1.ListOptions{})
		require.NoError(t, err)
		require.Len(t, list.Items, 1)
		require.Equal(t, "thing-1", list.Items[0].GetName())
		require.Equal(t, thingAPIVersion, list.Items[0].GetAPIVersion())
		require.Equal(t, "ThingList", list.GetKind())
	})

	t.Run("update replaces the spec", func(t *testing.T) {
		current, err := client.Get(ctx, "thing-1", metav1.GetOptions{})
		require.NoError(t, err)

		next := current.DeepCopy()
		next.Object["spec"] = map[string]any{"foo": "updated", "count": int64(2)}
		updated, err := client.Update(ctx, next, metav1.UpdateOptions{})
		require.NoError(t, err)

		require.Equal(t, map[string]any{"foo": "updated", "count": int64(2)}, updated.Object["spec"])
		require.NotEqual(t, current.GetResourceVersion(), updated.GetResourceVersion())
		require.Equal(t, created.GetUID(), updated.GetUID(), "the update must not replace the object")
		require.Greater(t, updated.GetGeneration(), current.GetGeneration(),
			"a spec change advances the generation controllers watch")

		// An update that changes nothing leaves the generation where it was.
		unchanged, err := client.Update(ctx, updated.DeepCopy(), metav1.UpdateOptions{})
		require.NoError(t, err)
		require.Equal(t, updated.GetGeneration(), unchanged.GetGeneration())
	})

	t.Run("update with a stale resourceVersion conflicts", func(t *testing.T) {
		stale := created.DeepCopy()
		stale.Object["spec"] = map[string]any{"foo": "stale"}
		_, err := client.Update(ctx, stale, metav1.UpdateOptions{})
		require.Truef(t, apierrors.IsConflict(err), "got %v", err)
	})

	t.Run("update rejects a body the manifest schema does not allow", func(t *testing.T) {
		current, err := client.Get(ctx, "thing-1", metav1.GetOptions{})
		require.NoError(t, err)
		next := current.DeepCopy()
		next.Object["spec"] = map[string]any{"count": 3}
		_, err = client.Update(ctx, next, metav1.UpdateOptions{})
		require.Truef(t, apierrors.IsInvalid(err), "got %v", err)
	})

	t.Run("merge patch updates one field", func(t *testing.T) {
		patched, err := client.Patch(ctx, "thing-1", types.MergePatchType,
			[]byte(`{"spec":{"foo":"patched"}}`), metav1.PatchOptions{})
		require.NoError(t, err)
		require.Equal(t, "patched", patched.Object["spec"].(map[string]any)["foo"])
		require.EqualValues(t, int64(2), patched.Object["spec"].(map[string]any)["count"],
			"a merge patch leaves the fields it does not name alone")
	})

	t.Run("json patch updates one field", func(t *testing.T) {
		patch, err := json.Marshal([]map[string]any{
			{"op": "replace", "path": "/spec/foo", "value": "json-patched"},
			{"op": "remove", "path": "/spec/count"},
		})
		require.NoError(t, err)
		patched, err := client.Patch(ctx, "thing-1", types.JSONPatchType, patch, metav1.PatchOptions{})
		require.NoError(t, err)
		require.Equal(t, map[string]any{"foo": "json-patched"}, patched.Object["spec"])
	})

	t.Run("apply merges by field manager", func(t *testing.T) {
		// Apply requires the manifest GVK in the OpenAPI definition.
		applied, err := client.Apply(ctx, "thing-1", newThing("thing-1", map[string]any{"foo": "applied"}),
			metav1.ApplyOptions{Force: true, FieldManager: "pluginmanifest-test"})
		require.NoError(t, err)
		require.Equal(t, thingAPIVersion, applied.GetAPIVersion())
		require.Equal(t, map[string]any{"foo": "applied"}, applied.Object["spec"])

		// The apply is recorded under its own manager, alongside the earlier entries.
		managers := map[string]metav1.ManagedFieldsOperationType{}
		for _, f := range applied.GetManagedFields() {
			managers[f.Manager] = f.Operation
		}
		require.Equal(t, metav1.ManagedFieldsOperationApply, managers["pluginmanifest-test"])
	})

	t.Run("status is only writable through its subresource", func(t *testing.T) {
		serviceClient := helper.GetResourceClient(apis.ResourceClientArgs{
			ServiceAccountToken: helper.Org1.AdminServiceAccountToken,
			Namespace:           "default",
			GVR: schema.GroupVersionResource{
				Group:    testAppGroup,
				Version:  "v1",
				Resource: "things",
			},
		}).Resource

		current, err := client.Get(ctx, "thing-1", metav1.GetOptions{})
		require.NoError(t, err)

		// The kind declares a status, so the main resource may not write it.
		withStatus := current.DeepCopy()
		withStatus.Object["status"] = map[string]any{"state": "ignored"}
		updated, err := client.Update(ctx, withStatus, metav1.UpdateOptions{})
		require.NoError(t, err)
		require.NotContains(t, updated.Object, "status", "a write to the main resource cannot set status")

		// A user may not write the status subresource through any write verb,
		// not even an admin; status belongs to the services that reconcile it.
		withStatus = updated.DeepCopy()
		withStatus.Object["status"] = map[string]any{"state": "from-user"}
		_, err = client.UpdateStatus(ctx, withStatus, metav1.UpdateOptions{})
		require.Truef(t, apierrors.IsForbidden(err), "update: got %v", err)
		_, err = client.Patch(ctx, "thing-1", types.MergePatchType,
			[]byte(`{"status":{"state":"from-user"}}`), metav1.PatchOptions{}, "status")
		require.Truef(t, apierrors.IsForbidden(err), "merge patch: got %v", err)
		_, err = client.Patch(ctx, "thing-1", types.JSONPatchType,
			[]byte(`[{"op":"add","path":"/status","value":{"state":"from-user"}}]`), metav1.PatchOptions{}, "status")
		require.Truef(t, apierrors.IsForbidden(err), "json patch: got %v", err)
		applyStatus := newThing("thing-1", nil)
		delete(applyStatus.Object, "spec")
		applyStatus.Object["status"] = map[string]any{"state": "from-user"}
		_, err = client.Apply(ctx, "thing-1", applyStatus,
			metav1.ApplyOptions{Force: true, FieldManager: "pluginmanifest-test"}, "status")
		require.Truef(t, apierrors.IsForbidden(err), "apply: got %v", err)

		unchanged, err := client.Get(ctx, "thing-1", metav1.GetOptions{})
		require.NoError(t, err)
		require.NotContains(t, unchanged.Object, "status", "a rejected status write leaves no status behind")
		require.Equal(t, updated.GetResourceVersion(), unchanged.GetResourceVersion())

		// A service account may write the subresource, but only the status: the
		// spec it carries is whatever the caller read, not an edit it is entitled to make.
		spec := updated.Object["spec"]
		generation := updated.GetGeneration()

		withStatus = updated.DeepCopy()
		withStatus.Object["status"] = map[string]any{"state": "running"}
		withStatus.Object["spec"] = map[string]any{"foo": "written-through-status"}
		updated, err = serviceClient.UpdateStatus(ctx, withStatus, metav1.UpdateOptions{})
		require.NoError(t, err)
		require.Equal(t, map[string]any{"state": "running"}, updated.Object["status"])
		require.Equal(t, spec, updated.Object["spec"], "a status write cannot reach the spec")
		require.Equal(t, generation, updated.GetGeneration(), "and so cannot advance the generation")

		// And the status survives the next write to the main resource.
		next := updated.DeepCopy()
		next.Object["spec"] = map[string]any{"foo": "after-status"}
		delete(next.Object, "status")
		updated, err = client.Update(ctx, next, metav1.UpdateOptions{})
		require.NoError(t, err)
		require.Equal(t, map[string]any{"state": "running"}, updated.Object["status"])
		require.Equal(t, map[string]any{"foo": "after-status"}, updated.Object["spec"])
	})

	t.Run("delete removes the object", func(t *testing.T) {
		require.NoError(t, client.Delete(ctx, "thing-1", metav1.DeleteOptions{}))

		_, err := client.Get(ctx, "thing-1", metav1.GetOptions{})
		require.Truef(t, apierrors.IsNotFound(err), "got %v", err)

		list, err := client.List(ctx, metav1.ListOptions{})
		require.NoError(t, err)
		require.Empty(t, list.Items)
	})

	t.Run("delete of an unknown name is a 404", func(t *testing.T) {
		err := client.Delete(ctx, "thing-1", metav1.DeleteOptions{})
		require.Truef(t, apierrors.IsNotFound(err), "got %v", err)
	})

	t.Run("delete collection empties the namespace", func(t *testing.T) {
		for _, name := range []string{"thing-a", "thing-b"} {
			_, err := client.Create(ctx, newThing(name, map[string]any{"foo": name}), metav1.CreateOptions{})
			require.NoError(t, err)
		}

		require.NoError(t, client.DeleteCollection(ctx, metav1.DeleteOptions{}, metav1.ListOptions{}))

		list, err := client.List(ctx, metav1.ListOptions{})
		require.NoError(t, err)
		require.Empty(t, list.Items)
	})
}

// TestIntegrationPluginManifestFolderScopedKind covers the kinds a manifest does
// not opt out of folders for, which is the default for a namespaced kind: they
// are stored under a folder, and unified storage will not accept one without.
func TestIntegrationPluginManifestFolderScopedKind(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := setupHelperWithManifest(t, rest.Mode5, featuremgmt.FlagGrafanaUseRouterMiddleware)
	ctx := t.Context()
	client := helper.GetResourceClient(apis.ResourceClientArgs{
		User:      helper.Org1.Admin,
		Namespace: "default",
		GVR: schema.GroupVersionResource{
			Group:    testAppGroup,
			Version:  "v1",
			Resource: "widgets",
		},
	}).Resource

	newWidget := func(name string) *unstructured.Unstructured {
		w := newThing(name, map[string]any{"foo": "bar"})
		w.SetKind("Widget")
		return w
	}

	t.Run("create without a folder is rejected", func(t *testing.T) {
		_, err := client.Create(ctx, newWidget("widget-nofolder"), metav1.CreateOptions{})
		require.Truef(t, apierrors.IsInvalid(err), "got %v", err)
		require.Contains(t, err.Error(), utils.AnnoKeyFolder)
	})

	t.Run("create in a folder that does not exist is rejected", func(t *testing.T) {
		w := newWidget("widget-badfolder")
		w.SetAnnotations(map[string]string{utils.AnnoKeyFolder: "no-such-folder"})
		_, err := client.Create(ctx, w, metav1.CreateOptions{})
		require.Error(t, err)
		require.Contains(t, err.Error(), "no-such-folder")
	})

	t.Run("the manifest schema prunes and defaults the spec", func(t *testing.T) {
		const folderUID = "appplugin-widgets-schema"
		createFolder(t, ctx, helper, folderUID, "App plugin widget schema")

		w := newWidget("widget-schema")
		w.SetAnnotations(map[string]string{utils.AnnoKeyFolder: folderUID})
		w.Object["spec"] = map[string]any{"foo": "bar", "notInTheSchema": "dropped"}

		created, err := client.Create(ctx, w, metav1.CreateOptions{})
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = client.Delete(context.WithoutCancel(ctx), "widget-schema", metav1.DeleteOptions{})
		})

		// What the same schema would have stored as a custom resource: the
		// undeclared field pruned, the declared default filled in.
		require.Equal(t, map[string]any{"foo": "bar", "tier": "standard"}, created.Object["spec"])
	})

	t.Run("create in a folder round trips", func(t *testing.T) {
		const folderUID = "appplugin-widgets"
		createFolder(t, ctx, helper, folderUID, "App plugin widgets")

		w := newWidget("widget-1")
		w.SetAnnotations(map[string]string{utils.AnnoKeyFolder: folderUID})
		created, err := client.Create(ctx, w, metav1.CreateOptions{})
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = client.Delete(context.WithoutCancel(ctx), "widget-1", metav1.DeleteOptions{})
		})
		require.Equal(t, folderUID, created.GetAnnotations()[utils.AnnoKeyFolder])

		got, err := client.Get(ctx, "widget-1", metav1.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, folderUID, got.GetAnnotations()[utils.AnnoKeyFolder])
		require.Equal(t, "Widget", got.GetKind())
	})
}

// createFolder makes a folder through the legacy endpoint, which is what the
// folder-scoped storage resolves against.
func createFolder(t *testing.T, ctx context.Context, helper *apis.K8sTestHelper, uid, title string) {
	t.Helper()
	cfg := dynamic.ConfigFor(helper.Org1.Admin.NewRestConfig())
	cfg.GroupVersion = &schema.GroupVersion{Group: "folder.grafana.app", Version: "v1beta1"}
	restClient, err := k8srest.RESTClientFor(cfg)
	require.NoError(t, err)

	var code int
	res := restClient.Post().AbsPath("api", "folders").
		Body(fmt.Appendf(nil, `{"uid":%q,"title":%q}`, uid, title)).
		SetHeader("Content-type", "application/json").
		Do(ctx).
		StatusCode(&code)
	require.NoError(t, res.Error())
	require.Equal(t, http.StatusOK, code)
}

// TestIntegrationPluginManifestServiceLoading covers manifests loaded during service startup.
func TestIntegrationPluginManifestServiceLoading(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := setupHelperWithManifest(t, rest.Mode5,
		featuremgmt.FlagGrafanaUseRouterMiddleware,
		featuremgmt.FlagPluginStoreServiceLoading,
	)

	disco, err := helper.GetGroupVersionInfoJSON(testAppGroup)
	require.NoError(t, err)
	require.Contains(t, disco, `"resource": "things"`)
}

// TestIntegrationPluginManifestKindRoutes covers routes a manifest declares on a
// kind. They mount as subresources of one object, resolve that object from
// storage, and dispatch to the plugin's v3 route service.
func TestIntegrationPluginManifestKindRoutes(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := setupHelperWithManifest(t, rest.Mode5, featuremgmt.FlagGrafanaUseRouterMiddleware)
	client := helper.NewDiscoveryClient().RESTClient()
	ctx := t.Context()

	raw, err := client.Get().AbsPath("/openapi/v3/apis/" + testAppGroup + "/v1").DoRaw(ctx)
	require.NoError(t, err)

	// Parsed rather than string-matched: a failed Contains on the whole spec is
	// unreadable.
	var doc struct {
		Paths map[string]json.RawMessage `json:"paths"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))

	prefix := "/apis/" + testAppGroup + "/v1/namespaces/{namespace}/things"
	require.Contains(t, doc.Paths, prefix+"/{name}/reload", "the kind route belongs in the OpenAPI spec")
	require.Contains(t, doc.Paths, prefix+"/{name}", "alongside the kind's own paths")

	// Search is mounted on the terms every other Grafana kind gets it on, and its
	// endpoint names its own path so it can never collide with a kind route,
	// which is always mounted under an object name.
	require.Contains(t, doc.Paths, prefix+"/search")
	// Trash grants access to whoever deleted the object; no plugin kind is on
	// the allowlist for it.
	require.NotContains(t, doc.Paths, prefix+"/trash")

	// Widget declares no search fields, which is no longer a reason to withhold
	// the endpoint: search over the fields every resource has still works.
	require.Contains(t, doc.Paths,
		"/apis/"+testAppGroup+"/v1/namespaces/{namespace}/widgets/search")

	route := "/apis/" + testAppGroup + "/v1/namespaces/default/things/thing-route/reload"

	// The route resolves its parent before dispatching, so an unknown object is
	// a 404 and the plugin is never called. A 405 or 404 on the path itself
	// would mean the route never got mounted.
	_, err = client.Get().AbsPath(route).DoRaw(ctx)
	require.True(t, apierrors.IsNotFound(err), "got %v", err)

	resourceClient := helper.GetResourceClient(apis.ResourceClientArgs{
		User:      helper.Org1.Admin,
		Namespace: "default",
		GVR: schema.GroupVersionResource{
			Group:    testAppGroup,
			Version:  "v1",
			Resource: "things",
		},
	})
	created, err := resourceClient.Resource.Create(ctx, &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": thingAPIVersion,
		"kind":       "Thing",
		"metadata": map[string]any{
			"name":      "thing-route",
			"namespace": "default",
		},
		"spec": map[string]any{"foo": "bar"},
	}}, metav1.CreateOptions{})
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = resourceClient.Resource.Delete(context.WithoutCancel(ctx), created.GetName(), metav1.DeleteOptions{})
	})

	// With the object in place the parent resolves and the request reaches the
	// plugin, which has no v3 backend.
	raw, err = client.Get().AbsPath(route).DoRaw(ctx)
	require.Error(t, err)

	// The lazy v3 client returns a ServiceUnavailable, and the route handler
	// preserves APIStatus errors and their Kubernetes Status body.
	require.True(t, apierrors.IsServiceUnavailable(err), "got %v", err)
	require.Contains(t, string(raw), "does not implement ClientV3")
}

// A route's declared access check on a subresource is granted only by a role
// that names it as Kind/<route>. Viewer holds the kind; only Admin holds
// Thing/reload.
func TestIntegrationPluginManifestRouteSubresourceRoles(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := setupHelperFull(t, rest.Mode5, "app-sdk-manifest-route-roles.json", featuremgmt.FlagGrafanaUseRouterMiddleware)
	ctx := t.Context()

	things := func(user apis.User) dynamic.ResourceInterface {
		return helper.GetResourceClient(apis.ResourceClientArgs{
			User:      user,
			Namespace: "default",
			GVR: schema.GroupVersionResource{
				Group:    testAppGroup,
				Version:  "v1",
				Resource: "things",
			},
		}).Resource
	}

	// The writer role is bound to Editor, so Editor can create the parent object.
	_, err := things(helper.Org1.Editor).Create(ctx, newThing("thing-route-roles", map[string]any{"foo": "bar"}), metav1.CreateOptions{})
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = things(helper.Org1.Editor).Delete(context.WithoutCancel(ctx), "thing-route-roles", metav1.DeleteOptions{})
	})

	// A request that passes its route's access check reaches the plugin, which
	// has no v3 backend and answers 503.
	getRoute := func(user apis.User, route string) error {
		_, err := things(user).Get(ctx, "thing-route-roles", metav1.GetOptions{}, route)
		return err
	}

	t.Run("a check on the parent resource is granted by the kind", func(t *testing.T) {
		err := getRoute(helper.Org1.Viewer, "peek")
		require.Truef(t, apierrors.IsServiceUnavailable(err), "got %s: %v", apierrors.ReasonForError(err), err)
	})

	t.Run("a check on a subresource is refused without a role that grants it", func(t *testing.T) {
		err := getRoute(helper.Org1.Viewer, "reload")
		require.Truef(t, apierrors.IsForbidden(err), "got %s: %v", apierrors.ReasonForError(err), err)
	})

	t.Run("a check on a subresource is granted by Kind/<route>", func(t *testing.T) {
		err := getRoute(helper.Org1.Admin, "reload")
		require.Truef(t, apierrors.IsServiceUnavailable(err), "got %s: %v", apierrors.ReasonForError(err), err)
	})
}

func TestIntegrationPluginManifestDiscovery(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	helper := setupHelperWithManifest(t, rest.Mode5, featuremgmt.FlagGrafanaUseRouterMiddleware)
	disco, err := helper.GetGroupVersionInfoJSON(testAppGroup)
	require.NoError(t, err)
	var versions []struct {
		Version   string `json:"version"`
		Resources []struct {
			Resource string `json:"resource"`
		} `json:"resources"`
	}
	require.NoError(t, json.Unmarshal([]byte(disco), &versions))
	require.Len(t, versions, 1)
	require.Equal(t, "v1", versions[0].Version)
	require.NotEmpty(t, versions[0].Resources)
	for _, resource := range versions[0].Resources {
		require.NotEqual(t, "app", resource.Resource)
	}
}

// A manifest may declare custom routes and no kinds. No API server is built for
// it, and its discovery and OpenAPI documents list only what it declares.
func TestIntegrationPluginManifestRoutesOnly(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := setupHelperFull(t, rest.Mode5, "app-sdk-manifest-routes-only.json", featuremgmt.FlagGrafanaUseRouterMiddleware)
	client := helper.NewDiscoveryClient().RESTClient()
	ctx := t.Context()

	disco, err := helper.GetGroupVersionInfoJSON(testAppGroup)
	require.NoError(t, err)
	var versions []struct {
		Version   string `json:"version"`
		Resources []struct {
			Resource string   `json:"resource"`
			Verbs    []string `json:"verbs"`
		} `json:"resources"`
	}
	require.NoError(t, json.Unmarshal([]byte(disco), &versions))
	require.Len(t, versions, 1)
	require.Equal(t, "v1", versions[0].Version)
	// Without kinds there is no API server, and no resources to list.
	require.Empty(t, versions[0].Resources)

	raw, err := client.Get().AbsPath("/openapi/v3/apis/" + testAppGroup + "/v1").DoRaw(ctx)
	require.NoError(t, err)
	var doc struct {
		Paths map[string]json.RawMessage `json:"paths"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	root := "/apis/" + testAppGroup + "/v1/"
	require.ElementsMatch(t, []string{root + "namespaces/{namespace}/ping"}, slices.Collect(maps.Keys(doc.Paths)),
		"the document describes the plugin's routes")

	// The route is mounted and reaches the plugin, which has no v3 backend.
	raw, err = client.Get().AbsPath(root + "namespaces/default/ping").DoRaw(ctx)
	require.True(t, apierrors.IsServiceUnavailable(err), "got %v", err)
	require.Contains(t, string(raw), "does not implement ClientV3")
}
