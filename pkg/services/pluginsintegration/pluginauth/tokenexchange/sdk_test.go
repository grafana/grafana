package tokenexchange

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	authnlib "github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/metadata"
	"gopkg.in/ini.v1"

	"github.com/grafana/grafana-app-sdk/app"
	sdkauth "github.com/grafana/grafana-plugin-sdk-go/v3/auth"
	"github.com/grafana/grafana-plugin-sdk-go/v3/env"
	"github.com/grafana/grafana-plugin-sdk-go/v3/grafanaclient"
	sdkmanifest "github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana/pkg/infra/tracing"
	v3 "github.com/grafana/grafana/pkg/plugins/backendplugin/v3"
	"github.com/grafana/grafana/pkg/services/authn"
	"github.com/grafana/grafana/pkg/services/authn/clients"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginauth"
	"github.com/grafana/grafana/pkg/setting"
)

// Exercise the plugin SDK's actual HTTP client: its audiences, caller context and
// authentication headers must all agree with the local exchange and Grafana.
func TestSDKLocalTokenRoundTrip(t *testing.T) {
	featuremgmt.WithEnabledFlags(t, featuremgmt.FlagApppluginsLoadAppManifest)
	for _, name := range []string{
		env.JWKS, env.JWKSURL,
		env.APIAccessBearerToken, env.APIAccessCAFile, env.APIAccessInsecureTLS,
	} {
		t.Setenv(name, "")
	}
	cfg := &setting.Cfg{Raw: ini.Empty(), ExtJWTAuth: setting.ExtJWTSettings{Audiences: []string{"grafana"}}}
	localAuth, err := pluginauth.ProvideConfig(cfg)
	require.NoError(t, err)
	grafana := clients.ProvideExtendedJWTWithPluginAuth(cfg, tracing.InitializeTracerForTest(), localAuth)
	signer := newTestServer(t)
	keys, err := v3.LocalKeyRetriever()
	require.NoError(t, err)
	pluginAuth := authnlib.NewAccessTokenAuthenticator(authnlib.NewAccessTokenVerifier(
		authnlib.VerifierConfig{AllowedAudiences: []string{"example-app"}}, keys))
	exchanger, err := v3.LocalTokenExchanger()
	require.NoError(t, err)

	delegatedManifest := &app.ManifestData{
		Group: "example.ext.grafana.app",
		ExtraPermissions: &app.Permissions{DelegatedAccessKinds: []app.KindPermission{
			{Group: "dashboard.grafana.app", Resource: "dashboards", Actions: []app.KindPermissionAction{"get", "list"}},
		}},
	}
	for _, m := range []struct {
		name     string
		manifest *app.ManifestData
		// ownAccess is whether the plugin's own tokens may list dashboards.
		ownAccess bool
	}{
		{name: "access kinds", manifest: testManifest, ownAccess: true},
		{name: "delegated access kinds", manifest: delegatedManifest},
	} {
		capToken, err := v3.IssueLocalAccessPolicyToken("example-app", m.manifest)
		require.NoError(t, err)
		t.Cleanup(func() { v3.RevokeLocalAccessPolicyToken(capToken) })

		for _, tc := range []struct {
			name      string
			namespace string
			orgID     int64
			obo       bool
		}{
			{name: "background request", namespace: "default", orgID: 1},
			{name: "background request in org 2", namespace: "org-2", orgID: 2},
			{name: "on behalf of caller", namespace: "default", orgID: 1, obo: true},
			{name: "on behalf of caller in org 2", namespace: "org-2", orgID: 2, obo: true},
		} {
			t.Run(m.name+"/"+tc.name, func(t *testing.T) {
				api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					id, err := grafana.Authenticate(r.Context(), &authn.Request{HTTPRequest: r, OrgID: tc.orgID})
					if err != nil {
						http.Error(w, err.Error(), http.StatusUnauthorized)
						return
					}
					_ = json.NewEncoder(w).Encode(sdkTestIdentity{
						OrgID: id.OrgID, Type: id.Type, ID: id.ID, UID: id.UID, Namespace: id.Namespace,
						K8s:                  id.ClientParams.FetchPermissionsParams.K8s,
						K8sRestrictedActions: id.ClientParams.FetchPermissionsParams.K8sRestrictedActions,
						Permissions:          id.AccessTokenClaims.Rest.Permissions,
					})
				}))
				defer api.Close()
				t.Setenv(env.APIAccessRouterURL, api.URL)
				t.Setenv(env.APIAccessTokenExchangeURL, signer.URL)
				t.Setenv(env.APIAccessCAPToken, capToken)
				client, err := grafanaclient.New(grafanaclient.WithAudiences(sdkmanifest.TokenExchangeAudiences(sdkManifest(t, m.manifest))...))
				require.NoError(t, err)

				ctx := t.Context()
				if !tc.obo {
					ctx, err = sdkauth.WithRequestNamespace(ctx, tc.namespace)
					require.NoError(t, err)
				} else {
					inbound, err := exchanger.Exchange(ctx, authnlib.TokenExchangeRequest{
						Namespace: tc.namespace, Audiences: []string{"example-app"},
						SubjectToken: sdkTestIDToken(t, tc.namespace),
					})
					require.NoError(t, err)
					caller, err := pluginAuth.Authenticate(ctx, authnlib.NewGRPCTokenProvider(metadata.Pairs("x-access-token", inbound.Token)))
					require.NoError(t, err)
					ctx = types.WithAuthInfo(ctx, caller)
				}
				req, err := client.NewRequest(ctx, http.MethodGet, "/apis/dashboard.grafana.app/v1/namespaces/"+tc.namespace+"/dashboards", nil)
				require.NoError(t, err)
				rsp, err := client.Do(req)
				require.NoError(t, err)
				defer func() { _ = rsp.Body.Close() }()
				require.Equal(t, http.StatusOK, rsp.StatusCode)
				var id sdkTestIdentity
				require.NoError(t, json.NewDecoder(rsp.Body).Decode(&id))
				require.Equal(t, tc.orgID, id.OrgID)
				if tc.obo {
					require.Equal(t, types.TypeUser, id.Type)
					require.Equal(t, "42", id.ID)
					require.Equal(t, "u42", id.UID)
					require.Equal(t, tc.namespace, id.Namespace)
					require.Contains(t, id.K8sRestrictedActions, "dashboard.grafana.app/dashboards:list")
					require.Empty(t, id.Permissions)
				} else {
					require.Equal(t, types.TypeAccessPolicy, id.Type)
					require.Equal(t, "example-app", id.ID)
					if m.ownAccess {
						require.Contains(t, id.K8s, "dashboard.grafana.app/dashboards:list")
					} else {
						require.NotContains(t, id.K8s, "dashboard.grafana.app/dashboards:list", "delegated kinds are not granted to the plugin's own tokens")
					}
				}
			})
		}
	}
}

