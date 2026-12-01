package folders

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.opentelemetry.io/otel/trace"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apiserver/pkg/registry/rest"
	"k8s.io/client-go/dynamic"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/logging"
	folders "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/apimachinery/errutil"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/dashboards"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/util"
)

// ErrAPIInvalidUID and ErrAPIUIDTooLong are instantiated errutil.Error values
// created from errutil.BadRequest bases, so the apiserver renders them via
// APIStatus as 400 (not "Unhandled Error" 500). They wrap the legacy
// dashboards sentinels via %w so errors.Is/As keeps matching for /api/folders
// consumers (ToFolderErrorResponse). Defined here rather than in
// pkg/services/folder/model.go to avoid the dashboards->folder import cycle.
var (
	ErrAPIInvalidUID = errutil.BadRequest("folder.invalid-uid-chars", errutil.WithPublicMessage("uid contains illegal characters")).
				Errorf("%w", dashboards.ErrDashboardInvalidUid)
	ErrAPIUIDTooLong = errutil.BadRequest("folder.uid-too-long", errutil.WithPublicMessage("uid too long, max 40 characters")).
				Errorf("%w", dashboards.ErrDashboardUidTooLong)
)

// External resources are served by an app plugin that may not be installed, so a missing group or
// resource means there is nothing to block or delete.
var (
	externalResourceClaimGVR = schema.GroupVersionResource{Group: "externalresource.ext.grafana.app", Version: "v1alpha1", Resource: "externalresourceclaims"}
	externalResourceGVR      = schema.GroupVersionResource{Group: "externalresource.ext.grafana.app", Version: "v1alpha1", Resource: "externalresources"}
)

// externalResourceFolderLabel is set on claims, which aren't indexed in search, so they can be found
// by folder with a label selector.
const externalResourceFolderLabel = "externalresource.grafana.app/folder"

// claimSelectorBatchSize bounds the folder UIDs in one claim label selector.
const claimSelectorBatchSize = 100

var errFolderHasPendingExternalResources = folder.ErrFolderHasPendingExternalResources.Errorf("folder has pending external resources")

// resourceClientFunc resolves a dynamic client for one resource; a nil client means none is configured.
type resourceClientFunc func(ctx context.Context) (*dynamic.NamespaceableResourceInterface, error)

func isResourceMissing(err error) bool {
	return apierrors.IsNotFound(err) || meta.IsNoMatchError(err)
}

var errOwnerRefsOnManagedFolder = fmt.Errorf("cannot set owner references on folders managed by a repository")

func isRepoManaged(f *folders.Folder) bool {
	meta, err := utils.MetaAccessor(f)
	if err != nil {
		return false
	}
	kind := meta.GetAnnotation(utils.AnnoKeyManagerKind)
	return kind != "" && utils.ParseManagerKindString(kind) == utils.ManagerKindRepo
}

func validateOwnerReferencesOnManagedFolder(obj *folders.Folder, old *folders.Folder) error {
	if !isRepoManaged(obj) && (old == nil || !isRepoManaged(old)) {
		return nil
	}

	gr := schema.GroupResource{
		Group:    folders.FolderResourceInfo.GroupVersionResource().Group,
		Resource: folders.FolderResourceInfo.GroupVersionResource().Resource,
	}

	if old == nil {
		if len(obj.OwnerReferences) > 0 {
			return apierrors.NewForbidden(gr, obj.Name, errOwnerRefsOnManagedFolder)
		}
		return nil
	}

	if !apiequality.Semantic.DeepEqual(old.OwnerReferences, obj.OwnerReferences) {
		return apierrors.NewForbidden(gr, obj.Name, errOwnerRefsOnManagedFolder)
	}

	return nil
}

// the k6 app manages its own subfolders through a service account, so only
// other identities are kept out of the k6 tree (same rule as k6 visibility)
func isServiceAccount(ctx context.Context) bool {
	user, err := identity.GetRequester(ctx)
	return err == nil && user.IsIdentityType(authlib.TypeServiceAccount)
}

// hasK6Ancestor checks the whole chain, not just the immediate parent: folders
// created under k6 before it was restricted must not become parents themselves.
func hasK6Ancestor(info *folders.FolderInfoList, self string) bool {
	if info == nil {
		return false
	}
	for _, item := range info.Items {
		if item.Name == accesscontrol.K6FolderUID && item.Name != self {
			return true
		}
	}
	return false
}

