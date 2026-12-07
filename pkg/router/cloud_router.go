package router

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	authnlib "github.com/grafana/authlib/authn"
	"github.com/grafana/dskit/services"
	"golang.org/x/sync/errgroup"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/transport"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana/pkg/clientauth"
	"github.com/grafana/grafana/pkg/setting"
)

// cloudRouterSection configures the cloud loader's sources. They are separate
// from Grafana's own apiserver, so they are configured independently rather
// than reusing any existing unified-storage/authz settings.
const cloudRouterSection = "cloud_router"

// SetDefaultCoreURL sets core_url to url unless it is configured, in the
// config or by its environment variable, and reports whether it did.
func SetDefaultCoreURL(cfg *setting.Cfg, url string) bool {
	if cfg.SectionWithEnvOverrides(cloudRouterSection).Key("core_url").MustString("") != "" {
		return false
	}
	cfg.Raw.Section(cloudRouterSection).Key("core_url").SetValue(url)
	return true
}

// manifestsSourceConfig is where a plugin manifests source is configured:
// plugins_url, core_url and bridge_url by prefixed keys in [cloud_router], and
// each extra core apps server by the unprefixed keys of its own
// [router.core.<name>] section.
type manifestsSourceConfig struct {
	// source names the source in its metrics, status and backend keys.
	source      string
	sectionName string
	section     *setting.DynamicSection
	keyPrefix   string
	// trusted sources may serve core groups.
	trusted bool
}

const coreSectionPrefix = "router.core."

func (c manifestsSourceConfig) keyName(name string) string { return c.keyPrefix + name }

func (c manifestsSourceConfig) url() string { return c.section.Key(c.keyName("url")).MustString("") }

// readManifestsSourceConfigs lists the plugin manifests sources in priority
// order: plugins_url, core_url, the [router.core.<name>] sections in file
// order, then bridge_url.
func readManifestsSourceConfigs(cfg *setting.Cfg, section *setting.DynamicSection) ([]manifestsSourceConfig, error) {
	inCloudRouter := func(source string, trusted bool) manifestsSourceConfig {
		return manifestsSourceConfig{source: source, sectionName: cloudRouterSection, section: section, keyPrefix: source + "_", trusted: trusted}
	}
	configs := []manifestsSourceConfig{inCloudRouter(sourcePlugins, false), inCloudRouter(sourceCore, true)}
	for _, raw := range cfg.Raw.Sections() {
		name, ok := strings.CutPrefix(raw.Name(), coreSectionPrefix)
		if !ok {
			continue
		}
		// The name is part of metric labels and backend keys.
		if errs := validation.IsDNS1123Label(name); len(errs) > 0 {
			return nil, fmt.Errorf("%s: the name must be a DNS label: %s", raw.Name(), strings.Join(errs, "; "))
		}
		configs = append(configs, manifestsSourceConfig{
			source:      coreSource(name),
			sectionName: raw.Name(),
			section:     cfg.SectionWithEnvOverrides(raw.Name()),
			trusted:     true,
		})
	}
	return append(configs, inCloudRouter(sourceBridge, false)), nil
}

// readManifestsTargets builds the targets for plugins_url, core_url, each
// [router.core.<name>] section and bridge_url, in priority order, skipping
// each whose URL is unset. core_url and the [router.core.<name>] sections
// serve core APIs (like playlists) in the plugin manifests format, each from
// its own core apps server. All share the [router.backend_grpc] connection
// settings, which are only read when one of the URLs is set. Each has its own
// TLS settings for its poll, from its ca_file and insecure keys.
func readManifestsTargets(cfg *setting.Cfg, section *setting.DynamicSection, deps PluginDependencies) (targets []*pluginManifestsTarget, err error) {
	configs, err := readManifestsSourceConfigs(cfg, section)
	if err != nil {
		return nil, err
	}
	configs = slices.DeleteFunc(configs, func(c manifestsSourceConfig) bool { return c.url() == "" })
	if len(configs) == 0 {
		return nil, nil
	}

	grpcConfig, err := parsePluginGRPCConfig(cfg)
	if err != nil {
		return nil, err
	}
	for _, c := range configs {
		patterns := compileGroupPatterns(readGroupPatterns(c.section, c.sectionName,
			c.keyName("group_patterns"), c.keyName("group_regex")))
		client, err := newPluginManifestsClient(c)
		if err != nil {
			return nil, err
		}
		target, err := newPluginManifestsTarget(c.source, c.url(), patterns, client, grpcConfig, deps)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", c.sectionName, err)
		}
		target.trusted = c.trusted
		if target.cooldown, err = pluginManifestsCooldown(c); err != nil {
			return nil, err
		}
		targets = append(targets, target)
	}
	return targets, nil
}

