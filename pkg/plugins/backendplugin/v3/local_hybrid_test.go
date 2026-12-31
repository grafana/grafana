package v3

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	authnlib "github.com/grafana/authlib/authn"
	"github.com/stretchr/testify/require"
)

// newRealSigner returns a signer for the "real" token signer of a Grafana that
// has one, and the retriever of its public key.
func newRealSigner(t *testing.T) (jose.Signer, authnlib.KeyRetriever) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: key},
		(&jose.SignerOptions{}).WithType(jose.ContentType(authnlib.TokenTypeAccess)).WithHeader("kid", "real-1"))
	require.NoError(t, err)
	return signer, jwksKeys(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "real-1", Algorithm: string(jose.ES256), Use: "sig"}}})
}

func TestCompositeKeysPickBySigner(t *testing.T) {
	exchanger, err := newLocalExchanger()
	require.NoError(t, err)
	_, realKeys := newRealSigner(t)
	keys := compositeKeys{local: exchanger.keys, real: realKeys}

	key, err := keys.Get(t.Context(), LocalKeyID)
	require.NoError(t, err)
	require.Equal(t, LocalKeyID, key.KeyID)
	key, err = keys.Get(t.Context(), "real-1")
	require.NoError(t, err)
	require.Equal(t, "real-1", key.KeyID)
	_, err = keys.Get(t.Context(), "unknown")
	require.Error(t, err)
}

// In the hybrid mode the caller's token a plugin exchanges was signed by the real
// signer, not by the local key.
func TestSignLocalAccessTokenSubjectFromTheRealSigner(t *testing.T) {
	policy := LocalAccessPolicy{
		PluginID:             "example-app",
		Audiences:            []string{"grafana"},
		DelegatedPermissions: []string{"plugins.app:access", "folder.grafana.app/folders:get"},
	}
	signer, realKeys := newRealSigner(t)
	subject, err := jwt.Signed(signer).Claims(jwt.Claims{
		Subject:  "user:u1",
		Audience: jwt.Audience{"example-app"},
		Expiry:   jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}).Claims(authnlib.AccessTokenClaims{Namespace: "stacks-1"}).Serialize()
	require.NoError(t, err)
	req := authnlib.TokenExchangeRequest{Namespace: "stacks-1", Audiences: []string{"grafana"}, SubjectToken: subject}

	exchanger, err := newLocalExchanger()
	require.NoError(t, err)
	_, err = exchanger.signForPolicy(t.Context(), policy, req)
	require.ErrorIs(t, err, ErrLocalAccessDenied, "only local subject tokens verify by default")

	exchanger.subjectKeys = compositeKeys{local: exchanger.keys, real: realKeys}
	token, err := exchanger.signForPolicy(t.Context(), policy, req)
	require.NoError(t, err)
	claims, err := authnlib.NewAccessTokenVerifier(authnlib.VerifierConfig{AllowedAudiences: []string{"grafana"}}, exchanger.keys).Verify(t.Context(), token)
	require.NoError(t, err)
	require.Equal(t, "access-policy:example-app", claims.Subject)
	require.Equal(t, "plugin:example-app", claims.Rest.ServiceIdentity)
	require.NotNil(t, claims.Rest.Actor, "the caller is the actor")
	require.Equal(t, "user:u1", claims.Rest.Actor.Subject)
	require.Equal(t, policy.DelegatedPermissions, claims.Rest.DelegatedPermissions)
}
