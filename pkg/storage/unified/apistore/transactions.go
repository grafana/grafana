package apistore

import (
	"context"
	"fmt"
	"net/http"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/storage"

	"github.com/grafana/grafana/pkg/storage/unified/resourceclient/resourceutil"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// DeleteOnce reuses the normal delete checks, but never retries a stale revision.
// Read through unified storage so cached objects cannot bypass manager checks.
func (s *Storage) DeleteOnce(ctx context.Context, key string, original *storage.ObjState, out runtime.Object) error {
	if original == nil || original.Rev <= 0 {
		return storage.NewInvalidObjError(key, "delete requires an existing object revision")
	}
	return s.delete(ctx, key, out, nil, func(context.Context, runtime.Object) error { return nil }, storage.DeleteOptions{}, &original.Rev)
}

// UpdateOnce keeps preparation, managed-resource routing and secret cleanup on the
// same path as ordinary updates. The revision check and write each run only once.
func (s *Storage) UpdateOnce(ctx context.Context, key string, original *storage.ObjState, obj runtime.Object, ttl uint64, destination runtime.Object, ignoreNotFound bool) (*storage.ObjState, error) {
	if original == nil || original.Rev < 0 {
		return nil, storage.NewInvalidObjError(key, "update requires an object state")
	}
	err := s.guaranteedUpdate(ctx, key, destination, ignoreNotFound, nil,
		func(runtime.Object, storage.ResponseMeta) (runtime.Object, *uint64, error) {
			return obj.DeepCopyObject(), &ttl, nil
		}, nil, original)
	// A conflict must not return the original state: the cache interprets a non-nil
	// state as a freshly read replacement and would retry against that stale revision.
	return nil, err
}

// Older unified-storage servers do not attach the current revision to conflicts.
// Read it using the existing RPC instead of requiring a new server-side contract.
func (s *Storage) singleAttemptError(ctx context.Context, key string, expectedRevision int64, err error) error {
	result := resourceutil.AsErrorResult(err)
	if result.Code != http.StatusConflict && !resourceutil.IsConflict(err) && result.Reason != string(metav1.StatusReasonAlreadyExists) && result.Code != http.StatusNotFound {
		return statusErrorFromStorageError(err)
	}
	resourceKey, keyErr := s.getKey(key)
	if keyErr != nil {
		return keyErr
	}
	current, readErr := s.store.Read(ctx, &resourcepb.ReadRequest{Key: resourceKey})
	var revision int64
	if readErr != nil {
		if resourceutil.AsErrorResult(readErr).Code != http.StatusNotFound {
			return statusErrorFromStorageError(readErr)
		}
	} else {
		if current == nil {
			return fmt.Errorf("missing read response after storage conflict")
		}
		revision = current.ResourceVersion
	}
	// A busy write lease can conflict without changing the revision. Returning a
	// revision conflict then makes Kubernetes' cache reject its unchanged state as
	// an internal error. Surface ordinary contention to the caller instead.
	if revision == expectedRevision {
		return apierrors.NewConflict(s.gr, resourceKey.Name, err)
	}
	return storage.NewResourceVersionConflictsError(key, revision)
}
