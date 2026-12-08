package dashboard

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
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
	dash, err := readDashboardJSON("$", iter, lookup, logContext, 0)
	if err != nil {
		return dash, err
	}
	// A dashboard is one JSON document; validate the entire wrapper and trailing input.
	if _, err := iter.decoder.ReadToken(); err != io.EOF {
		if err == nil {
			err = errors.New("unexpected data after dashboard JSON")
		}
		return dash, err
	}
	return dash, nil
}

// nolint:gocyclo
func readDashboardJSON(jsonPath string, iter *dashboardJSONReader, lookup DatasourceLookup, lc map[string]any, specDepth int) (*DashboardSummaryInfo, error) {
	dash := &DashboardSummaryInfo{}

	if !checkAndSkipUnexpectedElement(iter, jsonPath, lc, jsontext.KindBeginObject) {
		if iter.err != nil {
			return dash, iter.err
		}
		return dash, errors.New("expected JSON object at " + jsonPath)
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
				logRecursionLimit(jsonPath+".spec", "spec", lc)
				iter.skip()
				continue
			}
			var err error
			wrapped, err = readDashboardJSON(jsonPath+".spec", iter, lookup, lc, specDepth+1)
			if err != nil {
				return wrapped, err
			}

		case "id":
			if !checkAndSkipUnexpectedElement(iter, jsonPath+".id", lc, jsontext.KindNumber) {
				continue
			}
			dash.ID = iter.int64()

		case "title":
			if !checkAndSkipUnexpectedElement(iter, jsonPath+".title", lc, jsontext.KindString) {
				continue
			}
			dash.Title = iter.string()

		case "description":
			if !checkAndSkipUnexpectedElement(iter, jsonPath+".description", lc, jsontext.KindString) {
				continue
			}
			dash.Description = iter.string()

		case "schemaVersion":
			if !checkAndSkipUnexpectedElement(iter, jsonPath+".schemaVersion", lc, jsontext.KindNumber, jsontext.KindString) {
				continue
			}

			switch iter.kind() {
			case jsontext.KindNumber:
				dash.SchemaVersion = iter.int64()
			case jsontext.KindString:
				val := iter.string()
				if v, err := strconv.ParseInt(val, 10, 64); err == nil {
					dash.SchemaVersion = v
				}
			default:
				iter.skip()
			}

		case "timezone":
			if !checkAndSkipUnexpectedElement(iter, jsonPath+".timezone", lc, jsontext.KindString) {
				continue
			}
			dash.TimeZone = iter.string()

		case "editable":
			if !checkAndSkipUnexpectedElement(iter, jsonPath+".editable", lc, jsontext.KindString, jsontext.KindTrue, jsontext.KindFalse) {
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
			if !checkAndSkipUnexpectedElement(iter, jsonPath+".refresh", lc, jsontext.KindString, jsontext.KindTrue, jsontext.KindFalse) {
				continue
			}

			if iter.kind() == jsontext.KindTrue || iter.kind() == jsontext.KindFalse {
				iter.skip()
				continue
			}
			dash.Refresh = iter.string()

		case "tags":
			tagsPath := jsonPath + ".tags"

			// Only support string array tags. Ignore everything else.
			if !checkAndSkipUnexpectedElement(iter, tagsPath, lc, jsontext.KindBeginArray) {
				continue
			}

			for ix := range iter.array() {
				if !checkAndSkipUnexpectedElement(iter, fmt.Sprintf("%s[%d]", tagsPath, ix), lc, jsontext.KindString) {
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
			if !checkAndSkipUnexpectedElement(iter, jsonPath+".links", lc, jsontext.KindBeginArray) {
				continue
			}

			for range iter.array() {
				iter.skip()
				dash.LinkCount++
			}

		case "time":
			if !checkAndSkipUnexpectedElement(iter, jsonPath+".time", lc, jsontext.KindBeginObject) {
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
			panelsPath := jsonPath + ".panels"
			if !checkAndSkipUnexpectedElement(iter, panelsPath, lc, jsontext.KindBeginArray) {
				continue
			}

			for ix := range iter.array() {
				p, ok := readpanelInfo(iter, lookup, fmt.Sprintf("%s[%d]", panelsPath, ix), lc, 0)
				if ok {
					dash.Panels = append(dash.Panels, p)
				}
			}

		case "elements":
			// needed for v2 dashboards
			elementsPath := jsonPath + ".elements"
			if !checkAndSkipUnexpectedElement(iter, elementsPath, lc, jsontext.KindBeginObject) {
				continue
			}
			for elementKey := range iter.object() {
				p, ok := readV2ElementInfo(iter, lookup, fmt.Sprintf("%s.%s", elementsPath, elementKey), lc)
				if ok {
					dash.Panels = append(dash.Panels, p)
				}
			}

		case "templating":
			templatingPath := jsonPath + ".templating"
			if !checkAndSkipUnexpectedElement(iter, templatingPath, lc, jsontext.KindBeginObject) {
				continue
			}

			for sub := range iter.object() {
				// Skip all null values silently.
				if iter.kind() == jsontext.KindNull {
					iter.skip()
					continue
				}

				if sub == "list" {
					templatingListPath := templatingPath + ".list"
					if !checkAndSkipUnexpectedElement(iter, templatingListPath, lc, jsontext.KindBeginArray) {
						continue
					}

					for ix := range iter.array() {
						// Skip all null elements silently.
						if iter.kind() == jsontext.KindNull {
							iter.skip()
							continue
						}

						tv := templateVariable{}

						templatingListElementPath := fmt.Sprintf("%s[%d]", templatingListPath, ix)
						if !checkAndSkipUnexpectedElement(iter, templatingListElementPath, lc, jsontext.KindBeginObject) {
							continue
						}

						for k := range iter.object() {
							switch k {
							case "name":
								if !checkAndSkipUnexpectedElement(iter, templatingListElementPath+".name", lc, jsontext.KindString) {
									continue
								}

								name := iter.string()
								dash.TemplateVars = append(dash.TemplateVars, name)
								tv.name = name
							case "type":
								if !checkAndSkipUnexpectedElement(iter, templatingListElementPath+".type", lc, jsontext.KindString) {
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
								if !checkAndSkipUnexpectedElement(iter, templatingListElementPath+".current", lc, jsontext.KindBeginObject, jsontext.KindBeginArray) {
									continue
								}

								if iter.kind() == jsontext.KindBeginArray {
									iter.skip()
									continue
								}

								for c := range iter.object() {
									if c == "value" {
										tv.current.value = readDatasourceVariableValue(iter)
									} else {
										iter.skip()
									}
								}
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
	fillDefaultDatasources(dash, lookup)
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

var logger = log.New("services.store.kind.dashboard")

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

// checkAndSkipUnexpectedElement verifies if the next JSON element matches any allowed value types for the specified JSON path.
// If the type matches, it returns true, otherwise it skips the element, logs an error, and returns false.
func checkAndSkipUnexpectedElement(iter *dashboardJSONReader, jsonPath string, logContext map[string]any, allowedValues ...jsontext.Kind) bool {
	next := iter.kind()
	if slices.Contains(allowedValues, next) {
		return true
	}

	// Skip unexpected element.
	iter.skip()
	if iter.err != nil {
		return false
	}

	// Prepare log message.
	params := []any{
		"jsonPath", jsonPath,
		"got", valueTypesToString(next),
		"expected", valueTypesToString(allowedValues...),
	}

	// Map iteration is random, so a log message may look different each time if there are multiple entries in the map. That's fine.
	for k, v := range logContext {
		params = append(params, k, v)
	}

	logger.Error("Unexpected element in Dashboard JSON", params...)
	return false
}

// logRecursionLimit logs when a nested element is skipped because it exceeds the maximum
// allowed nesting depth, mirroring how checkAndSkipUnexpectedElement appends log context.
func logRecursionLimit(jsonPath, field string, logContext map[string]any) {
	params := make([]any, 0, 4+2*len(logContext))
	params = append(params, "jsonPath", jsonPath, "field", field)
	for k, v := range logContext {
		params = append(params, k, v)
	}
	logger.Error("Dashboard JSON nesting exceeds maximum depth", params...)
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

func panelRequiresDatasource(panel PanelSummaryInfo) bool {
	return panel.Type != "row"
}

func fillDefaultDatasources(dash *DashboardSummaryInfo, lookup DatasourceLookup) {
	for i, panel := range dash.Panels {
		if len(panel.Datasource) != 0 || !panelRequiresDatasource(PanelSummaryInfo{}) {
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
	specialDSMixed     = "-- Mixed --"
	specialDSDashboard = "-- Dashboard --"
	specialDSGrafana   = "grafana"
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
func readpanelInfo(iter *dashboardJSONReader, lookup DatasourceLookup, jsonPath string, lc map[string]any, depth int) (PanelSummaryInfo, bool) {
	panel := PanelSummaryInfo{}

	if !checkAndSkipUnexpectedElement(iter, jsonPath, lc, jsontext.KindBeginObject) {
		return panel, false
	}

	targets := newTargetInfo(lookup)

	for field := range iter.object() {
		if iter.kind() == jsontext.KindNull {
			if field == "datasource" {
				targets.addDatasource(iter, jsonPath+".datasource", lc)
				continue
			}

			// Skip null values so we don't need special int handling
			iter.skip()
			continue
		}

		switch field {
		case "id":
			if !checkAndSkipUnexpectedElement(iter, jsonPath+".id", lc, jsontext.KindNumber, jsontext.KindString) {
				continue
			}

			if iter.kind() == jsontext.KindString {
				id, err := strconv.ParseInt(iter.string(), 10, 64)
				if err == nil {
					panel.ID = id
				}
			} else {
				panel.ID = iter.int64()
			}

		case "type":
			if !checkAndSkipUnexpectedElement(iter, jsonPath+".type", lc, jsontext.KindString) {
				continue
			}
			panel.Type = iter.string()

		case "title":
			if !checkAndSkipUnexpectedElement(iter, jsonPath+".title", lc, jsontext.KindString) {
				continue
			}
			panel.Title = iter.string()

		case "description":
			if !checkAndSkipUnexpectedElement(iter, jsonPath+".description", lc, jsontext.KindString) {
				continue
			}
			panel.Description = iter.string()

		case "pluginVersion":
			if !checkAndSkipUnexpectedElement(iter, jsonPath+".pluginVersion", lc, jsontext.KindString) {
				continue
			}
			panel.PluginVersion = iter.string() // since 7x (the saved version for the plugin model)

		case "libraryPanel":
			if !checkAndSkipUnexpectedElement(iter, jsonPath+".libraryPanel", lc, jsontext.KindBeginObject) {
				continue
			}

			if uid := readObjectStrings(iter, "uid")[0]; uid.valid {
				panel.LibraryPanel = uid.value
			}

		case "datasource":
			targets.addDatasource(iter, jsonPath+".datasource", lc)

		case "targets":
			if !checkAndSkipUnexpectedElement(iter, jsonPath+".targets", lc, jsontext.KindBeginArray, jsontext.KindBeginObject) {
				continue
			}

			switch iter.kind() {
			case jsontext.KindBeginArray:
				for ix := range iter.array() {
					targets.addTarget(iter, fmt.Sprintf("%s.targets[%d]", jsonPath, ix), lc)
				}
			case jsontext.KindBeginObject:
				for fn := range iter.object() {
					targets.addTarget(iter, jsonPath+".targets."+fn, lc)
				}
			default:
				iter.skip()
			}

		case "transformations":
			if !checkAndSkipUnexpectedElement(iter, jsonPath+".transformations", lc, jsontext.KindBeginArray) {
				continue
			}

			for ix := range iter.array() {
				if !checkAndSkipUnexpectedElement(iter, fmt.Sprintf("%s.transformations[%d]", jsonPath, ix), lc, jsontext.KindBeginObject) {
					continue
				}

				for sub := range iter.object() {
					if sub == "id" {
						if !checkAndSkipUnexpectedElement(iter, fmt.Sprintf("%s.transformations[%d].id", jsonPath, ix), lc, jsontext.KindString) {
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
				logRecursionLimit(jsonPath+".panels", "panels", lc)
				iter.skip()
				continue
			}

			if !checkAndSkipUnexpectedElement(iter, jsonPath+".panels", lc, jsontext.KindBeginArray) {
				continue
			}

			for ix := range iter.array() {
				p, ok := readpanelInfo(iter, lookup, fmt.Sprintf("%s.panels[%d]", jsonPath, ix), lc, depth+1)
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

func readV2ElementInfo(iter *dashboardJSONReader, lookup DatasourceLookup, jsonPath string, lc map[string]any) (PanelSummaryInfo, bool) {
	if !checkAndSkipUnexpectedElement(iter, jsonPath, lc, jsontext.KindBeginObject) {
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
			if !checkAndSkipUnexpectedElement(iter, jsonPath+".kind", lc, jsontext.KindString) {
				continue
			}
			kind = iter.string()
		case "spec":
			specPath := jsonPath + ".spec"
			if !checkAndSkipUnexpectedElement(iter, specPath, lc, jsontext.KindBeginObject) {
				continue
			}
			switch kind {
			case "Panel":
				panel = readV2PanelSpec(iter, lookup, specPath, lc)
			case "LibraryPanel":
				panel = readV2LibraryPanelSpec(iter, specPath, lc)
			default:
				iter.skip()
			}
		default:
			iter.skip()
		}
	}
	return panel, kind == "Panel" || kind == "LibraryPanel"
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

func readV2PanelSpec(iter *dashboardJSONReader, lookup DatasourceLookup, jsonPath string, lc map[string]any) PanelSummaryInfo {
	panel := PanelSummaryInfo{}
	for field := range iter.object() {
		if iter.kind() == jsontext.KindNull {
			iter.skip()
			continue
		}
		switch field {
		case "title":
			if checkAndSkipUnexpectedElement(iter, jsonPath+".title", lc, jsontext.KindString) {
				panel.Title = iter.string()
			}
		case "description":
			if checkAndSkipUnexpectedElement(iter, jsonPath+".description", lc, jsontext.KindString) {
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
				readV2PanelData(iter, &panel)
			} else {
				iter.skip()
			}
		default:
			iter.skip()
		}
	}
	panel.Datasource = filterSpecialDatasourcesFromRefs(panel.Datasource)
	return panel
}

func readV2PanelData(iter *dashboardJSONReader, panel *PanelSummaryInfo) {
	var data PanelSummaryInfo
	for field := range iter.object() {
		if field != "spec" {
			iter.skip()
			continue
		}
		data = PanelSummaryInfo{}
		if iter.kind() == jsontext.KindBeginObject {
			readV2QueryGroupSpec(iter, &data)
		} else {
			iter.skip()
		}
	}
	panel.Transformer = append(panel.Transformer, data.Transformer...)
	panel.Datasource = append(panel.Datasource, data.Datasource...)
}

func readV2QueryGroupSpec(iter *dashboardJSONReader, panel *PanelSummaryInfo) {
	for field := range iter.object() {
		switch field {
		case "transformations":
			panel.Transformer = nil
		case "queries":
			panel.Datasource = nil
		default:
			iter.skip()
			continue
		}
		if iter.kind() != jsontext.KindBeginArray {
			iter.skip()
			continue
		}
		for range iter.array() {
			if iter.kind() != jsontext.KindBeginObject {
				iter.skip()
				continue
			}
			if field == "transformations" {
				if id := readObjectStrings(iter, "id")[0]; id.valid {
					panel.Transformer = append(panel.Transformer, id.value)
				}
			} else {
				ref := readV2QueryDatasource(iter)
				if ref.UID != "" {
					panel.Datasource = append(panel.Datasource, ref)
				}
			}
		}
	}
}

func readV2QueryDatasource(iter *dashboardJSONReader) DataSourceRef {
	var ref DataSourceRef
	for name := range iter.object() {
		if name != "datasource" {
			iter.skip()
			continue
		}
		ref = DataSourceRef{}
		if iter.kind() == jsontext.KindBeginObject {
			values := readObjectStrings(iter, "uid", "type")
			ref = DataSourceRef{UID: values[0].value, Type: values[1].value}
		} else {
			iter.skip()
		}
	}
	return ref
}

func readV2LibraryPanelSpec(iter *dashboardJSONReader, jsonPath string, lc map[string]any) PanelSummaryInfo {
	panel := PanelSummaryInfo{}
	for field := range iter.object() {
		if iter.kind() == jsontext.KindNull {
			iter.skip()
			continue
		}
		switch field {
		case "title":
			if checkAndSkipUnexpectedElement(iter, jsonPath+".title", lc, jsontext.KindString) {
				panel.Title = iter.string()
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
