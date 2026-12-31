package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/log"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/web"
)

func TestValidateHostHeader(t *testing.T) {
	cfg := &setting.Cfg{Domain: "stack.example.com", AppURL: "https://stack.example.com/"}
	for _, tc := range []struct {
		name, host, remote string
		wantRedirect       bool
	}{
		{name: "the domain", host: "stack.example.com", remote: "10.0.0.7:5555"},
		{name: "another host", host: "other.example.com", remote: "10.0.0.7:5555", wantRedirect: true},
		{name: "a plugin on this host, by IP", host: "127.0.0.1:3000", remote: "127.0.0.1:41234"},
		{name: "a plugin on this host, by name", host: "localhost:3000", remote: "[::1]:41234"},
		{name: "loopback host from another peer", host: "127.0.0.1:3000", remote: "10.0.0.7:5555", wantRedirect: true},
		{name: "another host from a loopback peer", host: "other.example.com", remote: "127.0.0.1:41234", wantRedirect: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/apis/example/v0alpha1", nil)
			req.Host, req.RemoteAddr = tc.host, tc.remote
			rec := httptest.NewRecorder()
			c := &contextmodel.ReqContext{Context: &web.Context{Req: req, Resp: web.NewResponseWriter(http.MethodGet, rec)}, Logger: log.NewNopLogger()}
			ValidateHostHeader(cfg).(func(*contextmodel.ReqContext))(c)
			if tc.wantRedirect {
				require.Equal(t, http.StatusMovedPermanently, rec.Code)
			} else {
				require.Equal(t, http.StatusOK, rec.Code, "the request goes on")
			}
		})
	}
}
