package rendering

import (
	"math"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/setting"
)

func TestParseRenderQueryScale(t *testing.T) {
	cfg := setting.NewCfg()
	cfg.RendererDefaultImageScale = 1.5

	for _, tc := range []struct {
		input string
		want  float64
	}{
		{"0", 1.5},
		{"bad", 1.5},
		{"-2", -2},
		{"NaN", math.NaN()},
		{"1e999", math.Inf(1)},
	} {
		t.Run(tc.input, func(t *testing.T) {
			opts, err := ParseRenderQuery(url.Values{"scale": {tc.input}}, cfg)
			require.NoError(t, err)
			if math.IsNaN(tc.want) {
				require.True(t, math.IsNaN(opts.DeviceScaleFactor))
			} else {
				require.Equal(t, tc.want, opts.DeviceScaleFactor)
			}
		})
	}
}
