package search

import (
	"encoding/base64"
	"math"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	searchv0 "github.com/grafana/grafana/pkg/apis/search/v0alpha1"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

var dashboardsGVR = schema.GroupVersionResource{
	Group:    "dashboard.grafana.app",
	Version:  "v1beta1",
	Resource: "dashboards",
}

// fakeProvider declares a couple of kind-specific fields for tests.
type fakeProvider struct {
	fields []resource.SearchFieldDefinition
}

func (f *fakeProvider) Fields(schema.GroupVersionResource) []resource.SearchFieldDefinition {
	return f.fields
}
func (f *fakeProvider) PreferredVersion(string, string) string   { return "" }
func (f *fakeProvider) IndexAffectingHash(string, string) string { return "" }

func testProvider() resource.SearchFieldsProvider {
	return &fakeProvider{fields: []resource.SearchFieldDefinition{
		{
			Name:         "panel_type",
			Type:         resource.SearchFieldTypeString,
			Array:        true,
			Capabilities: []resource.SearchCapability{resource.SearchCapabilityFilter, resource.SearchCapabilityFacet, resource.SearchCapabilityRetrieve},
		},
		{
			Name:         "panel_title",
			Type:         resource.SearchFieldTypeString,
			Capabilities: []resource.SearchCapability{resource.SearchCapabilityText, resource.SearchCapabilityRetrieve},
		},
		{
			// non-string but filterable (shaped like alert-rule "paused").
			Name:         "paused",
			Type:         resource.SearchFieldTypeBoolean,
			Capabilities: []resource.SearchCapability{resource.SearchCapabilityFilter, resource.SearchCapabilityRetrieve},
		},
		{
			// non-string, filterable and sortable (shaped like alert-rule "panelID").
			Name:         "panel_id",
			Type:         resource.SearchFieldTypeInt64,
			Capabilities: []resource.SearchCapability{resource.SearchCapabilityFilter, resource.SearchCapabilitySort, resource.SearchCapabilityRetrieve},
		},
		{
			Name:         "ratio",
			Type:         resource.SearchFieldTypeDouble,
			Capabilities: []resource.SearchCapability{resource.SearchCapabilityFilter, resource.SearchCapabilityRetrieve},
		},
		{
			// numeric without the filter capability, so a range on it is refused.
			Name:         "weight",
			Type:         resource.SearchFieldTypeInt64,
			Capabilities: []resource.SearchCapability{resource.SearchCapabilityRetrieve},
		},
		{
			// string array with sort capability: exercises the Array half of the
			// scalar-string sort check.
			Name:         "contributors",
			Type:         resource.SearchFieldTypeString,
			Array:        true,
			Capabilities: []resource.SearchCapability{resource.SearchCapabilitySort, resource.SearchCapabilityRetrieve},
		},
	}}
}

func searchQuery(where *searchv0.WhereNode) *searchv0.SearchQuery {
	return &searchv0.SearchQuery{
		TypeMeta: metav1.TypeMeta{APIVersion: searchv0.APIVERSION, Kind: searchv0.KindSearchQuery},
		Where:    where,
	}
}

func TestTranslateSearchQuery_TextAndFilters(t *testing.T) {
	q := searchQuery(&searchv0.WhereNode{
		And: []searchv0.WhereNode{
			{Text: &searchv0.TextPredicate{Value: "cpu latency", Fields: []string{"title", "panel_title"}}},
			{Filter: &searchv0.FilterPredicate{Field: "folder", Operator: "In", Values: []string{"platform"}}},
			{Filter: &searchv0.FilterPredicate{Field: "panel_type", Operator: "NotIn", Values: []string{"row"}}},
		},
	})
	q.Facets = []string{"panel_type"}
	q.Sort = []searchv0.SortField{{Field: "title", Direction: "asc"}}
	q.Fields = []string{"title", "folder", "panel_type"}
	q.Limit = 42

	req, errs := TranslateSearchQuery(q, dashboardsGVR, "default", testProvider())
	require.Empty(t, errs)
	require.NotNil(t, req)

	assert.Equal(t, "cpu latency", req.Query)
	require.Len(t, req.QueryFields, 2)
	assert.Equal(t, "title", req.QueryFields[0].Name)
	assert.Equal(t, "panel_title", req.QueryFields[1].Name)
	// neutral boost so hits are scored (backend applies boost unconditionally).
	assert.Equal(t, float32(1), req.QueryFields[0].Boost)
	assert.Equal(t, float32(1), req.QueryFields[1].Boost)

	require.Len(t, req.Options.Fields, 2)
	assert.Equal(t, "folder", req.Options.Fields[0].Key)
	assert.Equal(t, "in", req.Options.Fields[0].Operator)
	assert.Equal(t, "panel_type", req.Options.Fields[1].Key)
	assert.Equal(t, "notin", req.Options.Fields[1].Operator)

	require.Len(t, req.SortBy, 1)
	assert.Equal(t, "title", req.SortBy[0].Field)
	assert.False(t, req.SortBy[0].Desc)

	assert.Equal(t, []string{"title", "folder", "panel_type"}, req.Fields)
	require.Contains(t, req.Facet, "panel_type")
	assert.Equal(t, int64(DefaultFacetLimit), req.Facet["panel_type"].Limit)

	assert.Equal(t, int64(42), req.Limit)
	assert.Equal(t, "default", req.Options.Key.Namespace)
	assert.Equal(t, "dashboards", req.Options.Key.Resource)
}

func TestTranslateSearchQuery_Regex(t *testing.T) {
	// A regex leaf on a keyword field, ANDed with a positive one that negates, so
	// both operators and the whole-pattern (including '*', which is a quantifier
	// here and must not be treated as a wildcard) are exercised in one pass.
	q := searchQuery(&searchv0.WhereNode{
		And: []searchv0.WhereNode{
			{Regex: &searchv0.RegexPredicate{Field: "folder", Pattern: "team-(a|b).*"}},
			{Regex: &searchv0.RegexPredicate{Field: "panel_type", Pattern: "row|graph", Negate: true}},
		},
	})

	req, errs := TranslateSearchQuery(q, dashboardsGVR, "default", testProvider())
	require.Empty(t, errs)
	require.Len(t, req.Options.Fields, 2)

	assert.Equal(t, "folder", req.Options.Fields[0].Key)
	assert.Equal(t, string(resource.OperatorRegex), req.Options.Fields[0].Operator)
	assert.Equal(t, []string{"team-(a|b).*"}, req.Options.Fields[0].Values)

	assert.Equal(t, "panel_type", req.Options.Fields[1].Key)
	assert.Equal(t, string(resource.OperatorNotRegex), req.Options.Fields[1].Operator)
	assert.Equal(t, []string{"row|graph"}, req.Options.Fields[1].Values)
}

func TestTranslateSearchQuery_SingleLeaf(t *testing.T) {
	q := searchQuery(&searchv0.WhereNode{Text: &searchv0.TextPredicate{Value: "cpu"}})
	req, errs := TranslateSearchQuery(q, dashboardsGVR, "default", testProvider())
	require.Empty(t, errs)
	assert.Equal(t, "cpu", req.Query)
	// default text field is title
	require.Len(t, req.QueryFields, 1)
	assert.Equal(t, resource.SEARCH_FIELD_TITLE, req.QueryFields[0].Name)
	assert.Equal(t, float32(1), req.QueryFields[0].Boost)
	// text query present -> no explicit sort (relevance order)
	assert.Empty(t, req.SortBy)
}

func TestTranslateSearchQuery_Defaults(t *testing.T) {
	q := searchQuery(nil) // match all
	req, errs := TranslateSearchQuery(q, dashboardsGVR, "default", testProvider())
	require.Empty(t, errs)
	assert.Empty(t, req.Query)
	// no text -> default sort by name asc
	require.Len(t, req.SortBy, 1)
	assert.Equal(t, resource.SEARCH_FIELD_NAME, req.SortBy[0].Field)
	// default return fields
	assert.Equal(t, []string{resource.SEARCH_FIELD_TITLE, resource.SEARCH_FIELD_FOLDER}, req.Fields)
	// default limit
	assert.Equal(t, int64(DefaultLimit), req.Limit)
}

func TestTranslateSearchQuery_LabelSelector(t *testing.T) {
	q := searchQuery(nil)
	q.LabelSelector = &metav1.LabelSelector{
		MatchLabels: map[string]string{"team": "platform"},
		MatchExpressions: []metav1.LabelSelectorRequirement{
			{Key: "env", Operator: metav1.LabelSelectorOpIn, Values: []string{"prod", "staging"}},
		},
	}
	req, errs := TranslateSearchQuery(q, dashboardsGVR, "default", testProvider())
	require.Empty(t, errs)
	require.Len(t, req.Options.Labels, 2)
	assert.Equal(t, "team", req.Options.Labels[0].Key)
	assert.Equal(t, "in", req.Options.Labels[0].Operator)
	assert.Equal(t, "env", req.Options.Labels[1].Key)
}

func TestTranslateSearchQuery_LimitClamp(t *testing.T) {
	q := searchQuery(nil)
	q.Limit = 10000
	req, errs := TranslateSearchQuery(q, dashboardsGVR, "default", testProvider())
	require.Empty(t, errs)
	assert.Equal(t, int64(MaxLimit), req.Limit)
}

func TestTranslateSearchQuery_ValidationErrors(t *testing.T) {
	tests := []struct {
		name      string
		mutate    func(*searchv0.SearchQuery)
		wantField string
	}{
		{
			name:      "wrong kind",
			mutate:    func(q *searchv0.SearchQuery) { q.Kind = "TrashQuery" },
			wantField: "kind",
		},
		{
			name: "multiple text leaves rejected",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{And: []searchv0.WhereNode{
					{Text: &searchv0.TextPredicate{Value: "a"}},
					{Text: &searchv0.TextPredicate{Value: "b"}},
				}}
			},
			wantField: "where.and[1].text",
		},
		{
			name: "label selector In with empty values",
			mutate: func(q *searchv0.SearchQuery) {
				q.LabelSelector = &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "env", Operator: metav1.LabelSelectorOpIn}}}
			},
			wantField: "labelSelector.matchExpressions[0].values",
		},
		{
			name: "or not supported",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Or: []searchv0.WhereNode{{Text: &searchv0.TextPredicate{Value: "x"}}}}
			},
			wantField: "where",
		},
		{
			name: "nested and",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{And: []searchv0.WhereNode{{And: []searchv0.WhereNode{{Text: &searchv0.TextPredicate{Value: "x"}}}}}}
			},
			wantField: "where.and[0]",
		},
		{
			name:      "empty and",
			mutate:    func(q *searchv0.SearchQuery) { q.Where = &searchv0.WhereNode{And: []searchv0.WhereNode{}} },
			wantField: "where.and",
		},
		{
			name: "two keys in one node",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Text: &searchv0.TextPredicate{Value: "x"}, Filter: &searchv0.FilterPredicate{Field: "folder", Operator: "In", Values: []string{"a"}}}
			},
			wantField: "where",
		},
		{
			name:      "empty text value",
			mutate:    func(q *searchv0.SearchQuery) { q.Where = &searchv0.WhereNode{Text: &searchv0.TextPredicate{Value: ""}} },
			wantField: "where.text.value",
		},
		{
			name: "duplicate text fields",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Text: &searchv0.TextPredicate{Value: "x", Fields: []string{"title", "title"}}}
			},
			wantField: "where.text.fields[1]",
		},
		{
			name: "text on non-text field",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Text: &searchv0.TextPredicate{Value: "x", Fields: []string{"folder"}}}
			},
			wantField: "where.text.fields[0]",
		},
		{
			name: "filter unknown field",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Filter: &searchv0.FilterPredicate{Field: "nope", Operator: "In", Values: []string{"a"}}}
			},
			wantField: "where.filter.field",
		},
		{
			// Trash fields exist in the index but are declared apart from the standard
			// ones, so live search must not see them.
			name: "filter on a trash field",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Filter: &searchv0.FilterPredicate{Field: "deleted_by", Operator: "In", Values: []string{"user:alice"}}}
			},
			wantField: "where.filter.field",
		},
		{
			name: "filter bad operator",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Filter: &searchv0.FilterPredicate{Field: "folder", Operator: "Equals", Values: []string{"a"}}}
			},
			wantField: "where.filter.operator",
		},
		{
			// A field holding one value cannot hold two, so this can never match. An
			// empty result would not tell the caller that.
			name: "All with several values on a field holding a single value",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Filter: &searchv0.FilterPredicate{Field: "folder", Operator: "All", Values: []string{"a", "b"}}}
			},
			wantField: "where.filter.operator",
		},
		{
			name: "filter wildcard value",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Filter: &searchv0.FilterPredicate{Field: "folder", Operator: "In", Values: []string{"a*"}}}
			},
			wantField: "where.filter.values[0]",
		},
		{
			name: "filter on labels",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Filter: &searchv0.FilterPredicate{Field: "labels", Operator: "In", Values: []string{"a"}}}
			},
			wantField: "where.filter.field",
		},
		{
			name:      "sort on non-sortable field",
			mutate:    func(q *searchv0.SearchQuery) { q.Sort = []searchv0.SortField{{Field: "panel_type"}} },
			wantField: "sort[0].field",
		},
		{
			name:      "sort on string array field",
			mutate:    func(q *searchv0.SearchQuery) { q.Sort = []searchv0.SortField{{Field: "contributors"}} },
			wantField: "sort[0].field",
		},
		{
			// Membership of an empty set is not the same as no filter at all, which is
			// what the backend would read it as.
			name: "filter with no values",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Filter: &searchv0.FilterPredicate{Field: "folder", Operator: "In"}}
			},
			wantField: "where.filter.values",
		},
		{
			name: "filter on a boolean field with a value that is not true or false",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Filter: &searchv0.FilterPredicate{Field: "paused", Operator: "In", Values: []string{"yes"}}}
			},
			wantField: "where.filter.values[0]",
		},
		{
			name: "filter on an integer field with a value that is not a number",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Filter: &searchv0.FilterPredicate{Field: "panel_id", Operator: "In", Values: []string{"ten"}}}
			},
			wantField: "where.filter.values[0]",
		},
		{
			name: "range without a bound",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Range: &searchv0.RangePredicate{Field: "panel_id"}}
			},
			wantField: "where.range",
		},
		{
			name: "range with both gt and gte",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Range: &searchv0.RangePredicate{Field: "panel_id", GT: new(1.0), GTE: new(2.0)}}
			},
			wantField: "where.range",
		},
		{
			name: "range on a boolean field",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Range: &searchv0.RangePredicate{Field: "paused", GT: new(1.0)}}
			},
			wantField: "where.range.field",
		},
		{
			name: "range on a string field",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Range: &searchv0.RangePredicate{Field: "folder", GT: new(1.0)}}
			},
			wantField: "where.range.field",
		},
		{
			name: "range on a field that cannot be filtered",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Range: &searchv0.RangePredicate{Field: "weight", GT: new(1.0)}}
			},
			wantField: "where.range.field",
		},
		{
			// The schema types every bound as a number, so an integer field has to
			// refuse the fractional ones itself.
			name: "fractional bound on an integer field",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Range: &searchv0.RangePredicate{Field: "panel_id", GT: new(1.5)}}
			},
			wantField: "where.range.gt",
		},
		{
			// float64 rounds MaxInt64 up to 2^63, so refusing it here beats a 400 from
			// the search server.
			name: "integer bound at the edge of what an int64 holds",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Range: &searchv0.RangePredicate{Field: "panel_id", LT: new(float64(math.MaxInt64))}}
			},
			wantField: "where.range.lt",
		},
		{
			name: "unknown field in a range",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Range: &searchv0.RangePredicate{Field: "nope", GT: new(1.0)}}
			},
			wantField: "where.range.field",
		},
		{
			name: "regex unknown field",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Regex: &searchv0.RegexPredicate{Field: "nope", Pattern: "a.*"}}
			},
			wantField: "where.regex.field",
		},
		{
			// A regex matches whole string terms, so a non-string field is refused.
			name: "regex on a numeric field",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Regex: &searchv0.RegexPredicate{Field: "panel_id", Pattern: "a.*"}}
			},
			wantField: "where.regex.field",
		},
		{
			name: "regex on a field that cannot be filtered",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Regex: &searchv0.RegexPredicate{Field: "panel_title", Pattern: "a.*"}}
			},
			wantField: "where.regex.field",
		},
		{
			name: "regex with an empty pattern",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Regex: &searchv0.RegexPredicate{Field: "folder", Pattern: ""}}
			},
			wantField: "where.regex.pattern",
		},
		{
			name: "whitespace-only text value",
			mutate: func(q *searchv0.SearchQuery) {
				q.Where = &searchv0.WhereNode{Text: &searchv0.TextPredicate{Value: "   "}}
			},
			wantField: "where.text.value",
		},
		{
			name:      "non-empty continue token with empty cursor",
			mutate:    func(q *searchv0.SearchQuery) { q.Continue = base64.RawURLEncoding.EncodeToString([]byte("[]")) },
			wantField: "continue",
		},
		{
			name:      "return non-retrievable field",
			mutate:    func(q *searchv0.SearchQuery) { q.Fields = []string{"managedBy"} },
			wantField: "fields[0]",
		},
		{
			name:      "facet on non-facetable field",
			mutate:    func(q *searchv0.SearchQuery) { q.Facets = []string{"folder"} },
			wantField: "facets[0]",
		},
		{
			name:      "negative limit",
			mutate:    func(q *searchv0.SearchQuery) { q.Limit = -1 },
			wantField: "limit",
		},
		{
			name: "label wildcard value still rejected",
			mutate: func(q *searchv0.SearchQuery) {
				q.LabelSelector = &metav1.LabelSelector{MatchLabels: map[string]string{"team": "a*"}}
			},
			wantField: "labelSelector.matchLabels",
		},
		{
			name: "label selector bad operator",
			mutate: func(q *searchv0.SearchQuery) {
				q.LabelSelector = &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "env", Operator: metav1.LabelSelectorOpExists}}}
			},
			wantField: "labelSelector.matchExpressions[0].operator",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := searchQuery(nil)
			tt.mutate(q)
			req, errs := TranslateSearchQuery(q, dashboardsGVR, "default", testProvider())
			assert.Nil(t, req)
			require.NotEmpty(t, errs)
			assert.Equal(t, tt.wantField, errs[0].Field)
		})
	}
}

