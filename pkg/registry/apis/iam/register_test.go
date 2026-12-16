package iam

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"

	badger "github.com/dgraph-io/badger/v4"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	k8srequest "k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"
	genericapiserver "k8s.io/apiserver/pkg/server"
	"k8s.io/apiserver/pkg/storage/storagebackend"
	"k8s.io/kube-openapi/pkg/spec3"
	"k8s.io/kube-openapi/pkg/validation/spec"

	"github.com/grafana/authlib/authn"
	authlib "github.com/grafana/authlib/types"
	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	legacyiamv0 "github.com/grafana/grafana/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/apiserver/appsdk"
	grafanaregistry "github.com/grafana/grafana/pkg/apiserver/registry/generic"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/configprovider"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	iamauthorizer "github.com/grafana/grafana/pkg/registry/apis/iam/authorizer"
	"github.com/grafana/grafana/pkg/registry/apis/iam/display"
	"github.com/grafana/grafana/pkg/registry/apis/iam/noopstorage"
	"github.com/grafana/grafana/pkg/registry/apis/iam/resourcepermission"
	"github.com/grafana/grafana/pkg/registry/apis/iam/sso"
	"github.com/grafana/grafana/pkg/registry/apis/iam/user"
	"github.com/grafana/grafana/pkg/registry/apis/iam/userpermissions"
	"github.com/grafana/grafana/pkg/services/accesscontrol/actest"
	"github.com/grafana/grafana/pkg/services/apiserver"
	"github.com/grafana/grafana/pkg/services/apiserver/appinstaller"
	"github.com/grafana/grafana/pkg/services/apiserver/auth/authorizer/storewrapper"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	"github.com/grafana/grafana/pkg/services/apiserver/options"
	"github.com/grafana/grafana/pkg/services/apiserver/versionpolicy"
	"github.com/grafana/grafana/pkg/services/dashboards/dashboardpreferences"
	"github.com/grafana/grafana/pkg/services/dashboards/dashboardpreferences/dashboardpreferencestest"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/org/orgtest"
	settingsvc "github.com/grafana/grafana/pkg/services/setting"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/unified/apistore"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

type noopUserPermissionsClient struct{}

func (noopUserPermissionsClient) GetUserPermissions(context.Context, authlib.AuthInfo, authlib.GetUserPermissionsRequest) (authlib.GetUserPermissionsResponse, error) {
	return authlib.GetUserPermissionsResponse{}, nil
}

func (noopUserPermissionsClient) InvalidateUserPermissions(context.Context, authlib.AuthInfo, authlib.GetUserPermissionsRequest) error {
	return nil
}

func TestGetAPIRoutes_UserPermissionsGate(t *testing.T) {
	for _, tt := range []struct {
		name    string
		enabled bool
		want    bool
	}{
		{name: "route absent when disabled", enabled: false, want: false},
		{name: "route registered when enabled", enabled: true, want: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := &IdentityAccessManagementAPIBuilder{
				features:        Features{UserPermissionsAPI: tt.enabled},
				display:         display.NewDisplayHandler(),
				userPermissions: userpermissions.NewHandler(noopUserPermissionsClient{}, false),
			}
			routes := b.GetAPIRoutes(legacyiamv0.SchemeGroupVersion)
			found := false
			for _, route := range routes.Root {
				if route.Path == "whoami/permissions" {
					found = true
				}
			}
			require.Equal(t, tt.want, found)
			foundLegacy := false
			for _, route := range routes.Namespace {
				if route.Path == "users/~/permissions" {
					foundLegacy = true
				}
				require.NotEqual(t, "whoami/permissions", route.Path)
			}
			require.Equal(t, tt.want, foundLegacy)
		})
	}
}

type noopAPIRegistrar struct{}

func (noopAPIRegistrar) RegisterAPI(builder.APIGroupBuilder)      {}
func (noopAPIRegistrar) RegisterAppInstaller(appsdk.AppInstaller) {}

func TestRegisterAPIService_UserSearchUsesTenantHiddenUsers(t *testing.T) {
	cfg := &setting.Cfg{HiddenUsers: map[string]struct{}{"startup-hidden": {}}}
	hidden := map[string]struct{}{"tenant-hidden": {}}
	cfgProvider, err := configprovider.ProvideService(&setting.Cfg{HiddenUsers: hidden})
	require.NoError(t, err)

	for _, tc := range []struct {
		name    string
		unified bool
	}{
		{name: "legacy"},
		{name: "unified", unified: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mode := dualwrite.NewMockService(t)
			mode.EXPECT().ReadFromUnified(mock.Anything, iamv0.UserResourceInfo.GroupResource()).Return(tc.unified, nil).Once()
			index := resource.NewMockResourceClient(t)
			orgService := orgtest.NewMockService(t)
			if tc.unified {
				index.EXPECT().Search(mock.Anything, mock.Anything).Run(func(_ context.Context, req *resourcepb.ResourceSearchRequest, _ ...grpc.CallOption) {
					filters := req.GetOptions().GetFields()
					require.Len(t, filters, 1)
					require.Equal(t, "login", filters[0].GetKey())
					require.Equal(t, string(selection.NotIn), filters[0].GetOperator())
					require.Equal(t, []string{"tenant-hidden"}, filters[0].GetValues())
				}).Return(&resourcepb.ResourceSearchResponse{ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES}, nil).Once()
			} else {
				orgService.On("SearchOrgUsers", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
					q := args.Get(1).(*org.SearchOrgUsersQuery)
					require.True(t, q.ExcludeHiddenUsers)
					require.Equal(t, hidden, q.HiddenUsers)
				}).Return(&org.SearchOrgUsersQueryResult{}, nil).Once()
			}

			b, err := RegisterAPIService(cfg, Features{UsersAPI: true}, cfgProvider, noopAPIRegistrar{},
				nil, nil, actest.FakeAccessControl{}, nil, nil, nil, prometheus.NewRegistry(),
				ProvideNoopRoleApiInstaller(), ProvideNoopGlobalRoleApiInstaller(), ProvideNoopTeamLBACApiInstaller(),
				tracing.NewNoopTracerService(), ProvideNoopRoleBindingApiInstaller(), nil, nil, nil,
				mode, index, orgService, nil, nil, apiserver.WithoutRestConfig, resourcepermission.NewMappersRegistry(),
				nil, nil, nil, nil,
			)
			require.NoError(t, err)

			ctx := identity.WithRequester(t.Context(), &identity.StaticRequester{Type: authlib.TypeUser, UserUID: "viewer", OrgID: 1, Namespace: "default"})
			rr := httptest.NewRecorder()
			b.userSearchHandler.DoSearch(rr, httptest.NewRequestWithContext(ctx, http.MethodGet, "/searchUsers?query=tenant", nil))
			require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
		})
	}
}

