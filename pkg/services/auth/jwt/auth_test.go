package jwt

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/madflojo/testcerts"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana-plugin-sdk-go/backend/httpclient"
	"github.com/grafana/grafana/pkg/infra/remotecache"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/tests/testsuite"
)

type scenarioContext struct {
	ctx        context.Context
	cfg        *setting.Cfg
	authJWTSvc *AuthService
}

type cachingScenarioContext struct {
	scenarioContext
	reqCount *int
}

type configureFunc func(*testing.T, *setting.Cfg)
type scenarioFunc func(*testing.T, scenarioContext)
type cachingScenarioFunc func(*testing.T, cachingScenarioContext)

const subject = "foo-subj"

func TestMain(m *testing.M) {
	testsuite.Run(m)
}

func TestVerifyUsingPKIXPublicKeyFile(t *testing.T) {
	key := rsaKeys[0]
	unknownKey := rsaKeys[1]

	scenario(t, "verifies a token", func(t *testing.T, sc scenarioContext) {
		token := sign(t, key, jwt.Claims{
			Subject: subject,
		}, nil)
		verifiedClaims, err := sc.authJWTSvc.Verify(sc.ctx, token)
		require.NoError(t, err)
		assert.Equal(t, verifiedClaims["sub"], subject)
	}, configurePKIXPublicKeyFile)

	scenario(t, "rejects a token signed by unknown key", func(t *testing.T, sc scenarioContext) {
		token := sign(t, unknownKey, jwt.Claims{
			Subject: subject,
		}, nil)
		_, err := sc.authJWTSvc.Verify(sc.ctx, token)
		require.Error(t, err)
	}, configurePKIXPublicKeyFile)

	publicKeyID := "some-key-id"
	scenario(t, "verifies a token with a specified kid", func(t *testing.T, sc scenarioContext) {
		token := sign(t, key, jwt.Claims{
			Subject: subject,
		}, (&jose.SignerOptions{}).WithHeader("kid", publicKeyID))
		verifiedClaims, err := sc.authJWTSvc.Verify(sc.ctx, token)
		require.NoError(t, err)
		assert.Equal(t, verifiedClaims["sub"], subject)
	}, configurePKIXPublicKeyFile, func(t *testing.T, cfg *setting.Cfg) {
		t.Helper()
		cfg.JWTAuth.KeyID = publicKeyID
	})
}

func TestVerifyUsingJWKSetFile(t *testing.T) {
	configure := func(t *testing.T, cfg *setting.Cfg) {
		t.Helper()

		file, err := os.CreateTemp(t.TempDir(), "jwk-*.json")
		require.NoError(t, err)
		t.Cleanup(func() {
			if err := os.Remove(file.Name()); err != nil {
				t.Errorf("failed to remove temporary JWKS file: %v", err)
				return
			}
		})

		require.NoError(t, json.NewEncoder(file).Encode(jwksPublic))
		require.NoError(t, file.Close())

		cfg.JWTAuth.JWKSetFile = file.Name()
	}

	scenario(t, "verifies a token signed with a key from the set", func(t *testing.T, sc scenarioContext) {
		token := sign(t, &jwKeys[0], jwt.Claims{Subject: subject}, nil)
		verifiedClaims, err := sc.authJWTSvc.Verify(sc.ctx, token)
		require.NoError(t, err)
		assert.Equal(t, verifiedClaims["sub"], subject)
	}, configure)

	scenario(t, "verifies a token signed with another key from the set", func(t *testing.T, sc scenarioContext) {
		token := sign(t, &jwKeys[1], jwt.Claims{Subject: subject}, nil)
		verifiedClaims, err := sc.authJWTSvc.Verify(sc.ctx, token)
		require.NoError(t, err)
		assert.Equal(t, verifiedClaims["sub"], subject)
	}, configure)

	scenario(t, "rejects a token signed with a key not from the set", func(t *testing.T, sc scenarioContext) {
		token := sign(t, jwKeys[2], jwt.Claims{Subject: subject}, nil)
		_, err := sc.authJWTSvc.Verify(sc.ctx, token)
		require.Error(t, err)
	}, configure)
}