// isReservedRootTitle reports whether the title collides with the root folder's
// display name; nested folders may reuse it.
func isReservedRootTitle(title, parentName string) bool {
	return folder.IsRootFolderUID(parentName) && strings.EqualFold(title, dashboards.RootFolderName)
}

func validateOnCreate(ctx context.Context, f *folders.Folder, getter parentsGetter, maxDepth int, dryRun bool) error {
	id := f.Name

	if slices.Contains([]string{
		folder.GeneralFolderUID,
		folder.SharedWithMeFolderUID,
	}, id) {
		return folder.ErrAPIInvalidUID
	}

	meta, err := utils.MetaAccessor(f)
	if err != nil {
		return fmt.Errorf("unable to read metadata from object: %w", err)
	}

	// UID format is only validated on create. On update the Kubernetes API server enforces
	// that the object name (which maps to the UID) is immutable, so re-validating here
	// would be redundant.
	if !util.IsValidShortUID(id) {
		return ErrAPIInvalidUID
	}

	if util.IsShortUIDTooLong(id) {
		return ErrAPIUIDTooLong
	}

	f.Spec.Title = strings.TrimSpace(f.Spec.Title)

	if f.Spec.Title == "" {
		return folder.ErrAPITitleEmpty
	}

	parentName := meta.GetFolder()

	if isReservedRootTitle(f.Spec.Title, parentName) {
		return folder.ErrNameExists.Errorf("a folder with that name already exists")
	}

	// checked before resolving the tree so it also rejects a k6 parent we cannot read
	if parentName == accesscontrol.K6FolderUID && !isServiceAccount(ctx) {
		return folder.ErrFolderCannotBeCreatedInK6.Errorf("folders may not be created in the k6 project")
	}

	if folder.IsRootFolderUID(parentName) {
		return nil // OK, we do not need to validate the tree
	}

	if parentName == f.Name {
		return folder.ErrAPIFolderCannotBeParentOfItself
	}

	// note: `parents` will include itself as the last item
	parents, err := getter(ctx, f)
	if err != nil {
		return err
	}

	// Git Sync previews use dry-run creates with parents that may only exist
	// on a repository branch. Require only the immediate parent when persisting;
	// an inaccessible ancestor above it must not block folder creation.
	if !dryRun && len(parents.Items) >= 2 {
		parent := parents.Items[len(parents.Items)-2]
		if parent.Detached {
			return folder.ErrBadRequest.Errorf("cannot create folder under missing or unreadable parent %s", parent.Name)
		}
	}

	if hasK6Ancestor(parents, f.Name) && !isServiceAccount(ctx) {
		return folder.ErrFolderCannotBeCreatedInK6.Errorf("folders may not be created in the k6 project")
	}

	// Can not create a folder that will be too deep.
	// We need to add +1 as we also have the root folder as part of the parents.
	if len(parents.Items) > maxDepth+1 {
		return folder.ErrMaximumDepthReached.Errorf("folder max depth exceeded, max depth is %d", maxDepth)
	}

	return nil
}

