package dashboard

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func dsLookupForTests() DatasourceLookup {
	return CreateDatasourceLookup([]*DatasourceQueryResult{
		{
			UID:       "P8045C56BDA891CB2",
			Type:      "cloudwatch",
			Name:      "cloudwatch-name",
			IsDefault: false,
		},
		{
			UID:       "PD8C576611E62080A",
			Type:      "testdata",
			Name:      "gdev-testdata",
			IsDefault: false,
		},
		{
			UID:       "dgd92lq7k",
			Type:      "frser-sqlite-datasource",
			Name:      "frser-sqlite-datasource-name",
			IsDefault: false,
		},
		{
			UID:       "sqlite-1",
			Type:      "sqlite-datasource",
			Name:      "SQLite Grafana",
			IsDefault: false,
		},
		{
			UID:       "sqlite-2",
			Type:      "sqlite-datasource",
			Name:      "SQLite Grafana2",
			IsDefault: false,
		},
		{
			UID:       "default.uid",
			Type:      "default.type",
			Name:      "default.name",
			IsDefault: true,
		},
	})
}

func TestReadDashboard(t *testing.T) {
	inputs := []string{
		"absolute-garbage",
		"check-string-datasource-id",
		"all-panels",
		"panel-graph/graph-shared-tooltips",
		"datasource-variable",
		"default-datasource-variable",
		"empty-datasource-variable",
		"repeated-datasource-variables",
		"string-datasource-variable",
		"datasource-variable-no-curly-braces",
		"all-selected-multi-datasource-variable",
		"all-selected-single-datasource-variable",
		"repeated-datasource-variables-with-default",
		"mixed-datasource-with-variable",
		"special-datasource-types",
		"panels-without-datasources",
		"panel-with-library-panel-field",
		"k8s-wrapper",
		"k8s-wrapper-editable-string",
		"k8s-wrapper-tags-string",
		"k8s-wrapper-with-parsing-errors",
		"v2-elements",
		"scenarios/all-colapsed-rows-public",
	}

	devdash := "../../../../../devenv/dev-dashboards/"

	for _, input := range inputs {
		// nolint:gosec
		// We can ignore the gosec G304 warning because this is a test with hardcoded input values
		f, err := os.Open(filepath.Join(devdash, input) + ".json")
		if err == nil {
			input = "devdash-" + filepath.Base(input)
		}
		if err != nil {
			// nolint:gosec
			// We can ignore the gosec G304 warning because this is a test with hardcoded input values
			f, err = os.Open(filepath.Join("testdata", input) + ".json")
		}
		require.NoError(t, err)

		dash, err := ReadDashboard(f, dsLookupForTests())
		sortDatasources(dash)

		require.NoError(t, err)
		out, err := json.MarshalIndent(dash, "", "  ")
		require.NoError(t, err)

		update := false
		savedPath := filepath.Join("testdata/", input+"-info.json")
		//nolint:gosec
		saved, err := os.ReadFile(savedPath)
		if err != nil {
			update = true
			assert.NoError(t, err)
		} else if !assert.JSONEq(t, string(saved), string(out)) {
			update = true
		}

		if update {
			_ = os.WriteFile(savedPath, out, 0o600)
		}
	}
}

// TestReadV2PanelType ensures the panel type is read from the stable v2 envelope,
// where the plugin id lives in vizConfig.group (kind is the literal "VizConfig"),
// while still falling back to vizConfig.kind for older v2alpha1 dashboards. A
// malformed stable panel (kind "VizConfig", no group) must never index as "VizConfig".
func TestReadV2PanelType(t *testing.T) {
	json := `{"metadata":{"name":"x"},"spec":{"title":"t","elements":{` +
		`"p1":{"kind":"Panel","spec":{"id":1,"vizConfig":{"kind":"VizConfig","group":"timeseries","spec":{}}}},` +
		`"p2":{"kind":"Panel","spec":{"id":2,"vizConfig":{"kind":"text","spec":{}}}},` +
		`"p3":{"kind":"Panel","spec":{"id":3,"vizConfig":{"kind":"VizConfig","spec":{}}}}}}}`

	dash, err := ReadDashboard(strings.NewReader(json), dsLookupForTests())
	require.NoError(t, err)
	require.Len(t, dash.Panels, 3)

	types := map[string]bool{}
	for _, p := range dash.Panels {
		types[p.Type] = true
	}
	assert.True(t, types["timeseries"], "stable v2 panel should index its vizConfig.group, not %q", "VizConfig")
	assert.True(t, types["text"], "v2alpha1 panel should fall back to vizConfig.kind")
	assert.False(t, types["VizConfig"], "panel type must never be the literal VizConfig")
}

