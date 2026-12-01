package search

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc"

	searchv0 "github.com/grafana/grafana/pkg/apis/search/v0alpha1"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// testRow is one hit of a fake search response.
type testRow struct {
	key     *resourcepb.ResourceKey
	title   string
	extType string
	score   *float64
	sort    []string
}

func score(v float64) *float64 { return &v }

// rowsResponse builds a response with a title column and, when withType is set,
// an externalType column, like the per-resource index returns for links.
func rowsResponse(withType bool, total int64, exact bool, rows ...testRow) *resourcepb.ResourceSearchResponse {
	res := emptyResponse()
	res.Fields = []*resourcepb.ResourceSearchField{{Name: resource.SEARCH_FIELD_TITLE, Type: resourcepb.ResourceSearchField_STRING}}
	if withType {
		res.Fields = append(res.Fields, &resourcepb.ResourceSearchField{Name: externalTypeField, Type: resourcepb.ResourceSearchField_STRING})
	}
	for _, r := range rows {
		values := []*resourcepb.ResourceSearchValue{{StringValues: []string{r.title}}}
		if withType {
			values = append(values, &resourcepb.ResourceSearchValue{FieldIndex: 1, StringValues: []string{r.extType}})
		}
		res.Rows = append(res.Rows, &resourcepb.ResourceSearchRow{Key: r.key, Values: values, Score: r.score, SortFields: r.sort})
	}
	res.TotalHits, res.TotalHitsExact = total, exact
	return res
}

// fakeSearchPerIndex answers each request from the response (or error) for the
// index it reads, and records the requests and the contexts they came with.
type fakeSearchPerIndex struct {
	resps map[string]*resourcepb.ResourceSearchResponse
	errs  map[string]error
	got   []*resourcepb.ResourceSearchRequest
}

func (f *fakeSearchPerIndex) Search(_ context.Context, in *resourcepb.ResourceSearchRequest, _ ...grpc.CallOption) (*resourcepb.ResourceSearchResponse, error) {
	f.got = append(f.got, in)
	name := in.GetOptions().GetKey().GetResource()
	if err, ok := f.errs[name]; ok {
		return nil, err
	}
	if res, ok := f.resps[name]; ok {
		return res, nil
	}
	return emptyResponse(), nil
}

func (f *fakeSearchPerIndex) request(resourceName string) *resourcepb.ResourceSearchRequest {
	for _, r := range f.got {
		if r.GetOptions().GetKey().GetResource() == resourceName {
			return r
		}
	}
	return nil
}

func externalHandler(client SearchClient, types ...ExternalType) *Handler {
	return NewHandler(client, nil, noop.NewTracerProvider().Tracer("")).WithExternalTypes(fakeTypeLister{types: types})
}

// globalBody is a global search body with extra JSON members, such as a sort.
func globalBody(limit int, members ...string) string {
	body := `{"apiVersion": "` + searchv0.APIVERSION + `", "kind": "` + searchv0.KindSearchQuery + `", "limit": ` + strconv.Itoa(limit)
	for _, m := range members {
		body += ", " + m
	}
	return body + "}"
}

const dashboardsOnly = `"where": {"filter": {"field": "groupResource", "operator": "In", "values": ["dashboard.grafana.app/dashboards"]}}`
const sortUpdatedDesc = `"sort": [{"field": "updated", "direction": "desc"}]`