func TestNewAPIService_WiresLegacyTeamStore(t *testing.T) {
	features := Features{TeamsAPI: true, UsersAPI: true}
	b := NewAPIService(
		nil,
		nil,
		legacysql.NewDatabaseProvider(nil),
		&NoopApiInstaller[*iamv0.RoleBinding]{ResourceInfo: iamv0.RoleBindingInfo},
		&NoopApiInstaller[*iamv0.Role]{ResourceInfo: iamv0.RoleInfo},
		&NoopApiInstaller[*iamv0.GlobalRole]{ResourceInfo: iamv0.GlobalRoleInfo},
		&NoopApiInstaller[*iamv0.TeamLBACRule]{ResourceInfo: iamv0.TeamLBACRuleInfo},
		nil,
		prometheus.NewRegistry(),
		nil,
		nil,
		tracing.InitializeTracerForTest(),
		resourcepermission.NewMappersRegistry(),
		nil,
		features,
	)

	require.NotNil(t, b.legacyTeamStore)
	require.Equal(t, features, b.features)
}

func TestNewAPIService_AuthorizesTeams(t *testing.T) {
	client := &fakeAccessClient{checkFunc: func(_ context.Context, _ authlib.AuthInfo, req authlib.CheckRequest, _ string) (authlib.CheckResponse, error) {
		require.Equal(t, "teams", req.Resource)
		require.Equal(t, "stacks-123", req.Namespace)
		require.Equal(t, "team-a", req.Name)
		require.Empty(t, req.Subresource)
		return authlib.CheckResponse{Allowed: req.Verb == "get" || req.Verb == "get_permissions"}, nil
	}}
	b := NewAPIService(client, nil, legacysql.NewDatabaseProvider(nil),
		ProvideNoopRoleBindingApiInstaller(), ProvideNoopRoleApiInstaller(),
		ProvideNoopGlobalRoleApiInstaller(), ProvideNoopTeamLBACApiInstaller(),
		nil, prometheus.NewRegistry(), nil, nil, tracing.InitializeTracerForTest(),
		resourcepermission.NewMappersRegistry(), nil, Features{TeamsAPI: true},
	)

	for _, typ := range []authlib.IdentityType{authlib.TypeUser, authlib.TypeAccessPolicy} {
		ctx := identity.WithRequester(t.Context(), &identity.StaticRequester{Type: typ, Namespace: "stacks-123"})
		for _, tc := range []struct {
			verb, name, subresource string
			want                    authorizer.Decision
		}{
			{"list", "", "", authorizer.DecisionAllow},
			{"get", "team-a", "", authorizer.DecisionAllow},
			{"get", "team-a", "members", authorizer.DecisionAllow},
			{"create", "team-a", "addmember", authorizer.DecisionDeny},
			{"delete", "team-a", "", authorizer.DecisionDeny},
		} {
			decision, _, err := b.GetAuthorizer().Authorize(ctx, authorizer.AttributesRecord{
				ResourceRequest: true, APIGroup: iamv0.GROUP, Resource: "teams",
				Namespace: "stacks-123", Name: tc.name, Verb: tc.verb, Subresource: tc.subresource,
			})
			require.NoError(t, err)
			require.Equal(t, tc.want, decision, "%s %s teams/%s", typ, tc.verb, tc.subresource)
		}
	}
}

func TestNewAPIService_ServesTeamLBACForSubjectWithoutTeamAPI(t *testing.T) {
	b := NewAPIService(nil, nil, legacysql.NewDatabaseProvider(nil),
		ProvideNoopRoleBindingApiInstaller(), ProvideNoopRoleApiInstaller(),
		ProvideNoopGlobalRoleApiInstaller(), standaloneSubjectRuleInstaller{ProvideNoopTeamLBACApiInstaller()},
		nil, prometheus.NewRegistry(), nil, nil, tracing.InitializeTracerForTest(),
		resourcepermission.NewMappersRegistry(), nil, Features{TeamLBACRulesAPI: true},
	)
	scheme := runtime.NewScheme()
	require.NoError(t, b.InstallSchema(scheme))
	codec := serializer.NewCodecFactory(scheme).LegacyCodec(iamv0.SchemeGroupVersion)
	teamKey := &resourcepb.ResourceKey{Group: iamv0.GROUP, Resource: "teams", Namespace: "stacks-123", Name: "team-a"}
	teamJSON, err := runtime.Encode(codec, &iamv0.Team{
		ObjectMeta: metav1.ObjectMeta{Name: teamKey.Name, Namespace: teamKey.Namespace},
		Spec:       iamv0.TeamSpec{Members: []iamv0.TeamTeamMember{{Name: "user-a"}}},
	})
	require.NoError(t, err)
	group := &genericapiserver.APIGroupInfo{VersionedResourcesStorageMap: map[string]map[string]rest.Storage{}}
	storageOptions := &options.StorageOptions{UnifiedStorageConfig: map[string]setting.UnifiedStorageConfig{
		iamv0.TeamResourceInfo.GroupResource().String(): {DualWriterMode: grafanarest.Mode5},
	}}
	dw := dualwrite.ProvideServiceForTests(&setting.Cfg{UnifiedStorage: storageOptions.UnifiedStorageConfig})
	index := resource.NewMockResourceClient(t)
	index.On("Search", mock.Anything, mock.MatchedBy(func(req *resourcepb.ResourceSearchRequest) bool {
		return req.GetOptions().GetKey().GetNamespace() == "stacks-123"
	})).Return(&resourcepb.ResourceSearchResponse{
		ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		Rows:         []*resourcepb.ResourceSearchRow{{Key: teamKey}},
	}, nil).Once()
	index.EXPECT().Read(mock.Anything, &resourcepb.ReadRequest{Key: teamKey}).Return(&resourcepb.ReadResponse{
		ResourceVersion: 42,
		Value:           teamJSON,
	}, nil).Once()
	getter := apistore.NewRESTOptionsGetterForClient(index, nil, storagebackend.Config{Codec: codec}, nil, nil)
	require.NoError(t, b.UpdateAPIGroupInfo(group, builder.APIGroupOptions{
		Scheme: scheme, OptsGetter: getter,
		DualWriteBuilder:    builder.NewDualWriteBuilder(scheme, storageOptions, dw, nil),
		DualWriteService:    dw,
		StorageOptsRegister: getter.RegisterOptions,
	}))
	storage := group.VersionedResourcesStorageMap[legacyiamv0.VERSION]
	require.NotContains(t, storage, iamv0.TeamResourceInfo.StoragePath())
	endpoint, ok := storage[iamv0.TeamLBACRuleInfo.StoragePath("for-subject")].(rest.Connecter)
	require.True(t, ok)
	responder := &standaloneSubjectResponder{t: t}
	handler, err := endpoint.Connect(t.Context(), "prometheus.ds", nil, responder)
	require.NoError(t, err)
	ctx := identity.WithRequester(t.Context(), &identity.StaticRequester{Namespace: "stacks-123"})
	ctx = k8srequest.WithRequestInfo(ctx, &k8srequest.RequestInfo{Parts: []string{"teamlbacrules", "prometheus.ds", "for-subject", "user", "user-a"}})
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil))
	require.True(t, responder.responded)
}

