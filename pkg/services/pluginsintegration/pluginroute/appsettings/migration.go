package appsettings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana-app-sdk/resource"
	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	secret "github.com/grafana/grafana/pkg/registry/apis/secret/contracts"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
	"github.com/grafana/grafana/pkg/storage/unified/migrations"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// appPluginIDSuffix ends the ID of every app plugin. The legacy plugin_setting
// table also holds the rows of panels and data sources, which are not migrated.
const appPluginIDSuffix = "-app"

// SettingsMigrator migrates app plugin settings from the legacy plugin_setting table.
type SettingsMigrator interface {
	MigrateSettings(ctx context.Context, orgId int64, opts migrations.MigrateOptions, stream resourcepb.BulkStore_BulkProcessClient) error
}

type settingsMigrator struct {
	settings pluginsettings.Service
	plugins  pluginstore.Store
	secrets  secret.InlineSecureValueSupport
}

// ProvideSettingsMigrator creates a SettingsMigrator for use in wire DI.
func ProvideSettingsMigrator(
	settings pluginsettings.Service,
	plugins pluginstore.Store,
	secrets secret.InlineSecureValueSupport,
) SettingsMigrator {
	return &settingsMigrator{settings: settings, plugins: plugins, secrets: secrets}
}

// SettingsMigration returns the MigrationDefinition for app plugin settings. Every
// app plugin's settings are stored in the plugins.grafana.app collection, named by
// the plugin ID (see apistore.SharedStorage), so a single resource covers all of them.
func SettingsMigration(m SettingsMigrator) migrations.MigrationDefinition {
	gr := schema.GroupResource{Group: apppluginV0.GROUP, Resource: apppluginV0.APP_RESOURCE_NAME}
	return migrations.MigrationDefinition{
		ID:          "appsettings",
		MigrationID: "app plugin settings migration",
		Resources: []migrations.ResourceInfo{{
			GroupResource: gr,
			LockTables:    []string{"plugin_setting"},
			FloorVersion:  apppluginV0.VERSION,
		}},
		Migrators: map[schema.GroupResource]migrations.MigratorFunc{
			gr: m.MigrateSettings,
		},
		Validators: []migrations.ValidatorFactory{
			migrations.CountValidation(gr, migrations.CountValidationOptions{
				Table: "plugin_setting",
				Where: "org_id = ? AND enabled = true AND plugin_id LIKE '%" + appPluginIDSuffix + "'",
			}),
		},
		// plugin_setting is still used by the legacy plugin settings.
		RenameTables: []string{},
	}
}

// MigrateSettings streams the settings of every enabled app plugin in the org as
// unified storage objects. Settings that exist are enabled, so disabled rows are left
// out, except for auto-enabled plugins, which are always enabled.
func (m *settingsMigrator) MigrateSettings(ctx context.Context, orgId int64, opts migrations.MigrateOptions, stream resourcepb.BulkStore_BulkProcessClient) error {
	opts.Progress(-1, "migrating app plugin settings...")
	infos, err := m.settings.GetPluginSettings(ctx, &pluginsettings.GetArgs{OrgID: orgId})
	if err != nil {
		return err
	}

	// Clean up any existing secrets in the MT secret service
	if err = m.secrets.DeleteWhenOwnedByResource(ctx, common.ObjectReference{
		APIGroup:   apppluginV0.GROUP,
		APIVersion: apppluginV0.VERSION,
		Namespace:  opts.Namespace,
		Kind:       "Settings",
		Name:       "*",
		UID:        "*",
	}, "*"); err != nil {
		return fmt.Errorf("error deleting app plugin settings secrets: %w", err)
	}

	count := 0
	for _, info := range infos {
		if !strings.HasSuffix(info.PluginID, appPluginIDSuffix) {
			continue
		}
		if !info.Enabled {
			if p, ok := m.plugins.Plugin(ctx, info.PluginID); !ok || !p.AutoEnabled {
				continue
			}
		}

		obj, err := m.settingsObject(ctx, orgId, opts.Namespace, info.PluginID)
		if err != nil {
			return err
		}
		body, err := json.Marshal(obj)
		if err != nil {
			return fmt.Errorf("marshaling settings of %s: %w", info.PluginID, err)
		}

		req := &resourcepb.BulkRequest{
			Key: &resourcepb.ResourceKey{
				Namespace: opts.Namespace,
				Group:     apppluginV0.GROUP,
				Resource:  apppluginV0.APP_RESOURCE_NAME,
				Name:      info.PluginID,
			},
			Value:  body,
			Action: resourcepb.BulkRequest_ADDED,
		}
		opts.Progress(count, fmt.Sprintf("%s (%d) %s", info.PluginID, len(req.Value), req.Key))
		count++

		if err := stream.Send(req); err != nil {
			if errors.Is(err, io.EOF) {
				err = nil
			}
			return err
		}
	}

	opts.Progress(-2, fmt.Sprintf("finished app plugin settings... (%d)", count))
	return nil
}

func (m *settingsMigrator) settingsObject(ctx context.Context, orgId int64, namespace, pluginID string) (*apppluginV0.Settings, error) {
	ps, err := m.settings.GetPluginSettingByPluginID(ctx, &pluginsettings.GetByPluginIDArgs{PluginID: pluginID, OrgID: orgId})
	if err != nil {
		return nil, fmt.Errorf("reading settings of %s: %w", pluginID, err)
	}
	jsonData := ps.JSONData
	if jsonData == nil {
		jsonData = map[string]any{}
	}
	obj := &apppluginV0.Settings{
		TypeMeta: metav1.TypeMeta{
			APIVersion: apppluginV0.GROUP + "/" + apppluginV0.VERSION,
			Kind:       "Settings",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      pluginID,
			Namespace: namespace,
			UID:       getLegacySettingsUID(orgId, pluginID),
		},
		Spec: common.Unstructured{Object: jsonData},
	}
	if !ps.Updated.IsZero() {
		obj.CreationTimestamp = metav1.NewTime(ps.Updated)
	}

	decrypted := m.settings.DecryptedValues(ctx, ps)
	// The legacy service logs decryption failures and returns an empty map.
	// Refuse to complete migration if that would silently discard stored secrets.
	for key, encrypted := range ps.SecureJSONData {
		if _, ok := decrypted[key]; len(encrypted) > 0 && !ok {
			return nil, fmt.Errorf("decrypting secret %q of %s: no decrypted value returned", key, pluginID)
		}
	}
	objRef := common.ObjectReference{
		APIGroup:   apppluginV0.GROUP,
		APIVersion: apppluginV0.VERSION,
		Kind:       "Settings",
		Namespace:  namespace,
		Name:       pluginID,
		UID:        obj.UID,
	}
	for key, value := range decrypted {
		if value == "" {
			continue // removed keys are stored as an empty value
		}
		name, err := m.secrets.CreateInline(ctx, objRef, resource.NewSecretValue(value), nil)
		if err != nil {
			return nil, fmt.Errorf("creating secret %q of %s: %w", key, pluginID, err)
		}
		if name == "" {
			return nil, fmt.Errorf("did not create a new secret for %q of %s", key, pluginID)
		}
		if obj.Secure == nil {
			obj.Secure = resource.InlineSecureValues{}
		}
		obj.Secure[key] = resource.InlineSecureValue{Name: name}
	}
	return obj, nil
}
