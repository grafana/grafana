package libraryelements

import (
	"encoding/json"
	"maps"
	"slices"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kjson "k8s.io/apimachinery/pkg/util/json"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv1beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1beta1"
	"github.com/grafana/grafana/apps/dashboard/pkg/migration/conversion"
	"github.com/grafana/grafana/pkg/kinds/dashboard"
)

// CanonicalLibraryPanelSpec is the proposed nested API shape. Keep panel data
// unstructured during conversion so we can detect schema mismatches without
// silently dropping existing settings.
type CanonicalLibraryPanelSpec struct {
	Title string         `json:"title"`
	Panel map[string]any `json:"panel"`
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
	// Legacy panels can encode cleared query and time overrides as null.
	// Leave plugin data alone; a null there may have meaning.
	for _, key := range []string{"timeFrom", "timeShift", "maxDataPoints", "interval", "cacheTimeout", "queryCachingTTL"} {
		if spec.Panel[key] == nil {
			delete(spec.Panel, key)
		}
	}
	conversion.NormalizeLibraryPanelDatasources(spec.Panel)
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
		Spec:       dashv1beta1.LibraryPanelSpec{Title: spec.Title, Panel: spec.Panel},
	}
	if in.Status != nil && len(in.Status.Warnings) > 0 {
		out.Status.Warnings = slices.Clone(in.Status.Warnings)
	}
	return out, nil
}

func LibraryPanelToV0Alpha1(in *dashv1beta1.LibraryPanel) (*dashv0.LibraryPanel, error) {
	spec := CanonicalLibraryPanelSpec{Title: in.Spec.Title, Panel: in.Spec.Panel}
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
