package iam

import (
	"context"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"

	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/registry/apis/iam/user"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

type fakeAuthInfoLister struct {
	rest.Storage
	byUser    map[string][]iamv0.AuthInfo
	pageSize  int // when set, lists are split into pages of this size
	lists     int
	selectors []string
	namespace string
}

func (f *fakeAuthInfoLister) NewList() runtime.Object { return &iamv0.AuthInfoList{} }
func (f *fakeAuthInfoLister) Destroy()                {}
func (f *fakeAuthInfoLister) ConvertToTable(context.Context, runtime.Object, runtime.Object) (*metav1.Table, error) {
	return nil, nil
}

func (f *fakeAuthInfoLister) List(ctx context.Context, opts *internalversion.ListOptions) (runtime.Object, error) {
	f.namespace = request.NamespaceValue(ctx)
	uid, _ := opts.FieldSelector.RequiresExactMatch(authInfoUserRefSelector)
	f.selectors = append(f.selectors, uid)
	f.lists++
	items := f.byUser[uid]
	if f.pageSize == 0 {
		return &iamv0.AuthInfoList{Items: items}, nil
	}
	start, _ := strconv.Atoi(opts.Continue)
	end := min(start+f.pageSize, len(items))
	list := &iamv0.AuthInfoList{Items: items[start:end]}
	if end < len(items) {
		list.Continue = strconv.Itoa(end)
	}
	return list, nil
}

func authInfo(module string, created int64) iamv0.AuthInfo {
	return iamv0.AuthInfo{Spec: iamv0.AuthInfoSpec{AuthModule: module, Created: &created}}
}

type fakeLabelProvider map[string]string

func (f fakeLabelProvider) GetAuthModules(context.Context, string, []iamv0.GetSearchUsersUserHit) (map[string]string, error) {
	return f, nil
}

type fixedReadMode bool

func (f fixedReadMode) ReadFromUnified(context.Context, schema.GroupResource) (bool, error) {
	return bool(f), nil
}

func TestUnifiedAuthLabels(t *testing.T) {
	lister := &fakeAuthInfoLister{byUser: map[string][]iamv0.AuthInfo{
		"a": {authInfo("ldap", 10), authInfo("oauth_github", 30), authInfo("saml", 20)},
		"b": {authInfo("oauth_google", 5)},
	}}
	provider := unifiedAuthLabels{storage: func() rest.Storage { return lister }}

	got, err := provider.GetAuthModules(t.Context(), "default", []iamv0.GetSearchUsersUserHit{{Name: "a"}, {Name: "b"}, {Name: "c"}})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"a": "oauth_github", "b": "oauth_google"}, got)
	require.Equal(t, []string{"a", "b", "c"}, lister.selectors)
	require.Equal(t, "default", lister.namespace)
}

func TestStandaloneAuthLabelsSelector(t *testing.T) {
	legacy := fakeLabelProvider{"a": "legacy"}
	unified := fakeLabelProvider{"a": "unified"}
	hits := []iamv0.GetSearchUsersUserHit{{Name: "a"}}

	tests := []struct {
		name    string
		unified bool
		enabled bool
		want    string
	}{
		{name: "legacy read mode", want: "legacy", enabled: true},
		{name: "unified read mode", unified: true, enabled: true, want: "unified"},
		{name: "authinfo api disabled uses legacy", unified: true, enabled: false, want: "legacy"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := standaloneAuthLabelsSelector{
				selector: dualwrite.NewSelector[user.AuthLabelProvider](fixedReadMode(tc.unified), iamv0.AuthInfoResourceInfo.GroupResource(), legacy, unified),
				legacy:   legacy,
				enabled:  func() bool { return tc.enabled },
			}
			got, err := s.GetAuthModules(t.Context(), "default", hits)
			require.NoError(t, err)
			require.Equal(t, map[string]string{"a": tc.want}, got)
		})
	}
}

type fakeIndex struct {
	resourcepb.ResourceIndexClient
	pages    []*resourcepb.ResourceSearchResponse
	err      error
	requests []*resourcepb.ResourceSearchRequest
}

