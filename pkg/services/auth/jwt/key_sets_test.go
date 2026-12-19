package jwt

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetCacheExpiration(t *testing.T) {
	ks := &keySetHTTP{cacheExpiration: 10 * time.Minute}
	type testCase struct {
		name       string
		header     string
		expiration time.Duration
	}

	testCases := []testCase{
		{
			name:       "no cache control header",
			header:     "",
			expiration: 10 * time.Minute,
		},
		{
			name:       "max-age less than cache duration",
			header:     "max-age=300",
			expiration: 5 * time.Minute,
		},
		{
			name:       "max-age greater than cache duration",
			header:     "max-age=7200",
			expiration: 10 * time.Minute,
		},
		{
			name:       "invalid max-age",
			header:     "max-age=invalid",
			expiration: 10 * time.Minute,
		},
		{
			name:       "multiple cache control directives",
			header:     "max-age=300, no-cache",
			expiration: 5 * time.Minute,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			expiration := ks.getCacheExpiration(tc.header)
			assert.Equal(t, tc.expiration, expiration)
		})
	}
}

// Regression test for #140352: one key go-jose cannot parse must not make the
// whole JWKS unusable; the usable keys in the same set keep working.
func TestParseJWKSSkipsUnsupportedKeys(t *testing.T) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	usable, err := json.Marshal(jose.JSONWebKey{
		Key:       &privateKey.PublicKey,
		KeyID:     "usable",
		Algorithm: "RS256",
		Use:       "sig",
	})
	require.NoError(t, err)

	data := []byte(`{"keys":[` + string(usable) +
		`,{"kty":"XYZ","use":"sig","kid":"made-up-type","v":"AAAA"}]}`)

	ks, err := parseJWKS(data)
	require.NoError(t, err)
	require.Len(t, ks.Keys, 1)
	assert.Equal(t, "usable", ks.Keys[0].KeyID)
	assert.Len(t, ks.Key("usable"), 1)
}

func TestParseJWKSAllUnsupportedKeys(t *testing.T) {
	_, err := parseJWKS([]byte(
		`{"keys":[{"kty":"XYZ","use":"sig","kid":"made-up-type","v":"AAAA"}]}`))
	assert.Error(t, err)
}
