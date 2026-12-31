package conversion

import (
	"context"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"k8s.io/apimachinery/pkg/conversion"

	"github.com/grafana/authlib/types"
	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	"github.com/grafana/grafana/apps/dashboard/pkg/migration"
	"github.com/grafana/grafana/apps/dashboard/pkg/migration/schemaversion"
)

// migrateV0Dashboard migrates a v0 dashboard object to the target schema version.
// This is used to ensure the dashboard structure is consistent before converting between k8s API versions.
type migrateDashboardFunc func(context.Context, map[string]interface{}, int) error

func migrateV0Dashboard(ctx context.Context, dashboardObject map[string]interface{}, targetVersion int, migrate migrateDashboardFunc) error {
	if ctx == nil {
		return schemaversion.NewMigrationError("context is nil", schemaversion.GetSchemaVersion(dashboardObject), targetVersion, "migrateV0Dashboard")
	}
	return migrate(ctx, dashboardObject, targetVersion)
}

// ConvertDashboard_V0_to_V1 converts a v0alpha1 dashboard to v1 format.
// This is an atomic single-step conversion that:
// 1. Migrates the dashboard to the latest schema version
// 2. Transforms the migrated dashboard to v1 format
//
// Migrating some of the old dashboard schemas looks up datasources (these migrations used to be run in the
// frontend). The lookups take their namespace and identity from the scope's context, which the registered
// conversion sets up.
// The registered conversion sets up
func ConvertDashboard_V0_to_V1(in *dashv0.Dashboard, out *dashv1.Dashboard, scope conversion.Scope) error {
	return convertDashboardV0ToV1(in, out, scope, migration.Migrate)
}

func convertDashboardV0ToV1(in *dashv0.Dashboard, out *dashv1.Dashboard, scope conversion.Scope, migrate migrateDashboardFunc) error {
	out.ObjectMeta = in.ObjectMeta
	out.APIVersion = dashv1.APIVERSION
	out.Kind = in.Kind

	out.Spec.Object = in.Spec.Object

	out.Status = dashv1.DashboardStatus{
		Conversion: &dashv1.DashboardConversionStatus{
			StoredVersion: new(dashv0.VERSION),
		},
	}

	ctx := context.Background()
	if scope != nil && scope.Meta() != nil && scope.Meta().Context != nil {
		if scopeCtx, ok := scope.Meta().Context.(context.Context); ok {
			ctx = scopeCtx
		}
	}

	if _, err := types.ParseNamespace(in.GetNamespace()); err != nil {
		out.Status.Conversion.Failed = true
		out.Status.Conversion.Error = new(err.Error())
		return schemaversion.NewMigrationError(err.Error(), schemaversion.GetSchemaVersion(in.Spec.Object), schemaversion.LATEST_VERSION, "Convert_V0_to_V1")
	}

	sourceSchemaVersion := schemaversion.GetSchemaVersion(in.Spec.Object)
	ctx, span := TracingStart(ctx, "dashboard.conversion.v0alpha1_to_v1",
		attribute.String("dashboard.uid", in.Name),
		attribute.String("dashboard.namespace", in.Namespace),
		attribute.String("source.version", dashv0.APIVERSION),
		attribute.String("target.version", dashv1.APIVERSION),
		attribute.Int("source.schema_version", sourceSchemaVersion),
	)
	defer span.End()

	// Resolve constant __inputs placeholders before the migration drops __inputs.
	// Classic "Export for sharing externally" templates written outside the import
	// API (e.g. Terraform) are stored raw as v0alpha1; without this, the constant's
	// ${VAR_*} placeholder would survive into v1/v2 once its value is gone.
	resolveConstantExportInputs(out.Spec.Object)

	if err := migrateV0Dashboard(ctx, out.Spec.Object, schemaversion.LATEST_VERSION, migrate); err != nil {
		out.Status.Conversion.Failed = true
		out.Status.Conversion.Error = new(err.Error())
		return schemaversion.NewMigrationError(err.Error(), schemaversion.GetSchemaVersion(in.Spec.Object), schemaversion.LATEST_VERSION, "Convert_V0_to_V1")
	}

	span.SetAttributes(attribute.Int("target.schema_version", schemaversion.LATEST_VERSION))

	// Normalize template variable datasources from string to object format
	// This handles legacy dashboards where query variables have datasource: "$datasource" (string)
	// instead of datasource: { uid: "$datasource" } (object)
	// our migration pipeline in v36 doesn't address because this was not addressed historically
	// in DashboardMigrator - see public/app/features/dashboard/state/DashboardMigrator.ts#L607
	// Which means that we have schemaVersion: 42 dashboards where datasource variable references are still strings
	normalizeTemplateVariableDatasources(out.Spec.Object)

	// Normalize panel and target datasources from string to object format
	// This handles legacy dashboards where panels/targets have datasource: "$datasource" (string)
	// instead of datasource: { uid: "$datasource" } (object)
	normalizePanelDatasources(out.Spec.Object)

	return nil
}

// normalizeTemplateVariableDatasources converts template variable string datasources to object format.
// Legacy dashboards may have query variables with datasource: "$datasource" (string).
// This normalizes them to datasource: { uid: "$datasource" } for consistent V1→V2 conversion.
func normalizeTemplateVariableDatasources(dashboard map[string]interface{}) {
	templating, ok := dashboard["templating"].(map[string]interface{})
	if !ok {
		return
	}

	list, ok := templating["list"].([]interface{})
	if !ok {
		return
	}

	for _, variable := range list {
		varMap, ok := variable.(map[string]interface{})
		if !ok {
			continue
		}

		varType, _ := varMap["type"].(string)
		if varType != "query" {
			continue
		}

		ds := varMap["datasource"]
		if dsStr, ok := ds.(string); ok && isTemplateVariableRef(dsStr) {
			// Convert string template variable reference to object format
			varMap["datasource"] = map[string]interface{}{
				"uid": dsStr,
			}
		}
	}
}

// isTemplateVariableRef checks if a string is a Grafana template variable reference.
// Template variables can be in the form: $varname or ${varname}
func isTemplateVariableRef(s string) bool {
	if s == "" {
		return false
	}
	return strings.HasPrefix(s, "$") || strings.HasPrefix(s, "${")
}

// normalizePanelDatasources converts panel and target string datasources to object format.
// Legacy dashboards may have panels/targets with datasource: "$datasource" (string).
// This normalizes them to datasource: { uid: "$datasource" } for consistent V1→V2 conversion.
func normalizePanelDatasources(dashboard map[string]interface{}) {
	panels, ok := dashboard["panels"].([]interface{})
	if !ok {
		return
	}

	normalizePanelsDatasources(panels)
}

// normalizePanelsDatasources normalizes datasources in a list of panels (including nested row panels)
func normalizePanelsDatasources(panels []interface{}) {
	for _, panel := range panels {
		if panelMap, ok := panel.(map[string]any); ok {
			NormalizePanelDatasources(panelMap)
		}
	}
}

// NormalizePanelDatasources applies the v1 wire representation without migrating the visualization plugin.
func NormalizePanelDatasources(panel map[string]any) {
	if panel["type"] == "row" {
		nested, _ := panel["panels"].([]any)
		normalizePanelsDatasources(nested)
	}

	normalize := func(obj map[string]any) {
		if ds, ok := obj["datasource"].(string); ok && isTemplateVariableRef(ds) {
			obj["datasource"] = map[string]any{"uid": ds}
		}
	}
	normalize(panel)
	targets, _ := panel["targets"].([]any)
	for _, target := range targets {
		if query, ok := target.(map[string]any); ok {
			normalize(query)
		}
	}
}