func TestVerifyUsingPKIXPublicKeyValue(t *testing.T) {
	key := rsaKeys[0]
	unknownKey := rsaKeys[1]

	scenario(t, "verifies a token", func(t *testing.T, sc scenarioContext) {
		token := sign(t, key, jwt.Claims{
			Subject: subject,
		}, nil)
		verifiedClaims, err := sc.authJWTSvc.Verify(sc.ctx, token)
		require.NoError(t, err)
		assert.Equal(t, verifiedClaims["sub"], subject)
	}, configurePKIXPublicKeyValue)

	scenario(t, "rejects a token signed by unknown key", func(t *testing.T, sc scenarioContext) {
		token := sign(t, unknownKey, jwt.Claims{
			Subject: subject,
		}, nil)
		_, err := sc.authJWTSvc.Verify(sc.ctx, token)
		require.Error(t, err)
	}, configurePKIXPublicKeyValue)

	publicKeyID := "some-key-id"
	scenario(t, "verifies a token with a specified kid", func(t *testing.T, sc scenarioContext) {
		token := sign(t, key, jwt.Claims{
			Subject: subject,
		}, (&jose.SignerOptions{}).WithHeader("kid", publicKeyID))
		verifiedClaims, err := sc.authJWTSvc.Verify(sc.ctx, token)
		require.NoError(t, err)
		assert.Equal(t, verifiedClaims["sub"], subject)
	}, configurePKIXPublicKeyValue, func(t *testing.T, cfg *setting.Cfg) {
		t.Helper()
		cfg.JWTAuth.KeyID = publicKeyID
	})

	t.Run("should fail to start with malformed base64", func(t *testing.T) {
		_, err := initAuthService(t, func(t *testing.T, cfg *setting.Cfg) {
			cfg.JWTAuth.KeyValue = "not-valid-base64!!!"
		})
		require.ErrorIs(t, err, ErrFailedToDecodeKeyValue)
	})
}

func TestVerifyUsingJWKSetValue(t *testing.T) {
	configure := func(t *testing.T, cfg *setting.Cfg) {
		t.Helper()

		jwksJSON, err := json.Marshal(jwksPublic)
		require.NoError(t, err)

		cfg.JWTAuth.JWKSetValue = base64.StdEncoding.EncodeToString(jwksJSON)
	}

	scenario(t, "verifies a token signed with a key from the set", func(t *testing.T, sc scenarioContext) {
		token := sign(t, &jwKeys[0], jwt.Claims{Subject: subject}, nil)
		verifiedClaims, err := sc.authJWTSvc.Verify(sc.ctx, token)
		require.NoError(t, err)
		assert.Equal(t, verifiedClaims["sub"], subject)
	}, configure)

	scenario(t, "verifies a token signed with another key from the set", func(t *testing.T, sc scenarioContext) {
		token := sign(t, &jwKeys[1], jwt.Claims{Subject: subject}, nil)
		verifiedClaims, err := sc.authJWTSvc.Verify(sc.ctx, token)
		require.NoError(t, err)
		assert.Equal(t, verifiedClaims["sub"], subject)
	}, configure)

	scenario(t, "rejects a token signed with a key not from the set", func(t *testing.T, sc scenarioContext) {
		token := sign(t, jwKeys[2], jwt.Claims{Subject: subject}, nil)
		_, err := sc.authJWTSvc.Verify(sc.ctx, token)
		require.Error(t, err)
	}, configure)
}

func TestKeySetConfigurationIsExclusive(t *testing.T) {
	t.Run("should fail to start when both key_file and key_value are set", func(t *testing.T) {
		_, err := initAuthService(t, configurePKIXPublicKeyFile, configurePKIXPublicKeyValue)
		require.ErrorIs(t, err, ErrKeySetConfigurationAmbiguous)
	})
}

func TestParsePEMPublicKey(t *testing.T) {
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	pemBytes := func(t *testing.T, typ string, b []byte) []byte {
		t.Helper()
		return pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: b})
	}

	t.Run("accepts a PKIX public key", func(t *testing.T) {
		der, err := x509.MarshalPKIXPublicKey(rsaKeys[0].Public())
		require.NoError(t, err)
		ks, err := parsePEMPublicKey(pemBytes(t, "PUBLIC KEY", der), "")
		require.NoError(t, err)
		require.Len(t, ks.Keys, 1)
	})

	t.Run("accepts a PKCS#1 RSA public key", func(t *testing.T) {
		der := x509.MarshalPKCS1PublicKey(&rsaKeys[0].PublicKey)
		ks, err := parsePEMPublicKey(pemBytes(t, "RSA PUBLIC KEY", der), "")
		require.NoError(t, err)
		require.Len(t, ks.Keys, 1)
	})

	t.Run("rejects a PKCS#8 private key", func(t *testing.T) {
		der, err := x509.MarshalPKCS8PrivateKey(rsaKeys[0])
		require.NoError(t, err)
		_, err = parsePEMPublicKey(pemBytes(t, "PRIVATE KEY", der), "")
		require.ErrorIs(t, err, ErrPrivateKeyNotSupported)
	})

	t.Run("rejects a PKCS#1 RSA private key", func(t *testing.T) {
		der := x509.MarshalPKCS1PrivateKey(rsaKeys[0])
		_, err := parsePEMPublicKey(pemBytes(t, "RSA PRIVATE KEY", der), "")
		require.ErrorIs(t, err, ErrPrivateKeyNotSupported)
	})

	t.Run("rejects an EC private key", func(t *testing.T) {
		der, err := x509.MarshalECPrivateKey(ecKey)
		require.NoError(t, err)
		_, err = parsePEMPublicKey(pemBytes(t, "EC PRIVATE KEY", der), "")
		require.ErrorIs(t, err, ErrPrivateKeyNotSupported)
	})
}

