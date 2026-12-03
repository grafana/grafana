package swagger

import (
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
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
}

func newRouterProxy(c *routerProxyConfig, logger log.Logger) (*routerProxy, error) {
	exchanger, err := authnlib.NewTokenExchangeClient(authnlib.TokenExchangeConfig{
		TokenExchangeURL: c.TokenExchangeURL,
		Token:            c.AccessPolicyToken,
	})
	if err != nil {
		return nil, fmt.Errorf("router token exchange client: %w", err)
	}
	return newRouterProxyWithExchanger(c, exchanger, http.DefaultTransport.(*http.Transport).Clone(), logger), nil
}

func newRouterProxyWithExchanger(c *routerProxyConfig, exchanger authnlib.TokenExchanger, base http.RoundTripper, logger log.Logger) *routerProxy {
	sign := clientauth.NewStaticTokenExchangeTransportWrapper(exchanger, c.Audience, c.Namespace)
	return &routerProxy{
		log: logger,
		proxy: &httputil.ReverseProxy{
			Rewrite: func(r *httputil.ProxyRequest) {
				r.SetURL(c.URL)
				// Nothing of the caller's reaches the router: the token is
				// the proxy's own.
				for _, h := range []string{"Cookie", "Authorization", "X-Access-Token", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Forwarded"} {
					r.Out.Header.Del(h)
				}
			},
			Transport: sign(base),
			ErrorHandler: func(w http.ResponseWriter, req *http.Request, err error) {
				logger.Error("router proxy failed", "path", req.URL.Path, "error", err)
				http.Error(w, "router unavailable", http.StatusBadGateway)
			},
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
	p.log.Info("router proxy request", "path", r.URL.Path, "user", r.Header.Get("Tailscale-User-Login"))
	p.proxy.ServeHTTP(w, r)
}
