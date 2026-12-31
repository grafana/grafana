package folders

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metainternalversion "k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/apiserver/pkg/registry/rest"
	"k8s.io/apiserver/pkg/util/dryrun"
	"k8s.io/client-go/dynamic"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/logging"
	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	dashboardV2beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2beta1"
	foldersv1 "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/dashboards/dashboardpreferences"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// childFolderPageSize bounds each search page when enumerating child folders or dashboards.
var childFolderPageSize int64 = 1000

var _ grafanarest.Storage = (*cascadeDeleteStorage)(nil)

// FolderContentsDeleter deletes the non-dashboard resources in a folder (alert rules, library
// elements) during cascade delete. Satisfied by *cleaner.ContentsCleaner; kept as an interface here
// so the cascade can be faked in tests and the cleaner package need not import the apiserver.
type FolderContentsDeleter interface {
	DeleteInFolder(ctx context.Context, namespace, folderUID string, user identity.Requester) error
}

// cascadeDeleteStorage wraps the folder storage and overrides Delete to recursively remove a
// folder's subtree; all other REST methods are promoted from the embedded storage.
type cascadeDeleteStorage struct {
	grafanarest.Storage
	searcher resourcepb.ResourceIndexClient
	// dashboardClient resolves the dashboard apiserver client; nil when none is configured, in which
	// case dashboard cleanup is skipped.
	dashboardClient func(ctx context.Context) (*dynamic.NamespaceableResourceInterface, error)
	// variableClient resolves the variable apiserver client; nil when none is configured, in which
	// case variable cleanup is skipped.
	variableClient func(ctx context.Context) (*dynamic.NamespaceableResourceInterface, error)
	// notebookClient resolves the notebook apiserver client; nil when none is configured, in which
	// case notebook cleanup is skipped.
	notebookClient func(ctx context.Context) (*dynamic.NamespaceableResourceInterface, error)
	// dashboardPreferencesClient resolves the dashboard preferences apiserver client; nil when none is
	// configured, in which case dashboard preferences cleanup is skipped.
	dashboardPreferencesClient func(ctx context.Context) (*dynamic.NamespaceableResourceInterface, error)
	// contentsDeleter removes alert rules and library elements in each folder; nil when not wired
	// (e.g. MT), in which case that cleanup is skipped.
	contentsDeleter FolderContentsDeleter
	// accessClient authorizes the requester against contained resources before the cascade; nil skips
	// the pre-flight (e.g. tests).
	accessClient authlib.AccessClient
	// waker tells an in-process cascade controller about a folder handed to it; nil wakes nothing.
	waker *CascadeWaker
}

// newCascadeDeleteStorage wraps store, re-exposing the watch/deletecollection interfaces the wrapper
// would otherwise hide. The wrapped store implements both (MT generic store) or neither
// (folderStorage), so one check keeps the advertised verbs unchanged.
func newCascadeDeleteStorage(store grafanarest.Storage, searcher resourcepb.ResourceIndexClient, dashboardClient func(ctx context.Context) (*dynamic.NamespaceableResourceInterface, error), variableClient func(ctx context.Context) (*dynamic.NamespaceableResourceInterface, error), notebookClient func(ctx context.Context) (*dynamic.NamespaceableResourceInterface, error), dashboardPreferencesClient func(ctx context.Context) (*dynamic.NamespaceableResourceInterface, error), contentsDeleter FolderContentsDeleter, accessClient authlib.AccessClient, waker *CascadeWaker) grafanarest.Storage {
	base := &cascadeDeleteStorage{Storage: store, searcher: searcher, dashboardClient: dashboardClient, variableClient: variableClient, notebookClient: notebookClient, dashboardPreferencesClient: dashboardPreferencesClient, contentsDeleter: contentsDeleter, accessClient: accessClient, waker: waker}
	watcher, hasWatch := store.(rest.Watcher)
	collectionDeleter, hasCollectionDelete := store.(rest.CollectionDeleter)
	if hasWatch && hasCollectionDelete {
		return &struct {
			*cascadeDeleteStorage
			rest.Watcher
			rest.CollectionDeleter
		}{base, watcher, cascadeCollectionDeleter{lister: store, inner: collectionDeleter, newAncestorCheck: base.newCollectionAncestorCheck}}
	}
	return base
}

// cascadeCollectionDeleter rejects collection deletes, which the registry runs item by item without
// cascadeDeleteStorage.Delete: all of them while async cascade delete is on, otherwise forced ones, and
// any selecting a folder the cascade controller finishes, a folder a sync walk holds, a folder under one
// being deleted, or a folder whose folders above cannot be checked.
type cascadeCollectionDeleter struct {
	lister rest.Lister
	inner  rest.CollectionDeleter
	// newAncestorCheck returns a check that rejects deleting a folder under one being deleted, for the
	// folders of one request. With rememberAllowed, an answer that allows the delete is
	// reused for siblings too, not only one that rejects it.
	newAncestorCheck func(rememberAllowed bool) func(ctx context.Context, f *foldersv1.Folder) error
}

func (c cascadeCollectionDeleter) DeleteCollection(ctx context.Context, deleteValidation rest.ValidateObjectFunc, options *metav1.DeleteOptions, listOptions *metainternalversion.ListOptions) (runtime.Object, error) {
	// With async cascade delete on, every folder delete must go through Delete to reach the controller.
	if folderAsyncCascadeDeleteEnabled(ctx) {
		return nil, apierrors.NewMethodNotSupported(foldersv1.FolderResourceInfo.GroupResource(), "deletecollection")
	}
	if forceDeleteFromDeleteOptions(options) {
		return nil, apierrors.NewBadRequest("forced collection delete is not supported for folders; delete folders individually")
	}
	// The registry drops these after the first page, so a multi-page selection can't be reproduced
	// here. Only a positive limit makes it stop after the first page and keep them.
	if listOptions != nil && listOptions.Limit <= 0 && (listOptions.ResourceVersion != "" || listOptions.ResourceVersionMatch != "") {
		return nil, apierrors.NewBadRequest("resourceVersion and resourceVersionMatch are only supported for folder collection deletes with a positive limit")
	}
	// A selection's folders often share parents, so the preflight reuses each parent's answer. The
	// backstop below reuses only rejections, so a delete that starts after the preflight is still seen.
	preflightAncestors, checkAncestors := c.newAncestorCheck(true), c.newAncestorCheck(false)
	// Reject up front so a refused request deletes nothing.
	if name, err := c.preflightCollectionDelete(ctx, listOptions, preflightAncestors); err != nil {
		return nil, err
	} else if name != "" {
		return nil, errCollectionDeleteFinalizerFolder(name)
	}
	// Best-effort backstop for a folder created, or a delete started, after the preflight; folders already
	// deleted stay deleted.
	return c.inner.DeleteCollection(ctx, func(ctx context.Context, obj runtime.Object) error {
		if f, ok := obj.(*foldersv1.Folder); ok {
			if hasCascadeDeleteFinalizer(f) {
				return errCollectionDeleteFinalizerFolder(f.Name)
			}
			if hasTerminatingLabel(f) {
				return errFolderAlreadyTerminating(f.Name)
			}
			if err := checkAncestors(ctx, f); err != nil {
				return err
			}
		}
		if deleteValidation != nil {
			return deleteValidation(ctx, obj)
		}
		return nil
	}, options, listOptions)
}

func errCollectionDeleteFinalizerFolder(name string) error {
	return apierrors.NewBadRequest(fmt.Sprintf("folder %q has the cascade-delete finalizer; delete it individually, not as part of a collection", name))
}

// deleteCollectionPageSize is the generic registry's internal page size for collection deletes. The
// preflight uses it too, so a selection the registry lists in one page isn't split into more
// (costlier) pages here.
const deleteCollectionPageSize = 10000

