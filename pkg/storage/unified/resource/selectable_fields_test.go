package resource

import (
	"testing"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestSelectableFieldsForManifests(t *testing.T) {
	// No selectable fields
	m1 := &app.ManifestData{
		Group: "test1.grafana.app",
		Versions: []app.ManifestVersion{
			{
				Name: "v1",
				Kinds: []app.ManifestVersionKind{
					{
						Kind:   "TestKind",
						Plural: "TestKinds", Resource: "testkinds",
					},
				},
			},
		},
	}

	// One version with selectable fields.
	m2 := &app.ManifestData{
		Group: "test2.grafana.app",
		Versions: []app.ManifestVersion{
			{
				Name: "v1",
				Kinds: []app.ManifestVersionKind{
					{
						Kind:   "TestKind",
						Plural: "TestKinds", Resource: "testkinds",
						SelectableFields: []string{
							"spec.field1",
							"spec.field2",
						},
					},
				},
			},
		},
	}

	// Multiple versions with repeated and new fields.
	m3 := &app.ManifestData{
		Group: "test3.grafana.app",
		Versions: []app.ManifestVersion{
			{
				Name: "v1alpha0",
				Kinds: []app.ManifestVersionKind{
					{
						Kind:   "TestKind",
						Plural: "TestKinds", Resource: "testkinds",
					},
				},
			},
			{
				Name: "v1alpha1",
				Kinds: []app.ManifestVersionKind{
					{
						Kind:   "TestKind",
						Plural: "TestKinds", Resource: "testkinds",
						SelectableFields: []string{
							"spec.field1",
							"spec.field2",
						},
					},
				},
			},
			{
				Name: "v1beta1",
				Kinds: []app.ManifestVersionKind{
					{
						Kind:   "TestKind",
						Plural: "TestKinds", Resource: "testkinds",
						SelectableFields: []string{
							"spec.field2", // duplicate
							"spec.field3", // new field
						},
					},
				},
			},
			{
				Name: "v1",
				Kinds: []app.ManifestVersionKind{
					{
						Kind:   "TestKind",
						Plural: "TestKinds", Resource: "testkinds",
						SelectableFields: []string{
							"spec.field3", // duplicate
							"spec.field4", // new
						},
					},
				},
			},
		},
	}

	// Multiple kinds in the same manifest.
	m4 := &app.ManifestData{
		Group: "test4.grafana.app",
		Versions: []app.ManifestVersion{
			{
				Name: "v1",
				Kinds: []app.ManifestVersionKind{
					{
						Kind:   "KindA",
						Plural: "KindAs", Resource: "kindas",
						SelectableFields: []string{
							"spec.fieldA",
						},
					},
					{
						Kind:   "KindB",
						Plural: "KindBs", Resource: "kindbs",
						SelectableFields: []string{
							"spec.fieldB",
						},
					},
				},
			},
		},
	}

	fields := SelectableFieldsForManifests(m1, m2, m3, m4)
	expected := map[LowerGroupResource][]string{
		// Nothing for test1.grafana.app, as there were no selectable fields.
		NewLowerGroupResource("test2.grafana.app", "testkind"):  {"spec.field1", "spec.field2"},
		NewLowerGroupResource("test2.grafana.app", "testkinds"): {"spec.field1", "spec.field2"},
		NewLowerGroupResource("test3.grafana.app", "testkind"):  {"spec.field1", "spec.field2", "spec.field3", "spec.field4"},
		NewLowerGroupResource("test3.grafana.app", "testkinds"): {"spec.field1", "spec.field2", "spec.field3", "spec.field4"},
		NewLowerGroupResource("test4.grafana.app", "kinda"):     {"spec.fieldA"},
		NewLowerGroupResource("test4.grafana.app", "kindas"):    {"spec.fieldA"},
		NewLowerGroupResource("test4.grafana.app", "kindb"):     {"spec.fieldB"},
		NewLowerGroupResource("test4.grafana.app", "kindbs"):    {"spec.fieldB"},
	}
	require.Equal(t, expected, fields)
}

func TestSelectableFields(t *testing.T) {
	// Ensures SelectableFields works with actual manifests
	result := SelectableFields()

	// We know IAM manifest should have TeamBinding with selectable fields
	assert.Contains(t, result, NewLowerGroupResource("iam.grafana.app", "teambinding"))
	assert.Contains(t, result[NewLowerGroupResource("iam.grafana.app", "teambinding")], "spec.subject.name")
	assert.Contains(t, result[NewLowerGroupResource("iam.grafana.app", "teambinding")], "spec.teamRef.name")

	// Check the plural version too.
	assert.Contains(t, result, NewLowerGroupResource("iam.grafana.app", "teambindings"))
	assert.Contains(t, result[NewLowerGroupResource("iam.grafana.app", "teambindings")], "spec.subject.name")
	assert.Contains(t, result[NewLowerGroupResource("iam.grafana.app", "teambindings")], "spec.teamRef.name")
}

// The app-sdk writes declarations with a leading dot. The field is registered,
// indexed and read without it, as field selectors name it.
func TestSelectableFieldsWithALeadingDot(t *testing.T) {
	m := &app.ManifestData{
		Group: "dotted.grafana.app",
		Versions: []app.ManifestVersion{{
			Name: "v1",
			Kinds: []app.ManifestVersionKind{{
				Kind: "Thing", Plural: "Things", Resource: "things",
				SelectableFields: []string{".spec.title", "spec.count"},
			}},
		}},
	}
	fields := SelectableFieldsForManifests(m)
	require.Equal(t, []string{"spec.count", "spec.title"}, fields[NewLowerGroupResource("dotted.grafana.app", "things")])

	obj := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"title": "a", "count": int64(2)}}}
	require.Equal(t, map[string]string{"spec.title": "a", "spec.count": "2"},
		SelectableFieldValues(obj, []string{".spec.title", "spec.count"}))
	require.Equal(t, "spec.title", SelectableFieldPath(".spec.title"))
	require.Equal(t, "spec.title", SelectableFieldPath("spec.title"))
}
