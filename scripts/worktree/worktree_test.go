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

// newWorktree registers a worktree whose public/ folder holds the given files and returns its name.
func newWorktree(t *testing.T, name string, files map[string]string) string {
	t.Helper()
	t.Setenv("GRAFANA_WORKTREES_HOME", filepath.Join(t.TempDir(), "home"))
	require.NoError(t, os.MkdirAll(registryDir(), 0o755))

	root := t.TempDir()
	for file, content := range files {
		full := filepath.Join(root, "public", file)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o644))
	}
	require.NoError(t, writeEntry(entry{Name: name, Path: root, Branch: "b"}))
	return root
}

func get(t *testing.T, method, target, frontend string, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	if frontend != "" {
		req.Header.Set(frontendHeader, frontend)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	(&server{}).ServeHTTP(rec, req)
	return rec
}

func TestCDN(t *testing.T) {
	root := newWorktree(t, "a", map[string]string{
		"build/assets-manifest.json": "{}",
		"build/app.js":               "console.log(1)",
		"fonts/inter/x.woff2":        "font",
	})
	secret := filepath.Join(t.TempDir(), "secret.txt")
	require.NoError(t, os.WriteFile(secret, []byte("secret"), 0o644))
	require.NoError(t, os.Symlink(secret, filepath.Join(root, "public", "link.txt")))

	t.Run("serves a file from the selected worktree", func(t *testing.T) {
		rec := get(t, http.MethodGet, "/public/build/app.js", "a")
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "console.log(1)", rec.Body.String())
		require.Contains(t, rec.Header().Get("Content-Type"), "javascript")
		require.Equal(t, "no-cache", rec.Header().Get("Cache-Control"))
		require.Equal(t, "font/woff2", get(t, http.MethodGet, "/public/fonts/inter/x.woff2", "a").Header().Get("Content-Type"))
	})

	t.Run("answers a conditional request with 304", func(t *testing.T) {
		etag := get(t, http.MethodGet, "/public/build/app.js", "a").Header().Get("ETag")
		require.NotEmpty(t, etag)
		require.Equal(t, http.StatusNotModified, get(t, http.MethodGet, "/public/build/app.js", "a", "If-None-Match", etag).Code)
	})

	t.Run("serves HEAD without a body", func(t *testing.T) {
		rec := get(t, http.MethodHead, "/public/build/app.js", "a")
		require.Equal(t, http.StatusOK, rec.Code)
		require.Empty(t, rec.Body.String())
	})

	t.Run("refuses a missing, invalid or unknown frontend", func(t *testing.T) {
		for _, frontend := range []string{"", "../a", "A", "nope"} {
			require.Equal(t, http.StatusNotFound, get(t, http.MethodGet, "/public/build/app.js", frontend).Code, frontend)
		}
	})

	t.Run("refuses paths that leave public/", func(t *testing.T) {
		for _, target := range []string{"/public/../secret.txt", "/public/build/../../x", "/other/build/app.js", "/public/link.txt", "/public/build"} {
			require.Equal(t, http.StatusNotFound, get(t, http.MethodGet, target, "a").Code, target)
		}
	})

	t.Run("refuses methods other than GET and HEAD", func(t *testing.T) {
		require.Equal(t, http.StatusMethodNotAllowed, get(t, http.MethodPost, "/public/build/app.js", "a").Code)
	})
}

func TestCDNTellsYouToBuild(t *testing.T) {
	newWorktree(t, "empty", map[string]string{"img/x.svg": "<svg/>"})
	rec := get(t, http.MethodGet, "/public/build/assets-manifest.json", "empty")
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.Contains(t, rec.Body.String(), "not been built")
}

func TestDashboardHostGetsTheDashboard(t *testing.T) {
	newWorktree(t, "a", map[string]string{"build/app.js": "x"})
	req := httptest.NewRequest(http.MethodGet, "/api/worktrees", nil)
	req.Host = dashboardHost
	rec := httptest.NewRecorder()
	(&server{}).ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"name":"a"`)

	// A worktree's own host must not reach the dashboard, whatever the path.
	require.Equal(t, http.StatusNotFound, get(t, http.MethodGet, "/api/worktrees", "a").Code)
}

func TestEntryRoutes(t *testing.T) {
	routes, err := entryRoutes(entry{Name: "my-branch", Path: "/x"})
	require.NoError(t, err)
	text := string(routes)
	require.Contains(t, text, "rule: Host(`my-branch.localhost`) && PathPrefix(`/public`)")
	require.Contains(t, text, "service: "+cdnService)
	require.Contains(t, text, "PathPrefix(`/public/plugins`)")
	require.Contains(t, text, frontendHeader+": my-branch")
}

func TestHostAddress(t *testing.T) {
	require.Equal(t, "host.docker.internal", hostAddress("darwin"))
	require.Equal(t, "127.0.0.1", hostAddress("linux"))

	shared, err := sharedRoutes("linux")
	require.NoError(t, err)
	require.Contains(t, string(shared), "http://127.0.0.1:3399")
	require.False(t, strings.Contains(string(shared), "host.docker.internal"))
	require.True(t, strings.HasSuffix(composeFile("/r", "linux"), "docker-compose.linux.yaml"))
	require.True(t, strings.HasSuffix(composeFile("/r", "darwin"), "docker-compose.yaml"))
}

func TestSanitizeName(t *testing.T) {
	for raw, want := range map[string]string{
		"My_Branch": "my-branch", "--a--b--": "a-b", "ok": "ok",
		strings.Repeat("a", 39) + "-b": strings.Repeat("a", 39),
	} {
		got, ok := sanitizeName(raw)
		require.True(t, ok, raw)
		require.Equal(t, want, got, raw)
	}
	_, ok := sanitizeName("___")
	require.False(t, ok)

	require.Equal(t, "main", deriveName("/code/grafana"))
	require.Equal(t, "fix-x", deriveName("/code/grafana-fix-x"))
}
