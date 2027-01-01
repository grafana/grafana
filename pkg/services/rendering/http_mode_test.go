package rendering

import (
	"maps"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/setting"
)

func TestImageRendererURLFormats(t *testing.T) {
	rs := &RenderingService{
		Cfg:                 &setting.Cfg{RendererServerUrl: "https://renderer.example/render"},
		rendererCallbackURL: "https://stack.example/grafana/",
		domain:              "stack.example",
	}
	opts := Opts{
		CommonOpts: CommonOpts{
			AuthOpts:    AuthOpts{OrgID: 2},
			TimeoutOpts: TimeoutOpts{Timeout: 45500 * time.Millisecond},
			Path:        "d/a%2Fb?var-x=a&var-x=b",
			Timezone:    "UTC+03:00",
		},
		Width:             900,
		Height:            -1,
		DeviceScaleFactor: 1.25,
	}

	for _, tc := range []struct {
		format RenderType
		path   string
		extra  url.Values
	}{
		{RenderPNG, "/render", url.Values{"width": {"900"}, "height": {"-1"}, "deviceScaleFactor": {"1.250000"}}},
		{RenderPDF, "/render", url.Values{"deviceScaleFactor": {"1.250000"}}},
		{RenderCSV, "/render/csv", url.Values{}},
	} {
		t.Run(string(tc.format), func(t *testing.T) {
			got, err := rs.generateImageRendererURL(tc.format, opts, "key+&")
			require.NoError(t, err)
			require.Equal(t, tc.path, got.Path)

			want := url.Values{
				"url":       {"https://stack.example/grafana/d/a%2Fb?orgId=2&var-x=a&var-x=b&render=1"},
				"renderKey": {"key+&"},
				"domain":    {"stack.example"},
				"timezone":  {"UTC-03:00"},
				"encoding":  {string(tc.format)},
				"timeout":   {"45"},
			}
			maps.Copy(want, tc.extra)
			require.Equal(t, want, got.Query())
		})
	}
}

func TestBuildImageRendererURL(t *testing.T) {
	const callback = "https://stack.example/d/dashboard?orgId=1&render=1"
	got, err := BuildImageRendererURL("https://renderer.example/render?region=eu", callback, "stack.example", RenderPDF, Opts{})
	require.NoError(t, err)
	require.Equal(t, "eu", got.Query().Get("region"))
	require.Equal(t, callback, got.Query().Get("url"))
	require.False(t, got.Query().Has("renderKey"))
}

func TestRequestTimeout(t *testing.T) {
	for _, tc := range []struct {
		name       string
		multiplier time.Duration
		want       time.Duration
	}{
		{"default", 0, 90 * time.Second},
		{"explicit", 3, 135 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := TimeoutOpts{Timeout: 45 * time.Second, RequestTimeoutMultiplier: tc.multiplier}
			require.Equal(t, tc.want, opts.RequestTimeout())
		})
	}
}

func TestImageRendererURLInvalidEndpoint(t *testing.T) {
	rs := &RenderingService{Cfg: &setting.Cfg{RendererServerUrl: "https://renderer.example/%zz"}}
	opts := Opts{CommonOpts: CommonOpts{Path: "d/%xx"}}

	_, err := rs.generateImageRendererURL(RenderPNG, opts, "")
	var parseErr *url.Error
	require.ErrorAs(t, err, &parseErr)
	require.Equal(t, rs.Cfg.RendererServerUrl, parseErr.URL)
}
