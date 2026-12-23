package kindstore

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metainternalversion "k8s.io/apimachinery/pkg/apis/meta/internalversion"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	clientv3 "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
)

func TestAddFieldLabelConversions(t *testing.T) {
	gvk := schema.GroupVersionKind{Group: "example-app", Version: "v1", Kind: "Thing"}

	t.Run("a kind without selectable fields keeps the default conversion", func(t *testing.T) {
		scheme := runtime.NewScheme()
		require.NoError(t, AddFieldLabelConversions(scheme, gvk, testKind(gvk, manifest.KindDefinition{}, manifest.VersionedKindDefinition{})))
		_, _, err := scheme.ConvertFieldLabel(gvk, "spec.foo", "bar")
		require.Error(t, err)
		_, _, err = scheme.ConvertFieldLabel(gvk, "metadata.name", "a")
		require.NoError(t, err)
	})

	t.Run("declared fields are accepted, and nothing else", func(t *testing.T) {
		scheme := runtime.NewScheme()
		require.NoError(t, AddFieldLabelConversions(scheme, gvk, testKind(gvk, manifest.KindDefinition{}, manifest.VersionedKindDefinition{
			SelectableFields: []string{"spec.foo", "spec.nested.count"},
		})))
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
	require.NoError(t, AddFieldLabelConversions(scheme, gvk, testKind(gvk, manifest.KindDefinition{}, manifest.VersionedKindDefinition{
		SelectableFields: []string{".spec.foo"},
	})))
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
	gvk := schema.GroupVersionKind{Group: "example-app", Version: "v1alpha1", Kind: "TestKind"}
	kindWith := func(selectable ...string) manifest.KindDefinition {
		return testKind(gvk, manifest.KindDefinition{}, manifest.VersionedKindDefinition{SelectableFields: selectable})
	}
	matches := func(t *testing.T, kind manifest.KindDefinition, selector fields.Selector) bool {
		t.Helper()
		opts, _ := newStoreOpts(t, gvk)
		s, err := New(gvk, kind, nil, nil, opts, nil)
		require.NoError(t, err)
		obj := &unstructured.Unstructured{Object: map[string]any{
			"metadata": map[string]any{"name": "a", "namespace": "default"},
			"spec":     map[string]any{"foo": "bar"},
		}}
		predicate := s.PredicateFunc(labels.Everything(), selector)
		matched, err := predicate.Matches(obj)
		require.NoError(t, err)
		return matched
	}
	sel := fields.OneTermEqualSelector("spec.foo", "bar")

	t.Run("a declared field selects", func(t *testing.T) {
		require.True(t, matches(t, kindWith("spec.foo"), sel))
	})

	t.Run("a dotted declaration selects by the undotted field", func(t *testing.T) {
		require.True(t, matches(t, kindWith(".spec.foo"), sel))
	})

	t.Run("a kind without selectable fields exposes no spec fields", func(t *testing.T) {
		require.False(t, matches(t, kindWith(), sel))
	})

	t.Run("a kind without selectable fields still selects by namespace", func(t *testing.T) {
		require.True(t, matches(t, kindWith(), fields.OneTermEqualSelector("metadata.namespace", "default")))
		require.False(t, matches(t, kindWith(), fields.OneTermNotEqualSelector("metadata.namespace", "default")))
	})

	t.Run("a converted kind's fields are matched only once decoded", func(t *testing.T) {
		convert := conversionClientFunc(func(context.Context, *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error) {
			return nil, nil
		})
		for name, tc := range map[string]struct {
			kind    manifest.KindDefinition
			convert clientv3.ConversionClient
			want    bool
		}{
			"conversion and selectable fields": {kindWith("spec.foo"), convert, true},
			"conversion only":                  {kindWith(), convert, false},
			"selectable fields only":           {kindWith("spec.foo"), nil, false},
		} {
			opts, scoped := newStoreOpts(t, gvk)
			if tc.convert != nil {
				tc.kind.Hooks = pluginConversion
			}
			_, err := New(gvk, tc.kind, nil, tc.convert, opts, nil)
			require.NoError(t, err, name)
			require.Equal(t, tc.want, scoped.FieldSelectorsAfterDecode, name)
		}
	})
}

func TestDeleteCollectionRefusesSelectableFields(t *testing.T) {
	gvk := schema.GroupVersionKind{Group: "example-app", Version: "v1alpha1", Kind: "TestKind"}
	kind := testKind(gvk, manifest.KindDefinition{}, manifest.VersionedKindDefinition{SelectableFields: []string{"spec.foo"}})
	opts, _ := newStoreOpts(t, gvk)
	s, err := New(gvk, kind, nil, nil, opts, nil)
	require.NoError(t, err)

	_, err = s.DeleteCollection(t.Context(), nil, nil, &metainternalversion.ListOptions{
		FieldSelector: fields.OneTermEqualSelector("spec.foo", "bar"),
	})
	require.True(t, apierrors.IsBadRequest(err), "got %v", err)
}

func TestSelectableAttrsTreatsNullAsUnset(t *testing.T) {
	obj := &unstructured.Unstructured{Object: map[string]any{
		"metadata": map[string]any{"name": "a", "namespace": "default"},
		"spec":     map[string]any{"foo": nil},
	}}
	_, flds, err := selectableAttrs([]string{"spec.foo"})(obj)
	require.NoError(t, err)
	require.NotContains(t, flds, "spec.foo")
}
