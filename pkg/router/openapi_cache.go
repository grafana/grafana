package router

import (
	"bytes"
	"cmp"
	"maps"
	"net/http"
	"slices"
	"strings"

	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

// openapiCacheEntry is one cached per-group-version OpenAPI v3 document.
// The backend key and requested representation must match. The latest one is
// stored under "group/version", and up to maxOpenAPIRepresentations-1 earlier
// ones, for other Accept and Accept-Encoding values, under that key plus the
// representation (see openapiRepresentationKey).
type openapiCacheEntry struct {
	key      string
	etag     string
	body     []byte
	header   http.Header
	accept   string
	encoding string
	seq      uint64 // set by storeOpenAPIDoc, larger for later stores
}

// maxOpenAPIRepresentations bounds the representations (kubectl asking for
// protobuf, a browser for JSON, gzip or not) kept for one group-version, so
// clients that differ stop evicting each other.
const maxOpenAPIRepresentations = 4

// maxOpenAPICacheBytes bounds what the cache holds in all. A document past
// the budget is served but not cached. A variable so that tests can lower it.
var maxOpenAPICacheBytes = 256 << 20

// openapiRepresentationKey is the key of a representation other than the
// latest. A header can't contain NUL, so it can't collide with another key.
func openapiRepresentationKey(cacheKey, accept, encoding string) string {
	return cacheKey + "\x00" + accept + "\x00" + encoding
}

func (c openapiCacheEntry) matches(key, accept, encoding string) bool {
	return c.key == key && c.accept == accept && c.encoding == encoding
}

func CacheableOpenAPIResponse(header http.Header) bool {
	for _, value := range header.Values("Cache-Control") {
		for directive := range strings.SplitSeq(value, ",") {
			name, _, _ := strings.Cut(strings.TrimSpace(directive), "=")
			switch strings.ToLower(name) {
			case "private", "no-store", "no-cache":
				return false
			}
		}
	}
	for _, value := range header.Values("Vary") {
		for field := range strings.SplitSeq(value, ",") {
			switch strings.ToLower(strings.TrimSpace(field)) {
			case "accept", "accept-encoding":
			default:
				return false
			}
		}
	}
	return len(header.Values("Set-Cookie")) == 0
}

func OpenAPICacheHeaders(header http.Header) http.Header {
	result := make(http.Header)
	// Keep representation metadata without replaying per-request headers such as Audit-Id.
	for _, name := range []string{"Content-Type", "Content-Encoding", "Vary", "Cache-Control", "Last-Modified"} {
		if values := header.Values(name); len(values) > 0 {
			result[name] = append([]string(nil), values...)
		}
	}
	return result
}

// StripConditionalHeaders removes conditional-GET headers before a cache-miss
// proxy. Otherwise the client's ETag could match the backend's unrelated one
// and produce a bodyless 304 with nothing to cache.
func StripConditionalHeaders(req *http.Request) {
	req.Header.Del("If-None-Match")
	req.Header.Del("If-Modified-Since")
}

// StripHashQueryParam removes our "hash" cache-busting parameter before
// proxying. kube-openapi treats "hash" as a claim about its own content and
// redirects on a mismatch, which rejectBackendRedirects turns into a 502.
func StripHashQueryParam(req *http.Request) {
	q := req.URL.Query()
	if !q.Has("hash") {
		return
	}
	q.Del("hash")
	req.URL.RawQuery = q.Encode()
}

// Bounds on what CaptureWriter buffers. The documents are served whole from
// memory, so a backend must not be able to grow one without limit. Variables
// so that tests can lower them.
var (
	maxCachedOpenAPIDocBytes = 32 << 20
	maxDiscoveryDocBytes     = 16 << 20
)

// CaptureWriter records a proxied response (status + body) so it can be
// cached on success before being relayed to the real client, without letting
// the backend write directly to the real ResponseWriter first.
//
// A body larger than limit is not buffered. With a passthrough writer, the
// response streams to it from then on; without one, the rest is discarded.
// Either way overflowed is set. Writes never fail, since ReverseProxy aborts
// the handler with a panic on a failed write.
type CaptureWriter struct {
	header     http.Header
	statusCode int
	body       bytes.Buffer

	limit       int
	passthrough http.ResponseWriter
	overflowed  bool
}

func NewCaptureWriter(limit int, passthrough http.ResponseWriter) *CaptureWriter {
	return &CaptureWriter{header: make(http.Header), statusCode: http.StatusOK, limit: limit, passthrough: passthrough}
}

// StatusCode is the status written, 200 when none was.
func (c *CaptureWriter) StatusCode() int { return c.statusCode }

// Body is the buffered body; empty once the response overflowed.
func (c *CaptureWriter) Body() []byte { return c.body.Bytes() }

// Overflowed reports whether the body was larger than the limit.
func (c *CaptureWriter) Overflowed() bool { return c.overflowed }

func (c *CaptureWriter) Header() http.Header  { return c.header }
func (c *CaptureWriter) WriteHeader(code int) { c.statusCode = code }

func (c *CaptureWriter) Write(p []byte) (int, error) {
	if !c.overflowed && c.body.Len()+len(p) <= c.limit {
		return c.body.Write(p)
	}
	if !c.overflowed {
		c.overflowed = true
		if c.passthrough != nil {
			maps.Copy(c.passthrough.Header(), c.header)
			c.passthrough.WriteHeader(c.statusCode)
			_, _ = c.passthrough.Write(c.body.Bytes()) // nolint:gosec // G705: the backend's response, relayed unchanged
		}
		c.body = bytes.Buffer{}
	}
	if c.passthrough != nil {
		_, _ = c.passthrough.Write(p)
	}
	return len(p), nil
}

// Flush flushes a response that streams to passthrough. Otherwise it is a
// no-op: the body is buffered and copied out after ServeHTTP returns, but
// ReverseProxy still expects a Flusher.
func (c *CaptureWriter) Flush() {
	if f, ok := c.passthrough.(http.Flusher); ok && c.overflowed {
		f.Flush()
	}
}

// handleOpenAPIv3 serves the OpenAPI v3 discovery index and per-group-version
// documents.
func (r *GrafanaRouter) handleOpenAPIv3(w http.ResponseWriter, req *http.Request) {
	if !utils.IsCanonicalAPIPath(req.URL) {
		setRoute(req, routeInvalid)
		http.Error(w, "non-canonical API path", http.StatusBadRequest)
		return
	}
	req, authInfo := r.authenticate(w, req)
	if req == nil {
		return
	}
	group, version, _ := ParseOpenAPIGroupVersionPath(req.URL.Path)
	if !r.visibleRequest(req.Context(), nil, group) {
		serveHidden(w, req)
		return
	}
	if r.admission == nil {
		r.serveOpenAPIV3(w, req)
		return
	}
	info := &request.RequestInfo{
		Path: req.URL.Path, Verb: utils.LowerMethod(req.Method),
		APIGroup: group, APIVersion: version,
	}
	r.serveAdmitted(w, req, info, authInfo, r.serveOpenAPIV3)
}

// serveOpenAPIV3 serves the /openapi/v3 index and per-group-version documents.
func (r *GrafanaRouter) serveOpenAPIV3(w http.ResponseWriter, req *http.Request) {
	if req.URL.Path == OpenAPIV3Prefix || req.URL.Path == OpenAPIV3Prefix+"/" {
		setRoute(req, routeDiscovery)
		r.serveOpenAPIIndex(w, req)
		return
	}
	group, version, ok := ParseOpenAPIGroupVersionPath(req.URL.Path)
	if !ok {
		serveNotFound(w, req)
		return
	}
	if group == discoveryGroup {
		serveDiscoveryOpenAPI(w, req, version)
		return
	}
	r.serveOpenAPIGroupVersion(w, req, group, version)
}

// serveOpenAPIGroupVersion proxies one group-version's OpenAPI v3 document
// from its owning backend, cached and validated against the backend key.
func (r *GrafanaRouter) serveOpenAPIGroupVersion(w http.ResponseWriter, req *http.Request, group, version string) {
	if namespace, ok := r.customAPI(group); ok {
		r.serveCustomAPIOpenAPI(w, req, group, namespace)
		return
	}
	handlers := *r.snapshot.Load()
	entry, ok := handlers[group]
	if !ok {
		r.serveUnregisteredGroup(w, req, group, "get")
		return
	}
	setRoute(req, routeBackend)
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "OpenAPI documents are read-only", http.StatusMethodNotAllowed)
		return
	}

	cacheKey := group + "/" + version
	// A caller-scoped backend may answer each caller differently, and the
	// cache is shared.
	cacheableRequest := !entry.callerScoped && req.Method == http.MethodGet && req.Header.Get("Range") == ""
	accept, encoding := req.Header.Get("Accept"), req.Header.Get("Accept-Encoding")
	if c, ok := r.cachedOpenAPIDoc(cacheKey, entry.key, accept, encoding); ok && cacheableRequest {
		maps.Copy(w.Header(), c.header.Clone()) // a copy: Header().Add must not reach the cached slices
		w.Header().Set("ETag", c.etag)
		if ETagMatches(req, c.etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(c.body)
		return
	}

	// Cache miss or stale key: proxy through the breaker and capture the
	// response so it can be cached. Conditional headers are stripped only
	// when this cache may store the response; otherwise the backend answers
	// them, as a caller-scoped backend's own cache does.
	proxyReq := req.Clone(req.Context())
	if cacheableRequest {
		StripConditionalHeaders(proxyReq)
	}
	StripHashQueryParam(proxyReq)
	rec := NewCaptureWriter(maxCachedOpenAPIDocBytes, w)
	entry.serve(group, rec, proxyReq)
	if rec.overflowed {
		return // too large to cache; already streamed to the client
	}

	maps.Copy(w.Header(), rec.header)
	// Private schemas pass through authorization on every request. Honor their
	// private/no-cache responses instead of bypassing that check on a cache hit.
	if rec.statusCode == http.StatusOK && cacheableRequest && CacheableOpenAPIResponse(rec.header) {
		etag := QuoteETag(HashHexBytes([]byte(entry.key), []byte{0}, rec.body.Bytes()))
		r.storeOpenAPIDoc(group, cacheKey, openapiCacheEntry{
			key: entry.key, etag: etag, body: rec.body.Bytes(), header: OpenAPICacheHeaders(rec.header),
			accept: accept, encoding: encoding,
		})
		w.Header().Set("ETag", etag)
	}
	w.WriteHeader(rec.statusCode)
	_, _ = w.Write(rec.body.Bytes())
}

