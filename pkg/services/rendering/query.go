package rendering

import (
	"cmp"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/grafana/grafana/pkg/models"
	"github.com/grafana/grafana/pkg/setting"
)

const DefaultRenderTimeout = time.Minute

var ErrInvalidTheme = errors.New("theme can only be light or dark")

// ParseRenderQuery applies the image defaults and validates the timeout and theme.
// The caller selects the output format and supplies the path, headers and identity.
func ParseRenderQuery(q url.Values, cfg *setting.Cfg) (Opts, error) {
	// Match web.Context.QueryInt and QueryFloat64, including range errors.
	width, _ := strconv.Atoi(q.Get("width"))
	height, _ := strconv.Atoi(q.Get("height"))
	scale, _ := strconv.ParseFloat(q.Get("scale"), 64)

	timeout := DefaultRenderTimeout
	if q.Has("timeout") {
		seconds, err := strconv.Atoi(q.Get("timeout"))
		if err != nil {
			return Opts{}, fmt.Errorf("cannot parse timeout as int: %w", err)
		}

		timeout = time.Duration(seconds) * time.Second
	}

	theme := models.ThemeDark
	if q.Has("theme") {
		var err error
		theme, err = models.ParseTheme(q.Get("theme"))
		if err != nil {
			return Opts{}, fmt.Errorf("%w: %w", ErrInvalidTheme, err)
		}
	}

	return Opts{
		CommonOpts: CommonOpts{
			TimeoutOpts: TimeoutOpts{Timeout: timeout},
			Timezone:    q.Get("tz"),
		},
		Width:             cmp.Or(width, cfg.RendererDefaultImageWidth),
		Height:            cmp.Or(height, cfg.RendererDefaultImageHeight),
		DeviceScaleFactor: normalizeScale(cmp.Or(scale, cfg.RendererDefaultImageScale)),
		Theme:             theme,
	}, nil
}
