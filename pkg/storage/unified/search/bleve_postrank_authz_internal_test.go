package search

import (
	"fmt"
	"testing"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/search"
	"github.com/grafana/authlib/authz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/dashboards/dashboardaccess"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

func TestBleveQueryHitCursor(t *testing.T) {
	order := search.SortOrder{&search.SortScore{Desc: true}, &search.SortField{Field: "title"}, &search.SortDocID{}}
	match := &search.DocumentMatch{
		ID: "default/group/resource/name", Score: 1.25,
		Sort:        []string{"_score", "encoded-title", "default/group/resource/name"},
		DecodedSort: []string{"_score", "Title", "default/group/resource/name"},
	}
	hits := toQueryHits(search.DocumentMatchCollection{match}, order)
	require.Len(t, hits, 1)
	require.Equal(t, queryCursor{"1.25", "Title", match.ID}, hits[0].Cursor)
	require.Equal(t, queryStableSortKey{"encoded-title", match.ID}, hits[0].StableSortKey)

	match.Score = 9
	updated := toQueryHits(search.DocumentMatchCollection{match}, order)
	require.Equal(t, hits[0].StableSortKey, updated[0].StableSortKey, "a changed score must not invalidate an otherwise unchanged row")
	require.NotEqual(t, hits[0].Cursor, updated[0].Cursor)
}

func TestBleveQueryBackendReverseSort(t *testing.T) {
	backend := &bleveQueryBackend{request: &bleve.SearchRequest{Sort: search.SortOrder{
		&search.SortScore{Desc: true}, &search.SortField{Field: "title"}, &search.SortDocID{},
	}}}
	for range 2 {
		reversed := backend.sort(true)
		for i, original := range backend.request.Sort {
			require.NotEqual(t, original.Descending(), reversed[i].Descending())
		}
		require.True(t, backend.request.Sort[0].Descending())
		require.False(t, backend.request.Sort[1].Descending())
		require.False(t, backend.request.Sort[2].Descending())
	}
}

func TestPostRankAuthzConfigWindowSize(t *testing.T) {
	cfg := PostRankAuthzConfig{OverFetchFactor: 5, MaxWindow: 10000}.effective()
	assert.Equal(t, 500, cfg.windowSize(100))
	assert.Equal(t, 5000, cfg.windowSize(1000))
	// Clamped to MaxWindow.
	assert.Equal(t, 10000, cfg.windowSize(100000))
}

func TestPostRankAuthzConfigGrowWindow(t *testing.T) {
	cfg := PostRankAuthzConfig{OverFetchFactor: 1, MaxWindow: 40}.effective()
	base := cfg.windowSize(10) // 10

	// First window is the base; each subsequent window doubles.
	assert.Equal(t, 10, cfg.growWindow(base, 0))
	assert.Equal(t, 20, cfg.growWindow(base, 1))
	assert.Equal(t, 40, cfg.growWindow(base, 2))
	// Growth saturates at MaxWindow and stays there.
	assert.Equal(t, 40, cfg.growWindow(base, 3))
	assert.Equal(t, 40, cfg.growWindow(base, 99))

	// When the base already equals MaxWindow, growth is a no-op.
	flat := PostRankAuthzConfig{OverFetchFactor: 5, MaxWindow: 100}.effective()
	fb := flat.windowSize(1000) // clamped to 100
	assert.Equal(t, 100, flat.growWindow(fb, 5))
}

// Post-rank windows load no stored fields, so the folder authorization reads
// comes from doc values. A hit deleted since its window was searched is missing,
// so it is not authorized without a folder, and with federated indexes each hit
// is read from whichever index holds it.
func TestReadAuthzMetadata(t *testing.T) {
	newIndex := func(t *testing.T, docs map[string]string) bleve.Index {
		t.Helper()
		mappings, err := GetBleveMappings(nil, "dashboard.grafana.app", "dashboards", nil)
		require.NoError(t, err)
		idx, err := bleve.NewUsing("", mappings, bleve.Config.DefaultIndexType, bleve.Config.DefaultMemKVStore, nil)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, idx.Close()) })
		for id, folder := range docs {
			require.NoError(t, idx.Index(id, &resource.IndexableDocument{
				Key:    &resourcepb.ResourceKey{Group: "dashboard.grafana.app", Resource: "dashboards", Name: id},
				Title:  id,
				Folder: folder,
			}))
		}
		return idx
	}
	dashboards := newIndex(t, map[string]string{"a": "folder-1", "root": ""})
	folders := newIndex(t, map[string]string{"f": "folder-2"})

	page := &postRankPage{backend: &bleveQueryBackend{index: bleve.NewIndexAlias(dashboards, folders)}}
	hits := []*queryHit{{ID: "a"}, {ID: "deleted"}, {ID: "f"}, {ID: "root"}}
	metadata, err := page.readAuthzMetadata(t.Context(), hits)
	require.NoError(t, err)
	require.Equal(t, map[string]authzMetadata{
		"a":    {Folder: "folder-1"},
		"f":    {Folder: "folder-2"},
		"root": {},
	}, metadata)
	require.NotZero(t, page.cost, "the lookup's reads count towards the search's cost")
}

