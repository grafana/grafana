package export

import (
	"context"
	"errors"
	"fmt"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/dynamic"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
	"github.com/grafana/grafana/pkg/services/folder"
)

// ExportFolders will load the full folder tree into memory and update the repositoryResources tree
func ExportFolders(ctx context.Context, options provisioning.ExportJobOptions, folderClient dynamic.ResourceInterface, repositoryResources resources.RepositoryResources, progress jobs.JobProgressRecorder) error {
	// Load and write all folders
	// FIXME: we load the entire tree in memory
	progress.SetMessage(ctx, "read folder tree from API server")

	tree := resources.NewEmptyFolderTree()
	if err := resources.ForEach(ctx, folderClient, func(item *unstructured.Unstructured) error {
		if tree.Count() >= resources.MaxNumberOfFolders {
			return errors.New("too many folders")
		}
		meta, err := utils.MetaAccessor(item)
		if err != nil {
			return fmt.Errorf("extract meta accessor: %w", err)
		}

		_, managed := meta.GetManagerProperties()
		// Skip if already managed by any manager (repository, file provisioning, etc.).
		// Classic shim kinds are managed without an identity, so rely on the managed flag.
		// Hack: App-generated folders that do not set the managedBy property (e.g. the SLO app) are excluded the same way. Should set these properties in the
		// apps themselves
		if managed || isAppGeneratedResource(item.GetName()) {
			return nil
		}

		return tree.AddUnstructured(item)
	}); err != nil {
		return fmt.Errorf("load folder tree: %w", err)
	}

	progress.SetMessage(ctx, "write folders to repository")
	if err := writeFolderTree(ctx, options, repositoryResources, tree, progress, nil); err != nil {
		return fmt.Errorf("write folders to repository: %w", err)
	}

	return nil
}

// writeFolderTree replicates every folder in tree to the repository, recording
// each folder as a job result. It is shared by the full-tree and selective export
func writeFolderTree(ctx context.Context, options provisioning.ExportJobOptions, repositoryResources resources.RepositoryResources, tree resources.FolderTree, progress jobs.JobProgressRecorder, detachedFolderUIDs sets.Set[string]) error {
	if err := checkFolderPathCollisions(ctx, tree, detachedFolderUIDs); err != nil {
		return err
	}

	return repositoryResources.EnsureFolderTreeExists(ctx, tree, resources.EnsureFolderTreeExistsOptions{
		Ref:                  options.Branch,
		Path:                 options.Path,
		GenerateNewFolderIDs: options.GenerateNewFolderIDs,
		OnFolder: func(folder resources.Folder, created bool, startedAt time.Time, err error) error {
			resultBuilder := jobs.NewFolderResult(folder.Path).WithName(folder.ID).WithAction(repository.FileActionCreated).WithStartTime(startedAt)

			// A folder that failed to write must keep a non-ignored action: the
			// recorder discards errors on FileActionIgnored results, so labelling
			// a failure as ignored would let a broken export (e.g. an invalid
			// folder path) drop the error and report the job as a success.
			switch {
			case err != nil:
				resultBuilder.WithError(fmt.Errorf("creating folder %s at path %s: %w", folder.ID, folder.Path, err))
			case !created:
				resultBuilder.WithAction(repository.FileActionIgnored).WithReason(provisioning.ReasonAlreadyInRepository)
			}
			progress.Record(ctx, resultBuilder.Build())

			return progress.TooManyErrors()
		},
	})
}

// checkFolderPathCollisions fails the export when two distinct folders normalize
// to the same repository path. SanitizeSegment can map different titles under the
// same parent onto one segment (for example "» Reports" and "Reports", or "A&B"
// and "AB"). Writing both would let the second folder be treated as already
// present — its _folder.json skipped or overwriting the first — while dashboards
// still land under the shared path, so one folder's on-disk metadata would
// silently represent the wrong UID/title. Refuse loudly instead, naming both
// folders so the user can rename one.
//
// A folder in detachedFolderUIDs is written at the top of the repository, so it can share
// a path with a folder that sat below another parent before. The error says so.
func checkFolderPathCollisions(ctx context.Context, tree resources.FolderTree, detachedFolderUIDs sets.Set[string]) error {
	folderByPath := make(map[string]resources.Folder)
	return tree.Walk(ctx, func(_ context.Context, folder resources.Folder, _ string) error {
		if prev, dup := folderByPath[folder.Path]; dup && prev.ID != folder.ID {
			prevDetached := detachedFolderUIDs.Has(prev.ID)
			detachedNow := detachedFolderUIDs.Has(folder.ID)
			hint := "rename one so their normalized paths differ"
			if prevDetached || detachedNow {
				hint = "a selected folder is written at the top of the repository; select only one of them, or rename one"
			}
			return fmt.Errorf("folders %q (%s) and %q (%s) both export to path %q; %s",
				prev.Title, prev.ID, folder.Title, folder.ID, folder.Path, hint)
		}
		folderByPath[folder.Path] = folder
		return nil
	})
}

