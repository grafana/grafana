package appsettings

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana-app-sdk/resource"
	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
	"github.com/grafana/grafana/pkg/storage/unified/migrations"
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