func trashQuery(where *searchv0.WhereNode) *searchv0.TrashQuery {
	return &searchv0.TrashQuery{
		TypeMeta: metav1.TypeMeta{APIVersion: searchv0.APIVERSION, Kind: searchv0.KindTrashQuery},
		Where:    where,
	}
}

func TestTranslateTrashQuery_Defaults(t *testing.T) {
	q := trashQuery(nil)
	req, errs := TranslateTrashQuery(q, dashboardsGVR, "default")
	require.Empty(t, errs)
	assert.True(t, req.IsDeleted)
	// default sort deletion_time desc
	require.Len(t, req.SortBy, 1)
	assert.Equal(t, trashFieldDeletionTime, req.SortBy[0].Field)
	assert.True(t, req.SortBy[0].Desc)
	// deleted_rv always in return fields
	assert.Contains(t, req.Fields, trashFieldDeletedRV)
	assert.Equal(t, []string{trashFieldTitle, trashFieldFolder, trashFieldDeletedBy, trashFieldDeletionTime, trashFieldDeletedRV}, req.Fields)
}

func TestTranslateTrashQuery_SortByTitleAllowed(t *testing.T) {
	// title is text + sort in the trash field set, so sorting by it is valid.
	q := trashQuery(nil)
	q.Sort = []searchv0.SortField{{Field: trashFieldTitle, Direction: "asc"}}
	req, errs := TranslateTrashQuery(q, dashboardsGVR, "default")
	require.Empty(t, errs)
	require.Len(t, req.SortBy, 1)
	assert.Equal(t, trashFieldTitle, req.SortBy[0].Field)
	assert.False(t, req.SortBy[0].Desc)
}