// exportFolderAncestry writes only the folders needed to place the selectively
// exported resources, instead of dragging in the entire instance folder tree.
// For every folder UID in folderUIDs it walks up to the root via the folder
// API, collecting each ancestor so the full nested path can be reconstructed,
// then writes that limited tree. A folder that was not explicitly requested is
// generated here purely so its child resources resolve to a valid path.
//
// The walk stops at a folder in detachedFolderUIDs. That folder is written at the top of
// the repository, without its ancestors.
func exportFolderAncestry(ctx context.Context, options provisioning.ExportJobOptions, folderClient dynamic.ResourceInterface, repositoryResources resources.RepositoryResources, progress jobs.JobProgressRecorder, folderUIDs []string, subfolders []resources.Folder, detachedFolderUIDs sets.Set[string]) error {
	if len(folderUIDs) == 0 {
		return nil
	}

	progress.SetMessage(ctx, "export folders for selected resources")

	tree := resources.NewEmptyFolderTree()
	// seenFolderUIDs guards against re-fetching ancestors shared by multiple resources.
	seenFolderUIDs := sets.New[string]()
	for _, uid := range folderUIDs {
		if err := collectFolderAncestry(ctx, uid, folderClient, tree, seenFolderUIDs, detachedFolderUIDs); err != nil {
			return err
		}
	}

	// The listing already holds these folders, so no API call is needed.
	for _, f := range subfolders {
		tree.Add(f, f.ParentID)
	}

	return writeFolderTree(ctx, options, repositoryResources, tree, progress, detachedFolderUIDs)
}

// subfolderListing is the result of listSubfolders.
type subfolderListing struct {
	// descendants holds every folder below a named folder, including a named folder
	// that sits below another named folder.
	descendants []resources.Folder
	// detachedFolderUIDs holds the named folders that have no named folder above
	// them. The export writes each at the top of the repository, without its ancestors.
	detachedFolderUIDs sets.Set[string]
	// managedNamedFolderUIDs holds the named folders that another manager owns or
	// another app generated. The export reports an error for each.
	managedNamedFolderUIDs sets.Set[string]
	// managedSubfolderOwnerByUID maps each subfolder that is below a named folder and
	// owned the same way to its owner. The caller did not name it, so the export
	// reports a warning.
	// Ex. key = this-is-my-folder-uid, val = terraform - indicating
	// this folder is managed by terraform
	managedSubfolderOwnerByUID map[string]string
}

