package appsettings

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"

	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
)

func newTestStorage(plugins map[string]*pluginsettings.DTO) *settingsStorage {
	return NewLegacySettingsStore("test-app", "test-app", &pluginsettings.FakePluginSettings{Plugins: plugins}).(*settingsStorage)
}

func TestSettingsGet_InvalidName(t *testing.T) {
	storage := newTestStorage(map[string]*pluginsettings.DTO{})

	ctx := request.WithNamespace(t.Context(), "default")
	obj, err := storage.Get(ctx, "not-current", nil)
	require.Nil(t, obj)
	require.Error(t, err)
	require.True(t, apierrors.IsNotFound(err))
}

func TestSettingsGet_NoPersistedSettings(t *testing.T) {
	storage := newTestStorage(map[string]*pluginsettings.DTO{})

	ctx := request.WithNamespace(t.Context(), "default")
	obj, err := storage.Get(ctx, "instance", nil)
	require.True(t, apierrors.IsNotFound(err), err)
	require.Nil(t, obj)
}

func TestSettingsGet_DisabledSettingsAreNotFound(t *testing.T) {
	storage := newTestStorage(map[string]*pluginsettings.DTO{
		"test-app": {PluginID: "test-app", OrgID: 1, Enabled: false, JSONData: map[string]any{"key": "value"}},
	})

	ctx := request.WithNamespace(t.Context(), "default")
	_, err := storage.Get(ctx, "instance", nil)
	require.True(t, apierrors.IsNotFound(err), err)

	obj, err := storage.List(ctx, nil)
	require.NoError(t, err)
	require.Empty(t, obj.(*apppluginV0.SettingsList).Items)
}

func TestSettingsGet_AutoEnabled(t *testing.T) {
	ctx := request.WithNamespace(t.Context(), "default")

	t.Run("nothing saved", func(t *testing.T) {
		storage := newTestStorage(map[string]*pluginsettings.DTO{})
		storage.setAutoEnabled(true)
		obj, err := storage.Get(ctx, "instance", nil)
		require.NoError(t, err)
		settings := obj.(*apppluginV0.Settings)
		require.Equal(t, "instance", settings.Name)
		require.Equal(t, "default", settings.Namespace)
		require.Equal(t, getLegacySettingsUID(1, "test-app"), settings.UID)
		require.Equal(t, getLegacySettingsResourceVersion(nil), settings.ResourceVersion)
		require.Empty(t, settings.Spec.Object)
		require.NotNil(t, settings.Spec.Object)

		list, err := storage.List(ctx, nil)
		require.NoError(t, err)
		require.Len(t, list.(*apppluginV0.SettingsList).Items, 1)
	})

	t.Run("a disabled row keeps its settings", func(t *testing.T) {
		storage := newTestStorage(map[string]*pluginsettings.DTO{
			"test-app": {PluginID: "test-app", OrgID: 1, Enabled: false, JSONData: map[string]any{"key": "value"}},
		})
		storage.setAutoEnabled(true)
		obj, err := storage.Get(ctx, "instance", nil)
		require.NoError(t, err)
		require.Equal(t, map[string]any{"key": "value"}, obj.(*apppluginV0.Settings).Spec.Object)
	})
}

func TestSettingsGet_WithPersistedSettings(t *testing.T) {
	updated := time.Unix(123, 456)
	storage := newTestStorage(map[string]*pluginsettings.DTO{
		"test-app": {
			ID:       7,
			PluginID: "test-app",
			OrgID:    1,
			Enabled:  true,
			JSONData: map[string]any{"apiUrl": "https://api.example.com", "timeout": float64(30)},
			Updated:  updated,
		},
	})

	ctx := request.WithNamespace(t.Context(), "default")
	obj, err := storage.Get(ctx, "instance", nil)
	require.NoError(t, err)

	settings := obj.(*apppluginV0.Settings)
	require.Equal(t, getLegacySettingsUID(1, "test-app"), settings.UID)
	require.Equal(t, getLegacySettingsResourceVersion(&pluginsettings.DTO{
		PluginID: "test-app",
		OrgID:    1,
		Enabled:  true,
		JSONData: map[string]any{"apiUrl": "https://api.example.com", "timeout": float64(30)},
		Updated:  updated,
	}), settings.ResourceVersion)
	require.Equal(t, map[string]any{"apiUrl": "https://api.example.com", "timeout": float64(30)}, settings.Spec.Object)
}

