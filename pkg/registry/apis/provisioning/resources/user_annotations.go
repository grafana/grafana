package resources

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

// ErrInvalidAnnotations marks a resource written without the annotations whose
// values are not strings.
var ErrInvalidAnnotations = errors.New("annotations with non-string values")

// InvalidAnnotationsError lists the annotations dropped from a file because
// their values are not strings. The resource itself is still written.
type InvalidAnnotationsError struct {
	Keys []string
}

// Error reports only how many annotations were dropped: the keys come from the
// file, and the message is copied into job and repository status.
func (e *InvalidAnnotationsError) Error() string {
	if len(e.Keys) == 1 {
		return "Git Sync ignores 1 annotation whose value is not a string. Quote its value in the file to keep it."
	}
	return fmt.Sprintf("Git Sync ignores %d annotations whose values are not strings. Quote their values in the file to keep them.", len(e.Keys))
}

func (e *InvalidAnnotationsError) Unwrap() error {
	return ErrInvalidAnnotations
}

// invalidAnnotationsWarning returns the warning for a resource written from parsed, if any.
func invalidAnnotationsWarning(parsed *ParsedResource) error {
	if len(parsed.InvalidAnnotations) == 0 {
		return nil
	}
	return &InvalidAnnotationsError{Keys: parsed.InvalidAnnotations}
}

// AnnoKeyUseCrossDashboardVariables holds the dashboard's selection of global and folder variables.
const AnnoKeyUseCrossDashboardVariables = "grafana.app/useCrossDashboardVariables"

// userAnnotationsUnderGrafanaDomain lists the grafana.app annotations that are
// user content rather than Grafana metadata. Users set them from the UI as part
// of the resource, so they are written to and read from repository files like
// any other user annotation.
var userAnnotationsUnderGrafanaDomain = map[string]struct{}{
	// Chosen in the dashboard settings. Leaving it out of files makes saving a
	// new selection fail with "nothing to commit", and the next sync drops it.
	AnnoKeyUseCrossDashboardVariables: {},
}

// omitAnnotationFromFile reports whether Git Sync ignores the annotation in
// repository files, both when reading and when writing them.
func omitAnnotationFromFile(key string) bool {
	// The previous manifest can contain plaintext values that storage has since redacted.
	if key == utils.AnnoKeyKubectlLastAppliedConfig {
		return true
	}
	if _, ok := userAnnotationsUnderGrafanaDomain[key]; ok {
		return false
	}
	if strings.Contains(strings.ToLower(key), "grafana.app") {
		return true
	}
	domain, _, ok := strings.Cut(strings.ToLower(key), "/")
	return ok && (domain == "grafana.com" || strings.HasSuffix(domain, ".grafana.com"))
}

// HasRemovedAnnotations reports whether updated lost an annotation of original
// that Git Sync does not keep in the file. Other user annotations can be deleted
// intentionally, except in folder manifests, which Git Sync writes without any.
func HasRemovedAnnotations(path string, original, updated *unstructured.Unstructured) bool {
	// Raw maps, because a non-string value makes GetAnnotations lose every key.
	originalKeys, _, _ := unstructured.NestedMap(original.Object, "metadata", "annotations")
	updatedKeys, _, _ := unstructured.NestedMap(updated.Object, "metadata", "annotations")
	folderManifest := IsFolderMetadataFile(path)
	for k := range originalKeys {
		if _, exists := updatedKeys[k]; !exists && (folderManifest || omitAnnotationFromFile(k)) {
			return true
		}
	}
	return false
}

// filterAnnotationsForGrafana prepares the annotations of a repository file or request body for
// the Grafana write (Git to storage). It removes the keys omitAnnotationFromFile ignores, except
// the version-history message and the request for default permissions, and the values that are
// not strings. It returns the keys dropped for their values, which are reported.
func filterAnnotationsForGrafana(obj map[string]any) []string {
	annotations := rawAnnotations(obj)
	var dropped []string
	for key, v := range annotations {
		_, isString := v.(string)
		if omitAnnotationFromFile(key) {
			// The message and the permissions request are inputs for this write, kept as before
			// Git Sync filtered annotations. filterAnnotationsForFile still leaves them out of files.
			if !isString || (key != utils.AnnoKeyMessage && key != utils.AnnoKeyGrantPermissions) {
				delete(annotations, key)
			}
			continue
		}
		if isString || v == nil { // nulls are read as empty strings
			continue
		}
		delete(annotations, key)
		dropped = append(dropped, key)
	}
	slices.Sort(dropped)
	return dropped
}

// filterAnnotationsForFile leaves only user annotations in an object written to a repository
// file (storage to Git): it removes the keys omitAnnotationFromFile ignores, the message and the
// permissions request included, and the values that are not strings.
func filterAnnotationsForFile(obj map[string]any) {
	maps.DeleteFunc(rawAnnotations(obj), func(key string, v any) bool {
		_, isString := v.(string)
		return omitAnnotationFromFile(key) || (!isString && v != nil)
	})
}

// rawAnnotations returns the annotations map of obj without converting it, because a non-string
// value makes GetAnnotations lose every key.
func rawAnnotations(obj map[string]any) map[string]any {
	value, _, _ := unstructured.NestedFieldNoCopy(obj, "metadata", "annotations")
	annotations, _ := value.(map[string]any)
	return annotations
}
