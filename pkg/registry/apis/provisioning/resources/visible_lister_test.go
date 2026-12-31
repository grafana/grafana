package resources

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"k8s.io/apimachinery/pkg/runtime/schema"

	authlib "github.com/grafana/authlib/types"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

var (
	visibleFolders    = FolderResource.GroupResource()
	visibleDashboards = DashboardResource.GroupResource()
)

func visibleSearchRequest(gr schema.GroupResource, cursor []string) *resourcepb.ResourceSearchRequest {
	return &resourcepb.ResourceSearchRequest{
		Options: &resourcepb.ListOptions{
			Key: &resourcepb.ResourceKey{Namespace: "default", Group: gr.Group, Resource: gr.Resource},
			Fields: []*resourcepb.Requirement{
				{Key: resource.SEARCH_FIELD_MANAGER_KIND, Operator: "=", Values: []string{"repo"}},
				{Key: resource.SEARCH_FIELD_MANAGER_ID, Operator: "=", Values: []string{"repo"}},
			},
		},
		Fields: []string{
			resource.SEARCH_FIELD_TITLE, resource.SEARCH_FIELD_FOLDER,
			resource.SEARCH_FIELD_SOURCE_PATH, resource.SEARCH_FIELD_SOURCE_CHECKSUM, resource.SEARCH_FIELD_SOURCE_TIME,
		},
		Limit:        visibleSearchPageSize,
		SearchAfter:  cursor,
		ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
	}
}

type visibleRow struct {
	name, title, folder, path, hash string
	time                            int64
}

// visiblePage builds a FIELD_VALUES page whose rows sort by their own name. Like storage, it leaves
// out the source values a row does not have.
func visiblePage(rows ...visibleRow) *resourcepb.ResourceSearchResponse {
	out := make([]*resourcepb.ResourceSearchRow, 0, len(rows))
	for _, r := range rows {
		values := []*resourcepb.ResourceSearchValue{
			{FieldIndex: 0, StringValues: []string{r.title}},
			{FieldIndex: 1, StringValues: []string{r.folder}},
			{FieldIndex: 2, StringValues: []string{r.path}},
		}
		if r.hash != "" {
			values = append(values, &resourcepb.ResourceSearchValue{FieldIndex: 3, StringValues: []string{r.hash}})
		}
		if r.time != 0 {
			values = append(values, &resourcepb.ResourceSearchValue{FieldIndex: 4, Int64Values: []int64{r.time}})
		}
		out = append(out, &resourcepb.ResourceSearchRow{
			Key:        &resourcepb.ResourceKey{Name: r.name},
			Values:     values,
			SortFields: []string{r.name},
		})
	}
	return &resourcepb.ResourceSearchResponse{
		ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		Fields: []*resourcepb.ResourceSearchField{
			{Name: resource.SEARCH_FIELD_TITLE, Type: resourcepb.ResourceSearchField_STRING},
			{Name: resource.SEARCH_FIELD_FOLDER, Type: resourcepb.ResourceSearchField_STRING},
			{Name: resource.SEARCH_FIELD_SOURCE_PATH, Type: resourcepb.ResourceSearchField_STRING},
			{Name: resource.SEARCH_FIELD_SOURCE_CHECKSUM, Type: resourcepb.ResourceSearchField_STRING},
			{Name: resource.SEARCH_FIELD_SOURCE_TIME, Type: resourcepb.ResourceSearchField_INT64},
		},
		Rows: out,
	}
}

func expectVisibleSearch(ctx context.Context, store *resource.MockResourceClient, gr schema.GroupResource, cursor []string, rsp *resourcepb.ResourceSearchResponse) {
	want := visibleSearchRequest(gr, cursor)
	store.EXPECT().Search(ctx, mock.MatchedBy(func(got *resourcepb.ResourceSearchRequest) bool {
		return proto.Equal(want, got)
	})).Return(rsp, nil).Once()
}

