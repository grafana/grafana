package swagger

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"strings"

	authnlib "github.com/grafana/authlib/authn"

	"github.com/grafana/grafana/pkg/clientauth"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/setting"
)

const (
	routerProxySection = "swagger"

	// The router's discovery documents, and the OpenAPI specs it serves.
	// Nothing else is proxied: the exchanged token is a service identity
	// that the router would pass on to any group's backend.
	routerDiscoveryPrefix = "/apis/discovery/"
	routerOpenAPIPrefix   = "/openapi/v3"
)

// routerProxyConfig is read from [swagger]. The proxy is off unless router_url is set.
type routerProxyConfig struct {
	// URL is the router to proxy to.
	URL *url.URL
	// TokenExchangeURL and AccessPolicyToken are what the token exchange
	// client authenticates with. The access policy must carry the router's
	// status permission.
	TokenExchangeURL  string
	AccessPolicyToken string
	// Audience and Namespace are what the exchanged token is signed for.
	Audience  string
	Namespace string
	// PodsDNS is the name of a headless Service for the router's pods, which
	// resolves to each pod's IP. It turns on the per-pod pages under /pods.
	PodsDNS string
	// PodsTLSServerName is the name the pods' certificates are for, when
	// router_url is https: a pod is reached by IP.
	PodsTLSServerName string
	// CAFile is the CA bundle the router's certificate is verified against,
	// instead of the system's. Insecure turns verification off, and wins over
	// CAFile. Both apply to router_url and to the pods.
	CAFile   string
	Insecure bool
}

func readRouterProxyConfig(cfg *setting.Cfg) (*routerProxyConfig, error) {
	section := cfg.SectionWithEnvOverrides(routerProxySection)
	rawURL := section.Key("router_url").MustString("")
	if rawURL == "" {
		return nil, nil
	}

	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("[%s] router_url must be an http or https URL", routerProxySection)
	}

	c := &routerProxyConfig{
		URL:               u,
		TokenExchangeURL:  section.Key("router_token_exchange_url").MustString(""),
		AccessPolicyToken: section.Key("router_access_policy_token").MustString(""),
		Audience:          section.Key("router_audience").MustString(""),
		Namespace:         section.Key("router_token_namespace").MustString(clientauth.WildcardNamespace),
		PodsDNS:           section.Key("router_pods_dns").MustString(""),
		PodsTLSServerName: section.Key("router_pods_tls_server_name").MustString(""),
		CAFile:            section.Key("router_ca_file").MustString(""),
		Insecure:          section.Key("router_insecure").MustBool(false),
	}
	if c.TokenExchangeURL == "" || c.AccessPolicyToken == "" || c.Audience == "" {
		return nil, fmt.Errorf("[%s] router_token_exchange_url, router_access_policy_token and router_audience are required with router_url", routerProxySection)
	}
	return c, nil
}

// routerProxy serves the router's discovery documents and OpenAPI specs to the
// swagger page, signed with an access policy's exchanged token, so the page can
// show the router status without a Grafana login.
type routerProxy struct {
	proxy *httputil.ReverseProxy
	log   log.Logger

	// The rest is set with router_pods_dns: the same documents read from one
	// pod, by IP, instead of from the router's Service.
	pods      *podSet
	podProxy  *httputil.ReverseProxy
	podClient *http.Client
	podScheme string
	podPort   string
}

func newRouterProxy(c *routerProxyConfig, logger log.Logger) (*routerProxy, error) {
	exchanger, err := authnlib.NewTokenExchangeClient(authnlib.TokenExchangeConfig{
		TokenExchangeURL: c.TokenExchangeURL,
		Token:            c.AccessPolicyToken,
	})
	if err != nil {
		return nil, fmt.Errorf("router token exchange client: %w", err)
	}
	base, err := newRouterTransport(c)
	if err != nil {
		return nil, err
	}
	if c.Insecure {
		logger.Warn("router_insecure is set: the router's certificate is not verified, and the exchanged token can be intercepted")
	}
	return newRouterProxyWithExchanger(c, exchanger, base, net.DefaultResolver, logger), nil
}

