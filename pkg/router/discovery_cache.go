package router

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"
	apidiscoveryv2 "k8s.io/api/apidiscovery/v2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// Bounds staleness for backends whose resources can change without a key
	// change, such as an aggregate target that serves only legacy discovery,
	// redeployed with a new kind.
	discoveryCacheTTL = 5 * time.Minute
	// A slow backend must not stall discovery for every other group.
	discoveryFetchTimeout = 5 * time.Second
)

// discoveryCache holds aggregated discovery fetched from backends that are not
// DiscoveryProviders. Entries are shared across callers: like Kubernetes, the
// router does not filter discovery per caller. The router has no credentials
// of its own for these backends, so a miss is fetched with the caller's, and
// only a complete fetch is stored, so a caller who is refused never replaces
// a good entry.
type discoveryCache struct {
	mu      sync.Mutex
	entries map[string]discoveryCacheEntry // by group
	fetches singleflight.Group
	// deadlines holds the deadline of each fetch in progress, by fetch key.
	// Every caller of a fetch waits until that one deadline, not its own.
	deadlines map[string]time.Time
}

type discoveryCacheEntry struct {
	key       string
	discovery apidiscoveryv2.APIGroupDiscovery
	expiresAt time.Time
}

type fetchedDiscovery struct {
	discovery apidiscoveryv2.APIGroupDiscovery
	complete  bool
}

func (c *discoveryCache) lookup(group, key string) (d apidiscoveryv2.APIGroupDiscovery, found, fresh bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[group]
	if !ok || entry.key != key {
		return apidiscoveryv2.APIGroupDiscovery{}, false, false
	}
	return entry.discovery, true, time.Now().Before(entry.expiresAt)
}

func (c *discoveryCache) store(group, key string, d apidiscoveryv2.APIGroupDiscovery) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]discoveryCacheEntry{}
	}
	c.entries[group] = discoveryCacheEntry{key: key, discovery: d, expiresAt: time.Now().Add(discoveryCacheTTL)}
}

// fetchDeadline returns the deadline of the fetch for key, starting one if
// none is in progress; created reports that it did. The caller that created
// it owns the entry until the fetch's function deletes it with fetchDone.
func (c *discoveryCache) fetchDeadline(key string) (deadline time.Time, overdue, created bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if deadline, ok := c.deadlines[key]; ok {
		return deadline, !time.Now().Before(deadline), false
	}
	if c.deadlines == nil {
		c.deadlines = map[string]time.Time{}
	}
	deadline = time.Now().Add(discoveryFetchTimeout)
	c.deadlines[key] = deadline
	return deadline, false, true
}

// overdue counts the fetches still running past their deadline.
func (c *discoveryCache) overdue() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	now, n := time.Now(), 0
	for _, deadline := range c.deadlines {
		if !now.Before(deadline) {
			n++
		}
	}
	return n
}

func (c *discoveryCache) fetchDone(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.deadlines, key)
}

// releaseDeadline deletes key's entry only if it is still the one with
// deadline, which the caller registered. By the time a caller that joined a
// finished fetch gets here, another request may have started a new fetch and
// registered its own entry, and that one is not the caller's to delete.
func (c *discoveryCache) releaseDeadline(key string, deadline time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if current, ok := c.deadlines[key]; ok && current.Equal(deadline) {
		delete(c.deadlines, key)
	}
}

// retain drops entries for groups that are no longer served or whose backend changed.
func (c *discoveryCache) retain(snapshot map[string]servingEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for group, entry := range c.entries {
		if served, ok := snapshot[group]; !ok || served.key != entry.key {
			delete(c.entries, group)
		}
	}
}