// decryptingSettings stores ciphertext and decrypts it through a fixed map, as the
// SQL service does. calls, when set, counts the decryptions.
type decryptingSettings struct {
	ps        *pluginsettings.DTO
	decrypted map[string]string
	calls     *int
}

func (d decryptingSettings) GetPluginSettingByPluginID(context.Context, *pluginsettings.GetByPluginIDArgs) (*pluginsettings.DTO, error) {
	return d.ps, nil
}

func (d decryptingSettings) DecryptedValues(context.Context, *pluginsettings.DTO) map[string]string {
	if d.calls != nil {
		*d.calls++
	}
	return d.decrypted
}

func TestSettingsGet_ListsSecureKeysWithoutDecrypting(t *testing.T) {
	calls := 0
	storage := NewReadOnlyLegacySettingsStore("test-app", decryptingSettings{
		ps: &pluginsettings.DTO{
			PluginID:       "test-app",
			OrgID:          1,
			Enabled:        true,
			SecureJSONData: map[string][]byte{"apiKey": []byte("cipher-1"), "empty": nil},
		},
		decrypted: map[string]string{"apiKey": "secret"},
		calls:     &calls,
	})

	ctx := pluginsettings.WithSecureContextShim(request.WithNamespace(t.Context(), "default"))
	obj, err := storage.Get(ctx, "instance", nil)
	require.NoError(t, err)

	settings := obj.(*apppluginV0.Settings)
	require.Equal(t, resource.InlineSecureValues{
		"apiKey": {Name: getLegacySecureValueName("test-app", "apiKey")},
	}, settings.Secure)
	require.Equal(t, 0, calls, "a read must not decrypt until a subresource asks for the values")

	decrypt, ok := pluginsettings.StashedDecryptedSecureJSONLoader(ctx)
	require.True(t, ok)
	values, err := decrypt(ctx)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"apiKey": "secret"}, values)
	require.Equal(t, 1, calls)
}

func TestSettingsGet_DecryptedValuesOmitEmptyValues(t *testing.T) {
	// Secrets removed before removals deleted the key are stored as an encrypted
	// empty string, so the ciphertext is not empty.
	storage := NewReadOnlyLegacySettingsStore("test-app", decryptingSettings{
		ps: &pluginsettings.DTO{
			PluginID:       "test-app",
			OrgID:          1,
			Enabled:        true,
			SecureJSONData: map[string][]byte{"kept": []byte("cipher-1"), "removed": []byte("cipher-2")},
		},
		decrypted: map[string]string{"kept": "secret", "removed": ""},
	})

	ctx := pluginsettings.WithSecureContextShim(request.WithNamespace(t.Context(), "default"))
	_, err := storage.Get(ctx, "instance", nil)
	require.NoError(t, err)

	decrypt, ok := pluginsettings.StashedDecryptedSecureJSONLoader(ctx)
	require.True(t, ok)
	values, err := decrypt(ctx)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"kept": "secret"}, values)
}

func TestSettingsGet_DecryptedValuesAreCopiedPerCall(t *testing.T) {
	storage := newTestStorage(map[string]*pluginsettings.DTO{
		"test-app": {PluginID: "test-app", OrgID: 1, Enabled: true, SecureJSONData: map[string][]byte{"key": []byte("secret")}},
	})

	ctx := pluginsettings.WithSecureContextShim(request.WithNamespace(t.Context(), "default"))
	obj, err := storage.Get(ctx, "instance", nil)
	require.NoError(t, err)
	meta, err := utils.MetaAccessor(obj)
	require.NoError(t, err)
	decrypt, err := pluginsettings.GetDecryptedSecureJSONLoader(ctx, meta, nil)
	require.NoError(t, err)

	values, err := decrypt(ctx)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"key": "secret"}, values)
	values["key"] = "changed"

	values, err = decrypt(ctx)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"key": "secret"}, values)
}

func TestSettingsList(t *testing.T) {
	storage := newTestStorage(map[string]*pluginsettings.DTO{
		"test-app": {
			PluginID: "test-app",
			OrgID:    1,
			Enabled:  true,
			JSONData: map[string]any{"key": "value"},
		},
	})

	ctx := request.WithNamespace(t.Context(), "default")
	obj, err := storage.List(ctx, nil)
	require.NoError(t, err)

	list := obj.(*apppluginV0.SettingsList)
	require.Len(t, list.Items, 1)
	require.Equal(t, "instance", list.Items[0].Name)
	require.Equal(t, map[string]any{"key": "value"}, list.Items[0].Spec.Object)
}

