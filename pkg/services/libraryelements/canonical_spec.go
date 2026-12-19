package libraryelements

import (
	"encoding/json"
	"maps"
	"math"
	"slices"
	"strconv"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kjson "k8s.io/apimachinery/pkg/util/json"
	"k8s.io/apimachinery/pkg/util/validation/field"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv1beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1beta1"
	"github.com/grafana/grafana/apps/dashboard/pkg/migration"
	"github.com/grafana/grafana/apps/dashboard/pkg/migration/conversion"
	"github.com/grafana/grafana/pkg/kinds/dashboard"
)

// CanonicalLibraryPanelSpec is the nested beta API shape. Keep panel data
// unstructured during conversion so we can detect schema mismatches without
// silently dropping existing settings.
type CanonicalLibraryPanelSpec dashv1beta1.LibraryPanelSpec

// ValidateLibraryPanelStorageFields rejects values the flat storage representation cannot preserve.
func ValidateLibraryPanelStorageFields(spec dashv1beta1.LibraryPanelSpec) field.ErrorList {
	var errs field.ErrorList
	path := field.NewPath("spec")
	if spec.Title == "" {
		errs = append(errs, field.Required(path.Child("title"), "library panel title must not be empty"))
	}
	panelPath := path.Child("panel")
	if spec.Panel == nil {
		return append(errs, field.Required(panelPath, "panel must be an object"))
	}
	if panelType, ok := spec.Panel["type"].(string); !ok || panelType == "" {
		errs = append(errs, field.Invalid(panelPath.Child("type"), field.OmitValueType{}, "must be a nonempty string"))
	}
	// Alpha storage does not represent these fields. Reject them in all modes
	// instead of accepting a write that silently discards them.
	for _, key := range []string{"id", "libraryPanel"} {
		if _, ok := spec.Panel[key]; ok {
			errs = append(errs, field.Forbidden(panelPath.Child(key), "not supported by library panel storage"))
		}
	}
	errs = append(errs, unrepresentableFields(spec.Panel["gridPos"], panelPath.Child("gridPos"), "x", "y", "w", "h")...)
	checkDatasource := func(value any, path *field.Path) {
		errs = append(errs, unrepresentableFields(value, path, "uid", "type", "apiVersion")...)
	}
	checkDatasource(spec.Panel["datasource"], panelPath.Child("datasource"))
	targets, _ := spec.Panel["targets"].([]any)
	for i, target := range targets {
		query, _ := target.(map[string]any)
		path := panelPath.Child("targets").Index(i)
		checkDatasource(query["datasource"], path.Child("datasource"))
		if limit := query["maxDataPoints"]; limit != nil && !validQueryLimit(limit) {
			errs = append(errs, field.Invalid(path.Child("maxDataPoints"), field.OmitValueType{}, "must be a 64-bit integer or null"))
		}
	}
	return errs
}

// Unlike the panel-level option, the SDK query limit is an int64. Legacy
// queries may also encode the integer as a string.
func validQueryLimit(value any) bool {
	switch n := value.(type) {
	case int64, int:
		return true
	case float64:
		// An overflowing integer can round to either boundary. Exact
		// MinInt64 arrives as int64, not as a rounded JSON number.
		return n > math.MinInt64 && n < 1<<63 && n == math.Trunc(n)
	case string:
		_, err := strconv.ParseInt(n, 10, 64)
		return err == nil
	default:
		return false
	}
}

// Alpha uses typed grid and datasource structs. Accepting other nested fields
// would acknowledge a successful write and silently drop them on the next read.
func unrepresentableFields(value any, path *field.Path, supported ...string) field.ErrorList {
	obj, _ := value.(map[string]any)
	var unknown []string
	for key := range obj {
		if !slices.Contains(supported, key) {
			unknown = append(unknown, key)
		}
	}
	slices.Sort(unknown)
	errs := make(field.ErrorList, 0, len(unknown))
	for _, key := range unknown {
		errs = append(errs, field.Forbidden(path.Child(key), "not supported by library panel storage"))
	}
	return errs
}

