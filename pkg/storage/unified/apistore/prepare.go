package apistore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"
	"uuid"

	authlib "github.com/grafana/authlib/types"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/apiserver/pkg/storage"

	"github.com/grafana/grafana-app-sdk/logging"
	folders "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	secrets "github.com/grafana/grafana/pkg/storage/unified/apistore/securevalue"
	"github.com/grafana/grafana/pkg/storage/unified/resourceclient/resourceutil"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// app-sdk generates date-time fields as time.Time, which Semantic cannot compare:
// it panics on time.Time's unexported fields. Registered on Semantic itself
// because the Kubernetes field manager compares whole objects with a copy of it.
func init() {
	if err := apiequality.Semantic.AddFunc(func(a, b time.Time) bool { return a.Equal(b) }); err != nil {
		panic(err)
	}
}

type objectForStorage struct {
	// The value to save in unistore
	raw json.RawMessage

	// Reference to the owner object
	ref common.ObjectReference

	// apply permissions after create (defined in the resource body)
	grantPermissions string

	// Synchronous AfterCreate permissions -- allows users to become "admin" of the thing they made
	permissionCreator permissionCreatorFunc

	// These secrets where created, should be cleaned up if storage fails
	createdSecureValues []string

	// These should be deleted if storage succeeds
	deleteSecureValues []string

	// We know something changed
	// This will ensure that the generation increments
	hasChanged bool
}

func (v *objectForStorage) finish(ctx context.Context, err error, secrets secrets.InlineSecureValueSupport) error {
	if err != nil {
		// Remove the secure values that were created
		for _, s := range v.createdSecureValues {
			if e := secrets.DeleteWhenOwnedByResource(ctx, v.ref, s); e != nil {
				logging.FromContext(ctx).Warn("unable to clean up new secure value", "name", s, "err", e)
			}
		}
		return err
	}

	// Delete secure values after successfully saving the object
	if len(v.deleteSecureValues) > 0 {
		for _, s := range v.deleteSecureValues {
			if e := secrets.DeleteWhenOwnedByResource(ctx, v.ref, s); e != nil {
				logging.FromContext(ctx).Warn("unable to clean up new secure value", "name", s, "err", e)
			}
		}
	}

	// Create permissions
	if v.permissionCreator != nil {
		return v.permissionCreator(ctx)
	}

	return nil
}

// verifyFolder enforces the folder-annotation contract on write.
//
//   - EnableFolderSupport=false: the resource does not live in the folder tree
//     at all; reject any write that sets the folder annotation.
//   - EnableFolderSupport=true and RequireFolder=false: any folder value is
//     accepted (including empty / root).
//   - EnableFolderSupport=true and RequireFolder=true: the folder annotation
//     must be present and non-root; resources of this kind must live in a real
//     folder.
func (s *Storage) verifyFolder(obj utils.GrafanaMetaAccessor) error {
	folderUID := obj.GetFolder()
	if !s.opts.EnableFolderSupport {
		if folderUID == "" {
			return nil
		}
		return apierrors.NewInvalid(
			obj.GetGroupVersionKind().GroupKind(),
			obj.GetName(),
			field.ErrorList{
				field.Forbidden(
					field.NewPath("metadata", "annotations").Key(utils.AnnoKeyFolder),
					fmt.Sprintf("folders are not supported for %s", s.gr.String()),
				),
			},
		)
	}
	if !s.opts.RequireFolder {
		return nil
	}
	if folderUID == "" {
		return apierrors.NewInvalid(
			obj.GetGroupVersionKind().GroupKind(),
			obj.GetName(),
			field.ErrorList{
				field.Required(
					field.NewPath("metadata", "annotations").Key(utils.AnnoKeyFolder),
					fmt.Sprintf("folder is required for %s", s.gr.String()),
				),
			},
		)
	}
	if isRootFolderUID(folderUID) {
		return apierrors.NewInvalid(
			obj.GetGroupVersionKind().GroupKind(),
			obj.GetName(),
			field.ErrorList{
				field.Forbidden(
					field.NewPath("metadata", "annotations").Key(utils.AnnoKeyFolder),
					fmt.Sprintf("%s cannot be created in the root folder", s.gr.String()),
				),
			},
		)
	}
	return nil
}

