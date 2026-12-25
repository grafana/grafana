package dashboard

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/grafana/grafana/pkg/infra/log"
)

const (
	// A resource has exactly one spec (the k8s wrapper). Anything deeper is untrusted nesting.
	maxSpecDepth = 1
	// Classic dashboards nest rows one level; allow generous headroom while bounding recursion.
	maxPanelDepth = 4
)

type templateVariable struct {
	current struct {
		value []string
	}
	name         string
	query        any
	variableType string
}

type datasourceVariableLookup struct {
	variableNameToRefs map[string][]DataSourceRef
	dsLookup           DatasourceLookup
}

func (d *datasourceVariableLookup) getDsRefsByTemplateVariableValue(value string, datasourceType string) []DataSourceRef {
	switch value {
	case "default":
		// can be the default DS, or a DS with UID="default"
		candidateDs := d.dsLookup.ByRef(&DataSourceRef{UID: value})
		if candidateDs == nil {
			// get the actual default DS
			candidateDs = d.dsLookup.ByRef(nil)
		}

		if candidateDs != nil {
			return []DataSourceRef{*candidateDs}
		}
		return []DataSourceRef{}
	case "$__all":
		// TODO: filter datasources by template variable's regex
		return d.dsLookup.ByType(datasourceType)
	case "":
		return []DataSourceRef{}
	case "No data sources found":
		return []DataSourceRef{}
	default:
		// some variables use `ds.name` rather than `ds.uid`
		if ref := d.dsLookup.ByRef(&DataSourceRef{
			UID: value,
		}); ref != nil {
			return []DataSourceRef{*ref}
		}

		// discard variable
		return []DataSourceRef{}
	}
}

func (d *datasourceVariableLookup) add(templateVariable templateVariable) {
	var refs []DataSourceRef

	datasourceType, isDataSourceTypeValid := templateVariable.query.(string)
	if !isDataSourceTypeValid {
		d.variableNameToRefs[templateVariable.name] = refs
		return
	}

	for _, value := range templateVariable.current.value {
		refs = append(refs, d.getDsRefsByTemplateVariableValue(value, datasourceType)...)
	}

	d.variableNameToRefs[templateVariable.name] = unique(refs)
}

func unique(refs []DataSourceRef) []DataSourceRef {
	var uniqueRefs []DataSourceRef
	uidPresence := make(map[string]bool)
	for _, ref := range refs {
		if !uidPresence[ref.UID] {
			uidPresence[ref.UID] = true
			uniqueRefs = append(uniqueRefs, ref)
		}
	}
	return uniqueRefs
}

func (d *datasourceVariableLookup) getDatasourceRefs(name string) []DataSourceRef {
	refs, ok := d.variableNameToRefs[name]
	if ok {
		return refs
	}

	return []DataSourceRef{}
}

func newDatasourceVariableLookup(dsLookup DatasourceLookup) *datasourceVariableLookup {
	return &datasourceVariableLookup{
		variableNameToRefs: make(map[string][]DataSourceRef),
		dsLookup:           dsLookup,
	}
}

// ReadDashboard will take a byte stream and return dashboard info
func ReadDashboard(stream io.Reader, lookup DatasourceLookup) (*DashboardSummaryInfo, error) {
	return ReadDashboardWithLogContext(stream, lookup, nil)
}

func ReadDashboardWithLogContext(stream io.Reader, lookup DatasourceLookup, logContext map[string]any) (*DashboardSummaryInfo, error) {
	iter := newDashboardJSONReader(stream)
	defer iter.release()
	dash, err := readDashboardJSON(iter, lookup, logContext, 0)
	if err != nil {
		return dash, err
	}
	// A dashboard is one JSON document; validate the entire wrapper and trailing input.
	if _, err := iter.decoder.ReadToken(); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("unexpected data after dashboard JSON")
		}
		return dash, err
	}
	return dash, nil
}

