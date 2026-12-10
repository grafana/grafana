package user

import (
	"context"
	"fmt"
	"math"
	"testing"

	authlib "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/org/orgtest"
	legacyuser "github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
)

// fakeUsers serves users u0..u(n-1) in pages and reports the unscoped total.
type fakeUsers struct {
	n     int
	calls int
}

func (f *fakeUsers) Search(_ context.Context, q SearchQuery) (*iamv0.GetSearchUsersResponse, error) {
	f.calls++
	res := iamv0.NewGetSearchUsersResponse()
	res.TotalHits = int64(f.n)
	for i := q.Offset; i < min(q.Offset+q.Limit, int64(f.n)); i++ {
		res.Hits = append(res.Hits, iamv0.GetSearchUsersUserHit{Name: fmt.Sprintf("u%d", i)})
	}
	return res, nil
}

func accessFor(allowed func(name string) bool) *mockAccessClient {
	return &mockAccessClient{
		batchCheckFunc: func(_ context.Context, _ authlib.AuthInfo, req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
			results := make(map[string]authlib.BatchCheckResult, len(req.Checks))
			for _, c := range req.Checks {
				results[c.CorrelationID] = authlib.BatchCheckResult{Allowed: allowed(c.Name)}
			}
			return authlib.BatchCheckResponse{Results: results}, nil
		},
	}
}

func names(hits []iamv0.GetSearchUsersUserHit) []string {
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.Name)
	}
	return out
}

func TestReadFilteredBackend(t *testing.T) {
	ctx := identity.WithRequester(context.Background(), &legacyuser.SignedInUser{UserID: 1, OrgID: 1})
	even := func(name string) bool {
		var i int
		_, _ = fmt.Sscanf(name, "u%d", &i)
		return i%2 == 0
	}

	t.Run("full grant returns the page and the exact total", func(t *testing.T) {
		b := newReadFilteredBackend(&fakeUsers{n: 10}, accessFor(func(string) bool { return true }), tracing.NewNoopTracerService())
		res, err := b.Search(ctx, SearchQuery{Limit: 3, Offset: 3})
		require.NoError(t, err)
		require.Equal(t, []string{"u3", "u4", "u5"}, names(res.Hits))
		require.Equal(t, int64(10), res.TotalHits)
	})

	t.Run("partial grant fills the page with readable users only", func(t *testing.T) {
		b := newReadFilteredBackend(&fakeUsers{n: 10}, accessFor(even), tracing.NewNoopTracerService())
		res, err := b.Search(ctx, SearchQuery{Limit: 2, Offset: 2})
		require.NoError(t, err)
		require.Equal(t, []string{"u4", "u6"}, names(res.Hits))
		// The backend total (10) must not leak.
		require.Equal(t, int64(5), res.TotalHits)
	})

	t.Run("a single readable user hides the unscoped total", func(t *testing.T) {
		b := newReadFilteredBackend(&fakeUsers{n: 500}, accessFor(func(n string) bool { return n == "u7" }), tracing.NewNoopTracerService())
		res, err := b.Search(ctx, SearchQuery{Limit: 1})
		require.NoError(t, err)
		require.Equal(t, []string{"u7"}, names(res.Hits))
		require.Equal(t, int64(1), res.TotalHits)
	})

	t.Run("a full page is returned when the lookahead hits the scan limit", func(t *testing.T) {
		b := newReadFilteredBackend(&fakeUsers{n: 20000}, accessFor(func(n string) bool { return n == "u7" }), tracing.NewNoopTracerService())
		res, err := b.Search(ctx, SearchQuery{Limit: 1})
		require.NoError(t, err)
		require.Equal(t, []string{"u7"}, names(res.Hits))
		require.Equal(t, int64(1), res.TotalHits)
	})

	t.Run("no readable users returns an empty page and zero total", func(t *testing.T) {
		b := newReadFilteredBackend(&fakeUsers{n: 10}, accessFor(func(string) bool { return false }), tracing.NewNoopTracerService())
		res, err := b.Search(ctx, SearchQuery{Limit: 5})
		require.NoError(t, err)
		require.Empty(t, res.Hits)
		require.Zero(t, res.TotalHits)
	})

	t.Run("total is one past the page while more readable matches remain", func(t *testing.T) {
		b := newReadFilteredBackend(&fakeUsers{n: 1000}, accessFor(func(string) bool { return true }), tracing.NewNoopTracerService())
		res, err := b.Search(ctx, SearchQuery{Limit: 10, Offset: 10})
		require.NoError(t, err)
		require.Len(t, res.Hits, 10)
		require.Equal(t, int64(21), res.TotalHits)
	})

	t.Run("offset beyond the end returns an empty page", func(t *testing.T) {
		b := newReadFilteredBackend(&fakeUsers{n: 4}, accessFor(func(string) bool { return true }), tracing.NewNoopTracerService())
		res, err := b.Search(ctx, SearchQuery{Limit: 5, Offset: 100})
		require.NoError(t, err)
		require.Empty(t, res.Hits)
		require.Equal(t, int64(4), res.TotalHits)
	})

	t.Run("negative offset and empty limit do not panic", func(t *testing.T) {
		b := newReadFilteredBackend(&fakeUsers{n: 4}, accessFor(func(string) bool { return true }), tracing.NewNoopTracerService())
		res, err := b.Search(ctx, SearchQuery{Limit: 2, Offset: -5})
		require.NoError(t, err)
		require.Equal(t, []string{"u0", "u1"}, names(res.Hits))

		res, err = b.Search(ctx, SearchQuery{Offset: -5})
		require.NoError(t, err)
		require.Len(t, res.Hits, 4)
	})

	t.Run("huge offsets are rejected without overflowing", func(t *testing.T) {
		b := newReadFilteredBackend(&fakeUsers{n: 4}, accessFor(func(string) bool { return true }), tracing.NewNoopTracerService())
		_, err := b.Search(ctx, SearchQuery{Limit: 1, Offset: math.MaxInt64})
		require.ErrorIs(t, err, errTooManyMatches)
		_, err = b.Search(ctx, SearchQuery{Limit: 1, Offset: maxReadableScanned})
		require.ErrorIs(t, err, errTooManyMatches)
	})

	t.Run("stops with an error when too many matches are unreadable", func(t *testing.T) {
		b := newReadFilteredBackend(&fakeUsers{n: maxReadableScanned * 2}, accessFor(func(string) bool { return false }), tracing.NewNoopTracerService())
		_, err := b.Search(ctx, SearchQuery{Limit: 5})
		require.Error(t, err)
		require.Contains(t, err.Error(), "too many matches")
	})

	t.Run("access client errors fail the search", func(t *testing.T) {
		client := &mockAccessClient{batchCheckFunc: func(context.Context, authlib.AuthInfo, authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
			return authlib.BatchCheckResponse{}, fmt.Errorf("access service unavailable")
		}}
		b := newReadFilteredBackend(&fakeUsers{n: 4}, client, tracing.NewNoopTracerService())
		_, err := b.Search(ctx, SearchQuery{Limit: 2})
		require.Error(t, err)
	})

	t.Run("missing access client is an error, not an unfiltered search", func(t *testing.T) {
		b := newReadFilteredBackend(&fakeUsers{n: 4}, nil, tracing.NewNoopTracerService())
		_, err := b.Search(ctx, SearchQuery{Limit: 2})
		require.Error(t, err)
	})
}