// ParseOpenAPIGroupVersionPath extracts group and version from a path of the
// exact shape "/openapi/v3/apis/<group>/<version>". ok is false for the root
// "/openapi/v3" doc itself, a trailing slash, a missing version, extra
// segments, or the k8s "api/<version>" core-group shape (not applicable here
// — this router has no core group).
func ParseOpenAPIGroupVersionPath(path string) (group, version string, ok bool) {
	rest, hasPrefix := strings.CutPrefix(path, OpenAPIV3Prefix+"/")
	if !hasPrefix || rest == "" {
		return "", "", false
	}
	rest, hasAPIs := strings.CutPrefix(rest, "apis/")
	if !hasAPIs || rest == "" {
		return "", "", false
	}
	group, version, ok = strings.Cut(rest, "/")
	if !ok || group == "" || version == "" || strings.Contains(version, "/") {
		return "", "", false
	}
	return group, version, true
}

// retainOpenAPIDocs drops cached OpenAPI documents for groups that are no
// longer served, or whose backend changed and would miss the cache anyway.
func (r *GrafanaRouter) retainOpenAPIDocs(snapshot map[string]servingEntry) {
	r.openapiDocsMu.Lock()
	defer r.openapiDocsMu.Unlock()
	r.openapiDocs.Range(func(k, v any) bool {
		group, _, _ := strings.Cut(k.(string), "/")
		if served, ok := snapshot[group]; !ok || served.key != v.(openapiCacheEntry).key {
			r.openapiDocs.Delete(k)
		}
		return true
	})
}

