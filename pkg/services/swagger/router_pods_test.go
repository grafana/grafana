package swagger

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/log"
)

type fakeResolver struct {
	addrs []string
	err   error
	calls atomic.Int32
}

func (f *fakeResolver) LookupHost(context.Context, string) ([]string, error) {
	f.calls.Add(1)
	return f.addrs, f.err
}

func TestPodSet(t *testing.T) {
	t.Run("sorts, dedupes and drops what is not an IP", func(t *testing.T) {
		s := &podSet{resolver: &fakeResolver{addrs: []string{"10.0.0.2", "10.0.0.1", "10.0.0.2", "not-an-ip"}}}
		ips, err := s.list(t.Context())
		require.NoError(t, err)
		require.Equal(t, []string{"10.0.0.1", "10.0.0.2"}, ips)
		require.True(t, s.has(t.Context(), "10.0.0.1"))
		require.False(t, s.has(t.Context(), "10.0.0.3"))
		require.False(t, s.has(t.Context(), "example.com"))
	})

	t.Run("resolves once per TTL and keeps the last answer when a lookup fails", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := &fakeResolver{addrs: []string{"10.0.0.1"}}
			s := &podSet{resolver: r}
			ctx := t.Context()

			_, _ = s.list(ctx)
			_, _ = s.list(ctx)
			require.Equal(t, int32(1), r.calls.Load())

			time.Sleep(podListTTL)
			r.addrs, r.err = nil, errors.New("dns down")
			ips, err := s.list(ctx)
			require.Error(t, err)
			require.Equal(t, []string{"10.0.0.1"}, ips)
			require.Equal(t, int32(2), r.calls.Load())
		})
	})
}

func TestDivergedGroups(t *testing.T) {
	pod := func(groups map[string]string) podState { return podState{Groups: groups} }

	require.Empty(t, divergedGroups([]podState{pod(map[string]string{"a": "core k1"}), pod(map[string]string{"a": "core k1"})}))
	require.Equal(t, []string{"a"}, divergedGroups([]podState{pod(map[string]string{"a": "core k1"}), pod(map[string]string{"a": "core k2"})}))
	require.Equal(t, []string{"b"}, divergedGroups([]podState{
		pod(map[string]string{"a": "core k1", "b": "core k1"}),
		pod(map[string]string{"a": "core k1"}),
	}), "a group one pod doesn't serve")
	require.Empty(t, divergedGroups([]podState{
		pod(map[string]string{"a": "core k1"}),
		{Err: "unreachable"},
	}), "a pod that didn't answer is not a difference")
	require.Empty(t, divergedGroups([]podState{{Err: "unreachable"}}))
}

type podRequests struct {
	mu   sync.Mutex
	reqs []*http.Request
}

func (p *podRequests) add(r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reqs = append(p.reqs, r.Clone(context.Background()))
}

func (p *podRequests) all() []*http.Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.reqs)
}

// startPods starts one fake router per loopback address, all on one port, as the
// router pods share a port. Each reports its own group key in its status.
func startPods(t *testing.T, ips ...string) (port string, seen map[string]*podRequests) {
	t.Helper()
	seen = map[string]*podRequests{}
	for i, ip := range ips {
		addr := net.JoinHostPort(ip, port)
		if port == "" {
			addr = net.JoinHostPort(ip, "0")
		}
		l, err := net.Listen("tcp", addr)
		if err != nil {
			t.Skipf("cannot listen on %s: %v", addr, err)
		}
		if port == "" {
			_, port, _ = net.SplitHostPort(l.Addr().String())
		}
		reqs := &podRequests{}
		seen[ip] = reqs
		key := fmt.Sprintf("k%d", i)
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reqs.add(r)
			if r.URL.Path == routerStatusPath {
				// Pod 1 also serves a group the others don't, and it is unhealthy.
				extra := ""
				if i == 1 {
					extra = `,{"group":"broken","source":"core","key":"bk","health":"unavailable"}`
				}
				_, _ = fmt.Fprintf(w, `{"pod":"router-%d","ready":true,"reconciler":{"phase":"serving","last":%q},`+
					`"loadFailures":[{"group":"x"}],`+
					`"groups":[{"group":"same","source":"core","key":"x","health":"ok"},`+
					`{"group":"drifts","source":"core","key":%q,"health":"unknown"}%s]}`,
					i, time.Now().UTC().Format(time.RFC3339), key, extra)
				return
			}
			_, _ = w.Write([]byte("pod " + ip))
		}))
		require.NoError(t, srv.Listener.Close())
		srv.Listener = l
		srv.Start()
		t.Cleanup(srv.Close)
	}
	return port, seen
}

