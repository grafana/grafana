package search

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	authlib "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/dashboards/dashboardaccess"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// This backend has no engine types, so these tests also check that the shared
// runner needs only the query contract, not a Bleve index or request.
type memoryQueryBackend struct {
	hits     []*queryHit
	requests []queryRequest
	onLookup func()
	// onSearch runs once after a search has ranked its hits.
	onSearch func()
	// inlineAuthz returns authorization metadata with the ranking when a
	// window asks for it.
	inlineAuthz bool
	failAt      string
	err         error
}

func (b *memoryQueryBackend) failure(ctx context.Context, operation string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if b.failAt == operation {
		return b.err
	}
	return nil
}

func (b *memoryQueryBackend) Search(ctx context.Context, req queryRequest) (queryResult, error) {
	if err := b.failure(ctx, "search"); err != nil {
		return queryResult{}, err
	}
	b.requests = append(b.requests, req)
	hits := slices.Clone(b.hits)
	if req.Reverse {
		slices.Reverse(hits)
	}
	result := queryResult{Total: uint64(len(hits))}
	for _, hit := range hits {
		if len(req.SearchAfter) > 0 {
			cmp := slices.Compare(hit.Cursor, req.SearchAfter)
			if (!req.Reverse && cmp <= 0) || (req.Reverse && cmp >= 0) {
				continue
			}
		}
		if len(result.Hits) == req.Size {
			break
		}
		candidate := *hit
		candidate.Fields = nil
		if len(req.Fields) > 0 {
			candidate.Fields = hit.Fields
		}
		if req.AuthzMetadata && b.inlineAuthz {
			folder, _ := hit.Fields[resource.SEARCH_FIELD_FOLDER].(string)
			candidate.Authz = &authzMetadata{Folder: folder}
		}
		result.Hits = append(result.Hits, &candidate)
	}
	if b.onSearch != nil {
		b.onSearch()
		b.onSearch = nil
	}
	return result, nil
}

// remove deletes a document from the backend, as if it left the index.
func (b *memoryQueryBackend) remove(name string) {
	b.hits = slices.DeleteFunc(b.hits, func(hit *queryHit) bool { return hit.Cursor[0] == name })
}

func (b *memoryQueryBackend) ReadAuthzMetadata(ctx context.Context, ids []string) (queryMetadata, error) {
	if err := b.failure(ctx, "metadata"); err != nil {
		return queryMetadata{}, err
	}
	result := queryMetadata{Values: map[string]authzMetadata{}}
	for _, hit := range b.hits {
		if slices.Contains(ids, hit.ID) {
			folder, _ := hit.Fields[resource.SEARCH_FIELD_FOLDER].(string)
			result.Values[hit.ID] = authzMetadata{Folder: folder}
		}
	}
	return result, nil
}

func (b *memoryQueryBackend) Lookup(ctx context.Context, req queryLookupRequest) (queryResult, error) {
	if err := b.failure(ctx, "lookup"); err != nil {
		return queryResult{}, err
	}
	if b.onLookup != nil {
		b.onLookup()
		b.onLookup = nil
	}
	result := queryResult{}
	for _, hit := range b.hits {
		if slices.Contains(req.IDs, hit.ID) {
			result.Hits = append(result.Hits, hit)
		}
	}
	return result, nil
}

func newMemoryPostRankSearch(t *testing.T) (context.Context, *postRankSearch, *memoryQueryBackend, *resourcepb.ResourceSearchRequest) {
	t.Helper()
	key := resource.NamespacedResource{Namespace: "default", Group: dashboardGroup, Resource: "dashboards"}
	backend := &memoryQueryBackend{}
	for i := range 13 {
		name := fmt.Sprintf("doc-%02d", i)
		folder := "other"
		if i%4 == 0 {
			folder = "team"
		}
		backend.hits = append(backend.hits, &queryHit{
			ID:     resource.SearchID(&resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: name}),
			Cursor: queryCursor{name}, StableSortKey: queryStableSortKey{name},
			Fields: map[string]any{resource.SEARCH_FIELD_FOLDER: folder, resource.SEARCH_FIELD_TAGS: []string{name}},
		})
	}
	runner := &postRankSearch{
		key: key, backend: backend,
		config:       PostRankAuthzConfig{OverFetchFactor: 1, MaxWindow: 2, MaxCandidates: 1, FacetSampleSize: 3}.effective(),
		indexMetrics: resource.ProvideIndexMetrics(nil),
		facetField:   func(field string) string { return field },
	}
	req := &resourcepb.ResourceSearchRequest{Limit: 3, Permission: int64(dashboardaccess.PERMISSION_EDIT)}
	ctx := identity.WithRequester(t.Context(), &user.SignedInUser{Namespace: key.Namespace})
	return ctx, runner, backend, req
}

