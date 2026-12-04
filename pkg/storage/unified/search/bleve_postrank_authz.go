package search

import (
	"context"
	"slices"
	"time"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/search"
	"github.com/blevesearch/bleve/v2/search/query"
	authlib "github.com/grafana/authlib/types"

	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search/enginequery"
)

func (b *bleveIndex) ensureAuthzFields(searchrequest *bleve.SearchRequest, trash bool) {
	for _, f := range authzLoadFields(trash) {
		if !slices.Contains(searchrequest.Fields, f) &&
			!slices.Contains(searchrequest.Fields, bleveAllStoredFields) {
			searchrequest.Fields = append(searchrequest.Fields, f)
		}
	}
}

func (b *bleveIndex) runPostFilterAuthz(
	ctx context.Context,
	access authlib.AccessClient,
	rowAccess authlib.AccessClient,
	req *resourcepb.ResourceSearchRequest,
	index bleve.Index,
	firstReq *bleve.SearchRequest,
	fieldValueSchema *fieldValueResultSchema,
	stats *resource.SearchStats,
	response *resourcepb.ResourceSearchResponse,
	trashAuthz *resource.TrashAuthorizer,
) (*resourcepb.ResourceSearchResponse, error) {
	runner := postRankSearch{
		key:          b.key,
		backend:      &bleveQueryBackend{index: index, request: firstReq},
		config:       b.postRankAuthz,
		indexMetrics: b.indexMetrics,
		facetField:   b.searchFields.storedFacetField,
	}
	window := queryRequest{Fields: firstReq.Fields, SearchAfter: firstReq.SearchAfter}
	if len(req.SearchBefore) > 0 {
		window.SearchAfter = firstReq.SearchBefore
		window.Reverse = true
	}
	hits, err := runner.run(ctx, access, req, window, stats, response, trashAuthz)
	if err != nil {
		return nil, err
	}

	started := time.Now()
	err = setSearchResults(b.logger, response, fieldValueSchema, hits)
	stats.AddResultsConversionTime(time.Since(started))
	addRowAccess(ctx, b.logger, rowAccess, req.AccessVerbs, response, hits)
	return response, err
}

type bleveQueryBackend struct {
	index   bleve.Index
	request *bleve.SearchRequest
	// matches bounds how many documents the query can match: the index size
	// until a search reports its total. Zero means unknown.
	matches uint64
}

// authzMetadataWindowShare is how small a share of the matches a window may be
// and still read authorization metadata with its ranking. bleve reads the extra
// sort keys for every match it collects, not only for the hits it returns, so
// this only pays off when the window returns a large share of them. A cursor
// window may return far fewer hits than its size, so it reads them separately.
const authzMetadataWindowShare = 4

func (b *bleveQueryBackend) readAuthzMetadataWithRanking(req queryRequest, order search.SortOrder) bool {
	if !req.AuthzMetadata || len(req.SearchAfter) > 0 || !endsWithDocID(order) {
		return false
	}
	if b.matches == 0 {
		count, err := b.index.DocCount()
		if err != nil || count == 0 {
			return false
		}
		b.matches = count
	}
	return uint64(req.Size)*authzMetadataWindowShare >= b.matches
}

var _ queryBackend = (*bleveQueryBackend)(nil)

func (b *bleveQueryBackend) sort(reverse bool) search.SortOrder {
	if !reverse {
		return b.request.Sort
	}
	order := b.request.Sort.Copy()
	order.Reverse()
	return order
}

func (b *bleveQueryBackend) Search(ctx context.Context, req queryRequest) (queryResult, error) {
	prepared := *b.request
	prepared.Size = req.Size
	prepared.Fields = req.Fields
	prepared.SearchAfter = req.SearchAfter
	prepared.SearchBefore = nil
	prepared.Sort = b.sort(req.Reverse)
	var res queryResult
	var err error
	if b.readAuthzMetadataWithRanking(req, prepared.Sort) {
		res, err = b.searchWithAuthzMetadata(ctx, &prepared)
	} else {
		res, err = b.search(ctx, &prepared)
	}
	if err == nil && res.Total > 0 && (b.matches == 0 || res.Total < b.matches) {
		b.matches = res.Total
	}
	return res, err
}

func endsWithDocID(order search.SortOrder) bool {
	if len(order) == 0 {
		return false
	}
	_, ok := order[len(order)-1].(*search.SortDocID)
	return ok
}