// preflightCollectionDelete returns the first selected folder with the cascade finalizer, paging like
// the registry (one page when the caller sets a limit). It stops at the first selected folder a sync walk
// holds, or that fails checkAncestors, with that error.
func (c cascadeCollectionDeleter) preflightCollectionDelete(ctx context.Context, listOptions *metainternalversion.ListOptions, checkAncestors func(context.Context, *foldersv1.Folder) error) (string, error) {
	listOpts := &metainternalversion.ListOptions{}
	if listOptions != nil {
		listOpts = listOptions.DeepCopy()
	}
	singlePage := listOpts.Limit > 0
	if !singlePage {
		listOpts.Limit = deleteCollectionPageSize
	}
	for {
		list, err := c.lister.List(ctx, listOpts)
		if err != nil {
			return "", err
		}
		items, err := meta.ExtractList(list)
		if err != nil {
			return "", err
		}
		for _, item := range items {
			f, ok := item.(*foldersv1.Folder)
			if !ok {
				continue
			}
			if hasCascadeDeleteFinalizer(f) {
				return f.Name, nil
			}
			if hasTerminatingLabel(f) {
				return "", errFolderAlreadyTerminating(f.Name)
			}
			if err := checkAncestors(ctx, f); err != nil {
				return "", err
			}
		}
		accessor, err := meta.ListAccessor(list)
		if err != nil {
			return "", err
		}
		next := accessor.GetContinue()
		if singlePage || next == "" {
			return "", nil
		}
		listOpts.Continue = next
	}
}

// Delete removes a folder and, when cascade delete is enabled, its entire subtree. With the async flag
// on, the delete is handed to the cascade controller through the finalizer. Otherwise the subtree is
// walked depth-first: each folder is stamped with a terminating label on the way down, and folders are
// deleted on the way back up once they have no remaining child folders (i.e. leaves first).
func (s *cascadeDeleteStorage) Delete(ctx context.Context, name string, deleteValidation rest.ValidateObjectFunc, options *metav1.DeleteOptions) (runtime.Object, bool, error) {
	ns, err := request.NamespaceInfoFrom(ctx, true)
	if err != nil {
		return nil, false, err
	}

	// Validate and check preconditions up-front, as the requesting user, before any destructive
	// cascade.
	obj, err := s.Get(ctx, name, &metav1.GetOptions{})
	if err != nil {
		return nil, false, err
	}
	f, ok := obj.(*foldersv1.Folder)
	if !ok {
		return nil, false, fmt.Errorf("obj is not folders.Folder")
	}
	// Capture the requester before switching to the service identity, so the access checks run as the
	// user rather than the service.
	user, err := identity.GetRequester(ctx)
	if err != nil {
		return nil, false, err
	}
	// Provisioning removes a folder's contents before the folder and retries a folder that is not
	// empty yet, so its deletes need no cascade. The controller would also fail on them: while the
	// repository exists, the store routes the controller's writes to a managed folder to the
	// repository, which cannot act for it. validateOnDelete keeps a forced delete from leaving the
	// contents behind. The decision was made on this version, so a folder released or replaced since
	// must fail the delete.
	if deletedByItsRepository(user, f) {
		return s.deleteForRepository(ctx, f, deleteValidation, options)
	}
	parentUID := f.GetAnnotations()[utils.AnnoKeyFolder]
	isCascadeSubfolder, err := s.isCascadeSubfolderDelete(ctx, user, parentUID)
	if err != nil {
		return nil, false, err
	}
	// A folder the async cascade already holds only gets marked again, which changes nothing in the tree.
	if !isCascadeSubfolder && !isTerminatingWithFinalizer(f) {
		if err := s.checkNoTerminatingAncestor(ctx, ns, name, parentUID); err != nil {
			return nil, false, err
		}
	}
	// The controller's subfolder deletes stay async whatever the flag says, so a cascade already handed
	// over still finishes after the flag is turned off.
	if folderAsyncCascadeDeleteEnabled(ctx) || isCascadeSubfolder {
		obj, deleted, err := s.deleteAsync(ctx, ns, f, user, isCascadeSubfolder, deleteValidation, options)
		if err == nil && !deleted && (options == nil || !dryrun.IsDryRun(options.DryRun)) {
			s.waker.Wake(ns.Value, name)
		}
		return acceptedIfPending(options, obj, deleted, err)
	}
	// Whether this delete walks the subtree itself; otherwise only the folder is deleted.
	walksSubtree := kubernetesFolderCascadeDeleteEnabled(ctx) && forceDeleteFromDeleteOptions(options)
	// A leftover finalizer is removed so the delete runs synchronously.
	if hasCascadeDeleteFinalizer(f) {
		if f.DeletionTimestamp != nil {
			// Already in the controller's hands: the delete only (re)marks the folder terminating.
			obj, deleted, err := s.Storage.Delete(ctx, name, deleteValidation, options)
			return acceptedIfPending(options, obj, deleted, err)
		}
		// The requester is authorized up front, as the walk deletes the contents as the service identity.
		check := s.checkFolderDeleteAccess
		if walksSubtree {
			// A delete that walks the subtree needs access to check the contents, not just the folder itself.
			check = s.checkFolderContentsAccess
		}
		if err := check(ctx, user, ns.Value, f.Name, parentUID); err != nil {
			return nil, false, err
		}
		if !walksSubtree {
			// The check used this version's parent, so a concurrent move must fail the delete.
			if options, err = pinToCheckedVersion(options, f); err != nil {
				return nil, false, err
			}
		}
	}

	// Delegate when the synchronous cascade flag is disabled or the user is not forcing the deletion.
	if !walksSubtree {
		// A folder a sync walk holds would be deleted under the walk once the walk empties it.
		if hasTerminatingLabel(f) {
			return nil, false, errFolderAlreadyTerminating(f.Name)
		}
		return s.Storage.Delete(withCascadeFinalizerOnDelete(ctx, false), name, deleteValidation, options)
	}
	if deleteValidation != nil {
		if err := deleteValidation(ctx, obj); err != nil {
			return nil, false, err
		}
	}
	if err := checkDeletePreconditions(obj, options); err != nil {
		return nil, false, err
	}

	rootParent := ""
	if meta, mErr := utils.MetaAccessor(obj); mErr == nil {
		rootParent = meta.GetFolder()
	}

	// Run the cascade under a service identity: searcher.Search is GET-scoped to the requester, so a
	// user authorized to force-delete the folder but not to see every contained resource would
	// otherwise enumerate (and thus delete) only the visible subset, orphaning the rest.
	cascadeCtx := identity.WithServiceIdentityContext(ctx, ns.OrgID)
	return s.cascadeDelete(cascadeCtx, user, ns.OrgID, ns.Value, rootParent, name, options, true)
}

// deleteForRepository deletes a folder its own repository removes, without the cascade.
func (s *cascadeDeleteStorage) deleteForRepository(ctx context.Context, f *foldersv1.Folder, deleteValidation rest.ValidateObjectFunc, options *metav1.DeleteOptions) (runtime.Object, bool, error) {
	pinned, err := pinToCheckedVersion(options, f)
	if err != nil {
		return nil, false, err
	}
	obj, deleted, err := s.Storage.Delete(withCascadeFinalizerOnDelete(ctx, false), f.Name, deleteValidation, pinned)
	// Answer 202 for a folder still held by a finalizer wherever the cascade paths in Delete would.
	if folderAsyncCascadeDeleteEnabled(ctx) || (f.DeletionTimestamp != nil && hasCascadeDeleteFinalizer(f)) {
		return acceptedIfPending(options, obj, deleted, err)
	}
	return obj, deleted, err
}

