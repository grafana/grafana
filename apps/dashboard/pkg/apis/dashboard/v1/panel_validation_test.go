package v1

import (
	"encoding/json"
	"testing"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/apps/dashboard/pkg/migration"
	"github.com/grafana/grafana/apps/dashboard/pkg/migration/schemaversion"
)

func TestPanelCleanupFollowsDashboardSchema(t *testing.T) {
	schema := cuecontext.New().CompileString(schemaSource).LookupPath(cue.ParsePath("lineage.schemas[0].schema.#Panel"))
	fields, err := schema.Fields(cue.Optional(true))
	require.NoError(t, err)
	panel := map[string]any{"type": "graph", "pluginSetting": nil, "options": map[string]any{"unset": nil}}
	for fields.Next() {
		if name := fields.Selector().Unquoted(); fields.IsOptional() && name != "options" {
			panel[name] = nil
		}
	}
	require.Contains(t, panel, "hideTimeOverride")
	migration.NormalizePanelForSave(panel)
	require.Equal(t, map[string]any{"type": "graph", "pluginSetting": nil, "options": map[string]any{"unset": nil}}, panel)
}

func TestDashboardPanelValidationReportsInvalidUserValues(t *testing.T) {
	for _, value := range []string{"disjunction", "field not allowed"} {
		t.Run(value, func(t *testing.T) {
			panel := map[string]any{"type": "text", "title": "Panel", "maxDataPoints": value}
			dash := NewDashboard()
			dash.Spec.Object = map[string]any{"schemaVersion": schemaversion.LATEST_VERSION, "panels": []any{panel}}
			errs, versionErrs := ValidateDashboardSpec(dash, false)
			require.Empty(t, versionErrs)
			require.ErrorContains(t, errs.ToAggregate(), "maxDataPoints")

			library, err := json.Marshal(map[string]any{"title": "Library", "panel": panel})
			require.NoError(t, err)
			require.ErrorContains(t, ValidateLibraryPanelSpec(library).ToAggregate(), "maxDataPoints")
		})
	}
}

func TestDashboardPanelValidationReportsTheFailingVisualization(t *testing.T) {
	dash := NewDashboard()
	dash.Spec.Object = map[string]any{
		"schemaVersion": schemaversion.LATEST_VERSION,
		"panels": []any{map[string]any{
			"type": "row", "id": 1, "collapsed": true,
			"panels": []any{map[string]any{
				"type": "text", "title": "Nested", "legacyPluginField": true,
				"links": []any{map[string]any{"title": "Docs", "url": 42}},
			}},
		}},
	}
	errs, versionErrs := ValidateDashboardSpec(dash, false)
	require.Empty(t, versionErrs)
	require.Len(t, errs, 1)
	require.Equal(t, "spec.panels[0].panels[0].links[0].url", errs[0].Field)

	dash.Spec.Object["panels"] = []any{map[string]any{"type": "text", "futureSetting": true}}
	dash.Spec.Object["fiscalYearStartMonth"] = 12
	errs, versionErrs = ValidateDashboardSpec(dash, false)
	require.Empty(t, versionErrs)
	require.NotEmpty(t, errs)
	require.Contains(t, errs.ToAggregate().Error(), "fiscalYearStartMonth")
}