func TestPostRankSearchWithQueryBackend(t *testing.T) {
	t.Run("supplemental lookup stops at candidate budget with a short page", func(t *testing.T) {
		ctx, runner, backend, req := newMemoryPostRankSearch(t)
		runner.stopAtBudget = true
		runner.config.MaxCandidates = 2
		response := &resourcepb.ResourceSearchResponse{}
		hits, err := runner.run(ctx, verbAccessClient{}, req, queryRequest{}, nil, response, nil)
		require.NoError(t, err)
		require.Equal(t, []string{"doc-00"}, queryHitNames(hits))
		require.Len(t, backend.requests, 1)
		require.False(t, response.TotalHitsExact)
	})

	t.Run("fills a page beyond the counting budget", func(t *testing.T) {
		ctx, runner, backend, req := newMemoryPostRankSearch(t)
		response := &resourcepb.ResourceSearchResponse{}
		hits, err := runner.run(ctx, verbAccessClient{}, req, queryRequest{}, nil, response, nil)
		require.NoError(t, err)
		require.Equal(t, []string{"doc-00", "doc-04", "doc-08"}, queryHitNames(hits))
		require.Greater(t, len(backend.requests), runner.config.MaxCandidates)
		require.Equal(t, int64(13), response.TotalHits)
		require.False(t, response.TotalHitsExact)
	})

	t.Run("facets start at the top while a page scans backwards", func(t *testing.T) {
		ctx, runner, backend, req := newMemoryPostRankSearch(t)
		req.Limit = 2
		req.SearchBefore = []string{"doc-09"}
		req.Facet = map[string]*resourcepb.ResourceSearchRequest_Facet{"tags": {Field: resource.SEARCH_FIELD_TAGS, Limit: 10}}
		response := &resourcepb.ResourceSearchResponse{}
		hits, err := runner.run(ctx, verbAccessClient{}, req, queryRequest{SearchAfter: req.SearchBefore, Reverse: true}, nil, response, nil)
		require.NoError(t, err)
		require.Equal(t, []string{"doc-04", "doc-08"}, queryHitNames(hits))
		require.False(t, backend.requests[0].Reverse)
		require.Empty(t, backend.requests[0].SearchAfter)
		require.Equal(t, []*resourcepb.ResourceSearchResponse_TermFacet{{Term: "doc-00", Count: 1}}, response.Facet["tags"].Terms)
	})

	t.Run("refills after a document changes during authorization", func(t *testing.T) {
		ctx, runner, backend, req := newMemoryPostRankSearch(t)
		backend.onLookup = func() { backend.hits[0].Fields[resource.SEARCH_FIELD_FOLDER] = "other" }
		hits, err := runner.run(ctx, verbAccessClient{}, req, queryRequest{}, nil, &resourcepb.ResourceSearchResponse{}, nil)
		require.NoError(t, err)
		require.Equal(t, []string{"doc-04", "doc-08", "doc-12"}, queryHitNames(hits))
	})
}