// Called on create
func (s *Storage) prepareObjectForStorage(ctx context.Context, newObject runtime.Object) (objectForStorage, error) {
	v := objectForStorage{}
	info, ok := authlib.AuthInfoFrom(ctx)
	if !ok {
		return v, apierrors.NewUnauthorized("prepare missing auth info")
	}
	s.checkGVK(newObject)

	obj, err := utils.MetaAccessor(newObject)
	if err != nil {
		return v, err
	}
	if obj.GetName() == "" {
		return v, storage.NewInvalidObjError("", "missing name")
	}
	if obj.GetResourceVersion() != "" {
		return v, storage.ErrResourceVersionSetOnCreate
	}
	if obj.GetUID() == "" {
		obj.SetUID(types.UID(uuid.NewV4().String()))
	}
	if err = s.verifyFolder(obj); err != nil {
		return v, err
	}
	if s.opts.MaximumNameLength > 0 && len(obj.GetName()) > s.opts.MaximumNameLength {
		return v, apierrors.NewBadRequest(fmt.Sprintf("name exceeds maximum length (%d)", s.opts.MaximumNameLength))
	}

	v.grantPermissions = obj.GetAnnotation(utils.AnnoKeyGrantPermissions)
	if v.grantPermissions != "" {
		obj.SetAnnotation(utils.AnnoKeyGrantPermissions, "") // remove the annotation
	}
	identity.ApplyTakeoverByOnWrite(info, obj, nil)
	if err := identity.CheckManagerOnCreate(info, obj); err != nil {
		// That error sends a repo-managed create to the repository, which would commit the file before a
		// write into a folder being deleted is refused, so the tree is checked first.
		if errors.Is(err, errResourceIsManagedInRepository) {
			if treeErr := s.checkRoutedCreateNotTerminating(ctx, obj); treeErr != nil {
				return v, treeErr
			}
		}
		return v, err
	}
	if err := s.ensureParentFolderWritable(ctx, obj, nil); err != nil {
		return v, err
	}

	// Make sure the deprecated internal ID is valid
	id := obj.GetDeprecatedInternalID() // nolint:staticcheck
	// nolint:staticcheck
	switch {
	case id > 0:
		if s.opts.DeprecatedInternalID == DeprecatedID_None {
			return v, apierrors.NewBadRequest("internal ID is not supported")
		}
		if err := s.ensureSingleDeprecatedInternalID(ctx, id, obj); err != nil {
			return v, err
		}
	case s.opts.DeprecatedInternalID == DeprecatedID_Required:
		// the ID must be smaller than 9007199254740991, otherwise we will lose precision
		// on the frontend, which uses the number type to store ids. The largest safe number in
		// javascript is 9007199254740991, compared to 9223372036854775807 as the max int64
		obj.SetDeprecatedInternalID(s.snowflake.Generate().Int64() & ((1 << 52) - 1))
	case s.opts.DeprecatedInternalID == DeprecatedID_None:
		obj.SetDeprecatedInternalID(0) // remove it
	}

	obj.SetGenerateName("") // Clear the random name field
	obj.SetResourceVersion("")
	obj.SetSelfLink("")

	obj.SetUpdatedTimestamp(nil)
	createdBy := info.GetUID()
	if metaUID, ok := identity.MetadataIdentityUIDFrom(ctx); ok {
		createdBy = metaUID
	}
	obj.SetCreatedBy(createdBy)
	obj.SetUpdatedBy(createdBy)
	obj.SetGeneration(1) // the first time we write

	err = prepareSecureValues(ctx, s.opts.SecureValues, obj, nil, s.ownerReference(obj), &v)
	if err != nil {
		return v, err
	}

	v.raw, err = s.encode(ctx, newObject, true)
	return v, err
}