// nolint:gocyclo
func readDashboardJSON(iter *dashboardJSONReader, lookup DatasourceLookup, lc map[string]any, specDepth int) (*DashboardSummaryInfo, error) {
	dash := &DashboardSummaryInfo{}

	if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindBeginObject) {
		if iter.err != nil {
			return dash, iter.err
		}
		return dash, fmt.Errorf("expected JSON object at JSON pointer %q", iter.decoder.StackPointer())
	}

	datasourceVariablesLookup := newDatasourceVariableLookup(lookup)
	var wrapped *DashboardSummaryInfo

	for field := range iter.object() {
		if wrapped != nil {
			iter.skip()
			continue
		}
		// Skip null values so we don't need special int handling
		if iter.kind() == jsontext.KindNull {
			iter.skip()
			continue
		}

		switch field {
		// k8s metadata wrappers (skip)
		case "metadata", "kind", "apiVersion":
			iter.skip()

		// recursively read the spec as dashboard json
		case "spec":
			if specDepth >= maxSpecDepth {
				iter.skip()
				logRecursionLimit(iter, "spec", lc)
				continue
			}
			var err error
			wrapped, err = readDashboardJSON(iter, lookup, lc, specDepth+1)
			if err != nil {
				return wrapped, err
			}

		case "id":
			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindNumber) {
				continue
			}
			if v, ok := readInt64(iter, lc); ok {
				dash.ID = v
			}

		case "title":
			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindString) {
				continue
			}
			dash.Title = iter.string()

		case "description":
			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindString) {
				continue
			}
			dash.Description = iter.string()

		case "schemaVersion":
			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindNumber, jsontext.KindString) {
				continue
			}
			if v, ok := readInt64(iter, lc); ok {
				dash.SchemaVersion = v
			}

		case "timezone":
			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindString) {
				continue
			}
			dash.TimeZone = iter.string()

		case "editable":
			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindString, jsontext.KindTrue, jsontext.KindFalse) {
				continue
			}

			switch iter.kind() {
			case jsontext.KindTrue, jsontext.KindFalse:
				dash.ReadOnly = !iter.boolean()
			case jsontext.KindString:
				dash.ReadOnly = iter.string() != "true"
			default:
				iter.skip()
			}

		case "refresh":
			// "refresh" used to be boolean. We will silently skip it in such case.
			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindString, jsontext.KindTrue, jsontext.KindFalse) {
				continue
			}

			if iter.kind() == jsontext.KindTrue || iter.kind() == jsontext.KindFalse {
				iter.skip()
				continue
			}
			dash.Refresh = iter.string()

		case "tags":
			// Only support string array tags. Ignore everything else.
			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindBeginArray) {
				continue
			}

			for range iter.array() {
				if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindString) {
					continue
				}

				// An empty tag has nothing to search for or show, and it would still take a
				// slot in the tag list a user picks from. The reader that indexes deleted
				// dashboards skips it too, so both report the same tags for one dashboard.
				if tag := iter.string(); tag != "" {
					dash.Tags = append(dash.Tags, tag)
				}
			}

		case "links":
			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindBeginArray) {
				continue
			}

			for range iter.array() {
				iter.skip()
				dash.LinkCount++
			}

		case "time":
			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindBeginObject) {
				continue
			}

			values := readObjectStrings(iter, "from", "to")
			if values[0].valid {
				dash.TimeFrom = values[0].value
			}
			if values[1].valid {
				dash.TimeTo = values[1].value
			}

		case "panels":
			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindBeginArray) {
				continue
			}

			for range iter.array() {
				p, ok := readpanelInfo(iter, lookup, lc, 0)
				if ok {
					dash.Panels = append(dash.Panels, p)
				}
			}

		case "elements":
			// needed for v2 dashboards
			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindBeginObject) {
				continue
			}
			for range iter.object() {
				p, ok := readV2ElementInfo(iter, lookup, lc)
				if ok {
					dash.Panels = append(dash.Panels, p)
				}
			}

		case "variables":
			if checkAndSkipUnexpectedElement(iter, lc, jsontext.KindBeginArray) {
				dash.TemplateVars = readV2Variables(iter, datasourceVariablesLookup)
			}

		case "templating":
			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindBeginObject) {
				continue
			}

			for sub := range iter.object() {
				// Skip all null values silently.
				if iter.kind() == jsontext.KindNull {
					iter.skip()
					continue
				}

				if sub == "list" {
					if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindBeginArray) {
						continue
					}

					for range iter.array() {
						// Skip all null elements silently.
						if iter.kind() == jsontext.KindNull {
							iter.skip()
							continue
						}

						tv := templateVariable{}

						if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindBeginObject) {
							continue
						}

						for k := range iter.object() {
							switch k {
							case "name":
								if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindString) {
									continue
								}

								name := iter.string()
								dash.TemplateVars = append(dash.TemplateVars, name)
								tv.name = name
							case "type":
								if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindString) {
									continue
								}
								tv.variableType = iter.string()
							case "query":
								if iter.kind() == jsontext.KindString {
									tv.query = iter.string()
								} else {
									tv.query = nil
									iter.skip()
								}
							case "current":
								if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindBeginObject, jsontext.KindBeginArray) {
									continue
								}

								if iter.kind() == jsontext.KindBeginArray {
									iter.skip()
									continue
								}

								tv.current.value = readDatasourceVariableCurrent(iter, tv.current.value)
							default:
								iter.skip()
							}
						}

						if tv.variableType == "datasource" {
							datasourceVariablesLookup.add(tv)
						}
					}
				} else {
					iter.skip()
				}
			}

		// Ignore everything else
		default:
			iter.skip()
		}
	}

	if iter.err != nil {
		return dash, iter.err
	}
	if wrapped != nil {
		return wrapped, nil
	}

	replaceDatasourceVariables(dash, datasourceVariablesLookup)
	fillV1DefaultDatasources(dash, lookup)
	filterOutSpecialDatasources(dash)

	targets := newTargetInfo(lookup)
	for idx, panel := range dash.Panels {
		if panel.Type == "row" {
			dash.Panels[idx].Datasource = nil
			for _, collapsed := range panel.Collapsed {
				targets.addPanel(collapsed)
			}
			continue
		}

		targets.addPanel(panel)
	}
	dash.Datasource = targets.GetDatasourceInfo()

	return dash, iter.err
}

