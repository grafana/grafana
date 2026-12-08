package router

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	authnlib "github.com/grafana/authlib/authn"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/transport"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana/pkg/clientauth"
	"github.com/grafana/grafana/pkg/setting"
)

// Defaults for background discovery polling.
const (
	// DefaultPollInterval is the cooldown's interval while healthy.
	DefaultPollInterval        = 30 * time.Second
	defaultAggregateMinBackoff = 5 * time.Second
	defaultAggregateMaxBackoff = 5 * time.Minute
	// defaultAggregateJitter spreads polls and retries by up to 10% either way.
	defaultAggregateJitter = 0.1

	// DefaultDiscoveryTimeout bounds each discovery request, since a
	// hung request would otherwise stall that target's poll loop forever.
	DefaultDiscoveryTimeout = 10 * time.Second
)

// aggregateTarget polls one configured upstream apiserver's discovery.
type aggregateTarget struct {
	PolledSource

	name     string
	base     *url.URL
	client   *http.Client
	patterns []*regexp.Regexp

	// proxyTransport carries caller traffic with the caller's own credentials.
	// client is separate: it signs the router's own discovery polls.
	proxyTransport http.RoundTripper

	// What the last successful poll saw, for the next one to reuse. Only
	// fetch, which the poll loop runs one call at a time, touches them.
	lastDigest   *discoveryDigest
	lastBackends []Backend
	lastSkipped  int
}

func newAggregateTarget(cfg aggregateTargetConfig, client *http.Client, proxyTransport http.RoundTripper) (*aggregateTarget, error) {
	base, err := url.Parse(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("router: parsing %s url %q: %w", cfg.Name, cfg.URL, err)
	}
	// url.Parse accepts empty and relative URLs; fail startup instead of
	// polling a URL that can never work.
	if base.Scheme == "" || base.Host == "" {
		return nil, fmt.Errorf("router: %s url must be absolute (scheme and host required): url=%q", cfg.Name, cfg.URL)
	}
	// A trailing slash would turn "/apis" into "//apis".
	base.Path = strings.TrimRight(base.Path, "/")

	interval := cfg.PollInterval
	if interval == 0 {
		interval = DefaultPollInterval
	}
	t := &aggregateTarget{
		name:           cfg.Name,
		base:           base,
		client:         client,
		proxyTransport: proxyTransport,
		patterns:       CompileGroupPatterns(cfg.GroupPatterns),
	}
	t.PolledSource = PolledSource{
		source:   aggregateSource(cfg.Name),
		fetcher:  t,
		cooldown: newCooldown(interval, defaultAggregateMinBackoff, defaultAggregateMaxBackoff).withJitter(defaultAggregateJitter),
	}
	return t, nil
}

// Fetch implements [SourceFetcher]: one discovery request, filtered by the
// target's group patterns. A response identical to the last one returns the
// last backends without decoding or rebuilding anything, and a changed one
// reuses the backends whose group did not change, so a poll only builds what
// is new.
func (t *aggregateTarget) Fetch(ctx context.Context) ([]Backend, int, error) {
	groups, digest, unchanged, err := discoverGroupResourcesSince(ctx, t.client, t.base.String(), t.lastDigest)
	if err != nil {
		return nil, 0, err
	}
	if unchanged {
		return slices.Clone(t.lastBackends), t.lastSkipped, nil
	}

	previous := make(map[string]Backend, len(t.lastBackends))
	for _, b := range t.lastBackends {
		previous[b.Key()] = b
	}
	backends := make([]Backend, 0, len(groups))
	skipped := 0
	for _, discovered := range groups {
		if !matchesAnyPattern(discovered.Group.Name, t.patterns) {
			continue
		}
		key, err := aggregateBackendKey(t.name, discovered)
		if err != nil {
			logging.FromContext(ctx).Warn("router: skipping unfingerprintable discovered group", "target", t.name, "group", discovered.Group.Name, "err", err)
			skipped++
			continue
		}
		if b, ok := previous[key]; ok {
			backends = append(backends, b)
			continue
		}
		backends = append(backends, buildAggregateBackend(key, t.name, discovered, t.base, t.proxyTransport))
	}
	t.lastDigest, t.lastBackends, t.lastSkipped = digest, backends, skipped
	return slices.Clone(backends), skipped, nil
}

// AggregateTargets are the [router.aggregate.<name>] targets: API servers
// whose groups the router serves by polling their discovery.
type AggregateTargets struct {
	configs []aggregateTargetConfig
}

// ParseAggregateTargets reads the [router.aggregate.<name>] sections.
func ParseAggregateTargets(cfg *setting.Cfg) (AggregateTargets, error) {
	configs, err := parseAggregateTargets(cfg)
	return AggregateTargets{configs: configs}, err
}

// Len is the number of targets configured.
func (a AggregateTargets) Len() int { return len(a.configs) }

// NeedsTokenExchange reports whether any target signs its discovery polls
// with an exchanged CAP token, so Sources needs a token exchanger.
func (a AggregateTargets) NeedsTokenExchange() bool {
	for _, c := range a.configs {
		if !c.anonymousDiscovery() {
			return true
		}
	}
	return false
}

