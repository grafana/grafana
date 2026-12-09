package user

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/selection"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	legacyuser "github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

func TestUnifiedUserSearchQuery(t *testing.T) {
	for _, tt := range []struct {
		name      string
		requester *legacyuser.SignedInUser
		hidden    []string
	}{
		{name: "exclude hidden users", requester: &legacyuser.SignedInUser{Login: "viewer"}, hidden: []string{"hidden", "other"}},
		{name: "include own hidden account", requester: &legacyuser.SignedInUser{Login: "hidden"}, hidden: []string{"other"}},
		{name: "admin sees hidden users", requester: &legacyuser.SignedInUser{IsGrafanaAdmin: true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			index := &MockClient{}
			cfg := &setting.Cfg{HiddenUsers: map[string]struct{}{"hidden": {}, "other": {}}}
			client := NewUnifiedSearchClient(index, cfg, nil)
			ctx := identity.WithRequester(t.Context(), tt.requester)

			_, err := client.Search(ctx, SearchQuery{
				Namespace: "stacks-1", Query: `user*?\name`, Limit: 10, Page: 3, Offset: 20,
				Sort: []string{"-email", "title"},
			})

			require.NoError(t, err)
			req := index.LastSearchRequest
			require.Equal(t, &resourcepb.ResourceKey{Namespace: "stacks-1", Group: "iam.grafana.app", Resource: "users"}, req.Options.Key)
			require.Equal(t, `*user\*\?\\name*`, req.Query)
			require.Equal(t, int64(10), req.Limit)
			require.Equal(t, int64(3), req.Page)
			require.Equal(t, int64(20), req.Offset)
			require.Equal(t, resourcepb.ResourceSearchRequest_FIELD_VALUES, req.ResultFormat)
			require.Equal(t, []*resourcepb.ResourceSearchRequest_QueryField{
				{Name: resource.SEARCH_FIELD_TITLE}, {Name: fieldEmail}, {Name: fieldLogin},
			}, req.QueryFields)
			require.Equal(t, []*resourcepb.ResourceSearchRequest_Sort{
				{Field: fieldEmail, Desc: true}, {Field: resource.SEARCH_FIELD_TITLE},
			}, req.SortBy)
			if len(tt.hidden) == 0 {
				require.Empty(t, req.Options.Fields)
			} else {
				require.Len(t, req.Options.Fields, 1)
				require.Equal(t, fieldLogin, req.Options.Fields[0].Key)
				require.Equal(t, string(selection.NotIn), req.Options.Fields[0].Operator)
				require.ElementsMatch(t, tt.hidden, req.Options.Fields[0].Values)
			}
		})
	}
}

func TestUnifiedUserLookup(t *testing.T) {
	for _, field := range []string{fieldEmail, fieldLogin} {
		for _, value := range []string{"taken", ""} {
			t.Run(field+"/"+value, func(t *testing.T) {
				index := &MockClient{MockResponses: []*resourcepb.ResourceSearchResponse{{
					ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
					TotalHits:    1,
					Rows:         []*resourcepb.ResourceSearchRow{{Key: &resourcepb.ResourceKey{Name: "user-1"}}},
				}}}
				client := NewUnifiedSearchClient(index, nil, nil)
				query := SearchQuery{Namespace: "stacks-1"}
				if field == fieldEmail {
					query.Email = &value
				} else {
					query.Login = &value
				}

				resp, err := client.Search(t.Context(), query)

				require.NoError(t, err)
				require.Equal(t, int64(1), resp.TotalHits)
				require.Len(t, resp.Hits, 1)
				require.Equal(t, "user-1", resp.Hits[0].Name)
				req := index.LastSearchRequest
				require.Equal(t, "stacks-1", req.Options.Key.Namespace)
				require.Empty(t, req.Query)
				require.Empty(t, req.QueryFields)
				require.Equal(t, []string{resource.SEARCH_FIELD_NAME}, req.Fields)
				require.Equal(t, []*resourcepb.Requirement{{
					Key: field, Operator: string(selection.Equals), Values: []string{value},
				}}, req.Options.Fields)
			})
		}
	}
}

