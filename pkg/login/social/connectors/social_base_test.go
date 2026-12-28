package connectors

import (
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/remotecache"
	"github.com/grafana/grafana/pkg/login/social"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/ssosettings/ssosettingstests"
	"github.com/grafana/grafana/pkg/setting"
)

func TestSocialBase_validateIDTokenSignature_Expiry(t *testing.T) {
	const jwkSetURL = "https://idp.example.com/keys"

	key, keyID := createTestRSAKey(t)
	cache := remotecache.NewFakeCacheStorage()
	info := &social.OAuthInfo{ClientId: "client-id", ValidateIDToken: true, JwkSetURL: jwkSetURL}
	provider := mustNewGenericOAuthProvider(t, info, &setting.Cfg{}, nil, ssosettingstests.NewFakeService(), featuremgmt.WithFeatures(), cache)
	require.NoError(t, cache.Set(t.Context(), provider.getJWKSCacheKeyForURL(jwkSetURL), createJWKSResponse(t, key, keyID), 0))

	tests := []struct {
		name string
		// exp returns the value of the exp claim, nil omits the claim.
		exp       func(now time.Time) any
		wantError string
	}{
		{
			name: "exp in the future",
			exp:  func(now time.Time) any { return now.Add(time.Hour).Unix() },
		},
		{
			name: "exp in the past within the leeway",
			exp:  func(now time.Time) any { return now.Add(-jwt.DefaultLeeway).Unix() },
		},
		{
			name:      "exp in the past beyond the leeway",
			exp:       func(now time.Time) any { return now.Add(-jwt.DefaultLeeway - time.Second).Unix() },
			wantError: "token is expired",
		},
		{
			name:      "exp missing",
			exp:       func(time.Time) any { return nil },
			wantError: "ID token has no exp claim",
		},
		{
			name:      "exp is not a number",
			exp:       func(now time.Time) any { return now.Add(time.Hour).Format(time.RFC3339) },
			wantError: "failed to parse ID token exp claim",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				claims := withClaim(map[string]any{"sub": "123456789"}, "exp", tc.exp(time.Now()))
				idToken := signJWT(t, key, keyID, claims)

				rawJSON, err := provider.validateIDTokenSignature(t.Context(), http.DefaultClient, idToken, jwkSetURL)
				if tc.wantError != "" {
					require.ErrorContains(t, err, tc.wantError)
					require.Nil(t, rawJSON)
					return
				}
				require.NoError(t, err)
				require.Contains(t, string(rawJSON), `"sub":"123456789"`)
			})
		})
	}
}