var logger log.Logger = log.New("services.store.kind.dashboard")

func readV2Variables(iter *dashboardJSONReader, lookup *datasourceVariableLookup) []string {
	var names []string
	for range iter.array() {
		if iter.kind() != jsontext.KindBeginObject {
			iter.skip()
			continue
		}
		var kind string
		var variable templateVariable
		for field := range iter.object() {
			switch {
			case field == "kind" && iter.kind() == jsontext.KindString:
				kind = iter.string()
			case field == "spec" && iter.kind() == jsontext.KindBeginObject:
				variable = readV2VariableSpec(iter)
			default:
				iter.skip()
			}
		}
		if variable.name == "" {
			continue
		}
		names = append(names, variable.name)
		if kind == "DatasourceVariable" {
			lookup.add(variable)
		}
	}
	return names
}

func readV2VariableSpec(iter *dashboardJSONReader) templateVariable {
	var variable templateVariable
	for field := range iter.object() {
		switch {
		case field == "name" && iter.kind() == jsontext.KindString:
			variable.name = iter.string()
		case field == "pluginId" && iter.kind() == jsontext.KindString:
			variable.query = iter.string()
		case field == "current" && iter.kind() == jsontext.KindBeginObject:
			variable.current.value = readDatasourceVariableCurrent(iter, variable.current.value)
		default:
			iter.skip()
		}
	}
	return variable
}

func readDatasourceVariableCurrent(iter *dashboardJSONReader, value []string) []string {
	for field := range iter.object() {
		if field == "value" {
			value = readDatasourceVariableValue(iter)
		} else {
			iter.skip()
		}
	}
	return value
}

func readDatasourceVariableValue(iter *dashboardJSONReader) []string {
	switch iter.kind() {
	case jsontext.KindString:
		return []string{iter.string()}
	case jsontext.KindBeginArray:
		var values []string
		for range iter.array() {
			if iter.kind() == jsontext.KindString {
				values = append(values, iter.string())
			} else {
				iter.skip()
			}
		}
		return values
	default:
		iter.skip()
		return nil
	}
}

