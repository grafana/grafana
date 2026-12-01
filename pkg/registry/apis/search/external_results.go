package search

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	searchv0 "github.com/grafana/grafana/pkg/apis/search/v0alpha1"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// externalCursorMarker starts the continue cursor of a search that ran two
// queries. A backend cursor is sort values, which are not expected to start
// with it; one that does is rejected as malformed.
const externalCursorMarker = "external-types/v1"

// externalCursor is where each of the two queries of a global search resumes.
// The merged order takes a different number of hits from each query on each
// page, so one backend cursor cannot resume both.
type externalCursor struct {
	Native []string `json:"n,omitempty"`
	Links  []string `json:"l,omitempty"`
}

func encodeExternalCursor(c externalCursor) string {
	b, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return encodeContinue([]string{externalCursorMarker, string(b)})
}

// parseExternalCursor reads the cursor of a request. ok is false for no cursor
// or a backend one, which is not an error.
func parseExternalCursor(searchAfter []string) (c externalCursor, ok bool, err error) {
	if len(searchAfter) == 0 || searchAfter[0] != externalCursorMarker {
		return c, false, nil
	}
	if len(searchAfter) != 2 {
		return c, false, errors.New("malformed continuation cursor")
	}
	if err := json.Unmarshal([]byte(searchAfter[1]), &c); err != nil {
		return c, false, errors.New("malformed continuation cursor")
	}
	return c, true, nil
}

// externalQuery is one of the two queries of a global search, and its answer.
// req is nil when it was not run, and res is nil when it failed.
type externalQuery struct {
	req *resourcepb.ResourceSearchRequest
	res *resourcepb.ResourceSearchResponse
}

func (q externalQuery) failed() bool { return q.req != nil && q.res == nil }

// externalHit is one result with what merging and paging need to know about it.
type externalHit struct {
	item       searchv0.GlobalResultItem
	sortFields []string
}

// externalSide is what one query contributes to the merged page.
type externalSide struct {
	query externalQuery
	hits  []externalHit // in the query's order
}

// externalTypeResults merges the two responses of a global search split by
// splitByExternalType. Either query may be absent, and the links query may have
// failed, in which case the native results stand alone and the types it would
// have searched are reported as skipped.
//
// With one query the results, their order and the continue token are the
// query's own. With two, hits are merged by the request's sort, or by score and
// then title when none was asked for (scores of the two indexes are not
// strictly comparable, which only matters for text queries), and the limit
// applies to the merged list. The continue token then holds one cursor per
// query, and each query resumes where the page stopped taking from it.
func externalTypeResults(
	nativeQ, linksQ externalQuery, kind kindRef, types *externalTypes, limit int64, composite bool, incomingAfter []string,
) (*searchv0.GlobalSearchResults, error) {
	out := &searchv0.GlobalSearchResults{TypeMeta: metaForKind(searchv0.KindGlobalSearchResults)}
	exact := true
	// Repeats are dropped within a page only. A migrated object found by both
	// queries on different pages is shown twice, which is accepted.
	seen := map[string]bool{}
	keep := func(side *externalSide, item searchv0.GlobalResultItem, row *resourcepb.ResourceSearchRow) {
		key := item.Resource.Group + "/" + item.Resource.Resource + "/" + item.Resource.Name
		if seen[key] {
			return
		}
		seen[key] = true
		side.hits = append(side.hits, externalHit{item: item, sortFields: row.GetSortFields()})
	}

	native, links := externalSide{query: nativeQ}, externalSide{query: linksQ}
	if nativeQ.req != nil {
		res, err := globalSearchResults(nativeQ.req, nativeQ.res, kind)
		if err != nil {
			return nil, err
		}
		for i, item := range res.Items {
			if item.Resource.Group+"/"+item.Resource.Resource == externalResourceGroupResource {
				continue
			}
			keep(&native, item, nativeQ.res.GetRows()[i])
		}
		out.Metadata.TotalHits += res.Metadata.TotalHits
		exact = exact && nativeQ.res.GetTotalHitsExact()
		out.Facets = res.Facets
		out.FolderPaths = res.FolderPaths
		out.Metadata.SkippedTypes = slices.DeleteFunc(res.Metadata.SkippedTypes, func(gr string) bool {
			return gr == externalResourceGroupResource
		})
	}

	requested := requestedExternalTypes(linksQ.req)
	var linkTypeCounts []searchv0.FacetTerm
	switch {
	case linksQ.failed():
		for _, name := range requested {
			if t, ok := types.byName[name]; ok {
				out.Metadata.SkippedTypes = append(out.Metadata.SkippedTypes, t.groupResource())
			}
		}
		slices.Sort(out.Metadata.SkippedTypes)
		out.Metadata.SkippedTypes = slices.Compact(out.Metadata.SkippedTypes)
	case linksQ.req != nil:
		res, err := globalSearchResults(linksQ.req, linksQ.res, kind)
		if err != nil {
			return nil, err
		}
		unplaced := int64(0)
		for i, item := range res.Items {
			// The type is what the link says it is. Its name is not a reliable
			// guide, as type names may contain the separator.
			name := externalTypeOf(item)
			t, ok := types.byName[name]
			if !ok || !slices.Contains(requested, name) {
				unplaced++
				continue
			}
			item.Resource.Group, item.Resource.Resource = t.SearchGroup, t.SearchResource
			item.Fields = withoutField(item.Fields, externalTypeField)
			keep(&links, item, linksQ.res.GetRows()[i])
		}
		// A hit that cannot be placed is neither listed nor counted.
		out.Metadata.TotalHits += max(res.Metadata.TotalHits-unplaced, 0)
		exact = exact && linksQ.res.GetTotalHitsExact()
		linkTypeCounts = res.Facets[externalTypeField]
		for name, path := range res.FolderPaths {
			if out.FolderPaths == nil {
				out.FolderPaths = map[string][]searchv0.FolderPathItem{}
			}
			if _, ok := out.FolderPaths[name]; !ok {
				out.FolderPaths[name] = path
			}
		}
	}

	var sortBy []*resourcepb.ResourceSearchRequest_Sort
	if nativeQ.req != nil {
		sortBy = nativeQ.req.GetSortBy()
	} else {
		sortBy = linksQ.req.GetSortBy()
	}
	merged, fromNative := mergeExternalHits(native.hits, links.hits, sortBy, limit)
	out.Items = make([]searchv0.GlobalResultItem, len(merged))
	for i, h := range merged {
		out.Items[i] = h.item
	}
	out.Metadata.TotalHitsRelation = totalHitsRelation(exact)

	if composite {
		out.Metadata.Continue = externalContinue(native, links, fromNative, len(merged)-fromNative)
		// A token that sends the client back where it already is would never end.
		if out.Metadata.Continue == encodeContinue(incomingAfter) {
			out.Metadata.Continue = ""
		}
	} else if only := nativeQ; only.req != nil || linksQ.req != nil {
		if only.req == nil {
			only = linksQ
		}
		rows := only.res.GetRows()
		var last []string
		if len(rows) > 0 {
			last = rows[len(rows)-1].GetSortFields()
		}
		out.Metadata.Continue = continueToken(len(rows), last, limit, only.res.GetTotalHitsExact())
	}

	setExternalTypeFacet(out, nativeQ, linksQ, linkTypeCounts, requested, types)
	return out, nil
}

