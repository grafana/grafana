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
// is none, along with how many folders it inspected (start included). Descendants are not marked when a
// cascade starts, so only the ancestors show whether a folder is being deleted.
//
// A non-nil error means the walk stopped early, on a failed read or a cycle, without finding one.
func FindTerminating(ctx context.Context, start utils.GrafanaMetaAccessor, read FolderReader) (string, int, error) {
	seen := map[string]bool{}
	current := start
	inspected := 0
	for {
		inspected++
		seen[current.GetName()] = true
		if IsTerminating(current) {
			return current.GetName(), inspected, nil
		}
		parent := current.GetFolder()
		if isRootFolder(parent) {
			return "", inspected, nil
		}
		if seen[parent] {
			return "", inspected, fmt.Errorf("%w at %q", ErrCyclicFolderReference, parent)
		}
		next, err := read(ctx, parent)
		if err != nil {
			return "", inspected, fmt.Errorf("reading folder %q: %w", parent, err)
		}
		current = next
	}
}

// ErrCyclicFolderReference is returned by FindTerminating for a folder chain that loops.
var ErrCyclicFolderReference = errors.New("cyclic folder reference")

// TerminatingCheckError is the outcome of a write whose FindTerminating walk stopped early with err. A
// folder that is gone or a chain that loops cannot hold a delete in progress above it, so the write is
// allowed (nil). Any other failure means the tree could not be checked, which returns a retryable
// error rather than letting the write race a delete.
func TerminatingCheckError(err error) error {
	if err == nil || apierrors.IsNotFound(err) || errors.Is(err, ErrCyclicFolderReference) {
		return nil
	}
	return apierrors.NewServiceUnavailable("could not check whether the folder tree is being deleted")
}

// CauseTypeFolderTerminating marks a write rejected because its folder tree is being deleted, so clients
// can tell it from other conflicts.
const CauseTypeFolderTerminating metav1.CauseType = "FolderTerminating"

// NewTerminatingError is the error for writing name into, or out of, folder while it is being deleted.
// inherited means a folder above folder is the one being deleted. That folder is not named: it is read
// as the service identity, and the caller may not be allowed to see it.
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
