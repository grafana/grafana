package router

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

func TestSingleTenantBreakersIsolateGroupsOnSameHost(t *testing.T) {
	for _, registered := range []bool{false, true} {
		for _, status := range []int{http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout} {
			t.Run(fmt.Sprintf("registered=%t/status=%d", registered, status), func(t *testing.T) {
				st := newTestSingleTenantFallback(t)
				st.resolveHost = func(context.Context, int64) (singleTenantStack, error) {
					return singleTenantStack{URL: "https://tenant.example.com"}, nil
				}
				calls := map[string]int{}
				st.transport = testFallbackTransport(func(req *http.Request) (*http.Response, error) {
					require.Equal(t, "tenant.example.com", req.URL.Host)
					group := utils.APIGroupFromRequest(req)
					calls[group]++
					code := http.StatusNoContent
					if group == "broken" {
						code = status
					}
					return &http.Response{StatusCode: code, Header: make(http.Header), Body: http.NoBody}, nil
				})
				var backends []Backend
				if registered {
					for _, group := range []string{"broken", "healthy"} {
						backends = append(backends, &fallbackBackend{group: metav1.APIGroup{Name: group}, key: group, st: st})
					}
				}
				router := NewGrafanaRouter(staticLoader{backends: backends}, nil)
				router.unregisteredGroupHandler = st
				require.NoError(t, router.reconcile(t.Context()))
				request := func(group, version string) int {
					recorder := httptest.NewRecorder()
					path := "/apis/" + group + "/" + version + "/namespaces/stacks-123/widgets"
					router.HandleFunc(recorder, newAuthenticatedRequest(http.MethodGet, path, nil))
					return recorder.Code
				}
				for range 6 {
					require.Equal(t, status, request("broken", "v1"))
				}
				require.Equal(t, http.StatusServiceUnavailable, request("broken", "v1"))
				require.Equal(t, http.StatusServiceUnavailable, request("broken", "v2"))
				require.Equal(t, 6, calls["broken"])
				require.Equal(t, http.StatusNoContent, request("healthy", "v1"))
				require.Equal(t, 1, calls["healthy"])
				require.Equal(t, http.StatusServiceUnavailable, request("broken", "v1"))
				require.Equal(t, 6, calls["broken"])
			})
		}
	}
}

func TestSingleTenantDiscoveryBreakerIsSeparateOnSameHost(t *testing.T) {
	st := newTestSingleTenantFallback(t)
	st.discoveryHost = testFallbackURL(t, "https://tenant.example.com")
	st.resolveHost = func(context.Context, int64) (singleTenantStack, error) {
		return singleTenantStack{URL: st.discoveryHost.String()}, nil
	}
	discoveryCalls := 0
	tenantCalls := 0
	st.transport = testFallbackTransport(func(req *http.Request) (*http.Response, error) {
		code := http.StatusNoContent
		if req.URL.Path == "/apis/example" {
			discoveryCalls++
			code = http.StatusBadGateway
		} else {
			tenantCalls++
		}
		return &http.Response{StatusCode: code, Header: make(http.Header), Body: http.NoBody}, nil
	})
	request := func(path string) int {
		recorder := httptest.NewRecorder()
		st.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		return recorder.Code
	}
	for range 6 {
		require.Equal(t, http.StatusBadGateway, request("/apis/example"))
	}
	require.Equal(t, http.StatusServiceUnavailable, request("/apis/example"))
	require.Equal(t, http.StatusNoContent, request("/apis/%3Cdisco%3E/v1/namespaces/stacks-123/widgets"))
	require.Equal(t, 6, discoveryCalls)
	require.Equal(t, 1, tenantCalls)
}

