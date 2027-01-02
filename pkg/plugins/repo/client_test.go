package repo

import (
	"archive/zip"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/grafana/grafana/pkg/plugins/log"
	"github.com/stretchr/testify/require"
)

func writeFakeZip(w http.ResponseWriter) error {
	ww := zip.NewWriter(w)
	_, err := ww.Create("test.txt")
	if err != nil {
		return err
	}
	return ww.Close()
}

func Test_Download(t *testing.T) {
	t.Run("it should download a file", func(t *testing.T) {
		fakeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			err := writeFakeZip(w)
			require.NoError(t, err)
		}))
		defer fakeServer.Close()
		cli := fakeServer.Client()
		repo := Client{httpClient: *cli, httpClientNoTimeout: *cli, log: log.NewPrettyLogger("test")}
		_, err := repo.Download(t.Context(), fakeServer.URL, "", CompatOpts{})
		require.NoError(t, err)
	})

	t.Run("it should set the origin header", func(t *testing.T) {
		var origin string
		fakeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin = r.Header.Get("grafana-origin")
			err := writeFakeZip(w)
			require.NoError(t, err)
		}))
		defer fakeServer.Close()
		cli := fakeServer.Client()
		repo := Client{httpClient: *cli, httpClientNoTimeout: *cli, log: log.NewPrettyLogger("test")}
		ctx := WithRequestOrigin(t.Context(), "test")
		_, err := repo.Download(ctx, fakeServer.URL, "", CompatOpts{})
		require.NoError(t, err)
		require.Equal(t, "test", origin, "origin header should be set")
	})

	t.Run("it should set the edition header only when the edition is known", func(t *testing.T) {
		for _, edition := range []string{"", "cloud", "enterprise", "oss"} {
			var gotEdition []string
			fakeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotEdition = r.Header.Values("grafana-edition")
				err := writeFakeZip(w)
				require.NoError(t, err)
			}))
			cli := fakeServer.Client()
			repo := Client{httpClient: *cli, httpClientNoTimeout: *cli, log: log.NewPrettyLogger("test"), grafanaEdition: edition}
			_, err := repo.Download(t.Context(), fakeServer.URL, "", CompatOpts{})
			fakeServer.Close()
			require.NoError(t, err)
			if edition == "" {
				require.Empty(t, gotEdition, "edition header should not be sent")
			} else {
				require.Equal(t, []string{edition}, gotEdition)
			}
		}
	})

	t.Run("it should retry on error", func(t *testing.T) {
		var count int
		fakeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			count++
			if count < 2 {
				http.Error(w, "error", http.StatusInternalServerError)
				return
			}
			retryCount := r.Header.Get("grafana-retrycount")
			require.Equal(t, "2", retryCount, "retry count should be set")
			err := writeFakeZip(w)
			require.NoError(t, err)
		}))
		defer fakeServer.Close()
		cli := fakeServer.Client()
		repo := Client{httpClient: *cli, httpClientNoTimeout: *cli, log: log.NewPrettyLogger("test"), retryCount: 1}
		_, err := repo.Download(t.Context(), fakeServer.URL, "", CompatOpts{})
		require.NoError(t, err)
		require.Equal(t, 2, count, "should retry on error")
	})

	t.Run("it should fail when the body stalls", func(t *testing.T) {
		downloadIdleTimeout = 100 * time.Millisecond
		t.Cleanup(func() { downloadIdleTimeout = 60 * time.Second })
		fakeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "1000")
			_, _ = w.Write([]byte("partial"))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}))
		defer fakeServer.Close()
		cli := fakeServer.Client()
		repo := Client{httpClient: *cli, httpClientNoTimeout: *cli, log: log.NewPrettyLogger("test")}
		_, err := repo.Download(t.Context(), fakeServer.URL, "", CompatOpts{})
		require.ErrorIs(t, err, errDownloadStalled)
	})

	t.Run("it should use gcom token when the token is available and request is to GCOM", func(t *testing.T) {
		expectedToken := "token-test"
		var gcomCalled bool
		fakeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token := r.Header.Get("Authorization")
			require.Equal(t, "Bearer "+expectedToken, token, "gcom token should be set")
			err := writeFakeZip(w)
			require.NoError(t, err)
			gcomCalled = true
		}))
		defer fakeServer.Close()
		cli := fakeServer.Client()
		pluginURL := fakeServer.URL + "/api/plugins/test-datasource"
		gcomAPIURL := fakeServer.URL + "/api/plugins"
		repo := Client{httpClient: *cli, httpClientNoTimeout: *cli, log: log.NewPrettyLogger("test"), grafanaComAPIToken: expectedToken, grafanaComAPIURL: gcomAPIURL}
		_, err := repo.Download(t.Context(), pluginURL, "", CompatOpts{})
		require.NoError(t, err)
		require.True(t, gcomCalled)
	})

	t.Run("it should not set gcom token when the token is available but request is NOT to GCOM", func(t *testing.T) {
		expectedToken := "token-test"
		var serverCalled bool
		fakeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token := r.Header.Get("Authorization")
			require.Empty(t, token, "token should not be set")
			err := writeFakeZip(w)
			require.NoError(t, err)
			serverCalled = true
		}))
		defer fakeServer.Close()
		cli := fakeServer.Client()
		repo := Client{httpClient: *cli, httpClientNoTimeout: *cli, log: log.NewPrettyLogger("test"), grafanaComAPIToken: expectedToken, grafanaComAPIURL: "https://grafana.com/api/plugins"}
		_, err := repo.Download(t.Context(), fakeServer.URL, "", CompatOpts{})
		require.NoError(t, err)
		require.True(t, serverCalled)
	})

	t.Run("it should not set gcom token for sibling path prefix", func(t *testing.T) {
		expectedToken := "token-test"
		var serverCalled bool
		fakeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Empty(t, r.Header.Get("Authorization"), "token should not be set for sibling path")
			err := writeFakeZip(w)
			require.NoError(t, err)
			serverCalled = true
		}))
		defer fakeServer.Close()
		cli := fakeServer.Client()
		repo := Client{httpClient: *cli, httpClientNoTimeout: *cli, log: log.NewPrettyLogger("test"), grafanaComAPIToken: expectedToken, grafanaComAPIURL: fakeServer.URL + "/api/plugins"}
		_, err := repo.Download(t.Context(), fakeServer.URL+"/api/plugins-evil/foo", "", CompatOpts{})
		require.NoError(t, err)
		require.True(t, serverCalled)
	})

	t.Run("it should not set gcom token when grafanaComAPIURL is empty", func(t *testing.T) {
		expectedToken := "token-test"
		var serverCalled bool
		fakeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Empty(t, r.Header.Get("Authorization"), "token should not be set when API URL is empty")
			err := writeFakeZip(w)
			require.NoError(t, err)
			serverCalled = true
		}))
		defer fakeServer.Close()
		cli := fakeServer.Client()
		repo := Client{httpClient: *cli, httpClientNoTimeout: *cli, log: log.NewPrettyLogger("test"), grafanaComAPIToken: expectedToken, grafanaComAPIURL: ""}
		_, err := repo.Download(t.Context(), fakeServer.URL+"/api/plugins/foo", "", CompatOpts{})
		require.NoError(t, err)
		require.True(t, serverCalled)
	})
}