func TestListVisible_SearchesEachVisibleKindAsTheCaller(t *testing.T) {
	// The exact ctx is expected: storage drops the rows its identity cannot read.
	ctx := identity.WithRequester(t.Context(), &identity.StaticRequester{Type: authlib.TypeUser, Namespace: "default", UserUID: "viewer"})
	store := resource.NewMockResourceClient(t)
	expectVisibleSearch(ctx, store, visibleFolders, nil, visiblePage(
		visibleRow{name: "repo", title: "Repo"}, // the root folder has no path
		visibleRow{name: "team-uid", title: "Team", folder: "repo", path: "team", hash: "team-hash", time: 100},
	))
	expectVisibleSearch(ctx, store, visibleDashboards, nil, visiblePage(
		visibleRow{name: "cpu", title: "CPU", folder: "team-uid", path: "team/cpu.json", hash: "cpu-hash", time: 200},
		visibleRow{name: "pathless", title: "No file"},
	))

	got, err := NewResourceLister(store, nil, nil).ListVisible(ctx, "default", "repo", ListOptions{})
	require.NoError(t, err)
	require.ElementsMatch(t, []provisioning.ResourceListItem{
		{Group: visibleFolders.Group, Resource: visibleFolders.Resource, Name: "repo", Title: "Repo"},
		{Group: visibleFolders.Group, Resource: visibleFolders.Resource, Name: "team-uid", Title: "Team", Folder: "repo", Path: "team", Hash: "team-hash", Time: 100},
		{Group: visibleDashboards.Group, Resource: visibleDashboards.Resource, Name: "cpu", Title: "CPU", Folder: "team-uid", Path: "team/cpu.json", Hash: "cpu-hash", Time: 200},
	}, got.Items)
}

func TestListVisible_SeeingNothingIsAnEmptyList(t *testing.T) {
	store := resource.NewMockResourceClient(t)
	ctx := t.Context()
	expectVisibleSearch(ctx, store, visibleFolders, nil, visiblePage())
	expectVisibleSearch(ctx, store, visibleDashboards, nil, visiblePage())

	got, err := NewResourceLister(store, nil, nil).ListVisible(ctx, "default", "repo", ListOptions{})
	require.NoError(t, err)
	require.NotNil(t, got.Items, "the list must encode as [] like the whole list does, not null")
	require.Empty(t, got.Items)
}

func TestListVisible_PagesWithTheLastRowCursor(t *testing.T) {
	previous := visibleSearchPageSize
	visibleSearchPageSize = 2
	t.Cleanup(func() { visibleSearchPageSize = previous })

	store := resource.NewMockResourceClient(t)
	ctx := t.Context()
	expectVisibleSearch(ctx, store, visibleFolders, nil, visiblePage(visibleRow{name: "a", path: "a"}, visibleRow{name: "b", path: "b"}))
	expectVisibleSearch(ctx, store, visibleFolders, []string{"b"}, visiblePage(visibleRow{name: "c", path: "c"}))
	expectVisibleSearch(ctx, store, visibleDashboards, nil, visiblePage())

	got, err := NewResourceLister(store, nil, nil).ListVisible(ctx, "default", "repo", ListOptions{})
	require.NoError(t, err)
	names := make([]string, 0, len(got.Items))
	for _, item := range got.Items {
		names = append(names, item.Name)
	}
	require.Equal(t, []string{"a", "b", "c"}, names)
}

func TestListVisible_StopsWhenTheCursorDoesNotMove(t *testing.T) {
	previous := visibleSearchPageSize
	visibleSearchPageSize = 1
	t.Cleanup(func() { visibleSearchPageSize = previous })

	store := resource.NewMockResourceClient(t)
	ctx := t.Context()
	expectVisibleSearch(ctx, store, visibleFolders, nil, visiblePage(visibleRow{name: "a", path: "a"}))
	expectVisibleSearch(ctx, store, visibleFolders, []string{"a"}, visiblePage(visibleRow{name: "a", path: "a"}))

	got, err := NewResourceLister(store, nil, nil).ListVisible(ctx, "default", "repo", ListOptions{})
	require.ErrorContains(t, err, "did not move past cursor")
	require.Nil(t, got)
}

func TestListVisible_RejectsAnotherResultFormat(t *testing.T) {
	store := resource.NewMockResourceClient(t)
	store.EXPECT().Search(mock.Anything, mock.Anything).Return(&resourcepb.ResourceSearchResponse{
		ResultFormat: resourcepb.ResourceSearchRequest_RESOURCE_TABLE,
	}, nil).Once()

	got, err := NewResourceLister(store, nil, nil).ListVisible(t.Context(), "default", "repo", ListOptions{})
	require.ErrorContains(t, err, "unsupported result format")
	require.Nil(t, got)
}

func TestListVisible_SearchErrors(t *testing.T) {
	for _, tc := range resourceErrorCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			store := resource.NewMockResourceClient(t)
			store.EXPECT().Search(mock.Anything, mock.Anything).Return(nil, tc.err).Once()
			got, err := NewResourceLister(store, nil, nil).ListVisible(t.Context(), "default", "repo", ListOptions{})
			require.Nil(t, got)
			tc.assertError(t, err)
		})
	}
}
