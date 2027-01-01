package appsettings

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/grafana/grafana-app-sdk/resource"
	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/registry/apis/secret/contracts"
	"github.com/grafana/grafana/pkg/registry/apis/secret/encryption/manager"
	"github.com/grafana/grafana/pkg/registry/apis/secret/inline"
	"github.com/grafana/grafana/pkg/registry/apis/secret/testutils"
	"github.com/grafana/grafana/pkg/registry/apis/secret/xkube"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/migrations"
	unifiedresource "github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

type recordingStream struct {
	resourcepb.BulkStore_BulkProcessClient
	sent []*resourcepb.BulkRequest
}

func (s *recordingStream) Send(req *resourcepb.BulkRequest) error {
	s.sent = append(s.sent, req)
	return nil
}

type recordingSecrets struct {
	created []string
	deleted []common.ObjectReference
}

func (s *recordingSecrets) CanReference(context.Context, common.ObjectReference, ...string) error {
	return nil
}

func (s *recordingSecrets) CreateInline(_ context.Context, owner common.ObjectReference, value resource.RawSecureValue, _ *string) (string, error) {
	s.created = append(s.created, owner.Name+"="+value.DangerouslyExposeAndConsumeValue())
	return "secret-" + owner.Name + "-" + string(rune('a'+len(s.created))), nil
}

func (s *recordingSecrets) DeleteWhenOwnedByResource(_ context.Context, owner common.ObjectReference, _ ...string) error {
	s.deleted = append(s.deleted, owner)
	return nil
}

func TestSettingsMigration(t *testing.T) {
	def := SettingsMigration(&settingsMigrator{})
	require.Equal(t, "app.plugins.grafana.app", def.ConfigResources()[0])
	require.Equal(t, []string{"plugin_setting"}, def.GetLockTables())
}

func TestMigrateSettings(t *testing.T) {
	settings := &pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{
		"enabled-app": {PluginID: "enabled-app", OrgID: 1, Enabled: true,
			JSONData:       map[string]any{"url": "https://example.com"},
			SecureJSONData: map[string][]byte{"apiKey": []byte("plain"), "removed": []byte("")}},
		"no-data-app":  {PluginID: "no-data-app", OrgID: 1, Enabled: true},
		"disabled-app": {PluginID: "disabled-app", OrgID: 1, Enabled: false, JSONData: map[string]any{"a": "b"}},
		"auto-app":     {PluginID: "auto-app", OrgID: 1, Enabled: false, JSONData: map[string]any{"kept": true}},
		"some-panel":   {PluginID: "some-panel", OrgID: 1, Enabled: true},
	}}
	store := pluginstore.NewFakePluginStore(pluginstore.Plugin{JSONData: plugins.JSONData{ID: "auto-app", AutoEnabled: true}})
	secrets := &recordingSecrets{}
	stream := &recordingStream{}

	err := (&settingsMigrator{settings: settings, plugins: store, secrets: secrets}).MigrateSettings(t.Context(), 1,
		migrations.MigrateOptions{Namespace: "default", Progress: func(int, string) {}}, stream)
	require.NoError(t, err)

	require.Len(t, secrets.deleted, 1, "secrets from an earlier attempt are removed")
	require.Equal(t, "Settings", secrets.deleted[0].Kind)
	require.Equal(t, []string{"enabled-app=plain"}, secrets.created, "removed keys have no secret")

	byName := map[string]*apppluginV0.Settings{}
	for _, req := range stream.sent {
		require.Equal(t, apppluginV0.GROUP, req.Key.Group)
		require.Equal(t, apppluginV0.APP_RESOURCE_NAME, req.Key.Resource)
		require.Equal(t, "default", req.Key.Namespace)
		require.Equal(t, resourcepb.BulkRequest_ADDED, req.Action)
		obj := &apppluginV0.Settings{}
		require.NoError(t, json.Unmarshal(req.Value, obj))
		require.Equal(t, req.Key.Name, obj.Name, "the object is named by the plugin ID")
		require.Equal(t, apppluginV0.GROUP+"/"+apppluginV0.VERSION, obj.APIVersion)
		require.Equal(t, getLegacySettingsUID(1, obj.Name), obj.UID)
		byName[obj.Name] = obj
	}

	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	slices.Sort(names)
	require.Equal(t, []string{"auto-app", "enabled-app", "no-data-app"}, names,
		"disabled settings and other plugin types are left out, auto-enabled plugins are kept")

	require.Equal(t, map[string]any{"url": "https://example.com"}, byName["enabled-app"].Spec.Object)
	require.Len(t, byName["enabled-app"].Secure, 1)
	require.NotEmpty(t, byName["enabled-app"].Secure["apiKey"].Name)
	require.Equal(t, map[string]any{}, byName["no-data-app"].Spec.Object)
	require.Empty(t, byName["no-data-app"].Secure)
	require.Equal(t, map[string]any{"kept": true}, byName["auto-app"].Spec.Object)
}

type failedDecryptionSettings struct {
	pluginsettings.Service
}

func (failedDecryptionSettings) DecryptedValues(context.Context, *pluginsettings.DTO) map[string]string {
	return map[string]string{}
}