// deletion_time is the order trash comes back in by default, so a caller has to be
// able to ask for it explicitly too.
func TestTranslateTrashQuery_SortByDeletionTimeAllowed(t *testing.T) {
	q := trashQuery(nil)
	q.Sort = []searchv0.SortField{{Field: trashFieldDeletionTime, Direction: "desc"}}
	req, errs := TranslateTrashQuery(q, dashboardsGVR, "default")
	require.Empty(t, errs)
	require.Len(t, req.SortBy, 1)
	assert.Equal(t, trashFieldDeletionTime, req.SortBy[0].Field)
	assert.True(t, req.SortBy[0].Desc)
}

// Kinds declare sortable numeric fields (dashboard usage counters, user
// lastSeenAt), and the index gives them doc values, so sorting on one is valid.
func TestTranslateSearchQuery_SortByNumericFieldAllowed(t *testing.T) {
	q := searchQuery(nil)
	q.Sort = []searchv0.SortField{{Field: "panel_id", Direction: "desc"}}
	req, errs := TranslateSearchQuery(q, dashboardsGVR, "default", testProvider())
	require.Empty(t, errs)
	require.Len(t, req.SortBy, 1)
	assert.Equal(t, "panel_id", req.SortBy[0].Field)
	assert.True(t, req.SortBy[0].Desc)
}

