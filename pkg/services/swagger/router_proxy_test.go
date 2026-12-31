package swagger

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	authnlib "github.com/grafana/authlib/authn"
	"github.com/stretchr/testify/require"
	"gopkg.in/ini.v1"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/setting"
)

type fakeExchanger struct {
	mu       sync.Mutex
	requests []authnlib.TokenExchangeRequest
}

func (f *fakeExchanger) Exchange(_ context.Context, r authnlib.TokenExchangeRequest) (*authnlib.TokenExchangeResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r)
	return &authnlib.TokenExchangeResponse{Token: "exchanged"}, nil
}

func newTestRouterProxy(t *testing.T) (*routerProxy, *fakeExchanger, *[]*http.Request) {
	t.Helper()
	var seen []*http.Request
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Clone(t.Context()))
		_, _ = w.Write([]byte("from router"))
	}))
	t.Cleanup(backend.Close)

	cfg, err := readRouterProxyConfig(cfgWithSwagger(t, map[string]string{
		"router_url":                 backend.URL,
		"router_token_exchange_url":  "http://exchange.invalid",
		"router_access_policy_token": "policy",
		"router_audience":            "router-audience",
	}))
	require.NoError(t, err)
	require.NotNil(t, cfg)

	ex := &fakeExchanger{}
	return newRouterProxyWithExchanger(cfg, ex, http.DefaultTransport, http.DefaultTransport, nil, log.NewNopLogger()), ex, &seen
}

func cfgWithSwagger(t *testing.T, keys map[string]string) *setting.Cfg {
	t.Helper()
	raw := ini.Empty()
	sec, err := raw.NewSection(routerProxySection)
	require.NoError(t, err)
	for k, v := range keys {
		_, err := sec.NewKey(k, v)
		require.NoError(t, err)
	}
	return &setting.Cfg{Raw: raw}
}

func TestReadRouterProxyConfig(t *testing.T) {
	full := map[string]string{
		"router_url":                 "https://router.internal",
		"router_token_exchange_url":  "https://exchange.internal",
		"router_access_policy_token": "policy",
		"router_audience":            "router-audience",
	}
	without := func(key string) map[string]string {
		m := map[string]string{}
		for k, v := range full {
			if k != key {
				m[k] = v
			}
		}
		return m
	}

	t.Run("off without router_url", func(t *testing.T) {
		c, err := readRouterProxyConfig(cfgWithSwagger(t, nil))
		require.NoError(t, err)
		require.Nil(t, c)
	})
	t.Run("complete", func(t *testing.T) {
		c, err := readRouterProxyConfig(cfgWithSwagger(t, full))
		require.NoError(t, err)
		require.Equal(t, "router.internal", c.URL.Host)
		require.Equal(t, "*", c.Namespace)
	})
	for _, key := range []string{"router_token_exchange_url", "router_access_policy_token", "router_audience"} {
		t.Run("missing "+key, func(t *testing.T) {
			_, err := readRouterProxyConfig(cfgWithSwagger(t, without(key)))
			require.Error(t, err)
		})
	}
	t.Run("not an http URL", func(t *testing.T) {
		bad := without("router_url")
		bad["router_url"] = "ftp://router.internal"
		_, err := readRouterProxyConfig(cfgWithSwagger(t, bad))
		require.Error(t, err)
	})
}

func TestRouterProxy(t *testing.T) {
	p, ex, seen := newTestRouterProxy(t)

	t.Run("signs with the exchanged token and drops the caller's credentials", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/apis/discovery/v1alpha2/status", nil)
		req.Header.Set("Cookie", "grafana_session=abc")
		req.Header.Set("Authorization", "Bearer caller")
		req.Header.Set("X-Access-Token", "caller")
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "from router", rec.Body.String())
		require.Len(t, *seen, 1)
		got := (*seen)[0]
		require.Equal(t, "/apis/discovery/v1alpha2/status", got.URL.Path)
		require.Equal(t, "Bearer exchanged", got.Header.Get("X-Access-Token"))
		require.Empty(t, got.Header.Get("Cookie"))
		require.Empty(t, got.Header.Get("Authorization"))

		require.Len(t, ex.requests, 1)
		require.Equal(t, []string{"router-audience"}, ex.requests[0].Audiences)
		require.Equal(t, "*", ex.requests[0].Namespace)
	})

	t.Run("serves the OpenAPI specs", func(t *testing.T) {
		for _, path := range []string{"/openapi/v3", "/openapi/v3/apis/discovery/v1alpha2"} {
			rec := httptest.NewRecorder()
			p.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			require.Equal(t, http.StatusOK, rec.Code, path)
		}
	})

	t.Run("refuses anything else without reaching the router", func(t *testing.T) {
		before := len(*seen)
		for _, tc := range []struct{ method, path string }{
			{http.MethodPost, "/apis/discovery/v1alpha2/status"},
			{http.MethodDelete, "/apis/discovery/v1alpha2/manifests/x"},
			{http.MethodGet, "/apis/dashboard.grafana.app/v1/namespaces/default/dashboards"},
			{http.MethodGet, "/apis/iam.grafana.app/v0alpha1/whoami"},
			{http.MethodGet, "/apis"},
			{http.MethodGet, "/apis/discovery/../dashboard.grafana.app/v1"},
			{http.MethodGet, "/apis/discovery//v1alpha2/status"},
			{http.MethodGet, "/apis/discovery//"},
			{http.MethodGet, "/apis/discovery/v1alpha2/groups//"},
			{http.MethodGet, "/apis/discovery/../"},
			{http.MethodGet, "/apis/discovery/../dashboard.grafana.app/"},
			{http.MethodGet, "/apis/dashboard.grafana.app/"},
			{http.MethodGet, "/apis/"},
			{http.MethodGet, "/apis/discovery/%2e%2e/dashboard.grafana.app"},
			{http.MethodGet, "/openapi/v3x"},
			{http.MethodGet, "/api/org"},
		} {
			rec := httptest.NewRecorder()
			p.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
			require.Equal(t, http.StatusNotFound, rec.Code, tc.method+" "+tc.path)
		}
		require.Len(t, *seen, before)
	})
}

