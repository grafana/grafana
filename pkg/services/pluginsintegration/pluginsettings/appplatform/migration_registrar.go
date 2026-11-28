package appplatform

import (
	"k8s.io/apimachinery/pkg/runtime/schema"

	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings/appplatform/migrator"
	"github.com/grafana/grafana/pkg/storage/unified/migrations"
)

// PluginSettingsMigration returns the MigrationDefinition that copies every
// org's app plugin settings to unified storage. All app plugins share the
// plugins.grafana.app collection, each stored under its plugin ID (see
// apistore.SharedStorage). A plugin's settings API reads them once its storage
// mode is Unified, which config sets per plugin or for every app.
func PluginSettingsMigration(m migrator.PluginSettingsMigrator) migrations.MigrationDefinition {
	gr := schema.GroupResource{Group: apppluginV0.GROUP, Resource: apppluginV0.APP_RESOURCE_NAME}

	return migrations.MigrationDefinition{
		ID:          "pluginsettings",
		MigrationID: "plugin settings migration",
		Resources: []migrations.ResourceInfo{
			{
				GroupResource: gr,
				LockTables:    []string{migrator.Table},
				FloorVersion:  apppluginV0.VERSION,
			},
		},
		Migrators: map[schema.GroupResource]migrations.MigratorFunc{
			gr: m.MigratePluginSettings,
		},
		Validators: []migrations.ValidatorFactory{
			migrations.CountValidation(gr, migrations.CountValidationOptions{
				Table: migrator.Table,
				Where: migrator.Where,
			}),
		},
		// Plugins whose settings are not in Unified mode still use the table.
		RenameTables: []string{},
	}
}