// ensureSingleDeprecatedInternalID rejects a write when the requested internal
// ID is already in use. This is best effort, not a guarantee: the check queries
// an eventually-consistent search index and is not atomic with the write, so
// concurrent (or rapid sequential, before the index catches up) writes with the
// same ID can both pass. It catches the common accidental-duplicate case, not
// races.
func (s *Storage) ensureSingleDeprecatedInternalID(ctx context.Context, id int64, obj utils.GrafanaMetaAccessor) error {
	if s.opts.Index == nil {
		// The storage was not configured to verify uniqueness
		return nil
	}
	rsp, err := s.opts.Index.Search(ctx, &resourcepb.ResourceSearchRequest{
		Limit: 1, // we only need to know if any match exists
		// An empty projection returns every field; name keeps this key-only.
		Fields:       []string{resourceutil.SEARCH_FIELD_NAME},
		ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		Options: &resourcepb.ListOptions{
			Key: &resourcepb.ResourceKey{
				Group:     s.storageGroup(),
				Resource:  s.gr.Resource,
				Namespace: obj.GetNamespace(),
			},
			Labels: []*resourcepb.Requirement{{
				Key:      utils.LabelKeyDeprecatedInternalID,
				Operator: string(selection.Equals),
				Values:   []string{strconv.FormatInt(id, 10)},
			}},
		},
	})
	// A failed search returns no rows, which would otherwise pass as "the ID is free".
	if err := resourceutil.StatusErrorFromGRPC(err); err != nil {
		return err
	}
	hasResults, err := searchResponseHasRows(rsp)
	if err != nil {
		return err
	}
	if hasResults {
		return apierrors.NewConflict(s.gr, obj.GetName(),
			fmt.Errorf("deprecatedInternalID=%d is already in use", id))
	}
	return nil
}

func searchResponseHasRows(rsp *resourcepb.ResourceSearchResponse) (bool, error) {
	if rsp == nil {
		return false, errors.New("nil search response")
	}
	if rsp.GetResultFormat() != resourcepb.ResourceSearchRequest_FIELD_VALUES {
		return false, fmt.Errorf("unsupported search result format %d", rsp.GetResultFormat())
	}
	return len(rsp.GetRows()) > 0, nil
}

// Called on update
func (s *Storage) prepareObjectForUpdate(ctx context.Context, updateObject runtime.Object, previousObject runtime.Object) (objectForStorage, error) {
	v := objectForStorage{}
	info, ok := authlib.AuthInfoFrom(ctx)
	if !ok {
		return v, errors.New("missing auth info")
	}
	s.checkGVK(updateObject)

	obj, err := utils.MetaAccessor(updateObject)
	if err != nil {
		return v, err
	}
	if obj.GetName() == "" {
		return v, apierrors.NewBadRequest("updated object must have a name")
	}

	previous, err := utils.MetaAccessor(previousObject)
	if err != nil {
		return v, err
	}

	if err := reconcileUpdateIdentity(ctx, obj, previous); err != nil {
		return v, err
	}

	obj.SetCreatedBy(previous.GetCreatedBy())
	obj.SetCreationTimestamp(previous.GetCreationTimestamp())
	obj.SetResourceVersion("")                           // removed from saved JSON because the RV is not yet calculated
	obj.SetAnnotation(utils.AnnoKeyGrantPermissions, "") // Grant is ignored for update requests

	identity.ApplyTakeoverByOnWrite(info, obj, previous)

	// Make sure the deprecated internalID does not change
	obj.SetDeprecatedInternalID(previous.GetDeprecatedInternalID()) // nolint:staticcheck

	err = prepareSecureValues(ctx, s.opts.SecureValues, obj, previous, s.ownerReference(obj), &v)
	if err != nil {
		return v, err
	}

	// Check if we should bump the generation
	if obj.GetFolder() != previous.GetFolder() {
		if err = s.verifyFolder(obj); err != nil {
			return v, err
		}
		if err := s.ensureParentFolderWritable(ctx, obj, previous); err != nil {
			return v, err
		}
		v.hasChanged = true
	} else if obj.GetDeletionTimestamp() != nil && previous.GetDeletionTimestamp() == nil {
		v.hasChanged = true // bump generation when deleted
	} else if !v.hasChanged {
		spec, e1 := obj.GetSpec()
		oldSpec, e2 := previous.GetSpec()
		if e1 == nil && e2 == nil {
			if !apiequality.Semantic.DeepEqual(spec, oldSpec) {
				v.hasChanged = true
			}
		}
	}

	if err := s.checkManagerOnUpdate(ctx, info, obj, previous, updateObject, previousObject); err != nil {
		return v, err
	}

	if !v.hasChanged && s.opts.EnableInlineBlobs {
		v.hasChanged, err = s.blobsChanged(ctx, updateObject, previousObject)
		if err != nil {
			return v, err
		}
	}

	// Mark the resource as changed
	if v.hasChanged {
		obj.SetGeneration(previous.GetGeneration() + 1)
		updatedBy := info.GetUID()
		if metaUID, ok := identity.MetadataIdentityUIDFrom(ctx); ok {
			updatedBy = metaUID
		}
		obj.SetUpdatedBy(updatedBy)
		obj.SetUpdatedTimestampMillis(time.Now().UnixMilli())
	} else {
		obj.SetGeneration(previous.GetGeneration())
		obj.SetAnnotation(utils.AnnoKeyUpdatedBy, previous.GetAnnotation(utils.AnnoKeyUpdatedBy))
		obj.SetAnnotation(utils.AnnoKeyUpdatedTimestamp, previous.GetAnnotation(utils.AnnoKeyUpdatedTimestamp))
	}

	// Enforce the cap on updates too, so an object stored above the cap cannot keep being mutated — except
	// for deletion. A soft delete sets the deletionTimestamp (and finalizer/status writes run while it is
	// set); exempt those so an already-over-cap object stays removable. Net: over-cap objects are drain-only.
	deleting := obj.GetDeletionTimestamp() != nil || previous.GetDeletionTimestamp() != nil
	v.raw, err = s.encode(ctx, updateObject, !deleting)
	return v, err
}