func TestTranslateTrashQuery_ExplicitFieldsAddDeletedRV(t *testing.T) {
	q := trashQuery(nil)
	q.Fields = []string{"title"}
	req, errs := TranslateTrashQuery(q, dashboardsGVR, "default")
	require.Empty(t, errs)
	assert.Equal(t, []string{"title", trashFieldDeletedRV}, req.Fields)
}

// Deleted documents keep their tags, so a caller listing trash can show them and
// narrow the list to one, exactly as live search does. Faceting and sorting are
// out: trash rejects facets outright, and ordering by a list of values has no
// defined meaning.
func TestTranslateTrashQuery_Tags(t *testing.T) {
	t.Run("returnable", func(t *testing.T) {
		q := trashQuery(nil)
		q.Fields = []string{trashFieldTitle, trashFieldTags}
		req, errs := TranslateTrashQuery(q, dashboardsGVR, "default")
		require.Empty(t, errs)
		assert.Equal(t, []string{trashFieldTitle, trashFieldTags, trashFieldDeletedRV}, req.Fields)
	})

	t.Run("filterable", func(t *testing.T) {
		q := trashQuery(&searchv0.WhereNode{
			Filter: &searchv0.FilterPredicate{Field: trashFieldTags, Operator: "In", Values: []string{"prod", "team-a"}},
		})
		req, errs := TranslateTrashQuery(q, dashboardsGVR, "default")
		require.Empty(t, errs)
		require.Len(t, req.Options.Fields, 1)
		assert.Equal(t, trashFieldTags, req.Options.Fields[0].Key)
		assert.Equal(t, "in", req.Options.Fields[0].Operator)
		assert.Equal(t, []string{"prod", "team-a"}, req.Options.Fields[0].Values)
	})

	t.Run("filterable with NotIn", func(t *testing.T) {
		q := trashQuery(&searchv0.WhereNode{
			Filter: &searchv0.FilterPredicate{Field: trashFieldTags, Operator: "NotIn", Values: []string{"prod"}},
		})
		req, errs := TranslateTrashQuery(q, dashboardsGVR, "default")
		require.Empty(t, errs)
		require.Len(t, req.Options.Fields, 1)
		assert.Equal(t, "notin", req.Options.Fields[0].Operator)
	})

	t.Run("not sortable", func(t *testing.T) {
		q := trashQuery(nil)
		q.Sort = []searchv0.SortField{{Field: trashFieldTags, Direction: "asc"}}
		req, errs := TranslateTrashQuery(q, dashboardsGVR, "default")
		assert.Nil(t, req)
		require.NotEmpty(t, errs)
		assert.Equal(t, "sort[0].field", errs[0].Field)
	})

	t.Run("not facetable", func(t *testing.T) {
		q := trashQuery(nil)
		q.Fields = []string{trashFieldTags}
		req, errs := TranslateTrashQuery(q, dashboardsGVR, "default")
		require.Empty(t, errs)
		assert.Empty(t, req.Facet, "trash never facets")
	})
}

func TestTranslateTrashQuery_TextAndFilter(t *testing.T) {
	q := trashQuery(&searchv0.WhereNode{
		And: []searchv0.WhereNode{
			{Text: &searchv0.TextPredicate{Value: "cpu"}},
			{Filter: &searchv0.FilterPredicate{Field: "deleted_by", Operator: "In", Values: []string{"user:u123"}}},
		},
	})
	req, errs := TranslateTrashQuery(q, dashboardsGVR, "default")
	require.Empty(t, errs)
	assert.Equal(t, "cpu", req.Query)
	require.Len(t, req.Options.Fields, 1)
	assert.Equal(t, "deleted_by", req.Options.Fields[0].Key)
	// A text query keeps relevance order; deletion_time desc is not forced.
	assert.Empty(t, req.SortBy)
}

func TestTranslateTrashQuery_ValidationErrors(t *testing.T) {
	tests := []struct {
		name      string
		mutate    func(*searchv0.TrashQuery)
		wantField string
	}{
		{
			name:      "wrong kind",
			mutate:    func(q *searchv0.TrashQuery) { q.Kind = searchv0.KindSearchQuery },
			wantField: "kind",
		},
		{
			name: "filter on disallowed field",
			mutate: func(q *searchv0.TrashQuery) {
				q.Where = &searchv0.WhereNode{Filter: &searchv0.FilterPredicate{Field: "title", Operator: "In", Values: []string{"a"}}}
			},
			wantField: "where.filter.field",
		},
		{
			name: "text on disallowed field",
			mutate: func(q *searchv0.TrashQuery) {
				q.Where = &searchv0.WhereNode{Text: &searchv0.TextPredicate{Value: "x", Fields: []string{"folder"}}}
			},
			wantField: "where.text.fields[0]",
		},
		{
			name:      "return disallowed field",
			mutate:    func(q *searchv0.TrashQuery) { q.Fields = []string{"panel_type"} },
			wantField: "fields[0]",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := trashQuery(nil)
			tt.mutate(q)
			req, errs := TranslateTrashQuery(q, dashboardsGVR, "default")
			assert.Nil(t, req)
			require.NotEmpty(t, errs)
			assert.Equal(t, tt.wantField, errs[0].Field)
		})
	}
}

func TestContinueToken_RoundTrip(t *testing.T) {
	assert.Empty(t, encodeContinue(nil))

	token := encodeContinue([]string{"a", "10", "x"})
	require.NotEmpty(t, token)

	got, err := decodeContinue(token)
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "10", "x"}, got)

	_, err = decodeContinue("!!!not-base64!!!")
	assert.Error(t, err)

	// A non-empty token that decodes to an empty cursor is invalid: encodeContinue
	// never emits one, so it can only be forged or corrupt.
	_, err = decodeContinue(base64.RawURLEncoding.EncodeToString([]byte("[]")))
	assert.Error(t, err)
	_, err = decodeContinue(base64.RawURLEncoding.EncodeToString([]byte("null")))
	assert.Error(t, err)
}