func TestVerifyUsingJWKSetURL(t *testing.T) {
	t.Run("should refuse to start with non-https URL", func(t *testing.T) {
		var err error

		_, err = initAuthService(t, func(t *testing.T, cfg *setting.Cfg) {
			cfg.JWTAuth.JWKSetURL = "https://example.com/.well-known/jwks.json"
		})
		require.NoError(t, err)

		_, err = initAuthService(t, func(t *testing.T, cfg *setting.Cfg) {
			cfg.JWTAuth.JWKSetURL = "http://example.com/.well-known/jwks.json"
		})
		require.NoError(t, err)

		_, err = initAuthService(t, func(t *testing.T, cfg *setting.Cfg) {
			cfg.Env = setting.Prod
			cfg.JWTAuth.JWKSetURL = "http://example.com/.well-known/jwks.json"
		})
		require.Error(t, err)
	})

	jwkHTTPScenario(t, "verifies a token signed with a key from the set", func(t *testing.T, sc scenarioContext) {
		token := sign(t, &jwKeys[0], jwt.Claims{Subject: subject}, nil)
		verifiedClaims, err := sc.authJWTSvc.Verify(sc.ctx, token)
		require.NoError(t, err)
		assert.Equal(t, verifiedClaims["sub"], subject)
	})

	jwkHTTPScenario(t, "verifies a token signed with another key from the set", func(t *testing.T, sc scenarioContext) {
		token := sign(t, &jwKeys[1], jwt.Claims{Subject: subject}, nil)
		verifiedClaims, err := sc.authJWTSvc.Verify(sc.ctx, token)
		require.NoError(t, err)
		assert.Equal(t, verifiedClaims["sub"], subject)
	})

	jwkHTTPScenario(t, "rejects a token signed with a key not from the set", func(t *testing.T, sc scenarioContext) {
		token := sign(t, jwKeys[2], jwt.Claims{Subject: subject}, nil)
		_, err := sc.authJWTSvc.Verify(sc.ctx, token)
		require.Error(t, err)
	})
}

func TestVerifyUsingMultipleJWKSetURLs(t *testing.T) {
	ts1 := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewEncoder(w).Encode(jose.JSONWebKeySet{
			Keys: []jose.JSONWebKey{jwksPublic.Keys[0]},
		}); err != nil {
			t.Errorf("failed to encode JWKS: %v", err)
			return
		}
	}))
	defer ts1.Close()

	ts2 := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewEncoder(w).Encode(jose.JSONWebKeySet{
			Keys: []jose.JSONWebKey{jwksPublic.Keys[1]},
		}); err != nil {
			t.Errorf("failed to encode JWKS: %v", err)
			return
		}
	}))
	defer ts2.Close()

	svc, err := initAuthService(t, func(t *testing.T, cfg *setting.Cfg) {
		cfg.JWTAuth.JWKSetURLs = []string{ts1.URL, ts2.URL}
	})
	require.NoError(t, err)

	multiple := svc.keySet.(*keySetMultiple)
	for _, ks := range multiple.keySets {
		httpKeySet := ks.(*keySetHTTP)
		switch httpKeySet.url {
		case ts1.URL:
			httpKeySet.client = ts1.Client()
		case ts2.URL:
			httpKeySet.client = ts2.Client()
		}
	}

	for i := 0; i < 2; i++ {
		token := sign(t, &jwKeys[i], jwt.Claims{Subject: subject}, nil)

		verifiedClaims, err := svc.Verify(t.Context(), token)
		require.NoError(t, err)
		assert.Equal(t, subject, verifiedClaims["sub"])
	}
}

