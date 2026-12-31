package jwt

import (
	"crypto/mldsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"testing"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/setting"
)

func TestVerifyMLDSA(t *testing.T) {
	cases := []struct {
		alg    jose.SignatureAlgorithm
		params mldsa.Parameters
	}{
		{jose.MLDSA44, mldsa.MLDSA44()},
		{jose.MLDSA65, mldsa.MLDSA65()},
		{jose.MLDSA87, mldsa.MLDSA87()},
	}

	for _, tc := range cases {
		t.Run(string(tc.alg), func(t *testing.T) {
			key, err := mldsa.GenerateKey(tc.params)
			require.NoError(t, err)
			otherKey, err := mldsa.GenerateKey(tc.params)
			require.NoError(t, err)

			configureJWKSet := func(t *testing.T, cfg *setting.Cfg) {
				t.Helper()
				jwks, err := json.Marshal(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{
					Key:       key.PublicKey(),
					KeyID:     "mldsa",
					Algorithm: string(tc.alg),
					Use:       "sig",
				}}})
				require.NoError(t, err)
				cfg.JWTAuth.JWKSetValue = base64.StdEncoding.EncodeToString(jwks)
			}

			configurePEM := func(t *testing.T, cfg *setting.Cfg) {
				t.Helper()
				der, err := x509.MarshalPKIXPublicKey(key.PublicKey())
				require.NoError(t, err)
				pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
				cfg.JWTAuth.KeyValue = base64.StdEncoding.EncodeToString(pemBytes)
			}

			for _, src := range []struct {
				name      string
				keyID     string
				configure configureFunc
			}{
				{"JWK set", "mldsa", configureJWKSet},
				{"PEM key", "", configurePEM},
			} {
				t.Run(src.name, func(t *testing.T) {
					svc, err := initAuthService(t, src.configure)
					require.NoError(t, err)

					token := signMLDSA(t, tc.alg, key, src.keyID, jwt.Claims{Subject: subject})
					claims, err := svc.Verify(t.Context(), token)
					require.NoError(t, err)
					assert.Equal(t, subject, claims["sub"])
					assert.True(t, HasSubClaim(token))

					_, err = svc.Verify(t.Context(), signMLDSA(t, tc.alg, otherKey, src.keyID, jwt.Claims{Subject: subject}))
					require.Error(t, err)
				})
			}
		})
	}
}

func signMLDSA(t *testing.T, alg jose.SignatureAlgorithm, key *mldsa.PrivateKey, keyID string, claims any) string {
	t.Helper()

	jwk := jose.JSONWebKey{Key: key, KeyID: keyID, Algorithm: string(alg)}
	sig, err := jose.NewSigner(jose.SigningKey{Algorithm: alg, Key: jwk}, (&jose.SignerOptions{}).WithType("JWT"))
	require.NoError(t, err)
	token, err := jwt.Signed(sig).Claims(claims).Serialize()
	require.NoError(t, err)
	return token
}