type standaloneSubjectRuleInstaller struct{ TeamLBACApiInstaller }

func (s standaloneSubjectRuleInstaller) GetRulesForSubjectGetter() rest.Getter { return s }

func (standaloneSubjectRuleInstaller) Get(context.Context, string, *metav1.GetOptions) (runtime.Object, error) {
	return &iamv0.TeamLBACRule{Spec: iamv0.TeamLBACRuleSpec{TeamFilters: map[string][]string{
		"team-a": {`foo="bar"`}, "team-b": {`foo="other"`},
	}}}, nil
}

type standaloneSubjectResponder struct {
	t         *testing.T
	responded bool
}

func (r *standaloneSubjectResponder) Object(status int, obj runtime.Object) {
	require.Equal(r.t, http.StatusOK, status)
	require.Equal(r.t, map[string][]string{"team-a": {`foo="bar"`}}, obj.(*iamv0.GetTeamLBACRulesForSubjectResponse).TeamFilters)
	r.responded = true
}

func (r *standaloneSubjectResponder) Error(err error) { r.t.Fatal(err) }

func TestNewAPIService_WiresResourcePermissionsSearch(t *testing.T) {
	b := NewAPIService(
		nil,
		nil,
		legacysql.NewDatabaseProvider(nil),
		&NoopApiInstaller[*iamv0.RoleBinding]{ResourceInfo: iamv0.RoleBindingInfo},
		&NoopApiInstaller[*iamv0.Role]{ResourceInfo: iamv0.RoleInfo},
		&NoopApiInstaller[*iamv0.GlobalRole]{ResourceInfo: iamv0.GlobalRoleInfo},
		&NoopApiInstaller[*iamv0.TeamLBACRule]{ResourceInfo: iamv0.TeamLBACRuleInfo},
		nil,
		prometheus.NewRegistry(),
		nil,
		nil,
		tracing.InitializeTracerForTest(),
		resourcepermission.NewMappersRegistry(),
		nil,
		Features{ResourcePermissionsAPI: true},
	)

	routes := b.GetAPIRoutes(legacyiamv0.SchemeGroupVersion)
	found := false
	for _, route := range routes.Namespace {
		if route.Path == "resourcepermissions/search" {
			found = true
			break
		}
	}
	require.True(t, found)
}

func TestNewAPIService_WiresSSOStore(t *testing.T) {
	b := NewAPIService(
		nil,
		nil,
		legacysql.NewDatabaseProvider(nil),
		&NoopApiInstaller[*iamv0.RoleBinding]{ResourceInfo: iamv0.RoleBindingInfo},
		&NoopApiInstaller[*iamv0.Role]{ResourceInfo: iamv0.RoleInfo},
		&NoopApiInstaller[*iamv0.GlobalRole]{ResourceInfo: iamv0.GlobalRoleInfo},
		&NoopApiInstaller[*iamv0.TeamLBACRule]{ResourceInfo: iamv0.TeamLBACRuleInfo},
		nil,
		prometheus.NewRegistry(),
		nil,
		nil,
		tracing.InitializeTracerForTest(),
		resourcepermission.NewMappersRegistry(),
		nil,
		Features{},
	)

	// Standalone must wire the read-only SSO store so the SSOSetting kind is served
	// once kubernetesSsoSettingsApi is enabled.
	require.NotNil(t, b.ssoLegacyStore)
}

func TestNewAPIService_AuthorizesWhoami(t *testing.T) {
	b := NewAPIService(
		nil,
		nil,
		legacysql.NewDatabaseProvider(nil),
		&NoopApiInstaller[*iamv0.RoleBinding]{ResourceInfo: iamv0.RoleBindingInfo},
		&NoopApiInstaller[*iamv0.Role]{ResourceInfo: iamv0.RoleInfo},
		&NoopApiInstaller[*iamv0.GlobalRole]{ResourceInfo: iamv0.GlobalRoleInfo},
		&NoopApiInstaller[*iamv0.TeamLBACRule]{ResourceInfo: iamv0.TeamLBACRuleInfo},
		nil,
		prometheus.NewRegistry(),
		nil,
		nil,
		tracing.InitializeTracerForTest(),
		resourcepermission.NewMappersRegistry(),
		nil,
		Features{},
	)

	for _, tc := range []struct {
		name         string
		verb         string
		resourceName string
		subresource  string
		namespace    string
		noIdentity   bool
		want         authorizer.Decision
	}{
		{name: "list", verb: "list", want: authorizer.DecisionAllow},
		{name: "get", verb: "get", want: authorizer.DecisionAllow},
		{name: "permissions", verb: "get", resourceName: "permissions", want: authorizer.DecisionAllow},
		{name: "permissions missing identity", verb: "get", resourceName: "permissions", noIdentity: true, want: authorizer.DecisionDeny},
		{name: "permissions list", verb: "list", resourceName: "permissions", want: authorizer.DecisionDeny},
		{name: "permissions create", verb: "create", resourceName: "permissions", want: authorizer.DecisionDeny},
		{name: "permissions watch", verb: "watch", resourceName: "permissions", want: authorizer.DecisionDeny},
		{name: "permissions subresource", verb: "get", resourceName: "permissions", subresource: "other", want: authorizer.DecisionDeny},
		{name: "permissions namespaced", verb: "get", resourceName: "permissions", namespace: "org-1", want: authorizer.DecisionDeny},
		{name: "missing identity", verb: "list", noIdentity: true, want: authorizer.DecisionDeny},
		{name: "create", verb: "create", want: authorizer.DecisionDeny},
		{name: "watch", verb: "watch", want: authorizer.DecisionDeny},
		{name: "named resource", verb: "get", resourceName: "other", want: authorizer.DecisionDeny},
		{name: "subresource", verb: "get", subresource: "permissions", want: authorizer.DecisionDeny},
		{name: "namespaced", verb: "list", namespace: "default", want: authorizer.DecisionDeny},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if !tc.noIdentity {
				ctx = authlib.WithAuthInfo(ctx, newTestAuthInfo())
			}
			decision, _, err := b.GetAuthorizer().Authorize(ctx, authorizer.AttributesRecord{
				ResourceRequest: true, Resource: "whoami", Verb: tc.verb,
				Name: tc.resourceName, Subresource: tc.subresource, Namespace: tc.namespace,
			})
			if tc.noIdentity {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tc.want, decision)
		})
	}
}

