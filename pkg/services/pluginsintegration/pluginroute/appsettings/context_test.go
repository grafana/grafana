package appsettings

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	secretv1beta1 "github.com/grafana/grafana/apps/secret/pkg/apis/secret/v1beta1"
	"github.com/grafana/grafana/apps/secret/pkg/decrypt"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
)

func TestGetSettingsDecryptsFromSharedGroup(t *testing.T) {
	settings := &apppluginV0.Settings{
		TypeMeta:   metav1.TypeMeta{APIVersion: "example-app/v0alpha1", Kind: "Settings"},
		ObjectMeta: metav1.ObjectMeta{Name: apppluginV0.INSTANCE_NAME, Namespace: "default"},
		Secure:     resource.InlineSecureValues{"token": {Name: "secret-token"}},
	}
	b := &Builder{
		group: "example-app",
		getter: func(_ context.Context, gvr schema.GroupVersionResource, name string) (runtime.Object, error) {
			require.Equal(t, "example-app", gvr.Group)
			require.Equal(t, apppluginV0.INSTANCE_NAME, name)
			return settings, nil
		},
		decrypter: settingsDecrypter(func(_ context.Context, group, namespace string, names ...string) (map[string]decrypt.DecryptResult, error) {
			require.Equal(t, apppluginV0.GROUP, group)
			require.Equal(t, "default", namespace)
			require.Equal(t, []string{"secret-token"}, names)
			value := secretv1beta1.ExposedSecureValue("token-value")
			return map[string]decrypt.DecryptResult{"secret-token": decrypt.NewDecryptResultValue(&value)}, nil
		}),
	}
	got, loader, err := b.getSettings(t.Context())
	require.NoError(t, err)
	values, err := loader(t.Context())
	require.NoError(t, err)
	require.Equal(t, map[string]string{"token": "token-value"}, values)
	require.Same(t, settings, got)
	require.Equal(t, "example-app/v0alpha1", got.APIVersion)
	require.Equal(t, apppluginV0.INSTANCE_NAME, got.Name)
}

func TestGetSettingsUsesCurrentLegacySecretsWithinTheSameSecond(t *testing.T) {
	// Both reads have the same updated time, and so the same resource version.
	legacy := decryptingSettings{
		ps: &pluginsettings.DTO{
			PluginID:       "example-app",
			OrgID:          1,
			Enabled:        true,
			Updated:        time.Unix(100, 0),
			SecureJSONData: map[string][]byte{"token": []byte("cipher")},
		},
		decrypted: map[string]string{"token": "old"},
	}
	store := NewReadOnlyLegacySettingsStore("example-app", legacy)
	b := &Builder{
		group: "example-app",
		getter: func(ctx context.Context, _ schema.GroupVersionResource, name string) (runtime.Object, error) {
			return store.Get(ctx, name, nil)
		},
	}
	ctx := request.WithNamespace(t.Context(), "default")

	_, loader, err := b.getSettings(ctx)
	require.NoError(t, err)
	values, err := loader(ctx)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"token": "old"}, values)

	legacy.decrypted["token"] = "new"

	_, loader, err = b.getSettings(ctx)
	require.NoError(t, err)
	values, err = loader(ctx)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"token": "new"}, values)
}

func TestGetSettingsRejectsDisabledPlugins(t *testing.T) {
	store := NewReadOnlyLegacySettingsStore("example-app", readOnlySettings{map[string]*pluginsettings.DTO{
		"example-app": {PluginID: "example-app", OrgID: 1, Enabled: false, JSONData: map[string]any{"key": "value"}},
	}})
	b := &Builder{
		group: "example-app",
		getter: func(ctx context.Context, _ schema.GroupVersionResource, name string) (runtime.Object, error) {
			return store.Get(ctx, name, nil)
		},
	}
	_, _, err := b.getSettings(request.WithNamespace(t.Context(), "default"))
	require.True(t, k8serrors.IsBadRequest(err), err)
	require.ErrorContains(t, err, "plugin is not enabled")
}

func TestGetPluginContextSetsUpdatedFromLegacySettings(t *testing.T) {
	ps := &pluginsettings.DTO{PluginID: "example-app", OrgID: 1, Enabled: true, Updated: time.Unix(100, 0)}
	store := NewReadOnlyLegacySettingsStore("example-app", readOnlySettings{map[string]*pluginsettings.DTO{"example-app": ps}})
	b := pluginContextBuilder(func(ctx context.Context) (runtime.Object, error) {
		return store.Get(ctx, apppluginV0.INSTANCE_NAME, nil)
	})
	ctx := request.WithNamespace(t.Context(), "default")

	_, pCtx, err := v2PluginContext(ctx, t, b)
	require.NoError(t, err)
	require.True(t, time.Unix(100, 0).Equal(pCtx.AppInstanceSettings.Updated), pCtx.AppInstanceSettings.Updated)

	ps.Updated = time.Unix(200, 0)
	_, pCtx, err = v2PluginContext(ctx, t, b)
	require.NoError(t, err)
	require.True(t, time.Unix(200, 0).Equal(pCtx.AppInstanceSettings.Updated), pCtx.AppInstanceSettings.Updated)
}

func TestGetPluginContextSetsUpdatedFromUpdatedTimestamp(t *testing.T) {
	created := time.Unix(100, 0).UTC()
	updated := time.Unix(200, 0).UTC()
	settings := &apppluginV0.Settings{ObjectMeta: metav1.ObjectMeta{
		Name: apppluginV0.INSTANCE_NAME, Namespace: "default", CreationTimestamp: metav1.NewTime(created),
	}}
	b := pluginContextBuilder(func(context.Context) (runtime.Object, error) { return settings, nil })

	_, pCtx, err := v2PluginContext(t.Context(), t, b)
	require.NoError(t, err)
	require.True(t, created.Equal(pCtx.AppInstanceSettings.Updated), "settings never updated fall back to the creation time")

	obj, err := utils.MetaAccessor(settings)
	require.NoError(t, err)
	obj.SetUpdatedTimestamp(&updated)
	_, pCtx, err = v2PluginContext(t.Context(), t, b)
	require.NoError(t, err)
	require.True(t, updated.Equal(pCtx.AppInstanceSettings.Updated), pCtx.AppInstanceSettings.Updated)
}

func pluginContextBuilder(get func(context.Context) (runtime.Object, error)) *Builder {
	return &Builder{
		group:      "example-app",
		pluginJSON: plugins.JSONData{ID: "example-app"},
		getter: func(ctx context.Context, _ schema.GroupVersionResource, _ string) (runtime.Object, error) {
			return get(ctx)
		},
	}
}

func v2PluginContext(ctx context.Context, t *testing.T, b *Builder) (context.Context, backend.PluginContext, error) {
	t.Helper()
	settings, secure, err := b.getSettings(ctx)
	require.NoError(t, err)
	v2 := &v2Backend{
		pluginID: b.pluginJSON.ID,
		contextProvider: settingsContextFunc(func(ctx context.Context, _ string, settings *backend.AppInstanceSettings) (context.Context, backend.PluginContext, error) {
			return ctx, backend.PluginContext{AppInstanceSettings: settings}, nil
		}),
	}
	return v2.pluginContext(ctx, settings, secure)
}

type settingsDecrypter func(context.Context, string, string, ...string) (map[string]decrypt.DecryptResult, error)

func (f settingsDecrypter) Decrypt(ctx context.Context, group, namespace string, names ...string) (map[string]decrypt.DecryptResult, error) {
	return f(ctx, group, namespace, names...)
}
