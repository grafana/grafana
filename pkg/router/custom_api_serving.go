package router

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/grafana/authlib/types"
	apidiscoveryv2 "k8s.io/api/apidiscovery/v2"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"golang.org/x/sync/singleflight"
)

// CustomAPILimits bound the handlers the router keeps for CustomAPIs
// groups. Each handler may be a full API server, so they are built on a
// group's first request, kept while used, and retired when idle.
type CustomAPILimits struct {
	// MaxHandlers is how many handlers may be live at once; the least
	// recently used is retired past it.
	MaxHandlers int
	// Idle is how long a handler may go unused before it is retired.
	Idle time.Duration
	// MaxConcurrentLoads is how many handlers may be built at once.
	MaxConcurrentLoads int
	// LoadRetry is how long a failed load is remembered for its backend key
	// before it is tried again.
	LoadRetry time.Duration
	// LoadTimeout bounds one handler build, and the wait for a free slot
	// before it. A load that hangs would otherwise hold one of
	// MaxConcurrentLoads slots for good.
	LoadTimeout time.Duration
}

// DefaultCustomAPILimits are the limits SetCustomAPIs applies to any it
// is given as zero.
var DefaultCustomAPILimits = CustomAPILimits{
	MaxHandlers:        500,
	Idle:               10 * time.Minute,
	MaxConcurrentLoads: 4,
	LoadRetry:          30 * time.Second,
	LoadTimeout:        30 * time.Second,
}

// customAPISnapshots is an optional CustomAPIs interface that publishes each
// successful namespace refresh, including an empty one, so removed or changed
// handlers can retire without a request to the group. SetOnChange is called
// once before serving. Publish the snapshot before calling the observer, and
// serialize publications and callbacks within each namespace.
type customAPISnapshots interface {
	SetOnChange(func(context.Context, string, []Backend))
	// IsCurrent checks the published snapshot without I/O. It prevents a request
	// or a slow load holding an older backend from reinstalling a retired handler.
	IsCurrent(namespace, group, key string) bool
}

// SetCustomAPIs serves the groups apis supplies, alongside the groups the
// loader does. Call it before the router serves. Root discovery then depends
// on the caller's namespace, so it is built per request and sent private.
func (r *GrafanaRouter) SetCustomAPIs(apis CustomAPIs, limits CustomAPILimits) {
	if apis == nil {
		return
	}
	if limits.MaxHandlers <= 0 {
		limits.MaxHandlers = DefaultCustomAPILimits.MaxHandlers
	}
	if limits.Idle <= 0 {
		limits.Idle = DefaultCustomAPILimits.Idle
	}
	if limits.MaxConcurrentLoads <= 0 {
		limits.MaxConcurrentLoads = DefaultCustomAPILimits.MaxConcurrentLoads
	}
	if limits.LoadRetry <= 0 {
		limits.LoadRetry = DefaultCustomAPILimits.LoadRetry
	}
	if limits.LoadTimeout <= 0 {
		limits.LoadTimeout = DefaultCustomAPILimits.LoadTimeout
	}
	r.customAPIs = apis
	r.customAPIHandlers = newCustomAPIHandlers(limits)
	r.customAPIHandlers.namespace = apis.Namespace
	if snapshots, ok := apis.(customAPISnapshots); ok {
		r.customAPIHandlers.current = snapshots.IsCurrent
		snapshots.SetOnChange(r.customAPIHandlers.apply)
	}
	r.visibilityScoped = true
}

// customAPI returns the namespace of group when it is a CustomAPIs
// group.
func (r *GrafanaRouter) customAPI(group string) (string, bool) {
	if r.customAPIs == nil || group == "" {
		return "", false
	}
	return r.customAPIs.Namespace(group)
}

// customAPIMetricGroup returns the metric label of a CustomAPIs group.
func (r *GrafanaRouter) customAPIMetricGroup(group string) (string, bool) {
	if _, ok := r.customAPI(group); !ok {
		return "", false
	}
	return r.customAPIs.MetricGroup(), true
}

