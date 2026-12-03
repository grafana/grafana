package kindstore

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana-app-sdk/app"
	pluginv3 "github.com/grafana/grafana-app-sdk/plugin/genproto/grafana/plugin/v3"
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

// The app-sdk declares fields with a leading dot; either form selects them,
// and the field is passed on without it.
func TestAddFieldLabelConversionsWithALeadingDot(t *testing.T) {
	gvk := schema.GroupVersionKind{Group: "example-app", Version: "v1", Kind: "Thing"}
	scheme := runtime.NewScheme()
	require.NoError(t, AddFieldLabelConversions(scheme, gvk, app.ManifestVersionKind{
		Kind: "Thing", SelectableFields: []string{".spec.foo"},
	}))
	for _, label := range []string{"spec.foo", ".spec.foo"} {
		got, _, err := scheme.ConvertFieldLabel(gvk, label, "v")
		require.NoError(t, err, label)
		require.Equal(t, "spec.foo", got, label)
	}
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
	t.Run("a dotted declaration selects by the undotted field", func(t *testing.T) {
		gvk := schema.GroupVersionKind{Group: "example-app", Version: "v1alpha1", Kind: "TestKind"}
		opts, _ := newStoreOpts(t, gvk)
		s, err := New(gvk, app.ManifestVersionKind{
			Kind: "TestKind", Plural: "TestKinds", Resource: "testkinds", Scope: "Namespaced",
			SelectableFields: []string{".spec.foo"},
		}, nil, nil, opts, nil)
		require.NoError(t, err)
		obj := &unstructured.Unstructured{Object: map[string]any{
			"metadata": map[string]any{"name": "a"}, "spec": map[string]any{"foo": "bar"},
		}}
		predicate := s.PredicateFunc(labels.Everything(), fields.OneTermEqualSelector("spec.foo", "bar"))
		matched, err := predicate.Matches(obj)
		require.NoError(t, err)
		require.True(t, matched)
	})

	t.Run("a converted kind's fields are matched only once decoded", func(t *testing.T) {
		gvk := schema.GroupVersionKind{Group: "example-app", Version: "v1alpha1", Kind: "TestKind"}
		convert := conversionClientFunc(func(context.Context, *pluginv3.ConvertObjectsRequest) (*pluginv3.ConvertObjectsResponse, error) {
			return nil, nil
		})
		for name, tc := range map[string]struct {
			kind app.ManifestVersionKind
			want bool
		}{
			"conversion and selectable fields": {app.ManifestVersionKind{Conversion: true, SelectableFields: []string{"spec.foo"}}, true},
			"conversion only":                  {app.ManifestVersionKind{Conversion: true}, false},
			"selectable fields only":           {app.ManifestVersionKind{SelectableFields: []string{"spec.foo"}}, false},
		} {
			opts, scoped := newStoreOpts(t, gvk)
			kind := tc.kind
			kind.Kind, kind.Plural, kind.Resource, kind.Scope = "TestKind", "TestKinds", "testkinds", "Namespaced"
			_, err := New(gvk, kind, nil, convert, opts, nil)
			require.NoError(t, err, name)
			require.Equal(t, tc.want, scoped.FieldSelectorsAfterDecode, name)
		}
	})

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
