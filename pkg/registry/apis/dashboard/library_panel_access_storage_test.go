package dashboard

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metainternalversion "k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	requestcontext "k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

func TestLibraryPanelSettingsPrecedence(t *testing.T) {
	type settings = map[string]any
	first, second, empty := settings{"value": int64(1)}, settings{"value": int64(2)}, settings{}
	object := func(spec, status settings) *dashv0.LibraryPanel {
		p := &dashv0.LibraryPanel{Status: &dashv0.LibraryPanelStatus{Warnings: []string{"keep"}}}
		if spec != nil {
			p.Spec.AdditionalProperties = &common.Unstructured{Object: spec}
		}
		p.Status.Missing.Object = status
		return p
	}
	for _, tc := range []struct {
		name                                   string
		oldSpec, oldStatus, spec, status, want settings
	}{
		{"legacy create", nil, nil, nil, first, first},
		{"status absent after spec-only storage", first, nil, nil, nil, first},
		{"old status wins over stale mirror", second, first, nil, nil, first},
		{"clear spec-only storage through status", first, nil, first, empty, empty},
		{"updated mirror wins over stale status", first, first, second, first, second},
		{"explicit empty mirror", first, first, empty, first, empty},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, after := object(tc.oldSpec, tc.oldStatus), object(tc.spec, tc.status)
			snapshot := before.DeepCopy()
			syncLibraryPanelSettings(after, before)
			require.Equal(t, snapshot, before)
			require.Equal(t, tc.want, after.Status.Missing.Object)
			require.NotNil(t, after.Spec.AdditionalProperties)
			require.Equal(t, tc.want, after.Spec.AdditionalProperties.Object)
			require.Equal(t, []string{"keep"}, after.Status.Warnings)
		})
	}
}

func TestLibraryPanelAccessStorageMaterializesAndAuthorizesUpdate(t *testing.T) {
	oldPanel := testLibraryPanel("panel-a", "source")
	backend := &recordingLibraryPanelStorage{object: oldPanel}

	var authorizedOld, authorizedNew runtime.Object
	var authorizedNamespace string
	storage := newLibraryPanelAccessStorage(
		backend,
		func(context.Context, runtime.Object, string, string) error { return nil },
		func(_ context.Context, oldObj, newObj runtime.Object, namespace string) error {
			authorizedOld = oldObj
			authorizedNew = newObj
			authorizedNamespace = namespace
			return nil
		},
		func(context.Context, string, string) error { return nil },
		func(context.Context, runtime.Object) error { return nil },
	)

	patchInfo := rest.DefaultUpdatedObjectInfo(nil, func(_ context.Context, _ runtime.Object, oldObj runtime.Object) (runtime.Object, error) {
		require.NotSame(t, oldPanel, oldObj, "PATCH must not mutate the authorization source object")
		updated := oldObj.(*unstructured.Unstructured)
		updated.SetAnnotations(map[string]string{utils.AnnoKeyFolder: "destination"})
		require.NoError(t, unstructured.SetNestedField(updated.Object, "patched", "spec", "description"))
		return updated, nil
	})

	ctx := requestcontext.WithNamespace(t.Context(), "stacks-1")
	updated, created, err := storage.Update(ctx, oldPanel.GetName(), patchInfo, nil, nil, false, &metav1.UpdateOptions{})
	require.NoError(t, err)
	require.False(t, created)
	require.True(t, backend.updateCalled)
	require.True(t, backend.lookupUsedServiceIdentity, "update lookup must not mistake a hidden panel for a missing panel")
	require.Same(t, oldPanel, authorizedOld)
	require.Equal(t, "source", authorizedOld.(*unstructured.Unstructured).GetAnnotations()[utils.AnnoKeyFolder])
	require.Equal(t, "destination", authorizedNew.(*unstructured.Unstructured).GetAnnotations()[utils.AnnoKeyFolder])
	require.Equal(t, "stacks-1", authorizedNamespace)
	description, found, err := unstructured.NestedString(updated.(*unstructured.Unstructured).Object, "spec", "description")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "patched", description)
}

