package router

import (
	"context"
	"crypto/sha256"
	"io"
	"slices"
	"sync"

	lru "github.com/hashicorp/golang-lru/v2"
)

// maxViewDocs bounds how many distinct sets of visible groups keep their
// documents. Callers whose namespaces see the same groups share an entry, so
// without custom APIs there are few; with them every namespace has its own,
// and the least recently used are dropped.
const maxViewDocs = 64

// viewDocs memoizes the root documents of namespace-scoped views. They depend
// only on which backends the caller sees, and on their keys, which change
// whenever a backend or its manifest does, so a hash of the visible
// (group, key) pairs identifies a document without rebuilding it. Sorting,
// marshaling and hashing a document once per request is what this replaces.
type viewDocs struct {
	mu      sync.Mutex
	entries *lru.Cache[[sha256.Size]byte, *viewDocEntry]
}

// A viewDocEntry holds one set of visible groups' documents, each built on
// first use.
type viewDocEntry struct {
	groupList onceDoc
	openAPI   onceDoc
	summaries onceDoc
	plugins   onceDoc
	index     indexDocSet
}

type onceDoc struct {
	once sync.Once
	doc  cachedDoc
}

func (o *onceDoc) get(build func() cachedDoc) *cachedDoc {
	o.once.Do(func() { o.doc = build() })
	return &o.doc
}

// entry returns the entry for the backends a caller sees.
func (v *viewDocs) entry(visible []Backend) *viewDocEntry {
	key := viewDocsKey(visible)
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.entries == nil {
		v.entries, _ = lru.New[[sha256.Size]byte, *viewDocEntry](maxViewDocs)
	}
	if e, ok := v.entries.Get(key); ok {
		return e
	}
	e := &viewDocEntry{}
	v.entries.Add(key, e)
	return e
}

// viewDocsKey hashes the visible backends' groups and keys, in group order.
// The pairs are sorted as strings: Group() builds a value on every call, and
// sorting backends by it would call it once per comparison.
func viewDocsKey(backends []Backend) [sha256.Size]byte {
	pairs := make([]string, len(backends))
	for i, b := range backends {
		pairs[i] = b.Group().Name + "\x00" + b.Key()
	}
	slices.Sort(pairs)
	h := sha256.New()
	for _, pair := range pairs {
		_, _ = io.WriteString(h, pair)
		_, _ = h.Write([]byte{0})
	}
	var key [sha256.Size]byte
	h.Sum(key[:0])
	return key
}

// scopedViewDocs returns the entry for v, a view with a namespace.
func (r *GrafanaRouter) scopedViewDocs(ctx context.Context, v view) (*viewDocEntry, []Backend) {
	visible := r.rootBackendsFor(ctx, v)
	return r.viewDocs.entry(visible), visible
}
