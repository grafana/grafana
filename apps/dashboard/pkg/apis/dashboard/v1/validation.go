package v1

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	"cuelang.org/go/cue/errors"
	cuejson "cuelang.org/go/encoding/json"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/grafana/grafana/apps/dashboard/pkg/migration/schemaversion"
)

//go:embed dashboard_kind.cue
var schemaSource string

//go:embed panel_validation.cue
var panelWriteSchema string

var (
	// The workspace CUE runtime initializes shared builtins during validation.
	writeValidationMu sync.Mutex
	writeSchema       = schemaSource + "\n" + panelWriteSchema
	dashboardSchema   = cue.ParsePath("lineage.schemas[0].schema.spec")
	panelSchema       = cue.ParsePath("#V1PanelWrite")
	libraryEnvelope   = cue.ParsePath("#LibraryPanelEnvelope")
	panelField        = cue.MakePath(cue.Str("panel"))
	panelsField       = cue.MakePath(cue.Str("panels"))
	typeField         = cue.MakePath(cue.Str("type"))
)

func ValidateDashboardSpec(obj *Dashboard, forceValidation bool) (field.ErrorList, field.ErrorList) {
	var schemaVersionError field.ErrorList
	schemaVersion := schemaversion.GetSchemaVersion(obj.Spec.Object)
	if schemaVersion != schemaversion.LATEST_VERSION {
		schemaVersionError = field.ErrorList{field.Invalid(field.NewPath("spec", "schemaVersion"), field.OmitValueType{}, fmt.Sprintf("Schema version %d is not supported - please upgrade to %d", schemaVersion, schemaversion.LATEST_VERSION))}
		if !forceValidation {
			return nil, schemaVersionError
		}
	}
	data, err := json.Marshal(obj.Spec.Object)
	if err != nil {
		return field.ErrorList{field.Invalid(field.NewPath("spec"), field.OmitValueType{}, err.Error())}, schemaVersionError
	}
	return validateV1Write(data, false, nil), schemaVersionError
}

// ValidateLibraryPanelSpec validates the display model as a one-panel v1 Dashboard.
func ValidateLibraryPanelSpec(data []byte) field.ErrorList {
	return validateV1Write(data, true, nil)
}

// ValidateLibraryPanelSpecUpdate allows a previously invalid panel property to
// survive an unrelated edit. Creates and newly invalid values stay strict.
func ValidateLibraryPanelSpecUpdate(data []byte, previous map[string]any) field.ErrorList {
	return validateV1Write(data, true, previous)
}

func validateV1Write(data []byte, library bool, previous map[string]any) field.ErrorList {
	specPath := field.NewPath("spec")
	expr, err := cuejson.Extract("spec.json", data)
	if err != nil {
		return field.ErrorList{field.Invalid(specPath, field.OmitValueType{}, err.Error())}
	}
	// Keep a single CUE context for this write only; a shared context retains payloads.
	writeValidationMu.Lock()
	defer writeValidationMu.Unlock()
	ctx := cuecontext.New()
	schema := ctx.CompileString(writeSchema)
	input := ctx.BuildExpr(expr)
	panel := schema.LookupPath(panelSchema)
	if library {
		if err := schema.LookupPath(libraryEnvelope).Unify(input).Validate(cue.Concrete(true)); err != nil {
			return field.ErrorList{field.Invalid(specPath, field.OmitValueType{}, err.Error())}
		}
		return validatePanel(panel, input.LookupPath(panelField), specPath.Child("panel"), previous)
	}
	checked := schema.LookupPath(dashboardSchema).Unify(input)
	var errs field.ErrorList
	for _, e := range errors.Errors(checked.Err()) {
		if ignoredPanelDiagnostic(e) {
			continue
		}
		parts := e.Path()
		if len(parts) > 4 {
			parts = parts[4:] // lineage.schemas[0].schema
		}
		if len(parts) > 1 && parts[0] == "spec" && visualizationField(input, parts[1:]) {
			continue // Report diagnostics from the actual visualization, not the unused row branch.
		}
		format, args := e.Msg()
		errs = append(errs, field.Invalid(field.NewPath(strings.Join(parts, ".")), field.OmitValueType{}, fmt.Sprintf(format, args...)))
	}
	if len(errs) != 0 {
		return errs
	}
	// A concrete match already satisfies the narrower legacy panel schema,
	// including its required fields. Only apply the wire compatibility view
	// when the legacy schema cannot describe the supplied panels.
	if p := checked.LookupPath(panelsField); p.Exists() && p.Validate(cue.Concrete(true)) == nil {
		return nil
	}
	// The legacy Panel | RowPanel union can hide errors on known fields when
	// plugin data is present. Check visualizations against the panel branch directly.
	return validateDashboardPanels(panel, input.LookupPath(panelsField), specPath.Child("panels"))
}

