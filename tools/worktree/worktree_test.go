package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// useHome points the registry at a temporary folder.
func useHome(t *testing.T) {
	t.Helper()
	t.Setenv("GRAFANA_WORKTREES_HOME", filepath.Join(t.TempDir(), "home"))
	require.NoError(t, os.MkdirAll(registryDir(), 0o750))
}

// newWorktree registers a worktree whose public/ folder holds the given files and returns its root.
func newWorktree(t *testing.T, name string, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for file, content := range files {
		full := filepath.Join(root, "public", file)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o750))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o644))
	}
	require.NoError(t, writeEntry(entry{Name: name, Path: root}))
	return root
}

func get(t *testing.T, method, target, host string, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	req.Host = host
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	(&server{}).ServeHTTP(rec, req)
	return rec
}

func TestCDN(t *testing.T) {
	useHome(t)
	root := newWorktree(t, "a", map[string]string{
		"build/assets-manifest.json": "{}",
		"build/app.js":               "console.log(1)",
		"fonts/inter/x.woff2":        "font",
	})
	secret := filepath.Join(t.TempDir(), "secret.txt")
	require.NoError(t, os.WriteFile(secret, []byte("secret"), 0o644))
	require.NoError(t, os.Symlink(secret, filepath.Join(root, "public", "link.txt")))

	t.Run("serves a file from the worktree the host names", func(t *testing.T) {
		rec := get(t, http.MethodGet, "/public/build/app.js", "grafana-a.localhost")
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "console.log(1)", rec.Body.String())
		require.Contains(t, rec.Header().Get("Content-Type"), "javascript")
		require.Equal(t, "no-cache", rec.Header().Get("Cache-Control"))
		require.Equal(t, "font/woff2", get(t, http.MethodGet, "/public/fonts/inter/x.woff2", "grafana-a.localhost").Header().Get("Content-Type"))
	})

	t.Run("ignores the port in the host", func(t *testing.T) {
		require.Equal(t, http.StatusOK, get(t, http.MethodGet, "/public/build/app.js", "grafana-a.localhost:80").Code)
	})

	t.Run("answers a conditional request with 304", func(t *testing.T) {
		etag := get(t, http.MethodGet, "/public/build/app.js", "grafana-a.localhost").Header().Get("ETag")
		require.NotEmpty(t, etag)
		require.Equal(t, http.StatusNotModified, get(t, http.MethodGet, "/public/build/app.js", "grafana-a.localhost", "If-None-Match", etag).Code)
	})

	t.Run("serves HEAD without a body", func(t *testing.T) {
		rec := get(t, http.MethodHead, "/public/build/app.js", "grafana-a.localhost")
		require.Equal(t, http.StatusOK, rec.Code)
		require.Empty(t, rec.Body.String())
	})

	t.Run("refuses a host that names no registered worktree", func(t *testing.T) {
		for _, host := range []string{"example.com", "localhost", "a.localhost", "other-a.localhost", "grafana-A.localhost", "grafana-a.b.localhost", "grafana-nope.localhost", "grafana-a.example.com"} {
			require.Equal(t, http.StatusNotFound, get(t, http.MethodGet, "/public/build/app.js", host).Code, host)
		}
	})

	t.Run("ignores a forged frontend header", func(t *testing.T) {
		require.Equal(t, http.StatusNotFound, get(t, http.MethodGet, "/public/build/app.js", "example.com", "X-Grafana-Frontend", "a").Code)
	})

	t.Run("refuses paths that leave public/", func(t *testing.T) {
		for _, target := range []string{"/public/../secret.txt", "/public/build/../../x", "/other/build/app.js", "/public/link.txt", "/public/build"} {
			require.Equal(t, http.StatusNotFound, get(t, http.MethodGet, target, "grafana-a.localhost").Code, target)
		}
	})

	t.Run("refuses methods other than GET and HEAD", func(t *testing.T) {
		require.Equal(t, http.StatusMethodNotAllowed, get(t, http.MethodPost, "/public/build/app.js", "grafana-a.localhost").Code)
	})
}

func TestCDNTellsYouToBuild(t *testing.T) {
	useHome(t)
	newWorktree(t, "empty", map[string]string{"img/x.svg": "<svg/>"})
	rec := get(t, http.MethodGet, "/public/build/assets-manifest.json", "grafana-empty.localhost")
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.Contains(t, rec.Body.String(), "not been built")
}

