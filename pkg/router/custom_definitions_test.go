package router

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	authnlib "github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apiserver/pkg/endpoints/request"

	customv0alpha1 "github.com/grafana/grafana/apps/custom/pkg/apis/custom/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/actest"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

func TestStoredDefinitionsGetCustomAPI(t *testing.T) {
	want := testCustomAPI("stacks-1", "inventory")
	value, err := json.Marshal(want)
	require.NoError(t, err)

	for _, tc := range []struct {
		name     string
		response *resourcepb.ReadResponse
		err      error
	}{
		{name: "found", response: &resourcepb.ReadResponse{Value: value}},
		{name: "not found", err: status.Error(codes.NotFound, "missing")},
		{name: "unavailable", err: status.Error(codes.Unavailable, "storage unavailable")},
		{name: "cancelled", err: context.Canceled},
		{name: "invalid JSON", response: &resourcepb.ReadResponse{Value: []byte("{")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &resource.MockResourceClient{}
			t.Cleanup(func() { client.AssertExpectations(t) })
			client.On("Read", mock.Anything, &resourcepb.ReadRequest{Key: &resourcepb.ResourceKey{
				Namespace: "stacks-1",
				Group:     customv0alpha1.APIGroup,
				Resource:  "customapis",
				Name:      "inventory",
			}}).Run(func(args mock.Arguments) {
				requester, err := identity.GetRequester(args.Get(0).(context.Context))
				require.NoError(t, err)
				require.True(t, identity.IsServiceIdentityAuth(requester))
				require.Equal(t, "stacks-1", requester.GetNamespace())
			}).Return(tc.response, tc.err).Once()

			got, err := (storedDefinitions{client: client}).GetCustomAPI(t.Context(), "stacks-1", "inventory")
			switch tc.name {
			case "found":
				require.NoError(t, err)
				require.Equal(t, &want, got)
			case "not found":
				require.True(t, apierrors.IsNotFound(err), "%v", err)
				require.Nil(t, got)
			case "invalid JSON":
				require.ErrorContains(t, err, "decoding CustomAPI inventory in stacks-1")
				require.Nil(t, got)
			default:
				require.ErrorIs(t, err, tc.err)
				require.False(t, apierrors.IsNotFound(err))
				require.Nil(t, got)
			}
		})
	}
}

func TestAuthorizeDefinitions(t *testing.T) {
	user := &identity.StaticRequester{Type: types.TypeUser, UserUID: "u", OrgID: 1, Namespace: "stacks-1", OrgRole: types.RoleEditor}
	policy := func(permissions ...string) *identity.StaticRequester {
		return &identity.StaticRequester{Type: types.TypeAccessPolicy, UserUID: "policy", Namespace: "stacks-1",
			AccessTokenClaims: &authnlib.Claims[authnlib.AccessTokenClaims]{Rest: authnlib.AccessTokenClaims{Permissions: permissions}}}
	}
	_, service := identity.WithServiceIdentity(t.Context(), 1)
	apis := "/apis/custom.grafana.app/v0alpha1/namespaces/stacks-1/customapis"

	for _, tc := range []struct {
		name      string
		requester identity.Requester
		method    string
		path      string
		granted   bool  // what the access client answers
		checkErr  error // what the access client fails with
		want      int
		checked   *types.CheckRequest // the check the access client should get
	}{
		{name: "a granted user lists", requester: user, method: http.MethodGet, path: apis, granted: true, want: http.StatusOK,
			checked: &types.CheckRequest{Verb: "list", Group: "custom.grafana.app", Resource: "customapis", Namespace: "stacks-1"}},
		{name: "a granted user updates one", requester: user, method: http.MethodPut, path: apis + "/inventory", granted: true, want: http.StatusOK,
			checked: &types.CheckRequest{Verb: "update", Group: "custom.grafana.app", Resource: "customapis", Namespace: "stacks-1", Name: "inventory"}},
		{name: "a user without the action", requester: user, method: http.MethodPost, path: apis, want: http.StatusForbidden},
		{name: "a failed check", requester: user, method: http.MethodGet, path: apis, checkErr: errors.New("authz unavailable"), want: http.StatusInternalServerError},
		{name: "discovery needs no permission", requester: user, method: http.MethodGet, path: "/apis/custom.grafana.app/v0alpha1", want: http.StatusOK},
		{name: "an access policy with the action", requester: policy("custom.grafana.app:*"), method: http.MethodPost, path: apis, want: http.StatusOK},
		{name: "an access policy without it", requester: policy("other.grafana.app:*"), method: http.MethodPost, path: apis, want: http.StatusForbidden},
		{
			name:      "parent grant allows status during migration",
			requester: policy("custom.grafana.app/customapis:update"),
			method:    http.MethodPatch,
			path:      apis + "/inventory/status",
			want:      http.StatusOK,
		},
		{
			name:      "sibling grant does not allow status",
			requester: policy("custom.grafana.app/customapis/other:update"),
			method:    http.MethodPatch,
			path:      apis + "/inventory/status",
			want:      http.StatusForbidden,
		},
		{
			name:      "explicit status grant",
			requester: policy("custom.grafana.app/customapis/status:update"),
			method:    http.MethodPatch,
			path:      apis + "/inventory/status",
			want:      http.StatusOK,
		},
		{name: "Grafana's service identity", requester: service, method: http.MethodPost, path: apis, want: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got *types.CheckRequest
			access := newSettingsAccessClient(func(_ types.AuthInfo, req types.CheckRequest) (bool, error) {
				got = &req
				return tc.granted, tc.checkErr
			})
			req := httptest.NewRequest(tc.method, tc.path, nil)
			info, err := utils.NewRequestInfo(req)
			require.NoError(t, err)
			req = req.WithContext(request.WithRequestInfo(identity.WithRequester(req.Context(), tc.requester), info))
			h := &definitionsAuthorizedHandler{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }), access: access}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			require.Equal(t, tc.want, rec.Code, rec.Body.String())
			if tc.checked != nil {
				require.Equal(t, tc.checked, got)
			}
		})
	}
}