// cascadeDeleteOptions returns the options reused for descendant deletes, carrying only the
// cascade-relevant fields (dry-run and grace period). Folder-specific fields like preconditions are
// dropped so they aren't applied to children, whose uid/resourceVersion differ from the root.
func cascadeDeleteOptions(options *metav1.DeleteOptions) *metav1.DeleteOptions {
	out := &metav1.DeleteOptions{}
	if options != nil {
		out.DryRun = options.DryRun
		out.GracePeriodSeconds = options.GracePeriodSeconds
	}
	return out
}

// checkDeletePreconditions enforces DeleteOptions.Preconditions (uid/resourceVersion) against obj.
func checkDeletePreconditions(obj runtime.Object, options *metav1.DeleteOptions) error {
	if options == nil || options.Preconditions == nil {
		return nil
	}
	meta, err := utils.MetaAccessor(obj)
	if err != nil {
		return err
	}
	gr := foldersv1.FolderResourceInfo.GroupResource()
	pre := options.Preconditions
	if pre.UID != nil && *pre.UID != meta.GetUID() {
		return apierrors.NewConflict(gr, meta.GetName(), fmt.Errorf("precondition uid %q does not match %q", *pre.UID, meta.GetUID()))
	}
	if pre.ResourceVersion != nil && *pre.ResourceVersion != meta.GetResourceVersion() {
		return apierrors.NewConflict(gr, meta.GetName(), fmt.Errorf("precondition resourceVersion %q does not match %q", *pre.ResourceVersion, meta.GetResourceVersion()))
	}
	return nil
}

// cascadeDelete deletes the folder and its descendants depth-first (validation already ran in
// Delete).
//
// requested param marks whether we are deleting the requested folder or not. We suppress
// NotFound errors for children, since they might be already deleted or a stale search-index entry,
// but we keep the error for the user-requested folder.
func (s *cascadeDeleteStorage) cascadeDelete(ctx context.Context, user identity.Requester, orgID int64, namespace, parentUID, name string, options *metav1.DeleteOptions, requested bool) (_ runtime.Object, _ bool, err error) {
	// user must not be ctx's wildcard-permissioned enumeration identity; checked before markTerminating so a rejection doesn't stamp the folder as mid-deletion.
	enumUser, err := identity.GetRequester(ctx)
	if err != nil {
		return nil, false, err
	}
	if user.GetUID() == enumUser.GetUID() {
		return nil, false, apierrors.NewForbidden(foldersv1.FolderResourceInfo.GroupResource(), name,
			fmt.Errorf("cascade delete requester must not be the ctx enumeration identity: %w", folder.ErrAccessDenied))
	}

	// Check existence before authorization so stale search hits remain idempotent,
	// but authorize all contained resources before recording or stamping this folder.
	walked, err := s.folderToWalk(ctx, parentUID, name, requested)
	if err != nil || walked == nil {
		return nil, false, err
	}
	if err := s.checkFolderContentsAccess(ctx, user, namespace, name, parentUID); err != nil {
		return nil, false, err
	}
	// Every write below must reach the folder that was authorized, not one recreated under its name.
	if options, err = pinUID(options, walked); err != nil {
		return nil, false, err
	}

	deleteOptions := options
	if writer, ok := s.Storage.(interface {
		preparePendingDelete(context.Context, string, rest.ValidateObjectFunc, *metav1.DeleteOptions) (*metav1.DeleteOptions, error)
	}); ok {
		// Establish intent as the original caller before any cascade mutation, not
		// just before the final folder delete. Keep the captured UID pinned below.
		deleteOptions, err = writer.preparePendingDelete(identity.WithRequester(ctx, user), name, nil, options)
		if err != nil {
			if s.walkedGone(ctx, walked, err, requested) {
				return nil, false, nil
			}
			return nil, false, err
		}
	}

	token, markErr := s.markTerminating(ctx, walked, !requested, parentUID, deleteOptions)
	if markErr != nil {
		if errors.Is(markErr, errFolderMovedOut) || s.walkedGone(ctx, walked, markErr, requested) {
			return nil, false, nil
		}
		return nil, false, markErr
	}
	// The stamp now blocks every change to the folder's tree, so a walk that fails must not leave it
	// behind.
	defer s.unmarkTerminatingOnFailure(ctx, walked, token, deleteOptions, &err)

	// The stamp changes resourceVersion itself; retain the UID pin, but do not
	// apply the caller's pre-stamp version to the final delete.
	deleteOptions = deleteOptions.DeepCopy()
	if deleteOptions.Preconditions != nil {
		deleteOptions.Preconditions.ResourceVersion = nil
	}

	// Mark ctx authorized for an Unchecked contents delete, but only when accessClient is wired --
	// checkFolderContentsAccess is a no-op without one, so nothing was actually verified above.
	if s.accessClient != nil {
		ctx = folder.WithUncheckedDeleteAuthorized(ctx, orgID, user, []string{name}, true)
	}

	children, err := s.childFolders(ctx, namespace, name)
	if err != nil {
		return nil, false, err
	}

	for _, child := range children {
		if _, _, err := s.cascadeDelete(ctx, user, orgID, namespace, name, child, cascadeDeleteOptions(options), false); err != nil {
			return nil, false, err
		}
	}

	// Remove the dashboards contained directly in this folder before deleting the folder itself.
	if err := s.deleteDashboardsInFolder(ctx, namespace, name, options); err != nil {
		return nil, false, err
	}

	// Remove the variables contained directly in this folder before deleting the folder itself.
	if err := s.deleteVariablesInFolder(ctx, namespace, name, options); err != nil {
		return nil, false, err
	}

	// Remove the notebooks contained directly in this folder.
	if err := s.deleteNotebooksInFolder(ctx, namespace, name, options); err != nil {
		return nil, false, err
	}

	// Then the alert rules and library elements in this folder. Runs in the request path so a
	// failure aborts the cascade, same as the dashboard sweep above. Skipped on dry-run: the
	// RegistryService cleanups mutate the DB directly and have no dry-run mode.
	if s.contentsDeleter != nil && len(options.DryRun) == 0 {
		if err := s.contentsDeleter.DeleteInFolder(ctx, namespace, name, user); err != nil {
			// Surface a permission failure as 403 rather than a generic 500, so the client sees why.
			if errors.Is(err, folder.ErrAccessDenied) {
				return nil, false, apierrors.NewForbidden(foldersv1.FolderResourceInfo.GroupResource(), name, err)
			}
			return nil, false, err
		}
	} else {
		logging.FromContext(ctx).Debug("Skipping in-process alert rule and library element cleanup",
			"folder", name, "has_contents_deleter", s.contentsDeleter != nil, "dry_run", len(options.DryRun) > 0)
	}

	// Remove this folder's dashboard preferences right before the folder itself, so a failed contents
	// cleanup above keeps them along with the folder.
	if err := s.deleteDashboardPreferencesOfFolder(ctx, namespace, name, options); err != nil {
		return nil, false, err
	}

	// A terminating folder kept its finalizer through the walk, as the store deletes it once the last
	// one goes, which would be before its contents were removed. They are gone now, so release it. The
	// release deletes it, so a delete by name afterwards could only reach a folder created in between.
	if released, err := s.releaseTerminating(ctx, walked, options); err != nil || released != nil {
		return released, false, err
	}

	// Delete this folder last. NotFound is success for children (idempotent), but the requested
	// folder keeps its missing-resource error. The finalizer goes with the delete itself, not the
	// label update, which managed folders restrict.
	// TODO: Defer caller-identity execution to a follow-up; retain system execution for
	// compatibility after the original caller's preflight authorization above.
	obj, async, err := s.Storage.Delete(withCascadeFinalizerOnDelete(ctx, false), name, rest.ValidateAllObjectFunc, deleteOptions)
	if s.walkedGone(ctx, walked, err, requested) {
		return obj, async, nil
	}
	return obj, async, err
}

