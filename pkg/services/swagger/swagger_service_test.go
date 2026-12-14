package swagger

import (
	"fmt"
	"html"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/grafana/dskit/services"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
	"gopkg.in/ini.v1"

	"github.com/grafana/grafana/pkg/services/contexthandler"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/licensing"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/web"
)

// newTestCfg returns a config pointing at a static root holding a swagger assets
// manifest. Env is Dev because webassets.GetWebAssets caches manifests globally
// for every other environment, which would leak between tests.
func newTestCfg(tb testing.TB) *setting.Cfg {
	tb.Helper()

	publicDir := tb.TempDir()
	assetsDir := filepath.Join(publicDir, buildDir)
	require.NoError(tb, os.MkdirAll(assetsDir, 0o750))

	manifest := fmt.Sprintf(`{
		"entrypoints": {
			"app": {
				"assets": {
					"js": ["%[1]s/runtime.js", "%[1]s/swagger.js"],
					"css": ["%[1]s/grafana.swagger.css"]
				}
			}
		}
	}`, "public/"+buildDir)
	require.NoError(tb, os.WriteFile(filepath.Join(assetsDir, "assets-manifest.json"), []byte(manifest), 0o600))

	return &setting.Cfg{
		Raw:            ini.Empty(),
		Env:            setting.Dev,
		HTTPPort:       "3000",
		StaticRootPath: publicDir,
	}
}

func createTestService(tb testing.TB, cfg *setting.Cfg) *swaggerService {
	tb.Helper()

	var promRegister prometheus.Registerer = prometheus.NewRegistry()
	promGatherer := promRegister.(*prometheus.Registry)

	return ProvideSwaggerService(cfg, featuremgmt.WithFeatures(), promGatherer, promRegister, &licensing.OSSLicensingService{})
}

func newTestMux(tb testing.TB, service *swaggerService) *web.Mux {
	tb.Helper()

	mux := web.New()
	service.addMiddlewares(mux)
	service.registerRoutes(mux)

	return mux
}

func TestSwaggerService_ServerCreation(t *testing.T) {
	for _, tc := range []struct {
		name string
		host string
		addr string
	}{
		{name: "all interfaces", host: "", addr: ":1234"},
		{name: "hostname", host: "localhost", addr: "localhost:1234"},
		{name: "IPv4", host: "127.0.0.1", addr: "127.0.0.1:1234"},
		{name: "IPv6", host: "::1", addr: "[::1]:1234"},
		{name: "bracketed IPv6", host: "[::1]", addr: "[::1]:1234"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := newTestCfg(t)
			cfg.HTTPPort = "1234"
			cfg.HTTPAddr = tc.host

			service := createTestService(t, cfg)
			server := service.newSwaggerServer(t.Context())

			assert.Equal(t, tc.addr, server.Addr)
			assert.NotNil(t, server.Handler)
		})
	}
}

func TestSwaggerService_Routes(t *testing.T) {
	service := createTestService(t, newTestCfg(t))
	mux := newTestMux(t, service)

	t.Run("should render the swagger page", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/swagger", nil)
		recorder := httptest.NewRecorder()

		mux.ServeHTTP(recorder, req)

		require.Equal(t, http.StatusOK, recorder.Code)
		assert.Equal(t, "text/html; charset=UTF-8", recorder.Header().Get("Content-Type"))

		body := recorder.Body.String()
		assert.Contains(t, body, "<title>Grafana API Reference</title>")
		assert.Contains(t, body, `src="public/build-swagger/swagger.js"`)
		assert.Contains(t, body, `href="public/build-swagger/grafana.swagger.css"`)
	})

	t.Run("should redirect the deprecated /swagger-ui to /swagger", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/swagger-ui", nil))

		assert.Equal(t, http.StatusMovedPermanently, recorder.Code)
		assert.Equal(t, "/swagger", recorder.Header().Get("Location"))
	})

	t.Run("should not serve the removed /openapi3 redirect", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/openapi3", nil))

		assert.Equal(t, http.StatusNotFound, recorder.Code)
	})

	t.Run("should serve the swagger bundle from the static root", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/public/build-swagger/assets-manifest.json", nil)
		recorder := httptest.NewRecorder()

		mux.ServeHTTP(recorder, req)

		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.Contains(t, recorder.Body.String(), "public/build-swagger/swagger.js")
	})

	t.Run("should return health status correctly", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/-/health", nil)
		recorder := httptest.NewRecorder()

		mux.ServeHTTP(recorder, req)

		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.Equal(t, "OK", strings.TrimSpace(recorder.Body.String()))
	})

	t.Run("should return prometheus metrics", func(t *testing.T) {
		testCounter := prometheus.NewCounter(prometheus.CounterOpts{Name: "shrimp_count"})
		require.NoError(t, service.promRegister.Register(testCounter))
		testCounter.Inc()

		req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
		recorder := httptest.NewRecorder()

		mux.ServeHTTP(recorder, req)

		assert.Contains(t, recorder.Body.String(), "\nshrimp_count 1\n")
	})
}