func TestReadV2PanelDatasources(t *testing.T) {
	const named = `{"kind":"PanelQuery","spec":{"query":{"kind":"DataQuery","datasource":{"name":"custom-uid"},"group":"prometheus","spec":{}}}}`
	const defaultQuery = `{"kind":"PanelQuery","spec":{"query":{"kind":"DataQuery","group":"","spec":{}}}}`
	const typeOnly = `{"kind":"PanelQuery","spec":{"query":{"kind":"DataQuery","group":"prometheus","spec":{}}}}`
	const grafana = `{"kind":"PanelQuery","spec":{"query":{"kind":"DataQuery","group":"grafana","datasource":{"name":"-- Grafana --"},"spec":{}}}}`
	const v2Dashboard = `{"spec":{"elements":{"p":{"kind":"Panel","spec":{"data":{"kind":"QueryGroup","spec":{"queries":[%s]}}}}}}}`
	promB := &DatasourceQueryResult{UID: "prom-b", Type: "prometheus", Name: "B Prometheus"}
	promA := &DatasourceQueryResult{UID: "prom-a", Type: "prometheus", Name: "a Prometheus"}

	for _, tc := range []struct {
		name    string
		queries string
		lookup  DatasourceLookup
		want    []DataSourceRef
	}{
		{
			name:    "v2 and v2beta1",
			queries: named,
			want:    []DataSourceRef{{UID: "custom-uid", Type: "prometheus"}},
		},
		{
			name:    "v2alpha1 prefers explicit type",
			queries: `{"kind":"PanelQuery","spec":{"query":{"kind":"prometheus","spec":{}},"datasource":{"uid":"legacy-uid","type":"loki"}}}`,
			want:    []DataSourceRef{{UID: "legacy-uid", Type: "loki"}},
		},
		{
			name:    "v2alpha1 falls back to query kind",
			queries: `{"kind":"PanelQuery","spec":{"query":{"kind":"loki","spec":{}},"datasource":{"uid":"legacy-uid"}}}`,
			want:    []DataSourceRef{{UID: "legacy-uid", Type: "loki"}},
		},
		{
			name:    "type-only uses first match by name, not default of another type",
			queries: typeOnly,
			lookup: CreateDatasourceLookup([]*DatasourceQueryResult{
				promB, promA, {UID: "loki", Type: "loki", IsDefault: true},
			}),
			want: []DataSourceRef{{UID: "prom-a", Type: "prometheus"}},
		},
		{
			name:    "type-only prefers a matching default over the first match",
			queries: typeOnly,
			lookup: CreateDatasourceLookup([]*DatasourceQueryResult{
				promB, promA, {UID: "prom-default", Type: "prometheus", Name: "Z Prometheus", IsDefault: true},
			}),
			want: []DataSourceRef{{UID: "prom-default", Type: "prometheus"}},
		},
		{
			name:    "type-only without a match keeps the type, not the unrelated default",
			queries: typeOnly,
			want:    []DataSourceRef{{Type: "prometheus"}},
		},
		{
			name:    "named and default queries with duplicates",
			queries: named + "," + defaultQuery + "," + named,
			want:    []DataSourceRef{{UID: "custom-uid", Type: "prometheus"}, {UID: "default.uid", Type: "default.type"}},
		},
		{
			name:    "missing queries do not use the default",
			queries: named + `,{"kind":"PanelQuery"},{"kind":"PanelQuery","spec":null},{"kind":"PanelQuery","spec":{"query":null}}`,
			want:    []DataSourceRef{{UID: "custom-uid", Type: "prometheus"}},
		},
		{
			name:    "datasource name resolves to UID",
			queries: `{"kind":"PanelQuery","spec":{"query":{"kind":"DataQuery","group":"cloudwatch","datasource":{"name":"cloudwatch-name"},"spec":{}}}}`,
			want:    []DataSourceRef{{UID: "P8045C56BDA891CB2", Type: "cloudwatch"}},
		},
		{
			name:    "Grafana datasource does not fall back to default",
			queries: grafana,
		},
		{
			name:    "Grafana datasource is excluded without lookup data",
			queries: grafana,
			lookup:  &directLookup{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lookup := tc.lookup
			if lookup == nil {
				lookup = dsLookupForTests()
			}
			input := fmt.Sprintf(v2Dashboard, tc.queries)
			dash, err := ReadDashboard(strings.NewReader(input), lookup)
			require.NoError(t, err)
			require.Len(t, dash.Panels, 1)
			assert.ElementsMatch(t, tc.want, dash.Panels[0].Datasource)
			assert.ElementsMatch(t, tc.want, dash.Datasource)
		})
	}

	t.Run("without lookup data keep named, default, and type-only references", func(t *testing.T) {
		input := fmt.Sprintf(v2Dashboard, strings.Join([]string{named, defaultQuery, typeOnly, defaultQuery}, ","))
		dash, err := ReadDashboard(strings.NewReader(input), &directLookup{})
		require.NoError(t, err)
		require.Len(t, dash.Panels, 1)
		assert.ElementsMatch(t, []DataSourceRef{{UID: "custom-uid", Type: "prometheus"}, {}, {Type: "prometheus"}}, dash.Panels[0].Datasource)
	})
}