func TestGlobalHandler_ExternalTypes_KeepsTheOrderAndTokenOfASingleQuery(t *testing.T) {
	t.Run("native only", func(t *testing.T) {
		client := &fakeSearchPerIndex{resps: map[string]*resourcepb.ResourceSearchResponse{
			resource.GlobalSearchResource: rowsResponse(false, 5, true,
				testRow{key: dashboardKey("z"), title: "z", sort: []string{"z", "z", "id-z"}},
				testRow{key: dashboardKey("a"), title: "a", sort: []string{"a", "a", "id-a"}},
			),
		}}
		h := externalHandler(client, smType)

		out := globalResults(t, doGlobalRequest(t, h, globalBody(2, dashboardsOnly, `"sort": [{"field": "title", "direction": "desc"}]`)))

		assert.Equal(t, []string{"dashboard.grafana.app/dashboards/z", "dashboard.grafana.app/dashboards/a"}, itemRefs(out))
		assert.Equal(t, encodeContinue([]string{"a", "a", "id-a"}), out.Metadata.Continue)
		require.Len(t, client.got, 1)
	})

	t.Run("links only", func(t *testing.T) {
		client := &fakeSearchPerIndex{resps: map[string]*resourcepb.ResourceSearchResponse{
			externalResourceResource: rowsResponse(true, 9, true,
				testRow{key: linkKey("synthetic-monitoring-2"), title: "two", extType: "synthetic-monitoring", sort: []string{"2"}},
				testRow{key: linkKey("synthetic-monitoring-1"), title: "one", extType: "synthetic-monitoring", sort: []string{"1"}},
			),
		}}
		h := externalHandler(client, smType)

		out := globalResults(t, doGlobalRequest(t, h, globalBody(2,
			`"where": {"filter": {"field": "groupResource", "operator": "In", "values": ["synthetic-monitoring/checks"]}}`, sortUpdatedDesc)))

		assert.Equal(t, []string{"synthetic-monitoring/checks/synthetic-monitoring-2", "synthetic-monitoring/checks/synthetic-monitoring-1"}, itemRefs(out))
		assert.Equal(t, encodeContinue([]string{"1"}), out.Metadata.Continue)
	})
}

func TestGlobalHandler_ExternalTypes_MergesByTheRequestedSort(t *testing.T) {
	// The sort values are numbers: 10 must come before 9 when sorting descending.
	client := &fakeSearchPerIndex{resps: map[string]*resourcepb.ResourceSearchResponse{
		resource.GlobalSearchResource: rowsResponse(false, 2, true,
			testRow{key: dashboardKey("n1"), title: "zzz", sort: []string{"9", "n1"}},
			testRow{key: dashboardKey("n2"), title: "aaa", sort: []string{"3", "n2"}},
		),
		externalResourceResource: rowsResponse(true, 2, true,
			testRow{key: linkKey("synthetic-monitoring-l1"), title: "mmm", extType: "synthetic-monitoring", sort: []string{"10", "l1"}},
			testRow{key: linkKey("synthetic-monitoring-l2"), title: "bbb", extType: "synthetic-monitoring", sort: []string{"1", "l2"}},
		),
	}}
	h := externalHandler(client, smType)

	out := globalResults(t, doGlobalRequest(t, h, globalBody(10, sortUpdatedDesc)))

	assert.Equal(t, []string{
		"synthetic-monitoring/checks/synthetic-monitoring-l1",
		"dashboard.grafana.app/dashboards/n1",
		"dashboard.grafana.app/dashboards/n2",
		"synthetic-monitoring/checks/synthetic-monitoring-l2",
	}, itemRefs(out))
}

func TestGlobalHandler_ExternalTypes_MergesByScoreThenTitleWithoutASort(t *testing.T) {
	client := &fakeSearchPerIndex{resps: map[string]*resourcepb.ResourceSearchResponse{
		resource.GlobalSearchResource: rowsResponse(false, 2, true,
			testRow{key: dashboardKey("tie-b"), title: "b", score: score(2)},
			testRow{key: dashboardKey("low"), title: "a first by title", score: score(1)},
		),
		externalResourceResource: rowsResponse(true, 2, true,
			testRow{key: linkKey("synthetic-monitoring-top"), title: "z last by title", extType: "synthetic-monitoring", score: score(3)},
			testRow{key: linkKey("synthetic-monitoring-tie-a"), title: "a", extType: "synthetic-monitoring", score: score(2)},
		),
	}}
	h := externalHandler(client, smType)

	// A text query leaves the sort to the score.
	out := globalResults(t, doGlobalRequest(t, h, globalBody(10, `"where": {"text": {"value": "x"}}`)))

	assert.Equal(t, []string{
		"synthetic-monitoring/checks/synthetic-monitoring-top",
		"synthetic-monitoring/checks/synthetic-monitoring-tie-a",
		"dashboard.grafana.app/dashboards/tie-b",
		"dashboard.grafana.app/dashboards/low",
	}, itemRefs(out))
}