func TestLibraryPanelAccessStorageRejectsDeniedWrites(t *testing.T) {
	panel := testLibraryPanel("panel-a", "general")
	backend := &recordingLibraryPanelStorage{object: panel}
	denied := apierrors.NewForbidden(
		schema.GroupResource{Group: "dashboard.grafana.app", Resource: "librarypanels"},
		panel.GetName(),
		errors.New("access denied"),
	)
	storage := newLibraryPanelAccessStorage(
		backend,
		func(_ context.Context, _ runtime.Object, verb, _ string) error {
			if verb == utils.VerbCreate || verb == utils.VerbDelete {
				return denied
			}
			return nil
		},
		func(context.Context, runtime.Object, runtime.Object, string) error { return denied },
		func(context.Context, string, string) error { return nil },
		func(context.Context, runtime.Object) error { return nil },
	)

	_, err := storage.Create(t.Context(), panel, nil, &metav1.CreateOptions{})
	require.ErrorIs(t, err, denied)

	_, _, err = storage.Update(t.Context(), panel.GetName(), rest.DefaultUpdatedObjectInfo(panel.DeepCopy()), nil, nil, false, &metav1.UpdateOptions{})
	require.ErrorIs(t, err, denied)
	require.False(t, backend.updateCalled)

	_, _, err = storage.Delete(t.Context(), panel.GetName(), nil, &metav1.DeleteOptions{})
	require.ErrorIs(t, err, denied)
	require.False(t, backend.deleteCalled)
}

func TestLibraryPanelAccessStorageRejectsConnectedDelete(t *testing.T) {
	panel := testLibraryPanel("panel-a", "general")
	backend := &recordingLibraryPanelStorage{object: panel}
	connected := apierrors.NewForbidden(
		schema.GroupResource{Group: "dashboard.grafana.app", Resource: "librarypanels"},
		panel.GetName(),
		errors.New("the library element has connections"),
	)
	var validatedName, validatedNamespace string
	storage := newLibraryPanelAccessStorage(
		backend,
		func(context.Context, runtime.Object, string, string) error { return nil },
		func(context.Context, runtime.Object, runtime.Object, string) error { return nil },
		func(_ context.Context, name, namespace string) error {
			validatedName = name
			validatedNamespace = namespace
			return connected
		},
		func(context.Context, runtime.Object) error { return nil },
	)

	ctx := requestcontext.WithNamespace(t.Context(), "stacks-1")
	_, _, err := storage.Delete(ctx, panel.GetName(), nil, &metav1.DeleteOptions{})
	require.ErrorIs(t, err, connected)
	require.Equal(t, panel.GetName(), validatedName)
	require.Equal(t, "stacks-1", validatedNamespace)
	require.False(t, backend.deleteCalled)
}

func TestLibraryPanelAccessStorageDeleteLookupDoesNotRequireCallerReadAccess(t *testing.T) {
	panel := testLibraryPanel("panel-a", "general")
	backend := &deleteOnlyLibraryPanelStorage{
		recordingLibraryPanelStorage: &recordingLibraryPanelStorage{object: panel},
	}
	var authorizeUsedCaller bool
	storage := newLibraryPanelAccessStorage(
		backend,
		func(ctx context.Context, obj runtime.Object, verb, namespace string) error {
			authorizeUsedCaller = !identity.IsServiceIdentity(ctx)
			require.Same(t, panel, obj)
			require.Equal(t, utils.VerbDelete, verb)
			require.Equal(t, "stacks-1", namespace)
			return nil
		},
		func(context.Context, runtime.Object, runtime.Object, string) error { return nil },
		func(context.Context, string, string) error { return nil },
		func(context.Context, runtime.Object) error { return nil },
	)

	ctx := requestcontext.WithNamespace(t.Context(), "stacks-1")
	ctx = identity.WithRequester(ctx, &identity.StaticRequester{OrgID: 1})
	_, deleted, err := storage.Delete(ctx, panel.GetName(), nil, &metav1.DeleteOptions{})
	require.NoError(t, err)
	require.True(t, deleted)
	require.True(t, backend.lookupUsedServiceIdentity)
	require.True(t, authorizeUsedCaller)
	require.True(t, backend.deleteCalled)
}

