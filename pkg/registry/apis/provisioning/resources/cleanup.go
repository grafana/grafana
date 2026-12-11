package resources

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"

	folders "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1beta1"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	foldermodel "github.com/grafana/grafana/pkg/services/folder"
)

// GetReleasePatch returns a JSON Merge Patch (RFC 7396) that clears the ownership
// annotations from a managed resource, effectively releasing it.
// A merge patch ignores keys that are already gone, so a retry or a second worker
// can send it again. A JSON Patch "remove" fails when any key is missing.
func GetReleasePatch() ([]byte, error) {
	return json.Marshal(map[string]any{
		"metadata": map[string]any{
			"annotations": map[string]any{
				utils.AnnoKeyManagerKind:     nil,
				utils.AnnoKeyManagerIdentity: nil,
				utils.AnnoKeySourcePath:      nil,
				utils.AnnoKeySourceChecksum:  nil,
			},
		},
	})
}

// ReleaseResource removes the ownership annotations from a managed resource.
func ReleaseResource(ctx context.Context, client dynamic.ResourceInterface, name string) error {
	patch, err := GetReleasePatch()
	if err != nil {
		return fmt.Errorf("get release patch: %w", err)
	}

	_, err = client.Patch(ctx, name, types.MergePatchType, patch, metav1.PatchOptions{})
	return err
}

// SortResourceListForRelease orders items top-down by depth so that parent
// resources are unmanaged before their children. At equal depth, folders are
// ordered before other resources so a folder is released before anything it
// contains at the same level.
//
// Example result for a repo with nested folders and dashboards:
//
//	folderA/                          (depth 1, folder)
//	root-dashboard.json               (depth 1, resource)
//	folderA/subfolderB/               (depth 2, folder)
//	folderA/dashboard.json            (depth 2, resource)
//	folderA/subfolderB/dashboard.json (depth 3, resource)
func SortResourceListForRelease(list *provisioning.ResourceList) {
	sort.SliceStable(list.Items, func(i, j int) bool {
		depthI := releaseDepth(list.Items[i].Path)
		depthJ := releaseDepth(list.Items[j].Path)
		if depthI != depthJ {
			return depthI < depthJ
		}

		isFolderI := list.Items[i].Group == folders.GroupVersion.Group
		isFolderJ := list.Items[j].Group == folders.GroupVersion.Group
		if isFolderI != isFolderJ {
			return isFolderI
		}

		return false
	})
}

// releaseDepth counts the segments of a repository path. The repository root ("") is
// depth 0 so a sync-target root folder is released before the folders inside it.
func releaseDepth(p string) int {
	p = strings.Trim(p, "/")
	if p == "" {
		return 0
	}
	return strings.Count(p, "/") + 1
}

// SplitItems separates a resource list into folder items and non-folder items,
// preserving the order within each group.
func SplitItems(items *provisioning.ResourceList) (folderItems, resourceItems []*provisioning.ResourceListItem) {
	for i := range items.Items {
		if items.Items[i].Group == folders.GroupVersion.Group {
			folderItems = append(folderItems, &items.Items[i])
		} else {
			resourceItems = append(resourceItems, &items.Items[i])
		}
	}
	return folderItems, resourceItems
}

// SortResourceListForDeletion sorts items so that non-folder resources come
// first (safe to delete in any order) followed by folders sorted deepest-first,
// ensuring child folders are emptied before their parents.
func SortResourceListForDeletion(list *provisioning.ResourceList) {
	sort.SliceStable(list.Items, func(i, j int) bool {
		isFolderI := list.Items[i].Group == folders.GroupVersion.Group
		isFolderJ := list.Items[j].Group == folders.GroupVersion.Group

		if isFolderI != isFolderJ {
			return !isFolderI
		}

		if !isFolderI && !isFolderJ {
			return false
		}

		// Both "" and the "general" sentinel denote root (no parent); treat them
		// alike so root-parented entries sort to the end and their children are
		// deleted first.
		hasFolderI := !foldermodel.IsRootFolderUID(list.Items[i].Folder)
		hasFolderJ := !foldermodel.IsRootFolderUID(list.Items[j].Folder)
		if hasFolderI != hasFolderJ {
			return hasFolderI
		}

		depthI := len(strings.Split(list.Items[i].Path, "/"))
		depthJ := len(strings.Split(list.Items[j].Path, "/"))
		if depthI != depthJ {
			return depthI > depthJ
		}

		return false
	})
}