// reconcileUpdateIdentity carries the immutable identity of previous (UID, namespace) onto obj
// and rejects updates that try to change the name or namespace.
func reconcileUpdateIdentity(ctx context.Context, obj, previous utils.GrafanaMetaAccessor) error {
	if previous.GetUID() == "" {
		logging.FromContext(ctx).Error("object is missing UID", "gvk", obj.GetGroupVersionKind().String(), "name", obj.GetName())
	} else if obj.GetUID() != previous.GetUID() {
		// Eventually this should be a real error or logged
		// However the dashboard dual write behavior hits this every time, so we will ignore it
		// if obj.GetUID() != "" {
		// 	logging.FromContext(ctx).Error("object UID mismatch", "gvk", obj.GetGroupVersionKind().String(), "was", previous.GetUID(), "now", obj.GetUID())
		// }
		obj.SetUID(previous.GetUID())
	}

	if obj.GetName() != previous.GetName() {
		return apierrors.NewBadRequest("name mismatch between existing and updated object")
	}
	obj.SetNamespace(previous.GetNamespace())
	return nil
}

// revalidateFolderOnManagerChange re-checks consistency with the parent folder when the object
// stays in the same folder but its manager properties changed.
func (s *Storage) revalidateFolderOnManagerChange(ctx context.Context, obj, previous utils.GrafanaMetaAccessor) error {
	if obj.GetFolder() == "" || obj.GetFolder() != previous.GetFolder() {
		return nil
	}
	newMgr, newOk := obj.GetManagerProperties()
	oldMgr, oldOk := previous.GetManagerProperties()
	if newOk == oldOk && newMgr == oldMgr {
		return nil
	}
	return s.ensureRepoManagedByParentFolder(ctx, obj)
}

func (s *Storage) checkManagerOnUpdate(ctx context.Context, info authlib.AuthInfo, obj, previous utils.GrafanaMetaAccessor, updateObject, previousObject runtime.Object) error {
	if err := identity.CheckManagerOnUpdate(info, obj, previous); err != nil {
		if !s.allowOrphanedUpdateBypass(ctx, obj, previous) {
			return err
		}
		// A manager release may change blobs. A write that only starts the delete may not.
		if !isManagerRelease(obj, previous) {
			changed, blobsErr := s.blobsChanged(ctx, updateObject, previousObject)
			if blobsErr != nil {
				return blobsErr
			}
			if changed {
				return err
			}
		}
	}

	// If staying in the same folder but manager properties changed, re-validate
	// consistency with the parent folder. Without this, removing or changing
	// manager annotations would leave unmanaged resources in a repo-managed folder.
	return s.revalidateFolderOnManagerChange(ctx, obj, previous)
}

// ensureParentFolderWritable checks, on create (previous is nil) and on a move, that obj may be written
// into its folder: the folder's repository manager must match obj's, and neither the tree obj goes into
// nor the one it leaves may have a folder being deleted; a folder being deleted cannot move at all. The
// folder obj goes into is read as the caller.
func (s *Storage) ensureParentFolderWritable(ctx context.Context, obj, previous utils.GrafanaMetaAccessor) error {
	if !s.opts.EnableFolderSupport {
		return nil
	}
	var parent utils.GrafanaMetaAccessor
	if !isRootFolderUID(obj.GetFolder()) {
		var err error
		if parent, err = s.getParentFolder(ctx, obj); err != nil {
			return err
		}
		if err := utils.CheckSameRepoManager(parent, obj); err != nil {
			return err
		}
	}
	return s.checkFolderTreesNotTerminating(ctx, obj, parent, previous)
}

