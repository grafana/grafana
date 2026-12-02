package appplatform

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/resource"
	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginroute/appsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/settingsschema"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/unified/migrations/contract"
)

const pluginID = "example-app"

func userContext() context.Context {
	return identity.WithRequester(context.Background(), &identity.StaticRequester{
		Type: authlib.TypeUser, UserID: 7, OrgID: 1, Namespace: "default",
	})
}

func TestRouting(t *testing.T) {
	stored := &pluginsettings.DTO{OrgID: 1, PluginID: pluginID, Enabled: true, JSONData: map[string]any{"a": 1}}

	for name, tc := range map[string]struct {
		enabled  bool
		registry fakeRegistry
		mode     contract.StorageMode
		api      bool // writes through the API
		apiReads bool
	}{
		"settings API not served": {enabled: false, registry: fakeRegistry{pluginID: app(pluginID)}, mode: contract.StorageModeUnified},
		"not installed":           {enabled: true, registry: fakeRegistry{}, mode: contract.StorageModeUnified},
		"legacy mode":             {enabled: true, registry: fakeRegistry{pluginID: app(pluginID)}, mode: contract.StorageModeLegacy},
		"dual write":              {enabled: true, registry: fakeRegistry{pluginID: app(pluginID)}, mode: contract.StorageModeDualWrite, api: true},
		"unified":                 {enabled: true, registry: fakeRegistry{pluginID: app(pluginID)}, mode: contract.StorageModeUnified, api: true, apiReads: true},
	} {
		t.Run(name, func(t *testing.T) {
			api := newUnifiedAPI()
			api.put("default", &apppluginV0.Settings{Spec: apppluginV0.SettingsSpec{Enabled: false, JsonData: common.Unstructured{Object: map[string]any{"from": "api"}}}})
			s := newTestService(newLegacy(map[string]*pluginsettings.DTO{pluginID: stored}), tc.registry, fakeModes{pluginID: tc.mode}, api, api)
			s.enabled = tc.enabled
			ctx := userContext()

			require.Equal(t, tc.api, s.WritesThroughSettingsAPI(ctx, pluginID, 1))

			got, err := s.GetPluginSettingByPluginID(ctx, &pluginsettings.GetByPluginIDArgs{PluginID: pluginID, OrgID: 1})
			require.NoError(t, err)
			if tc.apiReads {
				require.Equal(t, map[string]any{"from": "api"}, got.JSONData)
			} else {
				require.Same(t, stored, got)
			}

			require.NoError(t, s.UpdatePluginSetting(ctx, &pluginsettings.UpdateArgs{PluginID: pluginID, OrgID: 1, Enabled: true, JSONData: map[string]any{"b": 2}}))
			if tc.api {
				require.Len(t, api.writes, 1)
				require.Empty(t, s.legacy.updates, "the API's legacy store writes SQL, not the facade")
			} else {
				require.Empty(t, api.writes)
				require.Len(t, s.legacy.updates, 1)
			}
		})
	}
}

// Without an org there is no namespace, so such reads stay in SQL.
func TestGetWithoutOrgReadsSQL(t *testing.T) {
	stored := &pluginsettings.DTO{PluginID: pluginID, Enabled: true}
	api := newUnifiedAPI()
	s := newTestService(newLegacy(map[string]*pluginsettings.DTO{pluginID: stored}), fakeRegistry{pluginID: app(pluginID)}, fakeModes{pluginID: contract.StorageModeUnified}, api, api)
	got, err := s.GetPluginSettingByPluginID(context.Background(), &pluginsettings.GetByPluginIDArgs{PluginID: pluginID})
	require.NoError(t, err)
	require.Same(t, stored, got)
}