func TestGlobalHandler_ExternalTypes_LimitAppliesToTheMergedList(t *testing.T) {
	client := &fakeSearchPerIndex{resps: map[string]*resourcepb.ResourceSearchResponse{
		resource.GlobalSearchResource: rowsResponse(false, 3, true,
			testRow{key: dashboardKey("n1"), title: "n1", sort: []string{"6"}},
			testRow{key: dashboardKey("n2"), title: "n2", sort: []string{"4"}},
			testRow{key: dashboardKey("n3"), title: "n3", sort: []string{"2"}},
		),
		externalResourceResource: rowsResponse(true, 3, true,
			testRow{key: linkKey("synthetic-monitoring-l1"), title: "l1", extType: "synthetic-monitoring", sort: []string{"5"}},
			testRow{key: linkKey("synthetic-monitoring-l2"), title: "l2", extType: "synthetic-monitoring", sort: []string{"3"}},
			testRow{key: linkKey("synthetic-monitoring-l3"), title: "l3", extType: "synthetic-monitoring", sort: []string{"1"}},
		),
	}}
	h := externalHandler(client, smType)

	out := globalResults(t, doGlobalRequest(t, h, globalBody(3, sortUpdatedDesc)))

	assert.Equal(t, []string{
		"dashboard.grafana.app/dashboards/n1",
		"synthetic-monitoring/checks/synthetic-monitoring-l1",
		"dashboard.grafana.app/dashboards/n2",
	}, itemRefs(out))
	assert.EqualValues(t, 6, out.Metadata.TotalHits)
	assert.NotEmpty(t, out.Metadata.Continue)
}

// pagedIndex serves rows sorted by a numeric value descending, and resumes after
// the cursor like the search backend does.
type pagedIndex struct {
	rows map[string][]testRow // by resource, already in descending order
	// inexactAfterFirst reports the total as inexact on pages with a cursor, as
	// the backend does when it authorizes after ranking.
	inexactAfterFirst bool
}

func (p *pagedIndex) Search(_ context.Context, in *resourcepb.ResourceSearchRequest, _ ...grpc.CallOption) (*resourcepb.ResourceSearchResponse, error) {
	rows := p.rows[in.GetOptions().GetKey().GetResource()]
	var page []testRow
	for _, r := range rows {
		if len(in.SearchAfter) > 0 {
			after, _ := strconv.Atoi(in.SearchAfter[0])
			if v, _ := strconv.Atoi(r.sort[0]); v >= after {
				continue
			}
		}
		if int64(len(page)) < in.Limit {
			page = append(page, r)
		}
	}
	exact := !p.inexactAfterFirst || len(in.SearchAfter) == 0
	return rowsResponse(in.GetOptions().GetKey().GetResource() == externalResourceResource, int64(len(rows)), exact, page...), nil
}

func TestGlobalHandler_ExternalTypes_PagesAcrossTheMergedResults(t *testing.T) {
	var native, links []testRow
	var want []string
	for i := 12; i >= 1; i-- {
		v := strconv.Itoa(i)
		// The two indexes interleave unevenly, so a page takes a different number
		// of hits from each.
		if i%3 == 0 {
			name := "synthetic-monitoring-" + v
			links = append(links, testRow{key: linkKey(name), title: name, extType: "synthetic-monitoring", sort: []string{v}})
			want = append(want, "synthetic-monitoring/checks/"+name)
		} else {
			native = append(native, testRow{key: dashboardKey("d" + v), title: "d" + v, sort: []string{v}})
			want = append(want, "dashboard.grafana.app/dashboards/d"+v)
		}
	}
	h := externalHandler(&pagedIndex{rows: map[string][]testRow{resource.GlobalSearchResource: native, externalResourceResource: links}}, smType)

	var got []string
	token := ""
	for page := 0; page < 20; page++ {
		members := []string{sortUpdatedDesc}
		if token != "" {
			members = append(members, `"continue": "`+token+`"`)
		}
		out := globalResults(t, doGlobalRequest(t, h, globalBody(5, members...)))
		got = append(got, itemRefs(out)...)
		if token = out.Metadata.Continue; token == "" {
			break
		}
	}

	assert.Equal(t, want, got, "every hit once, in the merged order")
}