// newRouterTransport is the transport to the router, with the TLS settings
// from router_ca_file and router_insecure.
func newRouterTransport(c *routerProxyConfig) (*http.Transport, error) {
	// nosemgrep: problem-based-packs.insecure-transport.go-stdlib.bypass-tls-verification.bypass-tls-verification
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	switch {
	case c.Insecure:
		// Operator-gated, for troubleshooting: it disables both CA and
		// hostname verification, so anything between the proxy and the router
		// can read the token it sends.
		tlsCfg.InsecureSkipVerify = true // #nosec G402 -- operator-gated
	case c.CAFile != "":
		caData, err := os.ReadFile(c.CAFile) // #nosec G304 -- operator-supplied config path, not user input
		if err != nil {
			return nil, fmt.Errorf("reading router_ca_file %q: %w", c.CAFile, err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(caData) {
			return nil, fmt.Errorf("invalid CA PEM data in router_ca_file %q", c.CAFile)
		}
		tlsCfg.RootCAs = pool
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = tlsCfg
	return t, nil
}

func newRouterProxyWithExchanger(c *routerProxyConfig, exchanger authnlib.TokenExchanger, base http.RoundTripper, resolver hostResolver, logger log.Logger) *routerProxy {
	sign := clientauth.NewStaticTokenExchangeTransportWrapper(exchanger, c.Audience, c.Namespace)
	p := &routerProxy{log: logger, proxy: newReverseProxy(logger, sign(base), func(*http.Request) *url.URL { return c.URL })}

	if c.PodsDNS != "" {
		podBase := base
		if t, ok := base.(*http.Transport); ok && c.PodsTLSServerName != "" {
			t = t.Clone()
			if t.TLSClientConfig == nil {
				t.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
			} else {
				t.TLSClientConfig = t.TLSClientConfig.Clone()
			}
			t.TLSClientConfig.ServerName = c.PodsTLSServerName
			podBase = t
		}
		signed := sign(podBase)
		p.pods = &podSet{resolver: resolver, host: c.PodsDNS}
		p.podProxy = newReverseProxy(logger, signed, func(r *http.Request) *url.URL { return podTargetFrom(r.Context()) })
		p.podClient = &http.Client{Transport: signed}
		p.podScheme = c.URL.Scheme
		p.podPort = c.URL.Port()
	}
	return p
}

func newReverseProxy(logger log.Logger, transport http.RoundTripper, target func(*http.Request) *url.URL) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target(r.In))
			// Nothing of the caller's reaches the router: the token is
			// the proxy's own.
			for _, h := range []string{"Cookie", "Authorization", "X-Access-Token", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Forwarded"} {
				r.Out.Header.Del(h)
			}
		},
		Transport: transport,
		ErrorHandler: func(w http.ResponseWriter, req *http.Request, err error) {
			logger.Error("router proxy failed", "path", req.URL.Path, "error", err)
			http.Error(w, "router unavailable", http.StatusBadGateway)
		},
	}
}

// allowed reports whether a request is for something the proxy serves: a
// read of the router's discovery documents or OpenAPI specs, on a canonical
// path, so nothing can reach another group through it.
func (p *routerProxy) allowed(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	// RawPath is set when the path has escapes, which none of these do.
	if r.URL.RawPath != "" || path.Clean(r.URL.Path) != r.URL.Path {
		return false
	}
	p2 := r.URL.Path
	return strings.HasPrefix(p2, routerDiscoveryPrefix) ||
		p2 == routerOpenAPIPrefix || strings.HasPrefix(p2, routerOpenAPIPrefix+"/")
}

func (p *routerProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !p.allowed(r) {
		http.NotFound(w, r)
		return
	}
	// The tailnet proxy names who asked, so the audit trail has a person.
	proxy := p.proxy
	pod := ""
	if target := podTargetFrom(r.Context()); target != nil {
		proxy, pod = p.podProxy, target.Hostname()
	}
	p.log.Info("router proxy request", "path", r.URL.Path, "pod", pod, "user", r.Header.Get("Tailscale-User-Login"))
	proxy.ServeHTTP(w, r)
}