func TestNewAPIService_AuthorizesDisplay(t *testing.T) {
	b := NewAPIService(
		nil,
		nil,
		legacysql.NewDatabaseProvider(nil),
		&NoopApiInstaller[*iamv0.RoleBinding]{ResourceInfo: iamv0.RoleBindingInfo},
		&NoopApiInstaller[*iamv0.Role]{ResourceInfo: iamv0.RoleInfo},
		&NoopApiInstaller[*iamv0.GlobalRole]{ResourceInfo: iamv0.GlobalRoleInfo},
		&NoopApiInstaller[*iamv0.TeamLBACRule]{ResourceInfo: iamv0.TeamLBACRuleInfo},
		nil,
		prometheus.NewRegistry(),
		nil,
		nil,
		tracing.InitializeTracerForTest(),
		resourcepermission.NewMappersRegistry(),
		nil,
		Features{},
	)

	for _, tc := range []struct {
		name       string
		verb       string
		noIdentity bool
		anonymous  bool
		want       authorizer.Decision
	}{
		{name: "list", verb: "list", want: authorizer.DecisionAllow},
		{name: "get", verb: "get", want: authorizer.DecisionAllow},
		{name: "create", verb: "create", want: authorizer.DecisionDeny},
		{name: "delete", verb: "delete", want: authorizer.DecisionDeny},
		{name: "missing identity", verb: "list", noIdentity: true, want: authorizer.DecisionDeny},
		{name: "anonymous", verb: "list", anonymous: true, want: authorizer.DecisionDeny},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if tc.anonymous {
				ctx = identity.WithRequester(ctx, &identity.StaticRequester{Type: authlib.TypeAnonymous})
			} else if !tc.noIdentity {
				ctx = authlib.WithAuthInfo(ctx, newTestAuthInfo())
			}
			decision, _, err := b.GetAuthorizer().Authorize(ctx, authorizer.AttributesRecord{
				ResourceRequest: true, Resource: "display", Verb: tc.verb, Namespace: "stacks-13",
			})
			if tc.noIdentity {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tc.want, decision)
		})
	}
}

func TestNewAPIService_AuthorizesSSOSettings(t *testing.T) {
	b := NewAPIService(
		nil,
		nil,
		legacysql.NewDatabaseProvider(nil),
		&NoopApiInstaller[*iamv0.RoleBinding]{ResourceInfo: iamv0.RoleBindingInfo},
		&NoopApiInstaller[*iamv0.Role]{ResourceInfo: iamv0.RoleInfo},
		&NoopApiInstaller[*iamv0.GlobalRole]{ResourceInfo: iamv0.GlobalRoleInfo},
		&NoopApiInstaller[*iamv0.TeamLBACRule]{ResourceInfo: iamv0.TeamLBACRuleInfo},
		nil,
		prometheus.NewRegistry(),
		nil,
		nil,
		tracing.InitializeTracerForTest(),
		resourcepermission.NewMappersRegistry(),
		nil,
		Features{},
	)

	t.Run("denies provider access for every identity type and verb", func(t *testing.T) {
		for _, typ := range []authlib.IdentityType{authlib.TypeAccessPolicy, authlib.TypeUser, authlib.TypeAnonymous, authlib.TypeUnauthenticated} {
			ctx := identity.WithRequester(t.Context(), &identity.StaticRequester{Type: typ})
			for _, verb := range []string{"get", "list", "watch", "create", "update", "patch", "delete"} {
				name := "github"
				if verb == "list" || verb == "watch" || verb == "create" {
					name = ""
				}
				decision, _, err := b.authorizer.Authorize(ctx, authorizer.AttributesRecord{
					Resource:        legacyiamv0.SSOSettingResourceInfo.GetName(),
					ResourceRequest: true,
					Verb:            verb,
					Name:            name,
				})
				require.NoError(t, err)
				require.Equal(t, authorizer.DecisionDeny, decision, "%s %s", typ, verb)
			}
		}
	})

	loginConfigAttrs := func(verb string) authorizer.AttributesRecord {
		return authorizer.AttributesRecord{
			Resource:        legacyiamv0.SSOSettingResourceInfo.GetName(),
			ResourceRequest: true,
			Verb:            verb,
			Name:            sso.LoginConfigName,
		}
	}

	t.Run("allows an unauthenticated read of the login config", func(t *testing.T) {
		ctx := identity.WithRequester(t.Context(), &identity.StaticRequester{Type: authlib.TypeUnauthenticated})
		decision, _, err := b.authorizer.Authorize(ctx, loginConfigAttrs("get"))
		require.NoError(t, err)
		require.Equal(t, authorizer.DecisionAllow, decision)
	})

	t.Run("denies unauthenticated writes to the login config", func(t *testing.T) {
		ctx := identity.WithRequester(t.Context(), &identity.StaticRequester{Type: authlib.TypeUnauthenticated})
		for _, verb := range []string{"create", "update", "patch", "delete"} {
			decision, _, err := b.authorizer.Authorize(ctx, loginConfigAttrs(verb))
			require.NoError(t, err)
			require.Equal(t, authorizer.DecisionDeny, decision, verb)
		}
	})

	t.Run("denies the login config without an identity", func(t *testing.T) {
		decision, _, _ := b.authorizer.Authorize(t.Context(), loginConfigAttrs("get"))
		require.Equal(t, authorizer.DecisionDeny, decision)
	})
}

