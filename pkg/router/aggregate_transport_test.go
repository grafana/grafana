package router

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	authnlib "github.com/grafana/authlib/authn"
	"github.com/stretchr/testify/require"
)

// TestNewAggregateBaseTransport_IsPerCallClone pins the property that keeps
// aggregate targets off the process-global http.DefaultTransport: each call
// yields its own transport, so no two targets share a connection pool and
// none of them shares the default's (MaxIdleConnsPerHost=2) pool with the
// rest of the process.
func TestNewAggregateBaseTransport_IsPerCallClone(t *testing.T) {
	first := newAggregateBaseTransport(nil)
	second := newAggregateBaseTransport(nil)

	require.NotSame(t, http.DefaultTransport.(*http.Transport), first)
	require.NotSame(t, first, second)
	require.Equal(t, aggregateMaxIdleConnsPerHost, first.MaxIdleConnsPerHost)
	// 0 means net/http's DefaultMaxIdleConnsPerHost (2) -- the global default
	// transport must be left exactly as it was.
	require.Zero(t, http.DefaultTransport.(*http.Transport).MaxIdleConnsPerHost, "the global default must be left untouched")
}

func TestBuildTLSConfig(t *testing.T) {
	t.Run("neither set yields a plain config", func(t *testing.T) {
		tlsCfg, err := BuildTLSConfig("", false)
		require.NoError(t, err)
		require.False(t, tlsCfg.InsecureSkipVerify)
		require.Nil(t, tlsCfg.RootCAs)
	})

	t.Run("insecure wins over ca_file", func(t *testing.T) {
		tlsCfg, err := BuildTLSConfig("/does/not/exist.crt", true)
		require.NoError(t, err)
		require.True(t, tlsCfg.InsecureSkipVerify)
		require.Nil(t, tlsCfg.RootCAs)
	})

	t.Run("missing ca_file errors", func(t *testing.T) {
		_, err := BuildTLSConfig("/does/not/exist.crt", false)
		require.ErrorContains(t, err, "reading ca_file")
	})

	t.Run("ca_file with invalid PEM errors", func(t *testing.T) {
		caFile := filepath.Join(t.TempDir(), "ca.crt")
		require.NoError(t, os.WriteFile(caFile, []byte("not a cert"), 0o600))

		_, err := BuildTLSConfig(caFile, false)
		require.ErrorContains(t, err, "invalid CA PEM data")
	})

	t.Run("ca_file with valid PEM populates RootCAs", func(t *testing.T) {
		caFile := filepath.Join(t.TempDir(), "ca.crt")
		require.NoError(t, os.WriteFile(caFile, generateSelfSignedCAPEM(t), 0o600))

		tlsCfg, err := BuildTLSConfig(caFile, false)
		require.NoError(t, err)
		require.False(t, tlsCfg.InsecureSkipVerify)
		require.NotNil(t, tlsCfg.RootCAs)
	})
}

// generateSelfSignedCAPEM builds a throwaway self-signed CA cert in PEM form,
// just to exercise AppendCertsFromPEM's success path in
// TestBuildTLSConfig -- no relation to any real CA.
func generateSelfSignedCAPEM(t *testing.T) []byte {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "test-ca"},
		NotBefore:    time.Now(),
		NotAfter:     time.Now().Add(time.Hour),
		IsCA:         true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)

	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// capturingRoundTripper records the last request it saw instead of sending it.
type capturingRoundTripper struct {
	req *http.Request
}

func (c *capturingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	c.req = req
	return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
}

// TestAggregateTokenWrapper_HeaderPerTarget pins which header carries the CAP
// token on a target's discovery polls. cloud_app_platform_apiserver
// authenticates a bearer token from Authorization and never reads
// X-Access-Token, so it keeps that default by name until its deployment sets
// discovery_auth = bearer.
func TestAggregateTokenWrapper_HeaderPerTarget(t *testing.T) {
	for _, tc := range []struct {
		name, target, discoveryAuth string
		wantHeader, otherHeader     string
	}{
		{name: "bearer uses Authorization", target: "custom", discoveryAuth: discoveryAuthBearer, wantHeader: "Authorization", otherHeader: "X-Access-Token"},
		{name: "cap_token uses X-Access-Token", target: "custom", discoveryAuth: discoveryAuthCAPToken, wantHeader: "X-Access-Token", otherHeader: "Authorization"},
		{name: "unset uses X-Access-Token", target: "baas_apiserver", wantHeader: "X-Access-Token", otherHeader: "Authorization"},
		{name: "unset on cloud_app_platform_apiserver uses Authorization", target: legacyBearerTargetName, wantHeader: "Authorization", otherHeader: "X-Access-Token"},
		{name: "cap_token on cloud_app_platform_apiserver uses X-Access-Token", target: legacyBearerTargetName, discoveryAuth: discoveryAuthCAPToken, wantHeader: "X-Access-Token", otherHeader: "Authorization"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			captured := &capturingRoundTripper{}
			targetCfg := aggregateTargetConfig{Name: tc.target, Audience: "aud", DiscoveryAuth: tc.discoveryAuth}
			wrapped := aggregateTokenWrapper(targetCfg, authnlib.NewStaticTokenExchanger("exchanged-token"))(captured)

			resp, err := wrapped.RoundTrip(httptest.NewRequest(http.MethodGet, "https://target.invalid/apis", nil))
			require.NoError(t, err)
			defer func() { _ = resp.Body.Close() }()

			require.Equal(t, "Bearer exchanged-token", captured.req.Header.Get(tc.wantHeader))
			require.Empty(t, captured.req.Header.Get(tc.otherHeader))
		})
	}
}
