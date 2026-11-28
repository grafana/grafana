package appplatform

import (
	"context"
	"testing"
	"testing/synctest"

	authlib "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana-app-sdk/resource"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/registry"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/storage/unified/migrations/contract"
)

// migratedAPI holds settings as the migration leaves them: the keys listed,
// "rotated" written again since, and the values still in SQL.
func migratedAPI(t *testing.T, mode contract.StorageMode) (*unifiedAPI, testService) {
	t.Helper()
	api := newUnifiedAPI()
	api.put("default", &apppluginV0.Settings{
		Spec:   apppluginV0.SettingsSpec{Enabled: true},
		Secure: resource.InlineSecureValues{"rotated": {Create: resource.NewSecretValue("new")}},
	})
	api.objects["default"].Annotations = map[string]string{
		pluginsettings.AnnoKeyLegacySecrets: `["cleared","rotated","token"]`,
		pluginsettings.AnnoKeyPluginVersion: "1.0.0",
	}
	legacy := newLegacy(map[string]*pluginsettings.DTO{pluginID: {
		OrgID: 1, PluginID: pluginID, Enabled: true,
		SecureJSONData: map[string][]byte{"token": []byte("t"), "cleared": nil, "rotated": []byte("old")},
	}})
	return api, newTestService(legacy, fakeRegistry{pluginID: app(pluginID)}, fakeModes{pluginID: mode}, api, api)
}

func decryptedFromAPI(t *testing.T, s testService) map[string]string {
	t.Helper()
	dto, err := s.GetPluginSettingByPluginID(context.Background(), &pluginsettings.GetByPluginIDArgs{PluginID: pluginID, OrgID: 1})
	require.NoError(t, err)
	return s.DecryptedValues(dto)
}

func TestCopyLegacySecrets(t *testing.T) {
	t.Run("until copied, listed values come from SQL", func(t *testing.T) {
		_, s := migratedAPI(t, contract.StorageModeUnified)
		dto, err := s.GetPluginSettingByPluginID(context.Background(), &pluginsettings.GetByPluginIDArgs{PluginID: pluginID, OrgID: 1})
		require.NoError(t, err)
		require.ElementsMatch(t, []string{"cleared", "rotated", "token"}, keysOf(dto.SecureJSONData), "listed keys show as set")
		require.Equal(t, map[string]string{"token": "legacy:t", "rotated": "new", "cleared": ""}, s.DecryptedValues(dto),
			"a value written since the migration wins, and a cleared one is empty, as SQL returns it")
	})

	t.Run("copies the listed values as the service and clears the list", func(t *testing.T) {
		api, s := migratedAPI(t, contract.StorageModeUnified)
		rotated := api.stored("default").Secure["rotated"]

		s.copyLegacySecrets(context.Background())

		require.Len(t, api.writes, 1)
		require.Equal(t, "update", api.writes[0].verb)
		require.Equal(t, authlib.TypeAccessPolicy, api.writes[0].requester.GetIdentityType())
		require.Equal(t, resource.InlineSecureValues{
			"token":   {Create: resource.NewSecretValue("legacy:t")},
			"rotated": {Name: rotated.Name},
		}, api.writes[0].secure, "kept values are sent by name, cleared ones are not created")
		obj := api.stored("default")
		require.NotContains(t, obj.Annotations, pluginsettings.AnnoKeyLegacySecrets)
		require.Equal(t, "1.0.0", obj.Annotations[pluginsettings.AnnoKeyPluginVersion])
		require.Equal(t, rotated, obj.Secure["rotated"])
		require.Equal(t, map[string]string{"token": "legacy:t", "rotated": "new"}, decryptedFromAPI(t, s))

		s.copyLegacySecrets(context.Background())
		require.Len(t, api.writes, 1, "nothing is left to copy")
	})

	t.Run("waits until the plugin's settings are read from unified storage", func(t *testing.T) {
		api, s := migratedAPI(t, contract.StorageModeDualWrite)
		s.copyLegacySecrets(context.Background())
		require.Empty(t, api.writes)
		require.Contains(t, api.stored("default").Annotations, pluginsettings.AnnoKeyLegacySecrets)
	})

	t.Run("a failure keeps the list, for the next start", func(t *testing.T) {
		api, s := migratedAPI(t, contract.StorageModeUnified)
		s.Service.legacy = undecryptable{s.legacy}

		s.copyLegacySecrets(context.Background())
		require.Empty(t, api.writes)
		require.Contains(t, api.stored("default").Annotations, pluginsettings.AnnoKeyLegacySecrets)
	})

	t.Run("a write copies the values first, so it acts on them", func(t *testing.T) {
		api, s := migratedAPI(t, contract.StorageModeUnified)
		require.NoError(t, s.UpdatePluginSetting(userContext(), &pluginsettings.UpdateArgs{
			PluginID: pluginID, OrgID: 1, Enabled: true, PluginVersion: "1.0.0",
			SecureJSONData: map[string]string{"token": ""},
		}))

		require.Len(t, api.writes, 2)
		require.Equal(t, authlib.TypeAccessPolicy, api.writes[0].requester.GetIdentityType(), "the service copies")
		require.Equal(t, authlib.TypeUser, api.writes[1].requester.GetIdentityType(), "then the caller writes")
		require.Equal(t, resource.InlineSecureValue{Remove: true}, api.writes[1].secure["token"])
		obj := api.stored("default")
		require.NotContains(t, obj.Secure, "token")
		require.NotContains(t, obj.Annotations, pluginsettings.AnnoKeyLegacySecrets)
		require.Equal(t, map[string]string{"rotated": "new"}, decryptedFromAPI(t, s), "the cleared value is not read from SQL again")
	})
}

