package router

import (
	"context"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	apidiscoveryv2 "k8s.io/api/apidiscovery/v2"
)

// Route sources, as reported by Backend.Source.
const (
	// SourceCore is the source of Grafana's own apps.
	SourceCore          = "core"
	sourceLocalPlugin   = "local-plugin"
	sourceDev           = "dev"
	sourceCustomAPIs    = "custom-apis"
	aggregateSourceName = "aggregate:"
)

// Where a group's requests are processed, as the group list reports it. Unlike a
// source, which can name an internal deployment, any caller may see it.
const (
	// processedByManaged is the router itself: it runs the group's API.
	processedByManaged = "managed"
	// processedByPlugin is the router too, but some hooks or custom routes call
	// a plugin in another process. Only the group list tells the two apart (see
	// summarizeBackend), since it depends on the group's definition.
	processedByPlugin = "plugin"
	// processedByEmbedded is Grafana's embedded API server, in this process.
	// Only single-tenant Grafana has one, and only until its groups are managed.
	processedByEmbedded = "embedded"
	// processedByProxy is another server, which the router forwards to.
	processedByProxy = "proxy"
	// processedByMixed is another server for some versions, and the embedded
	// API server for the rest.
	processedByMixed = "mixed"
)

// localProcessor is implemented by the backends that process some of their
// requests in this process.
type localProcessor interface {
	processedBy() string
}

// backendProcessedBy reports where b's requests are processed. A backend that
// doesn't say forwards them, so one added later is never taken for local.
func backendProcessedBy(b Backend) string {
	if p, ok := b.(localProcessor); ok {
		return p.processedBy()
	}
	return processedByProxy
}

func aggregateSource(target string) string { return aggregateSourceName + target }

// sourceStatus is how a route source's loads or polls are going.
type sourceStatus struct {
	Source string `json:"source"`
	// LastSuccess is when the source last loaded successfully; zero if never.
	LastSuccess time.Time `json:"lastSuccess"`
	// Successes and Failures count attempts since the router started.
	Successes uint64 `json:"successes"`
	Failures  uint64 `json:"failures"`
	// Skipped is the number of backends the latest successful load skipped.
	Skipped int `json:"skipped"`
	// Duration is how long the source's attempts took, for metrics.
	Duration DurationSnapshot `json:"-"`
}

// shadowedGroup is a group that one source offered but a higher-priority
// source serves instead. A Fallback is never reported, since every other
// source is meant to override it.
type shadowedGroup struct {
	Group  string `json:"group"`
	Source string `json:"source"`
	By     string `json:"servedBy"`
}

// loaderStatus is an optional RoutesLoader interface for loaders that report
// on their sources.
type loaderStatus interface {
	sourceStatuses() []sourceStatus
	shadowedGroups() []shadowedGroup
	// counters reports the loader's own counters. The set of counters must
	// not change once the loader is built, since their metrics are described
	// from it.
	counters() []LoaderCounter
}

// LoaderCounter is a loader's own counter, by result, such as a fallback's
// lookups. The router reports it as the
// counter grafana_router_<Metric>{result}, and, when Status is set, under
// that field of the status page.
type LoaderCounter struct {
	Metric   string
	Help     string
	Status   string
	ByResult map[string]uint64
}

// loaderDurations is an optional interface of a loader that reports how long
// its own operations took, by result, such as a fallback's lookups. The router reports each as the histogram
// grafana_router_<Metric>{result}. Like counters, the set must not change once
// the loader is built.
type loaderDurations interface {
	durations() []LoaderDuration
}

type LoaderDuration struct {
	Metric   string
	Help     string
	ByResult map[string]DurationSnapshot
}

// unregisteredGroupLoader is an optional RoutesLoader interface for a loader
// that serves the groups no backend does, in the standalone router.
type unregisteredGroupLoader interface {
	// UnregisteredGroupHandler returns the handler, or nil for none. It
	// answers root discovery for the caller too, and its answer replaces the
	// defaults of caller-scoped backends.
	UnregisteredGroupHandler() http.Handler
}

// pollStatus records the outcome of a source's loads. Safe for concurrent use.
type pollStatus struct {
	lastSuccess atomic.Int64 // Unix nanoseconds; zero if never
	successes   atomic.Uint64
	failures    atomic.Uint64
	skipped     atomic.Int64
	duration    DurationStats // of each attempt, failed or not
}

// recordSuccess records a successful attempt, and reports whether it was the
// source's first attempt (see recordFailure). Call it only once the attempt's
// snapshot is stored: a sources loader serves a source once it has polled,
// and must then see the source's groups.
func (p *pollStatus) recordSuccess(now time.Time) (first bool) {
	p.lastSuccess.Store(now.UnixNano())
	return p.successes.Add(1) == 1 && p.failures.Load() == 0
}

// recordFailure records a failed attempt, and reports whether it was the
// source's first attempt, so its poll loop wakes the router to observe it.
// Only the fallback's first failure ends its startup wait; other sources
// must succeed or exhaust the grace period.
func (p *pollStatus) recordFailure() (first bool) {
	return p.failures.Add(1) == 1 && p.successes.Load() == 0
}