func TestSwaggerServiceRoutesRouterProxy(t *testing.T) {
	get := func(mux http.Handler, path string) int {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec.Code
	}

	t.Run("not mounted without router_url", func(t *testing.T) {
		mux := newTestMux(t, createTestService(t, newTestCfg(t)))
		require.Equal(t, http.StatusNotFound, get(mux, "/apis/discovery/v1alpha2/status"))
	})

	t.Run("mounted with it, for the allowed paths only", func(t *testing.T) {
		p, _, seen := newTestRouterProxy(t)
		svc := createTestService(t, newTestCfg(t))
		svc.routerProxy = p
		mux := newTestMux(t, svc)

		require.Equal(t, http.StatusOK, get(mux, "/apis/discovery/v1alpha2/status"))
		require.Len(t, *seen, 1)
		require.Equal(t, http.StatusNotFound, get(mux, "/apis/iam.grafana.app/v0alpha1/whoami"))
		require.Len(t, *seen, 1)

		for _, path := range []string{"/apis/discovery/v1alpha2/groups/", "/apis/discovery/v1alpha2/groups/playlist.grafana.app/"} {
			require.Equal(t, http.StatusOK, get(mux, path), "a trailing slash is allowed")
			require.Equal(t, path, (*seen)[len(*seen)-1].URL.Path)
		}
	})
}

func TestSwaggerServiceRoot(t *testing.T) {
	get := func(mux http.Handler, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}
	const meta = `<meta name="swagger-default-view" content="status"`

	t.Run("nothing at / by default", func(t *testing.T) {
		mux := newTestMux(t, createTestService(t, newTestCfg(t)))
		require.Equal(t, http.StatusNotFound, get(mux, "/").Code)
	})

	t.Run("default_view = status opens the page on the status, and only at /", func(t *testing.T) {
		svc := createTestService(t, newTestCfg(t))
		svc.defaultView = defaultViewStatus
		mux := newTestMux(t, svc)

		root := get(mux, "/")
		require.Equal(t, http.StatusOK, root.Code, root.Body.String())
		require.Contains(t, root.Body.String(), meta)
		require.NotContains(t, get(mux, "/swagger").Body.String(), "swagger-default-view", "the API navigator keeps its own page")
	})

	t.Run("a pod's directory opens on the status, and / lists the pods", func(t *testing.T) {
		port, _ := startPods(t, "127.0.0.1", "127.0.0.2")
		svc := createTestService(t, newTestCfg(t))
		svc.routerProxy = newTestPodProxy(t, port, "127.0.0.1", "127.0.0.2")
		mux := svc.routerProxy.withPods(newTestMux(t, svc))

		pods := get(mux, "/")
		require.Equal(t, http.StatusOK, pods.Code, pods.Body.String())
		require.Contains(t, pods.Body.String(), "<h1>Router pods</h1>")
		require.NotContains(t, pods.Body.String(), "swagger-default-view")

		pod := get(mux, "/pods/127.0.0.1/")
		require.Equal(t, http.StatusOK, pod.Code, pod.Body.String())
		require.Contains(t, pod.Body.String(), meta)
		require.Equal(t, http.StatusOK, get(mux, "/pods").Code)
	})

	t.Run("an unknown default_view stops the service from starting", func(t *testing.T) {
		cfg := newTestCfg(t)
		_, err := cfg.Raw.Section(routerProxySection).NewKey("default_view", "dashboards")
		require.NoError(t, err)
		require.Error(t, createTestService(t, cfg).start(t.Context()))
	})
}