func TestReadV2PanelSpecBeforeKind(t *testing.T) {
	input := `{"spec":{"elements":{
		"p":{"spec":{
			"title":"Timeseries",
			"vizConfig":{"kind":"VizConfig","group":"timeseries","spec":{}},
			"data":{"kind":"QueryGroup","spec":{"queries":[
				{"kind":"PanelQuery","spec":{"query":{"kind":"DataQuery","group":"","spec":{}}}}
			]}}
		},"kind":"Panel"},
		"lib":{"spec":{"title":"Shared","libraryPanel":{"uid":"lib-uid"}},"kind":"LibraryPanel"}
	}}}`
	dash, err := ReadDashboard(strings.NewReader(input), dsLookupForTests())
	require.NoError(t, err)
	require.Len(t, dash.Panels, 2)
	assert.Equal(t, "timeseries", dash.Panels[0].Type)
	assert.Equal(t, []DataSourceRef{{UID: "default.uid", Type: "default.type"}}, dash.Panels[0].Datasource)
	assert.Equal(t, "Shared", dash.Panels[1].Title)
	assert.Equal(t, "lib-uid", dash.Panels[1].LibraryPanel)
	assert.Empty(t, dash.Panels[1].Datasource)
}

func TestReadV2TextPanelDoesNotUseDefaultDatasource(t *testing.T) {
	input := `{"spec":{"elements":{"text":{"kind":"Panel","spec":{
		"vizConfig":{"kind":"VizConfig","group":"text","spec":{}},
		"data":{"kind":"QueryGroup","spec":{"queries":[]}}
	}}}}}`
	dash, err := ReadDashboard(strings.NewReader(input), dsLookupForTests())
	require.NoError(t, err)
	require.Len(t, dash.Panels, 1)
	assert.Empty(t, dash.Panels[0].Datasource)
	assert.Empty(t, dash.Datasource)
}

