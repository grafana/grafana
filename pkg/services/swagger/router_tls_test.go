package swagger

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/log"
)

// writeCert writes srv's certificate, which is self-signed, as a CA file.
func writeCert(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ca.pem")
	data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return path
}

// writeUnrelatedCert writes a CA file for a certificate that signed nothing here.
// httptest gives every TLS server the same certificate, so another server's would match.
func writeUnrelatedCert(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "unrelated"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "unrelated.pem")
	require.NoError(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600))
	return path
}

func tlsStatus(t *testing.T, srv *httptest.Server, keys map[string]string) (int, error) {
	t.Helper()
	conf := map[string]string{
		"router_url":                 srv.URL,
		"router_token_exchange_url":  "http://exchange.invalid",
		"router_access_policy_token": "policy",
		"router_audience":            "router-audience",
	}
	for k, v := range keys {
		conf[k] = v
	}
	cfg, err := readRouterProxyConfig(cfgWithSwagger(t, conf))
	require.NoError(t, err)
	base, err := newRouterTransport(cfg)
	if err != nil {
		return 0, err
	}
	p := newRouterProxyWithExchanger(cfg, &fakeExchanger{}, base, nil, log.NewNopLogger())

	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, routerStatusPath, nil))
	return rec.Code, nil
}

func TestRouterProxyTLS(t *testing.T) {
	router := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("from router"))
	}))
	t.Cleanup(router.Close)

	t.Run("a self-signed certificate is refused by default", func(t *testing.T) {
		code, err := tlsStatus(t, router, nil)
		require.NoError(t, err)
		require.Equal(t, http.StatusBadGateway, code)
	})
	t.Run("verified against router_ca_file", func(t *testing.T) {
		code, err := tlsStatus(t, router, map[string]string{"router_ca_file": writeCert(t, router)})
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, code)
	})
	t.Run("a different CA is refused", func(t *testing.T) {
		code, err := tlsStatus(t, router, map[string]string{"router_ca_file": writeUnrelatedCert(t)})
		require.NoError(t, err)
		require.Equal(t, http.StatusBadGateway, code)
	})
	t.Run("router_insecure skips verification", func(t *testing.T) {
		code, err := tlsStatus(t, router, map[string]string{"router_insecure": "true"})
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, code)
	})
	t.Run("router_insecure wins over router_ca_file", func(t *testing.T) {
		code, err := tlsStatus(t, router, map[string]string{"router_insecure": "true", "router_ca_file": writeUnrelatedCert(t)})
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, code)
	})
	t.Run("a CA file that is missing or not PEM is an error", func(t *testing.T) {
		_, err := tlsStatus(t, router, map[string]string{"router_ca_file": filepath.Join(t.TempDir(), "missing.pem")})
		require.Error(t, err)

		notPEM := filepath.Join(t.TempDir(), "bad.pem")
		require.NoError(t, os.WriteFile(notPEM, []byte("not pem"), 0o600))
		_, err = tlsStatus(t, router, map[string]string{"router_ca_file": notPEM})
		require.Error(t, err)
	})
}

// A pod is reached by IP, so its certificate is checked against
// router_pods_tls_server_name, which must be one the certificate is for.
func TestRouterPodsTLSServerName(t *testing.T) {
	router := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("from pod"))
	}))
	t.Cleanup(router.Close)
	_, port, err := net.SplitHostPort(router.Listener.Addr().String())
	require.NoError(t, err)

	pod := func(serverName string) int {
		keys := map[string]string{
			"router_url":                 "https://router.invalid:" + port,
			"router_token_exchange_url":  "http://exchange.invalid",
			"router_access_policy_token": "policy",
			"router_audience":            "router-audience",
			"router_pods_dns":            "router-headless.invalid",
			"router_ca_file":             writeCert(t, router),
		}
		if serverName != "" {
			keys["router_pods_tls_server_name"] = serverName
		}
		cfg, err := readRouterProxyConfig(cfgWithSwagger(t, keys))
		require.NoError(t, err)
		base, err := newRouterTransport(cfg)
		require.NoError(t, err)
		p := newRouterProxyWithExchanger(cfg, &fakeExchanger{}, base, &fakeResolver{addrs: []string{"127.0.0.1"}}, log.NewNopLogger())

		rec := httptest.NewRecorder()
		p.withPods(http.HandlerFunc(p.ServeHTTP)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/pods/127.0.0.1"+routerStatusPath, nil))
		return rec.Code
	}

	require.Equal(t, http.StatusOK, pod(""), "the certificate is for the IP")
	require.Equal(t, http.StatusOK, pod("example.com"), "a name the certificate is for")
	require.Equal(t, http.StatusBadGateway, pod("other.example"), "a name it isn't for")
}