func TestNewAPIService_AuthorizesAuthInfo(t *testing.T) {
	b := NewAPIService(
		nil,
		nil,
		legacysql.NewDatabaseProvider(nil),
		&NoopApiInstaller[*iamv0.RoleBinding]{ResourceInfo: iamv0.RoleBindingInfo},
		&NoopApiInstaller[*iamv0.Role]{ResourceInfo: iamv0.RoleInfo},
		&NoopApiInstaller[*iamv0.GlobalRole]{ResourceInfo: iamv0.GlobalRoleInfo},
		&NoopApiInstaller[*iamv0.TeamLBACRule]{ResourceInfo: iamv0.TeamLBACRuleInfo},
		nil,
		prometheus.NewRegistry(),
		nil,
		nil,
		tracing.InitializeTracerForTest(),
		resourcepermission.NewMappersRegistry(),
		nil,
		Features{},
	)

	readPermission := []string{"iam.grafana.app/authinfos:get"}
	serviceToken := func(namespace string, permissions []string) authlib.AuthInfo {
		return authn.NewAccessTokenAuthInfo(authn.Claims[authn.AccessTokenClaims]{
			Rest: authn.AccessTokenClaims{Namespace: namespace, Permissions: permissions},
		})
	}
	userToken := authn.NewIDTokenAuthInfo(
		authn.Claims[authn.AccessTokenClaims]{
			Rest: authn.AccessTokenClaims{Namespace: "stacks-11", DelegatedPermissions: readPermission},
		},
		&authn.Claims[authn.IDTokenClaims]{
			Rest: authn.IDTokenClaims{Type: authlib.TypeUser, Namespace: "stacks-11"},
		},
	)

	for _, tc := range []struct {
		name       string
		verb       string
		namespace  string
		identity   authlib.AuthInfo
		anonymous  bool
		noIdentity bool
		want       authorizer.Decision
	}{
		{name: "service get", verb: "get", namespace: "stacks-11", identity: serviceToken("stacks-11", readPermission), want: authorizer.DecisionAllow},
		{name: "service list", verb: "list", namespace: "stacks-11", identity: serviceToken("stacks-11", readPermission), want: authorizer.DecisionAllow},
		{name: "service watch", verb: "watch", namespace: "stacks-11", identity: serviceToken("stacks-11", readPermission), want: authorizer.DecisionAllow},
		{name: "service wildcard permission", verb: "list", namespace: "stacks-11", identity: serviceToken("stacks-11", []string{"iam.grafana.app:*"}), want: authorizer.DecisionAllow},
		{name: "service without read permission", verb: "list", namespace: "stacks-11", identity: serviceToken("stacks-11", []string{"iam.grafana.app/teams:get"}), want: authorizer.DecisionDeny},
		{name: "service cross namespace", verb: "list", namespace: "stacks-1", identity: serviceToken("stacks-11", readPermission), want: authorizer.DecisionDeny},
		{name: "service cluster-wide list", verb: "list", namespace: "", identity: serviceToken("stacks-11", readPermission), want: authorizer.DecisionDeny},
		{name: "platform cluster-wide list", verb: "list", namespace: "", identity: serviceToken("*", readPermission), want: authorizer.DecisionAllow},
		{name: "platform cross namespace list", verb: "list", namespace: "stacks-1", identity: serviceToken("*", readPermission), want: authorizer.DecisionAllow},
		{name: "service create", verb: "create", namespace: "stacks-11", identity: serviceToken("stacks-11", readPermission), want: authorizer.DecisionDeny},
		{name: "service update", verb: "update", namespace: "stacks-11", identity: serviceToken("stacks-11", readPermission), want: authorizer.DecisionDeny},
		{name: "service patch", verb: "patch", namespace: "stacks-11", identity: serviceToken("stacks-11", readPermission), want: authorizer.DecisionDeny},
		{name: "service delete", verb: "delete", namespace: "stacks-11", identity: serviceToken("stacks-11", readPermission), want: authorizer.DecisionDeny},
		{name: "service deletecollection", verb: "deletecollection", namespace: "stacks-11", identity: serviceToken("stacks-11", readPermission), want: authorizer.DecisionDeny},
		{name: "user with delegated permission", verb: "list", namespace: "stacks-11", identity: userToken, want: authorizer.DecisionDeny},
		{name: "anonymous", verb: "list", namespace: "stacks-11", anonymous: true, want: authorizer.DecisionDeny},
		{name: "missing identity", verb: "list", namespace: "stacks-11", noIdentity: true, want: authorizer.DecisionDeny},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			switch {
			case tc.anonymous:
				ctx = identity.WithRequester(ctx, &identity.StaticRequester{Type: authlib.TypeAnonymous, Namespace: "stacks-11"})
			case !tc.noIdentity:
				ctx = authlib.WithAuthInfo(ctx, tc.identity)
			}
			decision, _, err := b.GetAuthorizer().Authorize(ctx, authorizer.AttributesRecord{
				ResourceRequest: true, APIGroup: "iam.grafana.app", Resource: "authinfos",
				Verb: tc.verb, Namespace: tc.namespace,
			})
			if tc.noIdentity {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tc.want, decision)
		})
	}

	// The cluster-wide list (namespace "") skips the upstream namespace authorizer,
	// so the branch's own namespace check is the only thing that stops a
	// tenant-scoped token from listing every tenant's AuthInfo.
	t.Run("tenant token is denied the cluster-wide list by this branch", func(t *testing.T) {
		ctx := authlib.WithAuthInfo(t.Context(), serviceToken("stacks-11", readPermission))
		decision, reason, err := b.GetAuthorizer().Authorize(ctx, authorizer.AttributesRecord{
			ResourceRequest: true, APIGroup: "iam.grafana.app", Resource: "authinfos",
			Verb: "list", Namespace: "",
		})
		require.NoError(t, err)
		require.Equal(t, authorizer.DecisionDeny, decision)
		require.Equal(t, "authinfos can only be read from the caller's namespace", reason)
	})
}

func TestNewAPIService_LoginConfigGate(t *testing.T) {
	for _, tt := range []struct {
		name     string
		features Features
		settings settingsvc.Service
		want     bool
	}{
		{name: "absent when the SSO settings API is disabled", features: Features{}, settings: noopSettingService{}, want: false},
		{name: "absent without a settings service", features: Features{SSOSettingsAPI: true}, settings: nil, want: false},
		{name: "registered when enabled with a settings service", features: Features{SSOSettingsAPI: true}, settings: noopSettingService{}, want: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := NewAPIService(
				nil,
				nil,
				legacysql.NewDatabaseProvider(nil),
				&NoopApiInstaller[*iamv0.RoleBinding]{ResourceInfo: iamv0.RoleBindingInfo},
				&NoopApiInstaller[*iamv0.Role]{ResourceInfo: iamv0.RoleInfo},
				&NoopApiInstaller[*iamv0.GlobalRole]{ResourceInfo: iamv0.GlobalRoleInfo},
				&NoopApiInstaller[*iamv0.TeamLBACRule]{ResourceInfo: iamv0.TeamLBACRuleInfo},
				nil,
				prometheus.NewRegistry(),
				nil,
				nil,
				tracing.InitializeTracerForTest(),
				resourcepermission.NewMappersRegistry(),
				tt.settings,
				tt.features,
			)

			found := false
			for _, route := range b.GetAPIRoutes(legacyiamv0.SchemeGroupVersion).Namespace {
				if route.Path == "ssosettings/"+sso.LoginConfigName {
					found = true
				}
			}
			require.Equal(t, tt.want, found)
		})
	}
}

type noopSettingService struct {
	settingsvc.Service
}

func TestUpdateTeamLBACRulesAPIGroupWithNoopInstaller(t *testing.T) {
	b := &IdentityAccessManagementAPIBuilder{
		teamLBACApiInstaller: ProvideNoopTeamLBACApiInstaller(),
		dual:                 dualwrite.ProvideTestService(),
		tracing:              tracing.InitializeTracerForTest(),
	}
	defs := iamv0.GetOpenAPIDefinitions(func(string) spec.Ref { return spec.Ref{} })
	routes := b.teamLBACApiInstaller.GetTeamLBACUsageRoutes(defs)
	require.Len(t, routes.Namespace, 1)
	route := routes.Namespace[0]
	require.Equal(t, "teamlbacusage", route.Path)
	responseSchema := route.Spec.Get.Responses.StatusCodeResponses[200].Content["application/json"].Schema
	require.Contains(t, responseSchema.Properties, "counts")
	response := httptest.NewRecorder()
	route.Handler(response, httptest.NewRequest(http.MethodGet, "/apis/iam.grafana.app/v0alpha1/namespaces/org-1/teamlbacusage", nil))
	require.Equal(t, http.StatusForbidden, response.Code)
	require.NotContains(t, response.Body.String(), "counts")
	decision, _, err := b.teamLBACApiInstaller.GetTeamLBACUsageAuthorizer().Authorize(t.Context(), authorizer.AttributesRecord{
		ResourceRequest: true, Resource: "teamlbacusage", Verb: "list", Namespace: "org-1",
	})
	require.NoError(t, err)
	require.Equal(t, authorizer.DecisionDeny, decision)
	b.teamStorage = &noopstorage.NoopREST{ResourceInfo: iamv0.TeamResourceInfo}
	storage := map[string]rest.Storage{}

	err = b.UpdateTeamLBACRulesAPIGroup(&genericapiserver.APIGroupInfo{}, builder.APIGroupOptions{}, storage)
	require.NoError(t, err)
	require.NotNil(t, storage[iamv0.TeamLBACRuleInfo.StoragePath("for-subject")])
}

