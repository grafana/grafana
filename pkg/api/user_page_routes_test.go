package api

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/api/routing"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/web"
	"github.com/grafana/grafana/pkg/web/webtest"
)

func TestUserPageRoutes(t *testing.T) {
	server := SetupAPITestServer(t, func(hs *HTTPServer) {
		hs.RouteRegister = &pageRouteRegister{RouteRegister: hs.RouteRegister, t: t, index: hs.Index, prefix: "/admin/users/edit/"}
	})
	server.HttpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for _, page := range []string{"", "/teams", "/roles", "/organizations", "/sessions", "/authentication", "/unknown"} {
		for _, action := range []string{accesscontrol.ActionOrgUsersRead, accesscontrol.ActionUsersRead, ""} {
			t.Run(page+"/"+action, func(t *testing.T) {
				caller := &user.SignedInUser{
					UserID:      1,
					OrgID:       1,
					Permissions: map[int64]map[string][]string{1: {action: {}}},
				}
				res, err := server.Send(webtest.RequestWithSignedInUser(server.NewRequest(http.MethodGet, "/admin/users/edit/alice"+page, nil), caller))
				require.NoError(t, err)
				t.Cleanup(func() { require.NoError(t, res.Body.Close()) })
				if action == "" {
					require.Equal(t, http.StatusFound, res.StatusCode)
					require.Equal(t, "/", res.Header.Get("Location"))
				} else {
					require.Equal(t, http.StatusOK, res.StatusCode)
				}
			})
		}
	}
}

// pageRouteRegister swaps the index handler of the page routes under prefix for a stub.
type pageRouteRegister struct {
	routing.RouteRegister
	t      *testing.T
	index  web.Handler
	prefix string
}

func (r *pageRouteRegister) Get(pattern string, handlers ...web.Handler) {
	if strings.HasPrefix(pattern, r.prefix) {
		require.Equal(r.t, reflect.ValueOf(r.index).Pointer(), reflect.ValueOf(handlers[len(handlers)-1]).Pointer())
		// Exercise the registered route and authorization without the unrelated index-rendering dependencies.
		handlers[len(handlers)-1] = func(c *contextmodel.ReqContext) { c.Resp.WriteHeader(http.StatusOK) }
	}
	r.RouteRegister.Get(pattern, handlers...)
}

func TestOrgDashboardPreferencesPageRoute(t *testing.T) {
	server := SetupAPITestServer(t, func(hs *HTTPServer) {
		hs.RouteRegister = &pageRouteRegister{RouteRegister: hs.RouteRegister, t: t, index: hs.Index, prefix: "/org/dashboards"}
	})
	server.HttpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	// The same access as /org/, the General tab of the same page.
	for name, tc := range map[string]struct {
		permissions map[string][]string
		allowed     bool
	}{
		"org preferences read and write":  {permissions: map[string][]string{accesscontrol.ActionOrgsPreferencesRead: {}, accesscontrol.ActionOrgsPreferencesWrite: {}}, allowed: true},
		"orgs read and write":             {permissions: map[string][]string{accesscontrol.ActionOrgsRead: {}, accesscontrol.ActionOrgsWrite: {}}, allowed: true},
		"orgs read and preferences write": {permissions: map[string][]string{accesscontrol.ActionOrgsRead: {}, accesscontrol.ActionOrgsPreferencesWrite: {}}},
		"org preferences read only":       {permissions: map[string][]string{accesscontrol.ActionOrgsPreferencesRead: {}}},
		"no permissions":                  {permissions: map[string][]string{}},
	} {
		t.Run(name, func(t *testing.T) {
			caller := &user.SignedInUser{UserID: 1, OrgID: 1, Permissions: map[int64]map[string][]string{1: tc.permissions}}
			res, err := server.Send(webtest.RequestWithSignedInUser(server.NewRequest(http.MethodGet, "/org/dashboards", nil), caller))
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, res.Body.Close()) })

			if tc.allowed {
				require.Equal(t, http.StatusOK, res.StatusCode)
			} else {
				require.Equal(t, http.StatusFound, res.StatusCode)
				require.Equal(t, "/", res.Header.Get("Location"))
			}
		})
	}
}

func TestChangePasswordRedirect(t *testing.T) {
	server := SetupAPITestServer(t, func(hs *HTTPServer) {
		hs.Cfg = setting.NewCfg()
		hs.Cfg.AppSubURL = "/grafana"
	})
	server.HttpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	res, err := server.Send(server.NewGetRequest("/.well-known/change-password"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, res.Body.Close()) })
	require.Equal(t, http.StatusFound, res.StatusCode)
	require.Equal(t, "/grafana/profile/password", res.Header.Get("Location"))
}