func TestSettingsListOptions(t *testing.T) {
	for _, persisted := range []bool{false, true} {
		name, version := "auto-enabled default settings", "0"
		settings := map[string]*pluginsettings.DTO{}
		if persisted {
			name, version = "persisted settings", "123"
			settings["test-app"] = &pluginsettings.DTO{Enabled: true, Updated: time.UnixMilli(123)}
		}
		t.Run(name, func(t *testing.T) {
			for mode, store := range map[string]grafanarest.Storage{
				"read-write": newTestStorage(settings),
				"read-only":  NewReadOnlyLegacySettingsStore("test-app", readOnlySettings{settings}),
			} {
				if !persisted {
					store.(interface{ setAutoEnabled(bool) }).setAutoEnabled(true)
				}
				t.Run(mode, func(t *testing.T) {
					for _, tc := range []struct {
						name string
						opts *internalversion.ListOptions
						want int
					}{
						{name: "no options", want: 1},
						{name: "matching name", opts: &internalversion.ListOptions{FieldSelector: fields.OneTermEqualSelector("metadata.name", "instance")}, want: 1},
						{name: "other name", opts: &internalversion.ListOptions{FieldSelector: fields.OneTermEqualSelector("metadata.name", "other")}},
						{name: "matching namespace", opts: &internalversion.ListOptions{FieldSelector: fields.OneTermEqualSelector("metadata.namespace", "default")}, want: 1},
						{name: "other namespace", opts: &internalversion.ListOptions{FieldSelector: fields.OneTermEqualSelector("metadata.namespace", "other")}},
						{name: "missing label", opts: &internalversion.ListOptions{LabelSelector: labels.SelectorFromSet(labels.Set{"missing": "value"})}},
						{name: "all labels", opts: &internalversion.ListOptions{LabelSelector: labels.Everything()}, want: 1},
						{name: "singleton limit", opts: &internalversion.ListOptions{Limit: 1}, want: 1},
					} {
						t.Run(tc.name, func(t *testing.T) {
							obj, err := store.List(request.WithNamespace(t.Context(), "default"), tc.opts)
							require.NoError(t, err)
							list := obj.(*apppluginV0.SettingsList)
							require.NotNil(t, list.Items)
							require.Len(t, list.Items, tc.want)
							require.Equal(t, version, list.ResourceVersion)
							require.Empty(t, list.Continue)
						})
					}
				})
			}
		})
	}
}

func TestSettingsListRejectsUnsupportedOptionsBeforeReading(t *testing.T) {
	store := NewReadOnlyLegacySettingsStore("test-app", failingSettings{errors.New("unexpected storage read")})
	for name, opts := range map[string]*internalversion.ListOptions{
		"continue":            {Continue: "token"},
		"spec field selector": {FieldSelector: fields.OneTermEqualSelector("spec.enabled", "true")},
		"mixed field selector": {FieldSelector: fields.AndSelectors(
			fields.OneTermEqualSelector("metadata.name", "instance"),
			fields.OneTermEqualSelector("metadata.uid", "x"),
		)},
	} {
		t.Run(name, func(t *testing.T) {
			obj, err := store.List(request.WithNamespace(t.Context(), "default"), opts)
			require.Nil(t, obj)
			require.True(t, apierrors.IsBadRequest(err), err)
		})
	}
}

func TestSettingsCreate(t *testing.T) {
	plugins := map[string]*pluginsettings.DTO{}
	storage := newTestStorage(plugins)

	ctx := request.WithNamespace(t.Context(), "default")
	input := &apppluginV0.Settings{
		ObjectMeta: metav1.ObjectMeta{Name: "instance", Namespace: "default"},
		Spec:       common.Unstructured{Object: map[string]any{"key": "value"}},
	}

	obj, err := storage.Create(ctx, input, nil, nil)
	require.NoError(t, err)

	settings := obj.(*apppluginV0.Settings)
	require.Equal(t, map[string]any{"key": "value"}, settings.Spec.Object)
	require.True(t, plugins["test-app"].Enabled)
}