func Test_Client_createReq(t *testing.T) {
	tests := []struct {
		name      string
		apiBase   string
		reqURL    string
		wantToken bool
	}{
		{
			name:      "exact base path with query string",
			apiBase:   "https://grafana.com/api/plugins",
			reqURL:    "https://grafana.com/api/plugins?slugIn=foo",
			wantToken: true,
		},
		{
			name:      "child path under api base",
			apiBase:   "https://grafana.com/api/plugins",
			reqURL:    "https://grafana.com/api/plugins/foo/versions/1.0/download",
			wantToken: true,
		},
		{
			name:      "host prefix bypass",
			apiBase:   "https://grafana.com",
			reqURL:    "https://grafana.com.evil.com/api/plugins/foo",
			wantToken: false,
		},
		{
			name:      "userinfo host bypass",
			apiBase:   "https://grafana.com",
			reqURL:    "https://grafana.com@evil.com/api/plugins/foo",
			wantToken: false,
		},
		{
			name:      "port prefix bypass",
			apiBase:   "http://127.0.0.1:808",
			reqURL:    "http://127.0.0.1:8080/api/plugins/foo",
			wantToken: false,
		},
		{
			name:      "path traversal outside base",
			apiBase:   "https://grafana.com/api/plugins",
			reqURL:    "https://grafana.com/api/plugins/../other",
			wantToken: false,
		},
		{
			name:      "encoded slash traversal outside base",
			apiBase:   "https://grafana.com/api/plugins",
			reqURL:    "https://grafana.com/api/plugins/a%2Fb/../../other",
			wantToken: false,
		},
		{
			name:      "empty api base",
			apiBase:   "",
			reqURL:    "https://grafana.com/api/plugins/foo",
			wantToken: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			u, err := url.Parse(tc.reqURL)
			require.NoError(t, err)
			cli := &Client{grafanaComAPIToken: "secret-token", grafanaComAPIURL: tc.apiBase}
			req, err := cli.createReq(t.Context(), u, CompatOpts{})
			require.NoError(t, err)
			if tc.wantToken {
				require.Equal(t, "Bearer secret-token", req.Header.Get("Authorization"))
			} else {
				require.Empty(t, req.Header.Get("Authorization"))
			}
		})
	}
}

