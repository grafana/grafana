package conversion

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	dashv2 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2"
	dashv2alpha1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2alpha1"
	dashv2beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2beta1"
	"github.com/grafana/grafana/apps/dashboard/pkg/migration/schemaversion"
	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
)

func TestAnnotationDescriptionRoundTrip(t *testing.T) {
	scheme := setupTestConversionScheme(t)
	original := &dashv1.Dashboard{
		ObjectMeta: metav1.ObjectMeta{Name: "test-dashboard", Namespace: "default"},
		Spec: common.Unstructured{Object: map[string]interface{}{
			"title":         "annotation description",
			"schemaVersion": schemaversion.LATEST_VERSION,
			"annotations": map[string]interface{}{
				"list": []interface{}{
					map[string]interface{}{
						"name":        "Deploys",
						"description": "Production deploys from the CD pipeline",
						"enable":      true,
						"iconColor":   "red",
						"datasource":  map[string]interface{}{"type": "prometheus", "uid": "ds1"},
					},
					map[string]interface{}{
						"name":       "No description",
						"enable":     true,
						"iconColor":  "blue",
						"datasource": map[string]interface{}{"type": "prometheus", "uid": "ds1"},
					},
				},
			},
		}},
	}

	// v1 -> v2 passes through v2alpha1 and v2beta1, so this covers every hop.
	var v2 dashv2.Dashboard
	require.NoError(t, scheme.Convert(original.DeepCopy(), &v2, nil))
	require.Len(t, v2.Spec.Annotations, 2)
	require.NotNil(t, v2.Spec.Annotations[0].Spec.Description)
	assert.Equal(t, "Production deploys from the CD pipeline", *v2.Spec.Annotations[0].Spec.Description)
	assert.NotContains(t, v2.Spec.Annotations[0].Spec.LegacyOptions, "description")
	assert.Nil(t, v2.Spec.Annotations[1].Spec.Description)

	var v2alpha1 dashv2alpha1.Dashboard
	require.NoError(t, scheme.Convert(v2.DeepCopy(), &v2alpha1, nil))
	assert.Equal(t, v2.Spec.Annotations[0].Spec.Description, v2alpha1.Spec.Annotations[0].Spec.Description)

	var roundTrip dashv1.Dashboard
	require.NoError(t, scheme.Convert(&v2, &roundTrip, nil))
	annotations, ok := roundTrip.Spec.Object["annotations"].(map[string]interface{})
	require.True(t, ok)
	list, ok := annotations["list"].([]map[string]interface{})
	require.True(t, ok)
	require.Len(t, list, 2)
	assert.Equal(t, "Production deploys from the CD pipeline", list[0]["description"])
	assert.NotContains(t, list[1], "description")
}

// Dashboards converted to v2 before the typed field existed carry the description in legacyOptions.
func TestAnnotationDescriptionInLegacyOptionsConvertsToV1(t *testing.T) {
	typed := "typed description"
	empty := ""
	annotations := convertAnnotationsToV1([]dashv2alpha1.DashboardAnnotationQueryKind{
		{Spec: dashv2alpha1.DashboardAnnotationQuerySpec{
			Name:          "legacy only",
			LegacyOptions: map[string]interface{}{"description": "legacy description"},
		}},
		{Spec: dashv2alpha1.DashboardAnnotationQuerySpec{
			Name:          "both",
			Description:   &typed,
			LegacyOptions: map[string]interface{}{"description": "legacy description"},
		}},
		{Spec: dashv2alpha1.DashboardAnnotationQuerySpec{
			Name:        "typed only",
			Description: &typed,
		}},
		{Spec: dashv2alpha1.DashboardAnnotationQuerySpec{
			Name:          "empty typed",
			Description:   &empty,
			LegacyOptions: map[string]interface{}{"description": "legacy description"},
		}},
		{Spec: dashv2alpha1.DashboardAnnotationQuerySpec{
			Name:        "empty typed only",
			Description: &empty,
		}},
	})

	require.Len(t, annotations, 5)
	assert.Equal(t, "legacy description", annotations[0]["description"])
	assert.Equal(t, "typed description", annotations[1]["description"])
	assert.Equal(t, "typed description", annotations[2]["description"])
	// An empty typed field does not hide a legacy description, only a non-empty one replaces it.
	assert.Equal(t, "legacy description", annotations[3]["description"])
	assert.Equal(t, "empty typed only", annotations[4]["name"])
	assert.NotContains(t, annotations[4], "description")
}

// Follows one annotation as its description is added, changed and removed in v1, converting
// to every v2 version and back to v1 after each edit.
func TestAnnotationDescriptionAddChangeRemove(t *testing.T) {
	scheme := setupTestConversionScheme(t)

	steps := []struct {
		name        string
		description interface{} // nil leaves the key out of the v1 annotation
		want        *string
	}{
		{name: "added", description: "First", want: new("First")},
		{name: "changed", description: "Second", want: new("Second")},
		{name: "emptied", description: "", want: nil},
		{name: "removed", description: nil, want: nil},
	}

	for _, step := range steps {
		t.Run(step.name, func(t *testing.T) {
			annotation := map[string]interface{}{
				"name":       "Deploys",
				"enable":     true,
				"iconColor":  "red",
				"datasource": map[string]interface{}{"type": "prometheus", "uid": "ds1"},
			}
			if step.description != nil {
				annotation["description"] = step.description
			}
			v1 := &dashv1.Dashboard{
				ObjectMeta: metav1.ObjectMeta{Name: "test-dashboard", Namespace: "default"},
				Spec: common.Unstructured{Object: map[string]interface{}{
					"title":         "annotation description",
					"schemaVersion": schemaversion.LATEST_VERSION,
					"annotations":   map[string]interface{}{"list": []interface{}{annotation}},
				}},
			}

			var v2alpha1 dashv2alpha1.Dashboard
			require.NoError(t, scheme.Convert(v1.DeepCopy(), &v2alpha1, nil))
			var v2beta1 dashv2beta1.Dashboard
			require.NoError(t, scheme.Convert(v2alpha1.DeepCopy(), &v2beta1, nil))
			var v2 dashv2.Dashboard
			require.NoError(t, scheme.Convert(v2beta1.DeepCopy(), &v2, nil))

			require.Len(t, v2.Spec.Annotations, 1)
			assert.Equal(t, step.want, v2alpha1.Spec.Annotations[0].Spec.Description)
			assert.Equal(t, step.want, v2beta1.Spec.Annotations[0].Spec.Description)
			assert.Equal(t, step.want, v2.Spec.Annotations[0].Spec.Description)
			assert.NotContains(t, v2.Spec.Annotations[0].Spec.LegacyOptions, "description")

			var back dashv1.Dashboard
			require.NoError(t, scheme.Convert(&v2, &back, nil))
			annotations, ok := back.Spec.Object["annotations"].(map[string]interface{})
			require.True(t, ok)
			list, ok := annotations["list"].([]map[string]interface{})
			require.True(t, ok)
			require.Len(t, list, 1)
			assert.Equal(t, "Deploys", list[0]["name"])
			if step.want == nil {
				assert.NotContains(t, list[0], "description")
			} else {
				assert.Equal(t, *step.want, list[0]["description"])
			}
		})
	}
}