func newTestPodProxy(t *testing.T, port string, resolved ...string) *routerProxy {
	t.Helper()
	cfg, err := readRouterProxyConfig(cfgWithSwagger(t, map[string]string{
		"router_url":                 "http://127.0.0.1:" + port,
		"router_token_exchange_url":  "http://exchange.invalid",
		"router_access_policy_token": "policy",
		"router_audience":            "router-audience",
		"router_pods_dns":            "router-headless.invalid",
	}))
	require.NoError(t, err)
	return newRouterProxyWithExchanger(cfg, &fakeExchanger{}, http.DefaultTransport, http.DefaultTransport, &fakeResolver{addrs: resolved}, log.NewNopLogger())
}

func TestRouterPods(t *testing.T) {
	port, seen := startPods(t, "127.0.0.1", "127.0.0.2")
	p := newTestPodProxy(t, port, "127.0.0.1", "127.0.0.2")

	var next []string
	h := p.withPods(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next = append(next, r.URL.Path)
		p.ServeHTTP(w, r)
	}))
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Cookie", "grafana_session=abc")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	t.Run("reads from the pod the path names", func(t *testing.T) {
		rec := get("/pods/127.0.0.2/apis/discovery/v1alpha2/status")
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Contains(t, rec.Body.String(), `"key":"k1"`)
		reqs := seen["127.0.0.2"].all()
		require.Len(t, reqs, 1)
		require.Equal(t, routerStatusPath, reqs[0].URL.Path)
		require.Equal(t, "Bearer exchanged", reqs[0].Header.Get("X-Access-Token"))
		require.Empty(t, reqs[0].Header.Get("Cookie"))
		require.Empty(t, seen["127.0.0.1"].all())

		require.Contains(t, get("/pods/127.0.0.1/apis/discovery/v1alpha2/status").Body.String(), `"key":"k0"`)
	})

	t.Run("passes the page's own routes through, without the prefix", func(t *testing.T) {
		next = nil
		get("/pods/127.0.0.1/swagger")
		require.Equal(t, []string{"/swagger"}, next)
	})

	t.Run("serves only the allowed paths for a pod", func(t *testing.T) {
		before := len(seen["127.0.0.1"].all())
		rec := get("/pods/127.0.0.1/apis/dashboard.grafana.app/v1/namespaces/default/dashboards")
		require.Equal(t, http.StatusNotFound, rec.Code)
		require.Len(t, seen["127.0.0.1"].all(), before)
	})

	t.Run("refuses an address the pods don't resolve to", func(t *testing.T) {
		for _, path := range []string{
			"/pods/127.0.0.3/apis/discovery/v1alpha2/status",
			"/pods/10.9.9.9/apis/discovery/v1alpha2/status",
			"/pods/localhost/apis/discovery/v1alpha2/status",
			"/pods/127.0.0.3",
			"/pods/127.0.0.3/",
			"/pods/%31%32%37.0.0.1/apis/discovery/v1alpha2/status",
		} {
			require.Equal(t, http.StatusNotFound, get(path).Code, path)
		}
	})

	t.Run("a pod's directory is its status page", func(t *testing.T) {
		next = nil
		get("/pods/127.0.0.1/")
		require.Equal(t, []string{"/"}, next)
	})

	t.Run("redirects a pod's name to its directory, relative to stay under a prefix", func(t *testing.T) {
		rec := get("/pods/127.0.0.1")
		require.Equal(t, http.StatusMovedPermanently, rec.Code)
		require.Equal(t, "127.0.0.1/", rec.Header().Get("Location"))
	})

	t.Run("leaves other paths to the mux", func(t *testing.T) {
		next = nil
		get("/swagger")
		get("/pods")
		require.Equal(t, []string{"/swagger", "/pods"}, next)
	})
}