func TestUnifiedUserLookupResults(t *testing.T) {
	for _, tt := range []struct {
		name     string
		response *resourcepb.ResourceSearchResponse
		conflict bool
	}{
		{name: "no match", response: &resourcepb.ResourceSearchResponse{ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES}},
		{name: "same user", response: &resourcepb.ResourceSearchResponse{
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
			TotalHits:    1,
			Rows:         []*resourcepb.ResourceSearchRow{{Key: &resourcepb.ResourceKey{Name: "user-1"}}},
		}},
		{name: "another user", conflict: true, response: &resourcepb.ResourceSearchResponse{
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
			TotalHits:    1,
			Rows:         []*resourcepb.ResourceSearchRow{{Key: &resourcepb.ResourceKey{Name: "other"}}},
		}},
		{name: "count without field-value rows", conflict: true, response: &resourcepb.ResourceSearchResponse{
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES, TotalHits: 1,
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			index := &MockClient{MockResponses: []*resourcepb.ResourceSearchResponse{tt.response}}
			client := NewUnifiedSearchClient(index, nil, nil)

			err := validateEmail(t.Context(), client, "stacks-1", "user-1", "taken")

			if tt.conflict {
				require.ErrorContains(t, err, "email 'taken' is already taken")
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestUnifiedUserLookupInvalidResponse(t *testing.T) {
	for _, tt := range []struct {
		name     string
		response *resourcepb.ResourceSearchResponse
		err      error
		want     string
	}{
		{name: "status detail", err: resource.GRPCStatusError(&resourcepb.ErrorResult{Code: 500, Message: "index failed"}), want: "index failed"},
		{name: "unknown format", response: &resourcepb.ResourceSearchResponse{
			ResultFormat: resourcepb.ResourceSearchRequest_ResultFormat(-1),
		}, want: "unsupported search result format"},
		{name: "unspecified format", response: &resourcepb.ResourceSearchResponse{}, want: "unsupported search result format"},
		{name: "table format", response: &resourcepb.ResourceSearchResponse{
			ResultFormat: resourcepb.ResourceSearchRequest_RESOURCE_TABLE,
		}, want: "unsupported search result format"},
		{name: "nil field-value row", response: &resourcepb.ResourceSearchResponse{
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
			Rows:         []*resourcepb.ResourceSearchRow{nil},
		}, want: "has no resource key"},
		{name: "field-value row without key", response: &resourcepb.ResourceSearchResponse{
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
			Rows:         []*resourcepb.ResourceSearchRow{{}},
		}, want: "has no resource key"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			index := &MockClient{MockResponses: []*resourcepb.ResourceSearchResponse{tt.response}, MockError: tt.err}
			client := NewUnifiedSearchClient(index, nil, nil)

			err := validateEmail(t.Context(), client, "stacks-1", "user-1", "taken")

			require.ErrorContains(t, err, tt.want)
		})
	}
}

func TestUnifiedUserSearchError(t *testing.T) {
	index := &MockClient{MockError: errors.New("index unavailable")}
	client := NewUnifiedSearchClient(index, nil, nil)
	email := "taken"

	resp, err := client.Search(t.Context(), SearchQuery{Email: &email})

	require.ErrorIs(t, err, index.MockError)
	require.Nil(t, resp)
}

func TestUnifiedUserSearch_HiddenUsersResolver(t *testing.T) {
	resolve := func(hidden map[string]struct{}, err error) HiddenUsersFunc {
		return func(context.Context) (map[string]struct{}, error) { return hidden, err }
	}
	query := SearchQuery{Namespace: "stacks-1", Query: "user", Limit: 10}
	requester := &legacyuser.SignedInUser{Login: "viewer"}

	t.Run("uses the resolved hidden users instead of the config", func(t *testing.T) {
		index := &MockClient{}
		cfg := &setting.Cfg{HiddenUsers: map[string]struct{}{"from-config": {}}}
		client := NewUnifiedSearchClient(index, cfg, resolve(map[string]struct{}{"resolved": {}, "viewer": {}}, nil))

		_, err := client.Search(identity.WithRequester(t.Context(), requester), query)
		require.NoError(t, err)
		require.Len(t, index.LastSearchRequest.Options.Fields, 1)
		require.Equal(t, []string{"resolved"}, index.LastSearchRequest.Options.Fields[0].Values)
	})

	t.Run("service identities bypass the filter", func(t *testing.T) {
		index := &MockClient{}
		client := NewUnifiedSearchClient(index, nil, resolve(map[string]struct{}{"resolved": {}}, nil))

		_, err := client.Search(identity.WithServiceIdentityContext(t.Context(), 1), query)
		require.NoError(t, err)
		require.Empty(t, index.LastSearchRequest.Options.Fields)
	})

	t.Run("a resolver error fails the search", func(t *testing.T) {
		wantErr := errors.New("settings unavailable")
		client := NewUnifiedSearchClient(&MockClient{}, nil, resolve(nil, wantErr))

		_, err := client.Search(identity.WithRequester(t.Context(), requester), query)
		require.ErrorIs(t, err, wantErr)
	})
}