// With a stack id, org 2 shares org 1's namespace, so it stays in SQL.
func TestOrgWithoutOwnNamespaceUsesSQL(t *testing.T) {
	stored := &pluginsettings.DTO{PluginID: pluginID}
	api := newUnifiedAPI()
	api.put("stacks-42", &apppluginV0.Settings{})
	s := newTestService(newLegacy(map[string]*pluginsettings.DTO{pluginID: stored}), fakeRegistry{pluginID: app(pluginID)}, fakeModes{pluginID: contract.StorageModeUnified}, api, api)
	s.namespacer = request.GetNamespaceMapper(&setting.Cfg{StackID: "42"})
	ctx := userContext()

	require.True(t, s.WritesThroughSettingsAPI(ctx, pluginID, 1))
	require.False(t, s.WritesThroughSettingsAPI(ctx, pluginID, 2))

	got, err := s.GetPluginSettingByPluginID(ctx, &pluginsettings.GetByPluginIDArgs{PluginID: pluginID, OrgID: 2})
	require.NoError(t, err)
	require.Same(t, stored, got)

	require.NoError(t, s.UpdatePluginSetting(ctx, &pluginsettings.UpdateArgs{PluginID: pluginID, OrgID: 2}))
	require.Empty(t, api.writes)
	require.Len(t, s.legacy.updates, 1)
}

func TestUnifiedWrites(t *testing.T) {
	t.Run("creates the object when none exists, as the caller", func(t *testing.T) {
		api := newUnifiedAPI()
		s := newTestService(newLegacy(nil), fakeRegistry{pluginID: app(pluginID)}, fakeModes{pluginID: contract.StorageModeUnified}, api, api)

		s.cache.Set("plugin-setting-"+pluginID, &pluginsettings.DTO{}, time.Minute)
		err := s.UpdatePluginSetting(userContext(), &pluginsettings.UpdateArgs{
			PluginID: pluginID, OrgID: 1, Enabled: true, PluginVersion: "1.2.3",
			JSONData:       map[string]any{"url": "http://x"},
			SecureJSONData: map[string]string{"token": "secret", "unset": ""},
		})
		require.NoError(t, err)

		require.Len(t, api.writes, 1)
		require.Equal(t, "create", api.writes[0].verb)
		require.Equal(t, "", api.writes[0].fieldManager)
		require.Equal(t, authlib.TypeUser, api.writes[0].requester.GetIdentityType())
		obj := api.stored("default")
		require.True(t, obj.Spec.Enabled)
		require.Equal(t, map[string]any{"url": "http://x"}, obj.Spec.JsonData.Object)
		require.Equal(t, "1.2.3", obj.Annotations[pluginsettings.AnnoKeyPluginVersion])
		require.Len(t, obj.Secure, 1, "an empty value on create removes nothing")
		require.NotEmpty(t, obj.Secure["token"].Name)

		_, cached := s.cache.Get("plugin-setting-" + pluginID)
		require.False(t, cached, "plugin context caches are invalidated")
		require.Len(t, *s.events, 1)
		require.True(t, (*s.events)[0].Enabled)
	})

	t.Run("updates the stored object", func(t *testing.T) {
		api := newUnifiedAPI()
		api.put("org-2", &apppluginV0.Settings{
			Spec: apppluginV0.SettingsSpec{Enabled: true, JsonData: common.Unstructured{Object: map[string]any{"old": true}}},
			Secure: resource.InlineSecureValues{
				"keep":   {Create: resource.NewSecretValue("kept")},
				"drop":   {Create: resource.NewSecretValue("dropped")},
				"rotate": {Create: resource.NewSecretValue("before")},
			},
		})
		before := api.stored("org-2")
		s := newTestService(newLegacy(nil), fakeRegistry{pluginID: app(pluginID)}, fakeModes{pluginID: contract.StorageModeUnified}, api, api)

		err := s.UpdatePluginSetting(context.Background(), &pluginsettings.UpdateArgs{
			PluginID: pluginID, OrgID: 2, Enabled: true,
			JSONData:       map[string]any{"new": true},
			SecureJSONData: map[string]string{"drop": "", "rotate": "after"},
		})
		require.NoError(t, err)

		require.Len(t, api.writes, 1)
		require.Equal(t, "update", api.writes[0].verb)
		require.Equal(t, authlib.TypeAccessPolicy, api.writes[0].requester.GetIdentityType(), "without a caller, the service writes")
		obj := api.stored("org-2")
		require.Equal(t, map[string]any{"new": true}, obj.Spec.JsonData.Object, "jsonData is replaced")
		require.Equal(t, before.Secure["keep"], obj.Secure["keep"])
		require.Equal(t, resource.InlineSecureValues{
			"keep":   {Name: before.Secure["keep"].Name},
			"drop":   {Remove: true},
			"rotate": {Create: resource.NewSecretValue("after")},
		}, api.writes[0].secure, "kept values are sent by name")
		require.NotContains(t, obj.Secure, "drop")
		require.NotEqual(t, before.Secure["rotate"], obj.Secure["rotate"])
		require.Empty(t, *s.events, "enabled did not change")

		dto, err := s.GetPluginSettingByPluginID(context.Background(), &pluginsettings.GetByPluginIDArgs{PluginID: pluginID, OrgID: 2})
		require.NoError(t, err)
		require.True(t, dto.SecureValueNames)
		require.Equal(t, map[string]string{"keep": "kept", "rotate": "after"}, s.DecryptedValues(dto))
	})

	t.Run("passes the API's status errors on", func(t *testing.T) {
		api := newUnifiedAPI()
		api.err = apierrors.NewForbidden(settingsGR, apppluginV0.INSTANCE_NAME, errors.New("locked"))
		s := newTestService(newLegacy(nil), fakeRegistry{pluginID: app(pluginID)}, fakeModes{pluginID: contract.StorageModeUnified}, api, api)
		err := s.UpdatePluginSetting(userContext(), &pluginsettings.UpdateArgs{PluginID: pluginID, OrgID: 1})
		var status *apierrors.StatusError
		require.ErrorAs(t, err, &status)
		require.Equal(t, int32(http.StatusForbidden), status.ErrStatus.Code)
	})
}