// checkRoutedCreateNotTerminating checks the tree of a repo-managed create before it is sent to the
// repository. The folder is read as the service identity, as the repository write does not depend on
// the caller reading it, and a folder that does not exist yet is fine: the repository creates it. A
// dual-write copy is exempt before the read, as checkFolderTreesNotTerminating would exempt it anyway
// and a failed read must not reject a write legacy storage already accepted.
func (s *Storage) checkRoutedCreateNotTerminating(ctx context.Context, obj utils.GrafanaMetaAccessor) error {
	if !s.opts.EnableFolderSupport || isRootFolderUID(obj.GetFolder()) || isMirroredWrite(ctx) {
		return nil
	}
	parent, err := s.readFolderAsService(ctx, obj.GetNamespace(), obj.GetFolder())
	switch {
	case err == nil:
		return s.checkFolderTreesNotTerminating(ctx, obj, parent, nil)
	case apierrors.IsNotFound(err):
		return nil
	case ctx.Err() != nil:
		return ctx.Err()
	default:
		return folders.ClassifyTerminatingWalkError(err)
	}
}

// checkFolderTreesNotTerminating rejects writing obj into parent's folder tree, or moving it out of
// previous's, while a folder in that tree is being cascade-deleted: the cascade may already have listed
// obj for deletion, or would miss what lands there. A folder being deleted cannot move either.
//
// Folders other than parent are read as the service identity, so folders the caller cannot see still
// count. Once the request's own cancellation is ruled out, folders.ClassifyTerminatingWalkError decides
// how a walk that stops early ends. A dual-write copy of a create or update legacy storage already
// accepted is not checked: legacy is the source of truth then, and rejecting the copy would leave the
// two stores apart.
//
// The check is not atomic with the write: one that passes just before a delete starts still lands, and
// is left behind if it lands after the cascade last lists that folder. The sync walk lists each folder
// once; the async cascade lists from the search index until a pass finds nothing.
func (s *Storage) checkFolderTreesNotTerminating(ctx context.Context, obj, parent, previous utils.GrafanaMetaAccessor) error {
	if isMirroredWrite(ctx) {
		return nil
	}
	moving := previous != nil
	leavesFolder := moving && !isRootFolderUID(previous.GetFolder())
	movesTerminatingFolder := moving && s.gr == folders.FolderResourceInfo.GroupResource() && folders.IsTerminating(previous)
	if parent == nil && !leavesFolder && !movesTerminatingFolder {
		return nil
	}

	operation := "create"
	if moving {
		operation = "move"
	}
	ctx, span := tracer.Start(ctx, "apistore.checkFolderTreesNotTerminating", trace.WithAttributes(
		attribute.String("resource", s.gr.String()),
		attribute.String("operation", operation),
	))
	defer span.End()

	// Both walks of a move share their reads, as the two trees usually meet below the root.
	reads := 0
	known := map[string]utils.GrafanaMetaAccessor{}
	if parent != nil {
		known[parent.GetName()] = parent
	}
	read := func(ctx context.Context, name string) (utils.GrafanaMetaAccessor, error) {
		if f, ok := known[name]; ok {
			return f, nil
		}
		reads++
		f, err := s.readFolderAsService(ctx, obj.GetNamespace(), name)
		if err == nil {
			known[name] = f
		}
		return f, err
	}
	reject := func(folder, terminating string) error {
		span.SetAttributes(attribute.Int("folder_reads", reads), attribute.String("outcome", "rejected"),
			attribute.String("terminating_folder", terminating))
		return folders.NewTerminatingError(s.gr, obj.GetName(), folder, folder != terminating)
	}

	if movesTerminatingFolder {
		return reject(previous.GetName(), previous.GetName())
	}
	// Each side's walk error is judged on its own: a folder missing on one side must not hide a
	// backend failure on the other.
	var walkErrs []error
	if parent != nil {
		terminating, err := folders.FindTerminating(ctx, parent, read)
		if terminating != "" {
			return reject(parent.GetName(), terminating)
		}
		walkErrs = append(walkErrs, err)
	}
	if leavesFolder {
		terminating, err := folders.FindTerminatingFrom(ctx, previous.GetFolder(), read)
		if terminating != "" {
			return reject(previous.GetFolder(), terminating)
		}
		walkErrs = append(walkErrs, err)
	}

	span.SetAttributes(attribute.Int("folder_reads", reads))
	logger := logging.FromContext(ctx).With("resource", s.gr.String(), "name", obj.GetName(), "folder", obj.GetFolder())
	for _, walkErr := range walkErrs {
		if walkErr == nil {
			continue
		}
		if ctx.Err() != nil {
			// The request ended, not the storage, whatever status the read turned that into: no warning
			// for every disconnecting client.
			span.SetAttributes(attribute.String("outcome", "canceled"))
			logger.Debug("Folder tree check ended with the request", "error", walkErr)
			return ctx.Err()
		}
		err := folders.ClassifyTerminatingWalkError(walkErr)
		if err == nil {
			// A folder that is gone is expected, for example when moving out of a deleted folder.
			logger.Debug("Stopped checking the folder tree early", "error", walkErr)
			continue
		}
		span.SetStatus(codes.Error, "could not check the folder tree")
		span.RecordError(walkErr)
		if apierrors.IsUnauthorized(walkErr) || apierrors.IsForbidden(walkErr) {
			// A misconfigured service identity would fail every such write.
			span.SetAttributes(attribute.String("outcome", "denied"))
			logger.Warn("Could not read a folder as the service identity to check the folder tree", "error", walkErr)
		} else {
			span.SetAttributes(attribute.String("outcome", "unavailable"))
			logger.Warn("Could not check whether the folder tree is being deleted", "error", walkErr)
		}
		return err
	}
	span.SetAttributes(attribute.String("outcome", "allowed"))
	return nil
}

