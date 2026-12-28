package appsettings

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"

	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
)

// The inner store does not know about auto-enabled plugins, as unified storage does not.
func newTestLifecycle(plugins map[string]*pluginsettings.DTO, autoEnabled bool) *lifecycleStorage {
	return &lifecycleStorage{Storage: newTestStorage(plugins), pluginID: "test-app", autoEnabled: autoEnabled}
}

func TestLifecycleStorage_AutoEnabledServesUnsavedSettings(t *testing.T) {
	ctx := request.WithNamespace(t.Context(), "default")
	store := newTestLifecycle(map[string]*pluginsettings.DTO{}, true)

	obj, err := store.Get(ctx, "instance", nil)
	require.NoError(t, err)
	settings := obj.(*apppluginV0.Settings)
	require.Equal(t, "instance", settings.Name)
	require.Equal(t, "default", settings.Namespace)
	require.NotNil(t, settings.Spec.Object)
	require.Empty(t, settings.Spec.Object)

	_, err = store.Get(ctx, "other", nil)
	require.True(t, apierrors.IsNotFound(err), err)

	list, err := store.List(ctx, nil)
	require.NoError(t, err)
	require.Len(t, list.(*apppluginV0.SettingsList).Items, 1)

	list, err = store.List(ctx, &internalversion.ListOptions{FieldSelector: fields.OneTermEqualSelector("metadata.name", "other")})
	require.NoError(t, err)
	require.Empty(t, list.(*apppluginV0.SettingsList).Items)
}

func TestLifecycleStorage_AutoEnabledCannotBeCreated(t *testing.T) {
	ctx := request.WithNamespace(t.Context(), "default")
	for _, saved := range []bool{false, true} {
		plugins := map[string]*pluginsettings.DTO{}
		if saved {
			plugins["test-app"] = &pluginsettings.DTO{PluginID: "test-app", OrgID: 1, Enabled: true}
		}
		store := newTestLifecycle(plugins, true)
		for _, opts := range []*metav1.CreateOptions{nil, {DryRun: []string{metav1.DryRunAll}}} {
			_, err := store.Create(ctx, &apppluginV0.Settings{}, nil, opts)
			require.True(t, apierrors.IsAlreadyExists(err), err)
		}
		_, exists := plugins["test-app"]
		require.Equal(t, saved, exists)
	}
}

func TestLifecycleStorage_AutoEnabledCannotBeDeleted(t *testing.T) {
	ctx := request.WithNamespace(t.Context(), "default")
	plugins := map[string]*pluginsettings.DTO{"test-app": {PluginID: "test-app", OrgID: 1, Enabled: true}}
	store := newTestLifecycle(plugins, true)

	_, _, err := store.Delete(ctx, "instance", nil, nil)
	require.True(t, apierrors.IsBadRequest(err), err)
	_, err = store.DeleteCollection(ctx, nil, nil, nil)
	require.True(t, apierrors.IsBadRequest(err), err)
	require.True(t, plugins["test-app"].Enabled)
}

func TestLifecycleStorage_NotInstalled(t *testing.T) {
	ctx := request.WithNamespace(t.Context(), "default")
	store := newTestLifecycle(map[string]*pluginsettings.DTO{}, false)

	_, err := store.Get(ctx, "instance", nil)
	require.True(t, apierrors.IsNotFound(err), err)

	list, err := store.List(ctx, nil)
	require.NoError(t, err)
	require.Empty(t, list.(*apppluginV0.SettingsList).Items)
}

func TestLifecycleStorage_InstalledSettingsCanBeDeleted(t *testing.T) {
	ctx := request.WithNamespace(t.Context(), "default")
	plugins := map[string]*pluginsettings.DTO{"test-app": {PluginID: "test-app", OrgID: 1, Enabled: true}}
	store := newTestLifecycle(plugins, false)

	_, deleted, err := store.Delete(ctx, "instance", nil, nil)
	require.NoError(t, err)
	require.True(t, deleted)
	require.False(t, plugins["test-app"].Enabled)
}

// savedStorage reports saved settings that List filtered out, and records what Update receives.
type savedStorage struct {
	grafanarest.Storage
	saved    *apppluginV0.Settings
	updated  runtime.Object
	existing bool
}

func (s *savedStorage) Get(context.Context, string, *metav1.GetOptions) (runtime.Object, error) {
	if !s.existing {
		return nil, apierrors.NewNotFound(apppluginV0.SettingsResourceInfo.GroupResource(), "instance")
	}
	return s.saved, nil
}

func (s *savedStorage) List(context.Context, *internalversion.ListOptions) (runtime.Object, error) {
	return &apppluginV0.SettingsList{}, nil
}