// folderToWalk reads the folder a cascade walk is about to delete. For a subfolder (not requested) it
// returns nil, and no error, when the folder is gone or is no longer in parentUID: search can still list
// a subfolder under the folder it moved out of, and it is no longer in this tree.
func (s *cascadeDeleteStorage) folderToWalk(ctx context.Context, parentUID, name string, requested bool) (*foldersv1.Folder, error) {
	obj, err := s.Get(ctx, name, &metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) && !requested {
			return nil, nil
		}
		return nil, err
	}
	walked, ok := obj.(*foldersv1.Folder)
	if !ok {
		return nil, fmt.Errorf("obj is not folders.Folder")
	}
	if !requested && walked.GetAnnotations()[utils.AnnoKeyFolder] != parentUID {
		return nil, nil
	}
	return walked, nil
}

// releaseTerminating removes the cascade finalizer from the terminating folder the walk started with,
// which the store then deletes, and returns the deleted folder. It returns nil for a folder that is
// gone, not terminating or without the finalizer, which are left as they are. A folder with another UID
// replaced the one that was walked, which is already gone, so it is left alone and walked is returned.
// A dry run releases nothing.
func (s *cascadeDeleteStorage) releaseTerminating(ctx context.Context, walked *foldersv1.Folder, options *metav1.DeleteOptions) (runtime.Object, error) {
	if len(options.DryRun) > 0 {
		return nil, nil
	}
	obj, err := s.Get(ctx, walked.Name, &metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	cur, ok := obj.(*foldersv1.Folder)
	if !ok {
		return nil, nil
	}
	if cur.UID != walked.UID {
		return walked, nil
	}
	if cur.DeletionTimestamp == nil || !hasCascadeDeleteFinalizer(cur) {
		return nil, nil
	}
	objInfo := rest.DefaultUpdatedObjectInfo(nil, func(_ context.Context, _, oldObj runtime.Object) (runtime.Object, error) {
		f, ok := oldObj.(*foldersv1.Folder)
		if !ok {
			return nil, fmt.Errorf("obj is not folders.Folder")
		}
		// Recreated since the read above: the walked folder is gone, and this one is not ours to release.
		if f.UID != walked.UID {
			return nil, apierrors.NewNotFound(foldersv1.FolderResourceInfo.GroupResource(), f.Name)
		}
		f = f.DeepCopy()
		setCascadeDeleteFinalizer(f, false)
		return f, nil
	})
	released, _, err := s.Update(ctx, walked.Name, objInfo, nil, nil, false, &metav1.UpdateOptions{})
	// Released by the controller meanwhile, or replaced, counts as released.
	if apierrors.IsNotFound(err) {
		return walked, nil
	}
	if err != nil {
		return nil, err
	}
	if released == nil {
		return cur, nil
	}
	return released, nil
}

// deleteDashboardsInFolder deletes every dashboard in folderUID via the dashboard apiserver (so its
// hooks run). A NotFound is treated as already-done, keeping the sweep idempotent and resumable.
func (s *cascadeDeleteStorage) deleteDashboardsInFolder(ctx context.Context, namespace, folderUID string, options *metav1.DeleteOptions) error {
	svc, err := s.dashboardClient(ctx)
	if err != nil {
		return fmt.Errorf("get dashboard client: %w", err)
	}
	if svc == nil {
		// No dashboard apiserver client configured (e.g. legacy mode); nothing to clean up here.
		return nil
	}
	client := (*svc).Namespace(namespace)

	// options are already the sanitized cascade options (dry-run + grace period only).
	dashOpts := cascadeDeleteOptions(options)

	// Enumerate fully before deleting: offset paging is only valid against a stable collection, and
	// deleting mid-pagination would shift later pages and skip dashboards.
	names, err := s.dashboardsInFolder(ctx, namespace, folderUID)
	if err != nil {
		return err
	}

	for _, name := range names {
		if err := client.Delete(ctx, name, *dashOpts); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("delete dashboard %q: %w", name, err)
		}
	}
	return nil
}

// dashboardsInFolder lists the names of all dashboards whose grafana.app/folder annotation points at
// folderUID, paging through the search results.
func (s *cascadeDeleteStorage) dashboardsInFolder(ctx context.Context, namespace, folderUID string) ([]string, error) {
	gvr := dashv1.DashboardResourceInfo.GroupVersionResource()

	var (
		names  []string
		offset int64
	)
	for {
		resp, err := s.searcher.Search(ctx, &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{
				Key: &resourcepb.ResourceKey{
					Namespace: namespace,
					Group:     gvr.Group,
					Resource:  gvr.Resource,
				},
				Fields: []*resourcepb.Requirement{{
					Key:      resource.SEARCH_FIELD_FOLDER,
					Operator: string(selection.Equals),
					Values:   []string{folderUID},
				}},
			},
			Fields:       []string{resource.SEARCH_FIELD_NAME},
			Limit:        childFolderPageSize,
			Offset:       offset,
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		})
		if err := resource.StatusErrorFromGRPC(err); err != nil {
			logging.FromContext(ctx).Error("Failed to search dashboards in folder", "namespace", namespace, "folder", folderUID, "error", err)
			return nil, err
		}
		rows, err := decodeSearchRows(resp)
		if err != nil {
			return nil, fmt.Errorf("decode dashboards in folder %q: %w", folderUID, err)
		}
		if len(rows) == 0 {
			return names, nil
		}

		for _, row := range rows {
			names = append(names, row.key.Name)
		}

		// The bleve Search path drives pagination off TotalHits + offset rather than a page token.
		// Advance by the rows actually returned so a short page doesn't skip the remainder.
		offset += int64(len(rows))
		if offset >= resp.TotalHits {
			return names, nil
		}
	}
}

func (s *cascadeDeleteStorage) deleteVariablesInFolder(ctx context.Context, namespace, folderUID string, options *metav1.DeleteOptions) error {
	svc, err := s.variableClient(ctx)
	if err != nil {
		return fmt.Errorf("get variable client: %w", err)
	}
	if svc == nil {
		// No variable apiserver client configured (e.g. legacy mode); nothing to clean up here.
		return nil
	}
	client := (*svc).Namespace(namespace)

	// options are already the sanitized cascade options (dry-run + grace period only).
	varOpts := cascadeDeleteOptions(options)

	// Enumerate fully before deleting: offset paging is only valid against a stable collection, and
	// deleting mid-pagination would shift later pages and skip variables.
	names, err := s.variablesInFolder(ctx, namespace, folderUID)
	if err != nil {
		return err
	}

	for _, name := range names {
		if err := client.Delete(ctx, name, *varOpts); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("delete variable %q: %w", name, err)
		}
	}
	return nil
}

func (s *cascadeDeleteStorage) deleteNotebooksInFolder(ctx context.Context, namespace, folderUID string, options *metav1.DeleteOptions) error {
	// Skipped while notebooks are off: their apiserver rejects every delete, which would leave the
	// cascade half done.
	if s.notebookClient == nil || !dashboardNotebooksEnabled(ctx) {
		return nil
	}
	svc, err := s.notebookClient(ctx)
	if err != nil {
		return fmt.Errorf("get notebook client: %w", err)
	}
	if svc == nil {
		// No notebook apiserver client configured (e.g. legacy mode); nothing to clean up here.
		return nil
	}
	client := (*svc).Namespace(namespace)

	// options are already the sanitized cascade options (dry-run + grace period only).
	nbOpts := cascadeDeleteOptions(options)

	// Enumerate fully before deleting: offset paging is only valid against a stable collection, and
	// deleting mid-pagination would shift later pages and skip notebooks.
	names, err := s.notebooksInFolder(ctx, namespace, folderUID)
	if err != nil {
		return err
	}

	for _, name := range names {
		// The index can lag a move, so confirm the notebook still sits in this folder and pin the
		// delete to the version just read.
		nb, err := client.Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("get notebook %q: %w", name, err)
		}
		if nb.GetAnnotations()[utils.AnnoKeyFolder] != folderUID {
			continue
		}
		delOpts := *nbOpts
		uid, rv := nb.GetUID(), nb.GetResourceVersion()
		delOpts.Preconditions = &metav1.Preconditions{UID: &uid, ResourceVersion: &rv}
		if err := client.Delete(ctx, name, delOpts); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("delete notebook %q: %w", name, err)
		}
	}
	return nil
}

