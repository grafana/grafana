package rendering

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/models"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
)

func TestGetUrl(t *testing.T) {
	path := "render/d-solo/5SdHCadmz/panel-tests-graph?orgId=1&from=1587390211965&to=1587393811965&panelId=5&width=1000&height=500&tz=Europe%2FStockholm"
	cfg := setting.NewCfg()
	rs := &RenderingService{
		Cfg: cfg,
	}

	t.Run("When renderer and callback url configured should return callback url plus path", func(t *testing.T) {
		rs.Cfg.RendererServerUrl = "http://localhost:8081/render"
		rs.rendererCallbackURL = "http://public-grafana.com/"
		url := rs.getGrafanaCallbackURL(path)
		require.Equal(t, rs.rendererCallbackURL+path+"&render=1", url)
	})

	t.Run("When callback url is configured and https should return domain of callback url plus path", func(t *testing.T) {
		rs.rendererCallbackURL = "https://public-grafana.com/"
		url := rs.getGrafanaCallbackURL(path)
		require.Equal(t, rs.rendererCallbackURL+path+"&render=1", url)
	})

	t.Run("When renderer url not configured", func(t *testing.T) {
		rs.Cfg.RendererServerUrl = ""
		rs.rendererCallbackURL = ""
		rs.domain = "localhost"
		rs.Cfg.HTTPPort = "3000"

		t.Run("And protocol HTTP configured should return expected path", func(t *testing.T) {
			rs.Cfg.ServeFromSubPath = false
			rs.Cfg.AppSubURL = ""
			rs.Cfg.Protocol = setting.HTTPScheme
			url := rs.getGrafanaCallbackURL(path)
			require.Equal(t, "http://localhost:3000/"+path+"&render=1", url)

			t.Run("And serve from sub path should return expected path", func(t *testing.T) {
				rs.Cfg.ServeFromSubPath = true
				rs.Cfg.AppSubURL = "/grafana"
				url := rs.getGrafanaCallbackURL(path)
				require.Equal(t, "http://localhost:3000/grafana/"+path+"&render=1", url)
			})
		})

		t.Run("And protocol HTTPS configured should return expected path", func(t *testing.T) {
			rs.Cfg.ServeFromSubPath = false
			rs.Cfg.AppSubURL = ""
			rs.Cfg.Protocol = setting.HTTPSScheme
			url := rs.getGrafanaCallbackURL(path)
			require.Equal(t, "https://localhost:3000/"+path+"&render=1", url)
		})

		t.Run("And protocol HTTP2 configured should return expected path", func(t *testing.T) {
			rs.Cfg.ServeFromSubPath = false
			rs.Cfg.AppSubURL = ""
			rs.Cfg.Protocol = setting.HTTP2Scheme
			url := rs.getGrafanaCallbackURL(path)
			require.Equal(t, "https://localhost:3000/"+path+"&render=1", url)
		})
	})
}

func TestGenerateImageRendererURL_CallbackOrg(t *testing.T) {
	for _, renderType := range []RenderType{RenderPNG, RenderPDF, RenderCSV} {
		for _, path := range []string{"d/dashboard", "d/dashboard?kiosk", "d/dashboard?orgId=1&orgId=2&kiosk"} {
			t.Run(string(renderType)+"/"+path, func(t *testing.T) {
				rs := &RenderingService{
					Cfg:                 &setting.Cfg{RendererServerUrl: "http://renderer.example/render"},
					rendererCallbackURL: "http://grafana.example/",
				}
				opts := Opts{CommonOpts: CommonOpts{AuthOpts: AuthOpts{OrgID: 3}, Path: path}}
				rendererURL, err := rs.generateImageRendererURL(renderType, opts, "render-key")
				require.NoError(t, err)
				callbackURL, err := url.Parse(rendererURL.Query().Get("url"))
				require.NoError(t, err)
				require.Equal(t, "/d/dashboard", callbackURL.Path)
				require.Equal(t, []string{"3"}, callbackURL.Query()["orgId"])
				require.Equal(t, "1", callbackURL.Query().Get("render"))
			})
		}
	}
}