func (s *savedStorage) Update(ctx context.Context, _ string, objInfo rest.UpdatedObjectInfo, _ rest.ValidateObjectFunc, _ rest.ValidateObjectUpdateFunc, _ bool, _ *metav1.UpdateOptions) (runtime.Object, bool, error) {
	old := &apppluginV0.Settings{}
	if s.existing {
		old = s.saved
	}
	obj, err := objInfo.UpdatedObject(ctx, old)
	s.updated = obj
	return obj, !s.existing, err
}

func TestLifecycleStorage_AutoEnabledFilteredListDoesNotSynthesizeSavedSettings(t *testing.T) {
	ctx := request.WithNamespace(t.Context(), "default")
	inner := &savedStorage{existing: true, saved: &apppluginV0.Settings{}}
	store := &lifecycleStorage{Storage: inner, pluginID: "test-app", autoEnabled: true}

	list, err := store.List(ctx, nil)
	require.NoError(t, err)
	require.Empty(t, list.(*apppluginV0.SettingsList).Items)

	inner.existing = false
	list, err = store.List(ctx, nil)
	require.NoError(t, err)
	require.Len(t, list.(*apppluginV0.SettingsList).Items, 1)
}

func TestLifecycleStorage_AutoEnabledUpdateOfSyntheticSettings(t *testing.T) {
	ctx := request.WithNamespace(t.Context(), "default")
	inner := &savedStorage{}
	store := &lifecycleStorage{Storage: inner, pluginID: "test-app", autoEnabled: true}

	synthetic, err := store.Get(ctx, "instance", nil)
	require.NoError(t, err)
	require.Equal(t, "0", synthetic.(*apppluginV0.Settings).ResourceVersion)

	_, created, err := store.Update(ctx, "instance", rest.DefaultUpdatedObjectInfo(synthetic), nil, nil, false, nil)
	require.NoError(t, err)
	require.True(t, created)
	require.Empty(t, inner.updated.(*apppluginV0.Settings).ResourceVersion, "the synthetic version is not sent as an upsert precondition")

	inner.existing, inner.saved = true, &apppluginV0.Settings{ObjectMeta: metav1.ObjectMeta{UID: synthetic.(*apppluginV0.Settings).UID, ResourceVersion: "42"}}
	stale := synthetic.DeepCopyObject()
	_, _, err = store.Update(ctx, "instance", rest.DefaultUpdatedObjectInfo(stale), nil, nil, false, nil)
	require.True(t, apierrors.IsConflict(err), "a stale synthetic object must not overwrite saved settings: %v", err)
}

func TestLifecycleStorage_AutoEnabledUpdateChecksUID(t *testing.T) {
	ctx := request.WithNamespace(t.Context(), "default")
	inner := &savedStorage{}
	store := &lifecycleStorage{Storage: inner, pluginID: "test-app", autoEnabled: true}
	synthetic, err := store.Get(ctx, "instance", nil)
	require.NoError(t, err)
	synthetic.(*apppluginV0.Settings).ResourceVersion = "42"
	inner.existing, inner.saved = true, &apppluginV0.Settings{ObjectMeta: metav1.ObjectMeta{UID: "another-instance", ResourceVersion: "42"}}
	_, _, err = store.Update(ctx, "instance", rest.DefaultUpdatedObjectInfo(synthetic), nil, nil, false, nil)
	require.True(t, apierrors.IsConflict(err), "deferring the synthetic UID check must still enforce it: %v", err)
}

func TestLifecycleStorage_AutoEnabledUpdateReceivesSyntheticSettings(t *testing.T) {
	ctx := request.WithNamespace(t.Context(), "default")
	inner := &savedStorage{}
	store := &lifecycleStorage{Storage: inner, pluginID: "test-app", autoEnabled: true}
	info := rest.DefaultUpdatedObjectInfo(nil, func(ctx context.Context, _, old runtime.Object) (runtime.Object, error) {
		settings := old.(*apppluginV0.Settings)
		require.Equal(t, "instance", settings.Name)
		require.Equal(t, "default", settings.Namespace)
		require.NotEmpty(t, settings.UID, "PATCH requires an existing object")
		require.Equal(t, "0", settings.ResourceVersion)
		updated := settings.DeepCopy()
		updated.Spec.Object["url"] = "https://example.com"
		return updated, nil
	})
	obj, created, err := store.Update(ctx, "instance", info, nil, nil, false, nil)
	require.NoError(t, err)
	require.True(t, created)
	require.Empty(t, obj.(*apppluginV0.Settings).ResourceVersion)
	require.Equal(t, "https://example.com", obj.(*apppluginV0.Settings).Spec.Object["url"])
}
