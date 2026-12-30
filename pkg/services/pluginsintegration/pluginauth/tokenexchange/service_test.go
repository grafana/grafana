package tokenexchange

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	authnlib "github.com/grafana/authlib/authn"
	"github.com/grafana/grafana-app-sdk/app"
	"github.com/stretchr/testify/require"
	"gopkg.in/ini.v1"

	"github.com/grafana/grafana/pkg/api/routing"
	"github.com/grafana/grafana/pkg/infra/log"
	v3 "github.com/grafana/grafana/pkg/plugins/backendplugin/v3"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginauth"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/web"
)

var testManifest = &app.ManifestData{
	Group: "example.ext.grafana.app",
	ExtraPermissions: &app.Permissions{AccessKinds: []app.KindPermission{
		{Group: "dashboard.grafana.app", Resource: "dashboards", Actions: []app.KindPermissionAction{"get", "list"}},
		{Group: "folder.grafana.app", Resource: "folders", Actions: []app.KindPermissionAction{"get"}},
	}},
}

func TestPolicyFor(t *testing.T) {
	policy := policyFor("example-app", []string{"grafana"}, testManifest)
	require.Equal(t, v3.LocalAccessPolicy{
		PluginID:  "example-app",
		Audiences: []string{"grafana", "example.ext.grafana.app", "apiextensions.k8s.io", "dashboard.grafana.app", "folder.grafana.app"},
		Permissions: []string{
			"example.ext.grafana.app:*",
			"dashboard.grafana.app/dashboards:get",
			"dashboard.grafana.app/dashboards:list",
			"folder.grafana.app/folders:get",
		},
		DelegatedPermissions: []string{
			"plugins.app:access",
			"example.ext.grafana.app:*",
			"dashboard.grafana.app/dashboards:get",
			"dashboard.grafana.app/dashboards:list",
			"folder.grafana.app/folders:get",
		},
	}, policy)
	require.NotContains(t, policy.Permissions, "plugins.app:access", "unscoped app access would grant every app plugin's API")

	require.Empty(t, policyFor("example-app", []string{"grafana"}, nil).Permissions, "a plugin without a manifest may do nothing")

	noGroup := policyFor("example-app", []string{"grafana"}, &app.ManifestData{ExtraPermissions: testManifest.ExtraPermissions})
	require.Empty(t, noGroup.Permissions, "a manifest without a group requests nothing")
	require.Equal(t, []string{"plugins.app:access"}, noGroup.DelegatedPermissions)

	delegated := policyFor("example-app", []string{"grafana"}, &app.ManifestData{
		Group: "example.ext.grafana.app",
		ExtraPermissions: &app.Permissions{
			AccessKinds: []app.KindPermission{
				{Group: "folder.grafana.app", Resource: "folders", Actions: []app.KindPermissionAction{"get"}},
			},
			DelegatedAccessKinds: []app.KindPermission{
				{Group: "dashboard.grafana.app", Resource: "dashboards", Actions: []app.KindPermissionAction{"create", "update"}},
				{Group: "folder.grafana.app", Resource: "folders", Actions: []app.KindPermissionAction{"get", "list"}},
			},
		},
	})
	require.Equal(t, v3.LocalAccessPolicy{
		PluginID:  "example-app",
		Audiences: []string{"grafana", "example.ext.grafana.app", "apiextensions.k8s.io", "folder.grafana.app", "dashboard.grafana.app"},
		Permissions: []string{
			"example.ext.grafana.app:*",
			"folder.grafana.app/folders:get",
		},
		DelegatedPermissions: []string{
			"plugins.app:access",
			"example.ext.grafana.app:*",
			"folder.grafana.app/folders:get",
			"dashboard.grafana.app/dashboards:create",
			"dashboard.grafana.app/dashboards:update",
			"folder.grafana.app/folders:list",
		},
	}, delegated, "delegated access kinds are only delegated, and overlapping entries are merged")

	delegatedOnly := policyFor("example-app", []string{"grafana"}, &app.ManifestData{
		Group: "dashboard.grafana.app",
		ExtraPermissions: &app.Permissions{DelegatedAccessKinds: []app.KindPermission{
			{Group: "dashboard.grafana.app", Resource: "dashboards", Actions: []app.KindPermissionAction{"get"}},
		}},
	})
	require.Empty(t, delegatedOnly.Permissions, "a manifest with only delegated kinds grants its own identity nothing")
	require.Equal(t, []string{"plugins.app:access", "dashboard.grafana.app/dashboards:get"}, delegatedOnly.DelegatedPermissions)

	groupWide := policyFor("example-app", []string{"grafana"}, &app.ManifestData{
		Group: "example.ext.grafana.app",
		ExtraPermissions: &app.Permissions{
			AccessKinds: []app.KindPermission{
				{Group: "folder.grafana.app", Actions: []app.KindPermissionAction{"get"}},
			},
			DelegatedAccessKinds: []app.KindPermission{
				{Group: "*.datasource.grafana.app", Actions: []app.KindPermissionAction{"get", "create"}},
			},
		},
	})
	require.Equal(t, []string{"example.ext.grafana.app:*", "folder.grafana.app:get"}, groupWide.Permissions,
		"a kind without a resource is granted for every resource of its group")
	require.Equal(t, []string{
		"plugins.app:access",
		"example.ext.grafana.app:*",
		"folder.grafana.app:get",
		"*.datasource.grafana.app:get",
		"*.datasource.grafana.app:create",
	}, groupWide.DelegatedPermissions, "a delegated kind without a resource is delegated for every resource of its group")

	core := policyFor("example-app", []string{"grafana"}, &app.ManifestData{Group: "dashboard.grafana.app"})
	require.NotContains(t, core.Permissions, "dashboard.grafana.app:*", "a manifest does not own a core group")
	require.NotContains(t, core.Audiences, "apiextensions.k8s.io", "only plugin groups are served behind that audience")
}