func TestSwaggerService_ResponseHeaders(t *testing.T) {
	cfg := newTestCfg(t)
	cfg.ContentTypeProtectionHeader = true
	cfg.CustomResponseHeaders = map[string]string{"X-Custom": "custom"}
	mux := newTestMux(t, createTestService(t, cfg))

	t.Run("should add the core server's security and custom headers to the page", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/swagger", nil))

		require.Equal(t, http.StatusOK, recorder.Code)
		assert.Equal(t, "deny", recorder.Header().Get("X-Frame-Options"))
		assert.Equal(t, "nosniff", recorder.Header().Get("X-Content-Type-Options"))
		assert.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
		assert.Equal(t, "custom", recorder.Header().Get("X-Custom"))
	})

	t.Run("should allow framing when embedding is enabled", func(t *testing.T) {
		cfg := newTestCfg(t)
		cfg.AllowEmbedding = true
		mux := newTestMux(t, createTestService(t, cfg))

		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/swagger", nil))

		assert.Empty(t, recorder.Header().Get("X-Frame-Options"))
	})

	t.Run("should keep the cache headers on static files", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/public/build-swagger/assets-manifest.json", nil))

		require.Equal(t, http.StatusOK, recorder.Code)
		assert.NotEqual(t, "no-store", recorder.Header().Get("Cache-Control"))
	})
}

func TestSwaggerService_CSP(t *testing.T) {
	t.Run("should set the header and reuse its nonce in the page", func(t *testing.T) {
		cfg := newTestCfg(t)
		cfg.CSPEnabled = true
		cfg.CSPTemplate = "script-src $NONCE;"
		mux := newTestMux(t, createTestService(t, cfg))

		req := httptest.NewRequest(http.MethodGet, "/swagger", nil)
		recorder := httptest.NewRecorder()

		mux.ServeHTTP(recorder, req)

		require.Equal(t, http.StatusOK, recorder.Code)

		header := recorder.Header().Get("Content-Security-Policy")
		require.Regexp(t, `^script-src 'nonce-[^']+';$`, header)

		nonce := strings.TrimSuffix(strings.TrimPrefix(header, "script-src 'nonce-"), "';")

		// Nonces are base64, so the rendered attributes may contain character
		// references (html/template escapes "+" and "'"). Compare decoded text.
		body := html.UnescapeString(recorder.Body.String())
		assert.Contains(t, body, fmt.Sprintf(`nonce="%s"`, nonce))
		// Dev builds also inline the policy so it survives proxies that strip the header.
		assert.Contains(t, body, fmt.Sprintf(`content="script-src 'nonce-%s';"`, nonce))
	})

	t.Run("should not emit a policy when CSP is disabled", func(t *testing.T) {
		mux := newTestMux(t, createTestService(t, newTestCfg(t)))

		req := httptest.NewRequest(http.MethodGet, "/swagger", nil)
		recorder := httptest.NewRecorder()

		mux.ServeHTTP(recorder, req)

		require.Equal(t, http.StatusOK, recorder.Code)
		assert.Empty(t, recorder.Header().Get("Content-Security-Policy"))

		body := recorder.Body.String()
		assert.NotContains(t, body, "Content-Security-Policy")
		// The core HTTPServer only generates a nonce when CSP is on, so the page
		// this service renders must match it rather than inventing one.
		assert.Contains(t, body, `nonce=""`)
	})
}