func TestAuthzResourcesVerb(t *testing.T) {
	idx := &bleveIndex{key: resource.NamespacedResource{Namespace: "default", Group: "folder.grafana.app", Resource: "folders"}}
	for perm, verb := range map[dashboardaccess.PermissionType]string{
		0:                                 utils.VerbGet,
		dashboardaccess.PERMISSION_EDIT:   utils.VerbUpdate,
		dashboardaccess.PERMISSION_CREATE: utils.VerbCreate,
	} {
		got := authzResources(idx.key, &resourcepb.ResourceSearchRequest{Permission: int64(perm)})
		assert.Equal(t, map[string]string{"folder.grafana.app/folders": verb}, got, "permission %v", perm)
	}
}

func TestAuthzResourcesCreateOnlyAppliesToFolders(t *testing.T) {
	idx := &bleveIndex{key: resource.NamespacedResource{Namespace: "default", Group: dashboardGroup, Resource: "dashboards"}}
	got := authzResources(idx.key, &resourcepb.ResourceSearchRequest{Permission: int64(dashboardaccess.PERMISSION_CREATE)})
	assert.Equal(t, map[string]string{dashboardGroup + "/dashboards": utils.VerbGet}, got)

	other := &bleveIndex{key: resource.NamespacedResource{Namespace: "default", Group: "other.grafana.app", Resource: "folders"}}
	got = authzResources(other.key, &resourcepb.ResourceSearchRequest{Permission: int64(dashboardaccess.PERMISSION_CREATE)})
	assert.Equal(t, map[string]string{"other.grafana.app/folders": utils.VerbGet}, got, "same resource name in another group")
}

// A global index answers every type, and keeps types of the same name in
// different groups apart.
func TestAuthzResourcesOfAGlobalIndex(t *testing.T) {
	idx := &bleveIndex{key: resource.GlobalSearchKey("default")}
	got := authzResources(idx.key, &resourcepb.ResourceSearchRequest{Permission: int64(dashboardaccess.PERMISSION_CREATE)})

	for _, tc := range []struct{ group, resource, verb string }{
		{"folder.grafana.app", "folders", utils.VerbCreate},
		{"other.grafana.app", "folders", utils.VerbGet},
		{"assistant.ext.grafana.app", "pages", utils.VerbGet},
	} {
		verb, ok := authzVerb(got, tc.group, tc.resource)
		require.True(t, ok, "%s/%s", tc.group, tc.resource)
		assert.Equal(t, tc.verb, verb, "%s/%s", tc.group, tc.resource)
	}

	perResource := &bleveIndex{key: resource.NamespacedResource{Namespace: "default", Group: "assistant.ext.grafana.app", Resource: "pages"}}
	_, ok := authzVerb(authzResources(perResource.key, &resourcepb.ResourceSearchRequest{}), "gas.ext.grafana.app", "pages")
	assert.False(t, ok, "a per-resource index returns only its own type")
}