// test that caCert and bearer token files have been read and configured and an error is thrown when the file does not exist or is empty
func TestCustomRootCAJWKHTTPSClient(t *testing.T) {
	urlConfigure := func(t *testing.T, cfg *setting.Cfg) {
		cfg.JWTAuth.JWKSetURL = "https://example.com/.well-known/jwks.json"
	}

	t.Run("tls_client_ca being empty returns nil RootCAs", func(t *testing.T) {
		s, err := initAuthService(t, urlConfigure)
		require.NoError(t, err)

		ks := s.keySet.(*keySetHTTP)
		assert.Nil(t, ks.client.Transport.(*http.Transport).TLSClientConfig.RootCAs)
	})

	t.Run("tls_client_ca path is read and added to client.RootCAs", func(t *testing.T) {
		configure := func(t *testing.T, cfg *setting.Cfg) {
			caFilename := createTestRootCAFile(t)
			t.Cleanup(func() {
				if err := os.Remove(caFilename); err != nil {
					panic(err)
				}
			})

			cfg.JWTAuth.TlsClientCa = caFilename
		}

		s, err := initAuthService(t, urlConfigure, configure)
		require.NoError(t, err)

		ks := s.keySet.(*keySetHTTP)
		rootCAs := ks.client.Transport.(*http.Transport).TLSClientConfig.RootCAs
		assert.NotNil(t, rootCAs)
	})

	t.Run("error when tls_client_ca file does not exist", func(t *testing.T) {
		configure := func(t *testing.T, cfg *setting.Cfg) {
			// Create and remove tmp file to guarantee the path does not exist
			file, err := os.CreateTemp(t.TempDir(), "ca-*.crt")
			require.NoError(t, err)
			require.NoError(t, os.Remove(file.Name()))

			cfg.JWTAuth.TlsClientCa = file.Name()
		}

		_, err := initAuthService(t, urlConfigure, configure)
		require.Error(t, err)
	})

	t.Run("error when tls_client_ca path does not contain PEM certs", func(t *testing.T) {
		configure := func(t *testing.T, cfg *setting.Cfg) {
			file, err := os.CreateTemp(t.TempDir(), "ca-*.crt")
			require.NoError(t, err)
			t.Cleanup(func() {
				if err := os.Remove(file.Name()); err != nil {
					panic(err)
				}
			})

			cfg.JWTAuth.TlsClientCa = file.Name()
		}

		_, err := initAuthService(t, urlConfigure, configure)
		require.Error(t, err)
	})
}