func validateOnUpdate(ctx context.Context,
	obj *folders.Folder,
	old *folders.Folder,
	getter rest.Getter,
	parents parentsGetter,
	searcher resourcepb.ResourceIndexClient,
	accessClient authlib.AccessClient,
	maxDepth int,
) error {
	folderObj, err := utils.MetaAccessor(obj)
	if err != nil {
		return err
	}
	oldFolder, err := utils.MetaAccessor(old)
	if err != nil {
		return err
	}

	obj.Spec.Title = strings.TrimSpace(obj.Spec.Title)

	if obj.Spec.Title == "" {
		return folder.ErrAPITitleEmpty
	}

	if isReservedRootTitle(obj.Spec.Title, folderObj.GetFolder()) {
		return folder.ErrNameExists.Errorf("a folder with that name already exists")
	}

	if folder.ToLegacyFolderUID(folderObj.GetFolder()) == folder.ToLegacyFolderUID(oldFolder.GetFolder()) {
		return nil
	}

	// the k6 folder itself may not be moved (matches legacy folder.Service.Move)
	if obj.Name == accesscontrol.K6FolderUID {
		return folder.ErrBadRequest.Errorf("k6 project may not be moved")
	}

	// Validate the move operation
	newParent := folderObj.GetFolder()

	// folder cannot be moved to a k6 folder
	if newParent == accesscontrol.K6FolderUID {
		return folder.ErrFolderCannotBeMovedToK6.Errorf("k6 project may not be moved")
	}

	// k6 folders stay together, so folders under k6 may not be moved out either
	if !folder.IsRootFolderUID(oldFolder.GetFolder()) {
		oldInfo, err := parents(ctx, old)
		if err != nil {
			return err
		}
		if hasK6Ancestor(oldInfo, obj.Name) {
			return folder.ErrBadRequest.Errorf("k6 project may not be moved")
		}
	}

	if err := checkMoveAccess(ctx, obj.Namespace, obj.Name, oldFolder.GetFolder(), newParent, accessClient); err != nil {
		return err
	}

	// If we move to root, we don't need to validate the depth, because the folder already existed
	// before and wasn't too deep. This move will make it more shallow.
	//
	// We also don't need to validate circular references because the root folder cannot have a parent.
	if folder.IsRootFolderUID(newParent) {
		return nil
	}

	parentObj, err := getter.Get(ctx, newParent, &metav1.GetOptions{})
	if err != nil {
		return sanitizedBackendError(ctx, "moveTargetLookup", err)
	}
	parent, ok := parentObj.(*folders.Folder)
	if !ok {
		return fmt.Errorf("expected folder, found %T", parentObj)
	}
	info, err := parents(ctx, parent)
	if err != nil {
		return err
	}

	// nothing may be moved into the k6 tree, at any depth
	if hasK6Ancestor(info, obj.Name) {
		return folder.ErrFolderCannotBeMovedToK6.Errorf("k6 project may not be moved")
	}

	// Check that the folder being moved is not an ancestor of the target parent.
	// This prevents circular references (e.g., moving A under B when B is already under A).
	for _, ancestor := range info.Items {
		if ancestor.Name == obj.Name {
			return folder.ErrCircularReference.Errorf("cannot move folder under its own descendant, this would create a circular reference")
		}
	}

	// if by moving a folder we exceed the max depth just from its parents + itself, return an error
	if len(info.Items) > maxDepth+1 {
		return folder.ErrMaximumDepthReached.Errorf("maximum folder depth reached")
	}
	// To try to save some computation, get the parents of the old parent (this is typically cheaper
	// than looking at the children of the folder). If the old parent has more parents or the same
	// number of parents as the new parent, we can return early, because we know the folder had to be
	// safe from the creation validation. If we cannot access the older parent, we will continue to check the children.
	if canSkipChildrenCheck(ctx, oldFolder, getter, parents, len(info.Items)) {
		return nil
	}

	// Now comes the more expensive part: we need to check if moving this folder will cause
	// any descendant folders to exceed the max depth.
	//
	// Calculate the maximum allowed subtree depth after the move.
	allowedDepth := (maxDepth + 1) - len(info.Items)
	if allowedDepth <= 0 {
		return nil
	}

	return checkSubtreeDepth(ctx, searcher, obj.Namespace, obj.Name, allowedDepth, maxDepth)
}

// folderTier is the Viewer/Editor/Admin level a user holds on a folder.
// Comparing tiers across the move catches role-level escalations without
// firing on per-verb churn.
//
// Only the folder tier is compared. Built-in roles bundle dashboard, library
// panel, alert, and annotation actions with the folder tier, so a folder-tier
// jump catches them transitively. Custom roles that grant sub-resource
// actions directly at folder scope without folder access are not caught here.
type folderTier int

const (
	tierNone folderTier = iota
	tierViewer
	tierEditor
	tierAdmin
)

// resolveTier picks the highest tier the user qualifies for. Highest match
// wins: setPermissions → Admin; create/update/delete → Editor; get → Viewer.
func resolveTier(allowed map[string]bool) folderTier {
	switch {
	case allowed["setperms"]:
		return tierAdmin
	case allowed["create"] || allowed["update"] || allowed["delete"]:
		return tierEditor
	case allowed["get"]:
		return tierViewer
	default:
		return tierNone
	}
}

// tierProbes are the verbs we ask Zanzana about to resolve a tier. setperms
// signals Admin, the Editor verbs (create/update/delete) collectively signal
// Editor, and get alone signals Viewer.
var tierProbes = []struct {
	suffix string
	verb   string
}{
	{"get", utils.VerbGet},
	{"create", utils.VerbCreate},
	{"update", utils.VerbUpdate},
	{"delete", utils.VerbDelete},
	{"setperms", utils.VerbSetPermissions},
}