func keysOf(m map[string][]byte) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// undecryptable is the SQL service when the legacy encryption keys are
// unavailable: decryption yields nothing.
type undecryptable struct {
	*legacyRecorder
}

func (undecryptable) DecryptedValues(*pluginsettings.DTO) map[string]string {
	return map[string]string{}
}

// With pluginStoreServiceLoading the plugin store loads plugins beside the
// router, so a copy that starts when the router serves can find the registry
// empty and take every plugin for uninstalled. The copy runs as a background
// service, which starts once the store has loaded the plugins; there it waits
// for the router.
func TestRunCopiesOnceTheRouterServes(t *testing.T) {
	var _ registry.BackgroundService = (*Service)(nil)

	synctest.Test(t, func(t *testing.T) {
		api, s := migratedAPI(t, contract.StorageModeUnified)
		router := &fakeRouter{}
		s.awaitRouter = newRoutedClients(nil, router).awaitRouter

		done := make(chan error)
		go func() { done <- s.Run(context.Background()) }()
		synctest.Wait()
		require.Empty(t, api.writes, "the router does not serve the settings API yet")

		router.ready.Store(true)
		require.NoError(t, <-done)
		require.Len(t, api.writes, 1)
		require.NotContains(t, api.stored("default").Annotations, pluginsettings.AnnoKeyLegacySecrets)
	})

	t.Run("not without the settings API", func(t *testing.T) {
		api, s := migratedAPI(t, contract.StorageModeUnified)
		s.enabled = false
		require.NoError(t, s.Run(context.Background()))
		require.Empty(t, api.writes)
	})

	t.Run("a plugin missing from the registry is skipped, not copied", func(t *testing.T) {
		api, s := migratedAPI(t, contract.StorageModeUnified)
		s.Service.plugins = fakeRegistry{}
		s.copyLegacySecrets(context.Background())
		require.Empty(t, api.writes)
		require.Contains(t, api.stored("default").Annotations, pluginsettings.AnnoKeyLegacySecrets, "copied on a later start")
	})
}