func TestAuthorizationHeaderJWKHTTPSClient(t *testing.T) {
	urlConfigure := func(t *testing.T, cfg *setting.Cfg) {
		cfg.JWTAuth.JWKSetURL = "https://example.com/.well-known/jwks.json"
	}

	t.Run("jwk_set_bearer_token_file being empty returns no token", func(t *testing.T) {
		_, err := initAuthService(t, urlConfigure)
		require.NoError(t, err)

		token, err := getBearerToken("")
		assert.Empty(t, token)
		assert.Error(t, err) // Error is expected as getBearerToken is only invoked when bearer token file is configured
	})

	t.Run("jwk_set_bearer_token_file is read and added to headers", func(t *testing.T) {
		configure := func(t *testing.T, cfg *setting.Cfg) {
			file, err := os.CreateTemp(t.TempDir(), "token-*")
			require.NoError(t, err)
			t.Cleanup(func() {
				if err := os.Remove(file.Name()); err != nil {
					panic(err)
				}
			})

			_, err = file.WriteString("fake_token_string")
			require.NoError(t, err)

			cfg.JWTAuth.JWKSetBearerTokenFile = file.Name()
		}

		s, err := initAuthService(t, urlConfigure, configure)
		require.NoError(t, err)

		token, err := getBearerToken(s.keySet.(*keySetHTTP).bearerTokenPath)
		assert.Equal(t, "Bearer fake_token_string", token, "Token should have been prefixed with 'Bearer '")
		assert.NoError(t, err)
	})

	t.Run("jwk_set_bearer_token_file prefix is not doubled", func(t *testing.T) {
		configure := func(t *testing.T, cfg *setting.Cfg) {
			file, err := os.CreateTemp(t.TempDir(), "token-*")
			require.NoError(t, err)
			t.Cleanup(func() {
				if err := os.Remove(file.Name()); err != nil {
					panic(err)
				}
			})

			_, err = file.WriteString("Bearer fake_token_string")
			require.NoError(t, err)

			cfg.JWTAuth.JWKSetBearerTokenFile = file.Name()
		}

		s, err := initAuthService(t, urlConfigure, configure)
		require.NoError(t, err)

		token, err := getBearerToken(s.keySet.(*keySetHTTP).bearerTokenPath)
		assert.Equal(t, "Bearer fake_token_string", token, "Token should have kept existing prefix")
		assert.NoError(t, err)
	})

	t.Run("jwk_set_bearer_token_file file is just spaces", func(t *testing.T) {
		// Create file outside 'configure' as getBearerToken needs to know the path
		// As initAuthService returns an error when token is missing
		file, err := os.CreateTemp(t.TempDir(), "token-*")
		require.NoError(t, err)
		t.Cleanup(func() {
			if err := os.Remove(file.Name()); err != nil {
				panic(err)
			}
		})

		configure := func(t *testing.T, cfg *setting.Cfg) {
			_, err = file.WriteString("       ")
			require.NoError(t, err)

			cfg.JWTAuth.JWKSetBearerTokenFile = file.Name()
		}

		s, err := initAuthService(t, urlConfigure, configure)
		require.Nil(t, s.keySet)
		require.Error(t, err)

		token, err := getBearerToken(file.Name())
		assert.Equal(t, "", token, "Should return an empty token")
		assert.Error(t, err)
	})

	t.Run("error when jwk_set_bearer_token_file does not exist", func(t *testing.T) {
		configure := func(t *testing.T, cfg *setting.Cfg) {
			// Create and remove tmp file to guarantee the path does not exist
			file, err := os.CreateTemp(t.TempDir(), "token-*")
			require.NoError(t, err)
			require.NoError(t, os.Remove(file.Name()))

			cfg.JWTAuth.JWKSetBearerTokenFile = file.Name()
		}

		_, err := initAuthService(t, urlConfigure, configure)
		require.Error(t, err)
	})

	t.Run("error when jwk_set_bearer_token_file does not contain a token", func(t *testing.T) {
		configure := func(t *testing.T, cfg *setting.Cfg) {
			file, err := os.CreateTemp(t.TempDir(), "token-*")
			require.NoError(t, err)
			t.Cleanup(func() {
				if err := os.Remove(file.Name()); err != nil {
					panic(err)
				}
			})

			cfg.JWTAuth.JWKSetBearerTokenFile = file.Name()
		}

		_, err := initAuthService(t, urlConfigure, configure)
		require.Error(t, err)
	})
}

func TestCachingJWKHTTPResponse(t *testing.T) {
	jwkCachingScenario(t, "caches the jwk response", func(t *testing.T, sc cachingScenarioContext) {
		for i := range 5 {
			token := sign(t, &jwKeys[0], jwt.Claims{Subject: subject}, nil)
			_, err := sc.authJWTSvc.Verify(sc.ctx, token)
			require.NoError(t, err, "verify call %d", i+1)
		}

		assert.Equal(t, 1, *sc.reqCount)
	})

	jwkCachingScenario(t, "respects TTL setting (while cached)", func(t *testing.T, sc cachingScenarioContext) {
		var err error

		token0 := sign(t, &jwKeys[0], jwt.Claims{Subject: subject}, nil)
		token1 := sign(t, &jwKeys[1], jwt.Claims{Subject: subject}, nil)

		_, err = sc.authJWTSvc.Verify(sc.ctx, token0)
		require.NoError(t, err)
		_, err = sc.authJWTSvc.Verify(sc.ctx, token1)
		require.Error(t, err)

		assert.Equal(t, 1, *sc.reqCount)
	}, func(t *testing.T, cfg *setting.Cfg) {
		// Arbitrary high value, several times what the test should take.
		cfg.JWTAuth.CacheTTL = time.Minute
	})

	t.Run("fetches fresh keys after cache expiration", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			const ttl = time.Minute
			service, err := initAuthService(t, func(t *testing.T, cfg *setting.Cfg) {
				cfg.JWTAuth.JWKSetURL = "https://example.com/.well-known/jwks.json"
				cfg.JWTAuth.CacheTTL = ttl
			})
			require.NoError(t, err)

			// Real network I/O prevents the virtual clock from advancing.
			requestCount := 0
			service.keySet.(*keySetHTTP).client.Transport = httpclient.RoundTripperFunc(func(_ *http.Request) (*http.Response, error) {
				require.Less(t, requestCount, 2, "unexpected JWKS request")
				jwks := jose.JSONWebKeySet{Keys: []jose.JSONWebKey{jwksPublic.Keys[requestCount]}}
				requestCount++
				response := httptest.NewRecorder()
				if err := json.NewEncoder(response).Encode(jwks); err != nil {
					return nil, err
				}
				return response.Result(), nil
			})

			token0 := sign(t, &jwKeys[0], jwt.Claims{Subject: subject}, nil)
			token1 := sign(t, &jwKeys[1], jwt.Claims{Subject: subject}, nil)
			_, err = service.Verify(t.Context(), token0)
			require.NoError(t, err)

			time.Sleep(ttl + time.Nanosecond)
			_, err = service.Verify(t.Context(), token1)
			require.NoError(t, err)
			assert.Equal(t, 2, requestCount)
		})
	})

	jwkCachingScenario(t, "does not cache the response when TTL is zero", func(t *testing.T, sc cachingScenarioContext) {
		for i := range 2 {
			_, err := sc.authJWTSvc.Verify(sc.ctx, sign(t, &jwKeys[i], jwt.Claims{Subject: subject}, nil))
			require.NoError(t, err, "verify call %d", i+1)
		}

		assert.Equal(t, 2, *sc.reqCount)
	}, func(t *testing.T, cfg *setting.Cfg) {
		cfg.JWTAuth.CacheTTL = 0
	})
}