func checkMoveAccess(
	ctx context.Context,
	namespace string,
	sourceUID string,
	oldParentUID string,
	newParentUID string,
	accessClient authlib.AccessClient,
) error {
	if accessClient == nil {
		return nil
	}

	user, err := identity.GetRequester(ctx)
	if err != nil {
		return err
	}

	folderGVR := folders.FolderResourceInfo.GroupVersionResource()

	// Separators must keep correlation IDs within OpenFGA's regex pattern ^[\w\d-]{1,36}$
	const (
		writeDestKey    = "writeDest"
		newFolderPrefix = "newFolder-"
		oldFolderPrefix = "oldFolder-"
	)

	checks := make([]authlib.BatchCheckItem, 0, 1+2*len(tierProbes))

	// Destination-write check: can the user create folders under newParentUID?
	checks = append(checks, authlib.BatchCheckItem{
		CorrelationID: writeDestKey,
		Verb:          utils.VerbCreate,
		Group:         folderGVR.Group,
		Resource:      folderGVR.Resource,
		Folder:        newParentUID,
	})

	// Folder escalation context: source folder permissions under new vs old parent.
	for _, p := range tierProbes {
		checks = append(checks,
			authlib.BatchCheckItem{
				CorrelationID: newFolderPrefix + p.suffix,
				Verb:          p.verb,
				Group:         folderGVR.Group,
				Resource:      folderGVR.Resource,
				Name:          sourceUID,
				Folder:        newParentUID,
			},
			authlib.BatchCheckItem{
				CorrelationID: oldFolderPrefix + p.suffix,
				Verb:          p.verb,
				Group:         folderGVR.Group,
				Resource:      folderGVR.Resource,
				Name:          sourceUID,
				Folder:        oldParentUID,
			},
		)
	}

	batchResp, err := accessClient.BatchCheck(ctx, user, authlib.BatchCheckRequest{
		Namespace: namespace,
		Checks:    checks,
	})
	if err != nil {
		return sanitizedBackendError(ctx, "moveAuthorization", err)
	}

	writeRes, ok := batchResp.Results[writeDestKey]
	if !ok {
		return fmt.Errorf("access check returned no result for destination write")
	}
	if writeRes.Error != nil {
		return sanitizedBackendError(ctx, "moveDestinationAuthorization", writeRes.Error)
	}
	if !writeRes.Allowed {
		destLabel := newParentUID
		if folder.IsRootFolderUID(destLabel) {
			destLabel = folder.GeneralFolderUID
		}
		return folder.ErrMoveAccessDenied.Errorf("user does not have permissions to move a folder to folder with UID %s", destLabel)
	}

	// Fail closed on any missing result — we built every correlation ID
	// ourselves, so an absent key is a server bug.
	newFolder := make(map[string]bool, len(tierProbes))
	oldFolder := make(map[string]bool, len(tierProbes))
	for _, p := range tierProbes {
		nf, nfOk := batchResp.Results[newFolderPrefix+p.suffix]
		of, ofOk := batchResp.Results[oldFolderPrefix+p.suffix]
		if !nfOk || !ofOk {
			return fmt.Errorf("access escalation check returned no result for verb %q", p.verb)
		}
		if nf.Error != nil {
			return sanitizedBackendError(ctx, "moveDestinationEscalationCheck", nf.Error)
		}
		if of.Error != nil {
			return sanitizedBackendError(ctx, "moveSourceEscalationCheck", of.Error)
		}
		newFolder[p.suffix] = nf.Allowed
		oldFolder[p.suffix] = of.Allowed
	}

	if resolveTier(newFolder) > resolveTier(oldFolder) {
		return folder.ErrAccessEscalation.Errorf("user cannot move a folder to another folder where they have higher permissions")
	}

	return nil
}

// canSkipChildrenCheck determines if we can skip the expensive children depth check.
// If the old parent depth is >= the new parent depth, the folder was already valid
// and this move won't make descendants exceed max depth.
func canSkipChildrenCheck(ctx context.Context, oldFolder utils.GrafanaMetaAccessor, getter rest.Getter, parents parentsGetter, newParentDepth int) bool {
	if folder.IsRootFolderUID(oldFolder.GetFolder()) {
		return false
	}

	oldParentObj, err := getter.Get(ctx, oldFolder.GetFolder(), &metav1.GetOptions{})
	if err != nil {
		return false
	}

	oldParent, ok := oldParentObj.(*folders.Folder)
	if !ok {
		return false
	}

	oldInfo, err := parents(ctx, oldParent)
	if err != nil {
		return false
	}

	oldParentDepth := len(oldInfo.Items)
	levelDifference := newParentDepth - oldParentDepth
	return levelDifference <= 0
}