// customAPIBackends returns the CustomAPIs backends v may see: those of
// v's namespace, filtered like any other group. A view without a namespace
// sees none, since listing every namespace's groups would not scale. When
// the namespace can't be read, none are listed.
func (r *GrafanaRouter) customAPIBackends(ctx context.Context, v view) []Backend {
	if r.customAPIs == nil || v.namespace == "" {
		return nil
	}
	backends, err := r.customAPIRead(ctx, v.namespace)
	if err != nil {
		logging.FromContext(ctx).Warn("router: leaving out a namespace's groups that could not be read", "namespace", v.namespace, "err", err)
		return nil
	}
	return r.visibleBackends(ctx, v, backends)
}

// customAPIBackendOf returns the backend of a CustomAPIs group in namespace,
// or nil when there is none.
func (r *GrafanaRouter) customAPIBackendOf(ctx context.Context, namespace, group string) (Backend, error) {
	backends, err := r.customAPIRead(ctx, namespace)
	if err != nil {
		return nil, err
	}
	for _, b := range backends {
		if b.Group().Name == group {
			return b, nil
		}
	}
	return nil, nil
}

func (r *GrafanaRouter) customAPIRead(ctx context.Context, namespace string) ([]Backend, error) {
	backends, err := r.customAPIs.Backends(ctx, namespace)
	if err == nil {
		// Snapshot sources notify on publication, including background refreshes.
		// Other sources apply what they returned on this lookup.
		if _, observed := r.customAPIs.(customAPISnapshots); !observed {
			r.customAPIHandlers.apply(ctx, namespace, backends)
		}
	}
	return backends, err
}

// inNamespace reports whether the requester in ctx belongs to namespace, or
// acts across namespaces (*). Unlike the namespace check on paths, a Grafana
// admin in another namespace does not: a CustomAPIs group exists only in
// its own namespace.
func inNamespace(ctx context.Context, namespace string) bool {
	requester, err := identity.GetRequester(ctx)
	if err != nil || requester == nil {
		return false
	}
	return types.NamespaceMatches(requester.GetNamespace(), namespace)
}

// serveCustomAPI serves a request for a CustomAPIs group in namespace.
// The group does not exist for a caller in another namespace, so every
// request that isn't served gets the same 404 as an unknown group, before
// anything reads the namespace's groups.
func (r *GrafanaRouter) serveCustomAPI(w http.ResponseWriter, req *http.Request, info *request.RequestInfo, group, namespace string) {
	ctx := req.Context()
	// Only the group's own namespace is served: no cluster-scoped paths, no
	// lists across namespaces, no other namespace. Group and version
	// discovery name no namespace, and the group names it.
	if namespace == "" || !inNamespace(ctx, namespace) ||
		info.Namespace != "" && info.Namespace != namespace ||
		info.IsResourceRequest && info.Namespace == "" ||
		!r.visible(ctx, r.viewFor(ctx, info), group) {
		serveHidden(w, req)
		return
	}
	if !r.allowWatch(w, req, info) {
		return
	}
	backend, err := r.customAPIBackendOf(ctx, namespace, group)
	if err != nil {
		logging.FromContext(ctx).Warn("router: could not read a namespace's groups", "namespace", namespace, "err", err)
		setRoute(req, routeBackend)
		w.Header().Set("Retry-After", "1")
		http.Error(w, "group "+group+" is unavailable", http.StatusServiceUnavailable)
		return
	}
	if backend == nil {
		serveNotFound(w, req)
		return
	}
	setRoute(req, routeBackend)
	if rejectUpgrade(w, req) {
		return
	}
	h, err := r.customAPIHandlers.get(ctx, backend)
	if err != nil {
		logging.FromContext(ctx).Warn("router: could not load a namespace group", "group", group, "err", err)
		w.Header().Set("Retry-After", "1")
		http.Error(w, "group "+group+" is unavailable", http.StatusServiceUnavailable)
		return
	}
	if info.Verb == "watch" {
		r.serveWatch(w, req, h.watches, h.serve)
		return
	}
	h.serve(w, req)
}

