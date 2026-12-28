package v2alpha1

import (
	_ "embed"
	json "encoding/json"
	fmt "fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"k8s.io/apimachinery/pkg/util/validation/field"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/errors"

	"github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/cuevalidator"
)

// ValidateDashboardSpec validates a new dashboard.
func ValidateDashboardSpec(obj *Dashboard) field.ErrorList {
	return ValidateDashboardSpecUpdate(obj, nil)
}

// ValidateDashboardSpecUpdate validates obj as an update of old, the stored dashboard.
// A nil old validates obj as a new dashboard.
func ValidateDashboardSpecUpdate(obj *Dashboard, old *Dashboard) field.ErrorList {
	data, err := json.Marshal(obj.Spec)
	if err != nil {
		return field.ErrorList{
			field.Invalid(field.NewPath("spec"), field.OmitValueType{}, err.Error()),
		}
	}

	// Custom validation for action query params and headers
	validateAndTrimActionArrays(obj)

	if err := getValidator().Validate(data); err != nil {
		errs := field.ErrorList{}

		for _, e := range errors.Errors(err) {
			if
			// We don't want to return confusing "empty disjunction" errors,
			// because the users don't necessarily understand what to do with them.
			// For empty disjunctions, CUE will also return more specific errors,
			// so we can safely ignore the generic ones.
			strings.Contains(e.Error(), "disjunction") ||
				// We don't want to return errors about unknown fields either.
				strings.Contains(e.Error(), "field not allowed") {
				continue
			}

			if strings.Contains(e.Error(), "mismatched types null and list") {
				// Go populates empty slices as nil, which the cue validator does not like
				continue
			}

			// We want to manually format the error message,
			// because e.Error() contains the full CUE path.
			format, args := e.Msg()

			errs = append(errs, field.Invalid(
				field.NewPath(formatErrorPath(e.Path())),
				field.OmitValueType{},
				fmt.Sprintf(format, args...),
			))
		}

		if len(errs) > 0 {
			return errs
		}
	}

	var oldSpec *DashboardSpec
	if old != nil {
		oldSpec = &old.Spec
	}
	return validateUniqueElements(&obj.Spec, oldSpec)
}

// The frontend keys each panel by its element's spec.id, so two references to one
// element produce two panels with the same key, and edits go to the wrong one.
// Two elements that share a spec.id cause the same bug.
// Library panels are the supported way to show the same panel twice.
//
// A duplicate that the stored dashboard already has is allowed on update, so that
// moves, restores and syncs of existing dashboards keep working.
func validateUniqueElements(spec *DashboardSpec, old *DashboardSpec) field.ErrorList {
	refErrs := validateUniqueElementReferences(spec.Layout)
	idErrs := validateUniquePanelIDs(spec.Elements)
	if old != nil {
		refErrs = withoutExistingDuplicates(refErrs, validateUniqueElementReferences(old.Layout))
		idErrs = withoutExistingDuplicates(idErrs, validateUniquePanelIDs(old.Elements))
	}
	return append(refErrs, idErrs...)
}

func withoutExistingDuplicates(errs, existing field.ErrorList) field.ErrorList {
	if len(errs) == 0 || len(existing) == 0 {
		return errs
	}
	// Count per value, so an update can keep the duplicates it had but not add more.
	allowed := make(map[any]int, len(existing))
	for _, e := range existing {
		allowed[e.BadValue]++
	}
	var kept field.ErrorList
	for _, e := range errs {
		if allowed[e.BadValue] > 0 {
			allowed[e.BadValue]--
			continue
		}
		kept = append(kept, e)
	}
	return kept
}

func validateUniquePanelIDs(elements map[string]DashboardElement) field.ErrorList {
	var errs field.ErrorList
	seen := map[float64]string{}
	for _, name := range slices.Sorted(maps.Keys(elements)) {
		element := elements[name]
		var id float64
		switch {
		case element.PanelKind != nil:
			id = element.PanelKind.Spec.Id
		case element.LibraryPanelKind != nil:
			id = element.LibraryPanelKind.Spec.Id
		default:
			continue
		}
		first, ok := seen[id]
		if !ok {
			seen[id] = name
			continue
		}
		err := field.Duplicate(field.NewPath("spec", "elements").Key(name).Child("spec", "id"), id)
		err.Detail = fmt.Sprintf("element %q already uses this id; each panel and library panel element needs its own spec.id", first)
		errs = append(errs, err)
	}
	return errs
}