// newTestServer serves the token exchange as Grafana's HTTP server would.
func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	s := &Service{
		cfg: &setting.Cfg{ExtJWTAuth: setting.ExtJWTSettings{Audiences: []string{"grafana"}}},
		log: log.NewNopLogger(),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := &contextmodel.ReqContext{
			Context:      &web.Context{Req: r, Resp: web.NewResponseWriter(r.Method, w)},
			SignedInUser: &user.SignedInUser{},
		}
		s.signAccessToken(c).WriteTo(c)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestSignAccessToken(t *testing.T) {
	srv := newTestServer(t)
	capToken, err := v3.IssueLocalAccessPolicyToken("example-app", testManifest)
	require.NoError(t, err)
	// The client the app SDK uses for API_ACCESS_TOKEN_EXCHANGE_URL and API_ACCESS_CAP_TOKEN.
	exchange := func(token string, req authnlib.TokenExchangeRequest) (string, error) {
		client, err := authnlib.NewTokenExchangeClient(authnlib.TokenExchangeConfig{Token: token, TokenExchangeURL: srv.URL})
		require.NoError(t, err)
		rsp, err := client.Exchange(t.Context(), req)
		if err != nil {
			return "", err
		}
		return rsp.Token, nil
	}
	keys, err := v3.LocalKeyRetriever()
	require.NoError(t, err)
	grafana := authnlib.NewAccessTokenVerifier(authnlib.VerifierConfig{AllowedAudiences: []string{"grafana"}}, keys)

	t.Run("signs the plugin's token", func(t *testing.T) {
		token, err := exchange(capToken, authnlib.TokenExchangeRequest{Namespace: "*", Audiences: []string{"example.ext.grafana.app", "grafana", "apiextensions.k8s.io"}})
		require.NoError(t, err)
		claims, err := grafana.Verify(t.Context(), token)
		require.NoError(t, err)
		require.Equal(t, "access-policy:example-app", claims.Subject)
		require.Contains(t, claims.Rest.Permissions, "dashboard.grafana.app/dashboards:list")
	})

	t.Run("signs for all extension groups with one plugin token", func(t *testing.T) {
		settings := &app.ManifestData{Group: "example-app", ExtraPermissions: testManifest.ExtraPermissions}
		second := &app.ManifestData{Group: "second.ext.grafana.app", ExtraPermissions: &app.Permissions{
			DelegatedAccessKinds: []app.KindPermission{{Group: "folder.grafana.app", Resource: "folders", Actions: []app.KindPermissionAction{"list"}}},
		}}
		multiCAP, err := v3.IssueLocalAccessPolicyToken("example-app", settings, testManifest, second)
		require.NoError(t, err)
		t.Cleanup(func() { v3.RevokeLocalAccessPolicyToken(multiCAP) })
		token, err := exchange(multiCAP, authnlib.TokenExchangeRequest{Namespace: "*", Audiences: []string{"grafana", "apiextensions.k8s.io", testManifest.Group, second.Group}})
		require.NoError(t, err)
		claims, err := grafana.Verify(t.Context(), token)
		require.NoError(t, err)
		require.ElementsMatch(t, []string{
			"example.ext.grafana.app:*", "second.ext.grafana.app:*",
			"dashboard.grafana.app/dashboards:get", "dashboard.grafana.app/dashboards:list", "folder.grafana.app/folders:get",
		}, claims.Rest.Permissions)
		policy := policyFor("example-app", nil, settings, testManifest, second)
		require.ElementsMatch(t, append([]string{"plugins.app:access", "folder.grafana.app/folders:list"}, claims.Rest.Permissions...), policy.DelegatedPermissions)
	})

	t.Run("rejects unknown access policy tokens", func(t *testing.T) {
		_, err := exchange("not-a-cap-token", authnlib.TokenExchangeRequest{Namespace: "*", Audiences: []string{"grafana"}})
		require.ErrorContains(t, err, "invalid access policy token")
	})

	t.Run("rejects the token of a stopped plugin process", func(t *testing.T) {
		stopped, err := v3.IssueLocalAccessPolicyToken("stopped-app", nil)
		require.NoError(t, err)
		v3.RevokeLocalAccessPolicyToken(stopped)
		_, err = exchange(stopped, authnlib.TokenExchangeRequest{Namespace: "*", Audiences: []string{"grafana"}})
		require.ErrorContains(t, err, "invalid access policy token")
	})

	t.Run("rejects audiences outside the manifest", func(t *testing.T) {
		_, err := exchange(capToken, authnlib.TokenExchangeRequest{Namespace: "*", Audiences: []string{"grafana", "other.ext.grafana.app"}})
		require.ErrorContains(t, err, "audience \"other.ext.grafana.app\" is not allowed")
	})

	t.Run("uses the manifest of the process the token was issued to", func(t *testing.T) {
		// Another copy of the same plugin, with a manifest granting more, must
		// not widen the running process's policy.
		other := &app.ManifestData{Group: "example.ext.grafana.app", ExtraPermissions: &app.Permissions{AccessKinds: []app.KindPermission{
			{Group: "iam.grafana.app", Resource: "users", Actions: []app.KindPermissionAction{"list"}},
		}}}
		otherCAP, err := v3.IssueLocalAccessPolicyToken("example-app", other)
		require.NoError(t, err)
		t.Cleanup(func() { v3.RevokeLocalAccessPolicyToken(otherCAP) })

		token, err := exchange(capToken, authnlib.TokenExchangeRequest{Namespace: "*", Audiences: []string{"grafana"}})
		require.NoError(t, err)
		claims, err := grafana.Verify(t.Context(), token)
		require.NoError(t, err)
		require.NotContains(t, claims.Rest.Permissions, "iam.grafana.app/users:list")
		require.Contains(t, claims.Rest.Permissions, "dashboard.grafana.app/dashboards:list")
	})

	t.Run("a plugin without a manifest gets no permissions", func(t *testing.T) {
		otherCAP, err := v3.IssueLocalAccessPolicyToken("other-app", nil)
		require.NoError(t, err)
		token, err := exchange(otherCAP, authnlib.TokenExchangeRequest{Namespace: "*", Audiences: []string{"grafana"}})
		require.NoError(t, err)
		claims, err := grafana.Verify(t.Context(), token)
		require.NoError(t, err)
		require.Equal(t, "access-policy:other-app", claims.Subject)
		require.Empty(t, claims.Rest.Permissions)
	})
}

func TestSignAccessTokenRequests(t *testing.T) {
	srv := newTestServer(t)
	capToken, err := v3.IssueLocalAccessPolicyToken("example-app", testManifest)
	require.NoError(t, err)

	for _, tc := range []struct {
		name          string
		authorization string
		body          string
		want          int
	}{
		{name: "no access policy token", body: `{}`, want: http.StatusUnauthorized},
		{name: "not a bearer token", authorization: capToken, body: `{}`, want: http.StatusUnauthorized},
		{name: "invalid body", authorization: "Bearer " + capToken, body: `{`, want: http.StatusBadRequest},
		{name: "valid request", authorization: "Bearer " + capToken, body: `{"namespace":"*","audiences":["grafana"]}`, want: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(tc.body))
			require.NoError(t, err)
			if tc.authorization != "" {
				req.Header.Set("Authorization", tc.authorization)
			}
			rsp, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			_ = rsp.Body.Close()
			require.Equal(t, tc.want, rsp.StatusCode)
		})
	}
}

