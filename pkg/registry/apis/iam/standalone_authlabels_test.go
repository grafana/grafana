package iam

import (
	"context"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"

	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/registry/apis/iam/user"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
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

	got, err := provider.GetAuthModules(context.Background(), "default", []iamv0.GetSearchUsersUserHit{{Name: "a"}, {Name: "b"}, {Name: "c"}})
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
			got, err := s.GetAuthModules(context.Background(), "default", hits)
			require.NoError(t, err)
			require.Equal(t, map[string]string{"a": tc.want}, got)
		})
	}
}

func TestUnifiedAuthLabelsListFollowsPages(t *testing.T) {
	lister := &fakeAuthInfoLister{
		pageSize: 1,
		byUser: map[string][]iamv0.AuthInfo{
			"a": {authInfo("ldap", 10), authInfo("saml", 20), authInfo("oauth_github", 30), authInfo("oauth_google", 5)},
		},
	}
	got, err := unifiedAuthLabels{storage: func() rest.Storage { return lister }}.GetAuthModules(context.Background(), "default", []iamv0.GetSearchUsersUserHit{{Name: "a"}})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"a": "oauth_github"}, got)
	require.Equal(t, 4, lister.lists)
}
