package router

import (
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

	"github.com/grafana/grafana-app-sdk/logging"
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

// AggregateSourceOptions configure an aggregate source: an API server whose
// discovery the router polls, and whose groups it proxies to.
type AggregateSourceOptions struct {
	// Name names the source aggregate:<Name>, in metrics and on the status page.
	Name string
	// URL is the API server's absolute base URL.
	URL string
	// Client sends the discovery polls, with their credentials and timeout
	// (DefaultDiscoveryTimeout).
	Client *http.Client
	// ProxyTransport carries the proxied requests, with the caller's own
	// credentials unless it signs them. NewAggregateTransport builds its base.
	ProxyTransport http.RoundTripper
	// GroupPatterns narrow the groups served, as globs. None serves every group.
	GroupPatterns []string
	// PollInterval is the interval between polls while healthy. Zero is
	// DefaultPollInterval.
	PollInterval time.Duration
}

// NewAggregateSource returns a source that polls opts.URL's discovery and
// serves the groups it finds by proxying to it.
func NewAggregateSource(opts AggregateSourceOptions) (*PolledSource, error) {
	t, err := newAggregateTarget(opts)
	if err != nil {
		return nil, err
	}
	return &t.PolledSource, nil
}

// aggregateTarget polls one upstream apiserver's discovery.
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

func newAggregateTarget(cfg AggregateSourceOptions) (*aggregateTarget, error) {
	base, err := parseAggregateURL(cfg.Name, cfg.URL)
	if err != nil {
		return nil, err
	}

	interval := cfg.PollInterval
	if interval == 0 {
		interval = DefaultPollInterval
	}
	t := &aggregateTarget{
		name:           cfg.Name,
		base:           base,
		client:         cfg.Client,
		proxyTransport: cfg.ProxyTransport,
		patterns:       CompileGroupPatterns(cfg.GroupPatterns),
	}
	t.PolledSource = PolledSource{
		source:   aggregateSource(cfg.Name),
		fetcher:  t,
		cooldown: newCooldown(interval, defaultAggregateMinBackoff, defaultAggregateMaxBackoff).withJitter(defaultAggregateJitter),
	}
	return t, nil
}

// parseAggregateURL parses an aggregate target's base URL. url.Parse accepts
// empty and relative URLs, so it refuses them: startup fails instead of
// proxying to a URL that can never work.
func parseAggregateURL(name, raw string) (*url.URL, error) {
	base, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("router: parsing %s url %q: %w", name, raw, err)
	}
	if base.Scheme == "" || base.Host == "" {
		return nil, fmt.Errorf("router: %s url must be absolute (scheme and host required): url=%q", name, raw)
	}
	// A trailing slash would turn "/apis" into "//apis".
	base.Path = strings.TrimRight(base.Path, "/")
	return base, nil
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
		if !MatchesAnyPattern(discovered.Group.Name, t.patterns) {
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

// aggregateMaxIdleConnsPerHost raises net/http's stingy default of 2 for the
// aggregate sources' transports. Each transport talks to exactly one upstream,
// which fronts every group discovered there, so 2 idle connections per host is
// far too few to keep keepalive useful under concurrent proxied traffic.
const aggregateMaxIdleConnsPerHost = 100

// NewAggregateTransport returns a fresh base transport for one aggregate
// source's polls or proxied requests. Build one per source, so no two sources
// share a connection pool, and none of them shares the process-global
// http.DefaultTransport.
func NewAggregateTransport(tlsCfg *tls.Config) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConnsPerHost = aggregateMaxIdleConnsPerHost
	t.TLSClientConfig = tlsCfg
	t.ResponseHeaderTimeout = BackendResponseHeaderTimeout
	return t
}

// BuildTLSConfig builds the TLS config for one aggregate source, a source's
// polls or the plugin gRPC connections from its ca_file/insecure
// settings. insecure wins over caFile if both are set.
func BuildTLSConfig(caFile string, insecure bool) (*tls.Config, error) {
	// nosemgrep: problem-based-packs.insecure-transport.go-stdlib.bypass-tls-verification.bypass-tls-verification
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	switch {
	case insecure:
		// Operator-gated (an aggregate target's insecure, plugins_insecure,
		// core_insecure or router.backend_grpc tls_insecure): only enable for a target reached over a link that's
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