func TestMigrateSettings_DecryptionFailure(t *testing.T) {
	settings := failedDecryptionSettings{Service: &pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{
		"enabled-app": {PluginID: "enabled-app", OrgID: 1, Enabled: true,
			SecureJSONData: map[string][]byte{"apiKey": []byte("encrypted")}},
	}}}
	stream := &recordingStream{}
	secrets := &recordingSecrets{}
	m := &settingsMigrator{settings: settings, plugins: pluginstore.NewFakePluginStore(), secrets: secrets}
	err := m.MigrateSettings(t.Context(), 1, migrations.MigrateOptions{
		Namespace: "default", Progress: func(int, string) {},
	}, stream)
	require.ErrorContains(t, err, "decrypting secret")
	require.Empty(t, stream.sent, "settings must not be migrated without their secrets")
	require.Empty(t, secrets.created)
}

func TestMigrateSettings_SQLiteTransaction(t *testing.T) {
	t.Setenv("GRAFANA_TEST_DB", "sqlite3")
	tracer := noop.NewTracerProvider().Tracer("test")
	cfg := setting.NewCfg()
	cfg.SecretsManagement.DataKeysCacheTTL = time.Hour
	cache := manager.ProvideOSSDataKeyCache(tracer, cfg)
	tu := testutils.Setup(t, testutils.WithMutateCfg(func(cfg *testutils.SetupConfig) {
		cfg.DataKeyCache = cache
	}))
	ctx := testutils.CreateUserAuthContext(t.Context(), "default", nil)
	settings := &pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{
		"enabled-app": {PluginID: "enabled-app", OrgID: 1, Enabled: true,
			SecureJSONData: map[string][]byte{"apiKey": []byte("plain")}},
	}}
	m := &settingsMigrator{
		settings: settings,
		plugins:  pluginstore.NewFakePluginStore(),
		secrets:  inline.NewLocalInlineSecureValueService(tracer, tu.SecureValueService, nil),
	}
	db := tu.SQLStore.GetEngine().DB().DB
	_, err := db.ExecContext(ctx, "CREATE TABLE app_settings_migration_lock (id INTEGER)")
	require.NoError(t, err)

	var previousSecret string
	for _, attempt := range []string{"rollback", "commit", "rollback replacement", "replace"} {
		if !t.Run(attempt, func(t *testing.T) {
			tx, err := db.BeginTx(ctx, nil)
			require.NoError(t, err)
			t.Cleanup(func() { _ = tx.Rollback() })
			_, err = tx.ExecContext(ctx, "INSERT INTO app_settings_migration_lock VALUES (1)")
			require.NoError(t, err)
			txCtx := unifiedresource.ContextWithTransaction(ctx, tx)
			stream := &recordingStream{}
			require.NoError(t, m.MigrateSettings(txCtx, 1, migrations.MigrateOptions{
				Namespace: "default", Progress: func(int, string) {},
			}, stream))
			require.Len(t, stream.sent, 1)
			obj := &apppluginV0.Settings{}
			require.NoError(t, json.Unmarshal(stream.sent[0].Value, obj))
			name := obj.Secure["apiKey"].Name
			sv, err := tu.SecureValueService.Read(txCtx, xkube.Namespace("default"), name)
			require.NoError(t, err)
			stored, err := tu.EncryptedValueStorage.Get(txCtx, xkube.Namespace("default"), name, sv.Status.Version)
			require.NoError(t, err)
			value, err := tu.EncryptionManager.Decrypt(txCtx, xkube.Namespace("default"), stored.EncryptedPayload, contracts.EncryptionOption{})
			require.NoError(t, err)
			require.Equal(t, "plain", string(value))
			_, cached, err := cache.GetById(ctx, "default", stored.DataKeyID)
			require.NoError(t, err)
			require.False(t, cached, "uncommitted keys must not enter the cache through encryption or decryption")
			if attempt == "rollback" || attempt == "rollback replacement" {
				require.NoError(t, tx.Rollback())
				_, err = tu.SecureValueService.Read(ctx, xkube.Namespace("default"), name)
				require.ErrorIs(t, err, contracts.ErrSecureValueNotFound)
				if previousSecret != "" {
					_, err = tu.SecureValueService.Read(ctx, xkube.Namespace("default"), previousSecret)
					require.NoError(t, err, "rolling back cleanup must preserve the previous secret")
				}
				return
			}
			require.NoError(t, tx.Commit())
			stored, err = tu.EncryptedValueStorage.Get(ctx, xkube.Namespace("default"), name, sv.Status.Version)
			require.NoError(t, err)
			// Bypass the cache to prove the key survived the transaction alongside the secret.
			value, err = tu.EncryptionManager.Decrypt(ctx, xkube.Namespace("default"), stored.EncryptedPayload, contracts.EncryptionOption{SkipCache: true})
			require.NoError(t, err)
			require.Equal(t, "plain", string(value))
			if previousSecret != "" {
				_, err = tu.SecureValueService.Read(ctx, xkube.Namespace("default"), previousSecret)
				require.ErrorIs(t, err, contracts.ErrSecureValueNotFound)
			}
			previousSecret = name
		}) {
			return
		}
	}
}
