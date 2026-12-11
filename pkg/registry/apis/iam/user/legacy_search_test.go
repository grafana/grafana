package user

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/registry/apis/iam/common"
	"github.com/grafana/grafana/pkg/registry/apis/iam/legacysort"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/org/orgtest"
	"github.com/grafana/grafana/pkg/services/search/model"
	"github.com/grafana/grafana/pkg/services/searchusers/sortopts"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
)

func TestUserLegacySearchClient_Search(t *testing.T) {
	login, email := "testlogin", "test@example.com"
	tests := []struct {
		name  string
		query SearchQuery
		want  string
	}{
		{name: "free text", query: SearchQuery{Query: "test user"}, want: "test user"},
		{name: "login lookup", query: SearchQuery{Login: &login}, want: login},
		{name: "email lookup", query: SearchQuery{Email: &email}, want: email},
		{name: "legacy wildcard matching", query: SearchQuery{Query: `test*?\user`}, want: "testuser"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := orgtest.NewMockService(t)
			client := NewUserLegacySearchClient(service, tracing.InitializeTracerForTest(), &setting.Cfg{}, nil)
			requester := &user.SignedInUser{OrgID: 1, UserID: 1}
			ctx := identity.WithRequester(t.Context(), requester)
			tt.query.Limit = 10
			tt.query.Offset = 10
			created := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
			seen := time.Date(2025, 6, 1, 10, 0, 0, 0, time.UTC)
			service.On("SearchOrgUsers", mock.Anything, mock.MatchedBy(func(q *org.SearchOrgUsersQuery) bool {
				return q.Query == tt.want && q.Limit == 10 && q.Page == 2 && q.OrgID == 1 && q.User == requester
			})).Return(&org.SearchOrgUsersQueryResult{
				OrgUsers: []*org.OrgUserDTO{{
					UID: "uid1", UserID: 42, Name: "Test User", Email: email, Login: login,
					Role: "Viewer", Created: created, LastSeenAt: seen, IsDisabled: true, IsProvisioned: true,
				}},
				TotalCount: 25,
			}, nil).Once()

			resp, err := client.Search(ctx, tt.query)

			require.NoError(t, err)
			require.Equal(t, int64(25), resp.TotalHits)
			require.Len(t, resp.Hits, 1)
			hit := resp.Hits[0]
			require.Equal(t, "uid1", hit.Name)
			require.Equal(t, "Test User", hit.Title)
			require.Equal(t, email, hit.Email)
			require.Equal(t, login, hit.Login)
			require.Equal(t, "Viewer", hit.Role)
			require.Equal(t, int64(42), hit.InternalId)
			require.Equal(t, created.UnixMilli(), hit.Created)
			require.Equal(t, seen.Unix(), hit.LastSeenAt)
			require.NotEmpty(t, hit.LastSeenAtAge)
			require.True(t, hit.Disabled)
			require.True(t, hit.Provisioned)
		})
	}
}

func TestUserLegacySearchClient_Pagination(t *testing.T) {
	for _, tt := range []struct {
		name  string
		query SearchQuery
		err   string
	}{
		{name: "defaults"},
		{name: "limit exceeds maximum", query: SearchQuery{Limit: common.MaxListLimit + 1}, err: "limit cannot be greater"},
		{name: "negative offset", query: SearchQuery{Offset: -5}},
		{name: "page overflow", query: SearchQuery{Limit: 1, Offset: math.MaxInt32}, err: "out of range"},
		{name: "offset at the integer limit", query: SearchQuery{Limit: 1, Offset: math.MaxInt64}, err: "out of range"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			service := orgtest.NewMockService(t)
			client := NewUserLegacySearchClient(service, tracing.InitializeTracerForTest(), &setting.Cfg{}, nil)
			ctx := identity.WithRequester(t.Context(), &user.SignedInUser{OrgID: 1})
			if tt.err == "" {
				service.On("SearchOrgUsers", mock.Anything, mock.MatchedBy(func(q *org.SearchOrgUsersQuery) bool {
					return q.Limit == common.DefaultListLimit && q.Page == 1
				})).Return(&org.SearchOrgUsersQueryResult{}, nil).Once()
			}

			resp, err := client.Search(ctx, tt.query)

			if tt.err != "" {
				require.ErrorContains(t, err, tt.err)
				require.Nil(t, resp)
			} else {
				require.NoError(t, err)
				require.Empty(t, resp.Hits)
			}
		})
	}
}

func TestUserLegacySearchClient_ExcludesHiddenUsersInQuery(t *testing.T) {
	service := orgtest.NewMockService(t)
	client := NewUserLegacySearchClient(service, tracing.InitializeTracerForTest(), &setting.Cfg{}, nil)
	ctx := identity.WithRequester(t.Context(), &user.SignedInUser{Login: "viewer"})
	service.On("SearchOrgUsers", mock.Anything, mock.MatchedBy(func(q *org.SearchOrgUsersQuery) bool {
		return q.ExcludeHiddenUsers
	})).Return(&org.SearchOrgUsersQueryResult{
		TotalCount: 1,
		OrgUsers:   []*org.OrgUserDTO{{UID: "visible", Login: "visible"}},
	}, nil).Once()

	resp, err := client.Search(ctx, SearchQuery{})

	require.NoError(t, err)
	require.Len(t, resp.Hits, 1)
	require.Equal(t, int64(1), resp.TotalHits)
}

