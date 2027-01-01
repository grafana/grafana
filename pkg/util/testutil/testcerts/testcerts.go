package testcerts

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type MTLSFiles struct {
	ClientCert string
	ClientKey  string
	ServerCert string
	ServerKey  string
	CA         string
}

func WriteCA(t testing.TB) string {
	t.Helper()
	ca, _ := newCA(t)
	return writePEM(t, t.TempDir(), "ca.pem", "CERTIFICATE", ca.Raw)
}

// WriteMTLSFiles issues a localhost server certificate and a client certificate from the same CA.
func WriteMTLSFiles(t testing.TB) MTLSFiles {
	t.Helper()
	dir := t.TempDir()
	ca, key := newCA(t)
	serverCert, serverKey := writeLeaf(t, dir, "server", ca, key, []string{"localhost"}, x509.ExtKeyUsageServerAuth)
	clientCert, clientKey := writeLeaf(t, dir, "client", ca, key, nil, x509.ExtKeyUsageClientAuth)
	return MTLSFiles{
		ClientCert: clientCert,
		ClientKey:  clientKey,
		ServerCert: serverCert,
		ServerKey:  serverKey,
		CA:         writePEM(t, dir, "ca.pem", "CERTIFICATE", ca.Raw),
	}
}

func newCA(t testing.TB) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	now := time.Now()
	template := &x509.Certificate{
		Subject:               pkix.Name{CommonName: "Grafana test CA"},
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	return cert, key
}

func writeLeaf(t testing.TB, dir, name string, ca *x509.Certificate, caKey *ecdsa.PrivateKey, names []string, usage x509.ExtKeyUsage) (certPath, keyPath string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{
		Subject:     pkix.Name{CommonName: name},
		DNSNames:    names,
		NotBefore:   ca.NotBefore,
		NotAfter:    ca.NotAfter,
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{usage},
	}
	cert, err := x509.CreateCertificate(rand.Reader, template, ca, &key.PublicKey, caKey)
	require.NoError(t, err)
	keyBytes, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	return writePEM(t, dir, name+".pem", "CERTIFICATE", cert),
		writePEM(t, dir, name+"-key.pem", "PRIVATE KEY", keyBytes)
}

func writePEM(t testing.TB, dir, filename, blockType string, der []byte) string {
	t.Helper()
	path := filepath.Join(dir, filename)
	require.NoError(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der}), 0o600))
	return path
}
