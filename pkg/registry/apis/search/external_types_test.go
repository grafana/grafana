package search

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/rest"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
)

type countingLister struct {
	calls atomic.Int32
	types []ExternalType
	err   error
	block chan struct{}
}

func (c *countingLister) ExternalTypes(ctx context.Context, _ string) ([]ExternalType, error) {
	c.calls.Add(1)
	if c.block != nil {
		select {
		case <-c.block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return c.types, c.err
}

func TestCachedExternalTypes_ServesFromCacheUntilItExpires(t *testing.T) {
	now := time.Unix(1000, 0)
	next := &countingLister{types: []ExternalType{smType}}
	c := newCachedExternalTypes(next, 30*time.Second)
	c.now = func() time.Time { return now }

	for range 3 {
		types, err := c.ExternalTypes(t.Context(), "default")
		require.NoError(t, err)
		assert.Equal(t, []ExternalType{smType}, types)
	}
	assert.EqualValues(t, 1, next.calls.Load())

	now = now.Add(29 * time.Second)
	_, _ = c.ExternalTypes(t.Context(), "default")
	assert.EqualValues(t, 1, next.calls.Load(), "still fresh")

	now = now.Add(2 * time.Second)
	_, _ = c.ExternalTypes(t.Context(), "default")
	require.Eventually(t, func() bool { return next.calls.Load() == 2 }, time.Second, time.Millisecond, "refreshed once expired")
}

func TestCachedExternalTypes_CachesAFailureAsNoTypes(t *testing.T) {
	now := time.Unix(1000, 0)
	next := &countingLister{err: errors.New("plugin is down")}
	c := newCachedExternalTypes(next, 30*time.Second)
	c.now = func() time.Time { return now }

	_, err := c.ExternalTypes(t.Context(), "default")
	require.Error(t, err)

	types, err := c.ExternalTypes(t.Context(), "default")
	require.NoError(t, err, "within the TTL a failure is served as no types")
	assert.Empty(t, types)
	assert.EqualValues(t, 1, next.calls.Load())

	now = now.Add(31 * time.Second)
	_, _ = c.ExternalTypes(t.Context(), "default")
	require.Eventually(t, func() bool { return next.calls.Load() == 2 }, time.Second, time.Millisecond, "retried after the TTL")
}

// A slow listing must not make every other search wait behind it.
func TestCachedExternalTypes_DoesNotHoldUpOtherCallersWhileRefreshing(t *testing.T) {
	next := &countingLister{types: []ExternalType{smType}, block: make(chan struct{})}
	c := newCachedExternalTypes(next, time.Minute)

	// Seed a stale entry, then start a slow refresh.
	now := time.Unix(1000, 0)
	c.now = func() time.Time { return now }
	c.fetched, c.types, c.expiresAt = true, []ExternalType{smType}, now.Add(-time.Second)

	started := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		close(started)
		_, _ = c.ExternalTypes(t.Context(), "default")
	}()
	<-started
	require.Eventually(t, func() bool { return next.calls.Load() == 1 }, time.Second, time.Millisecond)

	done := make(chan []ExternalType, 1)
	go func() {
		types, _ := c.ExternalTypes(t.Context(), "default")
		done <- types
	}()
	select {
	case types := <-done:
		assert.Equal(t, []ExternalType{smType}, types, "stale types while one caller refreshes")
	case <-time.After(time.Second):
		t.Fatal("a second caller waited for the refresh")
	}
	assert.EqualValues(t, 1, next.calls.Load(), "one refresh at a time")

	close(next.block)
	wg.Wait()
}

func TestCachedExternalTypes_WaitsForAListingWhenTheLastIsTooOld(t *testing.T) {
	next := &countingLister{types: []ExternalType{smType}}
	c := newCachedExternalTypes(next, 30*time.Second)
	now := time.Unix(1000, 0)
	c.now = func() time.Time { return now }
	c.fetched, c.types, c.expiresAt = true, nil, now.Add(-2*time.Minute)

	types, err := c.ExternalTypes(t.Context(), "default")

	require.NoError(t, err)
	assert.Equal(t, []ExternalType{smType}, types)
}

func TestCachedExternalTypes_StopsWaitingWhenTheCallerCancels(t *testing.T) {
	next := &countingLister{block: make(chan struct{})}
	t.Cleanup(func() { close(next.block) })
	c := newCachedExternalTypes(next, time.Minute)

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := c.ExternalTypes(ctx, "default")

	require.Error(t, err)
	assert.Less(t, time.Since(start), time.Second)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestKubernetesExternalTypes_ReadsTypesAsTheServiceFromTheList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"apiVersion": "externalresource.ext.grafana.app/v1alpha1",
			"kind":       "ExternalResourceTypeList",
			"items": []any{
				map[string]any{
					"apiVersion": "externalresource.ext.grafana.app/v1alpha1", "kind": "ExternalResourceType",
					"metadata": map[string]any{"name": "synthetic-monitoring"},
					"spec":     map[string]any{"searchGroup": "synthetic-monitoring.ext.grafana.app", "searchResource": "checks"},
				},
			},
		})
	}))
	t.Cleanup(srv.Close)

	var mu sync.Mutex
	var service []bool
	l := &kubernetesExternalTypes{restConfig: func(context.Context) (*rest.Config, error) {
		return &rest.Config{Host: srv.URL, WrapTransport: func(rt http.RoundTripper) http.RoundTripper {
			return roundTripFunc(func(r *http.Request) (*http.Response, error) {
				mu.Lock()
				service = append(service, identity.IsServiceIdentity(r.Context()))
				mu.Unlock()
				return rt.RoundTrip(r)
			})
		}}, nil
	}}

	// The caller is an ordinary user; the types are listed as the service.
	ctx := identity.WithRequester(t.Context(), &identity.StaticRequester{Namespace: "default", OrgID: 1})
	types, err := l.ExternalTypes(ctx, "default")

	require.NoError(t, err)
	assert.Equal(t, []ExternalType{{Name: "synthetic-monitoring", SearchGroup: "synthetic-monitoring.ext.grafana.app", SearchResource: "checks"}}, types)
	assert.Equal(t, []bool{true}, service)
}