func TestUserLegacySearchClient_Error(t *testing.T) {
	service := orgtest.NewMockService(t)
	client := NewUserLegacySearchClient(service, tracing.InitializeTracerForTest(), &setting.Cfg{}, nil)
	wantErr := errors.New("org search failed")
	service.On("SearchOrgUsers", mock.Anything, mock.Anything).Return(nil, wantErr).Once()
	ctx := identity.WithRequester(t.Context(), &user.SignedInUser{OrgID: 1})

	resp, err := client.Search(ctx, SearchQuery{})

	require.ErrorIs(t, err, wantErr)
	require.Nil(t, resp)
}

func TestLegacyUserSortOptions(t *testing.T) {
	for _, tt := range []struct {
		name string
		sort []string
		want []model.SortOption
	}{
		{name: "empty", want: []model.SortOption{}},
		{name: "title", sort: []string{"title"}, want: []model.SortOption{sortopts.SortOptionsByQueryParam["name-asc"]}},
		{name: "last seen", sort: []string{"-lastSeenAt"}, want: []model.SortOption{sortopts.SortOptionsByQueryParam["lastSeenAtAge-desc"]}},
		{name: "prefixed login", sort: []string{"-fields.login"}, want: []model.SortOption{sortopts.SortOptionsByQueryParam["login-desc"]}},
		{name: "unknown ignored", sort: []string{"unknown"}, want: []model.SortOption{}},
		{name: "legacy ordering", sort: []string{"title", "-email", "login"}, want: []model.SortOption{
			sortopts.SortOptionsByQueryParam["login-asc"],
			sortopts.SortOptionsByQueryParam["email-desc"],
			sortopts.SortOptionsByQueryParam["name-asc"],
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, legacyUserSortOptions(tt.sort))
		})
	}
}

func TestUserSortParamsRoundTrip(t *testing.T) {
	for _, tt := range []struct {
		legacy string
		want   string
	}{
		{legacy: "login-asc", want: "login"},
		{legacy: "login-desc", want: "-login"},
		{legacy: "email-asc", want: "email"},
		{legacy: "email-desc", want: "-email"},
		{legacy: "name-asc", want: "title"},
		{legacy: "name-desc", want: "-title"},
		{legacy: "lastSeenAtAge-asc", want: "lastSeenAt"},
		{legacy: "lastSeenAtAge-desc", want: "-lastSeenAt"},
	} {
		t.Run(tt.legacy, func(t *testing.T) {
			opt, ok := sortopts.SortOptionsByQueryParam[tt.legacy]
			require.True(t, ok)
			params := legacysort.ConvertToSortParams([]model.SortOption{opt}, UserSortFieldMapping())
			require.Equal(t, []string{tt.want}, params)
			require.Equal(t, []model.SortOption{opt}, legacyUserSortOptions(params))
		})
	}
}

func TestUserLegacySearchClient_HiddenUsersResolver(t *testing.T) {
	resolved := map[string]struct{}{"hidden": {}}

	t.Run("passes the resolved hidden users to the org search", func(t *testing.T) {
		service := orgtest.NewMockService(t)
		client := NewUserLegacySearchClient(service, tracing.InitializeTracerForTest(), nil,
			func(context.Context) (map[string]struct{}, error) { return resolved, nil })
		service.On("SearchOrgUsers", mock.Anything, mock.MatchedBy(func(q *org.SearchOrgUsersQuery) bool {
			return q.ExcludeHiddenUsers && len(q.HiddenUsers) == 1
		})).Return(&org.SearchOrgUsersQueryResult{}, nil).Once()

		_, err := client.Search(identity.WithRequester(t.Context(), &user.SignedInUser{Login: "viewer"}), SearchQuery{})
		require.NoError(t, err)
	})

	t.Run("service identities bypass the filter", func(t *testing.T) {
		service := orgtest.NewMockService(t)
		client := NewUserLegacySearchClient(service, tracing.InitializeTracerForTest(), nil,
			func(context.Context) (map[string]struct{}, error) { return resolved, nil })
		service.On("SearchOrgUsers", mock.Anything, mock.MatchedBy(func(q *org.SearchOrgUsersQuery) bool {
			return !q.ExcludeHiddenUsers && q.HiddenUsers == nil
		})).Return(&org.SearchOrgUsersQueryResult{}, nil).Once()

		_, err := client.Search(identity.WithServiceIdentityContext(t.Context(), 1), SearchQuery{})
		require.NoError(t, err)
	})

	t.Run("a resolver error fails the search", func(t *testing.T) {
		wantErr := errors.New("settings unavailable")
		client := NewUserLegacySearchClient(orgtest.NewMockService(t), tracing.InitializeTracerForTest(), nil,
			func(context.Context) (map[string]struct{}, error) { return nil, wantErr })

		_, err := client.Search(identity.WithRequester(t.Context(), &user.SignedInUser{Login: "viewer"}), SearchQuery{})
		require.ErrorIs(t, err, wantErr)
	})
}
