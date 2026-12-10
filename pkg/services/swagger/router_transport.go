package swagger

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/grafana/grafana/pkg/infra/log"
)

// caReloadInterval is how often the CA file is checked for a change. A
// cert-manager rotation reaches a mounted file within about a minute, so this
// only has to be well under that.
const caReloadInterval = 10 * time.Second

// newRouterTransport is the transport to the router, with the TLS settings
// from router_ca_file and router_insecure, and serverName, if set, as the
// name the certificate is checked for. It follows the CA file: when its
// contents change, new connections are verified against the new CA, so a
// rotated certificate needs no restart.
func newRouterTransport(c *routerProxyConfig, serverName string, logger log.Logger) (http.RoundTripper, error) {
	t := &reloadingTransport{caFile: c.CAFile, insecure: c.Insecure, serverName: serverName, interval: caReloadInterval, log: logger}
	if c.Insecure {
		logger.Warn("router_insecure is set: the router's certificate is not verified, and the exchanged token can be intercepted")
	}
	if _, err := t.refresh(true); err != nil {
		return nil, err
	}
	return t, nil
}

// reloadingTransport sends requests on a transport built from the CA file,
// and rebuilds it when the file's contents change.
type reloadingTransport struct {
	caFile     string
	insecure   bool
	serverName string
	interval   time.Duration
	log        log.Logger

	mu          sync.Mutex
	current     *http.Transport
	pem         []byte
	lastChecked time.Time
}

func (t *reloadingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cur, _ := t.refresh(false)
	return cur.RoundTrip(req)
}

// refresh returns the transport to use, first rebuilding it if the CA file
// changed since the last check, at most once per interval. A file that can't
// be read or parsed, such as one caught mid-update, keeps the transport that
// worked. force makes the first build report why it failed.
func (t *reloadingTransport) refresh(force bool) (*http.Transport, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !force && time.Since(t.lastChecked) < t.interval {
		return t.current, nil
	}
	t.lastChecked = time.Now()

	var pemData []byte
	if t.caFile != "" && !t.insecure {
		var err error
		if pemData, err = os.ReadFile(t.caFile); err != nil { // #nosec G304 -- operator-supplied config path, not user input
			return t.keep(fmt.Errorf("reading router_ca_file %q: %w", t.caFile, err))
		}
		if t.current != nil && bytes.Equal(pemData, t.pem) {
			return t.current, nil
		}
	} else if t.current != nil {
		return t.current, nil
	}

	next, err := t.build(pemData)
	if err != nil {
		return t.keep(err)
	}
	if old := t.current; old != nil {
		// Connections made under the old CA must not outlive it.
		old.CloseIdleConnections()
		t.log.Info("router_ca_file changed, verifying against the new CA", "file", t.caFile)
	}
	t.current, t.pem = next, pemData
	return next, nil
}

// keep keeps the working transport when a rebuild fails. With none yet, it is
// the error from starting.
func (t *reloadingTransport) keep(err error) (*http.Transport, error) {
	if t.current == nil {
		return nil, err
	}
	t.log.Warn("router_ca_file could not be reloaded, keeping the previous CA", "error", err)
	return t.current, nil
}

func (t *reloadingTransport) build(pemData []byte) (*http.Transport, error) {
	// nosemgrep: problem-based-packs.insecure-transport.go-stdlib.bypass-tls-verification.bypass-tls-verification
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: t.serverName}
	switch {
	case t.insecure:
		// Operator-gated, for troubleshooting: it disables both CA and
		// hostname verification, so anything between the proxy and the router
		// can read the token it sends.
		tlsCfg.InsecureSkipVerify = true // #nosec G402 -- operator-gated
	case t.caFile != "":
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pemData) {
			return nil, fmt.Errorf("invalid CA PEM data in router_ca_file %q", t.caFile)
		}
		tlsCfg.RootCAs = pool
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = tlsCfg
	return tr, nil
}
