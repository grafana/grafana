package resource

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"iter"
	"net/http"
	"testing"
	"time"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/log/logtest"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	claims "github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/util/scheduler"
)

func TestShouldUseSearchForList(t *testing.T) {
	tests := map[string]struct {
		disableSearch   bool
		noRegistry      bool
		req             *resourcepb.ListRequest
		expectedAllowed bool
	}{
		"false when no search client": {
			disableSearch: true,
			req: &resourcepb.ListRequest{
				Source: resourcepb.ListRequest_STORE,
				Options: &resourcepb.ListOptions{
					Key:    &resourcepb.ResourceKey{Namespace: "nsx"},
					Fields: []*resourcepb.Requirement{{Key: "spec.foo"}},
				},
			},
			expectedAllowed: false,
		},
		"false when source is not store": {
			req: &resourcepb.ListRequest{
				Source: resourcepb.ListRequest_HISTORY,
				Options: &resourcepb.ListOptions{
					Key:    &resourcepb.ResourceKey{Namespace: "nsx"},
					Fields: []*resourcepb.Requirement{{Key: "spec.foo"}},
				},
			},
			expectedAllowed: false,
		},
		"false when no field or label selectors": {
			req: &resourcepb.ListRequest{
				Source: resourcepb.ListRequest_STORE,
				Options: &resourcepb.ListOptions{
					Key: &resourcepb.ResourceKey{Namespace: "nsx"},
				},
			},
			expectedAllowed: false,
		},
		"false when no selectors for a known resource": {
			req: &resourcepb.ListRequest{
				Source: resourcepb.ListRequest_STORE,
				Options: &resourcepb.ListOptions{
					Key: &resourcepb.ResourceKey{Namespace: "nsx", Group: "advisor.grafana.app", Resource: "advisors"},
				},
			},
			expectedAllowed: false,
		},
		"false when resource version is set": {
			req: &resourcepb.ListRequest{
				Source:          resourcepb.ListRequest_STORE,
				ResourceVersion: 42,
				Options: &resourcepb.ListOptions{
					Labels: []*resourcepb.Requirement{{Key: "test", Operator: "=", Values: []string{"true"}}},
					Key:    &resourcepb.ResourceKey{Namespace: "nsx", Group: "advisor.grafana.app", Resource: "advisors"},
				},
			},
			expectedAllowed: false,
		},
		"false when list has a name": {
			req: &resourcepb.ListRequest{
				Source: resourcepb.ListRequest_STORE,
				Options: &resourcepb.ListOptions{
					Labels: []*resourcepb.Requirement{{Key: "test", Operator: "=", Values: []string{"true"}}},
					Key:    &resourcepb.ResourceKey{Namespace: "nsx", Group: "advisor.grafana.app", Resource: "advisors", Name: "named"},
				},
			},
			expectedAllowed: false,
		},
		"false when keys only": {
			req: &resourcepb.ListRequest{
				Source:   resourcepb.ListRequest_STORE,
				KeysOnly: true,
				Options: &resourcepb.ListOptions{
					Labels: []*resourcepb.Requirement{{Key: "test", Operator: "=", Values: []string{"true"}}},
					Key:    &resourcepb.ResourceKey{Namespace: "nsx", Group: "advisor.grafana.app", Resource: "advisors"},
				},
			},
			expectedAllowed: false,
		},
		"false when the list is cross-namespace": {
			req: &resourcepb.ListRequest{
				Source: resourcepb.ListRequest_STORE,
				Options: &resourcepb.ListOptions{
					Key:    &resourcepb.ResourceKey{Group: "advisor.grafana.app"},
					Fields: []*resourcepb.Requirement{{Key: "spec.foo"}},
					Labels: []*resourcepb.Requirement{{Key: "has-rules", Operator: "=", Values: []string{"true"}}},
				},
			},
			expectedAllowed: false,
		},
		"true when store, labels only, and search client": {
			req: &resourcepb.ListRequest{
				Source: resourcepb.ListRequest_STORE,
				Options: &resourcepb.ListOptions{
					Key:    &resourcepb.ResourceKey{Namespace: "nsx", Group: "advisor.grafana.app"},
					Labels: []*resourcepb.Requirement{{Key: "alerting.grafana.app/has-rules", Operator: "=", Values: []string{"true"}}},
				},
			},
			expectedAllowed: true,
		},
		"false when version match exact": {
			req: &resourcepb.ListRequest{
				Source:         resourcepb.ListRequest_STORE,
				VersionMatchV2: resourcepb.ResourceVersionMatchV2_Exact,
				Options: &resourcepb.ListOptions{
					Key:    &resourcepb.ResourceKey{Namespace: "nsx"},
					Fields: []*resourcepb.Requirement{{Key: "spec.foo"}},
				},
			},
			expectedAllowed: false,
		},
		"false when version match not older than": {
			req: &resourcepb.ListRequest{
				Source:         resourcepb.ListRequest_STORE,
				VersionMatchV2: resourcepb.ResourceVersionMatchV2_NotOlderThan,
				Options: &resourcepb.ListOptions{
					Key:    &resourcepb.ResourceKey{Namespace: "nsx"},
					Fields: []*resourcepb.Requirement{{Key: "spec.foo"}},
				},
			},
			expectedAllowed: false,
		},
		"true when store, fields, and search client": {
			req: &resourcepb.ListRequest{
				Source: resourcepb.ListRequest_STORE,
				Options: &resourcepb.ListOptions{
					Key:    &resourcepb.ResourceKey{Namespace: "nsx", Group: "advisor.grafana.app", Resource: "advisors"},
					Fields: []*resourcepb.Requirement{{Key: "spec.foo"}},
				},
			},
			expectedAllowed: true,
		},
		"false when group has no kinds in manifest": {
			req: &resourcepb.ListRequest{
				Source: resourcepb.ListRequest_STORE,
				Options: &resourcepb.ListOptions{
					Key:    &resourcepb.ResourceKey{Namespace: "nsx", Group: "provisioning.grafana.app"},
					Fields: []*resourcepb.Requirement{{Key: "spec.foo"}},
				},
			},
			expectedAllowed: false,
		},
		"false when fields are selected on a group with no manifest": {
			req: &resourcepb.ListRequest{
				Source: resourcepb.ListRequest_STORE,
				Options: &resourcepb.ListOptions{
					Key:    &resourcepb.ResourceKey{Namespace: "nsx", Group: "mobile.ext.grafana.app", Resource: "mobileusersettings"},
					Fields: []*resourcepb.Requirement{{Key: "spec.foo", Operator: "=", Values: []string{"bar"}}},
				},
			},
			expectedAllowed: false,
		},
		"true when labels only on a group with no manifest": {
			req: &resourcepb.ListRequest{
				Source: resourcepb.ListRequest_STORE,
				Options: &resourcepb.ListOptions{
					Key:    &resourcepb.ResourceKey{Namespace: "nsx", Group: "mobile.ext.grafana.app", Resource: "mobileusersettings"},
					Labels: []*resourcepb.Requirement{{Key: "only", Operator: "=", Values: []string{"last"}}},
				},
			},
			expectedAllowed: true,
		},
		"false when no selectors and a resource has no manifest": {
			req: &resourcepb.ListRequest{
				Source: resourcepb.ListRequest_STORE,
				Options: &resourcepb.ListOptions{
					Key: &resourcepb.ResourceKey{Namespace: "nsx", Group: "mobile.ext.grafana.app", Resource: "mobileusersettings"},
				},
			},
			expectedAllowed: false,
		},
		"false when continuing a list that started on the store scan": {
			req: &resourcepb.ListRequest{
				Source:        resourcepb.ListRequest_STORE,
				NextPageToken: ContinueToken{Namespace: "nsx", Name: "item-42", ResourceVersion: 7}.String(),
				Options: &resourcepb.ListOptions{
					Key:    &resourcepb.ResourceKey{Namespace: "nsx", Group: "mobile.ext.grafana.app", Resource: "mobileusersettings"},
					Labels: []*resourcepb.Requirement{{Key: "only", Operator: "=", Values: []string{"last"}}},
				},
			},
			expectedAllowed: false,
		},
		"false when continuing a list that started on the SQL store scan": {
			req: &resourcepb.ListRequest{
				Source: resourcepb.ListRequest_STORE,
				// The SQL backend records a row offset, not a name, and under a key this
				// package does not decode.
				NextPageToken: base64.StdEncoding.EncodeToString([]byte(`{"o":500,"v":7}`)),
				Options: &resourcepb.ListOptions{
					Key:    &resourcepb.ResourceKey{Namespace: "nsx", Group: "mobile.ext.grafana.app", Resource: "mobileusersettings"},
					Labels: []*resourcepb.Requirement{{Key: "only", Operator: "=", Values: []string{"last"}}},
				},
			},
			expectedAllowed: false,
		},
		"true when continuing a list that started on search": {
			req: &resourcepb.ListRequest{
				Source:        resourcepb.ListRequest_STORE,
				NextPageToken: ContinueToken{SearchAfter: []string{"s1"}, ResourceVersion: 7}.String(),
				Options: &resourcepb.ListOptions{
					Key:    &resourcepb.ResourceKey{Namespace: "nsx", Group: "mobile.ext.grafana.app", Resource: "mobileusersettings"},
					Labels: []*resourcepb.Requirement{{Key: "only", Operator: "=", Values: []string{"last"}}},
				},
			},
			expectedAllowed: true,
		},
		"true when a kind outside the compiled-in manifests declares the field": {
			req: &resourcepb.ListRequest{
				Source: resourcepb.ListRequest_STORE,
				Options: &resourcepb.ListOptions{
					Key:    &resourcepb.ResourceKey{Namespace: "nsx", Group: "mobile.ext.grafana.app", Resource: "mobileverificationtokens"},
					Fields: []*resourcepb.Requirement{{Key: "spec.token", Operator: "=", Values: []string{"t1"}}},
				},
			},
			expectedAllowed: true,
		},
		"false when the kind declares no such field": {
			req: &resourcepb.ListRequest{
				Source: resourcepb.ListRequest_STORE,
				Options: &resourcepb.ListOptions{
					Key:    &resourcepb.ResourceKey{Namespace: "nsx", Group: "advisor.grafana.app", Resource: "advisors"},
					Fields: []*resourcepb.Requirement{{Key: "spec.undeclared", Operator: "=", Values: []string{"x"}}},
				},
			},
			expectedAllowed: false,
		},
		"false when one of several fields is undeclared": {
			req: &resourcepb.ListRequest{
				Source: resourcepb.ListRequest_STORE,
				Options: &resourcepb.ListOptions{
					Key: &resourcepb.ResourceKey{Namespace: "nsx", Group: "advisor.grafana.app", Resource: "advisors"},
					Fields: []*resourcepb.Requirement{
						{Key: "spec.foo", Operator: "=", Values: []string{"bar"}},
						{Key: "spec.undeclared", Operator: "=", Values: []string{"x"}},
					},
				},
			},
			expectedAllowed: false,
		},
		"false when no declarations are available": {
			noRegistry: true,
			req: &resourcepb.ListRequest{
				Source: resourcepb.ListRequest_STORE,
				Options: &resourcepb.ListOptions{
					Key:    &resourcepb.ResourceKey{Namespace: "nsx", Group: "advisor.grafana.app", Resource: "advisors"},
					Fields: []*resourcepb.Requirement{{Key: "spec.foo", Operator: "=", Values: []string{"bar"}}},
				},
			},
			expectedAllowed: false,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			s := &server{}
			if !tc.disableSearch {
				s.searchClient = &stubSearchClient{}
			}
			if !tc.noRegistry {
				// Stands in for what a manifest watcher would load, including a kind this
				// binary was not compiled with.
				s.manifestSearchFields = NewSearchFieldsRegistry(map[LowerGroupResource][]string{
					NewLowerGroupResource("advisor.grafana.app", "advisors"):                    {"spec.foo"},
					NewLowerGroupResource("mobile.ext.grafana.app", "mobileverificationtokens"): {"spec.token"},
				}, nil, nil)
			}

			require.Equal(t, tc.expectedAllowed, s.shouldUseSearchForList(tc.req))
		})
	}
}