// wake asks the router to reconcile, coalescing with a wake already pending.
func wake(dirty chan<- struct{}) {
	select {
	case dirty <- struct{}{}:
	default:
	}
}

// recordSkipped records how many backends the latest load skipped.
func (p *pollStatus) recordSkipped(skipped int) {
	p.skipped.Store(int64(skipped))
}

func (p *pollStatus) status(source string) sourceStatus {
	s := sourceStatus{Source: source, Successes: p.successes.Load(), Failures: p.failures.Load(), Skipped: int(p.skipped.Load()), Duration: p.duration.Snapshot()}
	if ns := p.lastSuccess.Load(); ns != 0 {
		s.LastSuccess = time.Unix(0, ns).UTC()
	}
	return s
}

// PolledSource is a route source that polls for its backends: an aggregate
// target, or a source a caller builds with NewPolledSource. Its poll
// loop is paced only by its cooldown, and a failed poll keeps the backends
// the last successful one found.
type PolledSource struct {
	// source names the source in sourceStatus.
	source  string
	fetcher SourceFetcher
	// fallback marks a source that every other one is meant to override: a
	// group it loses is not shadowed, and its poll error fails a load that
	// finds no group.
	fallback bool

	// cooldown is written and read only by the poll loop.
	cooldown *cooldown
	status   pollStatus
	// snapshot is written only by the poll loop; nil until the first poll.
	snapshot atomic.Pointer[polledSnapshot]
	// shrunk is the smaller set of backends a poll returned that was not
	// accepted yet (see suspiciousShrink). Only the poll loop uses it.
	shrunk    []Backend
	hasShrunk bool
}

// NewPolledSource returns a source named name that polls fetcher every
// interval, backing off from the router's default minimum to its maximum
// after a failure. The name is its label in metrics and the status page.
func NewPolledSource(name string, fetcher SourceFetcher, interval time.Duration) *PolledSource {
	return &PolledSource{
		source:   name,
		fetcher:  fetcher,
		cooldown: newCooldown(interval, defaultAggregateMinBackoff, defaultAggregateMaxBackoff),
	}
}

// Jittered spreads p's polls and retries by up to 10% either way, so routers
// started together do not poll in step. It returns p.
func (p *PolledSource) Jittered() *PolledSource {
	p.cooldown.withJitter(defaultAggregateJitter)
	return p
}

// SourceFetcher is what a PolledSource polls.
type SourceFetcher interface {
	// Fetch returns every backend the source serves, and how many it skipped.
	Fetch(context.Context) (backends []Backend, skipped int, err error)
}

// SourceCloser is a SourceFetcher that holds resources, such as connections,
// until the loader stops. Its PolledSource calls Close once its polls have
// stopped.
type SourceCloser interface {
	Close()
}

// polledSnapshot is the outcome of a source's latest poll.
type polledSnapshot struct {
	backends []Backend
	// err is set when the latest poll failed; backends are then the last
	// ones found.
	err error
}

// current returns the latest poll's outcome. Safe to call from any goroutine.
func (p *PolledSource) current() polledSnapshot {
	if s := p.snapshot.Load(); s != nil {
		return *s
	}
	return polledSnapshot{}
}

// Backends returns the last backends found. Safe to call from any goroutine.
func (p *PolledSource) Backends() []Backend {
	return p.current().backends
}

// run polls until ctx is done, paced only by p.cooldown, and wakes dirty when
// the outcome can change what a load returns. Do not add a second ticker: it
// races the cooldown and masks the backoff schedule.
func (p *PolledSource) run(ctx context.Context, dirty chan<- struct{}) {
	timer := time.NewTimer(0) // fire immediately; don't wait an interval for the first attempt
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			p.poll(ctx, dirty)
			// poll always records an outcome on the cooldown; a non-positive
			// wait fires immediately.
			timer.Reset(p.cooldown.Until(time.Now()))
		}
	}
}

// poll runs one attempt and records its outcome on the cooldown, which
// schedules the next one. It wakes dirty on the source's first attempt, failed
// or not, so a sources loader observes its startup status, on a success after a
// failure, and when the backends' keys change.
func (p *PolledSource) poll(ctx context.Context, dirty chan<- struct{}) {
	now := time.Now()
	prev := p.current()

	backends, skipped, err := p.fetcher.Fetch(ctx)
	p.status.duration.Observe(time.Since(now))
	if err == nil {
		err = p.checkShrink(prev.backends, backends)
	}
	if err != nil {
		// Backoff counts from the failure, not from the poll's start: a fetch
		// that hung until its timeout would otherwise retry at once.
		p.cooldown.OnFailure(time.Now())
		logging.FromContext(ctx).Warn("router: source poll failed, keeping its last backends and backing off", "source", p.source, "err", err)
		p.snapshot.Store(&polledSnapshot{backends: prev.backends, err: err})
		if p.status.recordFailure() {
			wake(dirty)
		}
		return
	}
	// The steady interval also counts from when the fetch returns: a fetch
	// slower than the interval would otherwise poll again at once.
	p.cooldown.OnSuccess(time.Now())
	// Store before recording the success: a load that sees the poll must see
	// its backends.
	p.snapshot.Store(&polledSnapshot{backends: backends})
	p.status.recordSkipped(skipped)
	first := p.status.recordSuccess(now)

	if first || prev.err != nil || !sameKeySet(backendKeys(prev.backends), backendKeys(backends)) {
		wake(dirty)
	}
}