// groupDiscovery returns a group's aggregated discovery: from the cache while
// fresh, otherwise from one fetch shared by concurrent callers. If that fetch
// is incomplete, or misses its deadline, the last cached copy is served with
// its versions marked stale.
//
// Callers wait only until the fetch's deadline. A backend handler that
// ignores its context can keep the fetch running forever; it is not
// restarted, since each restart would leave another goroutine stuck, and
// callers after the deadline return at once.
func (r *GrafanaRouter) groupDiscovery(req *http.Request, name string, entry servingEntry) apidiscoveryv2.APIGroupDiscovery {
	c := &r.discoveryCache
	if d, found, fresh := c.lookup(name, entry.key); found && fresh {
		r.observeDiscovery(name, discoveryCached)
		return d
	}
	key := name + "\x00" + entry.key
	deadline, overdue, created := c.fetchDeadline(key)
	if overdue {
		// The fetch is still running past its deadline. Don't join it: each
		// caller that joins holds a result channel until the fetch returns,
		// which for a stuck backend is never.
		return r.missedDiscovery(name, entry)
	}
	var ran atomic.Bool
	results := c.fetches.DoChan(key, func() (any, error) {
		ran.Store(true)
		defer c.fetchDone(key)
		// Shared by concurrent callers, so one caller leaving must not cancel it.
		ctx, cancel := context.WithDeadlineCause(context.WithoutCancel(req.Context()), deadline, ErrRouterDeadline)
		defer cancel()
		d, complete := backendDiscovery(req.WithContext(ctx), name, entry, func(pluginID, reason string) {
			if r.onBackendFailure != nil {
				r.onBackendFailure(name, pluginID, reason)
			}
		})
		if complete {
			c.store(name, entry.key, d)
		}
		return fetchedDiscovery{discovery: d, complete: complete}, nil
	})
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case result := <-results:
		if created && !ran.Load() {
			// This caller registered the deadline just after the previous fetch
			// finished, and joined its call as it was ending, so no fetch will
			// ever delete the entry. Left alone, it would mark the group
			// overdue for good.
			c.releaseDeadline(key, deadline)
		}
		fetched := result.Val.(fetchedDiscovery)
		if fetched.complete {
			r.observeDiscovery(name, discoveryFetched)
			return fetched.discovery
		}
		if d, found, _ := c.lookup(name, entry.key); found {
			r.observeDiscovery(name, discoveryStale)
			return staleDiscovery(d)
		}
		// Keep what the fetch did read: an older backend's per-version
		// discovery can have answered for some versions.
		r.observeDiscovery(name, discoveryUnavailable)
		return fetched.discovery
	case <-timer.C:
		return r.missedDiscovery(name, entry)
	}
}

// missedDiscovery is what a caller serves when the group's fetch missed its
// deadline, so there is no result to use: the last cached copy marked stale,
// or the group's versions alone.
func (r *GrafanaRouter) missedDiscovery(name string, entry servingEntry) apidiscoveryv2.APIGroupDiscovery {
	if d, found, _ := r.discoveryCache.lookup(name, entry.key); found {
		r.observeDiscovery(name, discoveryStale)
		return staleDiscovery(d)
	}
	r.observeDiscovery(name, discoveryUnavailable)
	return unavailableDiscovery(name, entry)
}

// unavailableDiscovery lists a group's versions, marked stale and without
// resources, for a backend whose discovery could not be read.
func unavailableDiscovery(name string, entry servingEntry) apidiscoveryv2.APIGroupDiscovery {
	group := apidiscoveryv2.APIGroupDiscovery{ObjectMeta: metav1.ObjectMeta{Name: name}}
	for _, gv := range entry.group.Versions {
		group.Versions = append(group.Versions, apidiscoveryv2.APIVersionDiscovery{
			Version: gv.Version, Freshness: apidiscoveryv2.DiscoveryFreshnessStale,
		})
	}
	return group
}

// How a group's aggregated discovery was obtained, for
// grafana_router_discovery_results_total.
const (
	discoveryProvided    = "provided"    // from a DiscoveryProvider, no request
	discoveryCached      = "cached"      // a fresh cache entry
	discoveryFetched     = "fetched"     // a complete fetch from the backend
	discoveryStale       = "stale"       // the last good copy, after a failed fetch
	discoveryUnavailable = "unavailable" // nothing to serve but the group's versions
)

func (r *GrafanaRouter) observeDiscovery(group, result string) {
	if r.onDiscovery != nil {
		r.onDiscovery(group, result)
	}
}

func staleDiscovery(d apidiscoveryv2.APIGroupDiscovery) apidiscoveryv2.APIGroupDiscovery {
	d.Versions = append([]apidiscoveryv2.APIVersionDiscovery(nil), d.Versions...)
	for i := range d.Versions {
		d.Versions[i].Freshness = apidiscoveryv2.DiscoveryFreshnessStale
	}
	return d
}