func TestFilterSelectors(t *testing.T) {
	tests := map[string]struct {
		req           *resourcepb.ListRequest
		wantFieldKeys []string
	}{
		"removes metadata.namespace and keep valid field": {
			req: &resourcepb.ListRequest{
				Options: &resourcepb.ListOptions{
					Key: &resourcepb.ResourceKey{Namespace: "nsx"},
					Fields: []*resourcepb.Requirement{
						{Key: "metadata.namespace", Operator: "=", Values: []string{"ns"}},
						{Key: "spec.foo", Operator: "="},
					},
				},
			},
			wantFieldKeys: []string{"spec.foo"},
		},
		"removes multiple unsupported fields": {
			req: &resourcepb.ListRequest{
				Options: &resourcepb.ListOptions{
					Key: &resourcepb.ResourceKey{Namespace: "nsx"},
					Fields: []*resourcepb.Requirement{
						{Key: "metadata.namespace", Operator: "=", Values: []string{"ns", "other"}},
						{Key: "spec.foo", Operator: "!="},
					},
				},
			},
			wantFieldKeys: []string{},
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			out := filterSelectors(tc.req)

			gotKeys := make([]string, 0, len(out.Options.Fields))
			for _, f := range out.Options.Fields {
				gotKeys = append(gotKeys, f.Key)
			}
			require.Equal(t, tc.wantFieldKeys, gotKeys)
		})
	}
}

func TestFilterSelectors_Labels(t *testing.T) {
	req := &resourcepb.ListRequest{
		Options: &resourcepb.ListOptions{
			Key: &resourcepb.ResourceKey{Namespace: "nsx"},
			Labels: []*resourcepb.Requirement{
				{Key: "keep-equals", Operator: "="},
				{Key: "keep-double-equals", Operator: "=="},
				{Key: "keep-in", Operator: "in"},
				{Key: "keep-notin", Operator: "notin"},
				{Key: "drop-not-equals", Operator: "!="},
				{Key: "drop-exists", Operator: "exists"},
			},
		},
	}

	got := make([]string, 0, len(req.Options.Labels))
	for _, l := range filterSelectors(req).Options.Labels {
		got = append(got, l.Key)
	}
	require.Equal(t, []string{"keep-equals", "keep-double-equals", "keep-in", "keep-notin"}, got)
}

func TestTokenFromOtherListPath(t *testing.T) {
	searchToken := &ContinueToken{SearchAfter: []string{"s1"}, ResourceVersion: 100}
	scanToken := &ContinueToken{Name: "a", ResourceVersion: 100}
	// The SQL backend records a row offset under a key this type does not decode, so
	// its token looks empty here and still has to count as a store token.
	sqlScanToken := &ContinueToken{ResourceVersion: 100}

	require.False(t, tokenFromOtherListPath(searchToken, true))
	require.True(t, tokenFromOtherListPath(searchToken, false))
	require.True(t, tokenFromOtherListPath(scanToken, true))
	require.False(t, tokenFromOtherListPath(scanToken, false))
	require.True(t, tokenFromOtherListPath(sqlScanToken, true))
	require.False(t, tokenFromOtherListPath(sqlScanToken, false))
}

func TestDecodeSearchListPage(t *testing.T) {
	const resourceVersion = int64(1958241239561142273)
	key := &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res", Name: "a"}
	want := []listSearchRow{{key: key, resourceVersion: resourceVersion, sortFields: []string{"title", "a"}}}
	response := &resourcepb.ResourceSearchResponse{
		ResultFormat:    resourcepb.ResourceSearchRequest_FIELD_VALUES,
		ResourceVersion: 100,
		Rows: []*resourcepb.ResourceSearchRow{{
			Key: key, ResourceVersion: resourceVersion, SortFields: []string{"title", "a"},
		}},
	}
	for _, listRV := range []int64{0, 50} {
		t.Run(fmt.Sprintf("listRV=%d", listRV), func(t *testing.T) {
			page, err := decodeSearchListPage(response, listRV)
			require.NoError(t, err)
			require.Equal(t, want, page.rows)
			if listRV == 0 {
				require.Equal(t, response.ResourceVersion, page.resourceVersion)
			} else {
				require.Equal(t, listRV, page.resourceVersion)
			}
		})
	}
}

func TestDecodeSearchListPageRejectsMalformedResponses(t *testing.T) {
	for _, test := range []struct {
		name     string
		response *resourcepb.ResourceSearchResponse
	}{
		{name: "nil response"},
		{
			name:     "unsupported format",
			response: &resourcepb.ResourceSearchResponse{ResultFormat: resourcepb.ResourceSearchRequest_ResultFormat(99)},
		},
		{
			name:     "unspecified format",
			response: &resourcepb.ResourceSearchResponse{},
		},
		{
			name:     "resource table format",
			response: &resourcepb.ResourceSearchResponse{ResultFormat: resourcepb.ResourceSearchRequest_RESOURCE_TABLE},
		},
		{
			name: "nil field-value row",
			response: &resourcepb.ResourceSearchResponse{
				ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
				Rows:         []*resourcepb.ResourceSearchRow{nil},
			},
		},
		{
			name: "field-value row without key",
			response: &resourcepb.ResourceSearchResponse{
				ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
				Rows:         []*resourcepb.ResourceSearchRow{{}},
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := decodeSearchListPage(test.response, 0)
			require.Error(t, err)
		})
	}
}

