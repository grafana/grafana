package v3

import (
	"testing"
	"testing/synctest"
	"time"

	authnlib "github.com/grafana/authlib/authn"
	"github.com/stretchr/testify/require"
)

// A core app's tokens are its policy's, and reused like those of the local
// token exchange: for the exact same request, for at most half their
// lifetime, and never past the subject token's expiry.
func TestLocalPolicyExchanger(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		signer, err := sharedLocalExchanger()
		require.NoError(t, err)
		policy := LocalAccessPolicy{
			PluginID:             "grafana-policytest-app",
			Audiences:            []string{"policytest.grafana.app", "grafana"},
			Permissions:          []string{"policytest.grafana.app/widgets:get"},
			DelegatedPermissions: []string{"plugins.app:access"},
		}
		exchanger, err := NewLocalPolicyExchanger(policy)
		require.NoError(t, err)
		exchange := func(req authnlib.TokenExchangeRequest) string {
			t.Helper()
			rsp, err := exchanger.Exchange(t.Context(), req)
			require.NoError(t, err)
			return rsp.Token
		}
		// What the app's in-process server is called with for a caller: a token
		// for the app, signed now, so the fake clock decides its expiry.
		callerToken := func(lifetime time.Duration) string {
			t.Helper()
			token, err := signer.sign("access-policy:grafana", []string{policy.PluginID},
				authnlib.AccessTokenClaims{Namespace: "policytest-ns"}, lifetime)
			require.NoError(t, err)
			return token
		}

		own := authnlib.TokenExchangeRequest{Namespace: "policytest-ns", Audiences: []string{"policytest.grafana.app"}}
		first := exchange(own)
		require.Equal(t, first, exchange(own), "the same request reuses its token")
		require.NotEqual(t, first, exchange(authnlib.TokenExchangeRequest{Namespace: "policytest-other", Audiences: own.Audiences}))

		verifier := authnlib.NewAccessTokenVerifier(authnlib.VerifierConfig{AllowedAudiences: []string{"policytest.grafana.app"}}, signer.keys)
		claims, err := verifier.Verify(t.Context(), first)
		require.NoError(t, err)
		require.Equal(t, "access-policy:"+policy.PluginID, claims.Subject)
		require.Equal(t, policy.Permissions, claims.Rest.Permissions)

		onBehalf := authnlib.TokenExchangeRequest{Namespace: "policytest-ns", Audiences: own.Audiences, SubjectToken: callerToken(localTokenTTL)}
		caller := exchange(onBehalf)
		require.Equal(t, caller, exchange(onBehalf), "a caller's request reuses its token")

		limit := 60
		uncached := authnlib.TokenExchangeRequest{Namespace: "policytest-ns", Audiences: own.Audiences, ExpiresIn: &limit}
		require.NotEqual(t, exchange(uncached), exchange(uncached), "a request with a lifetime is signed afresh")

		_, err = exchanger.Exchange(t.Context(), authnlib.TokenExchangeRequest{Namespace: "policytest-ns", Audiences: []string{"dashboard.grafana.app"}})
		require.ErrorIs(t, err, ErrLocalAccessDenied, "the policy decides the audiences")

		time.Sleep(localTokenReuse - time.Second)
		require.Equal(t, first, exchange(own))
		time.Sleep(time.Second)
		require.NotEqual(t, first, exchange(own), "a token is reused for at most half its lifetime")

		short := authnlib.TokenExchangeRequest{Namespace: "policytest-ns", Audiences: own.Audiences, SubjectToken: callerToken(time.Minute)}
		token := exchange(short)
		time.Sleep(time.Minute - time.Second)
		require.Equal(t, token, exchange(short))
		time.Sleep(time.Second)
		require.NotEqual(t, token, exchange(short), "a token is not reused past its subject token's expiry")
	})
}

// Each policy has its own tokens, though the requests are the same.
func TestLocalPolicyExchangersDoNotShareTokens(t *testing.T) {
	req := authnlib.TokenExchangeRequest{Namespace: "default", Audiences: []string{"grafana"}}
	subjects := map[string]bool{}
	for _, pluginID := range []string{"grafana-a-app", "grafana-b-app"} {
		exchanger, err := NewLocalPolicyExchanger(LocalAccessPolicy{PluginID: pluginID, Audiences: []string{"grafana"}})
		require.NoError(t, err)
		rsp, err := exchanger.Exchange(t.Context(), req)
		require.NoError(t, err)
		parsed, err := authnlib.Parse(rsp.Token)
		require.NoError(t, err)
		var claims struct {
			Subject string `json:"sub"`
		}
		require.NoError(t, parsed.UnsafeClaimsWithoutVerification(&claims))
		subjects[claims.Subject] = true
	}
	require.Equal(t, map[string]bool{"access-policy:grafana-a-app": true, "access-policy:grafana-b-app": true}, subjects)
}