func TestUnifiedReads(t *testing.T) {
	api := newUnifiedAPI()
	api.put("default", &apppluginV0.Settings{
		Spec:   apppluginV0.SettingsSpec{Enabled: true, JsonData: common.Unstructured{Object: map[string]any{"url": "http://x"}}},
		Secure: resource.InlineSecureValues{"token": {Create: resource.NewSecretValue("secret")}},
	})
	api.objects["default"].Annotations = map[string]string{pluginsettings.AnnoKeyPluginVersion: "2.0.0"}
	legacy := newLegacy(map[string]*pluginsettings.DTO{
		pluginID:     {OrgID: 1, PluginID: pluginID, Enabled: false},
		"legacy-app": {OrgID: 1, PluginID: "legacy-app", Enabled: true},
	})
	registry := fakeRegistry{pluginID: app(pluginID), "legacy-app": app("legacy-app")}
	s := newTestService(legacy, registry, fakeModes{pluginID: contract.StorageModeUnified}, api, api)

	dto, err := s.GetPluginSettingByPluginID(context.Background(), &pluginsettings.GetByPluginIDArgs{PluginID: pluginID, OrgID: 1})
	require.NoError(t, err)
	require.Equal(t, pluginID, dto.PluginID)
	require.Equal(t, int64(1), dto.OrgID)
	require.True(t, dto.Enabled)
	require.Equal(t, "2.0.0", dto.PluginVersion)
	require.Equal(t, map[string]any{"url": "http://x"}, dto.JSONData)
	require.Equal(t, []byte(api.objects["default"].Secure["token"].Name), dto.SecureJSONData["token"])
	require.Equal(t, map[string]string{"token": "secret"}, s.DecryptedValues(dto))

	_, err = s.GetPluginSettingByPluginID(context.Background(), &pluginsettings.GetByPluginIDArgs{PluginID: pluginID, OrgID: 2})
	require.ErrorIs(t, err, pluginsettings.ErrPluginSettingNotFound)

	legacyDTO := &pluginsettings.DTO{SecureJSONData: map[string][]byte{"k": []byte("v")}}
	require.Equal(t, map[string]string{"k": "legacy:v"}, s.DecryptedValues(legacyDTO), "SQL rows decrypt with the legacy service")

	t.Run("lists SQL rows for other plugins and stored objects for unified ones", func(t *testing.T) {
		api.others = map[string][]*apppluginV0.Settings{
			// Not installed, and stored for a plugin still read from SQL.
			"default": {
				{ObjectMeta: metav1.ObjectMeta{Name: "removed-app"}, Spec: apppluginV0.SettingsSpec{Enabled: true}},
				{ObjectMeta: metav1.ObjectMeta{Name: "legacy-app"}, Spec: apppluginV0.SettingsSpec{Enabled: false}},
			},
		}
		writes := len(api.writes)

		api.lists = nil
		infos, err := s.GetPluginSettings(context.Background(), &pluginsettings.GetArgs{OrgID: 1})
		require.NoError(t, err)
		require.ElementsMatch(t, []*pluginsettings.InfoDTO{
			{PluginID: "legacy-app", OrgID: 1, Enabled: true},
			{PluginID: pluginID, OrgID: 1, Enabled: true, PluginVersion: "2.0.0"},
		}, infos)
		require.Len(t, api.lists, 1, "one list per org, whatever the number of plugins")
		require.Equal(t, "default", api.lists[0].Namespace)

		api.lists = nil
		infos, err = s.GetPluginSettings(context.Background(), &pluginsettings.GetArgs{})
		require.NoError(t, err)
		require.ElementsMatch(t, []*pluginsettings.InfoDTO{
			{PluginID: "legacy-app", OrgID: 1, Enabled: true},
			{PluginID: pluginID, OrgID: 1, Enabled: true, PluginVersion: "2.0.0"},
		}, infos)
		require.Len(t, api.lists, 2, "all orgs: one list each")
		require.Equal(t, writes, len(api.writes))
		api.others = nil
	})

	t.Run("records the plugin version on the object", func(t *testing.T) {
		require.NoError(t, s.UpdatePluginSettingPluginVersion(context.Background(), &pluginsettings.UpdatePluginVersionArgs{PluginID: pluginID, OrgID: 1, PluginVersion: "3.0.0"}))
		require.Equal(t, "3.0.0", api.stored("default").Annotations[pluginsettings.AnnoKeyPluginVersion])
		require.Empty(t, legacy.versions)
		require.NoError(t, s.UpdatePluginSettingPluginVersion(context.Background(), &pluginsettings.UpdatePluginVersionArgs{PluginID: pluginID, OrgID: 2, PluginVersion: "3.0.0"}),
			"no settings, nothing to record")
	})
}

func TestDecryptedValuesCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newUnifiedAPI()
		api.put("default", &apppluginV0.Settings{Secure: resource.InlineSecureValues{"token": {Create: resource.NewSecretValue("one")}}})
		s := newTestService(newLegacy(nil), fakeRegistry{pluginID: app(pluginID)}, fakeModes{pluginID: contract.StorageModeUnified}, api, api)
		dto, err := s.GetPluginSettingByPluginID(context.Background(), &pluginsettings.GetByPluginIDArgs{PluginID: pluginID, OrgID: 1})
		require.NoError(t, err)
		require.Equal(t, "one", s.DecryptedValues(dto)["token"])

		name := string(dto.SecureJSONData["token"])
		api.values[name] = "changed behind the cache"
		require.Equal(t, "one", s.DecryptedValues(dto)["token"])

		time.Sleep(decryptedTTL)
		require.Equal(t, "changed behind the cache", s.DecryptedValues(dto)["token"])
	})
}

func TestProvisioningMerge(t *testing.T) {
	manager := &utils.ManagerProperties{Kind: utils.ManagerKindFileProvisioning, Identity: "apps.yaml"}

	t.Run("unified: replaces only what the manager set before", func(t *testing.T) {
		api := newUnifiedAPI()
		api.put("default", &apppluginV0.Settings{
			Spec: apppluginV0.SettingsSpec{Enabled: true, JsonData: common.Unstructured{Object: map[string]any{
				"userKey": "mine", "managedOld": "gone", "managedKept": "before",
			}}},
			Secure: resource.InlineSecureValues{
				"userSecret":    {Create: resource.NewSecretValue("u")},
				"managedSecret": {Create: resource.NewSecretValue("m")},
			},
		})
		api.objects["default"].Annotations = map[string]string{
			utils.AnnoKeyManagerKind:              string(utils.ManagerKindFileProvisioning),
			utils.AnnoKeyManagerIdentity:          "apps.yaml",
			settingsschema.AnnoKeyManagedKeys:     settingsschema.FormatManagedKeys([]string{"managedOld", "managedKept"}),
			settingsschema.AnnoKeyManagedSecrets:  settingsschema.FormatManagedKeys([]string{"managedSecret"}),
			utils.AnnoKeyManagerAllowsEdits:       "true",
			"unrelated.example.com/annotation-ok": "kept",
		}
		userSecret := api.stored("default").Secure["userSecret"]
		s := newTestService(newLegacy(nil), fakeRegistry{pluginID: app(pluginID)}, fakeModes{pluginID: contract.StorageModeUnified}, api, api)

		err := s.UpdatePluginSetting(userContext(), &pluginsettings.UpdateArgs{
			PluginID: pluginID, OrgID: 1, Enabled: true, Manager: manager,
			JSONData:       map[string]any{"managedKept": "after", "managedNew": 1},
			SecureJSONData: map[string]string{"apiKey": "k"},
		})
		require.NoError(t, err)

		require.Len(t, api.writes, 1)
		require.Equal(t, "apps.yaml", api.writes[0].fieldManager)
		require.Equal(t, authlib.TypeAccessPolicy, api.writes[0].requester.GetIdentityType(), "manager writes run as the service")
		obj := api.stored("default")
		require.Equal(t, map[string]any{"userKey": "mine", "managedKept": "after", "managedNew": float64(1)}, obj.Spec.JsonData.Object)
		require.Equal(t, `["managedKept","managedNew"]`, obj.Annotations[settingsschema.AnnoKeyManagedKeys])
		require.Equal(t, `["apiKey"]`, obj.Annotations[settingsschema.AnnoKeyManagedSecrets])
		require.Equal(t, string(utils.ManagerKindFileProvisioning), obj.Annotations[utils.AnnoKeyManagerKind])
		require.Equal(t, "apps.yaml", obj.Annotations[utils.AnnoKeyManagerIdentity])
		require.NotContains(t, obj.Annotations, utils.AnnoKeyManagerAllowsEdits)
		require.Equal(t, "kept", obj.Annotations["unrelated.example.com/annotation-ok"])
		require.Equal(t, userSecret, obj.Secure["userSecret"])
		require.NotContains(t, obj.Secure, "managedSecret", "a secret the file no longer sets is removed")
		require.NotEmpty(t, obj.Secure["apiKey"].Name)
	})

	t.Run("a user write keeps the manager annotations", func(t *testing.T) {
		api := newUnifiedAPI()
		api.put("default", &apppluginV0.Settings{})
		api.objects["default"].Annotations = map[string]string{
			utils.AnnoKeyManagerKind:          string(utils.ManagerKindFileProvisioning),
			utils.AnnoKeyManagerIdentity:      "apps.yaml",
			settingsschema.AnnoKeyManagedKeys: `["a"]`,
		}
		s := newTestService(newLegacy(nil), fakeRegistry{pluginID: app(pluginID)}, fakeModes{pluginID: contract.StorageModeUnified}, api, api)
		require.NoError(t, s.UpdatePluginSetting(userContext(), &pluginsettings.UpdateArgs{PluginID: pluginID, OrgID: 1, JSONData: map[string]any{"a": 2}}))
		obj := api.stored("default")
		require.Equal(t, "apps.yaml", obj.Annotations[utils.AnnoKeyManagerIdentity])
		require.Equal(t, `["a"]`, obj.Annotations[settingsschema.AnnoKeyManagedKeys])
		require.Equal(t, "", api.writes[0].fieldManager)
	})

	t.Run("legacy: SQL is written as before", func(t *testing.T) {
		legacy := newLegacy(nil)
		s := newTestService(legacy, fakeRegistry{pluginID: app(pluginID)}, fakeModes{pluginID: contract.StorageModeLegacy}, newUnifiedAPI(), nil)
		args := &pluginsettings.UpdateArgs{PluginID: pluginID, OrgID: 1, Manager: manager, JSONData: map[string]any{"a": 1}}
		require.NoError(t, s.UpdatePluginSetting(context.Background(), args))
		require.Equal(t, []*pluginsettings.UpdateArgs{args}, legacy.updates)
	})
}