// checkAndSkipUnexpectedElement skips and logs values of unexpected types.
// Read the pointer after skipping so containers identify the value, not their last child.
func checkAndSkipUnexpectedElement(iter *dashboardJSONReader, logContext map[string]any, allowedValues ...jsontext.Kind) bool {
	next := iter.kind()
	if slices.Contains(allowedValues, next) {
		return true
	}

	// Skip unexpected element.
	iter.skip()
	if iter.err != nil {
		return false
	}

	logger.Warn("Unexpected element in Dashboard JSON", logParams(iter, logContext,
		"got", valueTypesToString(next),
		"expected", valueTypesToString(allowedValues...),
	)...)
	return false
}

// readInt64 reads an integer field. Values that are valid JSON but not an int64
// are logged and ignored, so one invalid field does not drop the whole dashboard
// from search. The value itself is not logged because it is user content.
func readInt64(iter *dashboardJSONReader, logContext map[string]any) (int64, bool) {
	got := iter.kind()
	value, ok := iter.int64()
	if !ok && iter.err == nil {
		logger.Warn("Invalid integer in Dashboard JSON", logParams(iter, logContext,
			"got", valueTypesToString(got),
			"expected", "integer",
		)...)
	}
	return value, ok
}

// logParams reads the pointer after the value has been consumed, so it identifies the value itself.
func logParams(iter *dashboardJSONReader, logContext map[string]any, params ...any) []any {
	out := make([]any, 0, 2+len(params)+2*len(logContext))
	out = append(out, "jsonPointer", string(iter.decoder.StackPointer()))
	out = append(out, params...)
	// Map iteration is random, so a log message may look different each time if there are multiple entries in the map. That's fine.
	for k, v := range logContext {
		out = append(out, k, v)
	}
	return out
}

// logRecursionLimit logs when a nested element is skipped because it exceeds the maximum
// allowed nesting depth.
func logRecursionLimit(iter *dashboardJSONReader, field string, logContext map[string]any) {
	if iter.err != nil {
		return
	}
	logger.Warn("Dashboard JSON nesting exceeds maximum depth", logParams(iter, logContext, "field", field)...)
}

func valueTypesToString(allowedValues ...jsontext.Kind) string {
	expected := strings.Builder{}
	boolWritten := false
	for _, a := range allowedValues {
		if a == jsontext.KindTrue || a == jsontext.KindFalse {
			if boolWritten {
				continue
			}
			boolWritten = true
		}
		if expected.Len() > 0 {
			expected.WriteString(", ")
		}

		switch a {
		case jsontext.KindNull:
			expected.WriteString("null")
		case jsontext.KindString:
			expected.WriteString("string")
		case jsontext.KindNumber:
			expected.WriteString("number")
		case jsontext.KindTrue, jsontext.KindFalse:
			expected.WriteString("bool")
		case jsontext.KindBeginArray:
			expected.WriteString("array")
		case jsontext.KindBeginObject:
			expected.WriteString("object")
		default:
			expected.WriteString(fmt.Sprintf("unknown: %d", a))
		}
	}
	return expected.String()
}

func fillV1DefaultDatasources(dash *DashboardSummaryInfo, lookup DatasourceLookup) {
	for i, panel := range dash.Panels {
		if panel.isV2 || len(panel.Datasource) != 0 {
			continue
		}

		defaultDs := lookup.ByRef(nil)
		if defaultDs != nil {
			dash.Panels[i].Datasource = []DataSourceRef{*defaultDs}
		}
	}
}

func filterOutSpecialDatasources(dash *DashboardSummaryInfo) {
	for i := range dash.Panels {
		dash.Panels[i].Datasource = filterSpecialDatasourcesFromRefs(dash.Panels[i].Datasource)
	}
}

func replaceDatasourceVariables(dash *DashboardSummaryInfo, datasourceVariablesLookup *datasourceVariableLookup) {
	for i, panel := range dash.Panels {
		var dsVariableRefs []DataSourceRef
		var dsRefs []DataSourceRef

		// partition into actual datasource references and variables
		for i := range panel.Datasource {
			uid := panel.Datasource[i].UID
			if isVariableRef(uid) {
				dsVariableRefs = append(dsVariableRefs, panel.Datasource[i])
			} else {
				dsRefs = append(dsRefs, panel.Datasource[i])
			}
		}

		variables := findDatasourceRefsForVariables(dsVariableRefs, datasourceVariablesLookup)
		dash.Panels[i].Datasource = append(dsRefs, variables...)
	}
}