func (s *cascadeDeleteStorage) deleteDashboardPreferencesOfFolder(ctx context.Context, namespace, folderUID string, options *metav1.DeleteOptions) error {
	if s.dashboardPreferencesClient == nil {
		return nil
	}
	svc, err := s.dashboardPreferencesClient(ctx)
	if err != nil {
		return fmt.Errorf("get dashboard preferences client: %w", err)
	}
	if svc == nil {
		// No dashboard preferences apiserver client configured; nothing to clean up here.
		return nil
	}
	err = dashboardpreferences.DeleteFolderPreferences(ctx, *svc, namespace, folderUID, *cascadeDeleteOptions(options))
	if errors.Is(err, dashboardpreferences.ErrNotServed) {
		// Failing the cascade wouldn't help: a dashboard API that doesn't serve dashboard preferences
		// can't delete them on a retry either.
		logging.FromContext(ctx).Warn("failed to delete folder dashboard preferences", "namespace", namespace, "folder", folderUID, "error", err)
		return nil
	}
	return err
}

func (s *cascadeDeleteStorage) variablesInFolder(ctx context.Context, namespace, folderUID string) ([]string, error) {
	return s.namesInFolder(ctx, namespace, folderUID, dashboardV2beta1.VariableResourceInfo.GroupVersionResource(), "variables")
}

func (s *cascadeDeleteStorage) notebooksInFolder(ctx context.Context, namespace, folderUID string) ([]string, error) {
	return s.namesInFolder(ctx, namespace, folderUID, dashboardV2beta1.NotebookResourceInfo.GroupVersionResource(), "notebooks")
}

// subtreeHasNotebooks reports whether folderUID or any folder below it holds a notebook. It searches as
// the service identity: the requester's search only returns what they can read, while the delete removes
// every notebook, so one they cannot see must still count. Without a searcher it cannot tell, so it
// answers yes and the caller keeps the check.
func (s *cascadeDeleteStorage) subtreeHasNotebooks(ctx context.Context, namespace, folderUID string) (bool, error) {
	if s.searcher == nil {
		return true, nil
	}
	ctx = identity.WithServiceIdentityForSingleNamespaceContext(ctx, namespace)
	gvr := dashboardV2beta1.NotebookResourceInfo.GroupVersionResource()
	seen := map[string]bool{folderUID: true}
	for level := []string{folderUID}; len(level) > 0; {
		resp, err := s.searcher.Search(ctx, &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{
				Key: &resourcepb.ResourceKey{Namespace: namespace, Group: gvr.Group, Resource: gvr.Resource},
				Fields: []*resourcepb.Requirement{{
					Key:      resource.SEARCH_FIELD_FOLDER,
					Operator: string(selection.In),
					Values:   level,
				}},
			},
			Fields:       []string{resource.SEARCH_FIELD_NAME},
			Limit:        1,
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		})
		if err := resource.StatusErrorFromGRPC(err); err != nil {
			logging.FromContext(ctx).Error("Failed to search notebooks in folder subtree", "namespace", namespace, "folder", folderUID, "error", err)
			return false, err
		}
		if resp.GetTotalHits() > 0 {
			return true, nil
		}
		children, err := s.childFoldersOf(ctx, namespace, level)
		if err != nil {
			return false, err
		}
		level = level[:0:0]
		for _, child := range children {
			if !seen[child] {
				seen[child] = true
				level = append(level, child)
			}
		}
	}
	return false, nil
}

// childFoldersOf returns the direct child folders of all parents.
func (s *cascadeDeleteStorage) childFoldersOf(ctx context.Context, namespace string, parents []string) ([]string, error) {
	var (
		all    []string
		offset int64
	)
	for hasMore := true; hasMore; {
		children, more, err := getChildrenBatch(ctx, s.searcher, namespace, parents, childFolderPageSize, offset)
		if err != nil {
			return nil, err
		}
		all = append(all, children...)
		hasMore = more
		offset += int64(len(children))
	}
	return all, nil
}

func (s *cascadeDeleteStorage) namesInFolder(ctx context.Context, namespace, folderUID string, gvr schema.GroupVersionResource, kind string) ([]string, error) {
	var (
		names  []string
		offset int64
	)
	for {
		resp, err := s.searcher.Search(ctx, &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{
				Key: &resourcepb.ResourceKey{
					Namespace: namespace,
					Group:     gvr.Group,
					Resource:  gvr.Resource,
				},
				Fields: []*resourcepb.Requirement{{
					Key:      resource.SEARCH_FIELD_FOLDER,
					Operator: string(selection.Equals),
					Values:   []string{folderUID},
				}},
			},
			Fields:       []string{resource.SEARCH_FIELD_NAME},
			Limit:        childFolderPageSize,
			Offset:       offset,
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		})
		if err := resource.StatusErrorFromGRPC(err); err != nil {
			logging.FromContext(ctx).Error("Failed to search "+kind+" in folder", "namespace", namespace, "folder", folderUID, "error", err)
			return nil, err
		}
		rows, err := decodeSearchRows(resp)
		if err != nil {
			return nil, fmt.Errorf("decode %s in folder %q: %w", kind, folderUID, err)
		}
		if len(rows) == 0 {
			return names, nil
		}

		for _, row := range rows {
			names = append(names, row.key.Name)
		}

		// The bleve Search path drives pagination off TotalHits + offset rather than a page token.
		// Advance by the rows actually returned so a short page doesn't skip the remainder.
		offset += int64(len(rows))
		if offset >= resp.TotalHits {
			return names, nil
		}
	}
}

// pinToCheckedVersion returns options with the UID and resource version of the folder that was
// authorized as preconditions, so the delete fails with a conflict if the folder changed since. A
// precondition the caller set must already match that version, or it is a conflict as well.
func pinToCheckedVersion(options *metav1.DeleteOptions, f *foldersv1.Folder) (*metav1.DeleteOptions, error) {
	if err := checkDeletePreconditions(f, options); err != nil {
		return nil, err
	}
	pinned := options.DeepCopy()
	if pinned == nil {
		pinned = &metav1.DeleteOptions{}
	}
	if pinned.Preconditions == nil {
		pinned.Preconditions = &metav1.Preconditions{}
	}
	uid, rv := f.GetUID(), f.GetResourceVersion()
	pinned.Preconditions.UID, pinned.Preconditions.ResourceVersion = &uid, &rv
	return pinned, nil
}

// pinUID returns options with the UID of f as a precondition, so a write fails with a conflict if
// another folder took its name. A UID the caller set must already be f's, or it is a conflict as well.
func pinUID(options *metav1.DeleteOptions, f *foldersv1.Folder) (*metav1.DeleteOptions, error) {
	if options != nil && options.Preconditions != nil && options.Preconditions.UID != nil {
		if err := checkDeletePreconditions(f, &metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: options.Preconditions.UID}}); err != nil {
			return nil, err
		}
	}
	pinned := options.DeepCopy()
	if pinned == nil {
		pinned = &metav1.DeleteOptions{}
	}
	if pinned.Preconditions == nil {
		pinned.Preconditions = &metav1.Preconditions{}
	}
	uid := f.GetUID()
	pinned.Preconditions.UID = &uid
	return pinned, nil
}