func TestBatchCheckItem(t *testing.T) {
	folder := docInfo{namespace: "default", group: "folder.grafana.app", resourceType: "folders", name: "team-a", folder: "public"}

	edit := folder
	edit.verb = utils.VerbUpdate
	assert.Equal(t, authz.BatchCheckItem{Namespace: "default", Group: "folder.grafana.app", Resource: "folders", Name: "team-a", Folder: "public", Verb: utils.VerbUpdate}, batchCheckItem(edit))

	create := folder
	create.verb = utils.VerbCreate
	assert.Equal(t, authz.BatchCheckItem{Namespace: "default", Group: dashboardGroup, Resource: "dashboards", Folder: "team-a", Verb: utils.VerbCreate}, batchCheckItem(create))

	other := create
	other.group = "other.grafana.app"
	assert.Equal(t, "other.grafana.app", batchCheckItem(other).Group, "a folders resource in another group is not rewritten")
}

// A window that reads authorization metadata with its ranking returns the same
// hits, cursors and sort keys as one that does not, in both directions, with
// each hit's folder from the same search. A window after a cursor reads it
// separately, since it may return far fewer hits than its size.
func TestBleveQueryBackendSearchWithAuthzMetadata(t *testing.T) {
	mappings, err := GetBleveMappings(nil, "dashboard.grafana.app", "dashboards", nil)
	require.NoError(t, err)
	idx, err := bleve.NewUsing("", mappings, bleve.Config.DefaultIndexType, bleve.Config.DefaultMemKVStore, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, idx.Close()) })
	folders := map[string]string{}
	for i := range 20 {
		name := fmt.Sprintf("doc-%02d", i)
		folders[name] = fmt.Sprintf("folder-%d", i%3)
		if i%5 == 0 {
			folders[name] = ""
		}
		require.NoError(t, idx.Index(name, &resource.IndexableDocument{
			Key:    &resourcepb.ResourceKey{Group: "dashboard.grafana.app", Resource: "dashboards", Name: name},
			Title:  fmt.Sprintf("title-%d", i%4),
			Folder: folders[name],
		}))
	}
	newBackend := func() *bleveQueryBackend {
		return &bleveQueryBackend{index: idx, request: &bleve.SearchRequest{
			Query: bleve.NewMatchAllQuery(),
			Sort:  search.SortOrder{&search.SortField{Field: resource.SEARCH_FIELD_TITLE, Type: search.SortFieldAsString}, &search.SortDocID{}},
		}}
	}
	for _, reverse := range []bool{false, true} {
		// The inline search runs first on a fresh backend, as an ordinary first
		// page does, so no earlier search has told it the match count.
		inline, reference := newBackend(), newBackend()
		var cursor queryCursor
		for range 3 {
			req := queryRequest{Size: 7, SearchAfter: cursor, Reverse: reverse, AuthzMetadata: true}
			got, err := inline.Search(t.Context(), req)
			require.NoError(t, err)
			req.AuthzMetadata = false
			want, err := reference.Search(t.Context(), req)
			require.NoError(t, err)
			require.Equal(t, want.Total, got.Total)
			require.Len(t, got.Hits, len(want.Hits))
			for i, hit := range got.Hits {
				require.Equal(t, want.Hits[i].ID, hit.ID)
				require.Equal(t, want.Hits[i].Cursor, hit.Cursor)
				require.Equal(t, want.Hits[i].StableSortKey, hit.StableSortKey)
				if len(cursor) > 0 {
					require.Nil(t, hit.Authz)
					continue
				}
				require.NotNil(t, hit.Authz)
				require.Equal(t, authzMetadata{Folder: folders[hit.ID]}, *hit.Authz)
			}
			if len(want.Hits) == 0 {
				break
			}
			cursor = want.Hits[len(want.Hits)-1].Cursor
		}
	}
}