// A hit removed between ranking and authorization must not consume the offset
// or count towards a total, even when its window returned its metadata.
func TestPostRankSearchSkipsHitsRemovedAfterRanking(t *testing.T) {
	t.Run("offset", func(t *testing.T) {
		ctx, runner, backend, req := newMemoryPostRankSearch(t)
		backend.inlineAuthz = true
		backend.onSearch = func() { backend.remove("doc-00") }
		req.Limit, req.Offset = 1, 1
		hits, err := runner.run(ctx, verbAccessClient{}, req, queryRequest{}, nil, &resourcepb.ResourceSearchResponse{}, nil)
		require.NoError(t, err)
		require.Equal(t, []string{"doc-08"}, queryHitNames(hits))
	})

	t.Run("exact count", func(t *testing.T) {
		ctx, runner, backend, req := newMemoryPostRankSearch(t)
		runner.key = resource.GlobalSearchKey("default")
		runner.config.ExactCountThreshold = 13
		runner.config.OverFetchFactor, runner.config.MaxWindow = 13, 13
		backend.inlineAuthz = true
		backend.onSearch = func() { backend.remove("doc-04") }
		req.Limit = 1
		response := &resourcepb.ResourceSearchResponse{}
		hits, err := runner.run(ctx, verbAccessClient{}, req, queryRequest{}, nil, response, nil)
		require.NoError(t, err)
		require.Equal(t, []string{"doc-00"}, queryHitNames(hits))
		require.True(t, response.TotalHitsExact)
		require.Equal(t, int64(3), response.TotalHits)
	})

	t.Run("exact count eligible requests read metadata separately", func(t *testing.T) {
		// The threshold is below the total, so the count is not exact, but the
		// request was eligible before its first window reported the total.
		for _, threshold := range []int{5, 13} {
			ctx, runner, backend, req := newMemoryPostRankSearch(t)
			runner.key = resource.GlobalSearchKey("default")
			runner.config.ExactCountThreshold = threshold
			runner.config.OverFetchFactor, runner.config.MaxWindow = 13, 13
			backend.inlineAuthz = true
			req.Limit = 1
			_, err := runner.run(ctx, verbAccessClient{}, req, queryRequest{}, nil, &resourcepb.ResourceSearchResponse{}, nil)
			require.NoError(t, err)
			require.NotEmpty(t, backend.requests)
			for _, r := range backend.requests {
				require.False(t, r.AuthzMetadata, "threshold=%d", threshold)
			}
		}
	})

	t.Run("count only", func(t *testing.T) {
		ctx, runner, backend, req := newMemoryPostRankSearch(t)
		runner.config.MaxCandidates, runner.config.MaxWindow = 13, 13
		backend.inlineAuthz = true
		backend.onSearch = func() { backend.remove("doc-04") }
		req.Limit = 0
		response := &resourcepb.ResourceSearchResponse{}
		_, err := runner.run(ctx, verbAccessClient{}, req, queryRequest{}, nil, response, nil)
		require.NoError(t, err)
		require.Equal(t, int64(3), response.TotalHits)
	})

	t.Run("first window without offset reads metadata with its ranking", func(t *testing.T) {
		ctx, runner, backend, req := newMemoryPostRankSearch(t)
		backend.inlineAuthz = true
		req.Limit = 1
		hits, err := runner.run(ctx, verbAccessClient{}, req, queryRequest{}, nil, &resourcepb.ResourceSearchResponse{}, nil)
		require.NoError(t, err)
		require.Equal(t, []string{"doc-00"}, queryHitNames(hits))
		require.True(t, backend.requests[0].AuthzMetadata)
	})

	t.Run("cursor windows read metadata separately", func(t *testing.T) {
		ctx, runner, backend, req := newMemoryPostRankSearch(t)
		backend.inlineAuthz = true
		req.Limit = 1
		req.SearchAfter = []string{"doc-00"}
		hits, err := runner.run(ctx, verbAccessClient{}, req, queryRequest{SearchAfter: queryCursor{"doc-00"}}, nil, &resourcepb.ResourceSearchResponse{}, nil)
		require.NoError(t, err)
		require.Equal(t, []string{"doc-04"}, queryHitNames(hits))
		for _, r := range backend.requests {
			if len(r.SearchAfter) > 0 {
				require.False(t, r.AuthzMetadata)
			}
		}
	})
}