func TestNamespaceScopedLegacySearch(t *testing.T) {
	svc := orgtest.NewMockService(t)
	var got *org.SearchOrgUsersQuery
	svc.On("SearchOrgUsers", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		got = args.Get(1).(*org.SearchOrgUsersQuery)
	}).Return(&org.SearchOrgUsersQueryResult{
		OrgUsers:   []*org.OrgUserDTO{{UID: "a", Email: "a@example.com"}, {UID: "b"}},
		TotalCount: 2,
	}, nil)

	b := NewNamespaceScopedLegacySearchClient(svc, tracing.NewNoopTracerService(), &setting.Cfg{AppSubURL: "/grafana"},
		accessFor(func(name string) bool { return name == "a" }), nil)
	ctx := identity.WithRequester(context.Background(), &legacyuser.SignedInUser{OrgID: 99})

	res, err := b.Search(ctx, SearchQuery{Namespace: "org-3", Limit: 10})
	require.NoError(t, err)
	require.Equal(t, []string{"a"}, names(res.Hits), "unreadable users must be dropped")
	require.Equal(t, int64(1), res.TotalHits)
	require.Equal(t, "/grafana/avatar/", (*res.Hits[0].AvatarUrl)[:len("/grafana/avatar/")], "avatar URLs use the given config")
	require.EqualValues(t, 3, got.OrgID, "the org comes from the namespace, not the caller")
	require.True(t, got.DontEnforceAccessControl)

	_, err = b.Search(ctx, SearchQuery{Namespace: "bogus"})
	require.Error(t, err)
}
