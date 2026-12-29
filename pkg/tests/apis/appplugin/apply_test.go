package appplugin

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"

	"github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationPluginManifestServerSideApply(t *testing.T) {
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

	t.Run("reapply is idempotent and omitted owned fields are removed", func(t *testing.T) {
		const name = "apply-repeated"
		obj := newThing(name, map[string]any{"foo": "bar", "count": int64(2)})
		opts := metav1.ApplyOptions{FieldManager: "owner"}
		created, err := client.Apply(ctx, name, obj, opts)
		require.NoError(t, err)
		t.Cleanup(func() { _ = client.Delete(context.WithoutCancel(ctx), name, metav1.DeleteOptions{}) })

		repeated, err := client.Apply(ctx, name, obj, opts)
		require.NoError(t, err)
		require.Equal(t, created.GetUID(), repeated.GetUID())
		require.Equal(t, created.GetGeneration(), repeated.GetGeneration())
		require.Equal(t, created.GetManagedFields(), repeated.GetManagedFields())

		next := newThing(name, map[string]any{"foo": "changed"})
		updated, err := client.Apply(ctx, name, next, opts)
		require.NoError(t, err)
		require.Equal(t, created.GetUID(), updated.GetUID())
		require.Greater(t, updated.GetGeneration(), created.GetGeneration())
		stored, err := client.Get(ctx, name, metav1.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, next.Object["spec"], stored.Object["spec"])
	})

	t.Run("managers share equal values and own independent fields", func(t *testing.T) {
		const name = "apply-ownership"
		first := metav1.ApplyOptions{FieldManager: "first"}
		second := metav1.ApplyOptions{FieldManager: "second"}
		_, err := client.Apply(ctx, name, newThing(name, map[string]any{"foo": "shared"}), first)
		require.NoError(t, err)
		t.Cleanup(func() { _ = client.Delete(context.WithoutCancel(ctx), name, metav1.DeleteOptions{}) })

		shared, err := client.Apply(ctx, name, newThing(name, map[string]any{"foo": "shared", "count": int64(2)}), second)
		require.NoError(t, err)
		require.Len(t, shared.GetManagedFields(), 2)
		_, err = client.Apply(ctx, name, newThing(name, map[string]any{"foo": "changed"}), first)
		require.Truef(t, apierrors.IsConflict(err), "expected shared ownership conflict: %v", err)
		stored, err := client.Get(ctx, name, metav1.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, shared.Object, stored.Object, "a rejected apply must not change the object or ownership")

		first.Force = true
		forced, err := client.Apply(ctx, name, newThing(name, map[string]any{"foo": "changed"}), first)
		require.NoError(t, err)
		require.Equal(t, map[string]any{"foo": "changed", "count": int64(2)}, forced.Object["spec"])
		_, err = client.Apply(ctx, name, newThing(name, map[string]any{"foo": "shared"}), second)
		require.Truef(t, apierrors.IsConflict(err), "force must transfer ownership: %v", err)

		updated, err := client.Apply(ctx, name, newThing(name, map[string]any{"count": int64(3)}), second)
		require.NoError(t, err)
		require.Equal(t, map[string]any{"foo": "changed", "count": int64(3)}, updated.Object["spec"])
	})

	t.Run("dry run update does not persist values or transfer ownership", func(t *testing.T) {
		const name = "apply-dry-update"
		original, err := client.Apply(ctx, name, newThing(name, map[string]any{"foo": "original"}), metav1.ApplyOptions{FieldManager: "owner"})
		require.NoError(t, err)
		t.Cleanup(func() { _ = client.Delete(context.WithoutCancel(ctx), name, metav1.DeleteOptions{}) })
		changed := newThing(name, map[string]any{"foo": "preview"})
		opts := metav1.ApplyOptions{FieldManager: "previewer", DryRun: []string{metav1.DryRunAll}}
		_, err = client.Apply(ctx, name, changed, opts)
		require.Truef(t, apierrors.IsConflict(err), "dry run must still check ownership: %v", err)
		opts.Force = true
		preview, err := client.Apply(ctx, name, changed, opts)
		require.NoError(t, err)
		require.Equal(t, changed.Object["spec"], preview.Object["spec"])
		stored, err := client.Get(ctx, name, metav1.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, original.Object, stored.Object)
		opts.DryRun = nil
		opts.Force = false
		_, err = client.Apply(ctx, name, changed, opts)
		require.Truef(t, apierrors.IsConflict(err), "dry run must not transfer ownership: %v", err)
	})

	t.Run("invalid creates and updates leave storage unchanged", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			spec map[string]any
		}{
			{name: "missing-required", spec: map[string]any{"count": int64(1)}},
			{name: "wrong-type", spec: map[string]any{"foo": int64(1)}},
			{name: "unknown-field", spec: map[string]any{"foo": "bar", "unknown": true}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				name := "apply-invalid-" + tc.name
				opts := metav1.ApplyOptions{FieldManager: "owner"}
				_, err := client.Apply(ctx, name, newThing(name, tc.spec), opts)
				require.Error(t, err)
				require.Contains(t, err.Error(), "spec", "schema failure: %v", err)
				_, err = client.Get(ctx, name, metav1.GetOptions{})
				require.Truef(t, apierrors.IsNotFound(err), "invalid create must not persist: %v", err)
				original, err := client.Apply(ctx, name, newThing(name, map[string]any{"foo": "original"}), opts)
				require.NoError(t, err)
				t.Cleanup(func() { _ = client.Delete(context.WithoutCancel(ctx), name, metav1.DeleteOptions{}) })
				_, err = client.Apply(ctx, name, newThing(name, tc.spec), opts)
				require.Error(t, err)
				require.Contains(t, err.Error(), "spec", "schema failure: %v", err)
				stored, err := client.Get(ctx, name, metav1.GetOptions{})
				require.NoError(t, err)
				require.Equal(t, original.Object, stored.Object)
			})
		}
	})

	t.Run("apply respects update ownership and resource version preconditions", func(t *testing.T) {
		const name = "apply-preconditions"
		created, err := client.Create(ctx, newThing(name, map[string]any{"foo": "created"}), metav1.CreateOptions{FieldManager: "creator"})
		require.NoError(t, err)
		t.Cleanup(func() { _ = client.Delete(context.WithoutCancel(ctx), name, metav1.DeleteOptions{}) })
		opts := metav1.ApplyOptions{FieldManager: "applier"}
		obj := newThing(name, map[string]any{"foo": "applied"})
		_, err = client.Apply(ctx, name, obj, opts)
		require.Truef(t, apierrors.IsConflict(err), "apply must respect ownership from POST: %v", err)
		opts.Force = true
		obj.SetResourceVersion(created.GetResourceVersion())
		updated, err := client.Apply(ctx, name, obj, opts)
		require.NoError(t, err)
		require.Equal(t, created.GetUID(), updated.GetUID())
		obj.Object["spec"] = map[string]any{"foo": "stale"}
		_, err = client.Apply(ctx, name, obj, opts)
		require.Truef(t, apierrors.IsConflict(err), "force must not bypass stale resourceVersion: %v", err)
		obj.SetResourceVersion("")
		obj.SetUID("wrong-uid")
		_, err = client.Apply(ctx, name, obj, opts)
		require.Truef(t, apierrors.IsInvalid(err), "force must not change an immutable UID: %v", err)
		require.Contains(t, err.Error(), "metadata.uid")
		stored, err := client.Get(ctx, name, metav1.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, updated.Object, stored.Object)
	})

	t.Run("YAML apply requires a field manager", func(t *testing.T) {
		const name = "apply-yaml"
		body := []byte("apiVersion: " + thingAPIVersion + "\nkind: Thing\nmetadata:\n  name: " + name + "\nspec:\n  foo: yaml\n")
		_, err := client.Patch(ctx, name, types.ApplyYAMLPatchType, body, metav1.PatchOptions{})
		require.Truef(t, apierrors.IsInvalid(err), "missing manager: %v", err)
		require.Contains(t, err.Error(), "fieldManager")
		_, err = client.Get(ctx, name, metav1.GetOptions{})
		require.Truef(t, apierrors.IsNotFound(err), "got %v", err)
		applied, err := client.Patch(ctx, name, types.ApplyYAMLPatchType, body, metav1.PatchOptions{FieldManager: "yaml-manager"})
		require.NoError(t, err)
		t.Cleanup(func() { _ = client.Delete(context.WithoutCancel(ctx), name, metav1.DeleteOptions{}) })
		require.Equal(t, "Thing", applied.GetKind())
		require.Equal(t, map[string]any{"foo": "yaml"}, applied.Object["spec"])
	})

	t.Run("status apply has independent ownership and cannot change spec", func(t *testing.T) {
		const name = "apply-status"
		serviceClient := helper.GetResourceClient(apis.ResourceClientArgs{
			ServiceAccountToken: helper.Org1.AdminServiceAccountToken,
			Namespace:           "default",
			GVR:                 schema.GroupVersionResource{Group: testAppGroup, Version: "v1", Resource: "things"},
		}).Resource
		obj := newThing(name, map[string]any{"foo": "original"})
		obj.Object["status"] = map[string]any{"state": "ignored"}
		opts := metav1.ApplyOptions{FieldManager: "owner"}
		created, err := client.Apply(ctx, name, obj, opts)
		require.NoError(t, err)
		t.Cleanup(func() { _ = client.Delete(context.WithoutCancel(ctx), name, metav1.DeleteOptions{}) })
		require.NotContains(t, created.Object, "status")

		status := newThing(name, map[string]any{"foo": "ignored"})
		status.Object["status"] = map[string]any{"state": "ready"}
		_, err = client.Apply(ctx, name, status, opts, "status")
		require.Truef(t, apierrors.IsForbidden(err), "users cannot write status: %v", err)
		updated, err := serviceClient.Apply(ctx, name, status, opts, "status")
		require.NoError(t, err)
		require.Equal(t, created.Object["spec"], updated.Object["spec"])
		require.Equal(t, created.GetGeneration(), updated.GetGeneration())
		require.Equal(t, status.Object["status"], updated.Object["status"])
		require.Len(t, updated.GetManagedFields(), 2)
		for _, fields := range updated.GetManagedFields() {
			require.Equal(t, metav1.ManagedFieldsOperationApply, fields.Operation)
			if fields.Subresource == "status" {
				require.Contains(t, fields.FieldsV1.GetRawString(), "f:status")
				require.NotContains(t, fields.FieldsV1.GetRawString(), "f:spec")
			} else {
				require.Contains(t, fields.FieldsV1.GetRawString(), "f:spec")
				require.NotContains(t, fields.FieldsV1.GetRawString(), "f:status")
			}
		}

		status.Object["status"] = map[string]any{"state": "changed"}
		other := metav1.ApplyOptions{FieldManager: "other-controller"}
		_, err = serviceClient.Apply(ctx, name, status, other, "status")
		require.Truef(t, apierrors.IsConflict(err), "status ownership conflict: %v", err)
		other.Force = true
		_, err = serviceClient.Apply(ctx, name, status, other, "status")
		require.NoError(t, err)

		obj.Object["spec"] = map[string]any{"foo": "updated"}
		_, err = client.Apply(ctx, name, obj, opts)
		require.NoError(t, err)
		stored, err := client.Get(ctx, name, metav1.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, obj.Object["spec"], stored.Object["spec"])
		require.Equal(t, status.Object["status"], stored.Object["status"])

		missing := newThing("apply-status-missing", nil)
		delete(missing.Object, "spec")
		missing.Object["status"] = map[string]any{"state": "ready"}
		_, err = serviceClient.Apply(ctx, missing.GetName(), missing, opts, "status")
		require.Truef(t, apierrors.IsNotFound(err), "status apply must not create a resource: %v", err)
	})
}
