package kindstore

import (
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/storage"

	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

// The fields every kind can be selected by, as the API server's default
// conversion allows.
const (
	fieldName      = "metadata.name"
	fieldNamespace = "metadata.namespace"
)

// AddFieldLabelConversions lets gvk be listed and watched by the selectable
// fields the version of kind that gvk names declares. The API server checks every field selector against the
// scheme before it lists, and without this it accepts only metadata.name and
// metadata.namespace. A field may be selected with or without a leading dot,
// whichever way the kind declares it, and is passed on without one.
func AddFieldLabelConversions(scheme *runtime.Scheme, gvk schema.GroupVersionKind, kind manifest.KindDefinition) error {
	version, ok := kind.Versions[gvk.Version]
	if !ok {
		return fmt.Errorf("kind %s has no version %s", gvk.Kind, gvk.Version)
	}
	if len(version.SelectableFields) == 0 {
		return nil
	}
	selectable := selectableFields(version.SelectableFields)
	return scheme.AddFieldLabelConversionFunc(gvk, func(label, value string) (string, string, error) {
		path := resource.SelectableFieldPath(label)
		if path == fieldName || path == fieldNamespace || slices.Contains(selectable, path) {
			return path, value, nil
		}
		return "", "", fmt.Errorf("field label not supported for %s: %s", gvk, label)
	})
}

// selectableFields are the declared selectable fields, as
// resource.SelectableFieldPath writes them.
func selectableFields(declared []string) []string {
	fields := make([]string, 0, len(declared))
	for _, f := range declared {
		fields = append(fields, resource.SelectableFieldPath(f))
	}
	return fields
}

// selectableAttrs returns the labels and fields a kind's objects are selected
// by: their name, namespace and each selectable field. The values are the ones
// unified storage indexes, so a list answered from the search index and one
// filtered here match the same objects.
func selectableAttrs(selectable []string) func(runtime.Object) (labels.Set, fields.Set, error) {
	return func(obj runtime.Object) (labels.Set, fields.Set, error) {
		accessor, err := meta.Accessor(obj)
		if err != nil {
			return nil, nil, err
		}
		set := fields.Set{fieldName: accessor.GetName(), fieldNamespace: accessor.GetNamespace()}
		if u, ok := obj.(*unstructured.Unstructured); ok {
			for field, value := range resource.SelectableFieldValues(u, selectable) {
				set[field] = value
			}
		}
		return labels.Set(accessor.GetLabels()), set, nil
	}
}

// selectableMatcher selects objects by selectableAttrs.
func selectableMatcher(getAttrs storage.AttrFunc) func(labels.Selector, fields.Selector) storage.SelectionPredicate {
	return func(label labels.Selector, field fields.Selector) storage.SelectionPredicate {
		return storage.SelectionPredicate{Label: label, Field: field, GetAttrs: getAttrs}
	}
}
