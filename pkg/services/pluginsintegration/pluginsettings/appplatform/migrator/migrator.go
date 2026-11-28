// Package migrator copies app plugin settings from the plugin_setting table to
// unified storage.
package migrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/google/uuid"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/storage/unified/migrations"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// Table is the legacy table the settings are read from. It is kept after the
// migration: plugins whose settings stay in Legacy or DualWrite mode still use it,
// and it holds the secure values until they are copied.
const Table = "plugin_setting"

// PluginSettingsMigrator migrates the plugin settings of one org.
type PluginSettingsMigrator interface {
	MigratePluginSettings(ctx context.Context, orgID int64, opts migrations.MigrateOptions, stream resourcepb.BulkStore_BulkProcessClient) error
}

type pluginSettingsMigrator struct {
	sql db.DB
}

func ProvidePluginSettingsMigrator(sql db.DB) PluginSettingsMigrator {
	return &pluginSettingsMigrator{sql: sql}
}

// Where selects the rows of one org that have a settings API: only app
// plugins, whose IDs have a hyphen and no dots, have one. The count validator
// uses it too, so both see the same rows.
const Where = "org_id = ? AND plugin_id LIKE '%-%' AND plugin_id NOT LIKE '%.%'"

func (m *pluginSettingsMigrator) rows(ctx context.Context, orgID int64) ([]pluginsettings.PluginSetting, error) {
	var rows []pluginsettings.PluginSetting
	// The migration's session is in ctx, so the read is part of its transaction.
	err := m.sql.WithDbSession(ctx, func(sess *db.Session) error {
		return sess.Table(Table).Where(Where, orgID).Asc("id").Find(&rows)
	})
	return rows, err
}

// MigratePluginSettings writes each app plugin's settings of the org as the
// object the settings API stores: the shared group, named by the plugin ID.
// Rows are read before any is sent, so no cursor is held while the stream
// waits.
//
// Secure values are not created here: on SQLite the migration holds the
// database's only write transaction, and the secret store writes on its own
// connection, so each value would wait for the lock until it times out. The
// object lists the keys instead, and the settings service copies them from
// SQL through the settings API once it is served.
func (m *pluginSettingsMigrator) MigratePluginSettings(ctx context.Context, orgID int64, opts migrations.MigrateOptions, stream resourcepb.BulkStore_BulkProcessClient) error {
	opts.Progress(-1, "migrating plugin settings...")
	rows, err := m.rows(ctx, orgID)
	if err != nil {
		return fmt.Errorf("reading plugin settings of org %d: %w", orgID, err)
	}

	count := 0
	for _, row := range rows {
		body, err := json.Marshal(toObject(row, opts.Namespace))
		if err != nil {
			return fmt.Errorf("org %d plugin %s: %w", orgID, row.PluginId, err)
		}
		req := &resourcepb.BulkRequest{
			Key: &resourcepb.ResourceKey{
				Namespace: opts.Namespace,
				Group:     apppluginV0.GROUP,
				Resource:  apppluginV0.APP_RESOURCE_NAME,
				Name:      row.PluginId,
			},
			Value:  body,
			Action: resourcepb.BulkRequest_ADDED,
		}
		opts.Progress(count, fmt.Sprintf("%s (%d)", row.PluginId, len(body)))
		if err := stream.Send(req); err != nil {
			if errors.Is(err, io.EOF) {
				opts.Progress(count, fmt.Sprintf("stream EOF/cancelled. index=%d", count))
			}
			return fmt.Errorf("org %d plugin %s: %w", orgID, row.PluginId, err)
		}
		count++
	}
	opts.Progress(-2, fmt.Sprintf("finished plugin settings... (%d)", count))
	return nil
}

var kind = apppluginV0.SettingsResourceInfo.GroupVersionKind().Kind

func toObject(row pluginsettings.PluginSetting, namespace string) *apppluginV0.Settings {
	obj := &apppluginV0.Settings{
		TypeMeta: metav1.TypeMeta{
			APIVersion: apppluginV0.GROUP + "/" + apppluginV0.VERSION,
			Kind:       kind,
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:              row.PluginId,
			Namespace:         namespace,
			UID:               types.UID(uuid.NewString()),
			CreationTimestamp: metav1.NewTime(row.Created),
		},
		Spec: apppluginV0.SettingsSpec{
			Enabled:  row.Enabled,
			JsonData: common.Unstructured{Object: row.JsonData},
		},
	}
	annotations := map[string]string{}
	if row.PluginVersion != "" {
		annotations[pluginsettings.AnnoKeyPluginVersion] = row.PluginVersion
	}
	// Keys are listed without decrypting their values, which would need the
	// encryption keys stored in the database. A value SQL keeps as cleared
	// is listed too; the copy skips it.
	var keys []string
	for key, value := range row.SecureJsonData {
		if len(value) > 0 {
			keys = append(keys, key)
		}
	}
	if len(keys) > 0 {
		slices.Sort(keys)
		// Marshalling strings cannot fail.
		listed, _ := json.Marshal(keys)
		annotations[pluginsettings.AnnoKeyLegacySecrets] = string(listed)
	}
	if len(annotations) > 0 {
		obj.Annotations = annotations
	}
	return obj
}