// In DualWrite mode the facade writes through the API, whose dual writer
// writes SQL through its own legacy store. That store is on the SQL service
// (router.SQLPluginSettings), so the write reaches SQL exactly once and never
// comes back to the facade.
func TestDualWriteReachesSQLOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := setting.NewCfg()
		cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
			settingsGroupResource(pluginID).String(): {DualWriterMode: 1},
		}
		sql := newLegacy(nil)
		unifiedSQL := newLegacy(nil) // stands in for unified storage
		storage, err := dualwrite.ProvideServiceForTests(cfg).NewStorage(settingsGroupResource(pluginID),
			appsettings.NewLegacySettingsStore(pluginID, pluginID, sql),
			appsettings.NewLegacySettingsStore(pluginID, pluginID, unifiedSQL))
		require.NoError(t, err)

		s := newTestService(sql, fakeRegistry{pluginID: app(pluginID)}, fakeModes{pluginID: contract.StorageModeDualWrite}, storageClients{store: storage}, nil)
		err = s.UpdatePluginSetting(userContext(), &pluginsettings.UpdateArgs{
			PluginID: pluginID, OrgID: 1, Enabled: true, PluginVersion: "1.0.0",
			JSONData:       map[string]any{"a": 1},
			SecureJSONData: map[string]string{"token": "secret"},
		})
		require.NoError(t, err)
		synctest.Wait()

		require.Equal(t, 1, sql.updateCount())
		require.Equal(t, map[string]string{"token": "secret"}, sql.updates[0].SecureJSONData)
		require.Equal(t, []*pluginsettings.UpdatePluginVersionArgs{{PluginID: pluginID, OrgID: 1, PluginVersion: "1.0.0"}}, sql.versions,
			"the settings object has no plugin version, so it is restored in SQL")

		dto, err := s.GetPluginSettingByPluginID(context.Background(), &pluginsettings.GetByPluginIDArgs{PluginID: pluginID, OrgID: 1})
		require.NoError(t, err)
		require.Equal(t, map[string]any{"a": float64(1)}, dto.JSONData, "SQL stays authoritative")
	})
}

func TestAwaitRouter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		router := &fakeRouter{}
		c := newRoutedClients(nil, router)
		done := make(chan error, 1)
		go func() { done <- c.awaitRouter(context.Background()) }()

		time.Sleep(time.Second)
		synctest.Wait()
		require.Empty(t, done, "waits while the router has not loaded the settings APIs")

		router.ready.Store(true)
		time.Sleep(routerPollInterval)
		require.NoError(t, <-done)

		router.ready.Store(false)
		require.NoError(t, c.awaitRouter(context.Background()), "once served, the router keeps the plugin groups")

		c = newRoutedClients(nil, &fakeRouter{})
		require.Error(t, c.awaitRouter(context.Background()), "gives up after routerWaitTimeout")
	})
}