// serveCustomAPIOpenAPI serves a CustomAPIs group version's OpenAPI
// document from its handler. Each namespace's groups are its own, so the
// document is sent private and never cached by the router.
func (r *GrafanaRouter) serveCustomAPIOpenAPI(w http.ResponseWriter, req *http.Request, group, namespace string) {
	ctx := req.Context()
	if namespace == "" || !inNamespace(ctx, namespace) || !r.visible(ctx, r.viewFor(ctx, nil), group) {
		serveHidden(w, req)
		return
	}
	backend, err := r.customAPIBackendOf(ctx, namespace, group)
	if err != nil {
		setRoute(req, routeBackend)
		w.Header().Set("Retry-After", "1")
		http.Error(w, "group "+group+" is unavailable", http.StatusServiceUnavailable)
		return
	}
	if backend == nil {
		serveNotFound(w, req)
		return
	}
	setRoute(req, routeBackend)
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "OpenAPI documents are read-only", http.StatusMethodNotAllowed)
		return
	}
	h, err := r.customAPIHandlers.get(ctx, backend)
	if err != nil {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "group "+group+" is unavailable", http.StatusServiceUnavailable)
		return
	}
	proxyReq := req.Clone(ctx)
	stripHashQueryParam(proxyReq)
	h.serve(&privateCacheWriter{ResponseWriter: w}, proxyReq)
}

// withCustomAPIManifests returns docs with the manifests of the CustomAPIs
// groups v may see added, or docs itself when there are none. The published
// documents are reused, so only the namespace's manifests are converted.
func (r *GrafanaRouter) withCustomAPIManifests(ctx context.Context, v view, docs *manifestDocs) *manifestDocs {
	return r.mergeCustomAPIManifests(ctx, docs, r.customAPIBackends(ctx, v))
}

// mergeCustomAPIManifests is withCustomAPIManifests for the backends extra,
// already read, so a caller that also used them for something else sees the
// same ones.
func (r *GrafanaRouter) mergeCustomAPIManifests(ctx context.Context, docs *manifestDocs, extra []Backend) *manifestDocs {
	if len(extra) == 0 {
		return docs
	}
	cache := make(map[string]*cachedDoc, len(docs.backends))
	for _, b := range docs.backends {
		if doc := docs.manifests[b.Group().Name]; doc != nil {
			cache[b.Key()] = doc
		}
	}
	all := append(slices.Clone(docs.backends), extra...)
	merged, _ := buildManifestDocsFrom(ctx, sortedManifestBackends(all), r.builtinManifests, cache)
	merged.internal = docs.internal
	return merged
}

// customAPIDiscovery adds the aggregated discovery of the CustomAPIs groups
// v may see to groups. Only backends that supply their own discovery are
// listed, so listing a group never builds its handler.
func (r *GrafanaRouter) customAPIDiscovery(ctx context.Context, v view, groups map[string]apidiscoveryv2.APIGroupDiscovery) {
	for _, b := range r.customAPIBackends(ctx, v) {
		provider, ok := b.(DiscoveryProvider)
		if !ok {
			continue
		}
		if d, ok := provider.Discovery(); ok {
			groups[b.Group().Name] = d
		}
	}
}

// customAPIHandlers holds the loaded handlers of CustomAPIs groups, by
// group. Unlike reconcile's handlers, they are loaded on a group's first
// request, replaced when its backend key changes, and retired when idle or
// when there are too many.
type customAPIHandlers struct {
	limits    CustomAPILimits
	now       func() time.Time
	namespace func(string) (string, bool)
	current   func(namespace, group, key string) bool

	mu        sync.Mutex
	entries   map[string]*customAPIHandler
	failures  map[string]customAPILoadFailure // by backend key
	lastSweep time.Time
	closed    bool

	loads singleflight.Group
	slots chan struct{}
}

type customAPILoadFailure struct {
	err     error
	retryAt time.Time
}

func newCustomAPIHandlers(limits CustomAPILimits) *customAPIHandlers {
	return &customAPIHandlers{
		limits:   limits,
		now:      time.Now,
		entries:  map[string]*customAPIHandler{},
		failures: map[string]customAPILoadFailure{},
		slots:    make(chan struct{}, limits.MaxConcurrentLoads),
	}
}

// customAPIHandler is one loaded group handler. Its watches end when it is
// retired, and a handler that holds resources is destroyed once its
// requests in flight finish.
type customAPIHandler struct {
	group    string
	key      string
	handler  http.Handler
	use      *handlerUse
	watches  context.Context
	end      context.CancelFunc
	now      func() time.Time
	active   atomic.Int64 // requests in flight, watches included
	lastUsed atomic.Int64 // Unix nanoseconds
}

// busy reports whether the handler is serving a request. A busy handler is
// never idle: a watch can stream far longer than Idle.
func (h *customAPIHandler) busy() bool { return h.active.Load() > 0 }

