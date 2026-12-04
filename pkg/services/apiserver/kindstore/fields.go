package kindstore

import (
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

// The fields every kind can be selected by, as the API server's default
// conversion allows.
const (
	fieldName      = "metadata.name"
	fieldNamespace = "metadata.namespace"
)

// AddFieldLabelConversions lets gvk be listed and watched by the selectable
// fields kind declares. The API server checks every field selector against the
// scheme before it lists, and without this it accepts only metadata.name and
// metadata.namespace. A field may be selected with or without a leading dot,
// whichever way the kind declares it, and is passed on without one.
func AddFieldLabelConversions(scheme *runtime.Scheme, gvk schema.GroupVersionKind, kind app.ManifestVersionKind) error {
	if len(kind.SelectableFields) == 0 {
		return nil
	}
	selectable := selectableFields(kind)
	return scheme.AddFieldLabelConversionFunc(gvk, func(label, value string) (string, string, error) {
		path := resource.SelectableFieldPath(label)
		if path == fieldName || path == fieldNamespace || slices.Contains(selectable, path) {
			return path, value, nil
		}
		return "", "", fmt.Errorf("field label not supported for %s: %s", gvk, label)
	})
}

// selectableFields are the fields kind declares, as resource.SelectableFieldPath
// writes them.
func selectableFields(kind app.ManifestVersionKind) []string {
	fields := make([]string, 0, len(kind.SelectableFields))
	for _, f := range kind.SelectableFields {
		fields = append(fields, resource.SelectableFieldPath(f))
	}
	return fields
}