func TestTranslateSearchQuery_ContinueToken(t *testing.T) {
	q := searchQuery(nil)
	q.Continue = encodeContinue([]string{"cursor-value"})
	req, errs := TranslateSearchQuery(q, dashboardsGVR, "default", testProvider())
	require.Empty(t, errs)
	assert.Equal(t, []string{"cursor-value"}, req.SearchAfter)
}

// All asks the field to hold every value, which the backend expresses as "=".
func TestTranslateSearchQuery_FilterAll(t *testing.T) {
	t.Run("several values on a list field", func(t *testing.T) {
		q := searchQuery(&searchv0.WhereNode{
			Filter: &searchv0.FilterPredicate{Field: "tags", Operator: "All", Values: []string{"prod", "eu-west"}},
		})
		req, errs := TranslateSearchQuery(q, dashboardsGVR, "default", testProvider())
		require.Empty(t, errs)
		require.Len(t, req.Options.Fields, 1)
		assert.Equal(t, "tags", req.Options.Fields[0].Key)
		assert.Equal(t, "=", req.Options.Fields[0].Operator)
		assert.Equal(t, []string{"prod", "eu-west"}, req.Options.Fields[0].Values)
	})

	t.Run("one value means the same as In", func(t *testing.T) {
		q := searchQuery(&searchv0.WhereNode{
			Filter: &searchv0.FilterPredicate{Field: "folder", Operator: "All", Values: []string{"platform"}},
		})
		req, errs := TranslateSearchQuery(q, dashboardsGVR, "default", testProvider())
		require.Empty(t, errs)
		require.Len(t, req.Options.Fields, 1)
		assert.Equal(t, "in", req.Options.Fields[0].Operator)
	})
}

// Tags on trash are what prompted All, so check the shared validators give it
// there too.
func TestTranslateTrashQuery_FilterAll(t *testing.T) {
	t.Run("several tags", func(t *testing.T) {
		q := trashQuery(&searchv0.WhereNode{
			Filter: &searchv0.FilterPredicate{Field: trashFieldTags, Operator: "All", Values: []string{"prod", "team-a"}},
		})
		req, errs := TranslateTrashQuery(q, dashboardsGVR, "default")
		require.Empty(t, errs)
		require.Len(t, req.Options.Fields, 1)
		assert.Equal(t, "=", req.Options.Fields[0].Operator)
		assert.Equal(t, []string{"prod", "team-a"}, req.Options.Fields[0].Values)
	})

	t.Run("several folders is rejected", func(t *testing.T) {
		q := trashQuery(&searchv0.WhereNode{
			Filter: &searchv0.FilterPredicate{Field: trashFieldFolder, Operator: "All", Values: []string{"a", "b"}},
		})
		req, errs := TranslateTrashQuery(q, dashboardsGVR, "default")
		assert.Nil(t, req)
		require.NotEmpty(t, errs)
		assert.Equal(t, "where.filter.operator", errs[0].Field)
		assert.Contains(t, errs[0].Detail, trashFieldFolder)
	})

	t.Run("one tag means the same as In", func(t *testing.T) {
		q := trashQuery(&searchv0.WhereNode{
			Filter: &searchv0.FilterPredicate{Field: trashFieldTags, Operator: "All", Values: []string{"prod"}},
		})
		req, errs := TranslateTrashQuery(q, dashboardsGVR, "default")
		require.Empty(t, errs)
		require.Len(t, req.Options.Fields, 1)
		assert.Equal(t, "in", req.Options.Fields[0].Operator)
	})
}

// Boolean and numeric filters reach the backend as the strings it parses back,
// so the two sides have to agree on the spelling.
func TestTranslateSearchQuery_FilterOnNumberAndBooleanFields(t *testing.T) {
	for _, tc := range []struct {
		name     string
		filter   searchv0.FilterPredicate
		operator string
		values   []string
	}{
		{"boolean", searchv0.FilterPredicate{Field: "paused", Operator: "In", Values: []string{"true"}}, "in", []string{"true"}},
		{"boolean excluded", searchv0.FilterPredicate{Field: "paused", Operator: "NotIn", Values: []string{"false"}}, "notin", []string{"false"}},
		{"integer set", searchv0.FilterPredicate{Field: "panel_id", Operator: "In", Values: []string{"10", "20"}}, "in", []string{"10", "20"}},
		{"double", searchv0.FilterPredicate{Field: "ratio", Operator: "In", Values: []string{"0.5"}}, "in", []string{"0.5"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := searchQuery(nil)
			q.Where = &searchv0.WhereNode{Filter: &tc.filter}
			req, errs := TranslateSearchQuery(q, dashboardsGVR, "default", testProvider())
			require.Empty(t, errs)
			require.Len(t, req.Options.Fields, 1)
			assert.Equal(t, tc.filter.Field, req.Options.Fields[0].Key)
			assert.Equal(t, tc.operator, req.Options.Fields[0].Operator)
			assert.Equal(t, tc.values, req.Options.Fields[0].Values)
		})
	}
}

// Each bound becomes its own requirement, which the backend ANDs together like
// any other pair of field filters.
func TestTranslateSearchQuery_RangeLeaf(t *testing.T) {
	q := searchQuery(nil)
	q.Where = &searchv0.WhereNode{Range: &searchv0.RangePredicate{Field: "panel_id", GTE: new(10.0), LT: new(20.0)}}
	req, errs := TranslateSearchQuery(q, dashboardsGVR, "default", testProvider())
	require.Empty(t, errs)
	require.Len(t, req.Options.Fields, 2)
	// Bounds come out in a fixed order.
	assert.Equal(t, "gte", req.Options.Fields[0].Operator)
	assert.Equal(t, []string{"10"}, req.Options.Fields[0].Values, "a whole bound carries no decimal point, so an integer field accepts it")
	assert.Equal(t, "lt", req.Options.Fields[1].Operator)
	assert.Equal(t, []string{"20"}, req.Options.Fields[1].Values)
	for _, r := range req.Options.Fields {
		assert.Equal(t, "panel_id", r.Key)
	}
}

func TestTranslateSearchQuery_RangeOnDoubleKeepsFraction(t *testing.T) {
	q := searchQuery(nil)
	q.Where = &searchv0.WhereNode{Range: &searchv0.RangePredicate{Field: "ratio", GT: new(0.25)}}
	req, errs := TranslateSearchQuery(q, dashboardsGVR, "default", testProvider())
	require.Empty(t, errs)
	require.Len(t, req.Options.Fields, 1)
	assert.Equal(t, "gt", req.Options.Fields[0].Operator)
	assert.Equal(t, []string{"0.25"}, req.Options.Fields[0].Values)
}