// ToCanonicalLibraryPanelSpec converts the current v0alpha1 representation,
// including settings previously stored in status.missing.
func ToCanonicalLibraryPanelSpec(panel *dashv0.LibraryPanel) (CanonicalLibraryPanelSpec, error) {
	spec := CanonicalLibraryPanelSpec{Title: panel.Spec.Title}
	body, err := LibraryPanelToLegacyModel(panel)
	if err != nil {
		return spec, err
	}
	if err := kjson.Unmarshal(body, &spec.Panel); err != nil {
		return spec, err
	}
	// The legacy serializer emits {} when field config is absent. In the
	// dashboard schema fieldConfig is optional but an object needs defaults
	// and overrides.
	if config, ok := spec.Panel["fieldConfig"].(map[string]any); ok && len(config) == 0 {
		delete(spec.Panel, "fieldConfig")
	}
	migration.NormalizePanelForSave(spec.Panel)
	conversion.NormalizePanelDatasources(spec.Panel)
	return spec, nil
}

// ToV0Alpha1 returns a converted copy with the existing flat spec and legacy
// settings fallback, leaving identity and status warnings intact.
func (spec CanonicalLibraryPanelSpec) ToV0Alpha1(original *dashv0.LibraryPanel) (*dashv0.LibraryPanel, error) {
	panel := spec.Panel
	if grid, ok := panel["gridPos"].(map[string]any); ok && grid != nil {
		_, hasHeight := grid["h"]
		_, hasWidth := grid["w"]
		if !hasHeight || !hasWidth {
			// CUE validates against defaults but does not write them back.
			// The flat alpha fields would otherwise store omitted dimensions as zero.
			defaults := dashboard.NewGridPos()
			grid = maps.Clone(grid)
			if !hasHeight {
				grid["h"] = int64(defaults.H)
			}
			if !hasWidth {
				grid["w"] = int64(defaults.W)
			}
			panel = maps.Clone(panel)
			panel["gridPos"] = grid
		}
	}
	body, err := json.Marshal(panel)
	if err != nil {
		return nil, err
	}
	flat, status, err := LegacyModelToLibraryPanel(spec.Title, body)
	if err != nil {
		return nil, err
	}
	result := original.DeepCopy()
	result.Spec = flat
	if result.Status == nil {
		result.Status = status
	} else {
		result.Status.Missing = status.Missing
	}
	return result, nil
}

func LibraryPanelToV1Beta1(in *dashv0.LibraryPanel) (*dashv1beta1.LibraryPanel, error) {
	spec, err := ToCanonicalLibraryPanelSpec(in)
	if err != nil {
		return nil, err
	}
	out := &dashv1beta1.LibraryPanel{
		TypeMeta:   metav1.TypeMeta{APIVersion: dashv1beta1.APIVERSION, Kind: "LibraryPanel"},
		ObjectMeta: *in.ObjectMeta.DeepCopy(),
		Spec:       dashv1beta1.LibraryPanelSpec(spec),
	}
	if in.Status != nil && len(in.Status.Warnings) > 0 {
		out.Status.Warnings = slices.Clone(in.Status.Warnings)
	}
	return out, nil
}

func LibraryPanelToV0Alpha1(in *dashv1beta1.LibraryPanel) (*dashv0.LibraryPanel, error) {
	spec := CanonicalLibraryPanelSpec(in.Spec)
	original := &dashv0.LibraryPanel{
		TypeMeta:   metav1.TypeMeta{APIVersion: dashv0.APIVERSION, Kind: "LibraryPanel"},
		ObjectMeta: in.ObjectMeta,
	}
	if len(in.Status.Warnings) > 0 {
		original.Status = &dashv0.LibraryPanelStatus{Warnings: in.Status.Warnings}
	}
	out, err := spec.ToV0Alpha1(original)
	if err != nil {
		return nil, err
	}
	if len(out.Status.Missing.Object) > 0 {
		out.Spec.AdditionalProperties = out.Status.Missing.DeepCopy()
	}
	return out, nil
}