func TestListWithSelectors(t *testing.T) {
	searchServerRv := int64(100)

	t.Run("label selectors reach search unprefixed, fields are prefixed", func(t *testing.T) {
		ctx := identity.WithServiceIdentityContext(t.Context(), 1)
		searchClient := &stubSearchClient{resp: &resourcepb.ResourceSearchResponse{ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES, ResourceVersion: searchServerRv}}
		s := createTestServer(searchClient, 1024)
		req := &resourcepb.ListRequest{
			Limit: 10,
			Options: &resourcepb.ListOptions{
				Key:    &resourcepb.ResourceKey{Namespace: "nsx"},
				Fields: []*resourcepb.Requirement{{Key: "spec.foo", Operator: "=", Values: []string{"bar"}}},
				Labels: []*resourcepb.Requirement{{Key: "alerting.grafana.app/has-rules", Operator: "=", Values: []string{"true"}}},
			},
		}

		_, err := s.listWithSelectors(ctx, req)
		require.NoError(t, err)
		require.NotNil(t, searchClient.last)
		// The search backend prefixes label keys itself, so they are passed through.
		require.Equal(t, "alerting.grafana.app/has-rules", searchClient.last.Options.Labels[0].Key)
		require.Equal(t, SEARCH_SELECTABLE_FIELDS_PREFIX+"spec.foo", searchClient.last.Options.Fields[0].Key)
		require.Equal(t, []string{SEARCH_FIELD_RV, SEARCH_FIELD_FOLDER}, searchClient.last.Fields)
		require.Equal(t, resourcepb.ResourceSearchRequest_FIELD_VALUES, searchClient.last.ResultFormat)
	})

	t.Run("returns a search status error", func(t *testing.T) {
		ctx := identity.WithServiceIdentityContext(t.Context(), 1)
		result := NewBadRequestError("search failed")
		st, err := status.New(codes.InvalidArgument, result.Message).WithDetails(result)
		require.NoError(t, err)
		searchClient := &stubSearchClient{err: st.Err()}
		s := createTestServer(searchClient, 1024)
		req := &resourcepb.ListRequest{
			Limit: 10,
			Options: &resourcepb.ListOptions{
				Key:    &resourcepb.ResourceKey{Namespace: "nsx"},
				Fields: []*resourcepb.Requirement{{Key: "spec.foo"}},
			},
		}

		_, err = s.listWithSelectors(ctx, req)
		respErr := rpcErrorResult(t, err)
		require.NotNil(t, respErr)
		require.Equal(t, int32(http.StatusBadRequest), respErr.Code)
		require.Equal(t, "search failed", respErr.Message)
	})

	t.Run("asks for the store scan when the index lacks a requested field", func(t *testing.T) {
		ctx := identity.WithServiceIdentityContext(t.Context(), 1)
		searchClient := &stubSearchClient{err: selectableFieldNotIndexedGRPCError(t)}
		s := createTestServer(searchClient, 1024)
		req := &resourcepb.ListRequest{
			Limit: 10,
			Options: &resourcepb.ListOptions{
				Key:    &resourcepb.ResourceKey{Namespace: "nsx"},
				Fields: []*resourcepb.Requirement{{Key: "spec.foo", Operator: "=", Values: []string{"bar"}}},
			},
		}

		resp, err := s.listWithSelectors(ctx, req)
		require.ErrorIs(t, err, errSearchCannotAnswerList)
		require.Nil(t, resp)
	})

	t.Run("keeps the error mid-pagination, where the store scan cannot resume", func(t *testing.T) {
		ctx := identity.WithServiceIdentityContext(t.Context(), 1)
		searchClient := &stubSearchClient{err: selectableFieldNotIndexedGRPCError(t)}
		s := createTestServer(searchClient, 1024)
		req := &resourcepb.ListRequest{
			Limit:         10,
			NextPageToken: ContinueToken{SearchAfter: []string{"s1"}, ResourceVersion: searchServerRv}.String(),
			Options: &resourcepb.ListOptions{
				Key:    &resourcepb.ResourceKey{Namespace: "nsx"},
				Fields: []*resourcepb.Requirement{{Key: "spec.foo", Operator: "=", Values: []string{"bar"}}},
			},
		}

		_, err := s.listWithSelectors(ctx, req)
		respErr := rpcErrorResult(t, err)
		require.NotNil(t, respErr)
		require.True(t, IsSelectableFieldNotIndexed(respErr))
	})

	for _, continued := range []bool{false, true} {
		t.Run(fmt.Sprintf("structured missing-field transport error with continuation=%t", continued), func(t *testing.T) {
			ctx := identity.WithServiceIdentityContext(t.Context(), 1)
			searchErr := selectableFieldNotIndexedGRPCError(t)
			s := createTestServer(&stubSearchClient{err: searchErr}, 1024)
			req := &resourcepb.ListRequest{
				Limit: 10,
				Options: &resourcepb.ListOptions{
					Key:    &resourcepb.ResourceKey{Namespace: "nsx"},
					Fields: []*resourcepb.Requirement{{Key: "spec.foo", Operator: "=", Values: []string{"bar"}}},
				},
			}
			if continued {
				req.NextPageToken = ContinueToken{SearchAfter: []string{"s1"}, ResourceVersion: searchServerRv}.String()
			}

			resp, err := s.listWithSelectors(ctx, req)
			require.Nil(t, resp)
			require.ErrorIs(t, err, searchErr)
			if continued {
				require.Same(t, searchErr, err)
				require.NotErrorIs(t, err, errSearchCannotAnswerList)
			} else {
				require.ErrorIs(t, err, errSearchCannotAnswerList)
			}
		})
	}

	t.Run("returns transport errors directly", func(t *testing.T) {
		ctx := identity.WithServiceIdentityContext(t.Context(), 1)
		result := NewBadRequestError("invalid selector")
		st, err := status.New(codes.InvalidArgument, result.Message).WithDetails(result)
		require.NoError(t, err)
		for _, searchErr := range []error{
			st.Err(),
			errors.New("search unavailable"),
			status.Error(codes.InvalidArgument, "invalid selector"),
			status.Error(codes.Unavailable, "search unavailable"),
			status.Error(codes.Canceled, "search canceled"),
			status.Error(codes.DeadlineExceeded, "search timed out"),
			context.Canceled,
			context.DeadlineExceeded,
		} {
			s := createTestServer(&stubSearchClient{err: searchErr}, 1024)
			req := &resourcepb.ListRequest{
				Limit: 10,
				Options: &resourcepb.ListOptions{
					Key:    &resourcepb.ResourceKey{Namespace: "nsx"},
					Fields: []*resourcepb.Requirement{{Key: "spec.foo"}},
				},
			}

			resp, err := s.listWithSelectors(ctx, req)
			require.Equal(t, searchErr, err)
			require.NotErrorIs(t, err, errSearchCannotAnswerList)
			require.Nil(t, resp)
		}
	})

	t.Run("rejects a continue token from the store path", func(t *testing.T) {
		ctx := identity.WithServiceIdentityContext(t.Context(), 1)
		s := createTestServer(&stubSearchClient{resp: &resourcepb.ResourceSearchResponse{}}, 1024)
		req := &resourcepb.ListRequest{
			Limit:         10,
			NextPageToken: ContinueToken{Name: "a", ResourceVersion: searchServerRv}.String(),
			Options: &resourcepb.ListOptions{
				Key:    &resourcepb.ResourceKey{Namespace: "nsx"},
				Labels: []*resourcepb.Requirement{{Key: "has-rules", Operator: "=", Values: []string{"true"}}},
			},
		}

		_, err := s.listWithSelectors(ctx, req)
		respErr := rpcErrorResult(t, err)
		require.NotNil(t, respErr)
		require.Equal(t, int32(http.StatusBadRequest), respErr.Code)
	})

	for _, tc := range []struct {
		name           string
		limit          int64
		forbidden      map[string]struct{}
		lastSortFields []string
		batched        bool
		emptyResults   bool
		inexactTotal   bool
		previousRV     int64
		wantItems      int
		wantToken      bool
	}{
		{name: "full page with a forbidden last row continues", limit: 2, forbidden: map[string]struct{}{"b": {}}, lastSortFields: []string{"s2"}, wantItems: 1, wantToken: true},
		{name: "full page with all rows forbidden continues", limit: 2, forbidden: map[string]struct{}{"a": {}, "b": {}}, lastSortFields: []string{"s2"}, wantToken: true},
		{name: "full batched page with a forbidden last row continues", limit: 2, forbidden: map[string]struct{}{"b": {}}, lastSortFields: []string{"s2"}, batched: true, wantItems: 1, wantToken: true},
		{name: "full batched page with all rows forbidden continues", limit: 2, forbidden: map[string]struct{}{"a": {}, "b": {}}, lastSortFields: []string{"s2"}, batched: true, wantToken: true},
		{name: "filtered continuation preserves original list rv", limit: 2, forbidden: map[string]struct{}{"b": {}}, lastSortFields: []string{"s2"}, previousRV: 50, wantItems: 1, wantToken: true},
		{name: "filtered full page without final sort fields has no token", limit: 2, forbidden: map[string]struct{}{"b": {}}, wantItems: 1},
		{name: "filtered unlimited page has no token", forbidden: map[string]struct{}{"b": {}}, lastSortFields: []string{"s2"}, wantItems: 1},
		{name: "empty search results have no token", limit: 2, emptyResults: true},
		{name: "short page with an inexact total continues", limit: 10, lastSortFields: []string{"s2"}, inexactTotal: true, wantItems: 2, wantToken: true},
		{name: "short page with an exact total ends", limit: 10, lastSortFields: []string{"s2"}, wantItems: 2},
		{name: "short filtered page with an inexact total continues", limit: 10, forbidden: map[string]struct{}{"a": {}, "b": {}}, lastSortFields: []string{"s2"}, batched: true, inexactTotal: true, wantToken: true},
		{name: "short page with an inexact total without sort fields ends", limit: 10, inexactTotal: true, wantItems: 2},
		{name: "empty search results with an inexact total end", limit: 10, emptyResults: true, inexactTotal: true},
		{name: "unlimited page with an inexact total ends", lastSortFields: []string{"s2"}, inexactTotal: true, wantItems: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := identity.WithServiceIdentityContext(t.Context(), 1)
			rows := []*resourcepb.ResourceSearchRow{
				{Key: &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res", Name: "a"}, ResourceVersion: 1, SortFields: []string{"s1"}},
				{Key: &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res", Name: "b"}, ResourceVersion: 2, SortFields: tc.lastSortFields},
			}
			if tc.emptyResults {
				rows = nil
			}
			searchClient := &stubSearchClient{resp: &resourcepb.ResourceSearchResponse{
				ResourceVersion: searchServerRv,
				TotalHitsExact:  !tc.inexactTotal,
				ResultFormat:    resourcepb.ResourceSearchRequest_FIELD_VALUES,
				Rows:            rows,
			}}
			s := createTestServer(searchClient, 1024)
			s.backend = &fakeBackend{forbidden: tc.forbidden}
			if tc.batched {
				s.backend = &batchFakeBackend{fakeBackend: &fakeBackend{}}
				s.access = denyByNameAccess{deny: tc.forbidden}
			}
			req := &resourcepb.ListRequest{
				Limit: tc.limit,
				Options: &resourcepb.ListOptions{
					Key:    &resourcepb.ResourceKey{Namespace: "nsx"},
					Labels: []*resourcepb.Requirement{{Key: "has-rules", Operator: "=", Values: []string{"true"}}},
				},
			}
			wantRV := searchServerRv
			if tc.previousRV > 0 {
				var err error
				req.NextPageToken, err = NewSearchContinueToken([]string{"s0"}, tc.previousRV)
				require.NoError(t, err)
				wantRV = tc.previousRV
			}

			resp, err := s.listWithSelectors(ctx, req)
			require.NoError(t, err)
			require.Len(t, resp.Items, tc.wantItems)
			if tc.wantItems > 0 {
				require.Equal(t, int64(1), resp.Items[0].ResourceVersion)
			}
			require.Equal(t, wantRV, resp.ResourceVersion)
			if tc.wantToken {
				require.NotEmpty(t, resp.NextPageToken)
				token, err := GetContinueToken(resp.NextPageToken)
				require.NoError(t, err)
				require.Equal(t, []string{"s2"}, token.SearchAfter)
				require.Equal(t, wantRV, token.ResourceVersion)

				searchClient.resp = &resourcepb.ResourceSearchResponse{ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES, ResourceVersion: searchServerRv + 1}
				req.NextPageToken = resp.NextPageToken
				lastPage, err := s.listWithSelectors(ctx, req)
				require.NoError(t, err)
				require.Empty(t, lastPage.Items)
				require.Empty(t, lastPage.NextPageToken)
				require.Equal(t, []string{"s2"}, searchClient.last.SearchAfter)
				require.Equal(t, wantRV, lastPage.ResourceVersion)
			} else {
				require.Empty(t, resp.NextPageToken)
			}
		})
	}

	t.Run("a page left empty by authorization returns no items and no token", func(t *testing.T) {
		ctx := identity.WithServiceIdentityContext(t.Context(), 1)
		searchClient := &stubSearchClient{
			resp: &resourcepb.ResourceSearchResponse{
				ResourceVersion: searchServerRv,
				TotalHitsExact:  true,
				ResultFormat:    resourcepb.ResourceSearchRequest_FIELD_VALUES,
				Rows: []*resourcepb.ResourceSearchRow{
					{Key: &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res", Name: "a"}, ResourceVersion: 1, SortFields: []string{"s1"}},
					{Key: &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res", Name: "b"}, ResourceVersion: 2, SortFields: []string{"s2"}},
				},
			},
		}
		s := createTestServer(searchClient, 1024)
		s.backend = &fakeBackend{forbidden: map[string]struct{}{"a": {}, "b": {}}}
		req := &resourcepb.ListRequest{
			Limit: 10,
			Options: &resourcepb.ListOptions{
				Key:    &resourcepb.ResourceKey{Namespace: "nsx"},
				Labels: []*resourcepb.Requirement{{Key: "has-rules", Operator: "=", Values: []string{"true"}}},
			},
		}

		resp, err := s.listWithSelectors(ctx, req)
		require.NoError(t, err)
		require.Empty(t, resp.Items)
		require.Empty(t, resp.NextPageToken)
		require.Equal(t, searchServerRv, resp.ResourceVersion)
	})

	t.Run("a single field-value result preserves exact index rv and has no next page token", func(t *testing.T) {
		ctx := identity.WithServiceIdentityContext(t.Context(), 1)
		const exactResourceVersion = int64(1958241239561142273)
		searchClient := &stubSearchClient{
			resp: &resourcepb.ResourceSearchResponse{
				ResourceVersion: searchServerRv,
				TotalHitsExact:  true,
				ResultFormat:    resourcepb.ResourceSearchRequest_FIELD_VALUES,
				Rows: []*resourcepb.ResourceSearchRow{
					{
						Key:             &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res", Name: "a"},
						ResourceVersion: exactResourceVersion,
						SortFields:      []string{"s1"},
					},
				},
			},
		}
		s := createTestServer(searchClient, 1024)
		req := &resourcepb.ListRequest{
			Limit: 10,
			Options: &resourcepb.ListOptions{
				Key:    &resourcepb.ResourceKey{Namespace: "nsx"},
				Fields: []*resourcepb.Requirement{{Key: "spec.foo"}},
			},
		}

		resp, err := s.listWithSelectors(ctx, req)
		require.NoError(t, err)
		require.NotNil(t, resp)
		require.Len(t, resp.Items, 1)
		require.Equal(t, exactResourceVersion, resp.Items[0].ResourceVersion)
		require.Equal(t, searchServerRv, resp.ResourceVersion)
		require.Empty(t, resp.NextPageToken)
	})

	t.Run("skips results when Read returns forbidden", func(t *testing.T) {
		ctx := identity.WithServiceIdentityContext(t.Context(), 1)
		searchClient := &stubSearchClient{
			resp: &resourcepb.ResourceSearchResponse{
				ResourceVersion: searchServerRv,
				ResultFormat:    resourcepb.ResourceSearchRequest_FIELD_VALUES,
				Rows: []*resourcepb.ResourceSearchRow{
					{
						Key:             &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res", Name: "a"},
						ResourceVersion: 1,
						SortFields:      []string{"s1"},
					},
					{
						Key:             &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res", Name: "b"},
						ResourceVersion: 2,
						SortFields:      []string{"s2"},
					},
				},
			},
		}
		s := &server{
			searchClient:     searchClient,
			backend:          &fakeBackend{forbidden: map[string]struct{}{"a": {}}},
			access:           claims.FixedAccessClient(true),
			queue:            scheduler.NewNoopQueue(),
			queueConfig:      QueueConfig{Timeout: time.Second, MinBackoff: time.Millisecond, MaxBackoff: time.Millisecond, MaxRetries: 1},
			maxPageSizeBytes: 1024,
			log:              log.NewNopLogger(),
		}
		req := &resourcepb.ListRequest{
			Limit: 10,
			Options: &resourcepb.ListOptions{
				Key:    &resourcepb.ResourceKey{Namespace: "nsx"},
				Fields: []*resourcepb.Requirement{{Key: "spec.foo"}},
			},
		}

		resp, err := s.listWithSelectors(ctx, req)
		require.NoError(t, err)
		require.NotNil(t, resp)
		require.Len(t, resp.Items, 1)
		require.Equal(t, searchServerRv, resp.ResourceVersion)
	})

	t.Run("first field-value page uses sort fields for the next page token", func(t *testing.T) {
		ctx := identity.WithServiceIdentityContext(t.Context(), 1)
		searchClient := &stubSearchClient{
			resp: &resourcepb.ResourceSearchResponse{
				ResourceVersion: searchServerRv,
				ResultFormat:    resourcepb.ResourceSearchRequest_FIELD_VALUES,
				Rows: []*resourcepb.ResourceSearchRow{
					{
						Key:             &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res", Name: "a"},
						ResourceVersion: 1,
						SortFields:      []string{"s1"},
					},
					{
						Key:             &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res", Name: "b"},
						ResourceVersion: 2,
						SortFields:      []string{"s2"},
					},
				},
			},
		}
		s := createTestServer(searchClient, 1024)
		req := &resourcepb.ListRequest{
			Limit: 1,
			Options: &resourcepb.ListOptions{
				Key:    &resourcepb.ResourceKey{Namespace: "nsx"},
				Fields: []*resourcepb.Requirement{{Key: "spec.foo"}},
			},
		}

		resp, err := s.listWithSelectors(ctx, req)
		require.NoError(t, err)
		require.NotNil(t, resp)
		require.Equal(t, searchServerRv, resp.ResourceVersion)
		require.Len(t, resp.Items, 1)
		require.NotEmpty(t, resp.NextPageToken)
		token, err := GetContinueToken(resp.NextPageToken)
		require.NoError(t, err)
		require.NotNil(t, token)
		require.Equal(t, []string{"s1"}, token.SearchAfter)
		require.Equal(t, searchServerRv, token.ResourceVersion)
	})

	t.Run("can handle pagination when list request has a token present", func(t *testing.T) {
		ctx := identity.WithServiceIdentityContext(t.Context(), 1)
		continueToken, err := NewSearchContinueToken([]string{"s1"}, searchServerRv)
		require.NoError(t, err)

		searchClient := &stubSearchClient{
			resp: &resourcepb.ResourceSearchResponse{
				ResourceVersion: searchServerRv,
				ResultFormat:    resourcepb.ResourceSearchRequest_FIELD_VALUES,
				Rows: []*resourcepb.ResourceSearchRow{
					{
						Key:             &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res", Name: "b"},
						ResourceVersion: 2,
						SortFields:      []string{"s2"},
					},
					{
						Key:             &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res", Name: "c"},
						ResourceVersion: 2,
						SortFields:      []string{"s3"},
					},
				},
			},
		}
		s := createTestServer(searchClient, 1024)
		req := &resourcepb.ListRequest{
			Limit:         1,
			NextPageToken: continueToken,
			Options: &resourcepb.ListOptions{
				Key:    &resourcepb.ResourceKey{Namespace: "nsx"},
				Fields: []*resourcepb.Requirement{{Key: "spec.foo"}},
			},
		}

		resp, err := s.listWithSelectors(ctx, req)
		require.NoError(t, err)
		require.NotNil(t, resp)
		require.Equal(t, searchServerRv, resp.ResourceVersion)
		require.Len(t, resp.Items, 1)
		require.NotEmpty(t, resp.NextPageToken)

		parsedToken, err := GetContinueToken(continueToken)
		require.NoError(t, err)
		require.NotNil(t, searchClient.last)
		require.Equal(t, parsedToken.SearchAfter, searchClient.last.SearchAfter)
		require.Equal(t, parsedToken.SearchBefore, searchClient.last.SearchBefore)

		token, err := GetContinueToken(resp.NextPageToken)
		require.NoError(t, err)
		require.NotNil(t, token)
		require.Equal(t, []string{"s2"}, token.SearchAfter)
		require.Equal(t, searchServerRv, token.ResourceVersion)
	})

	t.Run("will paginate when max page size bytes is reached", func(t *testing.T) {
		ctx := identity.WithServiceIdentityContext(t.Context(), 1)
		searchClient := &stubSearchClient{
			resp: &resourcepb.ResourceSearchResponse{
				ResourceVersion: searchServerRv,
				ResultFormat:    resourcepb.ResourceSearchRequest_FIELD_VALUES,
				Rows: []*resourcepb.ResourceSearchRow{
					{
						Key:             &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res", Name: "a"},
						ResourceVersion: 1,
						SortFields:      []string{"s1"},
					},
					{
						Key:             &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res", Name: "b"},
						ResourceVersion: 2,
						SortFields:      []string{"s2"},
					},
				},
			},
		}
		s := createTestServer(searchClient, 5)
		req := &resourcepb.ListRequest{
			Limit: 10,
			Options: &resourcepb.ListOptions{
				Key:    &resourcepb.ResourceKey{Namespace: "nsx"},
				Fields: []*resourcepb.Requirement{{Key: "spec.foo"}},
			},
		}

		resp, err := s.listWithSelectors(ctx, req)

		require.NoError(t, err)
		require.NotNil(t, resp)
		require.Len(t, resp.Items, 1)
		require.Equal(t, searchServerRv, resp.ResourceVersion)
		require.NotEmpty(t, resp.NextPageToken)

		parsedToken, err := GetContinueToken(resp.NextPageToken)
		require.NoError(t, err)
		require.Equal(t, []string{"s1"}, parsedToken.SearchAfter)
		require.Equal(t, searchServerRv, parsedToken.ResourceVersion)
	})

	t.Run("a search with no rows returns an empty list", func(t *testing.T) {
		ctx := identity.WithServiceIdentityContext(t.Context(), 1)
		searchClient := &stubSearchClient{
			resp: &resourcepb.ResourceSearchResponse{ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES, ResourceVersion: searchServerRv},
		}
		s := createTestServer(searchClient, 1024)
		req := &resourcepb.ListRequest{
			Limit: 10,
			Options: &resourcepb.ListOptions{
				Key:    &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res"},
				Fields: []*resourcepb.Requirement{{Key: "spec.foo"}},
			},
		}

		resp, err := s.listWithSelectors(ctx, req)

		require.NoError(t, err)
		require.Empty(t, resp.Items)
		require.Equal(t, searchServerRv, resp.ResourceVersion)
	})
}

// countingListBackend records how often the store scan was used.
type countingListBackend struct {
	*fakeBackend
	listCalls int
}

func (b *countingListBackend) ListIterator(context.Context, *resourcepb.ListRequest, func(ListIterator) error) (int64, error) {
	b.listCalls++
	return 1, nil
}

func selectableFieldNotIndexedGRPCError(t *testing.T) error {
	t.Helper()
	result := NewSelectableFieldNotIndexedError([]string{SEARCH_SELECTABLE_FIELDS_PREFIX + "spec.foo"})
	st, err := status.New(codes.InvalidArgument, result.Message).WithDetails(result)
	require.NoError(t, err)
	return st.Err()
}

func TestListFallsBackToStoreWhenIndexLacksField(t *testing.T) {
	for name, searchClient := range map[string]*stubSearchClient{
		"gRPC error": {err: selectableFieldNotIndexedGRPCError(t)},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := identity.WithServiceIdentityContext(t.Context(), 1)
			backend := &countingListBackend{fakeBackend: &fakeBackend{}}
			s := createTestServer(searchClient, 1024)
			s.backend = backend
			s.manifestSearchFields = NewSearchFieldsRegistry(map[LowerGroupResource][]string{
				NewLowerGroupResource("advisor.grafana.app", "advisors"): {"spec.foo"},
			}, nil, nil)

			resp, err := s.List(ctx, &resourcepb.ListRequest{
				Source: resourcepb.ListRequest_STORE,
				Limit:  10,
				Options: &resourcepb.ListOptions{
					Key:    &resourcepb.ResourceKey{Namespace: "nsx", Group: "advisor.grafana.app", Resource: "advisors"},
					Fields: []*resourcepb.Requirement{{Key: "spec.foo", Operator: "=", Values: []string{"bar"}}},
				},
			})
			require.NoError(t, err)
			require.NotNil(t, resp)
			require.NotNil(t, searchClient.last, "search must be attempted before falling back to the store")
			require.Equal(t, 1, backend.listCalls, "the store scan must serve the request the index refused")
		})
	}
}

func TestListWithSelectorsUsesBatchReadsAndAuthorization(t *testing.T) {
	ctx := identity.WithServiceIdentityContext(t.Context(), 1)
	searchClient := &stubSearchClient{resp: &resourcepb.ResourceSearchResponse{
		ResourceVersion: 100,
		ResultFormat:    resourcepb.ResourceSearchRequest_FIELD_VALUES,
		Rows: []*resourcepb.ResourceSearchRow{
			{Key: &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res", Name: "a"}, ResourceVersion: 1},
			{Key: &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res", Name: "b"}, ResourceVersion: 2},
		},
	}}
	backend := &batchFakeBackend{fakeBackend: &fakeBackend{}}
	access := denyByNameAccess{deny: map[string]struct{}{"b": {}}}
	s := createTestServer(searchClient, 1024)
	s.backend = backend
	s.access = access

	resp, err := s.listWithSelectors(ctx, &resourcepb.ListRequest{
		Limit: 10,
		Options: &resourcepb.ListOptions{
			Key:    &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res"},
			Fields: []*resourcepb.Requirement{{Key: "spec.foo"}},
		},
	})

	require.NoError(t, err)
	require.Len(t, resp.Items, 1)
	require.Equal(t, 1, backend.batchCalls)
	require.Zero(t, backend.readCalls)
}

func TestListWithSelectorsStopsReadingAtPageCutoff(t *testing.T) {
	ctx := identity.WithServiceIdentityContext(t.Context(), 1)

	rows := make([]*resourcepb.ResourceSearchRow, 0, 30)
	for i := range cap(rows) {
		rows = append(rows, &resourcepb.ResourceSearchRow{
			Key:        &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res", Name: fmt.Sprintf("item-%d", i)},
			SortFields: []string{fmt.Sprintf("s%d", i)},
		})
	}
	searchClient := &stubSearchClient{resp: &resourcepb.ResourceSearchResponse{
		ResourceVersion: 100,
		ResultFormat:    resourcepb.ResourceSearchRequest_FIELD_VALUES,
		Rows:            rows,
	}}
	backend := &batchFakeBackend{fakeBackend: &fakeBackend{}}

	// Each response is five bytes, so the byte cutoff is crossed by the third item.
	s := createTestServer(searchClient, 11)
	s.backend = backend

	resp, err := s.listWithSelectors(ctx, &resourcepb.ListRequest{
		Limit: int64(len(rows)),
		Options: &resourcepb.ListOptions{
			Key:    &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res"},
			Fields: []*resourcepb.Requirement{{Key: "spec.foo"}},
		},
	})

	require.NoError(t, err)
	require.Len(t, resp.Items, 3)
	require.NotEmpty(t, resp.NextPageToken, "a cut-off page must still page forward")
	require.Equal(t, 1, backend.batchCalls)
	require.Equal(t, readChunkSize, backend.batchReqs)
	require.Equal(t, []string{"item-0", "item-1", "item-2"}, backend.pulledNames)
}

// denyByNameAccess allows everything except names in deny.
type denyByNameAccess struct{ deny map[string]struct{} }

func (a denyByNameAccess) Check(_ context.Context, _ claims.AuthInfo, req claims.CheckRequest, _ string) (claims.CheckResponse, error) {
	_, denied := a.deny[req.Name]
	return claims.CheckResponse{Allowed: !denied}, nil
}

func (denyByNameAccess) Compile(context.Context, claims.AuthInfo, claims.ListRequest) (claims.ItemChecker, claims.Zookie, error) {
	return func(string, string) bool { return true }, nil, nil
}

func (a denyByNameAccess) BatchCheck(_ context.Context, _ claims.AuthInfo, req claims.BatchCheckRequest) (claims.BatchCheckResponse, error) {
	results := make(map[string]claims.BatchCheckResult, len(req.Checks))
	for _, c := range req.Checks {
		_, denied := a.deny[c.Name]
		results[c.CorrelationID] = claims.BatchCheckResult{Allowed: !denied}
	}
	return claims.BatchCheckResponse{Results: results}, nil
}

func TestListWithSelectorsAuthorizesBatchedRows(t *testing.T) {
	ctx := identity.WithServiceIdentityContext(t.Context(), 1)
	searchClient := &stubSearchClient{resp: &resourcepb.ResourceSearchResponse{
		ResourceVersion: 100,
		ResultFormat:    resourcepb.ResourceSearchRequest_FIELD_VALUES,
		Rows: []*resourcepb.ResourceSearchRow{
			{Key: &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res", Name: "a"}, ResourceVersion: 1, SortFields: []string{"s1"}},
			{Key: &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res", Name: "b"}, ResourceVersion: 2, SortFields: []string{"s2"}},
			{Key: &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res", Name: "c"}, ResourceVersion: 3, SortFields: []string{"s3"}},
		},
	}}
	backend := &batchFakeBackend{fakeBackend: &fakeBackend{}}
	s := createTestServer(searchClient, 1024)
	s.backend = backend
	s.access = denyByNameAccess{deny: map[string]struct{}{"b": {}}}

	resp, err := s.listWithSelectors(ctx, &resourcepb.ListRequest{
		Limit: 10,
		Options: &resourcepb.ListOptions{
			Key:    &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res"},
			Fields: []*resourcepb.Requirement{{Key: "spec.foo"}},
		},
	})

	require.NoError(t, err)
	require.Len(t, resp.Items, 2, "the unauthorized row must be filtered out")
	// Bodies are read in one batch; authorization is applied per row on top.
	require.Equal(t, 1, backend.batchCalls)
}

func TestListWithSelectorsAuthorizesErroredRows(t *testing.T) {
	ctx := identity.WithServiceIdentityContext(t.Context(), 1)
	newSearch := func() *stubSearchClient {
		return &stubSearchClient{resp: &resourcepb.ResourceSearchResponse{
			ResourceVersion: 100,
			ResultFormat:    resourcepb.ResourceSearchRequest_FIELD_VALUES,
			Rows: []*resourcepb.ResourceSearchRow{
				{Key: &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res", Name: "a"}, ResourceVersion: 1, SortFields: []string{"s1"}},
				{Key: &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res", Name: "b"}, ResourceVersion: 2, SortFields: []string{"s2"}},
			},
		}}
	}
	req := func() *resourcepb.ListRequest {
		return &resourcepb.ListRequest{
			Limit:   10,
			Options: &resourcepb.ListOptions{Key: &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res"}, Fields: []*resourcepb.Requirement{{Key: "spec.foo"}}},
		}
	}

	t.Run("runtime error on unauthorized row is logged and redacted", func(t *testing.T) {
		logger := &logtest.Fake{}
		s := createTestServer(newSearch(), 1024)
		s.backend = &batchFakeBackend{fakeBackend: &fakeBackend{}, errored: map[string]struct{}{"b": {}}}
		s.access = denyByNameAccess{deny: map[string]struct{}{"b": {}}}
		s.log = logger

		resp, err := s.listWithSelectors(ctx, req())
		respErr := rpcErrorResult(t, err)
		require.Equal(t, int32(http.StatusInternalServerError), respErr.Code)
		require.Equal(t, "failed to read resource", respErr.Message)
		require.Nil(t, resp)
		require.Equal(t, 1, logger.ErrorLogs.Calls)
		require.Equal(t, "Failed to read unauthorized search result", logger.ErrorLogs.Message)
	})

	t.Run("authorized errored row aborts the list", func(t *testing.T) {
		s := createTestServer(newSearch(), 1024)
		s.backend = &batchFakeBackend{fakeBackend: &fakeBackend{}, errored: map[string]struct{}{"b": {}}}
		// access allows everything (default FixedAccessClient(true) from createTestServer)

		_, err := s.listWithSelectors(ctx, req())
		respErr := rpcErrorResult(t, err)
		require.NotNil(t, respErr)
		require.Equal(t, int32(http.StatusInternalServerError), respErr.Code)
	})

	t.Run("bad request aborts the list without returning partial items", func(t *testing.T) {
		s := createTestServer(newSearch(), 1024)
		s.backend = &batchFakeBackend{
			fakeBackend: &fakeBackend{},
			errors:      map[string]*resourcepb.ErrorResult{"b": NewBadRequestError("invalid request")},
		}

		resp, err := s.listWithSelectors(ctx, req())
		respErr := rpcErrorResult(t, err)
		require.Equal(t, int32(http.StatusBadRequest), respErr.Code)
		require.Nil(t, resp)
	})

	t.Run("unrecognized error aborts the list without returning partial items", func(t *testing.T) {
		s := createTestServer(newSearch(), 1024)
		s.backend = &batchFakeBackend{
			fakeBackend: &fakeBackend{},
			errors:      map[string]*resourcepb.ErrorResult{"b": {Code: http.StatusConflict, Message: "conflict"}},
		}

		resp, err := s.listWithSelectors(ctx, req())
		respErr := rpcErrorResult(t, err)
		require.Equal(t, int32(http.StatusConflict), respErr.Code)
		require.Nil(t, resp)
	})

	t.Run("not-found row is left out without authorizing", func(t *testing.T) {
		logger := &logtest.Fake{}
		s := createTestServer(newSearch(), 1024)
		s.backend = &batchFakeBackend{fakeBackend: &fakeBackend{}, notFound: map[string]struct{}{"b": {}}}
		// Allow only "a": "b" is skipped because storage does not have it, before
		// any check could decide it.
		s.access = denyByNameAccess{deny: map[string]struct{}{"b": {}}}
		s.log = logger

		resp, err := s.listWithSelectors(ctx, req())
		require.NoError(t, err)
		require.Len(t, resp.Items, 1)
		require.Equal(t, int64(1), resp.Items[0].ResourceVersion)
		require.Equal(t, 1, logger.WarnLogs.Calls)
	})
}

func TestListWithSelectorsSurfacesKVRuntimeFailuresBeforeAuthorization(t *testing.T) {
	tests := []struct {
		name string
		wrap func(KV) KV
	}{
		{
			name: "batch get",
			wrap: func(store KV) KV {
				return &failingBatchGetKV{KV: store, err: errors.New("storage is down")}
			},
		},
		{
			name: "body read",
			wrap: func(store KV) KV {
				return &unreadableValueKV{KV: store, nameMatch: "failed", err: errors.New("value is corrupt")}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			backend := setupTestStorageBackend(t, func(opts *KVBackendOptions) {
				opts.KvStore = tc.wrap(opts.KvStore)
			})
			rv := seedResource(t, backend, t.Context(), "failed", "folder-a")
			newServer := func() *server {
				search := &stubSearchClient{resp: &resourcepb.ResourceSearchResponse{
					ResourceVersion: rv,
					ResultFormat:    resourcepb.ResourceSearchRequest_FIELD_VALUES,
					Rows: []*resourcepb.ResourceSearchRow{{
						Key:             appsKey("failed"),
						ResourceVersion: rv,
						SortFields:      []string{"failed"},
					}},
				}}
				s := createTestServer(search, 1024)
				s.backend = backend
				return s
			}
			req := &resourcepb.ListRequest{
				Limit: 1,
				Options: &resourcepb.ListOptions{
					Key:    appsKey(""),
					Fields: []*resourcepb.Requirement{{Key: "spec.foo"}},
				},
			}
			ctx := identity.WithServiceIdentityContext(t.Context(), 1)

			unauthorized := newServer()
			unauthorized.access = denyByNameAccess{deny: map[string]struct{}{"failed": {}}}
			resp, err := unauthorized.listWithSelectors(ctx, req)
			respErr := rpcErrorResult(t, err)
			require.Equal(t, int32(http.StatusInternalServerError), respErr.Code)
			require.Equal(t, "failed to read resource", respErr.Message)
			require.Nil(t, resp)

			authorized := newServer()
			_, err = authorized.listWithSelectors(ctx, req)
			respErr = rpcErrorResult(t, err)
			require.Equal(t, int32(http.StatusInternalServerError), respErr.Code)
		})
	}
}

func TestListWithSelectorsStopsAfterRuntimeFailure(t *testing.T) {
	var kvWrapper *failDataBatchGetsKV
	backend := setupTestStorageBackend(t, func(opts *KVBackendOptions) {
		kvWrapper = &failDataBatchGetsKV{KV: opts.KvStore, err: errors.New("transient storage failure"), failFrom: 2}
		opts.KvStore = kvWrapper
	})

	rows := make([]*resourcepb.ResourceSearchRow, 0, readChunkSize+1)
	denied := make(map[string]struct{}, readChunkSize)
	var listRV int64
	for i := range readChunkSize + 1 {
		name := fmt.Sprintf("cross-batch-%02d", i)
		folder := fmt.Sprintf("folder-%02d", i)
		listRV = seedResource(t, backend, t.Context(), name, folder)
		rows = append(rows, folderSearchRow(appsKey(name), listRV, folder, name))
		if i < readChunkSize {
			denied[name] = struct{}{}
		}
	}

	s := createTestServer(&stubSearchClient{resp: folderSearchResponse(listRV, rows)}, 1024)
	s.backend = backend
	s.access = denyByNameAccess{deny: denied}
	resp, err := s.listWithSelectors(identity.WithServiceIdentityContext(t.Context(), 1), &resourcepb.ListRequest{
		Limit: 1,
		Options: &resourcepb.ListOptions{
			Key:    appsKey(""),
			Fields: []*resourcepb.Requirement{{Key: "spec.foo"}},
		},
	})

	respErr := rpcErrorResult(t, err)
	require.Nil(t, resp)
	require.Equal(t, int32(http.StatusInternalServerError), respErr.Code)
	require.Equal(t, "transient storage failure", respErr.Message)
	// The first chunk is read by exact key; the second chunk's exact read fails and
	// ends the list without another read.
	require.Equal(t, 2, kvWrapper.dataCalls)
}

// A body that cannot be read fails its own row only. When an earlier row already
// fills the page, the list stops before it and pages forward instead of failing.
func TestListWithSelectorsStopsBeforeAnUnreadableBodyPastAFullPage(t *testing.T) {
	backend := setupTestStorageBackend(t, func(opts *KVBackendOptions) {
		opts.KvStore = &unreadableValueKV{KV: opts.KvStore, nameMatch: "second-unreadable", err: errors.New("value is corrupt")}
	})
	names := []string{"first", "second-unreadable"}
	rows := make([]*resourcepb.ResourceSearchRow, 0, len(names))
	var listRV int64
	for _, name := range names {
		listRV = seedResource(t, backend, t.Context(), name, "folder-1")
		rows = append(rows, folderSearchRow(appsKey(name), listRV, "folder-1", name))
	}

	// One byte is enough for the first body to fill the page.
	s := createTestServer(&stubSearchClient{resp: folderSearchResponse(listRV, rows)}, 1)
	s.backend = backend
	resp, err := s.listWithSelectors(identity.WithServiceIdentityContext(t.Context(), 1), &resourcepb.ListRequest{
		Options: &resourcepb.ListOptions{
			Key:    appsKey(""),
			Fields: []*resourcepb.Requirement{{Key: "spec.foo"}},
		},
	})

	require.NoError(t, err)
	require.Len(t, resp.Items, 1)
	require.NotEmpty(t, resp.NextPageToken)
}

// folderSearchResponse is a field-values search response whose rows carry a folder.
func folderSearchResponse(rv int64, rows []*resourcepb.ResourceSearchRow) *resourcepb.ResourceSearchResponse {
	return &resourcepb.ResourceSearchResponse{
		ResourceVersion: rv,
		ResultFormat:    resourcepb.ResourceSearchRequest_FIELD_VALUES,
		Fields:          []*resourcepb.ResourceSearchField{{Name: SEARCH_FIELD_FOLDER, Type: resourcepb.ResourceSearchField_STRING}},
		Rows:            rows,
	}
}

func folderSearchRow(key *resourcepb.ResourceKey, rv int64, folder string, sortFields ...string) *resourcepb.ResourceSearchRow {
	return &resourcepb.ResourceSearchRow{
		Key:             key,
		ResourceVersion: rv,
		SortFields:      sortFields,
		Values:          []*resourcepb.ResourceSearchValue{{FieldIndex: 0, StringValues: []string{folder}}},
	}
}

func createTestServer(searchClient resourcepb.ResourceIndexClient, maxPageSizeBytes int) *server {
	return &server{
		searchClient:     searchClient,
		backend:          &fakeBackend{},
		access:           claims.FixedAccessClient(true),
		queue:            scheduler.NewNoopQueue(),
		queueConfig:      QueueConfig{Timeout: time.Second, MinBackoff: time.Millisecond, MaxBackoff: time.Millisecond, MaxRetries: 1},
		maxPageSizeBytes: maxPageSizeBytes,
		log:              log.NewNopLogger(),
		storageMetrics:   ProvideStorageMetrics(nil),
	}
}

type stubSearchClient struct {
	resp *resourcepb.ResourceSearchResponse
	err  error
	last *resourcepb.ResourceSearchRequest
}

func (s *stubSearchClient) Search(_ context.Context, req *resourcepb.ResourceSearchRequest, _ ...grpc.CallOption) (*resourcepb.ResourceSearchResponse, error) {
	s.last = req
	return s.resp, s.err
}

func (*stubSearchClient) GetStats(_ context.Context, _ *resourcepb.ResourceStatsRequest, _ ...grpc.CallOption) (*resourcepb.ResourceStatsResponse, error) {
	return nil, nil
}

func (*stubSearchClient) RebuildIndexes(_ context.Context, _ *resourcepb.RebuildIndexesRequest, _ ...grpc.CallOption) (*resourcepb.RebuildIndexesResponse, error) {
	return nil, nil
}

func (*stubSearchClient) VectorSearch(_ context.Context, _ *resourcepb.VectorSearchRequest, _ ...grpc.CallOption) (*resourcepb.VectorSearchResponse, error) {
	return nil, nil
}

func (*stubSearchClient) HybridSearch(_ context.Context, _ *resourcepb.HybridSearchRequest, _ ...grpc.CallOption) (*resourcepb.HybridSearchResponse, error) {
	return nil, nil
}

type fakeBackend struct {
	UnimplementedStorageBackend
	forbidden map[string]struct{}
}

func (*fakeBackend) WriteEvent(context.Context, WriteEvent) (int64, error) { return 0, nil }
func (b *fakeBackend) ReadResource(_ context.Context, req *resourcepb.ReadRequest) *BackendReadResponse {
	if b != nil && b.forbidden != nil {
		if _, ok := b.forbidden[req.Key.Name]; ok {
			return &BackendReadResponse{
				Key:   req.Key,
				Error: &resourcepb.ErrorResult{Code: http.StatusForbidden},
			}
		}
	}
	return &BackendReadResponse{
		Key:             req.Key,
		ResourceVersion: req.ResourceVersion,
		Value:           []byte("value"),
	}
}
func (*fakeBackend) ListIterator(context.Context, *resourcepb.ListRequest, func(ListIterator) error) (int64, error) {
	return 0, nil
}
func (*fakeBackend) ListHistory(context.Context, *resourcepb.ListRequest, func(ListIterator) error) (int64, error) {
	return 0, nil
}
func (*fakeBackend) ListModifiedSince(context.Context, NamespacedResource, int64, *time.Time) (int64, iter.Seq2[*ModifiedResource, error]) {
	return 0, func(func(*ModifiedResource, error) bool) {}
}
func (*fakeBackend) WatchWriteEvents(ctx context.Context) (<-chan *WrittenEvent, error) {
	ch := make(chan *WrittenEvent)
	context.AfterFunc(ctx, func() { close(ch) })
	return ch, nil
}
func (*fakeBackend) GetResourceStats(context.Context, NamespacedResource, int) ([]ResourceStats, error) {
	return nil, nil
}

func (*fakeBackend) GetResourceLastImportTime(context.Context, NamespacedResource) (time.Time, error) {
	return time.Time{}, nil
}

type batchFakeBackend struct {
	*fakeBackend
	errored     map[string]struct{}
	errors      map[string]*resourcepb.ErrorResult
	notFound    map[string]struct{}
	batchCalls  int
	batchReqs   int
	readCalls   int
	pulledNames []string
}

func (b *batchFakeBackend) ReadResource(ctx context.Context, req *resourcepb.ReadRequest) *BackendReadResponse {
	b.readCalls++
	return b.fakeBackend.ReadResource(ctx, req)
}

func (b *batchFakeBackend) BatchReadResource(_ context.Context, requests []BatchReadRequest, _ bool) (iter.Seq[*BackendReadResponse], error) {
	b.batchCalls++
	b.batchReqs += len(requests)
	return func(yield func(*BackendReadResponse) bool) {
		for _, req := range requests {
			b.pulledNames = append(b.pulledNames, req.Key.Name)
			var response *BackendReadResponse
			if _, forbidden := b.forbidden[req.Key.Name]; forbidden {
				response = &BackendReadResponse{
					Key:   req.Key,
					Error: &resourcepb.ErrorResult{Code: http.StatusForbidden},
				}
			} else if errRes, exists := b.errors[req.Key.Name]; exists {
				response = &BackendReadResponse{Key: req.Key, Error: errRes}
			} else if _, errored := b.errored[req.Key.Name]; errored {
				response = &BackendReadResponse{
					Key:   req.Key,
					Error: &resourcepb.ErrorResult{Code: http.StatusInternalServerError, Message: "boom"},
				}
			} else if _, nf := b.notFound[req.Key.Name]; nf {
				response = &BackendReadResponse{Key: req.Key, Error: NewNotFoundError(req.Key)}
			} else {
				response = &BackendReadResponse{
					Key:             req.Key,
					ResourceVersion: req.ResourceVersion,
					Value:           []byte("value"),
				}
			}
			if !yield(response) {
				return
			}
		}
	}, nil
}

func TestDecodeSearchListPageReadsTheFolderHint(t *testing.T) {
	key := func(name string) *resourcepb.ResourceKey {
		return &resourcepb.ResourceKey{Namespace: "nsx", Group: "grp", Resource: "res", Name: name}
	}
	page, err := decodeSearchListPage(&resourcepb.ResourceSearchResponse{
		ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		Fields: []*resourcepb.ResourceSearchField{
			{Name: SEARCH_FIELD_TITLE, Type: resourcepb.ResourceSearchField_STRING},
			{Name: SEARCH_FIELD_FOLDER, Type: resourcepb.ResourceSearchField_STRING},
		},
		Rows: []*resourcepb.ResourceSearchRow{
			{Key: key("in-folder"), ResourceVersion: 1, Values: []*resourcepb.ResourceSearchValue{
				{FieldIndex: 0, StringValues: []string{"title"}},
				{FieldIndex: 1, StringValues: []string{"folder-1"}},
			}},
			// A root-level object has no folder value at all.
			{Key: key("at-root"), ResourceVersion: 2, Values: []*resourcepb.ResourceSearchValue{
				{FieldIndex: 0, StringValues: []string{"title"}},
			}},
		},
	}, 0)

	require.NoError(t, err)
	require.True(t, page.folderIndexed)
	require.Len(t, page.rows, 2)
	require.Equal(t, "folder-1", page.rows[0].folder)
	require.Equal(t, "", page.rows[1].folder)
}

// The index can still hold a row for an object storage no longer has: deleted,
// or that version pruned, before the index caught up. The store scan would not
// list such an object, so the search-backed list leaves the row out instead of
// failing the whole list with its NotFound.
func TestListSkipsSearchRowsStorageNoLongerHas(t *testing.T) {
	ctx := identity.WithServiceIdentityContext(t.Context(), 1)
	backend := setupTestStorageBackend(t)
	first := seedResource(t, backend, ctx, "first", "folder-1")
	created := seedResource(t, backend, ctx, "gone", "folder-1")
	deleteResource(t, backend, ctx, "gone", "folder-1", created)
	// The row points at the deletion, so storage has no live version at or below it.
	gone, err := backend.latestResourceVersion(ctx)
	require.NoError(t, err)
	last := seedResource(t, backend, ctx, "last", "folder-1")

	s := createTestServer(&stubSearchClient{resp: folderSearchResponse(last, []*resourcepb.ResourceSearchRow{
		folderSearchRow(appsKey("first"), first, "folder-1", "first"),
		folderSearchRow(appsKey("gone"), gone, "folder-1", "gone"),
		folderSearchRow(appsKey("last"), last, "folder-1", "last"),
	})}, 1024)
	s.backend = backend

	resp, err := s.List(ctx, &resourcepb.ListRequest{
		Source: resourcepb.ListRequest_STORE,
		Options: &resourcepb.ListOptions{
			Key:    appsKey(""),
			Labels: []*resourcepb.Requirement{{Key: "team", Operator: "=", Values: []string{"a"}}},
		},
	})

	require.NoError(t, err)
	versions := make([]int64, 0, len(resp.Items))
	for _, item := range resp.Items {
		versions = append(versions, item.ResourceVersion)
	}
	require.Equal(t, []int64{first, last}, versions)
}

// folderAccess denies by folder and counts both kinds of call.
type folderAccess struct {
	deny            map[string]bool
	checks, batches int
	checkedFolders  []string
}

func (a *folderAccess) Check(_ context.Context, _ claims.AuthInfo, _ claims.CheckRequest, folder string) (claims.CheckResponse, error) {
	a.checks++
	a.checkedFolders = append(a.checkedFolders, folder)
	return claims.CheckResponse{Allowed: !a.deny[folder]}, nil
}

func (a *folderAccess) BatchCheck(_ context.Context, _ claims.AuthInfo, req claims.BatchCheckRequest) (claims.BatchCheckResponse, error) {
	a.batches++
	results := make(map[string]claims.BatchCheckResult, len(req.Checks))
	for _, c := range req.Checks {
		results[c.CorrelationID] = claims.BatchCheckResult{Allowed: !a.deny[c.Folder]}
	}
	return claims.BatchCheckResponse{Results: results}, nil
}

func (a *folderAccess) Compile(context.Context, claims.AuthInfo, claims.ListRequest) (claims.ItemChecker, claims.Zookie, error) {
	return func(string, string) bool { return true }, nil, nil
}

// Rows are authorized in one batch on the folder the index recorded, before any
// is read, the way the store list authorizes keys before fetching values.
func TestListWithSelectorsAuthorizesRowsBeforeReadingThem(t *testing.T) {
	ctx := identity.WithServiceIdentityContext(t.Context(), 1)
	const total = readChunkSize*2 + 5
	rows := make([]*resourcepb.ResourceSearchRow, 0, total)
	for i := range total {
		folder := "open"
		if i%5 == 0 {
			folder = "closed"
		}
		rows = append(rows, folderSearchRow(appsKey(fmt.Sprintf("item-%02d", i)), int64(i+1), folder, fmt.Sprintf("s%02d", i)))
	}
	s := createTestServer(&stubSearchClient{resp: folderSearchResponse(100, rows)}, 1<<20)
	s.authorizeBeforeFetchEnabled = true
	backend := &batchFakeBackend{fakeBackend: &fakeBackend{}}
	s.backend = backend
	access := &folderAccess{deny: map[string]bool{"closed": true}}
	s.access = access

	resp, err := s.listWithSelectors(ctx, &resourcepb.ListRequest{
		Options: &resourcepb.ListOptions{Key: appsKey(""), Fields: []*resourcepb.Requirement{{Key: "spec.foo"}}},
	})

	require.NoError(t, err)
	require.Len(t, resp.Items, total-5)
	require.Equal(t, 1, access.batches)
	require.Len(t, backend.pulledNames, total-5, "denied rows are never read")
	require.NotContains(t, backend.pulledNames, "item-00")
}

// A row whose stored folder differs from the one the index recorded is checked
// again in its stored folder, so a stale index cannot grant access.
func TestListWithSelectorsRechecksRowsStoredInAnotherFolder(t *testing.T) {
	ctx := identity.WithServiceIdentityContext(t.Context(), 1)
	backend := setupTestStorageBackend(t)
	moved := seedResource(t, backend, ctx, "moved", "private")
	kept := seedResource(t, backend, ctx, "kept", "open")

	s := createTestServer(&stubSearchClient{resp: folderSearchResponse(kept, []*resourcepb.ResourceSearchRow{
		// The index still has "moved" in the folder it used to be in.
		folderSearchRow(appsKey("moved"), moved, "open", "moved"),
		folderSearchRow(appsKey("kept"), kept, "open", "kept"),
	})}, 1<<20)
	s.authorizeBeforeFetchEnabled = true
	s.backend = backend
	access := &folderAccess{deny: map[string]bool{"private": true}}
	s.access = access

	resp, err := s.listWithSelectors(ctx, &resourcepb.ListRequest{
		Options: &resourcepb.ListOptions{Key: appsKey(""), Fields: []*resourcepb.Requirement{{Key: "spec.foo"}}},
	})

	require.NoError(t, err)
	require.Len(t, resp.Items, 1)
	require.Equal(t, kept, resp.Items[0].ResourceVersion)
	require.Equal(t, []string{"private"}, access.checkedFolders, "only the moved row is checked again, in its stored folder")
}

// Without authorize_before_fetch_enabled every row is read, then authorized on
// its own in its stored folder, as before.
func TestListWithSelectorsAuthorizesRowsAfterReadingThemByDefault(t *testing.T) {
	ctx := identity.WithServiceIdentityContext(t.Context(), 1)
	backend := setupTestStorageBackend(t)
	open := seedResource(t, backend, ctx, "open", "open")
	closed := seedResource(t, backend, ctx, "closed", "closed")
	s := createTestServer(&stubSearchClient{resp: folderSearchResponse(closed, []*resourcepb.ResourceSearchRow{
		folderSearchRow(appsKey("open"), open, "open", "s1"),
		folderSearchRow(appsKey("closed"), closed, "closed", "s2"),
	})}, 1<<20)
	s.backend = backend
	access := &folderAccess{deny: map[string]bool{"closed": true}}
	s.access = access

	resp, err := s.listWithSelectors(ctx, &resourcepb.ListRequest{
		Options: &resourcepb.ListOptions{Key: appsKey(""), Fields: []*resourcepb.Requirement{{Key: "spec.foo"}}},
	})

	require.NoError(t, err)
	require.Len(t, resp.Items, 1)
	require.Equal(t, open, resp.Items[0].ResourceVersion)
	require.Zero(t, access.batches)
	require.Equal(t, []string{"open", "closed"}, access.checkedFolders, "one check per row, in its stored folder")
}

// A missing service permission maps to 403 like a user denial, but it must fail
// the list rather than hide every row behind an empty successful response.
func TestListWithSelectorsSurfacesMissingServicePermission(t *testing.T) {
	ctx := identity.WithServiceIdentityContext(t.Context(), 1)
	backend := setupTestStorageBackend(t)
	rv := seedResource(t, backend, ctx, "item", "open")
	s := createTestServer(&stubSearchClient{resp: folderSearchResponse(rv, []*resourcepb.ResourceSearchRow{
		folderSearchRow(appsKey("item"), rv, "open", "s1"),
	})}, 1<<20)
	s.backend = backend
	key := appsKey("")
	s.access = &callbackAccessClient{fn: func(claims.CheckRequest, string) (claims.CheckResponse, error) {
		return claims.CheckResponse{}, missingServicePermissionError(false, key.Group, key.Resource, "", "get")
	}}

	resp, err := s.listWithSelectors(ctx, &resourcepb.ListRequest{
		Options: &resourcepb.ListOptions{Key: key, Fields: []*resourcepb.Requirement{{Key: "spec.foo"}}},
	})

	require.Nil(t, resp)
	res := rpcErrorResult(t, err)
	require.Equal(t, int32(http.StatusForbidden), res.Code)
	require.Contains(t, res.Message, ErrServiceCannotDelegate.Error())
}

func TestListWithSelectorsWithoutIndexedFoldersAuthorizesAfterReading(t *testing.T) {
	ctx := identity.WithServiceIdentityContext(t.Context(), 1)
	backend := setupTestStorageBackend(t)
	rv := seedResource(t, backend, ctx, "item", "open")
	searchResp := &resourcepb.ResourceSearchResponse{
		ResourceVersion: rv,
		ResultFormat:    resourcepb.ResourceSearchRequest_FIELD_VALUES,
		Rows:            []*resourcepb.ResourceSearchRow{{Key: appsKey("item"), ResourceVersion: rv}},
	}
	s := createTestServer(&stubSearchClient{resp: searchResp}, 1<<20)
	s.authorizeBeforeFetchEnabled = true
	s.backend = backend
	access := &folderAccess{deny: map[string]bool{"": true}}
	s.access = access

	resp, err := s.listWithSelectors(ctx, &resourcepb.ListRequest{
		Options: &resourcepb.ListOptions{Key: appsKey(""), Fields: []*resourcepb.Requirement{{Key: "spec.foo"}}},
	})

	require.NoError(t, err)
	require.Len(t, resp.Items, 1)
	require.Zero(t, access.batches, "an unknown folder must not be authorized as root")
	require.Equal(t, []string{"open"}, access.checkedFolders)
}

// k6Access behaves like authlib for a user: the single Check hides the k6 folder,
// BatchCheck has no such rule and allows it.
type k6Access struct {
	checked []string
	batches int
}

func (a *k6Access) Check(_ context.Context, _ claims.AuthInfo, req claims.CheckRequest, folder string) (claims.CheckResponse, error) {
	a.checked = append(a.checked, req.Name)
	return claims.CheckResponse{Allowed: req.Name != k6FolderUID && folder != k6FolderUID}, nil
}

func (a *k6Access) BatchCheck(_ context.Context, _ claims.AuthInfo, req claims.BatchCheckRequest) (claims.BatchCheckResponse, error) {
	a.batches++
	results := make(map[string]claims.BatchCheckResult, len(req.Checks))
	for _, c := range req.Checks {
		results[c.CorrelationID] = claims.BatchCheckResult{Allowed: true}
	}
	return claims.BatchCheckResponse{Results: results}, nil
}

func (a *k6Access) Compile(context.Context, claims.AuthInfo, claims.ListRequest) (claims.ItemChecker, claims.Zookie, error) {
	return func(string, string) bool { return true }, nil, nil
}

// Until authlib's BatchCheck hides the k6 folder, rows in it or naming it keep
// the single check that does.
func TestListWithSelectorsKeepsTheSingleCheckForTheK6Folder(t *testing.T) {
	ctx := identity.WithServiceIdentityContext(t.Context(), 1)
	backend := setupTestStorageBackend(t)
	inK6 := seedResource(t, backend, ctx, "perf-dash", k6FolderUID)
	named := seedResource(t, backend, ctx, k6FolderUID, "open")
	open := seedResource(t, backend, ctx, "team-dash", "open")
	moved := seedResource(t, backend, ctx, "moved-dash", k6FolderUID)

	s := createTestServer(&stubSearchClient{resp: folderSearchResponse(moved, []*resourcepb.ResourceSearchRow{
		folderSearchRow(appsKey("perf-dash"), inK6, k6FolderUID, "s1"),
		folderSearchRow(appsKey(k6FolderUID), named, "open", "s2"),
		folderSearchRow(appsKey("team-dash"), open, "open", "s3"),
		// The index still has it where it was before it moved into the k6 folder.
		folderSearchRow(appsKey("moved-dash"), moved, "open", "s4"),
	})}, 1<<20)
	s.authorizeBeforeFetchEnabled = true
	s.backend = backend
	access := &k6Access{}
	s.access = access

	resp, err := s.listWithSelectors(ctx, &resourcepb.ListRequest{
		Options: &resourcepb.ListOptions{Key: appsKey(""), Fields: []*resourcepb.Requirement{{Key: "spec.foo"}}},
	})

	require.NoError(t, err)
	require.Len(t, resp.Items, 1)
	require.Equal(t, open, resp.Items[0].ResourceVersion)
	require.Equal(t, 1, access.batches)
	require.Equal(t, []string{"perf-dash", k6FolderUID, "moved-dash"}, access.checked, "only the k6 rows take the single check")
}