func (s *Storage) ensureRepoManagedByParentFolder(ctx context.Context, obj utils.GrafanaMetaAccessor) error {
	if !s.opts.EnableFolderSupport || isRootFolderUID(obj.GetFolder()) {
		return nil
	}
	folder, err := s.getParentFolder(ctx, obj)
	if err != nil {
		return err
	}
	return utils.CheckSameRepoManager(folder, obj)
}

// getParentFolder reads the folder that contains obj from storage as the caller, so the
// consistency check fails when the caller cannot read that folder.
func (s *Storage) getParentFolder(ctx context.Context, obj utils.GrafanaMetaAccessor) (utils.GrafanaMetaAccessor, error) {
	return s.readFolder(ctx, obj.GetNamespace(), obj.GetFolder())
}

// readFolderAsService reads a folder as the service identity of namespace.
func (s *Storage) readFolderAsService(ctx context.Context, namespace, name string) (utils.GrafanaMetaAccessor, error) {
	ns, err := authlib.ParseNamespace(namespace)
	if err != nil {
		return nil, err
	}
	ctx, _ = identity.WithServiceIdentity(ctx, ns.OrgID, func(r *identity.StaticRequester) {
		r.Namespace = ns.Value
	})
	return s.readFolder(ctx, namespace, name)
}

// readFolder reads a folder from storage with the identity in ctx.
func (s *Storage) readFolder(ctx context.Context, namespace, name string) (utils.GrafanaMetaAccessor, error) {
	gr := folders.FolderResourceInfo.GroupResource()
	rsp, err := s.store.Read(ctx, &resourcepb.ReadRequest{
		Key: &resourcepb.ResourceKey{
			Group:     gr.Group,
			Resource:  gr.Resource,
			Namespace: namespace,
			Name:      name,
		},
	})
	if err := resourceutil.StatusErrorFromGRPC(err); err != nil {
		var status *apierrors.StatusError
		if !errors.As(err, &status) {
			return nil, fmt.Errorf("failed to read folder %s: %w", name, err)
		}
		msg := "failed to read folder " + name
		if status.ErrStatus.Message != "" {
			msg += ": " + status.ErrStatus.Message
		}
		status.ErrStatus.Message = msg
		return nil, status
	}

	folder := &unstructured.Unstructured{}
	if err := folder.UnmarshalJSON(rsp.GetValue()); err != nil {
		return nil, fmt.Errorf("failed to decode folder %s: %w", name, err)
	}
	return utils.MetaAccessor(folder)
}