func TestSignatureWithNoneAlgorithm(t *testing.T) {
	scenario(t, "rejects a token signed with \"none\" algorithm", func(t *testing.T, sc scenarioContext) {
		token := signNone(t, jwt.Claims{Subject: "foo"})
		_, err := sc.authJWTSvc.Verify(sc.ctx, token)
		require.Error(t, err)
	}, configurePKIXPublicKeyFile)
}

func TestClaimValidation(t *testing.T) {
	key := rsaKeys[0]

	scenario(t, "validates iss field for equality", func(t *testing.T, sc scenarioContext) {
		tokenValid := sign(t, key, jwt.Claims{Issuer: "http://foo"}, nil)
		tokenInvalid := sign(t, key, jwt.Claims{Issuer: "http://bar"}, nil)

		_, err := sc.authJWTSvc.Verify(sc.ctx, tokenValid)
		require.NoError(t, err)

		_, err = sc.authJWTSvc.Verify(sc.ctx, tokenInvalid)
		require.Error(t, err)
	}, configurePKIXPublicKeyFile, func(t *testing.T, cfg *setting.Cfg) {
		cfg.JWTAuth.ExpectClaims = `{"iss": "http://foo"}`
	})

	scenario(t, "validates sub field for equality", func(t *testing.T, sc scenarioContext) {
		var err error

		tokenValid := sign(t, key, jwt.Claims{Subject: "foo"}, nil)
		tokenInvalid := sign(t, key, jwt.Claims{Subject: "bar"}, nil)

		_, err = sc.authJWTSvc.Verify(sc.ctx, tokenValid)
		require.NoError(t, err)

		_, err = sc.authJWTSvc.Verify(sc.ctx, tokenInvalid)
		require.Error(t, err)
	}, configurePKIXPublicKeyFile, func(t *testing.T, cfg *setting.Cfg) {
		cfg.JWTAuth.ExpectClaims = `{"sub": "foo"}`
	})

	scenario(t, "validates aud field for inclusion", func(t *testing.T, sc scenarioContext) {
		var err error

		_, err = sc.authJWTSvc.Verify(sc.ctx, sign(t, key, jwt.Claims{Audience: []string{"bar", "foo"}}, nil))
		require.NoError(t, err)

		_, err = sc.authJWTSvc.Verify(sc.ctx, sign(t, key, jwt.Claims{Audience: []string{"foo", "bar", "baz"}}, nil))
		require.NoError(t, err)

		_, err = sc.authJWTSvc.Verify(sc.ctx, sign(t, key, jwt.Claims{Audience: []string{"foo"}}, nil))
		require.NoError(t, err)

		_, err = sc.authJWTSvc.Verify(sc.ctx, sign(t, key, jwt.Claims{Audience: []string{"bar", "baz"}}, nil))
		require.NoError(t, err)

		_, err = sc.authJWTSvc.Verify(sc.ctx, sign(t, key, jwt.Claims{Audience: []string{"baz"}}, nil))
		require.Error(t, err)
	}, configurePKIXPublicKeyFile, func(t *testing.T, cfg *setting.Cfg) {
		cfg.JWTAuth.ExpectClaims = `{"aud": ["foo", "bar"]}`
	})

	scenario(t, "validates non-registered (custom) claims for equality", func(t *testing.T, sc scenarioContext) {
		var err error

		_, err = sc.authJWTSvc.Verify(sc.ctx, sign(t, key, map[string]any{"my-str": "foo", "my-number": 123}, nil))
		require.NoError(t, err)

		_, err = sc.authJWTSvc.Verify(sc.ctx, sign(t, key, map[string]any{"my-str": "bar", "my-number": 123}, nil))
		require.Error(t, err)

		_, err = sc.authJWTSvc.Verify(sc.ctx, sign(t, key, map[string]any{"my-str": "foo", "my-number": 100}, nil))
		require.Error(t, err)

		_, err = sc.authJWTSvc.Verify(sc.ctx, sign(t, key, map[string]any{"my-str": "foo"}, nil))
		require.Error(t, err)

		_, err = sc.authJWTSvc.Verify(sc.ctx, sign(t, key, map[string]any{"my-number": 123}, nil))
		require.Error(t, err)
	}, configurePKIXPublicKeyFile, func(t *testing.T, cfg *setting.Cfg) {
		cfg.JWTAuth.ExpectClaims = `{"my-str": "foo", "my-number": 123}`
	})

	scenario(t, "validates exp claim of the token", func(t *testing.T, sc scenarioContext) {
		var err error

		_, err = sc.authJWTSvc.Verify(sc.ctx, sign(t, key, jwt.Claims{Expiry: jwt.NewNumericDate(time.Now().Add(time.Hour))}, nil))
		require.NoError(t, err)

		_, err = sc.authJWTSvc.Verify(sc.ctx, sign(t, key, jwt.Claims{Expiry: jwt.NewNumericDate(time.Now().Add(-time.Hour))}, nil))
		require.Error(t, err)
	}, configurePKIXPublicKeyFile)

	scenario(t, "validates nbf claim of the token", func(t *testing.T, sc scenarioContext) {
		var err error

		_, err = sc.authJWTSvc.Verify(sc.ctx, sign(t, key, jwt.Claims{NotBefore: jwt.NewNumericDate(time.Now().Add(-time.Hour))}, nil))
		require.NoError(t, err)

		_, err = sc.authJWTSvc.Verify(sc.ctx, sign(t, key, jwt.Claims{NotBefore: jwt.NewNumericDate(time.Now().Add(time.Hour))}, nil))
		require.Error(t, err)
	}, configurePKIXPublicKeyFile)

	scenario(t, "validates iat claim of the token", func(t *testing.T, sc scenarioContext) {
		var err error

		_, err = sc.authJWTSvc.Verify(sc.ctx, sign(t, key, jwt.Claims{IssuedAt: jwt.NewNumericDate(time.Now().Add(-time.Hour))}, nil))
		require.NoError(t, err)

		_, err = sc.authJWTSvc.Verify(sc.ctx, sign(t, key, jwt.Claims{IssuedAt: jwt.NewNumericDate(time.Now().Add(time.Hour))}, nil))
		require.Error(t, err)
	}, configurePKIXPublicKeyFile)
}