func TestSingleTenantBreakersIsolateDestinations(t *testing.T) {
	for _, discoveryPath := range []string{"/apis/example/v1", "/openapi/v3/apis/example/v1", "/apis"} {
		t.Run(discoveryPath, func(t *testing.T) {
			st := newTestSingleTenantFallback(t)
			st.discoveryHost = testFallbackURL(t, "https://discovery.example.com")
			st.resolveHost = func(_ context.Context, stackID int64) (singleTenantStack, error) {
				if stackID == 1 {
					return singleTenantStack{URL: "https://first.example.com"}, nil
				}
				return singleTenantStack{URL: "https://second.example.com"}, nil
			}
			discoveryFailed := false
			tenantFailed := false
			st.transport = testFallbackTransport(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host == "discovery.example.com" {
					if discoveryFailed {
						return nil, errors.New("discovery unavailable")
					}
					return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"groups":[{"name":"example","versions":[{"version":"v1","groupVersion":"example/v1"}]}]}`))}, nil
				}
				if tenantFailed && req.URL.Host == "first.example.com" {
					return nil, errors.New("tenant unavailable")
				}
				return &http.Response{StatusCode: http.StatusNoContent, Header: make(http.Header), Body: http.NoBody}, nil
			})
			router := NewGrafanaRouter(fallbackLoader{st}, nil)
			pollDiscovery(t, st)
			require.NoError(t, router.reconcile(t.Context()))
			discoveryFailed = true
			request := func(path string) int {
				recorder := httptest.NewRecorder()
				req := newAuthenticatedRequest(http.MethodGet, path, nil)
				if path == "/apis" {
					req.Header.Set("Accept", aggregatedDiscoveryJSON)
				}
				router.HandleFunc(recorder, req)
				return recorder.Code
			}
			for range 8 {
				request(discoveryPath)
			}
			require.Equal(t, http.StatusNoContent, request("/apis/example/v1/namespaces/stacks-1/widgets"))
			tenantFailed = true
			for range 6 {
				require.Equal(t, http.StatusBadGateway, request("/apis/example/v1/namespaces/stacks-1/widgets"))
			}
			require.Equal(t, http.StatusServiceUnavailable, request("/apis/example/v1/namespaces/stacks-1/widgets"))
			require.Equal(t, http.StatusNoContent, request("/apis/example/v1/namespaces/stacks-2/widgets"))
		})
	}
}

// The group of a forwarded request comes from its path, so one stack can ask
// for any number of made-up ones. They must not push other stacks' breakers
// out of the shared cache, since an evicted open breaker comes back closed.
func TestSingleTenantBreakerCacheIsNotFilledByOneDestination(t *testing.T) {
	st := newTestSingleTenantFallback(t) // a breaker cache of 500
	victimHost, attackerHost := &url.URL{Scheme: "https", Host: "victim.example.com"}, &url.URL{Scheme: "https", Host: "attacker.example.com"}
	victim := st.breakerForDestination(victimHost, "widgets.ext.grafana.app")

	for i := range 1000 {
		st.breakerForDestination(attackerHost, fmt.Sprintf("made-up-%d.example.com", i))
	}
	require.Same(t, victim, st.breakerForDestination(victimHost, "widgets.ext.grafana.app"), "another stack's breaker is still there")
	require.LessOrEqual(t, st.breakers.Len(), 1+maxBreakerGroupsPerDestination+1, "the attacker holds its groups and one shared breaker")

	// Past the bound, a destination's groups share one breaker, and the first
	// groups keep their own.
	first := st.breakerForDestination(attackerHost, "made-up-0.example.com")
	overflow := st.breakerForDestination(attackerHost, "made-up-999.example.com")
	require.NotSame(t, first, overflow)
	require.Same(t, overflow, st.breakerForDestination(attackerHost, "made-up-998.example.com"))
}

// Evicted breakers give their place back to the destination's count.
func TestSingleTenantBreakerGroupCountFollowsEvictions(t *testing.T) {
	st, err := newSingleTenantFallback(singleTenantFallbackOptions{cacheSize: 4, resolveHost: func(context.Context, int64) (singleTenantStack, error) {
		return singleTenantStack{}, errors.New("unused")
	}})
	require.NoError(t, err)
	host := &url.URL{Scheme: "https", Host: "stack.example.com"}
	for i := range 10 {
		st.breakerForDestination(host, fmt.Sprintf("g%d.example.com", i))
	}
	require.Equal(t, 4, st.breakers.Len())
	require.Equal(t, 4, st.breakerGroups["https://stack.example.com"], "the count matches what is in the cache")
}
