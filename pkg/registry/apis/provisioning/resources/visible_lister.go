package resources

import (
	"context"
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/selection"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// VisibleResourceLister lists what one repository manages that the caller of ctx may read.
type VisibleResourceLister interface {
	ListVisible(ctx context.Context, namespace, repository string, opts ListOptions) (*provisioning.ResourceList, error)
}

// visibleKinds are the kinds whose search results unified storage authorizes row by row as the
// caller. It lets the rows of other kinds through, so listing those would show what the caller
// may not read.
var visibleKinds = []schema.GroupResource{FolderResource.GroupResource(), DashboardResource.GroupResource()}

// visibleSearchPageSize is the largest page every search backend serves. A variable so tests can
// page over a handful of rows.
var visibleSearchPageSize int64 = 1000

// ListVisible implements VisibleResourceLister. It searches with ctx, so ctx must carry the
// caller rather than a service identity: storage drops only the rows that identity cannot read.
func (o *ResourceListerFromSearch) ListVisible(ctx context.Context, namespace, repository string, opts ListOptions) (*provisioning.ResourceList, error) {
	page, err := newResourcePage(opts)
	if err != nil {
		return nil, err
	}

	// Empty rather than nil, so a caller who sees nothing gets [] like the whole list would.
	items := []provisioning.ResourceListItem{}
	// shortcut: every page searches and authorizes all of the repository's dashboards and folders, as
	// List reads all it manages; resume name-ordered searches from the continue key if a caller pages
	// this branch with small limits.
	for _, gr := range visibleKinds {
		found, err := o.searchManaged(ctx, namespace, repository, gr)
		if err != nil {
			return nil, err
		}
		items = append(items, found...)
	}
	return page.of(items), nil
}

// searchManaged pages through what repository manages of one kind with the cursor of the last row,
// so storage does not authorize the earlier rows again for every page.
func (o *ResourceListerFromSearch) searchManaged(ctx context.Context, namespace, repository string, gr schema.GroupResource) ([]provisioning.ResourceListItem, error) {
	var items []provisioning.ResourceListItem
	var cursor []string
	for {
		rsp, err := o.store.Search(ctx, &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{
				Key: &resourcepb.ResourceKey{Namespace: namespace, Group: gr.Group, Resource: gr.Resource},
				Fields: []*resourcepb.Requirement{
					{Key: resource.SEARCH_FIELD_MANAGER_KIND, Operator: string(selection.Equals), Values: []string{string(utils.ManagerKindRepo)}},
					{Key: resource.SEARCH_FIELD_MANAGER_ID, Operator: string(selection.Equals), Values: []string{repository}},
				},
			},
			Fields: []string{
				resource.SEARCH_FIELD_TITLE, resource.SEARCH_FIELD_FOLDER,
				resource.SEARCH_FIELD_SOURCE_PATH, resource.SEARCH_FIELD_SOURCE_CHECKSUM, resource.SEARCH_FIELD_SOURCE_TIME,
			},
			Limit:        visibleSearchPageSize,
			SearchAfter:  cursor,
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		})
		if err != nil {
			return nil, err
		}
		if rsp.GetResultFormat() != resourcepb.ResourceSearchRequest_FIELD_VALUES {
			return nil, fmt.Errorf("search %s: unsupported result format %s", gr, rsp.GetResultFormat())
		}

		for _, row := range rsp.GetRows() {
			item, ok, err := visibleItem(rsp.GetFields(), row, gr)
			if err != nil {
				return nil, fmt.Errorf("search %s: %w", gr, err)
			}
			if ok {
				items = append(items, item)
			}
		}

		// Only a full page can be followed by another one.
		if int64(len(rsp.GetRows())) < visibleSearchPageSize {
			return items, nil
		}
		next := rsp.GetRows()[len(rsp.GetRows())-1].GetSortFields()
		// Without a cursor that moves, the next request would repeat this page forever.
		if len(next) == 0 || slices.Equal(next, cursor) {
			return nil, fmt.Errorf("search %s: page did not move past cursor %v", gr, cursor)
		}
		cursor = next
	}
}

// visibleItem builds the list item for one search row. It returns false for a row that cannot be
// linked to a file: only the repository's root folder has no path.
func visibleItem(fields []*resourcepb.ResourceSearchField, row *resourcepb.ResourceSearchRow, gr schema.GroupResource) (provisioning.ResourceListItem, bool, error) {
	if row.GetKey().GetName() == "" {
		return provisioning.ResourceListItem{}, false, fmt.Errorf("row without a name")
	}
	values, err := resource.DecodeSearchValues(fields, row)
	if err != nil {
		return provisioning.ResourceListItem{}, false, err
	}

	item := provisioning.ResourceListItem{Group: gr.Group, Resource: gr.Resource, Name: row.GetKey().GetName()}
	item.Path, _ = values[resource.SEARCH_FIELD_SOURCE_PATH].(string)
	item.Title, _ = values[resource.SEARCH_FIELD_TITLE].(string)
	item.Folder, _ = values[resource.SEARCH_FIELD_FOLDER].(string)
	item.Hash, _ = values[resource.SEARCH_FIELD_SOURCE_CHECKSUM].(string)
	item.Time, _ = values[resource.SEARCH_FIELD_SOURCE_TIME].(int64)
	if item.Path == "" && gr != FolderResource.GroupResource() {
		return item, false, nil
	}
	return item, true, nil
}
