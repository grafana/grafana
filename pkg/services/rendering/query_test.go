package rendering

import (
	"math"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/setting"
)

func TestParseRenderQueryDimensions(t *testing.T) {
	cfg := setting.NewCfg()
	cfg.RendererDefaultImageWidth = 1200
	cfg.RendererDefaultImageHeight = 600

	for _, tc := range []struct {
		query         string
		width, height int
	}{
		{"width=5120&height=-1&fullPageImage=false", 5120, -1},
		{"width=1440&height=4096", 1440, 4096},
		{"width=0&height=invalid", 1200, 600},
		{"width=-1&height=-2&fullPageImage=true", -1, -2},
		{"width=9223372036854775808&height=9223372036854775808", math.MaxInt, math.MaxInt},
	} {
		t.Run(tc.query, func(t *testing.T) {
			q, err := url.ParseQuery(tc.query)
			require.NoError(t, err)

			opts, err := ParseRenderQuery(q, cfg)
			require.NoError(t, err)
			require.Equal(t, tc.width, opts.Width)
			require.Equal(t, tc.height, opts.Height)
		})
	}
}

func TestParseRenderQueryTimeoutOverflow(t *testing.T) {
	// The handler accepts integer seconds even when converting to nanoseconds overflows.
	q := url.Values{"timeout": {"36028797018963969"}} // 2^55 + 1 seconds
	opts, err := ParseRenderQuery(q, setting.NewCfg())
	if strconv.IntSize == 32 {
		require.ErrorIs(t, err, strconv.ErrRange)
		return
	}

	require.NoError(t, err)
	require.Equal(t, time.Second, opts.Timeout)
}

func TestParseRenderQueryScale(t *testing.T) {
	for _, tc := range []struct {
		input      string
		configured float64
		want       float64
	}{
		{"", 1.5, 1.5},
		{"0", 1.5, 1.5},
		{"bad", 1.5, 1.5},
		{"-2", 1.5, -2},
		{"4.1", 1.5, 4.1},
		{"NaN", 1.5, 1},
		{"+Inf", 1.5, 1},
		{"-Inf", 1.5, 1},
		{"1e999", 1.5, 1},
		{"", 0, 1},
		{"invalid", math.NaN(), 1},
	} {
		t.Run("scale="+tc.input, func(t *testing.T) {
			cfg := setting.NewCfg()
			cfg.RendererDefaultImageScale = tc.configured

			opts, err := ParseRenderQuery(url.Values{"scale": {tc.input}}, cfg)
			require.NoError(t, err)
			require.Equal(t, tc.want, opts.DeviceScaleFactor)
		})
	}
}