// setExternalTypeFacet sets the merged groupResource facet when one was asked for.
func setExternalTypeFacet(out *searchv0.GlobalSearchResults, nativeQ, linksQ externalQuery, linkTypeCounts []searchv0.FacetTerm, requested []string, types *externalTypes) {
	if nativeQ.req.GetFacet()[resource.SEARCH_FIELD_GROUP_RESOURCE] == nil && linksQ.req.GetFacet()[externalTypeField] == nil {
		return
	}
	if out.Facets == nil {
		out.Facets = map[string][]searchv0.FacetTerm{}
	}
	// Types that were not searched are not listed, as withEmptyTypes does.
	searched := requested
	if linksQ.failed() {
		searched = nil
	}
	facetLimit := nativeQ.req.GetFacet()[resource.SEARCH_FIELD_GROUP_RESOURCE].GetLimit()
	if facetLimit <= 0 {
		facetLimit = linksQ.req.GetFacet()[externalTypeField].GetLimit()
	}
	out.Facets[resource.SEARCH_FIELD_GROUP_RESOURCE] = typeFacet(out.Facets[resource.SEARCH_FIELD_GROUP_RESOURCE], linkTypeCounts, searched, types, resolveFacetLimit(facetLimit))
}

// requestedExternalTypes are the type names the links query searches.
func requestedExternalTypes(req *resourcepb.ResourceSearchRequest) []string {
	for _, r := range req.GetOptions().GetFields() {
		if r.GetKey() == externalTypeField {
			return r.GetValues()
		}
	}
	return nil
}

func externalTypeOf(item searchv0.GlobalResultItem) string {
	if item.Fields == nil {
		return ""
	}
	name, _ := item.Fields.Object[externalTypeField].(string)
	return name
}

func withoutField(f *common.Unstructured, name string) *common.Unstructured {
	if f == nil {
		return nil
	}
	delete(f.Object, name)
	if len(f.Object) == 0 {
		return nil
	}
	return f
}

// mergeExternalHits interleaves the two lists, each already in its query's
// order, by the request's sort, and keeps the first limit. Taking from the head
// of each list keeps every query's own order, so what a page takes from a query
// is always a prefix of it. fromNative is how many of the kept hits are native.
func mergeExternalHits(native, links []externalHit, sortBy []*resourcepb.ResourceSearchRequest_Sort, limit int64) (merged []externalHit, fromNative int) {
	for (len(native) > 0 || len(links) > 0) && (limit <= 0 || int64(len(merged)) < limit) {
		if len(links) == 0 || (len(native) > 0 && compareExternalHits(native[0], links[0], sortBy) <= 0) {
			merged, native = append(merged, native[0]), native[1:]
			fromNative++
		} else {
			merged, links = append(merged, links[0]), links[1:]
		}
	}
	return merged, fromNative
}