func TestSignAccessTokenLoopbackOnly(t *testing.T) {
	capToken, err := v3.IssueLocalAccessPolicyToken("example-app", testManifest)
	require.NoError(t, err)
	t.Cleanup(func() { v3.RevokeLocalAccessPolicyToken(capToken) })
	s := &Service{
		cfg:          &setting.Cfg{ExtJWTAuth: setting.ExtJWTSettings{Audiences: []string{"grafana"}}},
		log:          log.NewNopLogger(),
		loopbackOnly: true,
	}
	call := func(remoteAddr, forwardedFor string) int {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"namespace":"*","audiences":["grafana"]}`))
		req.RemoteAddr = remoteAddr
		req.Header.Set("Authorization", "Bearer "+capToken)
		if forwardedFor != "" {
			req.Header.Set("X-Forwarded-For", forwardedFor)
		}
		rec := httptest.NewRecorder()
		c := &contextmodel.ReqContext{Context: &web.Context{Req: req, Resp: web.NewResponseWriter(req.Method, rec)}, SignedInUser: &user.SignedInUser{}}
		s.signAccessToken(c).WriteTo(c)
		return rec.Code
	}

	require.Equal(t, http.StatusOK, call("127.0.0.1:51234", ""))
	require.Equal(t, http.StatusOK, call("[::1]:51234", ""))
	require.Equal(t, http.StatusForbidden, call("192.0.2.10:51234", ""), "a valid CAP token from another host is refused")
	require.Equal(t, http.StatusForbidden, call("192.0.2.10:51234", "127.0.0.1"), "forwarding headers are not trusted")
}

func TestProvideServiceLocalAPIURL(t *testing.T) {
	featuremgmt.WithEnabledFlags(t, featuremgmt.FlagApppluginsLoadAppManifest)
	for _, tc := range []struct {
		name, override, jwksURL string
		registered              bool
		wantRemoteStatus        int
	}{
		{name: "automatic loopback", registered: true, wantRemoteStatus: http.StatusForbidden},
		{name: "explicit loopback", override: "http://127.0.0.1:4321", registered: true, wantRemoteStatus: http.StatusForbidden},
		{name: "explicit localhost", override: "http://LOCALHOST:4321", registered: true, wantRemoteStatus: http.StatusForbidden},
		{name: "explicit interface", override: "http://192.0.2.10:4321", registered: true, wantRemoteStatus: http.StatusOK},
		{name: "explicit hostname", override: "https://grafana.internal:8443", registered: true, wantRemoteStatus: http.StatusOK},
		{name: "invalid override", override: "/relative"},
		{name: "external signer", jwksURL: "https://auth.example.com/keys"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &setting.Cfg{Raw: ini.Empty(), Protocol: setting.HTTPScheme, HTTPPort: "4321", ExtJWTAuth: setting.ExtJWTSettings{JWKSUrl: tc.jwksURL, Audiences: []string{"grafana"}}}
			cfg.Raw.Section("plugins").Key("local_api_url").SetValue(tc.override)
			routes := &exchangeRoutes{}
			// As at startup: an invalid override fails the plugin configuration.
			pluginAuth, err := pluginauth.ProvideConfig(t.Context(), cfg)
			if err != nil {
				require.False(t, tc.registered)
				return
			}
			s := ProvideService(cfg, pluginAuth, routes)
			require.Equal(t, tc.registered, routes.registered)
			if !tc.registered {
				return
			}
			token, err := v3.IssueLocalAccessPolicyToken("example-app", testManifest)
			require.NoError(t, err)
			t.Cleanup(func() { v3.RevokeLocalAccessPolicyToken(token) })
			for _, credential := range []string{token, "invalid"} {
				req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"namespace":"*","audiences":["grafana"]}`))
				req.RemoteAddr = "192.0.2.10:51234"
				req.Header.Set("Authorization", "Bearer "+credential)
				rec := httptest.NewRecorder()
				c := &contextmodel.ReqContext{Context: &web.Context{Req: req, Resp: web.NewResponseWriter(req.Method, rec)}}
				s.signAccessToken(c).WriteTo(c)
				want := tc.wantRemoteStatus
				if credential == "invalid" && want == http.StatusOK {
					want = http.StatusUnauthorized
				}
				require.Equal(t, want, rec.Code)
			}
		})
	}
}

type exchangeRoutes struct {
	routing.RouteRegister
	registered bool
}

func (r *exchangeRoutes) Post(string, ...web.Handler) { r.registered = true }