func TestGlobalHandler_ExternalTypes_PagesToTheEndWithInexactTotals(t *testing.T) {
	var native, links []testRow
	var want []string
	for i := 12; i >= 1; i-- {
		v := strconv.Itoa(i)
		// The two indexes interleave unevenly, so a page takes a different number
		// of hits from each.
		if i%3 == 0 {
			name := "synthetic-monitoring-" + v
			links = append(links, testRow{key: linkKey(name), title: name, extType: "synthetic-monitoring", sort: []string{v}})
			want = append(want, "synthetic-monitoring/checks/"+name)
		} else {
			native = append(native, testRow{key: dashboardKey("d" + v), title: "d" + v, sort: []string{v}})
			want = append(want, "dashboard.grafana.app/dashboards/d"+v)
		}
	}
	h := externalHandler(&pagedIndex{rows: map[string][]testRow{resource.GlobalSearchResource: native, externalResourceResource: links}, inexactAfterFirst: true}, smType)

	var got []string
	token := ""
	for page := 0; page < 20; page++ {
		members := []string{sortUpdatedDesc}
		if token != "" {
			members = append(members, `"continue": "`+token+`"`)
		}
		out := globalResults(t, doGlobalRequest(t, h, globalBody(5, members...)))
		got = append(got, itemRefs(out)...)
		next := out.Metadata.Continue
		require.NotEqual(t, token, next, "a token that repeats the last one never ends the walk")
		if token = next; token == "" {
			break
		}
	}
	require.Empty(t, token, "the walk ends")

	assert.Equal(t, want, got, "every hit once, in the merged order")
}

func TestGlobalHandler_ExternalTypes_AFailedLinkQueryKeepsTheNativeResults(t *testing.T) {
	client := &fakeSearchPerIndex{
		resps: map[string]*resourcepb.ResourceSearchResponse{
			resource.GlobalSearchResource: rowsResponse(false, 1, true, testRow{key: dashboardKey("d"), title: "d"}),
		},
		errs: map[string]error{externalResourceResource: errors.New("index is building")},
	}
	other := ExternalType{Name: "other", SearchGroup: "other", SearchResource: "things"}
	h := externalHandler(client, smType, other)

	out := globalResults(t, doGlobalRequest(t, h, globalBody(10)))

	assert.Equal(t, []string{"dashboard.grafana.app/dashboards/d"}, itemRefs(out))
	assert.ElementsMatch(t, []string{"other/things", "synthetic-monitoring/checks"}, out.Metadata.SkippedTypes)
}

func TestGlobalHandler_ExternalTypes_AFailedLinkQueryFailsASearchOfOnlyLinks(t *testing.T) {
	client := &fakeSearchPerIndex{errs: map[string]error{externalResourceResource: errors.New("index is building")}}
	h := externalHandler(client, smType)

	w := doGlobalRequest(t, h, globalBody(10,
		`"where": {"filter": {"field": "groupResource", "operator": "In", "values": ["synthetic-monitoring/checks"]}}`))

	assert.GreaterOrEqual(t, w.Code, http.StatusInternalServerError, w.Body.String())
}

