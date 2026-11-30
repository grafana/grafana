package search

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/runtime/schema"

	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	searchv0 "github.com/grafana/grafana/pkg/apis/search/v0alpha1"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

type decodedResults struct {
	items          []searchv0.ResultItem
	lastSortFields []string
}

// ToSearchResults lets custom endpoints reuse result decoding and row-based
// continuation before applying their own response metadata policy.
func ToSearchResults(res *resourcepb.ResourceSearchResponse, gvr schema.GroupVersionResource, kind string, limit int64) (*searchv0.SearchResults, error) {
	return searchResults(res, kindRef{group: gvr.Group, version: gvr.Version, resource: gvr.Resource, kind: kind}, limit)
}

// searchResults maps a backend search response into the public envelope.
//
// limit is the page size that was requested; it decides whether a continue
// token is offered, since the backend does not say whether more results exist.
func searchResults(res *resourcepb.ResourceSearchResponse, kind kindRef, limit int64) (*searchv0.SearchResults, error) {
	decoded, err := decodeResults(res, kind)
	if err != nil {
		return nil, err
	}

	out := &searchv0.SearchResults{
		TypeMeta: metaForKind(searchv0.KindSearchResults),
		Metadata: searchv0.ResultsMetadata{
			TotalHits:         res.GetTotalHits(),
			TotalHitsRelation: totalHitsRelation(res.GetTotalHitsExact()),
			Continue:          continueToken(len(decoded.items), decoded.lastSortFields, limit, res.GetTotalHitsExact()),
		},
		Items:  decoded.items,
		Facets: facets(res.GetFacet()),
	}
	return out, nil
}

// globalSearchResults is searchResults for the search across resource types,
// which also reports the types it left out.
func globalSearchResults(req *resourcepb.ResourceSearchRequest, res *resourcepb.ResourceSearchResponse, kind kindRef) (*searchv0.GlobalSearchResults, error) {
	results, err := searchResults(res, kind, req.Limit)
	if err != nil {
		return nil, err
	}
	if req.GetFacet()[resource.SEARCH_FIELD_GROUP_RESOURCE] != nil {
		results.Facets = withEmptyTypes(results.Facets, res)
	}
	// decodeResults makes one item per row, in order.
	items := make([]searchv0.GlobalResultItem, len(results.Items))
	for i, item := range results.Items {
		items[i] = searchv0.GlobalResultItem{ResultItem: item}
		if access := res.GetRows()[i].GetAccess(); len(access) > 0 {
			items[i].Access = maps.Clone(access)
		}
	}
	return &searchv0.GlobalSearchResults{
		TypeMeta: metaForKind(searchv0.KindGlobalSearchResults),
		Metadata: searchv0.GlobalResultsMetadata{
			ResultsMetadata: results.Metadata,
			SkippedTypes:    res.GetSkippedTypes(),
		},
		Items:       items,
		Facets:      results.Facets,
		FolderPaths: folderPaths(res.GetFolderPaths()),
	}, nil
}

// withEmptyTypes adds every searched type without results to the groupResource
// facet, with a count of 0, so a client can show all the types the search
// covers. A facet only counts the types it found. They come after the facet
// limit, so they never push out a type that has results.
func withEmptyTypes(facets map[string][]searchv0.FacetTerm, res *resourcepb.ResourceSearchResponse) map[string][]searchv0.FacetTerm {
	terms := facets[resource.SEARCH_FIELD_GROUP_RESOURCE]
	var empty []string
	// An older search server reports no kinds, so it adds nothing.
	for gr := range res.GetKinds() {
		found := slices.ContainsFunc(terms, func(t searchv0.FacetTerm) bool { return t.Value == gr })
		if !found && !slices.Contains(res.GetSkippedTypes(), gr) {
			empty = append(empty, gr)
		}
	}
	if len(empty) == 0 {
		return facets
	}
	slices.Sort(empty)
	for _, gr := range empty {
		terms = append(terms, searchv0.FacetTerm{Value: gr, Count: 0})
	}
	if facets == nil {
		facets = map[string][]searchv0.FacetTerm{}
	}
	facets[resource.SEARCH_FIELD_GROUP_RESOURCE] = terms
	return facets
}

func folderPaths(in map[string]*resourcepb.FolderPath) map[string][]searchv0.FolderPathItem {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string][]searchv0.FolderPathItem, len(in))
	for name, path := range in {
		items := make([]searchv0.FolderPathItem, 0, len(path.GetFolders()))
		for _, f := range path.GetFolders() {
			items = append(items, searchv0.FolderPathItem{Name: f.GetName(), Title: f.GetTitle(), Detached: f.GetDetached()})
		}
		out[name] = items
	}
	return out
}