// checkSubtreeDepth uses a hybrid DFS+batching approach:
// 1. fetches one page of children for the current folder(s)
// 2. batches all those children into one request to get their children
// 3. continues depth-first (batching still) until max depth or violation
// 4. only fetches more siblings after fully exploring current batch
func checkSubtreeDepth(ctx context.Context, searcher resourcepb.ResourceIndexClient, namespace string, folderUID string, remainingDepth int, maxDepth int) error {
	if remainingDepth <= 0 {
		return nil
	}

	// Start with the folder being moved
	return checkSubtreeDepthBatched(ctx, searcher, namespace, []string{folderUID}, remainingDepth, maxDepth)
}

// checkSubtreeDepthBatched checks depth for a batch of folders at the same level
func checkSubtreeDepthBatched(ctx context.Context, searcher resourcepb.ResourceIndexClient, namespace string, parentUIDs []string, remainingDepth int, maxDepth int) error {
	if remainingDepth <= 0 || len(parentUIDs) == 0 {
		return nil
	}

	const pageSize int64 = 1000
	var offset int64
	totalPages := 0
	hasMore := true

	// Using an upper limit to ensure no infinite loops can happen
	for hasMore && totalPages < 1000 {
		totalPages++

		var err error
		var children []string
		children, hasMore, err = getChildrenBatch(ctx, searcher, namespace, parentUIDs, pageSize, offset)
		if err != nil {
			return err
		}

		if len(children) == 0 {
			return nil
		}

		// if we are at the last allowed depth and children exist, we will hit the max
		if remainingDepth == 1 {
			return folder.ErrMaximumDepthReached.Errorf("maximum folder depth %d would be exceeded after move", maxDepth)
		}

		if err := checkSubtreeDepthBatched(ctx, searcher, namespace, children, remainingDepth-1, maxDepth); err != nil {
			return err
		}

		if !hasMore {
			return nil
		}

		offset += pageSize
	}

	return nil
}

// getChildrenBatch fetches children for multiple parents
func getChildrenBatch(ctx context.Context, searcher resourcepb.ResourceIndexClient, namespace string, parentUIDs []string, limit int64, offset int64) ([]string, bool, error) {
	if len(parentUIDs) == 0 {
		return nil, false, nil
	}

	resp, err := searcher.Search(ctx, &resourcepb.ResourceSearchRequest{
		Options: &resourcepb.ListOptions{
			Key: &resourcepb.ResourceKey{
				Namespace: namespace,
				Group:     folders.FolderResourceInfo.GroupVersionResource().Group,
				Resource:  folders.FolderResourceInfo.GroupVersionResource().Resource,
			},
			Fields: []*resourcepb.Requirement{{
				Key:      resource.SEARCH_FIELD_FOLDER,
				Operator: string(selection.In),
				Values:   parentUIDs,
			}},
		},
		Fields:       []string{resource.SEARCH_FIELD_NAME},
		Limit:        limit,
		Offset:       offset,
		ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
	})
	if err := resource.StatusErrorFromGRPC(err); err != nil {
		backendLogger.FromContext(ctx).Error("Failed to search folders", "operation", "subtreeSearch", "namespace", namespace, "parents", parentUIDs, "error", err)
		public := backendStatusError(err)
		return nil, false, &public
	}

	rows, err := decodeSearchRows(resp)
	if err != nil {
		return nil, false, sanitizedBackendError(ctx, "subtreeSearchDecode", fmt.Errorf("failed to decode folder search results: %w", err))
	}
	if len(rows) == 0 {
		return nil, false, nil
	}

	children := make([]string, 0, len(rows))
	for _, row := range rows {
		children = append(children, row.key.Name)
	}

	hasMore := offset+int64(len(rows)) < resp.TotalHits
	return children, hasMore, nil
}

