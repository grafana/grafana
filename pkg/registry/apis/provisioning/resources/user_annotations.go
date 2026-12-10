package resources

import (
	"errors"
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

// ErrInvalidAnnotations marks a resource written without the annotations whose
// values are not strings.
var ErrInvalidAnnotations = errors.New("annotations with non-string values")

// InvalidAnnotationsError counts the annotations dropped from a file because their values are
// not strings. The resource itself is still written. It holds no keys: they come from the file,
// and the message is copied into job and repository status.
type InvalidAnnotationsError struct {
	Count int
}

func (e *InvalidAnnotationsError) Error() string {
	if e.Count == 1 {
		return "Git Sync ignores 1 annotation whose value is not a string. Quote its value in the file to keep it."
	}
	return fmt.Sprintf("Git Sync ignores %d annotations whose values are not strings. Quote their values in the file to keep them.", e.Count)
}

func (e *InvalidAnnotationsError) Unwrap() error {
	return ErrInvalidAnnotations
}

// invalidAnnotationsWarning returns the warning for a resource written from parsed, if any.
func invalidAnnotationsWarning(parsed *ParsedResource) error {
	if parsed.InvalidAnnotations == 0 {
		return nil
	}
	return &InvalidAnnotationsError{Count: parsed.InvalidAnnotations}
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
	originalKeys, updatedKeys := rawAnnotations(original.Object), rawAnnotations(updated.Object)
	folderManifest := IsFolderMetadataFile(path)
	for k := range originalKeys {
		if _, exists := updatedKeys[k]; !exists && (folderManifest || omitAnnotationFromFile(k)) {
			return true
		}
	}
	return false
}

// filterAnnotationsForGrafana prepares the annotations of a repository file or request body for
// the Grafana write (Git to storage). It returns how many it dropped for non-string values.
func filterAnnotationsForGrafana(obj map[string]any) int {
	annotations := rawAnnotations(obj)
	dropped := 0
	for key, v := range annotations {
		_, isString := v.(string)
		switch {
		case isString && (key == utils.AnnoKeyMessage || key == utils.AnnoKeyGrantPermissions):
			// Inputs for this write, kept as before Git Sync filtered annotations;
			// annotationsForFile leaves them out of files.
		case omitAnnotationFromFile(key):
			delete(annotations, key)
		case !isString && v != nil: // nulls are read as empty strings
			delete(annotations, key)
			dropped++
		}
	}
	return dropped
}

// annotationsForFile returns the user annotations of obj to write to a repository file (storage
// to Git). It leaves out the keys omitAnnotationFromFile ignores, the message and the permissions
// request included, and the values that are not strings. Nulls are written as empty strings.
func annotationsForFile(obj map[string]any) map[string]string {
	annotations := map[string]string{}
	for key, v := range rawAnnotations(obj) {
		value, isString := v.(string)
		if omitAnnotationFromFile(key) || (!isString && v != nil) {
			continue
		}
		annotations[key] = value
	}
	return annotations
}

// rawAnnotations returns the annotations map of obj without converting it, because a non-string
// value makes GetAnnotations lose every key.
func rawAnnotations(obj map[string]any) map[string]any {
	value, _, _ := unstructured.NestedFieldNoCopy(obj, "metadata", "annotations")
	annotations, _ := value.(map[string]any)
	return annotations
}