func TestSettingsCreate_ExistingSettings(t *testing.T) {
	ctx := request.WithNamespace(t.Context(), "default")
	input := &apppluginV0.Settings{ObjectMeta: metav1.ObjectMeta{Name: "instance", Namespace: "default"}}

	t.Run("enabled", func(t *testing.T) {
		storage := newTestStorage(map[string]*pluginsettings.DTO{"test-app": {PluginID: "test-app", OrgID: 1, Enabled: true}})
		_, err := storage.Create(ctx, input, nil, nil)
		require.True(t, apierrors.IsAlreadyExists(err), err)
	})

	t.Run("auto-enabled", func(t *testing.T) {
		storage := newTestStorage(map[string]*pluginsettings.DTO{})
		storage.setAutoEnabled(true)
		_, err := storage.Create(ctx, input, nil, nil)
		require.True(t, apierrors.IsAlreadyExists(err), err)
	})

	t.Run("disabled settings are replaced", func(t *testing.T) {
		plugins := map[string]*pluginsettings.DTO{"test-app": {PluginID: "test-app", OrgID: 1, Enabled: false}}
		storage := newTestStorage(plugins)
		_, err := storage.Create(ctx, input, nil, nil)
		require.NoError(t, err)
		require.True(t, plugins["test-app"].Enabled)
	})
}

func TestSettingsCreate_JSONDataTooLarge(t *testing.T) {
	storage := newTestStorage(map[string]*pluginsettings.DTO{})
	storage.pluginSettings = &pluginsettings.FakePluginSettings{
		UpdateErr: pluginsettings.ErrPluginSettingDataTooLarge.Errorf("too large"),
	}

	ctx := request.WithNamespace(t.Context(), "default")
	input := &apppluginV0.Settings{ObjectMeta: metav1.ObjectMeta{Name: "instance", Namespace: "default"}}

	_, err := storage.Create(ctx, input, nil, nil)
	require.True(t, apierrors.IsBadRequest(err))
}

func TestSettingsCreate_ConcurrentWriteIsConflict(t *testing.T) {
	storage := newTestStorage(map[string]*pluginsettings.DTO{})
	storage.pluginSettings = &pluginsettings.FakePluginSettings{
		UpdateErr: pluginsettings.ErrPluginSettingConflict.Errorf("changed after it was read"),
	}

	ctx := request.WithNamespace(t.Context(), "default")
	input := &apppluginV0.Settings{ObjectMeta: metav1.ObjectMeta{Name: "instance", Namespace: "default"}}

	_, err := storage.Create(ctx, input, nil, nil)
	require.True(t, apierrors.IsConflict(err), err)
}

func TestSettingsCreate_DryRunDoesNotPersist(t *testing.T) {
	plugins := map[string]*pluginsettings.DTO{}
	storage := newTestStorage(plugins)

	ctx := request.WithNamespace(t.Context(), "default")
	input := &apppluginV0.Settings{
		ObjectMeta: metav1.ObjectMeta{Name: "instance", Namespace: "default"},
		Spec:       common.Unstructured{Object: map[string]any{"key": "value"}},
	}

	obj, err := storage.Create(ctx, input, nil, &metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}})
	require.NoError(t, err)

	settings := obj.(*apppluginV0.Settings)
	require.Equal(t, map[string]any{"key": "value"}, settings.Spec.Object)
	require.Empty(t, plugins)
}

func TestSettingsCreate_WithValidation(t *testing.T) {
	storage := newTestStorage(map[string]*pluginsettings.DTO{})

	ctx := request.WithNamespace(t.Context(), "default")
	input := &apppluginV0.Settings{
		ObjectMeta: metav1.ObjectMeta{Name: "instance", Namespace: "default"},
	}

	validationErr := apierrors.NewBadRequest("validation failed")
	validator := func(_ context.Context, _ runtime.Object) error {
		return validationErr
	}

	obj, err := storage.Create(ctx, input, validator, nil)
	require.Nil(t, obj)
	require.ErrorIs(t, err, validationErr)
}

func TestSettingsUpdate(t *testing.T) {
	storage := newTestStorage(map[string]*pluginsettings.DTO{
		"test-app": {
			PluginID: "test-app",
			OrgID:    1,
			Enabled:  true,
		},
	})

	ctx := request.WithNamespace(t.Context(), "default")

	updater := rest.DefaultUpdatedObjectInfo(
		&apppluginV0.Settings{
			ObjectMeta: metav1.ObjectMeta{Name: "instance", Namespace: "default"},
			Spec:       common.Unstructured{Object: map[string]any{"key": "updated"}},
		},
	)

	obj, created, err := storage.Update(ctx, "instance", updater, nil, nil, false, nil)
	require.NoError(t, err)
	require.False(t, created)

	settings := obj.(*apppluginV0.Settings)
	require.Equal(t, map[string]any{"key": "updated"}, settings.Spec.Object)
}