// newClaimLookup returns a function reporting whether any claim targets one of the given folder UIDs,
// along with the context to call it with: claims are listed as the service identity. The function is nil
// when there is no client to ask, which means no claims. A missing group makes the function return an
// error that isResourceMissing recognizes.
func newClaimLookup(ctx context.Context, namespace string, claimClient resourceClientFunc) (context.Context, func(uids []string) (bool, error), error) {
	if claimClient == nil {
		return ctx, nil, nil
	}
	svc, err := claimClient(ctx)
	if err != nil {
		return ctx, nil, sanitizedBackendError(ctx, "externalResourceClaimClient", err)
	}
	if svc == nil {
		return ctx, nil, nil
	}
	ns, err := authlib.ParseNamespace(namespace)
	if err != nil {
		return ctx, nil, err
	}
	ctx = identity.WithServiceIdentityContext(ctx, ns.OrgID)
	client := (*svc).Namespace(namespace)

	return ctx, func(uids []string) (bool, error) {
		// Folder UIDs may start or end with '-' or '_', which label values can't, so no claim can
		// target those folders.
		uids = slices.DeleteFunc(slices.Clone(uids), func(uid string) bool {
			return len(validation.IsValidLabelValue(uid)) > 0
		})
		for batch := range slices.Chunk(uids, claimSelectorBatchSize) {
			req, err := labels.NewRequirement(externalResourceFolderLabel, selection.In, batch)
			if err != nil {
				return false, err
			}
			list, err := client.List(ctx, metav1.ListOptions{LabelSelector: labels.NewSelector().Add(*req).String(), Limit: 1})
			if err != nil {
				return false, err
			}
			if len(list.Items) > 0 {
				return true, nil
			}
		}
		return false, nil
	}, nil
}

// countExternalResources counts the external resource links in the given folders. Without the plugin
// the index is empty and the count is 0.
func countExternalResources(ctx context.Context, searcher resourcepb.ResourceIndexClient, namespace string, uids []string) (int64, error) {
	var count int64
	for batch := range slices.Chunk(uids, claimSelectorBatchSize) {
		resp, err := searcher.GetStats(ctx, &resourcepb.ResourceStatsRequest{
			Namespace: namespace,
			Kinds:     []string{externalResourceGVR.Group + "/" + externalResourceGVR.Resource},
			Folder:    batch,
		})
		if err != nil {
			return 0, err
		}
		for _, st := range resp.GetStats() {
			if st.Group == externalResourceGVR.Group && st.Resource == externalResourceGVR.Resource {
				count += st.Count
			}
		}
	}
	return count, nil
}

// CheckExternalResourcesInFolders refuses a folder delete while a claim targets one of the folders, or
// while one of them holds external resource links, before anything in the folders is deleted. It's for
// delete paths that remove a folder's contents before the folders themselves, which the folder API's
// delete checks would otherwise refuse too late. Both are no-ops without the external resource plugin.
func CheckExternalResourcesInFolders(ctx context.Context, namespace string, folderUIDs []string, searcher resourcepb.ResourceIndexClient, claimClient func(context.Context) (*dynamic.NamespaceableResourceInterface, error)) error {
	// Counts and claims are read as the service identity: the requester may not see every folder
	// or link in the subtree.
	ns, err := authlib.ParseNamespace(namespace)
	if err != nil {
		return err
	}
	ctx = identity.WithServiceIdentityContext(ctx, ns.OrgID)
	ctx, hasClaims, err := newClaimLookup(ctx, namespace, claimClient)
	if err != nil {
		return err
	}
	if hasClaims != nil {
		found, err := hasClaims(folderUIDs)
		if err != nil && !isResourceMissing(err) {
			return sanitizedBackendError(ctx, "externalResourceClaimLookup", err)
		}
		if found {
			return errFolderHasPendingExternalResources
		}
	}
	if searcher == nil {
		return nil
	}
	count, err := countExternalResources(ctx, searcher, namespace, folderUIDs)
	if err != nil {
		return countFailedError(err, true)
	}
	if count > 0 {
		return folder.ErrFolderNotEmpty.Errorf("folder is not empty, contains %d %s", count, externalResourceGVR.Resource)
	}
	return nil
}