func TestGenerateImageRendererURL_Timezone(t *testing.T) {
	rs := &RenderingService{
		Cfg:                 &setting.Cfg{RendererServerUrl: "http://renderer.example/render"},
		rendererCallbackURL: "http://grafana.example/",
	}

	for input, want := range map[string]string{
		"":                  "",
		"America/Sao_Paulo": "America/Sao_Paulo",
		"Etc/GMT+3":         "Etc/GMT+3",
		"UTC+03:30":         "UTC-03:30",
		"UTC-3":             "UTC+3",
		"UTC+0530":          "UTC-0530",
		"UTC-04:60":         "UTC+04:60",
		"UTC+invalid":       "UTC-invalid",
		"Local":             "Local",
		"Unknown":           "Unknown",
	} {
		t.Run(input, func(t *testing.T) {
			opts, err := ParseRenderQuery(url.Values{"tz": {input}}, rs.Cfg)
			require.NoError(t, err)
			opts.Path = "d/uid"

			rendererURL, err := rs.generateImageRendererURL(RenderPNG, opts, "render-key")
			require.NoError(t, err)
			require.Equal(t, []string{want}, rendererURL.Query()["timezone"])
		})
	}
}

func TestRenderErrorImage(t *testing.T) {
	path, err := filepath.Abs("../../../")
	require.NoError(t, err)

	rs := RenderingService{
		Cfg: &setting.Cfg{
			HomePath: path,
		},
	}
	t.Run("No theme set returns error image with dark theme", func(t *testing.T) {
		result, err := rs.RenderErrorImage("", nil)
		require.NoError(t, err)
		assert.Equal(t, result.FilePath, path+"/public/img/rendering_error_dark.png")
	})

	t.Run("Timeout error returns timeout error image", func(t *testing.T) {
		result, err := rs.RenderErrorImage(models.ThemeLight, ErrTimeout)
		require.NoError(t, err)
		assert.Equal(t, result.FilePath, path+"/public/img/rendering_timeout_light.png")
	})

	t.Run("Generic error returns error image", func(t *testing.T) {
		result, err := rs.RenderErrorImage(models.ThemeLight, errors.New("an error"))
		require.NoError(t, err)
		assert.Equal(t, result.FilePath, path+"/public/img/rendering_error_light.png")
	})

	t.Run("Unknown image path returns error", func(t *testing.T) {
		result, err := rs.RenderErrorImage("abc", errors.New("random error"))
		assert.Error(t, err)
		assert.Nil(t, result)
	})
}

func TestRenderUnavailableError(t *testing.T) {
	rs := RenderingService{
		Cfg: &setting.Cfg{},
		log: log.New("test"),
	}
	opts := Opts{ErrorOpts: ErrorOpts{ErrorRenderUnavailable: true}}
	result, err := rs.Render(t.Context(), RenderPNG, opts)
	assert.Equal(t, ErrRenderUnavailable, err)
	assert.Nil(t, result)
}

func TestRenderLimitImage(t *testing.T) {
	path, err := filepath.Abs("../../../")
	require.NoError(t, err)

	rs := RenderingService{
		Cfg: &setting.Cfg{
			HomePath:          path,
			RendererServerUrl: "http://localhost:8081/render",
		},
		log: log.New("test"),
		perRequestRenderKeyProvider: &jwtRenderKeyProvider{
			authToken:  []byte("test"),
			keyExpiry:  time.Hour,
			log:        log.New("test"),
			namespacer: request.GetNamespaceMapper(nil),
		},
	}
	rs.inProgressCount.Store(2)

	tests := []struct {
		name     string
		theme    models.Theme
		expected string
	}{
		{
			name:     "Light theme returns light image",
			theme:    models.ThemeLight,
			expected: path + "/public/img/rendering_limit_light.png",
		},
		{
			name:     "Dark theme returns dark image",
			theme:    models.ThemeDark,
			expected: path + "/public/img/rendering_limit_dark.png",
		},
		{
			name:     "No theme returns dark image",
			theme:    "",
			expected: path + "/public/img/rendering_limit_dark.png",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opts := Opts{Theme: tc.theme, CommonOpts: CommonOpts{ConcurrentLimit: 1}}
			result, err := rs.Render(t.Context(), RenderPNG, opts)
			require.NoError(t, err)
			assert.Equal(t, tc.expected, result.FilePath)
		})
	}
}

func TestRenderLimitImageError(t *testing.T) {
	rs := RenderingService{
		Cfg: &setting.Cfg{
			RendererServerUrl: "http://localhost:8081/render",
		},
		log: log.New("test"),
		perRequestRenderKeyProvider: &jwtRenderKeyProvider{
			authToken:  []byte("test"),
			keyExpiry:  time.Hour,
			log:        log.New("test"),
			namespacer: request.GetNamespaceMapper(nil),
		},
	}
	rs.inProgressCount.Store(2)

	opts := Opts{
		CommonOpts: CommonOpts{ConcurrentLimit: 1},
		ErrorOpts:  ErrorOpts{ErrorConcurrentLimitReached: true},
		Theme:      models.ThemeDark,
	}
	result, err := rs.Render(t.Context(), RenderPNG, opts)
	assert.Equal(t, ErrConcurrentLimitReached, err)
	assert.Nil(t, result)
}

