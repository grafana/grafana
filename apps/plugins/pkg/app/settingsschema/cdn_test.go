package settingsschema

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const cdnSchemaFile = `{
	"settings": {
		"spec": {
			"type": "object",
			"properties": {
				"model": {"type": "string", "x-grafana-managed": "cloud"},
				"apiKey": {"type": "string", "writeOnly": true}
			}
		},
		"secureValues": [{"key": "apiKey", "required": true}]
	}
}`

type cdnServer struct {
	*httptest.Server
	requests atomic.Int32
	paths    chan string
}

func newCDNServer(t *testing.T, handler http.HandlerFunc) *cdnServer {
	t.Helper()
	s := &cdnServer{paths: make(chan string, 10)}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.requests.Add(1)
		s.paths <- r.URL.Path
		handler(w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

func serveJSON(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(body))
	}
}

func TestCDNProvider_FetchesAndCachesByVersion(t *testing.T) {
	srv := newCDNServer(t, serveJSON(cdnSchemaFile))
	p := NewCDNProvider(srv.Client())
	ref := PluginRef{ID: "test-app", Version: "1.0.0", BaseURL: srv.URL + "/test-app/1.0.0/"}

	s, err := p.GetSettingsSchema(context.Background(), ref)
	require.NoError(t, err)
	require.NotNil(t, s.Spec)
	assert.Equal(t, "/test-app/1.0.0/schema/v0alpha1.json", <-srv.paths)
	require.Len(t, s.SecureValues, 1)
	assert.Equal(t, "apiKey", s.SecureValues[0].Key)
	raw, err := json.Marshal(s.Spec)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"x-grafana-managed":"cloud"`, "vendor extensions survive")

	_, err = p.GetSettingsSchema(context.Background(), ref)
	require.NoError(t, err)
	assert.Equal(t, int32(1), srv.requests.Load(), "a version is fetched once")

	ref.Version = "1.1.0"
	ref.BaseURL = srv.URL + "/test-app/1.1.0"
	_, err = p.GetSettingsSchema(context.Background(), ref)
	require.NoError(t, err)
	assert.Equal(t, int32(2), srv.requests.Load(), "another version is fetched again")
}

// The same plugin version served from two base URLs (two tenants) is fetched
// and cached for each URL separately.
func TestCDNProvider_CachesPerURL(t *testing.T) {
	withSchema := newCDNServer(t, serveJSON(cdnSchemaFile))
	without := newCDNServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	p := NewCDNProvider(withSchema.Client())

	s, err := p.GetSettingsSchema(context.Background(), PluginRef{ID: "test-app", Version: "1.0.0", BaseURL: withSchema.URL})
	require.NoError(t, err)
	require.NotNil(t, s)

	_, err = p.GetSettingsSchema(context.Background(), PluginRef{ID: "test-app", Version: "1.0.0", BaseURL: without.URL})
	require.ErrorIs(t, err, ErrNotFound, "the other URL's schema is not reused")
	assert.Equal(t, int32(1), withSchema.requests.Load())
	assert.Equal(t, int32(1), without.requests.Load())
}

func TestCDNProvider_DoesNotFollowRedirects(t *testing.T) {
	target := newCDNServer(t, serveJSON(cdnSchemaFile))
	origin := newCDNServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusFound)
	})
	client := origin.Client()
	p := NewCDNProvider(client)

	_, err := p.GetSettingsSchema(context.Background(), PluginRef{ID: "test-app", Version: "1.0.0", BaseURL: origin.URL})
	require.ErrorContains(t, err, "unexpected status 302")
	assert.Equal(t, int32(0), target.requests.Load())
	assert.Nil(t, client.CheckRedirect, "the caller's client is left as it was")
}

func TestCDNProvider_NoSchema(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusForbidden} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			srv := newCDNServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })
			p := NewCDNProvider(srv.Client())
			ref := PluginRef{ID: "test-app", Version: "1.0.0", BaseURL: srv.URL}

			for range 2 {
				_, err := p.GetSettingsSchema(context.Background(), ref)
				require.ErrorIs(t, err, ErrNotFound)
			}
			assert.Equal(t, int32(1), srv.requests.Load(), "a missing schema is remembered")
		})
	}

	t.Run("file without settings", func(t *testing.T) {
		srv := newCDNServer(t, serveJSON(`{"routes": {}}`))
		_, err := NewCDNProvider(srv.Client()).GetSettingsSchema(context.Background(), PluginRef{ID: "test-app", Version: "1.0.0", BaseURL: srv.URL})
		require.ErrorIs(t, err, ErrNotFound)
	})
}

func TestCDNProvider_SkipsLocalPlugins(t *testing.T) {
	p := NewCDNProvider(nil)
	for _, baseURL := range []string{"", "public/plugins/test-app", "/public/plugins/test-app", "file:///var/lib/grafana/plugins/test-app", "https://"} {
		_, err := p.GetSettingsSchema(context.Background(), PluginRef{ID: "test-app", Version: "1.0.0", BaseURL: baseURL})
		require.ErrorIs(t, err, ErrNotFound, "base URL %q", baseURL)
	}
}

func TestCDNProvider_Refuses(t *testing.T) {
	tests := map[string]http.HandlerFunc{
		"server error": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) },
		"not JSON": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(cdnSchemaFile))
		},
		"too large": serveJSON(`{"settings": {"spec": {"type": "object", "description": "` + strings.Repeat("a", maxCDNSchemaSize) + `"}}}`),
	}
	for name, handler := range tests {
		t.Run(name, func(t *testing.T) {
			srv := newCDNServer(t, handler)
			p := NewCDNProvider(srv.Client())
			ref := PluginRef{ID: "test-app", Version: "1.0.0", BaseURL: srv.URL}

			for range 2 {
				_, err := p.GetSettingsSchema(context.Background(), ref)
				require.Error(t, err)
				require.NotErrorIs(t, err, ErrNotFound)
			}
			assert.Equal(t, int32(1), srv.requests.Load(), "a failed fetch is remembered for a while")
		})
	}
}

func TestCDNProvider_UnusableSchemaIsRemembered(t *testing.T) {
	srv := newCDNServer(t, serveJSON(`{"settings": {"spec": {"type": "string"}}}`))
	p := NewCDNProvider(srv.Client())
	ref := PluginRef{ID: "test-app", Version: "1.0.0", BaseURL: srv.URL}

	for range 2 {
		_, err := p.GetSettingsSchema(context.Background(), ref)
		require.Error(t, err)
		require.NotErrorIs(t, err, ErrNotFound)
	}
	assert.Equal(t, int32(1), srv.requests.Load())
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCDNProvider_FailureExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var requests atomic.Int32
		p := NewCDNProvider(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			requests.Add(1)
			return nil, errors.New("no route to host")
		})})
		ref := PluginRef{ID: "test-app", Version: "1.0.0", BaseURL: "https://cdn.example.com/test-app/1.0.0"}

		for range 2 {
			_, err := p.GetSettingsSchema(context.Background(), ref)
			require.ErrorContains(t, err, "no route to host")
		}
		assert.Equal(t, int32(1), requests.Load())

		time.Sleep(cdnFailureTTL)
		_, err := p.GetSettingsSchema(context.Background(), ref)
		require.Error(t, err)
		assert.Equal(t, int32(2), requests.Load(), "the failure is retried once it expires")
	})
}

// A caller that goes away leaves at once, without failing the fetch the other
// callers wait for.
func TestCDNProvider_SharedFetchOutlivesItsFirstCaller(t *testing.T) {
	var once sync.Once
	started := make(chan struct{})
	release := make(chan struct{})
	srv := newCDNServer(t, func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(started) })
		<-release
		serveJSON(cdnSchemaFile)(w, r)
	})
	p := NewCDNProvider(srv.Client())
	ref := PluginRef{ID: "test-app", Version: "1.0.0", BaseURL: srv.URL}

	ctx, cancel := context.WithCancel(context.Background())
	first := make(chan error, 1)
	go func() {
		_, err := p.GetSettingsSchema(ctx, ref)
		first <- err
	}()
	<-started
	second := make(chan error, 1)
	go func() {
		_, err := p.GetSettingsSchema(context.Background(), ref)
		second <- err
	}()

	cancel()
	require.ErrorIs(t, <-first, context.Canceled)
	close(release)
	require.NoError(t, <-second)
	assert.Equal(t, int32(1), srv.requests.Load())

	_, err := p.GetSettingsSchema(context.Background(), ref)
	require.NoError(t, err, "the shared fetch completed and was cached")
	assert.Equal(t, int32(1), srv.requests.Load())
}
