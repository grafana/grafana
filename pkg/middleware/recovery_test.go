package middleware

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/authn"
	"github.com/grafana/grafana/pkg/services/authn/authntest"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/licensing"
	"github.com/grafana/grafana/pkg/services/user/usertest"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/web"
)

func TestRecoveryMiddleware(t *testing.T) {
	t.Run("Given an API route that panics", func(t *testing.T) {
		apiURL := "/api/whatever"
		recoveryScenario(t, "recovery middleware should return JSON", apiURL, func(t *testing.T, sc *scenarioContext) {
			sc.handlerFunc = panicHandler
			sc.fakeReq("GET", apiURL).exec()
			sc.req.Header.Set("content-type", "application/json")

			assert.Equal(t, 500, sc.resp.Code)
			assert.Equal(t, "Internal Server Error - test error", sc.respJson["message"])
			assert.True(t, strings.HasPrefix(sc.respJson["error"].(string), "Server Error"))
		})
	})

	t.Run("Given a non-API route that panics", func(t *testing.T) {
		apiURL := "/whatever"
		recoveryScenario(t, "recovery middleware should return html", apiURL, func(t *testing.T, sc *scenarioContext) {
			sc.handlerFunc = panicHandler
			sc.fakeReq("GET", apiURL).exec()

			assert.Equal(t, 500, sc.resp.Code)
			assert.Equal(t, "text/html; charset=UTF-8", sc.resp.Header().Get("content-type"))
			assert.Contains(t, sc.resp.Body.String(), "<title>Grafana - Error</title>")
		})
	})
}

func TestRecoveryMiddlewareAbortedResponse(t *testing.T) {
	const firstLine = `{"refId":"A","frameId":"1"}` + "\n"

	for _, tc := range []struct {
		name             string
		http2            bool
		abortPropagation bool
	}{
		{name: "HTTP/1.1 with AbortPropagation", abortPropagation: true},
		{name: "HTTP/2 with AbortPropagation", http2: true, abortPropagation: true},
		{name: "HTTP/1.1 without AbortPropagation"},
		{name: "HTTP/2 without AbortPropagation", http2: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var recorded atomic.Bool
			m := web.New()
			if tc.abortPropagation {
				m.UseMiddleware(AbortPropagation())
			}
			// Records the request after it returns, as the request metrics and the request log do.
			m.UseMiddleware(func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					next.ServeHTTP(w, r)
					recorded.Store(true)
				})
			})
			m.UseMiddleware(Recovery(setting.NewCfg(), &licensing.OSSLicensingService{}))
			m.Get("/stream", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/jsonl")
				_, _ = io.WriteString(w, firstLine)
				w.(http.Flusher).Flush()
				panic(http.ErrAbortHandler)
			})

			srv := httptest.NewUnstartedServer(m)
			srv.EnableHTTP2 = tc.http2
			if tc.http2 {
				srv.StartTLS()
			} else {
				srv.Start()
			}
			t.Cleanup(srv.Close)

			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/stream", nil)
			require.NoError(t, err)
			resp, err := srv.Client().Do(req)
			require.NoError(t, err)
			defer func() { _ = resp.Body.Close() }()

			wantProto := 1
			if tc.http2 {
				wantProto = 2
			}
			require.Equal(t, wantProto, resp.ProtoMajor)
			require.Equal(t, http.StatusOK, resp.StatusCode)
			body, err := io.ReadAll(resp.Body)
			require.Error(t, err, "an aborted response must not end with a clean EOF")
			require.Equal(t, firstLine, string(body))
			require.Equal(t, tc.abortPropagation, recorded.Load())
		})
	}
}

func TestErrorTemplateRendersFromReqContextHandle(t *testing.T) {
	recoveryScenario(t, "error template should render from ReqContext.Handle", "/error", func(t *testing.T, sc *scenarioContext) {
		sc.handlerFunc = func(c *contextmodel.ReqContext) {
			c.Handle(sc.cfg, http.StatusBadRequest, "intentional error-page test", errors.New("intentional error-page test"))
		}
		sc.fakeReq("GET", "/error").exec()

		assert.Equal(t, http.StatusBadRequest, sc.resp.Code)
		assert.Equal(t, "text/html; charset=UTF-8", sc.resp.Header().Get("content-type"))
		assert.Contains(t, sc.resp.Body.String(), "</html>")
	})
}

func panicHandler(c *contextmodel.ReqContext) {
	panic("Handler has panicked")
}

func recoveryScenario(t *testing.T, desc string, url string, fn scenarioFunc) {
	t.Run(desc, func(t *testing.T) {
		cfg := setting.NewCfg()
		cfg.ErrTemplateName = "error"
		cfg.UserFacingDefaultError = "test error"
		sc := &scenarioContext{
			t:   t,
			url: url,
			cfg: cfg,
		}

		viewsPath, err := filepath.Abs("../../public/views")
		require.NoError(t, err)

		sc.m = web.New()
		sc.m.UseMiddleware(Recovery(cfg, &licensing.OSSLicensingService{}))

		sc.m.Use(AddDefaultResponseHeaders(cfg))
		sc.m.UseMiddleware(web.Renderer(viewsPath, "[[", "]]"))

		contextHandler := getContextHandler(t, setting.NewCfg(), &authntest.FakeService{ExpectedIdentity: &authn.Identity{}})
		sc.m.Use(contextHandler.Middleware)
		// mock out gc goroutine
		sc.m.Use(OrgRedirect(cfg, usertest.NewUserServiceFake()))

		sc.defaultHandler = func(c *contextmodel.ReqContext) {
			sc.context = c
			if sc.handlerFunc != nil {
				sc.handlerFunc(sc.context)
			}
		}

		sc.m.Get(url, sc.defaultHandler)

		fn(t, sc)
	})
}