func jwkHTTPScenario(t *testing.T, desc string, fn scenarioFunc, cbs ...configureFunc) {
	t.Helper()
	t.Run(desc, func(t *testing.T) {
		ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := json.NewEncoder(w).Encode(jwksPublic); err != nil {
				panic(err)
			}
		}))
		t.Cleanup(ts.Close)

		configure := func(t *testing.T, cfg *setting.Cfg) {
			cfg.JWTAuth.JWKSetURL = ts.URL
		}
		runner := scenarioRunner(func(t *testing.T, sc scenarioContext) {
			keySet := sc.authJWTSvc.keySet.(*keySetHTTP)
			keySet.client = ts.Client()
			fn(t, sc)
		}, append([]configureFunc{configure}, cbs...)...)
		runner(t)
	})
}

func jwkCachingScenario(t *testing.T, desc string, fn cachingScenarioFunc, cbs ...configureFunc) {
	t.Helper()

	t.Run(desc, func(t *testing.T) {
		var reqCount int

		// We run a server that each call responds differently.
		ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if reqCount++; reqCount > 2 {
				panic("calling more than two times is not supported")
			}
			jwks := jose.JSONWebKeySet{
				Keys: []jose.JSONWebKey{jwksPublic.Keys[reqCount-1]},
			}
			if err := json.NewEncoder(w).Encode(jwks); err != nil {
				panic(err)
			}
		}))
		t.Cleanup(ts.Close)

		configure := func(t *testing.T, cfg *setting.Cfg) {
			cfg.JWTAuth.JWKSetURL = ts.URL
			cfg.JWTAuth.CacheTTL = time.Hour
		}
		runner := scenarioRunner(func(t *testing.T, sc scenarioContext) {
			keySet := sc.authJWTSvc.keySet.(*keySetHTTP)
			keySet.client = ts.Client()
			fn(t, cachingScenarioContext{scenarioContext: sc, reqCount: &reqCount})
		}, append([]configureFunc{configure}, cbs...)...)

		runner(t)
	})
}