func TestLibraryPanelAccessStorageValidatesDestinationFolder(t *testing.T) {
	oldPanel := testLibraryPanel("panel-a", "source")
	backend := &recordingLibraryPanelStorage{object: oldPanel}
	folderErr := apierrors.NewNotFound(schema.GroupResource{Group: "folder.grafana.app", Resource: "folders"}, "missing")
	validated := 0
	storage := newLibraryPanelAccessStorage(
		backend,
		func(context.Context, runtime.Object, string, string) error { return nil },
		func(context.Context, runtime.Object, runtime.Object, string) error { return nil },
		func(context.Context, string, string) error { return nil },
		func(_ context.Context, obj runtime.Object) error {
			validated++
			_, folder, err := libraryPanelAuthorizationTarget(obj)
			require.NoError(t, err)
			if folder == "missing" {
				return folderErr
			}
			return nil
		},
	)

	_, err := storage.Create(t.Context(), testLibraryPanel("new-panel", "missing"), nil, &metav1.CreateOptions{})
	require.ErrorIs(t, err, folderErr)

	patchInfo := rest.DefaultUpdatedObjectInfo(testLibraryPanel("panel-a", "missing"))
	_, _, err = storage.Update(t.Context(), oldPanel.GetName(), patchInfo, nil, nil, false, &metav1.UpdateOptions{})
	require.ErrorIs(t, err, folderErr)
	require.Equal(t, 2, validated)
	require.False(t, backend.updateCalled)
}

func TestLibraryPanelAccessStoragePreservesWatchSupport(t *testing.T) {
	expected := watch.NewFake()
	backend := &watchableLibraryPanelStorage{
		nonWatchableLibraryPanelStorage: &nonWatchableLibraryPanelStorage{},
		watcher:                         expected,
	}
	storage := newLibraryPanelAccessStorage(
		backend,
		func(context.Context, runtime.Object, string, string) error { return nil },
		func(context.Context, runtime.Object, runtime.Object, string) error { return nil },
		func(context.Context, string, string) error { return nil },
		func(context.Context, runtime.Object) error { return nil },
	)

	watcher, ok := storage.(rest.Watcher)
	require.True(t, ok)
	actual, err := watcher.Watch(t.Context(), &metainternalversion.ListOptions{})
	require.NoError(t, err)
	require.Same(t, expected, actual)
}

func TestLibraryPanelAccessStorageDoesNotAdvertiseWatchWhenSelectedStorageCannotWatch(t *testing.T) {
	storage := newLibraryPanelAccessStorage(
		&nonWatchableLibraryPanelStorage{},
		func(context.Context, runtime.Object, string, string) error { return nil },
		func(context.Context, runtime.Object, runtime.Object, string) error { return nil },
		func(context.Context, string, string) error { return nil },
		func(context.Context, runtime.Object) error { return nil },
	)

	_, ok := storage.(rest.Watcher)
	require.False(t, ok)
	_, ok = storage.(rest.CollectionDeleter)
	require.False(t, ok)
}

func TestLibraryPanelAccessStorageDoesNotAdvertiseUnprotectedDeleteCollection(t *testing.T) {
	storage := newLibraryPanelAccessStorage(
		&collectionDeletingLibraryPanelStorage{nonWatchableLibraryPanelStorage: &nonWatchableLibraryPanelStorage{}},
		func(context.Context, runtime.Object, string, string) error { return nil },
		func(context.Context, runtime.Object, runtime.Object, string) error { return nil },
		func(context.Context, string, string) error { return nil },
		func(context.Context, runtime.Object) error { return nil },
	)

	_, ok := storage.(rest.CollectionDeleter)
	require.False(t, ok)
}