func visualizationField(input cue.Value, parts []string) bool {
	for len(parts) >= 2 && parts[0] == "panels" {
		i, err := strconv.Atoi(parts[1])
		if err != nil || i < 0 {
			return false
		}
		input = input.LookupPath(cue.MakePath(cue.Str("panels"), cue.Index(i)))
		kind, err := input.LookupPath(typeField).String()
		if err != nil {
			return false
		}
		if kind != "row" {
			return true
		}
		parts = parts[2:]
	}
	return false
}

func validateDashboardPanels(schema, panels cue.Value, path *field.Path) field.ErrorList {
	items, err := panels.List()
	if err != nil {
		return nil // The dashboard schema owns the shape of the list.
	}
	var errs field.ErrorList
	for i := 0; items.Next(); i++ {
		item := items.Value()
		kind := item.LookupPath(typeField)
		if !kind.Exists() {
			continue // Some legacy dashboard entries have no visualization type.
		}
		if t, _ := kind.String(); t == "row" {
			errs = append(errs, validateDashboardPanels(schema, item.LookupPath(panelsField), path.Index(i).Child("panels"))...)
		} else {
			errs = append(errs, validatePanel(schema, item, path.Index(i), nil)...)
		}
	}
	return errs
}

func validatePanel(schema, panel cue.Value, path *field.Path, previous map[string]any) field.ErrorList {
	diagnostics := func(value cue.Value) []errors.Error {
		return errors.Errors(schema.FillPath(panelField, value).Validate(cue.Concrete(true)))
	}
	problems := diagnostics(panel)
	var old cue.Value
	var existing map[string]bool
	if len(problems) > 0 && previous != nil {
		old = schema.Context().Encode(previous)
		existing = map[string]bool{}
		for _, e := range diagnostics(old) {
			existing[e.Error()] = true
		}
	}
	var errs field.ErrorList
	for _, e := range problems {
		if ignoredPanelDiagnostic(e) {
			continue
		}
		p := path
		parts := e.Path()
		if len(parts) > 0 {
			parts = parts[1:] // #V1PanelWrite
		}
		if len(parts) > 0 && parts[0] == "fields" {
			parts = parts[1:]
		}
		if len(parts) > 0 && existing[e.Error()] {
			// Compare the whole property, not an error string or a list index:
			// a changed query or reordered list must not inherit an old exception.
			property := cue.MakePath(cue.Str(parts[0]))
			before, after := old.LookupPath(property), panel.LookupPath(property)
			if before.Exists() && after.Exists() && before.Equals(after) {
				continue
			}
		}
		for _, part := range parts {
			if i, err := strconv.Atoi(part); err == nil {
				p = p.Index(i)
			} else {
				p = p.Child(part)
			}
		}
		format, args := e.Msg()
		errs = append(errs, field.Invalid(p, field.OmitValueType{}, fmt.Sprintf(format, args...)))
	}
	return errs
}

func ignoredPanelDiagnostic(e errors.Error) bool {
	// V1 accepts unknown plugin fields. CUE also supplies more specific errors for disjunctions.
	format, _ := e.Msg()
	return strings.Contains(format, "field not allowed") || strings.Contains(format, "disjunction")
}