// special datasource UIDs that should be excluded from indexed panel datasource refs
const (
	specialDSMixed        = "-- Mixed --"
	specialDSDashboard    = "-- Dashboard --"
	specialDSGrafana      = "grafana"
	specialDSGrafanaAlias = "-- Grafana --"
)

func isSpecialDatasource(uid string) bool {
	return uid == specialDSMixed || uid == specialDSDashboard || uid == specialDSGrafana
}

func filterSpecialDatasourcesFromRefs(refs []DataSourceRef) []DataSourceRef {
	if len(refs) == 0 {
		return refs
	}
	out := make([]DataSourceRef, 0, len(refs))
	for _, ds := range refs {
		if !isSpecialDatasource(ds.UID) {
			out = append(out, ds)
		}
	}
	return out
}

func isVariableRef(uid string) bool {
	return strings.HasPrefix(uid, "$")
}

func getDataSourceVariableName(dsVariableRef DataSourceRef) string {
	if strings.HasPrefix(dsVariableRef.UID, "${") {
		return strings.TrimPrefix(strings.TrimSuffix(dsVariableRef.UID, "}"), "${")
	}

	return strings.TrimPrefix(dsVariableRef.UID, "$")
}

func findDatasourceRefsForVariables(dsVariableRefs []DataSourceRef, datasourceVariablesLookup *datasourceVariableLookup) []DataSourceRef {
	var referencedDs []DataSourceRef //nolint:prealloc
	for _, dsVariableRef := range dsVariableRefs {
		variableName := getDataSourceVariableName(dsVariableRef)
		refs := datasourceVariablesLookup.getDatasourceRefs(variableName)
		referencedDs = append(referencedDs, refs...)
	}
	return referencedDs
}

// nolint:gocyclo
func readpanelInfo(iter *dashboardJSONReader, lookup DatasourceLookup, lc map[string]any, depth int) (PanelSummaryInfo, bool) {
	panel := PanelSummaryInfo{}

	if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindBeginObject) {
		return panel, false
	}

	targets := newTargetInfo(lookup)

	for field := range iter.object() {
		if iter.kind() == jsontext.KindNull {
			if field == "datasource" {
				targets.addDatasource(iter, lc)
				continue
			}

			// Skip null values so we don't need special int handling
			iter.skip()
			continue
		}

		switch field {
		case "id":
			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindNumber, jsontext.KindString) {
				continue
			}
			if v, ok := readInt64(iter, lc); ok {
				panel.ID = v
			}

		case "type":
			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindString) {
				continue
			}
			panel.Type = iter.string()

		case "title":
			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindString) {
				continue
			}
			panel.Title = iter.string()

		case "description":
			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindString) {
				continue
			}
			panel.Description = iter.string()

		case "pluginVersion":
			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindString) {
				continue
			}
			panel.PluginVersion = iter.string() // since 7x (the saved version for the plugin model)

		case "libraryPanel":
			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindBeginObject) {
				continue
			}

			if uid := readObjectStrings(iter, "uid")[0]; uid.valid {
				panel.LibraryPanel = uid.value
			}

		case "datasource":
			targets.addDatasource(iter, lc)

		case "targets":
			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindBeginArray, jsontext.KindBeginObject) {
				continue
			}

			switch iter.kind() {
			case jsontext.KindBeginArray:
				for range iter.array() {
					targets.addTarget(iter, lc)
				}
			case jsontext.KindBeginObject:
				for range iter.object() {
					targets.addTarget(iter, lc)
				}
			default:
				iter.skip()
			}

		case "transformations":
			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindBeginArray) {
				continue
			}

			for range iter.array() {
				if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindBeginObject) {
					continue
				}

				for sub := range iter.object() {
					if sub == "id" {
						if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindString) {
							continue
						}

						panel.Transformer = append(panel.Transformer, iter.string())
					} else {
						iter.skip()
					}
				}
			}

		// Rows have nested panels
		case "panels":
			if depth >= maxPanelDepth {
				iter.skip()
				logRecursionLimit(iter, "panels", lc)
				continue
			}

			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindBeginArray) {
				continue
			}

			for range iter.array() {
				p, ok := readpanelInfo(iter, lookup, lc, depth+1)
				if ok {
					panel.Collapsed = append(panel.Collapsed, p)
				}
			}

		case "options", "gridPos", "fieldConfig":
			iter.skip()

		default:
			iter.skip()
		}
	}

	panel.Datasource = targets.GetDatasourceInfo()

	return panel, true
}

