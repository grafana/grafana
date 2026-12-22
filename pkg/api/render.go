package api

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/rendering"
	"github.com/grafana/grafana/pkg/web"
)

func (hs *HTTPServer) RenderHandler(c *contextmodel.ReqContext) {
	query, err := url.ParseQuery(c.Req.URL.RawQuery)
	if err != nil {
		c.Handle(hs.Cfg, http.StatusBadRequest, "Render parameters error", err)
		return
	}

	opts, err := rendering.ParseRenderQuery(query, hs.Cfg)
	if err != nil {
		title := "Render parameters error"
		if errors.Is(err, rendering.ErrInvalidTheme) {
			title += ": " + rendering.ErrInvalidTheme.Error()
		}

		c.Handle(hs.Cfg, http.StatusBadRequest, title, err)
		return
	}

	headers := http.Header{}
	acceptLanguageHeader := c.Req.Header.Values("Accept-Language")
	if len(acceptLanguageHeader) > 0 {
		headers["Accept-Language"] = acceptLanguageHeader
	}

	userID, err := identity.UserIdentifier(c.GetID())
	if err != nil {
		hs.log.Debug("Failed to parse user id", "err", err)
	}

	opts.AuthOpts = rendering.AuthOpts{
		OrgID:   c.GetOrgID(),
		UserID:  userID,
		OrgRole: c.GetOrgRole(),
	}
	opts.Path = web.Params(c.Req)["*"] + "?" + c.Req.URL.RawQuery
	opts.ConcurrentLimit = hs.Cfg.RendererConcurrentRequestLimit
	opts.Headers = headers

	renderType := rendering.RenderPNG
	if query.Get("encoding") == string(rendering.RenderPDF) {
		renderType = rendering.RenderPDF
		// The limit placeholder is a PNG, which must not be served as a PDF.
		opts.ErrorConcurrentLimitReached = true
	}

	result, err := hs.RenderService.Render(c.Req.Context(), renderType, opts)
	if err != nil {
		if errors.Is(err, rendering.ErrTooManyRequests) {
			c.JsonApiErr(http.StatusTooManyRequests, "Too many rendering requests", err)
			return
		}

		if errors.Is(err, rendering.ErrConcurrentLimitReached) {
			c.JsonApiErr(http.StatusTooManyRequests, "Too many rendering requests", err)
			return
		}

		if errors.Is(err, rendering.ErrTimeout) {
			c.Handle(hs.Cfg, http.StatusInternalServerError, err.Error(), err)
			return
		}

		c.Handle(hs.Cfg, http.StatusInternalServerError, "Rendering failed.", err)
		return
	}

	if renderType == rendering.RenderPDF {
		c.Resp.Header().Set("Content-Type", "application/pdf")
	} else {
		c.Resp.Header().Set("Content-Type", "image/png")
	}

	c.Resp.Header().Set("Cache-Control", "private")
	http.ServeFile(c.Resp, c.Req, result.FilePath)
}