// serve runs one request on the handler. A handler retired after the caller
// got it refuses the request, as a retired snapshot entry does, since it may
// be about to be destroyed.
func (h *customAPIHandler) serve(w http.ResponseWriter, req *http.Request) {
	if !h.use.enter() {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "route for group "+h.group+" changed, retry", http.StatusServiceUnavailable)
		return
	}
	defer h.use.exit()
	h.active.Add(1)
	defer func() {
		h.lastUsed.Store(h.now().UnixNano())
		h.active.Add(-1)
	}()
	h.handler.ServeHTTP(w, req)
}

// retire ends the handler's watches, refuses new requests, and destroys it
// once the requests in flight finish.
func (h *customAPIHandler) retire(ctx context.Context) {
	h.end()
	if h.use == nil {
		return
	}
	drained := h.use.retire()
	d := h.handler.(destroyer)
	logger := logging.FromContext(ctx)
	group := h.group
	go func() {
		warn := time.NewTimer(retiredDrainWarning)
		defer warn.Stop()
		select {
		case <-drained:
		case <-warn.C:
			logger.Warn("router: retired handler still serving requests, waiting to destroy it", "group", group)
			<-drained
		}
		d.Destroy()
	}()
}

// errLoadFailed wraps a remembered load failure, so it is reported again
// until its retry time without loading again.
var errLoadFailed = errors.New("loading the group failed")

var errCustomAPIChanged = errors.New("custom API definition changed, retry")

// apply retires handlers against one successful namespace snapshot. Unchanged
// groups keep their handlers and watches; other namespaces are never affected.
func (n *customAPIHandlers) apply(ctx context.Context, namespace string, backends []Backend) {
	keys := make(map[string]string, len(backends))
	for _, b := range backends {
		keys[b.Group().Name] = b.Key()
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for group, h := range n.entries {
		ns, ok := n.namespace(group)
		if ok && ns == namespace && keys[group] != h.key {
			h.retire(ctx)
			delete(n.entries, group)
		}
	}
}

func (n *customAPIHandlers) isCurrent(group, key string) bool {
	if n.closed {
		return false
	}
	if n.current == nil {
		return true
	}
	namespace, ok := n.namespace(group)
	return ok && n.current(namespace, group, key)
}

func (n *customAPIHandlers) close(ctx context.Context) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.closed = true
	for group, h := range n.entries {
		h.retire(ctx)
		delete(n.entries, group)
	}
	clear(n.failures)
}