// checkPendingExternalResources refuses the delete while a claim targets the folder or any of its
// descendants: the claim's link would otherwise be activated into a deleted folder. It runs as the
// service identity, because users can't list claims and may not see every descendant folder.
func checkPendingExternalResources(ctx context.Context, f *folders.Folder, searcher resourcepb.ResourceIndexClient, claimClient resourceClientFunc) error {
	ctx, hasClaims, err := newClaimLookup(ctx, f.Namespace, claimClient)
	if err != nil || hasClaims == nil {
		return err
	}

	// Walk the tree a level at a time. The folder itself goes first, so a missing group returns before
	// any descendant is searched, unless the folder's UID can't be a label value and nothing was listed.
	return walkFolderSubtree(ctx, searcher, f.Namespace, f.Name, func(level []string) error {
		found, err := hasClaims(level)
		if isResourceMissing(err) {
			return errStopWalk
		}
		if err != nil {
			return sanitizedBackendError(ctx, "externalResourceClaimLookup", err)
		}
		if found {
			return errFolderHasPendingExternalResources
		}
		return nil
	})
}

// maxFolderTreeDepth is the deepest folder nesting Grafana allows (the hard ceiling of
// folder.max_nested_folder_depth), counting levels below the root of a walk.
const maxFolderTreeDepth = 7

var errStopWalk = errors.New("stop walking the folder tree")

// walkFolderSubtree calls visit with the root and then each level of its descendants, one level at a
// time. A folder is visited once, so a search index that is briefly stale after moves and shows a
// folder under its own descendant can't make the walk circle. A tree deeper than the folder nesting
// limit is an error rather than an endless walk. visit may return errStopWalk to end the walk early
// without an error; any other error ends it and is returned.
func walkFolderSubtree(ctx context.Context, searcher resourcepb.ResourceIndexClient, namespace, root string, visit func(level []string) error) error {
	visited := map[string]struct{}{root: {}}
	level := []string{root}
	for depth := 0; len(level) > 0; depth++ {
		if err := visit(level); err != nil {
			if errors.Is(err, errStopWalk) {
				return nil
			}
			return err
		}
		var next []string
		for batch := range slices.Chunk(level, claimSelectorBatchSize) {
			var offset int64
			for {
				children, more, err := getChildrenBatch(ctx, searcher, namespace, batch, childFolderPageSize, offset)
				if err != nil {
					return err
				}
				for _, child := range children {
					if _, seen := visited[child]; !seen {
						visited[child] = struct{}{}
						next = append(next, child)
					}
				}
				if !more {
					break
				}
				offset += int64(len(children))
			}
		}
		if depth >= maxFolderTreeDepth && len(next) > 0 {
			return sanitizedBackendError(ctx, "folderTreeTooDeep", fmt.Errorf("folder tree below %q is deeper than %d levels", root, maxFolderTreeDepth))
		}
		level = next
	}
	return nil
}

// checkNoExternalResourcesInSubtree refuses while the folder or any descendant holds external resource
// links. Without the plugin the index is empty and the count is 0.
func checkNoExternalResourcesInSubtree(ctx context.Context, f *folders.Folder, searcher resourcepb.ResourceIndexClient, metrics *deleteCheckMetrics) error {
	var count int64
	err := walkFolderSubtree(ctx, searcher, f.Namespace, f.Name, func(level []string) error {
		n, err := countExternalResources(ctx, searcher, f.Namespace, level)
		count += n
		if err != nil {
			return err
		}
		if count > 0 {
			return errStopWalk
		}
		return nil
	})
	if err != nil {
		_ = tracing.Error(trace.SpanFromContext(ctx), err)
		logging.FromContext(ctx).Error("Could not count external resources in the folder subtree", "namespace", f.Namespace, "folder", f.Name, "error", err)
		if isCanceled(err) {
			metrics.record(deleteCheckRefusedCountCanceled, blockingKindNone)
		} else {
			metrics.record(deleteCheckRefusedCountFailed, blockingKindNone)
		}
		return countFailedError(err, true)
	}
	if count > 0 {
		metrics.record(deleteCheckRefusedNotEmpty, externalResourceGVR.Resource)
		return folder.ErrFolderNotEmpty.Errorf("folder is not empty, contains %d %s", count, externalResourceGVR.Resource)
	}
	return nil
}

