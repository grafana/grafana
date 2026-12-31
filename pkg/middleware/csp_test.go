package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/contexthandler/ctxkey"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/setting"
)

func TestReplacePolicyVariables(t *testing.T) {
	t.Run("replaces $NONCE", func(t *testing.T) {
		result := ReplacePolicyVariables("script-src $NONCE", "https://grafana.example.com", CSPHostLists{}, "abc123")
		assert.Equal(t, "script-src 'nonce-abc123'", result)
	})

	t.Run("replaces $ROOT_PATH", func(t *testing.T) {
		result := ReplacePolicyVariables("connect-src ws://$ROOT_PATH", "https://grafana.example.com/", CSPHostLists{}, "abc123")
		assert.Equal(t, "connect-src ws://grafana.example.com/", result)
	})

	t.Run("replaces $ALLOW_EMBEDDING_HOSTS with 'none' when empty", func(t *testing.T) {
		result := ReplacePolicyVariables("frame-ancestors $ALLOW_EMBEDDING_HOSTS", "https://grafana.example.com", CSPHostLists{}, "abc123")
		assert.Equal(t, "frame-ancestors 'none'", result)
	})

	t.Run("replaces $ALLOW_EMBEDDING_HOSTS with host list", func(t *testing.T) {
		hosts := CSPHostLists{FrameAncestorHosts: []string{"wiki.example.com", "foo.example.com"}}
		result := ReplacePolicyVariables("frame-ancestors $ALLOW_EMBEDDING_HOSTS", "https://grafana.example.com", hosts, "abc123")
		assert.Equal(t, "frame-ancestors wiki.example.com foo.example.com", result)
	})

	t.Run("replaces $FORM_ACTION_ADDITIONAL_HOSTS with empty string when no hosts configured", func(t *testing.T) {
		result := ReplacePolicyVariables("form-action 'self' $FORM_ACTION_ADDITIONAL_HOSTS", "https://grafana.example.com", CSPHostLists{}, "abc123")
		assert.Equal(t, "form-action 'self' ", result)
	})

	t.Run("replaces $FORM_ACTION_ADDITIONAL_HOSTS with additional hosts", func(t *testing.T) {
		hosts := CSPHostLists{FormActionAdditionalHosts: []string{"login.example.com", "auth.example.com"}}
		result := ReplacePolicyVariables("form-action 'self' $FORM_ACTION_ADDITIONAL_HOSTS", "https://grafana.example.com", hosts, "abc123")
		assert.Equal(t, "form-action 'self' login.example.com auth.example.com", result)
	})

	t.Run("replaces $FORM_ACTION_ADDITIONAL_HOSTS with wildcard", func(t *testing.T) {
		hosts := CSPHostLists{FormActionAdditionalHosts: []string{"*"}}
		result := ReplacePolicyVariables("form-action 'self' $FORM_ACTION_ADDITIONAL_HOSTS", "https://grafana.example.com", hosts, "abc123")
		assert.Equal(t, "form-action 'self' *", result)
	})

	t.Run("replaces both $ALLOW_EMBEDDING_HOSTS and $FORM_ACTION_ADDITIONAL_HOSTS in same template", func(t *testing.T) {
		hosts := CSPHostLists{
			FrameAncestorHosts:        []string{"embed.example.com"},
			FormActionAdditionalHosts: []string{"login.example.com"},
		}
		template := "frame-ancestors $ALLOW_EMBEDDING_HOSTS; form-action 'self' $FORM_ACTION_ADDITIONAL_HOSTS"
		result := ReplacePolicyVariables(template, "https://grafana.example.com", hosts, "abc123")
		assert.Equal(t, "frame-ancestors embed.example.com; form-action 'self' login.example.com", result)
	})

	t.Run("replaces all variables in a full CSP template", func(t *testing.T) {
		hosts := CSPHostLists{
			FrameAncestorHosts:        []string{"embed.example.com"},
			FormActionAdditionalHosts: []string{"login.example.com"},
		}
		template := "script-src 'self' $NONCE; connect-src ws://$ROOT_PATH; frame-ancestors $ALLOW_EMBEDDING_HOSTS; form-action 'self' $FORM_ACTION_ADDITIONAL_HOSTS"
		result := ReplacePolicyVariables(template, "https://grafana.example.com/", hosts, "testnonce")
		assert.Equal(t, "script-src 'self' 'nonce-testnonce'; connect-src ws://grafana.example.com/; frame-ancestors embed.example.com; form-action 'self' login.example.com", result)
	})
}

func TestContentSecurityPolicyMiddleware(t *testing.T) {
	t.Run("passes AllowEmbeddingHosts to CSP and CSP-Report-Only headers", func(t *testing.T) {
		cfg := setting.NewCfg()
		cfg.AppURL = "https://grafana.example.com/"
		cfg.CSPEnabled = true
		cfg.CSPTemplate = "frame-ancestors $ALLOW_EMBEDDING_HOSTS; form-action 'self' $FORM_ACTION_ADDITIONAL_HOSTS"
		cfg.CSPReportOnlyEnabled = true
		cfg.CSPReportOnlyTemplate = "frame-ancestors $ALLOW_EMBEDDING_HOSTS"
		cfg.AllowEmbeddingHosts = []string{"portal.example.com", "wiki.example.com"}
		cfg.FormActionAdditionalHosts = []string{"login.example.com"}

		mw := ContentSecurityPolicy(cfg, log.NewNopLogger())
		handler := mw(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
			rw.WriteHeader(http.StatusOK)
		}))

		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req = req.WithContext(context.WithValue(req.Context(), ctxkey.Key{}, &contextmodel.ReqContext{}))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		assert.Equal(t, "frame-ancestors portal.example.com wiki.example.com; form-action 'self' login.example.com", rec.Header().Get("Content-Security-Policy"))
		assert.Equal(t, "frame-ancestors portal.example.com wiki.example.com", rec.Header().Get("Content-Security-Policy-Report-Only"))
	})

	t.Run("defaults $ALLOW_EMBEDDING_HOSTS to 'none' when AllowEmbeddingHosts is empty", func(t *testing.T) {
		cfg := setting.NewCfg()
		cfg.AppURL = "https://grafana.example.com/"
		cfg.CSPEnabled = true
		cfg.CSPTemplate = "frame-ancestors $ALLOW_EMBEDDING_HOSTS"

		mw := ContentSecurityPolicy(cfg, log.NewNopLogger())
		handler := mw(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
			rw.WriteHeader(http.StatusOK)
		}))

		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req = req.WithContext(context.WithValue(req.Context(), ctxkey.Key{}, &contextmodel.ReqContext{}))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		assert.Equal(t, "frame-ancestors 'none'", rec.Header().Get("Content-Security-Policy"))
	})
}
