package router

import (
	"context"
	"net/http"
	"net/url"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type fallbackRoundTripper func(*http.Request) (*http.Response, error)

func (f fallbackRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// testFallbackTransport is a transport that answers every request with fn.
func testFallbackTransport(fn fallbackRoundTripper) *http.Transport {
	transport := &http.Transport{}
	transport.RegisterProtocol("http", fn)
	transport.RegisterProtocol("https", fn)
	return transport
}

func priorityBackend(group, source string) Backend {
	return &fakeBackend{group: metav1.APIGroup{Name: group}, key: source}
}

func priorityAggregate(backends ...Backend) *aggregateTarget {
	target := testAggregateTarget("")
	storeBackends(&target.PolledSource, backends...)
	target.status.recordSuccess(time.Now())
	return target
}

// testAggregateTarget returns a target that is never polled.
func testAggregateTarget(name string) *aggregateTarget {
	target := &aggregateTarget{name: name}
	target.PolledSource = PolledSource{source: aggregateSource(name), fetcher: target}
	return target
}

// storeBackends stores backends as the latest successful poll.
func storeBackends(source *PolledSource, backends ...Backend) {
	source.snapshot.Store(&polledSnapshot{backends: backends})
}

// testSources lists the aggregate targets' sources in the order given.
func testSources(targets ...*aggregateTarget) []*PolledSource {
	sources := make([]*PolledSource, 0, len(targets))
	for _, t := range targets {
		sources = append(sources, &t.PolledSource)
	}
	return sources
}

// perDestinationProxy proxies every request to target through a breaker of
// its own, as a fallback that spans many hosts does (PerDestinationBreakers).
type perDestinationProxy struct {
	target    *url.URL
	transport http.RoundTripper
	breaker   *GroupBreaker
}

func newPerDestinationProxy(target *url.URL, transport http.RoundTripper) *perDestinationProxy {
	return &perDestinationProxy{target: target, transport: transport, breaker: newGroupBreaker(target.Host)}
}

func (*perDestinationProxy) ManagesCircuitBreaking() {}

func (p *perDestinationProxy) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	var buf [6]string
	group := ""
	if parts := PathParts(req.URL.Path, buf[:0]); len(parts) > 1 && parts[0] == "apis" {
		group = parts[1]
	}
	ServeThroughBreaker(p.breaker, group, NewBackendProxy(p.target, "", NewBackendTransport(p.transport), nil), w, req)
}

// testFallback is a Fallback that serves every request with handler, and
// whose polls return backends or err.
type testFallback struct {
	http.Handler
	source    *PolledSource
	backends  []Backend
	err       error
	counters  []LoaderCounter
	durations []LoaderDuration
}

func newTestFallback(handler http.Handler, backends ...Backend) *testFallback {
	if handler == nil {
		handler = http.NotFoundHandler()
	}
	f := &testFallback{Handler: handler, backends: backends}
	f.source = NewPolledSource("test-fallback", f, time.Hour)
	return f
}

func (f *testFallback) Fetch(context.Context) ([]Backend, int, error) {
	return f.backends, 0, f.err
}

func (f *testFallback) PolledSource() *PolledSource       { return f.source }
func (f *testFallback) LoaderCounters() []LoaderCounter   { return f.counters }
func (f *testFallback) LoaderDurations() []LoaderDuration { return f.durations }

// poll runs one poll of the fallback, as the loader's poll loop would.
func (f *testFallback) poll(ctx context.Context) {
	f.source.poll(ctx, make(chan struct{}, 1))
}

var (
	_ Fallback               = (*testFallback)(nil)
	_ PerDestinationBreakers = (*perDestinationProxy)(nil)
)
