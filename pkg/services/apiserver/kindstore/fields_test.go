package kindstore

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana-app-sdk/app"
)

func TestAddFieldLabelConversions(t *testing.T) {
	gvk := schema.GroupVersionKind{Group: "example-app", Version: "v1", Kind: "Thing"}

	t.Run("a kind without selectable fields keeps the default conversion", func(t *testing.T) {
		scheme := runtime.NewScheme()
		require.NoError(t, AddFieldLabelConversions(scheme, gvk, app.ManifestVersionKind{Kind: "Thing"}))
		_, _, err := scheme.ConvertFieldLabel(gvk, "spec.foo", "bar")
		require.Error(t, err)
		_, _, err = scheme.ConvertFieldLabel(gvk, "metadata.name", "a")
		require.NoError(t, err)
	})

	t.Run("declared fields are accepted, and nothing else", func(t *testing.T) {
		scheme := runtime.NewScheme()
		require.NoError(t, AddFieldLabelConversions(scheme, gvk, app.ManifestVersionKind{
			Kind: "Thing", SelectableFields: []string{"spec.foo", "spec.nested.count"},
		}))
		for _, label := range []string{"metadata.name", "metadata.namespace", "spec.foo", "spec.nested.count"} {
			gotLabel, gotValue, err := scheme.ConvertFieldLabel(gvk, label, "v")
			require.NoError(t, err, label)
			require.Equal(t, label, gotLabel)
			require.Equal(t, "v", gotValue)
		}
		_, _, err := scheme.ConvertFieldLabel(gvk, "spec.other", "v")
		require.ErrorContains(t, err, "field label not supported for example-app/v1, Kind=Thing: spec.other")
	})
}

func TestSelectableAttrs(t *testing.T) {
	getAttrs := selectableAttrs([]string{"spec.foo", "spec.count", "spec.enabled", "spec.nested.name", "spec.missing"})
	obj := &unstructured.Unstructured{Object: map[string]any{
		"metadata": map[string]any{"name": "a", "namespace": "default", "labels": map[string]any{"team": "x"}},
		"spec": map[string]any{
			"foo":     "bar",
			"count":   int64(3),
			"enabled": true,
			"nested":  map[string]any{"name": "deep"},
		},
	}}

	lbls, flds, err := getAttrs(obj)
	require.NoError(t, err)
	require.Equal(t, labels.Set{"team": "x"}, lbls)
	require.Equal(t, fields.Set{
		"metadata.name":      "a",
		"metadata.namespace": "default",
		"spec.foo":           "bar",
		"spec.count":         "3",
		"spec.enabled":       "true",
		"spec.nested.name":   "deep",
	}, flds, "values match what unified storage indexes; an unset field is left out")

	match := selectableMatcher(getAttrs)
	for selector, want := range map[string]bool{
		"spec.foo=bar":                   true,
		"spec.foo=baz":                   false,
		"spec.count=3":                   true,
		"spec.foo=bar,spec.enabled=true": true,
		"spec.missing=":                  true,
		"spec.missing!=x":                true,
		"metadata.name=a":                true,
	} {
		sel, err := fields.ParseSelector(selector)
		require.NoError(t, err)
		predicate := match(labels.Everything(), sel)
		got, err := predicate.Matches(obj)
		require.NoError(t, err)
		require.Equal(t, want, got, selector)
	}
}

func TestNewSelectsBySelectableFields(t *testing.T) {
	gvk := schema.GroupVersionKind{Group: "example-app", Version: "v1alpha1", Kind: "TestKind"}
	obj := &unstructured.Unstructured{Object: map[string]any{
		"metadata": map[string]any{"name": "a", "namespace": "default"},
		"spec":     map[string]any{"foo": "bar"},
	}}
	sel := fields.OneTermEqualSelector("spec.foo", "bar")

	opts, _ := newStoreOpts(t, gvk)
	s, err := New(gvk, app.ManifestVersionKind{
		Kind: "TestKind", Plural: "TestKinds", Resource: "testkinds", Scope: "Namespaced",
		SelectableFields: []string{"spec.foo"},
	}, nil, nil, opts, nil)
	require.NoError(t, err)
	predicate := s.PredicateFunc(labels.Everything(), sel)
	matched, err := predicate.Matches(obj)
	require.NoError(t, err)
	require.True(t, matched)

	opts, _ = newStoreOpts(t, gvk)
	plain, err := New(gvk, app.ManifestVersionKind{
		Kind: "TestKind", Plural: "TestKinds", Resource: "testkinds", Scope: "Namespaced",
	}, nil, nil, opts, nil)
	require.NoError(t, err)
	predicate = plain.PredicateFunc(labels.Everything(), sel)
	matched, err = predicate.Matches(obj)
	require.NoError(t, err)
	require.False(t, matched, "a kind without selectable fields exposes no spec fields")
}