// searchWithAuthzMetadata reads the folder and deleter of each hit with its
// ranking, from the same index snapshot, by sorting on them after the unique
// document ID: they never change the order, and bleve reads them from doc
// values while collecting, so no separate metadata search is needed.
func (b *bleveQueryBackend) searchWithAuthzMetadata(ctx context.Context, req *bleve.SearchRequest) (queryResult, error) {
	order := req.Sort
	withAuthz := append(order.Copy(), authzSortField(resource.SEARCH_FIELD_FOLDER), authzSortField(resource.SEARCH_FIELD_DELETED_BY))
	ranked := *req
	ranked.Sort = withAuthz
	if len(req.SearchAfter) > 0 {
		// The cursor's own document compares below these values and stays
		// excluded; every other document is ordered before the extra keys.
		ranked.SearchAfter = append(slices.Clone(req.SearchAfter), search.HighTerm, search.HighTerm)
	}
	res, err := searchInContext(ctx, b.index, &ranked)
	if err != nil {
		return queryResult{}, err
	}
	authz := make([]enginequery.AuthzMetadata, len(res.Hits))
	for i, hit := range res.Hits {
		n := len(order)
		if len(hit.Sort) >= n+2 {
			authz[i] = enginequery.AuthzMetadata{Folder: authzSortValue(hit.Sort[n]), DeletedBy: authzSortValue(hit.Sort[n+1])}
			hit.Sort = hit.Sort[:n]
		}
		if len(hit.DecodedSort) > n {
			hit.DecodedSort = hit.DecodedSort[:n]
		}
	}
	hits := toQueryHits(res.Hits, order)
	for i, hit := range hits {
		hit.Authz = &authz[i]
	}
	return queryResult{Hits: hits, Total: res.Total, MaxScore: res.MaxScore, Took: res.Took, Cost: res.Cost}, nil
}

// A missing field sorts first as LowTerm, which no folder or user ID can be.
func authzSortField(field string) *search.SortField {
	return &search.SortField{Field: field, Type: search.SortFieldAsString, Missing: search.SortFieldMissingFirst}
}

func authzSortValue(sortKey string) string {
	if sortKey == search.LowTerm {
		return ""
	}
	return sortKey
}

func (b *bleveQueryBackend) Lookup(ctx context.Context, req queryLookupRequest) (queryResult, error) {
	return b.search(ctx, &bleve.SearchRequest{
		Query:  b.lookupQuery(req.IDs),
		Size:   len(req.IDs),
		Fields: req.Fields,
		Sort:   b.sort(req.Reverse),
		Score:  bleve.ScoreNone,
	})
}

func (b *bleveQueryBackend) lookupQuery(ids []string) query.Query {
	byID := bleve.NewDocIDQuery(ids)
	// A match-all searcher walks every document. Drive a scoped match-all lookup
	// from the selected IDs instead, without dropping its live or trash filters.
	if scoped, ok := b.request.Query.(*query.BooleanQuery); ok {
		if must, ok := scoped.Must.(*query.ConjunctionQuery); ok && len(must.Conjuncts) == 1 {
			if _, all := must.Conjuncts[0].(*query.MatchAllQuery); all {
				byIDs := *scoped
				byIDs.Must = bleve.NewConjunctionQuery(byID)
				return &byIDs
			}
		}
	}
	return bleve.NewConjunctionQuery(b.request.Query, byID)
}

func (b *bleveQueryBackend) ReadAuthzMetadata(ctx context.Context, ids []string) (queryMetadata, error) {
	// Doc values avoid loading stored fields for candidates that never make a
	// page.
	res, err := searchInContext(ctx, b.index, &bleve.SearchRequest{
		Query: bleve.NewDocIDQuery(ids),
		Size:  len(ids),
		Sort:  search.SortOrder{authzSortField(resource.SEARCH_FIELD_FOLDER), authzSortField(resource.SEARCH_FIELD_DELETED_BY)},
		Score: bleve.ScoreNone,
	})
	if err != nil {
		return queryMetadata{}, err
	}
	metadata := make(map[string]authzMetadata, len(res.Hits))
	for _, hit := range res.Hits {
		metadata[hit.ID] = authzMetadata{Folder: authzSortValue(hit.Sort[0]), DeletedBy: authzSortValue(hit.Sort[1])}
	}
	return queryMetadata{Values: metadata, Took: res.Took, Cost: res.Cost}, nil
}

func (b *bleveQueryBackend) search(ctx context.Context, req *bleve.SearchRequest) (queryResult, error) {
	res, err := searchInContext(ctx, b.index, req)
	if err != nil {
		return queryResult{}, err
	}
	return queryResult{
		Hits:     toQueryHits(res.Hits, req.Sort),
		Total:    res.Total,
		MaxScore: res.MaxScore,
		Took:     res.Took,
		Cost:     res.Cost,
	}, nil
}

func toQueryHits(hits search.DocumentMatchCollection, order search.SortOrder) []*queryHit {
	result := make([]*queryHit, len(hits))
	for i, hit := range hits {
		key := make([]string, 0, len(hit.Sort))
		for j, value := range hit.Sort {
			if j < len(order) {
				if _, score := order[j].(*search.SortScore); score {
					continue
				}
			}
			key = append(key, value)
		}
		result[i] = &queryHit{
			ID: hit.ID, Score: hit.Score, Fields: hit.Fields,
			Cursor: hitSortFields(hit, order), StableSortKey: key,
		}
	}
	return result
}