func TestUpdateTeamLBACRulesAPIGroupWithoutTeamAPI(t *testing.T) {
	for _, unified := range []bool{false, true} {
		t.Run(fmt.Sprintf("unified=%t", unified), func(t *testing.T) {
			scheme := runtime.NewScheme()
			require.NoError(t, iamv0.AddToScheme(scheme))
			b := &IdentityAccessManagementAPIBuilder{
				teamLBACApiInstaller: ProvideNoopTeamLBACApiInstaller(),
				dual:                 dualwrite.ProvideTestService(),
				tracing:              tracing.InitializeTracerForTest(),
			}
			if unified {
				b.unified = resource.NewMockResourceClient(t)
			}
			storage := map[string]rest.Storage{}
			err := b.UpdateTeamLBACRulesAPIGroup(&genericapiserver.APIGroupInfo{}, builder.APIGroupOptions{
				Scheme: scheme, OptsGetter: appinstaller.NewNoopRESTOptionsGetter(),
			}, storage)
			require.NoError(t, err)
			require.NotNil(t, storage[iamv0.TeamLBACRuleInfo.StoragePath("for-subject")])
			require.NotContains(t, storage, iamv0.TeamResourceInfo.StoragePath())
			require.NotContains(t, storage, iamv0.UserResourceInfo.StoragePath())
		})
	}
}

func TestUpdateUsersAPIGroup_TeamsSubresourceRequiresTeamsAPI(t *testing.T) {
	for _, tt := range []struct {
		name            string
		teamsAPIEnabled bool
		wantRegistered  bool
	}{
		{name: "not registered when Teams API is disabled"},
		{name: "registered when Teams API is enabled", teamsAPIEnabled: true, wantRegistered: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			scheme := runtime.NewScheme()
			require.NoError(t, iamv0.AddToScheme(scheme))

			b := &IdentityAccessManagementAPIBuilder{
				dual:    dualwrite.NewMockService(t),
				unified: resource.NewMockResourceClient(t),
				tracing: tracing.InitializeTracerForTest(),
			}
			storage := map[string]rest.Storage{}
			err := b.UpdateUsersAPIGroup(builder.APIGroupOptions{
				Scheme:     scheme,
				OptsGetter: appinstaller.NewNoopRESTOptionsGetter(),
			}, storage, false, tt.teamsAPIEnabled)
			require.NoError(t, err)

			_, registered := storage[iamv0.UserResourceInfo.StoragePath("teams")]
			require.Equal(t, tt.wantRegistered, registered)
		})
	}
}

func TestUpdateUsersAPIGroup_ReadOnly(t *testing.T) {
	for _, tt := range []struct {
		name     string
		readOnly bool
	}{
		{name: "full API exposes write verbs and status"},
		{name: "read-only API exposes only read verbs", readOnly: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			scheme := runtime.NewScheme()
			require.NoError(t, iamv0.AddToScheme(scheme))

			b := &IdentityAccessManagementAPIBuilder{
				dual:     dualwrite.NewMockService(t),
				unified:  resource.NewMockResourceClient(t),
				tracing:  tracing.InitializeTracerForTest(),
				logger:   log.NewNopLogger(),
				features: Features{UsersAPI: true, UsersAPIReadOnly: tt.readOnly},
			}
			storage := map[string]rest.Storage{}
			err := b.UpdateUsersAPIGroup(builder.APIGroupOptions{
				Scheme:     scheme,
				OptsGetter: appinstaller.NewNoopRESTOptionsGetter(),
			}, storage, true, true)
			require.NoError(t, err)

			users := storage[iamv0.UserResourceInfo.StoragePath()]
			require.Implements(t, (*rest.Getter)(nil), users)
			require.Implements(t, (*rest.Lister)(nil), users)
			require.Implements(t, (*rest.Watcher)(nil), users)

			_, isCreater := users.(rest.Creater)
			_, isUpdater := users.(rest.Updater)
			_, isDeleter := users.(rest.GracefulDeleter)
			require.Equal(t, !tt.readOnly, isCreater)
			require.Equal(t, !tt.readOnly, isUpdater)
			require.Equal(t, !tt.readOnly, isDeleter)

			_, hasStatus := storage[iamv0.UserResourceInfo.StoragePath("status")]
			require.Equal(t, !tt.readOnly, hasStatus)

			_, hasTeams := storage[iamv0.UserResourceInfo.StoragePath("teams")]
			require.True(t, hasTeams)
		})
	}
}

func TestNewUserDeleteCascade(t *testing.T) {
	authInfos := struct {
		rest.Storage
		rest.Lister
		rest.GracefulDeleter
	}{}
	notAuthInfos := struct{ rest.Storage }{}
	userStore := &struct{ storewrapper.K8sStorage }{}

	for _, tt := range []struct {
		name            string
		authInfoStorage rest.Storage
		preferences     dashboardpreferences.UserCleaner
		readOnly        bool
		wantCascade     bool
	}{
		{name: "nothing to cascade to"},
		{name: "auth infos only", authInfoStorage: authInfos, wantCascade: true},
		{name: "preferences only", preferences: &dashboardpreferencestest.FakeUserCleaner{}, wantCascade: true},
		{name: "a storage that can't list and delete auth infos, and no preferences", authInfoStorage: notAuthInfos},
		{name: "read-only API", authInfoStorage: authInfos, preferences: &dashboardpreferencestest.FakeUserCleaner{}, readOnly: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := newUserDeleteCascade(userStore, tt.authInfoStorage, tt.preferences, tt.readOnly)

			cascade, isCascade := got.(*user.CascadeDeleter)
			require.Equal(t, tt.wantCascade, isCascade)
			if isCascade {
				require.Same(t, userStore, cascade.K8sStorage)
			} else {
				require.Same(t, userStore, got)
			}
		})
	}
}