// trashResults maps a backend search response into the trash envelope. No facets:
// trash never requests any, so the backend never returns any.
func trashResults(res *resourcepb.ResourceSearchResponse, kind kindRef, limit int64) (*searchv0.TrashResults, error) {
	decoded, err := decodeResults(res, kind)
	if err != nil {
		return nil, err
	}

	return &searchv0.TrashResults{
		TypeMeta: metaForKind(searchv0.KindTrashResults),
		Metadata: searchv0.ResultsMetadata{
			TotalHits:         res.GetTotalHits(),
			TotalHitsRelation: totalHitsRelation(res.GetTotalHitsExact()),
			Continue:          continueToken(len(decoded.items), decoded.lastSortFields, limit, res.GetTotalHitsExact()),
		},
		Items: decoded.items,
	}, nil
}

func totalHitsRelation(exact bool) searchv0.TotalHitsRelation {
	if exact {
		return searchv0.TotalHitsEqual
	}
	return searchv0.TotalHitsAtMost
}

// continueToken offers a cursor when more results may exist.
//
// A short page usually means the end, but not always: the backend may stop
// scanning before it runs out of matches, and it reports that by marking the
// total as inexact. Ending the walk there would leave those results
// unreachable, so only an exact total lets a short page finish. The cost is at
// most one extra empty page.
func continueToken(rowCount int, lastSortFields []string, limit int64, totalIsExact bool) string {
	// Translation always resolves a limit, so the zero check is only here to keep
	// the function honest if it is ever called directly.
	if limit <= 0 || rowCount == 0 {
		return ""
	}
	if int64(rowCount) < limit && totalIsExact {
		return ""
	}
	// The cursor is the last row's sort values. The backend returns them per row
	// and takes them back as SearchAfter, so the next page resumes at the point
	// this one stopped, in the same order. A row without them cannot be resumed
	// from, which happens when the query has no sort to position against.
	if len(lastSortFields) == 0 {
		return ""
	}
	return encodeContinue(lastSortFields)
}

func decodeResults(res *resourcepb.ResourceSearchResponse, kind kindRef) (decodedResults, error) {
	if res != nil && res.GetResultFormat() != resourcepb.ResourceSearchRequest_FIELD_VALUES {
		return decodedResults{}, fmt.Errorf("unsupported search result format %d", res.GetResultFormat())
	}
	// The search server reads manifests at runtime, so it can name kinds this
	// process does not know. An older server sends none.
	kind.reportedKinds = res.GetKinds()
	fields, rows := res.GetFields(), res.GetRows()
	items := make([]searchv0.ResultItem, 0, len(rows))
	for i, row := range rows {
		if row == nil || row.GetKey() == nil {
			return decodedResults{}, fmt.Errorf("field-value search result row %d has no resource key", i)
		}
		values, err := resource.DecodeSearchValues(fields, row)
		if err != nil {
			return decodedResults{}, fmt.Errorf("decoding field-value search result row %d: %w", i, err)
		}

		item := resultItem(kind, row.GetKey())
		if len(values) > 0 {
			item.Fields = &common.Unstructured{Object: values}
		}
		if row.Score != nil {
			score := row.GetScore()
			item.Score = &score
		}

		items = append(items, item)
	}

	var lastSortFields []string
	if len(rows) > 0 {
		lastSortFields = rows[len(rows)-1].GetSortFields()
	}
	return decodedResults{items: items, lastSortFields: lastSortFields}, nil
}

func resultItem(kind kindRef, key *resourcepb.ResourceKey) searchv0.ResultItem {
	group, resourceName, kindName := kind.group, kind.resource, kind.kind
	if kind.spansResourceTypes() {
		group, resourceName = key.GetGroup(), key.GetResource()
		// An unknown pair leaves the kind empty rather than borrowing another
		// result's: the group and resource still identify the object.
		var ok bool
		if kindName, ok = kind.reportedKinds[group+"/"+resourceName]; !ok {
			kindName = kind.kinds[schema.GroupResource{Group: group, Resource: resourceName}]
		}
	}
	return searchv0.ResultItem{
		Resource: searchv0.ResourceRef{
			Group:    group,
			Resource: resourceName,
			Kind:     kindName,
			Name:     key.GetName(),
		},
	}
}

func facets(in map[string]*resourcepb.ResourceSearchResponse_Facet) map[string][]searchv0.FacetTerm {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string][]searchv0.FacetTerm, len(in))
	for key, f := range in {
		// The backend reports the requested (public) field name in Field; the
		// map key is the physical field it aggregated on.
		name := f.GetField()
		if name == "" {
			name = key
		}
		terms := make([]searchv0.FacetTerm, 0, len(f.GetTerms()))
		for _, t := range f.GetTerms() {
			terms = append(terms, searchv0.FacetTerm{Value: t.GetTerm(), Count: t.GetCount()})
		}
		out[name] = terms
	}
	return out
}

