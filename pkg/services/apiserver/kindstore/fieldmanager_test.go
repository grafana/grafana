package kindstore

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func newTestResource() *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "test-app/v0alpha1",
		"kind":       "TestKind",
		"metadata": map[string]any{
			"generateName": "x",
			"namespace":    "default",
			"annotations":  map[string]any{"grafana.app/folder": "dfwba49521a80b"},
		},
		"spec":   map[string]any{"title": "title", "description": "description"},
		"status": map[string]any{"state": "imported"},
	}}
}

// Direct storage creates bypass the API handler's field manager.
func TestStoreTrackManagedFields(t *testing.T) {
	obj := testStore(false, true).
		trackManagedFields(newTestResource(), &metav1.CreateOptions{FieldManager: "test-manager"})

	entries := obj.(*unstructured.Unstructured).GetManagedFields()
	require.Len(t, entries, 1, "the create is tracked as one entry")
	require.Equal(t, "test-manager", entries[0].Manager)
	require.Equal(t, metav1.ManagedFieldsOperationUpdate, entries[0].Operation)
	require.Equal(t, "test-app/v0alpha1", entries[0].APIVersion)

	var fields map[string]any
	require.NoError(t, json.Unmarshal(entries[0].FieldsV1.GetRawBytes(), &fields))
	require.Contains(t, fields, "f:spec")
	require.Contains(t, fields, "f:metadata")
	require.NotContains(t, fields, "f:status", "the status subresource is not owned by a create")
}

func TestStoreTrackManagedFieldsWithoutStatusSubresource(t *testing.T) {
	obj := testStore(false, false).
		trackManagedFields(newTestResource(), &metav1.CreateOptions{FieldManager: "test-manager"})

	var fields map[string]any
	require.NoError(t, json.Unmarshal(obj.(*unstructured.Unstructured).GetManagedFields()[0].FieldsV1.GetRawBytes(), &fields))
	require.Contains(t, fields, "f:status", "without the subresource, status is ordinary payload")
}

// Only requests made through a client that names itself carry a field manager;
// the generic handler falls back to the user agent, which storage cannot see.
func TestStoreTrackManagedFieldsUnnamedManager(t *testing.T) {
	obj := testStore(false, true).trackManagedFields(newTestResource(), &metav1.CreateOptions{})
	entries := obj.(*unstructured.Unstructured).GetManagedFields()
	require.Len(t, entries, 1)
	require.Equal(t, defaultFieldManager, entries[0].Manager)
}

func TestUnstructuredCreator(t *testing.T) {
	gvk := schema.GroupVersionKind{Group: "test-app", Version: "v0alpha1", Kind: "TestKind"}
	obj, err := unstructuredCreator{}.New(gvk)
	require.NoError(t, err)
	// The kind is the whole point: the scheme's creator leaves it empty, and an
	// unstructured object without one cannot be converted to any version.
	require.Equal(t, gvk, obj.GetObjectKind().GroupVersionKind())
}

func TestUnstructuredConvertor(t *testing.T) {
	gvk := schema.GroupVersionKind{Group: "test-app", Version: "v0alpha1", Kind: "TestKind"}
	in := newTestResource()

	t.Run("stamps the target version on a copy", func(t *testing.T) {
		out, err := unstructuredConvertor{}.ConvertToVersion(in, schema.GroupVersion{Group: "test-app", Version: "v1beta1"})
		require.NoError(t, err)
		require.Equal(t, gvk, in.GroupVersionKind(), "the submitted object is left alone")
		require.Equal(t, schema.GroupVersionKind{Group: "test-app", Version: "v1beta1", Kind: "TestKind"},
			out.(*unstructured.Unstructured).GroupVersionKind())
	})

	t.Run("rejects another group", func(t *testing.T) {
		_, err := unstructuredConvertor{}.ConvertToVersion(in, schema.GroupVersion{Group: "other-app", Version: "v0alpha1"})
		require.Error(t, err)
	})
}

func TestStorePreservesHandlerManagedFields(t *testing.T) {
	s := testStore(false, true)
	obj := newTestResource()
	obj.SetManagedFields([]metav1.ManagedFieldsEntry{{
		Manager: "http-user-agent", Operation: metav1.ManagedFieldsOperationUpdate,
		APIVersion: obj.GetAPIVersion(), FieldsType: "FieldsV1",
		FieldsV1: metav1.NewFieldsV1(`{"f:spec":{"f:title":{}}}`),
	}})
	tracked := s.trackManagedFields(obj.DeepCopy(), &metav1.CreateOptions{})
	require.Equal(t, obj, tracked, "the store must not replace the handler's manager or schema-aware field paths")
}

func TestFieldManagerPrunesWritesAndLegacyObjectsButNotApplyPatches(t *testing.T) {
	s, err := structuralFor(t, `{"TestKind":{"type":"object","properties":{
		"spec":{"type":"object","properties":{"title":{"type":"string"}}}
	}}}`)
	require.NoError(t, err)
	models, err := s.ManagedFieldsModels()
	require.NoError(t, err)
	s.fieldManager, err = s.newFieldManager(models)
	require.NoError(t, err)

	created := s.trackManagedFields(newTestResource(), &metav1.CreateOptions{FieldManager: "writer"})
	entries := created.(*unstructured.Unstructured).GetManagedFields()
	require.Len(t, entries, 1)
	require.Equal(t, "writer", entries[0].Manager)
	require.Contains(t, entries[0].FieldsV1.String(), "f:title")
	require.NotContains(t, entries[0].FieldsV1.String(), "f:description")

	live := newTestResource()
	patch := live.DeepCopy()
	delete(patch.Object, "status")
	_, err = s.fieldManager.Apply(live.DeepCopy(), patch, "second", true)
	require.ErrorContains(t, err, ".spec.description")
	patch.Object["spec"] = map[string]any{"title": "changed"}
	applied, err := s.fieldManager.Apply(live, patch, "second", true)
	require.NoError(t, err)
	require.Equal(t, patch.Object["spec"], applied.(*unstructured.Unstructured).Object["spec"])
	require.Contains(t, live.Object["spec"], "description")
}