func TestSettingsUpdate_CreatesMissingSettings(t *testing.T) {
	plugins := map[string]*pluginsettings.DTO{}
	storage := newTestStorage(plugins)
	updater := rest.DefaultUpdatedObjectInfo(&apppluginV0.Settings{
		ObjectMeta: metav1.ObjectMeta{Name: "instance", Namespace: "default"},
		Spec:       common.Unstructured{Object: map[string]any{"key": "value"}},
	})
	obj, created, err := storage.Update(request.WithNamespace(t.Context(), "default"), "instance", updater, nil, nil, false, nil)
	require.NoError(t, err)
	require.True(t, created)
	require.Equal(t, map[string]any{"key": "value"}, obj.(*apppluginV0.Settings).Spec.Object)
	require.True(t, plugins["test-app"].Enabled)
}

func TestSettingsUpdate_DryRunDoesNotPersist(t *testing.T) {
	plugins := map[string]*pluginsettings.DTO{
		"test-app": {
			PluginID: "test-app",
			OrgID:    1,
			Enabled:  true,
		},
	}
	storage := newTestStorage(plugins)

	ctx := request.WithNamespace(t.Context(), "default")

	updater := rest.DefaultUpdatedObjectInfo(
		&apppluginV0.Settings{
			ObjectMeta: metav1.ObjectMeta{Name: "instance", Namespace: "default"},
			Spec:       common.Unstructured{Object: map[string]any{"key": "updated"}},
		},
	)

	obj, created, err := storage.Update(ctx, "instance", updater, nil, nil, false, &metav1.UpdateOptions{DryRun: []string{metav1.DryRunAll}})
	require.NoError(t, err)
	require.False(t, created)

	settings := obj.(*apppluginV0.Settings)
	require.Equal(t, map[string]any{"key": "updated"}, settings.Spec.Object)
	require.Empty(t, plugins["test-app"].JSONData)
}

func TestSettingsDelete(t *testing.T) {
	ctx := request.WithNamespace(t.Context(), "default")
	plugins := map[string]*pluginsettings.DTO{
		"test-app": {PluginID: "test-app", OrgID: 1, Enabled: true, JSONData: map[string]any{"key": "value"}},
	}
	storage := newTestStorage(plugins)

	obj, deleted, err := storage.Delete(ctx, "instance", nil, &metav1.DeleteOptions{DryRun: []string{metav1.DryRunAll}})
	require.NoError(t, err)
	require.True(t, deleted)
	require.True(t, plugins["test-app"].Enabled, "a dry run does not disable the plugin")

	obj, deleted, err = storage.Delete(ctx, "instance", nil, nil)
	require.NoError(t, err)
	require.True(t, deleted)
	require.Equal(t, map[string]any{"key": "value"}, obj.(*apppluginV0.Settings).Spec.Object)
	require.False(t, plugins["test-app"].Enabled)
	require.Equal(t, map[string]any{"key": "value"}, plugins["test-app"].JSONData, "the settings are kept")

	_, err = storage.Get(ctx, "instance", nil)
	require.True(t, apierrors.IsNotFound(err), err)
	_, _, err = storage.Delete(ctx, "instance", nil, nil)
	require.True(t, apierrors.IsNotFound(err), err)
}

func TestSettingsDelete_AutoEnabled(t *testing.T) {
	plugins := map[string]*pluginsettings.DTO{"test-app": {PluginID: "test-app", OrgID: 1, Enabled: true}}
	storage := newTestStorage(plugins)
	storage.setAutoEnabled(true)

	obj, deleted, err := storage.Delete(request.WithNamespace(t.Context(), "default"), "instance", nil, nil)
	require.True(t, apierrors.IsBadRequest(err), err)
	require.Nil(t, obj)
	require.False(t, deleted)
	require.True(t, plugins["test-app"].Enabled)
}

func TestSettingsDelete_ReadOnly(t *testing.T) {
	store := NewReadOnlyLegacySettingsStore("test-app", readOnlySettings{map[string]*pluginsettings.DTO{
		"test-app": {PluginID: "test-app", OrgID: 1, Enabled: true},
	}})
	_, _, err := store.Delete(request.WithNamespace(t.Context(), "default"), "instance", nil, nil)
	require.True(t, apierrors.IsMethodNotSupported(err), err)
}