func TestRouterPodsPage(t *testing.T) {
	port, _ := startPods(t, "127.0.0.1", "127.0.0.2")
	// 127.0.0.3 has no listener: a pod that doesn't answer.
	p := newTestPodProxy(t, port, "127.0.0.1", "127.0.0.2", "127.0.0.3")

	rec := httptest.NewRecorder()
	p.servePods(rec, httptest.NewRequest(http.MethodGet, "/pods", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))

	// Links are relative, so the page works behind a prefix.
	for _, ip := range []string{"127.0.0.1", "127.0.0.2", "127.0.0.3"} {
		require.Contains(t, body, `href="pods/`+ip+`/"`)
		require.Contains(t, body, `href="pods/`+ip+`/swagger?router=manifests"`)
	}
	require.NotContains(t, body, `href="/`)

	// Pods are named by what they report.
	require.Contains(t, body, ">router-0</a>")
	require.Contains(t, body, ">router-1</a>")
	require.Contains(t, body, "unreachable", "a pod that doesn't answer")

	require.Contains(t, body, "serving")
	require.Contains(t, body, "broken (unavailable)", "an unhealthy group")
	require.NotContains(t, body, "drifts (unknown)", "a group with no breaker is not a problem")

	// The groups the pods disagree on, with what each pod serves them from, in
	// the order of the pods above: by name, so the pod without one comes first.
	require.Contains(t, body, "<tr><td>drifts</td><td>?</td><td>core k0</td><td>core k1</td></tr>")
	require.Contains(t, body, "<tr><td>broken</td><td>?</td><td>not served</td><td>core bk</td></tr>")
	require.NotContains(t, body, "<td>same</td>")
}

func TestPodStateName(t *testing.T) {
	require.Equal(t, "router-0", podState{IP: "10.0.0.1", Pod: "router-0"}.Name())
	require.Equal(t, "10.0.0.1", podState{IP: "10.0.0.1"}.Name(), "a router that doesn't name its pod")
}

// A pod that redirects must not be followed: the token would go to the new host.
func TestRouterPodsDoNotFollowRedirects(t *testing.T) {
	var elsewhere atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Access-Token") != "" {
			elsewhere.Add(1)
		}
	}))
	t.Cleanup(target.Close)

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	_, port, _ := net.SplitHostPort(l.Addr().String())
	pod := httptest.NewUnstartedServer(http.RedirectHandler(target.URL, http.StatusFound))
	require.NoError(t, pod.Listener.Close())
	pod.Listener = l
	pod.Start()
	t.Cleanup(pod.Close)

	p := newTestPodProxy(t, port, "127.0.0.1")
	st := p.fetchPod(t.Context(), "127.0.0.1")
	require.Equal(t, "status 302", st.Err)
	require.Zero(t, elsewhere.Load(), "the token was sent to the redirect's target")
}

// One pod is enough, so this also runs where only 127.0.0.1 can be listened on.
func TestRouterPodsAllowTrailingSlash(t *testing.T) {
	port, seen := startPods(t, "127.0.0.1")
	svc := createTestService(t, newTestCfg(t))
	svc.routerProxy = newTestPodProxy(t, port, "127.0.0.1")
	h := svc.routerProxy.withPods(newTestMux(t, svc))

	const group = "/apis/discovery/v1alpha2/groups/playlist.grafana.app"
	for _, path := range []string{group, group + "/"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/pods/127.0.0.1"+path, nil))
		require.Equal(t, http.StatusOK, rec.Code, path)
		require.Equal(t, "pod 127.0.0.1", rec.Body.String())
		reqs := seen["127.0.0.1"].all()
		require.Equal(t, path, reqs[len(reqs)-1].URL.Path)
	}
}
