package appsettings

import (
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/internalversion"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apiserver/pkg/endpoints/request"

	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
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
