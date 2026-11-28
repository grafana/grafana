package appsettings

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/strategicpatch"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"

	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
)

// emptySettingsStore is unified storage before the settings are first written.
type emptySettingsStore struct {
	grafanarest.Storage
	stored  *apppluginV0.Settings
	created *metav1.CreateOptions
}

func (s *emptySettingsStore) Get(_ context.Context, name string, _ *metav1.GetOptions) (runtime.Object, error) {
	if s.stored == nil {
		return nil, apierrors.NewNotFound(apppluginV0.SettingsResourceInfo.GroupResource(), name)
	}
	return s.stored.DeepCopy(), nil
}

func (s *emptySettingsStore) List(context.Context, *internalversion.ListOptions) (runtime.Object, error) {
	list := &apppluginV0.SettingsList{ListMeta: metav1.ListMeta{ResourceVersion: "42"}}
	if s.stored != nil {
		list.Items = append(list.Items, *s.stored)
	}
	return list, nil
}

func (s *emptySettingsStore) Create(ctx context.Context, obj runtime.Object, createValidation rest.ValidateObjectFunc, opts *metav1.CreateOptions) (runtime.Object, error) {
	if createValidation != nil {
		if err := createValidation(ctx, obj); err != nil {
			return nil, err
		}
	}
	settings := obj.(*apppluginV0.Settings)
	if settings.ResourceVersion != "" || settings.UID != "" {
		return nil, apierrors.NewBadRequest("resourceVersion and uid must not be set on create")
	}
	settings.UID, settings.ResourceVersion = "unified-uid", "1"
	s.stored, s.created = settings, opts
	return settings.DeepCopy(), nil
}

func (s *emptySettingsStore) Update(ctx context.Context, _ string, objInfo rest.UpdatedObjectInfo, _ rest.ValidateObjectFunc, _ rest.ValidateObjectUpdateFunc, _ bool, _ *metav1.UpdateOptions) (runtime.Object, bool, error) {
	obj, err := objInfo.UpdatedObject(ctx, s.stored.DeepCopy())
	if err != nil {
		return nil, false, err
	}
	s.stored = obj.(*apppluginV0.Settings)
	return obj, false, nil
}

// watchingStore is unified storage with the interfaces beyond grafanarest.Storage.
type watchingStore struct {
	*emptySettingsStore
	rest.CollectionDeleter
	rest.ResetFieldsStrategy
	rest.StorageVersionProvider
}

func (watchingStore) Watch(context.Context, *internalversion.ListOptions) (watch.Interface, error) {
	return watch.NewEmptyWatch(), nil
}

// patchInfo applies a merge patch to the current object, as the API server's
// patcher does once the current object has a UID.
type patchInfo struct{ patch string }

func (p patchInfo) Preconditions() *metav1.Preconditions { return nil }

func (p patchInfo) UpdatedObject(_ context.Context, old runtime.Object) (runtime.Object, error) {
	if old.(*apppluginV0.Settings).UID == "" {
		return nil, apierrors.NewNotFound(apppluginV0.SettingsResourceInfo.GroupResource(), "instance")
	}
	current, err := json.Marshal(old)
	if err != nil {
		return nil, err
	}
	patched, err := strategicpatch.StrategicMergePatch(current, []byte(p.patch), &apppluginV0.Settings{})
	if err != nil {
		return nil, err
	}
	out := &apppluginV0.Settings{}
	return out, json.Unmarshal(patched, out)
}