// pluginManifestsCooldown paces a plugin manifests source by its poll_interval
// key, with the same default and backoff as an aggregate target.
func pluginManifestsCooldown(c manifestsSourceConfig) (*cooldown, error) {
	interval, err := parsePollIntervalKey(c.section, c.keyName("poll_interval"), defaultAggregatePollInterval)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", c.sectionName, err)
	}
	return newCooldown(interval, defaultAggregateMinBackoff, defaultAggregateMaxBackoff).withJitter(defaultAggregateJitter), nil
}

// newPluginManifestsClient builds the client that polls a plugin manifests
// source, with TLS from its ca_file and insecure keys.
func newPluginManifestsClient(c manifestsSourceConfig) (*http.Client, error) {
	tlsCfg, err := buildAggregateTLSConfig(
		c.section.Key(c.keyName("ca_file")).MustString(""),
		c.section.Key(c.keyName("insecure")).MustBool(false),
	)
	if err != nil {
		return nil, fmt.Errorf("%s: %s: %w", c.sectionName, c.keyName("url"), err)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = tlsCfg
	return &http.Client{Timeout: defaultAggregateDiscoveryTimeout, Transport: transport}, nil
}

// NewCloudRoutesLoader builds the cloud RoutesLoader from the
// [cloud_router], [router.aggregate.<name>] and [router.backend_grpc] sections. It returns (nil, nil) when no source is configured
// (an aggregate target url, plugins_url, core_url, a [router.core.<name>] url, bridge_url or st_discovery_url), and
// the caller falls back to another loader.
//
// Aggregate targets are polled with a CAP token exchanged for a signed access
// token on every request, unless they set discovery_auth = none.
func NewCloudRoutesLoader(cfg *setting.Cfg, deps PluginDependencies) (RoutesLoader, error) {
	section := cfg.SectionWithEnvOverrides(cloudRouterSection)
	if cloudAppSettingsEnabled(cfg) {
		if section.Key("plugins_url").MustString("") == "" || deps.Settings.LegacyStore == nil || deps.AccessClient == nil {
			return nil, fmt.Errorf("cloud_router: app_settings_plugins requires plugins_url, a legacy settings provider, and an AuthZ client for app access")
		}
	}
	deps.Cfg = cfg

	aggregateTargetConfigs, err := parseAggregateTargets(cfg)
	if err != nil {
		return nil, err
	}

	// The plugin manifests sources need no CAP token (they are unauthenticated
	// in-cluster endpoints), so they stay out of the cap_token gate below.
	targets, err := readManifestsTargets(cfg, section, deps)
	if err != nil {
		return nil, err
	}

	pluginEndpointConfigs, err := parsePluginEndpoints(cfg)
	if err != nil {
		return nil, err
	}

	singleTenantDiscoveryURL := section.Key("st_discovery_url").MustString("")
	if len(aggregateTargetConfigs) == 0 && len(targets) == 0 && len(pluginEndpointConfigs) == 0 && singleTenantDiscoveryURL == "" {
		// The appmanifest apiserver source was removed. Fail loudly, or a
		// config that still relies on it would silently fall back to the
		// dummy loader and serve no routes.
		for _, key := range []string{"appmanifest_apiserver_url", "apiserver_url"} {
			if section.Key(key).MustString("") != "" {
				return nil, fmt.Errorf("%s: %s is no longer supported -- configure an aggregate target, plugins_url, core_url or st_discovery_url instead", cloudRouterSection, key)
			}
		}
		return nil, nil
	}

	// cap_token/token_exchange_url are only needed for CAP-token-authenticated
	// aggregate targets -- pluginsTarget, coreTarget and discovery_auth = none
	// targets must be able to activate without them.
	needsTokenExchange := false
	for _, targetCfg := range aggregateTargetConfigs {
		needsTokenExchange = needsTokenExchange || !targetCfg.anonymousDiscovery()
	}
	var tokenExchanger *authnlib.TokenExchangeClient
	if needsTokenExchange {
		capToken := section.Key("cap_token").MustString("")
		tokenExchangeURL := section.Key("token_exchange_url").MustString("")
		if capToken == "" || tokenExchangeURL == "" {
			return nil, fmt.Errorf("%s: cap_token and token_exchange_url are required when an aggregate target url without discovery_auth = none is set", cloudRouterSection)
		}

		tokenExchanger, err = authnlib.NewTokenExchangeClient(authnlib.TokenExchangeConfig{
			TokenExchangeURL: tokenExchangeURL,
			Token:            capToken,
		})
		if err != nil {
			return nil, fmt.Errorf("token exchange client: %w", err)
		}
	}

	aggregateTargets, err := buildAggregateTargets(aggregateTargetConfigs, tokenExchanger)
	if err != nil {
		return nil, err
	}

	var singleTenantFallback *singleTenantFallback
	if singleTenantDiscoveryURL != "" {
		discoURL, err := url.Parse(singleTenantDiscoveryURL)
		if err != nil {
			return nil, fmt.Errorf("%s: st_discovery_url: %w", cloudRouterSection, err)
		}

		opts, err := singleTenantFallbackOptionsFrom(cfg, section, discoURL)
		if err != nil {
			return nil, err
		}
		singleTenantFallback, err = newSingleTenantFallback(opts)
		if err != nil {
			return nil, fmt.Errorf("%s: st_discovery_url: %w", cloudRouterSection, err)
		}
	}

	pluginEndpointTargets, err := newPluginEndpointTargets(cfg, pluginEndpointConfigs, deps)
	if err != nil {
		return nil, err
	}
	return newCloudLoader(pluginEndpointTargets, aggregateTargets, targets, singleTenantFallback)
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
		tlsCfg, err := buildAggregateTLSConfig(targetCfg.CAFile, targetCfg.InsecureSkipVerify)
		if err != nil {
			return nil, fmt.Errorf("%s: %s: %w", cloudRouterSection, targetCfg.Name, err)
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
			Timeout:   defaultAggregateDiscoveryTimeout,
		}
		if !targetCfg.anonymousDiscovery() {
			restCfg.WrapTransport = aggregateTokenWrapper(targetCfg, tokenExchanger)
		}
		httpClient, err := rest.HTTPClientFor(restCfg)
		if err != nil {
			return nil, fmt.Errorf("%s: building http client for %s: %w", cloudRouterSection, targetCfg.Name, err)
		}
		target, err := newAggregateTarget(targetCfg, httpClient, proxyTransport)
		if err != nil {
			return nil, fmt.Errorf("%s: %s: %w", cloudRouterSection, targetCfg.Name, err)
		}
		aggregateTargets = append(aggregateTargets, target)
	}
	return aggregateTargets, nil
}