func TestSettingsDeleteCollection_Noop(t *testing.T) {
	storage := newTestStorage(map[string]*pluginsettings.DTO{})

	ctx := request.WithNamespace(t.Context(), "default")
	obj, err := storage.DeleteCollection(ctx, nil, nil, nil)
	require.True(t, apierrors.IsMethodNotSupported(err), err)
	require.Nil(t, obj)
}

func TestSettingsConvertToTable(t *testing.T) {
	storage := newTestStorage(map[string]*pluginsettings.DTO{
		"test-app": {
			PluginID: "test-app",
			OrgID:    1,
			Enabled:  true,
		},
	})

	ctx := request.WithNamespace(t.Context(), "default")
	obj, err := storage.Get(ctx, "instance", nil)
	require.NoError(t, err)

	table, err := storage.ConvertToTable(ctx, obj, &metav1.TableOptions{})
	require.NoError(t, err)
	require.Len(t, table.Rows, 1)
}

type readOnlySettings struct {
	plugins map[string]*pluginsettings.DTO
}

func (r readOnlySettings) GetPluginSettingByPluginID(_ context.Context, args *pluginsettings.GetByPluginIDArgs) (*pluginsettings.DTO, error) {
	if ps, ok := r.plugins[args.PluginID]; ok {
		return ps, nil
	}
	return nil, pluginsettings.ErrPluginSettingNotFound
}

func (readOnlySettings) DecryptedValues(ctx context.Context, ps *pluginsettings.DTO) map[string]string {
	return (&pluginsettings.FakePluginSettings{}).DecryptedValues(ctx, ps)
}

func TestReadOnlyLegacySettingsStore(t *testing.T) {
	plugins := map[string]*pluginsettings.DTO{
		"test-app": {PluginID: "test-app", OrgID: 1, Enabled: true, SecureJSONData: map[string][]byte{"key": []byte("x")}},
	}
	readOnly := NewReadOnlyLegacySettingsStore("test-app", readOnlySettings{plugins})
	// A reader with a write method stays read-only.
	writable := NewReadOnlyLegacySettingsStore("test-app", &pluginsettings.FakePluginSettings{Plugins: plugins})
	readWrite := newTestStorage(plugins)
	ctx := request.WithNamespace(t.Context(), "default")

	// Reads match the read-write store exactly.
	want, err := readWrite.Get(ctx, "instance", nil)
	require.NoError(t, err)
	got, err := readOnly.Get(ctx, "instance", nil)
	require.NoError(t, err)
	require.Equal(t, want, got)

	input := &apppluginV0.Settings{ObjectMeta: metav1.ObjectMeta{Name: "instance", Namespace: "default"}}
	_, err = readOnly.Create(ctx, input, nil, &metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}})
	require.True(t, apierrors.IsMethodNotSupported(err), "dry runs are refused too: %v", err)
	_, _, err = readOnly.Update(ctx, "instance", rest.DefaultUpdatedObjectInfo(input), nil, nil, false, nil)
	require.True(t, apierrors.IsMethodNotSupported(err), err)
	_, err = writable.Create(ctx, input, nil, nil)
	require.True(t, apierrors.IsMethodNotSupported(err), err)
}

type failingSettings struct{ err error }

func (f failingSettings) GetPluginSettingByPluginID(context.Context, *pluginsettings.GetByPluginIDArgs) (*pluginsettings.DTO, error) {
	return nil, f.err
}

func (failingSettings) DecryptedValues(context.Context, *pluginsettings.DTO) map[string]string {
	return nil
}

func TestLegacySettingsStoreKeepsReaderStatus(t *testing.T) {
	ctx := request.WithNamespace(t.Context(), "default")
	forbidden := apierrors.NewForbidden(apppluginV0.SettingsResourceInfo.GroupResource(), "instance", errors.New("no"))
	_, err := NewReadOnlyLegacySettingsStore("test-app", failingSettings{forbidden}).Get(ctx, "instance", nil)
	require.Same(t, forbidden, err, "status errors must stay unwrapped")

	plain := errors.New("unavailable")
	_, err = NewReadOnlyLegacySettingsStore("test-app", failingSettings{plain}).Get(ctx, "instance", nil)
	require.ErrorIs(t, err, plain)
}
