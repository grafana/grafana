package runner

import (
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync"

	"github.com/grafana/authlib/authn"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/util/flowcontrol"

	"github.com/grafana/grafana/pkg/clientauth"
	"github.com/grafana/grafana/pkg/router"
	"github.com/grafana/grafana/pkg/setting"
)

// TLSConfig builds the apiserver client TLS settings from:
//
// [operator]
// tls_insecure =
// tls_cert_file =
// tls_key_file =
// tls_ca_file =
func TLSConfig(cfg *setting.Cfg) (rest.TLSClientConfig, error) {
	sec := cfg.SectionWithEnvOverrides("operator")
	tlsConfig, err := buildTLSConfig(
		sec.Key("tls_insecure").MustBool(false),
		sec.Key("tls_cert_file").String(),
		sec.Key("tls_key_file").String(),
		sec.Key("tls_ca_file").String(),
	)
	if err != nil {
		return rest.TLSClientConfig{}, fmt.Errorf("failed to build TLS configuration: %w", err)
	}
	return tlsConfig, nil
}

func buildTLSConfig(insecure bool, certFile, keyFile, caFile string) (rest.TLSClientConfig, error) {
	tlsConfig := rest.TLSClientConfig{
		Insecure: insecure,
	}

	if certFile != "" && keyFile != "" {
		tlsConfig.CertFile = certFile
		tlsConfig.KeyFile = keyFile
	}

	if caFile != "" {
		// caFile is set in operator.ini file
		// nolint:gosec
		caCert, err := os.ReadFile(caFile)
		if err != nil {
			return tlsConfig, fmt.Errorf("failed to read CA certificate file: %w", err)
		}

		caCertPool := x509.NewCertPool()
		if !caCertPool.AppendCertsFromPEM(caCert) {
			return tlsConfig, fmt.Errorf("failed to parse CA certificate")
		}

		tlsConfig.CAData = caCert
	}

	return tlsConfig, nil
}