func TestUnsetSettings(t *testing.T) {
	ctx := request.WithNamespace(context.Background(), "org-3")
	newStore := func() (*emptySettingsStore, settingsResource) {
		inner := &emptySettingsStore{}
		return inner, newServedSettings(inner, "test-app")
	}

	t.Run("get returns the legacy store's empty object", func(t *testing.T) {
		_, store := newStore()
		obj, err := store.Get(ctx, apppluginV0.INSTANCE_NAME, &metav1.GetOptions{})
		require.NoError(t, err)
		settings := obj.(*apppluginV0.Settings)
		require.Equal(t, apppluginV0.INSTANCE_NAME, settings.Name)
		require.Equal(t, "org-3", settings.Namespace)
		require.Equal(t, getLegacySettingsUID(3, "test-app"), settings.UID)
		require.Equal(t, "0", settings.ResourceVersion)
		require.False(t, settings.Spec.Enabled)
		require.Empty(t, settings.Spec.JsonData.Object)

		_, err = store.Get(ctx, "other", &metav1.GetOptions{})
		require.True(t, apierrors.IsNotFound(err), "only instance exists")
	})

	t.Run("list returns it, as the selectors allow", func(t *testing.T) {
		_, store := newStore()
		obj, err := store.List(ctx, &internalversion.ListOptions{})
		require.NoError(t, err)
		list := obj.(*apppluginV0.SettingsList)
		require.Len(t, list.Items, 1)
		require.Equal(t, apppluginV0.INSTANCE_NAME, list.Items[0].Name)
		require.Equal(t, "42", list.ResourceVersion, "the store's list version")

		obj, err = store.List(ctx, &internalversion.ListOptions{FieldSelector: fields.OneTermEqualSelector("metadata.name", "other")})
		require.NoError(t, err)
		require.Empty(t, obj.(*apppluginV0.SettingsList).Items)
	})

	t.Run("a patch on missing settings creates them, through create validation", func(t *testing.T) {
		inner, store := newStore()
		validated := 0
		createValidation := func(context.Context, runtime.Object) error { validated++; return nil }
		obj, created, err := store.Update(ctx, apppluginV0.INSTANCE_NAME, patchInfo{`{"spec":{"enabled":true,"jsonData":{"url":"https://a.example"}}}`},
			createValidation, nil, false, &metav1.UpdateOptions{FieldManager: "settings.yaml", DryRun: []string{metav1.DryRunAll}})
		require.NoError(t, err)
		require.True(t, created)
		require.Equal(t, 1, validated)
		require.Equal(t, "unified-uid", string(obj.(*apppluginV0.Settings).UID))
		require.True(t, inner.stored.Spec.Enabled)
		require.Equal(t, "https://a.example", inner.stored.Spec.JsonData.Object["url"])
		require.Equal(t, &metav1.CreateOptions{FieldManager: "settings.yaml", DryRun: []string{metav1.DryRunAll}}, inner.created)

		_, created, err = store.Update(ctx, apppluginV0.INSTANCE_NAME, patchInfo{`{"spec":{"enabled":false}}`}, createValidation, nil, false, &metav1.UpdateOptions{})
		require.NoError(t, err)
		require.False(t, created, "once stored, writes are updates")
		require.False(t, inner.stored.Spec.Enabled)
		require.Equal(t, 1, validated)
	})

	t.Run("a put on missing settings creates them", func(t *testing.T) {
		inner, store := newStore()
		put := &apppluginV0.Settings{
			ObjectMeta: metav1.ObjectMeta{Name: apppluginV0.INSTANCE_NAME, ResourceVersion: "0", UID: types.UID("from-get")},
			Spec:       apppluginV0.SettingsSpec{Enabled: true, JsonData: common.Unstructured{Object: map[string]any{"a": "b"}}},
		}
		_, created, err := store.Update(ctx, apppluginV0.INSTANCE_NAME, rest.DefaultUpdatedObjectInfo(put), nil, nil, false, nil)
		require.NoError(t, err)
		require.True(t, created)
		require.Equal(t, "b", inner.stored.Spec.JsonData.Object["a"])
	})

	t.Run("the store's optional interfaces are kept, deletes are not", func(t *testing.T) {
		_, store := newStore()
		_, watches := store.(rest.Watcher)
		require.False(t, watches)
		_, deletes := store.(rest.GracefulDeleter)
		require.False(t, deletes, "the inner store deletes, the settings do not")

		wrapped := newServedSettings(watchingStore{emptySettingsStore: &emptySettingsStore{}}, "test-app")
		_, watches = wrapped.(rest.Watcher)
		require.True(t, watches)
		_, resets := wrapped.(rest.ResetFieldsStrategy)
		require.True(t, resets)
		_, deletes = wrapped.(rest.GracefulDeleter)
		require.False(t, deletes)
		_, deletesAll := wrapped.(rest.CollectionDeleter)
		require.False(t, deletesAll)
		_, err := wrapped.Get(ctx, apppluginV0.INSTANCE_NAME, &metav1.GetOptions{})
		require.NoError(t, err, "the empty object is still served")
	})
}