func TestRenderingServiceGetRemotePluginVersion(t *testing.T) {
	cfg := setting.NewCfg()
	rs := &RenderingService{
		Cfg:       cfg,
		log:       log.New("rendering-test"),
		netClient: &http.Client{},
	}

	t.Run("When renderer responds with correct version should return that version", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, err := w.Write([]byte("{\"version\":\"2.7.1828\"}"))
			require.NoError(t, err)
		}))
		defer server.Close()

		rs.Cfg.RendererServerUrl = server.URL + "/render"
		version, err := rs.getRemotePluginVersion()

		require.NoError(t, err)
		require.Equal(t, "2.7.1828", version)
	})

	t.Run("When renderer responds with 404 should assume a valid but old version", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}))
		defer server.Close()

		rs.Cfg.RendererServerUrl = server.URL + "/render"
		version, err := rs.getRemotePluginVersion()

		require.NoError(t, err)
		require.Equal(t, version, "1.0.0")
	})

	t.Run("When renderer responds with 408 it returns a ErrServerTimeout error", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusRequestTimeout)
		}))
		defer server.Close()

		rs.Cfg.RendererServerUrl = server.URL + "/render"

		_, err := rs.getRemotePluginVersion()
		require.ErrorIs(t, err, ErrServerTimeout)
	})

	t.Run("When renderer responds with 500 should retry until success", func(t *testing.T) {
		tries := uint(0)
		ctx, cancel := context.WithCancel(t.Context())
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			tries++

			if tries < remoteVersionFetchRetries {
				w.WriteHeader(http.StatusInternalServerError)
			} else {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, err := w.Write([]byte("{\"version\":\"3.1.4159\"}"))
				require.NoError(t, err)
				cancel()
			}
		}))
		defer server.Close()

		rs.Cfg.RendererServerUrl = server.URL + "/render"
		remoteVersionFetchInterval = time.Millisecond
		remoteVersionFetchRetries = 5
		go func() {
			require.NoError(t, rs.Run(ctx))
		}()

		require.Eventually(t, func() bool { return rs.Version() == "3.1.4159" }, time.Second, time.Millisecond)
	})
}