// walkedGone reports whether err means a descendant the walk started with is gone: it was not found, or
// a UID conflict says another folder took its name. The requested folder keeps its error, and so does a
// conflict that is not about the UID, which is told apart by reading the folder again.
func (s *cascadeDeleteStorage) walkedGone(ctx context.Context, walked *foldersv1.Folder, err error, requested bool) bool {
	if requested || err == nil {
		return false
	}
	if apierrors.IsNotFound(err) {
		return true
	}
	if !apierrors.IsConflict(err) {
		return false
	}
	obj, getErr := s.Get(ctx, walked.Name, &metav1.GetOptions{})
	if apierrors.IsNotFound(getErr) {
		return true
	}
	cur, ok := obj.(*foldersv1.Folder)
	return getErr == nil && ok && cur.UID != walked.UID
}

// isCascadeSubfolderDelete reports whether the cascade controller is deleting a subfolder of a
// terminating cascade folder, carrying out a delete authorized at the root. The controller calls either
// as its own access policy or on behalf of the requester recorded on the parent. Only those are exempt
// from the contents check. A failed parent read is returned so it is not reported as a 403.
//
// The access-policy match cannot be dropped yet: cascades started before deletes were made as the
// requester, or run without delete_as_requester, still delete subfolders as the access policy. It still
// matches any access-policy caller, not the cascade controller itself.
func (s *cascadeDeleteStorage) isCascadeSubfolderDelete(ctx context.Context, user identity.Requester, parentUID string) (bool, error) {
	if parentUID == "" {
		return false, nil
	}
	asService := user.IsIdentityType(authlib.TypeAccessPolicy)
	caller := cascadeDeleteRequesterOf(user)
	if !asService && caller == nil {
		return false, nil
	}
	obj, err := s.Get(ctx, parentUID, &metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	// A user's grant may be scoped to the folder being deleted, without read access to its parent; a
	// requester recorded on the parent can read it, so the user is just not exempt.
	if !asService && apierrors.IsForbidden(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	parent, ok := obj.(*foldersv1.Folder)
	if !ok || parent.DeletionTimestamp == nil || !hasCascadeDeleteFinalizer(parent) {
		return false, nil
	}
	return asService || isRecordedRequester(parent, caller), nil
}

func hasTerminatingLabel(f *foldersv1.Folder) bool {
	return f.Labels[utils.LabelKeyFolderTerminating] == utils.LabelValueFolderTerminating
}

func isTerminatingWithFinalizer(f *foldersv1.Folder) bool {
	return f.DeletionTimestamp != nil && hasCascadeDeleteFinalizer(f)
}

// logFolderTreeCheckStopped logs why a folder tree check stopped early. A request that ended or a
// folder that is gone is expected, so neither is worth a warning.
func logFolderTreeCheckStopped(ctx context.Context, err error, keyvals ...any) {
	logger := logging.FromContext(ctx).With(append(keyvals, "error", err)...)
	switch {
	case ctx.Err() != nil:
		logger.Debug("Folder tree check ended with the request")
	case foldersv1.ClassifyTerminatingWalkError(err) == nil:
		logger.Debug("Stopped checking the folder tree early")
	case apierrors.IsUnauthorized(err) || apierrors.IsForbidden(err):
		// The delete fails, and a misconfigured service identity would fail every one.
		logger.Warn("Could not read a folder as the service identity to check the folder tree")
	default:
		logger.Warn("Could not check whether the folder tree is being deleted")
	}
}

// newCollectionAncestorCheck returns checkNoTerminatingAncestor for the folders of one collection
// delete, safe for the registry's concurrent item validation. It reuses a parent's answer for its
// siblings: always when it rejects the delete, and also when it allows it if rememberAllowed is set. A
// walk that could not finish is never reused, so a failed read is retried for the next sibling.
func (s *cascadeDeleteStorage) newCollectionAncestorCheck(rememberAllowed bool) func(ctx context.Context, f *foldersv1.Folder) error {
	var mu sync.Mutex
	known := map[string]string{}
	return func(ctx context.Context, f *foldersv1.Folder) error {
		parentUID := f.GetAnnotations()[utils.AnnoKeyFolder]
		if folder.IsRootFolderUID(parentUID) {
			return nil
		}
		mu.Lock()
		terminating, ok := known[parentUID]
		mu.Unlock()
		if ok {
			return ancestorCheckResult(ctx, f.Name, parentUID, terminating, nil)
		}
		ns, err := request.NamespaceInfoFrom(ctx, true)
		if err != nil {
			return err
		}
		terminating, walkErr := s.terminatingAncestor(ctx, ns, f.Name, parentUID)
		if walkErr == nil && (terminating != "" || rememberAllowed) {
			mu.Lock()
			// A concurrent walk may have found a folder being deleted; never replace that with an allow.
			if known[parentUID] == "" {
				known[parentUID] = terminating
			}
			mu.Unlock()
		}
		return ancestorCheckResult(ctx, f.Name, parentUID, terminating, walkErr)
	}
}

// checkNoTerminatingAncestor rejects deleting a folder under a folder that is being cascade-deleted, as
// the cascade owns that subtree. A walk that cannot finish fails the delete as ancestorCheckResult says.
func (s *cascadeDeleteStorage) checkNoTerminatingAncestor(ctx context.Context, ns authlib.NamespaceInfo, name, parentUID string) error {
	if folder.IsRootFolderUID(parentUID) {
		return nil
	}
	terminating, err := s.terminatingAncestor(ctx, ns, name, parentUID)
	return ancestorCheckResult(ctx, name, parentUID, terminating, err)
}

// ancestorCheckResult turns terminatingAncestor's answer for deleting name, whose parent is parentUID,
// into the delete's outcome. A request that ended gets its own error back.
func ancestorCheckResult(ctx context.Context, name, parentUID, terminating string, walkErr error) error {
	if terminating != "" {
		return foldersv1.NewTerminatingError(foldersv1.FolderResourceInfo.GroupResource(), name, parentUID, terminating != parentUID)
	}
	if walkErr != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return foldersv1.ClassifyTerminatingWalkError(walkErr)
}

// terminatingAncestor returns the folder being deleted among parentUID and the folders above it, or ""
// if there is none. They are read as the service identity so hidden ones still count. A walk that
// cannot finish returns "" with the error; ancestorCheckResult decides what it means.
func (s *cascadeDeleteStorage) terminatingAncestor(ctx context.Context, ns authlib.NamespaceInfo, name, parentUID string) (string, error) {
	serviceCtx := identity.WithServiceIdentityContext(ctx, ns.OrgID, func(id *identity.StaticRequester) {
		id.Namespace = ns.Value
	})
	read := func(ctx context.Context, uid string) (utils.GrafanaMetaAccessor, error) {
		obj, err := s.Get(ctx, uid, &metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		return utils.MetaAccessor(obj)
	}
	terminating, err := foldersv1.FindTerminatingFrom(serviceCtx, parentUID, read)
	if terminating != "" {
		return terminating, nil
	}
	if err == nil {
		return "", nil
	}
	logFolderTreeCheckStopped(ctx, err, "folder", name, "parent", parentUID)
	return "", err
}

func isRecordedRequester(f *foldersv1.Folder, caller *foldersv1.FolderCascadeDeleteRequester) bool {
	if caller == nil || caller.Identifier == "" || f.Status.CascadeDelete == nil || f.Status.CascadeDelete.Requester == nil {
		return false
	}
	r := f.Status.CascadeDelete.Requester
	return r.Sub == caller.Sub && r.Identifier == caller.Identifier
}

// deleteAsync hands f to the cascade controller: the store stamps the finalizer and records the
// requester in the write that marks the folder terminating. The controller removes the contents as the
// service identity, so the requester's access to them is checked first, forced or not, and before any
// write so a rejected delete leaves nothing behind. A terminating folder was already authorized when it
// was marked. So was a subfolder the controller deletes under a terminating folder, as itself or as the
// recorded requester, because the root delete was authorized.
func (s *cascadeDeleteStorage) deleteAsync(ctx context.Context, ns authlib.NamespaceInfo, f *foldersv1.Folder, user identity.Requester, isCascadeSubfolderDelete bool, deleteValidation rest.ValidateObjectFunc, options *metav1.DeleteOptions) (runtime.Object, bool, error) {
	// The store reads nil as an immediate delete; an empty value is equivalent only while the folder strategy ignores the grace period.
	if options == nil {
		options = &metav1.DeleteOptions{}
	}
	parentUID := f.GetAnnotations()[utils.AnnoKeyFolder]
	terminating := f.DeletionTimestamp != nil
	if !terminating && !isCascadeSubfolderDelete {
		if err := s.checkContentsAccess(ctx, user, ns.Value, f.Name, parentUID, true); err != nil {
			return nil, false, err
		}
	}
	// The contents check and the requester exemption were both decided on this version, so a concurrent
	// move or a folder that replaced it must fail the delete. The controller deletes with preconditions of
	// its own; a user may delete by name alone. The pin goes on a copy, as the handler reads the caller's
	// options to answer 202.
	pin := !terminating
	if isCascadeSubfolderDelete {
		pin = !user.IsIdentityType(authlib.TypeAccessPolicy)
	}
	if pin {
		var err error
		if options, err = pinToCheckedVersion(options, f); err != nil {
			return nil, false, err
		}
	}
	if !terminating {
		// TODO: the store adds the finalizer in the write that starts the delete, and two cases of a
		// repository-managed folder fail on it. Without the finalizer, apistore rejects the write for an
		// orphaned folder. For a folder whose repository still exists, apistore routes the write to the
		// provisioning files endpoint as a PUT of the folder path, which fails with "unsupported file
		// extension" (also before the requester was recorded here). Both need apistore support, and the
		// requester is only recorded once the write goes through.
		ctx = withCascadeFinalizerOnDelete(ctx, true)
		// The first delete owns the requester. It is written with the finalizer, replacing a leftover
		// from before; callers that record none (e.g. an access policy) leave it empty.
		ctx = withCascadeRequesterOnDelete(ctx, cascadeDeleteRequesterOf(user))
	}
	return s.Storage.Delete(ctx, f.Name, deleteValidation, options)
}

// acceptedIfPending makes the handler answer 202 for a folder left terminating: it reads the deprecated
// OrphanDependents after Delete returns, so set it on the caller's options (not a copy) post-delete.
func acceptedIfPending(options *metav1.DeleteOptions, obj runtime.Object, deleted bool, err error) (runtime.Object, bool, error) {
	if err == nil && !deleted && options != nil && !dryrun.IsDryRun(options.DryRun) {
		options.OrphanDependents = new(false) //nolint:staticcheck // SA1019: the field the apiserver handler reads to pick 202.
	}
	return obj, deleted, err
}

// checkFolderDeleteAccess denies the request unless the requester may delete the folder. No-op without
// an access client.
func (s *cascadeDeleteStorage) checkFolderDeleteAccess(ctx context.Context, user identity.Requester, namespace, name, parentUID string) error {
	if s.accessClient == nil {
		return nil
	}
	if parentUID == "" {
		parentUID = folder.GeneralFolderUID
	}
	gvr := foldersv1.FolderResourceInfo.GroupVersionResource()
	resp, err := s.accessClient.Check(ctx, user, authlib.CheckRequest{Namespace: namespace, Verb: utils.VerbDelete, Group: gvr.Group, Resource: gvr.Resource, Name: name}, parentUID)
	if err != nil {
		return err
	}
	if !resp.Allowed {
		return apierrors.NewForbidden(foldersv1.FolderResourceInfo.GroupResource(), name, folder.ErrAccessDenied)
	}
	return nil
}

// markTerminating stamps the terminating label on the folder so the in-progress subtree deletion is
// observable before its leaves are removed. It honors the delete dry-run so a dry-run folder delete
// does not actually mutate folders.
//
// The label is a lock held by one walk: a folder that already has it is refused with a conflict rather
// than shared. The update re-reads the stored folder on a write conflict, so the check is atomic with
// the stamp. The stamp also writes a token for this walk, which it returns: only a label carrying that
// token is this walk's to remove, even if the label was cleared and another walk stamped it since.
//
// For a subfolder (checkParent), the stamp also re-checks the folder is still in parentUID, so a folder
// that moved out since it was read is left alone (errFolderMovedOut): stamped, it could not move again.
func (s *cascadeDeleteStorage) markTerminating(ctx context.Context, walked *foldersv1.Folder, checkParent bool, parentUID string, options *metav1.DeleteOptions) (string, error) {
	name := walked.Name
	token := string(uuid.NewUUID())
	// wrote records that an attempt handed the store a stamped folder, which it may have stored even if
	// the call fails. It stays set: a later attempt can fail after an earlier one was stored, for example
	// on a precondition the stored stamp itself changed. The token makes an unneeded undo a no-op.
	wrote := false
	objInfo := rest.DefaultUpdatedObjectInfo(nil, func(_ context.Context, newObj, oldObj runtime.Object) (runtime.Object, error) {
		// Updates may retry against a replacement; check the current stored object
		// on every attempt before stamping or allowing any cascade work.
		if err := checkDeletePreconditions(oldObj, options); err != nil {
			return nil, err
		}
		// With a nil base object, DefaultUpdatedObjectInfo passes a nil newObj; mutate a copy of the
		// existing folder instead.
		obj := newObj
		if obj == nil {
			obj = oldObj.DeepCopyObject()
		}
		meta, err := utils.MetaAccessor(obj)
		if err != nil {
			return nil, err
		}
		if checkParent && meta.GetFolder() != parentUID {
			return nil, errFolderMovedOut
		}
		labels := meta.GetLabels()
		if labels == nil {
			labels = map[string]string{}
		}
		if labels[utils.LabelKeyFolderTerminating] == utils.LabelValueFolderTerminating {
			if meta.GetAnnotation(utils.AnnoKeyFolderTerminatingWalk) != token {
				return nil, errFolderAlreadyTerminating(name)
			}
			// The store retried a stamp it had already stored: the label is this walk's own.
		}
		labels[utils.LabelKeyFolderTerminating] = utils.LabelValueFolderTerminating
		meta.SetLabels(labels)
		meta.SetAnnotation(utils.AnnoKeyFolderTerminatingWalk, token)
		wrote = true
		return obj, nil
	})

	updateOpts := &metav1.UpdateOptions{}
	if options != nil {
		updateOpts.DryRun = options.DryRun
	}
	_, _, err := s.Update(ctx, name, objInfo, nil, nil, false, updateOpts)
	if err != nil && wrote && (options == nil || !dryrun.IsDryRun(options.DryRun)) {
		// The write may have been stored even though the call failed, which would leave a label no
		// walk is behind. The token makes the removal a no-op otherwise. The request is already failing,
		// so it gets a short budget.
		s.removeTerminatingLabel(ctx, walked, token, undoStampTimeout)
	}
	return token, err
}

// errFolderAlreadyTerminating refuses a delete of a folder a sync walk holds: another sync walk, whether
// of that folder or one above it, or a delete that does not walk it. A label no walk is behind (an older
// release's, or one whose best-effort removal failed) stays until the folder is deleted some other way
// or a client sets it to "false", so the message says how.
func errFolderAlreadyTerminating(name string) error {
	msg := fmt.Sprintf("folder is already being deleted; retry once that delete has finished, or, if none is running, set the label %s to \"false\"", utils.LabelKeyFolderTerminating)
	err := apierrors.NewConflict(foldersv1.FolderResourceInfo.GroupResource(), name, errors.New(msg))
	err.ErrStatus.Details.Causes = []metav1.StatusCause{{Type: foldersv1.CauseTypeFolderTerminating, Message: msg}}
	return err
}

// unmarkTerminatingTimeout bounds the label removal after a failed walk, which runs past the request.
// undoStampTimeout bounds undoing a stamp write that failed, in a request that is already failing.
const (
	unmarkTerminatingTimeout = 10 * time.Second
	undoStampTimeout         = 2 * time.Second
)

// unmarkTerminatingOnFailure removes the terminating label this walk stamped on walked when the walk
// failed. A dry run stamped nothing.
//
// It is deferred by the walk, so it also removes the label when the walk panics, then panics again.
func (s *cascadeDeleteStorage) unmarkTerminatingOnFailure(ctx context.Context, walked *foldersv1.Folder, token string, options *metav1.DeleteOptions, walkErr *error) {
	if r := recover(); r != nil {
		if !dryrun.IsDryRun(options.DryRun) {
			s.removeTerminatingLabel(ctx, walked, token, unmarkTerminatingTimeout)
		}
		panic(r)
	}
	if *walkErr == nil || dryrun.IsDryRun(options.DryRun) {
		return
	}
	s.removeTerminatingLabel(ctx, walked, token, unmarkTerminatingTimeout)
}

// removeTerminatingLabel removes the terminating label and its token from walked, best effort, if the
// label is still the one this walk stamped: the folder is not one that replaced walked under the same
// name, and the label carries this walk's token. It runs after the request may have been cancelled, so
// it gets its own deadline, timeout.
func (s *cascadeDeleteStorage) removeTerminatingLabel(ctx context.Context, walked *foldersv1.Folder, token string, timeout time.Duration) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	objInfo := rest.DefaultUpdatedObjectInfo(nil, func(_ context.Context, newObj, oldObj runtime.Object) (runtime.Object, error) {
		meta, err := utils.MetaAccessor(oldObj)
		if err != nil {
			return nil, err
		}
		if meta.GetUID() != walked.GetUID() || meta.GetAnnotation(utils.AnnoKeyFolderTerminatingWalk) != token {
			return nil, errNotThisWalksLabel
		}
		obj := oldObj.DeepCopyObject()
		meta, err = utils.MetaAccessor(obj)
		if err != nil {
			return nil, err
		}
		labels := meta.GetLabels()
		delete(labels, utils.LabelKeyFolderTerminating)
		meta.SetLabels(labels)
		annotations := meta.GetAnnotations()
		delete(annotations, utils.AnnoKeyFolderTerminatingWalk)
		meta.SetAnnotations(annotations)
		return obj, nil
	})
	_, _, err := s.Update(ctx, walked.Name, objInfo, nil, nil, false, &metav1.UpdateOptions{})
	if err != nil && !apierrors.IsNotFound(err) && !errors.Is(err, errNotThisWalksLabel) {
		logging.FromContext(ctx).Warn("Could not remove the terminating label after a failed cascade delete", "folder", walked.Name, "error", err)
	}
}

var errNotThisWalksLabel = errors.New("the terminating label is not this walk's")

var errFolderMovedOut = errors.New("the folder moved out of the folder being deleted")

// childFolders returns the UIDs of all direct child folders of parentUID, paging through the search
// results.
func (s *cascadeDeleteStorage) childFolders(ctx context.Context, namespace, parentUID string) ([]string, error) {
	return s.childFoldersOf(ctx, namespace, []string{parentUID})
}

// Legacy folder delete gated contained resources on alert.rules:delete and folders:write; the authz
// mapper resolves the tuples below to those actions (see pkg/services/authz/rbac/mapper.go).
// variables:delete is added when global variables are enabled, and always for an async delete, where
// the controller decides on each pass whether to delete them: the cascade deletes variables under a
// service identity, so this is the only user-level gate (same reason as the alert-rules check).
const (
	cascadeAlertRuleGroup    = "rules.alerting.grafana.app"
	cascadeAlertRuleResource = "alertrules"
)

type contentsAccessCheck struct {
	req    authlib.CheckRequest
	folder string
}

// checkFolderContentsAccess denies the delete unless the requester has:
//   - alert.rules:delete and dashboards:delete on folderUID
//   - folders:delete on folderUID, since the folder itself is deleted under the service identity
//   - folders:write on folderUID, which covers the library elements; parentUID only resolves inheritance (General for a root folder)
//   - variables:delete on folderUID, only when global variables are enabled
//   - notebooks:delete on folderUID, only when notebooks are enabled and the subtree holds a notebook
//
// parentUID lets folder permissions resolve through inheritance. No-op when no access client is wired
// (e.g. tests).
func (s *cascadeDeleteStorage) checkFolderContentsAccess(ctx context.Context, user identity.Requester, namespace, folderUID, parentUID string) error {
	return s.checkContentsAccess(ctx, user, namespace, folderUID, parentUID, false)
}

// The async controller re-evaluates feature flags on every pass. Authorize the requester
// up front for resources that could be enabled after the folder starts terminating.
func (s *cascadeDeleteStorage) checkContentsAccess(ctx context.Context, user identity.Requester, namespace, folderUID, parentUID string, async bool) error {
	if s.accessClient == nil {
		return nil
	}
	logging.FromContext(ctx).Debug("Evaluating contained-resource delete permissions", "folder", folderUID)
	folderGVR := foldersv1.FolderResourceInfo.GroupVersionResource()
	// Root folders carry an empty parent annotation; RBAC treats "" as no folder context, so a user
	// who only inherits folders:write from General would be wrongly denied. Normalize to General.
	writeParent := parentUID
	if writeParent == "" {
		writeParent = folder.GeneralFolderUID
	}
	// One homogeneous Check per resource: a mixed-resource BatchCheck is routed back to RBAC in
	// Zanzana rollout mode, so tenants mid-rollout would be evaluated by the wrong engine.
	dashGVR := dashv1.DashboardResourceInfo.GroupVersionResource()
	checks := []contentsAccessCheck{
		{authlib.CheckRequest{Namespace: namespace, Verb: utils.VerbDelete, Group: cascadeAlertRuleGroup, Resource: cascadeAlertRuleResource}, folderUID},
		{authlib.CheckRequest{Namespace: namespace, Verb: utils.VerbUpdate, Group: folderGVR.Group, Resource: folderGVR.Resource, Name: folderUID}, writeParent},
		{authlib.CheckRequest{Namespace: namespace, Verb: utils.VerbDelete, Group: dashGVR.Group, Resource: dashGVR.Resource}, folderUID},
		{authlib.CheckRequest{Namespace: namespace, Verb: utils.VerbDelete, Group: folderGVR.Group, Resource: folderGVR.Resource, Name: folderUID}, writeParent},
	}
	if async || grafanaDashboardGlobalVariablesEnabled(ctx) {
		varGVR := dashboardV2beta1.VariableResourceInfo.GroupVersionResource()
		checks = append(checks, contentsAccessCheck{
			req:    authlib.CheckRequest{Namespace: namespace, Verb: utils.VerbDelete, Group: varGVR.Group, Resource: varGVR.Resource},
			folder: folderUID,
		})
	}
	if async || dashboardNotebooksEnabled(ctx) {
		hasNotebooks, err := s.subtreeHasNotebooks(ctx, namespace, folderUID)
		if err != nil {
			return err
		}
		if hasNotebooks {
			nbGVR := dashboardV2beta1.NotebookResourceInfo.GroupVersionResource()
			checks = append(checks, contentsAccessCheck{
				req:    authlib.CheckRequest{Namespace: namespace, Verb: utils.VerbDelete, Group: nbGVR.Group, Resource: nbGVR.Resource},
				folder: folderUID,
			})
		}
	}
	for _, c := range checks {
		resp, err := s.accessClient.Check(ctx, user, c.req, c.folder)
		if err != nil {
			return err
		}
		if !resp.Allowed {
			return apierrors.NewForbidden(foldersv1.FolderResourceInfo.GroupResource(), folderUID, folder.ErrAccessDenied)
		}
	}
	return nil
}