// checkGVK completes obj's group+version+kind from [StorageOptions.GVK] when the
// object does not carry a full one of its own. Serializers that do not infer the
// GVK from a scheme need it populated to persist an apiVersion and kind.
//
// A resource that declares no GVK is left alone here for the serializer.
func (s *Storage) checkGVK(obj runtime.Object) {
	info := obj.GetObjectKind()
	gvk := info.GroupVersionKind()
	if gvk.Group != "" && gvk.Kind != "" && gvk.Version != "" {
		return
	}
	if s.opts.GVK.Empty() {
		return
	}

	gvk.Group = s.opts.GVK.Group
	gvk.Kind = s.opts.GVK.Kind
	if gvk.Version == "" {
		gvk.Version = s.opts.GVK.Version
	}
	info.SetGroupVersionKind(gvk)
}

// encode returns the JSON representation of obj. enforceCap applies the group's maxAllowedVersion ceiling. Callers pass
// true on create and on non-deletion updates; deletion-related updates pass false so an object already
// stored above the cap stays removable (its deletion, finalizer and status writes all go through here).
func (s *Storage) encode(ctx context.Context, obj runtime.Object, enforceCap bool) (json.RawMessage, error) {
	s.checkGVK(obj)

	raw, err := s.serializer.Encode(ctx, obj)
	if err != nil {
		return nil, err
	}

	if !enforceCap || s.opts.VersionPolicy == nil || !s.opts.VersionPolicy.HasMaxAllowed(s.gr.Group) {
		return raw, nil
	}

	gv := persistedVersion(raw, obj)
	// A custom serializer may pick a GVK outside this resource's group. Such a version cannot be ranked
	// against the group's cap (it would look unregistered and slip through), so reject rather than store it.
	if gv.Group != s.storageGroup() {
		return nil, apierrors.NewBadRequest(fmt.Sprintf(
			"%s: encoded apiVersion group %q does not match storage group %q", s.gr.String(), gv.Group, s.storageGroup()))
	}
	if err := s.enforceMaxAllowedVersion(gv.Version); err != nil {
		return nil, err
	}
	return raw, nil
}

// enforceMaxAllowedVersion rejects (never rewrites) a write whose version outranks the group's configured maxAllowedVersion.
// This is a REST-write-path check in apistore.encode: it does not cover writes that bypass apistore (bulk
// import via BulkStore, direct ResourceClient callers, migrations), and under legacy-primary dual-write an
// over-cap write still lands in legacy while only the background unified copy is rejected.
func (s *Storage) enforceMaxAllowedVersion(version string) error {
	if s.opts.VersionPolicy == nil {
		return nil
	}
	allowed, maxAllowed := s.opts.VersionPolicy.IsVersionAllowed(s.gr.Group, version)
	if allowed {
		return nil
	}
	return apierrors.NewBadRequest(fmt.Sprintf(
		"%s: version %q exceeds the configured maximum version %s for group %s",
		s.gr.String(), version, maxAllowed, s.gr.Group))
}

// persistedVersion reads the group/version actually written by the serializer, so the cap is enforced against
// the stored version. It falls back to the object's declared GVK if the encoded form has no parseable
// TypeMeta, so it never silently skips the cap.
func persistedVersion(encoded []byte, obj runtime.Object) schema.GroupVersion {
	var tm metav1.TypeMeta
	if json.Unmarshal(encoded, &tm) == nil && tm.APIVersion != "" {
		if gv, err := schema.ParseGroupVersion(tm.APIVersion); err == nil {
			return gv
		}
	}
	return obj.GetObjectKind().GroupVersionKind().GroupVersion()
}

// isRootFolderUID matches folder.IsRootFolderUID ("" is the legacy root, "general" the canonical
// one). apistore cannot import pkg/services/folder, which is in the core module.
func isRootFolderUID(uid string) bool {
	return uid == "" || uid == "general"
}

// isMirroredWrite reports whether a dual writer is copying a write legacy storage already accepted.
// An update copy can also create the object, when unified storage does not have it yet.
func isMirroredWrite(ctx context.Context) bool {
	return grafanarest.IsMirroredUpdate(ctx) || grafanarest.IsMirroredCreate(ctx)
}