func TestNewAPIService_WiresUserPreferencesCleanup(t *testing.T) {
	newService := func(dialConfigs map[schema.GroupResource]iamauthorizer.DialConfig) *IdentityAccessManagementAPIBuilder {
		return NewAPIService(
			nil,
			nil,
			legacysql.NewDatabaseProvider(nil),
			&NoopApiInstaller[*iamv0.RoleBinding]{ResourceInfo: iamv0.RoleBindingInfo},
			&NoopApiInstaller[*iamv0.Role]{ResourceInfo: iamv0.RoleInfo},
			&NoopApiInstaller[*iamv0.GlobalRole]{ResourceInfo: iamv0.GlobalRoleInfo},
			&NoopApiInstaller[*iamv0.TeamLBACRule]{ResourceInfo: iamv0.TeamLBACRuleInfo},
			nil,
			prometheus.NewRegistry(),
			nil,
			dialConfigs,
			tracing.InitializeTracerForTest(),
			resourcepermission.NewMappersRegistry(),
			nil,
			Features{UsersAPI: true},
		)
	}

	t.Run("builds a cleaner from the dashboards dial config", func(t *testing.T) {
		b := newService(map[schema.GroupResource]iamauthorizer.DialConfig{
			{Group: "dashboard.grafana.app", Resource: "dashboards"}: {Host: "https://dashboards.invalid", Audience: "dashboard.grafana.app"},
		})

		require.NotNil(t, b.userPreferences)
	})

	t.Run("builds no cleaner without a dashboards dial config", func(t *testing.T) {
		b := newService(nil)

		require.Nil(t, b.userPreferences)
	})
}

type fakeSettingService struct {
	settingsvc.Service
}

func TestNewAPIService_AppliesSSOConfigProviderWrapper(t *testing.T) {
	calls := 0
	NewAPIService(
		nil,
		nil,
		legacysql.NewDatabaseProvider(nil),
		&NoopApiInstaller[*iamv0.RoleBinding]{ResourceInfo: iamv0.RoleBindingInfo},
		&NoopApiInstaller[*iamv0.Role]{ResourceInfo: iamv0.RoleInfo},
		&NoopApiInstaller[*iamv0.GlobalRole]{ResourceInfo: iamv0.GlobalRoleInfo},
		&NoopApiInstaller[*iamv0.TeamLBACRule]{ResourceInfo: iamv0.TeamLBACRuleInfo},
		nil,
		prometheus.NewRegistry(),
		nil,
		nil,
		tracing.InitializeTracerForTest(),
		resourcepermission.NewMappersRegistry(),
		fakeSettingService{},
		Features{SSOSettingsAPI: true},
		WithSSOConfigProvider(func(p configprovider.ConfigProvider) configprovider.ConfigProvider {
			calls++
			return p
		}),
	)
	require.Equal(t, 1, calls)
}

type recordingTokenExchanger struct {
	mu       sync.Mutex
	requests []authn.TokenExchangeRequest
}

func (e *recordingTokenExchanger) Exchange(_ context.Context, req authn.TokenExchangeRequest) (*authn.TokenExchangeResponse, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.requests = append(e.requests, req)
	return &authn.TokenExchangeResponse{Token: "token-for-" + req.Namespace}, nil
}

func TestNewRemoteUserPreferencesCleaner_ExchangesATokenForEachNamespace(t *testing.T) {
	var mu sync.Mutex
	var received []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		received = append(received, r.Method+" "+r.URL.Path+" "+r.Header.Get("X-Access-Token"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Success"}`)
	}))
	t.Cleanup(server.Close)
	exchanger := &recordingTokenExchanger{}
	cleaner := newRemoteUserPreferencesCleaner(map[schema.GroupResource]iamauthorizer.DialConfig{
		{Group: "dashboard.grafana.app", Resource: "dashboards"}: {Host: server.URL, Audience: "dashboard.grafana.app"},
	}, exchanger)

	require.NoError(t, cleaner.DeleteUserPreferences(t.Context(), "stacks-1", "u1"))
	require.NoError(t, cleaner.DeleteUserPreferences(t.Context(), "stacks-2", "u1"))

	require.Equal(t, []authn.TokenExchangeRequest{
		{Namespace: "stacks-1", Audiences: []string{"dashboard.grafana.app"}},
		{Namespace: "stacks-2", Audiences: []string{"dashboard.grafana.app"}},
	}, exchanger.requests)
	require.Equal(t, []string{
		"DELETE /apis/dashboard.grafana.app/v2beta1/namespaces/stacks-1/dashboardpreferences/user-u1 Bearer token-for-stacks-1",
		"DELETE /apis/dashboard.grafana.app/v2beta1/namespaces/stacks-2/dashboardpreferences/user-u1 Bearer token-for-stacks-2",
	}, received)
}

func TestInstallSchema_ResourcePermissionsGate(t *testing.T) {
	gvk := iamv0.ResourcePermissionInfo.GroupVersionKind()

	tests := []struct {
		name           string
		flagEnabled    bool
		wantRegistered bool
	}{
		{
			name:           "kind registered when flag enabled",
			flagEnabled:    true,
			wantRegistered: true,
		},
		{
			name:           "kind not registered when flag disabled",
			flagEnabled:    false,
			wantRegistered: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := &IdentityAccessManagementAPIBuilder{features: Features{ResourcePermissionsAPI: tt.flagEnabled}}

			scheme := runtime.NewScheme()
			require.NoError(t, b.InstallSchema(scheme))
			require.Equal(t, tt.wantRegistered, scheme.Recognizes(gvk))
		})
	}
}

func TestInstallSchema_UsesResolvedFeatures(t *testing.T) {
	b := &IdentityAccessManagementAPIBuilder{
		features: Features{ResourcePermissionsAPI: true},
	}
	scheme := runtime.NewScheme()

	require.NoError(t, b.InstallSchema(scheme))
	require.True(t, scheme.Recognizes(iamv0.ResourcePermissionInfo.GroupVersionKind()))
}

// TestCodecPathResourcesRegisterOneVersionPerType guards apimachinery's LegacyCodec version-order
// fallback: it only lets preferred_api_version reorder the persisted version when a type has no
// exact-match GVK. It runs InstallSchema for real (all gates on) and walks every type it registers,
// so any resource - not just a hardcoded list - fails here if it starts sharing a Go struct across
// versions. See the dashboard package's test of the same name for the other codec-path group.
func TestCodecPathResourcesRegisterOneVersionPerType(t *testing.T) {
	scheme := runtime.NewScheme()
	b := &IdentityAccessManagementAPIBuilder{features: Features{
		RolesAPI: true, RoleBindingsAPI: true, GlobalRolesAPI: true,
		TeamLBACRulesAPI: true, ResourcePermissionsAPI: true,
	}}
	require.NoError(t, b.InstallSchema(scheme))

	assertNoTypeSpansMultipleGVKs(t, scheme)
}