func TestGlobalHandler_ExternalTypes_ReadsEachLinksTypeFromItsField(t *testing.T) {
	// Type names can contain hyphens, so a link of type "a" may be named like a
	// link of type "a-b".
	a := ExternalType{Name: "a", SearchGroup: "ga", SearchResource: "ra"}
	ab := ExternalType{Name: "a-b", SearchGroup: "gab", SearchResource: "rab"}
	client := &fakeSearchPerIndex{resps: map[string]*resourcepb.ResourceSearchResponse{
		externalResourceResource: rowsResponse(true, 3, true,
			testRow{key: linkKey("a-b-123"), title: "t1", extType: "a"},
			testRow{key: linkKey("a-9"), title: "t2", extType: "gone"},
			testRow{key: linkKey("a-8"), title: "t3", extType: "a-b"}, // a type the caller did not ask for
		),
	}}
	h := externalHandler(client, a, ab)

	out := globalResults(t, doGlobalRequest(t, h, globalBody(10,
		`"where": {"filter": {"field": "groupResource", "operator": "In", "values": ["ga/ra"]}}`)))

	links := client.request(externalResourceResource)
	require.NotNil(t, links)
	assert.Contains(t, links.Fields, externalTypeField)
	assert.Equal(t, []string{"ga/ra/a-b-123"}, itemRefs(out))
	assert.EqualValues(t, 1, out.Metadata.TotalHits, "hits of an unknown or unrequested type are not counted")
	require.NotNil(t, out.Items[0].Fields)
	assert.NotContains(t, out.Items[0].Fields.Object, externalTypeField, "only returned when the caller asked for it")
}

func TestGlobalHandler_ExternalTypes_FacetKeepsTheRequestedLimit(t *testing.T) {
	native := rowsResponse(false, 5, true)
	native.Facet = map[string]*resourcepb.ResourceSearchResponse_Facet{
		resource.SEARCH_FIELD_GROUP_RESOURCE: {Field: resource.SEARCH_FIELD_GROUP_RESOURCE, Terms: []*resourcepb.ResourceSearchResponse_TermFacet{
			{Term: "dashboard.grafana.app/dashboards", Count: 5},
		}},
	}
	links := rowsResponse(true, 5, true)
	links.Facet = map[string]*resourcepb.ResourceSearchResponse_Facet{
		externalTypeField: {Field: externalTypeField, Terms: []*resourcepb.ResourceSearchResponse_TermFacet{
			{Term: "synthetic-monitoring", Count: 3}, {Term: "other", Count: 2},
		}},
	}
	client := &fakeSearchPerIndex{resps: map[string]*resourcepb.ResourceSearchResponse{
		resource.GlobalSearchResource: native, externalResourceResource: links,
	}}
	other := ExternalType{Name: "other", SearchGroup: "other", SearchResource: "things"}
	h := externalHandler(client, smType, other)

	out := globalResults(t, doGlobalRequest(t, h, globalBody(10, `"facets": ["groupResource"]`, `"facetLimit": 1`)))

	// One term with hits, then the searched types without hits (none here).
	assert.Equal(t, []searchv0.FacetTerm{{Value: "dashboard.grafana.app/dashboards", Count: 5}}, out.Facets[resource.SEARCH_FIELD_GROUP_RESOURCE])
}

func TestGlobalHandler_ExternalTypes_CarriesTheCallersFiltersIntoTheLinkQuery(t *testing.T) {
	client := &fakeSearchPerIndex{}
	h := externalHandler(client, smType)

	globalResults(t, doGlobalRequest(t, h, globalBody(10,
		`"where": {"and": [{"text": {"value": "probe"}}, {"filter": {"field": "folder", "operator": "In", "values": ["team-a"]}}]}`)))

	links := client.request(externalResourceResource)
	require.NotNil(t, links)
	assert.Equal(t, "probe", links.Query)
	assert.Equal(t, []*resourcepb.Requirement{
		{Key: resource.SEARCH_FIELD_FOLDER, Operator: "in", Values: []string{"team-a"}},
		{Key: externalTypeField, Operator: "in", Values: []string{"synthetic-monitoring"}},
	}, links.Options.Fields)
}