// A range next to a text leaf and a filter leaf, which is how the alert rule
// list view asks its question.
func TestTranslateSearchQuery_RangeInsideAnd(t *testing.T) {
	q := searchQuery(nil)
	q.Where = &searchv0.WhereNode{And: []searchv0.WhereNode{
		{Text: &searchv0.TextPredicate{Value: "cpu"}},
		{Filter: &searchv0.FilterPredicate{Field: "paused", Operator: "In", Values: []string{"false"}}},
		{Range: &searchv0.RangePredicate{Field: "panel_id", GT: new(5.0)}},
	}}
	req, errs := TranslateSearchQuery(q, dashboardsGVR, "default", testProvider())
	require.Empty(t, errs)
	assert.Equal(t, "cpu", req.Query)
	require.Len(t, req.Options.Fields, 2)
	assert.Equal(t, "paused", req.Options.Fields[0].Key)
	assert.Equal(t, "panel_id", req.Options.Fields[1].Key)
	assert.Equal(t, "gt", req.Options.Fields[1].Operator)
}

// The high end of the int64 range is not exact as a float64, so both edges are
// worth pinning.
func TestTranslateSearchQuery_IntegerBoundEdges(t *testing.T) {
	for _, tc := range []struct {
		name   string
		bound  float64
		accept bool
	}{
		{"lowest int64", math.MinInt64, true},
		{"below the lowest int64", -math.Exp2(63) - 2048, false},
		{"highest whole float below 2^63", math.Exp2(63) - 1024, true},
		{"MaxInt64, which float64 rounds up to 2^63", math.MaxInt64, false},
		{"above int64", math.Exp2(64), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := searchQuery(nil)
			q.Where = &searchv0.WhereNode{Range: &searchv0.RangePredicate{Field: "panel_id", LT: &tc.bound}}
			_, errs := TranslateSearchQuery(q, dashboardsGVR, "default", testProvider())
			if tc.accept {
				require.Empty(t, errs)
				return
			}
			require.Len(t, errs, 1)
			assert.Equal(t, "where.range.lt", errs[0].Field)
		})
	}
}

// At the extremes FormatFloat's shortest form is neither parseable by the backend
// nor the number the caller sent.
func TestTranslateSearchQuery_BoundValuesSurviveTheHandover(t *testing.T) {
	for _, tc := range []struct {
		name  string
		field string
		bound float64
		want  string
	}{
		{"lowest int64", "panel_id", math.MinInt64, "-9223372036854775808"},
		{"largest float64 below 2^63", "panel_id", math.Exp2(63) - 1024, "9223372036854774784"},
		{"a value past 2^53", "panel_id", math.Exp2(53) + 2, "9007199254740994"},
		{"a small integer", "panel_id", 10, "10"},
		{"a whole bound on a double field", "ratio", 3, "3"},
		{"a fraction on a double field", "ratio", 0.25, "0.25"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := searchQuery(nil)
			q.Where = &searchv0.WhereNode{Range: &searchv0.RangePredicate{Field: tc.field, GTE: &tc.bound}}
			req, errs := TranslateSearchQuery(q, dashboardsGVR, "default", testProvider())
			require.Empty(t, errs)
			require.Len(t, req.Options.Fields, 1)
			require.Equal(t, []string{tc.want}, req.Options.Fields[0].Values)

			// A value ParseInt rejects would be a 400 the API layer should have caught.
			if tc.field == "panel_id" {
				_, err := strconv.ParseInt(tc.want, 10, 64)
				require.NoError(t, err)
			}
		})
	}
}

func TestTranslateSearchQuery_FolderTree(t *testing.T) {
	for _, gvr := range []schema.GroupVersionResource{
		dashboardsGVR,
		{Group: "folder.grafana.app", Version: "v1", Resource: "folders"},
	} {
		for _, values := range [][]string{{"team-a"}, {"team-a", "team-b"}, {"general"}} {
			t.Run(gvr.Resource+"/"+strconv.Itoa(len(values))+"/"+values[0], func(t *testing.T) {
				q := searchQuery(&searchv0.WhereNode{Filter: &searchv0.FilterPredicate{
					Field: resource.SEARCH_FIELD_FOLDER_TREE, Operator: "In", Values: values,
				}})
				req, errs := translateSearchQuery(q, gvr, "tenant-a", newFieldSet(gvr, nil, true))
				require.Empty(t, errs)
				require.Len(t, req.Options.Fields, 1)
				assert.Equal(t, resource.SEARCH_FIELD_FOLDER_TREE, req.Options.Fields[0].Key)
				assert.Equal(t, "in", req.Options.Fields[0].Operator)
				assert.Equal(t, values, req.Options.Fields[0].Values)
				assert.Equal(t, "tenant-a", req.Options.Key.Namespace)
				assert.Equal(t, gvr.Group, req.Options.Key.Group)
				assert.Equal(t, gvr.Resource, req.Options.Key.Resource)
				assert.Empty(t, req.Federated)
			})
		}
	}

	q := searchQuery(&searchv0.WhereNode{And: []searchv0.WhereNode{
		{Filter: &searchv0.FilterPredicate{Field: resource.SEARCH_FIELD_FOLDER_TREE, Operator: "In", Values: []string{"team-a"}}},
		{Filter: &searchv0.FilterPredicate{Field: "panel_type", Operator: "In", Values: []string{"timeseries"}}},
		{Text: &searchv0.TextPredicate{Value: "cpu"}},
	}})
	req, errs := translateSearchQuery(q, dashboardsGVR, "default", newFieldSet(dashboardsGVR, testProvider(), true))
	require.Empty(t, errs)
	assert.Equal(t, "cpu", req.Query)
	require.Len(t, req.Options.Fields, 2)
	assert.Equal(t, resource.SEARCH_FIELD_FOLDER_TREE, req.Options.Fields[0].Key)
	assert.Equal(t, "panel_type", req.Options.Fields[1].Key)
}