// recordingACService records the fixed roles declared to it.
type recordingACService struct {
	actest.FakeService
	declared []ac.RoleRegistration
}

func (s *recordingACService) DeclareFixedRoles(registrations ...ac.RoleRegistration) error {
	s.declared = append(s.declared, registrations...)
	return nil
}

func TestWithCustomAPIsDeclaresDefinitionRoles(t *testing.T) {
	for name, features := range map[string]featuremgmt.FeatureToggles{
		"middleware": featuremgmt.WithFeatures(featuremgmt.FlagGrafanaUseRouterMiddleware),
		// The standalone router serves the definitions, and the AuthZ service
		// reads these roles from Grafana's database.
		"not middleware": featuremgmt.WithFeatures(),
	} {
		t.Run(name, func(t *testing.T) {
			requireDefinitionRolesDeclared(t, features)
		})
	}
}

func requireDefinitionRolesDeclared(t *testing.T, features featuremgmt.FeatureToggles) {
	t.Helper()
	cfg, err := setting.NewCfgFromBytes([]byte("[router]\ncustom_apis_enabled = true"))
	require.NoError(t, err)
	roles := &recordingACService{}
	_, err = WithCustomAPIs(t.Context(), cfg, PluginDependencies{Features: features}, roles, noRoutesLoader{})
	require.NoError(t, err)

	grants := map[string][]string{}
	actions := map[string][]string{}
	for _, r := range roles.declared {
		grants[r.Role.Name] = r.Grants
		for _, p := range r.Role.Permissions {
			actions[r.Role.Name] = append(actions[r.Role.Name], p.Action)
		}
	}
	require.Equal(t, []string{"Viewer"}, grants["fixed:custom.grafana.app:custom:reader"])
	require.Equal(t, []string{"Admin"}, grants["fixed:custom.grafana.app:custom:writer"])
	require.Contains(t, actions["fixed:custom.grafana.app:custom:reader"], "custom.grafana.app/customapis:get")
	require.NotContains(t, actions["fixed:custom.grafana.app:custom:reader"], "custom.grafana.app/customapis:create")
	require.Contains(t, actions["fixed:custom.grafana.app:custom:writer"], "custom.grafana.app/customkinds:create")
	for _, resource := range []string{"customroutes"} {
		require.Contains(t, actions["fixed:custom.grafana.app:custom:reader"], "custom.grafana.app/"+resource+":get")
		require.NotContains(t, actions["fixed:custom.grafana.app:custom:reader"], "custom.grafana.app/"+resource+":create")
		require.Contains(t, actions["fixed:custom.grafana.app:custom:writer"], "custom.grafana.app/"+resource+":create")
	}
}