func compareExternalHits(a, b externalHit, sortBy []*resourcepb.ResourceSearchRequest_Sort) int {
	if len(sortBy) == 0 {
		if c := cmp.Compare(scoreOf(b.item), scoreOf(a.item)); c != 0 {
			return c
		}
	}
	for i, s := range sortBy {
		c := compareSortValues(sortValue(a.sortFields, i), sortValue(b.sortFields, i))
		if s.GetDesc() {
			c = -c
		}
		if c != 0 {
			return c
		}
	}
	if c := strings.Compare(titleOf(a.item), titleOf(b.item)); c != 0 {
		return c
	}
	return strings.Compare(a.item.Resource.Name, b.item.Resource.Name)
}

func sortValue(fields []string, i int) string {
	if i < len(fields) {
		return fields[i]
	}
	return ""
}

// compareSortValues orders numbers (times, scores) as numbers and the rest as text.
func compareSortValues(a, b string) int {
	fa, errA := strconv.ParseFloat(a, 64)
	fb, errB := strconv.ParseFloat(b, 64)
	if errA == nil && errB == nil {
		return cmp.Compare(fa, fb)
	}
	return strings.Compare(a, b)
}

// externalContinue is the token for the page after one that took takenNative and
// takenLinks hits from the two queries, or "" when both are used up.
func externalContinue(native, links externalSide, takenNative, takenLinks int) string {
	n, nDone, nOK := externalSideCursor(native, takenNative)
	l, lDone, lOK := externalSideCursor(links, takenLinks)
	if !nOK || !lOK || (nDone && lDone) {
		return ""
	}
	return encodeExternalCursor(externalCursor{Native: n, Links: l})
}

// externalSideCursor returns where a query resumes after taken of its hits were
// shown, whether it has nothing more to give, and whether it can be resumed.
func externalSideCursor(s externalSide, taken int) (cursor []string, done, ok bool) {
	if s.query.req == nil || s.query.failed() {
		// Not run, or retried from the same place on the next page.
		return s.query.req.GetSearchAfter(), true, true
	}
	// derived is whether the cursor comes from a row, which must then have sort
	// values for the query to be resumed after it.
	derived := false
	switch {
	case taken > 0 && taken < len(s.hits):
		cursor, derived = s.hits[taken-1].sortFields, true
	case taken == 0 && len(s.hits) > 0:
		cursor = s.query.req.GetSearchAfter()
	default:
		// Every hit was shown, including the ones that were dropped as repeats
		// or of an unknown type, so resume after the last row of the answer.
		cursor = s.query.req.GetSearchAfter()
		if rows := s.query.res.GetRows(); len(rows) > 0 {
			cursor, derived = rows[len(rows)-1].GetSortFields(), true
		}
		// A query that gave nothing is used up whatever its total says: the
		// backend reports inexact totals on every page that has a cursor.
		rows := int64(len(s.query.res.GetRows()))
		done = rows == 0 || (rows < s.query.req.GetLimit() && s.query.res.GetTotalHitsExact())
	}
	return cursor, done, done || !derived || len(cursor) > 0
}

// typeFacet reports each external type under its own group and resource, and
// never externalresources. At most limit types with hits are listed, then the
// searched types without, like withEmptyTypes.
func typeFacet(native, linkTypeCounts []searchv0.FacetTerm, requested []string, types *externalTypes, limit int64) []searchv0.FacetTerm {
	counts := map[string]int64{}
	var order []string
	count := func(gr string, n int64) {
		if _, ok := counts[gr]; !ok {
			order = append(order, gr)
		}
		counts[gr] += n
	}
	for _, t := range native {
		if t.Value != externalResourceGroupResource {
			count(t.Value, t.Count)
		}
	}
	for _, t := range linkTypeCounts {
		if et, ok := types.byName[t.Value]; ok {
			count(et.groupResource(), t.Count)
		}
	}
	// Like withEmptyTypes, every searched type is listed, even without hits.
	for _, name := range requested {
		if et, ok := types.byName[name]; ok {
			count(et.groupResource(), 0)
		}
	}
	terms := make([]searchv0.FacetTerm, 0, len(order))
	for _, gr := range order {
		terms = append(terms, searchv0.FacetTerm{Value: gr, Count: counts[gr]})
	}
	slices.SortStableFunc(terms, func(a, b searchv0.FacetTerm) int {
		if a.Count != b.Count {
			return cmp.Compare(b.Count, a.Count)
		}
		if a.Count == 0 {
			return strings.Compare(a.Value, b.Value)
		}
		return 0
	})
	withHits := 0
	return slices.DeleteFunc(terms, func(t searchv0.FacetTerm) bool {
		if t.Count == 0 {
			return false
		}
		withHits++
		return int64(withHits) > limit
	})
}

func scoreOf(item searchv0.GlobalResultItem) float64 {
	if item.Score == nil {
		return 0
	}
	return *item.Score
}

func titleOf(item searchv0.GlobalResultItem) string {
	if item.Fields == nil {
		return ""
	}
	title, _ := item.Fields.Object[resource.SEARCH_FIELD_TITLE].(string)
	return title
}
