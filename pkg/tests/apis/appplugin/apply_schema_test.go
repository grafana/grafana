package appplugin

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"

	"github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationPluginManifestApplySchema(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	raw, err := os.ReadFile("testdata/app-sdk-manifest-apply.json")
	require.NoError(t, err)
	var manifest map[string]any
	require.NoError(t, json.Unmarshal(raw, &manifest))
	spec := manifest["spec"].(map[string]any)
	v1 := spec["versions"].([]any)[0].(map[string]any)
	spec["versions"] = []any{v1, map[string]any{"name": "v2", "kinds": v1["kinds"]}}
	raw, err = json.Marshal(manifest)
	require.NoError(t, err)
	helper := setupHelperWithPlugin(t, rest.Mode5, testAppSetup{manifest: raw}, featuremgmt.FlagGrafanaUseRouterMiddleware)
	client := thingsClient(t, helper)
	ctx := t.Context()
	first := metav1.ApplyOptions{FieldManager: "first"}
	second := metav1.ApplyOptions{FieldManager: "second"}
	port := func(name string, number int64) any { return map[string]any{"name": name, "port": number} }
	cleanup := func(t *testing.T, name string) {
		t.Cleanup(func() { _ = client.Delete(context.WithoutCancel(ctx), name, metav1.DeleteOptions{}) })
	}

	t.Run("second kind uses its own schema for apply and updates", func(t *testing.T) {
		const name = "apply-widget"
		gvr := schema.GroupVersionResource{Group: testAppGroup, Version: "v1", Resource: "widgets"}
		widgets := helper.GetResourceClient(apis.ResourceClientArgs{User: helper.Org1.Admin, Namespace: "default", GVR: gvr}).Resource
		t.Cleanup(func() { _ = widgets.Delete(context.WithoutCancel(ctx), name, metav1.DeleteOptions{}) })
		obj := newThing(name, map[string]any{"title": "initial"})
		obj.SetKind("Widget")
		created, err := widgets.Apply(ctx, name, obj, first)
		require.NoError(t, err)
		require.Equal(t, obj.GroupVersionKind(), created.GroupVersionKind())
		raw, err := helper.NewDiscoveryClient().RESTClient().Get().
			AbsPath("apis", gvr.Group, gvr.Version, "namespaces", "default", gvr.Resource, name).
			Param("includeObject", "Object").
			SetHeader("Accept", "application/json;as=Table;v=v1;g=meta.k8s.io").
			DoRaw(ctx)
		require.NoError(t, err)
		var table metav1.Table
		require.NoError(t, json.Unmarshal(raw, &table))
		require.Len(t, table.Rows, 1)
		var row unstructured.Unstructured
		require.NoError(t, row.UnmarshalJSON(table.Rows[0].Object.Raw))
		require.Equal(t, obj.GroupVersionKind(), row.GroupVersionKind())

		obj.Object["spec"] = map[string]any{"title": "changed"}
		_, err = widgets.Apply(ctx, name, obj, second)
		require.Truef(t, apierrors.IsConflict(err), "got %v", err)
		created.Object["spec"] = map[string]any{"title": "updated"}
		_, err = widgets.Update(ctx, created, metav1.UpdateOptions{FieldManager: "writer"})
		require.NoError(t, err)
		_, err = widgets.Apply(ctx, name, obj, first)
		require.Truef(t, apierrors.IsConflict(err), "got %v", err)
		require.ErrorContains(t, err, "writer")
	})

	t.Run("pruned fields do not prevent tracking ordinary writes", func(t *testing.T) {
		const name = "apply-pruned"
		cleanup(t, name)
		obj, err := client.Create(ctx, newThing(name, map[string]any{"optional": "one", "legacy": true}), metav1.CreateOptions{FieldManager: "creator"})
		require.NoError(t, err)
		require.NotContains(t, obj.Object["spec"], "legacy")
		assertOwner := func(owner string) {
			t.Helper()
			_, err := client.Apply(ctx, name, newThing(name, map[string]any{"optional": "other"}), first)
			require.Truef(t, apierrors.IsConflict(err), "got %v", err)
			require.ErrorContains(t, err, owner)
		}
		assertOwner("creator")
		obj.Object["spec"] = map[string]any{"optional": "two", "legacy": true}
		_, err = client.Update(ctx, obj, metav1.UpdateOptions{FieldManager: "updater"})
		require.NoError(t, err)
		assertOwner("updater")
		_, err = client.Patch(ctx, name, types.MergePatchType, []byte(`{"spec":{"optional":"three","legacy":true}}`), metav1.PatchOptions{FieldManager: "patcher"})
		require.NoError(t, err)
		assertOwner("patcher")
	})

	t.Run("list map entries are independently owned and omitted entries are removed", func(t *testing.T) {
		const name = "apply-list-map"
		cleanup(t, name)
		_, err := client.Apply(ctx, name, newThing(name, map[string]any{"ports": []any{port("http", 80), port("metrics", 9090)}}), first)
		require.NoError(t, err)
		merged, err := client.Apply(ctx, name, newThing(name, map[string]any{"ports": []any{port("https", 443)}}), second)
		require.NoError(t, err)
		require.ElementsMatch(t, []any{port("http", 80), port("metrics", 9090), port("https", 443)}, merged.Object["spec"].(map[string]any)["ports"])
		updated, err := client.Apply(ctx, name, newThing(name, map[string]any{"ports": []any{port("http", 8080)}}), first)
		require.NoError(t, err)
		require.ElementsMatch(t, []any{port("http", 8080), port("https", 443)}, updated.Object["spec"].(map[string]any)["ports"])
		_, err = client.Apply(ctx, name, newThing(name, map[string]any{"ports": []any{port("http", 8888)}}), second)
		require.Truef(t, apierrors.IsConflict(err), "got %v", err)
		forced := second
		forced.Force = true
		updated, err = client.Apply(ctx, name, newThing(name, map[string]any{"ports": []any{port("http", 8888), port("https", 443)}}), forced)
		require.NoError(t, err)
		require.ElementsMatch(t, []any{port("http", 8888), port("https", 443)}, updated.Object["spec"].(map[string]any)["ports"])
		for _, entry := range updated.GetManagedFields() {
			var fields map[string]any
			require.NoError(t, json.Unmarshal(entry.FieldsV1.GetRawBytes(), &fields))
			require.Contains(t, fields["f:spec"].(map[string]any)["f:ports"], `k:{"name":"http"}`)
		}
	})

	t.Run("sets merge members while ordinary lists and atomic maps conflict", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			a, b     any
			conflict bool
		}{
			{"tags", []any{"a"}, []any{"b"}, false},
			{"atomicList", []any{"a"}, []any{"b"}, true},
			{"atomicMap", map[string]any{"a": "one"}, map[string]any{"b": "two"}, true},
			{"granularMap", map[string]any{"a": "one"}, map[string]any{"b": "two"}, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				name := "apply-topology-" + strings.ToLower(tc.name)
				cleanup(t, name)
				_, err := client.Apply(ctx, name, newThing(name, map[string]any{tc.name: tc.a}), first)
				require.NoError(t, err)
				result, err := client.Apply(ctx, name, newThing(name, map[string]any{tc.name: tc.b}), second)
				if tc.conflict {
					require.Truef(t, apierrors.IsConflict(err), "got %v", err)
					force := second
					force.Force = true
					result, err = client.Apply(ctx, name, newThing(name, map[string]any{tc.name: tc.b}), force)
					require.NoError(t, err)
					require.Equal(t, tc.b, result.Object["spec"].(map[string]any)[tc.name])
				} else {
					require.NoError(t, err)
					if tc.name == "tags" {
						require.ElementsMatch(t, []any{"a", "b"}, result.Object["spec"].(map[string]any)[tc.name])
					} else {
						require.Equal(t, map[string]any{"a": "one", "b": "two"}, result.Object["spec"].(map[string]any)[tc.name])
					}
					result, err = client.Apply(ctx, name, newThing(name, map[string]any{}), first)
					require.NoError(t, err)
					require.Equal(t, tc.b, result.Object["spec"].(map[string]any)[tc.name])
				}
			})
		}
	})

	t.Run("duplicate list keys and set members are rejected", func(t *testing.T) {
		for field, value := range map[string]any{"ports": []any{port("http", 80), port("http", 8080)}, "tags": []any{"a", "a"}} {
			name := "apply-duplicate-" + field
			_, err := client.Apply(ctx, name, newThing(name, map[string]any{field: value}), first)
			require.Error(t, err)
			_, err = client.Get(ctx, name, metav1.GetOptions{})
			require.True(t, apierrors.IsNotFound(err))
		}
	})

	t.Run("POST ownership uses the same list topology as apply", func(t *testing.T) {
		const name = "apply-after-post"
		cleanup(t, name)
		created, err := client.Create(ctx, newThing(name, map[string]any{"ports": []any{port("http", 80)}}), metav1.CreateOptions{FieldManager: "creator"})
		require.NoError(t, err)
		var fields map[string]any
		require.NoError(t, json.Unmarshal(created.GetManagedFields()[0].FieldsV1.GetRawBytes(), &fields))
		require.Contains(t, fields["f:spec"].(map[string]any)["f:ports"], `k:{"name":"http"}`)
		applied, err := client.Apply(ctx, name, newThing(name, map[string]any{"ports": []any{port("https", 443)}}), second)
		require.NoError(t, err)
		require.ElementsMatch(t, []any{port("http", 80), port("https", 443)}, applied.Object["spec"].(map[string]any)["ports"])
	})

	t.Run("defaulted and nullable values and preserved unknown objects survive apply", func(t *testing.T) {
		const name = "apply-defaults"
		cleanup(t, name)
		opaque := map[string]any{"anything": map[string]any{"nested": true}}
		embedded := map[string]any{"apiVersion": "example.com/v1", "kind": "Nested", "metadata": map[string]any{"name": "child"}, "spec": opaque}
		applied, err := client.Apply(ctx, name, newThing(name, map[string]any{"optional": nil, "nullable": nil, "opaque": opaque, "embedded": embedded}), first)
		require.NoError(t, err)
		values := applied.Object["spec"].(map[string]any)
		require.Equal(t, "standard", values["tier"])
		require.NotContains(t, values, "optional")
		require.Contains(t, values, "nullable")
		require.Nil(t, values["nullable"])
		require.Equal(t, opaque, values["opaque"])
		require.Equal(t, embedded, values["embedded"])
		_, err = client.Apply(ctx, name, newThing(name, map[string]any{"tier": "premium"}), second)
		require.NoError(t, err, "defaulting must not give the first manager ownership of tier")
	})

	t.Run("field ownership works across served versions", func(t *testing.T) {
		const name = "apply-versions"
		cleanup(t, name)
		_, err := client.Apply(ctx, name, newThing(name, map[string]any{"ports": []any{port("http", 80)}}), first)
		require.NoError(t, err)
		v2client := helper.GetResourceClient(apis.ResourceClientArgs{User: helper.Org1.Admin, Namespace: "default", GVR: schema.GroupVersionResource{Group: testAppGroup, Version: "v2", Resource: "things"}}).Resource
		obj := newThing(name, map[string]any{"ports": []any{port("https", 443)}})
		obj.SetAPIVersion(testAppGroup + "/v2")
		result, err := v2client.Apply(ctx, name, obj, second)
		require.NoError(t, err)
		require.ElementsMatch(t, []any{port("http", 80), port("https", 443)}, result.Object["spec"].(map[string]any)["ports"])
		obj.Object["spec"] = map[string]any{"ports": []any{port("http", 8080)}}
		_, err = v2client.Apply(ctx, name, obj, second)
		require.Truef(t, apierrors.IsConflict(err), "got %v", err)
	})

	t.Run("status list entries have independent ownership", func(t *testing.T) {
		const name = "apply-status-topology"
		cleanup(t, name)
		_, err := client.Apply(ctx, name, newThing(name, map[string]any{}), first)
		require.NoError(t, err)
		service := helper.GetResourceClient(apis.ResourceClientArgs{ServiceAccountToken: helper.Org1.AdminServiceAccountToken, Namespace: "default", GVR: schema.GroupVersionResource{Group: testAppGroup, Version: "v1", Resource: "things"}}).Resource
		condition := func(kind string) *unstructured.Unstructured {
			obj := newThing(name, nil)
			delete(obj.Object, "spec")
			obj.Object["status"] = map[string]any{"conditions": []any{map[string]any{"type": kind, "status": "True"}}}
			return obj
		}
		_, err = service.Apply(ctx, name, condition("Ready"), first, "status")
		require.NoError(t, err)
		result, err := service.Apply(ctx, name, condition("Healthy"), second, "status")
		require.NoError(t, err)
		conditions, _, err := unstructured.NestedSlice(result.Object, "status", "conditions")
		require.NoError(t, err)
		require.Len(t, conditions, 2)
	})
}
