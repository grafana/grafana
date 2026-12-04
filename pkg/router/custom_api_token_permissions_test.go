package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

func TestCustomAPITokenPermissions(t *testing.T) {
	const group = "inventory.stacks-1.x.grafana.app"
	const widgets = "/apis/" + group + "/v0alpha1/namespaces/stacks-1/widgets"
	for _, tc := range []struct {
		name, method, path, permission string
		role                           types.RoleType
		direct, tokenless, allowed     bool
	}{
		{name: "no delegated grant", method: http.MethodPost, path: widgets, role: types.RoleEditor},
		{name: "unrelated grant", method: http.MethodPost, path: widgets, permission: "dashboard.grafana.app:*", role: types.RoleEditor},
		{name: "read cannot create", method: http.MethodPost, path: widgets, permission: group + "/widgets:get", role: types.RoleEditor},
		{name: "direct grant cannot delegate", method: http.MethodPost, path: widgets, permission: group + ":*", role: types.RoleEditor, direct: true},
		{name: "wrong resource", method: http.MethodPost, path: widgets, permission: "*.*.x.grafana.app/secrets:*", role: types.RoleEditor},
		{name: "exact grant", method: http.MethodPost, path: widgets, permission: group + "/widgets:create", role: types.RoleEditor, allowed: true},
		{name: "wildcard grant", method: http.MethodPost, path: widgets, permission: "*.*.x.grafana.app:*", role: types.RoleEditor, allowed: true},
		{name: "viewer cannot write", method: http.MethodPost, path: widgets, permission: "*.*.x.grafana.app:*", role: types.RoleViewer},
		{name: "user without role", method: http.MethodGet, path: widgets, permission: "*.*.x.grafana.app:*", role: types.RoleNone},
		{name: "list maps to get", method: http.MethodGet, path: widgets, permission: "*.*.x.grafana.app/widgets:get", role: types.RoleViewer, allowed: true},
		{name: "watch maps to get", method: http.MethodGet, path: widgets + "?watch=true", permission: "*.*.x.grafana.app/widgets:get", role: types.RoleViewer, allowed: true},
		{name: "patch maps to update", method: http.MethodPatch, path: widgets + "/first", permission: "*.*.x.grafana.app/widgets:update", role: types.RoleEditor, allowed: true},
		{name: "delete collection maps to delete", method: http.MethodDelete, path: widgets, permission: "*.*.x.grafana.app/widgets:delete", role: types.RoleEditor, allowed: true},
		{name: "session caller", method: http.MethodPost, path: widgets, role: types.RoleEditor, tokenless: true, allowed: true},
		{name: "session viewer cannot write", method: http.MethodPost, path: widgets, role: types.RoleViewer, tokenless: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &identity.StaticRequester{Type: types.TypeUser, UserUID: "user-1", OrgID: 1, Namespace: "stacks-1", OrgRole: tc.role}
			if !tc.tokenless {
				caller.AccessToken = "verified-token"
				caller.AccessTokenClaims = &authn.Claims[authn.AccessTokenClaims]{}
				if tc.permission != "" {
					if tc.direct {
						caller.AccessTokenClaims.Rest.Permissions = []string{tc.permission}
					} else {
						caller.AccessTokenClaims.Rest.DelegatedPermissions = []string{tc.permission}
					}
				}
			}
			req := httptest.NewRequest(tc.method, tc.path, nil)
			info, err := utils.NewRequestInfo(req)
			require.NoError(t, err)
			req = req.WithContext(request.WithRequestInfo(identity.WithRequester(req.Context(), caller), info))
			inner := &recordingResourceClient{}
			store := customAPIStore{ResourceClient: inner}
			served := false
			h := &customAPIAuthorizedHandler{writeRole: types.RoleEditor, Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				served = true
				// Every allowed operation crosses the same identity boundary.
				_, err := store.List(req.Context(), &resourcepb.ListRequest{Options: &resourcepb.ListOptions{Key: &resourcepb.ResourceKey{Namespace: "stacks-1", Group: group, Resource: "widgets"}}})
				require.NoError(t, err)
			})}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			require.Equal(t, tc.allowed, served)
			if tc.allowed {
				require.True(t, identity.IsServiceIdentityAuth(inner.caller))
			} else {
				require.Equal(t, http.StatusForbidden, rec.Code)
				require.Nil(t, inner.caller, "denied calls must not reach storage")
			}
		})
	}
}