// Sources builds a polled source per target, in config order: the first one
// wins a group that several serve. tokenExchanger signs the discovery polls
// of every target that does not use anonymous discovery.
func (a AggregateTargets) Sources(tokenExchanger authnlib.TokenExchanger) ([]*PolledSource, error) {
	targets, err := buildAggregateTargets(a.configs, tokenExchanger)
	if err != nil {
		return nil, err
	}
	sources := make([]*PolledSource, 0, len(targets))
	for _, t := range targets {
		sources = append(sources, &t.PolledSource)
	}
	return sources, nil
}

// buildAggregateTargets builds the polled targets for configs. tokenExchanger
// signs the discovery polls of every target that does not use anonymous
// discovery.
func buildAggregateTargets(configs []aggregateTargetConfig, tokenExchanger authnlib.TokenExchanger) ([]*aggregateTarget, error) {
	var aggregateTargets []*aggregateTarget
	for _, targetCfg := range configs {
		if targetCfg.Audience == "" && !targetCfg.anonymousDiscovery() {
			return nil, fmt.Errorf("%s%s: audience is required when url is set", aggregateSectionPrefix, targetCfg.Name)
		}
		tlsCfg, err := BuildTLSConfig(targetCfg.CAFile, targetCfg.InsecureSkipVerify)
		if err != nil {
			return nil, fmt.Errorf("%s%s: %w", aggregateSectionPrefix, targetCfg.Name, err)
		}
		// proxyTransport forwards the caller's own credentials unchanged, unless
		// wrapProxy signs them. The CAP token is only for the router's own
		// discovery poll (restCfg below).
		var proxyTransport http.RoundTripper = newAggregateBaseTransport(tlsCfg)
		if targetCfg.wrapProxy != nil {
			proxyTransport = targetCfg.wrapProxy(proxyTransport)
		}
		restCfg := &rest.Config{
			Host: targetCfg.URL,
			// A per-target clone, so this discovery client owns its pool;
			// WrapTransport still applies the CAP token exchange on top of it.
			// TLS is set on the transport because client-go rejects a custom
			// Transport combined with TLSClientConfig.
			Transport: newAggregateBaseTransport(tlsCfg),
			Timeout:   DefaultDiscoveryTimeout,
		}
		if !targetCfg.anonymousDiscovery() {
			restCfg.WrapTransport = aggregateTokenWrapper(targetCfg, tokenExchanger)
		}
		httpClient, err := rest.HTTPClientFor(restCfg)
		if err != nil {
			return nil, fmt.Errorf("%s%s: building http client: %w", aggregateSectionPrefix, targetCfg.Name, err)
		}
		target, err := newAggregateTarget(targetCfg, httpClient, proxyTransport)
		if err != nil {
			return nil, fmt.Errorf("%s%s: %w", aggregateSectionPrefix, targetCfg.Name, err)
		}
		aggregateTargets = append(aggregateTargets, target)
	}
	return aggregateTargets, nil
}

// aggregateMaxIdleConnsPerHost raises net/http's stingy default of 2 for the
// aggregate targets' transports. Each transport talks to exactly one upstream,
// which fronts every group discovered there, so 2 idle connections per host is
// far too few to keep keepalive useful under concurrent proxied traffic.
const aggregateMaxIdleConnsPerHost = 100

// aggregateTokenWrapper picks the header for the exchanged CAP token on a
// target's discovery polls.
func aggregateTokenWrapper(targetCfg aggregateTargetConfig, tokenExchanger authnlib.TokenExchanger) transport.WrapperFunc {
	namespace := cmp.Or(targetCfg.TokenNamespace, clientauth.WildcardNamespace)
	if targetCfg.bearerDiscovery() {
		return clientauth.NewStaticTokenExchangeAuthorizationTransportWrapper(tokenExchanger, targetCfg.Audience, namespace)
	}
	return clientauth.NewStaticTokenExchangeTransportWrapper(tokenExchanger, targetCfg.Audience, namespace)
}

// newAggregateBaseTransport returns a fresh base transport for one aggregate
// target. Called once per target so no two targets share a connection pool,
// and none of them shares the process-global http.DefaultTransport.
func newAggregateBaseTransport(tlsCfg *tls.Config) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConnsPerHost = aggregateMaxIdleConnsPerHost
	t.TLSClientConfig = tlsCfg
	t.ResponseHeaderTimeout = BackendResponseHeaderTimeout
	return t
}

// BuildTLSConfig builds the TLS config for one aggregate target,
// plugin manifests source or the plugin gRPC connections from its
// ca_file/insecure settings. insecure wins over caFile if both are set.
func BuildTLSConfig(caFile string, insecure bool) (*tls.Config, error) {
	// nosemgrep: problem-based-packs.insecure-transport.go-stdlib.bypass-tls-verification.bypass-tls-verification
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	switch {
	case insecure:
		// Operator-gated via router.aggregate.<name> insecure (or
		// plugins_insecure, core_insecure or router.backend_grpc
		// tls_insecure): only enable for a target reached over a link that's
		// actually trusted, since this disables both CA and hostname
		// verification (MITM exposure).
		tlsCfg.InsecureSkipVerify = true // #nosec G402 -- operator-gated, trusted-link only
	case caFile != "":
		caData, err := os.ReadFile(caFile) // #nosec G304 -- operator-supplied config path, not user input
		if err != nil {
			return nil, fmt.Errorf("reading ca_file %q: %w", caFile, err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(caData) {
			return nil, fmt.Errorf("invalid CA PEM data in ca_file %q", caFile)
		}
		tlsCfg.RootCAs = pool
	}
	return tlsCfg, nil
}