// cloudLoader is a RoutesLoader and a dskit service. It merges the configured
// cloud sources by group (see newCloudLoader for their priority).
type cloudLoader struct {
	*services.BasicService

	dirty chan struct{} // buffered 1; pure coalescing wake signal, no payload

	// sources are polled for backends, highest priority first: a source's
	// group overrides the same group from every later one.
	sources []*polledSource

	// mergeSteps change the merged backends, by group, in order.
	mergeSteps []mergeStep

	// Until all requests are moved to MT, we can fallback to ST instances
	singleTenantFallback *singleTenantFallback

	shadowed atomic.Pointer[[]shadowedGroup]

	// startedAt is set when the service starts, so construction of the rest
	// of the server cannot consume the sources' first-poll grace period.
	startedAt atomic.Pointer[time.Time]
}

// firstPollGrace is how long, from startup, the loader waits for a source's
// first successful poll before it serves without it. A source that is down
// at startup must not hold the router out of its load balancer for good, and
// its groups join once it answers.
const firstPollGrace = 30 * time.Second

// mergeStep changes the backends a load merged from every source, by group.
type mergeStep func(backends map[string]Backend)

// newCloudLoader merges its sources in this order of priority:
//
//  1. the plugin endpoints ([router.plugins.<name>]), which serve only plugin
//     groups, and win over a plugin's plugin manifests entry while it moves
//     to a plugin-server or plugin-pool;
//  2. the plugin manifests targets, in the order given (plugins, core, bridge);
//  3. the aggregate targets, the first one winning a shared group;
//  4. the single-tenant fallback, which every other source overrides.
//
// Any of them may be nil or empty.
func newCloudLoader(pluginEndpoints []*pluginEndpointTarget,
	aggregateTargets []*aggregateTarget,
	manifestsTargets []*pluginManifestsTarget,
	singleTenantFallback *singleTenantFallback,
) (*cloudLoader, error) {
	l := &cloudLoader{
		dirty:                make(chan struct{}, 1),
		singleTenantFallback: singleTenantFallback,
	}
	for _, target := range pluginEndpoints {
		l.sources = append(l.sources, &target.polledSource)
	}
	for _, target := range manifestsTargets {
		if target != nil {
			l.sources = append(l.sources, &target.polledSource)
		}
	}
	for _, target := range aggregateTargets {
		l.sources = append(l.sources, &target.polledSource)
	}
	if singleTenantFallback != nil {
		l.sources = append(l.sources, &singleTenantFallback.polledSource)
		l.mergeSteps = append(l.mergeSteps, splitSingleTenantResources(singleTenantFallback))
	}

	l.BasicService = services.NewBasicService(l.starting, l.running, l.stopping).WithName("cloud-apps-routes-loader")
	return l, nil
}