// externalTypeResults merges the two responses of a global search split by
// splitByExternalType. Either request may be nil, when it was not run.
//
// Hits are ordered by score, then title, and the limit applies to the merged
// list. A continue token is offered from the last merged hit, but resuming both
// queries from one token is not coordinated: continuing across the two queries
// is out of scope, so later pages may repeat or skip hits.
func externalTypeResults(
	nativeReq *resourcepb.ResourceSearchRequest, nativeRes *resourcepb.ResourceSearchResponse,
	linksReq *resourcepb.ResourceSearchRequest, linksRes *resourcepb.ResourceSearchResponse,
	kind kindRef, types *externalTypes, limit int64,
) (*searchv0.GlobalSearchResults, error) {
	type hit struct {
		item       searchv0.GlobalResultItem
		sortFields []string
	}
	var hits []hit
	seen := map[string]bool{}
	add := func(item searchv0.GlobalResultItem, row *resourcepb.ResourceSearchRow) {
		key := item.Resource.Group + "/" + item.Resource.Resource + "/" + item.Resource.Name
		if seen[key] {
			return
		}
		seen[key] = true
		hits = append(hits, hit{item: item, sortFields: row.GetSortFields()})
	}

	out := &searchv0.GlobalSearchResults{
		TypeMeta: metaForKind(searchv0.KindGlobalSearchResults),
	}
	exact := true
	if nativeReq != nil {
		native, err := globalSearchResults(nativeReq, nativeRes, kind)
		if err != nil {
			return nil, err
		}
		for i, item := range native.Items {
			if item.Resource.Group+"/"+item.Resource.Resource == externalResourceGroupResource {
				continue
			}
			add(item, nativeRes.GetRows()[i])
		}
		out.Metadata.TotalHits += native.Metadata.TotalHits
		exact = exact && nativeRes.GetTotalHitsExact()
		out.Facets = native.Facets
		out.FolderPaths = native.FolderPaths
		out.Metadata.SkippedTypes = slices.DeleteFunc(native.Metadata.SkippedTypes, func(gr string) bool {
			return gr == externalResourceGroupResource
		})
	}

	var linkTypeCounts []searchv0.FacetTerm
	if linksReq != nil {
		links, err := globalSearchResults(linksReq, linksRes, kind)
		if err != nil {
			return nil, err
		}
		for i, item := range links.Items {
			t, ok := types.forLink(item.Resource.Name)
			if !ok {
				continue
			}
			item.Resource.Group, item.Resource.Resource = t.SearchGroup, t.SearchResource
			add(item, linksRes.GetRows()[i])
		}
		out.Metadata.TotalHits += links.Metadata.TotalHits
		exact = exact && linksRes.GetTotalHitsExact()
		linkTypeCounts = links.Facets[externalTypeField]
		for name, path := range links.FolderPaths {
			if out.FolderPaths == nil {
				out.FolderPaths = map[string][]searchv0.FolderPathItem{}
			}
			if _, ok := out.FolderPaths[name]; !ok {
				out.FolderPaths[name] = path
			}
		}
	}

	slices.SortStableFunc(hits, func(a, b hit) int {
		if sa, sb := scoreOf(a.item), scoreOf(b.item); sa != sb {
			return cmp.Compare(sb, sa)
		}
		return strings.Compare(titleOf(a.item), titleOf(b.item))
	})
	if limit > 0 && int64(len(hits)) > limit {
		hits = hits[:limit]
	}
	out.Items = make([]searchv0.GlobalResultItem, len(hits))
	for i, h := range hits {
		out.Items[i] = h.item
	}
	var lastSortFields []string
	if len(hits) > 0 {
		lastSortFields = hits[len(hits)-1].sortFields
	}
	out.Metadata.TotalHitsRelation = totalHitsRelation(exact)
	out.Metadata.Continue = continueToken(len(hits), lastSortFields, limit, exact)

	if nativeReq.GetFacet()[resource.SEARCH_FIELD_GROUP_RESOURCE] != nil || linksReq.GetFacet()[externalTypeField] != nil {
		if out.Facets == nil {
			out.Facets = map[string][]searchv0.FacetTerm{}
		}
		out.Facets[resource.SEARCH_FIELD_GROUP_RESOURCE] = typeFacet(out.Facets[resource.SEARCH_FIELD_GROUP_RESOURCE], linkTypeCounts, linksReq, types)
	}
	return out, nil
}

// typeFacet reports each external type under its own group and resource, and
// never externalresources.
func typeFacet(native, linkTypeCounts []searchv0.FacetTerm, linksReq *resourcepb.ResourceSearchRequest, types *externalTypes) []searchv0.FacetTerm {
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
	for _, r := range linksReq.GetOptions().GetFields() {
		if r.GetKey() != externalTypeField {
			continue
		}
		for _, name := range r.GetValues() {
			if et, ok := types.byName[name]; ok {
				count(et.groupResource(), 0)
			}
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
	return terms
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
