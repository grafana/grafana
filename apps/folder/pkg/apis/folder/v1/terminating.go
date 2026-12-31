package v1

import (
	"context"
	"errors"
	"fmt"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

// Copies of utils.LabelKeyFolderTerminating and utils.LabelValueFolderTerminating: this module pins an
// apimachinery release that predates them. A test keeps them equal.
const (
	terminatingLabelKey   = "grafana.app/folder-terminating"
	terminatingLabelValue = "true"
)

// IsTerminating reports whether a folder is being cascade-deleted: the synchronous cascade stamps the
// terminating label, the asynchronous one sets a deletion timestamp while the cascade finalizer holds.
func IsTerminating(obj utils.GrafanaMetaAccessor) bool {
	if obj.GetLabels()[terminatingLabelKey] == terminatingLabelValue {
		return true
	}
	return obj.GetDeletionTimestamp() != nil && slices.Contains(obj.GetFinalizers(), CascadeDeleteFinalizer)
}

// FolderReader reads one folder by name.
type FolderReader func(ctx context.Context, name string) (utils.GrafanaMetaAccessor, error)

// FindTerminating returns the first terminating folder among start and its ancestors, or "" when there
// is none. Descendants are not marked when a cascade starts, so only the ancestors show whether a folder
// is being deleted.
//
// A non-nil error means the walk stopped early, on a failed read or a cycle, without finding one;
// ClassifyTerminatingWalkError says what that means for the write.
func FindTerminating(ctx context.Context, start utils.GrafanaMetaAccessor, read FolderReader) (string, error) {
	seen := map[string]bool{}
	current := start
	for {
		seen[current.GetName()] = true
		if IsTerminating(current) {
			return current.GetName(), nil
		}
		parent := current.GetFolder()
		if isRootFolder(parent) {
			return "", nil
		}
		if seen[parent] {
			return "", fmt.Errorf("%w at %q", errCyclicFolderReference, parent)
		}
		next, err := read(ctx, parent)
		if err != nil {
			return "", fmt.Errorf("reading folder %q: %w", parent, err)
		}
		current = next
	}
}

// FindTerminatingFrom is FindTerminating starting from the folder called name, which it reads first.
func FindTerminatingFrom(ctx context.Context, name string, read FolderReader) (string, error) {
	start, err := read(ctx, name)
	if err != nil {
		return "", fmt.Errorf("reading folder %q: %w", name, err)
	}
	return FindTerminating(ctx, start, read)
}

var errCyclicFolderReference = errors.New("cyclic folder reference")

// terminatingRetryAfterSeconds is the delay a 503 suggests; clients such as client-go only retry one
// that suggests a delay.
const terminatingRetryAfterSeconds = 1

// ClassifyTerminatingWalkError is the outcome of a write whose FindTerminating walk stopped early with
// err. Callers return the request's own cancellation before calling it, so every err here is about the
// read, not the request:
//   - nil, and the write goes ahead, only when the walk shows nothing above is being deleted: a folder
//     that is gone, or a chain that loops;
//   - a 500 for a read the service identity was refused, which a retry would not change;
//   - otherwise a retryable 503, as the tree could not be checked and the write must not race a delete.
//
// Neither error passes the read's error on, which can name folders the caller cannot see.
func ClassifyTerminatingWalkError(err error) error {
	if err == nil || apierrors.IsNotFound(err) || errors.Is(err, errCyclicFolderReference) {
		return nil
	}
	if apierrors.IsUnauthorized(err) || apierrors.IsForbidden(err) {
		return apierrors.NewInternalError(errors.New("could not check whether the folder tree is being deleted"))
	}
	unavailable := apierrors.NewServiceUnavailable("could not check whether the folder tree is being deleted")
	unavailable.ErrStatus.Details = &metav1.StatusDetails{RetryAfterSeconds: terminatingRetryAfterSeconds}
	return unavailable
}

// CauseTypeFolderTerminating marks a write rejected because its folder tree is being deleted, so clients
// can tell it from other conflicts.
const CauseTypeFolderTerminating metav1.CauseType = "FolderTerminating"

// NewTerminatingError is the 409 for creating name in folder, moving it into or out of folder, or
// deleting it from folder, while folder or, if inherited, a folder above it is being deleted. folder is
// named, as its UID is already on the object; a folder above is not, as it is read as the service
// identity and the caller may not be allowed to see it.
func NewTerminatingError(gr schema.GroupResource, name, folder string, inherited bool) error {
	msg := fmt.Sprintf("folder %q is being deleted, so its folder tree cannot change", folder)
	if inherited {
		msg = fmt.Sprintf("folder %q is inside a folder that is being deleted, so its folder tree cannot change", folder)
	}
	err := apierrors.NewConflict(gr, name, errors.New(msg))
	// No field: UIs that list causes prefix the message with it, and a folder delete has none.
	err.ErrStatus.Details.Causes = []metav1.StatusCause{{Type: CauseTypeFolderTerminating, Message: msg}}
	return err
}

// isRootFolder matches the root folder UIDs; this module cannot import the folder service's helper.
func isRootFolder(uid string) bool {
	return uid == "" || uid == "general"
}