func (l *cloudLoader) starting(context.Context) error {
	now := time.Now()
	l.startedAt.Store(&now)
	return nil
}

// running drives the poll loops until ctx is cancelled. If any
// fails, the service fails, rather than serving a routing table that has
// silently stopped updating.
func (l *cloudLoader) running(ctx context.Context) error {
	g, gctx := errgroup.WithContext(ctx)
	for _, source := range l.sources {
		g.Go(func() error {
			source.run(gctx, l.dirty)
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return err
	}
	// An empty loader still remains available until shutdown.
	<-ctx.Done()
	return nil
}

// stopping tears down each source once every poll loop has stopped.
func (l *cloudLoader) stopping(error) error {
	for _, source := range l.sources {
		source.teardown()
	}
	return nil
}

func (l *cloudLoader) Notify(ctx context.Context) (<-chan struct{}, error) {
	// TODO: don't apply the change until we have verified that the config passes checks
	return l.dirty, nil // the poll loops push to this channel
}

// errFirstPollPending keeps the cloud loader from serving while a source is
// still waiting for its first success within the startup grace period.
var errFirstPollPending = errors.New("router: waiting for the first poll of")

func (l *cloudLoader) Load(ctx context.Context) ([]Backend, error) {
	// Until every source has polled successfully, the snapshots of those that
	// haven't are empty. Serving then would report ready with their groups
	// missing, and a pod that started while an operator restarted would send
	// their requests to the single-tenant fallback. So wait for a first
	// success, but not past firstPollGrace, and not for the fallback source:
	// every other source overrides it, so it has nothing to wait for once its
	// first poll has failed.
	var pending []string
	startedAt := l.startedAt.Load()
	inGrace := startedAt == nil || time.Since(*startedAt) < firstPollGrace
	for _, source := range l.sources {
		status := source.status.status(source.source)
		switch {
		case status.Successes > 0:
		case source.fallback && status.Failures > 0:
		case !inGrace:
		default:
			pending = append(pending, status.Source)
		}
	}
	if len(pending) > 0 {
		return nil, fmt.Errorf("%w: %s", errFirstPollPending, strings.Join(pending, ", "))
	}

	lookup := make(map[string]Backend)
	fromFallback := make(map[string]bool)
	var fallbackErr error
	var shadowed []shadowedGroup
	// Lowest priority first, so each source overrides the ones before it.
	// Overriding a fallback source is the expected migration path, not a
	// conflict, so it is not recorded.
	for _, source := range slices.Backward(l.sources) {
		snapshot := source.current()
		if source.fallback && snapshot.err != nil {
			fallbackErr = fmt.Errorf("%s discovery: %w", source.source, snapshot.err)
		}
		for _, b := range snapshot.backends {
			group := b.Group().Name
			if previous, ok := lookup[group]; ok && !fromFallback[group] {
				shadowed = append(shadowed, shadowedGroup{Group: group, Source: previous.Source(), By: b.Source()})
			}
			lookup[group] = b
			fromFallback[group] = source.fallback
		}
	}
	l.recordShadowed(ctx, shadowed)

	for _, step := range l.mergeSteps {
		step(lookup)
	}

	if len(lookup) == 0 && fallbackErr != nil {
		return nil, fallbackErr
	}

	backends := slices.Collect(maps.Values(lookup))
	slices.SortFunc(backends, func(a Backend, b Backend) int {
		return cmp.Compare(a.Group().Name, b.Group().Name)
	})

	return backends, nil
}

// recordShadowed stores the groups shadowed in the latest load, and logs
// when that set changes so a new conflict is visible without flooding the log.
func (l *cloudLoader) recordShadowed(ctx context.Context, shadowed []shadowedGroup) {
	slices.SortFunc(shadowed, func(a, b shadowedGroup) int {
		return cmp.Or(cmp.Compare(a.Group, b.Group), cmp.Compare(a.Source, b.Source))
	})
	if previous := l.shadowed.Swap(&shadowed); previous == nil || !slices.Equal(*previous, shadowed) {
		for _, s := range shadowed {
			logging.FromContext(ctx).Warn("router: group offered by more than one source", "group", s.Group, "source", s.Source, "servedBy", s.By)
		}
	}
}

func (l *cloudLoader) shadowedGroups() []shadowedGroup {
	if shadowed := l.shadowed.Load(); shadowed != nil {
		return *shadowed
	}
	return nil
}

func (l *cloudLoader) counters() []loaderCounter {
	if l.singleTenantFallback == nil {
		return nil
	}
	return l.singleTenantFallback.counters()
}

func (l *cloudLoader) durations() []loaderDuration {
	if l.singleTenantFallback == nil {
		return nil
	}
	return l.singleTenantFallback.durations()
}

func (l *cloudLoader) sourceStatuses() []sourceStatus {
	statuses := make([]sourceStatus, 0, len(l.sources))
	for _, source := range l.sources {
		statuses = append(statuses, source.status.status(source.source))
	}
	return statuses
}

// UnregisteredGroupHandler implements [unregisteredGroupLoader]: the
// single-tenant fallback serves the groups no other source does.
func (l *cloudLoader) UnregisteredGroupHandler() http.Handler {
	if l.singleTenantFallback == nil {
		return nil
	}
	return l.singleTenantFallback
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
	t.ResponseHeaderTimeout = backendResponseHeaderTimeout
	return t
}

// buildAggregateTLSConfig builds the TLS config for one aggregate target,
// plugin manifests source or the plugin gRPC connections from its
// ca_file/insecure settings. insecure wins over caFile if both are set.
func buildAggregateTLSConfig(caFile string, insecure bool) (*tls.Config, error) {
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

// singleTenantFallbackOptionsFrom reads the st_* keys and checks what the
// stack lookups need, so a typo or a missing setting stops the router at
// startup, not at its first lookup.
func singleTenantFallbackOptionsFrom(cfg *setting.Cfg, section *setting.DynamicSection, discoveryHost *url.URL) (singleTenantFallbackOptions, error) {
	var err error
	opts := singleTenantFallbackOptions{discoveryHost: discoveryHost}
	if opts.cacheSize, err = parseNonNegativeIntKey(section, "st_cache_size", defaultSingleTenantCacheSize); err != nil {
		return opts, fmt.Errorf("%s: %w", cloudRouterSection, err)
	}
	if opts.breakerCacheSize, err = parseNonNegativeIntKey(section, "st_breaker_cache_size", defaultSingleTenantBreakerCacheSize); err != nil {
		return opts, fmt.Errorf("%s: %w", cloudRouterSection, err)
	}
	if opts.lookupRate, err = parseNonNegativeFloatKey(section, "st_lookup_rate", defaultSingleTenantLookupRate); err != nil {
		return opts, fmt.Errorf("%s: %w", cloudRouterSection, err)
	}
	if opts.lookupBurst, err = parseNonNegativeIntKey(section, "st_lookup_burst", defaultSingleTenantLookupBurst); err != nil {
		return opts, fmt.Errorf("%s: %w", cloudRouterSection, err)
	}
	if opts.discoveryCacheBytes, err = parseNonNegativeIntKey(section, "st_discovery_cache_bytes", defaultSingleTenantDiscoveryCacheBytes); err != nil {
		return opts, fmt.Errorf("%s: %w", cloudRouterSection, err)
	}
	// The stack lookups go to grafana.com. Without these, every lookup
	// would fail at request time, long after the router started.
	if gcom, err := url.Parse(cfg.GrafanaComAPIURL); err != nil || !gcom.IsAbs() || gcom.Host == "" {
		return opts, fmt.Errorf("%s: st_discovery_url needs an absolute [grafana_com] api_url, got %q", cloudRouterSection, cfg.GrafanaComAPIURL)
	}
	if cfg.GrafanaComSSOAPIToken == "" {
		return opts, fmt.Errorf("%s: st_discovery_url needs [grafana_com] sso_api_token", cloudRouterSection)
	}
	opts.resolveHost = newGComURLResolver(cfg.GrafanaComAPIURL, cfg.GrafanaComSSOAPIToken)
	return opts, nil
}