func TestGlobalHandler_ExternalTypes_SkipsTheLinkQueryForNativeOnlyFilters(t *testing.T) {
	client := &fakeSearchPerIndex{}
	h := externalHandler(client, smType)

	globalResults(t, doGlobalRequest(t, h, globalBody(10, dashboardsOnly)))

	require.Len(t, client.got, 1)
	assert.Nil(t, client.request(externalResourceResource))
}

func TestGlobalHandler_ExternalTypes_KeepsOtherValuesOfNotInInTheNativeQuery(t *testing.T) {
	client := &fakeSearchPerIndex{}
	h := externalHandler(client, smType)

	globalResults(t, doGlobalRequest(t, h, globalBody(10,
		`"where": {"filter": {"field": "groupResource", "operator": "NotIn", "values": ["synthetic-monitoring/checks", "folder.grafana.app/folders"]}}`)))

	native := client.request(resource.GlobalSearchResource)
	require.NotNil(t, native)
	assert.Equal(t, []*resourcepb.Requirement{
		{Key: resource.SEARCH_FIELD_GROUP_RESOURCE, Operator: "notin", Values: []string{"folder.grafana.app/folders"}},
		{Key: resource.SEARCH_FIELD_GROUP_RESOURCE, Operator: "notin", Values: []string{externalResourceGroupResource}},
	}, native.Options.Fields)
	assert.Nil(t, client.request(externalResourceResource), "the only type is excluded")
}

func TestGlobalHandler_ExternalTypes_RegexNarrowsTheLinkQuery(t *testing.T) {
	other := ExternalType{Name: "other", SearchGroup: "other", SearchResource: "things"}
	client := &fakeSearchPerIndex{}
	h := externalHandler(client, smType, other)

	globalResults(t, doGlobalRequest(t, h, globalBody(10,
		`"where": {"regex": {"field": "groupResource", "pattern": "dashboard\\..*"}}`)))

	assert.Nil(t, client.request(externalResourceResource), "no type matches the pattern")

	client.got = nil
	globalResults(t, doGlobalRequest(t, h, globalBody(10,
		`"where": {"regex": {"field": "groupResource", "pattern": "synthetic-monitoring/.*"}}`)))

	links := client.request(externalResourceResource)
	require.NotNil(t, links)
	assert.Equal(t, []string{"synthetic-monitoring"}, links.Options.Fields[len(links.Options.Fields)-1].Values)
}

func TestGlobalHandler_ExternalTypes_ARawTokenAcrossTwoQueriesIsRejected(t *testing.T) {
	h := externalHandler(&fakeSearchPerIndex{}, smType)

	w := doGlobalRequest(t, h, globalBody(10, `"continue": "`+encodeContinue([]string{"x"})+`"`))

	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
}

func TestGlobalHandler_ExternalTypes_AFailedLinkQueryLeavesItsTypesOutOfTheFacet(t *testing.T) {
	native := rowsResponse(false, 2, true)
	native.Facet = map[string]*resourcepb.ResourceSearchResponse_Facet{
		resource.SEARCH_FIELD_GROUP_RESOURCE: {Field: resource.SEARCH_FIELD_GROUP_RESOURCE, Terms: []*resourcepb.ResourceSearchResponse_TermFacet{
			{Term: "dashboard.grafana.app/dashboards", Count: 2},
		}},
	}
	client := &fakeSearchPerIndex{
		resps: map[string]*resourcepb.ResourceSearchResponse{resource.GlobalSearchResource: native},
		errs:  map[string]error{externalResourceResource: errors.New("index is building")},
	}
	h := externalHandler(client, smType)

	out := globalResults(t, doGlobalRequest(t, h, globalBody(10, `"facets": ["groupResource"]`)))

	assert.Equal(t, []searchv0.FacetTerm{{Value: "dashboard.grafana.app/dashboards", Count: 2}}, out.Facets[resource.SEARCH_FIELD_GROUP_RESOURCE])
	assert.Equal(t, []string{"synthetic-monitoring/checks"}, out.Metadata.SkippedTypes)
}