// minGroupsForShrinkCheck is how many backends a source needs before losing
// more than half of them at once is suspicious. A source with fewer loses a
// large share whenever one group goes.
const minGroupsForShrinkCheck = 8

// suspiciousShrink reports whether next is so much smaller than prev that it
// is more likely a target answering from a partial or empty state, as an
// apiserver or operator does while it restarts, than a real change: all of
// the backends gone, or more than half of at least minGroupsForShrinkCheck.
func suspiciousShrink(prev, next []Backend) bool {
	switch {
	case len(prev) == 0:
		return false
	case len(next) == 0:
		return true
	default:
		return len(prev) >= minGroupsForShrinkCheck && len(next)*2 < len(prev)
	}
}

// checkShrink holds back a poll whose result is a suspicious shrink. A source
// that drops groups that its target did serve retires them, which resets their
// breakers and ends their watches, and re-adds them a poll later. So the
// smaller set is accepted only when the next successful poll returns it again.
// The previous backends keep serving until then.
func (p *PolledSource) checkShrink(prev, next []Backend) error {
	if !suspiciousShrink(prev, next) {
		p.shrunk, p.hasShrunk = nil, false
		return nil
	}
	if p.hasShrunk && sameKeySet(backendKeys(p.shrunk), backendKeys(next)) {
		p.shrunk, p.hasShrunk = nil, false // two polls agree: it is a real change
		return nil
	}
	p.shrunk, p.hasShrunk = next, true
	return fmt.Errorf("router: %d of the source's %d groups came back, keeping the others until a second poll agrees", len(next), len(prev))
}

// teardown releases what the source holds, once its poll loop has stopped.
func (p *PolledSource) teardown() {
	if c, ok := p.fetcher.(SourceCloser); ok {
		c.Close()
	}
}

func backendKeys(backends []Backend) map[string]struct{} {
	keys := make(map[string]struct{}, len(backends))
	for _, b := range backends {
		keys[b.Key()] = struct{}{}
	}
	return keys
}

func sameKeySet(a, b map[string]struct{}) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			return false
		}
	}
	return true
}

var (
	_ Backend                 = (*wrappedBackend)(nil)
	_ DiscoveryProvider       = (*wrappedBackend)(nil)
	_ GroupDefinitionProvider = (*wrappedBackend)(nil)
	_ PluginStatusProvider    = (*wrappedBackend)(nil)
)

// WrapBackend returns b with wrap applied to the handler it loads, keeping
// its optional interfaces. It must not wrap a CallerScopedDiscovery backend,
// a marker it can't forward.
func WrapBackend(b Backend, wrap func(http.Handler) http.Handler) Backend {
	return &wrappedBackend{Backend: b, wrap: wrap}
}

// wrappedBackend wraps the handler a Backend loads, and forwards the optional
// interfaces that the embedded Backend interface does not promote. It does
// not forward CallerScopedDiscovery, a marker it can't report conditionally,
// so it must not wrap a caller-scoped backend.
type wrappedBackend struct {
	Backend
	wrap func(http.Handler) http.Handler
}

func (b *wrappedBackend) Load(ctx context.Context) (http.Handler, error) {
	next, err := b.Backend.Load(ctx)
	if err != nil {
		return nil, err
	}
	return b.wrap(next), nil
}

// Discovery implements [DiscoveryProvider].
func (b *wrappedBackend) Discovery() (apidiscoveryv2.APIGroupDiscovery, bool) {
	if p, ok := b.Backend.(DiscoveryProvider); ok {
		return p.Discovery()
	}
	return apidiscoveryv2.APIGroupDiscovery{}, false
}

func (b *wrappedBackend) processedBy() string { return backendProcessedBy(b.Backend) }

func (b *wrappedBackend) pluginBackend() *PluginBackend { return pluginBackendOf(b.Backend) }

// GroupDefinition implements [GroupDefinitionProvider].
func (b *wrappedBackend) GroupDefinition() (manifest.GroupDefinition, bool) {
	if p, ok := b.Backend.(GroupDefinitionProvider); ok {
		return p.GroupDefinition()
	}
	return manifest.GroupDefinition{}, false
}

// PluginStatus implements [PluginStatusProvider].
func (b *wrappedBackend) PluginStatus() (PluginStatus, bool) {
	if p, ok := b.Backend.(PluginStatusProvider); ok {
		return p.PluginStatus()
	}
	return PluginStatus{}, false
}
