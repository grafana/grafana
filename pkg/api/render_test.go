package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/models"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/rendering"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/web"
)

func TestRenderHandler(t *testing.T) {
	file := filepath.Join(t.TempDir(), "render")
	require.NoError(t, os.WriteFile(file, []byte("rendered"), 0600))

	cfg := setting.NewCfg()
	cfg.RendererDefaultImageWidth = 1200
	cfg.RendererDefaultImageHeight = 600
	cfg.RendererDefaultImageScale = 1.5

	for _, tc := range []struct {
		name          string
		query         string
		format        rendering.RenderType
		width, height int
		scale         float64
		timeout       time.Duration
		theme         models.Theme
		timezone      string
	}{
		{
			name:    "configured defaults",
			format:  rendering.RenderPNG,
			width:   1200,
			height:  600,
			scale:   1.5,
			timeout: time.Minute,
			theme:   models.ThemeDark,
		},
		{
			name:     "first values win and the raw query is preserved",
			query:    "encoding=pdf&encoding=png&width=900&width=0&height=-1&scale=2&timeout=10&theme=light&theme=dark&tz=UTC%2B03&var-x=a&var-x=b",
			format:   rendering.RenderPDF,
			width:    900,
			height:   -1,
			scale:    2,
			timeout:  10 * time.Second,
			theme:    models.ThemeLight,
			timezone: "UTC+03",
		},
		{
			name:   "CSV falls back to PNG and invalid dimensions use defaults",
			query:  "encoding=csv&width=bad&height=0&scale=bad&timeout=0",
			format: rendering.RenderPNG,
			width:  1200,
			height: 600,
			scale:  1.5,
			theme:  models.ThemeDark,
		},
		{
			name:    "negative numbers pass through and unknown encoding uses PNG",
			query:   "encoding=other&width=-2&height=-3&scale=-1&timeout=-5",
			format:  rendering.RenderPNG,
			width:   -2,
			height:  -3,
			scale:   -1,
			timeout: -5 * time.Second,
			theme:   models.ThemeDark,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, resp := newTestContext(t, http.MethodGet, "/render/d/uid?"+tc.query, map[string]string{"*": "d/uid"})
			c.SignedInUser.UserID = 42
			c.Req.Header["Accept-Language"] = []string{"en", "de"}

			service := rendering.NewMockService(gomock.NewController(t))
			service.EXPECT().Render(gomock.Any(), tc.format, rendering.Opts{
				CommonOpts: rendering.CommonOpts{
					AuthOpts:    rendering.AuthOpts{OrgID: 1, UserID: 42},
					TimeoutOpts: rendering.TimeoutOpts{Timeout: tc.timeout},
					Path:        "d/uid?" + tc.query,
					Timezone:    tc.timezone,
					Headers:     http.Header{"Accept-Language": {"en", "de"}},
				},
				ErrorOpts:         rendering.ErrorOpts{ErrorConcurrentLimitReached: tc.format == rendering.RenderPDF},
				Width:             tc.width,
				Height:            tc.height,
				DeviceScaleFactor: tc.scale,
				Theme:             tc.theme,
			}).Return(&rendering.RenderResult{FilePath: file}, nil)

			hs := &HTTPServer{Cfg: cfg, RenderService: service}
			hs.RenderHandler(c)
			require.Equal(t, http.StatusOK, resp.Code)
			if tc.format == rendering.RenderPDF {
				require.Equal(t, "application/pdf", resp.Header().Get("Content-Type"))
			} else {
				require.Equal(t, "image/png", resp.Header().Get("Content-Type"))
			}
		})
	}
}

func TestRenderHandlerInvalidQuery(t *testing.T) {
	hs := &HTTPServer{Cfg: &setting.Cfg{ErrTemplateName: "error"}}
	mux := web.New()
	mux.UseMiddleware(web.Renderer("../../public/views", "[[", "]]"))
	mux.Get("/render/*", func(c *web.Context) {
		hs.RenderHandler(&contextmodel.ReqContext{Context: c, Logger: log.New("test")})
	})

	const invalid = "Render parameters error"
	const invalidTheme = invalid + ": theme can only be light or dark"
	for _, tc := range []struct {
		query string
		title string
	}{
		{"var-x=%zz", invalid},
		{"timeout=", invalid},
		{"timeout=1.5", invalid},
		{"timeout=99999999999999999999999", invalid},
		{"timeout=bad&theme=blue", invalid},
		{"theme=", invalidTheme},
		{"theme=blue", invalidTheme},
	} {
		t.Run(tc.query, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/render/d/uid?"+tc.query, nil)
			resp := httptest.NewRecorder()
			mux.ServeHTTP(resp, req)

			require.Equal(t, http.StatusBadRequest, resp.Code)
			require.Contains(t, resp.Body.String(), ">"+tc.title+"<")
		})
	}
}