func TestPostRankExactCounting(t *testing.T) {
	for _, global := range []bool{false, true} {
		t.Run(fmt.Sprintf("global=%t", global), func(t *testing.T) {
			ctx, runner, _, req := newMemoryPostRankSearch(t)
			if global {
				runner.key = resource.GlobalSearchKey("default")
			}
			runner.config.ExactCountThreshold = 13
			response := &resourcepb.ResourceSearchResponse{}
			_, err := runner.run(ctx, verbAccessClient{}, req, queryRequest{}, nil, response, nil)
			require.NoError(t, err)
			require.Equal(t, global, response.TotalHitsExact)
			if global {
				require.Equal(t, int64(4), response.TotalHits)
			} else {
				require.Equal(t, int64(13), response.TotalHits)
			}
		})
	}
	// Size 1 reaches the cap at a window boundary; size 2 leaves an unread hit.
	for _, window := range []int{1, 2} {
		t.Run(fmt.Sprintf("insert before last visible hit/window=%d", window), func(t *testing.T) {
			ctx, runner, backend, req := newMemoryPostRankSearch(t)
			runner.key = resource.GlobalSearchKey("default")
			runner.config.ExactCountThreshold = 13
			runner.config.MaxWindow = window
			backend.onLookup = func() {
				inserted := *backend.hits[11]
				inserted.ID += "-inserted"
				inserted.Cursor = queryCursor{"doc-11-inserted"}
				backend.hits = slices.Insert(backend.hits, 12, &inserted)
			}
			response := &resourcepb.ResourceSearchResponse{}
			_, err := runner.run(ctx, verbAccessClient{}, req, queryRequest{}, nil, response, nil)
			require.NoError(t, err)
			require.False(t, response.TotalHitsExact)
		})
	}
	t.Run("individual authorization error", func(t *testing.T) {
		ctx, runner, _, req := newMemoryPostRankSearch(t)
		runner.key = resource.GlobalSearchKey("default")
		runner.config.ExactCountThreshold = 13
		checkErr := errors.New("authorization unavailable")
		_, err := runner.run(ctx, itemErrorAccessClient{err: checkErr}, req, queryRequest{}, nil, &resourcepb.ResourceSearchResponse{}, nil)
		require.ErrorIs(t, err, checkErr)
	})
}

type itemErrorAccessClient struct {
	verbAccessClient
	err error
}

func (c itemErrorAccessClient) BatchCheck(ctx context.Context, user authlib.AuthInfo, req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
	response, err := c.verbAccessClient.BatchCheck(ctx, user, req)
	for _, check := range req.Checks {
		if check.Name == "doc-12" {
			response.Results[check.CorrelationID] = authlib.BatchCheckResult{Error: c.err}
		}
	}
	return response, err
}

func TestPostRankSearchBackendErrors(t *testing.T) {
	for _, operation := range []string{"search", "metadata", "lookup"} {
		t.Run(operation, func(t *testing.T) {
			ctx, runner, backend, req := newMemoryPostRankSearch(t)
			backend.failAt, backend.err = operation, errors.New("backend unavailable")
			hits, err := runner.run(ctx, verbAccessClient{}, req, queryRequest{}, nil, &resourcepb.ResourceSearchResponse{}, nil)
			require.ErrorIs(t, err, backend.err)
			require.Nil(t, hits)
		})
	}
	t.Run("cancellation", func(t *testing.T) {
		ctx, runner, _, req := newMemoryPostRankSearch(t)
		ctx, cancel := context.WithCancel(ctx)
		cancel()
		hits, err := runner.run(ctx, verbAccessClient{}, req, queryRequest{}, nil, &resourcepb.ResourceSearchResponse{}, nil)
		require.ErrorIs(t, err, context.Canceled)
		require.Nil(t, hits)
	})
}

func queryHitNames(hits []*queryHit) []string {
	names := make([]string, len(hits))
	for i, hit := range hits {
		var key resourcepb.ResourceKey
		_ = resource.ReadSearchID(&key, hit.ID)
		names[i] = key.Name
	}
	return names
}