func (f *fakeIndex) Search(_ context.Context, in *resourcepb.ResourceSearchRequest, _ ...grpc.CallOption) (*resourcepb.ResourceSearchResponse, error) {
	f.requests = append(f.requests, in)
	if f.err != nil {
		return nil, f.err
	}
	page := f.pages[min(len(f.requests)-1, len(f.pages)-1)]
	return page, nil
}

type linkRow struct {
	name, uid, module string
	linkCreated       *int64
	created           int64
}

func searchPage(total int64, withLinkCreated bool, rows ...linkRow) *resourcepb.ResourceSearchResponse {
	return searchPageExact(total, true, withLinkCreated, rows...)
}

func searchPageExact(total int64, exact, withLinkCreated bool, rows ...linkRow) *resourcepb.ResourceSearchResponse {
	fields := []*resourcepb.ResourceSearchField{
		{Name: "user", Type: resourcepb.ResourceSearchField_STRING},
		{Name: "authModule", Type: resourcepb.ResourceSearchField_STRING},
		{Name: "created", Type: resourcepb.ResourceSearchField_INT64},
	}
	if withLinkCreated {
		fields = append(fields, &resourcepb.ResourceSearchField{Name: "authLinkCreated", Type: resourcepb.ResourceSearchField_INT64})
	}
	resp := &resourcepb.ResourceSearchResponse{
		Fields:         fields,
		TotalHits:      total,
		TotalHitsExact: exact,
		ResultFormat:   resourcepb.ResourceSearchRequest_FIELD_VALUES,
	}
	for _, r := range rows {
		values := []*resourcepb.ResourceSearchValue{
			{FieldIndex: 0, StringValues: []string{r.uid}},
			{FieldIndex: 1, StringValues: []string{r.module}},
			{FieldIndex: 2, Int64Values: []int64{r.created}},
		}
		if withLinkCreated && r.linkCreated != nil {
			values = append(values, &resourcepb.ResourceSearchValue{FieldIndex: 3, Int64Values: []int64{*r.linkCreated}})
		}
		resp.Rows = append(resp.Rows, &resourcepb.ResourceSearchRow{
			Key:        &resourcepb.ResourceKey{Name: r.name},
			Values:     values,
			SortFields: []string{r.name},
		})
	}
	return resp
}

