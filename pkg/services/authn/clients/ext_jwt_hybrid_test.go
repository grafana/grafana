package clients

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	authlib "github.com/grafana/authlib/authn"
	claims "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	"gopkg.in/ini.v1"

	"github.com/grafana/grafana/pkg/infra/tracing"
	v3 "github.com/grafana/grafana/pkg/plugins/backendplugin/v3"
	"github.com/grafana/grafana/pkg/services/authn"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginauth"
	"github.com/grafana/grafana/pkg/setting"
)

// With a real signer and [plugins] local_api_access, Grafana's API trusts the real
// signer's tokens and the tokens it signs for its own plugins.
func TestExtendedJWT_hybridPluginTokens(t *testing.T) {
	featuremgmt.WithEnabledFlags(t, featuremgmt.FlagApppluginsLoadAppManifest)
	realKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	otherKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &realKey.PublicKey, KeyID: "default", Algorithm: string(jose.ES256), Use: "sig"}}}))
	}))
	t.Cleanup(server.Close)

	cfg := &setting.Cfg{
		Raw:        ini.Empty(),
		Protocol:   setting.HTTPScheme,
		HTTPPort:   "3000",
		ExtJWTAuth: setting.ExtJWTSettings{JWKSUrl: server.URL, Audiences: []string{"grafana"}},
	}
	cfg.Raw.Section("plugins").Key("local_api_access").SetValue("true")
	pluginAuth, err := pluginauth.ProvideConfig(cfg)
	require.NoError(t, err)
	require.True(t, pluginAuth.Hybrid)
	require.False(t, pluginAuth.LocalTokens())
	client := ProvideExtendedJWTWithPluginAuth(cfg, tracing.InitializeTracerForTest(), pluginAuth)
	require.True(t, client.IsEnabled(t.Context()), "enabled without [auth.extended_jwt] enabled")

	request := func(token string) *authn.Request {
		return &authn.Request{HTTPRequest: &http.Request{Header: http.Header{"X-Access-Token": {token}}}}
	}
	signedBy := func(key *ecdsa.PrivateKey, kid string) string {
		signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: key}, (&jose.SignerOptions{}).WithType(jose.ContentType(authlib.TokenTypeAccess)).WithHeader("kid", kid))
		require.NoError(t, err)
		token, err := jwt.Signed(signer).Claims(jwt.Claims{Subject: "access-policy:policy-1", Audience: jwt.Audience{"grafana"}, Expiry: jwt.NewNumericDate(time.Now().Add(time.Hour))}).
			Claims(authlib.AccessTokenClaims{Namespace: "default"}).Serialize()
		require.NoError(t, err)
		return token
	}

	t.Run("a token of the real signer", func(t *testing.T) {
		identity, err := client.Authenticate(t.Context(), request(signedBy(realKey, "default")))
		require.NoError(t, err)
		require.Equal(t, "policy-1", identity.ID)
	})

	t.Run("a token of a plugin Grafana started", func(t *testing.T) {
		token, err := v3.SignLocalAccessToken(t.Context(), v3.LocalAccessPolicy{PluginID: "example-app", Audiences: []string{"grafana"}, Permissions: []string{"folder.grafana.app/folders:get"}},
			authlib.TokenExchangeRequest{Namespace: "*", Audiences: []string{"grafana"}})
		require.NoError(t, err)
		require.True(t, client.Test(t.Context(), request(token)))
		identity, err := client.Authenticate(t.Context(), request(token))
		require.NoError(t, err)
		require.Equal(t, claims.TypeAccessPolicy, identity.Type)
		require.Equal(t, "example-app", identity.ID)
	})

	t.Run("a token of another signer", func(t *testing.T) {
		_, err := client.Authenticate(t.Context(), request(signedBy(otherKey, "default")))
		require.Error(t, err)
		_, err = client.Authenticate(t.Context(), request(signedBy(otherKey, v3.LocalKeyID)))
		require.Error(t, err, "a token claiming the local key's ID verifies only with it")
	})
}