func readV2ElementInfo(iter *dashboardJSONReader, lookup DatasourceLookup, lc map[string]any) (PanelSummaryInfo, bool) {
	if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindBeginObject) {
		return PanelSummaryInfo{}, false
	}
	var kind string
	var panel PanelSummaryInfo
	for field := range iter.object() {
		if iter.kind() == jsontext.KindNull {
			iter.skip()
			continue
		}
		switch field {
		case "kind":
			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindString) {
				continue
			}
			kind = iter.string()
		case "spec":
			if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindBeginObject) {
				continue
			}
			// The spec can come before the kind.
			panel = readV2ElementSpec(iter, lookup, lc)
		default:
			iter.skip()
		}
	}
	switch kind {
	case "Panel":
		panel.LibraryPanel = ""
		panel.isV2 = true
		return panel, true
	case "LibraryPanel":
		return PanelSummaryInfo{Title: panel.Title, LibraryPanel: panel.LibraryPanel, isV2: true}, true
	default:
		return PanelSummaryInfo{}, false
	}
}

func readV2ElementSpec(iter *dashboardJSONReader, lookup DatasourceLookup, lc map[string]any) PanelSummaryInfo {
	panel := PanelSummaryInfo{}
	for field := range iter.object() {
		if iter.kind() == jsontext.KindNull {
			iter.skip()
			continue
		}
		switch field {
		case "title":
			if checkAndSkipUnexpectedElement(iter, lc, jsontext.KindString) {
				panel.Title = iter.string()
			}
		case "description":
			if checkAndSkipUnexpectedElement(iter, lc, jsontext.KindString) {
				panel.Description = iter.string()
			}
		case "vizConfig":
			if iter.kind() == jsontext.KindBeginObject {
				values := readObjectStrings(iter, "group", "kind")
				group, kind := values[0], values[1]
				// Stable v2 uses group; v2alpha1 puts the plugin id in kind.
				if group.valid && group.value != "" {
					panel.Type = group.value
				} else if kind.valid && kind.value != "" && kind.value != "VizConfig" {
					panel.Type = kind.value
				}
			} else {
				iter.skip()
			}
		case "data":
			if iter.kind() == jsontext.KindBeginObject {
				readV2PanelData(iter, lookup, &panel)
			} else {
				iter.skip()
			}
		case "libraryPanel":
			if iter.kind() == jsontext.KindBeginObject {
				if uid := readObjectStrings(iter, "uid")[0]; uid.valid {
					panel.LibraryPanel = uid.value
				}
			} else {
				iter.skip()
			}
		default:
			iter.skip()
		}
	}
	return panel
}

func readV2PanelData(iter *dashboardJSONReader, lookup DatasourceLookup, panel *PanelSummaryInfo) {
	var data PanelSummaryInfo
	for field := range iter.object() {
		if field != "spec" {
			iter.skip()
			continue
		}
		data = PanelSummaryInfo{}
		if iter.kind() == jsontext.KindBeginObject {
			readV2QueryGroupSpec(iter, lookup, &data)
		} else {
			iter.skip()
		}
	}
	panel.Transformer = append(panel.Transformer, data.Transformer...)
	panel.Datasource = append(panel.Datasource, data.Datasource...)
}