func validateUniqueElementReferences(layout DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind) field.ErrorList {
	seen := map[string]*field.Path{}
	return checkLayoutElementReferences(layout.GridLayoutKind, layout.AutoGridLayoutKind, layout.RowsLayoutKind, layout.TabsLayoutKind, field.NewPath("spec", "layout"), seen)
}

func checkLayoutElementReferences(grid *DashboardGridLayoutKind, autoGrid *DashboardAutoGridLayoutKind, rows *DashboardRowsLayoutKind, tabs *DashboardTabsLayoutKind, path *field.Path, seen map[string]*field.Path) field.ErrorList {
	var errs field.ErrorList
	if grid != nil {
		for i, item := range grid.Spec.Items {
			if err := checkElementReference(item.Spec.Element, path.Child("spec", "items").Index(i).Child("spec", "element", "name"), seen); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if autoGrid != nil {
		for i, item := range autoGrid.Spec.Items {
			if err := checkElementReference(item.Spec.Element, path.Child("spec", "items").Index(i).Child("spec", "element", "name"), seen); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if rows != nil {
		for i, row := range rows.Spec.Rows {
			l := row.Spec.Layout
			errs = append(errs, checkLayoutElementReferences(l.GridLayoutKind, l.AutoGridLayoutKind, l.RowsLayoutKind, l.TabsLayoutKind, path.Child("spec", "rows").Index(i).Child("spec", "layout"), seen)...)
		}
	}
	if tabs != nil {
		for i, tab := range tabs.Spec.Tabs {
			l := tab.Spec.Layout
			errs = append(errs, checkLayoutElementReferences(l.GridLayoutKind, l.AutoGridLayoutKind, l.RowsLayoutKind, l.TabsLayoutKind, path.Child("spec", "tabs").Index(i).Child("spec", "layout"), seen)...)
		}
	}
	return errs
}

func checkElementReference(ref DashboardElementReference, path *field.Path, seen map[string]*field.Path) *field.Error {
	first, ok := seen[ref.Name]
	if !ok {
		seen[ref.Name] = path
		return nil
	}
	err := field.Duplicate(path, ref.Name)
	err.Detail = fmt.Sprintf("element is already referenced at %s; an element can appear only once in the layout, use a library panel to show the same panel more than once", first)
	return err
}

// Validates and trims action query params and headers to exactly 2 elements each
// This is because we couldn't generate with cue a go struct that would have exactly two strings in each sub-array
func validateAndTrimActionArrays(obj *Dashboard) {
	for _, element := range obj.Spec.Elements {
		if element.PanelKind != nil {
			panelElement := element.PanelKind
			if panelElement.Spec.VizConfig.Spec.FieldConfig.Defaults.Actions != nil {
				processActions(panelElement.Spec.VizConfig.Spec.FieldConfig.Defaults.Actions)
			}
		}
	}
}

// Helper function to process action arrays
func processActions(actions []DashboardAction) {
	for _, action := range actions {
		// Process FetchOptions if present
		if action.Fetch != nil {
			if action.Fetch.QueryParams != nil {
				action.Fetch.QueryParams = trimStringArrays(action.Fetch.QueryParams)
			}
			if action.Fetch.Headers != nil {
				action.Fetch.Headers = trimStringArrays(action.Fetch.Headers)
			}
		}

		// Process InfinityOptions if present
		if action.Infinity != nil {
			if action.Infinity.QueryParams != nil {
				action.Infinity.QueryParams = trimStringArrays(action.Infinity.QueryParams)
			}
			if action.Infinity.Headers != nil {
				action.Infinity.Headers = trimStringArrays(action.Infinity.Headers)
			}
		}
	}
}

// Helper function to trim 2D string arrays to exactly 2 elements per sub-array
func trimStringArrays(arrays [][]string) [][]string {
	if arrays == nil {
		return arrays
	}

	result := make([][]string, len(arrays))
	for i, arr := range arrays {
		if len(arr) > 2 {
			result[i] = arr[:2]
		} else {
			result[i] = arr
		}
	}
	return result
}

func formatErrorPath(path []string) string {
	return strings.Join(path, ".")
}

var (
	validator     *cuevalidator.Validator
	getSchemaOnce sync.Once
)

//go:embed dashboard_spec.cue
var schemaSource string

func getValidator() *cuevalidator.Validator {
	getSchemaOnce.Do(func() {
		validator = cuevalidator.NewValidatorFromSource(
			schemaSource,
			cue.ParsePath("DashboardSpec"),
		)
	})

	return validator
}