func TestTranslateSearchQuery_FolderTreeValidation(t *testing.T) {
	filter := func(operator searchv0.FilterOperator, values ...string) *searchv0.SearchQuery {
		return searchQuery(&searchv0.WhereNode{Filter: &searchv0.FilterPredicate{
			Field: resource.SEARCH_FIELD_FOLDER_TREE, Operator: operator, Values: values,
		}})
	}
	for _, tc := range []struct {
		name      string
		query     *searchv0.SearchQuery
		wantField string
	}{
		{"NotIn", filter("NotIn", "team-a"), "where.filter.operator"},
		{"All", filter("All", "team-a", "team-b"), "where.filter.operator"},
		{"empty values", filter("In"), "where.filter.values"},
		{"empty root", filter("In", "team-a", ""), "where.filter.values[1]"},
		{"wildcard", filter("In", "team-*"), "where.filter.values[0]"},
		{"regex", searchQuery(&searchv0.WhereNode{Regex: &searchv0.RegexPredicate{Field: resource.SEARCH_FIELD_FOLDER_TREE, Pattern: "team-.*"}}), "where.regex.field"},
		{"range", searchQuery(&searchv0.WhereNode{Range: &searchv0.RangePredicate{Field: resource.SEARCH_FIELD_FOLDER_TREE, GT: new(1.0)}}), "where.range.field"},
		{"text", searchQuery(&searchv0.WhereNode{Text: &searchv0.TextPredicate{Value: "cpu", Fields: []string{resource.SEARCH_FIELD_FOLDER_TREE}}}), "where.text.fields[0]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, errs := translateSearchQuery(tc.query, dashboardsGVR, "default", newFieldSet(dashboardsGVR, nil, true))
			assert.Nil(t, req)
			require.Len(t, errs, 1)
			assert.Equal(t, tc.wantField, errs[0].Field)
		})
	}
	for _, tc := range []struct {
		name      string
		mutate    func(*searchv0.SearchQuery)
		wantField string
	}{
		{"return", func(q *searchv0.SearchQuery) { q.Fields = []string{resource.SEARCH_FIELD_FOLDER_TREE} }, "fields[0]"},
		{"sort", func(q *searchv0.SearchQuery) {
			q.Sort = []searchv0.SortField{{Field: resource.SEARCH_FIELD_FOLDER_TREE}}
		}, "sort[0].field"},
		{"facet", func(q *searchv0.SearchQuery) { q.Facets = []string{resource.SEARCH_FIELD_FOLDER_TREE} }, "facets[0]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := searchQuery(nil)
			tc.mutate(q)
			_, errs := translateSearchQuery(q, dashboardsGVR, "default", newFieldSet(dashboardsGVR, nil, true))
			require.Len(t, errs, 1)
			assert.Equal(t, tc.wantField, errs[0].Field)
		})
	}
}

func TestTranslateSearchQuery_ManifestCannotEnableFolderTree(t *testing.T) {
	provider := &fakeProvider{fields: []resource.SearchFieldDefinition{{
		Name: resource.SEARCH_FIELD_FOLDER_TREE, Type: resource.SearchFieldTypeString,
		Capabilities: []resource.SearchCapability{resource.SearchCapabilityFilter, resource.SearchCapabilityRetrieve},
	}}}
	q := searchQuery(&searchv0.WhereNode{Filter: &searchv0.FilterPredicate{
		Field: resource.SEARCH_FIELD_FOLDER_TREE, Operator: "In", Values: []string{"team-a"},
	}})
	_, errs := TranslateSearchQuery(q, dashboardsGVR, "default", provider)
	require.Len(t, errs, 1)
	assert.Equal(t, "where.filter.field", errs[0].Field)
	assert.Contains(t, errs[0].Detail, "unknown field")

	q = searchQuery(nil)
	q.Fields = []string{resource.SEARCH_FIELD_FOLDER_TREE}
	_, errs = translateSearchQuery(q, dashboardsGVR, "default", newFieldSet(dashboardsGVR, provider, true))
	require.Len(t, errs, 1)
	assert.Equal(t, "fields[0]", errs[0].Field)
}

func TestTranslateGlobalSearchQuery_FolderTree(t *testing.T) {
	filter := func(operator searchv0.FilterOperator, values ...string) *searchv0.SearchQuery {
		return searchQuery(&searchv0.WhereNode{Filter: &searchv0.FilterPredicate{
			Field: resource.SEARCH_FIELD_FOLDER_TREE, Operator: operator, Values: values,
		}})
	}

	req, errs := TranslateGlobalSearchQuery(&searchv0.GlobalSearchQuery{SearchQuery: *filter("In", "a", "b")}, "default")
	require.Empty(t, errs)
	require.Len(t, req.Options.Fields, 1)
	assert.Equal(t, resource.SEARCH_FIELD_FOLDER_TREE, req.Options.Fields[0].Key)
	assert.Equal(t, "in", req.Options.Fields[0].Operator)
	assert.Equal(t, []string{"a", "b"}, req.Options.Fields[0].Values)

	for _, tc := range []struct {
		name      string
		q         *searchv0.SearchQuery
		wantField string
	}{
		{"NotIn", filter("NotIn", "a"), "where.filter.operator"},
		{"All", filter("All", "a"), "where.filter.operator"},
		{"All with several values, reported once", filter("All", "a", "b"), "where.filter.operator"},
		{"regex", searchQuery(&searchv0.WhereNode{Regex: &searchv0.RegexPredicate{Field: resource.SEARCH_FIELD_FOLDER_TREE, Pattern: "team-.*"}}), "where.regex.field"},
		{"negated regex", searchQuery(&searchv0.WhereNode{Regex: &searchv0.RegexPredicate{Field: resource.SEARCH_FIELD_FOLDER_TREE, Pattern: "team-.*", Negate: true}}), "where.regex.field"},
		{"an empty folder for the root", filter("In", "a", ""), "where.filter.values[1]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, errs := TranslateGlobalSearchQuery(&searchv0.GlobalSearchQuery{SearchQuery: *tc.q}, "default")
			require.Len(t, errs, 1, errs)
			assert.Equal(t, tc.wantField, errs[0].Field)
		})
	}

	t.Run("not on a search of one kind without opt-in", func(t *testing.T) {
		_, errs := TranslateSearchQuery(filter("In", "a"), dashboardsGVR, "default", testProvider())
		require.Len(t, errs, 1, errs)
		assert.Equal(t, "where.filter.field", errs[0].Field)
		assert.Contains(t, errs[0].Detail, "unknown field")
	})
}

// Global and per-kind search accept what the standard fields declare, and
// nothing more.
func TestTranslateSearchQuery_StandardFieldCapabilities(t *testing.T) {
	filter := func(f string) *searchv0.SearchQuery {
		return searchQuery(&searchv0.WhereNode{Filter: &searchv0.FilterPredicate{Field: f, Operator: "In", Values: []string{"x"}}})
	}
	timeRange := func(f string) *searchv0.SearchQuery {
		gt := 0.0
		return searchQuery(&searchv0.WhereNode{Range: &searchv0.RangePredicate{Field: f, GT: &gt}})
	}
	sortBy := func(f string) *searchv0.SearchQuery {
		return &searchv0.SearchQuery{TypeMeta: searchQuery(nil).TypeMeta, Sort: []searchv0.SortField{{Field: f, Direction: "asc"}}}
	}
	facet := func(f string) *searchv0.SearchQuery {
		return &searchv0.SearchQuery{TypeMeta: searchQuery(nil).TypeMeta, Facets: []string{f}}
	}
	for _, tc := range []struct {
		name  string
		q     *searchv0.SearchQuery
		valid bool
	}{
		{"filter manager.kind", filter(resource.SEARCH_FIELD_MANAGER_KIND), true},
		{"filter manager.id", filter(resource.SEARCH_FIELD_MANAGER_ID), true},
		{"filter updatedBy", filter(resource.SEARCH_FIELD_UPDATED_BY), true},
		{"range on created", timeRange(resource.SEARCH_FIELD_CREATED), true},
		{"sort by updated", sortBy(resource.SEARCH_FIELD_UPDATED), true},
		{"filter manager.allowEdits", filter(resource.SEARCH_FIELD_MANAGER_ALLOW_EDITS), false},
		{"sort by manager.allowEdits", sortBy(resource.SEARCH_FIELD_MANAGER_ALLOW_EDITS), false},
		{"facet manager.kind", facet(resource.SEARCH_FIELD_MANAGER_KIND), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := 1
			if tc.valid {
				want = 0
			}
			_, errs := TranslateSearchQuery(tc.q, dashboardsGVR, "default", testProvider())
			assert.Len(t, errs, want, errs)
			_, errs = TranslateGlobalSearchQuery(&searchv0.GlobalSearchQuery{SearchQuery: *tc.q}, "default")
			assert.Len(t, errs, want, errs)
		})
	}
}

