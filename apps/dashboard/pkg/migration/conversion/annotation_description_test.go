package conversion

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	dashv2 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2"
	dashv2alpha1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2alpha1"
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
	})

	require.Len(t, annotations, 2)
	assert.Equal(t, "legacy description", annotations[0]["description"])
	assert.Equal(t, "typed description", annotations[1]["description"])
}