func TestBase64Paddings(t *testing.T) {
	key := rsaKeys[0]

	scenario(t, "verifies a token with base64 padding (non compliant rfc7515#section-2 but accepted)", func(t *testing.T, sc scenarioContext) {
		token := sign(t, key, jwt.Claims{
			Subject: subject,
		}, nil)
		parts := strings.Split(token, ".")
		tokenParts := make([]string, 0, len(parts))
		for i, part := range parts {
			// Create parts with different padding numbers to test multiple cases.
			tokenParts = append(tokenParts, part+strings.Repeat(string(base64.StdPadding), i))
		}
		token = strings.Join(tokenParts, ".")
		verifiedClaims, err := sc.authJWTSvc.Verify(sc.ctx, token)
		require.NoError(t, err)
		assert.Equal(t, verifiedClaims["sub"], subject)
	}, configurePKIXPublicKeyFile)
}

func scenario(t *testing.T, desc string, fn scenarioFunc, cbs ...configureFunc) {
	t.Helper()

	t.Run(desc, scenarioRunner(fn, cbs...))
}

func initAuthService(t *testing.T, cbs ...configureFunc) (*AuthService, error) {
	t.Helper()

	cfg := setting.NewCfg()
	cfg.JWTAuth.Enabled = true
	cfg.JWTAuth.ExpectClaims = "{}"

	for _, cb := range cbs {
		cb(t, cfg)
	}

	service := newService(cfg, remotecache.NewTestCache())
	err := service.init()
	return service, err
}

func scenarioRunner(fn scenarioFunc, cbs ...configureFunc) func(t *testing.T) {
	return func(t *testing.T) {
		authJWTSvc, err := initAuthService(t, cbs...)
		require.NoError(t, err)

		fn(t, scenarioContext{
			ctx:        t.Context(),
			cfg:        authJWTSvc.Cfg,
			authJWTSvc: authJWTSvc,
		})
	}
}

func configurePKIXPublicKeyFile(t *testing.T, cfg *setting.Cfg) {
	t.Helper()

	file, err := os.CreateTemp(t.TempDir(), "public-key-*.pem")
	require.NoError(t, err)
	t.Cleanup(func() {
		if err := os.Remove(file.Name()); err != nil {
			panic(err)
		}
	})

	blockBytes, err := x509.MarshalPKIXPublicKey(rsaKeys[0].Public())
	require.NoError(t, err)

	require.NoError(t, pem.Encode(file, &pem.Block{
		Type:  "PUBLIC KEY",
		Bytes: blockBytes,
	}))
	require.NoError(t, file.Close())

	cfg.JWTAuth.KeyFile = file.Name()
}

func configurePKIXPublicKeyValue(t *testing.T, cfg *setting.Cfg) {
	t.Helper()

	blockBytes, err := x509.MarshalPKIXPublicKey(rsaKeys[0].Public())
	require.NoError(t, err)

	pemBytes := pem.EncodeToMemory(&pem.Block{
		Type:  "PUBLIC KEY",
		Bytes: blockBytes,
	})

	cfg.JWTAuth.KeyValue = base64.StdEncoding.EncodeToString(pemBytes)
}

func createTestRootCAFile(t *testing.T) (filename string) {
	t.Helper()

	tmpDir := t.TempDir()
	ca := testcerts.NewCA()

	caCertFile, _, err := ca.ToTempFile(tmpDir)
	require.NoError(t, err)

	return caCertFile.Name()
}

func TestRejectsAmbiguousJWKSetURLConfiguration(t *testing.T) {
	_, err := initAuthService(t, func(t *testing.T, cfg *setting.Cfg) {
		cfg.JWTAuth.JWKSetURL = "https://example.com/one.json"
		cfg.JWTAuth.JWKSetURLs = []string{"https://example.com/two.json"}
	})

	require.ErrorIs(t, err, ErrKeySetConfigurationAmbiguous)
}