func TestSplitByExternalType(t *testing.T) {
	sm := ExternalType{Name: "synthetic-monitoring", SearchGroup: "synthetic-monitoring", SearchResource: "checks"}
	other := ExternalType{Name: "other", SearchGroup: "other", SearchResource: "things"}
	types := newExternalTypes([]ExternalType{sm, other})
	const gr = resource.SEARCH_FIELD_GROUP_RESOURCE
	notLinks := &resourcepb.Requirement{Key: gr, Operator: "notin", Values: []string{externalResourceGroupResource}}
	folder := &resourcepb.Requirement{Key: resource.SEARCH_FIELD_FOLDER, Operator: "in", Values: []string{"f"}}
	typeIn := func(names ...string) *resourcepb.Requirement {
		return &resourcepb.Requirement{Key: externalTypeField, Operator: "in", Values: names}
	}
	req := func(fields ...*resourcepb.Requirement) *resourcepb.ResourceSearchRequest {
		return &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{Key: &resourcepb.ResourceKey{Namespace: "default", Group: "all", Resource: "all"}, Fields: fields},
		}
	}
	filter := func(op string, values ...string) *resourcepb.Requirement {
		return &resourcepb.Requirement{Key: gr, Operator: op, Values: values}
	}

	tests := []struct {
		name       string
		fields     []*resourcepb.Requirement
		wantNative []*resourcepb.Requirement // nil: the native query is not run
		wantLinks  []*resourcepb.Requirement // nil: the link query is not run
	}{
		{
			name:       "no filter searches everything",
			wantNative: []*resourcepb.Requirement{notLinks},
			wantLinks:  []*resourcepb.Requirement{typeIn("other", "synthetic-monitoring")},
		},
		{
			name:       "in with native and type groups searches both",
			fields:     []*resourcepb.Requirement{filter("in", "dashboard.grafana.app/dashboards", "other/things")},
			wantNative: []*resourcepb.Requirement{filter("in", "dashboard.grafana.app/dashboards"), notLinks},
			wantLinks:  []*resourcepb.Requirement{typeIn("other")},
		},
		{
			name:      "in with only type groups searches only links",
			fields:    []*resourcepb.Requirement{filter("in", "synthetic-monitoring/checks")},
			wantLinks: []*resourcepb.Requirement{typeIn("synthetic-monitoring")},
		},
		{
			name:       "in with only native groups skips the link query",
			fields:     []*resourcepb.Requirement{filter("in", "dashboard.grafana.app/dashboards")},
			wantNative: []*resourcepb.Requirement{filter("in", "dashboard.grafana.app/dashboards"), notLinks},
		},
		{
			name:       "notin removes the type and keeps the other values natively",
			fields:     []*resourcepb.Requirement{filter("notin", "synthetic-monitoring/checks", "folder.grafana.app/folders")},
			wantNative: []*resourcepb.Requirement{filter("notin", "folder.grafana.app/folders"), notLinks},
			wantLinks:  []*resourcepb.Requirement{typeIn("other")},
		},
		{
			name:       "notin of every type skips the link query",
			fields:     []*resourcepb.Requirement{filter("notin", "synthetic-monitoring/checks", "other/things")},
			wantNative: []*resourcepb.Requirement{notLinks},
		},
		{
			name:       "regex narrows the types by the whole group and resource",
			fields:     []*resourcepb.Requirement{filter("regex", "synthetic-monitoring/.*")},
			wantNative: []*resourcepb.Requirement{filter("regex", "synthetic-monitoring/.*"), notLinks},
			wantLinks:  []*resourcepb.Requirement{typeIn("synthetic-monitoring")},
		},
		{
			name:       "regex is anchored",
			fields:     []*resourcepb.Requirement{filter("regex", "checks")},
			wantNative: []*resourcepb.Requirement{filter("regex", "checks"), notLinks},
		},
		{
			name:       "regex matching no type skips the link query",
			fields:     []*resourcepb.Requirement{filter("regex", `dashboard\..*`)},
			wantNative: []*resourcepb.Requirement{filter("regex", `dashboard\..*`), notLinks},
		},
		{
			name:       "notregex removes the matching types",
			fields:     []*resourcepb.Requirement{filter("notregex", "other/.*")},
			wantNative: []*resourcepb.Requirement{filter("notregex", "other/.*"), notLinks},
			wantLinks:  []*resourcepb.Requirement{typeIn("synthetic-monitoring")},
		},
		{
			name:       "all with several values matches no type",
			fields:     []*resourcepb.Requirement{filter("=", "other/things", "dashboard.grafana.app/dashboards")},
			wantNative: []*resourcepb.Requirement{filter("=", "other/things", "dashboard.grafana.app/dashboards"), notLinks},
		},
		{
			name:       "other filters go to both queries",
			fields:     []*resourcepb.Requirement{folder, filter("in", "other/things", "dashboard.grafana.app/dashboards")},
			wantNative: []*resourcepb.Requirement{folder, filter("in", "dashboard.grafana.app/dashboards"), notLinks},
			wantLinks:  []*resourcepb.Requirement{folder, typeIn("other")},
		},
		{
			name:       "several type filters are intersected",
			fields:     []*resourcepb.Requirement{filter("in", "other/things", "synthetic-monitoring/checks"), filter("in", "other/things")},
			wantNative: nil,
			wantLinks:  []*resourcepb.Requirement{typeIn("other")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			native, links := splitByExternalType(req(tt.fields...), types)

			if tt.wantNative == nil {
				assert.Nil(t, native)
			} else if assert.NotNil(t, native) {
				assert.Equal(t, tt.wantNative, native.Options.Fields)
				assert.Equal(t, "all", native.Options.Key.Group)
			}
			if tt.wantLinks == nil {
				assert.Nil(t, links)
			} else if assert.NotNil(t, links) {
				assert.Equal(t, tt.wantLinks, links.Options.Fields)
				assert.Equal(t, externalResourceGroup, links.Options.Key.Group)
				assert.Equal(t, externalResourceResource, links.Options.Key.Resource)
				assert.Contains(t, links.Fields, externalTypeField)
			}
		})
	}
}
