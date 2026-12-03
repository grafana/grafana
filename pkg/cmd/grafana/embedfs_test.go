//go:build embedfs

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana"
	"github.com/grafana/grafana/pkg/setting"
)

const embedFSServerEnv = "GRAFANA_EMBEDFS_TEST_SERVER"

func TestEmbedFSIncludesFrontendBuild(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	pluginDists, err := filepath.Glob(filepath.Join(root, "public", "app", "plugins", "*", "*", "dist"))
	require.NoError(t, err)
	dirs := make([]string, 0, len(pluginDists)+2)
	dirs = append(dirs, "public/build", "public/build-swagger")
	for _, d := range pluginDists {
		rel, err := filepath.Rel(root, d)
		require.NoError(t, err)
		dirs = append(dirs, rel)
	}
	for _, dir := range dirs {
		err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || strings.HasSuffix(p, ".map") {
				return err
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			_, err = fs.Stat(grafana.HomeFS, filepath.ToSlash(rel))
			assert.NoError(t, err, "%s is not embedded", rel)
			return nil
		})
		require.NoError(t, err)
	}
}

func TestEmbedFSModTime(t *testing.T) {
	exe, err := os.Executable()
	require.NoError(t, err)
	exeInfo, err := os.Stat(exe)
	require.NoError(t, err)

	info, err := fs.Stat(setting.EmbeddedHomeFS, "conf/defaults.ini")
	require.NoError(t, err)
	require.Equal(t, exeInfo.ModTime(), info.ModTime())
}

func TestEmbedFSDefaultCommand(t *testing.T) {
	require.Equal(t, "server", MainApp().DefaultCommand)
}

// TestEmbedFSServer copies the test binary alone into an empty directory and
// runs it with no arguments, to check that it needs no files beside it.
func TestEmbedFSServer(t *testing.T) {
	if os.Getenv(embedFSServerEnv) != "" {
		require.NoError(t, MainApp().Run([]string{"grafana"}))
		return
	}

	exe, err := os.Executable()
	require.NoError(t, err)
	bin, err := os.ReadFile(exe) //nolint:gosec
	require.NoError(t, err)

	dir := t.TempDir()
	grafanaBin := filepath.Join(dir, "grafana")
	require.NoError(t, os.WriteFile(grafanaBin, bin, 0o700)) //nolint:gosec

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := l.Addr().(*net.TCPAddr).Port
	require.NoError(t, l.Close())

	var out bytes.Buffer
	cmd := exec.CommandContext(t.Context(), grafanaBin, "-test.run=^TestEmbedFSServer$") //nolint:gosec
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		embedFSServerEnv+"=1",
		"GF_SERVER_HTTP_ADDR=127.0.0.1",
		"GF_SERVER_HTTP_PORT="+strconv.Itoa(port),
	)
	cmd.Stdout = &out
	cmd.Stderr = &out
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if t.Failed() {
			t.Log(out.String())
		}
	})

	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	base := "http://127.0.0.1:" + strconv.Itoa(port)

	do := func(method, path, body string) (int, string) {
		req, err := http.NewRequestWithContext(t.Context(), method, base+path, strings.NewReader(body))
		require.NoError(t, err)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, err.Error()
		}
		defer func() { _ = resp.Body.Close() }()
		b, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return resp.StatusCode, string(b)
	}

	require.Eventually(t, func() bool {
		code, _ := do(http.MethodGet, "/api/health", "")
		return code == http.StatusOK
	}, 3*time.Minute, time.Second, "server did not become healthy")

	code, body := do(http.MethodPost, "/login", `{"user":"admin","password":"admin"}`)
	require.Equal(t, http.StatusOK, code, body)

	code, body = do(http.MethodGet, "/", "")
	require.Equal(t, http.StatusOK, code, body)
	require.Contains(t, body, "public/build/")

	iconReq, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+"/public/img/grafana_icon.svg", nil)
	require.NoError(t, err)
	iconResp, err := client.Do(iconReq)
	require.NoError(t, err)
	require.NoError(t, iconResp.Body.Close())
	require.Equal(t, http.StatusOK, iconResp.StatusCode)
	lastModified := iconResp.Header.Get("Last-Modified")
	require.NotEmpty(t, lastModified)

	iconReq.Header.Set("If-Modified-Since", lastModified)
	iconResp, err = client.Do(iconReq)
	require.NoError(t, err)
	require.NoError(t, iconResp.Body.Close())
	require.Equal(t, http.StatusNotModified, iconResp.StatusCode)

	code, body = do(http.MethodGet, "/api/plugins?core=1", "")
	require.Equal(t, http.StatusOK, code, body)
	var corePlugins []struct{ ID string }
	require.NoError(t, json.Unmarshal([]byte(body), &corePlugins))
	require.NotEmpty(t, corePlugins)

	code, body = do(http.MethodPost, "/api/dashboards/db", `{"dashboard":{"uid":"embedfs","title":"Embedded","panels":[{"type":"text","title":"hello"}]}}`)
	require.Equal(t, http.StatusOK, code, body)

	code, body = do(http.MethodGet, "/api/dashboards/uid/embedfs", "")
	require.Equal(t, http.StatusOK, code, body)
	require.Contains(t, body, `"title":"Embedded"`)

	code, body = do(http.MethodGet, "/d/embedfs", "")
	require.Equal(t, http.StatusOK, code, body)

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	require.ElementsMatch(t, []string{"grafana", "data"}, names)
}
