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
	count int
}

func (e *InvalidAnnotationsError) Error() string {
	if e.count == 1 {
		return "Git Sync ignores 1 annotation whose value is not a string. Quote its value in the file to keep it."
	}
	return fmt.Sprintf("Git Sync ignores %d annotations whose values are not strings. Quote their values in the file to keep them.", e.count)
}

func (e *InvalidAnnotationsError) Unwrap() error {
	return ErrInvalidAnnotations
}

// InvalidAnnotationsWarning returns the warning for the annotations Parse dropped, if any.
func (f *ParsedResource) InvalidAnnotationsWarning() error {
	if f.invalidAnnotations == 0 {
		return nil
	}
	return &InvalidAnnotationsError{count: f.invalidAnnotations}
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
	// Asks for the default permissions when the dashboard is created at the root. Kept in files
	// so the request stays explicit in the repository and applies wherever the file is synced.
	utils.AnnoKeyGrantPermissions: {},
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

// HasRemovedAnnotations reports whether parsed lost an annotation of original
// that Git Sync does not keep in the file. Other user annotations can be deleted
// intentionally, except in folder manifests, which Git Sync writes without any.
func HasRemovedAnnotations(path string, original, parsed *unstructured.Unstructured) bool {
	originalKeys, parsedKeys := rawAnnotations(original.Object), rawAnnotations(parsed.Object)
	folderManifest := IsFolderMetadataFile(path)
	for k := range originalKeys {
		if _, exists := parsedKeys[k]; !exists && (folderManifest || omitAnnotationFromFile(k)) {
			return true
		}
	}
	return false
}

// annotationsForGrafana returns the annotations of the file at path, or of a request body for it,
// to keep for the Grafana write (Git to storage), and how many it dropped for non-string values.
// Nulls are kept as empty strings.
func annotationsForGrafana(path string, obj map[string]any) (map[string]string, int) {
	// Folder manifests hold no annotations: Git Sync builds the folder from a _folder.json's name
	// and title only, so none of its annotations is applied to Grafana, nor reported.
	if IsFolderMetadataFile(path) {
		return nil, 0
	}
	annotations := map[string]string{}
	dropped := 0
	for key, v := range rawAnnotations(obj) {
		value, isString := v.(string)
		switch {
		case isString && key == utils.AnnoKeyMessage:
			// Input for this write, kept as before Git Sync filtered annotations;
			// annotationsForFile leaves it out of files.
			annotations[key] = value
		case omitAnnotationFromFile(key):
		case !isString && v != nil:
			dropped++
		default:
			annotations[key] = value
		}
	}
	return annotations, dropped
}

// annotationsForFile returns the user annotations of obj to write to the file at path (storage to
// Git). It leaves out the keys omitAnnotationFromFile ignores, the message included, and the
// values that are not strings. Nulls are written as empty strings.
func annotationsForFile(path string, obj map[string]any) map[string]string {
	// Folder manifests hold no annotations: a _folder.json keeps only the folder's name and title,
	// so none is written to it.
	if IsFolderMetadataFile(path) {
		return nil
	}
	annotations := map[string]string{}
	for key, v := range rawAnnotations(obj) {
		value, isString := v.(string)
		if omitAnnotationFromFile(key) || (!isString && v != nil) {
			continue
		}
		if key == utils.AnnoKeyGrantPermissions && !canRequestPermissions(obj, value) {
			continue
		}
		annotations[key] = value
	}
	return annotations
}

// canRequestPermissions reports whether the file of obj can keep a request for default permissions
// with value. Storage ignores the request on update, so it would accept any other kind or value
// there and leave a file whose next create fails.
func canRequestPermissions(obj map[string]any, value string) bool {
	gk := (&unstructured.Unstructured{Object: obj}).GroupVersionKind().GroupKind()
	return gk == DashboardKind.GroupKind() && value == utils.AnnoGrantPermissionsDefault
}

// keepGrantPermissions copies the committed file's request for default permissions into an update
// of the same resource that leaves it out. Storage never saves the annotation, so a client that
// sends back the stored resource, like the dashboard editor, cannot include it, and the request
// would vanish from Git.
func keepGrantPermissions(committed, updated *unstructured.Unstructured) {
	if !sameResourceIdentity(committed, updated) {
		return
	}
	// Only the value storage accepts: restoring another one would fail the dry run of a create, so
	// the save that drops it from the file could never happen.
	value, ok := rawAnnotations(committed.Object)[utils.AnnoKeyGrantPermissions].(string)
	if !ok || value != utils.AnnoGrantPermissionsDefault {
		return
	}
	annotations := updated.GetAnnotations()
	if _, set := annotations[utils.AnnoKeyGrantPermissions]; set {
		return
	}
	if annotations == nil {
		annotations = map[string]string{}
	}
	annotations[utils.AnnoKeyGrantPermissions] = value
	updated.SetAnnotations(annotations)
}

// rawAnnotations returns the annotations map of obj without converting it, because a non-string
// value makes GetAnnotations lose every key.
func rawAnnotations(obj map[string]any) map[string]any {
	value, _, _ := unstructured.NestedFieldNoCopy(obj, "metadata", "annotations")
	annotations, _ := value.(map[string]any)
	return annotations
}
