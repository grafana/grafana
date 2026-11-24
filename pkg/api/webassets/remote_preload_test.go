package webassets

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/setting"
)

const testRemoteManifest = `{
  "metaData": {"publicPath": "auto", "remoteEntry": {"name": "remoteEntry.js", "path": ""}},
  "exposes": [
    {"path": "./locales", "assets": {"js": {"sync": ["__federation_expose_locales.js"], "async": ["locale_en.js"]}}},
    {"path": "./init", "assets": {"js": {"sync": ["__federation_expose_init.js", "vendors-lodash.js"], "async": ["LazyPage.js"]}}},
    {"path": "./other", "assets": {"js": {"sync": ["other.js"]}}}
  ]
}`

func TestRemotePreloadURLs(t *testing.T) {
	t.Run("resolves sync files of startup exposes against the manifest directory", func(t *testing.T) {
		urls, err := remotePreloadURLs("http://remote.test:5400/build/mf-manifest.json?x=1", []byte(testRemoteManifest))
		require.NoError(t, err)
		require.Equal(t, []string{
			"http://remote.test:5400/build/remoteEntry.js",
			"http://remote.test:5400/build/__federation_expose_locales.js",
			"http://remote.test:5400/build/__federation_expose_init.js",
			"http://remote.test:5400/build/vendors-lodash.js",
		}, urls)
	})

	t.Run("drops files that resolve to another host", func(t *testing.T) {
		body := `{"metaData":{"remoteEntry":{"name":"remoteEntry.js"}},"exposes":[{"path":"./init","assets":{"js":{"sync":["//evil.test/a.js","javascript:alert(1)","ok.js"]}}}]}`
		urls, err := remotePreloadURLs("https://remote.test/mf-manifest.json", []byte(body))
		require.NoError(t, err)
		require.Equal(t, []string{"https://remote.test/remoteEntry.js", "https://remote.test/ok.js"}, urls)
	})

	t.Run("rejects invalid manifests", func(t *testing.T) {
		_, err := remotePreloadURLs("http://remote.test/mf-manifest.json", []byte("not json"))
		require.Error(t, err)
		_, err = remotePreloadURLs("http://remote.test/mf-manifest.json", []byte(`{"exposes":[]}`))
		require.Error(t, err)
	})
}

func TestRemotePreloader(t *testing.T) {
	newPreloader := func(url string, now *time.Time) *remotePreloader {
		return &remotePreloader{manifestURL: url, client: http.DefaultClient, now: func() time.Time { return *now }}
	}

	t.Run("caches a successful fetch until the TTL expires", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			_, _ = w.Write([]byte(testRemoteManifest))
		}))
		defer srv.Close()

		now := time.Now()
		p := newPreloader(srv.URL+"/mf-manifest.json", &now)
		require.Len(t, p.get(t.Context()), 4)
		require.Len(t, p.get(t.Context()), 4)
		require.EqualValues(t, 1, hits.Load())

		now = now.Add(remotePreloadTTL + time.Second)
		require.Len(t, p.get(t.Context()), 4)
		require.EqualValues(t, 2, hits.Load())
	})

	t.Run("renders nothing on failure and retries after the retry TTL", func(t *testing.T) {
		var hits atomic.Int32
		var fail atomic.Bool
		fail.Store(true)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			if fail.Load() {
				http.Error(w, "boom", http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(testRemoteManifest))
		}))
		defer srv.Close()

		now := time.Now()
		p := newPreloader(srv.URL+"/mf-manifest.json", &now)
		require.Nil(t, p.get(t.Context()))
		require.Nil(t, p.get(t.Context()))
		require.EqualValues(t, 1, hits.Load(), "a failure is not refetched on every request")

		fail.Store(false)
		now = now.Add(remotePreloadRetryTTL + time.Second)
		require.Len(t, p.get(t.Context()), 4)
	})

	t.Run("handles an unreachable remote, malformed and oversized bodies", func(t *testing.T) {
		now := time.Now()
		require.Nil(t, newPreloader("http://127.0.0.1:1/mf-manifest.json", &now).get(t.Context()))

		bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("{")) }))
		defer bad.Close()
		require.Nil(t, newPreloader(bad.URL, &now).get(t.Context()))

		big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(make([]byte, remotePreloadMaxBodySize+10))
		}))
		defer big.Close()
		require.Nil(t, newPreloader(big.URL, &now).get(t.Context()))
	})
}

func TestGetRemotePreloads(t *testing.T) {
	t.Run("empty setting makes no request and returns nothing", func(t *testing.T) {
		require.Nil(t, GetRemotePreloads(t.Context(), &setting.Cfg{}))
	})

	t.Run("returns the URLs when the setting is set", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(testRemoteManifest))
		}))
		defer srv.Close()
		cfg := &setting.Cfg{FrontendEnterpriseRemoteManifestURL: srv.URL + "/mf-manifest.json"}
		require.Len(t, GetRemotePreloads(t.Context(), cfg), 4)
	})
}