func TestReadV2DatasourceVariables(t *testing.T) {
	for _, tc := range []struct {
		name  string
		kind  string
		value string
		want  []DataSourceRef
	}{
		{
			name: "single", kind: "DatasourceVariable", value: `"sqlite-1"`,
			want: []DataSourceRef{{UID: "sqlite-1", Type: "sqlite-datasource"}},
		},
		{
			name: "multiple", kind: "DatasourceVariable", value: `["sqlite-1","SQLite Grafana2"]`,
			want: []DataSourceRef{{UID: "sqlite-1", Type: "sqlite-datasource"}, {UID: "sqlite-2", Type: "sqlite-datasource"}},
		},
		{
			name: "all uses the variable plugin ID", kind: "DatasourceVariable", value: `"$__all"`,
			want: []DataSourceRef{{UID: "sqlite-1", Type: "sqlite-datasource"}, {UID: "sqlite-2", Type: "sqlite-datasource"}},
		},
		{
			name: "unresolved selector does not use the default", kind: "CustomVariable", value: `"sqlite-1"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := fmt.Sprintf(`{"spec":{
				"elements":{"p":{"kind":"Panel","spec":{"data":{"spec":{"queries":[
					{"kind":"PanelQuery","spec":{"query":{"kind":"DataQuery","group":"sqlite-datasource","datasource":{"name":"${ds}"}}}}
				]}}}}},
				"variables":[{"spec":{"name":"ds","pluginId":"sqlite-datasource","current":{"value":%s}},"kind":%q}]
			}}`, tc.value, tc.kind)
			dash, err := ReadDashboard(strings.NewReader(input), dsLookupForTests())
			require.NoError(t, err)
			assert.ElementsMatch(t, tc.want, dash.Datasource)
		})
	}
}

func TestReadV1DatasourceVariableKeepsSelectionWhenCurrentOmitsValue(t *testing.T) {
	input := `{
		"templating":{"list":[{"name":"ds","type":"datasource","query":"sqlite-datasource",
			"current":{"value":"sqlite-1"},"current":{"text":"SQLite"}}]},
		"panels":[{"targets":[{"datasource":{"uid":"${ds}"}}]}]
	}`
	dash, err := ReadDashboard(strings.NewReader(input), dsLookupForTests())
	require.NoError(t, err)
	assert.Equal(t, []DataSourceRef{{UID: "sqlite-1", Type: "sqlite-datasource"}}, dash.Datasource)
}

func TestReadV1PanelDatasourceWithoutUID(t *testing.T) {
	input := `{"panels":[{"targets":[{"datasource":{"type":"cloudwatch"}}]}]}`
	dash, err := ReadDashboard(strings.NewReader(input), dsLookupForTests())
	require.NoError(t, err)
	assert.Equal(t, []DataSourceRef{{UID: "default.uid", Type: "default.type"}}, dash.Datasource)
}

// An empty tag cannot be searched for or shown, and it would still take a slot in
// the tag list a user picks from. Deleted dashboards are read by a different,
// generic reader that already skips one, so both have to agree.
func TestReadDashboardTags(t *testing.T) {
	read := func(t *testing.T, tags string) []string {
		t.Helper()
		json := `{"metadata":{"name":"x"},"spec":{"title":"t","tags":` + tags + `}}`
		dash, err := ReadDashboard(strings.NewReader(json), dsLookupForTests())
		require.NoError(t, err)
		return dash.Tags
	}

	t.Run("empty tags are skipped", func(t *testing.T) {
		assert.Equal(t, []string{"prod", "team-a"}, read(t, `["prod","","team-a"]`))
		assert.Empty(t, read(t, `[""]`))
	})

	// Whitespace is a tag a user can type and see, so it is kept: only a wholly
	// empty string is dropped.
	t.Run("other tags are kept as written", func(t *testing.T) {
		assert.Equal(t, []string{"prod", " ", "prod"}, read(t, `["prod"," ","prod"]`))
	})
}

// TestReadDashboardRecursionLimits ensures that maliciously deep nesting of `spec` or
// `panels` is bounded so the parser cannot be driven into unbounded recursion.
func TestReadDashboardRecursionLimits(t *testing.T) {
	t.Run("deeply nested spec terminates and does not recurse past the limit", func(t *testing.T) {
		// {"spec":{"spec":{ ... {"title":"deep"} ... }}}
		json := `{"title":"deep"}`
		for range 100 {
			json = `{"spec":` + json + `}`
		}

		dash, err := ReadDashboard(strings.NewReader(json), dsLookupForTests())
		require.NoError(t, err)
		require.NotNil(t, dash)
		// Only one spec is ever followed, so the inner "deep" title is never reached.
		require.Empty(t, dash.Title)
	})

	t.Run("deeply nested panels are bounded by maxPanelDepth", func(t *testing.T) {
		// A chain of nested rows, each carrying the next in its "panels" array.
		panel := `{"type":"row","id":100,"panels":[]}`
		for i := 99; i >= 0; i-- {
			panel = fmt.Sprintf(`{"type":"row","id":%d,"panels":[%s]}`, i, panel)
		}
		json := fmt.Sprintf(`{"title":"nested","panels":[%s]}`, panel)

		dash, err := ReadDashboard(strings.NewReader(json), dsLookupForTests())
		require.NoError(t, err)
		require.NotNil(t, dash)
		require.Len(t, dash.Panels, 1)

		// Walk the Collapsed chain; the depth must be bounded regardless of input depth.
		depth := 0
		for panels := dash.Panels; len(panels) > 0; panels = panels[0].Collapsed {
			depth++
		}
		// The top-level panel is read at depth 0 and may recurse up to maxPanelDepth,
		// yielding maxPanelDepth+1 panel objects in the chain.
		require.Equal(t, maxPanelDepth+1, depth)
	})

	t.Run("a single spec and one-level row nesting parse normally", func(t *testing.T) {
		json := `{"apiVersion":"v1","kind":"Dashboard","metadata":{},"spec":{` +
			`"title":"ok","panels":[{"type":"row","id":1,"panels":[{"type":"timeseries","id":2}]}]}}`

		dash, err := ReadDashboard(strings.NewReader(json), dsLookupForTests())
		require.NoError(t, err)
		require.Equal(t, "ok", dash.Title)
		require.Len(t, dash.Panels, 1)
		require.Len(t, dash.Panels[0].Collapsed, 1)
	})
}

func sortDatasources(dash *DashboardSummaryInfo) {
	compare := func(a, b DataSourceRef) int {
		if byUID := strings.Compare(b.UID, a.UID); byUID != 0 {
			return byUID
		}
		return strings.Compare(a.Type, b.Type)
	}
	slices.SortFunc(dash.Datasource, compare)
	for _, panel := range dash.Panels {
		slices.SortFunc(panel.Datasource, compare)
	}
}