// get returns the handler for b, loading it when there is none for b's key.
// Concurrent requests for the same key share one load, and each stops
// waiting for it when its own request ends.
func (n *customAPIHandlers) get(ctx context.Context, b Backend) (*customAPIHandler, error) {
	group, key := b.Group().Name, b.Key()
	now := n.now()
	n.mu.Lock()
	if !n.isCurrent(group, key) {
		n.mu.Unlock()
		return nil, errCustomAPIChanged
	}
	if h := n.entries[group]; h != nil && h.key == key {
		h.lastUsed.Store(now.UnixNano())
		n.sweepLocked(ctx, now)
		n.mu.Unlock()
		return h, nil
	}
	n.sweepLocked(ctx, now)
	if f, ok := n.failures[key]; ok && now.Before(f.retryAt) {
		n.mu.Unlock()
		return nil, f.err
	}
	n.mu.Unlock()

	// The load is shared by every request for key, so it must not end with
	// the one that started it: it runs without that request's cancellation,
	// and each caller stops waiting on its own context.
	loadCtx := context.WithoutCancel(ctx)
	loaded := n.loads.DoChan(key, func() (any, error) {
		ctx := loadCtx
		// Another load may have finished between the outer check and Do.
		n.mu.Lock()
		if !n.isCurrent(group, key) {
			n.mu.Unlock()
			return nil, errCustomAPIChanged
		}
		if h := n.entries[group]; h != nil && h.key == key {
			n.mu.Unlock()
			return h, nil
		}
		if f, ok := n.failures[key]; ok && n.now().Before(f.retryAt) {
			n.mu.Unlock()
			return nil, f.err
		}
		n.mu.Unlock()
		// The wait and the build each get the whole LoadTimeout. A build that
		// got its slot late must not fail on a window the queue used up, since
		// that failure is remembered for the backend. ctx itself goes on to the
		// retired handlers' cleanup below, and must outlive this function.
		waitCtx, stopWaiting := context.WithTimeout(ctx, n.limits.LoadTimeout)
		select {
		case n.slots <- struct{}{}:
			stopWaiting()
			defer func() { <-n.slots }()
		case <-waitCtx.Done():
			stopWaiting()
			// Not recorded as a failure of this backend: it never started.
			return nil, fmt.Errorf("%w: waiting for a free slot to load %s: %w", errLoadFailed, group, waitCtx.Err())
		}
		buildCtx, cancel := context.WithTimeout(ctx, n.limits.LoadTimeout)
		defer cancel()
		handler, err := loadCustomAPIBackend(buildCtx, b)
		now := n.now()
		n.mu.Lock()
		if !n.isCurrent(group, key) {
			n.mu.Unlock()
			if d, ok := handler.(destroyer); ok {
				d.Destroy()
			}
			return nil, errCustomAPIChanged
		}
		defer n.mu.Unlock()
		if err != nil {
			err = fmt.Errorf("%w: %w", errLoadFailed, err)
			n.failures[key] = customAPILoadFailure{err: err, retryAt: now.Add(n.limits.LoadRetry)}
			return nil, err
		}
		delete(n.failures, key)
		watches, end := context.WithCancel(context.Background())
		h := &customAPIHandler{group: group, key: key, handler: handler, use: newHandlerUse(handler), watches: watches, end: end, now: n.now}
		h.lastUsed.Store(now.UnixNano())
		if old := n.entries[group]; old != nil {
			old.retire(ctx)
		}
		n.entries[group] = h
		n.evictLocked(ctx, now, h)
		return h, nil
	})
	select {
	case res := <-loaded:
		if res.Err != nil {
			return nil, res.Err
		}
		return res.Val.(*customAPIHandler), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// loadCustomAPIBackend loads b, recovering a panic as an error: one bad
// group must not take down the request's goroutine.
func loadCustomAPIBackend(ctx context.Context, b Backend) (_ http.Handler, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("loading %s: %v", b.Group().Name, p)
		}
	}()
	return b.Load(ctx)
}

// sweepLocked retires idle handlers and forgets expired failures, at most
// once a minute. A handler is idle when it has served no request for Idle,
// counted from the end of its last one.
func (n *customAPIHandlers) sweepLocked(ctx context.Context, now time.Time) {
	if now.Sub(n.lastSweep) < time.Minute {
		return
	}
	n.lastSweep = now
	idleBefore := now.Add(-n.limits.Idle).UnixNano()
	for group, h := range n.entries {
		if !h.busy() && h.lastUsed.Load() < idleBefore {
			h.retire(ctx)
			delete(n.entries, group)
		}
	}
	for key, f := range n.failures {
		if !now.Before(f.retryAt) {
			delete(n.failures, key)
		}
	}
}

// evictLocked retires idle handlers, then the least recently used ones past
// MaxHandlers, never added: the handler just loaded for a request. Handlers
// serving no request go first, so watches end only when every handler is
// busy: MaxHandlers bounds memory, so it still holds.
func (n *customAPIHandlers) evictLocked(ctx context.Context, now time.Time, added *customAPIHandler) {
	n.lastSweep = time.Time{}
	n.sweepLocked(ctx, now)
	for len(n.entries) > n.limits.MaxHandlers {
		var oldest *customAPIHandler
		for _, h := range n.entries {
			if h == added {
				continue
			}
			if oldest == nil || evictBefore(h, oldest) {
				oldest = h
			}
		}
		if oldest == nil {
			return
		}
		oldest.retire(ctx)
		delete(n.entries, oldest.group)
	}
}

// evictBefore reports whether a should be evicted before b: idle handlers
// before busy ones, then the least recently used.
func evictBefore(a, b *customAPIHandler) bool {
	if a.busy() != b.busy() {
		return !a.busy()
	}
	return a.lastUsed.Load() < b.lastUsed.Load()
}

// customAPIHandlerStats is what the status page and metrics report about the
// handlers: counts only, never group names.
type customAPIHandlerStats struct {
	Handlers int `json:"handlers"`
	Failures int `json:"failures"`
}

func (n *customAPIHandlers) stats() customAPIHandlerStats {
	n.mu.Lock()
	defer n.mu.Unlock()
	return customAPIHandlerStats{Handlers: len(n.entries), Failures: len(n.failures)}
}