func readV2QueryGroupSpec(iter *dashboardJSONReader, lookup DatasourceLookup, panel *PanelSummaryInfo) {
	for field := range iter.object() {
		switch field {
		case "queries":
			panel.Datasource = readV2QueryDatasources(iter, lookup)
		case "transformations":
			panel.Transformer = nil
			if iter.kind() != jsontext.KindBeginArray {
				iter.skip()
				continue
			}
			for range iter.array() {
				if iter.kind() != jsontext.KindBeginObject {
					iter.skip()
					continue
				}
				if id := readObjectStrings(iter, "id")[0]; id.valid {
					panel.Transformer = append(panel.Transformer, id.value)
				}
			}
		default:
			iter.skip()
		}
	}
}

func readV2QueryDatasources(iter *dashboardJSONReader, lookup DatasourceLookup) []DataSourceRef {
	if iter.kind() != jsontext.KindBeginArray {
		iter.skip()
		return nil
	}

	targets := newTargetInfo(lookup)
	for range iter.array() {
		if iter.kind() != jsontext.KindBeginObject {
			iter.skip()
			continue
		}
		ref := readV2QueryDatasource(iter)
		if ref == nil {
			continue
		}
		switch ref.UID {
		case specialDSGrafanaAlias:
			ref.UID = specialDSGrafana
		case "default":
			ref.UID = ""
		}
		if resolved := targets.resolveRef(ref); resolved != nil {
			targets.storeRef(*resolved)
		}
	}
	return targets.GetDatasourceInfo()
}

// A nil reference means the query is missing, not that it uses the default datasource.
func readV2QueryDatasource(iter *dashboardJSONReader) *DataSourceRef {
	var current, legacy DataSourceRef
	var queryKind string
	var hasQuery bool
	for field := range iter.object() {
		if field != "spec" {
			iter.skip()
			continue
		}
		current, legacy, queryKind, hasQuery = DataSourceRef{}, DataSourceRef{}, "", false
		if iter.kind() != jsontext.KindBeginObject {
			iter.skip()
			continue
		}
		for field := range iter.object() {
			switch field {
			case "query":
				current, queryKind = DataSourceRef{}, ""
				hasQuery = iter.kind() == jsontext.KindBeginObject
				if hasQuery {
					current, queryKind = readV2DataQueryDatasource(iter)
					continue
				}
			case "datasource":
				// v2alpha1 stores the reference alongside the query.
				legacy = DataSourceRef{}
				if iter.kind() == jsontext.KindBeginObject {
					values := readObjectStrings(iter, "uid", "type")
					legacy = DataSourceRef{UID: values[0].value, Type: values[1].value}
					continue
				}
			}
			iter.skip()
		}
	}
	if current.UID != "" || (legacy.UID == "" && current.Type != "") {
		return &current
	}
	if legacy.Type == "" && queryKind != "DataQuery" {
		legacy.Type = queryKind
	}
	if hasQuery || legacy != (DataSourceRef{}) {
		return &legacy
	}
	return nil
}

func readV2DataQueryDatasource(iter *dashboardJSONReader) (ref DataSourceRef, kind string) {
	for field := range iter.object() {
		switch field {
		case "kind":
			kind = ""
			if iter.kind() == jsontext.KindString {
				kind = iter.string()
				continue
			}
		case "group":
			ref.Type = ""
			if iter.kind() == jsontext.KindString {
				ref.Type = iter.string()
				continue
			}
		case "datasource":
			ref.UID = ""
			if iter.kind() == jsontext.KindBeginObject {
				ref.UID = readObjectStrings(iter, "name")[0].value
				continue
			}
		}
		iter.skip()
	}
	return ref, kind
}

type jsonStringValue struct {
	value string
	valid bool
}

// Only materialize the indexed strings, since plugin configuration can be large.
func readObjectStrings(iter *dashboardJSONReader, names ...string) []jsonStringValue {
	values := make([]jsonStringValue, len(names))
	for name := range iter.object() {
		index := slices.Index(names, name)
		if index < 0 {
			iter.skip()
			continue
		}
		values[index] = jsonStringValue{}
		if iter.kind() == jsontext.KindString {
			values[index] = jsonStringValue{value: iter.string(), valid: true}
		} else {
			iter.skip()
		}
	}
	return values
}