func TestLibraryPanelAccessStorageAuthorizesCreateOnUpdate(t *testing.T) {
	panel := testLibraryPanel("new-panel", "destination")
	backend := &createOnUpdateLibraryPanelStorage{recordingLibraryPanelStorage: &recordingLibraryPanelStorage{}}
	var authorizedVerb, authorizedNamespace string
	validated := false
	storage := newLibraryPanelAccessStorage(
		backend,
		func(_ context.Context, _ runtime.Object, verb, namespace string) error {
			authorizedVerb, authorizedNamespace = verb, namespace
			return nil
		},
		func(context.Context, runtime.Object, runtime.Object, string) error {
			t.Fatal("missing-object update must not use update authorization")
			return nil
		},
		func(context.Context, string, string) error { return nil },
		func(_ context.Context, obj runtime.Object) error {
			validated = true
			_, folder, err := libraryPanelAuthorizationTarget(obj)
			require.NoError(t, err)
			require.Equal(t, "destination", folder)
			return nil
		},
	)

	ctx := requestcontext.WithNamespace(t.Context(), "stacks-1")
	_, created, err := storage.Update(ctx, panel.GetName(), rest.DefaultUpdatedObjectInfo(panel), nil, nil, false, &metav1.UpdateOptions{})
	require.NoError(t, err)
	require.True(t, created)
	require.True(t, backend.updateCalled)
	require.True(t, validated)
	require.Equal(t, utils.VerbCreate, authorizedVerb)
	require.Equal(t, "stacks-1", authorizedNamespace)
}

func TestLibraryPanelAccessStorageRejectsDeniedCreateOnUpdate(t *testing.T) {
	panel := testLibraryPanel("new-panel", "general")
	backend := &createOnUpdateLibraryPanelStorage{recordingLibraryPanelStorage: &recordingLibraryPanelStorage{}}
	denied := apierrors.NewForbidden(schema.GroupResource{Group: "dashboard.grafana.app", Resource: "librarypanels"}, panel.GetName(), errors.New("access denied"))
	storage := newLibraryPanelAccessStorage(
		backend,
		func(_ context.Context, _ runtime.Object, verb, _ string) error {
			require.Equal(t, utils.VerbCreate, verb)
			return denied
		},
		func(context.Context, runtime.Object, runtime.Object, string) error { return nil },
		func(context.Context, string, string) error { return nil },
		func(context.Context, runtime.Object) error { return nil },
	)

	_, _, err := storage.Update(t.Context(), panel.GetName(), rest.DefaultUpdatedObjectInfo(panel), nil, nil, false, &metav1.UpdateOptions{})
	require.ErrorIs(t, err, denied)
	require.False(t, backend.updateCalled)
}

func TestLibraryPanelAccessStorageCreateOnUpdateRetriesWhenPanelAppears(t *testing.T) {
	panel := testLibraryPanel("new-panel", "general")
	backend := &racingCreateOnUpdateLibraryPanelStorage{
		createOnUpdateLibraryPanelStorage: &createOnUpdateLibraryPanelStorage{recordingLibraryPanelStorage: &recordingLibraryPanelStorage{}},
	}
	storage := newLibraryPanelAccessStorage(
		backend,
		func(context.Context, runtime.Object, string, string) error { return nil },
		func(context.Context, runtime.Object, runtime.Object, string) error {
			t.Fatal("a racing update must be retried before update authorization")
			return nil
		},
		func(context.Context, string, string) error { return nil },
		func(context.Context, runtime.Object) error { return nil },
	)

	_, _, err := storage.Update(t.Context(), panel.GetName(), rest.DefaultUpdatedObjectInfo(panel), nil, nil, false, &metav1.UpdateOptions{})
	require.True(t, apierrors.IsConflict(err), "a racing create must not become an unauthorized update: %v", err)
}

type recordingLibraryPanelStorage struct {
	rest.StandardStorage
	object                    runtime.Object
	updateCalled              bool
	deleteCalled              bool
	lookupUsedServiceIdentity bool
}

type nonWatchableLibraryPanelStorage struct {
	libraryPanelStorage
}

type watchableLibraryPanelStorage struct {
	*nonWatchableLibraryPanelStorage
	watcher watch.Interface
}

type collectionDeletingLibraryPanelStorage struct {
	*nonWatchableLibraryPanelStorage
}