// cachedOpenAPIDoc returns the cached document of cacheKey for the backend key
// and representation, from the latest store or an earlier one.
func (r *GrafanaRouter) cachedOpenAPIDoc(cacheKey, key, accept, encoding string) (openapiCacheEntry, bool) {
	if cached, ok := r.openapiDocs.Load(cacheKey); ok {
		if c := cached.(openapiCacheEntry); c.matches(key, accept, encoding) {
			return c, true
		}
	}
	if cached, ok := r.openapiDocs.Load(openapiRepresentationKey(cacheKey, accept, encoding)); ok {
		if c := cached.(openapiCacheEntry); c.matches(key, accept, encoding) {
			return c, true
		}
	}
	return openapiCacheEntry{}, false
}

// storeOpenAPIDoc caches a fetched document, unless the group's backend
// changed or went away while it was being fetched, or it does not fit the
// budget. The document becomes the latest of its group-version; the one it
// replaces is kept under its representation when it was for the same backend
// key. The oldest representations go past maxOpenAPIRepresentations and while
// the cache is over its budget, so what the new document replaces counts as
// free.
func (r *GrafanaRouter) storeOpenAPIDoc(group, cacheKey string, doc openapiCacheEntry) {
	r.openapiDocsMu.Lock()
	defer r.openapiDocsMu.Unlock()
	if current, ok := (*r.snapshot.Load())[group]; !ok || current.key != doc.key {
		return
	}
	r.openapiSeq++
	doc.seq = r.openapiSeq

	// Plan the group-version's entries after the store, then apply it.
	repPrefix := cacheKey + "\x00"
	var others int
	type heldRep struct {
		key   string
		entry openapiCacheEntry
	}
	var reps []heldRep
	var previous *openapiCacheEntry
	r.openapiDocs.Range(func(k, v any) bool {
		key, e := k.(string), v.(openapiCacheEntry)
		switch {
		case key == cacheKey:
			previous = &e
		case strings.HasPrefix(key, repPrefix):
			reps = append(reps, heldRep{key, e})
		default:
			others += len(e.body)
		}
		return true
	})
	docRepKey := openapiRepresentationKey(cacheKey, doc.accept, doc.encoding)
	if previous != nil && previous.key == doc.key && (previous.accept != doc.accept || previous.encoding != doc.encoding) {
		reps = append(reps, heldRep{openapiRepresentationKey(cacheKey, previous.accept, previous.encoding), *previous})
	}
	// The new latest supersedes any older copy of its own representation.
	reps = slices.DeleteFunc(reps, func(h heldRep) bool { return h.key == docRepKey })
	slices.SortFunc(reps, func(a, b heldRep) int { return cmp.Compare(b.entry.seq, a.entry.seq) }) // newest first
	if len(reps) > maxOpenAPIRepresentations-1 {
		reps = reps[:maxOpenAPIRepresentations-1]
	}
	total := others + len(doc.body)
	if total > maxOpenAPICacheBytes {
		return
	}
	keep := make(map[string]openapiCacheEntry, len(reps)+1)
	for _, h := range reps {
		if total+len(h.entry.body) > maxOpenAPICacheBytes {
			break // the rest are older
		}
		total += len(h.entry.body)
		keep[h.key] = h.entry
	}
	keep[cacheKey] = doc

	r.openapiDocs.Range(func(k, _ any) bool {
		if key := k.(string); key == cacheKey || strings.HasPrefix(key, repPrefix) {
			if _, ok := keep[key]; !ok {
				r.openapiDocs.Delete(key)
			}
		}
		return true
	})
	for key, e := range keep {
		r.openapiDocs.Store(key, e)
	}
}