func TestProvideService(t *testing.T) {
	cfg := setting.NewCfg()
	cfg.AppURL = "http://app-url"
	cfg.ImagesDir = filepath.Join(t.TempDir(), "images")
	cfg.CSVsDir = filepath.Join(t.TempDir(), "csvs")
	cfg.PDFsDir = filepath.Join(t.TempDir(), "pdfs")

	t.Run("Default configuration values", func(t *testing.T) {
		rs, err := ProvideService(cfg, featuremgmt.WithFeatures(), nil)
		require.NoError(t, err)

		require.Equal(t, "", rs.Cfg.RendererServerUrl)
		require.Equal(t, "", rs.rendererCallbackURL)
		require.Equal(t, "", rs.domain)
	})

	t.Run("RendererURL is set but not RendererCallbackUrl", func(t *testing.T) {
		cfg.RendererServerUrl = "http://custom-renderer:8081"
		cfg.RendererCallbackUrl = ""

		rs, err := ProvideService(cfg, featuremgmt.WithFeatures(), nil)
		require.NoError(t, err)

		require.Equal(t, "http://custom-renderer:8081", rs.Cfg.RendererServerUrl)
		require.Equal(t, "http://app-url/", rs.rendererCallbackURL)
		require.Equal(t, "app-url", rs.domain)
	})

	t.Run("RendererURL and RendererCallbackUrl are set", func(t *testing.T) {
		cfg.RendererServerUrl = "http://custom-renderer:8081"
		cfg.RendererCallbackUrl = "http://public-grafana.com/"

		rs, err := ProvideService(cfg, featuremgmt.WithFeatures(), nil)
		require.NoError(t, err)

		require.Equal(t, "http://custom-renderer:8081", rs.Cfg.RendererServerUrl)
		require.Equal(t, "http://public-grafana.com/", rs.rendererCallbackURL)
		require.Equal(t, "public-grafana.com", rs.domain)
	})

	t.Run("RendererURL is not set but RendererCallbackUrl is set", func(t *testing.T) {
		cfg.RendererServerUrl = ""
		cfg.RendererCallbackUrl = "https://public-grafana.com/"

		rs, err := ProvideService(cfg, featuremgmt.WithFeatures(), nil)
		require.NoError(t, err)

		require.Equal(t, "", rs.Cfg.RendererServerUrl)
		require.Equal(t, "https://public-grafana.com/", rs.rendererCallbackURL)
		require.Equal(t, "public-grafana.com", rs.domain)
	})

	t.Run("RendererCallbackURL is missing trailing slash", func(t *testing.T) {
		cfg.RendererServerUrl = ""
		cfg.RendererCallbackUrl = "https://public-grafana.com"

		rs, err := ProvideService(cfg, featuremgmt.WithFeatures(), nil)
		require.NoError(t, err)

		require.Equal(t, "", rs.Cfg.RendererServerUrl)
		require.Equal(t, "https://public-grafana.com/", rs.rendererCallbackURL)
		require.Equal(t, "public-grafana.com", rs.domain)
	})

	t.Run("RendererCallbackURL is invalid", func(t *testing.T) {
		cfg.RendererServerUrl = ""
		cfg.RendererCallbackUrl = "http://public{grafana"

		_, err := ProvideService(cfg, featuremgmt.WithFeatures(), nil)
		require.Error(t, err)
	})

	t.Run("renderAuthJWT", func(t *testing.T) {
		t.Run("with an empty renderer auth token", func(t *testing.T) {
			cfg := setting.NewCfg()
			cfg.AppURL = "http://app-url"
			cfg.RendererServerUrl = "https://public-grafana.com/"
			cfg.ImagesDir = filepath.Join(t.TempDir(), "images")
			cfg.CSVsDir = filepath.Join(t.TempDir(), "csvs")
			cfg.PDFsDir = filepath.Join(t.TempDir(), "pdfs")
			cfg.RendererAuthToken = "   "

			t.Run("in dev mode returns an error", func(t *testing.T) {
				cfg.Env = setting.Dev
				_, err := ProvideService(cfg, featuremgmt.WithFeatures(featuremgmt.FlagRenderAuthJWT), nil)
				require.Error(t, err)
			})

			t.Run("in prod mode returns an error", func(t *testing.T) {
				cfg.Env = setting.Prod
				_, err := ProvideService(cfg, featuremgmt.WithFeatures(featuremgmt.FlagRenderAuthJWT), nil)
				require.Error(t, err)
			})
		})

		t.Run("with the default renderer auth token", func(t *testing.T) {
			cfg := setting.NewCfg()
			cfg.AppURL = "http://app-url"
			cfg.RendererServerUrl = "https://public-grafana.com/"
			cfg.ImagesDir = filepath.Join(t.TempDir(), "images")
			cfg.CSVsDir = filepath.Join(t.TempDir(), "csvs")
			cfg.PDFsDir = filepath.Join(t.TempDir(), "pdfs")
			cfg.RendererAuthToken = setting.DefaultRendererAuthToken

			t.Run("in dev mode does not return an error", func(t *testing.T) {
				cfg.Env = setting.Dev
				rs, err := ProvideService(cfg, featuremgmt.WithFeatures(featuremgmt.FlagRenderAuthJWT), nil)
				require.NoError(t, err)
				require.NotNil(t, rs)
			})

			t.Run("in prod mode returns an error", func(t *testing.T) {
				cfg.Env = setting.Prod
				_, err := ProvideService(cfg, featuremgmt.WithFeatures(featuremgmt.FlagRenderAuthJWT), nil)
				require.Error(t, err)
			})
		})

		t.Run("with non-default renderer auth token", func(t *testing.T) {
			cfg := setting.NewCfg()
			cfg.AppURL = "http://app-url"
			cfg.RendererServerUrl = "https://public-grafana.com/"
			cfg.ImagesDir = filepath.Join(t.TempDir(), "images")
			cfg.CSVsDir = filepath.Join(t.TempDir(), "csvs")
			cfg.PDFsDir = filepath.Join(t.TempDir(), "pdfs")
			cfg.RendererAuthToken = "some-value"

			t.Run("in dev mode does not return an error", func(t *testing.T) {
				cfg.Env = setting.Env
				rs, err := ProvideService(cfg, featuremgmt.WithFeatures(featuremgmt.FlagRenderAuthJWT), nil)
				require.NoError(t, err)
				require.NotNil(t, rs)
			})

			t.Run("in prod mode does not return an error", func(t *testing.T) {
				cfg.Env = setting.Prod
				rs, err := ProvideService(cfg, featuremgmt.WithFeatures(featuremgmt.FlagRenderAuthJWT), nil)
				require.NoError(t, err)
				require.NotNil(t, rs)
			})
		})
	})
}
