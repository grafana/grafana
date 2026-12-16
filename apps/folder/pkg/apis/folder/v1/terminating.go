package v1

import (
	"context"
	"errors"
	"fmt"
	"net/http"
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

// retryableStatusCode reports a status a later read may not repeat: a server error, a rate limit, a
// timeout, or a read the storage canceled (gRPC Canceled becomes 499) while the request is still on.
func retryableStatusCode(code int32) bool {
	return code >= http.StatusInternalServerError || code == http.StatusTooManyRequests ||
		code == http.StatusRequestTimeout || code == statusClientClosedRequest
}

// statusClientClosedRequest is the non-standard 499 that a canceled gRPC call maps to.
const statusClientClosedRequest = 499

// ClassifyTerminatingWalkError is the outcome of a write whose FindTerminating walk stopped early with
// err:
//   - nil when nothing above can hold a delete in progress: a folder that is gone, a chain that loops,
//     or a read rejected as invalid (a 4xx other than an auth refusal or those retryableStatusCode
//     lists);
//   - the request's own cancellation or deadline, unchanged;
//   - a 500 for a read the service identity was refused, as the tree could not be checked;
//   - otherwise a retryable 503, as the tree could not be checked and the write must not race a delete.
func ClassifyTerminatingWalkError(err error) error {
	if err == nil || apierrors.IsNotFound(err) || errors.Is(err, errCyclicFolderReference) {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if apierrors.IsUnauthorized(err) || apierrors.IsForbidden(err) {
		// A refused read says nothing about whether the folder is being deleted, and a retry would not
		// change it. The refusal itself is not passed on.
		return apierrors.NewInternalError(errors.New("could not check whether the folder tree is being deleted"))
	}
	var status apierrors.APIStatus
	if errors.As(err, &status) && !retryableStatusCode(status.Status().Code) {
		return nil
	}
	unavailable := apierrors.NewServiceUnavailable("could not check whether the folder tree is being deleted")
	unavailable.ErrStatus.Details = &metav1.StatusDetails{RetryAfterSeconds: terminatingRetryAfterSeconds}
	return unavailable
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