func sdkManifest(t *testing.T, m *app.ManifestData) sdkmanifest.PluginManifest {
	t.Helper()
	out := sdkmanifest.PluginManifest{APIs: []sdkmanifest.GroupDefinition{{Group: m.Group}}}
	if permissions := m.ExtraPermissions; permissions != nil {
		convert := func(kinds []app.KindPermission) []sdkmanifest.KindPermission {
			raw, err := json.Marshal(kinds)
			require.NoError(t, err)
			var result []sdkmanifest.KindPermission
			require.NoError(t, json.Unmarshal(raw, &result))
			return result
		}
		out.Access.Kinds = convert(permissions.AccessKinds)
		out.Access.Delegated = convert(permissions.DelegatedAccessKinds)
	}
	return out
}

// sdkTestIdentity is what the test API returns about the authenticated identity:
// only the fields the test checks, and never the access token itself.
type sdkTestIdentity struct {
	OrgID                int64
	Type                 types.IdentityType
	ID                   string
	UID                  string
	Namespace            string
	K8s                  []string
	K8sRestrictedActions []string
	Permissions          []string
}

func sdkTestIDToken(t *testing.T, namespace string) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: key},
		(&jose.SignerOptions{}).WithType(jose.ContentType(authnlib.TokenTypeID)))
	require.NoError(t, err)
	token, err := jwt.Signed(signer).Claims(jwt.Claims{
		Subject: "user:42", Expiry: jwt.NewNumericDate(time.Now().Add(time.Minute)),
	}).Claims(authnlib.IDTokenClaims{Identifier: "u42", Type: types.TypeUser, Namespace: namespace}).Serialize()
	require.NoError(t, err)
	return token
}