// commonMultiVersionTypes are registered once per group-version by convention (metav1.
// AddToGroupVersion's WatchEvent/options types, and each app's own PartialObjectMetadata(List)
// registration), plus app-specific types deliberately shared across versions. None of these round-trip
// through Storage.Create, so they're not the risk assertNoTypeSpansMultipleGVKs guards against. Adding
// to this list is a conscious, reviewed exception, not a silent pass - any new entry should say why.
var commonMultiVersionTypes = func() map[reflect.Type]bool {
	m := map[reflect.Type]bool{}
	for _, o := range []runtime.Object{
		&metav1.WatchEvent{}, &metav1.InternalEvent{}, &metav1.ListOptions{}, &metav1.GetOptions{},
		&metav1.DeleteOptions{}, &metav1.CreateOptions{}, &metav1.UpdateOptions{}, &metav1.PatchOptions{},
		&metav1.PartialObjectMetadata{}, &metav1.PartialObjectMetadataList{},
		// legacyiamv0.AddKnownTypes(scheme, version) is called for both legacyiamv0.VERSION and
		// runtime.APIVersionInternal (register.go's InstallSchema) "to avoid the error: no kind is
		// registered for the type" on PATCH/server-side-apply - not a codec-path write; none of these
		// go through StorageOptsRegister with Scheme == nil.
		&legacyiamv0.SSOSetting{}, &legacyiamv0.SSOSettingList{}, &legacyiamv0.UserTeamList{},
		&legacyiamv0.DisplayList{}, &legacyiamv0.TeamMemberList{},
	} {
		m[reflect.TypeOf(o).Elem()] = true
	}
	return m
}()

// assertNoTypeSpansMultipleGVKs walks every type a scheme actually knows about (as built by a
// builder's real InstallSchema) and fails if any resource type is registered at 2+
// GroupVersionKinds. apimachinery's LegacyCodec order-fallback only fires for such a type - the "true
// internal/hub Go struct shared across versions" pattern - so this is what would flip
// preferred_api_version from a discovery-only setting into one that silently picks what gets
// persisted. It intentionally covers every registered resource, not a hardcoded list, so a brand new
// resource kind is checked without editing this test.
func assertNoTypeSpansMultipleGVKs(t *testing.T, scheme *runtime.Scheme) {
	t.Helper()
	byType := map[reflect.Type][]schema.GroupVersionKind{}
	for gvk, typ := range scheme.AllKnownTypes() {
		if commonMultiVersionTypes[typ] {
			continue
		}
		obj, ok := reflect.TypeAssert[runtime.Object](reflect.New(typ))
		if !ok {
			continue
		}
		if unversioned, ok := scheme.IsUnversioned(obj); ok && unversioned {
			continue // e.g. metav1.Status - genuinely version-independent, not a codec-fallback risk
		}
		require.NotEqualf(t, runtime.APIVersionInternal, gvk.Version,
			"%s is registered at the internal version (%v) - a hub type never exactly matches any "+
				"external version in the LegacyCodec's list, so encoding it always hits the "+
				"order-fallback and lets preferred_api_version pick the persisted version", typ, gvk)
		byType[typ] = append(byType[typ], gvk)
	}
	for typ, gvks := range byType {
		require.Lenf(t, gvks, 1,
			"%s is registered at %v - a Go type shared across group versions activates the LegacyCodec "+
				"order-fallback, so preferred_api_version would now silently pick the persisted version "+
				"for this type instead of only ordering API discovery", typ, gvks)
	}
}

// fixedVersionCodec always encodes to a fixed apiVersion, standing in for a real versioning codec
// (e.g. a LegacyCodec after ReorderGroupVersionsForLegacyCodec) that persists a different version
// than the caller declared. Decode/Identifier are unused on the create path this test exercises.
type fixedVersionCodec struct {
	runtime.Codec
	apiVersion string
}

func (c fixedVersionCodec) Encode(_ runtime.Object, w io.Writer) error {
	_, err := fmt.Fprintf(w, `{"apiVersion":%q,"kind":"GlobalRole","metadata":{"name":"over-cap"}}`, c.apiVersion)
	return err
}

// TestNewLocalStore_EnforcesVersionCap is a regression guard for the fix in NewLocalStore: it used
// to build its RESTOptionsGetter with a nil version policy, so writes through the local-store path
// bypassed the group's maxAllowedVersion cap entirely (unlike the sibling uniStore path). This drives
// a real Create through the store NewLocalStore returns and asserts an over-cap write is now rejected.
func TestNewLocalStore_EnforcesVersionCap(t *testing.T) {
	group := iamv0.GROUP

	vp := versionpolicy.NewVersionPolicyRegistry(
		versionpolicy.NewResolver(map[string][]string{group: {"v1", "v0alpha1"}}),
		map[string]versionpolicy.VersionPolicy{group: {MaxAllowedVersion: "v0alpha1"}},
	)
	// GetRESTOptions never touches the client, only original.Codec/original.EncodeVersioner - so a
	// nil client is fine here; this getter stands in for the outer apiserver's RESTOptionsGetter.
	defaultOptsGetter := apistore.NewRESTOptionsGetterForClient(nil, nil, storagebackend.Config{
		Codec: fixedVersionCodec{apiVersion: group + "/v1"}, // simulates a codec persisting above the v0alpha1 cap
	}, nil, vp)

	db, err := badger.Open(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	backend, err := resource.NewKVStorageBackend(resource.KVBackendOptions{
		KvStore:                resource.NewBadgerKV(db),
		DisableStorageServices: true,
	})
	require.NoError(t, err)

	scheme := runtime.NewScheme()
	require.NoError(t, iamv0.AddToScheme(scheme))

	regStore, err := NewLocalStore(iamv0.GlobalRoleInfo, scheme, defaultOptsGetter, prometheus.NewRegistry(), nil, backend, grafanaregistry.SelectableFieldsOptions{})
	require.NoError(t, err)

	ctx := authlib.WithAuthInfo(t.Context(), &identity.StaticRequester{UserID: 1, UserUID: "u1", Type: authlib.TypeUser})
	key, err := regStore.KeyFunc(ctx, "over-cap")
	require.NoError(t, err)

	obj := &iamv0.GlobalRole{}
	obj.Name = "over-cap"
	out := &iamv0.GlobalRole{}
	err = regStore.Storage.Storage.Create(ctx, key, obj, out, 0)

	require.Error(t, err, "write above the group's maxAllowedVersion cap must be rejected")
	require.True(t, apierrors.IsBadRequest(err), "expected a 4xx, got %v", err)
	require.Contains(t, err.Error(), "v0alpha1", "message should name the cap version")
}

func TestPostProcessOpenAPI_PermissionItems(t *testing.T) {
	b := &IdentityAccessManagementAPIBuilder{}
	oas, err := b.PostProcessOpenAPI(&spec3.OpenAPI{
		Info:       &spec.Info{},
		Components: &spec3.Components{Schemas: map[string]*spec.Schema{}},
	})
	require.NoError(t, err)
	require.NotContains(t, oas.Components.Schemas[legacyiamv0.OpenAPIPrefix+"CurrentUserInfo"].Properties, "permissions")
	permissions := oas.Components.Schemas[legacyiamv0.OpenAPIPrefix+"UserPermissions"].Properties["permissions"]
	require.Equal(t, spec.StringOrArray{"array"}, permissions.Type)
	require.NotNil(t, permissions.Items)
	require.NotNil(t, permissions.Items.Schema)
	require.Equal(t, "#/components/schemas/"+legacyiamv0.OpenAPIPrefix+"UserPermission", permissions.Items.Schema.Ref.String())
}