func validateOnDelete(ctx context.Context,
	f *folders.Folder,
	searcher resourcepb.ResourceIndexClient,
	claimClient resourceClientFunc,
	deleteOptions *metav1.DeleteOptions,
	cascadeDeleteEnabled bool,
	metrics *deleteCheckMetrics,
) error {
	// Checked before the force bypass: a forced delete would cascade the folder away while a claim's
	// link is still waiting to be created in it.
	if err := checkPendingExternalResources(ctx, f, searcher, claimClient); err != nil {
		switch {
		case errors.Is(err, errFolderHasPendingExternalResources):
			metrics.record(deleteCheckRefusedNotEmpty, externalResourceClaimGVR.Resource)
		case isCanceled(err):
			metrics.record(deleteCheckRefusedCountCanceled, blockingKindNone)
		default:
			_ = tracing.Error(trace.SpanFromContext(ctx), err)
			metrics.record(deleteCheckRefusedCountFailed, blockingKindNone)
		}
		return err
	}

	// Non-empty folder delete is opt-in via gracePeriodSeconds=0 when kubernetesFolderCascadeDelete
	// is enabled (same pattern as dashboard delete validation). This only bypasses the empty-folder
	// check; the cascade in Delete then removes the subtree. A folder carrying the cascade finalizer
	// takes the same opt-in regardless of that flag, since the cascade controller removes its
	// subtree; keying on the finalizer rather than a flag keeps folders without it from being deleted
	// around their contents.
	finalizer := hasCascadeFinalizerOnDelete(ctx, f)
	if (cascadeDeleteEnabled || finalizer) && forceDeleteFromDeleteOptions(deleteOptions) {
		// The cascade controller doesn't delete links, so handing it a subtree that holds some would
		// orphan them. The synchronous cascade deletes them itself.
		if finalizer {
			if err := checkNoExternalResourcesInSubtree(ctx, f, searcher, metrics); err != nil {
				return err
			}
		}
		msg := "folder force-delete bypassing empty check; its subtree (child folders and dashboards) will be cascade-deleted, along with alert rules and library elements when running in-process (monolith)"
		if finalizer {
			// Delete hands these folders to the cascade controller, which removes only child folders and
			// dashboards.
			msg = "folder force-delete bypassing empty check; its child folders and dashboards will be deleted by the cascade controller"
		}
		logging.FromContext(ctx).Warn(msg, "folder", f.Name, "namespace", f.Namespace)
		metrics.record(deleteCheckBypassedForce, blockingKindNone)
		return nil
	}

	resp, err := searcher.GetStats(ctx, &resourcepb.ResourceStatsRequest{Namespace: f.Namespace, Kinds: countedKinds, Folder: []string{f.Name}})
	rawErr, publicErr := countStatsErrors(err, true)
	if rawErr == nil && resp.GetStats() == nil {
		rawErr = errors.New("count response did not include stats")
		publicErr = countFailedError(rawErr, true)
	}
	if rawErr != nil {
		_ = tracing.Error(trace.SpanFromContext(ctx), rawErr)
		logging.FromContext(ctx).Error("Could not verify if folder is empty", "namespace", f.Namespace, "folder", f.Name, "error", rawErr)
		outcome := deleteCheckRefusedCountFailed
		if isCanceled(rawErr) {
			outcome = deleteCheckRefusedCountCanceled // a caller disconnect, not a backend failure
		}
		metrics.record(outcome, blockingKindNone)
		return publicErr
	}

	allowedResourceTypes := []string{"alertrules", "recordingrules", "dashboards", "library_elements", "librarypanels", "folders", "variables", externalResourceGVR.Resource}

	// Sorted so the refusal and its blocking_kind label don't depend on the response order.
	stats := slices.Clone(resp.GetStats())
	slices.SortFunc(stats, func(a, b *resourcepb.ResourceStatsResponse_Stats) int {
		return cmp.Or(cmp.Compare(a.Resource, b.Resource), cmp.Compare(a.Group, b.Group))
	})
	// A sql-fallback entry means legacy is authoritative for that resource; unified then only holds
	// a dual-write copy that can outlive its legacy row.
	legacyLibraryPanels := slices.ContainsFunc(stats, func(s *resourcepb.ResourceStatsResponse_Stats) bool {
		return s.Group == "sql-fallback" && s.Resource == "library_elements"
	})
	for _, v := range stats {
		if legacyLibraryPanels && v.Resource == "librarypanels" {
			continue
		}
		if slices.Contains(allowedResourceTypes, v.Resource) && v.Count > 0 {
			metrics.record(deleteCheckRefusedNotEmpty, v.Resource)
			return folder.ErrFolderNotEmpty.Errorf("folder is not empty, contains %d %s", v.Count, v.Resource)
		}
	}
	metrics.record(deleteCheckAllowed, blockingKindNone)
	return nil
}