// listSubfolders lists every folder below the named folders, at any depth.
// It lists the folder API once and walks the parent links in memory, so the
// cost does not grow with the number of named folders.
// Example, when the caller names FolderA, FolderC and FolderF:
//
//	FolderA                <- named
//	  FolderB
//	    FolderC            <- named, below FolderA
//	  FolderD              <- owned by another manager
//	    FolderE
//	FolderF                <- named, owned by another manager
//
//	descendants:                FolderB, FolderC (both are below FolderA)
//	detachedFolderUIDs:         FolderA (no named folder above it)
//	managedNamedFolderUIDs:     FolderF
//	managedSubfolderOwnerByUID: FolderD (FolderE is below it and is not listed)
//
// A detached folder is written at the top of the repository. A named folder that
// is a descendant, such as FolderC, keeps its parent.
//
// The walk does not enter a folder that another manager owns, or that another
// app generated. Everything below such a folder belongs to its owner, so it must
// not be written into this repository. This also applies to a named folder.
func listSubfolders(ctx context.Context, folderClient dynamic.ResourceInterface, namedFolderUIDs sets.Set[string]) (subfolderListing, error) {
	// FIXME: we load the UID and title of every folder in the instance into
	// memory. A folder only points to its parent, and the list call cannot filter
	// by parent. The folders "children" subresource could replace this list. It
	// returns no manager information, and it reads from the search index.
	childrenByParentUID := make(map[string][]resources.Folder)
	ownerByUID := make(map[string]string)
	err := resources.ForEach(ctx, folderClient, func(item *unstructured.Unstructured) error {
		meta, err := utils.MetaAccessor(item)
		if err != nil {
			return fmt.Errorf("extract meta accessor for folder %q: %w", item.GetName(), err)
		}
		if manager, managed := meta.GetManagerProperties(); managed {
			ownerByUID[item.GetName()] = string(manager.Kind)
		} else if isAppGeneratedResource(item.GetName()) {
			ownerByUID[item.GetName()] = "another app"
		}
		parent := meta.GetFolder()
		childrenByParentUID[parent] = append(childrenByParentUID[parent], resources.Folder{
			ID:       item.GetName(),
			Title:    meta.FindTitle(item.GetName()),
			ParentID: parent,
		})
		return nil
	})
	if err != nil {
		return subfolderListing{}, fmt.Errorf("list folders: %w", err)
	}

	listing := subfolderListing{
		managedNamedFolderUIDs:     sets.New[string](),
		managedSubfolderOwnerByUID: make(map[string]string),
	}
	visitedUIDs := sets.New[string]()
	queue := make([]string, 0, len(namedFolderUIDs))
	for uid := range namedFolderUIDs {
		if _, ok := ownerByUID[uid]; ok {
			listing.managedNamedFolderUIDs.Insert(uid)
			continue
		}
		visitedUIDs.Insert(uid)
		queue = append(queue, uid)
	}
	for len(queue) > 0 {
		uid := queue[0]
		queue = queue[1:]
		for _, child := range childrenByParentUID[uid] {
			if owner, ok := ownerByUID[child.ID]; ok {
				// A named folder below another named folder is already in managedNamedFolderUIDs.
				if !namedFolderUIDs.Has(child.ID) {
					listing.managedSubfolderOwnerByUID[child.ID] = owner
				}
				continue
			}
			if visitedUIDs.Has(child.ID) {
				// A named folder below another named folder. It is already queued.
				if namedFolderUIDs.Has(child.ID) {
					listing.descendants = append(listing.descendants, child)
				}
				continue
			}
			visitedUIDs.Insert(child.ID)
			listing.descendants = append(listing.descendants, child)
			queue = append(queue, child.ID)
		}
	}

	// The limit applies to the selected folders only, not to the whole instance.
	if visitedUIDs.Len() > resources.MaxNumberOfFolders {
		return subfolderListing{}, fmt.Errorf("the selected folders contain %d folders, but at most %d folders can be exported", visitedUIDs.Len(), resources.MaxNumberOfFolders)
	}

	descendantUIDs := sets.New[string]()
	for _, d := range listing.descendants {
		descendantUIDs.Insert(d.ID)
	}
	listing.detachedFolderUIDs = namedFolderUIDs.Difference(descendantUIDs).Difference(listing.managedNamedFolderUIDs)
	return listing, nil
}

// collectFolderAncestry adds the folder identified by folderUID and its
// ancestors to tree by walking the parent chain through the folder API. The
// chain must be present so the tree can derive each folder's path from the
// titles of its ancestors. Folders already in seenFolderUIDs (and therefore already in
// the tree with their own ancestry) are skipped.
//
// The walk stops at the first folder already owned by a manager (repository,
// file provisioning, etc.): such a folder must not be re-written into this
// repository, since it may be owned elsewhere. This mirrors the full
// ExportFolders pass, which skips folders with a manager identity. Ancestors
// above a managed boundary are intentionally not collected — the path then
// roots at the highest unmanaged folder, exactly as the full export resolves it.
//
// The walk also stops at a folder in detachedFolderUIDs. That folder is added with no
// parent, so its path starts at the top of the repository. On sync, the parent
// of a folder follows its repository path. Writing the ancestors would keep the
// folder under its old parent, and the caller did not select those ancestors.
func collectFolderAncestry(ctx context.Context, folderUID string, folderClient dynamic.ResourceInterface, tree resources.FolderTree, seenFolderUIDs sets.Set[string], detachedFolderUIDs sets.Set[string]) error {
	current := folderUID
	// Unified storage now stamps the root parent as "general" instead of "";
	// stop the walk at either sentinel so we don't try to fetch a non-existent
	// "general" folder object.
	for !folder.IsRootFolderUID(current) {
		if seenFolderUIDs.Has(current) {
			return nil
		}
		if tree.Count() >= resources.MaxNumberOfFolders {
			return errors.New("too many folders")
		}

		obj, err := folderClient.Get(ctx, current, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("get folder %q: %w", current, err)
		}

		meta, err := utils.MetaAccessor(obj)
		if err != nil {
			return fmt.Errorf("extract meta accessor for folder %q: %w", current, err)
		}
		seenFolderUIDs.Insert(current)

		if _, managed := meta.GetManagerProperties(); managed || isAppGeneratedResource(current) {
			return nil
		}

		if detachedFolderUIDs.Has(current) {
			tree.Add(resources.Folder{Title: meta.FindTitle(current), ID: current}, "")
			return nil
		}

		if err := tree.AddUnstructured(obj); err != nil {
			return fmt.Errorf("add folder %q to tree: %w", current, err)
		}
		current = meta.GetFolder()
	}

	return nil
}