// TokenExchangeClient builds the token exchange client from:
//
// [grpc_client_authentication]
// token =
// token_exchange_url =
func TokenExchangeClient(cfg *setting.Cfg) (*authn.TokenExchangeClient, error) {
	gRPCAuth := cfg.SectionWithEnvOverrides("grpc_client_authentication")

	token := gRPCAuth.Key("token").String()
	if token == "" {
		return nil, fmt.Errorf("token is required in [grpc_client_authentication] section")
	}
	tokenExchangeURL := gRPCAuth.Key("token_exchange_url").String()
	if tokenExchangeURL == "" {
		return nil, fmt.Errorf("token_exchange_url is required in [grpc_client_authentication] section")
	}

	client, err := authn.NewTokenExchangeClient(authn.TokenExchangeConfig{
		TokenExchangeURL: tokenExchangeURL,
		Token:            token,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create token exchange client: %w", err)
	}
	return client, nil
}

// RESTConfig builds a client config for the apiserver at [operator]
// serverURLKey, exchanging tokens for audience. It builds its own TLS settings
// and token exchange client; operators should use [Clients].
func RESTConfig(cfg *setting.Cfg, serverURLKey, audience string) (*rest.Config, error) {
	return NewClients(cfg).RESTConfig(serverURLKey, audience)
}

// Clients builds the apiserver clients of an operator. The host picks the
// implementation: [NewClients] for an operator in its own process,
// [NewLoopbackClients] for one hosted in the Grafana server.
type Clients interface {
	// RESTConfig returns a client config for the apiserver at [operator]
	// serverURLKey, authenticated for audience. Each API group can live on its
	// own apiserver, so each gets its own config.
	RESTConfig(serverURLKey, audience string) (*rest.Config, error)
}

// ErrNotRemote is returned by [Remote] for an operator hosted in the Grafana
// server, whose loopback config carries its own credentials.
var ErrNotRemote = errors.New("the operator needs the [operator] TLS and token exchange settings and cannot run in the Grafana server")

// Remote returns the [RemoteClients] behind c, for an operator that needs the
// TLS settings or token exchange client directly.
func Remote(c Clients) (*RemoteClients, error) {
	remote, ok := c.(*RemoteClients)
	if !ok {
		return nil, ErrNotRemote
	}
	return remote, nil
}

// RemoteClients builds the TLS settings and token exchange client once, so
// every apiserver client of an operator shares them and one token cache.
type RemoteClients struct {
	cfg      *setting.Cfg
	mu       sync.Mutex
	tls      *rest.TLSClientConfig
	exchange *authn.TokenExchangeClient
}

func NewClients(cfg *setting.Cfg) *RemoteClients {
	return &RemoteClients{cfg: cfg}
}

func (c *RemoteClients) TLSConfig() (rest.TLSClientConfig, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tls == nil {
		tlsConfig, err := TLSConfig(c.cfg)
		if err != nil {
			return rest.TLSClientConfig{}, err
		}
		c.tls = &tlsConfig
	}
	return *c.tls, nil
}

func (c *RemoteClients) TokenExchangeClient() (*authn.TokenExchangeClient, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.exchange == nil {
		exchange, err := TokenExchangeClient(c.cfg)
		if err != nil {
			return nil, err
		}
		c.exchange = exchange
	}
	return c.exchange, nil
}

// RESTConfig exchanges tokens for audience to reach the apiserver at
// [operator] serverURLKey.
func (c *RemoteClients) RESTConfig(serverURLKey, audience string) (*rest.Config, error) {
	serverURL := c.cfg.SectionWithEnvOverrides("operator").Key(serverURLKey).String()
	if serverURL == "" {
		return nil, fmt.Errorf("%s is required in [operator] section", serverURLKey)
	}
	tlsConfig, err := c.TLSConfig()
	if err != nil {
		return nil, err
	}
	tokenExchangeClient, err := c.TokenExchangeClient()
	if err != nil {
		return nil, err
	}
	config := &rest.Config{
		APIPath:         "/apis",
		Host:            serverURL,
		WrapTransport:   clientauth.NewStaticTokenExchangeTransportWrapper(tokenExchangeClient, audience, clientauth.WildcardNamespace),
		TLSClientConfig: tlsConfig,
		RateLimiter:     flowcontrol.NewFakeAlwaysRateLimiter(),
	}
	// Carry W3C trace context so apiserver spans join the operator's traces.
	config.Wrap(func(rt http.RoundTripper) http.RoundTripper {
		return otelhttp.NewTransport(rt)
	})
	return config, nil
}

func (c *RemoteClients) RouterRESTConfig(serverURLKey string) (*rest.Config, error) {
	routerURL := c.cfg.SectionWithEnvOverrides("operator").Key(serverURLKey).String()
	if routerURL == "" {
		return nil, fmt.Errorf("%s is required in [operator] section", serverURLKey)
	}
	tlsConfig, err := c.TLSConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to get TLS configuration: %w", err)
	}
	tlsConfigForTransport, err := rest.TLSConfigFor(&rest.Config{TLSClientConfig: tlsConfig})
	if err != nil {
		return nil, fmt.Errorf("failed to convert TLS config for transport: %w", err)
	}
	tokenExchangeClient, err := c.TokenExchangeClient()
	if err != nil {
		return nil, fmt.Errorf("failed to create token exchange client: %w", err)
	}
	return &rest.Config{
		APIPath:       "/apis",
		Host:          routerURL,
		WrapTransport: router.NewClientTransportWrapper(tokenExchangeClient),
		Transport: &http.Transport{
			MaxConnsPerHost:     100,
			MaxIdleConns:        100,
			MaxIdleConnsPerHost: 100,
			TLSClientConfig:     tlsConfigForTransport,
		},
		RateLimiter: flowcontrol.NewFakeAlwaysRateLimiter(),
	}, nil
}

// NewLoopbackClients serves every apiserver from the Grafana server's loopback
// config, for operators hosted in the server. The [operator] server URLs, TLS
// keys and [grpc_client_authentication] are not read.
func NewLoopbackClients(loopback *rest.Config) Clients {
	return loopbackClients{loopback: loopback}
}

type loopbackClients struct {
	loopback *rest.Config
}

// RESTConfig returns a copy of the loopback config, which serves every API
// group with the server's own credentials.
func (c loopbackClients) RESTConfig(_, _ string) (*rest.Config, error) {
	config := rest.CopyConfig(c.loopback)
	if config.APIPath == "" {
		config.APIPath = "/apis"
	}
	return config, nil
}

// RESTClient returns an untyped client for the apiserver c configures at
// [operator] serverURLKey. It serves dynamic clients and keys listers; an API
// group's apiserver usually expects the group as audience.
func RESTClient(c Clients, serverURLKey, audience string) (rest.Interface, error) {
	restConfig, err := c.RESTConfig(serverURLKey, audience)
	if err != nil {
		return nil, err
	}
	client, err := rest.UnversionedRESTClientFor(dynamic.ConfigFor(restConfig))
	if err != nil {
		return nil, fmt.Errorf("failed to create REST client for %s: %w", serverURLKey, err)
	}
	return client, nil
}