func Test_isGrafanaComAPIURL(t *testing.T) {
	mustParse := func(t *testing.T, raw string) *url.URL {
		t.Helper()
		u, err := url.Parse(raw)
		require.NoError(t, err)
		return u
	}

	tests := []struct {
		name    string
		apiBase string
		reqURL  *url.URL
		want    bool
	}{
		{
			name:    "child path under api base",
			apiBase: "https://grafana.com/api/plugins",
			reqURL:  mustParse(t, "https://grafana.com/api/plugins/foo/versions/1.0/download"),
			want:    true,
		},
		{
			name:    "exact api base path with trailing slash on base",
			apiBase: "https://grafana.com/api/plugins/",
			reqURL:  mustParse(t, "https://grafana.com/api/plugins"),
			want:    true,
		},
		{
			name:    "exact api base path with query string",
			apiBase: "https://grafana.com/api/plugins",
			reqURL:  mustParse(t, "https://grafana.com/api/plugins?slugIn=foo"),
			want:    true,
		},
		{
			name:    "double slash path under trailing slash base",
			apiBase: "https://grafana.com/api/plugins/",
			reqURL:  mustParse(t, "https://grafana.com/api/plugins//foo/versions/1.0/download"),
			want:    true,
		},
		{
			name:    "case-insensitive scheme and host",
			apiBase: "https://grafana.com/api/plugins",
			reqURL:  mustParse(t, "HTTPS://GRAFANA.COM/api/plugins/foo"),
			want:    true,
		},
		{
			name:    "root api base without path",
			apiBase: "https://grafana.com",
			reqURL:  mustParse(t, "https://grafana.com/api/plugins/foo"),
			want:    true,
		},
		{
			name:    "root api base with trailing slash",
			apiBase: "https://grafana.com/",
			reqURL:  mustParse(t, "https://grafana.com/api/plugins/foo"),
			want:    true,
		},
		{
			name:    "nil request URL",
			apiBase: "https://grafana.com/api/plugins",
			reqURL:  nil,
			want:    false,
		},
		{
			name:    "relative request URL",
			apiBase: "https://grafana.com/api/plugins",
			reqURL:  mustParse(t, "/api/plugins/foo"),
			want:    false,
		},
		{
			name:    "empty api base",
			apiBase: "",
			reqURL:  mustParse(t, "https://grafana.com/api/plugins/foo"),
			want:    false,
		},
		{
			name:    "invalid api base",
			apiBase: "://bad",
			reqURL:  mustParse(t, "https://grafana.com/api/plugins/foo"),
			want:    false,
		},
		{
			name:    "opaque request URL",
			apiBase: "https://grafana.com/api/plugins",
			reqURL:  &url.URL{Scheme: "https", Host: "grafana.com", Opaque: "//evil.com/api/plugins"},
			want:    false,
		},
		{
			name:    "userinfo on matching host",
			apiBase: "https://grafana.com/api/plugins",
			reqURL:  mustParse(t, "https://user:pass@grafana.com/api/plugins/foo"),
			want:    false,
		},
		{
			name:    "scheme mismatch",
			apiBase: "https://grafana.com/api/plugins",
			reqURL:  mustParse(t, "http://grafana.com/api/plugins/foo"),
			want:    false,
		},
		{
			name:    "host prefix bypass",
			apiBase: "https://grafana.com",
			reqURL:  mustParse(t, "https://grafana.com.evil.com/api/plugins/foo"),
			want:    false,
		},
		{
			name:    "userinfo host bypass",
			apiBase: "https://grafana.com",
			reqURL:  mustParse(t, "https://grafana.com@evil.com/api/plugins/foo"),
			want:    false,
		},
		{
			name:    "port prefix bypass",
			apiBase: "http://127.0.0.1:808",
			reqURL:  mustParse(t, "http://127.0.0.1:8080/api/plugins/foo"),
			want:    false,
		},
		{
			name:    "explicit default port mismatch",
			apiBase: "https://grafana.com/api/plugins",
			reqURL:  mustParse(t, "https://grafana.com:443/api/plugins/foo"),
			want:    false,
		},
		{
			name:    "sibling path prefix bypass",
			apiBase: "https://grafana.com/api/plugins",
			reqURL:  mustParse(t, "https://grafana.com/api/plugins-evil/foo"),
			want:    false,
		},
		{
			name:    "path traversal outside base",
			apiBase: "https://grafana.com/api/plugins",
			reqURL:  mustParse(t, "https://grafana.com/api/plugins/../other"),
			want:    false,
		},
		{
			name:    "encoded dot traversal outside base",
			apiBase: "https://grafana.com/api/plugins",
			reqURL:  mustParse(t, "https://grafana.com/api/plugins/%2e%2e/other"),
			want:    false,
		},
		{
			name:    "encoded slash traversal outside base",
			apiBase: "https://grafana.com/api/plugins",
			reqURL:  mustParse(t, "https://grafana.com/api/plugins/a%2Fb/../../other"),
			want:    false,
		},
		{
			name:    "percent-encoded space in api base",
			apiBase: "https://grafana.com/api/my%20plugins",
			reqURL:  mustParse(t, "https://grafana.com/api/my%20plugins/foo"),
			want:    true,
		},
		{
			name:    "percent-encoded slash in api base matches encoded child",
			apiBase: "https://grafana.com/api/a%2Fb",
			reqURL:  mustParse(t, "https://grafana.com/api/a%2Fb/foo"),
			want:    true,
		},
		{
			name:    "percent-encoded slash in api base rejects decoded slash",
			apiBase: "https://grafana.com/api/a%2Fb",
			reqURL:  mustParse(t, "https://grafana.com/api/a/b/foo"),
			want:    false,
		},
		{
			name:    "percent-encoded slash dotdot in api base rejects sibling",
			apiBase: "https://grafana.com/api/plugins%2F..",
			reqURL:  mustParse(t, "https://grafana.com/api/other"),
			want:    false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, isGrafanaComAPIURL(tc.reqURL, tc.apiBase))
		})
	}
}