func TestDashboard(t *testing.T) {
	useHome(t)
	newWorktree(t, "a", map[string]string{"build/app.js": "x"})

	t.Run("serves the page and its data on its own host", func(t *testing.T) {
		index := get(t, http.MethodGet, "/", dashboardHost)
		require.Equal(t, http.StatusOK, index.Code)
		require.Contains(t, index.Body.String(), "<title>Worktrees</title>")
		require.Contains(t, get(t, http.MethodGet, "/dashboard.css", dashboardHost).Header().Get("Content-Type"), "text/css")

		data := get(t, http.MethodGet, "/api/worktrees", dashboardHost)
		require.Equal(t, http.StatusOK, data.Code)
		require.Contains(t, data.Body.String(), `"name":"a"`)
	})

	t.Run("does not serve itself on a worktree's host", func(t *testing.T) {
		require.Equal(t, http.StatusNotFound, get(t, http.MethodGet, "/api/worktrees", "grafana-a.localhost").Code)
		require.Equal(t, http.StatusNotFound, get(t, http.MethodGet, "/dashboard.js", "grafana-a.localhost").Code)
	})
}

func TestRoutes(t *testing.T) {
	linux, err := routes("linux")
	require.NoError(t, err)
	text := string(linux)
	require.Contains(t, text, "HostRegexp(`^grafana-[a-z0-9-]+\\.localhost$`) && PathPrefix(`/public`)")
	require.Contains(t, text, "PathPrefix(`/public/plugins`)")
	require.Contains(t, text, "Host(`grafana-traefik.localhost`)")
	require.Contains(t, text, "Host(`grafana-worktrees.localhost`)")
	require.Contains(t, text, "http://127.0.0.1:3399")
	require.NotContains(t, text, "host.docker.internal")
	require.NotContains(t, text, "Grafana-Frontend", "the proxy forwards Host; there is no per-worktree header")

	mac, err := routes("darwin")
	require.NoError(t, err)
	require.Contains(t, string(mac), "http://host.docker.internal:3399")

	require.True(t, strings.HasSuffix(composeFile("/r", "linux"), "docker-compose.linux.yaml"))
	require.True(t, strings.HasSuffix(composeFile("/r", "darwin"), "docker-compose.yaml"))
}

func TestWriteRoutes(t *testing.T) {
	useHome(t)
	require.NoError(t, os.MkdirAll(routesDir(), 0o750))
	oldFile := filepath.Join(routesDir(), "some-worktree.yml")
	require.NoError(t, os.WriteFile(oldFile, []byte("old"), 0o644))

	require.NoError(t, writeRoutes())
	require.NoFileExists(t, oldFile, "per-worktree files from older versions would shadow the shared routes")
	path := filepath.Join(routesDir(), routesFile)
	require.FileExists(t, path)

	// An unchanged file must not be rewritten, or Traefik would reload on every run.
	first, err := os.Stat(path)
	require.NoError(t, err)
	require.NoError(t, os.Chtimes(path, first.ModTime().Add(-3600e9), first.ModTime().Add(-3600e9)))
	before, _ := os.Stat(path)
	require.NoError(t, writeRoutes())
	after, _ := os.Stat(path)
	require.Equal(t, before.ModTime(), after.ModTime())
}

func TestPrune(t *testing.T) {
	useHome(t)
	keep := newWorktree(t, "keep", map[string]string{"build/assets-manifest.json": "{}"})
	newWorktree(t, "unbuilt", map[string]string{"img/x.svg": "x"})
	gone := newWorktree(t, "gone", map[string]string{"build/assets-manifest.json": "{}"})
	require.NoError(t, os.RemoveAll(gone))
	require.NoError(t, os.WriteFile(filepath.Join(registryDir(), "broken.json"), []byte("{"), 0o644))

	require.NoError(t, prune())

	names := make([]string, 0, 1)
	for _, e := range readRegistry() {
		names = append(names, e.Name)
	}
	require.Equal(t, []string{"keep"}, names)
	require.NoFileExists(t, filepath.Join(registryDir(), "broken.json"))
	require.DirExists(t, keep)
}

func TestNames(t *testing.T) {
	for host, want := range map[string]string{"grafana-my-branch.localhost": "my-branch", "grafana-my-branch.localhost:80": "my-branch"} {
		got, ok := nameFromHost(host)
		require.True(t, ok, host)
		require.Equal(t, want, got)
	}
	for _, host := range []string{"localhost", "my-branch.localhost", "other-my-branch.localhost", "grafana-x.example.com", "grafana-X.localhost", "grafana-a.b.localhost", "grafana--a.localhost", "grafana-.localhost", ".localhost"} {
		_, ok := nameFromHost(host)
		require.False(t, ok, host)
	}

	for raw, want := range map[string]string{
		"My_Branch": "my-branch", "--a--b--": "a-b", "ok": "ok",
		strings.Repeat("a", 39) + "-b": strings.Repeat("a", 39),
	} {
		got, ok := sanitizeName(raw)
		require.True(t, ok, raw)
		require.Equal(t, want, got, raw)
	}
	for _, raw := range []string{"___", "worktrees", "Traefik"} {
		_, ok := sanitizeName(raw)
		require.False(t, ok, raw)
	}

	require.Equal(t, "grafana-my-branch.localhost", hostFor("my-branch"))
	require.Equal(t, "main", deriveName("/code/grafana"))
	require.Equal(t, "fix-x", deriveName("/code/grafana-fix-x"))
}