type createOnUpdateLibraryPanelStorage struct {
	*recordingLibraryPanelStorage
}

type racingCreateOnUpdateLibraryPanelStorage struct {
	*createOnUpdateLibraryPanelStorage
}

func (s *createOnUpdateLibraryPanelStorage) New() runtime.Object {
	return &unstructured.Unstructured{}
}

func (s *createOnUpdateLibraryPanelStorage) Get(context.Context, string, *metav1.GetOptions) (runtime.Object, error) {
	return nil, apierrors.NewNotFound(schema.GroupResource{Group: "dashboard.grafana.app", Resource: "librarypanels"}, "new-panel")
}

func (s *createOnUpdateLibraryPanelStorage) Update(ctx context.Context, _ string, objInfo rest.UpdatedObjectInfo, _ rest.ValidateObjectFunc, _ rest.ValidateObjectUpdateFunc, _ bool, _ *metav1.UpdateOptions) (runtime.Object, bool, error) {
	s.updateCalled = true
	obj, err := objInfo.UpdatedObject(ctx, s.New())
	return obj, true, err
}

func (s *racingCreateOnUpdateLibraryPanelStorage) Update(ctx context.Context, _ string, objInfo rest.UpdatedObjectInfo, _ rest.ValidateObjectFunc, _ rest.ValidateObjectUpdateFunc, _ bool, _ *metav1.UpdateOptions) (runtime.Object, bool, error) {
	existing := testLibraryPanel("new-panel", "general")
	existing.SetResourceVersion("2")
	obj, err := objInfo.UpdatedObject(ctx, existing)
	return obj, false, err
}

type deleteOnlyLibraryPanelStorage struct {
	*recordingLibraryPanelStorage
	lookupUsedServiceIdentity bool
}

func (s *collectionDeletingLibraryPanelStorage) DeleteCollection(context.Context, rest.ValidateObjectFunc, *metav1.DeleteOptions, *metainternalversion.ListOptions) (runtime.Object, error) {
	return nil, nil
}

func (s *watchableLibraryPanelStorage) Watch(context.Context, *metainternalversion.ListOptions) (watch.Interface, error) {
	return s.watcher, nil
}

func (s *deleteOnlyLibraryPanelStorage) Get(ctx context.Context, _ string, _ *metav1.GetOptions) (runtime.Object, error) {
	s.lookupUsedServiceIdentity = identity.IsServiceIdentity(ctx)
	if !s.lookupUsedServiceIdentity {
		return nil, apierrors.NewNotFound(schema.GroupResource{Group: "dashboard.grafana.app", Resource: "librarypanels"}, "panel-a")
	}
	return s.object, nil
}

func (s *recordingLibraryPanelStorage) Get(ctx context.Context, _ string, _ *metav1.GetOptions) (runtime.Object, error) {
	s.lookupUsedServiceIdentity = identity.IsServiceIdentity(ctx)
	return s.object, nil
}

func (s *recordingLibraryPanelStorage) Update(ctx context.Context, _ string, objInfo rest.UpdatedObjectInfo, _ rest.ValidateObjectFunc, _ rest.ValidateObjectUpdateFunc, _ bool, _ *metav1.UpdateOptions) (runtime.Object, bool, error) {
	s.updateCalled = true
	updated, err := objInfo.UpdatedObject(ctx, s.object)
	return updated, false, err
}

func (s *recordingLibraryPanelStorage) Delete(context.Context, string, rest.ValidateObjectFunc, *metav1.DeleteOptions) (runtime.Object, bool, error) {
	s.deleteCalled = true
	return nil, true, nil
}

func testLibraryPanel(name, folder string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "dashboard.grafana.app/v0alpha1",
		"kind":       "LibraryPanel",
		"metadata": map[string]interface{}{
			"name": name,
			"annotations": map[string]interface{}{
				utils.AnnoKeyFolder: folder,
			},
		},
		"spec": map[string]interface{}{
			"type":        "text",
			"title":       "Panel",
			"panelTitle":  "Panel",
			"options":     map[string]interface{}{},
			"fieldConfig": map[string]interface{}{},
		},
	}}
}