func TestSwaggerService_Recovery(t *testing.T) {
	service := createTestService(t, newTestCfg(t))

	mux := web.New()
	service.addMiddlewares(mux)
	mux.Get("/boom", func(http.ResponseWriter, *http.Request) { panic("boom") })

	req := httptest.NewRequest(http.MethodGet, "/boom", nil)
	recorder := httptest.NewRecorder()

	// middleware.Recovery renders through the template set web.Renderer installs,
	// which this service has none of, so a panic must be handled locally instead.
	assert.NotPanics(t, func() { mux.ServeHTTP(recorder, req) })
	assert.Equal(t, http.StatusInternalServerError, recorder.Code)
}

func TestSwaggerService_RecoveryAfterWrite(t *testing.T) {
	service := createTestService(t, newTestCfg(t))

	mux := web.New()
	service.addMiddlewares(mux)
	mux.Get("/partial", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("partial"))
		panic("boom")
	})

	recorder := httptest.NewRecorder()

	assert.NotPanics(t, func() { mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/partial", nil)) })
	// The response was already started, so it is left as is rather than
	// having an error appended to it.
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, "partial", recorder.Body.String())
}

// freePort returns a port that was free a moment ago. The service only takes an
// address, not a listener, so the port has to be picked up front.
func freePort(t *testing.T) string {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	_, port, err := net.SplitHostPort(l.Addr().String())
	require.NoError(t, err)
	require.NoError(t, l.Close())

	return port
}

func TestSwaggerService_Lifecycle(t *testing.T) {
	t.Run("should serve requests while running and stop cleanly", func(t *testing.T) {
		cfg := newTestCfg(t)
		cfg.HTTPAddr = "127.0.0.1"
		cfg.HTTPPort = freePort(t)
		service := createTestService(t, cfg)

		require.NoError(t, services.StartAndAwaitRunning(t.Context(), service))

		url := "http://" + net.JoinHostPort(cfg.HTTPAddr, cfg.HTTPPort) + "/-/health"
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			resp, err := http.Get(url) //nolint:gosec // test URL built from a local address
			if !assert.NoError(c, err) {
				return
			}
			defer func() { _ = resp.Body.Close() }()
			assert.Equal(c, http.StatusOK, resp.StatusCode)
		}, 5*time.Second, 10*time.Millisecond)

		require.NoError(t, services.StopAndAwaitTerminated(t.Context(), service))
		assert.Equal(t, services.Terminated, service.State())
	})

	t.Run("should fail when the port is already in use", func(t *testing.T) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		t.Cleanup(func() { _ = l.Close() })

		cfg := newTestCfg(t)
		cfg.HTTPAddr, cfg.HTTPPort, err = net.SplitHostPort(l.Addr().String())
		require.NoError(t, err)
		service := createTestService(t, cfg)

		// The expected bind failure can move the service past Running before a waiter observes it.
		require.NoError(t, service.StartAsync(t.Context()))

		err = service.AwaitTerminated(t.Context())
		require.Error(t, err)
		assert.Equal(t, services.Failed, service.State())
		assert.ErrorContains(t, service.FailureCase(), "address already in use")
	})
}

func TestSwaggerService_ContextMiddleware(t *testing.T) {
	service := createTestService(t, newTestCfg(t))

	var reqCtx *contextmodel.ReqContext
	handler := service.contextMiddleware()(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		reqCtx = contexthandler.FromContext(r.Context())
	}))

	t.Run("should attach an anonymous ReqContext", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/swagger", nil))

		require.NotNil(t, reqCtx)
		assert.NotNil(t, reqCtx.SignedInUser)
		assert.Empty(t, recorder.Header().Get("Trace-ID"))
	})

	t.Run("should expose the trace ID of the request span", func(t *testing.T) {
		traceID := trace.TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
		spanCtx := trace.NewSpanContext(trace.SpanContextConfig{
			TraceID:    traceID,
			SpanID:     trace.SpanID{1, 2, 3, 4, 5, 6, 7, 8},
			TraceFlags: trace.FlagsSampled,
		})
		req := httptest.NewRequest(http.MethodGet, "/swagger", nil)
		req = req.WithContext(trace.ContextWithSpanContext(req.Context(), spanCtx))

		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)

		assert.Equal(t, traceID.String(), recorder.Header().Get("Trace-ID"))
	})
}