func TestUnifiedAuthLabelsSearch(t *testing.T) {
	hits := func(uids ...string) []iamv0.GetSearchUsersUserHit {
		out := make([]iamv0.GetSearchUsersUserHit, 0, len(uids))
		for _, uid := range uids {
			out = append(out, iamv0.GetSearchUsersUserHit{Name: uid})
		}
		return out
	}

	t.Run("one search resolves many users and picks the newest link", func(t *testing.T) {
		index := &fakeIndex{pages: []*resourcepb.ResourceSearchResponse{searchPage(4, true,
			linkRow{name: "a-ldap", uid: "a", module: "ldap", linkCreated: new(int64(10))},
			linkRow{name: "a-github", uid: "a", module: "oauth_github", linkCreated: new(int64(30))},
			linkRow{name: "a-saml", uid: "a", module: "saml", linkCreated: new(int64(20))},
			linkRow{name: "b-google", uid: "b", module: "oauth_google", linkCreated: new(int64(5))},
		)}}
		got, err := unifiedAuthLabels{index: index}.GetAuthModules(t.Context(), "default", hits("a", "b", "c", "a"))
		require.NoError(t, err)
		require.Equal(t, map[string]string{"a": "oauth_github", "b": "oauth_google"}, got)

		require.Len(t, index.requests, 1)
		req := index.requests[0]
		require.Equal(t, "default", req.Options.Key.Namespace)
		require.Equal(t, "authinfos", req.Options.Key.Resource)
		require.Len(t, req.Options.Fields, 1)
		require.Equal(t, "user", req.Options.Fields[0].Key)
		require.Equal(t, "in", req.Options.Fields[0].Operator)
		require.Equal(t, []string{"a", "b", "c"}, req.Options.Fields[0].Values)
	})

	t.Run("a row without the indexed time falls back to listing per user", func(t *testing.T) {
		index := &fakeIndex{pages: []*resourcepb.ResourceSearchResponse{searchPage(2, true,
			linkRow{name: "a-ldap", uid: "a", module: "ldap", created: 100},
			linkRow{name: "a-github", uid: "a", module: "oauth_github", linkCreated: new(int64(5))},
		)}}
		lister := &fakeAuthInfoLister{byUser: map[string][]iamv0.AuthInfo{"a": {authInfo("ldap", 10), authInfo("saml", 20)}}}
		got, err := unifiedAuthLabels{index: index, storage: func() rest.Storage { return lister }}.GetAuthModules(t.Context(), "default", hits("a"))
		require.NoError(t, err)
		require.Equal(t, map[string]string{"a": "saml"}, got)
		require.Equal(t, []string{"a"}, lister.selectors)
	})

	t.Run("a user whose links have no module gets no label", func(t *testing.T) {
		index := &fakeIndex{pages: []*resourcepb.ResourceSearchResponse{searchPage(1, true, linkRow{name: "a-empty", uid: "a", linkCreated: new(int64(10))})}}
		got, err := unifiedAuthLabels{index: index}.GetAuthModules(t.Context(), "default", hits("a"))
		require.NoError(t, err)
		require.Empty(t, got)
	})

	t.Run("pages through every link of a user", func(t *testing.T) {
		index := &fakeIndex{pages: []*resourcepb.ResourceSearchResponse{
			searchPage(3, true, linkRow{name: "a-1", uid: "a", module: "ldap", linkCreated: new(int64(10))}, linkRow{name: "a-2", uid: "a", module: "saml", linkCreated: new(int64(20))}),
			searchPage(3, true, linkRow{name: "a-3", uid: "a", module: "oauth_github", linkCreated: new(int64(30))}),
		}}
		got, err := unifiedAuthLabels{index: index, pageSize: 2}.GetAuthModules(t.Context(), "default", hits("a"))
		require.NoError(t, err)
		require.Equal(t, map[string]string{"a": "oauth_github"}, got)
		require.Len(t, index.requests, 2)
		require.EqualValues(t, 2, index.requests[0].Limit)
		require.Empty(t, index.requests[0].SearchAfter)
		require.Equal(t, []string{"a-2"}, index.requests[1].SearchAfter)
	})

	t.Run("an inexact total keeps paging until an empty page", func(t *testing.T) {
		index := &fakeIndex{pages: []*resourcepb.ResourceSearchResponse{
			searchPageExact(1, false, true, linkRow{name: "a-1", uid: "a", module: "ldap", linkCreated: new(int64(10))}),
			searchPageExact(1, false, true, linkRow{name: "a-2", uid: "a", module: "oauth_github", linkCreated: new(int64(30))}),
			searchPageExact(1, false, true),
		}}
		got, err := unifiedAuthLabels{index: index}.GetAuthModules(t.Context(), "default", hits("a"))
		require.NoError(t, err)
		require.Equal(t, map[string]string{"a": "oauth_github"}, got)
		require.Len(t, index.requests, 3)
	})

	t.Run("500 users on one page need one search", func(t *testing.T) {
		rows := make([]linkRow, 0, 500)
		hs := make([]iamv0.GetSearchUsersUserHit, 0, 500)
		for i := range 500 {
			uid := "u" + string(rune('a'+i%26)) + string(rune('a'+i/26))
			rows = append(rows, linkRow{name: uid + "-ldap", uid: uid, module: "ldap", linkCreated: new(int64(1))})
			hs = append(hs, iamv0.GetSearchUsersUserHit{Name: uid})
		}
		index := &fakeIndex{pages: []*resourcepb.ResourceSearchResponse{searchPage(500, true, rows...)}}
		got, err := unifiedAuthLabels{index: index}.GetAuthModules(t.Context(), "default", hs)
		require.NoError(t, err)
		require.Len(t, got, 500)
		require.Len(t, index.requests, 1)
	})

	t.Run("more users than a batch are split", func(t *testing.T) {
		hs := make([]iamv0.GetSearchUsersUserHit, 0, 501)
		for i := range 501 {
			hs = append(hs, iamv0.GetSearchUsersUserHit{Name: "u" + string(rune('a'+i%26)) + string(rune('a'+(i/26)%26)) + string(rune('a'+i/676))})
		}
		index := &fakeIndex{pages: []*resourcepb.ResourceSearchResponse{searchPage(0, true)}}
		_, err := unifiedAuthLabels{index: index}.GetAuthModules(t.Context(), "default", hs)
		require.NoError(t, err)
		require.Len(t, index.requests, 2)
		require.Len(t, index.requests[0].Options.Fields[0].Values, 500)
		require.Len(t, index.requests[1].Options.Fields[0].Values, 1)
	})

	t.Run("an older search server rejecting the field falls back to listing per user", func(t *testing.T) {
		index := &fakeIndex{err: resource.GRPCStatusError(resource.NewBadRequestError(`unknown response field "authLinkCreated"`))}
		lister := &fakeAuthInfoLister{byUser: map[string][]iamv0.AuthInfo{"a": {authInfo("ldap", 10), authInfo("saml", 20)}}}
		got, err := unifiedAuthLabels{index: index, storage: func() rest.Storage { return lister }}.GetAuthModules(t.Context(), "default", hits("a"))
		require.NoError(t, err)
		require.Equal(t, map[string]string{"a": "saml"}, got)
		require.Equal(t, []string{"a"}, lister.selectors)
	})

	t.Run("other search errors are returned, not masked by the fallback", func(t *testing.T) {
		index := &fakeIndex{err: resource.GRPCStatusError(resource.NewBadRequestError(`unknown response field "authModule"`))}
		lister := &fakeAuthInfoLister{}
		_, err := unifiedAuthLabels{index: index, storage: func() rest.Storage { return lister }}.GetAuthModules(t.Context(), "default", hits("a"))
		require.Error(t, err)
		require.Empty(t, lister.selectors)
	})

	t.Run("a response without the field falls back to listing per user", func(t *testing.T) {
		index := &fakeIndex{pages: []*resourcepb.ResourceSearchResponse{searchPage(1, false, linkRow{name: "a-ldap", uid: "a", module: "ldap"})}}
		lister := &fakeAuthInfoLister{byUser: map[string][]iamv0.AuthInfo{"a": {authInfo("ldap", 10), authInfo("saml", 20)}}}
		got, err := unifiedAuthLabels{index: index, storage: func() rest.Storage { return lister }}.GetAuthModules(t.Context(), "default", hits("a"))
		require.NoError(t, err)
		require.Equal(t, map[string]string{"a": "saml"}, got)
		require.Equal(t, []string{"a"}, lister.selectors)
	})

	t.Run("a cancelled context stops the lookup", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		index := &fakeIndex{pages: []*resourcepb.ResourceSearchResponse{searchPage(0, true)}}
		_, err := unifiedAuthLabels{index: index}.GetAuthModules(ctx, "default", hits("a"))
		require.ErrorIs(t, err, context.Canceled)
		require.Empty(t, index.requests)
	})

	t.Run("a namespace is required", func(t *testing.T) {
		_, err := unifiedAuthLabels{index: &fakeIndex{}}.GetAuthModules(t.Context(), "", hits("a"))
		require.Error(t, err)
	})
}

func TestUnifiedAuthLabelsListFollowsPages(t *testing.T) {
	lister := &fakeAuthInfoLister{
		pageSize: 1,
		byUser: map[string][]iamv0.AuthInfo{
			"a": {authInfo("ldap", 10), authInfo("saml", 20), authInfo("oauth_github", 30), authInfo("oauth_google", 5)},
		},
	}
	got, err := unifiedAuthLabels{storage: func() rest.Storage { return lister }}.GetAuthModules(t.Context(), "default", []iamv0.GetSearchUsersUserHit{{Name: "a"}})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"a": "oauth_github"}, got)
	require.Equal(t, 4, lister.lists)
}
